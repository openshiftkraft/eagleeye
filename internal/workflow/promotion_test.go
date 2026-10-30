package workflow

import (
	"strings"
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func b(engine string, ref ...string) v1alpha1.Binding {
	r := map[string]string{}
	for i := 0; i+1 < len(ref); i += 2 {
		r[ref[i]] = ref[i+1]
	}
	return v1alpha1.Binding{Engine: engine, Ref: r}
}

func flow() *v1alpha1.PromotionFlow {
	return &v1alpha1.PromotionFlow{Spec: v1alpha1.PromotionFlowSpec{
		Engines: map[string]v1alpha1.EngineSpec{
			"argocd": {Type: "argocd"}, "promoter": {Type: "gitops-promoter"}, "gitlab": {Type: "gitlab-ci"},
			"ao": {Type: "ao"},
		},
		Environments: []v1alpha1.EnvironmentDef{
			{Name: "dev", Deploy: b("argocd", "application", "{{app}}-dev")},
			{Name: "qa", Deploy: b("argocd", "application", "{{app}}-qa")},
			{Name: "prod-eu", Deploy: b("argocd", "application", "{{app}}-prod-eu")},
			{Name: "prod-us", Deploy: b("argocd", "application", "{{app}}-prod-us")},
		},
		Promotions: []v1alpha1.PromotionDef{
			{From: "dev", To: "qa", By: b("promoter", "promotionStrategy", "{{app}}"),
				Gates: []v1alpha1.GateDef{{Name: "Provenance", Kind: "check", Source: b("promoter", "key", "provenance")}}},
			{From: "qa", To: "prod-eu", By: b("gitlab", "job", "promote-eu"),
				Gates: []v1alpha1.GateDef{{Name: "Change approval", Kind: "approval", Source: b("ao", "node", "await_prod")}}},
			{From: "qa", To: "prod-us", By: b("gitlab", "job", "promote-us")},
		},
	}}
}

func TestValidateFlowFanOut(t *testing.T) {
	pf := flow()
	if err := ValidateFlow(pf); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(Order(pf), ","); got != "dev,qa,prod-eu,prod-us" {
		t.Errorf("order = %s", got)
	}
	r := Render(pf.Spec.Environments[1].Deploy, map[string]string{"app": "lw-demo-help-app"})
	if r.Ref["application"] != "lw-demo-help-app-qa" {
		t.Errorf("rendered = %v", r.Ref)
	}
}

func TestValidateFlowRefuses(t *testing.T) {
	pf := flow()
	pf.Spec.Promotions = append(pf.Spec.Promotions,
		v1alpha1.PromotionDef{From: "prod-eu", To: "dev", By: b("gitlab", "job", "back")},
		v1alpha1.PromotionDef{From: "qa", To: "staging", By: b("gitlab", "job", "x")},
		v1alpha1.PromotionDef{From: "dev", To: "qa", By: b("promoter", "promotionStrategy", "{{team}}"),
			Gates: []v1alpha1.GateDef{
				{Name: "Soak", Kind: "soak", Source: b("ao", "node", "x")},
				{Name: "Healthy", Kind: "health", Source: b("argocd", "application", "{{app}}-dev")},
				{Name: "Ghost", Kind: "check", Source: b("jenkins", "job", "x")},
			}},
	)
	pf.Spec.Environments[0].Deploy = b("gitlab", "environment", "dev")
	err := ValidateFlow(pf)
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{
		"promotions loop through",
		"from and to must be declared environments",
		"unknown template {{team}}",
		`kind "soak" is not one of`,
		`engine "jenkins" is not declared`,
		`does not report deployments`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}
