package gitlabci

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

const (
	ns      = "eagleeye-fixture-mixed-engines"
	run     = "woodstox-core-6.0.3.rhlw-00001"
	proj    = "lightwell/lw-demo-help-app-k7m2p"
	projEnc = "lightwell%2Flw-demo-help-app-k7m2p"
)

// fakeGitLab answers the GitLab v4 calls the adapter makes.
type fakeGitLab struct {
	calls []string
	body  map[string]any
}

func (f *fakeGitLab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("PRIVATE-TOKEN") != "glpat" {
		http.Error(w, "401", http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4/projects/"+projEnc)
	f.calls = append(f.calls, r.Method+" "+path)
	enc := json.NewEncoder(w)
	switch {
	case r.Method == http.MethodGet && path == "/pipelines":
		enc.Encode([]Pipeline{{ID: 88231, Status: "manual", Ref: "update-artifact-6.0.3.rhlw-00001", WebURL: "https://gl/p/88231"},
			{ID: 7, Status: "success", Ref: "main", WebURL: "https://gl/p/7"}})
	case path == "/pipelines/88231/variables":
		enc.Encode([]map[string]string{{"key": VarRun, "value": ns + "/" + run}, {"key": VarApp, "value": "lw-demo-help-app"}})
	case path == "/pipelines/7/variables":
		enc.Encode([]map[string]string{})
	case path == "/pipelines/88231/jobs":
		enc.Encode([]Job{{ID: 4710, Name: "build", Status: "success", WebURL: "https://gl/j/4710"},
			{ID: 4711, Name: "merge-approval", Status: "manual", WebURL: "https://gl/j/4711"}})
	case r.Method == http.MethodPost && path == "/jobs/4711/play":
		w.Write([]byte("{}"))
	case r.Method == http.MethodPost && path == "/pipeline":
		json.NewDecoder(r.Body).Decode(&f.body)
		enc.Encode(Pipeline{ID: 99, Status: "created", WebURL: "https://gl/p/99"})
	default:
		http.NotFound(w, r)
	}
}

func resolver(t *testing.T) func(context.Context) (*correlate.Resolver, error) {
	t.Helper()
	f, _ := fixture.New(fixtures.FS, "mixed-engines")
	objs, _ := f.Observe(context.Background())
	wf, _ := workflow.Load(fixtures.FS, fixtures.Workflows["lw-sdlc-mixed"])
	objs = append(objs, wf)
	for _, o := range objs {
		o.SetNamespace(ns)
	}
	r := correlate.FromObjects(objs)
	return func(context.Context) (*correlate.Resolver, error) { return r, nil }
}

func TestObserveDecideStart(t *testing.T) {
	gl := &fakeGitLab{}
	srv := httptest.NewServer(gl)
	defer srv.Close()
	a := &Adapter{Engine: "gitlab", BaseURL: srv.URL, Token: "glpat", Projects: []string{proj}, Resolve: resolver(t)}

	objs, err := a.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var g *v1alpha1.Gate
	var r *v1alpha1.Run
	for _, o := range objs {
		switch x := o.(type) {
		case *v1alpha1.Gate:
			g = x
		case *v1alpha1.Run:
			r = x
		}
	}
	// the manual job merge-approval is the mixed workflow's Approval gate, named like the fixture's
	if g == nil || g.Name != "lw-demo-help-app-merge-approval" || g.Status.State != v1alpha1.Waiting ||
		g.Status.Identifiers["jobId"] != "4711" {
		t.Fatalf("gate = %+v", g)
	}
	if r == nil || len(r.Status.Executions) != 1 || r.Status.Executions[0].ID != "88231" {
		t.Fatalf("run = %+v (pipeline 7 has no EagleEye run)", r)
	}
	if err := a.DecideGate(context.Background(), g, adapter.Decision{Approve: true, By: "user1"}); err != nil {
		t.Fatal(err)
	}
	if gl.calls[len(gl.calls)-1] != "POST /jobs/4711/play" {
		t.Errorf("calls = %v", gl.calls)
	}

	ex, err := a.Start(context.Background(), v1alpha1.Binding{Engine: "gitlab", Ref: map[string]string{"project": proj}},
		map[string]string{"eagleeye.io/run": ns + "/" + run, "MR_IID": "1"})
	if err != nil || ex.ID != "99" || gl.body["ref"] != "main" {
		t.Fatalf("start = %+v %v %v", ex, err, gl.body)
	}
	vars, _ := json.Marshal(gl.body["variables"])
	if !strings.Contains(string(vars), `"key":"EAGLEEYE_RUN","value":"`+ns+"/"+run) {
		t.Errorf("variables = %s", vars)
	}
}

func TestState(t *testing.T) {
	for in, want := range map[string]v1alpha1.State{
		"success": v1alpha1.Succeeded, "failed": v1alpha1.Failed, "canceled": v1alpha1.Failed, "manual": v1alpha1.Waiting,
		"running": v1alpha1.Running, "created": v1alpha1.Pending, "skipped": v1alpha1.Skipped,
	} {
		if got := State(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestReleaseChange(t *testing.T) {
	const p = "eagleeye-samples%2Flw-demo-help-app"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		switch strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4/projects/"+p) {
		case "/merge_requests/3":
			enc.Encode(map[string]any{"iid": 3, "title": "Add help endpoint", "state": "merged", "source_branch": "feature/help",
				"target_branch": "main", "web_url": "https://gl/eagleeye-samples/lw-demo-help-app/-/merge_requests/3", "sha": "head1",
				"merge_commit_sha": "merge9", "created_at": "2026-10-30T14:00:00Z", "merged_at": "2026-10-30T15:30:00Z",
				"author": map[string]string{"username": "dev1"}, "merged_by": map[string]string{"username": "lead1"}})
		case "/merge_requests/3/commits":
			enc.Encode([]map[string]any{{"id": "head1", "title": "Second", "author_name": "dev1", "created_at": "2026-10-30T14:50:00Z"},
				{"id": "c0", "title": "First", "author_name": "dev1", "created_at": "2026-10-30T14:10:00Z"}})
		case "/merge_requests/3/closes_issues":
			enc.Encode([]map[string]any{{"iid": 12, "title": "Help page", "state": "closed", "web_url": "https://gl/i/12", "created_at": "2026-10-29T10:00:00Z"}})
		default:
			enc.Encode([]any{})
		}
	}))
	defer srv.Close()

	tp, _ := onboard.EmbeddedTemplates()
	app := &v1alpha1.App{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app", Namespace: "eagleeye-apps"},
		Spec: v1alpha1.AppSpec{GitlabPath: "eagleeye-samples/lw-demo-help-app",
			Source: &v1alpha1.AppSource{GitlabProject: "eagleeye-samples/lw-demo-help-app"}}}
	sync := onboard.Sync(context.Background(), onboard.Files{".eagleeye/app.yaml": "workflow: {template: release}\n"}, tp, app)
	app.Spec.Workflow = sync.App.Spec.Workflow
	sync.Workflow.Namespace = "eagleeye-apps"
	run := &v1alpha1.Run{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app-mr-3", Namespace: "eagleeye-apps"},
		Spec: v1alpha1.RunSpec{Workflow: sync.Workflow.Name}}
	ar := &v1alpha1.AppRun{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app-mr-3-lw-demo-help-app", Namespace: "eagleeye-apps"},
		Spec: v1alpha1.AppRunSpec{Run: run.Name, App: app.Name}}
	res := correlate.FromObjects([]client.Object{app, sync.Workflow, run, ar})
	a := &Adapter{Engine: "gitlab", BaseURL: srv.URL, Token: "t", Resolve: func(context.Context) (*correlate.Resolver, error) { return res, nil }}

	objs, err := a.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ch *v1alpha1.Change
	var wi *v1alpha1.WorkItem
	var got *v1alpha1.AppRun
	for _, o := range objs {
		switch x := o.(type) {
		case *v1alpha1.Change:
			ch = x
		case *v1alpha1.WorkItem:
			wi = x
		case *v1alpha1.AppRun:
			got = x
		}
	}
	if ch == nil || ch.Status.State != v1alpha1.Succeeded || ch.Status.Merge.Actor != "lead1" || ch.Status.MergeCommit.SHA != "merge9" ||
		len(ch.Status.Commits) != 2 || ch.Status.Commits[0].Title != "First" {
		t.Fatalf("change = %+v", ch)
	}
	if wi == nil || wi.Status.Number != "#12" || wi.Spec.Provider != "gitlab" || wi.Status.State != v1alpha1.Succeeded {
		t.Errorf("work item = %+v", wi)
	}
	steps := map[string]v1alpha1.StepStatus{}
	for _, s := range got.Status.Steps {
		steps[s.Step] = s
	}
	if steps["Change"].State != v1alpha1.Succeeded || steps["Change"].Actor.Who != "dev1" ||
		steps["Merge"].State != v1alpha1.Succeeded || steps["Merge"].Actor.Who != "lead1" ||
		got.Status.Change != ch.Name || got.Status.Ticket != wi.Name {
		t.Errorf("app run = %+v", got.Status)
	}
}
