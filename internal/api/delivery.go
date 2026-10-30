package api

import (
	"context"
	"fmt"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Console paths of EagleEye's own views, for facts that link inside the plugin.
func sbomPath(ns, name string) string  { return fmt.Sprintf("/eagleeye/sboms/%s/%s", ns, name) }
func agentPath(ns, name string) string { return fmt.Sprintf("/eagleeye/agents/%s/%s", ns, name) }

func short(s string, n int) string {
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ---------------------------------------------------------------- traceability chain

// Fact is one thing a chain node shows; Path links inside the console, URL to a tool.
type Fact struct {
	Label string `json:"label"`
	Value string `json:"value"`
	URL   string `json:"url,omitempty"`
	Path  string `json:"path,omitempty"`
}

type ChainNode struct {
	Key    string          `json:"key"`
	Title  string          `json:"title"`
	State  v1alpha1.State  `json:"state"`
	Reason string          `json:"reason,omitempty"`
	Actor  *v1alpha1.Actor `json:"actor,omitempty"`
	At     *metav1.Time    `json:"at,omitempty"`
	Facts  []Fact          `json:"facts,omitempty"`
	Links  []v1alpha1.Link `json:"links,omitempty"`
}

type ChainLane struct {
	Title string      `json:"title"`
	Nodes []ChainNode `json:"nodes"`
}

type ChainSummary struct {
	Namespace string         `json:"namespace"`
	Name      string         `json:"name"`
	App       string         `json:"app"`
	Run       RunRef         `json:"run"`
	State     v1alpha1.State `json:"state"`
	Reason    string         `json:"reason,omitempty"`
	StartedAt *metav1.Time   `json:"startedAt,omitempty"`
}

type ChainView struct {
	ChainSummary
	Lanes []ChainLane `json:"lanes"`
}

func ListChains(ctx context.Context, c client.Reader) ([]ChainSummary, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	out := []ChainSummary{}
	for _, ar := range all[*v1alpha1.AppRun](ix, "AppRun") {
		if s, ok := ix.chainSummary(ar); ok {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b ChainSummary) int { return newestFirst(a.StartedAt, b.StartedAt) })
	return out, nil
}

func (ix *index) chainSummary(ar *v1alpha1.AppRun) (ChainSummary, bool) {
	ref := ix.runRef(ar.Namespace, ar.Spec.Run)
	if ref == nil {
		return ChainSummary{}, false
	}
	return ChainSummary{
		Namespace: ar.Namespace, Name: ar.Name, App: ar.Spec.App, Run: *ref,
		State: ar.Status.State, Reason: ar.Status.Reason, StartedAt: ar.Status.StartedAt,
	}, true
}

// GetChain lays out one AppRun end to end: the fix (from the trigger to the approval) and its
// delivery (merge, build, deploy, ticket closed), each node with who acted and its evidence.
func GetChain(ctx context.Context, c client.Reader, ns, name string) (*ChainView, error) {
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	ar, ok := get[*v1alpha1.AppRun](ix, ns, "AppRun/"+name)
	if !ok {
		return nil, notFound("appruns", name)
	}
	sum, ok := ix.chainSummary(ar)
	if !ok {
		return nil, notFound("runs", ar.Spec.Run)
	}
	run, _ := get[*v1alpha1.Run](ix, ns, "Run/"+ar.Spec.Run)
	steps := map[string]v1alpha1.StepStatus{}
	for _, s := range ar.Status.Steps {
		steps[s.Step] = s
	}
	runSteps := map[string]v1alpha1.StepStatus{}
	for _, s := range run.Status.Steps {
		runSteps[s.Step] = s
	}
	node := func(key, title string, s v1alpha1.StepStatus) ChainNode {
		n := ChainNode{Key: key, Title: title, State: s.State, Reason: s.Reason, Actor: s.Actor, Links: s.Links}
		if o, ok := ix.objs[ns+"/"+s.Ref]; ok {
			sv := StepView{}
			fill(&sv, o)
			n.At, n.Links = sv.FinishedAt, mergeLinks(n.Links, sv.Links)
		}
		return n
	}
	change, hasChange := get[*v1alpha1.Change](ix, ns, "Change/"+ar.Status.Change)

	// The fix
	trigger := node("trigger", "Trigger", runSteps["Trigger"])
	if adv, ok := get[*v1alpha1.Advisory](ix, ns, "Advisory/"+run.Status.Advisory); ok {
		trigger.Facts = append(trigger.Facts, Fact{Label: "Fixed artifact", Value: advisoryTitle(adv)})
		if adv.Status.CVE != "" {
			trigger.Facts = append(trigger.Facts, Fact{Label: "CVE", Value: adv.Status.CVE})
		}
	}
	impact := node("impact", "Impact", runSteps["Impact"])
	if im := ar.Status.Impact; im != nil {
		for _, p := range im.MatchedPurls {
			if _, ver, ok := strings.Cut(p, "@"); ok {
				impact.Facts = append(impact.Facts, Fact{Label: "Version found", Value: ver})
			}
		}
	}
	if run.Status.Impact != nil {
		impact.Facts = append(impact.Facts, Fact{Label: "SBOM label", Value: run.Status.Impact.SBOMLabel})
	}
	ticket := node("ticket", "Ticket", steps["Ticket"])
	if t := ix.ticket(ns, ar.Status.Ticket); t != nil {
		ticket.Facts = append(ticket.Facts, Fact{Label: "Incident", Value: t.Number})
	}
	fix := node("fix", "Fix", steps["Fix"])
	if a, ok := get[*v1alpha1.AgentRun](ix, ns, steps["Fix"].Ref); ok {
		fix.Facts = append(fix.Facts, Fact{Label: "Agent", Value: a.Spec.Agent, Path: agentPath(ns, a.Name)})
	}
	if hasChange {
		for _, cm := range change.Status.Commits {
			fix.Facts = append(fix.Facts, Fact{Label: "Commit", Value: short(cm.SHA, 8) + " " + cm.Title, URL: cm.URL})
		}
	}
	mr := ChainNode{Key: "mr", Title: "Merge request", State: v1alpha1.Skipped}
	if hasChange {
		mr.State = change.Status.State
		mr.Actor = &v1alpha1.Actor{Kind: "agent", Who: "impact-analyzer"}
		mr.At, mr.Links = change.Status.StartedAt, change.Status.Links
		mr.Facts = []Fact{
			{Label: "Title", Value: change.Status.Title},
			{Label: "Branch", Value: change.Status.SourceBranch + " → " + change.Status.TargetBranch},
		}
		if change.Status.HandoffValid {
			mr.Facts = append(mr.Facts, Fact{Label: "Agent handoff", Value: "valid"})
		}
	} else if steps["Fix"].Reason != "" {
		mr.Reason = steps["Fix"].Reason
	}
	verify := node("verify", "Verify", steps["Verify"])
	if a, ok := get[*v1alpha1.AgentRun](ix, ns, steps["Verify"].Ref); ok {
		verify.Facts = append(verify.Facts, Fact{Label: "Agent", Value: a.Spec.Agent, Path: agentPath(ns, a.Name)})
	}
	for _, ch := range all[*v1alpha1.Check](ix, "Check") {
		if hasChange && ch.Namespace == ns && ch.Spec.Change == change.Name {
			f := Fact{Label: checkName(ch.Spec.Kind), Value: ch.Status.Summary}
			if len(ch.Status.Links) > 0 {
				f.URL = ch.Status.Links[0].URL
			}
			verify.Facts = append(verify.Facts, f)
		}
	}
	approval := node("approval", "Approval", steps["Approval"])
	if p := ar.Status.Policy; p != nil && p.Approval != "" {
		approval.Facts = append(approval.Facts, Fact{Label: "Policy", Value: p.Approval})
	}

	// Delivery
	merge := node("merge", "Merge", steps["Merge"])
	if hasChange && change.Status.MergeCommit != nil {
		mc := change.Status.MergeCommit
		merge.Facts = append(merge.Facts, Fact{Label: "Commit on main", Value: short(mc.SHA, 8), URL: mc.URL})
	}
	build := node("build", "Build", steps["Build"])
	if b, ok := get[*v1alpha1.Build](ix, ns, steps["Build"].Ref); ok {
		for _, img := range b.Status.Images {
			f := Fact{Label: "Image", Value: img.Name + "@" + short(img.Digest, 12)}
			build.Facts = append(build.Facts, f)
			if img.SBOM != "" {
				build.Facts = append(build.Facts, Fact{Label: "SBOM", Value: img.SBOM, Path: sbomPath(ns, img.SBOM)})
			}
			if img.Signed != nil {
				build.Facts = append(build.Facts, Fact{Label: "Signed", Value: map[bool]string{true: "yes", false: "no"}[*img.Signed]})
			}
		}
	}
	deploy := node("deploy", "Deploy", steps["Deploy"])
	if d, ok := get[*v1alpha1.Deployment](ix, ns, steps["Deploy"].Ref); ok {
		deploy.Facts = append(deploy.Facts,
			Fact{Label: "Environment", Value: d.Spec.Environment},
			Fact{Label: "Argo CD", Value: strings.TrimSpace(d.Status.Sync + " " + d.Status.Health)})
		if r := d.Status.Identifiers["revision"]; r != "" {
			deploy.Facts = append(deploy.Facts, Fact{Label: "Revision", Value: r})
		}
	}
	closed := node("close", "Close", steps["Close"])
	if t := ix.ticket(ns, ar.Status.Ticket); t != nil {
		closed.Facts = append(closed.Facts, Fact{Label: "Incident", Value: t.Number + " " + t.TicketState})
	}

	return &ChainView{ChainSummary: sum, Lanes: []ChainLane{
		{Title: "The fix", Nodes: []ChainNode{trigger, impact, ticket, fix, mr, verify, approval}},
		{Title: "Delivery", Nodes: []ChainNode{merge, build, deploy, closed}},
	}}, nil
}

// ---------------------------------------------------------------- releases

type ReleaseSummary struct {
	Namespace   string         `json:"namespace"`
	App         string         `json:"app"`
	Environment string         `json:"environment"`
	Sync        string         `json:"sync,omitempty"`
	Health      string         `json:"health,omitempty"`
	State       v1alpha1.State `json:"state"`
	Revision    string         `json:"revision,omitempty"`
	Title       string         `json:"title,omitempty"`
	DeployedAt  *metav1.Time   `json:"deployedAt,omitempty"`
	Run         *RunRef        `json:"run,omitempty"`
}

type RolloutView struct {
	At       metav1.Time     `json:"at"`
	Revision string          `json:"revision"`
	Title    string          `json:"title,omitempty"`
	Health   string          `json:"health,omitempty"`
	Image    string          `json:"image,omitempty"`
	SBOMPath string          `json:"sbomPath,omitempty"`
	Run      *RunRef         `json:"run,omitempty"`
	Links    []v1alpha1.Link `json:"links,omitempty"`
}

type EnvironmentView struct {
	ReleaseSummary
	Image    string            `json:"image,omitempty"`
	SBOMPath string            `json:"sbomPath,omitempty"`
	Links    []v1alpha1.Link   `json:"links,omitempty"`
	History  []RolloutView     `json:"history"`
	Events   []v1alpha1.Event  `json:"events"`
	Details  map[string]string `json:"details,omitempty"`
}

type ReleaseView struct {
	Namespace    string            `json:"namespace"`
	App          string            `json:"app"`
	GitlabPath   string            `json:"gitlabPath,omitempty"`
	Links        []v1alpha1.Link   `json:"links,omitempty"`
	Environments []EnvironmentView `json:"environments"`
}

func ListReleases(ctx context.Context, c client.Reader) ([]ReleaseSummary, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	out := []ReleaseSummary{}
	for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
		out = append(out, ix.releaseSummary(d))
	}
	slices.SortFunc(out, func(a, b ReleaseSummary) int {
		return strings.Compare(a.App+a.Namespace+a.Environment, b.App+b.Namespace+b.Environment)
	})
	return out, nil
}

func (ix *index) releaseSummary(d *v1alpha1.Deployment) ReleaseSummary {
	s := ReleaseSummary{
		Namespace: d.Namespace, App: d.Spec.App, Environment: d.Spec.Environment,
		Sync: d.Status.Sync, Health: d.Status.Health, State: d.Status.State,
		Revision: d.Status.Identifiers["revision"], DeployedAt: d.Status.FinishedAt,
	}
	if len(d.Status.History) > 0 {
		h := d.Status.History[0]
		s.Title, s.DeployedAt = h.Title, &h.At
		if h.Run != "" {
			s.Run = ix.runRef(d.Namespace, h.Run)
		}
	}
	return s
}

func GetRelease(ctx context.Context, c client.Reader, ns, app string) (*ReleaseView, error) {
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	v := &ReleaseView{Namespace: ns, App: app, Environments: []EnvironmentView{}}
	if a, ok := get[*v1alpha1.App](ix, ns, "App/"+app); ok {
		v.GitlabPath, v.Links = a.Spec.GitlabPath, a.Status.Links
	}
	for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
		if d.Spec.App != app {
			continue
		}
		e := EnvironmentView{
			ReleaseSummary: ix.releaseSummary(d), Links: d.Status.Links,
			History: []RolloutView{}, Events: d.Status.Events, Details: d.Status.Identifiers,
		}
		if e.Events == nil {
			e.Events = []v1alpha1.Event{}
		}
		if img := d.Status.Image; img != nil {
			e.Image = img.Name + "@" + short(img.Digest, 12)
			if img.SBOM != "" {
				e.SBOMPath = sbomPath(ns, img.SBOM)
			}
		}
		for _, h := range d.Status.History {
			r := RolloutView{At: h.At, Revision: h.Revision, Title: h.Title, Health: h.Health}
			if h.Image != nil {
				r.Image = h.Image.Name + "@" + short(h.Image.Digest, 12)
				if h.Image.SBOM != "" {
					r.SBOMPath = sbomPath(ns, h.Image.SBOM)
				}
			}
			if h.Run != "" {
				r.Run = ix.runRef(ns, h.Run)
			}
			if ch, ok := get[*v1alpha1.Change](ix, ns, "Change/"+h.Change); ok {
				r.Links = mergeLinks(r.Links, ch.Status.Links)
			}
			if b, ok := get[*v1alpha1.Build](ix, ns, "Build/"+h.Build); ok {
				r.Links = mergeLinks(r.Links, b.Status.Links)
			}
			e.History = append(e.History, r)
		}
		v.Environments = append(v.Environments, e)
	}
	if len(v.Environments) == 0 && v.GitlabPath == "" {
		return nil, notFound("apps", app)
	}
	slices.SortFunc(v.Environments, func(a, b EnvironmentView) int { return strings.Compare(a.Environment, b.Environment) })
	return v, nil
}

