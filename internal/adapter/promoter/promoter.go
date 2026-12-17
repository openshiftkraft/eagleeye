// Package promoter is the adapter of GitOps Promoter: for each hop of a PromotionFlow it performs,
// the PromotionStrategy's environment status gives the promotions (active and proposed releases) and
// their commit statuses the gates. Field names follow promoter.argoproj.io/v1alpha1; check them
// against the lab's Promoter version.
package promoter

import (
	"context"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

var (
	PromotionStrategy    = schema.GroupVersionKind{Group: "promoter.argoproj.io", Version: "v1alpha1", Kind: "PromotionStrategy"}
	ChangeTransferPolicy = schema.GroupVersionKind{Group: "promoter.argoproj.io", Version: "v1alpha1", Kind: "ChangeTransferPolicy"}
	CommitStatus         = schema.GroupVersionKind{Group: "promoter.argoproj.io", Version: "v1alpha1", Kind: "CommitStatus"}
)

type Adapter struct {
	Engine string
	C      client.Client
	// Namespace holds the PromotionStrategies unless a binding names another.
	Namespace string
	Resolve   func(context.Context) (*correlate.Resolver, error)
}

var _ adapter.Source = (*Adapter)(nil)

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

// PromotionName and GateName are the names the views and the other adapters share.
func PromotionName(app, revision, env string) string {
	return app + "-" + kube.Short(revision) + "-" + env
}

func GateName(promotion, gate string) string { return promotion + "-" + kube.Slug(gate) }

// envStatus finds an environment in the strategy's status by its branch (environment/<env>).
func envStatus(ps map[string]any, env string) map[string]any {
	for _, e := range kube.Slice(ps, "status", "environments") {
		m, _ := e.(map[string]any)
		b := kube.Str(m, "branch")
		if b == env || strings.HasSuffix(b, "/"+env) {
			return m
		}
	}
	return nil
}

func phaseState(phase string, approval bool) v1alpha1.State {
	switch phase {
	case "success":
		return v1alpha1.Succeeded
	case "failure":
		return v1alpha1.Failed
	}
	if approval {
		return v1alpha1.Waiting
	}
	return v1alpha1.Running
}

func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	res, err := a.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	var out []client.Object
	seen := map[string]*checks{}
	for _, app := range res.Apps() {
		if app.Flow == nil {
			continue
		}
		for _, hop := range app.Flow.Spec.Promotions {
			if hop.By.Engine != a.Engine {
				continue
			}
			by := workflow.Render(hop.By, map[string]string{"app": app.Name, "env": hop.To, "guid": app.Guid})
			ns := by.Ref["namespace"]
			if ns == "" {
				ns = a.Namespace
			}
			ps, err := kube.Get(ctx, a.C, PromotionStrategy, ns, by.Ref["promotionStrategy"])
			if err != nil {
				continue
			}
			env := envStatus(ps.Object, hop.To)
			if env == nil {
				continue
			}
			ck := seen[ns+"/"+app.Namespace]
			if ck == nil {
				ck = a.checks(ctx, ns, app.Namespace)
				seen[ns+"/"+app.Namespace] = ck
			}
			// health gates hold on the previous environment: their phases are its active statuses
			var from map[string]any
			if hop.From != "" {
				from = envStatus(ps.Object, hop.From)
			}
			ctp := a.policy(ctx, ns, ps.GetName(), kube.Str(env, "branch"))
			pr := kube.Map(ctp, "status", "pullRequest")
			active, proposed := kube.Str(env, "active", "dry", "sha"), kube.Str(env, "proposed", "dry", "sha")
			// earlier promotions, as the policy remembers them (newest first), with their MR
			merged := map[string]map[string]any{}
			for _, h := range kube.Slice(ctp, "status", "history") {
				m, _ := h.(map[string]any)
				dry := kube.Str(m, "active", "dry", "sha")
				if dry == "" || merged[dry] != nil {
					continue
				}
				merged[dry] = kube.Map(m, "pullRequest")
				if dry != active {
					out = append(out, a.promotion(ck, app, hop, dry, kube.Str(m, "active", "hydrated", "sha"),
						phases(kube.Slice(m, "active", "commitStatuses"), nil), v1alpha1.Succeeded, merged[dry])...)
				}
			}
			if active != "" {
				pr := activePR(merged[active], kube.Map(ctp, "status", "pullRequest"), proposed == active)
				objs := a.promotion(ck, app, hop, active, kube.Str(env, "active", "hydrated", "sha"),
					phases(kube.Slice(env, "active", "commitStatuses"), from), v1alpha1.Succeeded, pr)
				if ext, _ := kube.Map(ctp, "status", "pullRequest")["externallyMergedOrClosed"].(bool); ext && !autoMerge(ps.Object, kube.Str(env, "branch")) {
					// who: the author of the commit the merge made on the environment branch (else the
					// GitLab reader, by its merge request)
					who, _, _ := strings.Cut(kube.Str(env, "active", "hydrated", "author"), " <")
					objs[0].(*v1alpha1.Promotion).Status.Actor = &v1alpha1.Actor{Kind: "person", Who: strings.TrimSpace(who)}
				}
				out = append(out, objs...)
			}
			if proposed != "" && proposed != active {
				objs := a.promotion(ck, app, hop, proposed, "", phases(kube.Slice(env, "proposed", "commitStatuses"), from), "", pr)
				// a branch the promoter does not merge itself waits for a person once its gates hold
				if !autoMerge(ps.Object, kube.Str(env, "branch")) && allPassed(objs) {
					objs[0].(*v1alpha1.Promotion).Status.State = v1alpha1.Waiting
				}
				out = append(out, objs...)
			}
		}
	}
	return out, nil
}

