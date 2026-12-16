package events

import (
	"encoding/json"
	"testing"
)

func TestAdvisoryFromOSV(t *testing.T) {
	var o OSV
	if err := json.Unmarshal([]byte(`{"id":"CVE-2026-90002","summary":"express: open redirect","published":"2026-10-25T09:00:00Z",
	  "affected":[{"package":{"ecosystem":"npm","name":"express"},"ranges":[{"type":"ECOSYSTEM","events":[{"introduced":"0"},{"fixed":"4.22.3"}]}]}],
	  "references":[{"type":"ADVISORY","url":"https://access.redhat.com/security/cve/CVE-2026-90002"}],
	  "database_specific":{"lightwell":{"severity":"moderate"}}}`), &o); err != nil {
		t.Fatal(err)
	}
	a, err := Advisory("sec", o)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Status
	if a.Name != "cve-2026-90002" || s.Package != "pkg:npm/express" || s.FixedVersion != "4.22.3" ||
		s.VulnerableVersion != "<4.22.3" || s.Severity != "moderate" || s.CVE != "CVE-2026-90002" || s.Published == nil {
		t.Errorf("advisory = %s %+v", a.Name, s)
	}
	o.Affected[0].Package.Ecosystem, o.Affected[0].Package.Name = "Maven", "org.yaml:snakeyaml"
	if a, _ := Advisory("sec", o); a.Status.Package != "pkg:maven/org.yaml/snakeyaml" {
		t.Errorf("maven purl = %s", a.Status.Package)
	}
}

// A record naming several packages: each has its own fixed version (GHSA-3vqj-43w4-2q58).
func TestAdvisoryOnPackage(t *testing.T) {
	var o OSV
	if err := json.Unmarshal([]byte(`{"id":"GHSA-3vqj-43w4-2q58","aliases":["CVE-2022-45688"],"affected":[
	  {"package":{"ecosystem":"Maven","name":"cn.hutool:hutool-json"},"ranges":[{"type":"ECOSYSTEM","events":[{"introduced":"0"},{"fixed":"5.8.25"}]}]},
	  {"package":{"ecosystem":"Maven","name":"org.json:json"},"ranges":[{"type":"ECOSYSTEM","events":[{"introduced":"0"},{"fixed":"20230227"}]}]}]}`), &o); err != nil {
		t.Fatal(err)
	}
	a, _ := AdvisoryOn("sec", o, "pkg:maven/org.json/json")
	if s := a.Status; s.Package != "pkg:maven/org.json/json" || s.FixedVersion != "20230227" || s.VulnerableVersion != "<20230227" ||
		len(s.UpstreamFixed) != 1 || s.CVE != "CVE-2022-45688" {
		t.Errorf("org.json = %+v", s)
	}
	if a, _ := AdvisoryOn("sec", o, "pkg:maven/other/x"); a.Status.FixedVersion != "5.8.25" || a.Status.Package != "pkg:maven/cn.hutool/hutool-json" {
		t.Errorf("fallback = %+v", a.Status)
	}
}
