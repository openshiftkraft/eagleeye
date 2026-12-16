package api

// Promotions in the prototype's view shapes: an environment's gates and pending promotion, each
// deployment's promotion, compare and release identity, and the chain's promotion lanes.

import (
	"maps"
	"slices"
	"strings"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/engine"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

type dPromoView struct {
	IID      string  `json:"iid"`
	Title    string  `json:"title"`
	URL      string  `json:"url"`
	MergedBy string  `json:"mergedBy,omitempty"`
	MergedAt string  `json:"mergedAt,omitempty"`
	OpenedAt string  `json:"openedAt,omitempty"`
	Hydrated string  `json:"hydrated,omitempty"`
	Gates    []dGate `json:"gates,omitempty"`
}

type dPendingMR struct {
	IID      string `json:"iid,omitempty"`
	URL      string `json:"url,omitempty"`
	OpenedAt string `json:"openedAt,omitempty"`
}

type dPending struct {
	SHA        string     `json:"sha"`
	Short      string     `json:"short"`
	Title      string     `json:"title,omitempty"`
	MR         dPendingMR `json:"mr"`
	Gates      []dGate    `json:"gates"`
	AutoMerge  bool       `json:"autoMerge"`
	WaitingFor string     `json:"waitingFor"`
}

type dPromotionMeta struct {
	Type      string `json:"type"`
	Namespace string `json:"namespace"`
	Strategy  string `json:"strategy"`
	ArgoURL   string `json:"argoUrl,omitempty"`
}

type dRelease struct {
	DrySha        string            `json:"drySha"`
	Images        map[string]string `json:"images"`
	ManifestsHash string            `json:"manifestsHash"`
}

type dEnvRelease struct {
	Name      string    `json:"name"`
	Branch    string    `json:"branch"`
	Head      string    `json:"head,omitempty"`
	HeadURL   string    `json:"headUrl,omitempty"`
	CommitURL string    `json:"commitUrl,omitempty"`
	Release   *dRelease `json:"release"`
}

type dReleaseIdentity struct {
	Environments []dEnvRelease   `json:"environments"`
	Diffs        []dManifestDiff `json:"diffs"`
}

func (ix *index) flowOf(a *v1alpha1.App) *v1alpha1.PromotionFlow {
	if a == nil || a.Spec.PromotionFlow == "" {
		return nil
	}
	pf, _ := get[*v1alpha1.PromotionFlow](ix, a.Namespace, "PromotionFlow/"+a.Spec.PromotionFlow)
	return pf
}

func (ix *index) appNamed(ns, app string) *v1alpha1.App {
	a, _ := get[*v1alpha1.App](ix, ns, "App/"+app)
	return a
}

// envOrder ranks environments in promotion order when the app has a flow, else by name.
func (ix *index) envOrder(ns, app string) func(a, b string) int {
	pf := ix.flowOf(ix.appNamed(ns, app))
	if pf == nil {
		return strings.Compare
	}
	rank := map[string]int{}
	for i, e := range workflow.Order(pf) {
		rank[e] = i + 1
	}
	return func(a, b string) int {
		ra, rb := rank[a], rank[b]
		if ra == 0 || rb == 0 || ra == rb {
			return strings.Compare(a, b)
		}
		return ra - rb
	}
}

func phaseOf(s v1alpha1.State) string {
	switch s {
	case v1alpha1.Succeeded:
		return "success"
	case v1alpha1.Failed:
		return "failure"
	}
	return "pending"
}

// gateTitle is the gate's name in the flow (the GateDef whose source it is), else its engine key.
func gateTitle(g *v1alpha1.Gate, p *v1alpha1.Promotion, pf *v1alpha1.PromotionFlow, app string) string {
	if pf != nil && p != nil {
		vars := map[string]string{"app": app, "env": p.Spec.To}
		for _, hop := range pf.Spec.Promotions {
			if hop.From != p.Spec.From || hop.To != p.Spec.To {
				continue
			}
			for _, gd := range hop.Gates {
				src := workflow.Render(gd.Source, vars)
				if src.Engine == g.Spec.Engine && maps.Equal(src.Ref, g.Spec.Ref) {
					return gd.Name
				}
			}
		}
	}
	return gateKey(g)
}

func (ix *index) gatesOf(p *v1alpha1.Promotion) []dGate {
	pf := ix.flowOf(ix.appNamed(p.Namespace, p.Spec.App))
	out := []dGate{}
	for _, name := range p.Status.Gates {
		g, ok := get[*v1alpha1.Gate](ix, p.Namespace, "Gate/"+name)
		if !ok {
			continue
		}
		desc := g.Status.Notes
		if t, ok := engine.TypeOf(g.Spec.Engine, flowEngines(pf)); ok && desc == "" {
			desc = strings.TrimSpace(engineDisplay(pf, g.Spec.Engine, t.Name) + " " + g.Spec.Kind + ". " + desc)
		}
		dg := dGate{Key: gateTitle(g, p, pf, p.Spec.App), Phase: phaseOf(g.Status.State),
			Description: strings.TrimSuffix(desc, ". "), URL: firstURL(g.Status.Links)}
		for _, l := range g.Status.Links {
			if l.Kind == "evidence" {
				dg.Links = append(dg.Links, dLink{Title: l.Label, URL: l.URL})
			}
		}
		out = append(out, dg)
	}
	return out
}

func flowEngines(pf *v1alpha1.PromotionFlow) map[string]v1alpha1.EngineSpec {
	if pf == nil {
		return nil
	}
	return pf.Spec.Engines
}

func engineDisplay(pf *v1alpha1.PromotionFlow, name, fallback string) string {
	if pf != nil {
		if e, ok := pf.Spec.Engines[name]; ok && e.DisplayName != "" {
			return e.DisplayName
		}
	}
	return fallback
}

func (ix *index) promoView(ns, name string) *dPromoView {
	p, ok := get[*v1alpha1.Promotion](ix, ns, "Promotion/"+name)
	if !ok {
		return nil
	}
	v := &dPromoView{Title: p.Spec.Release.Title, OpenedAt: ts(p.Status.StartedAt), MergedAt: ts(p.Status.FinishedAt),
		Hydrated: p.Spec.Release.Revision, Gates: ix.gatesOf(p)}
	if h := p.Status.Identifiers["hydrated"]; h != "" { // the environment-branch commit it made
		v.Hydrated = h
	}
	if e := p.Status.Execution; e != nil {
		v.IID, v.URL = strings.TrimPrefix(e.ID, "!"), e.URL
	}
	if a := p.Status.Actor; a != nil {
		v.MergedBy = a.Who
		if a.Kind == "person" && a.Who == "" { // merged in the SCM: who, from its merge request
			v.MergedBy = ix.mergerOf(p.Namespace, v.URL)
		}
	}
	return v
}

// pending is the open promotion into env: what it carries and what it waits for.
// mergerOf is who merged the merge request at url, as the GitLab reader recorded it.
// mergerOf says who merged: the person, or GitLab's auto-merge and who set it.
func mergerOf(m *v1alpha1.Merge) string {
	if m.By != "automation" {
		return m.Actor
	}
	if m.Actor == "" {
		return "auto-merge"
	}
	return "auto-merge (set by " + m.Actor + ")"
}

func (ix *index) mergerOf(ns, url string) string {
	for _, ch := range all[*v1alpha1.Change](ix, "Change") {
		if ch.Namespace == ns && url != "" && linkOf(ch.Status.Links, "mr") == url && ch.Status.Merge != nil {
			return mergerOf(ch.Status.Merge)
		}
	}
	return ""
}

func (ix *index) pending(ns, app, env string) *dPending {
	for _, p := range all[*v1alpha1.Promotion](ix, "Promotion") {
		if p.Namespace != ns || p.Spec.App != app || p.Spec.To != env {
			continue
		}
		if p.Status.State != v1alpha1.Waiting && p.Status.State != v1alpha1.Running && p.Status.State != v1alpha1.Pending {
			continue
		}
		gates := ix.gatesOf(p)
		var waiting []string
		auto := true
		for _, name := range p.Status.Gates {
			if g, ok := get[*v1alpha1.Gate](ix, ns, "Gate/"+name); ok && g.Spec.Kind == "approval" {
				auto = false
			}
		}
		for _, g := range gates {
			if g.Phase != "success" {
				waiting = append(waiting, g.Key)
			}
		}
		pd := &dPending{SHA: p.Spec.Release.Revision, Short: short(p.Spec.Release.Revision, 8), Title: p.Spec.Release.Title,
			Gates: gates, AutoMerge: auto, WaitingFor: strings.Join(waiting, ", ")}
		if e := p.Status.Execution; e != nil {
			pd.MR = dPendingMR{IID: strings.TrimPrefix(e.ID, "!"), URL: e.URL, OpenedAt: ts(p.Status.StartedAt)}
		}
		if p.Status.State == v1alpha1.Waiting {
			// its gates hold and the tool does not merge it itself: a person merges the promotion
			pd.AutoMerge = false
		}
		if pd.WaitingFor == "" {
			pd.WaitingFor = "the promotion to run"
			if !pd.AutoMerge {
				pd.WaitingFor = "a person to merge it"
			}
		}
		return pd
	}
	return nil
}

// promotionMeta describes the app's flow for the dashboard header and the release identity tab.
func (ix *index) promotionMeta(a *v1alpha1.App) *dPromotionMeta {
	pf := ix.flowOf(a)
	if pf == nil || len(pf.Spec.Promotions) == 0 {
		return nil
	}
	t, _ := engine.TypeOf(pf.Spec.Promotions[0].By.Engine, pf.Spec.Engines)
	return &dPromotionMeta{Type: t.Name, Namespace: a.Namespace, Strategy: pf.Name}
}

// compare lists, for each hop, the commits the source environment runs that the target does not.
func (ix *index) compare(a *v1alpha1.App, envs []dEnvironment) []dCompare {
	out := []dCompare{}
	pf := ix.flowOf(a)
	if pf == nil {
		return out
	}
	byName := map[string]dEnvironment{}
	for _, e := range envs {
		byName[e.Name] = e
	}
	for _, hop := range pf.Spec.Promotions {
		if hop.From == "" { // into the first environment: nothing to compare with
			continue
		}
		from, to := byName[hop.From], byName[hop.To]
		c := dCompare{From: hop.From, To: hop.To, Ahead: []dCommit{}}
		if from.Current != nil && to.Current != nil && from.Current.Revision != to.Current.Revision && len(from.Deployments) > 0 {
			c.Ahead = from.Deployments[0].Commits
		}
		out = append(out, c)
	}
	return out
}

// releaseIdentity is what each environment's branch holds, and the manifest diff between
// neighbours. Shown when a GitOps Promoter hop keeps environment branches.
func (ix *index) releaseIdentity(a *v1alpha1.App, deps []*v1alpha1.Deployment) *dReleaseIdentity {
	pf := ix.flowOf(a)
	if pf == nil || !slices.ContainsFunc(pf.Spec.Promotions, func(p v1alpha1.PromotionDef) bool {
		t, _ := engine.TypeOf(p.By.Engine, pf.Spec.Engines)
		return t.Name == "gitops-promoter"
	}) {
		return nil
	}
	ri := &dReleaseIdentity{Environments: []dEnvRelease{}, Diffs: []dManifestDiff{}}
	for i, d := range deps {
		er := dEnvRelease{Name: d.Spec.Environment, Branch: "environment/" + d.Spec.Environment}
		if r := d.Status.Release; r != nil {
			er.Branch, er.Head, er.HeadURL, er.CommitURL = r.Branch, r.Head, r.HeadURL, r.CommitURL
			if r.DrySHA != "" {
				er.Release = &dRelease{DrySha: r.DrySHA, Images: r.Images, ManifestsHash: r.ManifestsHash}
			}
		}
		ri.Environments = append(ri.Environments, er)
		if i > 0 {
			ri.Diffs = append(ri.Diffs, manifestDiff(deps[i-1], d))
		}
	}
	return ri
}

// chainPromotion is the promotion lane of one environment for release r.
func (ix *index) chainPromotion(a *v1alpha1.App, r *release, env string, reached bool, conductor string) (dPromotion, *dStep) {
	p := dPromotion{Env: env, State: "not-started", Gates: []dGate{}, Actor: dActor{Kind: "platform", Who: conductor}}
	if reached {
		p.State = "merged"
	}
	// the promotion that brought the release to an environment (a dry source in a deployment repo:
	// its revision is that repo's commit, the rollout names the promotion)
	brought := map[string]bool{}
	for _, d := range r.deps {
		for _, h := range d.Status.History {
			if h.Promotion != "" && h.Revision != "" && strings.HasPrefix(r.SHA, h.Revision) {
				brought[h.Promotion] = true
			}
		}
	}
	for _, pr := range all[*v1alpha1.Promotion](ix, "Promotion") {
		if pr.Namespace != a.Namespace || pr.Spec.App != a.Name || pr.Spec.To != env ||
			!(strings.HasPrefix(r.SHA, pr.Spec.Release.Revision) || brought[pr.Name]) {
			continue
		}
		pf := ix.flowOf(a)
		p.Gates = ix.gatesOf(pr)
		if e := pr.Status.Execution; e != nil {
			if e.URL != "" { // promoted through a merge request
				p.MR = map[string]any{"iid": strings.TrimPrefix(e.ID, "!"), "url": e.URL, "title": pr.Spec.Release.Title,
					"mergedAt": ts(pr.Status.FinishedAt), "openedAt": ts(pr.Status.StartedAt)}
				if pr.Status.Actor != nil {
					p.MR.(map[string]any)["mergedBy"] = pr.Status.Actor.Who
				}
			}
			p.Actor = dActor{Kind: "platform", Who: engineDisplay(pf, e.Engine, e.Engine)}
		}
		if pr.Status.Actor != nil {
			act := *pr.Status.Actor
			if act.Kind == "person" && act.Who == "" && pr.Status.Execution != nil { // merged in the SCM
				act.Who = ix.mergerOf(pr.Namespace, pr.Status.Execution.URL)
				if p.MR != nil {
					p.MR.(map[string]any)["mergedBy"] = act.Who
				}
			}
			p.Actor = actorOf(act, "", conductor)
		}
		switch pr.Status.State {
		case v1alpha1.Succeeded:
			p.State = "merged"
		case v1alpha1.Waiting, v1alpha1.Running, v1alpha1.Pending:
			p.State = "pending"
			var waiting []string
			step := &dStep{Key: "promotion:" + env, State: "current", Doing: "promoting to " + strings.ToUpper(env)}
			for _, name := range pr.Status.Gates {
				g, ok := get[*v1alpha1.Gate](ix, a.Namespace, "Gate/"+name)
				if !ok || g.Status.State == v1alpha1.Succeeded {
					continue
				}
				title := gateTitle(g, pr, pf, a.Name)
				waiting = append(waiting, title)
				if g.Spec.Kind == "approval" && g.Status.State == v1alpha1.Waiting {
					step.Action = &dStepAction{Who: "a person",
						What: "approve " + title + " in " + engineDisplay(pf, g.Spec.Engine, g.Spec.Engine), URL: firstURL(g.Status.Links)}
				}
			}
			// gates hold and the tool does not merge by itself: a person merges the promotion
			if e := pr.Status.Execution; step.Action == nil && pr.Status.State == v1alpha1.Waiting && e != nil {
				step.Action = &dStepAction{Who: "a person", What: "merge " + e.ID + " in GitLab", URL: e.URL}
				waiting = append(waiting, "a person to merge "+e.ID)
			}
			p.WaitingFor = strings.Join(waiting, ", ")
			return p, step
		}
	}
	return p, nil
}
