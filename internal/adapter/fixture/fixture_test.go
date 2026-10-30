package fixture

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

func load(t *testing.T, variant string) []client.Object {
	t.Helper()
	f, err := New(fixtures.FS, variant)
	if err != nil {
		t.Fatal(err)
	}
	objs, err := f.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return objs
}

func kindName(o client.Object) string {
	return o.GetObjectKind().GroupVersionKind().Kind + "/" + o.GetName()
}

// TestVariants checks the metamodel's rules on every stub variant.
func TestVariants(t *testing.T) {
	wfs := map[string]*v1alpha1.Workflow{}
	for name, file := range fixtures.Workflows {
		wf, err := workflow.Load(fixtures.FS, file)
		if err != nil {
			t.Fatal(err)
		}
		wfs[name] = wf
	}
	for _, v := range fixtures.Variants {
		t.Run(v, func(t *testing.T) {
			objs := load(t, v)
			index := map[string]client.Object{}
			for _, o := range objs {
				index[kindName(o)] = o
			}

			for _, o := range objs {
				if pf, ok := o.(*v1alpha1.PromotionFlow); ok { // a definition, like a Workflow
					if err := workflow.ValidateFlow(pf); err != nil {
						t.Errorf("PromotionFlow/%s: %v", pf.Name, err)
					}
					continue
				}
				if len(links(o)) == 0 {
					t.Errorf("%s has no link to a tool", kindName(o))
				}
			}

			var runs []*v1alpha1.Run
			var appRuns []*v1alpha1.AppRun
			for _, o := range objs {
				switch x := o.(type) {
				case *v1alpha1.Run:
					runs = append(runs, x)
				case *v1alpha1.AppRun:
					appRuns = append(appRuns, x)
				}
			}
			if len(runs) != 1 {
				t.Fatalf("want 1 Run, got %d", len(runs))
			}
			run := runs[0]
			wf := wfs[run.Spec.Workflow]
			if wf == nil {
				t.Fatalf("Run uses unknown workflow %q", run.Spec.Workflow)
			}
			for _, e := range run.Status.Executions {
				if _, ok := wf.Spec.Engines[e.Engine]; !ok {
					t.Errorf("execution %s on engine %q not declared by %s", e.ID, e.Engine, wf.Name)
				}
			}
			for _, o := range objs {
				if g, ok := o.(*v1alpha1.Gate); ok && g.Spec.Promotion == "" { // promotion gates: the flow's engines
					if _, ok := wf.Spec.Engines[g.Spec.Engine]; !ok {
						t.Errorf("Gate/%s on engine %q not declared by %s", g.Name, g.Spec.Engine, wf.Name)
					}
				}
			}

			checkSteps(t, "Run", run.Status.Steps, workflow.StepNames(wf.Spec.RunSteps), index)
			for _, ar := range appRuns {
				checkSteps(t, "AppRun/"+ar.Name, ar.Status.Steps, workflow.StepNames(wf.Spec.AppSteps), index)
				if ar.Status.Policy != nil && ar.Status.Policy.RemediationOwner == "" {
					// policy failure: the app fails closed whatever its steps say
					if ar.Status.State != v1alpha1.Failed {
						t.Errorf("AppRun/%s with invalid policy is %s, want Failed", ar.Name, ar.Status.State)
					}
				} else if want := v1alpha1.Worst(v1alpha1.StepStates(ar.Status.Steps)...); ar.Status.State != want {
					t.Errorf("AppRun/%s is %s, steps roll up to %s", ar.Name, ar.Status.State, want)
				}
				if _, ok := index["Run/"+ar.Spec.Run]; !ok {
					t.Errorf("AppRun/%s points to missing Run %s", ar.Name, ar.Spec.Run)
				}
			}
			if len(appRuns) > 0 {
				var states []v1alpha1.State
				for _, ar := range appRuns {
					states = append(states, ar.Status.State)
				}
				if want := v1alpha1.Worst(states...); run.Status.State != want {
					t.Errorf("Run is %s, AppRuns roll up to %s", run.Status.State, want)
				}
			}
			if run.Status.Ticket != "" {
				if _, ok := index["WorkItem/"+run.Status.Ticket]; !ok {
					t.Errorf("Run ticket %s missing", run.Status.Ticket)
				}
			}
		})
	}
}

