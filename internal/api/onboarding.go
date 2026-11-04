package api

// Onboarding: the calls the `eagleeye onboard` command, the console wizard and MCP share.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/gitlab"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
)

// WriterFor returns a client acting as the caller, able to write (create an App).
type WriterFor func(r *http.Request) (client.Client, error)

// Onboarding holds what the onboarding calls need besides the caller's identity.
type Onboarding struct {
	WriterFor WriterFor
	// GitLab proposes .eagleeye/ files as merge requests with EagleEye's own account.
	GitLab *gitlab.Client
}

type TemplateView struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Spec any    `json:"spec"`
}

// Draft is a proposed .eagleeye/ folder for a project.
type Draft struct {
	Project string `json:"project"`
	// Name of the app; default: the project's last path segment.
	Name string `json:"name,omitempty"`
	// Files of the .eagleeye/ folder by file name (app.yaml, workflow.yaml, promotion.yaml).
	Files map[string]string `json:"files"`
}

type Validation struct {
	Valid     bool                        `json:"valid"`
	Errors    []string                    `json:"errors"`
	Workflow  *v1alpha1.WorkflowSpec      `json:"workflow,omitempty"`
	Promotion *v1alpha1.PromotionFlowSpec `json:"promotion,omitempty"`
}

func appName(project, name string) string {
	if name != "" {
		return name
	}
	return path.Base(project)
}

// Templates lists the workflow and promotion flow templates.
func Templates(ctx context.Context, c client.Reader) ([]TemplateView, error) {
	t, err := onboard.ClusterTemplates(ctx, c)
	if err != nil {
		return nil, err
	}
	out := []TemplateView{}
	for n, w := range t.Workflows {
		out = append(out, TemplateView{Kind: "Workflow", Name: n, Spec: w.Spec})
	}
	for n, f := range t.Flows {
		out = append(out, TemplateView{Kind: "PromotionFlow", Name: n, Spec: f.Spec})
	}
	return out, nil
}

// Validate resolves a draft as the onboarder would, without writing anything.
func Validate(ctx context.Context, c client.Reader, d Draft) (*Validation, error) {
	t, err := onboard.ClusterTemplates(ctx, c)
	if err != nil {
		return nil, err
	}
	files := onboard.Files{}
	for name, content := range d.Files {
		files[path.Join(".eagleeye", name)] = content
	}
	app := &v1alpha1.App{ObjectMeta: metav1.ObjectMeta{Name: appName(d.Project, d.Name)},
		Spec: v1alpha1.AppSpec{GitlabPath: d.Project, Source: &v1alpha1.AppSource{GitlabProject: d.Project}}}
	res := onboard.Sync(ctx, files, t, app)
	v := &Validation{Valid: len(res.Errors) == 0, Errors: []string{}}
	for _, e := range res.Errors {
		v.Errors = append(v.Errors, strings.Split(e.Error(), "\n")...)
	}
	if res.Workflow != nil {
		v.Workflow = &res.Workflow.Spec
	}
	if res.Flow != nil {
		v.Promotion = &res.Flow.Spec
	}
	return v, nil
}

// OnboardRequest registers a project's .eagleeye/ folder as an App.
type OnboardRequest struct {
	Project   string `json:"project"`
	Name      string `json:"name,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Namespace string `json:"namespace"`
}

// Onboard creates the App; the onboarder syncs it and reports on its conditions.
func Onboard(ctx context.Context, c client.Client, req OnboardRequest) (*v1alpha1.App, error) {
	if req.Project == "" || req.Namespace == "" {
		return nil, apierrors.NewBadRequest("project and namespace are required")
	}
	app := &v1alpha1.App{
		ObjectMeta: metav1.ObjectMeta{Name: appName(req.Project, req.Name), Namespace: req.Namespace},
		Spec: v1alpha1.AppSpec{GitlabPath: req.Project,
			Source: &v1alpha1.AppSource{GitlabProject: req.Project, Ref: req.Ref, Path: ".eagleeye"}},
	}
	if err := c.Create(ctx, app); err != nil {
		return nil, err
	}
	return app, nil
}

// ProposeRequest proposes a draft's files on a branch of the project, as a merge request.
type ProposeRequest struct {
	Draft
	Target string `json:"target,omitempty"`
}

func (o *Onboarding) routes(mux *http.ServeMux, readerFor ReaderFor) {
	mux.HandleFunc("GET /api/templates", list(readerFor, Templates))
	mux.HandleFunc("POST /api/workflows/validate", func(w http.ResponseWriter, r *http.Request) {
		var d Draft
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			fail(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := Validate(r.Context(), c, d)
		reply(w, v, err)
	})
	mux.HandleFunc("POST /api/onboard", func(w http.ResponseWriter, r *http.Request) {
		var req OnboardRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			fail(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		if o.WriterFor == nil {
			fail(w, fmt.Errorf("onboarding is not enabled"))
			return
		}
		c, err := o.WriterFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		app, err := Onboard(r.Context(), c, req)
		reply(w, app, err)
	})
	mux.HandleFunc("POST /api/onboard/mr", func(w http.ResponseWriter, r *http.Request) {
		var req ProposeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			fail(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := Validate(r.Context(), c, req.Draft)
		if err != nil {
			fail(w, err)
			return
		}
		if !v.Valid { // never propose a definition that does not validate
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			json.NewEncoder(w).Encode(v)
			return
		}
		if o.GitLab == nil {
			fail(w, fmt.Errorf("proposing merge requests is not enabled (no GitLab account)"))
			return
		}
		target := req.Target
		if target == "" {
			target = "main"
		}
		files := map[string]string{}
		for name, content := range req.Files {
			files[path.Join(".eagleeye", name)] = content
		}
		mr, err := o.GitLab.Propose(r.Context(), req.Project, target, "eagleeye-onboarding-"+appName(req.Project, req.Name),
			"Onboard "+appName(req.Project, req.Name)+" to EagleEye", "Proposed by EagleEye onboarding.", files)
		reply(w, mr, err)
	})
}
