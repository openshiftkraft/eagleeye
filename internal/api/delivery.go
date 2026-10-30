package api

import (
	"net/url"
	"slices"
	"strings"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func short(s string, n int) string {
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) > n {
		return s[:n]
	}
	return s
}

// parsePurl splits pkg:maven/com.fasterxml.woodstox/woodstox-core@6.0.3 into maven,
// com.fasterxml.woodstox:woodstox-core, 6.0.3.
func parsePurl(p string) (eco, name, version string) {
	rest := strings.TrimPrefix(p, "pkg:")
	eco, rest, _ = strings.Cut(rest, "/")
	name, version, _ = strings.Cut(rest, "@")
	if eco == "maven" {
		name = strings.Replace(name, "/", ":", 1)
	}
	return eco, name, version
}

// sbomPath opens the SBOM page of an image, the package highlighted.
func sbomPath(digest, purl string) string {
	_, pkg, _ := parsePurl(purl)
	return "/eagleeye/sbom?digest=" + url.QueryEscape(digest) + "&package=" + url.QueryEscape(pkg)
}

// EnvImpact is what an environment runs of the advisory's package, read from its image SBOM.
type EnvImpact struct {
	App         string `json:"app"`
	Environment string `json:"environment"`
	Version     string `json:"version,omitempty"`
	// Status is vulnerable, fixed, absent (not in the SBOM) or unknown (no SBOM).
	Status   string          `json:"status"`
	Image    string          `json:"image,omitempty"`
	SBOMPath string          `json:"sbomPath,omitempty"`
	Links    []v1alpha1.Link `json:"links,omitempty"`
}

// sbomVersion returns the version of pkg (purl without version) in the SBOM of img, and whether the
// image has an SBOM at all.
func (ix *index) sbomVersion(ns string, img *v1alpha1.Image, pkg string) (*v1alpha1.SBOM, string) {
	if img == nil || img.SBOM == "" {
		return nil, ""
	}
	s, ok := get[*v1alpha1.SBOM](ix, ns, "SBOM/"+img.SBOM)
	if !ok {
		return nil, ""
	}
	for _, p := range s.Status.Packages {
		if ver, ok := strings.CutPrefix(p, pkg+"@"); ok {
			return s, ver
		}
	}
	return s, ""
}

func (ix *index) running(adv *v1alpha1.Advisory) []EnvImpact {
	var out []EnvImpact
	for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
		if d.Namespace != adv.Namespace {
			continue
		}
		e := EnvImpact{App: d.Spec.App, Environment: d.Spec.Environment, Status: "unknown", Links: d.Status.Links}
		img := d.Status.Image
		if img != nil {
			e.Image = img.Name + "@" + short(img.Digest, 12)
		}
		if s, ver := ix.sbomVersion(d.Namespace, img, adv.Status.Package); s != nil {
			e.SBOMPath, e.Status, e.Version = sbomPath(img.Digest, adv.Status.Package), "absent", ver
			if ver != "" {
				e.Status = "vulnerable"
				if ver == adv.Status.FixedVersion {
					e.Status = "fixed"
				}
			}
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b EnvImpact) int { return strings.Compare(a.App+a.Environment, b.App+b.Environment) })
	return out
}
