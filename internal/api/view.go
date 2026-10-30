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
	var runs v1alpha1.RunList
	if err := c.List(ctx, &runs); err != nil {
		return nil, err
	}
	out := make([]RunSummary, 0, len(runs.Items))
	for i := range runs.Items {
		r := &runs.Items[i]
		var adv v1alpha1.Advisory
		if r.Status.Advisory != "" {
			_ = c.Get(ctx, client.ObjectKey{Namespace: r.Namespace, Name: r.Status.Advisory}, &adv)
		}
		out = append(out, summary(r, &adv))
	}
	slices.SortFunc(out, func(a, b RunSummary) int {
		return -strings.Compare(timeKey(a.StartedAt), timeKey(b.StartedAt))
	})
	return out, nil
}

func timeKey(t *metav1.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05")
}

func summary(r *v1alpha1.Run, adv *v1alpha1.Advisory) RunSummary {
	return RunSummary{
		Namespace:  r.Namespace,
		Name:       r.Name,
		Title:      title(r, adv),
		State:      r.Status.State,
		Reason:     r.Status.Reason,
		StartedAt:  r.Status.StartedAt,
		FinishedAt: r.Status.FinishedAt,
		Apps:       len(r.Status.AppRuns),
	}
}

// title names a run by what it remediates: "woodstox-core 6.0.3.rhlw-00001".
func title(r *v1alpha1.Run, adv *v1alpha1.Advisory) string {
	if adv == nil || adv.Status.Package == "" {
		return r.Name
	}
	pkg := adv.Status.Package
	if i := strings.LastIndex(pkg, "/"); i >= 0 {
		pkg = pkg[i+1:]
	}
	return strings.TrimSpace(pkg + " " + adv.Status.FixedVersion)
}

// GetRun builds the view of one Run from every object in its namespace.
func GetRun(ctx context.Context, c client.Reader, ns, name string) (*RunView, error) {
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	run, ok := ix.objs["Run/"+name].(*v1alpha1.Run)
	if !ok {
		var r v1alpha1.Run // surfaces the API's NotFound / Forbidden
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &r); err != nil {
			return nil, err
		}
		run = &r
	}
	adv, _ := ix.objs["Advisory/"+run.Status.Advisory].(*v1alpha1.Advisory)
	v := &RunView{
		RunSummary: summary(run, adv),
		Impact:     run.Status.Impact,
		Ticket:     ix.ticket(run.Status.Ticket),
		Steps:      ix.steps(run.Status.Steps, ""),
		AppRuns:    []AppRunView{},
		Links:      run.Status.Links,
		Details:    run.Status.Identifiers,
	}
	if adv != nil {
		v.Advisory = &AdvisoryView{
			Package: adv.Status.Package, FixedVersion: adv.Status.FixedVersion,
			CVE: adv.Status.CVE, Severity: adv.Status.Severity, Links: adv.Status.Links,
		}
	}
	for _, arName := range run.Status.AppRuns {
		ar, ok := ix.objs["AppRun/"+arName].(*v1alpha1.AppRun)
		if !ok {
			continue
		}
		av := AppRunView{
			Name: ar.Name, App: ar.Spec.App, State: ar.Status.State, Reason: ar.Status.Reason,
			Policy: ar.Status.Policy, Ticket: ix.ticket(ar.Status.Ticket),
			Steps: ix.steps(ar.Status.Steps, ar.Status.Change),
			Links: ar.Status.Links, Details: ar.Status.Identifiers,
		}
		if app, ok := ix.objs["App/"+ar.Spec.App].(*v1alpha1.App); ok {
			av.GitlabPath = app.Spec.GitlabPath
		}
		v.AppRuns = append(v.AppRuns, av)
	}
	return v, nil
}

type index struct {
	objs   map[string]client.Object
	checks []*v1alpha1.Check
}

