package tekton

import (
	"os"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	flows "github.com/openshiftkraft/eagleeye/internal/flowsource/tekton"
)

const samples = "../../../samples/flows/issue-to-dev/"

func sampleFlow(t *testing.T) *v1alpha1.Flow {
	t.Helper()
	var pls []unstructured.Unstructured
	for _, f := range []string{"1-issue-to-branch.yaml", "2-build-deploy-dev.yaml"} {
		b, err := os.ReadFile(samples + f)
		if err != nil {
			t.Fatal(err)
		}
		u := unstructured.Unstructured{}
		if err := yaml.Unmarshal(b, &u.Object); err != nil {
			t.Fatal(err)
		}
		u.SetNamespace("team-a")
		pls = append(pls, u)
	}
	return flows.Project(pls, func(string, map[string]any) *flows.TaskInfo { return nil })[0]
}

func obj(kind, name string, labels, ann map[string]string, created string, rest map[string]any) unstructured.Unstructured {
	u := unstructured.Unstructured{Object: rest}
	u.SetAPIVersion("tekton.dev/v1")
	u.SetKind(kind)
	u.SetNamespace("team-a")
	u.SetName(name)
	u.SetLabels(labels)
	u.SetAnnotations(ann)
	u.Object["metadata"].(map[string]any)["creationTimestamp"] = created
	return u
}

func cond(status, reason string) map[string]any {
	return map[string]any{"type": "Succeeded", "status": status, "reason": reason}
}

func child(name, task string) map[string]any {
	return map[string]any{"kind": "TaskRun", "name": name, "pipelineTaskName": task}
}

func TestBridgeJoinsStages(t *testing.T) {
	f := sampleFlow(t)
	stage1 := obj("PipelineRun", "issue-to-branch-abc", map[string]string{labelPipeline: "issue-to-branch"},
		map[string]string{annActor: "jc"}, "2026-11-03T10:00:00Z", map[string]any{
			"spec": map[string]any{"params": []any{map[string]any{"name": "ISSUE_IID", "value": "12"}}},
			"status": map[string]any{"startTime": "2026-11-03T10:00:01Z", "conditions": []any{cond("True", "Succeeded")},
				"childReferences": []any{child("issue-to-branch-abc-create-branch", "create-branch")}},
		})
	stage2 := obj("PipelineRun", "build-deploy-dev-xyz", map[string]string{labelPipeline: "build-deploy-dev"},
		map[string]string{pac + "source-branch": "refs/heads/12-fix-help", pac + "sha": "c0ffee", pac + "sender": "dev1"},
		"2026-11-03T10:05:00Z", map[string]any{
			"status": map[string]any{"startTime": "2026-11-03T10:05:01Z", "conditions": []any{cond("Unknown", "Running")},
				"childReferences": []any{child("build-deploy-dev-xyz-fetch", "fetch"), child("build-deploy-dev-xyz-build", "build")},
				"skippedTasks":    []any{map[string]any{"name": "sync-dev", "reason": "When Expressions evaluated to false"}}},
		})
	other := obj("PipelineRun", "build-deploy-dev-zzz", map[string]string{labelPipeline: "build-deploy-dev"},
		map[string]string{pac + "source-branch": "99-unknown"}, "2026-11-03T10:06:00Z", map[string]any{})
	unrelated := obj("PipelineRun", "other-1", map[string]string{labelPipeline: "not-a-flow"}, nil, "2026-11-03T10:00:00Z", map[string]any{})

	record := `[{"role":"ticket","title":"Fix help","url":"https://gl/i/12","ids":{"issue":"g/app#12"}},
	            {"role":"branch","title":"12-fix-help","url":"https://gl/b","ids":{"branch":"12-fix-help","sha":"a1b2"}}]`
	trs := map[string]*unstructured.Unstructured{}
	for _, tr := range []unstructured.Unstructured{
		obj("TaskRun", "issue-to-branch-abc-create-branch", nil, map[string]string{annResults: "team-a/results/u1/records/u2"},
			"2026-11-03T10:00:01Z", map[string]any{"status": map[string]any{"conditions": []any{cond("True", "Succeeded")},
				"results": []any{map[string]any{"name": "BRANCH", "value": "12-fix-help"}, map[string]any{"name": "EAGLEEYE_RECORD", "value": record}}}}),
		obj("TaskRun", "build-deploy-dev-xyz-fetch", nil, nil, "2026-11-03T10:05:01Z", map[string]any{
			"spec":   map[string]any{"params": []any{map[string]any{"name": "URL", "value": "https://gl/app.git"}}},
			"status": map[string]any{"conditions": []any{cond("True", "Succeeded")}, "results": []any{map[string]any{"name": "COMMIT", "value": "c0ffee"}}}}),
		obj("TaskRun", "build-deploy-dev-xyz-build", nil, nil, "2026-11-03T10:06:01Z", map[string]any{
			"status": map[string]any{"conditions": []any{cond("Unknown", "Running")}}}),
	} {
		tr := tr
		trs[tr.GetName()] = &tr
	}

	runs, steps := Bridge(Input{Flows: []*v1alpha1.Flow{f}, ConsoleURL: "https://console",
		PipelineRuns: []unstructured.Unstructured{stage2, unrelated, other, stage1}, TaskRuns: trs})

	if len(runs) != 2 {
		t.Fatalf("runs = %d", len(runs))
	}
	r := runs[0]
	if r.Name != "issue-to-branch-abc" || r.Spec.Flow != "issue-to-dev" || r.Spec.Inputs["ISSUE_IID"] != "12" ||
		r.Spec.Actor == nil || r.Spec.Actor.Who != "jc" || r.Spec.Conductor.URL != "https://console/k8s/ns/team-a/tekton.dev~v1~PipelineRun/issue-to-branch-abc" {
		t.Errorf("run = %+v", r.Spec)
	}
	if len(r.Status.Executions) != 2 || r.Status.State != v1alpha1.Running || r.Status.IDs["branch"] != "12-fix-help" ||
		r.Status.IDs["issue"] != "g/app#12" {
		t.Errorf("run status = %+v", r.Status)
	}
	if runs[1].Name != "build-deploy-dev-zzz" || runs[1].Spec.Actor != nil {
		t.Errorf("unjoined run = %s %+v", runs[1].Name, runs[1].Spec)
	}

	byName := map[string]*v1alpha1.StepRun{}
	for _, s := range steps {
		byName[s.Name] = s
	}
	cb := byName["issue-to-branch-abc-create-branch"]
	if cb == nil || cb.Spec.Run != "issue-to-branch-abc" || cb.Spec.Step != "create-branch" || cb.Spec.Phase != "plan" ||
		cb.Status.State != v1alpha1.Succeeded || len(cb.Status.Records) != 2 || cb.Status.Records[0].Role != "ticket" ||
		cb.Status.Archive == nil || cb.Labels[v1alpha1.LabelRun] != "issue-to-branch-abc" {
		t.Fatalf("create-branch = %+v", cb)
	}
	fetch := byName["build-deploy-dev-xyz-fetch"]
	if fetch.Spec.Run != "issue-to-branch-abc" || fetch.Status.IDs["sha"] != "c0ffee" || fetch.Spec.Inputs["URL"] == "" ||
		len(fetch.Status.Records) != 1 || fetch.Status.Records[0].Role != "commit" {
		t.Errorf("fetch = %+v", fetch)
	}
	if b := byName["build-deploy-dev-xyz-build"]; b.Status.State != v1alpha1.Running {
		t.Errorf("build = %+v", b.Status)
	}
	push := byName["issue-to-branch-abc-push"]
	if push == nil || push.Status.State != v1alpha1.Succeeded || len(push.Status.Links) != 1 || push.Status.Links[0].URL != "https://gl/b" ||
		push.Status.Records[0].Actor.Who != "dev1" {
		t.Errorf("push = %+v", push)
	}
	if s := byName["build-deploy-dev-xyz-sync-dev"]; s == nil || s.Status.State != v1alpha1.Skipped || s.Spec.Step != "sync-dev" {
		t.Errorf("skipped = %+v", s)
	}
}

