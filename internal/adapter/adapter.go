// Package adapter defines how tools feed EagleEye.
package adapter

import (
	"context"
	"errors"

	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Source reads one tool and returns the EagleEye objects it knows, with only the fields it owns
// filled. The operator applies them with server-side apply under Name() as field manager, so
// several sources can fill the same object (AO and OpenCode both write an AppRun).
type Source interface {
	Name() string
	Observe(ctx context.Context) ([]client.Object, error)
}

var ErrNotFound = errors.New("not found")
