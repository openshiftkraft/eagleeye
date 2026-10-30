package onboard

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
	"github.com/openshiftkraft/eagleeye/templates"
)

// ErrNotFound is what a Repo returns for a missing file.
var ErrNotFound = errors.New("not found")

// Repo reads an app's repository (GitLab in practice).
type Repo interface {
	File(ctx context.Context, project, ref, path string) ([]byte, error)
	Commit(ctx context.Context, project, ref string) (string, error)
}

// Templates are the workflow and promotion flow templates by name.
type Templates struct {
	Workflows map[string]*v1alpha1.Workflow
	Flows     map[string]*v1alpha1.PromotionFlow
}

// EmbeddedTemplates reads the templates shipped with EagleEye (templates/), plus the given
// workflows (the lw-sdlc fixtures), all usable by name.
func EmbeddedTemplates(extra ...*v1alpha1.Workflow) (*Templates, error) {
	t := &Templates{Workflows: map[string]*v1alpha1.Workflow{}, Flows: map[string]*v1alpha1.PromotionFlow{}}
	files, err := fs.Glob(templates.FS, "*.yaml")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		data, _ := fs.ReadFile(templates.FS, f)
		objs, err := decode.Objects(data)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", f, err)
		}
		for _, o := range objs {
			switch x := o.(type) {
			case *v1alpha1.Workflow:
				t.Workflows[x.Name] = x
			case *v1alpha1.PromotionFlow:
				t.Flows[x.Name] = x
			}
		}
	}
	for _, w := range extra {
		t.Workflows[w.Name] = w
	}
	return t, nil
}

// Result is what syncing an app produces: its resolved workflow and promotion flow, and the App
// fields the onboarder owns (spec.workflow, spec.promotionFlow, status policy, commit, conditions).
type Result struct {
	App      *v1alpha1.App
	Workflow *v1alpha1.Workflow
	Flow     *v1alpha1.PromotionFlow
	Errors   []error
}

// Objects returns what to apply (App last, so its references exist first).
func (r Result) Objects() []client.Object {
	var out []client.Object
	if r.Workflow != nil {
		out = append(out, r.Workflow)
	}
	if r.Flow != nil {
		out = append(out, r.Flow)
	}
	return append(out, r.App)
}

func condition(typ string, ok bool, reason, msg string, gen int64) metav1.Condition {
	st := metav1.ConditionTrue
	if !ok {
		st = metav1.ConditionFalse
	}
	return metav1.Condition{Type: typ, Status: st, Reason: reason, Message: msg, ObservedGeneration: gen,
		LastTransitionTime: metav1.Now()}
}