func checkSteps(t *testing.T, owner string, steps []v1alpha1.StepStatus, want []string, index map[string]client.Object) {
	t.Helper()
	var got []string
	for _, s := range steps {
		got = append(got, s.Step)
		if s.Ref != "" {
			if _, ok := index[s.Ref]; !ok {
				t.Errorf("%s step %s: ref %s not in variant", owner, s.Step, s.Ref)
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s steps = %v, workflow says %v", owner, got, want)
	}
}

func links(o client.Object) []v1alpha1.Link {
	switch x := o.(type) {
	case *v1alpha1.Run:
		return x.Status.Links
	case *v1alpha1.Advisory:
		return x.Status.Links
	case *v1alpha1.App:
		return x.Status.Links
	case *v1alpha1.AppRun:
		return x.Status.Links
	case *v1alpha1.WorkItem:
		return x.Status.Links
	case *v1alpha1.AgentRun:
		return x.Status.Links
	case *v1alpha1.Change:
		return x.Status.Links
	case *v1alpha1.Check:
		return x.Status.Links
	case *v1alpha1.Gate:
		return x.Status.Links
	case *v1alpha1.Build:
		return x.Status.Links
	case *v1alpha1.Deployment:
		return x.Status.Links
	case *v1alpha1.SBOM:
		return x.Status.Links
	case *v1alpha1.Promotion:
		return x.Status.Links
	case *v1alpha1.Workflow:
		return x.Status.Links
	}
	return nil
}

func TestDecideGate(t *testing.T) {
	f, err := New(fixtures.FS, "waiting-approval")
	if err != nil {
		t.Fatal(err)
	}
	f.now = func() time.Time { return time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	const gate = "lw-demo-help-app-await-gitlab-merge"

	gateNamed := func(name string) *v1alpha1.Gate { return &v1alpha1.Gate{ObjectMeta: metav1.ObjectMeta{Name: name}} }
	if err := f.DecideGate(ctx, gateNamed("nope"), adapter.Decision{Approve: true}); !errors.Is(err, adapter.ErrNotFound) {
		t.Errorf("unknown gate: err = %v", err)
	}
	if err := f.DecideGate(ctx, gateNamed(gate), adapter.Decision{Approve: true, By: "user1"}); err != nil {
		t.Fatal(err)
	}
	if err := f.DecideGate(ctx, gateNamed(gate), adapter.Decision{Approve: true}); !errors.Is(err, adapter.ErrNotWaiting) {
		t.Errorf("second decision: err = %v", err)
	}

	objs, _ := f.Observe(ctx)
	g := find[*v1alpha1.Gate](objs, gate)
	if g.Status.State != v1alpha1.Succeeded || g.Status.DecidedBy != "person" || g.Status.Decider != "user1" {
		t.Errorf("gate status = %+v", g.Status)
	}
	ar := find[*v1alpha1.AppRun](objs, "lw-demo-help-app")
	if ar.Status.State != v1alpha1.Pending {
		t.Errorf("AppRun = %s, want Pending (Merge not started)", ar.Status.State)
	}
	run := find[*v1alpha1.Run](objs, ar.Spec.Run)
	if run.Status.State != v1alpha1.Pending {
		t.Errorf("Run = %s, want Pending", run.Status.State)
	}
}

// TestPromotionVariant: every promotion hop exists in the flow, its gates exist and point back to
// it, and every rollout that came through a promotion names it.
func TestPromotionVariant(t *testing.T) {
	objs := load(t, "promotion")
	index := map[string]client.Object{}
	for _, o := range objs {
		index[kindName(o)] = o
	}
	var pf *v1alpha1.PromotionFlow
	for _, o := range objs {
		if x, ok := o.(*v1alpha1.PromotionFlow); ok {
			pf = x
		}
	}
	if pf == nil {
		t.Fatal("no PromotionFlow")
	}
	hop := map[string]bool{}
	for _, p := range pf.Spec.Promotions {
		hop[p.From+">"+p.To] = true
	}
	n := 0
	for _, o := range objs {
		switch x := o.(type) {
		case *v1alpha1.Promotion:
			n++
			if !hop[x.Spec.From+">"+x.Spec.To] || x.Spec.Flow != pf.Name {
				t.Errorf("Promotion/%s: hop %s→%s not in flow %s", x.Name, x.Spec.From, x.Spec.To, x.Spec.Flow)
			}
			for _, g := range x.Status.Gates {
				gate, ok := index["Gate/"+g].(*v1alpha1.Gate)
				if !ok || gate.Spec.Promotion != x.Name {
					t.Errorf("Promotion/%s: gate %s missing or not pointing back", x.Name, g)
				}
			}
		case *v1alpha1.Deployment:
			for _, h := range x.Status.History {
				if h.Promotion != "" {
					if _, ok := index["Promotion/"+h.Promotion]; !ok {
						t.Errorf("Deployment/%s rollout %s: promotion %s missing", x.Name, h.Revision, h.Promotion)
					}
				}
			}
		}
	}
	if n != 4 {
		t.Errorf("promotions = %d, want 4", n)
	}
}
