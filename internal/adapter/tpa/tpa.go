// Package tpa reads Trusted Profile Analyzer (RHTPA 3 / Trustify, API v3): the SBOMs labelled for
// each app become SBOM objects (packages, image digest), the source of impact and the SBOM views.
package tpa

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
	"github.com/openshiftkraft/eagleeye/internal/events"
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
	// AllApps reads SBOMs for every app (an engine configured cluster-wide), labelled Label=<app>
	// (default "app"); otherwise only for apps whose workflow declares the engine.
	AllApps bool
	Label   string
	// Match "name": an app's SBOMs are those named after it (newest first), not labelled.
	Match string
	// Namespace limits the engine to the apps of one namespace (a tenant's TPA).
	Namespace string
	// Advisories: write the advisories TPA finds affecting each app's newest SBOM, from MinSeverity
	// (critical, high, medium, low; default all) up.
	Advisories  bool
	MinSeverity string
	// Keep, when set, lists the CVE (or advisory) ids written; one advisory per CVE. They are written
	// whether or not they still affect an app (a patched app is when they matter most).
	Keep []string
	// ConsoleURL is TPA's UI (links to an advisory open there).
	ConsoleURL string
}

// osvCache keeps advisories' OSV records by uuid and modification time.
var osvCache sync.Map

// An SBOM never changes once uploaded: its packages are read once (pkgCache, by SBOM id). One TPA
// fails on is skipped, and retried after retryAfter (failed: SBOM id -> time of the failure), so a
// slow SBOM neither hides the others nor gets TPA asked again every cycle.
//
// A new SBOM is read settleFor after TPA ingested it: until PostgreSQL has analysed the rows the
// ingestion added, it plans the packages query on stale statistics and the query can run for many
// minutes (a plan is kept once the query started), so TPA is asked once its database caught up.
var (
	pkgCache   sync.Map
	failed     sync.Map
	retryAfter = time.Minute
	settleFor  = 2 * time.Minute
)

type pkgList struct {
	Items []pkg `json:"items"`
	Total int32 `json:"total"`
}

var _ adapter.Source = (*Adapter)(nil)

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
	seen := map[string]bool{}
	for _, app := range res.Apps() {
		if a.Namespace != "" && app.Namespace != a.Namespace {
			continue
		}
		key := a.Label
		if !a.AllApps {
			if app.Workflow == nil {
				continue
			}
			spec, ok := app.Workflow.Spec.Engines[a.Engine]
			if !ok || spec.Type != "tpa" {
				continue
			}
			key = spec.Config["label"]
		}
		if tok == "" {
			if tok, err = a.token(ctx); err != nil {
				return nil, err
			}
		}
		if key == "" {
			key = "app"
		}
		var list struct {
			Items []sbom `json:"items"`
		}
		q := url.Values{"q": {fmt.Sprintf("label:%s=%s", key, app.Name)}, "limit": {"50"}}
		if a.Match == "name" {
			q = url.Values{"q": {"name=" + app.Name}, "sort": {"ingested:desc"}, "limit": {"5"}}
		}
		if err := a.get(ctx, tok, "/api/v3/sbom?"+q.Encode(), &list); err != nil {
			return nil, err
		}
		var read []sbom
		for _, s := range list.Items {
			if s.Ingested != nil && time.Since(*s.Ingested) < settleFor {
				slog.Debug("tpa sbom not read yet", "engine", a.Engine, "app", app.Name, "sbom", s.ID,
					"ingested", time.Since(*s.Ingested).Round(time.Second))
				continue
			}
			pkgs, err := a.packages(ctx, tok, s.ID)
			if err != nil {
				slog.Warn("tpa sbom skipped", "engine", a.Engine, "app", app.Name, "sbom", s.ID, "err", err)
				continue
			}
			read = append(read, s)
			out = append(out, a.object(app, s, pkgs.Items, pkgs.Total))
		}
		if a.Advisories && len(read) > 0 {
			advs, err := a.advisories(ctx, tok, app.Namespace, newest(read), seen)
			if err != nil {
				slog.Warn("tpa advisories skipped", "engine", a.Engine, "app", app.Name, "err", err)
			}
			out = append(out, advs...)
		}
	}
	if a.Advisories && a.Namespace != "" && len(a.Keep) > 0 {
		if tok == "" {
			if tok, err = a.token(ctx); err != nil {
				return nil, err
			}
		}
		for _, id := range a.Keep {
			if seen[a.Namespace+"/cve/"+strings.ToLower(id)] || !strings.HasPrefix(strings.ToUpper(id), "CVE-") {
				continue
			}
			if x := a.byCVE(ctx, tok, a.Namespace, id); x != nil {
				seen[a.Namespace+"/cve/"+strings.ToLower(id)] = true
				out = append(out, x)
			}
		}
	}
	return out, nil
}

// packages are an SBOM's packages, read once; an SBOM that failed is not asked again before retryAfter.
func (a *Adapter) packages(ctx context.Context, tok, id string) (pkgList, error) {
	if p, ok := pkgCache.Load(id); ok {
		return p.(pkgList), nil
	}
	if at, ok := failed.Load(id); ok && time.Since(at.(time.Time)) < retryAfter {
		return pkgList{}, fmt.Errorf("failed %s ago, retried after %s", time.Since(at.(time.Time)).Round(time.Second), retryAfter)
	}
	var p pkgList
	if err := a.get(ctx, tok, "/api/v3/sbom/"+url.PathEscape(id)+"/packages?limit=1000", &p); err != nil {
		failed.Store(id, time.Now())
		return pkgList{}, err
	}
	failed.Delete(id)
	pkgCache.Store(id, p)
	return p, nil
}

