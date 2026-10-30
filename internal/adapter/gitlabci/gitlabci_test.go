package gitlabci

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
)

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

	tp, _ := onboard.LoadTemplates(os.DirFS("../../onboard/testdata"))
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
