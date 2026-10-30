package ao

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

// fakeAO answers like Automation Orchestrator does for lw-sdlc-opencode's playbooks.
type fakeAO struct {
	mu        sync.Mutex
	approvals []Approval
	patched   map[string]map[string]string
	webhooks  []string
}

func (f *fakeAO) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.URL.Path == "/api/v1/auth/token":
		r.ParseForm()
		if r.Form.Get("client_id") != "eagleeye" || r.Form.Get("client_secret") != "s3cret" {
			http.Error(w, "bad client", http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "tok"})
		return
	case r.Header.Get("Authorization") != "Bearer tok":
		http.Error(w, "no token", http.StatusUnauthorized)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/approvals":
		json.NewEncoder(w).Encode(map[string]any{"resources": f.approvals})
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/approvals/"):
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		f.patched[strings.TrimPrefix(r.URL.Path, "/api/v1/approvals/")] = body
		w.Write([]byte("{}"))
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/webhooks/eda/"):
		f.webhooks = append(f.webhooks, strings.TrimPrefix(r.URL.Path, "/api/v1/webhooks/eda/"))
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"execution_id": "exec-42"})
	default:
		http.NotFound(w, r)
	}
}

func resolver(t *testing.T, variant string) func(context.Context) (*correlate.Resolver, error) {
	t.Helper()
	f, err := fixture.New(fixtures.FS, variant)
	if err != nil {
		t.Fatal(err)
	}
	objs, _ := f.Observe(context.Background())
	for _, o := range objs {
		o.SetNamespace("eagleeye-fixture-" + variant)
	}
	r := correlate.FromObjects(objs)
	return func(context.Context) (*correlate.Resolver, error) { return r, nil }
}

func TestObserveAndDecide(t *testing.T) {
	ao := &fakeAO{patched: map[string]map[string]string{}, approvals: []Approval{
		{ID: "a71e01", ExecutionID: "exec-1", ApprovalNodeID: "await_gitlab_merge", Status: "pending",
			Prompt: "Merge MR !1 of lightwell/lw-demo-help-app-k7m2p (guid k7m2p)?"},
		{ID: "zz", ExecutionID: "exec-9", ApprovalNodeID: "await_gitlab_merge", Status: "pending",
			Prompt: "Merge MR of some/other-app"},
	}}
	srv := httptest.NewServer(ao)
	defer srv.Close()
	a := &Adapter{Engine: "ao", BaseURL: srv.URL, ClientID: "eagleeye", ClientSecret: "s3cret",
		Webhooks: map[string]string{"start": "lightwell-start"}, Resolve: resolver(t, "waiting-approval")}

	objs, err := a.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var gate *v1alpha1.Gate
	var run *v1alpha1.Run
	for _, o := range objs {
		switch x := o.(type) {
		case *v1alpha1.Gate:
			gate = x
		case *v1alpha1.Run:
			run = x
		}
	}
	if len(objs) != 2 || gate == nil || run == nil {
		t.Fatalf("observed %d objects, want the matched gate and its run: %v", len(objs), objs)
	}
	// the same name as the fixture's gate, so the operator's apply lands on it
	if gate.Name != "lw-demo-help-app-await-gitlab-merge" || gate.Namespace != "eagleeye-fixture-waiting-approval" ||
		gate.Status.State != v1alpha1.Waiting || gate.Spec.Ref["node"] != "await_gitlab_merge" ||
		gate.Status.Identifiers["approvalId"] != "a71e01" {
		t.Errorf("gate = %+v", gate)
	}
	if run.Status.Executions[0].ID != "exec-1" || run.Status.Executions[0].Engine != "ao" {
		t.Errorf("run executions = %+v", run.Status.Executions)
	}

	if err := a.DecideGate(context.Background(), gate, adapter.Decision{Approve: true, By: "user1"}); err != nil {
		t.Fatal(err)
	}
	if p := ao.patched["a71e01"]; p["status"] != "approved" || !strings.Contains(p["decision_notes"], "user1") {
		t.Errorf("patched = %v", ao.patched)
	}
	gate.Status.State = v1alpha1.Succeeded
	if err := a.DecideGate(context.Background(), gate, adapter.Decision{Approve: true}); err == nil {
		t.Error("decided a gate that is not waiting")
	}

	ex, err := a.Start(context.Background(), v1alpha1.Binding{Engine: "ao", Ref: map[string]string{"workflow": "start"}},
		map[string]string{"guid": "k7m2p"})
	if err != nil || ex.ID != "exec-42" || ao.webhooks[0] != "lightwell-start" {
		t.Errorf("start = %+v %v %v", ex, err, ao.webhooks)
	}
	var _ client.Object = gate
}

func TestBadCredentials(t *testing.T) {
	srv := httptest.NewServer(&fakeAO{})
	defer srv.Close()
	a := &Adapter{Engine: "ao", BaseURL: srv.URL, ClientID: "x", ClientSecret: "y", Resolve: resolver(t, "full-manual")}
	if _, err := a.Observe(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("err = %v", err)
	}
}
