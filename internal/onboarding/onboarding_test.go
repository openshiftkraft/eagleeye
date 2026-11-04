package onboarding

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/openshiftkraft/eagleeye/internal/gitlab"
)

// catalog reads the sample templates (samples/templates) as the cluster would hold them.
type catalog map[string]*unstructured.Unstructured

func (c catalog) Get(_ context.Context, k client.ObjectKey, o client.Object, _ ...client.GetOption) error {
	t, ok := c[k.Name]
	if !ok {
		return os.ErrNotExist
	}
	o.(*unstructured.Unstructured).Object = t.DeepCopy().Object
	return nil
}

func (c catalog) List(context.Context, client.ObjectList, ...client.ListOption) error { return nil }

func loadCatalog(t *testing.T) catalog {
	files, _ := filepath.Glob("../../samples/templates/*.yaml")
	if len(files) == 0 {
		t.Fatal("no sample templates")
	}
	c := catalog{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		u := &unstructured.Unstructured{}
		if err := yaml.Unmarshal(b, &u.Object); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		u.SetNamespace("eagleeye-templates")
		c[u.GetName()] = u
	}
	return c
}

// localProcessor does what processedtemplates does for these templates: ${P} and ${{P}}
// substitution, generated values fixed.
type localProcessor struct{}

var ref = regexp.MustCompile(`\$\{\{?([A-Z0-9_]+)\}?\}`)

func (localProcessor) Process(_ context.Context, t *unstructured.Unstructured) ([]unstructured.Unstructured, error) {
	values := map[string]string{}
	params, _, _ := unstructured.NestedSlice(t.Object, "parameters")
	for _, x := range params {
		m := x.(map[string]any)
		v := str(m, "value")
		if str(m, "generate") != "" {
			v = "generated-secret"
		}
		values[str(m, "name")] = v
	}
	objs, _, _ := unstructured.NestedSlice(t.Object, "objects")
	b, _ := yaml.Marshal(objs)
	text := ref.ReplaceAllStringFunc(string(b), func(s string) string {
		if v, ok := values[ref.FindStringSubmatch(s)[1]]; ok {
			return v
		}
		return s
	})
	var out []map[string]any
	if err := yaml.Unmarshal([]byte(text), &out); err != nil {
		return nil, err
	}
	var res []unstructured.Unstructured
	for _, o := range out {
		res = append(res, unstructured.Unstructured{Object: o})
	}
	return res, nil
}

var all = []string{"platform-namespaces", "build-npm", "deploy-web", "promotion-3-environments", "verify-http"}

func request() Request {
	return Request{Templates: all, Params: map[string]string{"APP_NAME": "inventory", "GITLAB_PROJECT": "eagleeye-samples/inventory",
		"NAMESPACE_PREFIX": "eagleeye-inventory", "GITLAB_PROJECT_ID": "42", "GITLAB_GROUP": "eagleeye-samples",
		"GITLAB_REPO_NAME": "inventory", "COSIGN_PUBLIC_KEY": "-----BEGIN PUBLIC KEY-----"}}
}

func TestTemplatesAndParams(t *testing.T) {
	c := loadCatalog(t)
	var picked []Template
	for _, n := range all {
		tm := Template{Name: n}
		params, _, _ := unstructured.NestedSlice(c[n].Object, "parameters")
		for _, x := range params {
			m := x.(map[string]any)
			req, _ := m["required"].(bool)
			tm.Params = append(tm.Params, Param{Name: str(m, "name"), Value: str(m, "value"), Required: req, Templates: []string{n}})
		}
		picked = append(picked, tm)
	}
	ps := Params(picked)
	seen := map[string]int{}
	for _, p := range ps {
		seen[p.Name]++
	}
	for n, k := range seen {
		if k > 1 {
			t.Errorf("param %s asked %d times", n, k)
		}
	}
	for _, p := range ps {
		if p.Name == "APP_NAME" && (len(p.Templates) != 5 || !p.Required) {
			t.Errorf("APP_NAME shared by %v, required %v", p.Templates, p.Required)
		}
	}
}

