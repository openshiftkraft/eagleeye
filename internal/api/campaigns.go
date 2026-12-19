package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// A campaign flow is a startable flow with params filled from an advisory and an app (annotation
// eagleeye.io/params, FlowParam.From). Each of its runs is one app's remediation; runs started
// together share the campaign param (From "campaign").

// campaignFlow returns the flow (and its startable stage) a campaign starts, if one is defined.
func (ix *index) campaignFlow() (*v1alpha1.Flow, *v1alpha1.FlowStage) {
	flows := all[*v1alpha1.Flow](ix, "Flow")
	slices.SortFunc(flows, func(a, b *v1alpha1.Flow) int { return strings.Compare(a.Namespace+a.Name, b.Namespace+b.Name) })
	for _, f := range flows {
		for i := range f.Spec.Stages {
			st := &f.Spec.Stages[i]
			if st.Startable && paramFrom(st, "advisory") != "" && paramFrom(st, "app.project") != "" {
				return f, st
			}
		}
	}
	return nil, nil
}

// startFlow returns the startable flow a campaign on the apps of namespace ns starts ("" any): one
// with params from an advisory, per app (a param from app.project) or once for all its apps.
func (ix *index) startFlow(ns string) (*v1alpha1.Flow, *v1alpha1.FlowStage) {
	flows := all[*v1alpha1.Flow](ix, "Flow")
	slices.SortFunc(flows, func(a, b *v1alpha1.Flow) int { return strings.Compare(a.Namespace+a.Name, b.Namespace+b.Name) })
	for _, f := range flows {
		if ns != "" && f.Namespace != ns {
			continue
		}
		for i := range f.Spec.Stages {
			st := &f.Spec.Stages[i]
			if st.Startable && (paramFrom(st, "advisory") != "" || paramFrom(st, "advisory.package") != "") {
				return f, st
			}
		}
	}
	return nil, nil
}

// paramFrom is the name of the stage's param EagleEye fills from what ("" when none).
func paramFrom(st *v1alpha1.FlowStage, what string) string {
	for _, p := range st.Params {
		if p.From == what {
			return p.Name
		}
	}
	return ""
}

// flowCampaigns lists the campaigns run by the campaign flow: one per campaign param value.
func (ix *index) flowCampaigns() []dCampaign {
	f, st := ix.campaignFlow()
	if f == nil {
		return nil
	}
	campaignParam, projectParam, cvesParam := paramFrom(st, "campaign"), paramFrom(st, "app.project"), paramFrom(st, "advisory")
	byName := map[string]*dCampaign{}
	var order []string
	for _, r := range all[*v1alpha1.Run](ix, "Run") {
		if r.Namespace != f.Namespace || r.Spec.Flow != f.Name {
			continue
		}
		name := r.Spec.Inputs[campaignParam]
		if name == "" {
			name = r.Name
		}
		c := byName[name]
		if c == nil {
			advs := []string{}
			for _, id := range strings.Split(r.Spec.Inputs[cvesParam], ",") {
				if id = strings.TrimSpace(id); id != "" {
					advs = append(advs, strings.ToLower(id))
				}
			}
			requested := ""
			if r.Spec.Actor != nil {
				requested = r.Spec.Actor.Who
			}
			c = &dCampaign{Name: name, Created: ts(r.Status.StartedAt),
				Spec:   map[string]any{"advisories": advs, "targets": []map[string]string{}, "requestedBy": requested, "stepMode": false},
				Status: map[string]any{"targets": []dTarget{}}}
			byName[name] = c
			order = append(order, name)
		}
		t := ix.flowTarget(f, r, r.Spec.Inputs[projectParam])
		c.Spec["targets"] = append(c.Spec["targets"].([]map[string]string), map[string]string{"app": t.App})
		c.Status["targets"] = append(c.Status["targets"].([]dTarget), t)
	}
	var out []dCampaign
	for _, n := range order {
		c := byName[n]
		targets := c.Status["targets"].([]dTarget)
		// the prototype's campaign phases (the page follows active ones closely)
		patched, total, phase := 0, 0, "Completed"
		for _, t := range targets {
			for _, e := range t.Environments {
				total++
				if e.State == "patched" {
					patched++
				}
			}
			switch {
			case t.Phase == "failed":
				phase = "Failed"
			case t.Phase != "patched" && phase != "Failed":
				phase = "Remediating"
			}
		}
		c.Status["phase"], c.Status["progress"] = phase, fmt.Sprintf("%d/%d", patched, total)
		out = append(out, *c)
	}
	return out
}

