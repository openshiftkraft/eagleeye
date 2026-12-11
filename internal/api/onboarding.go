package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/internal/gitlab"
	"github.com/openshiftkraft/eagleeye/internal/onboarding"
)

// WriterFor returns a client acting as the caller, able to write.
type WriterFor func(r *http.Request) (client.Client, error)

// ConfigFor returns the client configuration acting as the caller (onboarding creates any kind).
type ConfigFor func(r *http.Request) (*rest.Config, error)

// UserConfig acts as the caller with the token the console proxy forwards.
func UserConfig(base *rest.Config) ConfigFor {
	return func(r *http.Request) (*rest.Config, error) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || tok == "" {
			return nil, errNoToken
		}
		cfg := rest.AnonymousClientConfig(base)
		cfg.BearerToken = tok
		return cfg, nil
	}
}

// Onboarding serves the "Add application" page (internal/onboarding): the template catalog, a
// plan to review, and its application. The catalog, the processing and the platform's Secrets
// are read with EagleEye's own identity (Own, Processor); everything created is created as the
// caller (ConfigFor); GitLab is written by the onboarding bot (Secret
// <PlatformNamespace>/eagleeye-engine-gitlab-onboarding: url, token).
type Onboarding struct {
	WriterFor WriterFor
	ConfigFor ConfigFor
	Own       client.Reader
	Processor onboarding.Processor
	// Sandboxes finds agents' sandboxes (nil: none shown)
	Sandboxes SandboxReader
	// TemplatesNamespace holds the catalog; PlatformNamespace the platform's Secrets.
	TemplatesNamespace string
	PlatformNamespace  string
}

const (
	botSecret      = "eagleeye-engine-gitlab-onboarding"
	deliverySecret = "eagleeye-engine-gitlab-delivery" // the token onboarded apps get (shared)
)

func (o *Onboarding) secret(ctx context.Context, name string) (*unstructured.Unstructured, error) {
	s := &unstructured.Unstructured{}
	s.SetAPIVersion("v1")
	s.SetKind("Secret")
	err := o.Own.Get(ctx, client.ObjectKey{Namespace: o.PlatformNamespace, Name: name}, s)
	return s, err
}

func secretData(s *unstructured.Unstructured) map[string][]byte {
	data, _, _ := unstructured.NestedStringMap(s.Object, "data")
	out := map[string][]byte{}
	for k, v := range data {
		var b []byte
		if json.Unmarshal([]byte(`"`+v+`"`), &b) == nil {
			out[k] = b
		}
	}
	return out
}

func (o *Onboarding) bot(ctx context.Context) (*gitlab.Client, error) {
	s, err := o.secret(ctx, botSecret)
	if err != nil {
		return nil, fmt.Errorf("onboarding bot (Secret %s/%s): %w", o.PlatformNamespace, botSecret, err)
	}
	d := secretData(s)
	return &gitlab.Client{BaseURL: string(d["url"]), Token: string(d["token"])}, nil
}

// hookURL is Pipelines as Code's controller, where project webhooks go.
func (o *Onboarding) hookURL(ctx context.Context) string {
	r := &unstructured.Unstructured{}
	r.SetAPIVersion("route.openshift.io/v1")
	r.SetKind("Route")
	if err := o.Own.Get(ctx, client.ObjectKey{Namespace: "openshift-pipelines", Name: "pipelines-as-code-controller"}, r); err != nil {
		return ""
	}
	host, _, _ := unstructured.NestedString(r.Object, "spec", "host")
	return "https://" + host
}

// planView is a plan as the review shows it: the repo files by path only.
type planView struct {
	*onboarding.Plan
	FileList []string `json:"fileList"`
}

func view(p *onboarding.Plan) planView {
	v := planView{Plan: p, FileList: []string{}}
	for f := range p.Files {
		v.FileList = append(v.FileList, f)
	}
	sort.Strings(v.FileList)
	return v
}