func load(ctx context.Context, c client.Reader, ns string) (*index, error) {
	ix := &index{objs: map[string]client.Object{}}
	lists := []client.ObjectList{
		&v1alpha1.RunList{}, &v1alpha1.AdvisoryList{}, &v1alpha1.AppList{}, &v1alpha1.AppRunList{},
		&v1alpha1.WorkItemList{}, &v1alpha1.AgentRunList{}, &v1alpha1.ChangeList{}, &v1alpha1.CheckList{},
		&v1alpha1.GateList{}, &v1alpha1.BuildList{}, &v1alpha1.DeploymentList{},
	}
	for _, l := range lists {
		if err := c.List(ctx, l, client.InNamespace(ns)); err != nil {
			return nil, err
		}
	}
	add := func(kind string, o client.Object) { ix.objs[kind+"/"+o.GetName()] = o }
	for _, l := range lists {
		switch l := l.(type) {
		case *v1alpha1.RunList:
			for i := range l.Items {
				add("Run", &l.Items[i])
			}
		case *v1alpha1.AdvisoryList:
			for i := range l.Items {
				add("Advisory", &l.Items[i])
			}
		case *v1alpha1.AppList:
			for i := range l.Items {
				add("App", &l.Items[i])
			}
		case *v1alpha1.AppRunList:
			for i := range l.Items {
				add("AppRun", &l.Items[i])
			}
		case *v1alpha1.WorkItemList:
			for i := range l.Items {
				add("WorkItem", &l.Items[i])
			}
		case *v1alpha1.AgentRunList:
			for i := range l.Items {
				add("AgentRun", &l.Items[i])
			}
		case *v1alpha1.ChangeList:
			for i := range l.Items {
				add("Change", &l.Items[i])
			}
		case *v1alpha1.CheckList:
			for i := range l.Items {
				add("Check", &l.Items[i])
				ix.checks = append(ix.checks, &l.Items[i])
			}
		case *v1alpha1.GateList:
			for i := range l.Items {
				add("Gate", &l.Items[i])
			}
		case *v1alpha1.BuildList:
			for i := range l.Items {
				add("Build", &l.Items[i])
			}
		case *v1alpha1.DeploymentList:
			for i := range l.Items {
				add("Deployment", &l.Items[i])
			}
		}
	}
	return ix, nil
}

func (ix *index) ticket(name string) *TicketView {
	wi, ok := ix.objs["WorkItem/"+name].(*v1alpha1.WorkItem)
	if !ok {
		return nil
	}
	return &TicketView{Number: wi.Status.Number, TicketState: wi.Status.TicketState, State: wi.Status.State, Links: wi.Status.Links}
}

// steps resolves each step's ref; change is the AppRun's Change, whose checks go under Verify.
func (ix *index) steps(steps []v1alpha1.StepStatus, change string) []StepView {
	out := make([]StepView, 0, len(steps))
	for _, s := range steps {
		sv := StepView{Name: s.Step, State: s.State, Reason: s.Reason, Links: s.Links}
		if o, ok := ix.objs[s.Ref]; ok {
			ix.fill(&sv, o)
		}
		if s.Step == "Verify" && change != "" && s.State != v1alpha1.Skipped {
			for _, ch := range ix.checks {
				if ch.Spec.Change == change {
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
func (ix *index) fill(sv *StepView, o client.Object) {
	var st *v1alpha1.Status
	switch x := o.(type) {
	case *v1alpha1.AgentRun:
		st, sv.Summary = &x.Status.Status, x.Status.Summary
	case *v1alpha1.WorkItem:
		st, sv.Summary = &x.Status.Status, strings.TrimSpace(x.Status.Number+" "+x.Status.TicketState)
	case *v1alpha1.Gate:
		st = &x.Status.Status
		switch x.Status.DecidedBy {
		case "person":
			sv.By = x.Status.Decider
		case "policy":
			sv.By = "policy"
		case "eda":
			sv.By = x.Status.Decider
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
	for _, l := range st.Links {
		if !slices.ContainsFunc(sv.Links, func(x v1alpha1.Link) bool { return x.URL == l.URL }) {
			sv.Links = append(sv.Links, l)
		}
	}
}
