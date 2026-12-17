package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// dAdapt is a change's red path: its checks failed, an agent planned a fix in an issue, a person
// approved it there with a command, and the agent's fix runs pushed onto the same merge request.
type dAdapt struct {
	// Failed is the first check run that failed (what started the plan).
	Failed *dAdaptRun `json:"failed,omitempty"`
	// Plan is the agent's run that wrote the plan; Issue the plan it wrote.
	Plan  *dAdaptRun   `json:"plan,omitempty"`
	Issue *dAdaptIssue `json:"issue,omitempty"`
	// Approval is the command a person commented on the plan issue that started a fix (nil: not yet).
	Approval *dAdaptCommand `json:"approval,omitempty"`
	// Fixes are the agent's runs on the plan issue, oldest first.
	Fixes []dAdaptRun `json:"fixes,omitempty"`
	// Checks is the latest check run after the last fix (nil: none yet).
	Checks *dAdaptRun `json:"checks,omitempty"`
}

type dAdaptRun struct {
	Name  string `json:"name"`
	URL   string `json:"url,omitempty"`
	State string `json:"state"`
	Mode  string `json:"mode,omitempty"`
	At    string `json:"at,omitempty"`
	// Run is the flow run (namespace/name) whose documents can be read, for an agent's run
	Run string `json:"run,omitempty"`
	// Links are where the run is seen in other tools (its flow's eagleeye.io/links), by title
	Links []dLink `json:"links,omitempty"`
}

type dLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type dAdaptIssue struct {
	IID string `json:"iid"`
	// Author opened it (the agent, for a plan).
	Author string `json:"author,omitempty"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url"`
	State  string `json:"state,omitempty"`
}

type dAdaptCommand struct {
	Command string `json:"command"`
	By      string `json:"by,omitempty"`
	At      string `json:"at"`
	URL     string `json:"url,omitempty"`
}