// flowTarget is one app's remediation, read from its run's steps: the plan issue, the approval
// (and where it was given), the change, its checks, the merge, then the app's delivery.
func (ix *index) flowTarget(f *v1alpha1.Flow, r *v1alpha1.Run, project string) dTarget {
	t := dTarget{App: project, Project: project, Patch: []dPatch{}, Environments: []dTargetEnv{}}
	var app *v1alpha1.App
	for _, a := range all[*v1alpha1.App](ix, "App") {
		if strings.EqualFold(a.Spec.GitlabPath, project) {
			app, t.App = a, appKey(a.Namespace, a.Name)
		}
	}
	defs := map[string]v1alpha1.FlowStepDef{}
	for _, d := range f.Spec.Steps {
		defs[d.ID] = d
	}
	steps := map[string]*v1alpha1.StepRun{}
	var children []*v1alpha1.StepRun
	for _, s := range all[*v1alpha1.StepRun](ix, "StepRun") {
		switch {
		case s.Spec.Parent != nil:
			children = append(children, s)
		case s.Namespace == r.Namespace && (s.Spec.Run == r.Name || s.Labels[v1alpha1.LabelRun] == r.Name):
			steps[s.Spec.Step] = s
		}
	}
	record := func(role string) (*v1alpha1.StepRun, *v1alpha1.Record) {
		for _, d := range f.Spec.Steps {
			if s := steps[d.ID]; s != nil {
				for i := range s.Status.Records {
					if s.Status.Records[i].Role == role {
						return s, &s.Status.Records[i]
					}
				}
			}
		}
		return nil, nil
	}
	job := func(s *v1alpha1.StepRun) string {
		if s == nil || s.Spec.Conductor == nil {
			return ""
		}
		if i := strings.Index(s.Spec.Conductor.URL, "/k8s/"); i >= 0 {
			return s.Spec.Conductor.URL[i:] // a console path opens in place
		}
		return s.Spec.Conductor.URL
	}
	var jobs []map[string]string
	if s, rec := record("ticket"); rec != nil {
		t.Issue = &dRef{IID: rec.IDs["issue"], URL: rec.URL}
		plan := map[string]any{"issue": map[string]any{"iid": rec.IDs["issue"], "url": rec.URL}, "job": job(s)}
		var res map[string]any
		if json.Unmarshal([]byte(s.Status.Outputs["RESULT"]), &res) == nil {
			plan["fix"], plan["summary"] = res["fix"], res["summary"]
		}
		t.Plan = plan
		jobs = append(jobs, map[string]string{"phase": "plan", "name": job(s)})
	}
	// the approval: a step delegated to another tool, decided by a person there
	for _, d := range f.Spec.Steps {
		s := steps[d.ID]
		// the approval: delegated, and making nothing of its own (the agent's steps make the issue, the MR)
		if d.Delegates == nil || d.Role != "" || s == nil || s.Spec.Conductor == nil {
			continue
		}
		where := map[string]string{"ao": "Ansible Orchestrator"}[d.Delegates.Tool]
		if where == "" {
			where = d.Delegates.Tool
		}
		for _, ch := range children {
			if ch.Spec.Parent.Conductor+":"+ch.Spec.Parent.Ref != s.Spec.Conductor.Kind+":"+s.Spec.Conductor.Ref {
				continue
			}
			url := ""
			if ch.Spec.Conductor != nil {
				url = ch.Spec.Conductor.URL
			}
			for _, rec := range ch.Status.Records {
				if rec.Role == "approval" && rec.Actor != nil {
					t.Approval = map[string]any{"by": rec.Actor.Who, "at": ts(ch.Status.FinishedAt), "where": where, "url": url,
						"comment": rec.Title}
				}
			}
			if t.Approval == nil && ch.Status.State == v1alpha1.Waiting {
				t.Approval = map[string]any{"waiting": true, "where": where, "url": url}
			}
		}
	}
	var change *v1alpha1.Change
	if s, rec := record("change"); rec != nil {
		t.Branch = rec.IDs["branch"]
		jobs = append(jobs, map[string]string{"phase": "code", "name": job(s)})
		mr := &dTargetMR{IID: rec.IDs["mr"], URL: rec.URL, Title: rec.Title, State: "opened", Checks: map[string]dCheck{}, Labels: []string{}}
		if app != nil {
			if ch, ok := get[*v1alpha1.Change](ix, app.Namespace, "Change/"+app.Name+"-mr-"+rec.IDs["mr"]); ok {
				change = ch
				mr.Title, mr.State = ch.Status.Title, ch.Status.MRState
				if m := ch.Status.Merge; m != nil {
					mr.MergedBy, mr.MergedAt = mergerOf(m), ts(m.At)
				}
				if mc := ch.Status.MergeCommit; mc != nil {
					mr.MergeCommit = mc.SHA
				}
				if l := ch.Status.Identifiers["labels"]; l != "" {
					mr.Labels = strings.Split(l, ",")
				}
				for _, chk := range all[*v1alpha1.Check](ix, "Check") {
					if chk.Namespace == app.Namespace && chk.Spec.Change == ch.Name {
						mr.Checks[checkName(chk.Spec.Kind)] = dCheck{Status: checkStatus(chk.Status.State), Description: chk.Status.Summary,
							URL: firstURL(chk.Status.Links)}
					}
				}
			}
		}
		t.MergeRequest = mr
	}
	// checks the flow runs itself (a step leaving a "summary": cve-verify)
	for _, d := range f.Spec.Steps {
		if s := steps[d.ID]; s != nil && s.Status.Outputs["summary"] != "" && t.MergeRequest != nil {
			t.MergeRequest.Checks[d.Name] = dCheck{Status: checkStatus(s.Status.State), Description: s.Status.Outputs["summary"], URL: job(s)}
			if s.Status.Outputs["VERDICT"] == "failed" {
				t.MergeRequest.Checks[d.Name] = dCheck{Status: "failed", Description: s.Status.Outputs["summary"], URL: job(s)}
			}
		}
	}
	t.Phase, t.Message = flowPhase(f, steps, change)
	built := false // the merge commit's build succeeded: the environments come next
	if app != nil && change != nil && change.Status.MergeCommit != nil {
		b, ok := ix.buildOf(app.Namespace, change.Status.MergeCommit.SHA)
		next := map[string]any{"env": "", "kind": "build"}
		if ok {
			u := linkOf(b.Status.Links, "pipelineRun")
			t.Build = map[string]any{"name": lastSegment(u), "status": b.Status.BuildState, "url": u, "start": ts(b.Status.StartedAt)}
			next["url"] = u
			built = b.Status.State == v1alpha1.Succeeded
		}
		if !built {
			t.Next = next
		}
	}
	if app != nil {
		patched, total := ix.targetEnvironments(&t, app, r.Spec.Inputs)
		if t.Phase == "delivering" && total > 0 && patched == total {
			t.Phase = "patched"
		}
	}
	if len(jobs) > 0 {
		t.Jobs = jobs
	}
	return t
}

