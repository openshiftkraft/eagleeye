package api

import (
	"slices"
	"strings"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// affected says whether the advisory affects version ver of its package, and the version fixing it
// on ver's release line.
func affected(adv *v1alpha1.Advisory, ver string) (bool, string) {
	if len(adv.Status.Ranges) == 0 { // recorded before ranges were
		return versionBelow(ver, adv.Status.FixedVersion), adv.Status.FixedVersion
	}
	fix, line := "", ""
	for _, r := range adv.Status.Ranges {
		if r.Introduced != "" && versionBelow(ver, r.Introduced) {
			continue
		}
		if (r.Fixed == "" || versionBelow(ver, r.Fixed)) && (r.LastAffected == "" || !versionBelow(r.LastAffected, ver)) {
			return true, r.Fixed
		}
		if fix == "" || versionBelow(line, r.Introduced) { // past it: the closest line below ver
			fix, line = r.Fixed, r.Introduced
		}
	}
	return false, fix
}

// publication is a build of a package that started a joined flow: a fix published for it.
type publication struct {
	ns, pkg, version string // pkg: the package URL's path (group/artifact)
}

// publications are the fixes published, oldest first: what the runs of the flows joining a
// publication name (their joins-on input, and the params filled from package.namespace and name).
func (ix *index) publications() []publication {
	runs := slices.Clone(all[*v1alpha1.Run](ix, "Run"))
	slices.SortFunc(runs, func(a, b *v1alpha1.Run) int { return strings.Compare(ts(a.Status.StartedAt), ts(b.Status.StartedAt)) })
	var out []publication
	for _, r := range runs {
		f, ok := get[*v1alpha1.Flow](ix, r.Namespace, "Flow/"+r.Spec.Flow)
		if !ok || len(f.Spec.Stages) == 0 || f.Spec.Stages[0].JoinsOn == "" {
			continue
		}
		p := publication{ns: r.Namespace, pkg: joinedPackage(r, &f.Spec.Stages[0]), version: r.Spec.Inputs[f.Spec.Stages[0].JoinsOn]}
		if p.pkg != "" && p.version != "" {
			out = append(out, p)
		}
	}
	return out
}

// joinedPackage is the package a joined run is about (group/artifact), "" when it does not say.
func joinedPackage(r *v1alpha1.Run, st *v1alpha1.FlowStage) string {
	name := r.Spec.Inputs[paramFrom(st, "package.name")]
	if group := r.Spec.Inputs[paramFrom(st, "package.namespace")]; group != "" && name != "" {
		return group + "/" + name
	}
	return name
}

// purlPath is a package URL's path: pkg:maven/org.json/json@1 -> org.json/json.
func purlPath(purl string) string {
	_, rest, _ := strings.Cut(strings.TrimPrefix(purl, "pkg:"), "/")
	rest, _, _ = strings.Cut(rest, "@")
	return rest
}

// isPublished: version ver of package purl is a fix published in ns.
func isPublished(pubs []publication, ns, purl, ver string) bool {
	return slices.Contains(pubs, publication{ns: ns, pkg: purlPath(purl), version: ver})
}