// Sync reads app's .eagleeye/ folder and resolves it. Problems are not returned as an error: they
// end up on the App's conditions (Synced, Valid), so a team sees them where it looks.
func Sync(ctx context.Context, repo Repo, tmpl *Templates, app *v1alpha1.App) Result {
	src := app.Spec.Source
	out := &v1alpha1.App{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "App"},
		ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: app.Namespace},
		Spec:       v1alpha1.AppSpec{GitlabPath: app.Spec.GitlabPath},
	}
	res := Result{App: out}
	fail := func(typ, reason string, errs ...error) Result {
		res.Errors = append(res.Errors, errs...)
		msg := errors.Join(errs...).Error()
		if typ == "Synced" {
			out.Status.Conditions = []metav1.Condition{condition("Synced", false, reason, msg, app.Generation)}
		} else {
			out.Status.Conditions = []metav1.Condition{condition("Synced", true, "Read", "read "+out.Status.SourceCommit, app.Generation),
				condition("Valid", false, reason, msg, app.Generation)}
		}
		out.Status.State, out.Status.Reason = v1alpha1.Failed, reason
		return res
	}
	if src == nil {
		return fail("Synced", "NoSource", errors.New("spec.source is not set"))
	}
	ref, dir := src.Ref, src.Path
	if ref == "" {
		ref = "main"
	}
	if dir == "" {
		dir = ".eagleeye"
	}
	commit, err := repo.Commit(ctx, src.GitlabProject, ref)
	if err != nil {
		return fail("Synced", "RepoUnreadable", fmt.Errorf("%s@%s: %w", src.GitlabProject, ref, err))
	}
	out.Status.SourceCommit = commit
	read := func(name string) ([]byte, error) {
		return repo.File(ctx, src.GitlabProject, commit, path.Join(dir, name))
	}
	data, err := read(AppFile)
	if err != nil {
		return fail("Synced", "NoAppFile", fmt.Errorf("%s/%s: %w", dir, AppFile, err))
	}
	var af App
	if err := yaml.UnmarshalStrict(data, &af); err != nil {
		return fail("Valid", "BadAppFile", fmt.Errorf("%s/%s: %w", dir, AppFile, err))
	}
	vars := map[string]string{"app": app.Name, "project": src.GitlabProject}
	var errs []error

	// workflow: template + overrides, or a custom file
	wf := &v1alpha1.Workflow{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Workflow"},
		ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-workflow", Namespace: app.Namespace, Labels: map[string]string{v1alpha1.LabelApp: app.Name}},
	}
	switch c := af.Workflow; {
	case c.Template != "" && c.File != "":
		errs = append(errs, errors.New("workflow: set template or file, not both"))
	case c.Template != "":
		t, ok := tmpl.Workflows[c.Template]
		if !ok {
			errs = append(errs, fmt.Errorf("workflow: no template %q (have %s)", c.Template, names(tmpl.Workflows)))
			break
		}
		sp, err := ResolveWorkflow(t, c.Overrides, vars)
		if err != nil {
			errs = append(errs, fmt.Errorf("workflow overrides: %w", err))
		}
		wf.Spec = sp
	case c.File != "":
		b, err := read(c.File)
		if err != nil {
			errs = append(errs, fmt.Errorf("workflow file %s: %w", c.File, err))
			break
		}
		if err := yaml.UnmarshalStrict(b, &wf.Spec); err != nil {
			errs = append(errs, fmt.Errorf("workflow file %s: %w", c.File, err))
			break
		}
		sp, _ := ResolveWorkflow(&v1alpha1.Workflow{Spec: wf.Spec}, nil, vars)
		wf.Spec = sp
	default:
		errs = append(errs, errors.New("workflow: set a template or a file"))
	}
	if len(errs) == 0 {
		if err := workflow.Validate(wf); err != nil {
			errs = append(errs, fmt.Errorf("workflow: %w", err))
		}
	}

	// promotion flow (optional)
	var pf *v1alpha1.PromotionFlow
	if c := af.Promotion; c != nil {
		pf = &v1alpha1.PromotionFlow{
			TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "PromotionFlow"},
			ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-promotion", Namespace: app.Namespace, Labels: map[string]string{v1alpha1.LabelApp: app.Name}},
		}
		switch {
		case c.Template != "":
			t, ok := tmpl.Flows[c.Template]
			if !ok {
				errs = append(errs, fmt.Errorf("promotion: no template %q (have %s)", c.Template, names(tmpl.Flows)))
				break
			}
			sp, err := ResolveFlow(t, c.Overrides, vars)
			if err != nil {
				errs = append(errs, fmt.Errorf("promotion overrides: %w", err))
			}
			pf.Spec = sp
		case c.File != "":
			b, err := read(c.File)
			if err == nil {
				err = yaml.UnmarshalStrict(b, &pf.Spec)
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("promotion file %s: %w", c.File, err))
				break
			}
			sp, _ := ResolveFlow(&v1alpha1.PromotionFlow{Spec: pf.Spec}, nil, vars)
			pf.Spec = sp
		default:
			errs = append(errs, errors.New("promotion: set a template or a file"))
		}
		if len(errs) == 0 {
			if err := workflow.ValidateFlow(pf); err != nil {
				errs = append(errs, fmt.Errorf("promotion: %w", err))
			}
		}
	}
	if len(errs) > 0 {
		return fail("Valid", "Invalid", errs...)
	}

	res.Workflow, res.Flow = wf, pf
	out.Spec.Workflow = wf.Name
	if pf != nil {
		out.Spec.PromotionFlow = pf.Name
	}
	if p := af.Policy; p != nil {
		out.Status.Policy = &v1alpha1.Policy{RemediationOwner: p.RemediationOwner, Approval: p.Approval, Valid: true}
	}
	out.Status.State = v1alpha1.Succeeded
	out.Status.Conditions = []metav1.Condition{
		condition("Synced", true, "Read", "read "+commit, app.Generation),
		condition("Valid", true, "Resolved", resolvedFrom(af), app.Generation),
	}
	return res
}

func resolvedFrom(af App) string {
	parts := []string{}
	if af.Workflow.Template != "" {
		parts = append(parts, "workflow template "+af.Workflow.Template)
	} else {
		parts = append(parts, "custom workflow "+af.Workflow.File)
	}
	if p := af.Promotion; p != nil {
		if p.Template != "" {
			parts = append(parts, "promotion template "+p.Template)
		} else {
			parts = append(parts, "custom promotion "+p.File)
		}
	}
	return strings.Join(parts, ", ")
}

func names[T any](m map[string]T) string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// ClusterTemplates are the embedded templates plus those labelled eagleeye.io/template=true in the
// cluster (teams can add their own).
func ClusterTemplates(ctx context.Context, c client.Reader, extra ...*v1alpha1.Workflow) (*Templates, error) {
	t, err := EmbeddedTemplates(extra...)
	if err != nil {
		return nil, err
	}
	var wfs v1alpha1.WorkflowList
	var pfs v1alpha1.PromotionFlowList
	sel := client.MatchingLabels{templates.Label: "true"}
	if err := c.List(ctx, &wfs, sel); err != nil {
		return nil, err
	}
	if err := c.List(ctx, &pfs, sel); err != nil {
		return nil, err
	}
	for i := range wfs.Items {
		t.Workflows[wfs.Items[i].Name] = &wfs.Items[i]
	}
	for i := range pfs.Items {
		t.Flows[pfs.Items[i].Name] = &pfs.Items[i]
	}
	return t, nil
}

// TemplateObjects returns the embedded templates as objects to publish in namespace ns.
func (t *Templates) TemplateObjects(ns string) []client.Object {
	var out []client.Object
	for _, w := range t.Workflows {
		w := w.DeepCopy()
		w.Namespace = ns
		out = append(out, w)
	}
	for _, f := range t.Flows {
		f := f.DeepCopy()
		f.Namespace = ns
		out = append(out, f)
	}
	return out
}

// Files is a repo held in memory (path -> content) at one commit: drafts from the wizard or MCP.
type Files map[string]string

func (f Files) File(_ context.Context, _, _, path string) ([]byte, error) {
	if s, ok := f[path]; ok {
		return []byte(s), nil
	}
	return nil, ErrNotFound
}

func (f Files) Commit(context.Context, string, string) (string, error) { return "draft", nil }