func badRequest(format string, args ...any) error {
	return apierrors.NewBadRequest(fmt.Sprintf(format, args...))
}

func checkStatus(s v1alpha1.State) string {
	switch s {
	case v1alpha1.Succeeded:
		return "success"
	case v1alpha1.Failed:
		return "failed"
	}
	return "running"
}

// flowPhase is the prototype's target phase, from the run's steps in order: the first step not
// done says where the remediation is (by its role: plan, the delegated approval, the change, the
// checks, the merge).
func flowPhase(f *v1alpha1.Flow, steps map[string]*v1alpha1.StepRun, change *v1alpha1.Change) (string, string) {
	for _, d := range f.Spec.Steps {
		s := steps[d.ID]
		state := v1alpha1.Pending
		if s != nil {
			state = s.Status.State
		}
		if state == v1alpha1.Succeeded {
			continue
		}
		if state == v1alpha1.Failed {
			reason := ""
			if s != nil {
				reason = s.Status.Reason
			}
			return "failed", d.Name + ": " + reason
		}
		if state == v1alpha1.Skipped {
			return "needs-person", d.Name + " did not run: a check failed"
		}
		switch {
		case d.Role == "ticket":
			return "planning", ""
		case d.Role == "change":
			return "coding", ""
		case d.Role == "merge":
			return "review", ""
		case d.Delegates != nil: // a step another tool runs that makes nothing: the approval
			return "plan-review", ""
		}
		return "checks", ""
	}
	if change != nil && change.Status.MRState == "merged" {
		return "delivering", ""
	}
	return "delivering", ""
}

