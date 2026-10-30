package events

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

const (
	ns    = "eagleeye-fixture-mixed-engines"
	run   = "woodstox-core-6.0.3.rhlw-00001"
	token = "s3cret"
)

// cluster holds the mixed-engines variant, whose workflow binds Close to the servicenow events engine.
func cluster(t *testing.T, withRun bool) client.Client {
	t.Helper()
	f, err := fixture.New(fixtures.FS, "mixed-engines")
	if err != nil {
		t.Fatal(err)
	}
	objs, _ := f.Observe(context.Background())
	wf, err := workflow.Load(fixtures.FS, fixtures.Workflows["lw-sdlc-mixed"])
	if err != nil {
		t.Fatal(err)
	}
	objs = append(objs, wf)
	var keep []client.Object
	for _, o := range objs {
		if _, isRun := o.(*v1alpha1.Run); isRun && !withRun {
			continue
		}
		o.SetNamespace(ns)
		keep = append(keep, o)
	}
	return fake.NewClientBuilder().WithScheme(decode.Scheme).WithObjects(keep...).
		WithStatusSubresource(&v1alpha1.Run{}, &v1alpha1.AppRun{}, &v1alpha1.Gate{}).Build()
}

func post(t *testing.T, h http.Handler, tok string, ev map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(ev)
	req := httptest.NewRequest(http.MethodPost, "/events", strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/cloudevents+json")
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func event(typ, step string, data map[string]any) map[string]any {
	d := map[string]any{"run": ns + "/" + run, "app": "lw-demo-help-app", "step": step}
	for k, v := range data {
		d[k] = v
	}
	return map[string]any{"specversion": "1.0", "type": typ, "source": "servicenow", "id": "e1",
		"time": "2026-10-29T10:30:00Z", "data": d}
}

func appRun(t *testing.T, c client.Client) *v1alpha1.AppRun {
	t.Helper()
	var ar v1alpha1.AppRun
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: "lw-demo-help-app"}, &ar); err != nil {
		t.Fatal(err)
	}
	return &ar
}

func stepOf(ar *v1alpha1.AppRun, name string) v1alpha1.StepStatus {
	for _, s := range ar.Status.Steps {
		if s.Step == name {
			return s
		}
	}
	return v1alpha1.StepStatus{}
}

func TestStepFinished(t *testing.T) {
	c := cluster(t, true)
	in := New(c, map[string]string{"servicenow": token})
	w := post(t, in, token, event(StepFinished, "Close", map[string]any{
		"state": "Failed", "reason": "reopened", "url": "https://snow.example/INC0010002",
		"actor": map[string]string{"kind": "person", "who": "servicedesk1"},
	}))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	ar := appRun(t, c)
	s := stepOf(ar, "Close")
	if s.State != v1alpha1.Failed || s.Reason != "reopened" || s.Actor.Who != "servicedesk1" || s.Ref != "WorkItem/inc0010002" ||
		s.Links[0].URL != "https://snow.example/INC0010002" || s.Links[0].Label != "ServiceNow" {
		t.Errorf("Close step = %+v", s)
	}
	if ar.Status.State != v1alpha1.Failed {
		t.Errorf("AppRun state = %s, want the rollup Failed", ar.Status.State)
	}
}

func TestRefusals(t *testing.T) {
	c := cluster(t, true)
	in := New(c, map[string]string{"servicenow": token, "jenkins": "j"})
	for name, tc := range map[string]struct {
		tok  string
		ev   map[string]any
		code int
	}{
		"bad token": {"nope", event(StepFinished, "Close", map[string]any{"state": "Succeeded"}), http.StatusUnauthorized},
		"unknown":   {token, func() map[string]any { e := event(StepFinished, "Close", nil); e["source"] = "ghost"; return e }(), http.StatusForbidden},
		"not in wf": {"j", func() map[string]any {
			e := event(StepFinished, "Close", map[string]any{"state": "Succeeded"})
			e["source"] = "jenkins"
			return e
		}(), http.StatusUnprocessableEntity},
		"step unbound": {token, event(StepFinished, "Verify", map[string]any{"state": "Succeeded"}), http.StatusUnprocessableEntity},
		"no state":     {token, event(StepFinished, "Close", nil), http.StatusBadRequest},
		"bad type":     {token, event("io.eagleeye.nope", "Close", nil), http.StatusBadRequest},
	} {
		if w := post(t, in, tc.tok, tc.ev); w.Code != tc.code {
			t.Errorf("%s: status %d (%s), want %d", name, w.Code, strings.TrimSpace(w.Body.String()), tc.code)
		}
	}
}

