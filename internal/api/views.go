package api

import (
	"context"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// ---------------------------------------------------------------- impact

// ImpactSummary is one fixed artifact and how far it reaches.
type ImpactSummary struct {
	Namespace      string `json:"namespace"`
	Name           string `json:"name"`
	Title          string `json:"title"`
	CVE            string `json:"cve,omitempty"`
	Severity       string `json:"severity,omitempty"`
	Affected       int32  `json:"affected"`
	AO             int32  `json:"ao"`
	Renovate       int32  `json:"renovate"`
	PolicyFailures int32  `json:"policyFailures"`
	// VulnerableRunning counts environments whose running image still has a vulnerable version.
	VulnerableRunning int            `json:"vulnerableRunning"`
	State             v1alpha1.State `json:"state"`
	Reason            string         `json:"reason,omitempty"`
	StartedAt         *metav1.Time   `json:"startedAt,omitempty"`
}

type ImpactView struct {
	ImpactSummary
	Package      string            `json:"package"`
	FixedVersion string            `json:"fixedVersion"`
	SBOMLabel    string            `json:"sbomLabel,omitempty"`
	Links        []v1alpha1.Link   `json:"links,omitempty"`
	Runs         []RunSummary      `json:"runs"`
	Apps         []ImpactApp       `json:"apps"`
	Running      []EnvImpact       `json:"running"`
	ImpactLinks  []v1alpha1.Link   `json:"impactLinks,omitempty"`
	Details      map[string]string `json:"details,omitempty"`
}

// ImpactApp is one app found using the artifact, and what was decided for it.
type ImpactApp struct {
	App         string          `json:"app"`
	GitlabPath  string          `json:"gitlabPath,omitempty"`
	Versions    []string        `json:"versions,omitempty"`
	Owner       string          `json:"owner,omitempty"`
	Approval    string          `json:"approval,omitempty"`
	PolicyValid bool            `json:"policyValid"`
	PolicyError string          `json:"policyError,omitempty"`
	Outcome     string          `json:"outcome,omitempty"`
	State       v1alpha1.State  `json:"state"`
	Reason      string          `json:"reason,omitempty"`
	Run         *RunRef         `json:"run,omitempty"`
	Links       []v1alpha1.Link `json:"links,omitempty"`
}

func ListImpact(ctx context.Context, c client.Reader) ([]ImpactSummary, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	out := []ImpactSummary{}
	for _, adv := range all[*v1alpha1.Advisory](ix, "Advisory") {
		out = append(out, ix.impactSummary(adv))
	}
	slices.SortFunc(out, func(a, b ImpactSummary) int { return newestFirst(a.StartedAt, b.StartedAt) })
	return out, nil
}

func (ix *index) runsOf(adv *v1alpha1.Advisory) []*v1alpha1.Run {
	var out []*v1alpha1.Run
	for _, r := range all[*v1alpha1.Run](ix, "Run") {
		if r.Namespace == adv.Namespace && r.Status.Advisory == adv.Name {
			out = append(out, r)
		}
	}
	return out
}

func (ix *index) impactSummary(adv *v1alpha1.Advisory) ImpactSummary {
	s := ImpactSummary{
		Namespace: adv.Namespace, Name: adv.Name, Title: advisoryTitle(adv),
		CVE: adv.Status.CVE, Severity: adv.Status.Severity, State: v1alpha1.Pending,
	}
	var states []v1alpha1.State
	for _, r := range ix.runsOf(adv) {
		if im := r.Status.Impact; im != nil {
			s.Affected += im.Affected
			s.AO += im.Classified.AO
			s.Renovate += im.Classified.Renovate
			s.PolicyFailures += im.Classified.PolicyFailures
		}
		states = append(states, r.Status.State)
		if s.StartedAt == nil || newestFirst(r.Status.StartedAt, s.StartedAt) < 0 {
			s.StartedAt = r.Status.StartedAt
		}
		if len(states) == 1 {
			s.Reason = r.Status.Reason
		}
	}
	if len(states) > 0 {
		s.State = v1alpha1.Worst(states...)
	}
	for _, e := range ix.running(adv) {
		if e.Status == "vulnerable" {
			s.VulnerableRunning++
		}
	}
	return s
}

func GetImpact(ctx context.Context, c client.Reader, ns, name string) (*ImpactView, error) {
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	adv, ok := get[*v1alpha1.Advisory](ix, ns, "Advisory/"+name)
	if !ok {
		return nil, notFound("advisories", name)
	}
	v := &ImpactView{
		ImpactSummary: ix.impactSummary(adv),
		Package:       adv.Status.Package, FixedVersion: adv.Status.FixedVersion,
		Links: adv.Status.Links, Runs: []RunSummary{}, Apps: []ImpactApp{}, Details: adv.Status.Identifiers,
		Running: ix.running(adv),
	}
	if v.Running == nil {
		v.Running = []EnvImpact{}
	}
	for _, r := range ix.runsOf(adv) {
		v.Runs = append(v.Runs, ix.summary(r))
		if r.Status.Impact != nil && v.SBOMLabel == "" {
			v.SBOMLabel = r.Status.Impact.SBOMLabel
		}
		for _, s := range r.Status.Steps {
			if s.Step == "Impact" || s.Step == "Classify" {
				v.ImpactLinks = mergeLinks(v.ImpactLinks, s.Links)
			}
		}
		for _, arName := range r.Status.AppRuns {
			ar, ok := get[*v1alpha1.AppRun](ix, ns, "AppRun/"+arName)
			if !ok {
				continue
			}
			ia := ImpactApp{
				App: ar.Spec.App, State: ar.Status.State, Reason: ar.Status.Reason,
				Run: ix.runRef(ns, r.Name), PolicyValid: true,
			}
			if im := ar.Status.Impact; im != nil {
				ia.Outcome = im.Outcome
				for _, p := range im.MatchedPurls {
					if _, ver, ok := strings.Cut(p, "@"); ok {
						ia.Versions = append(ia.Versions, ver)
					}
				}
			}
			if app, ok := get[*v1alpha1.App](ix, ns, "App/"+ar.Spec.App); ok {
				ia.GitlabPath = app.Spec.GitlabPath
				ia.Links = app.Status.Links
				if p := app.Status.Policy; p != nil {
					ia.Owner, ia.Approval, ia.PolicyValid, ia.PolicyError = p.RemediationOwner, p.Approval, p.Valid, p.Error
				}
			}
			v.Apps = append(v.Apps, ia)
		}
	}
	slices.SortFunc(v.Runs, func(a, b RunSummary) int { return newestFirst(a.StartedAt, b.StartedAt) })
	return v, nil
}

// ---------------------------------------------------------------- apps

type AppSummary struct {
	Namespace   string         `json:"namespace"`
	Name        string         `json:"name"`
	GitlabPath  string         `json:"gitlabPath"`
	Owner       string         `json:"owner,omitempty"`
	Approval    string         `json:"approval,omitempty"`
	PolicyValid bool           `json:"policyValid"`
	PolicyError string         `json:"policyError,omitempty"`
	Health      string         `json:"health,omitempty"`
	LastRun     *AppRunRef     `json:"lastRun,omitempty"`
	State       v1alpha1.State `json:"state"`
}

type AppView struct {
	AppSummary
	Links       []v1alpha1.Link   `json:"links,omitempty"`
	Deployments []DeploymentView  `json:"deployments"`
	Runs        []AppRunRef       `json:"runs"`
	Details     map[string]string `json:"details,omitempty"`
}

type DeploymentView struct {
	Environment string            `json:"environment"`
	Sync        string            `json:"sync,omitempty"`
	Health      string            `json:"health,omitempty"`
	State       v1alpha1.State    `json:"state"`
	FinishedAt  *metav1.Time      `json:"finishedAt,omitempty"`
	Links       []v1alpha1.Link   `json:"links,omitempty"`
	Details     map[string]string `json:"details,omitempty"`
}

// AppRunRef is what one run did for one app.
type AppRunRef struct {
	Run        RunRef          `json:"run"`
	State      v1alpha1.State  `json:"state"`
	Reason     string          `json:"reason,omitempty"`
	Outcome    string          `json:"outcome,omitempty"`
	StartedAt  *metav1.Time    `json:"startedAt,omitempty"`
	FinishedAt *metav1.Time    `json:"finishedAt,omitempty"`
	Change     *v1alpha1.Link  `json:"change,omitempty"`
	MergedBy   string          `json:"mergedBy,omitempty"`
	Ticket     *TicketView     `json:"ticket,omitempty"`
	Links      []v1alpha1.Link `json:"links,omitempty"`
}

func ListApps(ctx context.Context, c client.Reader) ([]AppSummary, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	out := []AppSummary{}
	for _, app := range all[*v1alpha1.App](ix, "App") {
		out = append(out, ix.appSummary(app))
	}
	slices.SortFunc(out, func(a, b AppSummary) int {
		return strings.Compare(a.Name+"/"+a.Namespace, b.Name+"/"+b.Namespace)
	})
	return out, nil
}

func (ix *index) appSummary(app *v1alpha1.App) AppSummary {
	s := AppSummary{Namespace: app.Namespace, Name: app.Name, GitlabPath: app.Spec.GitlabPath, State: app.Status.State}
	if p := app.Status.Policy; p != nil {
		s.Owner, s.Approval, s.PolicyValid, s.PolicyError = p.RemediationOwner, p.Approval, p.Valid, p.Error
	}
	for _, d := range ix.deployments(app) {
		if d.Environment == "default" || s.Health == "" {
			s.Health = d.Health
		}
	}
	if runs := ix.appRuns(app); len(runs) > 0 {
		s.LastRun = &runs[0]
	}
	return s
}

func (ix *index) deployments(app *v1alpha1.App) []DeploymentView {
	var out []DeploymentView
	for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
		if d.Namespace == app.Namespace && d.Spec.App == app.Name {
			out = append(out, DeploymentView{
				Environment: d.Spec.Environment, Sync: d.Status.Sync, Health: d.Status.Health,
				State: d.Status.State, FinishedAt: d.Status.FinishedAt, Links: d.Status.Links, Details: d.Status.Identifiers,
			})
		}
	}
	slices.SortFunc(out, func(a, b DeploymentView) int { return strings.Compare(a.Environment, b.Environment) })
	return out
}

