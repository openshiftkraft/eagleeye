// Package argocd is the adapter of Argo CD: each app environment's Application gives the
// Deployment (sync, health, running image, rollout history, events); a sync is its start action.
package argocd

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

var (
	Application = schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"}
	Event       = schema.GroupVersionKind{Version: "v1", Kind: "Event"}
)

type Adapter struct {
	Engine string
	C      client.Client
	// Namespace holds the Applications (openshift-gitops) unless a binding names another.
	Namespace  string
	ArgoURL    string
	ConsoleURL string
	Resolve    func(context.Context) (*correlate.Resolver, error)
}

var _ adapter.Source = (*Adapter)(nil)

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

// envBinding is an app environment Argo CD deploys.
type envBinding struct {
	app     correlate.AppRef
	env     string
	binding v1alpha1.Binding
}

// bindings lists the app environments bound to this engine: the promotion flow's environments, or
// for an app without a flow the workflow's Deploy step as environment "default".
func (a *Adapter) bindings(res *correlate.Resolver) []envBinding {
	var out []envBinding
	for _, app := range res.Apps() {
		if app.Flow == nil && len(app.Environments) > 0 {
			for _, e := range app.Environments {
				if e.Deploy.Engine == a.Engine || (e.Deploy.Engine == "" && e.Deploy.Ref["application"] != "") {
					out = append(out, envBinding{app, e.Name,
						workflow.Render(e.Deploy, map[string]string{"app": app.Name, "env": e.Name, "guid": app.Guid})})
				}
			}
			continue
		}
		if app.Flow != nil {
			for _, e := range app.Flow.Spec.Environments {
				if e.Deploy.Engine == a.Engine {
					out = append(out, envBinding{app, e.Name,
						workflow.Render(e.Deploy, map[string]string{"app": app.Name, "env": e.Name, "guid": app.Guid})})
				}
			}
			continue
		}
		if app.Workflow == nil {
			continue
		}
		for _, d := range app.Workflow.Spec.AppSteps {
			if d.Run != nil && d.Run.Engine == a.Engine && d.Run.Ref["application"] != "" {
				out = append(out, envBinding{app, "default",
					workflow.Render(*d.Run, map[string]string{"app": app.Name, "env": "default", "guid": app.Guid})})
			}
		}
	}
	return out
}

func (a *Adapter) appNamespace(b v1alpha1.Binding) string {
	if ns := b.Ref["namespace"]; ns != "" {
		return ns
	}
	return a.Namespace
}

// State maps Argo CD health to an EagleEye state.
func State(health string) v1alpha1.State {
	switch health {
	case "Healthy":
		return v1alpha1.Succeeded
	case "Progressing":
		return v1alpha1.Running
	case "Suspended":
		return v1alpha1.Waiting
	case "Degraded", "Missing":
		return v1alpha1.Failed
	}
	return v1alpha1.Pending
}

func short(sha string) string { return kube.Short(sha) }

func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	res, err := a.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	// environments in parallel (a few at a time): each one is several reads of the cluster
	ebs := a.bindings(res)
	ds := make([]client.Object, len(ebs))
	errs := make([]error, len(ebs))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, eb := range ebs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ds[i], errs[i] = a.observeEnv(ctx, eb)
		}()
	}
	wg.Wait()
	var out []client.Object
	for i := range ebs {
		if errs[i] != nil {
			return nil, errs[i]
		}
		if ds[i] != nil {
			out = append(out, ds[i])
		}
	}
	return out, nil
}

