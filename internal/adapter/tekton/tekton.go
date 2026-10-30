// Package tekton is the adapter of Tekton (OpenShift Pipelines, Pipelines as Code): PipelineRuns
// are executions and step states, OpenShift Pipelines ApprovalTasks are gates.
package tekton

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

var (
	PipelineRun  = schema.GroupVersionKind{Group: "tekton.dev", Version: "v1", Kind: "PipelineRun"}
	ApprovalTask = schema.GroupVersionKind{Group: "openshift-pipelines.org", Version: "v1alpha1", Kind: "ApprovalTask"}
)

const (
	LabelRun = "eagleeye.io/run" // namespace.name of the EagleEye run (a label value can't hold "/")
	LabelApp = "eagleeye.io/app"
)

// RunLabel turns an EagleEye run key (namespace/name) into a label value, and back.
func RunLabel(key string) string { return strings.Replace(key, "/", ".", 1) }

func runKey(label string) string { return strings.Replace(label, ".", "/", 1) }

type Adapter struct {
	Engine     string
	C          client.Client
	Namespaces []string
	ConsoleURL string
	Resolve    func(context.Context) (*correlate.Resolver, error)
}

var _ adapter.Engine = (*Adapter)(nil)

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

func (a *Adapter) url(ns, kind, name string) string {
	return fmt.Sprintf("%s/k8s/ns/%s/%s/%s", strings.TrimRight(a.ConsoleURL, "/"), ns, kind, name)
}

// State maps a Tekton Succeeded condition to an EagleEye state.
func State(u map[string]any) v1alpha1.State {
	status, reason := kube.Condition(u, "Succeeded")
	switch {
	case status == "True":
		return v1alpha1.Succeeded
	case status == "False":
		return v1alpha1.Failed
	case status == "Unknown" && reason == "PipelineRunPending":
		return v1alpha1.Pending
	case status == "Unknown":
		return v1alpha1.Running
	}
	return v1alpha1.Pending
}

// Observe: each PipelineRun labelled with an EagleEye run is an execution of the run and, when
// the workflow binds a step to its pipeline, that step's state; ApprovalTasks of those runs are gates.
func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	res, err := a.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	runs := map[string]*v1alpha1.Run{}
	appRuns := map[string]*v1alpha1.AppRun{}
	var out []client.Object
	byPR := map[string]correlate.Target{} // ns/pipelinerun -> target
	promos := map[string]*v1alpha1.Promotion{}
	for _, ns := range a.Namespaces {
		prs, err := kube.List(ctx, a.C, PipelineRun, ns, client.HasLabels{LabelRun})
		if err != nil {
			return nil, err
		}
		for _, pr := range prs {
			l := pr.GetLabels()
			t, ok := res.ByRunKey(runKey(l[LabelRun]), l[LabelApp])
			if !ok {
				// the conductor's start pipeline begins the run: create it
				created, ct := a.startRun(res, &pr)
				if created == nil {
					continue
				}
				out = append(out, created...)
				t = ct
				runs[t.Key()] = created[0].(*v1alpha1.Run)
				appRuns[t.Key()+"/"+t.AppRun] = created[1].(*v1alpha1.AppRun)
			}
			byPR[ns+"/"+pr.GetName()] = t
			if promo := a.promotion(res, t, &pr); promo != nil {
				out = append(out, promo)
				promos[ns+"/"+pr.GetName()] = promo
			}
			state := State(pr.Object)
			url := a.url(ns, "tekton.dev~v1~PipelineRun", pr.GetName())
			pipeline := PipelineName(&pr)
			wf := res.Workflow(t)
			if app, ok := res.App(t.Namespace, t.App); wf == nil && ok { // a run created in this pass
				wf = app.Workflow
			}
			step := correlate.Step(wf, a.Engine, t.App != "", map[string]string{"pipeline": pipeline})

			r := runs[t.Key()]
			if r == nil {
				r = kube.Run(t.Namespace, t.Run)
				runs[t.Key()] = r
				out = append(out, r)
			}
			r.Status.Executions = append(r.Status.Executions, v1alpha1.Execution{Engine: a.Engine, Flow: pipeline, Step: step,
				ID: pr.GetName(), URL: url, State: state, StartedAt: kube.Time(pr.Object, "status", "startTime")})

			if step == "" || t.AppRun == "" {
				continue
			}
			ar := appRuns[t.Key()+"/"+t.AppRun]
			if ar == nil {
				ar = kube.AppRun(t.Namespace, t.AppRun)
				appRuns[t.Key()+"/"+t.AppRun] = ar
				out = append(out, ar)
			}
			ar.Status.Steps = kube.UpsertStep(ar.Status.Steps, v1alpha1.StepStatus{Step: step, State: state,
				Actor: &v1alpha1.Actor{Kind: "platform", Who: a.Engine},
				Links: []v1alpha1.Link{{Kind: "pipelineRun", URL: url, Label: pr.GetName()}}})
		}
		tasks, err := kube.List(ctx, a.C, ApprovalTask, ns)
		if err != nil {
			return nil, err
		}
		for _, at := range tasks {
			t, ok := byPR[ns+"/"+at.GetLabels()["tekton.dev/pipelineRun"]]
			if !ok || t.App == "" {
				continue
			}
			g := a.gate(t, &at)
			if p := promos[ns+"/"+at.GetLabels()["tekton.dev/pipelineRun"]]; p != nil {
				promotionGate(res, t, p, g, at.GetLabels()["tekton.dev/pipelineTask"])
				if g.Status.State == v1alpha1.Waiting {
					p.Status.State = v1alpha1.Waiting
				}
			}
			out = append(out, g)
		}
	}
	return out, nil
}

