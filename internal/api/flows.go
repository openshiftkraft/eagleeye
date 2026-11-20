package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// The flows views: a flow's shape, its runs, and what each step did.

type FlowStageView struct {
	Pipeline  string               `json:"pipeline"`
	Title     string               `json:"title"`
	Stage     int                  `json:"stage"`
	Startable bool                 `json:"startable"`
	JoinsOn   string               `json:"joinsOn,omitempty"`
	Params    []v1alpha1.FlowParam `json:"params,omitempty"`
}

type FlowSummary struct {
	Namespace string          `json:"namespace"`
	Name      string          `json:"name"`
	Title     string          `json:"title"`
	Source    string          `json:"source"`
	Stages    []FlowStageView `json:"stages"`
	Steps     int             `json:"steps"`
	LastRun   *RunBrief       `json:"lastRun,omitempty"`
}

type RunBrief struct {
	Name      string          `json:"name"`
	State     v1alpha1.State  `json:"state"`
	Actor     *v1alpha1.Actor `json:"actor,omitempty"`
	StartedAt *metav1.Time    `json:"startedAt,omitempty"`
	URL       string          `json:"url,omitempty"`
}

type FlowView struct {
	FlowSummary
	Phases []string               `json:"phases"`
	Graph  []v1alpha1.FlowStepDef `json:"graph"`
	Runs   []RunBrief             `json:"runs"`
	// Definitions: where the flow is defined (the conductor's definitions, EagleEye's mapping).
	Definitions []Definition `json:"definitions"`
}

// Definition is one place a flow is defined: an object in the cluster (its YAML viewable), a page in
// the conductor, and the file in git it was applied from (annotation eagleeye.io/source-url).
type Definition struct {
	Title     string `json:"title"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name,omitempty"`
	// ConsoleURL opens it in the console (its YAML), ToolURL in the conductor, GitURL in git.
	ConsoleURL string `json:"consoleUrl,omitempty"`
	ToolURL    string `json:"toolUrl,omitempty"`
	GitURL     string `json:"gitUrl,omitempty"`
	// YAML: its YAML can be read from the API (GET .../definitions/{index}).
	YAML bool `json:"yaml"`
}

// AnnSourceURL on a definition object: the file in git it was applied from.
const AnnSourceURL = "eagleeye.io/source-url"

var pipelineGVK = schema.GroupVersionKind{Group: "tekton.dev", Version: "v1", Kind: "Pipeline"}

// definitions lists where f is defined, read as the caller (what they cannot read has no git link).
func definitions(ctx context.Context, c client.Reader, f *v1alpha1.Flow) []Definition {
	out := []Definition{}
	gitOf := func(gvk schema.GroupVersionKind, ns, name string) string {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		if c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, u) != nil {
			return ""
		}
		return u.GetAnnotations()[AnnSourceURL]
	}
	switch f.Spec.Source {
	case "tekton":
		for _, st := range f.Spec.Stages {
			out = append(out, Definition{Title: st.Title, Kind: "Pipeline", Namespace: f.Namespace, Name: st.Pipeline,
				ConsoleURL: "/k8s/ns/" + f.Namespace + "/tekton.dev~v1~Pipeline/" + st.Pipeline + "/yaml",
				GitURL:     gitOf(pipelineGVK, f.Namespace, st.Pipeline), YAML: true})
		}
	case "ao":
		for _, st := range f.Spec.Stages {
			out = append(out, Definition{Title: st.Title, Kind: "Ansible Orchestrator workflow",
				ToolURL: f.Annotations[aoStageURL+fmt.Sprint(st.Stage)]})
		}
		if ns, name, ok := strings.Cut(f.Annotations[aoMapping], "/"); ok {
			out = append(out, Definition{Title: "How EagleEye reads it", Kind: "ConfigMap", Namespace: ns, Name: name,
				ConsoleURL: "/k8s/ns/" + ns + "/configmaps/" + name + "/yaml",
				GitURL:     gitOf(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, ns, name), YAML: true})
		}
	}
	return out
}

// the annotations the AO conductor writes (internal/bridge/ao)
const (
	aoMapping  = "eagleeye.io/mapping"
	aoStageURL = "eagleeye.io/stage-url."
)

// FlowDefinition returns the YAML of one of the flow's definitions, read as the caller: a Pipeline
// without its server fields, a mapping ConfigMap's flow.yaml.
func FlowDefinition(ctx context.Context, c client.Reader, ns, name, index string) (map[string]string, error) {
	var f v1alpha1.Flow
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &f); err != nil {
		return nil, err
	}
	defs := definitions(ctx, c, &f)
	i := -1
	fmt.Sscan(index, &i)
	if i < 0 || i >= len(defs) || !defs[i].YAML {
		return nil, badRequest("no YAML for definition %s", index)
	}
	d := defs[i]
	switch d.Kind {
	case "ConfigMap":
		var cm corev1.ConfigMap
		if err := c.Get(ctx, client.ObjectKey{Namespace: d.Namespace, Name: d.Name}, &cm); err != nil {
			return nil, err
		}
		return map[string]string{"title": d.Title, "yaml": cm.Data["flow.yaml"]}, nil
	default:
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(pipelineGVK)
		if err := c.Get(ctx, client.ObjectKey{Namespace: d.Namespace, Name: d.Name}, u); err != nil {
			return nil, err
		}
		unstructured.RemoveNestedField(u.Object, "metadata", "managedFields")
		unstructured.RemoveNestedField(u.Object, "status")
		b, err := yaml.Marshal(u.Object)
		if err != nil {
			return nil, err
		}
		return map[string]string{"title": d.Title, "yaml": string(b)}, nil
	}
}