// plan builds and checks the plan of a request, as the caller.
func (o *Onboarding) plan(r *http.Request, req onboarding.Request) (*onboarding.Plan, *onboarding.User, error) {
	cfg, err := o.ConfigFor(r)
	if err != nil {
		return nil, nil, err
	}
	user, err := onboarding.NewUser(cfg)
	if err != nil {
		return nil, nil, err
	}
	p, err := onboarding.NewPlan(r.Context(), o.Own, o.Processor, o.TemplatesNamespace, req)
	if err != nil {
		return nil, nil, err
	}
	if len(p.Errors) == 0 {
		if err := p.Check(r.Context(), user.May); err != nil {
			return nil, nil, err
		}
	}
	return p, user, nil
}

func (o *Onboarding) routes(mux *http.ServeMux) {
	ready := func(w http.ResponseWriter) bool {
		if o.Own == nil || o.ConfigFor == nil || o.Processor == nil {
			http.Error(w, "onboarding is not configured", http.StatusNotImplemented)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/onboarding/templates", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		ts, err := onboarding.Templates(r.Context(), o.Own, o.TemplatesNamespace)
		reply(w, ts, err)
	})
	// the GitLab project's facts the templates ask for (id, group, name), to prefill the form
	mux.HandleFunc("GET /api/onboarding/project", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		bot, err := o.bot(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		prj, err := bot.Project(r.Context(), r.URL.Query().Get("path"))
		if err != nil {
			fail(w, badRequest("project %s: %v", r.URL.Query().Get("path"), err))
			return
		}
		reply(w, map[string]any{"GITLAB_PROJECT": prj.PathWithNamespace, "GITLAB_PROJECT_ID": fmt.Sprint(prj.ID),
			"GITLAB_GROUP": prj.Namespace.FullPath, "GITLAB_REPO_NAME": prj.Path, "GITLAB_URL": strings.TrimRight(bot.BaseURL, "/"),
			"defaultBranch": prj.DefaultBranch, "webUrl": prj.WebURL}, nil)
	})
	decodeReq := func(w http.ResponseWriter, r *http.Request) (onboarding.Request, bool) {
		var req onboarding.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			fail(w, badRequest("body: %v", err))
			return req, false
		}
		return req, true
	}
	mux.HandleFunc("POST /api/onboarding/plan", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		req, ok := decodeReq(w, r)
		if !ok {
			return
		}
		p, _, err := o.plan(r, req)
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, view(p), nil)
	})
	mux.HandleFunc("POST /api/onboarding", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		req, ok := decodeReq(w, r)
		if !ok {
			return
		}
		p, user, err := o.plan(r, req)
		if err != nil {
			fail(w, err)
			return
		}
		if !p.OK() {
			w.WriteHeader(http.StatusUnprocessableEntity)
			reply(w, view(p), nil)
			return
		}
		bot, err := o.bot(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		env := onboarding.Env{Apply: user.Apply, Get: user.Get, Bot: bot, HookURL: o.hookURL(r.Context()), By: user.Name(r.Context()),
			DeliveryToken: func(ctx context.Context) (string, bool, error) {
				s, err := o.secret(ctx, deliverySecret)
				if apierrors.IsNotFound(err) {
					return "", false, nil
				}
				if err != nil {
					return "", false, err
				}
				t := string(secretData(s)["token"])
				return t, t != "", nil
			},
			PlatformSecret: func(ctx context.Context, name string) (map[string][]byte, bool, error) {
				s, err := o.secret(ctx, name)
				if err != nil {
					return nil, false, err
				}
				return secretData(s), s.GetLabels()[onboarding.LabelShareable] == "true", nil
			}}
		res, err := onboarding.Apply(r.Context(), env, p)
		if err != nil && res != nil {
			// partly done: say what was done and what failed (re-running continues where it stopped)
			w.WriteHeader(http.StatusBadGateway)
			reply(w, map[string]any{"result": res, "error": err.Error()}, nil)
			return
		}
		reply(w, res, err)
	})
}