// policy is the ChangeTransferPolicy of the environment branch: its open promotion PR and history.
func (a *Adapter) policy(ctx context.Context, ns, strategy, branch string) map[string]any {
	ctps, err := kube.List(ctx, a.C, ChangeTransferPolicy, ns)
	if err != nil {
		return nil
	}
	for _, c := range ctps {
		if kube.Str(c.Object, "spec", "activeBranch") == branch &&
			(c.GetLabels()["promoter.argoproj.io/promotion-strategy"] == strategy || c.GetLabels()["promoter.argoproj.io/promotion-strategy"] == "") {
			return c.Object
		}
	}
	return nil
}

// autoMerge tells whether the strategy merges promotions into branch by itself.
func autoMerge(ps map[string]any, branch string) bool {
	for _, e := range kube.Slice(ps, "spec", "environments") {
		m, _ := e.(map[string]any)
		if kube.Str(m, "branch") == branch {
			if v, ok := m["autoMerge"].(bool); ok {
				return v
			}
			return true // the CRD's default
		}
	}
	return true
}

func allPassed(objs []client.Object) bool {
	for _, o := range objs {
		if g, ok := o.(*v1alpha1.Gate); ok && g.Status.State != v1alpha1.Succeeded {
			return false
		}
	}
	return true
}

// phases maps commit status keys to their phase: the environment's statuses, then the previous
// environment's active ones (health gates) for keys it does not carry.
func phases(statuses []any, from map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, s := range statuses {
		m, _ := s.(map[string]any)
		out[kube.Str(m, "key")] = m
	}
	// the previous environment's, under "<key>@from": a hop's health gates hold there, and the
	// environment's own statuses of the same key are about itself
	for _, s := range kube.Slice(from, "active", "commitStatuses") {
		m, _ := s.(map[string]any)
		out[kube.Str(m, "key")+"@from"] = m
	}
	return out
}

