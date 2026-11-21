// eagleeye-operator records the flows of opted-in namespaces (Tekton Pipelines and their runs, as
// Flows, Runs and StepRuns), observes every engine the cluster's workflows declare and applies what
// each one knows as EagleEye objects; it also onboards the Apps that have a source.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter/mcp"
	aobridge "github.com/openshiftkraft/eagleeye/internal/bridge/ao"
	bridge "github.com/openshiftkraft/eagleeye/internal/bridge/tekton"
	promoterflows "github.com/openshiftkraft/eagleeye/internal/flowsource/promoter"
	flowsource "github.com/openshiftkraft/eagleeye/internal/flowsource/tekton"
	templateflows "github.com/openshiftkraft/eagleeye/internal/flowsource/templates"
	"github.com/openshiftkraft/eagleeye/internal/gitlab"
	"github.com/openshiftkraft/eagleeye/internal/live"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
)

func main() {
	ctrllog.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	interval := flag.Duration("interval", 30*time.Second, "time between observations")
	once := flag.Bool("once", false, "observe and apply once, then exit")
	secretsNS := flag.String("secrets-namespace", "eagleeye-system", "namespace of the eagleeye-engine-<name> Secrets")
	templatesNS := flag.String("templates-namespace", "eagleeye-templates", "namespace of the onboarding template catalog (its end-to-end flow)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := runLive(ctx, *secretsNS, *templatesNS, *interval, *once); err != nil {
		slog.Error("eagleeye-operator", "err", err)
		os.Exit(1)
	}
}

// runLive observes every engine the cluster's workflows and promotion flows declare, and applies
// what each one knows under its own field manager. Engines are rebuilt every round, so a new or
// changed workflow is picked up; an engine that fails is logged and the others still run.
// flowsInterval is how often runs are recorded (the other readers follow --interval).
const flowsInterval = 3 * time.Second

// reading holds the engines being read (name -> true).
var reading sync.Map

