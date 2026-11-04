// Package onboarding onboards an app from templates: OpenShift Templates
// labelled eagleeye.io/template, picked and given their parameters on the "Add application" page.
// EagleEye processes them (its own identity: processing creates nothing) into a plan, then applies
// it: cluster objects as the user (RBAC decides), GitLab work with the onboarding bot (a project
// token, the webhook, the environment branches, one merge request with the repo files), the App last.
// Every step can be repeated: what exists is kept or updated.
package onboarding

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/internal/gitlab"
)

// Template labels and the annotations EagleEye acts on.
const (
	LabelTemplate     = "eagleeye.io/template"
	AnnKind           = "eagleeye.io/template-kind"
	AnnRepoDir        = "eagleeye.io/repo-dir"        // ConfigMap: files for the app's repo (the MR)
	AnnBranches       = "eagleeye.io/gitlab-branches" // ConfigMap: branches to create and protect
	AnnToken          = "eagleeye.io/gitlab-token"    // Secret: key filled with a project access token
	AnnPlatformSecret = "eagleeye.io/platform-secret" // Secret: <secret>:<k1,k2> copied from the platform
	AnnWebhook        = "eagleeye.io/gitlab-webhook"  // any: <secret>/<key> holding the webhook secret
	LabelShareable    = "eagleeye.io/shareable"       // a platform Secret apps may receive
	FieldManager      = "eagleeye-onboarding"
)

var TemplateGVK = schema.GroupVersionKind{Group: "template.openshift.io", Version: "v1", Kind: "Template"}

// Param is a template parameter, as the page asks for it (shared by the templates listed).
type Param struct {
	Name        string   `json:"name"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Value       string   `json:"value,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Generated   bool     `json:"generated,omitempty"`
	Templates   []string `json:"templates"`
}