// promotion builds the Promotion of revision over hop and the gates this engine holds; state ""
// means open (waiting while a gate is not green). hydrated is the environment branch commit the
// release became there (what Argo CD deploys), when known.
func (a *Adapter) promotion(ck *checks, app correlate.AppRef, hop v1alpha1.PromotionDef, revision, hydrated string, phases map[string]map[string]any,
	state v1alpha1.State, pr map[string]any) []client.Object {
	name := PromotionName(app.Name, revision, hop.To)
	p := kube.Promotion(app.Namespace, name)
	p.Spec = v1alpha1.PromotionSpec{App: app.Name, Flow: app.Flow.Name, From: hop.From, To: hop.To,
		Release: v1alpha1.ReleaseRef{Revision: kube.Short(revision)}}
	if hydrated != "" {
		p.Status.Identifiers = map[string]string{"hydrated": kube.Short(hydrated)}
	}
	out := []client.Object{p}
	needsPerson := false // Waiting means a person is needed: only a pending approval makes it so
	for _, gd := range hop.Gates {
		gname := GateName(name, gd.Name)
		p.Status.Gates = append(p.Status.Gates, gname) // gates of other engines are filled by their adapters
		if gd.Source.Engine != a.Engine {
			continue
		}
		g := kube.Gate(app.Namespace, gname)
		g.Spec = v1alpha1.GateSpec{Kind: gd.Kind, Promotion: name, Binding: v1alpha1.Binding{Engine: a.Engine, Ref: gd.Source.Ref}}
		key := gd.Source.Ref["key"]
		if gd.Source.Ref["environment"] != "" { // a health gate: the previous environment's status
			key += "@from"
		}
		cs, reported := phases[key]
		g.Status.State = phaseState(kube.Str(cs, "phase"), gd.Kind == "approval")
		g.Status.Notes = kube.Str(cs, "description") // what the check said, as the tool shows it
		if u := kube.Str(cs, "url"); u != "" {
			g.Status.Links = []v1alpha1.Link{{Kind: "check", URL: u, Label: gd.Name}}
			// more about the check, from its CommitStatus (eagleeye.io/links: "Title: url; ...")
			g.Status.Links = append(g.Status.Links, ck.links[kube.Str(cs, "key")+"\x00"+u]...)
		}
		if prev := ck.gates[gname]; !reported && prev != nil {
			// no longer reported (merged): what the check said and where, as last seen
			if len(g.Status.Links) == 0 {
				g.Status.Links = prev.Status.Links
			}
			if g.Status.Notes == "" {
				g.Status.Notes = prev.Status.Notes
			}
		}
		if !reported && state == v1alpha1.Succeeded {
			g.Status.State = v1alpha1.Succeeded // merged: its gates held (the tool keeps only the live ones)
		}
		switch g.Status.State {
		case v1alpha1.Succeeded, v1alpha1.Failed:
			g.Status.DecidedBy = "policy" // a check the tool decides
		case v1alpha1.Waiting:
			needsPerson = true
		}
		out = append(out, g)
	}
	p.Status.State = state
	if state == "" {
		p.Status.State = v1alpha1.Running
		if needsPerson {
			p.Status.State = v1alpha1.Waiting
		}
	}
	// a promotion the promoter made through a merge request (not the environment's first render,
	// committed onto its branch when it was set up: no merge request, an empty record)
	if id := kube.Str(pr, "id"); pr != nil && id != "" {
		p.Status.StartedAt, p.Status.FinishedAt = kube.Time(pr, "prCreationTime"), kube.Time(pr, "prMergeTime")
		p.Status.Execution = &v1alpha1.Execution{Engine: a.Engine, ID: "!" + id, URL: kube.Str(pr, "url"), State: p.Status.State}
		if u := kube.Str(pr, "url"); u != "" {
			p.Status.Links = []v1alpha1.Link{{Kind: "mr", URL: u, Label: "Promotion MR !" + id}}
		}
	}
	if state == v1alpha1.Succeeded {
		p.Status.Actor = &v1alpha1.Actor{Kind: "platform", Who: "GitOps Promoter"}
	}
	return out
}

// checks is what the commit statuses say beyond the promotion strategy's status: their links
// (key and url -> the eagleeye.io/links annotation) and the gates as last written.
type checks struct {
	links map[string][]v1alpha1.Link
	gates map[string]*v1alpha1.Gate
}

func (a *Adapter) checks(ctx context.Context, ns, appNamespace string) *checks {
	ck := &checks{links: map[string][]v1alpha1.Link{}, gates: map[string]*v1alpha1.Gate{}}
	if css, err := kube.List(ctx, a.C, CommitStatus, ns); err == nil {
		for _, c := range css {
			k := kube.Str(c.Object, "spec", "name") + "\x00" + kube.Str(c.Object, "spec", "url")
			for _, part := range strings.Split(c.GetAnnotations()[annLinks], ";") {
				title, u, ok := strings.Cut(part, ":")
				if title, u = strings.TrimSpace(title), strings.TrimSpace(u); ok && title != "" && u != "" {
					ck.links[k] = append(ck.links[k], v1alpha1.Link{Kind: "evidence", URL: u, Label: title})
				}
			}
		}
	}
	var gl v1alpha1.GateList
	if err := a.C.List(ctx, &gl, client.InNamespace(appNamespace)); err == nil {
		for i := range gl.Items {
			ck.gates[gl.Items[i].Name] = &gl.Items[i]
		}
	}
	return ck
}

// annLinks on a CommitStatus: where else the check is seen ("Title: url; Title: url").
const annLinks = "eagleeye.io/links"

// activePR is the merge request of the active promotion: its history entry's, else the policy's
// current one while nothing newer is proposed. The promoter keeps a PR merged by a person in its
// status, not its history, and a PR it merged itself in both, the history entry with only its merge
// time (no id, no url): the current one then gives them, the history its merge time.
func activePR(hist, cur map[string]any, settled bool) map[string]any {
	if kube.Str(hist, "id") != "" || kube.Str(cur, "id") == "" || !settled {
		return hist
	}
	pr := map[string]any{}
	for k, v := range hist {
		pr[k] = v
	}
	for k, v := range cur {
		if _, ok := pr[k]; !ok {
			pr[k] = v
		}
	}
	return pr
}