func TestPlan(t *testing.T) {
	p, err := NewPlan(context.Background(), loadCatalog(t), localProcessor{}, "eagleeye-templates", request())
	if err != nil {
		t.Fatal(err)
	}
	if !p.OK() {
		t.Fatalf("plan errors %v denied %v", p.Errors, p.Denied)
	}
	for _, f := range []string{".tekton/push.yaml", ".tekton/pipeline.yaml", "ci/release.py", "ci/environments.json", "Containerfile.ci",
		"deploy/base/app.yaml", "deploy/overlays/qa/kustomization.yaml", "ci/promotion/gates.yaml", "ci/promotion/verify-pipeline.yaml"} {
		if _, ok := p.Files[f]; !ok {
			t.Errorf("file %s missing from the MR (have %d files)", f, len(p.Files))
		}
	}
	if !strings.Contains(p.Files["ci/environments.json"], `"gitlabProject": "eagleeye-samples/inventory"`) {
		t.Errorf("environments.json = %s", p.Files["ci/environments.json"])
	}
	if want := []string{"environment/dev", "environment/prod", "environment/qa"}; !slices.Equal(p.Branches, want) {
		t.Errorf("branches = %v", p.Branches)
	}
	if len(p.Webhooks) != 1 || p.Webhooks[0].value != "generated-secret" {
		t.Errorf("webhooks = %+v", p.Webhooks)
	}
	if len(p.Tokens) != 3 || len(p.Platform) != 1 {
		t.Errorf("tokens %v platform %v", p.Tokens, p.Platform)
	}
	if p.Objects[0].GetKind() != "Namespace" || p.Objects[len(p.Objects)-1].GetKind() != "App" {
		t.Errorf("order: first %s, last %s", p.Objects[0].GetKind(), p.Objects[len(p.Objects)-1].GetKind())
	}
	for _, o := range p.Objects {
		if o.GetKind() == "ConfigMap" && o.GetAnnotations()[AnnRepoDir] != "" {
			t.Errorf("repo files ConfigMap %s would be created", o.GetName())
		}
	}

	missing := request()
	delete(missing.Params, "GITLAB_PROJECT_ID")
	p2, err := NewPlan(context.Background(), loadCatalog(t), localProcessor{}, "eagleeye-templates", missing)
	if err != nil || p2.OK() || !strings.Contains(strings.Join(p2.Errors, " "), "GITLAB_PROJECT_ID") {
		t.Errorf("missing param: %v %v", p2.Errors, err)
	}
}

type fakeBot struct {
	tokens, hooks int
	branches      []string
	files         map[string]string
}

func (b *fakeBot) Project(context.Context, string) (gitlab.Project, error) {
	return gitlab.Project{ID: 42, DefaultBranch: "main"}, nil
}
func (b *fakeBot) ProjectAccessToken(context.Context, string, string) (string, error) {
	b.tokens++
	return "glpat-project", nil
}
func (b *fakeBot) Hook(context.Context, string, string, string) (bool, error) { b.hooks++; return b.hooks == 1, nil }
func (b *fakeBot) Branch(_ context.Context, _, _, br string) (bool, error) {
	b.branches = append(b.branches, br)
	return true, nil
}
func (b *fakeBot) Propose(_ context.Context, _, _, _, _, _ string, files map[string]string) (gitlab.MergeRequest, error) {
	b.files = files
	return gitlab.MergeRequest{IID: 1, WebURL: "https://gitlab/mr/1"}, nil
}

func TestApply(t *testing.T) {
	p, err := NewPlan(context.Background(), loadCatalog(t), localProcessor{}, "eagleeye-templates", request())
	if err != nil {
		t.Fatal(err)
	}
	bot := &fakeBot{}
	applied := map[string]*unstructured.Unstructured{}
	var order []string
	env := Env{Bot: bot, HookURL: "https://pac",
		Apply: func(_ context.Context, o *unstructured.Unstructured) error {
			applied[key(o)] = o.DeepCopy()
			order = append(order, o.GetKind())
			return nil
		},
		Get: func(_ context.Context, o *unstructured.Unstructured) error {
			cur, ok := applied[key(o)]
			if !ok {
				return os.ErrNotExist
			}
			// what the API server returns: stringData became data
			sd, _, _ := unstructured.NestedStringMap(cur.Object, "stringData")
			data := map[string]any{}
			for k, v := range sd {
				data[k] = base64.StdEncoding.EncodeToString([]byte(v))
			}
			o.Object = map[string]any{"data": data}
			return nil
		},
		PlatformSecret: func(context.Context, string) (map[string][]byte, bool, error) {
			return map[string][]byte{"url": []byte("https://tpa"), "issuerUrl": []byte("https://sso"), "clientSecret": []byte("s"), "type": []byte("tpa")}, true, nil
		}}
	res, err := Apply(context.Background(), env, p)
	if err != nil {
		t.Fatal(err)
	}
	if bot.tokens != 1 || !res.TokenCreated || !res.Webhook || len(bot.branches) != 3 || res.MergeRequest == "" {
		t.Errorf("tokens %d, webhook %v, branches %v, mr %q", bot.tokens, res.Webhook, bot.branches, res.MergeRequest)
	}
	if order[0] != "Namespace" || order[len(order)-1] != "App" {
		t.Errorf("applied in order %v", order)
	}
	pac := applied["Secret/eagleeye-inventory-ci/inventory-pac"]
	if v, _, _ := unstructured.NestedString(pac.Object, "stringData", "provider.token"); v != "glpat-project" {
		t.Errorf("PaC secret token = %q", v)
	}
	tpa := applied["Secret/eagleeye-inventory-ci/eagleeye-tpa"]
	if sd, _, _ := unstructured.NestedStringMap(tpa.Object, "stringData"); sd["url"] != "https://tpa" || sd["type"] != "" {
		t.Errorf("TPA secret = %v (type must not be copied)", sd)
	}
	// again: the token held by the Secrets is reused, nothing new is made
	p2, _ := NewPlan(context.Background(), loadCatalog(t), localProcessor{}, "eagleeye-templates", request())
	res2, err := Apply(context.Background(), env, p2)
	if err != nil || bot.tokens != 1 || res2.TokenCreated || res2.Webhook {
		t.Errorf("repeat: err %v, tokens %d, token created %v, webhook added %v", err, bot.tokens, res2.TokenCreated, res2.Webhook)
	}
}