// observeEnv reads one app's environment: its Argo CD Application, workload, image and history.
func (a *Adapter) observeEnv(ctx context.Context, eb envBinding) (client.Object, error) {
	name, ns := eb.binding.Ref["application"], a.appNamespace(eb.binding)
	app, err := kube.Get(ctx, a.C, Application, ns, name)
	if err != nil {
		return nil, nil // not deployed (yet), or not visible
	}
	links, err := a.links(ctx, eb.app.Namespace)
	if err != nil {
		return nil, err
	}
	d := kube.Deployment(eb.app.Namespace, eb.app.Name+"-"+eb.env)
	d.Spec.App, d.Spec.Environment = eb.app.Name, eb.env
	health, sync := kube.Str(app.Object, "status", "health", "status"), kube.Str(app.Object, "status", "sync", "status")
	d.Status.State, d.Status.Sync, d.Status.Health = State(health), sync, health
	d.Status.Identifiers = map[string]string{"revision": short(kube.Str(app.Object, "status", "sync", "revision"))}
	d.Status.Links = []v1alpha1.Link{{Kind: "argoApp", URL: fmt.Sprintf("%s/applications/%s/%s", strings.TrimRight(a.ArgoURL, "/"), ns, name), Label: "Argo CD"}}
	if dest := kube.Str(app.Object, "spec", "destination", "namespace"); dest != "" && a.ConsoleURL != "" {
		d.Status.Links = append(d.Status.Links, v1alpha1.Link{Kind: "consoleProject",
			URL: strings.TrimRight(a.ConsoleURL, "/") + "/k8s/cluster/projects/" + dest, Label: "Project"})
	}
	d.Status.Image = links.image(app.Object, eb.app.Name)
	if w := eb.binding.Ref["workload"]; w != "" {
		// an Application deploying several apps: the app is its workload, with the health Argo CD
		// reports for that resource
		for _, r := range kube.Slice(app.Object, "status", "resources") {
			m, _ := r.(map[string]any)
			if kube.Str(m, "kind") == "Deployment" && kube.Str(m, "name") == w {
				if h := kube.Str(m, "health", "status"); h != "" {
					d.Status.State, d.Status.Health = State(h), h
				}
			}
		}
		if img := a.workloadImage(ctx, kube.Str(app.Object, "spec", "destination", "namespace"), w, eb.app.Name, links); img != nil {
			d.Status.Image = img
		}
	} else if d.Status.Image == nil {
		// an image deployed by tag (no digest in Argo CD's summary): the digest the pods of the
		// Application's own Deployment report
		if ns, w := ownDeployment(app.Object, eb.app.Name); w != "" {
			d.Status.Image = a.workloadImage(ctx, ns, w, eb.app.Name, links)
		}
	}

	hist := kube.Slice(app.Object, "status", "history")
	for i := len(hist) - 1; i >= 0; i-- { // Argo CD lists oldest first
		h, _ := hist[i].(map[string]any)
		rev := kube.Str(h, "revision")
		at := kube.Time(h, "deployedAt")
		if at == nil {
			continue
		}
		// an environment branch commit made by a promotion stands for the release it carries
		src := short(rev)
		if dry := links.dry[eb.app.Name+"/"+eb.env+"/"+src]; dry != "" {
			src = dry
		}
		promotion := links.promotion[eb.app.Name+"/"+eb.env+"/"+src]
		if i == len(hist)-1 {
			// a dry source in another repository (a deployment repo): its commit names no release of
			// the app; the running image's build does
			if img := d.Status.Image; img != nil && links.change[src] == "" && links.build[src] == "" &&
				links.run[src] == "" && links.commit[img.Digest] != "" {
				src = short(links.commit[img.Digest])
				d.Status.Identifiers["revision"] = src
			}
		}
		r := v1alpha1.Rollout{At: *at, Revision: src, Health: "", Change: links.change[src],
			Build: links.build[src], Promotion: promotion, Run: links.run[src]}
		if i == len(hist)-1 {
			r.Health, r.Image = health, d.Status.Image
		}
		d.Status.History = append(d.Status.History, r)
	}
	// a workload of an Application deploying several apps: the Application's revisions are the
	// shared deployment repo's; the app's release is the commit its running image was built from
	if eb.binding.Ref["workload"] != "" {
		var at *metav1.Time
		if len(d.Status.History) > 0 {
			at = &d.Status.History[0].At
		}
		d.Status.History = nil
		// the deployed workload, the running app (its Route) and the deployment repo's commits
		dest := kube.Str(app.Object, "spec", "destination", "namespace")
		if dest != "" && a.ConsoleURL != "" {
			d.Status.Links = append(d.Status.Links, v1alpha1.Link{Kind: "workload", Label: eb.binding.Ref["workload"],
				URL: strings.TrimRight(a.ConsoleURL, "/") + "/k8s/ns/" + dest + "/deployments/" + eb.binding.Ref["workload"]})
		}
		if rt, err := kube.Get(ctx, a.C, schema.GroupVersionKind{Group: "route.openshift.io", Version: "v1", Kind: "Route"}, dest, eb.binding.Ref["workload"]); err == nil {
			if h := kube.Str(rt.Object, "spec", "host"); h != "" {
				d.Status.Links = append(d.Status.Links, v1alpha1.Link{Kind: "app", URL: "https://" + h, Label: h})
			}
		}
		if repo := strings.TrimSuffix(kube.Str(app.Object, "spec", "source", "repoURL"), ".git"); strings.HasPrefix(repo, "http") {
			ref := kube.Str(app.Object, "spec", "source", "targetRevision")
			if ref == "" || ref == "HEAD" {
				ref = "main"
			}
			d.Status.Links = append(d.Status.Links, v1alpha1.Link{Kind: "deployRepo", URL: repo + "/-/commits/" + ref, Label: lastPath(repo)})
		}
		if img := d.Status.Image; img != nil && links.commit[img.Digest] != "" && at != nil {
			src := short(links.commit[img.Digest])
			d.Status.Identifiers["revision"] = src
			d.Status.History = []v1alpha1.Rollout{{At: *at, Revision: src, Health: d.Status.Health, Image: img,
				Change: links.change[src], Build: links.build[src], Run: links.run[src]}}
		}
	}
	if d.Status.Events, err = a.events(ctx, ns, name); err != nil {
		return nil, err
	}
	return d, nil
}

