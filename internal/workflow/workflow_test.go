package workflow

import (
	"strings"
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
)

func TestLoadFixtureWorkflows(t *testing.T) {
	for name, file := range fixtures.Workflows {
		wf, err := Load(fixtures.FS, file)
		if err != nil {
			t.Fatal(err)
		}
		if wf.Name != name {
			t.Errorf("%s holds workflow %s", file, wf.Name)
		}
		if got, want := strings.Join(StepNames(wf.Spec.AppSteps), ","),
			"Ticket,Fix,Verify,Approval,Merge,Build,Deploy,Close"; got != want {
			t.Errorf("%s app steps = %s, want %s", name, got, want)
		}
	}
}

func TestValidate(t *testing.T) {
	wf := &v1alpha1.Workflow{Spec: v1alpha1.WorkflowSpec{
		Engines: map[string]v1alpha1.EngineSpec{
			"ao":     {Type: "ao"},
			"argocd": {Type: "argocd"},
			"intake": {Type: "events"},
			"odd":    {Type: "jenkins"},
		},
		Conductor: "intake",
		Flows:     map[string]v1alpha1.Binding{"start": {Engine: "ao", Ref: map[string]string{"pipeline": "x"}}},
		AppSteps: []v1alpha1.StepDef{
			{Name: "Fix", Produces: []string{"AgentRun"}, Run: &v1alpha1.Binding{Engine: "ao"}},
			{Name: "Fix", Produces: []string{"Nope"}},
			{Name: "Approval", Produces: []string{"Gate"}},
			{Name: "Verify", Produces: []string{"Check"}, Run: &v1alpha1.Binding{Engine: "tekton"}},
			{Name: "Deploy", Produces: []string{"Deployment"}, Gate: &v1alpha1.Binding{Engine: "odd"}},
		},
	}}
	err := Validate(wf)
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{
		`conductor "intake" (events) cannot start`,
		`flows.start: engine "ao" (ao) takes ref keys workflow, node, jobTemplate, not pipeline`,
		"duplicate step name",
		`unknown kind "Nope"`,
		"a Gate step needs a gate binding",
		`engine "tekton" is not declared`,
		`engine "odd" has unknown type "jenkins"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}
