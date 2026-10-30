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
				ar.Status.Steps = append(ar.Status.Steps, v1alpha1.StepStatus{Step: runStep, State: State(j.Status),
					Actor: &v1alpha1.Actor{Kind: "platform", Who: a.Engine},
					Links: []v1alpha1.Link{{Kind: "job", URL: j.WebURL, Label: j.Name}}})
			}
		}
	}
	return out, nil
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
