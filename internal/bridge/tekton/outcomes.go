package tekton

import (
	"context"
	"fmt"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	tadapter "github.com/openshiftkraft/eagleeye/internal/adapter/tekton"
)

// Outcomes is the name of the writer of builds and checks (field owner).
const Outcomes = "tekton-outcomes"

// Pipelines as Code labels: which repository and commit a run is for, and the event that started it.
const (
	pacOrg    = "pipelinesascode.tekton.dev/url-org"
	pacRepo   = "pipelinesascode.tekton.dev/url-repository"
	pacSHA    = "pipelinesascode.tekton.dev/sha"
	pacEvent  = "pipelinesascode.tekton.dev/event-type"
	pacPR     = "pipelinesascode.tekton.dev/pull-request"
	pacBranch = "pipelinesascode.tekton.dev/branch" // the pushed branch, or a merge request's target
	signed    = "chains.tekton.dev/signed"
)

// What a run leaves, by Tekton's own conventions: a task with results IMAGE_URL and IMAGE_DIGEST
// built an image (Tekton Chains type hints), a result named "summary" sums up its tests.
const (
	resultImageURL    = "IMAGE_URL"
	resultImageDigest = "IMAGE_DIGEST"
	resultSummary     = "summary"
)

// ChangeName must match the GitLab reader's (internal/adapter/gitlab.ChangeName).
func changeName(app, iid string) string { return app + "-mr-" + iid }

// RecordOutcomes reads the Pipelines as Code runs of namespace ns and returns, for the apps whose
// GitLab project they ran for (App.spec.gitlabPath = <url-org>/<url-repository>), the Build of each
// commit that produced an image and the Check of each merge request (its latest run). The objects
// live in the app's namespace and join the rest by commit SHA and merge request.
func RecordOutcomes(ctx context.Context, c client.Reader, ns string, apps []v1alpha1.App, consoleURL string) ([]client.Object, error) {
	if len(apps) == 0 {
		return nil, nil
	}
	prs, err := kube.List(ctx, c, tadapter.PipelineRun, ns, client.HasLabels{pacRepo})
	if err != nil {
		return nil, err
	}
	trs, err := kube.List(ctx, c, TaskRun, ns, client.HasLabels{pacRepo})
	if err != nil {
		return nil, err
	}
	byRun := map[string][]unstructured.Unstructured{}
	for _, tr := range trs {
		byRun[tr.GetLabels()["tekton.dev/pipelineRun"]] = append(byRun[tr.GetLabels()["tekton.dev/pipelineRun"]], tr)
	}
	// oldest first: a later run of the same commit or merge request replaces the earlier one
	slices.SortFunc(prs, func(a, b unstructured.Unstructured) int {
		return a.GetCreationTimestamp().Compare(b.GetCreationTimestamp().Time)
	})
	// branches the app builds from (a push there made images): merge requests into them are
	// changes, and their runs the changes' checks (promotion MRs into environment branches are not)
	builds := map[string]bool{}
	for _, pr := range prs {
		l := pr.GetLabels()
		if l[pacEvent] == "push" && build(&v1alpha1.App{}, pr, byRun[pr.GetName()], "") != nil {
			builds[strings.TrimPrefix(pr.GetAnnotations()[pacBranch], "refs/heads/")] = true
		}
	}
	out := map[string]client.Object{}
	for _, pr := range prs {
		l := pr.GetLabels()
		app := appFor(apps, l[pacOrg]+"/"+l[pacRepo])
		if app == nil {
			continue
		}
		link := []v1alpha1.Link{{Kind: "pipelineRun", URL: runURL(consoleURL, ns, pr.GetName()), Label: pr.GetName()}}
		state := tadapter.State(pr.Object)
		start, end := kube.Time(pr.Object, "status", "startTime"), kube.Time(pr.Object, "status", "completionTime")
		if b := build(app, pr, byRun[pr.GetName()], l[pacSHA]); b != nil {
			b.Status.State, b.Status.StartedAt, b.Status.FinishedAt, b.Status.Links = state, start, end, link
			b.Status.BuildState = map[v1alpha1.State]string{v1alpha1.Succeeded: "Succeeded", v1alpha1.Failed: "Failed"}[state]
			out["Build/"+b.Name] = b
		}
		if iid := l[pacPR]; iid != "" && isMergeRequest(l[pacEvent]) && builds[pr.GetAnnotations()[pacBranch]] {
			ch := &v1alpha1.Check{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Check"},
				ObjectMeta: metav1.ObjectMeta{Name: changeName(app.Name, iid) + "-pipeline", Namespace: app.Namespace,
					Labels: map[string]string{v1alpha1.LabelApp: app.Name}},
				Spec: v1alpha1.CheckSpec{Change: changeName(app.Name, iid), Kind: "prPipeline"}}
			ch.Status.State, ch.Status.StartedAt, ch.Status.FinishedAt, ch.Status.Links = state, start, end, link
			ch.Status.Summary = result(byRun[pr.GetName()], resultSummary)
			ch.Status.Identifiers = map[string]string{"sha": l[pacSHA]}
			out["Check/"+ch.Name] = ch
		}
	}
	objs := make([]client.Object, 0, len(out))
	for _, o := range out {
		objs = append(objs, o)
	}
	return objs, nil
}