// Template is one entry of the catalog.
type Template struct {
	Name        string  `json:"name"`
	Namespace   string  `json:"namespace"`
	Kind        string  `json:"kind"`
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Params      []Param `json:"params"`
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

// Templates lists the catalog (templates labelled eagleeye.io/template in namespace ns).
func Templates(ctx context.Context, c client.Reader, ns string) ([]Template, error) {
	l := &unstructured.UnstructuredList{}
	l.SetGroupVersionKind(TemplateGVK.GroupVersion().WithKind("TemplateList"))
	if err := c.List(ctx, l, client.InNamespace(ns), client.MatchingLabels{LabelTemplate: "true"}); err != nil {
		return nil, err
	}
	var out []Template
	for _, t := range l.Items {
		ann := t.GetAnnotations()
		tm := Template{Name: t.GetName(), Namespace: t.GetNamespace(), Kind: ann[AnnKind], Title: ann["openshift.io/display-name"],
			Description: ann["description"], Params: []Param{}}
		if tm.Title == "" {
			tm.Title = tm.Name
		}
		params, _, _ := unstructured.NestedSlice(t.Object, "parameters")
		for _, x := range params {
			m, _ := x.(map[string]any)
			req, _ := m["required"].(bool)
			tm.Params = append(tm.Params, Param{Name: str(m, "name"), Title: str(m, "displayName"), Description: str(m, "description"),
				Value: str(m, "value"), Required: req, Generated: str(m, "generate") != "", Templates: []string{tm.Name}})
		}
		out = append(out, tm)
	}
	order := map[string]int{"platform": 0, "build": 1, "deploy": 2, "promotion": 3, "verify": 4}
	sort.SliceStable(out, func(i, j int) bool {
		oi, oki := order[out[i].Kind]
		oj, okj := order[out[j].Kind]
		if !oki {
			oi = 9
		}
		if !okj {
			oj = 9
		}
		return oi < oj || oi == oj && out[i].Name < out[j].Name
	})
	return out, nil
}

// Params merges the parameters of the picked templates: a name asked once, required if any
// template requires it, the first default kept.
func Params(picked []Template) []Param {
	var out []Param
	index := map[string]int{}
	for _, t := range picked {
		for _, p := range t.Params {
			if i, ok := index[p.Name]; ok {
				out[i].Required = out[i].Required || p.Required
				out[i].Templates = append(out[i].Templates, t.Name)
				if out[i].Value == "" {
					out[i].Value = p.Value
				}
				continue
			}
			index[p.Name] = len(out)
			out = append(out, p)
		}
	}
	return out
}

// Processor processes a template whose parameter values are set (the API server's
// processedtemplates) and returns its objects.
type Processor interface {
	Process(ctx context.Context, t *unstructured.Unstructured) ([]unstructured.Unstructured, error)
}

// Request is what the page sends: the picked templates (names in the catalog) and the values.
type Request struct {
	Templates []string          `json:"templates"`
	Params    map[string]string `json:"params"`
}

// Webhook is a webhook to register: its secret's value, from the plan's Secret.
type Webhook struct {
	Object string `json:"object"`
	Secret string `json:"secret"`
	value  string
}

// Plan is what an onboarding will do, shown before it is done.
type Plan struct {
	App     string `json:"app"`
	Project string `json:"project"`
	// Objects are created as the user, in this order (namespaces first, the App last).
	Objects []unstructured.Unstructured `json:"-"`
	// Summary lists them as kind/namespace/name, for the review.
	Summary  []string          `json:"objects"`
	Files    map[string]string `json:"files"`
	Branches []string          `json:"branches"`
	Webhooks []Webhook         `json:"webhooks"`
	// Tokens are the Secrets (namespace/name: keys) filled with the project access token.
	Tokens []string `json:"tokens"`
	// Platform are the Secrets filled from platform Secrets (namespace/name <- source).
	Platform []string `json:"platform"`
	// Denied lists what the user may not create; Errors what stops the onboarding.
	Denied []string `json:"denied"`
	Errors []string `json:"errors"`
}

// OK tells whether the plan can be applied.
func (p *Plan) OK() bool { return len(p.Errors) == 0 && len(p.Denied) == 0 }

func key(o *unstructured.Unstructured) string {
	if o.GetNamespace() == "" {
		return o.GetKind() + "/" + o.GetName()
	}
	return o.GetKind() + "/" + o.GetNamespace() + "/" + o.GetName()
}

// NewPlan processes the picked templates (read with own, EagleEye's identity, from namespace ns)
// with the request's values, and sorts their objects by what EagleEye does with them.
func NewPlan(ctx context.Context, own client.Reader, proc Processor, ns string, req Request) (*Plan, error) {
	p := &Plan{App: req.Params["APP_NAME"], Project: req.Params["GITLAB_PROJECT"], Files: map[string]string{},
		Summary: []string{}, Branches: []string{}, Webhooks: []Webhook{}, Tokens: []string{}, Platform: []string{},
		Denied: []string{}, Errors: []string{}}
	if p.App == "" || p.Project == "" {
		p.Errors = append(p.Errors, "APP_NAME and GITLAB_PROJECT are required")
		return p, nil
	}
	var objs []unstructured.Unstructured
	for _, name := range req.Templates {
		t := &unstructured.Unstructured{}
		t.SetGroupVersionKind(TemplateGVK)
		if err := own.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, t); err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}
		params, _, _ := unstructured.NestedSlice(t.Object, "parameters")
		for i, x := range params {
			m, _ := x.(map[string]any)
			if v, ok := req.Params[str(m, "name")]; ok && v != "" {
				m["value"] = v
				delete(m, "generate") // a value given wins over a generated one
			} else if req, _ := m["required"].(bool); req && str(m, "value") == "" && str(m, "generate") == "" {
				p.Errors = append(p.Errors, fmt.Sprintf("%s: %s is required", name, str(m, "name")))
			}
			params[i] = m
		}
		_ = unstructured.SetNestedSlice(t.Object, params, "parameters")
		if len(p.Errors) > 0 {
			continue
		}
		out, err := proc.Process(ctx, t)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}
		objs = append(objs, out...)
	}
	secrets := map[string]*unstructured.Unstructured{}
	for i := range objs {
		if objs[i].GetKind() == "Secret" {
			secrets[objs[i].GetNamespace()+"/"+objs[i].GetName()] = &objs[i]
		}
	}
	var cluster []unstructured.Unstructured
	for _, o := range objs {
		ann := o.GetAnnotations()
		switch {
		case o.GetKind() == "ConfigMap" && ann[AnnRepoDir] != "" || o.GetKind() == "ConfigMap" && hasKey(ann, AnnRepoDir):
			dir := strings.Trim(ann[AnnRepoDir], "/")
			data, _, _ := unstructured.NestedStringMap(o.Object, "data")
			for f, content := range data {
				path := f
				if dir != "" {
					path = dir + "/" + f
				}
				p.Files[path] = content
			}
			continue
		case o.GetKind() == "ConfigMap" && ann[AnnBranches] != "":
			data, _, _ := unstructured.NestedStringMap(o.Object, "data")
			p.Branches = append(p.Branches, strings.Fields(data["branches"])...)
			continue
		}
		if t := ann[AnnToken]; t != "" {
			p.Tokens = append(p.Tokens, fmt.Sprintf("%s/%s: %s", o.GetNamespace(), o.GetName(), t))
		}
		if s := ann[AnnPlatformSecret]; s != "" {
			p.Platform = append(p.Platform, fmt.Sprintf("%s/%s <- %s", o.GetNamespace(), o.GetName(), s))
		}
		if w := ann[AnnWebhook]; w != "" {
			sec, k, _ := strings.Cut(w, "/")
			value := ""
			if s := secrets[o.GetNamespace()+"/"+sec]; s != nil {
				value, _, _ = unstructured.NestedString(s.Object, "stringData", k)
			}
			if value == "" {
				p.Errors = append(p.Errors, fmt.Sprintf("%s: webhook secret %s not in the plan", key(&o), w))
			}
			p.Webhooks = append(p.Webhooks, Webhook{Object: key(&o), Secret: o.GetNamespace() + "/" + sec, value: value})
		}
		cluster = append(cluster, o)
	}
	// namespaces first, the App last, the rest as the templates list them
	rank := func(o unstructured.Unstructured) int {
		switch {
		case o.GetKind() == "Namespace":
			return 0
		case o.GetKind() == "App" && strings.HasPrefix(o.GetAPIVersion(), "eagleeye.io/"):
			return 2
		}
		return 1
	}
	sort.SliceStable(cluster, func(i, j int) bool { return rank(cluster[i]) < rank(cluster[j]) })
	p.Objects = cluster
	for i := range cluster {
		p.Summary = append(p.Summary, key(&cluster[i]))
	}
	slices.Sort(p.Branches)
	p.Branches = slices.Compact(p.Branches)
	return p, nil
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