// LabelRevision names the release (commit) a promotion PipelineRun promotes.
const LabelRevision = "eagleeye.io/revision"

// promotion: a PipelineRun of a hop's pipeline in the app's promotion flow is the Promotion of the
// release (eagleeye.io/revision, else the run) from one environment to the next.
func (a *Adapter) promotion(res *correlate.Resolver, t correlate.Target, pr *unstructured.Unstructured) *v1alpha1.Promotion {
	app, ok := res.App(t.Namespace, t.App)
	if !ok || app.Flow == nil {
		return nil
	}
	pipeline := PipelineName(pr)
	for _, hop := range app.Flow.Spec.Promotions {
		if hop.By.Engine != a.Engine || hop.By.Ref["pipeline"] != pipeline {
			continue
		}
		rev := pr.GetLabels()[LabelRevision]
		release := rev
		if release == "" {
			release = t.Run
		}
		p := kube.Promotion(t.Namespace, t.App+"-"+kube.Short(release)+"-"+hop.To)
		if rev == "" {
			p.Name = t.App + "-" + t.Run + "-" + hop.To
		}
		p.Labels = map[string]string{v1alpha1.LabelRun: t.Run, v1alpha1.LabelApp: t.App}
		p.Spec = v1alpha1.PromotionSpec{App: t.App, Flow: app.Flow.Name, From: hop.From, To: hop.To,
			Release: v1alpha1.ReleaseRef{Revision: kube.Short(rev), Run: t.Run}}
		state := State(pr.Object)
		url := a.url(pr.GetNamespace(), "tekton.dev~v1~PipelineRun", pr.GetName())
		p.Status.State, p.Status.StartedAt = state, kube.Time(pr.Object, "status", "startTime")
		if state == v1alpha1.Succeeded || state == v1alpha1.Failed {
			p.Status.FinishedAt = kube.Time(pr.Object, "status", "completionTime")
		}
		p.Status.Execution = &v1alpha1.Execution{Engine: a.Engine, Flow: pipeline, ID: pr.GetName(), URL: url, State: state}
		p.Status.Links = []v1alpha1.Link{{Kind: "pipelineRun", URL: url, Label: pr.GetName()}}
		for _, gd := range hop.Gates {
			p.Status.Gates = append(p.Status.Gates, p.Name+"-"+kube.Slug(gd.Name))
		}
		return p
	}
	return nil
}