// refOf is what run r says it works on (ref: project, change, issue, mode), where its flow's
// eagleeye.io/refs says: a param, or a field of a JSON param ("bundle.mr_iid").
func refOf(r *v1alpha1.Run, refs map[string]string, ref string) string {
	where := refs[ref]
	if where == "" {
		return ""
	}
	param, field, nested := strings.Cut(where, ".")
	v := r.Spec.Inputs[param]
	if !nested || v == "" {
		return v
	}
	var m map[string]any
	if json.Unmarshal([]byte(v), &m) != nil {
		return ""
	}
	switch x := m[field].(type) {
	case string:
		return x
	case float64:
		if x == 0 {
			return "" // GitLab iids start at 1: 0 is "none"
		}
		return fmt.Sprint(int64(x))
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

// refsOf are the refs of run r's flow (any stage declaring them).
func (ix *index) refsOf(r *v1alpha1.Run) map[string]string {
	for _, f := range all[*v1alpha1.Flow](ix, "Flow") {
		if f.Namespace != r.Namespace || f.Name != r.Spec.Flow {
			continue
		}
		for _, st := range f.Spec.Stages {
			if len(st.Refs) > 0 {
				return st.Refs
			}
		}
	}
	return nil
}

func (ix *index) adaptRun(r *v1alpha1.Run) dAdaptRun {
	return dAdaptRun{Name: r.Name, URL: flowRunPath(r.Namespace, r.Spec.Flow, r.Name), State: string(r.Status.State),
		Mode: refOf(r, ix.refsOf(r), "mode"), At: ts(r.Status.StartedAt), Run: r.Namespace + "/" + r.Name, Links: ix.linksOf(r)}
}

// linksOf are where run r is seen in other tools: its flow's links, with its params filled in (a
// link naming a param the run does not have is left out).
func (ix *index) linksOf(r *v1alpha1.Run) []dLink {
	var out []dLink
	params := linkParams(r, time.Now())
	for _, f := range all[*v1alpha1.Flow](ix, "Flow") {
		if f.Namespace != r.Namespace || f.Name != r.Spec.Flow {
			continue
		}
		for _, st := range f.Spec.Stages {
			titles := make([]string, 0, len(st.Links))
			for t := range st.Links {
				titles = append(titles, t)
			}
			slices.Sort(titles)
			for _, t := range titles {
				if u := withParams(st.Links[t], params); !strings.Contains(u, "${") {
					out = append(out, dLink{Title: t, URL: u})
				}
			}
		}
	}
	return out
}

// adaptOf is the red path of merge request iid of app's project, nil when its checks never failed
// and no agent ran on it.
func (ix *index) adaptOf(app *v1alpha1.App, project, iid string, check *v1alpha1.Check) *dAdapt {
	a := &dAdapt{}
	if check != nil {
		for _, cr := range check.Status.Runs {
			if cr.State == v1alpha1.Failed {
				a.Failed = &dAdaptRun{Name: cr.Name, URL: cr.URL, State: string(cr.State), At: ts(cr.StartedAt)}
				break
			}
		}
	}
	// the agent's plan: the latest run naming this merge request
	var plan *v1alpha1.Run
	var runs []*v1alpha1.Run
	for _, r := range all[*v1alpha1.Run](ix, "Run") {
		if r.Namespace != app.Namespace {
			continue
		}
		refs := ix.refsOf(r)
		if refs == nil || refOf(r, refs, "project") != project {
			continue
		}
		runs = append(runs, r)
		if refOf(r, refs, "change") == iid && (plan == nil || ts(r.Status.StartedAt) > ts(plan.Status.StartedAt)) {
			plan = r
		}
	}
	if plan != nil {
		p := ix.adaptRun(plan)
		a.Plan = &p
	}
	// the plan issue: the app's issue this merge request is mentioned in, opened since the plan
	// started (it wrote it), else since the first failed check still kept (older runs are pruned)
	since := ""
	if a.Plan != nil {
		since = a.Plan.At
	} else if a.Failed != nil {
		since = a.Failed.At
	}
	var issue *v1alpha1.WorkItem
	for _, w := range all[*v1alpha1.WorkItem](ix, "WorkItem") {
		if w.Namespace != app.Namespace || w.Spec.Provider != "gitlab" || w.Labels[v1alpha1.LabelApp] != app.Name ||
			!slices.Contains(w.Status.MentionedIn, "!"+iid) {
			continue
		}
		if since != "" && ts(w.Status.StartedAt) < since {
			continue
		}
		if issue == nil || ts(w.Status.StartedAt) > ts(issue.Status.StartedAt) {
			issue = w
		}
	}
	if issue != nil {
		a.Issue = &dAdaptIssue{IID: issue.Status.Number, Author: issue.Status.Identifiers["author"], Title: issue.Status.Title, URL: firstURL(issue.Status.Links), State: issue.Status.TicketState}
		num := strings.TrimPrefix(issue.Status.Number, "#")
		// the agent's fixes: its runs on the plan issue
		var fixes []*v1alpha1.Run
		for _, r := range runs {
			if refOf(r, ix.refsOf(r), "issue") == num {
				fixes = append(fixes, r)
			}
		}
		slices.SortFunc(fixes, func(x, y *v1alpha1.Run) int { return strings.Compare(ts(x.Status.StartedAt), ts(y.Status.StartedAt)) })
		for _, r := range fixes {
			a.Fixes = append(a.Fixes, ix.adaptRun(r))
		}
		// the approval: the last command on the issue before the first fix started (the one that
		// started it), or the last one when no fix has started yet
		for _, c := range issue.Status.Commands {
			at := tsv(c.At)
			if len(fixes) > 0 && at > ts(fixes[0].Status.StartedAt) {
				break
			}
			if len(fixes) > 0 {
				a.Approval = &dAdaptCommand{Command: "/" + c.Command, By: c.By, At: at, URL: c.URL}
			}
		}
	}
	if len(a.Fixes) > 0 && check != nil {
		// the checks of what the fix pushed: the latest run started after the last fix started
		last := a.Fixes[len(a.Fixes)-1].At
		for _, cr := range check.Status.Runs {
			if ts(cr.StartedAt) > last {
				a.Checks = &dAdaptRun{Name: cr.Name, URL: cr.URL, State: string(cr.State), At: ts(cr.StartedAt)}
			}
		}
	}
	if a.Failed == nil && a.Plan == nil {
		return nil
	}
	return a
}

// dAgentRun is one run of an agent on an app's code: the merge request or issue it worked on.
type dAgentRun struct {
	dAdaptRun
	Change string `json:"change,omitempty"`
	Issue  string `json:"issue,omitempty"`
}

// agentRuns are the runs in app's namespace whose flow names app's project (the runs adaptOf
// reads), newest first.
func (ix *index) agentRuns(app *v1alpha1.App) []dAgentRun {
	out := []dAgentRun{}
	for _, r := range all[*v1alpha1.Run](ix, "Run") {
		if r.Namespace != app.Namespace {
			continue
		}
		refs := ix.refsOf(r)
		if refs == nil || app.Spec.GitlabPath == "" || refOf(r, refs, "project") != app.Spec.GitlabPath {
			continue
		}
		out = append(out, dAgentRun{dAdaptRun: ix.adaptRun(r), Change: refOf(r, refs, "change"), Issue: refOf(r, refs, "issue")})
	}
	slices.SortFunc(out, func(x, y dAgentRun) int { return strings.Compare(y.At, x.At) })
	return out
}

// linkParams are what a run's links can name: its params, and the time it ran, in Unix
// milliseconds ("run.start-ms", "run.end-ms": from a minute before it started to five minutes
// after it finished, or from now while it runs), for a tool to open on that time.
func linkParams(r *v1alpha1.Run, now time.Time) map[string]string {
	params := make(map[string]string, len(r.Spec.Inputs)+2)
	for k, v := range r.Spec.Inputs {
		params[k] = v
	}
	if r.Status.StartedAt == nil {
		return params
	}
	end := now
	if r.Status.FinishedAt != nil {
		end = r.Status.FinishedAt.Time
	}
	params["run.start-ms"] = strconv.FormatInt(r.Status.StartedAt.Add(-time.Minute).UnixMilli(), 10)
	params["run.end-ms"] = strconv.FormatInt(end.Add(5*time.Minute).UnixMilli(), 10)
	return params
}
