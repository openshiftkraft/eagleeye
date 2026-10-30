package api

import (
	"context"
	"testing"

	"github.com/openshiftkraft/eagleeye/fixtures"
)

func TestDeliveryViewsRender(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, fixtures.Variants...)

	chains, err := ListChains(ctx, c)
	if err != nil || len(chains) != 6 { // every variant but no-impact has an AppRun
		t.Fatalf("chains = %d, err %v", len(chains), err)
	}
	for _, ch := range chains {
		if _, err := GetChain(ctx, c, ch.Namespace, ch.Name); err != nil {
			t.Errorf("chain %s: %v", ch.Namespace, err)
		}
	}
	rels, err := ListReleases(ctx, c)
	if err != nil || len(rels) != len(fixtures.Variants) {
		t.Fatalf("releases = %d, err %v", len(rels), err)
	}
	for _, r := range rels {
		if _, err := GetRelease(ctx, c, r.Namespace, r.App); err != nil {
			t.Errorf("release %s: %v", r.Namespace, err)
		}
	}
	agents, err := ListAgents(ctx, c)
	if err != nil || len(agents) == 0 {
		t.Fatalf("agents = %d, err %v", len(agents), err)
	}
	for _, a := range agents {
		v, err := GetAgent(ctx, c, a.Namespace, a.Name)
		if err != nil || len(v.ToolCalls) == 0 || v.Run == nil {
			t.Errorf("agent %s/%s: %+v %v", a.Namespace, a.Name, v, err)
		}
	}
}

func TestChainFullManual(t *testing.T) {
	v, err := GetChain(context.Background(), cluster(t, "full-manual"), ns("full-manual"), "lw-demo-help-app")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Lanes) != 2 {
		t.Fatalf("lanes = %d", len(v.Lanes))
	}
	actors := map[string]string{}
	facts := map[string]bool{}
	for _, l := range v.Lanes {
		for _, n := range l.Nodes {
			if n.Actor != nil {
				actors[n.Key] = n.Actor.Kind + ":" + n.Actor.Who
			}
			for _, f := range n.Facts {
				facts[n.Key+"/"+f.Label] = true
			}
		}
	}
	for key, want := range map[string]string{
		"fix": "agent:impact-analyzer", "verify": "agent:mr-verifier", "approval": "person:user1",
		"merge": "person:user1", "build": "platform:Pipelines as Code", "deploy": "platform:Argo CD",
	} {
		if actors[key] != want {
			t.Errorf("%s actor = %q, want %q", key, actors[key], want)
		}
	}
	for _, f := range []string{"trigger/CVE", "fix/Commit", "merge/Commit on main", "build/Image", "build/SBOM", "deploy/Revision"} {
		if !facts[f] {
			t.Errorf("missing fact %s", f)
		}
	}
}

func TestRunningImpact(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, "full-manual", "waiting-approval", "already-current")
	for variant, want := range map[string]string{
		"full-manual": "fixed", "waiting-approval": "vulnerable", "already-current": "fixed",
	} {
		v, err := GetImpact(ctx, c, ns(variant), adv)
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Running) != 1 || v.Running[0].Status != want || v.Running[0].SBOMPath == "" {
			t.Errorf("%s running = %+v, want %s", variant, v.Running, want)
		}
		if (want == "vulnerable") != (v.VulnerableRunning == 1) {
			t.Errorf("%s vulnerableRunning = %d", variant, v.VulnerableRunning)
		}
	}
}

func TestReleaseAndSBOM(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, "full-auto")
	r, err := GetRelease(ctx, c, ns("full-auto"), "lw-demo-help-app")
	if err != nil {
		t.Fatal(err)
	}
	e := r.Environments[0]
	if len(e.History) != 2 || e.History[0].Run == nil || len(e.History[0].Links) < 2 || len(e.Events) == 0 || e.SBOMPath == "" {
		t.Fatalf("environment = %+v", e)
	}
	if e.Run == nil || e.Revision != "9c41f7a" {
		t.Errorf("current = %+v", e.ReleaseSummary)
	}

	sbomName := e.SBOMPath[len("/eagleeye/sboms/"+ns("full-auto")+"/"):]
	s, err := GetSBOM(ctx, c, ns("full-auto"), sbomName)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, eco := range s.Ecosystems {
		for _, p := range eco.Packages {
			if p.Name == "com.fasterxml.woodstox:woodstox-core" && p.Version == "6.0.3.rhlw-00001" {
				found = true
			}
		}
	}
	if !found || s.Total == 0 || len(s.UsedBy) != 1 {
		t.Errorf("sbom = total %d usedBy %v, fixed woodstox found %v", s.Total, s.UsedBy, found)
	}
}
