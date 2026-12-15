// Package promoter projects GitOps Promoter's definitions into PromotionFlows:
// a PromotionStrategy gives the environments in promotion order (its branches) and the gates of
// each hop (its commit status keys); the ArgoCDCommitStatus of the strategy gives the Argo CD
// application deploying each environment branch. The PromotionFlow is a cache of the tool's own
// definition, never written by hand; the readers (internal/adapter/promoter, argocd) follow it.
package promoter

import (
	"context"
	"path"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
)

// Source labels the PromotionFlows this package writes.
const Source = "promoter-flows"

// Engine names, in the projected flows, of the tools the readers follow.
const (
	EnginePromoter = "gitops-promoter"
	EngineArgoCD   = "argocd"
)

var (
	PromotionStrategy  = schema.GroupVersionKind{Group: "promoter.argoproj.io", Version: "v1alpha1", Kind: "PromotionStrategy"}
	ArgoCDCommitStatus = schema.GroupVersionKind{Group: "promoter.argoproj.io", Version: "v1alpha1", Kind: "ArgoCDCommitStatus"}
	ArgoCDApplication  = schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"}
)

// Flows projects the PromotionStrategies of namespace ns. Argo CD applications are read in every
// namespace the reader may list (they usually live in openshift-gitops).
func Flows(ctx context.Context, c client.Reader, ns string) ([]*v1alpha1.PromotionFlow, error) {
	strategies, err := kube.List(ctx, c, PromotionStrategy, ns)
	if err != nil || len(strategies) == 0 {
		return nil, err
	}
	statuses, err := kube.List(ctx, c, ArgoCDCommitStatus, ns)
	if err != nil {
		return nil, err
	}
	apps, err := kube.List(ctx, c, ArgoCDApplication, "")
	if err != nil {
		apps = nil // no Argo CD, or not visible: environments without a deploy binding
	}
	var out []*v1alpha1.PromotionFlow
	for _, ps := range strategies {
		out = append(out, Project(ps.Object, statuses, apps))
	}
	return out, nil
}

func keys(m map[string]any, field ...string) []string {
	var out []string
	for _, s := range kube.Slice(m, field...) {
		if k := kube.Str(s.(map[string]any), "key"); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// EnvName is an environment's name from its branch: the last path segment (environment/qa -> qa).
func EnvName(branch string) string { return path.Base(branch) }

// Project builds the PromotionFlow of one PromotionStrategy.
func Project(ps map[string]any, statuses []unstructured.Unstructured, apps []unstructured.Unstructured) *v1alpha1.PromotionFlow {
	name, ns := kube.Str(ps, "metadata", "name"), kube.Str(ps, "metadata", "namespace")
	pf := &v1alpha1.PromotionFlow{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "PromotionFlow"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{v1alpha1.LabelSource: Source}},
		Spec: v1alpha1.PromotionFlowSpec{Engines: map[string]v1alpha1.EngineSpec{
			EnginePromoter: {Type: "gitops-promoter", DisplayName: "GitOps Promoter"},
			EngineArgoCD:   {Type: "argocd", DisplayName: "Argo CD"},
		}},
	}
	// the applications deploying this strategy's branches, by branch
	byBranch := map[string]unstructured.Unstructured{}
	for _, cs := range statuses {
		if kube.Str(cs.Object, "spec", "promotionStrategyRef", "name") != name {
			continue
		}
		sel := kube.Map(cs.Object, "spec", "applicationSelector", "matchLabels")
		for _, app := range apps {
			if !matches(app.GetLabels(), sel) {
				continue
			}
			if rev := kube.Str(app.Object, "spec", "source", "targetRevision"); rev != "" {
				byBranch[rev] = app
			}
		}
	}
	globalProposed, globalActive := keys(ps, "spec", "proposedCommitStatuses"), keys(ps, "spec", "activeCommitStatuses")
	prev, prevActive := "", []string(nil)
	for _, e := range kube.Slice(ps, "spec", "environments") {
		env, _ := e.(map[string]any)
		branch := kube.Str(env, "branch")
		envName := EnvName(branch)
		def := v1alpha1.EnvironmentDef{Name: envName}
		if app, ok := byBranch[branch]; ok {
			// the branch and repository it deploys: where the environment's release is read
			def.Deploy = v1alpha1.Binding{Engine: EngineArgoCD, Ref: map[string]string{"application": app.GetName(), "namespace": app.GetNamespace(),
				"branch": branch, "repoURL": kube.Str(app.Object, "spec", "source", "repoURL")}}
		}
		pf.Spec.Environments = append(pf.Spec.Environments, def)
		hop := v1alpha1.PromotionDef{From: prev, To: envName,
			By: v1alpha1.Binding{Engine: EnginePromoter, Ref: map[string]string{"namespace": ns, "promotionStrategy": name}}}
		// proposed statuses are checked on the promotion MR; the previous environment's active
		// statuses must hold there before this one is promoted
		for _, k := range append(globalProposed, keys(env, "proposedCommitStatuses")...) {
			hop.Gates = append(hop.Gates, v1alpha1.GateDef{Name: k, Kind: "check",
				Source: v1alpha1.Binding{Engine: EnginePromoter, Ref: map[string]string{"key": k}}})
		}
		for _, k := range prevActive {
			hop.Gates = append(hop.Gates, v1alpha1.GateDef{Name: k, Kind: "health",
				Source: v1alpha1.Binding{Engine: EnginePromoter, Ref: map[string]string{"key": k, "environment": prev}}})
		}
		pf.Spec.Promotions = append(pf.Spec.Promotions, hop)
		prev, prevActive = envName, append(append([]string{}, globalActive...), keys(env, "activeCommitStatuses")...)
	}
	return pf
}

func matches(labels map[string]string, sel map[string]any) bool {
	if len(sel) == 0 {
		return false
	}
	for k, v := range sel {
		if s, _ := v.(string); labels[k] != s {
			return false
		}
	}
	return true
}