// ---------------------------------------------------------------- agents

type AgentSummary struct {
	Namespace  string          `json:"namespace"`
	Name       string          `json:"name"`
	Agent      string          `json:"agent"`
	Runtime    string          `json:"runtime"`
	Skill      string          `json:"skill,omitempty"`
	Outcome    string          `json:"outcome,omitempty"`
	State      v1alpha1.State  `json:"state"`
	App        string          `json:"app,omitempty"`
	Run        *RunRef         `json:"run,omitempty"`
	StartedAt  *metav1.Time    `json:"startedAt,omitempty"`
	FinishedAt *metav1.Time    `json:"finishedAt,omitempty"`
	Calls      int             `json:"calls"`
	Links      []v1alpha1.Link `json:"links,omitempty"`
}

type AgentView struct {
	AgentSummary
	Summary   string              `json:"summary,omitempty"`
	ToolCalls []v1alpha1.ToolCall `json:"toolCalls"`
	Details   map[string]string   `json:"details,omitempty"`
}

func ListAgents(ctx context.Context, c client.Reader) ([]AgentSummary, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	out := []AgentSummary{}
	for _, a := range all[*v1alpha1.AgentRun](ix, "AgentRun") {
		out = append(out, ix.agentSummary(a))
	}
	slices.SortFunc(out, func(a, b AgentSummary) int { return newestFirst(a.StartedAt, b.StartedAt) })
	return out, nil
}

