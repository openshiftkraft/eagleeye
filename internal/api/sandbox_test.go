package api

import (
	"context"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/openshell"
)

type fakeSandboxes map[string]*openshell.Sandbox

func (f fakeSandboxes) Sandbox(_ context.Context, ns, key string) (*openshell.Sandbox, error) {
	return f[ns+"/"+key], nil
}

func sandboxFixture(state v1alpha1.State) (client.Client, time.Time) {
	ns := "build-t1"
	started := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	flow := &v1alpha1.Flow{ObjectMeta: metav1.ObjectMeta{Name: "adapt", Namespace: ns}, Spec: v1alpha1.FlowSpec{
		Stages: []v1alpha1.FlowStage{{Stage: 1, Pipeline: "adapt-plan", Sandbox: "${run-id}",
			Resume: map[string]string{"resume": "true"}}}}}
	run := &v1alpha1.Run{ObjectMeta: metav1.ObjectMeta{Name: "adapt-x", Namespace: ns},
		Spec: v1alpha1.RunSpec{Flow: "adapt", Inputs: map[string]string{"run-id": "i1-apply-61", "mode": "apply"},
			Conductor: &v1alpha1.ConductorRef{Kind: "tekton", Ref: ns + "/adapt-apply-hz8bp"}},
		Status: v1alpha1.RunStatus{Status: v1alpha1.Status{State: state, StartedAt: &metav1.Time{Time: started}}}}
	return fake.NewClientBuilder().WithScheme(decode.Scheme).WithRESTMapper(decode.Mapper()).
		WithObjects(flow, run).WithStatusSubresource(run).Build(), started
}

// A run's sandbox: its rules waiting for people, those approved since it started, and whether it
// can be continued.
func TestRunSandbox(t *testing.T) {
	c, started := sandboxFixture(v1alpha1.Failed)
	sb := fakeSandboxes{"build-t1/i1-apply-61": {Name: "adapt-i1-apply-61", Rules: []openshell.Rule{
		{Name: "maven", Status: "pending"},
		{Name: "npm", Status: "approved", DecidedAt: started.Add(time.Minute)},
		{Name: "old", Status: "approved", DecidedAt: started.Add(-time.Hour)},
		{Name: "github", Status: "rejected", DecidedAt: started.Add(time.Minute)},
	}}}
	v, err := RunSandbox(context.Background(), c, sb, "build-t1", "adapt-x")
	if err != nil || v.Sandbox == nil || v.Pending != 1 || v.Approved != 2 || v.Resumable {
		t.Fatalf("a rule waits for a person: not resumable yet: %+v %v", v, err)
	}
	decided := fakeSandboxes{"build-t1/i1-apply-61": {Name: "adapt-i1-apply-61", Rules: []openshell.Rule{
		{Name: "npm", Status: "approved", DecidedAt: started.Add(time.Minute)}}}}
	if v, _ := RunSandbox(context.Background(), c, decided, "build-t1", "adapt-x"); !v.Resumable {
		t.Errorf("a failed run with an approved rule is resumable: %+v", v)
	}
	ok, _ := sandboxFixture(v1alpha1.Succeeded)
	if v, _ := RunSandbox(context.Background(), ok, decided, "build-t1", "adapt-x"); v.Resumable {
		t.Errorf("a run that succeeded, its rule approved while it ran, is not resumable: %+v", v)
	}
	if v, err := RunSandbox(context.Background(), c, fakeSandboxes{}, "build-t1", "adapt-x"); err != nil || v.Sandbox != nil {
		t.Fatalf("no sandbox: %+v %v", v, err)
	}
	running, _ := sandboxFixture(v1alpha1.Running)
	if v, _ := RunSandbox(context.Background(), running, sb, "build-t1", "adapt-x"); v.Resumable {
		t.Fatal("a running run is not resumable")
	}
}

// Resuming a run: a new run of its pipeline as the caller, its params with the flow's resume
// params set, its spec otherwise kept (service account...), its own labels but not Tekton's.
func TestResumeRun(t *testing.T) {
	rd, _ := sandboxFixture(v1alpha1.Failed)
	gvk := schema.GroupVersionKind{Group: "tekton.dev", Version: "v1", Kind: "PipelineRun"}
	m := meta.NewDefaultRESTMapper(nil)
	m.Add(gvk, meta.RESTScopeNamespace)
	m.Add(schema.GroupVersionKind{Group: "authentication.k8s.io", Version: "v1", Kind: "SelfSubjectReview"}, meta.RESTScopeRoot)
	old := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "tekton.dev/v1", "kind": "PipelineRun",
		"metadata": map[string]any{"name": "adapt-apply-hz8bp", "namespace": "build-t1",
			"labels": map[string]any{"triggers.tekton.dev/eventlistener": "el", "tekton.dev/pipeline": "adapt-plan", "lightwell.guid": "t1"}},
		"spec": map[string]any{"pipelineRef": map[string]any{"name": "adapt-plan"},
			"taskRunTemplate": map[string]any{"serviceAccountName": "pipeline"},
			"params":          []any{map[string]any{"name": "run-id", "value": "i1-apply-61"}, map[string]any{"name": "mode", "value": "apply"}}}}}
	w := fake.NewClientBuilder().WithRESTMapper(m).WithObjects(old).Build()

	out, err := ResumeRun(context.Background(), rd, w, "build-t1", "adapt-x")
	if err != nil {
		t.Fatal(err)
	}
	var prs unstructured.UnstructuredList
	prs.SetGroupVersionKind(gvk.GroupVersion().WithKind("PipelineRunList"))
	if err := w.List(context.Background(), &prs); err != nil || len(prs.Items) != 2 {
		t.Fatalf("runs: %d %v (%v)", len(prs.Items), err, out)
	}
	var pr unstructured.Unstructured
	for _, x := range prs.Items {
		if x.GetName() != "adapt-apply-hz8bp" {
			pr = x
		}
	}
	params, _, _ := unstructured.NestedSlice(pr.Object, "spec", "params")
	got := map[string]any{}
	for _, p := range params {
		got[p.(map[string]any)["name"].(string)] = p.(map[string]any)["value"]
	}
	if got["run-id"] != "i1-apply-61" || got["mode"] != "apply" || got["resume"] != "true" || len(got) != 3 {
		t.Errorf("params = %v", got)
	}
	if sa, _, _ := unstructured.NestedString(pr.Object, "spec", "taskRunTemplate", "serviceAccountName"); sa != "pipeline" {
		t.Errorf("service account = %q", sa)
	}
	l := pr.GetLabels()
	if l["lightwell.guid"] != "t1" || l["tekton.dev/pipeline"] != "" || l["triggers.tekton.dev/eventlistener"] != "" {
		t.Errorf("labels = %v", l)
	}
	if pr.GetAnnotations()["eagleeye.io/resumes"] != "adapt-apply-hz8bp" {
		t.Errorf("annotations = %v", pr.GetAnnotations())
	}

	running, _ := sandboxFixture(v1alpha1.Running)
	if _, err := ResumeRun(context.Background(), running, w, "build-t1", "adapt-x"); err == nil {
		t.Error("a running run was resumed")
	}
}