func runLive(ctx context.Context, secretsNS, templatesNS string, interval time.Duration, once bool) error {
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
	if live.KubeAccess, err = kubeAccess(cfg); err != nil {
		return err
	}
	// Flows (runs, steps, delegated runs, builds and checks) on their own loop: what people watch
	// as it happens is not held back by the slower readers (GitLab, TPA, Tempo).
	if once {
		observeFlows(ctx, c, console, secretsNS, trust)
	} else {
		go func() {
			for {
				t := time.Now()
				observeFlows(ctx, c, console, secretsNS, trust)
				select {
				case <-ctx.Done():
					return
				case <-time.After(flowsInterval - time.Since(t)): // every 3 s from the last start
				}
			}
		}()
	}
	for {
		if err := syncTemplateFlows(ctx, c, templatesNS); err != nil {
			slog.Error("template flows", "err", err)
		}
		onboardApps(ctx, c, secrets, trust)
		engines, errs := live.Engines(ctx, c, secretsNS, secrets, trust)
		for _, err := range errs {
			slog.Error("engine", "err", err)
		}
		// each engine on its own: a slow tool (Argo CD, TPA) does not hold back the others; one
		// still reading is not started again
		var wg sync.WaitGroup
		for name, e := range engines {
			if _, busy := reading.LoadOrStore(name, true); busy {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer reading.Delete(name)
				objs, err := e.Observe(ctx)
				if err == nil {
					err = apply(ctx, c, name, labelled(objs, "engine-"+name))
				}
				if err == nil {
					err = prune(ctx, c, "engine-"+name, objs)
				}
				if err != nil {
					slog.Error("engine", "name", name, "err", err)
					return
				}
				slog.Debug("applied", "engine", name, "objects", len(objs))
			}()
		}
		if once {
			wg.Wait()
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
	for _, ns := range nss.Items {
		enabled[ns.Name] = true
	}
	var apps v1alpha1.AppList
	if err := c.List(ctx, &apps); err != nil {
		slog.Error("apps", "err", err)
	}
	// namespaces in parallel, AO beside them: a cycle takes as long as the slowest, not their sum
	var wg sync.WaitGroup
	timed := func(what string, f func()) {
		defer wg.Done()
		t := time.Now()
		f()
		if d := time.Since(t); d > 5*time.Second {
			slog.Warn("slow", "reader", what, "took", d.Round(time.Millisecond))
		}
	}
	wg.Add(1)
	go timed("ao", func() { observeAO(ctx, c, secretsNS, trust, enabled) })
	wg.Add(1)
	go timed("ao flows", func() { conductAO(ctx, c, secretsNS, trust) })
	for _, ns := range nss.Items {
		wg.Add(1)
		go timed("namespace "+ns.Name, func() { observeNamespace(ctx, c, ns.Name, apps.Items, console) })
	}
	wg.Wait()
}

// observeNamespace records one namespace's flows, runs, builds and checks.
func observeNamespace(ctx context.Context, c client.Client, ns string, apps []v1alpha1.App, console string) {
	{
		flows, err := flowsource.Flows(ctx, c, ns)
		if err == nil {
			err = syncFlows(ctx, c, ns, flows)
		}
		if err != nil {
			slog.Error("flows", "namespace", ns, "err", err)
			return
		}
		if err := syncPromotionFlows(ctx, c, ns); err != nil {
			slog.Error("promotion flows", "namespace", ns, "err", err)
		}
		t0 := time.Now()
		if outs, err := bridge.RecordOutcomes(ctx, c, ns, apps, console); err != nil {
			slog.Error("outcomes", "namespace", ns, "err", err)
		} else if err := apply(ctx, c, bridge.Outcomes, outs); err != nil {
			slog.Error("outcomes", "namespace", ns, "err", err)
		}
		t1 := time.Now()
		objs, err := bridge.Observe(ctx, c, ns, flows, console)
		t2 := time.Now()
		if err == nil {
			err = apply(ctx, c, bridge.Name, objs)
		}
		if time.Since(t0) > 5*time.Second {
			slog.Warn("slow", "namespace", ns, "outcomes", t1.Sub(t0).Round(time.Millisecond), "observe", t2.Sub(t1).Round(time.Millisecond),
				"apply", time.Since(t2).Round(time.Millisecond), "objects", len(objs))
		}
		if err != nil {
			slog.Error("bridge", "namespace", ns, "err", err)
			return
		}
		slog.Debug("flows", "namespace", ns, "flows", len(flows), "objects", len(objs))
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

// conductAO records the flows AO conducts: one ConfigMap per AO project in the secrets namespace
// (label eagleeye.io/conductor=ao, key flow.yaml) maps its workflows to a Flow, Runs and StepRuns.
func conductAO(ctx context.Context, c client.Client, secretsNS string, trust live.Trust) {
	var cms corev1.ConfigMapList
	if err := c.List(ctx, &cms, client.InNamespace(secretsNS), client.MatchingLabels{aobridge.LabelConductor: "ao"}); err != nil {
		slog.Error("ao flows", "err", err)
		return
	}
	for _, cm := range cms.Items {
		cfg, err := aobridge.ParseFlowConfig(cm.Data["flow.yaml"])
		if err != nil {
			slog.Error("ao flows", "config", cm.Name, "err", err)
			continue
		}
		cfg.Mapping = cm.Namespace + "/" + cm.Name
		var sec corev1.Secret
		if err := c.Get(ctx, client.ObjectKey{Namespace: secretsNS, Name: cfg.Credentials}, &sec); err != nil {
			slog.Error("ao flows", "config", cm.Name, "err", err)
			continue
		}
		hc, err := trust(ctx, "ao")
		if err != nil {
			slog.Error("ao flows", "err", err)
			return
		}
		a := &aobridge.Client{BaseURL: string(sec.Data["url"]), ClientID: string(sec.Data["client_id"]),
			ClientSecret: string(sec.Data["client_secret"]), HTTP: hc}
		t0 := time.Now()
		o, err := a.Read(ctx, cfg)
		t1 := time.Now()
		if err != nil {
			slog.Error("ao flows", "config", cm.Name, "err", err)
			continue
		}
		objs := append([]client.Object{aobridge.ProjectFlow(cfg, o, a.BaseURL)}, aobridge.Conduct(cfg, o, a.BaseURL)...)
		if err := apply(ctx, c, aobridge.ConductorName, objs); err != nil {
			slog.Error("ao flows", "config", cm.Name, "err", err)
			continue
		}
		if time.Since(t0) > 5*time.Second {
			slog.Warn("slow", "ao config", cm.Name, "read", t1.Sub(t0).Round(time.Millisecond), "apply", time.Since(t1).Round(time.Millisecond), "objects", len(objs))
		}
		slog.Debug("ao flows", "config", cm.Name, "objects", len(objs))
	}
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

// labelled marks objects with the reader that wrote them (eagleeye.io/source).
func labelled(objs []client.Object, source string) []client.Object {
	for _, o := range objs {
		if o.GetObjectKind().GroupVersionKind().Kind == "App" { // added to, not owned
			continue
		}
		l := o.GetLabels()
		if l == nil {
			l = map[string]string{}
		}
		l[v1alpha1.LabelSource] = source
		o.SetLabels(l)
	}
	return objs
}

// prune deletes what a reader wrote earlier and no longer reports while it was still open
// (Pending, Running, Waiting): the tool moved on (a promotion replaced by a newer one). Finished
// objects stay: they are history. Only the kinds and namespaces of this round are looked at.
func prune(ctx context.Context, c client.Client, source string, objs []client.Object) error {
	kept := map[string]bool{}
	scopes := map[schema.GroupVersionKind]map[string]bool{}
	for _, o := range objs {
		gvk := o.GetObjectKind().GroupVersionKind()
		kept[gvk.Kind+"/"+o.GetNamespace()+"/"+o.GetName()] = true
		if scopes[gvk] == nil {
			scopes[gvk] = map[string]bool{}
		}
		scopes[gvk][o.GetNamespace()] = true
	}
	for gvk, nss := range scopes {
		if gvk.Kind == "App" { // readers add to an app (its policy); they never own it
			continue
		}
		for ns := range nss {
			list := &unstructured.UnstructuredList{}
			list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
			if err := c.List(ctx, list, client.InNamespace(ns), client.MatchingLabels{v1alpha1.LabelSource: source}); err != nil {
				return err
			}
			for i := range list.Items {
				o := &list.Items[i]
				state, _, _ := unstructured.NestedString(o.Object, "status", "state")
				open := state == "" || state == string(v1alpha1.Pending) || state == string(v1alpha1.Running) || state == string(v1alpha1.Waiting)
				if kept[gvk.Kind+"/"+ns+"/"+o.GetName()] || !open {
					continue
				}
				if err := c.Delete(ctx, o); client.IgnoreNotFound(err) != nil {
					return err
				}
				slog.Info("pruned", "source", source, "kind", gvk.Kind, "namespace", ns, "name", o.GetName())
			}
		}
	}
	return nil
}

// kubeAccess gives readers the operator's own bearer token (for services behind the cluster's
// auth, like Tempo's gateway) and pod logs.
func kubeAccess(cfg *rest.Config) (mcp.Kube, error) {
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return mcp.Kube{}, err
	}
	token := func() (string, error) {
		if cfg.BearerToken != "" {
			return cfg.BearerToken, nil
		}
		if cfg.BearerTokenFile != "" {
			b, err := os.ReadFile(cfg.BearerTokenFile) // re-read: the projected token rotates
			return strings.TrimSpace(string(b)), err
		}
		return "", fmt.Errorf("no bearer token in the client configuration")
	}
	logs := func(ctx context.Context, ns, selector string, since time.Duration) ([]string, error) {
		pods, err := cs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			return nil, err
		}
		secs := int64(since.Seconds())
		var lines []string
		for _, p := range pods.Items {
			b, err := cs.CoreV1().Pods(ns).GetLogs(p.Name, &corev1.PodLogOptions{SinceSeconds: &secs}).DoRaw(ctx)
			if err != nil {
				return nil, err
			}
			lines = append(lines, strings.Split(string(b), "\n")...)
		}
		return lines, nil
	}
	return mcp.Kube{Token: token, PodLogs: logs}, nil
}

// syncTemplateFlows writes the onboarding catalog's end-to-end flow (internal/flowsource/templates).
func syncTemplateFlows(ctx context.Context, c client.Client, ns string) error {
	flows, err := templateflows.Flows(ctx, c, ns)
	if err != nil || len(flows) == 0 {
		return err
	}
	objs := make([]client.Object, 0, len(flows))
	for _, f := range flows {
		objs = append(objs, f)
	}
	return apply(ctx, c, templateflows.Source, objs)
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
	// several at a time: a write is a round trip to the API server
	sem := make(chan struct{}, 8)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
	)
	for _, o := range objs {
		o.SetManagedFields(nil)
		o.SetResourceVersion("")
		// Each patch carries only its own part: a typed body (null creationTimestamp, status on
		// the main resource, spec on the status subresource) makes every apply a write.
		main, status, err := split(o)
		if err != nil {
			return err
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			kind := o.GetObjectKind().GroupVersionKind().Kind
			err := applyOnce(owner, main, func() error { return c.Patch(ctx, main, client.Apply, opts...) })
			if err == nil && status != nil {
				err = applyOnce(owner, status, func() error {
					return c.Status().Patch(ctx, status, client.Apply, client.FieldOwner("eagleeye-"+owner), client.ForceOwnership)
				})
			}
			if err != nil {
				mu.Lock()
				if first == nil {
					first = fmt.Errorf("%s/%s: %w", kind, o.GetName(), err)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return first
}

// applied remembers what was last written per owner and object part, so an unchanged object is
// not written again (each write is a round trip); everything is rewritten every reapplyAfter in
// case it was changed or deleted behind EagleEye's back.
var applied sync.Map // owner/kind/ns/name/part -> appliedAt

type appliedAt struct {
	sum [32]byte
	at  time.Time
}

const reapplyAfter = 5 * time.Minute

func applyOnce(owner string, body *unstructured.Unstructured, write func() error) error {
	part := "main"
	if _, ok := body.Object["status"]; ok {
		part = "status"
	}
	key := owner + "/" + body.GetKind() + "/" + body.GetNamespace() + "/" + body.GetName() + "/" + part
	b, err := json.Marshal(body.Object)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	if v, ok := applied.Load(key); ok && v.(appliedAt).sum == sum && time.Since(v.(appliedAt).at) < reapplyAfter {
		return nil
	}
	if err := write(); err != nil {
		applied.Delete(key)
		return err
	}
	applied.Store(key, appliedAt{sum: sum, at: time.Now()})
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
	if a := o.GetAnnotations(); len(a) > 0 {
		main.SetAnnotations(a) // what the source says about it (where a flow is defined)
	}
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
