package api

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func testIndex(objs map[string][]client.Object) *index {
	ix := &index{objs: map[string]client.Object{}, byKind: map[string][]client.Object{}}
	for kind, l := range objs {
		for _, o := range l {
			ix.objs[o.GetNamespace()+"/"+kind+"/"+o.GetName()] = o
			ix.byKind[kind] = append(ix.byKind[kind], o)
		}
	}
	return ix
}

func at(min int) *metav1.Time {
	t := metav1.NewTime(time.Date(2026, 12, 9, 10, min, 0, 0, time.UTC))
	return &t
}

// A publication joined by the run of a flow on the version it published; the run's ticket's
// children are the targets, each followed by its app's merge request naming the version.
func TestJoinedCampaigns(t *testing.T) {
	ns := "build-t1"
	om := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: ns} }
	publish := &v1alpha1.Flow{ObjectMeta: om("publish"), Spec: v1alpha1.FlowSpec{Stages: []v1alpha1.FlowStage{{Stage: 1, Startable: true,
		Params: []v1alpha1.FlowParam{{Name: "CVES", From: "advisory"}, {Name: "APPS", From: "impact.apps"}, {Name: "CAMPAIGN", From: "campaign"}}}}}}
	intake := &v1alpha1.Flow{ObjectMeta: om("intake"), Spec: v1alpha1.FlowSpec{Stages: []v1alpha1.FlowStage{{Stage: 1, JoinsOn: "version"}},
		Steps: []v1alpha1.FlowStepDef{{ID: "create-parent", Name: "create-parent", Stage: 1}}}}
	ver := "1.10.0.rhlw-00001"
	pub := &v1alpha1.Run{ObjectMeta: om("publish-abc"), Spec: v1alpha1.RunSpec{Flow: "publish",
		Inputs: map[string]string{"CVES": "CVE-2022-42889", "APPS": "app-a~" + ns + ",app-b~" + ns, "CAMPAIGN": "text4shell"},
		Actor:  &v1alpha1.Actor{Who: "user-t1"}}}
	pub.Status.State, pub.Status.StartedAt, pub.Status.IDs = v1alpha1.Succeeded, at(0), map[string]string{"artifact-version": ver}
	run := &v1alpha1.Run{ObjectMeta: om("lw-intake-x"), Spec: v1alpha1.RunSpec{Flow: "intake", Inputs: map[string]string{"version": ver}}}
	run.Status.State, run.Status.StartedAt = v1alpha1.Succeeded, at(1)
	step := &v1alpha1.StepRun{ObjectMeta: om("lw-intake-x-create-parent"), Spec: v1alpha1.StepRunSpec{Run: run.Name, Step: "create-parent"}}
	step.Status.Outputs = map[string]string{"parent": "INC0001"}
	ticket := func(num, parent, ci string, state v1alpha1.State) *v1alpha1.WorkItem {
		w := &v1alpha1.WorkItem{ObjectMeta: om(num)}
		w.Status.Number, w.Status.Parent, w.Status.Role, w.Status.State = num, parent, "child", state
		if parent == "" {
			w.Status.Role = "parent"
		}
		w.Status.Identifiers = map[string]string{"cmdbCI": ci}
		if state == v1alpha1.Succeeded {
			w.Status.FinishedAt = at(1)
		}
		w.Status.Links = []v1alpha1.Link{{Kind: "incident", URL: "https://snow/#incidents/" + num}}
		return w
	}
	app := func(name string) *v1alpha1.App {
		return &v1alpha1.App{ObjectMeta: om(name), Spec: v1alpha1.AppSpec{GitlabPath: "acme/" + name}}
	}
	change := func(app, iid, state, merge string) *v1alpha1.Change {
		c := &v1alpha1.Change{ObjectMeta: metav1.ObjectMeta{Name: app + "-mr-" + iid, Namespace: ns, Labels: map[string]string{v1alpha1.LabelApp: app}}}
		c.Status.Title, c.Status.MRState, c.Status.StartedAt = "[Lightwell] Update commons-text ("+ver+")", state, at(2)
		c.Status.Identifiers = map[string]string{"iid": iid}
		c.Status.Links = []v1alpha1.Link{{Kind: "mr", URL: "https://gitlab/acme/" + app + "/-/merge_requests/" + iid}}
		if merge != "" {
			c.Status.Merge = &v1alpha1.Merge{Actor: "dev", At: at(5)}
			c.Status.MergeCommit = &v1alpha1.Commit{SHA: merge}
		}
		return c
	}
	check := &v1alpha1.Check{ObjectMeta: om("app-b-check"), Spec: v1alpha1.CheckSpec{Change: "app-b-mr-7", Kind: "prPipeline"}}
	check.Status.State = v1alpha1.Succeeded
	build := &v1alpha1.Build{ObjectMeta: om("app-a-build")}
	build.Status.State, build.Status.Identifiers = v1alpha1.Succeeded, map[string]string{"commitSha": "abcdef1234"}
	deploy := func(app, rev string) *v1alpha1.Deployment {
		d := &v1alpha1.Deployment{ObjectMeta: om(app + "-prod"), Spec: v1alpha1.DeploymentSpec{App: app, Environment: "prod"}}
		d.Status.Identifiers = map[string]string{"revision": rev}
		return d
	}
	ix := testIndex(map[string][]client.Object{
		"Flow": {publish, intake}, "Run": {pub, run}, "StepRun": {step},
		"Deployment": {deploy("app-a", "abcdef1"), deploy("app-b", "0000000")},
		"WorkItem": {ticket("INC0001", "", "", v1alpha1.Running), ticket("INC0002", "INC0001", "app-a", v1alpha1.Succeeded),
			ticket("INC0003", "INC0001", "app-b", v1alpha1.Running)},
		"App":    {app("app-a"), app("app-b")},
		"Change": {change("app-a", "3", "merged", "abcdef1234"), change("app-b", "7", "opened", "")},
		"Check":  {check}, "Build": {build},
	})
	cs := ix.joinedCampaigns()
	if len(cs) != 1 {
		t.Fatalf("campaigns: %d", len(cs))
	}
	c := cs[0]
	if c.Name != "text4shell" || c.Spec["requestedBy"] != "user-t1" || c.Status["phase"] != "Remediating" || c.Status["progress"] != "1/2" {
		t.Fatalf("campaign: %s %v %v", c.Name, c.Spec, c.Status)
	}
	ts := c.Status["targets"].([]dTarget)
	if len(ts) != 2 {
		t.Fatalf("targets: %+v", ts)
	}
	a, b := ts[0], ts[1]
	if a.App != "app-a~"+ns || a.Phase != "patched" || a.Issue.IID != "INC0002" || a.MergeRequest == nil || a.MergeRequest.State != "merged" ||
		a.Build == nil || a.Start == nil {
		t.Fatalf("app-a: %+v", a)
	}
	if b.Phase != "review" || b.MergeRequest.IID != "7" || b.MergeRequest.Checks["MR pipeline"].Status != "success" || b.Next == nil {
		t.Fatalf("app-b: %+v", b)
	}
	if o := ix.campaignOrder(ns); len(o) == 0 || o[0] != "publish" {
		t.Fatalf("order: %v", o)
	}

	// published, the run not there yet: the person's apps, publishing
	ix = testIndex(map[string][]client.Object{"Flow": {publish, intake}, "Run": {pub}})
	cs = ix.joinedCampaigns()
	if len(cs) != 1 || len(cs[0].Status["targets"].([]dTarget)) != 2 || cs[0].Status["targets"].([]dTarget)[0].Phase != "publishing" {
		t.Fatalf("not joined: %+v", cs)
	}
}

