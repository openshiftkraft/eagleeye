// Package promoter is the adapter of GitOps Promoter: for each hop of a PromotionFlow it performs,
// the PromotionStrategy's environment status gives the promotions (active and proposed releases) and
// their commit statuses the gates. Field names follow promoter.argoproj.io/v1alpha1; check them
// against the lab's Promoter version.
package promoter

import (
	"context"
	"fmt"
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
)

type Adapter struct {
	Engine string
	C      client.Client
	// Namespace holds the PromotionStrategies unless a binding names another.
	Namespace string
	Resolve   func(context.Context) (*correlate.Resolver, error)
}

var _ adapter.Engine = (*Adapter)(nil)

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
			pr := a.pullRequest(ctx, ns, ps.GetName(), kube.Str(env, "branch"))
			active, proposed := kube.Str(env, "active", "dry", "sha"), kube.Str(env, "proposed", "dry", "sha")
			if active != "" {
				out = append(out, a.promotion(app, hop, active, map[string]any{"commitStatuses": kube.Slice(env, "active", "commitStatuses")},
					v1alpha1.Succeeded, nil)...)
			}
			if proposed != "" && proposed != active {
				out = append(out, a.promotion(app, hop, proposed, map[string]any{"commitStatuses": kube.Slice(env, "proposed", "commitStatuses")},
					"", pr)...)
			}
		}
	}
	return out, nil
}

// pullRequest is the promotion PR the ChangeTransferPolicy of the environment branch opened.
func (a *Adapter) pullRequest(ctx context.Context, ns, strategy, branch string) map[string]any {
	ctps, err := kube.List(ctx, a.C, ChangeTransferPolicy, ns)
	if err != nil {
		return nil
	}
	for _, c := range ctps {
		if kube.Str(c.Object, "spec", "activeBranch") == branch &&
			(c.GetLabels()["promoter.argoproj.io/promotion-strategy"] == strategy || c.GetLabels()["promoter.argoproj.io/promotion-strategy"] == "") {
			return kube.Map(c.Object, "status", "pullRequest")
		}
	}
	return nil
}

// promotion builds the Promotion of revision over hop and the gates this engine holds; state ""
// means open (waiting while a gate is not green).
func (a *Adapter) promotion(app correlate.AppRef, hop v1alpha1.PromotionDef, revision string, statuses map[string]any,
	state v1alpha1.State, pr map[string]any) []client.Object {
	name := PromotionName(app.Name, revision, hop.To)
	p := kube.Promotion(app.Namespace, name)
	p.Spec = v1alpha1.PromotionSpec{App: app.Name, Flow: app.Flow.Name, From: hop.From, To: hop.To,
		Release: v1alpha1.ReleaseRef{Revision: kube.Short(revision)}}
	phases := map[string]string{}
	for _, s := range kube.Slice(statuses, "commitStatuses") {
		m, _ := s.(map[string]any)
		phases[kube.Str(m, "key")] = kube.Str(m, "phase")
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
		g.Status.State = phaseState(phases[gd.Source.Ref["key"]], gd.Kind == "approval")
		switch g.Status.State {
		case v1alpha1.Succeeded, v1alpha1.Failed:
			g.Status.DecidedBy = "eda"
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
	if pr != nil {
		id := kube.Str(pr, "id")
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

// DecideGate: Promoter gates are commit statuses set by the tools that check them.
func (a *Adapter) DecideGate(_ context.Context, g *v1alpha1.Gate, _ adapter.Decision) error {
	return fmt.Errorf("gate %s: set by the tool reporting commit status %q: %w", g.Name, g.Spec.Ref["key"], adapter.ErrNotSupported)
}

// Start: GitOps Promoter promotes on its own once the gates pass.
func (a *Adapter) Start(context.Context, v1alpha1.Binding, map[string]string) (v1alpha1.Execution, error) {
	return v1alpha1.Execution{}, fmt.Errorf("gitops-promoter %s promotes on its own: %w", a.Engine, adapter.ErrNotSupported)
}