// targetEnvironments fills what each environment runs of the advisory's package, from the image
// SBOMs, and the next step of the delivery. It returns how many run a fixed version.
func (ix *index) targetEnvironments(t *dTarget, app *v1alpha1.App, inputs map[string]string) (patched, total int) {
	var adv *v1alpha1.Advisory
	for _, a := range all[*v1alpha1.Advisory](ix, "Advisory") {
		if t.MergeRequest != nil || adv == nil {
			for _, id := range strings.Split(inputs["CVES"], ",") {
				if strings.EqualFold(strings.TrimSpace(id), a.Status.CVE) {
					adv = a
				}
			}
		}
	}
	pubs := ix.publications()
	for _, d := range ix.deploymentsOf(app.Namespace, app.Name) {
		total++
		e := dTargetEnv{Name: d.Spec.Environment, Namespace: envNamespace(d), State: "unknown", Versions: []string{},
			Release: d.Status.Identifiers["revision"]}
		if len(d.Status.History) > 0 {
			e.Release = d.Status.History[0].Revision
		}
		if adv != nil {
			if s, ver := ix.sbomVersion(d.Namespace, d.Status.Image, adv.Status.Package); s != nil && ver != "" {
				e.Versions, e.State = append(e.Versions, ver), "vulnerable"
				if vulnerable, _ := affected(adv, ver); !vulnerable || isPublished(pubs, d.Namespace, adv.Status.Package, ver) {
					e.State = "patched"
					patched++
				}
			}
		}
		t.Environments = append(t.Environments, e)
		if t.Next == nil && e.State != "patched" && t.MergeRequest != nil && t.MergeRequest.State == "merged" { // built (else Next is the build)
			next := map[string]any{"env": e.Name, "kind": "promote"}
			if p := ix.pending(app.Namespace, app.Name, e.Name); p != nil {
				next["url"], next["iid"] = p.MR.URL, p.MR.IID
				if !p.AutoMerge { // only a promotion the tool does not merge waits for a person
					next["kind"] = "merge"
				}
			}
			t.Next = next
		}
	}
	return patched, total
}

// versionBelow compares dotted versions numerically (4.22.1 < 4.22.3).
func versionBelow(v, fixed string) bool {
	num := func(s string) []int {
		var out []int
		for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
			n := 0
			fmt.Sscan(p, &n)
			out = append(out, n)
		}
		return out
	}
	a, b := num(v), num(fixed)
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// ---------------------------------------------------------------- start

type startCampaignRequest struct {
	Advisories []string `json:"advisories"`
	Targets    []string `json:"targets"`
	StepMode   bool     `json:"stepMode"`
}

