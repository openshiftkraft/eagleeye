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