// promotionGate names an ApprovalTask of a promotion after the hop's gate it is (by approvalTask).
func promotionGate(res *correlate.Resolver, t correlate.Target, p *v1alpha1.Promotion, g *v1alpha1.Gate, task string) {
	app, _ := res.App(t.Namespace, t.App)
	for _, hop := range app.Flow.Spec.Promotions {
		if hop.From != p.Spec.From || hop.To != p.Spec.To {
			continue
		}
		for _, gd := range hop.Gates {
			if gd.Source.Ref["approvalTask"] == task {
				g.Name = p.Name + "-" + kube.Slug(gd.Name)
				g.Spec.Kind, g.Spec.Promotion = gd.Kind, p.Name
			}
		}
	}
}

// LabelPipeline names the pipeline of a PipelineRun whose pipeline is inlined (Pipelines as Code
// embeds pipelineSpec): the name the workflow binds steps to.
const LabelPipeline = "eagleeye.io/pipeline"

// PipelineName is the pipeline a PipelineRun runs: pipelineRef, else eagleeye.io/pipeline, else
// Tekton's own label.
func PipelineName(pr *unstructured.Unstructured) string {
	if n := kube.Str(pr.Object, "spec", "pipelineRef", "name"); n != "" {
		return n
	}
	if n := pr.GetLabels()[LabelPipeline]; n != "" {
		return n
	}
	return pr.GetLabels()["tekton.dev/pipeline"]
}

// AnnotationPullRequest is Pipelines as Code's merge request number on a PipelineRun.
const AnnotationPullRequest = "pipelinesascode.tekton.dev/pull-request"

// startRun creates the Run and AppRun a PipelineRun of the workflow's start pipeline begins: the
// conductor labels it with the run key (namespace.name) and the app, the app's workflow says which
// pipeline starts it. Every step of the workflow starts Pending; this and later PipelineRuns fill them.
func (a *Adapter) startRun(res *correlate.Resolver, pr *unstructured.Unstructured) ([]client.Object, correlate.Target) {
	l := pr.GetLabels()
	ns, name, ok := strings.Cut(runKey(l[LabelRun]), "/")
	if !ok || name == "" || l[LabelApp] == "" {
		return nil, correlate.Target{}
	}
	app, ok := res.App(ns, l[LabelApp])
	if !ok || app.Workflow == nil {
		return nil, correlate.Target{}
	}
	wf := app.Workflow
	start := wf.Spec.Flows["start"]
	if wf.Spec.Conductor != a.Engine || start.Engine != a.Engine ||
		start.Ref["pipeline"] != PipelineName(pr) {
		return nil, correlate.Target{}
	}
	at := kube.Time(pr.Object, "metadata", "creationTimestamp")
	if st := kube.Time(pr.Object, "status", "startTime"); st != nil {
		at = st
	}
	t := correlate.Target{Namespace: ns, Run: name, App: app.Name, AppRun: name + "-" + app.Name}
	r := kube.Run(ns, name)
	r.Labels = map[string]string{v1alpha1.LabelRun: name, v1alpha1.LabelApp: app.Name}
	r.Spec.Workflow = wf.Name
	r.Status.State, r.Status.StartedAt = v1alpha1.Running, at
	r.Status.Trigger = &v1alpha1.Trigger{Kind: "change", Source: a.Engine, ReceivedAt: at}
	r.Status.AppRuns = []string{t.AppRun}
	ar := kube.AppRun(ns, t.AppRun)
	ar.Labels = r.Labels
	ar.Spec.Run, ar.Spec.App = name, app.Name
	ar.Status.State, ar.Status.StartedAt = v1alpha1.Running, at
	for _, d := range wf.Spec.AppSteps {
		ar.Status.Steps = append(ar.Status.Steps, v1alpha1.StepStatus{Step: d.Name, State: v1alpha1.Pending})
	}
	if mr := pr.GetAnnotations()[AnnotationPullRequest]; mr != "" {
		ar.Status.Change = app.Name + "-mr-" + mr
	}
	return []client.Object{r, ar}, t
}

