package engine

import (
	"context"
	"fmt"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
)

// Router sends each action to the engine that owns it: a gate's decision to the gate's engine,
// "start run" to the workflow's conductor. Nothing else starts work.
type Router struct {
	wf      *v1alpha1.Workflow
	engines map[string]adapter.Engine
}

// NewRouter needs an adapter for every engine the workflow declares.
func NewRouter(wf *v1alpha1.Workflow, engines map[string]adapter.Engine) (*Router, error) {
	for name := range wf.Spec.Engines {
		if engines[name] == nil {
			return nil, fmt.Errorf("workflow %s: no adapter for engine %q", wf.Name, name)
		}
	}
	return &Router{wf: wf, engines: engines}, nil
}

func (r *Router) DecideGate(ctx context.Context, gate *v1alpha1.Gate, d adapter.Decision) error {
	e := r.engines[gate.Spec.Engine]
	if e == nil {
		return fmt.Errorf("gate %s: engine %q: %w", gate.Name, gate.Spec.Engine, adapter.ErrNotFound)
	}
	return e.DecideGate(ctx, gate, d)
}

// StartRun starts the conductor's start flow.
func (r *Router) StartRun(ctx context.Context, params map[string]string) (v1alpha1.Execution, error) {
	b, ok := r.wf.Spec.Flows["start"]
	if !ok {
		b = v1alpha1.Binding{Engine: r.wf.Spec.Conductor}
	}
	if b.Engine != r.wf.Spec.Conductor {
		return v1alpha1.Execution{}, fmt.Errorf("start flow runs on %q, not on the conductor %q", b.Engine, r.wf.Spec.Conductor)
	}
	return r.engines[b.Engine].Start(ctx, b, params)
}