func isMergeRequest(event string) bool {
	return event == "pull_request" || event == "Merge_Request" || event == "merge_request"
}

func appFor(apps []v1alpha1.App, path string) *v1alpha1.App {
	for i := range apps {
		if apps[i].Spec.GitlabPath != "" && strings.EqualFold(apps[i].Spec.GitlabPath, path) {
			return &apps[i]
		}
	}
	return nil
}

func runURL(console, ns, name string) string {
	if console == "" {
		return ""
	}
	return fmt.Sprintf("%s/k8s/ns/%s/tekton.dev~v1~PipelineRun/%s", strings.TrimRight(console, "/"), ns, name)
}

func results(tr unstructured.Unstructured) map[string]string {
	out := map[string]string{}
	for _, r := range kube.Slice(tr.Object, "status", "results") {
		m, _ := r.(map[string]any)
		if v, ok := m["value"].(string); ok {
			out[kube.Str(m, "name")] = strings.TrimSpace(v)
		}
	}
	return out
}

func result(trs []unstructured.Unstructured, name string) string {
	for _, tr := range trs {
		if v := results(tr)[name]; v != "" {
			return v
		}
	}
	return ""
}

// build is the Build of the run's images (nil when no task produced one).
func build(app *v1alpha1.App, pr unstructured.Unstructured, trs []unstructured.Unstructured, sha string) *v1alpha1.Build {
	var images []v1alpha1.Image
	for _, tr := range trs {
		r := results(tr)
		if r[resultImageURL] == "" || r[resultImageDigest] == "" {
			continue
		}
		ref, _, _ := strings.Cut(r[resultImageURL], "@")
		if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
			ref = ref[:i] // the tag: the digest identifies the image
		}
		img := v1alpha1.Image{Name: ref[strings.LastIndex(ref, "/")+1:], Ref: ref, Digest: r[resultImageDigest]}
		if s, ok := tr.GetAnnotations()[signed]; ok {
			v := s == "true"
			img.Signed = &v
		}
		images = append(images, img)
	}
	if len(images) == 0 {
		return nil
	}
	b := &v1alpha1.Build{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Build"},
		ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-" + kube.Short(sha), Namespace: app.Namespace,
			Labels: map[string]string{v1alpha1.LabelApp: app.Name}}}
	b.Status.Images = images
	b.Status.Identifiers = map[string]string{"commitSha": sha, "statusName": pr.GetLabels()["tekton.dev/pipeline"]}
	return b
}
