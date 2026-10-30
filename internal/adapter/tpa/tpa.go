// Package tpa reads Trusted Profile Analyzer (RHTPA 3 / Trustify, API v3): the SBOMs labelled for
// each app become SBOM objects (packages, image digest), the source of impact and the SBOM views.
package tpa

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

type Adapter struct {
	Engine  string
	BaseURL string // https://server-<ns>.<apps domain>
	// IssuerURL is the OIDC issuer (Keycloak realm); ClientID/Secret a client with read:document.
	IssuerURL    string
	ClientID     string
	ClientSecret string
	HTTP         *http.Client
	Resolve      func(context.Context) (*correlate.Resolver, error)
}

var _ adapter.Engine = (*Adapter)(nil)

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

func (a *Adapter) client() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return http.DefaultClient
}

func (a *Adapter) token(ctx context.Context) (string, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {a.ClientID}, "client_secret": {a.ClientSecret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.IssuerURL, "/")+"/protocol/openid-connect/token",
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := a.do(req, &out); err != nil {
		return "", fmt.Errorf("tpa token: %w", err)
	}
	return out.AccessToken, nil
}

func (a *Adapter) do(req *http.Request, out any) error {
	res, err := a.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s %s", req.Method, req.URL.Path, res.Status, strings.TrimSpace(string(b)))
	}
	return json.Unmarshal(b, out)
}

func (a *Adapter) get(ctx context.Context, tok, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.BaseURL, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	return a.do(req, out)
}

type sbom struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Labels   map[string]string `json:"labels"`
	Ingested *time.Time        `json:"ingested"`
}

type pkg struct {
	Purl []struct {
		Purl string `json:"purl"`
	} `json:"purl"`
}

// Observe reads, for each app whose workflow declares this engine, the SBOMs labelled
// <label>=<app> (config "label", default "app").
func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	res, err := a.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	var tok string
	var out []client.Object
	for _, app := range res.Apps() {
		if app.Workflow == nil {
			continue
		}
		spec, ok := app.Workflow.Spec.Engines[a.Engine]
		if !ok || spec.Type != "tpa" {
			continue
		}
		if tok == "" {
			if tok, err = a.token(ctx); err != nil {
				return nil, err
			}
		}
		key := spec.Config["label"]
		if key == "" {
			key = "app"
		}
		var list struct {
			Items []sbom `json:"items"`
		}
		q := url.Values{"q": {fmt.Sprintf("label:%s=%s", key, app.Name)}, "limit": {"50"}}
		if err := a.get(ctx, tok, "/api/v3/sbom?"+q.Encode(), &list); err != nil {
			return nil, err
		}
		for _, s := range list.Items {
			var pkgs struct {
				Items []pkg `json:"items"`
				Total int32 `json:"total"`
			}
			if err := a.get(ctx, tok, "/api/v3/sbom/"+url.PathEscape(s.ID)+"/packages?limit=2000", &pkgs); err != nil {
				return nil, err
			}
			out = append(out, a.object(app, s, pkgs.Items, pkgs.Total))
		}
	}
	return out, nil
}

func (a *Adapter) object(app correlate.AppRef, s sbom, pkgs []pkg, total int32) *v1alpha1.SBOM {
	subject := s.Labels["digest"]
	name := app.Name + "-" + kube.Short(strings.TrimPrefix(s.ID, "urn:uuid:"))
	if subject != "" {
		name = app.Name + "-" + strings.TrimPrefix(subject, "sha256:")[:min(12, len(strings.TrimPrefix(subject, "sha256:")))]
	} else {
		subject = s.ID
	}
	o := &v1alpha1.SBOM{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "SBOM"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: app.Namespace, Labels: map[string]string{v1alpha1.LabelApp: app.Name}},
		Spec:       v1alpha1.SBOMSpec{Subject: subject, App: app.Name}}
	o.Status.State, o.Status.Origin, o.Status.Format = v1alpha1.Succeeded, "tpa", s.Labels["type"]
	for k, v := range s.Labels {
		o.Status.Labels = append(o.Status.Labels, k+"="+v)
	}
	for _, p := range pkgs {
		if len(p.Purl) > 0 {
			purl, _, _ := strings.Cut(p.Purl[0].Purl, "?")
			o.Status.Packages = append(o.Status.Packages, purl)
		}
	}
	o.Status.Total = total
	if o.Status.Total == 0 {
		o.Status.Total = int32(len(o.Status.Packages))
	}
	if s.Ingested != nil {
		at := metav1.NewTime(*s.Ingested)
		o.Status.StartedAt, o.Status.FinishedAt = &at, &at
	}
	o.Status.Links = []v1alpha1.Link{{Kind: "sbom", URL: strings.TrimRight(a.BaseURL, "/") + "/sboms/" + url.PathEscape(s.ID), Label: "TPA"}}
	o.Status.Identifiers = map[string]string{"tpaId": s.ID, "revision": s.Labels["revision"]}
	return o
}

func (a *Adapter) DecideGate(_ context.Context, g *v1alpha1.Gate, _ adapter.Decision) error {
	return fmt.Errorf("gate %s: TPA holds no gates: %w", g.Name, adapter.ErrNotSupported)
}

func (a *Adapter) Start(context.Context, v1alpha1.Binding, map[string]string) (v1alpha1.Execution, error) {
	return v1alpha1.Execution{}, fmt.Errorf("tpa %s: start: %w", a.Engine, adapter.ErrNotSupported)
}