// StartCampaign starts the campaign flow for each target app, as the caller (w acts with the
// caller's identity: RBAC decides who may start what): one PipelineRun per app, the params filled
// from the advisories and the app as the flow declares.
func StartCampaign(ctx context.Context, rd client.Reader, w client.Client, req startCampaignRequest) (map[string]any, error) {
	ix, err := load(ctx, rd, "")
	if err != nil {
		return nil, err
	}
	if len(req.Advisories) == 0 || len(req.Targets) == 0 {
		return nil, badRequest("advisories and targets are required")
	}
	first, err := ix.appOf(req.Targets[0])
	if err != nil {
		return nil, err
	}
	// the flow of the apps' namespace (a tenant's), else any
	f, st := ix.startFlow(first.Namespace)
	if f == nil {
		f, st = ix.startFlow("")
	}
	if f == nil {
		return nil, badRequest("no campaign flow: a startable flow with params from an advisory (eagleeye.io/params)")
	}
	var advs []*v1alpha1.Advisory
	for _, name := range req.Advisories {
		for _, a := range all[*v1alpha1.Advisory](ix, "Advisory") {
			if a.Name == name {
				advs = append(advs, a)
				break
			}
		}
	}
	if len(advs) == 0 {
		return nil, badRequest("no such advisory: %v", req.Advisories)
	}
	cve, err := DashboardCVE(ctx, rd)
	if err != nil {
		return nil, err
	}
	user := whoAmI(ctx, w)
	var ids []string
	for _, a := range advs {
		ids = append(ids, a.Status.CVE)
	}
	campaign := strings.ToLower(ids[0]) + "-" + strings.ToLower(fmt.Sprintf("%x", time.Now().Unix()))
	start := func(values map[string]string) error {
		var params []any
		for _, p := range st.Params {
			if v, ok := values[p.From]; ok && p.From != "" {
				params = append(params, map[string]any{"name": p.Name, "value": v})
			}
		}
		pr := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "tekton.dev/v1", "kind": "PipelineRun",
			"metadata": map[string]any{"generateName": st.Pipeline + "-", "namespace": f.Namespace,
				"labels":      map[string]any{v1alpha1.LabelFlow: f.Name, "eagleeye.io/started-by": labelValue(user), "eagleeye.io/campaign": campaign},
				"annotations": map[string]any{"eagleeye.io/actor": user}},
			"spec": map[string]any{"pipelineRef": map[string]any{"name": st.Pipeline}, "params": params,
				// people take their time: the run waits for them (plan approval, merge)
				"timeouts": map[string]any{"pipeline": "168h0m0s"}},
		}}
		return w.Create(ctx, pr)
	}
	if paramFrom(st, "app.project") == "" {
		// once for all the apps: one run per package and version they run (a fix is built per version
		// of one package), remediating the selected advisories on that package
		type fix struct {
			adv        *v1alpha1.Advisory
			version    string
			cves, apps []string
		}
		var fixes []*fix
		for _, adv := range advs {
			for _, key := range req.Targets {
				for _, row := range impactOf(cve, []string{adv.Name}, key) {
					r, _ := row.(dImpactRow)
					if r.Version == "" || r.State != "vulnerable" {
						continue
					}
					i := slices.IndexFunc(fixes, func(f *fix) bool { return f.adv.Status.Package == adv.Status.Package && f.version == r.Version })
					if i < 0 {
						fixes, i = append(fixes, &fix{adv: adv, version: r.Version}), len(fixes)
					}
					f := fixes[i]
					if !slices.Contains(f.cves, adv.Status.CVE) {
						f.cves = append(f.cves, adv.Status.CVE)
					}
					if !slices.Contains(f.apps, key) {
						f.apps = append(f.apps, key)
					}
				}
			}
		}
		if len(fixes) == 0 {
			return nil, badRequest("the selected apps run no vulnerable version of %s", advs[0].Status.Package)
		}
		for _, f := range fixes {
			for _, key := range f.apps {
				if err := ix.runningFor(cve, f.adv.Status.Package, key); err != nil {
					return nil, err
				}
			}
		}
		for _, f := range fixes {
			_, fixed := affected(f.adv, f.version) // on the release line the apps run
			values := map[string]string{"advisory": strings.Join(f.cves, ","), "advisory.package": f.adv.Status.Package,
				"advisory.fixed": fixed, "impact.version": f.version, "impact.apps": strings.Join(f.apps, ","),
				"campaign": campaign}
			if err := start(values); err != nil {
				return nil, err
			}
		}
		return map[string]any{"name": campaign, "requestedBy": user, "order": ix.campaignOrder(first.Namespace)}, nil
	}
	for _, key := range req.Targets {
		if err := ix.runningFor(cve, advs[0].Status.Package, key); err != nil {
			return nil, err
		}
	}
	for _, key := range req.Targets {
		app, err := ix.appOf(key)
		if err != nil {
			return nil, err
		}
		inputs := map[string]any{"advisories.json": map[string]any{"advisories": advisoryInputs(advs)},
			"impact.json": map[string]any{"impact": impactOf(cve, req.Advisories, key)},
			"app.json":    map[string]any{"app": app.Name, "gitlabProject": app.Spec.GitlabPath, "environments": envsOf(ix, app)}}
		raw, _ := json.Marshal(inputs)
		values := map[string]string{"advisory": strings.Join(ids, ","), "advisory.package": advs[0].Status.Package,
			"advisory.fixed": advs[0].Status.FixedVersion, "app.project": app.Spec.GitlabPath, "app.name": app.Name,
			"campaign": campaign, "campaign.inputs": string(raw)}
		if err := start(values); err != nil {
			return nil, err
		}
	}
	return map[string]any{"name": campaign, "requestedBy": user, "order": ix.campaignOrder(first.Namespace)}, nil
}

// finished are the target phases of a remediation that is over: another campaign may start.
var finished = []string{"patched", "failed", "superseded", "skipped"}

