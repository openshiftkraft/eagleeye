package events

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// OSV is the part of an OSV record (https://ossf.github.io/osv-schema/) an Advisory keeps.
type OSV struct {
	ID        string    `json:"id"`
	Aliases   []string  `json:"aliases"`
	Summary   string    `json:"summary"`
	Details   string    `json:"details"`
	Published time.Time `json:"published"`
	Affected  []struct {
		Package struct {
			Ecosystem string `json:"ecosystem"`
			Name      string `json:"name"`
		} `json:"package"`
		Ranges []struct {
			Type   string              `json:"type"`
			Events []map[string]string `json:"events"`
		} `json:"ranges"`
	} `json:"affected"`
	References []struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	} `json:"references"`
	// DatabaseSpecific carries the feed's own fields: a "severity" at its first level (GHSA) or in
	// a feed's object (Lightwell) is kept.
	DatabaseSpecific map[string]any `json:"database_specific"`
}

// affectedPurl is the package URL (no version) of the record's i-th affected package.
func affectedPurl(o OSV, i int) string {
	af := o.Affected[i]
	t := purlType[af.Package.Ecosystem]
	if t == "" {
		t = strings.ToLower(af.Package.Ecosystem)
	}
	name := af.Package.Name
	if t == "maven" {
		name = strings.Replace(name, ":", "/", 1)
	}
	return "pkg:" + t + "/" + name
}

// purlType maps OSV ecosystems to package URL types.
var purlType = map[string]string{"npm": "npm", "Maven": "maven", "PyPI": "pypi", "Go": "golang", "crates.io": "cargo",
	"NuGet": "nuget", "RubyGems": "gem", "Packagist": "composer"}

// Advisory turns an OSV record into an Advisory in namespace ns, named after its id, about the
// record's first affected package.
func Advisory(ns string, o OSV) (*v1alpha1.Advisory, error) {
	return AdvisoryOn(ns, o, "")
}

// AdvisoryOn is Advisory about the affected package with that package URL (no version), with that
// package's own versions: a record can name several packages, and one package once per release line. The
// first affected package when none has that URL.
func AdvisoryOn(ns string, o OSV, purl string) (*v1alpha1.Advisory, error) {
	if o.ID == "" || len(o.Affected) == 0 {
		return nil, fmt.Errorf("an OSV record needs an id and an affected package")
	}
	a := &v1alpha1.Advisory{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Advisory"},
		ObjectMeta: metav1.ObjectMeta{Name: strings.ToLower(o.ID), Namespace: ns}}
	pkg := affectedPurl(o, 0)
	for i := range o.Affected {
		if p := affectedPurl(o, i); purl != "" && strings.EqualFold(p, purl) {
			pkg = p
			break
		}
	}
	s := &a.Status
	s.Package, s.CVE, s.Summary = pkg, o.ID, o.Summary
	for _, al := range o.Aliases {
		if strings.HasPrefix(al, "CVE-") {
			s.CVE = al
		}
	}
	// a record names a package once per release line it is fixed on: every entry counts
	var vulnerable []string
	for i, af := range o.Affected {
		if !strings.EqualFold(affectedPurl(o, i), pkg) {
			continue
		}
		for _, r := range af.Ranges {
			if r.Type == "GIT" { // commits, not versions
				continue
			}
			for _, vr := range versionRanges(r.Events) {
				s.Ranges = append(s.Ranges, vr)
				if vr.Fixed != "" {
					s.UpstreamFixed = append(s.UpstreamFixed, vr.Fixed)
				}
				if t := rangeText(vr); t != "" {
					vulnerable = append(vulnerable, t)
				}
			}
		}
	}
	s.VulnerableVersion = strings.Join(vulnerable, " || ")
	if len(s.UpstreamFixed) > 0 {
		s.FixedVersion = s.UpstreamFixed[0]
	}
	if sev, ok := o.DatabaseSpecific["severity"].(string); ok {
		s.Severity = sev
	}
	for k, v := range o.DatabaseSpecific {
		if feed, ok := v.(map[string]any); ok {
			if sev, ok := feed["severity"].(string); ok {
				s.Severity = sev
			}
			// a feed's own section names where the record comes from (lightwell)
			s.Identifiers = map[string]string{"feed": k}
		}
	}
	if s.Identifiers["feed"] == "" {
		if prefix, _, ok := strings.Cut(o.ID, "-"); ok {
			s.Identifiers = map[string]string{"feed": strings.ToLower(prefix)} // GHSA, PYSEC...
		}
	}
	if !o.Published.IsZero() {
		p := metav1.NewTime(o.Published)
		s.Published, s.StartedAt = &p, &p
	}
	for _, r := range o.References {
		s.Links = append(s.Links, v1alpha1.Link{Kind: strings.ToLower(r.Type), URL: r.URL, Label: r.Type})
	}
	s.State = v1alpha1.Running
	return a, nil
}

