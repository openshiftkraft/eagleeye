package api

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
)

// A version is affected inside one of the advisory's ranges, and fixed on its own release line.
func TestAffected(t *testing.T) {
	pg := &v1alpha1.Advisory{Status: v1alpha1.AdvisoryStatus{FixedVersion: "42.2.28", Ranges: []v1alpha1.VersionRange{
		{Introduced: "0", Fixed: "42.2.28"}, {Introduced: "42.3.0", Fixed: "42.3.9"}, {Introduced: "42.7.0", Fixed: "42.7.2"}}}}
	jackson := &v1alpha1.Advisory{Status: v1alpha1.AdvisoryStatus{FixedVersion: "2.9.9.2", Ranges: []v1alpha1.VersionRange{
		{Introduced: "2.9.0", Fixed: "2.9.9.2"}, {Introduced: "2.8.0", Fixed: "2.8.11.4"}, {Introduced: "0", Fixed: "2.7.9.6"}}}}
	last := &v1alpha1.Advisory{Status: v1alpha1.AdvisoryStatus{Ranges: []v1alpha1.VersionRange{{Introduced: "0", LastAffected: "1.2"}}}}
	old := &v1alpha1.Advisory{Status: v1alpha1.AdvisoryStatus{FixedVersion: "1.10.0"}}
	for _, c := range []struct {
		adv  *v1alpha1.Advisory
		ver  string
		vuln bool
		fix  string
	}{
		{pg, "42.3.8", true, "42.3.9"}, {pg, "42.3.9", false, "42.3.9"}, {pg, "42.2.27", true, "42.2.28"},
		{pg, "42.2.28", false, "42.2.28"}, {pg, "42.7.2", false, "42.7.2"}, {pg, "42.7.1", true, "42.7.2"},
		{jackson, "2.9.8", true, "2.9.9.2"}, {jackson, "2.13.5", false, "2.9.9.2"}, {jackson, "2.8.1", true, "2.8.11.4"},
		{last, "1.2", true, ""}, {last, "1.3", false, ""},
		{old, "1.9", true, "1.10.0"}, {old, "1.10.0", false, "1.10.0"},
	} {
		if v, f := affected(c.adv, c.ver); v != c.vuln || f != c.fix {
			t.Errorf("%s: %v %s, want %v %s", c.ver, v, f, c.vuln, c.fix)
		}
	}
}

// The CVE view during a remediation: the published backport is the fix shown, and an environment
// running it is fixed, whichever advisory (upstream's or the backport's) is recorded for the CVE.
func TestPublishedBackport(t *testing.T) {
	const ns, pkg, backport = "build-t1", "pkg:maven/org.apache.commons/commons-text", "1.9.rhlw-00001"
	om := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: ns} }
	view := func(advName, fixed, qa, qaPkg string, published bool) map[string]dImpactRow {
		t.Helper()
		adv := &v1alpha1.Advisory{ObjectMeta: om(advName), Status: v1alpha1.AdvisoryStatus{CVE: "CVE-2022-42889", Package: qaPkg,
			FixedVersion: fixed, Ranges: []v1alpha1.VersionRange{{Introduced: "0", Fixed: fixed}}}}
		objs := []client.Object{adv, &v1alpha1.App{ObjectMeta: om("benefits")},
			&v1alpha1.Flow{ObjectMeta: om("intake"), Spec: v1alpha1.FlowSpec{Stages: []v1alpha1.FlowStage{{Stage: 1, JoinsOn: "version",
				Params: []v1alpha1.FlowParam{{Name: "group", From: "package.namespace"}, {Name: "artifact", From: "package.name"}}}}}}}
		if published {
			objs = append(objs, &v1alpha1.Run{ObjectMeta: om("intake-1"), Spec: v1alpha1.RunSpec{Flow: "intake",
				Inputs: map[string]string{"group": "org.apache.commons", "artifact": "commons-text", "version": backport}},
				Status: v1alpha1.RunStatus{Status: v1alpha1.Status{State: v1alpha1.Succeeded, StartedAt: at(1)}}})
		}
		for env, ver := range map[string]string{"qa": qa, "prod": "1.9"} {
			objs = append(objs,
				&v1alpha1.SBOM{ObjectMeta: om("sbom-" + env), Status: v1alpha1.SBOMStatus{Packages: []string{qaPkg + "@" + ver}}},
				&v1alpha1.Deployment{ObjectMeta: om("benefits-" + env), Spec: v1alpha1.DeploymentSpec{App: "benefits", Environment: env},
					Status: v1alpha1.DeploymentStatus{Image: &v1alpha1.Image{SBOM: "sbom-" + env}}})
		}
		v, err := DashboardCVE(t.Context(), fake.NewClientBuilder().WithScheme(decode.Scheme).WithObjects(objs...).Build())
		if err != nil || len(v.Advisories) != 1 {
			t.Fatal(err, v)
		}
		rows := map[string]dImpactRow{}
		for _, r := range v.Advisories[0].Impact {
			rows[r.Environment] = r
		}
		return rows
	}
	is := func(what string, r dImpactRow, state, fix, kind string) {
		t.Helper()
		if r.State != state || r.FixVersion != fix || r.FixKind != kind {
			t.Errorf("%s: %s %s %s, want %s %s %s", what, r.State, r.FixVersion, r.FixKind, state, fix, kind)
		}
	}
	is("before", view("ghsa", "1.10.0", "1.9", pkg, false)["qa"], "vulnerable", "1.10.0", "upstream")
	for name, fixed := range map[string]string{"ghsa": "1.10.0", "rhlw": backport} {
		rows := view(name, fixed, backport, pkg, true)
		is(name+" qa", rows["qa"], "fixed", backport, "lightwell-backport")
		is(name+" prod", rows["prod"], "vulnerable", backport, "lightwell-backport")
	}
	other := view("ghsa", "1.10.0", backport, "pkg:maven/org.other/text", true)
	is("another package", other["qa"], "vulnerable", "1.10.0", "upstream")
}

