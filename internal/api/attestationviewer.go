package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// AttestationViewer is a tenant's attestation viewer: its images in the tenant's OCI registry, their
// referrers (Tekton Chains' provenance, signatures, dependency signature reports) and their
// verification with cosign. Read from a tool Secret eagleeye-engine-<name> of type
// attestation-viewer in the platform namespace (ConfigMap eagleeye-tenants makes one per tenant
// whose lab deployed a viewer): a tenant without one has no attestation pages.
type AttestationViewer struct {
	// Namespace is the tenant's EagleEye namespace: who can read it can use its viewer.
	Namespace string
	// URL is the viewer's own address (its API under /api), called by EagleEye only.
	URL *url.URL
	// RepositoryPrefix is what the viewer's image list puts before a repository and its other calls
	// do not take (the registry's repository, "oci/" on the lab's Nexus).
	RepositoryPrefix string
}

// AttestationViewers reads the viewers from the platform's Secrets, cached for a minute.
type AttestationViewers struct {
	Own       client.Reader
	Namespace string
	// Client calls the viewers; nil: http.DefaultClient.
	Client *http.Client
	mu     sync.Mutex
	at     time.Time
	v      map[string]AttestationViewer
}

const attestationViewerType = "attestation-viewer"

// Get returns the viewers by tenant namespace.
func (a *AttestationViewers) Get(ctx context.Context) map[string]AttestationViewer {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Own == nil || time.Since(a.at) < time.Minute {
		return a.v
	}
	a.at = time.Now()
	var secs corev1.SecretList
	if err := a.Own.List(ctx, &secs, client.InNamespace(a.Namespace)); err != nil {
		slog.Warn("attestation viewers: tool secrets", "err", err)
		return a.v
	}
	v := map[string]AttestationViewer{}
	for _, s := range secs.Items {
		if !strings.HasPrefix(s.Name, "eagleeye-engine-") || string(s.Data["type"]) != attestationViewerType {
			continue
		}
		ns := string(s.Data["namespace"])
		u, err := url.Parse(string(s.Data["url"]))
		if ns == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			slog.Warn("attestation viewers: want a namespace and an http(s) url", "secret", s.Name)
			continue
		}
		v[ns] = AttestationViewer{Namespace: ns, URL: u, RepositoryPrefix: string(s.Data["repositoryPrefix"])}
	}
	a.v = v
	return v
}