func (a *Adapter) gate(t correlate.Target, at *unstructured.Unstructured) *v1alpha1.Gate {
	g := kube.Gate(t.Namespace, t.App+"-"+at.GetName())
	g.Spec.Engine, g.Spec.Kind = a.Engine, "approval"
	g.Spec.Ref = map[string]string{"approvalTask": at.GetName()}
	g.Status.State = map[string]v1alpha1.State{"approved": v1alpha1.Succeeded, "rejected": v1alpha1.Failed}[kube.Str(at.Object, "status", "state")]
	if g.Status.State == "" {
		g.Status.State = v1alpha1.Waiting
	}
	g.Status.Identifiers = map[string]string{"namespace": at.GetNamespace(), "approvalTask": at.GetName()}
	g.Status.Links = []v1alpha1.Link{{Kind: "approval", URL: a.url(at.GetNamespace(), "openshift-pipelines.org~v1alpha1~ApprovalTask", at.GetName()),
		Label: "Approval task"}}
	for _, ap := range kube.Slice(at.Object, "spec", "approvers") {
		m, _ := ap.(map[string]any)
		if in := kube.Str(m, "input"); in == "approve" || in == "reject" {
			g.Status.DecidedBy, g.Status.Decider = "person", kube.Str(m, "name")
		}
	}
	return g
}

// DecideGate sets the person's input on the ApprovalTask (approve or reject).
func (a *Adapter) DecideGate(ctx context.Context, g *v1alpha1.Gate, d adapter.Decision) error {
	ns, name := g.Status.Identifiers["namespace"], g.Status.Identifiers["approvalTask"]
	if name == "" {
		return fmt.Errorf("gate %s has no approval task: %w", g.Name, adapter.ErrNotFound)
	}
	if g.Status.State != v1alpha1.Waiting {
		return fmt.Errorf("gate %s is %s: %w", g.Name, g.Status.State, adapter.ErrNotWaiting)
	}
	at, err := kube.Get(ctx, a.C, ApprovalTask, ns, name)
	if err != nil {
		return err
	}
	input := "reject"
	if d.Approve {
		input = "approve"
	}
	approvers := kube.Slice(at.Object, "spec", "approvers")
	i := slices.IndexFunc(approvers, func(x any) bool { m, _ := x.(map[string]any); return kube.Str(m, "name") == d.By })
	if i < 0 {
		approvers = append(approvers, map[string]any{"name": d.By, "type": "User", "input": input})
	} else {
		approvers[i].(map[string]any)["input"] = input
	}
	if err := unstructured.SetNestedSlice(at.Object, approvers, "spec", "approvers"); err != nil {
		return err
	}
	return a.C.Update(ctx, at)
}

// Start creates a PipelineRun of the binding's pipeline; params become pipeline params, and the
// EagleEye run key and app become labels so the run can be followed.
func (a *Adapter) Start(ctx context.Context, b v1alpha1.Binding, params map[string]string) (v1alpha1.Execution, error) {
	pipeline := b.Ref["pipeline"]
	ns := b.Ref["namespace"]
	if ns == "" && len(a.Namespaces) > 0 {
		ns = a.Namespaces[0]
	}
	if pipeline == "" || ns == "" {
		return v1alpha1.Execution{}, fmt.Errorf("tekton %s: binding needs a pipeline and a namespace", a.Engine)
	}
	pr := &unstructured.Unstructured{}
	pr.SetGroupVersionKind(PipelineRun)
	pr.SetNamespace(ns)
	pr.SetGenerateName(pipeline + "-")
	labels := map[string]string{}
	var ps []any
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		switch k {
		case LabelRun:
			labels[LabelRun] = RunLabel(params[k])
		case LabelApp:
			labels[LabelApp] = params[k]
		default:
			ps = append(ps, map[string]any{"name": k, "value": params[k]})
		}
	}
	pr.SetLabels(labels)
	pr.Object["spec"] = map[string]any{"pipelineRef": map[string]any{"name": pipeline}, "params": ps}
	if err := a.C.Create(ctx, pr); err != nil {
		return v1alpha1.Execution{}, err
	}
	return v1alpha1.Execution{Engine: a.Engine, Flow: pipeline, ID: pr.GetName(),
		URL: a.url(ns, "tekton.dev~v1~PipelineRun", pr.GetName()), State: v1alpha1.Pending}, nil
}