// Access answers whether the user may create an object (a SelfSubjectAccessReview).
type Access func(ctx context.Context, o *unstructured.Unstructured) (bool, error)

// Check fills the plan's Denied with what the user may not create.
func (p *Plan) Check(ctx context.Context, may Access) error {
	for i := range p.Objects {
		ok, err := may(ctx, &p.Objects[i])
		if err != nil {
			return err
		}
		if !ok {
			p.Denied = append(p.Denied, "create "+key(&p.Objects[i]))
		}
	}
	return nil
}

// Bot is the GitLab work, done with the onboarding bot's token (internal/gitlab.Client).
type Bot interface {
	Project(ctx context.Context, p string) (gitlab.Project, error)
	ProjectAccessToken(ctx context.Context, p, name string) (string, error)
	Hook(ctx context.Context, p, url, secret string) (bool, error)
	Branch(ctx context.Context, p, from, branch string) (bool, error)
	Propose(ctx context.Context, p, target, branch, title, description string, files map[string]string) (gitlab.MergeRequest, error)
}

// Env is what Apply works with.
type Env struct {
	// Apply creates or updates an object as the user (server-side apply); Get reads one as the user.
	Apply func(ctx context.Context, o *unstructured.Unstructured) error
	Get   func(ctx context.Context, o *unstructured.Unstructured) error
	// PlatformSecret reads a Secret of the platform namespace (EagleEye's identity): only one
	// labelled eagleeye.io/shareable may be given to apps.
	PlatformSecret func(ctx context.Context, name string) (map[string][]byte, bool, error)
	Bot            Bot
	// DeliveryToken, when set and found, is the GitLab token the apps' Secrets get (a shared
	// group token: GitLab lets no bot create project tokens); else a project token is made.
	DeliveryToken func(ctx context.Context) (string, bool, error)
	// HookURL is where the project webhook goes (Pipelines as Code's controller).
	HookURL string
	// By names who asked (in the MR's description).
	By string
}

// Result is what the onboarding did, with links.
type Result struct {
	App          string   `json:"app"`
	MergeRequest string   `json:"mergeRequest,omitempty"`
	Applied      []string `json:"applied"`
	Branches     []string `json:"branchesCreated"`
	Webhook      bool     `json:"webhookAdded"`
	TokenCreated bool     `json:"tokenCreated"`
}