// appRuns lists what each run did for app, newest first.
func (ix *index) appRuns(app *v1alpha1.App) []AppRunRef {
	var out []AppRunRef
	for _, ar := range all[*v1alpha1.AppRun](ix, "AppRun") {
		if ar.Namespace != app.Namespace || ar.Spec.App != app.Name {
			continue
		}
		ref := ix.runRef(ar.Namespace, ar.Spec.Run)
		if ref == nil {
			continue
		}
		r := AppRunRef{
			Run: *ref, State: ar.Status.State, Reason: ar.Status.Reason,
			StartedAt: ar.Status.StartedAt, FinishedAt: ar.Status.FinishedAt,
			Ticket: ix.ticket(ar.Namespace, ar.Status.Ticket), Links: ar.Status.Links,
		}
		if ar.Status.Impact != nil {
			r.Outcome = ar.Status.Impact.Outcome
		}
		if ch, ok := get[*v1alpha1.Change](ix, ar.Namespace, "Change/"+ar.Status.Change); ok {
			if len(ch.Status.Links) > 0 {
				r.Change = &ch.Status.Links[0]
			}
			if ch.Status.Merge != nil {
				r.MergedBy = mergerOf(ch.Status.Merge)
			}
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b AppRunRef) int { return newestFirst(a.StartedAt, b.StartedAt) })
	return out
}

