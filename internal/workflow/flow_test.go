package workflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// The sample templates users start from validate, with no warning.
func TestSamples(t *testing.T) {
	files, _ := filepath.Glob("../../samples/workflows/*.yaml")
	if len(files) == 0 {
		t.Fatal("no samples")
	}
	for _, f := range files {
		wf, err := Load(os.DirFS(filepath.Dir(f)), filepath.Base(f))
		if err != nil {
			t.Fatal(err)
		}
		errs, warns := CheckFlow(&wf.Spec)
		if len(errs) > 0 || len(warns) > 0 {
			t.Errorf("%s: errors %v, warnings %v", f, errs, warns)
		}
	}
}

func TestCheckFlowRefuses(t *testing.T) {
	sp := &v1alpha1.WorkflowSpec{
		Engines: map[string]v1alpha1.EngineSpec{"gl": {Type: "gitlab-ci"}, "tk": {Type: "tekton"}, "tpa": {Type: "tpa"}},
		Start:   "a",
		Steps: []v1alpha1.FlowStep{
			{ID: "a", Name: "A", Observe: &v1alpha1.Observe{Engine: "gl", Object: "pod"},
				Next: []v1alpha1.Transition{{To: "b"}, {To: "nowhere"}}},
			{ID: "b", Name: "B", Run: &v1alpha1.Binding{Engine: "tk", Ref: map[string]string{"job": "x"}},
				State: &v1alpha1.StateRules{Done: "obj.status ==="}},
			{ID: "b", Name: "", Gate: &v1alpha1.FlowGate{Kind: "vote", Binding: v1alpha1.Binding{Engine: "tpa"}}},
			{ID: "lonely", Name: "Lonely"},
		},
	}
	errs, warns := CheckFlow(sp)
	msg := ""
	for _, e := range errs {
		msg += e.Error() + "\n"
	}
	for _, want := range []string{
		`reads issue, branch, commit, mergeRequest, pipeline, job, release, tag, not "pod"`,
		`next[1]: no step "nowhere"`,
		"2 transitions without when",
		`takes ref keys pipeline, task, namespace, approvalTask, not job`,
		"state.done: ERROR",
		`duplicate id "b"`,
		"name is empty",
		`kind "vote"`,
		`engine "tpa" (tpa) holds no gates`,
		"(lonely): says nothing about where it happens",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("errors lack %q:\n%s", want, msg)
		}
	}
	if len(warns) != 1 || !strings.Contains(warns[0], `"lonely" is never reached`) {
		t.Errorf("warnings = %v", warns)
	}
}
