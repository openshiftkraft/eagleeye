package promoter

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

func obj(m map[string]any) unstructured.Unstructured { return unstructured.Unstructured{Object: m} }

func TestProject(t *testing.T) {
	ps := map[string]any{
		"metadata": map[string]any{"name": "shop", "namespace": "shop-gitops"},
		"spec": map[string]any{
			"activeCommitStatuses":   []any{map[string]any{"key": "argocd-health"}, map[string]any{"key": "smoke-tests"}},
			"proposedCommitStatuses": []any{map[string]any{"key": "provenance"}},
			"environments": []any{
				map[string]any{"branch": "environment/dev", "autoMerge": true},
				map[string]any{"branch": "environment/qa", "proposedCommitStatuses": []any{map[string]any{"key": "release-identity"}}},
				map[string]any{"branch": "environment/prod"},
			},
		},
	}
	statuses := []unstructured.Unstructured{obj(map[string]any{
		"metadata": map[string]any{"name": "shop", "namespace": "shop-gitops"},
		"spec": map[string]any{"promotionStrategyRef": map[string]any{"name": "shop"},
			"applicationSelector": map[string]any{"matchLabels": map[string]any{"strategy": "shop"}}},
	})}
	app := func(name, branch string, labels map[string]any) unstructured.Unstructured {
		return obj(map[string]any{"metadata": map[string]any{"name": name, "namespace": "openshift-gitops", "labels": labels},
			"spec": map[string]any{"source": map[string]any{"targetRevision": branch}}})
	}
	apps := []unstructured.Unstructured{
		app("shop-dev", "environment/dev", map[string]any{"strategy": "shop"}),
		app("shop-qa", "environment/qa", map[string]any{"strategy": "shop"}),
		app("other-prod", "environment/prod", map[string]any{"strategy": "other"}), // another strategy's app
	}
	pf := Project(ps, statuses, apps)

	if got := workflow.Order(pf); len(got) != 3 || got[0] != "dev" || got[1] != "qa" || got[2] != "prod" {
		t.Fatalf("order = %v", got)
	}
	if d := pf.Spec.Environments[0].Deploy; d.Engine != EngineArgoCD || d.Ref["application"] != "shop-dev" {
		t.Errorf("dev deploy = %+v", d)
	}
	if d := pf.Spec.Environments[2].Deploy; d.Engine != "" {
		t.Errorf("prod deploy = %+v, want none (the app is another strategy's)", d)
	}
	hops := pf.Spec.Promotions
	if hops[0].From != "" || len(hops[0].Gates) != 1 || hops[0].Gates[0].Name != "provenance" {
		t.Errorf("hop into dev = %+v", hops[0])
	}
	var names []string
	for _, g := range hops[1].Gates {
		names = append(names, g.Kind+":"+g.Name)
	}
	want := []string{"check:provenance", "check:release-identity", "health:argocd-health", "health:smoke-tests"}
	if len(names) != len(want) {
		t.Fatalf("qa gates = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("qa gates = %v, want %v", names, want)
		}
	}
	if hops[1].Gates[2].Source.Ref["environment"] != "dev" {
		t.Errorf("health gate holds on %q, want dev", hops[1].Gates[2].Source.Ref["environment"])
	}
}
