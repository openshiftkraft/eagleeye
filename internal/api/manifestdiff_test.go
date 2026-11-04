package api

import (
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func deployment(env string, r *v1alpha1.EnvironmentRelease) *v1alpha1.Deployment {
	return &v1alpha1.Deployment{Spec: v1alpha1.DeploymentSpec{Environment: env}, Status: v1alpha1.DeploymentStatus{Release: r}}
}

func TestManifestDiff(t *testing.T) {
	images := map[string]string{"app": "r/app@sha256:1"}
	dev := &v1alpha1.EnvironmentRelease{Branch: "environment/dev", DrySHA: "a", ManifestsHash: "h", Images: images,
		Manifests: "metadata:\n  namespace: app-dev\n  x/environment: dev\nspec:\n  replicas: 1\n  keep: me\n"}
	qa := &v1alpha1.EnvironmentRelease{Branch: "environment/qa", DrySHA: "a", ManifestsHash: "h", Images: images,
		Manifests: "metadata:\n  namespace: app-qa\n  x/environment: qa\nspec:\n  replicas: 2\n  keep: me\n"}

	d := manifestDiff(deployment("dev", dev), deployment("qa", qa))
	if !d.SameRelease || d.Unexpected != 0 {
		t.Errorf("environment fields only: same=%v unexpected=%d, lines %+v", d.SameRelease, d.Unexpected, d.Lines)
	}
	if len(d.Lines) == 0 || d.Lines[0].Op != "h" {
		t.Errorf("lines = %+v", d.Lines)
	}

	other := dev.DeepCopy()
	other.Branch, other.DrySHA = "environment/qa", "b"
	other.Manifests += "extra: line\n"
	d = manifestDiff(deployment("dev", dev), deployment("qa", other))
	if d.SameRelease || d.Unexpected != 1 {
		t.Errorf("a real change: same=%v unexpected=%d", d.SameRelease, d.Unexpected)
	}

	d = manifestDiff(deployment("dev", dev), deployment("qa", nil))
	if d.SameRelease || len(d.Lines) != 0 {
		t.Errorf("no release: %+v", d)
	}
}

func TestDiffLinesMovedLine(t *testing.T) {
	lines := diffLines("a", "b", "x: 1\ny: 2\nz: 3\n", "y: 2\nx: 1\nz: 3\n")
	for _, l := range lines {
		if (l.Op == "+" || l.Op == "-") && !l.Expected {
			t.Errorf("a moved line is not a difference: %+v", l)
		}
	}
}
