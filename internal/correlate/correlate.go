// Package correlate finds the EagleEye run and app a tool's object belongs to, from the keys the
// conductor propagates (eagleeye.io/run) or, failing that, domain keys (guid, gitlab_path).
package correlate

import (
	"context"
	"slices"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Target is where an observation lands: a run, and the app within it when known.
type Target struct {
	Namespace string
	Run       string
	App       string
	// AppRun names the run's AppRun of App.
	AppRun string
}

func (t Target) Key() string { return t.Namespace + "/" + t.Run }

type run struct {
	Target
	guid     string
	workflow string
	finished bool
	started  string
}

type app struct {
	namespace, name, gitlabPath, flow, workflow string
	envs                                        []v1alpha1.EnvironmentDef
}

// Resolver indexes runs, app runs and apps.
type Resolver struct {
	runs      []run
	appRuns   map[string][]string // ns/run -> apps
	arNames   map[string]string   // ns/run/app -> AppRun name
	apps      []app
	workflows map[string]*v1alpha1.Workflow
	flows     map[string]*v1alpha1.PromotionFlow
}

// Load reads what the resolver needs from the cluster.
func Load(ctx context.Context, c client.Reader) (*Resolver, error) {
	var runs v1alpha1.RunList
	var ars v1alpha1.AppRunList
	var apps v1alpha1.AppList
	var wfs v1alpha1.WorkflowList
	var pfs v1alpha1.PromotionFlowList
	for _, l := range []client.ObjectList{&runs, &ars, &apps, &wfs, &pfs} {
		if err := c.List(ctx, l); err != nil {
			return nil, err
		}
	}
	var objs []client.Object
	for i := range runs.Items {
		objs = append(objs, &runs.Items[i])
	}
	for i := range ars.Items {
		objs = append(objs, &ars.Items[i])
	}
	for i := range apps.Items {
		objs = append(objs, &apps.Items[i])
	}
	for i := range wfs.Items {
		objs = append(objs, &wfs.Items[i])
	}
	for i := range pfs.Items {
		objs = append(objs, &pfs.Items[i])
	}
	return FromObjects(objs), nil
}

// FromObjects builds a resolver from objects already read (tests, fixtures).
func FromObjects(objs []client.Object) *Resolver {
	r := &Resolver{appRuns: map[string][]string{}, arNames: map[string]string{}, workflows: map[string]*v1alpha1.Workflow{},
		flows: map[string]*v1alpha1.PromotionFlow{}}
	for _, o := range objs {
		switch x := o.(type) {
		case *v1alpha1.Run:
			started := ""
			if x.Status.StartedAt != nil {
				started = x.Status.StartedAt.UTC().Format("2006-01-02T15:04:05")
			}
			r.runs = append(r.runs, run{Target: Target{Namespace: x.Namespace, Run: x.Name}, guid: x.Status.Identifiers["guid"],
				workflow: x.Spec.Workflow, finished: x.Status.FinishedAt != nil, started: started})
		case *v1alpha1.AppRun:
			k := x.Namespace + "/" + x.Spec.Run
			r.appRuns[k] = append(r.appRuns[k], x.Spec.App)
			r.arNames[k+"/"+x.Spec.App] = x.Name
		case *v1alpha1.App:
			r.apps = append(r.apps, app{namespace: x.Namespace, name: x.Name, gitlabPath: x.Spec.GitlabPath,
				flow: x.Spec.PromotionFlow, workflow: x.Spec.Workflow, envs: x.Spec.Environments})
		case *v1alpha1.Workflow:
			r.workflows[x.Namespace+"/"+x.Name] = x
		case *v1alpha1.PromotionFlow:
			r.flows[x.Namespace+"/"+x.Name] = x
		}
	}
	// newest first: an unfinished run wins over a finished one, then the latest started
	slices.SortFunc(r.runs, func(a, b run) int {
		if a.finished != b.finished {
			if a.finished {
				return 1
			}
			return -1
		}
		return -strings.Compare(a.started, b.started)
	})
	return r
}

// ByRunKey resolves the eagleeye.io/run key (namespace/name) and optional app.
func (r *Resolver) ByRunKey(key, app string) (Target, bool) {
	for _, x := range r.runs {
		if x.Key() == key {
			t := x.Target
			if app != "" && slices.Contains(r.appRuns[x.Key()], app) {
				t.App, t.AppRun = app, r.arNames[x.Key()+"/"+app]
			}
			return t, true
		}
	}
	return Target{}, false
}

// ByText resolves a text that names an app's gitlab_path and, when runs share an app, a guid (an AO
// approval prompt, a pipeline variable dump...).
func (r *Resolver) ByText(text string) (Target, bool) {
	for _, x := range r.runs {
		for _, a := range r.appRuns[x.Key()] {
			ap, ok := r.app(x.Namespace, a)
			if !ok || ap.gitlabPath == "" || !strings.Contains(text, ap.gitlabPath) {
				continue
			}
			if x.guid != "" && !strings.Contains(text, x.guid) && r.sharedPath(ap.gitlabPath) {
				continue
			}
			t := x.Target
			t.App, t.AppRun = a, r.arNames[x.Key()+"/"+a]
			return t, true
		}
	}
	return Target{}, false
}

func (r *Resolver) sharedPath(path string) bool {
	n := 0
	for _, a := range r.apps {
		if a.gitlabPath == path {
			n++
		}
	}
	return n > 1
}

func (r *Resolver) app(ns, name string) (app, bool) {
	for _, a := range r.apps {
		if a.namespace == ns && a.name == name {
			return a, true
		}
	}
	return app{}, false
}

// Workflow returns the run's workflow.
func (r *Resolver) Workflow(t Target) *v1alpha1.Workflow {
	for _, x := range r.runs {
		if x.Target.Namespace == t.Namespace && x.Run == t.Run {
			return r.workflows[x.Namespace+"/"+x.workflow]
		}
	}
	return nil
}

// Guid returns the run's guid, for templates.
func (r *Resolver) Guid(t Target) string {
	for _, x := range r.runs {
		if x.Target.Namespace == t.Namespace && x.Run == t.Run {
			return x.guid
		}
	}
	return ""
}

// AppRef is an enrolled app with its flow, for adapters that look per app (Argo CD, Promoter).
type AppRef struct {
	Namespace, Name, GitlabPath string
	Flow                        *v1alpha1.PromotionFlow
	// Guid and Workflow come from the app's latest run, for templates and single-environment apps.
	Guid     string
	Workflow *v1alpha1.Workflow
	// Environments are the app's own (an app without a promotion flow: one deployed by a shared
	// Argo CD application, its environments named on the App).
	Environments []v1alpha1.EnvironmentDef
}

// Apps lists the enrolled apps.
func (r *Resolver) Apps() []AppRef {
	var out []AppRef
	for _, a := range r.apps {
		ref := AppRef{Namespace: a.namespace, Name: a.name, GitlabPath: a.gitlabPath, Flow: r.flows[a.namespace+"/"+a.flow],
			Workflow: r.workflows[a.namespace+"/"+a.workflow], Environments: a.envs}
		for _, x := range r.runs { // newest first
			if x.Namespace == a.namespace && slices.Contains(r.appRuns[x.Key()], a.name) {
				ref.Guid = x.guid
				if ref.Workflow == nil {
					ref.Workflow = r.workflows[x.Namespace+"/"+x.workflow]
				}
				break
			}
		}
		out = append(out, ref)
	}
	return out
}

// Step returns the workflow step (app steps when app is set) bound to engine whose ref matches
// all of match; empty when none.
func Step(wf *v1alpha1.Workflow, engine string, app bool, match map[string]string) string {
	if wf == nil {
		return ""
	}
	defs := wf.Spec.RunSteps
	if app {
		defs = wf.Spec.AppSteps
	}
	for _, d := range defs {
		for _, b := range []*v1alpha1.Binding{d.Run, d.Gate} {
			if b == nil || b.Engine != engine {
				continue
			}
			ok := true
			for k, v := range match {
				if b.Ref[k] != v {
					ok = false
				}
			}
			if ok {
				return d.Name
			}
		}
	}
	return ""
}

// App returns an enrolled app.
func (r *Resolver) App(ns, name string) (AppRef, bool) {
	for _, a := range r.Apps() {
		if a.Namespace == ns && a.Name == name {
			return a, true
		}
	}
	return AppRef{}, false
}

// Runs lists the runs (newest first) with their apps.
func (r *Resolver) Runs() []Target {
	var out []Target
	for _, x := range r.runs {
		for _, a := range r.appRuns[x.Key()] {
			t := x.Target
			t.App, t.AppRun = a, r.arNames[x.Key()+"/"+a]
			out = append(out, t)
		}
	}
	return out
}
