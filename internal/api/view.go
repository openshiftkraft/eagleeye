// Package api is the read API: it turns EagleEye objects into the views the console plugin and
// the MCP server show, each step resolved to the objects and links behind it.
package api

import (
	"context"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

type RunSummary struct {
	Namespace  string         `json:"namespace"`
	Name       string         `json:"name"`
	Title      string         `json:"title"`
	State      v1alpha1.State `json:"state"`
	Reason     string         `json:"reason,omitempty"`
	StartedAt  *metav1.Time   `json:"startedAt,omitempty"`
	FinishedAt *metav1.Time   `json:"finishedAt,omitempty"`
	Apps       int            `json:"apps"`
}

type RunView struct {
	RunSummary
	Advisory *AdvisoryView       `json:"advisory,omitempty"`
	Impact   *v1alpha1.RunImpact `json:"impact,omitempty"`
	Ticket   *TicketView         `json:"ticket,omitempty"`
	Steps    []StepView          `json:"steps"`
	AppRuns  []AppRunView        `json:"appRuns"`
	Links    []v1alpha1.Link     `json:"links,omitempty"`
	Details  map[string]string   `json:"details,omitempty"`
}

type AdvisoryView struct {
	Name         string          `json:"name"`
	Package      string          `json:"package"`
	FixedVersion string          `json:"fixedVersion"`
	CVE          string          `json:"cve,omitempty"`
	Severity     string          `json:"severity,omitempty"`
	Links        []v1alpha1.Link `json:"links,omitempty"`
}

type TicketView struct {
	Number      string          `json:"number"`
	TicketState string          `json:"ticketState,omitempty"`
	State       v1alpha1.State  `json:"state"`
	Links       []v1alpha1.Link `json:"links,omitempty"`
}

type AppRunView struct {
	Name       string                   `json:"name"`
	App        string                   `json:"app"`
	GitlabPath string                   `json:"gitlabPath,omitempty"`
	State      v1alpha1.State           `json:"state"`
	Reason     string                   `json:"reason,omitempty"`
	Policy     *v1alpha1.PolicySnapshot `json:"policy,omitempty"`
	Ticket     *TicketView              `json:"ticket,omitempty"`
	Steps      []StepView               `json:"steps"`
	Links      []v1alpha1.Link          `json:"links,omitempty"`
	Details    map[string]string        `json:"details,omitempty"`
}

// StepView is one step with what it needs to be shown: who acted, what the tool said, where it
// happened, and (Verify) the checks behind it.
type StepView struct {
	Name       string            `json:"name"`
	State      v1alpha1.State    `json:"state"`
	Reason     string            `json:"reason,omitempty"`
	Summary    string            `json:"summary,omitempty"`
	By         string            `json:"by,omitempty"`
	FinishedAt *metav1.Time      `json:"finishedAt,omitempty"`
	Links      []v1alpha1.Link   `json:"links,omitempty"`
	Items      []ItemView        `json:"items,omitempty"`
	Details    map[string]string `json:"details,omitempty"`
}

type ItemView struct {
	Name    string          `json:"name"`
	State   v1alpha1.State  `json:"state"`
	Summary string          `json:"summary,omitempty"`
	Links   []v1alpha1.Link `json:"links,omitempty"`
}

// ListRuns returns every Run the reader can see, newest first.
func ListRuns(ctx context.Context, c client.Reader) ([]RunSummary, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	out := []RunSummary{}
	for _, r := range all[*v1alpha1.Run](ix, "Run") {
		out = append(out, ix.summary(r))
	}
	slices.SortFunc(out, func(a, b RunSummary) int { return newestFirst(a.StartedAt, b.StartedAt) })
	return out, nil
}

func (ix *index) summary(r *v1alpha1.Run) RunSummary {
	return RunSummary{
		Namespace:  r.Namespace,
		Name:       r.Name,
		Title:      ix.title(r),
		State:      r.Status.State,
		Reason:     r.Status.Reason,
		StartedAt:  r.Status.StartedAt,
		FinishedAt: r.Status.FinishedAt,
		Apps:       len(r.Status.AppRuns),
	}
}

// GetRun builds the view of one Run from every object in its namespace.
func GetRun(ctx context.Context, c client.Reader, ns, name string) (*RunView, error) {
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	run, ok := get[*v1alpha1.Run](ix, ns, "Run/"+name)
	if !ok {
		var r v1alpha1.Run // surfaces the API's NotFound / Forbidden
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &r); err != nil {
			return nil, err
		}
		run = &r
	}
	v := &RunView{
		RunSummary: ix.summary(run),
		Impact:     run.Status.Impact,
		Ticket:     ix.ticket(ns, run.Status.Ticket),
		Steps:      ix.steps(ns, run.Status.Steps, ""),
		AppRuns:    []AppRunView{},
		Links:      run.Status.Links,
		Details:    run.Status.Identifiers,
	}
	if adv, ok := get[*v1alpha1.Advisory](ix, ns, "Advisory/"+run.Status.Advisory); ok {
		v.Advisory = &AdvisoryView{
			Name: adv.Name, Package: adv.Status.Package, FixedVersion: adv.Status.FixedVersion,
			CVE: adv.Status.CVE, Severity: adv.Status.Severity, Links: adv.Status.Links,
		}
	}
	for _, arName := range run.Status.AppRuns {
		ar, ok := get[*v1alpha1.AppRun](ix, ns, "AppRun/"+arName)
		if !ok {
			continue
		}
		av := AppRunView{
			Name: ar.Name, App: ar.Spec.App, State: ar.Status.State, Reason: ar.Status.Reason,
			Policy: ar.Status.Policy, Ticket: ix.ticket(ns, ar.Status.Ticket),
			Steps: ix.steps(ns, ar.Status.Steps, ar.Status.Change),
			Links: ar.Status.Links, Details: ar.Status.Identifiers,
		}
		if app, ok := get[*v1alpha1.App](ix, ns, "App/"+ar.Spec.App); ok {
			av.GitlabPath = app.Spec.GitlabPath
		}
		v.AppRuns = append(v.AppRuns, av)
	}
	return v, nil
}

