package events

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/internal/adapter"
)

// Engine is the adapter of an `events` engine: it has nothing to observe, the tool pushes.
type Engine struct {
	Source string
}

var _ adapter.Source = (*Engine)(nil)

func (e *Engine) Name() string                                     { return "events-" + e.Source }
func (e *Engine) Observe(context.Context) ([]client.Object, error) { return nil, nil }
