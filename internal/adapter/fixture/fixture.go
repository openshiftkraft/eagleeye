// Package fixture is the adapter that serves one stub variant from fixtures/ and plays the
// orchestrator for it, so the UI can be built before any live system is connected.
package fixture

import (
	"context"
	"fmt"
	"io/fs"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/decode"
)

type Fixture struct {
	variant string
	now     func() time.Time

	mu   sync.Mutex
	objs []client.Object
}

var (
	_ adapter.Source = (*Fixture)(nil)
	_ adapter.Engine = (*Fixture)(nil)
)

// New loads <variant>.yaml from fsys.
func New(fsys fs.FS, variant string) (*Fixture, error) {
	data, err := fs.ReadFile(fsys, variant+".yaml")
	if err != nil {
		return nil, err
	}
	objs, err := decode.Objects(data)
	if err != nil {
		return nil, fmt.Errorf("fixture %s: %w", variant, err)
	}
	return &Fixture{variant: variant, now: time.Now, objs: objs}, nil
}

func (f *Fixture) Name() string { return "fixture" }

func (f *Fixture) Observe(context.Context) ([]client.Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]client.Object, len(f.objs))
	for i, o := range f.objs {
		out[i] = o.DeepCopyObject().(client.Object)
	}
	return out, nil
}

// DecideGate records a person's decision on a Waiting gate and rolls it up to its AppRun and Run.
// The fixture plays every engine, so it decides gates whatever engine holds them.
func (f *Fixture) DecideGate(_ context.Context, g *v1alpha1.Gate, d adapter.Decision) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := g.Name
	gate := find[*v1alpha1.Gate](f.objs, name)
	if gate == nil {
		return fmt.Errorf("gate %s: %w", name, adapter.ErrNotFound)
	}
	if gate.Status.State != v1alpha1.Waiting {
		return fmt.Errorf("gate %s is %s: %w", name, gate.Status.State, adapter.ErrNotWaiting)
	}
	state := v1alpha1.Failed
	if d.Approve {
		state = v1alpha1.Succeeded
	}
	now := metav1.NewTime(f.now().UTC().Truncate(time.Second))
	gate.Status.State = state
	gate.Status.DecidedBy = "person"
	gate.Status.Decider = d.By
	gate.Status.Notes = d.Notes
	gate.Status.FinishedAt = &now

	ref := "Gate/" + name
	for _, o := range f.objs {
		ar, ok := o.(*v1alpha1.AppRun)
		if !ok {
			continue
		}
		for i := range ar.Status.Steps {
			if ar.Status.Steps[i].Ref == ref {
				ar.Status.Steps[i].State = state
				ar.Status.State = v1alpha1.Worst(v1alpha1.StepStates(ar.Status.Steps)...)
				f.rollupRun(ar.Spec.Run)
			}
		}
	}
	return nil
}

func (f *Fixture) Start(context.Context, v1alpha1.Binding, map[string]string) (v1alpha1.Execution, error) {
	return v1alpha1.Execution{}, fmt.Errorf("fixture %s: start: %w", f.variant, adapter.ErrNotSupported)
}

func (f *Fixture) rollupRun(name string) {
	run := find[*v1alpha1.Run](f.objs, name)
	if run == nil {
		return
	}
	var states []v1alpha1.State
	for _, o := range f.objs {
		if ar, ok := o.(*v1alpha1.AppRun); ok && ar.Spec.Run == name {
			states = append(states, ar.Status.State)
		}
	}
	run.Status.State = v1alpha1.Worst(states...)
}

func find[T client.Object](objs []client.Object, name string) T {
	var zero T
	for _, o := range objs {
		if t, ok := o.(T); ok && o.GetName() == name {
			return t
		}
	}
	return zero
}