type ExecutionView struct {
	Pipeline  string         `json:"pipeline"`
	State     v1alpha1.State `json:"state"`
	URL       string         `json:"url,omitempty"`
	StartedAt *metav1.Time   `json:"startedAt,omitempty"`
}

type FlowStepView struct {
	Name       string                 `json:"name"`
	Step       string                 `json:"step"`
	Title      string                 `json:"title"`
	Phase      string                 `json:"phase,omitempty"`
	Attempt    int                    `json:"attempt,omitempty"`
	State      v1alpha1.State         `json:"state"`
	Reason     string                 `json:"reason,omitempty"`
	StartedAt  *metav1.Time           `json:"startedAt,omitempty"`
	FinishedAt *metav1.Time           `json:"finishedAt,omitempty"`
	Conductor  *v1alpha1.ConductorRef `json:"conductor,omitempty"`
	Inputs     map[string]string      `json:"inputs,omitempty"`
	Outputs    map[string]string      `json:"outputs,omitempty"`
	IDs        map[string]string      `json:"ids,omitempty"`
	Records    []v1alpha1.Record      `json:"records,omitempty"`
	Archive    *v1alpha1.ArchiveRef   `json:"archive,omitempty"`
	Links      []v1alpha1.Link        `json:"links,omitempty"`
	// Children are the steps of the run this step delegated to (an AO run...).
	Children []FlowStepView `json:"children,omitempty"`
}

type FlowRunView struct {
	RunBrief
	Namespace  string            `json:"namespace"`
	Flow       string            `json:"flow"`
	Inputs     map[string]string `json:"inputs,omitempty"`
	IDs        map[string]string `json:"ids,omitempty"`
	Executions []ExecutionView   `json:"executions"`
	Steps      []FlowStepView    `json:"steps"`
}

// namespaces are the namespaces the viewer may list kind in: every one when they can list
// cluster-wide, else their projects (multitenancy: never a shared view).
func namespaces(ctx context.Context, c client.Reader, probe client.ObjectList) ([]string, error) {
	err := c.List(ctx, probe, client.Limit(1))
	if err == nil {
		return []string{""}, nil
	}
	if !apierrors.IsForbidden(err) {
		return nil, err
	}
	projects := &unstructured.UnstructuredList{}
	projects.SetAPIVersion("project.openshift.io/v1")
	projects.SetKind("ProjectList")
	if err := c.List(ctx, projects); err != nil {
		return nil, err
	}
	var out []string
	for _, p := range projects.Items {
		out = append(out, p.GetName())
	}
	return out, nil
}

// listFlows lists the Flows the viewer may see; namespaces they cannot read are skipped.
func listFlows(ctx context.Context, c client.Reader) ([]v1alpha1.Flow, error) {
	nss, err := namespaces(ctx, c, &v1alpha1.FlowList{})
	if err != nil {
		return nil, err
	}
	var out []v1alpha1.Flow
	for _, ns := range nss {
		var l v1alpha1.FlowList
		if err := c.List(ctx, &l, client.InNamespace(ns)); err != nil {
			if apierrors.IsForbidden(err) {
				continue
			}
			return nil, err
		}
		out = append(out, l.Items...)
	}
	return out, nil
}

func brief(r *v1alpha1.Run) RunBrief {
	b := RunBrief{Name: r.Name, State: r.Status.State, Actor: r.Spec.Actor, StartedAt: r.Status.StartedAt}
	if r.Spec.Conductor != nil {
		b.URL = r.Spec.Conductor.URL
	}
	if b.State == "" {
		b.State = v1alpha1.Pending
	}
	return b
}

// flowRuns are a flow's runs, newest first.
func flowRuns(ctx context.Context, c client.Reader, ns, flow string) ([]v1alpha1.Run, error) {
	var l v1alpha1.RunList
	if err := c.List(ctx, &l, client.InNamespace(ns), client.MatchingLabels{v1alpha1.LabelFlow: flow}); err != nil {
		return nil, err
	}
	sort.SliceStable(l.Items, func(i, j int) bool {
		a, b := l.Items[i].Status.StartedAt, l.Items[j].Status.StartedAt
		if a == nil || b == nil {
			return a != nil
		}
		return b.Before(a)
	})
	return l.Items, nil
}