// runningFor refuses a second campaign on an app's package: the campaign already remediating pkg
// on app (a target not finished, for an advisory on pkg) is named, with its state.
func (ix *index) runningFor(v *dCveView, pkg, app string) error {
	packages := map[string]string{}
	for _, a := range all[*v1alpha1.Advisory](ix, "Advisory") {
		packages[strings.ToLower(a.Status.CVE)] = a.Status.Package
	}
	for _, c := range v.Campaigns {
		advs, _ := c.Spec["advisories"].([]string)
		if !slices.ContainsFunc(advs, func(id string) bool { return packages[strings.ToLower(id)] == pkg }) {
			continue
		}
		targets, _ := c.Status["targets"].([]dTarget)
		for _, t := range targets {
			if t.App == app && !slices.Contains(finished, t.Phase) {
				return conflict("%s already has a campaign remediating %s: %s", appName(app), packageName(pkg), c.Name)
			}
		}
	}
	return nil
}

func conflict(format string, args ...any) error {
	return &apierrors.StatusError{ErrStatus: metav1.Status{Status: metav1.StatusFailure, Code: http.StatusConflict,
		Reason: metav1.StatusReasonConflict, Message: fmt.Sprintf(format, args...)}}
}

// appName is an app key's name (app~namespace).
func appName(key string) string {
	n, _, _ := strings.Cut(key, "~")
	return n
}

// packageName is a package URL's name, for people (pkg:maven/com.h2database/h2 -> com.h2database/h2).
func packageName(purl string) string {
	if rest, ok := strings.CutPrefix(purl, "pkg:"); ok {
		if _, name, ok := strings.Cut(rest, "/"); ok {
			name, _, _ = strings.Cut(name, "@")
			return name
		}
	}
	return purl
}

func advisoryInputs(advs []*v1alpha1.Advisory) []map[string]any {
	var out []map[string]any
	for _, a := range advs {
		out = append(out, map[string]any{"id": a.Status.CVE, "summary": a.Status.Summary, "severity": a.Status.Severity,
			"package": a.Status.Package, "vulnerable": a.Status.VulnerableVersion, "fixed": a.Status.UpstreamFixed})
	}
	return out
}

func impactOf(v *dCveView, advisories []string, app string) []any {
	var out []any
	for _, a := range v.Advisories {
		if !slices.Contains(advisories, a.Name) {
			continue
		}
		for _, row := range a.Impact {
			if row.App == app {
				out = append(out, row)
			}
		}
	}
	return out
}

func envsOf(ix *index, a *v1alpha1.App) []map[string]string {
	var out []map[string]string
	for _, d := range ix.deploymentsOf(a.Namespace, a.Name) {
		out = append(out, map[string]string{"name": d.Spec.Environment, "namespace": envNamespace(d)})
	}
	return out
}

// whoAmI is the caller's user name (SelfSubjectReview), "" when unknown.
func whoAmI(ctx context.Context, c client.Client) string {
	r := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "SelfSubjectReview"}}
	if err := c.Create(ctx, r); err != nil {
		return ""
	}
	u, _, _ := unstructured.NestedString(r.Object, "status", "userInfo", "username")
	return u
}

// labelValue makes a user name usable as a label value.
func labelValue(s string) string {
	out := []rune{}
	for _, r := range s {
		if r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			out = append(out, r)
		} else {
			out = append(out, '_')
		}
	}
	return strings.Trim(string(out), "-_.")[:min(63, len(strings.Trim(string(out), "-_.")))]
}

// HiddenAnnotation on a Run removes the campaigns it belongs to from the CVE view.
const HiddenAnnotation = "eagleeye.io/hidden"

// HideCampaign removes a campaign from the view, as the caller: the run it is read from (the
// conductor's, or the start's while the conductor has not picked it up) is annotated hidden.
// Nothing is deleted: runs are what the tools report (AO, Tekton), they would come back.
func HideCampaign(ctx context.Context, rd client.Reader, w client.Client, ns, run string) error {
	v, err := DashboardCVE(ctx, rd)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(v.Campaigns, func(c dCampaign) bool {
		runs, _ := c.Status["runs"].([]string)
		return len(runs) > 0 && runs[0] == ns+"/"+run
	}) {
		return badRequest("no campaign read from run %s/%s", ns, run)
	}
	r := &unstructured.Unstructured{}
	r.SetAPIVersion(v1alpha1.GroupVersion.String())
	r.SetKind("Run")
	r.SetNamespace(ns)
	r.SetName(run)
	return w.Patch(ctx, r, client.RawPatch(types.MergePatchType,
		[]byte(`{"metadata":{"annotations":{"`+HiddenAnnotation+`":"true"}}}`)))
}