func GetApp(ctx context.Context, c client.Reader, ns, name string) (*AppView, error) {
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	app, ok := get[*v1alpha1.App](ix, ns, "App/"+name)
	if !ok {
		return nil, notFound("apps", name)
	}
	v := &AppView{
		AppSummary: ix.appSummary(app), Links: app.Status.Links,
		Deployments: ix.deployments(app), Runs: ix.appRuns(app), Details: app.Status.Identifiers,
	}
	if v.Deployments == nil {
		v.Deployments = []DeploymentView{}
	}
	if v.Runs == nil {
		v.Runs = []AppRunRef{}
	}
	return v, nil
}

// ---------------------------------------------------------------- tickets

// TicketRow is a parent incident (a run) with its children (one per app).
type TicketRow struct {
	Namespace   string          `json:"namespace"`
	Number      string          `json:"number"`
	Role        string          `json:"role"`
	Title       string          `json:"title"`
	TicketState string          `json:"ticketState,omitempty"`
	State       v1alpha1.State  `json:"state"`
	Comments    int32           `json:"comments,omitempty"`
	Links       []v1alpha1.Link `json:"links,omitempty"`
	Run         *RunRef         `json:"run,omitempty"`
	App         string          `json:"app,omitempty"`
	OpenedAt    *metav1.Time    `json:"openedAt,omitempty"`
	Children    []TicketRow     `json:"children,omitempty"`
}

func ListTickets(ctx context.Context, c client.Reader) ([]TicketRow, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	rows := map[string]*TicketRow{} // namespace/name
	var parents []*TicketRow
	items := all[*v1alpha1.WorkItem](ix, "WorkItem")
	for _, wi := range items {
		row := &TicketRow{
			Namespace: wi.Namespace, Number: wi.Status.Number, Role: wi.Status.Role, Title: wi.Status.Title,
			TicketState: wi.Status.TicketState, State: wi.Status.State, Comments: wi.Status.Comments,
			Links: wi.Status.Links, OpenedAt: wi.Status.StartedAt,
		}
		for _, r := range all[*v1alpha1.Run](ix, "Run") {
			if r.Namespace == wi.Namespace && r.Status.Ticket == wi.Name {
				row.Run = ix.runRef(r.Namespace, r.Name)
			}
		}
		for _, ar := range all[*v1alpha1.AppRun](ix, "AppRun") {
			if ar.Namespace == wi.Namespace && ar.Status.Ticket == wi.Name {
				row.Run, row.App = ix.runRef(ar.Namespace, ar.Spec.Run), ar.Spec.App
			}
		}
		rows[wi.Namespace+"/"+wi.Name] = row
	}
	for _, wi := range items {
		row := rows[wi.Namespace+"/"+wi.Name]
		if p, ok := rows[wi.Namespace+"/"+wi.Status.Parent]; ok && wi.Status.Parent != "" {
			p.Children = append(p.Children, *row)
		}
	}
	for _, wi := range items {
		if wi.Status.Parent == "" {
			parents = append(parents, rows[wi.Namespace+"/"+wi.Name])
		}
	}
	out := make([]TicketRow, 0, len(parents))
	for _, p := range parents {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b TicketRow) int { return newestFirst(a.OpenedAt, b.OpenedAt) })
	return out, nil
}

func notFound(resource, name string) error {
	return apierrors.NewNotFound(schema.GroupResource{Group: v1alpha1.GroupVersion.Group, Resource: resource}, name)
}
