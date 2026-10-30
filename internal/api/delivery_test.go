package api

import (
	"context"
	"strings"
	"testing"

	"github.com/openshiftkraft/eagleeye/fixtures"
)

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
		if len(v.Running) != 1 || v.Running[0].Status != want || !strings.HasPrefix(v.Running[0].SBOMPath, "/eagleeye/sbom?digest=") {
			t.Errorf("%s running = %+v, want %s", variant, v.Running, want)
		}
		if (want == "vulnerable") != (v.VulnerableRunning == 1) {
			t.Errorf("%s vulnerableRunning = %d", variant, v.VulnerableRunning)
		}
	}
}

// TestDashboardRenders builds every Release Dashboard view of every variant.
func TestDashboardRenders(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, fixtures.Variants...)
	apps, err := DashboardApps(ctx, c)
	if err != nil || len(apps) != len(fixtures.Variants) {
		t.Fatalf("apps = %d, err %v", len(apps), err)
	}
	for _, a := range apps {
		if !strings.Contains(a.DisplayName, "·") {
			t.Errorf("display name %q does not say which namespace", a.DisplayName)
		}
		v, err := DashboardApp(ctx, c, a.Name)
		if err != nil || len(v.Environments) != 1 || len(v.Environments[0].Deployments) == 0 || v.Environments[0].Current == nil {
			t.Errorf("app %s: %+v %v", a.Name, v, err)
		}
		ch, err := DashboardChain(ctx, c, a.Name, "")
		if err != nil || len(ch.Releases) == 0 || ch.Chain == nil {
			t.Errorf("chain %s: %+v %v", a.Name, ch, err)
		}
	}
	cve, err := DashboardCVE(ctx, c)
	if err != nil || len(cve.Advisories) != 1 || len(cve.Apps) != len(fixtures.Variants) {
		t.Fatalf("cve = %+v, err %v", cve, err)
	}
	a := cve.Advisories[0]
	if a.ID != "CVE-2022-40152" || a.Severity != "MODERATE" || len(a.Packages[0].Backports) != 1 || a.Packages[0].Backports[0].Line != "6.0" {
		t.Errorf("advisory = %+v", a)
	}
	// full-manual, full-auto, already-current, mixed-engines run the fix; waiting, renovate,
	// policy-failure still run 6.0.3; no-impact's image has no woodstox
	if a.SummaryCounts.Fixed != 4 || a.SummaryCounts.Vulnerable != 3 {
		t.Errorf("counts = %+v", a.SummaryCounts)
	}
	if len(cve.Campaigns) != 7 {
		t.Errorf("campaigns = %d, want one per run with an app", len(cve.Campaigns))
	}
	for _, r := range a.Impact {
		if _, err := DashboardSBOM(ctx, c, r.Digest); err != nil {
			t.Errorf("sbom of %s: %v", r.App, err)
		}
	}
}

func TestDashboardFullManual(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, "full-manual")
	key := appKey(ns("full-manual"), "lw-demo-help-app")

	v, err := DashboardApp(ctx, c, key)
	if err != nil {
		t.Fatal(err)
	}
	env := v.Environments[0]
	d := env.Deployments[0]
	if env.Namespace != "lw-demo-help-app-k7m2p" || len(env.Deployments) != 2 || len(d.MergeRequests) != 1 ||
		len(d.MergeRequests[0].Issues) != 1 || d.Build == nil || len(d.Build.Images) != 1 || len(d.Commits) != 2 {
		t.Fatalf("environment = %+v", env)
	}
	if len(v.AgentActivity) != 14 { // impact-analyzer 7, mr-verifier 7
		t.Errorf("agent activity = %d calls, want 14", len(v.AgentActivity))
	}

	ch, err := DashboardChain(ctx, c, key, "")
	if err != nil {
		t.Fatal(err)
	}
	cc := ch.Chain
	if cc.Status.Label != "released" || cc.Main.Actor.Kind != "user" || cc.Main.Actor.Who != "user1" ||
		cc.MergeRequest == nil || cc.MergeRequest.Actor.Kind != "agent" || len(cc.Issues) != 1 ||
		len(cc.Commits) != 1 || !cc.Commits[0].Assisted || cc.Build == nil || cc.Check == nil ||
		len(cc.Deployments) != 1 || len(cc.Promotions[0].Gates) != 1 || cc.Security == nil {
		t.Errorf("chain = %+v", cc)
	}
	if len(ch.Releases) != 2 {
		t.Errorf("releases = %+v, want the run's merge and the initial deployment", ch.Releases)
	}
}

func TestDashboardWaiting(t *testing.T) {
	ch, err := DashboardChain(context.Background(), cluster(t, "waiting-approval"), appKey(ns("waiting-approval"), "lw-demo-help-app"), "")
	if err != nil {
		t.Fatal(err)
	}
	cc := ch.Chain
	if cc.Status.Label != "waiting-for-person" || cc.Steps[0].Action == nil || cc.Steps[0].Action.URL == "" {
		t.Errorf("chain = status %+v steps %+v", cc.Status, cc.Steps)
	}
}

// TestMixedEngines: the views name each engine of the mixed workflow, not AO everywhere.
func TestMixedEngines(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, "mixed-engines")
	nsm := ns("mixed-engines")
	ix, err := load(ctx, c, nsm)
	if err != nil {
		t.Fatal(err)
	}
	if engine, name := ix.conductor(nsm, adv); engine != "ao" || name != "Automation Orchestrator" {
		t.Errorf("conductor = %s %q", engine, name)
	}
	v, err := GetRun(ctx, c, nsm, adv)
	if err != nil {
		t.Fatal(err)
	}
	ar := v.AppRuns[0]
	if s := step(t, ar.Steps, "Verify"); len(s.Items) != 3 || len(s.Links) == 0 {
		t.Errorf("Verify (Tekton) = %+v", s)
	}
	if s := step(t, ar.Steps, "Approval"); s.By != "user1" || !strings.Contains(s.Links[0].URL, "/-/jobs/") {
		t.Errorf("Approval (GitLab manual job) = %+v", s)
	}
	cve, err := DashboardCVE(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	pr := cve.Campaigns[0].Status["targets"].([]dTarget)[0].PipelineRun
	if pr["name"] != "Automation Orchestrator run" {
		t.Errorf("campaign run = %v", pr)
	}
}