// What a call may carry: the viewer is never reached with a path or a host the caller wrote.
var (
	// a repository path (OCI distribution spec): lowercase components, no "..", no host
	ociRepository = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
	sha256Hex     = regexp.MustCompile(`^[a-f0-9]{64}$`)
	// a predicate type (slsaprovenance, https://.../dependency-signatures/v1)
	predicateType = regexp.MustCompile(`^[A-Za-z0-9:/._-]{1,200}$`)
	// a CycloneDX serial number (urn:uuid:...)
	urnUUID = regexp.MustCompile(`^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func attestationViewerRoutes(mux *http.ServeMux, readerFor ReaderFor, av *AttestationViewers) {
	// the tenant namespaces whose viewer the caller can use (none: no attestation pages)
	mux.HandleFunc("GET /api/attestation-viewer/tenants", func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		out := []string{}
		for ns := range av.Get(r.Context()) {
			if canReadTenant(r.Context(), c, ns) == nil {
				out = append(out, ns)
			}
		}
		slices.Sort(out)
		reply(w, map[string][]string{"tenants": out}, nil)
	})
	av.route(mux, readerFor, "GET /api/attestation-viewer/images", false, func(url.Values, AttestationViewer) ([]string, url.Values, error) {
		return []string{"images"}, nil, nil
	})
	av.route(mux, readerFor, "GET /api/attestation-viewer/config", false, func(url.Values, AttestationViewer) ([]string, url.Values, error) {
		return []string{"config"}, nil, nil
	})
	av.route(mux, readerFor, "GET /api/attestation-viewer/referrers", false, func(q url.Values, v AttestationViewer) ([]string, url.Values, error) {
		repo, digest, err := imageOf(q, v)
		return []string{"referrers", repo, digest}, nil, err
	})
	av.route(mux, readerFor, "GET /api/attestation-viewer/payload", false, func(q url.Values, v AttestationViewer) ([]string, url.Values, error) {
		repo, digest, err := imageOf(q, v)
		if err != nil {
			return nil, nil, err
		}
		ref, err := bareDigest(q.Get("referrer"))
		return []string{"referrers", repo, digest, "payload", ref}, nil, err
	})
	av.route(mux, readerFor, "GET /api/attestation-viewer/attestations", false, func(q url.Values, v AttestationViewer) ([]string, url.Values, error) {
		repo, digest, err := imageOf(q, v)
		return []string{"attestations", repo, digest}, nil, err
	})
	// cosign verify-attestation on the viewer (it reads only; POST as the viewer has it)
	av.route(mux, readerFor, "POST /api/attestation-viewer/verify", true, func(q url.Values, v AttestationViewer) ([]string, url.Values, error) {
		repo, digest, err := imageOf(q, v)
		if err != nil {
			return nil, nil, err
		}
		t := q.Get("type")
		if !predicateType.MatchString(t) {
			return nil, nil, fmt.Errorf("type: want a predicate type")
		}
		return []string{"verify", repo, digest}, url.Values{"type": {t}}, nil
	})
	// cosign verify (image signature, not attestation) on the viewer
	av.route(mux, readerFor, "POST /api/attestation-viewer/verify-signature", true, func(q url.Values, v AttestationViewer) ([]string, url.Values, error) {
		repo, digest, err := imageOf(q, v)
		if err != nil {
			return nil, nil, err
		}
		return []string{"verify-signature", repo, digest}, nil, nil
	})
	// TPA deep link resolution (the viewer has the Keycloak credentials)
	av.route(mux, readerFor, "GET /api/attestation-viewer/tpa-link", false, func(q url.Values, _ AttestationViewer) ([]string, url.Values, error) {
		sn := q.Get("serialNumber")
		if !urnUUID.MatchString(sn) {
			return nil, nil, fmt.Errorf("serialNumber: want urn:uuid:...")
		}
		return []string{"tpa-link"}, url.Values{"serialNumber": {sn}}, nil
	})
}

// route serves one call: the tenant (?namespace=) must have a viewer and the caller must be able to
// read its namespace; call gives the viewer's path (under /api) and query. Only the answer's status,
// content type and body come back. slow: the call runs cosign.
func (a *AttestationViewers) route(mux *http.ServeMux, readerFor ReaderFor, pattern string, slow bool,
	call func(url.Values, AttestationViewer) ([]string, url.Values, error)) {
	method, _, _ := strings.Cut(pattern, " ")
	timeout := 30 * time.Second
	if slow {
		timeout = 2 * time.Minute
	}
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		q := r.URL.Query()
		ns := q.Get("namespace")
		v, ok := a.Get(r.Context())[ns]
		if !ok {
			http.Error(w, "no attestation viewer for this namespace", http.StatusNotFound)
			return
		}
		if err := canReadTenant(r.Context(), c, ns); err != nil {
			fail(w, err)
			return
		}
		segs, query, err := call(q, v)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		target := v.URL.JoinPath(append([]string{"api"}, segs...)...)
		target.RawQuery = query.Encode()
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, method, target.String(), nil)
		if err != nil {
			fail(w, err)
			return
		}
		req.Header.Set("Accept", "application/json")
		hc := a.Client
		if hc == nil {
			hc = http.DefaultClient
		}
		resp, err := hc.Do(req)
		if err != nil {
			slog.Warn("attestation viewer", "namespace", ns, "path", target.Path, "err", err)
			http.Error(w, "the attestation viewer does not answer", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(resp.StatusCode)
		if _, err := io.Copy(w, io.LimitReader(resp.Body, 32<<20)); err != nil {
			slog.Warn("attestation viewer: answer", "namespace", ns, "err", err)
		}
	})
}

// canReadTenant is nil when the caller can read the tenant's EagleEye runs (tenancy: the caller's
// own RBAC, as every view).
func canReadTenant(ctx context.Context, c client.Reader, ns string) error {
	return c.List(ctx, &v1alpha1.RunList{}, client.InNamespace(ns), client.Limit(1))
}

// imageOf reads ?repository= (as the viewer's image list or the image's reference has it) and
// ?digest=.
func imageOf(q url.Values, v AttestationViewer) (string, string, error) {
	repo := strings.TrimPrefix(q.Get("repository"), v.RepositoryPrefix)
	if !ociRepository.MatchString(repo) {
		return "", "", fmt.Errorf("repository: want a repository path")
	}
	d, err := bareDigest(q.Get("digest"))
	return repo, d, err
}

// bareDigest is a sha256 digest's hex, as the viewer takes it.
func bareDigest(s string) (string, error) {
	h := strings.TrimPrefix(s, "sha256:")
	if !sha256Hex.MatchString(h) {
		return "", fmt.Errorf("digest: want sha256:<hex>")
	}
	return h, nil
}