// Apply carries the plan out: GitLab (token, branches), the cluster objects as the user (token
// and platform Secrets filled), the webhook, the merge request with the repo files, the App.
func Apply(ctx context.Context, env Env, p *Plan) (*Result, error) {
	if !p.OK() {
		return nil, fmt.Errorf("the plan cannot be applied: %s", strings.Join(append(p.Errors, p.Denied...), "; "))
	}
	res := &Result{App: p.App, Applied: []string{}, Branches: []string{}}
	prj, err := env.Bot.Project(ctx, p.Project)
	if err != nil {
		return nil, fmt.Errorf("project %s: %w", p.Project, err)
	}
	// one project access token for every Secret that asks for it, reused when one already holds it
	token := ""
	for i := range p.Objects {
		o := &p.Objects[i]
		k := o.GetAnnotations()[AnnToken]
		if k == "" || o.GetKind() != "Secret" {
			continue
		}
		cur := &unstructured.Unstructured{}
		cur.SetGroupVersionKind(o.GroupVersionKind())
		cur.SetNamespace(o.GetNamespace())
		cur.SetName(o.GetName())
		if err := env.Get(ctx, cur); err == nil {
			if v, _, _ := unstructured.NestedString(cur.Object, "data", k); v != "" && token == "" {
				if b, err := decode(v); err == nil {
					token = b
				}
			}
		}
	}
	for i := range p.Objects {
		o := &p.Objects[i]
		ann := o.GetAnnotations()
		if k := ann[AnnToken]; k != "" && o.GetKind() == "Secret" {
			if token == "" && env.DeliveryToken != nil {
				t, ok, err := env.DeliveryToken(ctx)
				if err != nil {
					return res, fmt.Errorf("delivery token: %w", err)
				}
				if ok {
					token = t
				}
			}
			if token == "" {
				if token, err = env.Bot.ProjectAccessToken(ctx, p.Project, "eagleeye-"+p.App); err != nil {
					return res, fmt.Errorf("project access token: %w", err)
				}
				res.TokenCreated = true
			}
			_ = unstructured.SetNestedField(o.Object, token, "stringData", k)
		}
		if s := ann[AnnPlatformSecret]; s != "" && o.GetKind() == "Secret" {
			name, keys, _ := strings.Cut(s, ":")
			data, shareable, err := env.PlatformSecret(ctx, name)
			if err != nil {
				return res, fmt.Errorf("platform secret %s: %w", name, err)
			}
			if !shareable {
				return res, fmt.Errorf("platform secret %s is not shareable with apps (label %s)", name, LabelShareable)
			}
			for _, k := range strings.Split(keys, ",") {
				if v, ok := data[strings.TrimSpace(k)]; ok {
					_ = unstructured.SetNestedField(o.Object, string(v), "stringData", strings.TrimSpace(k))
				}
			}
		}
	}
	for _, b := range p.Branches {
		created, err := env.Bot.Branch(ctx, p.Project, prj.DefaultBranch, b)
		if err != nil {
			return res, fmt.Errorf("branch %s: %w", b, err)
		}
		if created {
			res.Branches = append(res.Branches, b)
		}
	}
	var app *unstructured.Unstructured
	for i := range p.Objects {
		o := &p.Objects[i]
		if o.GetKind() == "App" && strings.HasPrefix(o.GetAPIVersion(), "eagleeye.io/") {
			app = o
			continue
		}
		if err := env.Apply(ctx, o); err != nil {
			return res, fmt.Errorf("%s: %w", key(o), err)
		}
		res.Applied = append(res.Applied, key(o))
	}
	for _, w := range p.Webhooks {
		added, err := env.Bot.Hook(ctx, p.Project, env.HookURL, w.value)
		if err != nil {
			return res, fmt.Errorf("webhook: %w", err)
		}
		res.Webhook = res.Webhook || added
	}
	if len(p.Files) > 0 {
		desc := fmt.Sprintf("The delivery kit of **%s**, from EagleEye's onboarding templates", p.App)
		if env.By != "" {
			desc += ", requested by " + env.By
		}
		mr, err := env.Bot.Propose(ctx, p.Project, prj.DefaultBranch, "eagleeye-onboarding-"+p.App,
			"Onboard "+p.App+": delivery kit", desc+".", p.Files)
		if err != nil {
			return res, fmt.Errorf("merge request: %w", err)
		}
		res.MergeRequest = mr.WebURL
	}
	if app != nil {
		if err := env.Apply(ctx, app); err != nil {
			return res, fmt.Errorf("%s: %w", key(app), err)
		}
		res.Applied = append(res.Applied, key(app))
	}
	return res, nil
}

func decode(b64 string) (string, error) {
	var b []byte
	if err := json.Unmarshal([]byte(`"`+b64+`"`), &b); err != nil {
		return "", err
	}
	return string(b), nil
}
