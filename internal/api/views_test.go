package api

import (
	"context"
	"testing"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
)

const adv = "woodstox-core-6.0.3.rhlw-00001"

func ns(variant string) string { return "eagleeye-fixture-" + variant }

// TestEveryVariantRenders builds every view of every variant, as the UI would.
func TestEveryVariantRenders(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, fixtures.Variants...)

	runs, err := ListRuns(ctx, c)
	if err != nil || len(runs) != len(fixtures.Variants) {
		t.Fatalf("runs = %d, err %v", len(runs), err)
	}
	for _, r := range runs {
		if _, err := GetRun(ctx, c, r.Namespace, r.Name); err != nil {
			t.Errorf("run %s: %v", r.Namespace, err)
		}
	}
	impacts, err := ListImpact(ctx, c)
	if err != nil || len(impacts) != len(fixtures.Variants) {
		t.Fatalf("impact = %d, err %v", len(impacts), err)
	}
	for _, im := range impacts {
		if _, err := GetImpact(ctx, c, im.Namespace, im.Name); err != nil {
			t.Errorf("impact %s: %v", im.Namespace, err)
		}
	}
	apps, err := ListApps(ctx, c)
	if err != nil || len(apps) != len(fixtures.Variants) {
		t.Fatalf("apps = %d, err %v", len(apps), err)
	}
	for _, a := range apps {
		if _, err := GetApp(ctx, c, a.Namespace, a.Name); err != nil {
			t.Errorf("app %s: %v", a.Namespace, err)
		}
	}
	tickets, err := ListTickets(ctx, c)
	if err != nil || len(tickets) != len(fixtures.Variants) {
		t.Fatalf("parent tickets = %d, err %v", len(tickets), err)
	}
}

func TestImpact(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, "renovate-owned", "policy-failure", "no-impact", "already-current")

	v, err := GetImpact(ctx, c, ns("renovate-owned"), adv)
	if err != nil {
		t.Fatal(err)
	}
	if v.Affected != 1 || v.Renovate != 1 || len(v.Apps) != 1 || v.Apps[0].Owner != "renovate" ||
		v.Apps[0].State != v1alpha1.Skipped || len(v.Apps[0].Versions) != 1 {
		t.Errorf("renovate impact = %+v apps %+v", v.ImpactSummary, v.Apps)
	}
	if len(v.ImpactLinks) == 0 {
		t.Error("impact view has no link to TPA")
	}

	v, _ = GetImpact(ctx, c, ns("policy-failure"), adv)
	if v.PolicyFailures != 1 || v.Apps[0].PolicyValid || v.Apps[0].PolicyError != "invalid_schema" || v.State != v1alpha1.Failed {
		t.Errorf("policy-failure impact = %+v apps %+v", v.ImpactSummary, v.Apps)
	}

	v, _ = GetImpact(ctx, c, ns("no-impact"), adv)
	if v.Affected != 0 || len(v.Apps) != 0 || v.Reason != "no_impact" {
		t.Errorf("no-impact = %+v", v.ImpactSummary)
	}

	v, _ = GetImpact(ctx, c, ns("already-current"), adv)
	if v.Apps[0].Outcome != "already_current" {
		t.Errorf("already-current outcome = %q", v.Apps[0].Outcome)
	}

	if _, err := GetImpact(ctx, c, ns("no-impact"), "nope"); err == nil {
		t.Error("missing advisory: want error")
	}
}

func TestApp(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, "full-auto")
	v, err := GetApp(ctx, c, ns("full-auto"), "lw-demo-help-app")
	if err != nil {
		t.Fatal(err)
	}
	if v.Approval != "auto_approve" || v.Health != "Healthy" || len(v.Deployments) != 1 || len(v.Runs) != 1 {
		t.Fatalf("app = %+v", v)
	}
	r := v.Runs[0]
	if r.Change == nil || r.MergedBy == "" || r.Ticket == nil || r.Run.Title != "woodstox-core 6.0.3.rhlw-00001" {
		t.Errorf("app run = %+v", r)
	}
	if v.LastRun == nil || v.LastRun.State != v1alpha1.Succeeded {
		t.Errorf("last run = %+v", v.LastRun)
	}
}

func TestTickets(t *testing.T) {
	rows, err := ListTickets(context.Background(), cluster(t, "full-manual", "renovate-owned"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rows {
		if p.Role != "parent" || p.Run == nil {
			t.Errorf("parent = %+v", p)
		}
		switch p.Namespace {
		case ns("full-manual"):
			if len(p.Children) != 1 || p.Children[0].App != "lw-demo-help-app" || p.Children[0].Run == nil {
				t.Errorf("children = %+v", p.Children)
			}
		case ns("renovate-owned"):
			if len(p.Children) != 0 {
				t.Errorf("renovate run has children %+v", p.Children)
			}
		}
	}
}
