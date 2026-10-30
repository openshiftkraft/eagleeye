package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/internal/decode"
)

// ReaderFor returns a client acting as the caller of r.
type ReaderFor func(r *http.Request) (client.Reader, error)

var errNoToken = errors.New("no bearer token")

// UserToken reads as the viewer: the console proxy (authorization: UserToken) forwards their token,
// so they see exactly what their RBAC allows.
func UserToken(base *rest.Config) ReaderFor {
	mapper := decode.Mapper()
	return func(r *http.Request) (client.Reader, error) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || tok == "" {
			return nil, errNoToken
		}
		cfg := rest.AnonymousClientConfig(base)
		cfg.BearerToken = tok
		return client.New(cfg, client.Options{Scheme: decode.Scheme, Mapper: mapper})
	}
}

// Fixed reads with one client for every request (local development with a kubeconfig, tests).
func Fixed(c client.Reader) ReaderFor {
	return func(*http.Request) (client.Reader, error) { return c, nil }
}

func Handler(readerFor ReaderFor) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/runs", list(readerFor, ListRuns))
	mux.HandleFunc("GET /api/runs/{namespace}/{name}", one(readerFor, GetRun))
	mux.HandleFunc("GET /api/impact", list(readerFor, ListImpact))
	mux.HandleFunc("GET /api/impact/{namespace}/{name}", one(readerFor, GetImpact))
	mux.HandleFunc("GET /api/apps", list(readerFor, ListApps))
	mux.HandleFunc("GET /api/apps/{namespace}/{name}", one(readerFor, GetApp))
	mux.HandleFunc("GET /api/tickets", list(readerFor, ListTickets))
	mux.HandleFunc("GET /api/chains", list(readerFor, ListChains))
	mux.HandleFunc("GET /api/chains/{namespace}/{name}", one(readerFor, GetChain))
	mux.HandleFunc("GET /api/releases", list(readerFor, ListReleases))
	mux.HandleFunc("GET /api/releases/{namespace}/{name}", one(readerFor, GetRelease))
	mux.HandleFunc("GET /api/agents", list(readerFor, ListAgents))
	mux.HandleFunc("GET /api/agents/{namespace}/{name}", one(readerFor, GetAgent))
	mux.HandleFunc("GET /api/sboms/{namespace}/{name}", one(readerFor, GetSBOM))
	return mux
}

func list[T any](readerFor ReaderFor, f func(context.Context, client.Reader) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := f(r.Context(), c)
		reply(w, v, err)
	}
}

func one[T any](readerFor ReaderFor, f func(context.Context, client.Reader, string, string) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := f(r.Context(), c, r.PathValue("namespace"), r.PathValue("name"))
		reply(w, v, err)
	}
}

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("encode", "err", err)
	}
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, errNoToken), apierrors.IsUnauthorized(err):
		code = http.StatusUnauthorized
	case apierrors.IsForbidden(err):
		code = http.StatusForbidden
	case apierrors.IsNotFound(err):
		code = http.StatusNotFound
	}
	if code == http.StatusInternalServerError {
		slog.Error("request", "err", err)
	}
	http.Error(w, err.Error(), code)
}