func (ix *index) agentSummary(a *v1alpha1.AgentRun) AgentSummary {
	s := AgentSummary{
		Namespace: a.Namespace, Name: a.Name, Agent: a.Spec.Agent, Runtime: a.Spec.Runtime, Skill: a.Spec.Skill,
		Outcome: a.Status.Outcome, State: a.Status.State, StartedAt: a.Status.StartedAt, FinishedAt: a.Status.FinishedAt,
		Calls: len(a.Status.Calls), Links: a.Status.Links,
	}
	ref := "AgentRun/" + a.Name
	for _, ar := range all[*v1alpha1.AppRun](ix, "AppRun") {
		if ar.Namespace != a.Namespace {
			continue
		}
		for _, st := range ar.Status.Steps {
			if st.Ref == ref {
				s.App, s.Run = ar.Spec.App, ix.runRef(ar.Namespace, ar.Spec.Run)
			}
		}
	}
	return s
}

func GetAgent(ctx context.Context, c client.Reader, ns, name string) (*AgentView, error) {
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	a, ok := get[*v1alpha1.AgentRun](ix, ns, "AgentRun/"+name)
	if !ok {
		return nil, notFound("agentruns", name)
	}
	v := &AgentView{AgentSummary: ix.agentSummary(a), Summary: a.Status.Summary, ToolCalls: a.Status.Calls, Details: a.Status.Identifiers}
	if v.ToolCalls == nil {
		v.ToolCalls = []v1alpha1.ToolCall{}
	}
	return v, nil
}

