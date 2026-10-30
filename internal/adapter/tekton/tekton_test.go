package tekton

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

const (
	ns  = "eagleeye-fixture-mixed-engines"
	run = "woodstox-core-6.0.3.rhlw-00001"
	sbx = "sdlc-sandboxes-k7m2p"
)

func obj(gvk schema.GroupVersionKind, ns, name string, labels map[string]string, fields map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: fields}
	u.SetGroupVersionKind(gvk)
	u.SetNamespace(ns)
	u.SetName(name)
	u.SetLabels(labels)
	return u
}

func resolver(t *testing.T) func(context.Context) (*correlate.Resolver, error) {
	t.Helper()
	f, _ := fixture.New(fixtures.FS, "mixed-engines")
	objs, _ := f.Observe(context.Background())
	wf, err := workflow.Load(fixtures.FS, fixtures.Workflows["lw-sdlc-mixed"])
	if err != nil {
		t.Fatal(err)
	}
	objs = append(objs, wf)
	for _, o := range objs {
		o.SetNamespace(ns)
	}
	r := correlate.FromObjects(objs)
	return func(context.Context) (*correlate.Resolver, error) { return r, nil }
}

func TestObserveDecideStart(t *testing.T) {
	labels := map[string]string{LabelRun: RunLabel(ns + "/" + run), LabelApp: "lw-demo-help-app"}
	pr := obj(PipelineRun, sbx, "verify-mr-x8q2d", labels, map[string]any{
		"spec": map[string]any{"pipelineRef": map[string]any{"name": "verify-mr"}},
		"status": map[string]any{"startTime": "2026-10-29T09:12:00Z",
			"conditions": []any{map[string]any{"type": "Succeeded", "status": "Unknown", "reason": "Running"}}},
	})
	other := obj(PipelineRun, sbx, "unrelated", nil, map[string]any{"spec": map[string]any{}})
	at := obj(ApprovalTask, sbx, "verify-mr-x8q2d-sign-off", map[string]string{"tekton.dev/pipelineRun": "verify-mr-x8q2d"},
		map[string]any{"spec": map[string]any{"approvers": []any{map[string]any{"name": "user2", "type": "User", "input": "pending"}}},
			"status": map[string]any{"state": "pending"}})
	c := kube.Fake([]schema.GroupVersionKind{PipelineRun, ApprovalTask}, pr, other, at)
	a := &Adapter{Engine: "tekton", C: c, Namespaces: []string{sbx}, ConsoleURL: "https://console", Resolve: resolver(t)}

	objs, err := a.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var r *v1alpha1.Run
	var ar *v1alpha1.AppRun
	var g *v1alpha1.Gate
	for _, o := range objs {
		switch x := o.(type) {
		case *v1alpha1.Run:
			r = x
		case *v1alpha1.AppRun:
			ar = x
		case *v1alpha1.Gate:
			g = x
		}
	}
	if r == nil || len(r.Status.Executions) != 1 || r.Status.Executions[0].Step != "Verify" || r.Status.Executions[0].State != v1alpha1.Running {
		t.Fatalf("run = %+v", r)
	}
	if ar == nil || ar.Name != "lw-demo-help-app" || ar.Status.Steps[0].Step != "Verify" || ar.Status.Steps[0].State != v1alpha1.Running {
		t.Fatalf("app run = %+v", ar)
	}
	if g == nil || g.Status.State != v1alpha1.Waiting || g.Spec.Engine != "tekton" || g.Name != "lw-demo-help-app-verify-mr-x8q2d-sign-off" {
		t.Fatalf("gate = %+v", g)
	}

	if err := a.DecideGate(context.Background(), g, adapter.Decision{Approve: true, By: "user2"}); err != nil {
		t.Fatal(err)
	}
	got, _ := kube.Get(context.Background(), c, ApprovalTask, sbx, at.GetName())
	if in := kube.Str(kube.Slice(got.Object, "spec", "approvers")[0].(map[string]any), "input"); in != "approve" {
		t.Errorf("approver input = %q", in)
	}

	ex, err := a.Start(context.Background(), v1alpha1.Binding{Engine: "tekton", Ref: map[string]string{"pipeline": "verify-mr"}},
		map[string]string{LabelRun: ns + "/" + run, LabelApp: "lw-demo-help-app", "merge_request_iid": "1"})
	if err != nil {
		t.Fatal(err)
	}
	var created unstructured.UnstructuredList
	created.SetGroupVersionKind(PipelineRun.GroupVersion().WithKind("PipelineRunList"))
	c.List(context.Background(), &created, client.InNamespace(sbx), client.MatchingLabels{LabelApp: "lw-demo-help-app"})
	if ex.ID == "" || len(created.Items) != 2 {
		t.Errorf("start = %+v, pipeline runs for the app = %d", ex, len(created.Items))
	}
}