func TestBridgeJoinsRecordedRun(t *testing.T) {
	f := sampleFlow(t)
	old := v1alpha1.Run{Spec: v1alpha1.RunSpec{Flow: "issue-to-dev", Inputs: map[string]string{"ISSUE_IID": "7"}}}
	old.Name = "issue-to-branch-old"
	old.Status.IDs = map[string]string{"branch": "7-x"}
	old.Status.Executions = []v1alpha1.Execution{{Engine: "tekton", ID: "team-a/issue-to-branch-old", State: v1alpha1.Succeeded}}
	pr := obj("PipelineRun", "build-deploy-dev-1", map[string]string{labelPipeline: "build-deploy-dev"}, nil,
		"2026-11-03T11:00:00Z", map[string]any{"spec": map[string]any{"params": []any{map[string]any{"name": "BRANCH", "value": "7-x"}}},
			"status": map[string]any{"conditions": []any{cond("False", "Failed")}}})
	runs, _ := Bridge(Input{Flows: []*v1alpha1.Flow{f}, PipelineRuns: []unstructured.Unstructured{pr}, Runs: []v1alpha1.Run{old}})
	if len(runs) != 1 || runs[0].Name != "issue-to-branch-old" || len(runs[0].Status.Executions) != 2 ||
		runs[0].Status.State != v1alpha1.Failed || runs[0].Spec.Inputs["ISSUE_IID"] != "7" {
		t.Errorf("runs = %+v", runs)
	}
}

func TestBridgeWaiting(t *testing.T) {
	f := sampleFlow(t)
	pr := obj("PipelineRun", "issue-to-branch-w", map[string]string{labelPipeline: "issue-to-branch"}, nil, "2026-11-03T12:00:00Z",
		map[string]any{"status": map[string]any{"conditions": []any{cond("True", "Succeeded")}, "completionTime": "2026-11-03T12:01:00Z"}})
	runs, steps := Bridge(Input{Flows: []*v1alpha1.Flow{f}, PipelineRuns: []unstructured.Unstructured{pr}})
	if len(steps) != 1 || steps[0].Name != "issue-to-branch-w-push" || steps[0].Status.State != v1alpha1.Waiting ||
		steps[0].Status.StartedAt == nil || runs[0].Status.State != v1alpha1.Waiting {
		t.Errorf("steps = %+v, run %s", steps, runs[0].Status.State)
	}
}