// A change's red path: its checks failed, the agent's plan run (naming the merge request) opened an
// issue the merge request is mentioned in, a person commented a command on it, the agent's fix run
// (naming the issue) followed, then the checks of the fix passed.
func TestAdaptOf(t *testing.T) {
	ns := "build-t1"
	om := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Name: name, Namespace: ns} }
	app := &v1alpha1.App{ObjectMeta: om("svc"), Spec: v1alpha1.AppSpec{GitlabPath: "acme/svc"}}
	refs := map[string]string{"project": "bundle.project_path", "change": "bundle.mr_iid", "issue": "bundle.issue_iid", "mode": "mode"}
	flow := &v1alpha1.Flow{ObjectMeta: om("adapt"), Spec: v1alpha1.FlowSpec{Stages: []v1alpha1.FlowStage{{Stage: 1, Refs: refs}}}}
	run := func(name, bundle, mode string, start int, state v1alpha1.State) *v1alpha1.Run {
		r := &v1alpha1.Run{ObjectMeta: om(name), Spec: v1alpha1.RunSpec{Flow: "adapt", Inputs: map[string]string{"bundle": bundle, "mode": mode}}}
		r.Status.StartedAt, r.Status.State = at(start), state
		return r
	}
	plan := run("plan-1", `{"project_path":"acme/svc","mr_iid":2}`, "plan", 5, v1alpha1.Succeeded)
	fix := run("fix-1", `{"project_path":"acme/svc","mr_iid":0,"issue_iid":1}`, "apply", 20, v1alpha1.Succeeded)
	other := run("plan-x", `{"project_path":"acme/other","mr_iid":2}`, "plan", 6, v1alpha1.Succeeded)
	issue := &v1alpha1.WorkItem{ObjectMeta: metav1.ObjectMeta{Name: "svc-issue-1", Namespace: ns, Labels: map[string]string{v1alpha1.LabelApp: "svc"}},
		Spec: v1alpha1.WorkItemSpec{Provider: "gitlab"}}
	issue.Status.Number, issue.Status.Title, issue.Status.StartedAt = "#1", "fix: adapt", at(6)
	issue.Status.Identifiers = map[string]string{"author": "agent-bot"}
	issue.Status.MentionedIn = []string{"!2"}
	issue.Status.Commands = []v1alpha1.Command{{Command: "approve-plan", By: "alice", At: *at(19), URL: "u#note_1"}}
	check := &v1alpha1.Check{ObjectMeta: om("svc-mr-2-pipeline"), Spec: v1alpha1.CheckSpec{Change: "svc-mr-2", Kind: "prPipeline"}}
	check.Status.Runs = []v1alpha1.CheckRun{{Name: "pr-1", State: v1alpha1.Failed, StartedAt: at(3)}, {Name: "pr-2", State: v1alpha1.Succeeded, StartedAt: at(22)}}
	ix := testIndex(map[string][]client.Object{"Flow": {flow}, "Run": {plan, fix, other}, "WorkItem": {issue}})

	a := ix.adaptOf(app, "acme/svc", "2", check)
	if a == nil || a.Failed == nil || a.Failed.Name != "pr-1" {
		t.Fatalf("failed check: %+v", a)
	}
	if a.Plan == nil || a.Plan.Name != "plan-1" || a.Plan.Mode != "plan" {
		t.Fatalf("plan: %+v", a.Plan)
	}
	if a.Issue == nil || a.Issue.IID != "#1" || a.Issue.Author != "agent-bot" {
		t.Fatalf("issue: %+v", a.Issue)
	}
	if a.Approval == nil || a.Approval.Command != "/approve-plan" || a.Approval.By != "alice" {
		t.Fatalf("approval: %+v", a.Approval)
	}
	if len(a.Fixes) != 1 || a.Fixes[0].Name != "fix-1" {
		t.Fatalf("fixes: %+v", a.Fixes)
	}
	if a.Checks == nil || a.Checks.Name != "pr-2" || a.Checks.State != "Succeeded" {
		t.Fatalf("checks of the fix: %+v", a.Checks)
	}
	// a change whose checks never failed and that no agent touched has no red path
	if got := ix.adaptOf(app, "acme/svc", "3", nil); got != nil {
		t.Fatalf("green change: %+v", got)
	}
}

