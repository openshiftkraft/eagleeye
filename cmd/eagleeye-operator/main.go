// eagleeye-operator observes every source and applies what it sees as EagleEye objects.
// Phase 2: the fixture source only.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"

	"github.com/go-logr/logr"
	"os"
	"os/signal"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/gitlab"
	"github.com/openshiftkraft/eagleeye/internal/live"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

func main() {
	ctrllog.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	variant := flag.String("variant", "full-manual", "fixture variant to serve")
	namespace := flag.String("namespace", "", "namespace to apply into (default eagleeye-fixture-<variant>)")
	interval := flag.Duration("interval", 30*time.Second, "time between observations")
	once := flag.Bool("once", false, "observe and apply once, then exit")
	printOnly := flag.Bool("print", false, "print what would be applied, touch no cluster")
	liveMode := flag.Bool("live", false, "observe the engines the workflows declare instead of a fixture")
	secretsNS := flag.String("secrets-namespace", "eagleeye-system", "live: namespace of the eagleeye-engine-<name> Secrets")
	flag.Parse()
	if *namespace == "" {
		*namespace = "eagleeye-fixture-" + *variant
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *liveMode {
		if err := runLive(ctx, *secretsNS, *interval, *once); err != nil {
			slog.Error("eagleeye-operator", "err", err)
			os.Exit(1)
		}
		return
	}
	if err := run(ctx, *variant, *namespace, *interval, *once, *printOnly); err != nil {
		slog.Error("eagleeye-operator", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, variant, ns string, interval time.Duration, once, printOnly bool) error {
	var wfs []client.Object
	for _, file := range fixtures.Workflows {
		wf, err := workflow.Load(fixtures.FS, file)
		if err != nil {
			return err
		}
		wfs = append(wfs, wf)
	}
	src, err := fixture.New(fixtures.FS, variant)
	if err != nil {
		return err
	}
	sources := []adapter.Source{src}

	if printOnly {
		objs, err := src.Observe(ctx)
		if err != nil {
			return err
		}
		for _, wf := range wfs {
			fmt.Printf("Workflow/%s\n", wf.GetName())
		}
		for _, o := range objs {
			fmt.Printf("%s/%s\t%s\n", o.GetObjectKind().GroupVersionKind().Kind, o.GetName(), state(o))
		}
		return nil
	}

	cfg, err := config.GetConfig()
	if err != nil {
		return err
	}
	c, err := client.New(cfg, client.Options{Scheme: decode.Scheme})
	if err != nil {
		return err
	}
	for {
		copies := make([]client.Object, len(wfs))
		for i, wf := range wfs {
			copies[i] = wf.DeepCopyObject().(client.Object)
		}
		if err := apply(ctx, c, "workflow", ns, copies); err != nil {
			slog.Error("apply workflow", "err", err)
		}
		for _, s := range sources {
			objs, err := s.Observe(ctx)
			if err == nil {
				err = apply(ctx, c, s.Name(), ns, objs)
			}
			if err != nil {
				slog.Error("source", "name", s.Name(), "err", err)
				continue
			}
			slog.Info("applied", "source", s.Name(), "namespace", ns, "objects", len(objs))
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
	for {
		onboardApps(ctx, c, secrets, trust, secretsNS)
		engines, errs := live.Engines(ctx, c, secrets, trust)
		for _, err := range errs {
			slog.Error("engine", "err", err)
		}
		for name, e := range engines {
			objs, err := e.Observe(ctx)
			if err == nil {
				err = apply(ctx, c, name, "", objs)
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
	return apply(ctx, c, "rollup", "", objs)
}

// onboardApps publishes the templates, then syncs every App that has a source: its .eagleeye/
// folder becomes its Workflow and PromotionFlow, problems go on its conditions. The app repos are
// read with the GitLab engine's url, token and certificates (Secret eagleeye-engine-gitlab).
func onboardApps(ctx context.Context, c client.Client, secrets live.Secrets, trust live.Trust, ns string) {
	tmpl, err := onboard.EmbeddedTemplates()
	if err == nil {
		err = apply(ctx, c, "templates", ns, tmpl.TemplateObjects(ns))
	}
	if err != nil {
		slog.Error("templates", "err", err)
	}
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
	if tmpl, err = onboard.ClusterTemplates(ctx, c); err != nil {
		slog.Error("templates", "err", err)
		return
	}
	for i := range apps.Items {
		app := &apps.Items[i]
		if app.Spec.Source == nil {
			continue
		}
		res := onboard.Sync(ctx, repo, tmpl, app)
		if err := apply(ctx, c, "onboarder", "", res.Objects()); err != nil {
			slog.Error("onboard", "app", app.Namespace+"/"+app.Name, "err", err)
			continue
		}
		slog.Info("onboarded", "app", app.Namespace+"/"+app.Name, "valid", len(res.Errors) == 0, "commit", res.App.Status.SourceCommit)
	}
}

// apply writes each object, then its status, with server-side apply under the source's name.
// ns, when set, is the namespace every object goes to (fixtures); live objects carry their own.
func apply(ctx context.Context, c client.Client, owner, ns string, objs []client.Object) error {
	opts := []client.PatchOption{client.FieldOwner("eagleeye-" + owner), client.ForceOwnership}
	for _, o := range objs {
		if ns != "" {
			o.SetNamespace(ns)
		}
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

func state(o client.Object) v1alpha1.State {
	switch x := o.(type) {
	case *v1alpha1.Run:
		return x.Status.State
	case *v1alpha1.AppRun:
		return x.Status.State
	case *v1alpha1.Advisory:
		return x.Status.State
	case *v1alpha1.App:
		return x.Status.State
	case *v1alpha1.WorkItem:
		return x.Status.State
	case *v1alpha1.AgentRun:
		return x.Status.State
	case *v1alpha1.Change:
		return x.Status.State
	case *v1alpha1.Check:
		return x.Status.State
	case *v1alpha1.Gate:
		return x.Status.State
	case *v1alpha1.Build:
		return x.Status.State
	case *v1alpha1.Deployment:
		return x.Status.State
	}
	return ""
}
