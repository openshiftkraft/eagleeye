package promoter

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

const ns = "eagleeye-fixture-promotion"

func TestObserve(t *testing.T) {
	f, _ := fixture.New(fixtures.FS, "promotion")
	objs, _ := f.Observe(context.Background())
	for _, o := range objs {
		o.SetNamespace(ns)
	}
	cs := func(key, phase string) any { return map[string]any{"key": key, "phase": phase} }
	ps := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"environments": []any{
		map[string]any{"branch": "environment/qa",
			"active":   map[string]any{"dry": map[string]any{"sha": "4b9e1d2aa"}, "commitStatuses": []any{cs("release-identity", "success")}},
			"proposed": map[string]any{"dry": map[string]any{"sha": "9c41f7a2d8"}, "commitStatuses": []any{cs("release-identity", "pending")}},
		}}}}}
	ps.SetGroupVersionKind(PromotionStrategy)
	ps.SetNamespace("gitops")
	ps.SetName("lw-demo-help-app")
	ctp := &unstructured.Unstructured{Object: map[string]any{
		"spec":   map[string]any{"activeBranch": "environment/qa"},
		"status": map[string]any{"pullRequest": map[string]any{"id": "3", "url": "https://gl/mr/3", "state": "open"}}}}
	ctp.SetGroupVersionKind(ChangeTransferPolicy)
	ctp.SetNamespace("gitops")
	ctp.SetName("lw-demo-help-app-qa")
	c := kube.Fake([]schema.GroupVersionKind{PromotionStrategy, ChangeTransferPolicy}, ps, ctp)
	res := correlate.FromObjects(objs)
	a := &Adapter{Engine: "promoter", C: c, Namespace: "gitops", Resolve: func(context.Context) (*correlate.Resolver, error) { return res, nil }}

	out, err := a.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	promos := map[string]*v1alpha1.Promotion{}
	gates := map[string]*v1alpha1.Gate{}
	for _, o := range out {
		switch x := o.(type) {
		case *v1alpha1.Promotion:
			promos[x.Name] = x
		case *v1alpha1.Gate:
			gates[x.Name] = x
		}
	}
	// the same names as the fixture's, so live and stub promotions line up
	done, open := promos["lw-demo-help-app-4b9e1d2-qa"], promos["lw-demo-help-app-9c41f7a-qa"]
	if done == nil || open == nil || len(promos) != 2 {
		t.Fatalf("promotions = %v", promos)
	}
	if done.Status.State != v1alpha1.Succeeded || open.Status.State != v1alpha1.Running ||
		open.Status.Execution.URL != "https://gl/mr/3" || open.Spec.From != "dev" {
		t.Errorf("done %+v open %+v", done.Status, open.Status)
	}
	if len(open.Status.Gates) != 2 { // Same release (promoter) and DEV healthy (argocd) by name
		t.Errorf("open gates = %v", open.Status.Gates)
	}
	g := gates["lw-demo-help-app-9c41f7a-qa-same-release"]
	if g == nil || g.Status.State != v1alpha1.Running || g.Spec.Kind != "identity" || g.Spec.Promotion != open.Name {
		t.Errorf("gate = %+v", g)
	}
	if _, ok := gates["lw-demo-help-app-9c41f7a-qa-dev-healthy"]; ok {
		t.Error("the promoter adapter filled the Argo CD gate")
	}
}
