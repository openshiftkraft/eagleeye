// eagleeye-operator records the flows of opted-in namespaces (Tekton Pipelines and their runs, as
// Flows, Runs and StepRuns), observes every engine the cluster's workflows declare and applies what
// each one knows as EagleEye objects; it also onboards the Apps that have a source.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	aobridge "github.com/openshiftkraft/eagleeye/internal/bridge/ao"
	bridge "github.com/openshiftkraft/eagleeye/internal/bridge/tekton"
	promoterflows "github.com/openshiftkraft/eagleeye/internal/flowsource/promoter"
	flowsource "github.com/openshiftkraft/eagleeye/internal/flowsource/tekton"
	"github.com/openshiftkraft/eagleeye/internal/gitlab"
	"github.com/openshiftkraft/eagleeye/internal/live"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
)

func main() {
	ctrllog.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	interval := flag.Duration("interval", 30*time.Second, "time between observations")
	once := flag.Bool("once", false, "observe and apply once, then exit")
	secretsNS := flag.String("secrets-namespace", "eagleeye-system", "namespace of the eagleeye-engine-<name> Secrets")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := runLive(ctx, *secretsNS, *interval, *once); err != nil {
		slog.Error("eagleeye-operator", "err", err)
		os.Exit(1)
	}
}