func summary(f *v1alpha1.Flow) FlowSummary {
	s := FlowSummary{Namespace: f.Namespace, Name: f.Name, Title: f.Spec.Title, Source: f.Spec.Source,
		Steps: len(f.Spec.Steps), Stages: []FlowStageView{}}
	if s.Title == "" && len(f.Spec.Stages) > 0 {
		s.Title = f.Spec.Stages[0].Title
	}
	for _, st := range f.Spec.Stages {
		s.Stages = append(s.Stages, FlowStageView{Pipeline: st.Pipeline, Title: st.Title, Stage: st.Stage,
			Startable: st.Startable, JoinsOn: st.JoinsOn, Params: st.Params})
	}
	return s
}

func ListFlows(ctx context.Context, c client.Reader) ([]FlowSummary, error) {
	flows, err := listFlows(ctx, c)
	if err != nil {
		return nil, err
	}
	out := []FlowSummary{}
	for i := range flows {
		s := summary(&flows[i])
		if runs, err := flowRuns(ctx, c, s.Namespace, s.Name); err == nil && len(runs) > 0 {
			b := brief(&runs[0])
			s.LastRun = &b
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func GetFlow(ctx context.Context, c client.Reader, ns, name string) (*FlowView, error) {
	var f v1alpha1.Flow
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &f); err != nil {
		return nil, err
	}
	v := &FlowView{FlowSummary: summary(&f), Phases: f.Spec.Phases, Graph: f.Spec.Steps, Runs: []RunBrief{},
		Definitions: definitions(ctx, c, &f)}
	if v.Phases == nil {
		v.Phases = []string{}
	}
	runs, err := flowRuns(ctx, c, ns, name)
	if err != nil {
		return nil, err
	}
	for i := range runs {
		v.Runs = append(v.Runs, brief(&runs[i]))
	}
	if len(v.Runs) > 0 {
		v.LastRun = &v.Runs[0]
	}
	return v, nil
}

func flowStepView(s *v1alpha1.StepRun) FlowStepView {
	v := FlowStepView{Name: s.Name, Step: s.Spec.Step, Title: s.Spec.Name, Phase: s.Spec.Phase, Attempt: s.Spec.Attempt,
		State: s.Status.State, Reason: s.Status.Reason, StartedAt: s.Status.StartedAt, FinishedAt: s.Status.FinishedAt,
		Conductor: s.Spec.Conductor, Inputs: s.Spec.Inputs, Outputs: s.Status.Outputs, IDs: s.Status.IDs,
		Records: s.Status.Records, Archive: s.Status.Archive, Links: s.Status.Links}
	if v.Title == "" {
		v.Title = v.Step
	}
	if v.State == "" {
		v.State = v1alpha1.Pending
	}
	return v
}

func GetFlowRun(ctx context.Context, c client.Reader, ns, run string) (*FlowRunView, error) {
	var r v1alpha1.Run
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: run}, &r); err != nil {
		return nil, err
	}
	var all v1alpha1.StepRunList
	if err := c.List(ctx, &all, client.InNamespace(ns)); err != nil {
		return nil, err
	}
	v := &FlowRunView{RunBrief: brief(&r), Namespace: ns, Flow: r.Spec.Flow, Inputs: r.Spec.Inputs, IDs: r.Status.IDs,
		Executions: []ExecutionView{}, Steps: []FlowStepView{}}
	for _, e := range r.Status.Executions {
		v.Executions = append(v.Executions, ExecutionView{Pipeline: e.Flow, State: e.State, URL: e.URL, StartedAt: e.StartedAt})
	}
	// children: StepRuns whose parent is one of this run's steps (conductor:namespace/name)
	children := map[string][]FlowStepView{}
	for i := range all.Items {
		s := &all.Items[i]
		if p := s.Spec.Parent; p != nil {
			children[p.Conductor+":"+p.Ref] = append(children[p.Conductor+":"+p.Ref], flowStepView(s))
		}
	}
	for i := range all.Items {
		s := &all.Items[i]
		if s.Spec.Run != run && s.Labels[v1alpha1.LabelRun] != run || s.Spec.Parent != nil {
			continue
		}
		sv := flowStepView(s)
		if c := s.Spec.Conductor; c != nil {
			sv.Children = children[c.Kind+":"+c.Ref]
		}
		v.Steps = append(v.Steps, sv)
	}
	sort.SliceStable(v.Steps, func(i, j int) bool {
		a, b := v.Steps[i].StartedAt, v.Steps[j].StartedAt
		if a == nil || b == nil {
			return a != nil
		}
		return a.Before(b)
	})
	return v, nil
}

func flowRoutes(mux *http.ServeMux, readerFor ReaderFor) {
	mux.HandleFunc("GET /api/flows", list(readerFor, ListFlows))
	mux.HandleFunc("GET /api/flows/{namespace}/{name}", one(readerFor, GetFlow))
	mux.HandleFunc("GET /api/flows/{namespace}/{name}/definitions/{index}", func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := FlowDefinition(r.Context(), c, r.PathValue("namespace"), r.PathValue("name"), r.PathValue("index"))
		reply(w, v, err)
	})
	mux.HandleFunc("GET /api/flowruns/{namespace}/{name}", one(readerFor, GetFlowRun))
}
