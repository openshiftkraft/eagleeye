package onboard

import (
	"context"
	"os"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

func tmpl(t *testing.T) *Templates {
	t.Helper()
	tp, err := LoadTemplates(os.DirFS("testdata"))
	if err != nil {
		t.Fatal(err)
	}
	return tp
}

func stepNames(steps []v1alpha1.StepDef) string { return strings.Join(workflow.StepNames(steps), ",") }

func TestResolveWorkflowOverrides(t *testing.T) {
	tp := tmpl(t)
	vars := map[string]string{"app": "lw-demo-help-app", "project": "eagleeye-samples/lw-demo-help-app"}
	sp, err := ResolveWorkflow(tp.Workflows["release"], &WorkflowOverrides{
		Engines: map[string]v1alpha1.EngineSpec{"tpa-scan": {Type: "events", Config: map[string]string{"source": "tpa-scan-{{app}}"}}},
		AppSteps: []StepOverride{
			{Name: "Checks", Run: &v1alpha1.Binding{Engine: "tekton", Ref: map[string]string{"pipeline": "pr-checks"}}},
			{Name: "Scan", Produces: []string{"Check"}, Run: &v1alpha1.Binding{Engine: "tpa-scan"}, InsertAfter: "Checks"},
			{Name: "Review", Produces: []string{"Gate"}, Gate: &v1alpha1.Binding{Engine: "tekton", Ref: map[string]string{"approvalTask": "review"}}, InsertAfter: "^"},
			{Name: "Deploy", Remove: true},
		},
	}, vars)
	if err != nil {
		t.Fatal(err)
	}
	if got := stepNames(sp.AppSteps); got != "Review,Change,Checks,Scan,Merge,Build" {
		t.Errorf("steps = %s", got)
	}
	checks := sp.AppSteps[2]
	if checks.Run.Ref["pipeline"] != "pr-checks" || strings.Join(checks.Produces, ",") != "Check" {
		t.Errorf("Checks = %+v (run replaced, produces kept)", checks)
	}
	if sp.AppSteps[1].Run.Ref["project"] != "eagleeye-samples/lw-demo-help-app" {
		t.Errorf("Change ref = %v", sp.AppSteps[1].Run.Ref)
	}
	if sp.Engines["tekton"].Config["namespaces"] != "lw-demo-help-app-ci" || sp.Engines["tpa-scan"].Config["source"] != "tpa-scan-lw-demo-help-app" {
		t.Errorf("engines = %+v", sp.Engines)
	}
	if err := workflow.Validate(&v1alpha1.Workflow{Spec: sp}); err != nil {
		t.Errorf("resolved workflow invalid: %v", err)
	}
	// the template itself is untouched
	if got := stepNames(tp.Workflows["release"].Spec.AppSteps); got != "Change,Checks,Merge,Build,Deploy" {
		t.Errorf("template changed: %s", got)
	}

	_, err = ResolveWorkflow(tp.Workflows["release"], &WorkflowOverrides{AppSteps: []StepOverride{
		{Name: "Nope", Remove: true}, {Name: "X", Produces: []string{"Check"}, InsertAfter: "Ghost"}}}, vars)
	if err == nil || !strings.Contains(err.Error(), `remove "Nope"`) || !strings.Contains(err.Error(), `insertAfter "Ghost"`) {
		t.Errorf("err = %v", err)
	}
}

func TestResolveFlowOverrides(t *testing.T) {
	tp := tmpl(t)
	sp, err := ResolveFlow(tp.Flows["three-envs"], &FlowOverrides{
		Environments: []EnvironmentOverride{
			{Name: "staging", Deploy: &v1alpha1.Binding{Engine: "argocd", Ref: map[string]string{"application": "{{app}}-{{env}}"}}, InsertAfter: "qa"},
			{Name: "dev", Remove: true},
		},
		Promotions: []PromotionOverride{
			{From: "qa", To: "prod", Gates: []v1alpha1.GateDef{{Name: "CAB", Kind: "approval",
				Source: v1alpha1.Binding{Engine: "tekton", Ref: map[string]string{"approvalTask": "cab"}}}}},
			{From: "qa", To: "staging", By: &v1alpha1.Binding{Engine: "argocd", Ref: map[string]string{"application": "{{app}}-staging"}}},
		},
	}, map[string]string{"app": "lw-demo-help-app"})
	if err != nil {
		t.Fatal(err)
	}
	var envs []string
	for _, e := range sp.Environments {
		envs = append(envs, e.Name)
	}
	if strings.Join(envs, ",") != "qa,staging,prod" {
		t.Errorf("environments = %v", envs)
	}
	if sp.Environments[1].Deploy.Ref["application"] != "lw-demo-help-app-{{env}}" {
		t.Errorf("staging deploy = %v ({{env}} is left for the adapters)", sp.Environments[1].Deploy.Ref)
	}
	if len(sp.Promotions) != 2 || sp.Promotions[0].Gates[0].Name != "CAB" {
		t.Errorf("promotions = %+v (dev->qa removed with dev, qa->prod gates replaced, qa->staging added)", sp.Promotions)
	}
	if err := workflow.ValidateFlow(&v1alpha1.PromotionFlow{Spec: sp}); err != nil {
		t.Errorf("resolved flow invalid: %v", err)
	}
}

// memRepo is an app repo in memory.
type memRepo map[string]string

func (m memRepo) File(_ context.Context, project, ref, path string) ([]byte, error) {
	if s, ok := m[path]; ok {
		return []byte(s), nil
	}
	return nil, ErrNotFound
}
func (m memRepo) Commit(context.Context, string, string) (string, error) { return "abc123", nil }

func app() *v1alpha1.App {
	return &v1alpha1.App{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app", Namespace: "eagleeye-apps", Generation: 2},
		Spec: v1alpha1.AppSpec{GitlabPath: "eagleeye-samples/lw-demo-help-app",
			Source: &v1alpha1.AppSource{GitlabProject: "eagleeye-samples/lw-demo-help-app"}}}
}

func cond(a *v1alpha1.App, typ string) metav1.Condition {
	for _, c := range a.Status.Conditions {
		if c.Type == typ {
			return c
		}
	}
	return metav1.Condition{}
}

func TestSyncTemplate(t *testing.T) {
	repo := memRepo{".eagleeye/app.yaml": `
policy: {approval: needs_approval}
workflow:
  template: release
  overrides:
    appSteps:
      - {name: Checks, run: {engine: tekton, ref: {pipeline: pr-checks}}}
promotion:
  template: three-envs
`}
	r := Sync(context.Background(), repo, tmpl(t), app())
	if len(r.Errors) > 0 {
		t.Fatal(r.Errors)
	}
	if r.Workflow.Name != "lw-demo-help-app-workflow" || r.Flow.Name != "lw-demo-help-app-promotion" ||
		r.App.Spec.Workflow != r.Workflow.Name || r.App.Spec.PromotionFlow != r.Flow.Name {
		t.Errorf("names: wf %s flow %s app %+v", r.Workflow.Name, r.Flow.Name, r.App.Spec)
	}
	if r.App.Status.SourceCommit != "abc123" || cond(r.App, "Valid").Status != metav1.ConditionTrue ||
		r.App.Status.Policy.Approval != "needs_approval" {
		t.Errorf("app status = %+v", r.App.Status)
	}
	if len(r.Objects()) != 3 {
		t.Errorf("objects = %d", len(r.Objects()))
	}
}

func TestSyncCustomFile(t *testing.T) {
	repo := memRepo{
		".eagleeye/app.yaml": "workflow: {file: workflow.yaml}\n",
		".eagleeye/workflow.yaml": `
engines: {gl: {type: gitlab-ci, config: {projects: "{{project}}"}}}
conductor: gl
appSteps:
  - {name: Build, produces: [Build], run: {engine: gl, ref: {job: build}}}
  - {name: Release, produces: [Gate], gate: {engine: gl, ref: {job: release}}}
`}
	r := Sync(context.Background(), repo, tmpl(t), app())
	if len(r.Errors) > 0 {
		t.Fatal(r.Errors)
	}
	if r.Flow != nil || stepNames(r.Workflow.Spec.AppSteps) != "Build,Release" ||
		r.Workflow.Spec.Engines["gl"].Config["projects"] != "eagleeye-samples/lw-demo-help-app" {
		t.Errorf("workflow = %+v", r.Workflow.Spec)
	}
}

func TestSyncInvalid(t *testing.T) {
	for name, tc := range map[string]struct {
		repo memRepo
		typ  string
		want []string
	}{
		"no app.yaml": {memRepo{}, "Synced", []string{"app.yaml"}},
		"bad yaml":    {memRepo{".eagleeye/app.yaml": "workflow: {templat: release}"}, "Valid", []string{"unknown field"}},
		"unknown template": {memRepo{".eagleeye/app.yaml": "workflow: {template: nope}"}, "Valid",
			[]string{`no template "nope"`, "release"}},
		"invalid override": {memRepo{".eagleeye/app.yaml": `
workflow:
  template: release
  overrides:
    appSteps:
      - {name: Scan, produces: [Check], run: {engine: jenkins}}
promotion: {template: three-envs, overrides: {promotions: [{from: qa, to: nowhere}]}}
`}, "Valid", []string{`engine "jenkins" is not declared`}},
	} {
		r := Sync(context.Background(), tc.repo, tmpl(t), app())
		c := cond(r.App, tc.typ)
		if c.Status != metav1.ConditionFalse || r.Workflow != nil || r.App.Status.State != v1alpha1.Failed {
			t.Errorf("%s: %s = %+v, workflow %v", name, tc.typ, c, r.Workflow)
		}
		for _, w := range tc.want {
			if !strings.Contains(c.Message, w) {
				t.Errorf("%s: message lacks %q: %s", name, w, c.Message)
			}
		}
	}
}