// links indexes, by short revision, the EagleEye change, build, run and promotion behind a rollout.
type links struct {
	change, build, run, promotion map[string]string
	dry                           map[string]string    // env/hydrated commit -> the release's revision
	signed                        map[string]*bool     // digest -> signed, from the build that made it
	sboms                         map[string]string    // digest -> SBOM name
	appSBOMs                      map[string][]sbomAt  // app -> its SBOMs, oldest first
	built                         map[string]time.Time // digest -> when the build that made it started
	commit                        map[string]string    // digest -> the commit its build was made from
}

func (a *Adapter) links(ctx context.Context, ns string) (*links, error) {
	l := &links{change: map[string]string{}, build: map[string]string{}, run: map[string]string{},
		promotion: map[string]string{}, dry: map[string]string{}, signed: map[string]*bool{}, sboms: map[string]string{}, appSBOMs: map[string][]sbomAt{}, built: map[string]time.Time{}, commit: map[string]string{}}
	var changes v1alpha1.ChangeList
	var builds v1alpha1.BuildList
	var promos v1alpha1.PromotionList
	var sboms v1alpha1.SBOMList
	var ars v1alpha1.AppRunList
	for _, list := range []client.ObjectList{&changes, &builds, &promos, &sboms, &ars} {
		if err := a.C.List(ctx, list, client.InNamespace(ns)); err != nil {
			return nil, err
		}
	}
	for _, c := range changes.Items {
		if mc := c.Status.MergeCommit; mc != nil {
			l.change[short(mc.SHA)] = c.Name
			for _, ar := range ars.Items {
				if ar.Status.Change == c.Name {
					l.run[short(mc.SHA)] = ar.Spec.Run
				}
			}
		}
	}
	for _, b := range builds.Items {
		if sha := b.Status.Identifiers["commitSha"]; sha != "" {
			l.build[short(sha)] = b.Name
		}
		for _, img := range b.Status.Images {
			if img.Signed != nil {
				l.signed[img.Digest] = img.Signed
			}
			if sha := b.Status.Identifiers["commitSha"]; sha != "" && img.Digest != "" {
				l.commit[img.Digest] = sha
			}
			if b.Status.StartedAt != nil && img.Digest != "" {
				l.built[img.Digest] = b.Status.StartedAt.Time
			}
		}
	}
	for _, p := range promos.Items {
		// keyed by app too: apps hydrated from one deployment repo share its commits
		l.promotion[p.Spec.App+"/"+p.Spec.To+"/"+short(p.Spec.Release.Revision)] = p.Name
		if h := p.Status.Identifiers["hydrated"]; h != "" {
			l.dry[p.Spec.App+"/"+p.Spec.To+"/"+short(h)] = short(p.Spec.Release.Revision)
		}
	}
	for _, s := range sboms.Items {
		l.sboms[s.Spec.Subject] = s.Name
		var at time.Time
		if s.Status.FinishedAt != nil {
			at = s.Status.FinishedAt.Time
		}
		l.appSBOMs[s.Spec.App] = append(l.appSBOMs[s.Spec.App], sbomAt{s.Name, at})
	}
	for _, list := range l.appSBOMs {
		slices.SortStableFunc(list, func(x, y sbomAt) int { return x.at.Compare(y.at) })
	}
	return l, nil
}

type sbomAt struct {
	name string
	at   time.Time
}

