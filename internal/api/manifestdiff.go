package api

import (
	"maps"
	"regexp"
	"strings"

	"github.com/pmezard/go-difflib/difflib"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// The manifest diff between neighbouring environments, ported from the prototype's release_identity.

type dDiffLine struct {
	Op       string `json:"op"` // + - space @ h
	Text     string `json:"text"`
	Expected bool   `json:"expected"`
}

type dManifestDiff struct {
	From        string      `json:"from"`
	To          string      `json:"to"`
	SameRelease bool        `json:"sameRelease"`
	Unexpected  int         `json:"unexpected"`
	Lines       []dDiffLine `json:"lines"`
}

// maxDiffLines bounds what the view receives.
const maxDiffLines = 600

// expectedDiff matches lines environments are expected to differ on: the namespace, the replicas
// and an environment label or annotation.
var expectedDiff = regexp.MustCompile(`^\s*(namespace|replicas|[\w./-]+/environment):`)

func manifestDiff(a, b *v1alpha1.Deployment) dManifestDiff {
	d := dManifestDiff{From: a.Spec.Environment, To: b.Spec.Environment, Lines: []dDiffLine{}}
	ra, rb := a.Status.Release, b.Status.Release
	if ra == nil || rb == nil {
		return d
	}
	d.SameRelease = ra.DrySHA != "" && ra.DrySHA == rb.DrySHA && ra.ManifestsHash == rb.ManifestsHash && maps.Equal(ra.Images, rb.Images)
	d.Lines = diffLines(ra.Branch, rb.Branch, ra.Manifests, rb.Manifests)
	for _, l := range d.Lines {
		if (l.Op == "+" || l.Op == "-") && !l.Expected {
			d.Unexpected++
		}
	}
	if len(d.Lines) > maxDiffLines {
		d.Lines = d.Lines[:maxDiffLines]
	}
	return d
}

func diffLines(fromName, toName, from, to string) []dDiffLine {
	text, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: difflib.SplitLines(from), B: difflib.SplitLines(to),
		FromFile: fromName, ToFile: toName, Context: 2, Eol: "\n"})
	lines := []dDiffLine{}
	if err != nil || text == "" {
		return lines
	}
	for _, t := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		op := "h"
		if !strings.HasPrefix(t, "+++") && !strings.HasPrefix(t, "---") && t != "" && strings.ContainsAny(t[:1], "+-@ ") {
			op = t[:1]
		}
		lines = append(lines, dDiffLine{Op: op, Text: t,
			Expected: (op == "+" || op == "-") && expectedDiff.MatchString(t[1:])})
	}
	// A line removed and added again in the same hunk only moved: not a difference.
	start := 0
	for i := 0; i <= len(lines); i++ {
		if i == len(lines) || lines[i].Op == "@" || lines[i].Op == "h" {
			markMoved(lines[start:i])
			start = i + 1
		}
	}
	return lines
}

func markMoved(hunk []dDiffLine) {
	seen := map[string]map[string]bool{"+": {}, "-": {}}
	for _, l := range hunk {
		if l.Op == "+" || l.Op == "-" {
			seen[l.Op][l.Text[1:]] = true
		}
	}
	other := map[string]string{"+": "-", "-": "+"}
	for i := range hunk {
		if o, ok := other[hunk[i].Op]; ok && seen[o][hunk[i].Text[1:]] {
			hunk[i].Expected = true
		}
	}
}
