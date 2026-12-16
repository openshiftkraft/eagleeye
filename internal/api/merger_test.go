package api

import (
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func TestMergerOf(t *testing.T) {
	for _, c := range []struct {
		m    v1alpha1.Merge
		want string
	}{
		{v1alpha1.Merge{By: "person", Actor: "user-dmn84"}, "user-dmn84"},
		{v1alpha1.Merge{By: "automation", Actor: "renovate-bot"}, "auto-merge (set by renovate-bot)"},
		{v1alpha1.Merge{By: "automation"}, "auto-merge"},
	} {
		if got := mergerOf(&c.m); got != c.want {
			t.Errorf("mergerOf(%+v) = %q, want %q", c.m, got, c.want)
		}
	}
}
