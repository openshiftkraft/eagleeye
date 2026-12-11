package tekton

import (
	"os"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func load(t *testing.T, ns string, files ...string) []unstructured.Unstructured {
	t.Helper()
	var out []unstructured.Unstructured
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		u := unstructured.Unstructured{}
		if err := yaml.Unmarshal(b, &u.Object); err != nil {
			t.Fatal(err)
		}
		u.SetNamespace(ns)
		out = append(out, u)
	}
	return out
}

const samples = "../../../samples/flows/issue-to-dev/"

func noTasks(string, map[string]any) *TaskInfo { return nil }

func TestProjectSample(t *testing.T) {
	pls := load(t, "team-a", samples+"2-build-deploy-dev.yaml", samples+"1-issue-to-branch.yaml")
	flows := Project(pls, noTasks)
	if len(flows) != 1 {
		t.Fatalf("flows = %d", len(flows))
	}
	f := flows[0]
	if f.Name != "issue-to-dev" || f.Namespace != "team-a" || f.Labels[v1alpha1.LabelSource] != Source {
		t.Errorf("flow = %s/%s %v", f.Namespace, f.Name, f.Labels)
	}
	if len(f.Spec.Stages) != 2 || f.Spec.Stages[0].Pipeline != "issue-to-branch" || !f.Spec.Stages[0].Startable ||
		f.Spec.Stages[1].JoinsOn != "branch" || f.Spec.Stages[1].Startable {
		t.Errorf("stages = %+v", f.Spec.Stages)
	}
	if !reflect.DeepEqual(f.Spec.Phases, []string{"plan", "code", "build", "deploy"}) {
		t.Errorf("phases = %v", f.Spec.Phases)
	}
	type step struct{ id, name, phase, role, uses, after, label string }
	var got []step
	for _, s := range f.Spec.Steps {
		x := step{s.ID, s.Name, s.Phase, s.Role, s.Uses, "", ""}
		if len(s.After) == 1 {
			x.after, x.label = s.After[0].Step, s.After[0].Label
		} else if len(s.After) > 1 {
			t.Errorf("%s after %v", s.ID, s.After)
		}
		got = append(got, x)
	}
	want := []step{
		{"create-branch", "Create branch", "plan", "", "", "", ""},
		{"push", "Push", "code", "", "", "create-branch", ""},
		{"fetch", "Fetch", "code", "commit", "git-clone", "push", "same branch"},
		{"build", "Build", "build", "build", "buildah", "fetch", ""},
		{"promote-dev", "Update dev", "deploy", "change", "git-cli", "build", ""},
		{"sync-dev", "Release to dev", "deploy", "deployment", "argocd-task-sync-and-wait", "promote-dev", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("steps\n got %+v\nwant %+v", got, want)
	}
	p := f.Spec.Stages[0].Params
	if len(p) != 6 || p[0].Name != "GITLAB_URL" || !p[0].Required || p[5].Default != "main" || p[5].Required {
		t.Errorf("params = %+v", p)
	}
}

func TestProjectDelegation(t *testing.T) {
	pls := load(t, "team-a", samples+"ao/2-build-release-dev-ao.yaml")
	tasks := func(ns string, ref map[string]any) *TaskInfo {
		if ns == "team-a" && ref["name"] == "ao-run" {
			return &TaskInfo{Name: "ao-run", Annotations: map[string]string{AnnDelegates: "ao", AnnDelegateRef: "WEBHOOK"}}
		}
		return nil
	}
	f := Project(pls, tasks)[0]
	last := f.Spec.Steps[len(f.Spec.Steps)-1]
	if last.ID != "release-dev" || last.Delegates == nil || *last.Delegates != (v1alpha1.Delegation{Tool: "ao", Ref: "release-to-dev"}) {
		t.Errorf("release-dev = %+v %+v", last, last.Delegates)
	}
	// a stage-2 Pipeline alone: its first step follows nothing
	if len(f.Spec.Steps[0].After) != 0 {
		t.Errorf("fetch after %v", f.Spec.Steps[0].After)
	}
}

func TestProjectShapes(t *testing.T) {
	p := unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1", "kind": "Pipeline",
		"metadata": map[string]any{"name": "campaign", "namespace": "sec", "annotations": map[string]any{
			AnnFlow: "cve", AnnPhases: "triage: impact; fix: open-mr"}},
		"spec": map[string]any{
			"tasks": []any{
				map[string]any{"name": "impact", "taskSpec": map[string]any{"steps": []any{}}},
				map[string]any{"name": "approve", "runAfter": []any{"impact"},
					"taskRef": map[string]any{"apiVersion": "openshift-pipelines.org/v1alpha1", "kind": "ApprovalTask"}},
				map[string]any{"name": "open-mr", "runAfter": []any{"approve"},
					"matrix":   map[string]any{"params": []any{map[string]any{"name": "app", "value": "$(tasks.impact.results.APPS[*])"}}},
					"when":     []any{map[string]any{"input": "$(tasks.impact.results.COUNT)", "operator": "notin", "values": []any{"0"}}},
					"taskSpec": map[string]any{"metadata": map[string]any{"labels": map[string]any{LabelPhase: "remediate"}}}},
			},
			"finally": []any{map[string]any{"name": "report", "taskSpec": map[string]any{}}},
		},
	}}
	f := Project([]unstructured.Unstructured{p}, noTasks)[0]
	byID := map[string]v1alpha1.FlowStepDef{}
	for _, s := range f.Spec.Steps {
		byID[s.ID] = s
	}
	if !byID["approve"].Gate || byID["approve"].Uses != "approval" {
		t.Errorf("approve = %+v", byID["approve"])
	}
	mr := byID["open-mr"]
	if mr.Phase != "remediate" || !reflect.DeepEqual(mr.Matrix, []string{"app"}) ||
		!reflect.DeepEqual(mr.When, []string{"$(tasks.impact.results.COUNT) notin 0"}) {
		t.Errorf("open-mr = %+v", mr)
	}
	if !reflect.DeepEqual(mr.After, []v1alpha1.FlowEdge{{Step: "approve", Label: "if"}, {Step: "impact", Label: "if"}}) {
		t.Errorf("open-mr after %+v", mr.After)
	}
	if r := byID["report"]; !r.Finally || !reflect.DeepEqual(r.After, []v1alpha1.FlowEdge{{Step: "open-mr", Label: "finally"}}) {
		t.Errorf("report = %+v", r)
	}
	if !reflect.DeepEqual(f.Spec.Phases, []string{"triage", "fix", "remediate"}) {
		t.Errorf("phases = %v", f.Spec.Phases)
	}
}