// versionRanges reads a range's events, in order: each "introduced" opens a range, "fixed" or
// "last_affected" closes it.
func versionRanges(events []map[string]string) []v1alpha1.VersionRange {
	var out []v1alpha1.VersionRange
	open := false
	for _, e := range events {
		if v := e["introduced"]; v != "" {
			out, open = append(out, v1alpha1.VersionRange{Introduced: v}), true
		}
		fixed, last := e["fixed"], e["last_affected"]
		if fixed == "" && last == "" {
			continue
		}
		if !open {
			out = append(out, v1alpha1.VersionRange{})
		}
		out[len(out)-1].Fixed, out[len(out)-1].LastAffected, open = fixed, last, false
	}
	return out
}

// rangeText is a range for people: ">=42.3.0,<42.3.9".
func rangeText(r v1alpha1.VersionRange) string {
	var parts []string
	if r.Introduced != "" && r.Introduced != "0" {
		parts = append(parts, ">="+r.Introduced)
	}
	if r.Fixed != "" {
		parts = append(parts, "<"+r.Fixed)
	} else if r.LastAffected != "" {
		parts = append(parts, "<="+r.LastAffected)
	}
	return strings.Join(parts, ",")
}

// Advisories receives OSV records as CloudEvents (any type; data is the OSV record) from the
// sources it has tokens for, and writes them as Advisories in Namespace.
type Advisories struct {
	C         client.Client
	Tokens    map[string]string
	Namespace string
}

func (h *Advisories) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var ev struct {
		SpecVersion string `json:"specversion"`
		Source      string `json:"source"`
		ID          string `json:"id"`
		Data        OSV    `json:"data"`
	}
	if err := json.Unmarshal(body, &ev); err != nil || ev.SpecVersion != "1.0" || ev.Source == "" {
		http.Error(w, "a structured CloudEvent 1.0 with a source and an OSV record as data is required", http.StatusBadRequest)
		return
	}
	in := &Intake{Tokens: h.Tokens}
	if err := in.authorize(r, ev.Source); err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	a, err := Advisory(h.Namespace, ev.Data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	a.Labels = map[string]string{v1alpha1.LabelSource: "advisories"}
	if err := apply(r.Context(), h.C, a); err != nil {
		slog.Error("advisory", "id", ev.Data.ID, "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	slog.Info("advisory", "id", ev.Data.ID, "source", ev.Source, "package", a.Status.Package)
	w.WriteHeader(http.StatusNoContent)
}

// apply writes the advisory (metadata, then status) with server-side apply.
func apply(ctx context.Context, c client.Client, a *v1alpha1.Advisory) error {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(a)
	if err != nil {
		return err
	}
	main := &unstructured.Unstructured{Object: map[string]any{"apiVersion": a.APIVersion, "kind": a.Kind,
		"metadata": map[string]any{"name": a.Name, "namespace": a.Namespace, "labels": a.Labels}}}
	opts := []client.PatchOption{client.FieldOwner("eagleeye-advisories"), client.ForceOwnership}
	if err := c.Patch(ctx, main, client.Apply, opts...); err != nil {
		return err
	}
	st := &unstructured.Unstructured{Object: map[string]any{"apiVersion": a.APIVersion, "kind": a.Kind,
		"metadata": map[string]any{"name": a.Name, "namespace": a.Namespace}, "status": m["status"]}}
	return c.Status().Patch(ctx, st, client.Apply, client.FieldOwner("eagleeye-advisories"), client.ForceOwnership)
}
