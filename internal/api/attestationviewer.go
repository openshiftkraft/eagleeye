package api

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// attestationViewerRoutes registers a reverse proxy to the per-tenant
// attestation-viewer service and a tenants endpoint for the tenant selector.
//
// Tenant resolution: the user's bearer token is used to list namespaces
// matching attestation-viewer-*. A tenant user sees one; admin sees all.
// The X-Attestation-Tenant header or ?tenant= query param selects which
// tenant to proxy to (required when multiple are visible).
func attestationViewerRoutes(mux *http.ServeMux, readerFor ReaderFor) {
	// GET /api/attestation-viewer/tenants — lists available tenants.
	mux.HandleFunc("GET /api/attestation-viewer/tenants", func(w http.ResponseWriter, r *http.Request) {
		guids, err := attestationTenants(r, readerFor)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"tenants":[`)
		for i, g := range guids {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `"%s"`, g)
		}
		fmt.Fprint(w, "]}")
	})

	// All other /api/attestation-viewer/* — reverse proxy to the tenant.
	mux.HandleFunc("/api/attestation-viewer/", func(w http.ResponseWriter, r *http.Request) {
		guids, err := attestationTenants(r, readerFor)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		if len(guids) == 0 {
			http.Error(w, "no attestation-viewer tenant found", http.StatusNotFound)
			return
		}

		// Pick tenant: header > query param > first available.
		guid := r.Header.Get("X-Attestation-Tenant")
		if guid == "" {
			guid = r.URL.Query().Get("tenant")
		}
		if guid == "" {
			guid = guids[0]
		}

		upstream := fmt.Sprintf("http://attestation-viewer.attestation-viewer-%s.svc:8080", guid)
		rawPath := r.URL.EscapedPath()
		path := strings.TrimPrefix(rawPath, "/api/attestation-viewer")
		if path == "" {
			path = "/"
		}
		target := upstream + "/api" + path
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}

		req, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		req.Header.Set("Accept", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			slog.Warn("attestation-viewer proxy error", "target", target, "err", err)
			http.Error(w, "upstream error: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		for k, vs := range resp.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	})
}

// attestationTenants returns the GUIDs of tenants whose build namespace
// the caller can see (contains EagleEye CRDs). The attestation-viewer
// service lives in a sibling namespace attestation-viewer-{guid}.
func attestationTenants(r *http.Request, readerFor ReaderFor) ([]string, error) {
	reader, err := readerFor(r)
	if err != nil {
		return nil, fmt.Errorf("unauthorized: %w", err)
	}
	nss, err := viewerNamespaces(r.Context(), reader)
	if err != nil {
		return nil, fmt.Errorf("cannot list namespaces: %w", err)
	}
	var guids []string
	for _, ns := range nss {
		if ns == "" {
			// cluster-wide access — list all build-* projects
			return attestationTenantsClusterWide(r, readerFor)
		}
		if rest, ok := strings.CutPrefix(ns, "build-"); ok {
			guids = append(guids, rest)
		}
	}
	return guids, nil
}

// attestationTenantsClusterWide lists all attestation-viewer-* namespaces
// for admin users who have cluster-wide access.
func attestationTenantsClusterWide(r *http.Request, readerFor ReaderFor) ([]string, error) {
	reader, err := readerFor(r)
	if err != nil {
		return nil, err
	}
	projects := &unstructured.UnstructuredList{}
	projects.SetAPIVersion("project.openshift.io/v1")
	projects.SetKind("ProjectList")
	if err := reader.List(r.Context(), projects); err != nil {
		return nil, err
	}
	var guids []string
	for _, p := range projects.Items {
		if rest, ok := strings.CutPrefix(p.GetName(), "build-"); ok {
			guids = append(guids, rest)
		}
	}
	return guids, nil
}