func TestProjectDocumentsAndLive(t *testing.T) {
	p := unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1", "kind": "Pipeline",
		"metadata": map[string]any{"name": "adapt", "namespace": "b", "annotations": map[string]any{
			AnnFlow:      "adapt",
			AnnDocuments: "Agent conversation: configmap/adapt-transcript-${run-id}/transcript.md",
			AnnLive:      "Agent: AGENT",
			AnnLinks:     "OpenShell: https://os.example.com/workspaces/t1/sandboxes/adapt-${run-id}?tab=logs",
			AnnSandbox:   "${run-id}",
			AnnResume:    "resume: true"}},
		"spec": map[string]any{"tasks": []any{map[string]any{"name": "run", "taskSpec": map[string]any{}}}},
	}}
	st := Project([]unstructured.Unstructured{p}, noTasks)[0].Spec.Stages[0]
	if !reflect.DeepEqual(st.Live, map[string]string{"Agent": "AGENT"}) {
		t.Errorf("live = %v", st.Live)
	}
	if st.Links["OpenShell"] != "https://os.example.com/workspaces/t1/sandboxes/adapt-${run-id}?tab=logs" {
		t.Errorf("links = %v", st.Links)
	}
	if st.Documents["Agent conversation"] != "configmap/adapt-transcript-${run-id}/transcript.md" {
		t.Errorf("documents = %v", st.Documents)
	}
	if st.Sandbox != "${run-id}" || !reflect.DeepEqual(st.Resume, map[string]string{"resume": "true"}) {
		t.Errorf("sandbox = %q, resume = %v", st.Sandbox, st.Resume)
	}
}