func TestState(t *testing.T) {
	for want, cond := range map[v1alpha1.State][2]string{
		v1alpha1.Succeeded: {"True", "Succeeded"}, v1alpha1.Failed: {"False", "Failed"},
		v1alpha1.Running: {"Unknown", "Running"}, v1alpha1.Pending: {"Unknown", "PipelineRunPending"},
	} {
		u := map[string]any{"status": map[string]any{"conditions": []any{map[string]any{"type": "Succeeded", "status": cond[0], "reason": cond[1]}}}}
		if got := State(u); got != want {
			t.Errorf("%v: %s, want %s", cond, got, want)
		}
	}
}

// onboarded is an app onboarded with the release template, and its resolved workflow.
func onboarded(t *testing.T) []client.Object {
	t.Helper()
	tp, err := onboard.EmbeddedTemplates()
	if err != nil {
		t.Fatal(err)
	}
	app := &v1alpha1.App{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app", Namespace: "eagleeye-apps"},
		Spec: v1alpha1.AppSpec{GitlabPath: "eagleeye-samples/lw-demo-help-app",
			Source: &v1alpha1.AppSource{GitlabProject: "eagleeye-samples/lw-demo-help-app"}}}
	res := onboard.Sync(context.Background(), onboard.Files{
		".eagleeye/app.yaml": "workflow: {template: release}\npromotion: {template: three-envs}\n"}, tp, app)
	if len(res.Errors) > 0 {
		t.Fatal(res.Errors)
	}
	app.Spec.Workflow, app.Spec.PromotionFlow = res.App.Spec.Workflow, res.App.Spec.PromotionFlow
	return []client.Object{app, res.Workflow, res.Flow}
}

