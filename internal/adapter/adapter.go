// Package adapter defines how tools feed EagleEye and how actions reach the orchestrator.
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

// Orchestrator sends actions. Only the orchestrator adapter (AO, or the fixture) implements it:
// EagleEye never acts on GitLab, Argo CD or the other tools directly.
type Orchestrator interface {
	DecideGate(ctx context.Context, gate string, d Decision) error
	StartRun(ctx context.Context, advisory v1alpha1.AdvisoryStatus) error
}

var (
	ErrNotFound     = errors.New("not found")
	ErrNotWaiting   = errors.New("gate is not waiting for a person")
	ErrNotSupported = errors.New("not supported by this adapter")
)