// byCVE is the advisory TPA has for a CVE (its OSV record: GHSA, Lightwell...), affecting an app
// or not.
func (a *Adapter) byCVE(ctx context.Context, tok, ns, cve string) client.Object {
	var v struct {
		Advisories []struct {
			UUID       string `json:"uuid"`
			Identifier string `json:"identifier"`
			Modified   string `json:"modified"`
		} `json:"advisories"`
	}
	if err := a.get(ctx, tok, "/api/v3/vulnerability/"+url.PathEscape(cve), &v); err != nil {
		return nil
	}
	for _, adv := range v.Advisories {
		var o events.OSV
		if c, ok := osvCache.Load(adv.UUID + adv.Modified); ok {
			o = c.(events.OSV)
		} else if err := a.get(ctx, tok, "/api/v3/advisory/"+url.PathEscape(adv.UUID)+"/download", &o); err != nil {
			continue // not an OSV record (the CVE record itself)
		} else {
			osvCache.Store(adv.UUID+adv.Modified, o)
		}
		x, err := events.Advisory(ns, o)
		if err != nil {
			continue
		}
		x.Status.Links = append([]v1alpha1.Link{a.advisoryLink(adv.UUID)}, x.Status.Links...)
		return x
	}
	return nil
}

// advisoryLink opens the advisory in TPA's UI.
func (a *Adapter) advisoryLink(uuid string) v1alpha1.Link {
	ui := strings.TrimRight(a.ConsoleURL, "/")
	if ui == "" {
		ui = strings.Replace(strings.TrimRight(a.BaseURL, "/"), "://server-", "://", 1)
	}
	return v1alpha1.Link{Kind: "advisory", URL: ui + "/advisories/" + url.PathEscape(uuid), Label: "TPA"}
}

func newest(list []sbom) sbom {
	n := list[0]
	for _, s := range list[1:] {
		if s.Ingested != nil && (n.Ingested == nil || s.Ingested.After(*n.Ingested)) {
			n = s
		}
	}
	return n
}

var severityRank = map[string]int{"low": 1, "moderate": 2, "medium": 2, "high": 3, "important": 3, "critical": 4}

// advisories are those TPA says affect the SBOM, as Advisory objects (the OSV record, with the
// package TPA matched).
func (a *Adapter) advisories(ctx context.Context, tok, ns string, s sbom, seen map[string]bool) ([]client.Object, error) {
	var list []struct {
		UUID       string `json:"uuid"`
		Identifier string `json:"identifier"`
		Modified   string `json:"modified"`
		Status     []struct {
			Status   string `json:"status"`
			Packages []struct {
				ID string `json:"id"` // pkg:type/ns/name@version?qualifiers
			} `json:"packages"`
		} `json:"status"`
	}
	if err := a.get(ctx, tok, "/api/v3/sbom/"+url.PathEscape(s.ID)+"/advisory", &list); err != nil {
		return nil, err
	}
	min := severityRank[strings.ToLower(a.MinSeverity)]
	var out []client.Object
	for _, adv := range list {
		pkg := ""
		for _, st := range adv.Status {
			if st.Status == "affected" && len(st.Packages) > 0 {
				pkg, _, _ = strings.Cut(st.Packages[0].ID, "?")
				pkg, _, _ = strings.Cut(pkg, "@")
			}
		}
		key := ns + "/" + strings.ToLower(adv.Identifier)
		if pkg == "" || seen[key] {
			continue
		}
		var o events.OSV
		if c, ok := osvCache.Load(adv.UUID + adv.Modified); ok {
			o = c.(events.OSV)
		} else {
			if err := a.get(ctx, tok, "/api/v3/advisory/"+url.PathEscape(adv.UUID)+"/download", &o); err != nil {
				continue // not an OSV document (CSAF...): skipped
			}
			osvCache.Store(adv.UUID+adv.Modified, o)
		}
		x, err := events.AdvisoryOn(ns, o, pkg) // the versions of the package TPA matched
		if err != nil {
			continue
		}
		if min > 0 && x.Status.Severity != "" && severityRank[strings.ToLower(x.Status.Severity)] < min {
			continue
		}
		if len(a.Keep) > 0 {
			cveKey := ns + "/cve/" + strings.ToLower(x.Status.CVE)
			if seen[cveKey] || !(slices.ContainsFunc(a.Keep, func(k string) bool {
				return strings.EqualFold(k, x.Status.CVE) || strings.EqualFold(k, adv.Identifier)
			})) {
				continue
			}
			seen[cveKey] = true
		}
		seen[key] = true
		x.Status.Package = pkg
		x.Status.Links = append([]v1alpha1.Link{a.advisoryLink(adv.UUID)}, x.Status.Links...)
		out = append(out, x)
	}
	return out, nil
}

func (a *Adapter) object(app correlate.AppRef, s sbom, pkgs []pkg, total int32) *v1alpha1.SBOM {
	subject := s.Labels["digest"]
	// the whole id: TPA's ids are time-ordered (UUIDv7), their first characters shared by SBOMs
	// uploaded minutes apart
	name := app.Name + "-" + strings.TrimPrefix(s.ID, "urn:uuid:")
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
