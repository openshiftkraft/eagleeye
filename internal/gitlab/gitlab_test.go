package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openshiftkraft/eagleeye/internal/onboard"
)

func TestReadAndPropose(t *testing.T) {
	var commit map[string]any
	var mr map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "glpat" {
			http.Error(w, "401", http.StatusUnauthorized)
			return
		}
		p := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4/projects/eagleeye-samples%2Fapp")
		switch {
		case p == "/repository/commits/main":
			json.NewEncoder(w).Encode(map[string]string{"id": "abc123"})
		case p == "/repository/files/.eagleeye%2Fapp.yaml/raw" && r.URL.Query().Get("ref") == "main":
			w.Write([]byte("workflow: {template: release}\n"))
		case strings.HasPrefix(p, "/repository/files/"):
			http.NotFound(w, r)
		case p == "/repository/commits" && r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&commit)
			w.Write([]byte("{}"))
		case p == "/merge_requests" && r.Method == http.MethodPost:
			json.NewDecoder(r.Body).Decode(&mr)
			json.NewEncoder(w).Encode(map[string]any{"iid": 7, "web_url": "https://gl/mr/7"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Token: "glpat"}
	ctx := context.Background()

	if sha, err := c.Commit(ctx, "eagleeye-samples/app", "main"); err != nil || sha != "abc123" {
		t.Fatalf("commit = %q %v", sha, err)
	}
	if b, err := c.File(ctx, "eagleeye-samples/app", "main", ".eagleeye/app.yaml"); err != nil || !strings.Contains(string(b), "release") {
		t.Fatalf("file = %q %v", b, err)
	}
	if _, err := c.File(ctx, "eagleeye-samples/app", "main", ".eagleeye/none.yaml"); !errors.Is(err, onboard.ErrNotFound) {
		t.Errorf("missing file err = %v", err)
	}

	got, err := c.Propose(ctx, "eagleeye-samples/app", "main", "eagleeye-onboarding", "Onboard to EagleEye", map[string]string{
		".eagleeye/app.yaml": "workflow: {template: release}\n", ".eagleeye/promotion.yaml": "{}"})
	if err != nil || got.IID != 7 {
		t.Fatalf("propose = %+v %v", got, err)
	}
	acts := map[string]string{}
	for _, a := range commit["actions"].([]any) {
		m := a.(map[string]any)
		acts[m["file_path"].(string)] = m["action"].(string)
	}
	if commit["branch"] != "eagleeye-onboarding" || acts[".eagleeye/app.yaml"] != "update" || acts[".eagleeye/promotion.yaml"] != "create" {
		t.Errorf("commit = %v", commit)
	}
	if mr["source_branch"] != "eagleeye-onboarding" || mr["target_branch"] != "main" {
		t.Errorf("mr = %v", mr)
	}
}
