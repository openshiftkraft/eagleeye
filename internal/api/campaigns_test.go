package api

import (
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func TestFlowPhase(t *testing.T) {
	f := &v1alpha1.Flow{Spec: v1alpha1.FlowSpec{Steps: []v1alpha1.FlowStepDef{
		{ID: "plan", Name: "Plan", Role: "ticket", Delegates: &v1alpha1.Delegation{Tool: "claude-code"}},
		{ID: "approve", Name: "Approve plan", Delegates: &v1alpha1.Delegation{Tool: "ao"}},
		{ID: "code", Name: "Fix", Role: "change", Delegates: &v1alpha1.Delegation{Tool: "claude-code"}},
		{ID: "checks", Name: "MR checks"},
		{ID: "merge", Name: "Merge", Role: "merge"},
	}}}
	step := func(st v1alpha1.State) *v1alpha1.StepRun {
		s := &v1alpha1.StepRun{}
		s.Status.State = st
		return s
	}
	cases := []struct {
		steps map[string]*v1alpha1.StepRun
		want  string
	}{
		{map[string]*v1alpha1.StepRun{"plan": step(v1alpha1.Running)}, "planning"},
		{map[string]*v1alpha1.StepRun{"plan": step(v1alpha1.Succeeded), "approve": step(v1alpha1.Running)}, "plan-review"},
		{map[string]*v1alpha1.StepRun{"plan": step(v1alpha1.Succeeded), "approve": step(v1alpha1.Succeeded), "code": step(v1alpha1.Running)}, "coding"},
		{map[string]*v1alpha1.StepRun{"plan": step(v1alpha1.Succeeded), "approve": step(v1alpha1.Succeeded), "code": step(v1alpha1.Succeeded),
			"checks": step(v1alpha1.Running)}, "checks"},
		{map[string]*v1alpha1.StepRun{"plan": step(v1alpha1.Succeeded), "approve": step(v1alpha1.Succeeded), "code": step(v1alpha1.Succeeded),
			"checks": step(v1alpha1.Succeeded), "merge": step(v1alpha1.Running)}, "review"},
		{map[string]*v1alpha1.StepRun{"plan": step(v1alpha1.Succeeded), "approve": step(v1alpha1.Succeeded), "code": step(v1alpha1.Succeeded),
			"checks": step(v1alpha1.Succeeded), "merge": step(v1alpha1.Skipped)}, "needs-person"},
		{map[string]*v1alpha1.StepRun{"plan": step(v1alpha1.Failed)}, "failed"},
	}
	for _, c := range cases {
		if got, _ := flowPhase(f, c.steps, nil); got != c.want {
			t.Errorf("phase = %s, want %s", got, c.want)
		}
	}
	if !versionBelow("4.22.1", "4.22.3") || versionBelow("4.22.3", "4.22.3") || versionBelow("4.23.0", "4.22.3") {
		t.Error("versionBelow")
	}
}
