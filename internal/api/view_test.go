package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

// cluster loads variants, each into namespace eagleeye-fixture-<variant>, as the operator does.
func cluster(t *testing.T, variants ...string) client.Client {
	t.Helper()
	b := fake.NewClientBuilder().WithScheme(decode.Scheme)
	for _, v := range variants {
		f, err := fixture.New(fixtures.FS, v)
		if err != nil {
			t.Fatal(err)
		}
		objs, _ := f.Observe(context.Background())
		for _, file := range fixtures.Workflows { // the operator applies every workflow next to the variant
			wf, err := workflow.Load(fixtures.FS, file)
			if err != nil {
				t.Fatal(err)
			}
			objs = append(objs, wf)
		}
		for _, o := range objs {
			o.SetNamespace("eagleeye-fixture-" + v)
		}
		b = b.WithObjects(objs...)
	}
	return b.Build()
}

func TestListRuns(t *testing.T) {
	runs, err := ListRuns(context.Background(), cluster(t, "full-manual", "no-impact"))
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("got %d runs", len(runs))
	}
	for _, r := range runs {
		if r.Title != "woodstox-core 6.0.3.rhlw-00001" {
			t.Errorf("title = %q", r.Title)
		}
	}
}

func step(t *testing.T, steps []StepView, name string) StepView {
	t.Helper()
	for _, s := range steps {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no step %s", name)
	return StepView{}
}

func TestGetRunFullManual(t *testing.T) {
	v, err := GetRun(context.Background(), cluster(t, "full-manual"), "eagleeye-fixture-full-manual", "woodstox-core-6.0.3.rhlw-00001")
	if err != nil {
		t.Fatal(err)
	}
	if v.State != v1alpha1.Succeeded || v.Ticket == nil || v.Ticket.Number != "INC0010001" || v.Advisory == nil {
		t.Errorf("run = %+v", v.RunSummary)
	}
	if len(v.AppRuns) != 1 {
		t.Fatalf("appRuns = %d", len(v.AppRuns))
	}
	ar := v.AppRuns[0]
	if ar.GitlabPath != "lightwell/lw-demo-help-app-k7m2p" || ar.Ticket == nil || ar.Ticket.Number != "INC0010002" {
		t.Errorf("appRun = %+v", ar)
	}
	if s := step(t, ar.Steps, "Verify"); len(s.Items) != 3 || s.Summary == "" {
		t.Errorf("Verify = %+v", s)
	}
	if s := step(t, ar.Steps, "Merge"); s.By != "user1" || len(s.Links) == 0 {
		t.Errorf("Merge = %+v", s)
	}
	for _, s := range append(v.Steps, ar.Steps...) {
		if len(s.Links) == 0 {
			t.Errorf("step %s has no link", s.Name)
		}
	}
}

func TestGetRunAuto(t *testing.T) {
	v, err := GetRun(context.Background(), cluster(t, "full-auto"), "eagleeye-fixture-full-auto", "woodstox-core-6.0.3.rhlw-00001")
	if err != nil {
		t.Fatal(err)
	}
	if s := step(t, v.AppRuns[0].Steps, "Approval"); s.By != "policy" {
		t.Errorf("Approval by = %q", s.By)
	}
}

func TestHandler(t *testing.T) {
	srv := httptest.NewServer(Handler(Fixed(cluster(t, "waiting-approval"))))
	defer srv.Close()

	res, err := http.Get(srv.URL + "/api/runs/eagleeye-fixture-waiting-approval/woodstox-core-6.0.3.rhlw-00001")
	if err != nil {
		t.Fatal(err)
	}
	var v RunView
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	if v.State != v1alpha1.Waiting || step(t, v.AppRuns[0].Steps, "Approval").State != v1alpha1.Waiting {
		t.Errorf("run = %+v", v)
	}

	res, _ = http.Get(srv.URL + "/api/runs/eagleeye-fixture-waiting-approval/nope")
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("missing run: status %d", res.StatusCode)
	}
}

func TestUserTokenRequired(t *testing.T) {
	srv := httptest.NewServer(Handler(UserToken(nil)))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/runs")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", res.StatusCode)
	}
}