func TestGateRoundTrip(t *testing.T) {
	c := cluster(t, true)
	in := New(c, map[string]string{"servicenow": token})
	var got Decision
	tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer tool.Close()

	w := post(t, in, token, event(GateWaiting, "Close", map[string]any{
		"gate": map[string]string{"name": "Change closure", "kind": "approval"}, "decideUrl": tool.URL,
		"url": "https://snow.example/CHG0042",
	}))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	s := stepOf(appRun(t, c), "Close")
	if s.State != v1alpha1.Waiting || !strings.HasPrefix(s.Ref, "Gate/") {
		t.Fatalf("Close step = %+v", s)
	}
	var g v1alpha1.Gate
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: strings.TrimPrefix(s.Ref, "Gate/")}, &g); err != nil {
		t.Fatal(err)
	}
	if g.Spec.Engine != "servicenow" || g.Spec.Kind != "approval" || g.Status.State != v1alpha1.Waiting {
		t.Fatalf("gate = %+v", g)
	}

	// Approve in EagleEye: the events engine posts the decision back to the tool.
	e := &Engine{Source: "servicenow"}
	if err := e.DecideGate(context.Background(), &g, adapter.Decision{Approve: true, By: "user1"}); err != nil {
		t.Fatal(err)
	}
	if got.Decision != "approve" || got.By != "user1" || got.Gate != g.Name {
		t.Errorf("tool received %+v", got)
	}

	// The tool reports the decision.
	w = post(t, in, token, event(GateDecided, "Close", map[string]any{
		"gate": map[string]string{"name": "Change closure"}, "state": "Succeeded",
		"actor": map[string]string{"kind": "person", "who": "user1"},
	}))
	if w.Code != http.StatusNoContent {
		t.Fatalf("decided: status %d: %s", w.Code, w.Body)
	}
	c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: g.Name}, &g)
	if g.Status.State != v1alpha1.Succeeded || g.Status.DecidedBy != "person" || g.Status.Decider != "user1" {
		t.Errorf("decided gate = %+v", g.Status)
	}
}

func TestEarlyEventHeld(t *testing.T) {
	c := cluster(t, false)
	in := New(c, map[string]string{"servicenow": token})
	now := time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)
	in.now = func() time.Time { return now }

	w := post(t, in, token, event(StepFinished, "Close", map[string]any{"state": "Succeeded",
		"execution": map[string]string{"id": "snow-flow-77", "url": "https://snow.example/flow/77"}}))
	if w.Code != http.StatusAccepted || in.Held() != 1 {
		t.Fatalf("status %d, held %d", w.Code, in.Held())
	}
	in.Retry(context.Background())
	if in.Held() != 1 {
		t.Fatalf("held %d after a retry without the run", in.Held())
	}

	// The run arrives (the conductor's adapter observed it): the held event applies.
	f, _ := fixture.New(fixtures.FS, "mixed-engines")
	objs, _ := f.Observe(context.Background())
	for _, o := range objs {
		if r, ok := o.(*v1alpha1.Run); ok {
			r.SetNamespace(ns)
			r.ResourceVersion = ""
			if err := c.Create(context.Background(), r); err != nil {
				t.Fatal(err)
			}
		}
	}
	in.Retry(context.Background())
	if in.Held() != 0 {
		t.Fatalf("held %d after the run arrived", in.Held())
	}
	var r v1alpha1.Run
	c.Get(context.Background(), client.ObjectKey{Namespace: ns, Name: run}, &r)
	found := false
	for _, e := range r.Status.Executions {
		if e.ID == "snow-flow-77" && e.Engine == "servicenow" && e.Step == "Close" {
			found = true
		}
	}
	if !found {
		t.Errorf("executions = %+v", r.Status.Executions)
	}

	// Past the hold window an event is dropped.
	post(t, in, token, event(StepFinished, "Close", map[string]any{"state": "Succeeded", "run": ns + "/later"}))
	now = now.Add(11 * time.Minute)
	in.Retry(context.Background())
	if in.Held() != 0 {
		t.Errorf("held %d past the window", in.Held())
	}
}