// A merged change on its way to PROD: the build runs (current), then Argo CD deploys the commit the
// build promoted (deployment current, the Argo CD app shown), then PROD runs it (released).
func TestChainDelivery(t *testing.T) {
	ns := "build-t1"
	app := &v1alpha1.App{ObjectMeta: metav1.ObjectMeta{Name: "svc", Namespace: ns}, Spec: v1alpha1.AppSpec{GitlabPath: "acme/svc"}}
	ch := &v1alpha1.Change{ObjectMeta: metav1.ObjectMeta{Name: "svc-mr-1", Namespace: ns, Labels: map[string]string{v1alpha1.LabelApp: "svc"}}}
	ch.Status.MRState, ch.Status.StartedAt = "merged", at(1)
	ch.Status.Identifiers = map[string]string{"iid": "1"}
	ch.Status.MergeCommit = &v1alpha1.Commit{SHA: "abcdef1234", At: *at(5)}
	build := &v1alpha1.Build{ObjectMeta: metav1.ObjectMeta{Name: "svc-build", Namespace: ns}}
	build.Status.Identifiers = map[string]string{"commitSha": "abcdef1234"}
	dep := &v1alpha1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "svc-prod", Namespace: ns}, Spec: v1alpha1.DeploymentSpec{App: "svc", Environment: "prod"}}
	dep.Status.Links = []v1alpha1.Link{{Kind: "argoApp", URL: "https://argo/app"}, {Kind: "deployRepo", URL: "https://gitlab/deploy", Label: "deploy"}}
	dep.Status.History = []v1alpha1.Rollout{{Revision: "0000000", At: *at(0)}}
	chainOf := func() *dChain {
		ix := testIndex(map[string][]client.Object{"App": {app}, "Change": {ch}, "Build": {build}, "Deployment": {dep}})
		rels := ix.releases(app)
		return ix.chain(app, &rels[0])
	}
	stepOf := func(c *dChain, key string) dStep {
		for _, s := range c.Steps {
			if s.Key == key {
				return s
			}
		}
		t.Fatalf("no step %s in %+v", key, c.Steps)
		return dStep{}
	}

	c := chainOf() // building
	if s := stepOf(c, "build"); s.State != "current" || s.Doing == "" {
		t.Fatalf("building: %+v", s)
	}
	if s := stepOf(c, "deployment:prod"); s.State != "next" || len(c.Deployments) != 0 {
		t.Fatalf("building, prod: %+v %+v", s, c.Deployments)
	}

	build.Status.BuildState = "Succeeded" // built and promoted, Argo CD deploying
	c = chainOf()
	if s := stepOf(c, "build"); s.State != "done" {
		t.Fatalf("built: %+v", s)
	}
	if s := stepOf(c, "deployment:prod"); s.State != "current" || s.Doing == "" {
		t.Fatalf("deploying: %+v", s)
	}
	if len(c.Deployments) != 1 || c.Deployments[0].ArgoURL != "https://argo/app" || c.Deployments[0].At != "" ||
		c.Status.Text != "deploying to PROD" {
		t.Fatalf("deploying: %+v %+v", c.Deployments, c.Status)
	}

	dep.Status.History = append(dep.Status.History, v1alpha1.Rollout{Revision: "abcdef1", At: *at(9)}) // PROD runs it
	c = chainOf()
	if s := stepOf(c, "deployment:prod"); s.State != "done" || c.Deployments[0].At == "" || c.Status.Label != "released" {
		t.Fatalf("released: %+v %+v %+v", s, c.Deployments, c.Status)
	}
}