// steps resolves each step's ref; change is the AppRun's Change, whose checks go under Verify.
func (ix *index) steps(ns string, steps []v1alpha1.StepStatus, change string) []StepView {
	out := make([]StepView, 0, len(steps))
	for _, s := range steps {
		sv := StepView{Name: s.Step, State: s.State, Reason: s.Reason, Links: s.Links}
		if o, ok := ix.objs[ns+"/"+s.Ref]; ok {
			fill(&sv, o)
		}
		if s.Step == "Verify" && change != "" && s.State != v1alpha1.Skipped {
			for _, ch := range all[*v1alpha1.Check](ix, "Check") {
				if ch.Namespace == ns && ch.Spec.Change == change {
					sv.Items = append(sv.Items, ItemView{
						Name: checkName(ch.Spec.Kind), State: ch.Status.State,
						Summary: ch.Status.Summary, Links: ch.Status.Links,
					})
				}
			}
		}
		out = append(out, sv)
	}
	return out
}

func checkName(kind string) string {
	switch kind {
	case "verify":
		return "Build and tests"
	case "ephemeralSmoke":
		return "Smoke tests"
	case "prPipeline":
		return "MR pipeline"
	case "sbomVerify":
		return "SBOM"
	}
	return kind
}

// fill adds what the step's object knows: summary, actor, links (the step's own first), details.
func fill(sv *StepView, o client.Object) {
	var st *v1alpha1.Status
	switch x := o.(type) {
	case *v1alpha1.AgentRun:
		st, sv.Summary = &x.Status.Status, x.Status.Summary
	case *v1alpha1.WorkItem:
		st, sv.Summary = &x.Status.Status, strings.TrimSpace(x.Status.Number+" "+x.Status.TicketState)
	case *v1alpha1.Gate:
		st = &x.Status.Status
		switch x.Status.DecidedBy {
		case "person", "eda":
			sv.By = x.Status.Decider
		case "policy":
			sv.By = "policy"
		}
	case *v1alpha1.Change:
		st = &x.Status.Status
		if m := x.Status.Merge; m != nil {
			sv.By = m.Actor
		}
	case *v1alpha1.Build:
		st, sv.Summary = &x.Status.Status, x.Status.BuildState
	case *v1alpha1.Deployment:
		st, sv.Summary = &x.Status.Status, strings.TrimSpace(x.Status.Sync+" "+x.Status.Health)
	case *v1alpha1.Advisory:
		st = &x.Status.Status
	default:
		return
	}
	sv.FinishedAt = st.FinishedAt
	sv.Details = st.Identifiers
	sv.Links = mergeLinks(sv.Links, st.Links)
}

func mergeLinks(a, b []v1alpha1.Link) []v1alpha1.Link {
	for _, l := range b {
		if !slices.ContainsFunc(a, func(x v1alpha1.Link) bool { return x.URL == l.URL }) {
			a = append(a, l)
		}
	}
	return a
}
