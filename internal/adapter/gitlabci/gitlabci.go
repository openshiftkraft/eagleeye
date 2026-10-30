// Package gitlabci is the adapter of GitLab CI: pipelines are executions, their jobs the steps and
// gates the workflow binds (a manual job is a gate waiting for a person).
package gitlabci

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

// Pipeline variables the conductor sets so EagleEye can follow the pipeline.
const (
	VarRun = "EAGLEEYE_RUN" // namespace/name of the EagleEye run
	VarApp = "EAGLEEYE_APP"
)

type Adapter struct {
	Engine  string
	BaseURL string // https://gitlab.example.com
	Token   string
	// Projects are the project paths to watch.
	Projects []string
	HTTP     *http.Client
	Resolve  func(context.Context) (*correlate.Resolver, error)
}

var _ adapter.Engine = (*Adapter)(nil)

type Pipeline struct {
	ID        int64     `json:"id"`
	Status    string    `json:"status"`
	Ref       string    `json:"ref"`
	WebURL    string    `json:"web_url"`
	CreatedAt time.Time `json:"created_at"`
}

type Job struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	WebURL     string     `json:"web_url"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	User       *struct {
		Username string `json:"username"`
	} `json:"user"`
}

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

func (a *Adapter) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.BaseURL, "/")+"/api/v4"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", a.Token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := a.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return fmt.Errorf("gitlab %s %s: %s %s", method, path, res.Status, strings.TrimSpace(string(b)))
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func project(p string) string { return "/projects/" + url.PathEscape(p) }

// State maps a GitLab job or pipeline status to an EagleEye state.
func State(s string) v1alpha1.State {
	switch s {
	case "success":
		return v1alpha1.Succeeded
	case "failed", "canceled":
		return v1alpha1.Failed
	case "skipped":
		return v1alpha1.Skipped
	case "manual":
		return v1alpha1.Waiting
	case "running":
		return v1alpha1.Running
	}
	return v1alpha1.Pending // created, pending, preparing, scheduled, waiting_for_resource
}

func mt(t *time.Time) *metav1.Time {
	if t == nil {
		return nil
	}
	m := metav1.NewTime(*t)
	return &m
}

// Observe follows the recent pipelines of the watched projects that carry an EagleEye run.
func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	res, err := a.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	var out []client.Object
	runs := map[string]*v1alpha1.Run{}
	appRuns := map[string]*v1alpha1.AppRun{}
	for _, p := range a.Projects {
		var pipelines []Pipeline
		if err := a.call(ctx, http.MethodGet, project(p)+"/pipelines?per_page=20&order_by=updated_at", nil, &pipelines); err != nil {
			return nil, err
		}
		for _, pl := range pipelines {
			var vars []struct{ Key, Value string }
			if err := a.call(ctx, http.MethodGet, fmt.Sprintf("%s/pipelines/%d/variables", project(p), pl.ID), nil, &vars); err != nil {
				return nil, err
			}
			v := map[string]string{}
			for _, x := range vars {
				v[x.Key] = x.Value
			}
			t, ok := res.ByRunKey(v[VarRun], v[VarApp])
			if !ok {
				continue
			}
			r := runs[t.Key()]
			if r == nil {
				r = kube.Run(t.Namespace, t.Run)
				runs[t.Key()] = r
				out = append(out, r)
			}
			created := metav1.NewTime(pl.CreatedAt)
			r.Status.Executions = append(r.Status.Executions, v1alpha1.Execution{Engine: a.Engine, Flow: pl.Ref,
				ID: fmt.Sprint(pl.ID), URL: pl.WebURL, State: State(pl.Status), StartedAt: &created})

			var jobs []Job
			if err := a.call(ctx, http.MethodGet, fmt.Sprintf("%s/pipelines/%d/jobs?include_retried=false", project(p), pl.ID), nil, &jobs); err != nil {
				return nil, err
			}
			wf := res.Workflow(t)
			for _, j := range jobs {
				gateStep, runStep := boundStep(wf, a.Engine, t.App != "", j.Name)
				if gateStep != "" && t.App != "" {
					out = append(out, a.gate(t, p, pl, j))
				}
				if runStep == "" || t.AppRun == "" {
					continue
				}
				ar := appRuns[t.Key()+"/"+t.AppRun]
				if ar == nil {
					ar = kube.AppRun(t.Namespace, t.AppRun)
					appRuns[t.Key()+"/"+t.AppRun] = ar
					out = append(out, ar)
				}
				ar.Status.Steps = kube.UpsertStep(ar.Status.Steps, v1alpha1.StepStatus{Step: runStep, State: State(j.Status),
					Actor: &v1alpha1.Actor{Kind: "platform", Who: a.Engine},
					Links: []v1alpha1.Link{{Kind: "job", URL: j.WebURL, Label: j.Name}}})
			}
		}
	}
	changes, err := a.changes(ctx, res)
	if err != nil {
		return nil, err
	}
	return append(out, changes...), nil
}

// boundStep returns the step whose gate, or run, is this job.
func boundStep(wf *v1alpha1.Workflow, engine string, app bool, job string) (gate, run string) {
	if wf == nil {
		return "", ""
	}
	defs := wf.Spec.RunSteps
	if app {
		defs = wf.Spec.AppSteps
	}
	for _, d := range defs {
		if d.Gate != nil && d.Gate.Engine == engine && d.Gate.Ref["job"] == job {
			gate = d.Name
		}
		if d.Run != nil && d.Run.Engine == engine && d.Run.Ref["job"] == job {
			run = d.Name
		}
	}
	return gate, run
}

func (a *Adapter) gate(t correlate.Target, p string, pl Pipeline, j Job) *v1alpha1.Gate {
	g := kube.Gate(t.Namespace, t.App+"-"+kube.Slug(j.Name))
	g.Spec.Engine, g.Spec.Kind = a.Engine, "approval"
	g.Spec.Ref = map[string]string{"job": j.Name}
	g.Status.State = State(j.Status)
	if g.Status.State == v1alpha1.Pending || g.Status.State == v1alpha1.Running {
		g.Status.State = v1alpha1.Waiting
	}
	g.Status.StartedAt, g.Status.FinishedAt = mt(j.StartedAt), mt(j.FinishedAt)
	g.Status.Identifiers = map[string]string{"project": p, "jobId": fmt.Sprint(j.ID), "pipelineId": fmt.Sprint(pl.ID)}
	g.Status.Links = []v1alpha1.Link{{Kind: "job", URL: j.WebURL, Label: j.Name}, {Kind: "pipeline", URL: pl.WebURL, Label: "Pipeline"}}
	if j.Status == "success" && j.User != nil {
		g.Status.DecidedBy, g.Status.Decider = "person", j.User.Username
	}
	return g
}

// DecideGate plays the manual job (approve) or cancels its pipeline (reject).
func (a *Adapter) DecideGate(ctx context.Context, g *v1alpha1.Gate, d adapter.Decision) error {
	p, job, pl := g.Status.Identifiers["project"], g.Status.Identifiers["jobId"], g.Status.Identifiers["pipelineId"]
	if p == "" || job == "" {
		return fmt.Errorf("gate %s has no GitLab job: %w", g.Name, adapter.ErrNotFound)
	}
	if g.Status.State != v1alpha1.Waiting {
		return fmt.Errorf("gate %s is %s: %w", g.Name, g.Status.State, adapter.ErrNotWaiting)
	}
	if d.Approve {
		return a.call(ctx, http.MethodPost, project(p)+"/jobs/"+job+"/play", nil, nil)
	}
	return a.call(ctx, http.MethodPost, project(p)+"/pipelines/"+pl+"/cancel", nil, nil)
}

// Start runs a pipeline on the binding's project and ref, with params as variables; the EagleEye
// run key and app go as EAGLEEYE_RUN and EAGLEEYE_APP.
func (a *Adapter) Start(ctx context.Context, b v1alpha1.Binding, params map[string]string) (v1alpha1.Execution, error) {
	p := b.Ref["project"]
	if p == "" && len(a.Projects) > 0 {
		p = a.Projects[0]
	}
	ref := b.Ref["ref"]
	if ref == "" {
		ref = "main"
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var vars []map[string]string
	for _, k := range keys {
		name := k
		switch k {
		case "eagleeye.io/run":
			name = VarRun
		case "eagleeye.io/app":
			name = VarApp
		}
		vars = append(vars, map[string]string{"key": name, "value": params[k]})
	}
	var pl Pipeline
	if err := a.call(ctx, http.MethodPost, project(p)+"/pipeline", map[string]any{"ref": ref, "variables": vars}, &pl); err != nil {
		return v1alpha1.Execution{}, err
	}
	return v1alpha1.Execution{Engine: a.Engine, Flow: ref, ID: fmt.Sprint(pl.ID), URL: pl.WebURL, State: State(pl.Status)}, nil
}

// A release run is named after its merge request: <app>-mr-<iid>.
var mrRun = regexp.MustCompile(`-mr-(\d+)$`)

type mergeRequest struct {
	IID            int64      `json:"iid"`
	Title          string     `json:"title"`
	State          string     `json:"state"` // opened, merged, closed
	SourceBranch   string     `json:"source_branch"`
	TargetBranch   string     `json:"target_branch"`
	WebURL         string     `json:"web_url"`
	SHA            string     `json:"sha"`
	MergeCommitSHA string     `json:"merge_commit_sha"`
	CreatedAt      time.Time  `json:"created_at"`
	MergedAt       *time.Time `json:"merged_at"`
	Author         struct {
		Username string `json:"username"`
	} `json:"author"`
	MergedBy *struct {
		Username string `json:"username"`
	} `json:"merged_by"`
}

type commit struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	AuthorName string    `json:"author_name"`
	CreatedAt  time.Time `json:"created_at"`
	WebURL     string    `json:"web_url"`
}

type issue struct {
	IID       int64     `json:"iid"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	WebURL    string    `json:"web_url"`
	CreatedAt time.Time `json:"created_at"`
}

