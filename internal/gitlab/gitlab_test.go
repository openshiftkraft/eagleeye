package gitlab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeGitLab is a project with branches (files per branch), hooks, protected branches and MRs.
type fakeGitLab struct {
	mu        sync.Mutex
	branches  map[string]map[string]string
	hooks     []string
	protected map[string]bool
	mrs       []map[string]any
	commits   int
}

func (f *fakeGitLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4/projects/g%2Fapp")
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.Method == http.MethodGet && path == "":
		reply(map[string]any{"id": 7, "path": "app", "path_with_namespace": "g/app", "default_branch": "main",
			"namespace": map[string]any{"full_path": "g"}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/repository/commits/"):
		if _, ok := f.branches[unescape(strings.TrimPrefix(path, "/repository/commits/"))]; !ok {
			http.NotFound(w, r)
			return
		}
		reply(map[string]any{"id": "sha"})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/repository/files/"):
		file := unescape(strings.TrimSuffix(strings.TrimPrefix(path, "/repository/files/"), "/raw"))
		content, ok := f.branches[r.URL.Query().Get("ref")][file]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(content))
	case r.Method == http.MethodPost && path == "/repository/commits":
		branch := body["branch"].(string)
		if start, ok := body["start_branch"].(string); ok {
			f.branches[branch] = map[string]string{}
			for k, v := range f.branches[start] {
				f.branches[branch][k] = v
			}
		}
		for _, a := range body["actions"].([]any) {
			m := a.(map[string]any)
			f.branches[branch][m["file_path"].(string)] = m["content"].(string)
		}
		f.commits++
		reply(map[string]any{})
	case r.Method == http.MethodGet && path == "/hooks":
		var out []map[string]string
		for _, h := range f.hooks {
			out = append(out, map[string]string{"url": h})
		}
		reply(out)
	case r.Method == http.MethodPost && path == "/hooks":
		f.hooks = append(f.hooks, body["url"].(string))
		reply(map[string]any{})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/protected_branches/"):
		if !f.protected[unescape(strings.TrimPrefix(path, "/protected_branches/"))] {
			http.NotFound(w, r)
			return
		}
		reply(map[string]any{})
	case r.Method == http.MethodPost && path == "/protected_branches":
		f.protected[r.URL.Query().Get("name")] = true
		reply(map[string]any{})
	case r.Method == http.MethodGet && path == "/merge_requests":
		var open []map[string]any
		for _, m := range f.mrs {
			if m["source_branch"] == r.URL.Query().Get("source_branch") {
				open = append(open, m)
			}
		}
		reply(open)
	case r.Method == http.MethodPost && path == "/merge_requests":
		body["iid"], body["web_url"] = len(f.mrs)+1, "https://gitlab/g/app/-/merge_requests/1"
		f.mrs = append(f.mrs, body)
		reply(body)
	case r.Method == http.MethodPost && path == "/access_tokens":
		reply(map[string]any{"token": "glpat-new"})
	default:
		http.Error(w, r.Method+" "+path, http.StatusTeapot)
	}
}

func unescape(s string) string { return strings.ReplaceAll(s, "%2F", "/") }

func TestOnboardingWritesAreRepeatable(t *testing.T) {
	f := &fakeGitLab{branches: map[string]map[string]string{"main": {"src/app.js": "x"}}, protected: map[string]bool{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Token: "t"}
	ctx := context.Background()

	prj, err := c.Project(ctx, "g/app")
	if err != nil || prj.ID != 7 || prj.DefaultBranch != "main" || prj.Namespace.FullPath != "g" {
		t.Fatalf("project = %+v, %v", prj, err)
	}
	for i := 0; i < 2; i++ {
		added, err := c.Hook(ctx, "g/app", "https://pac", "s")
		if err != nil || added != (i == 0) {
			t.Fatalf("hook round %d: added %v, %v", i, added, err)
		}
		created, err := c.Branch(ctx, "g/app", "main", "environment/dev")
		if err != nil || created != (i == 0) {
			t.Fatalf("branch round %d: created %v, %v", i, created, err)
		}
	}
	if !f.protected["environment/dev"] || f.branches["environment/dev"]["manifests/.keep"] != "environment/dev\n" {
		t.Errorf("environment/dev: protected %v, files %v", f.protected["environment/dev"], f.branches["environment/dev"])
	}
	files := map[string]string{".tekton/push.yaml": "push", "ci/release.py": "py"}
	commits := f.commits
	mr, err := c.Propose(ctx, "g/app", "main", "eagleeye-onboarding-app", "Onboard app", "d", files)
	if err != nil || mr.IID != 1 || f.branches["eagleeye-onboarding-app"]["ci/release.py"] != "py" {
		t.Fatalf("propose: %+v %v %v", mr, err, f.branches["eagleeye-onboarding-app"])
	}
	again, err := c.Propose(ctx, "g/app", "main", "eagleeye-onboarding-app", "Onboard app", "d", files)
	if err != nil || again.IID != 1 || len(f.mrs) != 1 || f.commits != commits+1 {
		t.Errorf("repeated propose: %+v %v, %d MRs, %d commits (want 1 MR, no new commit)", again, err, len(f.mrs), f.commits-commits)
	}
	if tok, err := c.ProjectAccessToken(ctx, "g/app", "eagleeye-delivery"); err != nil || tok != "glpat-new" {
		t.Errorf("token = %q, %v", tok, err)
	}
}
