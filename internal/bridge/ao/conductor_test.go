package ao

import (
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Two apps: a (auto, merged by AO, then built) and b (needs a person to merge). Shapes as AO 2026.8
// returns them; per-node iteration results are only kept for the iterations a node ran in.
func TestConduct(t *testing.T) {
	cfg, err := ParseFlowConfig(`
project: p
namespace: ns
credentials: c
name: remediation
stages:
  - workflow: Start
  - workflow: Merged
    waitsFor: Merge
    joinsOn: [gitlab_path, merge_request_iid]
items: {node: loop, key: gitlab_path, match: [gitlab_path, child_incident]}
phases: "plan: prepare; change: impact; merge: merge_auto, mr_ready; build: poll"
roles: "impact: change; merge_auto: merge; poll: build"
actors: "impact: impact-analyzer"
failed: [iteration_outcome=failed]
waiting: [mr_ready]
ids: {merge_request_iid: mr, child_incident: incident, cve_id: cve}
inputs: [cve_id, gitlab_token]
links: {merge_request_url: mr}
`)
	if err != nil {
		t.Fatal(err)
	}
	start := &WorkflowDef{
		Nodes: []Node{
			{ID: "prepare", Name: "Prepare", Type: "aap_job_template"},
			{ID: "loop", Name: "Each app", Type: "loop", Parameters: map[string]any{"items": "${prepare.artifacts.apps}"}},
			{ID: "impact", Name: "Impact Analyzer", Type: "aap_job_template", Parameters: map[string]any{"job_template_name": "Impact"}},
			{ID: "auto", Name: "Auto-approve?", Type: "condition", Parameters: map[string]any{"condition": "${loop.item.approval} == \"auto_approve\""}},
			{ID: "merge_auto", Name: "Merge", Type: "aap_job_template"},
			{ID: "mr_ready", Name: "MR ready", Type: "aap_job_template"},
		},
		Edges: []Edge{{From: "trigger", To: "prepare"}, {From: "prepare", To: "loop"}, {From: "loop", To: "impact", FromPort: "iterate"},
			{From: "impact", To: "auto"}, {From: "auto", To: "merge_auto", FromPort: "true"}, {From: "auto", To: "mr_ready", FromPort: "false"}},
		Triggers: []Node{{ID: "trigger", Type: "eda_trigger"}},
	}
	merged := &WorkflowDef{Nodes: []Node{{ID: "poll", Name: "Poll build", Type: "aap_job_template"}}}
	o := &Observation{
		Workflows: map[string]*Workflow{"Start": {ID: "w1", Name: "Start", Def: start}, "Merged": {ID: "w2", Name: "Merged", Def: merged}},
		Executions: []Execution{
			{ID: "e2-merged", WorkflowID: "w2", WorkflowName: "Merged", Status: "completed", CreatedAt: "2026-11-19T10:10:00Z",
				InputData: map[string]any{"gitlab_path": "g/a", "merge_request_iid": "7", "gitlab_token": "x"}},
			{ID: "e1-start", WorkflowID: "w1", WorkflowName: "Start", Status: "completed", CreatedAt: "2026-11-19T10:00:00Z",
				InputData: map[string]any{"cve_id": "CVE-1", "gitlab_token": "x"}},
		},
		Activities: map[string][]Activity{
			"e1-start": {
				{Name: "prepare", Status: "completed", Output: map[string]any{"artifacts": map[string]any{"apps": []any{
					map[string]any{"gitlab_path": "g/a", "approval": "auto_approve", "child_incident": "INC1"},
					map[string]any{"gitlab_path": "g/b", "approval": "needs_approval", "child_incident": "INC2"},
				}}}},
				{Name: "loop", Status: "completed", Output: map[string]any{"iteration_count": float64(2), "iteration_results": map[string]any{
					"impact.status":    []any{"completed", "completed"},
					"impact.artifacts": []any{map[string]any{"gitlab_path": "g/a", "merge_request_iid": "7", "merge_request_url": "https://gl/a/-/merge_requests/7"}, map[string]any{"gitlab_path": "g/b", "merge_request_iid": "3"}},
					// ran for one app only: matched by child_incident, not by position
					"mr_ready.status":       []any{"completed"},
					"mr_ready.artifacts":    []any{map[string]any{"child_incident": "INC2"}},
					"merge_auto.status":     []any{"completed"},
					"merge_auto.artifacts":  []any{map[string]any{"merge_request_iid": "7", "gitlab_path": "g/a"}},
					"merge_auto.job_url":    []any{"https://aap/jobs/9"},
					"merge_auto.job_status": []any{"successful"},
					"impact.job_status":     []any{"successful", "successful"},
					"auto.evaluated_result": []any{true, false},
					"auto.status":           []any{"completed", "completed"},
				}}},
				{Name: "impact", Status: "completed"}, {Name: "merge_auto", Status: "completed"},
			},
			"e2-merged": {{Name: "poll", Status: "completed", Output: map[string]any{"artifacts": map[string]any{"status": "Succeeded"}}}},
		},
	}
	f := ProjectFlow(cfg, o, "https://ao")
	byStep := map[string]v1alpha1.FlowStepDef{}
	for _, s := range f.Spec.Steps {
		byStep[s.ID] = s
	}
	if w := byStep["merge"]; len(f.Spec.Stages) != 2 || w.Wait == nil || w.Stage != 2 {
		t.Fatalf("flow stages/wait: %+v", f.Spec)
	}
	if d := byStep["merge_auto"]; len(d.Matrix) != 1 || d.After[0].Label != "yes" || d.Phase != "merge" {
		t.Fatalf("merge_auto def: %+v", d)
	}
	if d := byStep["prepare"]; len(d.After) != 0 || len(d.Matrix) != 0 {
		t.Fatalf("prepare def (trigger edge dropped, outside loop): %+v", d)
	}

	objs := Conduct(cfg, o, "https://ao")
	var run *v1alpha1.Run
	steps := map[string]*v1alpha1.StepRun{}
	for _, x := range objs {
		switch v := x.(type) {
		case *v1alpha1.Run:
			run = v
		case *v1alpha1.StepRun:
			steps[v.Name] = v
		}
	}
	if run == nil || run.Name != "ao-e1start" || run.Spec.Inputs["cve_id"] != "CVE-1" || run.Spec.Inputs["gitlab_token"] != "" {
		t.Fatalf("run: %+v", run)
	}
	if run.Status.State != v1alpha1.Waiting || len(run.Status.Executions) != 2 {
		t.Fatalf("run state %s (%s), executions %d", run.Status.State, run.Status.Reason, len(run.Status.Executions))
	}
	want := map[string]v1alpha1.State{
		"ao-e1start-impact-a": v1alpha1.Succeeded, "ao-e1start-impact-b": v1alpha1.Succeeded,
		"ao-e1start-merge-auto-a": v1alpha1.Succeeded, "ao-e1start-merge-auto-b": v1alpha1.Skipped,
		"ao-e1start-mr-ready-a": v1alpha1.Skipped, "ao-e1start-mr-ready-b": v1alpha1.Succeeded,
		"ao-e2merged-poll-a": v1alpha1.Succeeded,
	}
	for name, st := range want {
		s := steps[name]
		if s == nil {
			t.Fatalf("missing %s; have %v", name, keys(steps))
		}
		if s.Status.State != st {
			t.Errorf("%s: %s, want %s", name, s.Status.State, st)
		}
	}
	if s := steps["ao-e2merged-poll-a"]; s.Spec.Run != "ao-e1start" || s.Spec.Inputs[InputItem] != "g/a" {
		t.Errorf("merged stage not joined to app a: %+v", s.Spec)
	}
	imp := steps["ao-e1start-impact-a"]
	if len(imp.Status.Records) != 1 || imp.Status.Records[0].URL != "https://gl/a/-/merge_requests/7" || imp.Status.Records[0].Actor.Who != "impact-analyzer" {
		t.Errorf("impact record: %+v", imp.Status.Records)
	}
	if steps["ao-e1start-merge-auto-a"].Status.Links[0].Kind != "aap-job" {
		t.Errorf("merge job link: %+v", steps["ao-e1start-merge-auto-a"].Status.Links)
	}
}

func keys(m map[string]*v1alpha1.StepRun) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