// While the publication still runs (its version not recorded), the run joining it is its campaign.
func TestJoinedWhilePublishing(t *testing.T) {
	ns := "build-t1"
	om := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: ns} }
	publish := &v1alpha1.Flow{ObjectMeta: om("publish"), Spec: v1alpha1.FlowSpec{Stages: []v1alpha1.FlowStage{{Stage: 1, Startable: true,
		Params: []v1alpha1.FlowParam{{Name: "CVES", From: "advisory"}, {Name: "PACKAGE", From: "advisory.package"},
			{Name: "VERSION", From: "impact.version"}, {Name: "CAMPAIGN", From: "campaign"}}}}}}
	intake := &v1alpha1.Flow{ObjectMeta: om("intake"), Spec: v1alpha1.FlowSpec{Stages: []v1alpha1.FlowStage{{Stage: 1, JoinsOn: "version",
		Params: []v1alpha1.FlowParam{{Name: "group", From: "package.namespace"}, {Name: "artifact", From: "package.name"}}}}}}
	pub := func(name, pkg, ver string) *v1alpha1.Run {
		r := &v1alpha1.Run{ObjectMeta: om(name), Spec: v1alpha1.RunSpec{Flow: "publish",
			Inputs: map[string]string{"CVES": "CVE-1", "PACKAGE": pkg, "VERSION": ver, "CAMPAIGN": "mine-" + name}}}
		r.Status.State, r.Status.StartedAt = v1alpha1.Running, at(0)
		return r
	}
	join := &v1alpha1.Run{ObjectMeta: om("intake-1"), Spec: v1alpha1.RunSpec{Flow: "intake",
		Inputs: map[string]string{"group": "com.h2database", "artifact": "h2", "version": "1.4.200.rhlw-00001"}}}
	join.Status.State, join.Status.StartedAt = v1alpha1.Running, at(1)
	ix := testIndex(map[string][]client.Object{"Flow": {publish, intake}, "Run": {pub("a", "pkg:maven/com.h2database/h2", "2.1.214"),
		pub("b", "pkg:maven/com.h2database/h2", "1.4.200"), pub("c", "pkg:maven/org.json/json", "1.4.200"), join}})
	names := map[string]int{}
	for _, c := range ix.joinedCampaigns() {
		names[c.Name] = len(c.Status["runs"].([]string))
	}
	if len(names) != 3 || names["mine-b"] != 2 || names["mine-a"] != 1 || names["mine-c"] != 1 {
		t.Errorf("campaigns (runs): %v", names)
	}
}