func TestStartRun(t *testing.T) {
	ci := "lw-demo-help-app-ci"
	pr := obj(PipelineRun, ci, "lw-demo-help-app-pull-request-x7", map[string]string{
		LabelRun: RunLabel("eagleeye-apps/lw-demo-help-app-mr-3"), LabelApp: "lw-demo-help-app"},
		map[string]any{"spec": map[string]any{"pipelineRef": map[string]any{"name": "pull-request"}},
			"status": map[string]any{"startTime": "2026-10-30T15:00:00Z",
				"conditions": []any{map[string]any{"type": "Succeeded", "status": "Unknown", "reason": "Running"}}}})
	pr.SetAnnotations(map[string]string{AnnotationPullRequest: "3"})
	other := obj(PipelineRun, ci, "lw-demo-help-app-lint-1", map[string]string{
		LabelRun: RunLabel("eagleeye-apps/lw-demo-help-app-mr-4"), LabelApp: "lw-demo-help-app"},
		map[string]any{"spec": map[string]any{"pipelineRef": map[string]any{"name": "lint"}}})
	res := correlate.FromObjects(onboarded(t))
	a := &Adapter{Engine: "tekton", C: kube.Fake([]schema.GroupVersionKind{PipelineRun, ApprovalTask}, pr, other),
		Namespaces: []string{ci}, Resolve: func(context.Context) (*correlate.Resolver, error) { return res, nil }}

	for round := 0; round < 2; round++ { // stable across observations
		objs, err := a.Observe(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var r *v1alpha1.Run
		var ar *v1alpha1.AppRun
		for _, o := range objs {
			switch x := o.(type) {
			case *v1alpha1.Run:
				r = x
			case *v1alpha1.AppRun:
				ar = x
			}
		}
		if r == nil || r.Name != "lw-demo-help-app-mr-3" || r.Spec.Workflow != "lw-demo-help-app-workflow" ||
			r.Status.Trigger.Kind != "change" || len(r.Status.Executions) != 1 {
			t.Fatalf("run = %+v", r)
		}
		steps := map[string]v1alpha1.State{}
		for _, s := range ar.Status.Steps {
			if _, dup := steps[s.Step]; dup {
				t.Fatalf("duplicate step %s", s.Step)
			}
			steps[s.Step] = s.State
		}
		if len(steps) != 5 || steps["Checks"] != v1alpha1.Running || steps["Build"] != v1alpha1.Pending ||
			ar.Status.Change != "lw-demo-help-app-mr-3" || ar.Spec.Run != r.Name {
			t.Fatalf("app run = %+v steps %v", ar, steps)
		}
		if len(objs) != 2 { // the lint pipeline does not start the flow
			t.Fatalf("objects = %d", len(objs))
		}
	}
}

func TestPromotion(t *testing.T) {
	ci := "lw-demo-help-app-ci"
	objs := onboarded(t)
	objs = append(objs,
		&v1alpha1.Run{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app-mr-3", Namespace: "eagleeye-apps"},
			Spec: v1alpha1.RunSpec{Workflow: "lw-demo-help-app-workflow"}},
		&v1alpha1.AppRun{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app-mr-3-lw-demo-help-app", Namespace: "eagleeye-apps"},
			Spec: v1alpha1.AppRunSpec{Run: "lw-demo-help-app-mr-3", App: "lw-demo-help-app"}})
	pr := obj(PipelineRun, ci, "promote-prod-k2x", map[string]string{
		LabelRun: RunLabel("eagleeye-apps/lw-demo-help-app-mr-3"), LabelApp: "lw-demo-help-app",
		LabelPipeline: "promote-prod", LabelRevision: "9c41f7a2d8"},
		map[string]any{"spec": map[string]any{"pipelineRef": map[string]any{"name": "promote-prod"}},
			"status": map[string]any{"conditions": []any{map[string]any{"type": "Succeeded", "status": "Unknown", "reason": "Running"}}}})
	at := obj(ApprovalTask, ci, "promote-prod-k2x-approve-prod", map[string]string{
		"tekton.dev/pipelineRun": "promote-prod-k2x", "tekton.dev/pipelineTask": "approve-prod"},
		map[string]any{"status": map[string]any{"state": "pending"}})
	res := correlate.FromObjects(objs)
	a := &Adapter{Engine: "tekton", C: kube.Fake([]schema.GroupVersionKind{PipelineRun, ApprovalTask}, pr, at),
		Namespaces: []string{ci}, Resolve: func(context.Context) (*correlate.Resolver, error) { return res, nil }}
	out, err := a.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var p *v1alpha1.Promotion
	var g *v1alpha1.Gate
	for _, o := range out {
		switch x := o.(type) {
		case *v1alpha1.Promotion:
			p = x
		case *v1alpha1.Gate:
			g = x
		}
	}
	if p == nil || p.Name != "lw-demo-help-app-9c41f7a-prod" || p.Spec.From != "qa" || p.Spec.To != "prod" ||
		p.Status.State != v1alpha1.Waiting || len(p.Status.Gates) != 2 {
		t.Fatalf("promotion = %+v", p)
	}
	if g == nil || g.Name != "lw-demo-help-app-9c41f7a-prod-prod-approval" || g.Spec.Promotion != p.Name || g.Spec.Kind != "approval" ||
		g.Status.State != v1alpha1.Waiting {
		t.Errorf("gate = %+v", g)
	}
	found := false
	for _, n := range p.Status.Gates {
		found = found || n == g.Name
	}
	if !found {
		t.Errorf("promotion gates %v lack %s", p.Status.Gates, g.Name)
	}
}
