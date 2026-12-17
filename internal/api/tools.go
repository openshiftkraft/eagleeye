package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Tools are the links the views build from the cluster-wide tool Secrets (eagleeye-engine-<name>
// in the platform namespace, read as EagleEye): only their public URLs, never a credential.
type Tools struct {
	// RekorSearch is the transparency log's search page (type rekor, key url): an image's
	// signature and attestation are found there by its digest.
	RekorSearch string `json:"rekorSearch,omitempty"`
}

// ToolLinks reads Tools from the platform's Secrets, cached for a minute.
type ToolLinks struct {
	Own       client.Reader
	Namespace string
	mu        sync.Mutex
	at        time.Time
	v         Tools
}

func (t *ToolLinks) Get(ctx context.Context) Tools {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Own == nil || time.Since(t.at) < time.Minute {
		return t.v
	}
	t.at = time.Now()
	var secs corev1.SecretList
	if err := t.Own.List(ctx, &secs, client.InNamespace(t.Namespace)); err != nil {
		slog.Warn("tool links: tool secrets", "err", err)
		return t.v
	}
	v := Tools{}
	for _, s := range secs.Items {
		if !strings.HasPrefix(s.Name, "eagleeye-engine-") {
			continue
		}
		if string(s.Data["type"]) == "rekor" {
			v.RekorSearch = strings.TrimSuffix(string(s.Data["url"]), "/")
		}
	}
	t.v = v
	return v
}

func toolRoutes(mux *http.ServeMux, readerFor ReaderFor, t *ToolLinks) {
	mux.HandleFunc("GET /api/tools", func(w http.ResponseWriter, r *http.Request) {
		if _, err := readerFor(r); err != nil {
			fail(w, err)
			return
		}
		reply(w, t.Get(r.Context()), nil)
	})
}
