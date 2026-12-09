package api

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// index holds every EagleEye object of one namespace, or of all ("").
type index struct {
	objs   map[string]client.Object // namespace/Kind/name
	byKind map[string][]client.Object
}

func load(ctx context.Context, c client.Reader, ns string) (*index, error) {
	ix := &index{objs: map[string]client.Object{}, byKind: map[string][]client.Object{}}
	lists := map[string]client.ObjectList{
		"Run": &v1alpha1.RunList{}, "Advisory": &v1alpha1.AdvisoryList{}, "App": &v1alpha1.AppList{},
		"AppRun": &v1alpha1.AppRunList{}, "WorkItem": &v1alpha1.WorkItemList{}, "AgentRun": &v1alpha1.AgentRunList{},
		"Change": &v1alpha1.ChangeList{}, "Check": &v1alpha1.CheckList{}, "Gate": &v1alpha1.GateList{},
		"Build": &v1alpha1.BuildList{}, "Deployment": &v1alpha1.DeploymentList{}, "SBOM": &v1alpha1.SBOMList{},
		"Workflow": &v1alpha1.WorkflowList{}, "PromotionFlow": &v1alpha1.PromotionFlowList{},
		"Promotion": &v1alpha1.PromotionList{}, "Flow": &v1alpha1.FlowList{}, "StepRun": &v1alpha1.StepRunList{},
		"TestRun": &v1alpha1.TestRunList{},
	}
	nss := []string{ns}
	if ns == "" {
		// a viewer who cannot list cluster-wide (a tenant's user) sees their own projects' objects
		var err error
		if nss, err = viewerNamespaces(ctx, c); err != nil {
			return nil, err
		}
	}
	// the kinds (and namespaces) are listed in parallel: a view waits for the slowest list, not for their sum
	var wg sync.WaitGroup
	var mu sync.Mutex
	errs := make(chan error, len(lists)*len(nss))
	for kind, proto := range lists {
		for _, n := range nss {
			wg.Add(1)
			go func() {
				defer wg.Done()
				l := proto.DeepCopyObject().(client.ObjectList)
				if err := listRetried(ctx, c, l, n); err != nil {
					if n != "" && apierrors.IsForbidden(err) {
						return // a kind this viewer may not read there
					}
					errs <- err
					return
				}
				mu.Lock()
				defer mu.Unlock()
				for _, o := range items(l) {
					ix.objs[o.GetNamespace()+"/"+kind+"/"+o.GetName()] = o
					ix.byKind[kind] = append(ix.byKind[kind], o)
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return nil, err
	}
	return ix, nil
}

// viewerNamespaces: every namespace ("") when the viewer can list EagleEye objects cluster-wide,
// else those of their projects that hold any (a Flow, an App, a Run or an Advisory).
func viewerNamespaces(ctx context.Context, c client.Reader) ([]string, error) {
	projects, err := namespaces(ctx, c, &v1alpha1.RunList{})
	if err != nil || len(projects) == 1 && projects[0] == "" {
		return projects, err
	}
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		out []string
	)
	for _, p := range projects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, l := range []client.ObjectList{&v1alpha1.FlowList{}, &v1alpha1.AppList{}, &v1alpha1.RunList{}, &v1alpha1.AdvisoryList{}} {
				if err := c.List(ctx, l, client.InNamespace(p), client.Limit(1)); err == nil && meta.LenList(l) > 0 {
					mu.Lock()
					out = append(out, p)
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	slices.Sort(out)
	return out, nil
}

func items(l client.ObjectList) []client.Object {
	var out []client.Object
	add := func(o client.Object) { out = append(out, o) }
	switch l := l.(type) {
	case *v1alpha1.RunList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.AdvisoryList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.AppList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.AppRunList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.WorkItemList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.AgentRunList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.ChangeList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.CheckList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.GateList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.BuildList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.DeploymentList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.SBOMList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.WorkflowList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.PromotionFlowList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.PromotionList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.FlowList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.StepRunList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	case *v1alpha1.TestRunList:
		for i := range l.Items {
			add(&l.Items[i])
		}
	}
	return out
}

// get returns the object ref ("Kind/name") in namespace ns.
func get[T client.Object](ix *index, ns, ref string) (T, bool) {
	t, ok := ix.objs[ns+"/"+ref].(T)
	return t, ok
}

func all[T client.Object](ix *index, kind string) []T {
	var out []T
	for _, o := range ix.byKind[kind] {
		if t, ok := o.(T); ok {
			out = append(out, t)
		}
	}
	return out
}

// RunRef points to a run view.
type RunRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Title     string `json:"title"`
}

func (ix *index) runRef(ns, name string) *RunRef {
	run, ok := get[*v1alpha1.Run](ix, ns, "Run/"+name)
	if !ok {
		return nil
	}
	return &RunRef{Namespace: ns, Name: name, Title: ix.title(run)}
}

// title names a run by what it remediates: "woodstox-core 6.0.3.rhlw-00001".
func (ix *index) title(run *v1alpha1.Run) string {
	adv, ok := get[*v1alpha1.Advisory](ix, run.Namespace, "Advisory/"+run.Status.Advisory)
	if !ok {
		return run.Name
	}
	return advisoryTitle(adv)
}

func advisoryTitle(adv *v1alpha1.Advisory) string {
	pkg := adv.Status.Package
	if pkg == "" {
		return adv.Name
	}
	if i := strings.LastIndex(pkg, "/"); i >= 0 {
		pkg = pkg[i+1:]
	}
	return strings.TrimSpace(pkg + " " + adv.Status.FixedVersion)
}

func (ix *index) ticket(ns, name string) *TicketView {
	wi, ok := get[*v1alpha1.WorkItem](ix, ns, "WorkItem/"+name)
	if !ok {
		return nil
	}
	return &TicketView{Number: wi.Status.Number, TicketState: wi.Status.TicketState, State: wi.Status.State, Links: wi.Status.Links}
}

func timeKey(t *metav1.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05")
}

func newestFirst(a, b *metav1.Time) int { return -strings.Compare(timeKey(a), timeKey(b)) }

// engineName is how the UI names an engine of the run's workflow: its displayName, else its name.
func (ix *index) engineName(ns, run, engine string) string {
	if r, ok := get[*v1alpha1.Run](ix, ns, "Run/"+run); ok {
		if wf, ok := get[*v1alpha1.Workflow](ix, ns, "Workflow/"+r.Spec.Workflow); ok {
			if e, ok := wf.Spec.Engines[engine]; ok && e.DisplayName != "" {
				return e.DisplayName
			}
		}
	}
	return engine
}

// conductor returns the engine conducting the run, and its UI name.
func (ix *index) conductor(ns, run string) (engine, name string) {
	r, ok := get[*v1alpha1.Run](ix, ns, "Run/"+run)
	if !ok {
		return "", "the conductor"
	}
	if wf, ok := get[*v1alpha1.Workflow](ix, ns, "Workflow/"+r.Spec.Workflow); ok {
		return wf.Spec.Conductor, ix.engineName(ns, run, wf.Spec.Conductor)
	}
	return "", "the conductor"
}

// gateKey names a gate the way its engine does (AO node, GitLab job, Promoter key...).
func gateKey(g *v1alpha1.Gate) string {
	for _, k := range []string{"node", "job", "key", "approvalTask", "application"} {
		if v := g.Spec.Ref[k]; v != "" {
			return v
		}
	}
	return g.Name
}

// listRetried lists one kind, again (twice at most) when the API server dropped the connection
// (GOAWAY, a reset): a refused or unknown read is not retried.
func listRetried(ctx context.Context, c client.Reader, l client.ObjectList, ns string) error {
	var err error
	for try := 0; try < 3; try++ {
		if err = c.List(ctx, l, client.InNamespace(ns)); err == nil || !transient(err) || ctx.Err() != nil {
			return err
		}
		time.Sleep(time.Duration(try+1) * 200 * time.Millisecond)
	}
	return err
}

func transient(err error) bool {
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsNotFound(err) || meta.IsNoMatchError(err) ||
		apierrors.IsBadRequest(err) || apierrors.IsInvalid(err) {
		return false
	}
	return true
}
