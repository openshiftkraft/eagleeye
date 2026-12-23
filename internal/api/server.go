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

// UserTokenWriter writes as the viewer: onboarding an app needs their own right to create Apps.
func UserTokenWriter(base *rest.Config) WriterFor {
	mapper := decode.Mapper()
	return func(r *http.Request) (client.Client, error) {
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

func Handler(readerFor ReaderFor) http.Handler { return HandlerWith(readerFor, &Onboarding{}) }

// HandlerWith serves the read API and onboarding (writes enabled when o has a writer and GitLab).
func HandlerWith(readerFor ReaderFor, o *Onboarding) http.Handler {
	mux := http.NewServeMux()
	o.routes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/runs", list(readerFor, ListRuns))
	mux.HandleFunc("GET /api/runs/{namespace}/{name}", one(readerFor, GetRun))
	mux.HandleFunc("GET /api/impact", list(readerFor, ListImpact))
	mux.HandleFunc("GET /api/impact/{namespace}/{name}", one(readerFor, GetImpact))
	mux.HandleFunc("GET /api/apps", list(readerFor, ListApps))
	mux.HandleFunc("GET /api/apps/{namespace}/{name}", one(readerFor, GetApp))
	mux.HandleFunc("GET /api/tickets", list(readerFor, ListTickets))
	dashboardRoutes(mux, readerFor, o.WriterFor)
	toolRoutes(mux, readerFor, &ToolLinks{Own: o.Own, Namespace: o.PlatformNamespace})
	flowRoutes(mux, readerFor)
	documentRoutes(mux, readerFor)
	liveRoutes(mux, readerFor, o.ConfigFor)
	sandboxRoutes(mux, readerFor, o.WriterFor, o.Sandboxes)
	attestationViewerRoutes(mux, readerFor, &AttestationViewers{Own: o.Own, Namespace: o.PlatformNamespace})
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
	case apierrors.IsConflict(err):
		code = http.StatusConflict
	case apierrors.IsBadRequest(err):
		code = http.StatusBadRequest
	}
	if code == http.StatusInternalServerError {
		slog.Error("request", "err", err)
	}
	http.Error(w, err.Error(), code)
}