// ---------------------------------------------------------------- SBOM and impact per environment

type Package struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Purl    string `json:"purl"`
}

type Ecosystem struct {
	Name     string    `json:"name"`
	Packages []Package `json:"packages"`
}

type SBOMView struct {
	Namespace  string            `json:"namespace"`
	Name       string            `json:"name"`
	App        string            `json:"app,omitempty"`
	Subject    string            `json:"subject"`
	Origin     string            `json:"origin,omitempty"`
	Format     string            `json:"format,omitempty"`
	Labels     []string          `json:"labels,omitempty"`
	Total      int32             `json:"total"`
	Ecosystems []Ecosystem       `json:"ecosystems"`
	UsedBy     []string          `json:"usedBy,omitempty"`
	Links      []v1alpha1.Link   `json:"links,omitempty"`
	Details    map[string]string `json:"details,omitempty"`
}

// parsePurl splits pkg:maven/com.fasterxml.woodstox/woodstox-core@6.0.3.
func parsePurl(p string) (eco, name, version string) {
	rest := strings.TrimPrefix(p, "pkg:")
	eco, rest, _ = strings.Cut(rest, "/")
	name, version, _ = strings.Cut(rest, "@")
	if eco == "maven" {
		name = strings.Replace(name, "/", ":", 1)
	}
	return eco, name, version
}

