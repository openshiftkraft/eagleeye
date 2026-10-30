package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/gitlab"
)

const project = "eagleeye-samples/lw-demo-help-app"

func TestTemplatesAndValidate(t *testing.T) {
	ctx := context.Background()
	c := cluster(t)
	ts, err := Templates(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, x := range ts {
		names[x.Kind+"/"+x.Name] = true
	}
	if !names["Workflow/release"] || !names["PromotionFlow/three-envs"] {
		t.Errorf("templates = %v", names)
	}

	v, err := Validate(ctx, c, Draft{Project: project, Files: map[string]string{
		"app.yaml": "workflow: {template: release}\npromotion: {template: three-envs}\n"}})
	if err != nil || !v.Valid || len(v.Workflow.AppSteps) != 5 || len(v.Promotion.Environments) != 3 {
		t.Fatalf("valid draft = %+v %v", v, err)
	}
	if v.Workflow.AppSteps[0].Run.Ref["project"] != project {
		t.Errorf("project not filled: %v", v.Workflow.AppSteps[0].Run.Ref)
	}

	v, _ = Validate(ctx, c, Draft{Project: project, Files: map[string]string{
		"app.yaml": "workflow: {template: release, overrides: {appSteps: [{name: X, produces: [Gate]}]}}\n"}})
	if v.Valid || len(v.Errors) == 0 || !strings.Contains(strings.Join(v.Errors, " "), "needs a gate binding") {
		t.Errorf("invalid draft = %+v", v)
	}
}

func TestOnboardAndPropose(t *testing.T) {
	c := cluster(t)
	var proposed bool
	gl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/repository/files/"):
			http.NotFound(w, r)
		case strings.HasSuffix(r.URL.Path, "/repository/commits"):
			w.Write([]byte("{}"))
		case strings.HasSuffix(r.URL.Path, "/merge_requests"):
			proposed = true
			json.NewEncoder(w).Encode(map[string]any{"iid": 3, "web_url": "https://gl/mr/3"})
		}
	}))
	defer gl.Close()
	h := HandlerWith(Fixed(c), &Onboarding{
		WriterFor: func(*http.Request) (client.Client, error) { return c, nil },
		GitLab:    &gitlab.Client{BaseURL: gl.URL, Token: "t"},
	})
	srv := httptest.NewServer(h)
	defer srv.Close()
	post := func(path string, body any) *http.Response {
		b, _ := json.Marshal(body)
		res, err := http.Post(srv.URL+path, "application/json", strings.NewReader(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	res := post("/api/onboard", OnboardRequest{Project: project, Namespace: "eagleeye-apps"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("onboard status %d", res.StatusCode)
	}
	var app v1alpha1.App
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "eagleeye-apps", Name: "lw-demo-help-app"}, &app); err != nil ||
		app.Spec.Source.GitlabProject != project {
		t.Fatalf("app = %+v %v", app, err)
	}

	bad := ProposeRequest{Draft: Draft{Project: project, Files: map[string]string{"app.yaml": "workflow: {template: nope}"}}}
	if res := post("/api/onboard/mr", bad); res.StatusCode != http.StatusUnprocessableEntity || proposed {
		t.Errorf("invalid draft proposed: status %d", res.StatusCode)
	}
	good := ProposeRequest{Draft: Draft{Project: project, Files: map[string]string{"app.yaml": "workflow: {template: release}"}}}
	res = post("/api/onboard/mr", good)
	var mr gitlab.MergeRequest
	json.NewDecoder(res.Body).Decode(&mr)
	if res.StatusCode != http.StatusOK || !proposed || mr.IID != 3 {
		t.Errorf("propose: status %d mr %+v", res.StatusCode, mr)
	}
}