// changeSteps returns the steps bound to this engine that produce the change and its merge, with
// the project they name.
func changeSteps(wf *v1alpha1.Workflow, engine string) (change, merge, project string) {
	if wf == nil {
		return
	}
	for _, d := range wf.Spec.AppSteps {
		if d.Run == nil || d.Run.Engine != engine || d.Run.Ref["project"] == "" {
			continue
		}
		for _, p := range d.Produces {
			switch p {
			case "Change":
				change, project = d.Name, d.Run.Ref["project"]
			case "Change.merge":
				merge, project = d.Name, d.Run.Ref["project"]
			}
		}
	}
	return
}

// changes follows the merge request of each release run: the Change (commits, merge), the issues it
// closes as WorkItems, and the run's change and merge steps.
func (a *Adapter) changes(ctx context.Context, res *correlate.Resolver) ([]client.Object, error) {
	var out []client.Object
	for _, t := range res.Runs() {
		m := mrRun.FindStringSubmatch(t.Run)
		if m == nil || t.AppRun == "" {
			continue
		}
		changeStep, mergeStep, p := changeSteps(res.Workflow(t), a.Engine)
		if p == "" {
			continue
		}
		var mr mergeRequest
		if err := a.call(ctx, http.MethodGet, fmt.Sprintf("%s/merge_requests/%s", project(p), m[1]), nil, &mr); err != nil {
			return nil, err
		}
		var commits []commit
		if err := a.call(ctx, http.MethodGet, fmt.Sprintf("%s/merge_requests/%s/commits", project(p), m[1]), nil, &commits); err != nil {
			return nil, err
		}
		var issues []issue
		if err := a.call(ctx, http.MethodGet, fmt.Sprintf("%s/merge_requests/%s/closes_issues", project(p), m[1]), nil, &issues); err != nil {
			return nil, err
		}
		name := t.App + "-mr-" + m[1]
		ch := &v1alpha1.Change{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Change"},
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: t.Namespace,
				Labels: map[string]string{v1alpha1.LabelRun: t.Run, v1alpha1.LabelApp: t.App}},
			Spec: v1alpha1.ChangeSpec{Provider: "gitlab"}}
		created := metav1.NewTime(mr.CreatedAt)
		ch.Status.Title, ch.Status.SourceBranch, ch.Status.TargetBranch, ch.Status.MRState = mr.Title, mr.SourceBranch, mr.TargetBranch, mr.State
		ch.Status.StartedAt, ch.Status.FinishedAt = &created, mt(mr.MergedAt)
		ch.Status.Links = []v1alpha1.Link{{Kind: "mr", URL: mr.WebURL, Label: fmt.Sprintf("MR !%d", mr.IID)}}
		ch.Status.Identifiers = map[string]string{"iid": fmt.Sprint(mr.IID), "headSha": mr.SHA}
		ch.Status.State = map[string]v1alpha1.State{"merged": v1alpha1.Succeeded, "closed": v1alpha1.Failed}[mr.State]
		if ch.Status.State == "" {
			ch.Status.State = v1alpha1.Waiting
		}
		for i := len(commits) - 1; i >= 0; i-- { // GitLab lists newest first
			c := commits[i]
			ch.Status.Commits = append(ch.Status.Commits, v1alpha1.Commit{SHA: c.ID, Title: c.Title, URL: c.WebURL,
				At: metav1.NewTime(c.CreatedAt), Actor: v1alpha1.Actor{Kind: "person", Who: c.AuthorName}})
		}
		mergeState := ch.Status.State
		var merger *v1alpha1.Actor
		if mr.State == "merged" && mr.MergedBy != nil {
			merger = &v1alpha1.Actor{Kind: "person", Who: mr.MergedBy.Username}
			ch.Status.Merge = &v1alpha1.Merge{By: "person", Actor: mr.MergedBy.Username, At: mt(mr.MergedAt)}
			if mr.MergeCommitSHA != "" {
				ch.Status.MergeCommit = &v1alpha1.Commit{SHA: mr.MergeCommitSHA, URL: strings.TrimSuffix(mr.WebURL, fmt.Sprintf("/-/merge_requests/%d", mr.IID)) + "/-/commit/" + mr.MergeCommitSHA,
					Title: fmt.Sprintf("Merge branch '%s' into '%s'", mr.SourceBranch, mr.TargetBranch), Actor: *merger, At: *mt(mr.MergedAt)}
				ch.Status.Identifiers["mergeCommitSha"] = mr.MergeCommitSHA
			}
		}
		out = append(out, ch)

		ar := kube.AppRun(t.Namespace, t.AppRun)
		ar.Status.Change = name
		mrLink := []v1alpha1.Link{{Kind: "mr", URL: mr.WebURL, Label: fmt.Sprintf("MR !%d", mr.IID)}}
		if changeStep != "" {
			ar.Status.Steps = kube.UpsertStep(ar.Status.Steps, v1alpha1.StepStatus{Step: changeStep, State: v1alpha1.Succeeded,
				Ref: "Change/" + name, Actor: &v1alpha1.Actor{Kind: "person", Who: mr.Author.Username}, Links: mrLink})
		}
		if mergeStep != "" {
			ar.Status.Steps = kube.UpsertStep(ar.Status.Steps, v1alpha1.StepStatus{Step: mergeStep, State: mergeState,
				Ref: "Change/" + name, Actor: merger, Links: mrLink})
		}
		for _, is := range issues {
			wi := &v1alpha1.WorkItem{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "WorkItem"},
				ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-issue-%d", t.App, is.IID), Namespace: t.Namespace,
					Labels: map[string]string{v1alpha1.LabelRun: t.Run, v1alpha1.LabelApp: t.App}},
				Spec: v1alpha1.WorkItemSpec{Provider: "gitlab"}}
			at := metav1.NewTime(is.CreatedAt)
			wi.Status.Number, wi.Status.Role, wi.Status.Title, wi.Status.TicketState = fmt.Sprintf("#%d", is.IID), "child", is.Title, is.State
			wi.Status.StartedAt, wi.Status.Links = &at, []v1alpha1.Link{{Kind: "issue", URL: is.WebURL, Label: fmt.Sprintf("#%d", is.IID)}}
			wi.Status.State = v1alpha1.Running
			if is.State == "closed" {
				wi.Status.State = v1alpha1.Succeeded
			}
			out = append(out, wi)
			if ar.Status.Ticket == "" {
				ar.Status.Ticket = wi.Name
			}
		}
		out = append(out, ar)
	}
	return out, nil
}