// runLive observes every engine the cluster's workflows and promotion flows declare, and applies
// what each one knows under its own field manager. Engines are rebuilt every round, so a new or
// changed workflow is picked up; an engine that fails is logged and the others still run.
func runLive(ctx context.Context, secretsNS string, interval time.Duration, once bool) error {
	cfg, err := config.GetConfig()
	if err != nil {
		return err
	}
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, v1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			return err
		}
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	secrets := live.SecretsIn(c, secretsNS)
	trust := live.TrustIn(c, secretsNS, secrets)
	console := consoleURL(ctx, c)
	for {
		observeFlows(ctx, c, console, secretsNS, trust)
		onboardApps(ctx, c, secrets, trust)
		engines, errs := live.Engines(ctx, c, secretsNS, secrets, trust)
		for _, err := range errs {
			slog.Error("engine", "err", err)
		}
		for name, e := range engines {
			objs, err := e.Observe(ctx)
			if err == nil {
				err = apply(ctx, c, name, objs)
			}
			if err != nil {
				slog.Error("engine", "name", name, "err", err)
				continue
			}
			slog.Info("applied", "engine", name, "objects", len(objs))
		}
		if err := rollup(ctx, c); err != nil {
			slog.Error("rollup", "err", err)
		}
		if once {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// observeFlows records the flows of every namespace that opted in (label eagleeye.io/enabled):
// their Pipelines become Flows, their PipelineRuns Runs and StepRuns.
func observeFlows(ctx context.Context, c client.Client, console, secretsNS string, trust live.Trust) {
	var nss corev1.NamespaceList
	if err := c.List(ctx, &nss, client.MatchingLabels{v1alpha1.LabelEnabled: "true"}); err != nil {
		slog.Error("flows", "err", err)
		return
	}
	enabled := map[string]bool{}
	defer func() { observeAO(ctx, c, secretsNS, trust, enabled) }()
	var apps v1alpha1.AppList
	if err := c.List(ctx, &apps); err != nil {
		slog.Error("apps", "err", err)
	}
	for _, ns := range nss.Items {
		enabled[ns.Name] = true
		flows, err := flowsource.Flows(ctx, c, ns.Name)
		if err == nil {
			err = syncFlows(ctx, c, ns.Name, flows)
		}
		if err != nil {
			slog.Error("flows", "namespace", ns.Name, "err", err)
			continue
		}
		if err := syncPromotionFlows(ctx, c, ns.Name); err != nil {
			slog.Error("promotion flows", "namespace", ns.Name, "err", err)
		}
		if outs, err := bridge.RecordOutcomes(ctx, c, ns.Name, apps.Items, console); err != nil {
			slog.Error("outcomes", "namespace", ns.Name, "err", err)
		} else if err := apply(ctx, c, bridge.Outcomes, outs); err != nil {
			slog.Error("outcomes", "namespace", ns.Name, "err", err)
		} else if len(outs) > 0 {
			slog.Info("outcomes", "namespace", ns.Name, "objects", len(outs))
		}
		objs, err := bridge.Observe(ctx, c, ns.Name, flows, console)
		if err == nil {
			err = apply(ctx, c, bridge.Name, objs)
		}
		if err != nil {
			slog.Error("bridge", "namespace", ns.Name, "err", err)
			continue
		}
		slog.Info("flows", "namespace", ns.Name, "flows", len(flows), "objects", len(objs))
	}
}

// observeAO records the AO runs that are delegated phases (Secret eagleeye-ao: url, client_id,
// client_secret; no Secret, no AO).
func observeAO(ctx context.Context, c client.Client, secretsNS string, trust live.Trust, enabled map[string]bool) {
	var sec corev1.Secret
	if err := c.Get(ctx, client.ObjectKey{Namespace: secretsNS, Name: "eagleeye-ao"}, &sec); err != nil {
		return
	}
	hc, err := trust(ctx, "ao")
	if err != nil {
		slog.Error("ao", "err", err)
		return
	}
	a := &aobridge.Client{BaseURL: string(sec.Data["url"]), ClientID: string(sec.Data["client_id"]),
		ClientSecret: string(sec.Data["client_secret"]), HTTP: hc}
	objs, err := a.Observe(ctx, enabled)
	if err == nil {
		err = apply(ctx, c, aobridge.Name, objs)
	}
	if err != nil {
		slog.Error("ao", "err", err)
		return
	}
	slog.Info("ao", "objects", len(objs))
}

// syncFlows applies the namespace's Flows and deletes those whose Pipelines are gone.
func syncFlows(ctx context.Context, c client.Client, ns string, flows []*v1alpha1.Flow) error {
	keep := map[string]bool{}
	objs := make([]client.Object, 0, len(flows))
	for _, f := range flows {
		keep[f.Name] = true
		objs = append(objs, f)
	}
	if err := apply(ctx, c, "tekton-flows", objs); err != nil {
		return err
	}
	var old v1alpha1.FlowList
	if err := c.List(ctx, &old, client.InNamespace(ns), client.MatchingLabels{v1alpha1.LabelSource: flowsource.Source}); err != nil {
		return err
	}
	for i := range old.Items {
		if !keep[old.Items[i].Name] {
			if err := c.Delete(ctx, &old.Items[i]); client.IgnoreNotFound(err) != nil {
				return err
			}
		}
	}
	return nil
}

// syncPromotionFlows writes the PromotionFlows projected from the namespace's GitOps Promoter
// strategies, and deletes those whose strategy is gone.
func syncPromotionFlows(ctx context.Context, c client.Client, ns string) error {
	flows, err := promoterflows.Flows(ctx, c, ns)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	objs := make([]client.Object, 0, len(flows))
	for _, f := range flows {
		keep[f.Name] = true
		objs = append(objs, f)
	}
	if err := apply(ctx, c, promoterflows.Source, objs); err != nil {
		return err
	}
	var old v1alpha1.PromotionFlowList
	if err := c.List(ctx, &old, client.InNamespace(ns), client.MatchingLabels{v1alpha1.LabelSource: promoterflows.Source}); err != nil {
		return err
	}
	for i := range old.Items {
		if !keep[old.Items[i].Name] {
			if err := c.Delete(ctx, &old.Items[i]); client.IgnoreNotFound(err) != nil {
				return err
			}
		}
	}
	return nil
}

// consoleURL is the cluster's web console, for links to TaskRuns and PipelineRuns ("" when unknown).
func consoleURL(ctx context.Context, c client.Reader) string {
	u := &unstructured.Unstructured{}
	u.SetAPIVersion("config.openshift.io/v1")
	u.SetKind("Console")
	if err := c.Get(ctx, client.ObjectKey{Name: "cluster"}, u); err != nil {
		slog.Info("no console URL", "err", err)
		return ""
	}
	url, _, _ := unstructured.NestedString(u.Object, "status", "consoleURL")
	return url
}

// rollup sets each live AppRun's state from its steps and each Run's from its AppRuns: several
// engines fill the steps, none of them sees the whole run.
func rollup(ctx context.Context, c client.Client) error {
	var ars v1alpha1.AppRunList
	if err := c.List(ctx, &ars); err != nil {
		return err
	}
	byRun := map[string][]v1alpha1.State{}
	var objs []client.Object
	for _, ar := range ars.Items {
		if len(ar.Status.Steps) == 0 || ar.Labels[v1alpha1.LabelRun] == "" {
			continue
		}
		st := v1alpha1.Worst(v1alpha1.StepStates(ar.Status.Steps)...)
		k := ar.Namespace + "/" + ar.Spec.Run
		byRun[k] = append(byRun[k], st)
		if st != ar.Status.State {
			o := &v1alpha1.AppRun{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AppRun"},
				ObjectMeta: metav1.ObjectMeta{Name: ar.Name, Namespace: ar.Namespace}}
			o.Status.State = st
			objs = append(objs, o)
		}
	}
	var runs v1alpha1.RunList
	if err := c.List(ctx, &runs); err != nil {
		return err
	}
	for _, r := range runs.Items {
		states, ok := byRun[r.Namespace+"/"+r.Name]
		if !ok {
			continue
		}
		if st := v1alpha1.Worst(states...); st != r.Status.State {
			o := &v1alpha1.Run{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Run"},
				ObjectMeta: metav1.ObjectMeta{Name: r.Name, Namespace: r.Namespace}}
			o.Status.State = st
			objs = append(objs, o)
		}
	}
	return apply(ctx, c, "rollup", objs)
}

// onboardApps syncs every App that has a source: its .eagleeye/ folder becomes its Workflow and
// PromotionFlow, problems go on its conditions. The app repos are read with the GitLab engine's url,
// token and certificates (Secret eagleeye-engine-gitlab).
func onboardApps(ctx context.Context, c client.Client, secrets live.Secrets, trust live.Trust) {
	var apps v1alpha1.AppList
	if err := c.List(ctx, &apps); err != nil {
		slog.Error("onboard", "err", err)
		return
	}
	url, _ := secrets(ctx, "gitlab", "url")
	token, _ := secrets(ctx, "gitlab", "token")
	hc, err := trust(ctx, "gitlab")
	if err != nil {
		slog.Error("onboard", "err", err)
		return
	}
	repo := &gitlab.Client{BaseURL: url, Token: token, HTTP: hc}
	tmpl, err := onboard.ClusterTemplates(ctx, c)
	if err != nil {
		slog.Error("templates", "err", err)
		return
	}
	for i := range apps.Items {
		app := &apps.Items[i]
		if app.Spec.Source == nil {
			continue
		}
		res := onboard.Sync(ctx, repo, tmpl, app)
		if err := apply(ctx, c, "onboarder", res.Objects()); err != nil {
			slog.Error("onboard", "app", app.Namespace+"/"+app.Name, "err", err)
			continue
		}
		slog.Info("onboarded", "app", app.Namespace+"/"+app.Name, "valid", len(res.Errors) == 0, "commit", res.App.Status.SourceCommit)
	}
}

// apply writes each object, then its status, with server-side apply under the source's name.
func apply(ctx context.Context, c client.Client, owner string, objs []client.Object) error {
	opts := []client.PatchOption{client.FieldOwner("eagleeye-" + owner), client.ForceOwnership}
	for _, o := range objs {
		o.SetManagedFields(nil)
		o.SetResourceVersion("")
		// Each patch carries only its own part: a typed body (null creationTimestamp, status on
		// the main resource, spec on the status subresource) makes every apply a write.
		main, status, err := split(o)
		if err != nil {
			return err
		}
		if err := c.Patch(ctx, main, client.Apply, opts...); err != nil {
			return fmt.Errorf("%s/%s: %w", o.GetObjectKind().GroupVersionKind().Kind, o.GetName(), err)
		}
		if status == nil {
			continue
		}
		if err := c.Status().Patch(ctx, status, client.Apply, client.FieldOwner("eagleeye-"+owner), client.ForceOwnership); err != nil {
			return fmt.Errorf("%s/%s status: %w", o.GetObjectKind().GroupVersionKind().Kind, o.GetName(), err)
		}
	}
	return nil
}

// split returns the apply body for the object (metadata and spec) and for its status subresource
// (nil when the status is empty).
func split(o client.Object) (main, status *unstructured.Unstructured, err error) {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		return nil, nil, err
	}
	gvk := o.GetObjectKind().GroupVersionKind()
	body := func() *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		u.SetName(o.GetName())
		u.SetNamespace(o.GetNamespace())
		return u
	}

	main = body()
	main.SetLabels(o.GetLabels())
	// A source that fills only status sends no spec: an all-empty spec would blank another source's.
	if spec, ok := m["spec"]; ok && !empty(spec) {
		main.Object["spec"] = spec
	}
	if st, ok := m["status"].(map[string]any); ok && len(st) > 0 {
		status = body()
		status.Object["status"] = st
	}
	return main, status, nil
}

// empty reports whether v holds no value at all (only zero scalars, empty maps and lists).
func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case map[string]any:
		for _, e := range x {
			if !empty(e) {
				return false
			}
		}
		return true
	case []any:
		return len(x) == 0
	case string:
		return x == ""
	case bool:
		return !x
	case int64:
		return x == 0
	case float64:
		return x == 0
	}
	return false
}
