package workflow

import (
	"strings"
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
)

func TestLoadFixtureWorkflow(t *testing.T) {
	wf, err := Load(fixtures.FS, fixtures.Workflow)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(StepNames(wf.Spec.AppSteps), ","),
		"Ticket,Fix,Verify,Approval,Merge,Build,Deploy,Close"; got != want {
		t.Errorf("app steps = %s, want %s", got, want)
	}
}

func TestValidate(t *testing.T) {
	wf := &v1alpha1.Workflow{Spec: v1alpha1.WorkflowSpec{
		Orchestrator: "ao",
		AOWorkflows:  map[string]v1alpha1.AOWorkflow{"start": {Webhook: "start"}},
		AppSteps: []v1alpha1.StepDef{
			{Name: "Fix", Produces: []string{"AgentRun"}},
			{Name: "Fix", Produces: []string{"Nope"}},
			{Name: "Approval", Produces: []string{"Gate"}, AO: &v1alpha1.AORef{Workflow: "merged", Node: "TBD"}},
		},
	}}
	err := Validate(wf)
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{"duplicate step name", `unknown kind "Nope"`,
		"needs its AO approval node", `AO workflow "merged"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}