func GetSBOM(ctx context.Context, c client.Reader, ns, name string) (*SBOMView, error) {
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	var s v1alpha1.SBOM
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &s); err != nil {
		return nil, err
	}
	v := &SBOMView{
		Namespace: ns, Name: name, App: s.Spec.App, Subject: s.Spec.Subject, Origin: s.Status.Origin,
		Format: s.Status.Format, Labels: s.Status.Labels, Total: s.Status.Total, Ecosystems: []Ecosystem{},
		Links: s.Status.Links, Details: s.Status.Identifiers,
	}
	byEco := map[string][]Package{}
	for _, p := range s.Status.Packages {
		eco, n, ver := parsePurl(p)
		byEco[eco] = append(byEco[eco], Package{Name: n, Version: ver, Purl: p})
	}
	for eco, pkgs := range byEco {
		v.Ecosystems = append(v.Ecosystems, Ecosystem{Name: eco, Packages: pkgs})
	}
	slices.SortFunc(v.Ecosystems, func(a, b Ecosystem) int { return strings.Compare(a.Name, b.Name) })
	for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
		if d.Status.Image != nil && d.Status.Image.SBOM == name {
			v.UsedBy = append(v.UsedBy, d.Spec.App+" in "+d.Spec.Environment)
		}
	}
	return v, nil
}

// EnvImpact is what an environment runs of the advisory's package, read from its image SBOM.
type EnvImpact struct {
	App         string `json:"app"`
	Environment string `json:"environment"`
	Version     string `json:"version,omitempty"`
	// Status is vulnerable, fixed, absent (not in the SBOM) or unknown (no SBOM).
	Status   string          `json:"status"`
	Image    string          `json:"image,omitempty"`
	SBOMPath string          `json:"sbomPath,omitempty"`
	Links    []v1alpha1.Link `json:"links,omitempty"`
}

func (ix *index) running(adv *v1alpha1.Advisory) []EnvImpact {
	var out []EnvImpact
	for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
		if d.Namespace != adv.Namespace {
			continue
		}
		e := EnvImpact{App: d.Spec.App, Environment: d.Spec.Environment, Status: "unknown", Links: d.Status.Links}
		img := d.Status.Image
		if img != nil {
			e.Image = img.Name + "@" + short(img.Digest, 12)
		}
		if img != nil && img.SBOM != "" {
			if s, ok := get[*v1alpha1.SBOM](ix, d.Namespace, "SBOM/"+img.SBOM); ok {
				e.SBOMPath, e.Status = sbomPath(d.Namespace, s.Name), "absent"
				for _, p := range s.Status.Packages {
					if ver, ok := strings.CutPrefix(p, adv.Status.Package+"@"); ok {
						e.Version, e.Status = ver, "vulnerable"
						if ver == adv.Status.FixedVersion {
							e.Status = "fixed"
						}
					}
				}
			}
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b EnvImpact) int { return strings.Compare(a.App+a.Environment, b.App+b.Environment) })
	return out
}
