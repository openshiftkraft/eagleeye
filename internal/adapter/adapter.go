// Package adapter defines how tools feed EagleEye and how actions reach the engine that owns them.
package adapter

import (
	"context"
	"errors"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Source reads one tool and returns the EagleEye objects it knows, with only the fields it owns
// filled. The operator applies them with server-side apply under Name() as field manager, so
// several sources can fill the same object (AO and OpenCode both write an AppRun).
type Source interface {
	Name() string
	Observe(ctx context.Context) ([]client.Object, error)
}

// Decision is a person's answer to a Waiting gate.
type Decision struct {
	Approve bool
	By      string
	Notes   string
}

// Engine is a workflow engine (AO, Tekton, GitLab CI, Argo CD...): EagleEye observes it and
// forwards to it the actions on what it owns. It never asks an engine to start a step on its own
// initiative: Start is only called for "start run", on the flow's conductor.
type Engine interface {
	Source
	// DecideGate records a person's decision on a gate this engine holds.
	DecideGate(ctx context.Context, gate *v1alpha1.Gate, d Decision) error
	// Start starts the flow b points to, with params (correlation keys among them).
	Start(ctx context.Context, b v1alpha1.Binding, params map[string]string) (v1alpha1.Execution, error)
}

var (
	ErrNotFound     = errors.New("not found")
	ErrNotWaiting   = errors.New("gate is not waiting for a person")
	ErrNotSupported = errors.New("not supported by this adapter")
)
