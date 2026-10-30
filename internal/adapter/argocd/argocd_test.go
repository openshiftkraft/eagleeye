package argocd

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

const (
	ns   = "eagleeye-fixture-promotion"
	argo = "openshift-gitops"
)

func application(name, rev, health, digest string, history []any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{"destination": map[string]any{"namespace": name + "-ns"}},
		"status": map[string]any{
			"health":  map[string]any{"status": health},
			"sync":    map[string]any{"status": "Synced", "revision": rev},
			"summary": map[string]any{"images": []any{"quay.io/redhat/sidecar@sha256:aaa", "quay.example/lightwell/lw-demo-help-app@" + digest}},
			"history": history,
		}}}
	u.SetGroupVersionKind(Application)
	u.SetNamespace(argo)
	u.SetName(name)
	return u
}

func event(app, reason, at string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{
		"involvedObject": map[string]any{"kind": "Application", "name": app},
		"type":           "Normal", "reason": reason, "message": reason + " " + app, "lastTimestamp": at}}
	u.SetGroupVersionKind(Event)
	u.SetNamespace(argo)
	u.SetName(app + "-" + reason)
	return u
}

// cluster: the promotion variant's EagleEye objects plus Argo CD Applications for dev, qa, prod.
func cluster(t *testing.T) (client.Client, *correlate.Resolver, string) {
	t.Helper()
	f, _ := fixture.New(fixtures.FS, "promotion")
	objs, _ := f.Observe(context.Background())
	wf, _ := workflow.Load(fixtures.FS, fixtures.Workflows["lw-sdlc-opencode"])
	objs = append(objs, wf)
	newDigest := ""
	for _, o := range objs {
		o.SetNamespace(ns)
		if b, ok := o.(*v1alpha1.Build); ok {
			newDigest = b.Status.Images[0].Digest
		}
	}
	h := func(rev, at string) any { return map[string]any{"revision": rev, "deployedAt": at} }
	merge := "9c41f7a2d8e05b6c3a17f4e9d02b8c5a6e1f3d70"
	objs = append(objs,
		application("lw-demo-help-app-dev", merge, "Healthy", newDigest,
			[]any{h("4b9e1d2aa", "2026-10-27T09:00:00Z"), h(merge, "2026-10-29T10:22:00Z")}),
		application("lw-demo-help-app-qa", merge, "Progressing", newDigest,
			[]any{h("4b9e1d2aa", "2026-10-27T09:20:00Z"), h(merge, "2026-10-29T10:52:00Z")}),
		event("lw-demo-help-app-qa", "OperationCompleted", "2026-10-29T10:52:00Z"),
		event("lw-demo-help-app-qa", "OperationStarted", "2026-10-29T10:50:00Z"),
		event("other-app", "OperationStarted", "2026-10-29T10:50:00Z"),
	)
	return kube.Fake([]schema.GroupVersionKind{Application}, objs...), correlate.FromObjects(objs), merge
}

func TestObserve(t *testing.T) {
	c, res, _ := cluster(t)
	a := &Adapter{Engine: "argocd", C: c, Namespace: argo, ArgoURL: "https://argo", ConsoleURL: "https://console",
		Resolve: func(context.Context) (*correlate.Resolver, error) { return res, nil }}
	objs, err := a.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	deps := map[string]*v1alpha1.Deployment{}
	for _, o := range objs {
		d := o.(*v1alpha1.Deployment)
		deps[d.Spec.Environment] = d
	}
	if len(deps) != 2 { // prod has no Application in this cluster
		t.Fatalf("deployments = %v", deps)
	}
	qa := deps["qa"]
	if qa.Name != "lw-demo-help-app-qa" || qa.Status.State != v1alpha1.Running || qa.Status.Identifiers["revision"] != "9c41f7a" {
		t.Errorf("qa = %+v", qa.Status)
	}
	if img := qa.Status.Image; img == nil || img.Ref != "quay.example/lightwell/lw-demo-help-app" || img.SBOM == "" {
		t.Errorf("qa image = %+v (want the app's image and its SBOM)", img)
	}
	if len(qa.Status.History) != 2 || qa.Status.History[0].Revision != "9c41f7a" ||
		qa.Status.History[0].Promotion != "lw-demo-help-app-9c41f7a-qa" || qa.Status.History[0].Change != "lw-demo-help-app-mr-1" ||
		qa.Status.History[0].Run == "" || qa.Status.History[1].Promotion != "lw-demo-help-app-4b9e1d2-qa" {
		t.Errorf("qa history = %+v", qa.Status.History)
	}
	if len(qa.Status.Events) != 2 || qa.Status.Events[0].Reason != "OperationCompleted" {
		t.Errorf("qa events = %+v", qa.Status.Events)
	}
	if deps["dev"].Status.History[0].Build == "" {
		t.Errorf("dev rollout has no build: %+v", deps["dev"].Status.History[0])
	}
}

func TestStartSync(t *testing.T) {
	c, res, merge := cluster(t)
	a := &Adapter{Engine: "argocd", C: c, Namespace: argo, Resolve: func(context.Context) (*correlate.Resolver, error) { return res, nil }}
	if _, err := a.Start(context.Background(), v1alpha1.Binding{Engine: "argocd",
		Ref: map[string]string{"application": "lw-demo-help-app-qa"}}, map[string]string{"revision": merge}); err != nil {
		t.Fatal(err)
	}
	app, _ := kube.Get(context.Background(), c, Application, argo, "lw-demo-help-app-qa")
	if kube.Str(app.Object, "operation", "sync", "revision") != merge || kube.Str(app.Object, "operation", "initiatedBy", "username") != "eagleeye" {
		t.Errorf("operation = %v", app.Object["operation"])
	}
}
