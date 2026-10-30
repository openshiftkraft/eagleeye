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
	for _, ns := range a.Namespaces {
		prs, err := kube.List(ctx, a.C, PipelineRun, ns, client.HasLabels{LabelRun})
		if err != nil {
			return nil, err
		}
		for _, pr := range prs {
			l := pr.GetLabels()
			t, ok := res.ByRunKey(runKey(l[LabelRun]), l[LabelApp])
			if !ok {
				continue
			}
			byPR[ns+"/"+pr.GetName()] = t
			state := State(pr.Object)
			url := a.url(ns, "tekton.dev~v1~PipelineRun", pr.GetName())
			pipeline := kube.Str(pr.Object, "spec", "pipelineRef", "name")
			step := correlate.Step(res.Workflow(t), a.Engine, t.App != "", map[string]string{"pipeline": pipeline})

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
			ar.Status.Steps = append(ar.Status.Steps, v1alpha1.StepStatus{Step: step, State: state,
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
			out = append(out, a.gate(t, &at))
		}
	}
	return out, nil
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