// appSBOM is the SBOM of an app's image when no SBOM names its digest (SBOMs named after the app):
// the first one uploaded after the build that made the image started, none while that build hasn't
// uploaded one (an older SBOM describes an older image); the app's newest when the build is unknown.
func (l *links) appSBOM(app, digest string) string {
	list := l.appSBOMs[app]
	if len(list) == 0 {
		return ""
	}
	start, ok := l.built[digest]
	if !ok {
		return list[len(list)-1].name
	}
	for _, s := range list {
		if !s.at.Before(start) {
			return s.name
		}
	}
	return ""
}

func lastPath(u string) string { return u[strings.LastIndex(u, "/")+1:] }

// ownDeployment is the Deployment an Application manages for the app: the one named after the
// app, or its only Deployment.
func ownDeployment(app map[string]any, name string) (ns, deployment string) {
	var found [][2]string
	for _, r := range kube.Slice(app, "status", "resources") {
		m, _ := r.(map[string]any)
		if kube.Str(m, "kind") != "Deployment" {
			continue
		}
		d := [2]string{kube.Str(m, "namespace"), kube.Str(m, "name")}
		if strings.Contains(d[1], name) {
			return d[0], d[1]
		}
		found = append(found, d)
	}
	if len(found) == 1 {
		return found[0][0], found[0][1]
	}
	return "", ""
}

// workloadImage is the image a Deployment runs (an Application deploying several apps): the
// digest its pods report, and the app's newest SBOM when no SBOM names that digest.
func (a *Adapter) workloadImage(ctx context.Context, ns, name, app string, l *links) *v1alpha1.Image {
	if ns == "" {
		return nil
	}
	pods, err := kube.List(ctx, a.C, schema.GroupVersionKind{Version: "v1", Kind: "Pod"}, ns)
	if err != nil {
		return nil
	}
	for _, p := range pods {
		if !strings.HasPrefix(p.GetName(), name+"-") || kube.Str(p.Object, "status", "phase") != "Running" {
			continue
		}
		for _, cs := range kube.Slice(p.Object, "status", "containerStatuses") {
			m, _ := cs.(map[string]any)
			ref, digest, ok := strings.Cut(kube.Str(m, "imageID"), "@")
			if !ok {
				continue
			}
			img := &v1alpha1.Image{Name: app, Ref: strings.SplitN(kube.Str(m, "image"), "@", 2)[0], Digest: digest,
				SBOM: l.sboms[digest], Signed: l.signed[digest]}
			if img.Ref == "" {
				img.Ref = ref
			}
			if img.SBOM == "" {
				img.SBOM = l.appSBOM(app, digest)
			}
			return img
		}
	}
	return nil
}

// image is the app's running image from the Application's summary (ref@sha256:...).
func (l *links) image(app map[string]any, name string) *v1alpha1.Image {
	images := kube.Slice(app, "status", "summary", "images")
	slices.SortStableFunc(images, func(x, y any) int { // the app's own image first
		xs, _ := x.(string)
		if strings.Contains(xs, name) {
			return -1
		}
		return 0
	})
	for _, i := range images {
		s, _ := i.(string)
		ref, digest, ok := strings.Cut(s, "@")
		if !ok {
			continue
		}
		return &v1alpha1.Image{Name: name, Ref: ref, Digest: digest, SBOM: l.sboms[digest], Signed: l.signed[digest]}
	}
	return nil
}

// events lists the Kubernetes events of the Application, newest first.
func (a *Adapter) events(ctx context.Context, ns, name string) ([]v1alpha1.Event, error) {
	evs, err := kube.List(ctx, a.C, Event, ns)
	if err != nil {
		return nil, err
	}
	var out []v1alpha1.Event
	for _, e := range evs {
		if kube.Str(e.Object, "involvedObject", "name") != name || kube.Str(e.Object, "involvedObject", "kind") != "Application" {
			continue
		}
		at := kube.Time(e.Object, "lastTimestamp")
		if at == nil {
			at = kube.Time(e.Object, "eventTime")
		}
		if at == nil {
			continue
		}
		out = append(out, v1alpha1.Event{At: *at, Source: "argocd", Type: kube.Str(e.Object, "type"),
			Reason: kube.Str(e.Object, "reason"), Object: "Application/" + name, Message: kube.Str(e.Object, "message")})
	}
	slices.SortFunc(out, func(x, y v1alpha1.Event) int { return y.At.Compare(x.At.Time) })
	if len(out) > 20 {
		out = out[:20]
	}
	return out, nil
}
