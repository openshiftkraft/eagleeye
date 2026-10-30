package events

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
)

// Engine is the adapter of an `events` engine: it has nothing to observe (the tool pushes), cannot
// start anything, and decides a gate by posting to the decideUrl the tool sent with gate.waiting.
type Engine struct {
	Source string
	HTTP   *http.Client
}

var _ adapter.Engine = (*Engine)(nil)

func (e *Engine) Name() string                                     { return "events-" + e.Source }
func (e *Engine) Observe(context.Context) ([]client.Object, error) { return nil, nil }

func (e *Engine) Start(context.Context, v1alpha1.Binding, map[string]string) (v1alpha1.Execution, error) {
	return v1alpha1.Execution{}, fmt.Errorf("events engine %s: start: %w", e.Source, adapter.ErrNotSupported)
}

// Decision is what EagleEye posts to a gate's decideUrl.
type Decision struct {
	Gate     string `json:"gate"`
	Decision string `json:"decision"` // approve or reject
	By       string `json:"by,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

func (e *Engine) DecideGate(ctx context.Context, g *v1alpha1.Gate, d adapter.Decision) error {
	if g.Status.State != v1alpha1.Waiting {
		return fmt.Errorf("gate %s is %s: %w", g.Name, g.Status.State, adapter.ErrNotWaiting)
	}
	u := g.Status.Identifiers["decideUrl"]
	if u == "" {
		return fmt.Errorf("gate %s: the tool sent no decideUrl: %w", g.Name, adapter.ErrNotSupported)
	}
	body := Decision{Gate: g.Name, Decision: "reject", By: d.By, Notes: d.Notes}
	if d.Approve {
		body.Decision = "approve"
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c := e.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("gate %s: %s answered %s", g.Name, u, res.Status)
	}
	return nil
}
