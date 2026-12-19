package api

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Campaigns started by a publication (the startable flow of a namespace) and carried on by a flow
// that joins it (its first stage's eagleeye.io/joins-on input, an id the publication recorded): one
// campaign per joined run. Its targets are the child tickets of the ticket that run opened (a step
// output naming a parent WorkItem), one per app (the child's configuration item). Each target's
// change is the app's merge request naming the joined id (a dependency update's title carries the
// new version), then its checks, merge, build and deployment; the target is done when its ticket is.

// campaignSteps are the steps of a joined campaign, in order (the console's step keys; the console
// shows only these). The merge is the approval: no separate approval step.
var campaignSteps = []string{"publish", "prepare", "change", "checks", "merge", "build", "deploy"}

// adaptSteps are a change's steps when its checks failed: the agent's plan, its approval on the
// plan issue, the agent's fix and the checks of the fix come before the merge.
var adaptSteps = []string{"publish", "prepare", "change", "checks", "plan", "approval", "fix", "rechecks", "merge", "build", "deploy"}

// joinedFlow: a flow of the namespace joining the startable flow sf (nil when there is none).
func (ix *index) joinedFlow(ns string, sf *v1alpha1.Flow) *v1alpha1.Flow {
	flows := all[*v1alpha1.Flow](ix, "Flow")
	slices.SortFunc(flows, func(a, b *v1alpha1.Flow) int { return strings.Compare(a.Name, b.Name) })
	for _, f := range flows {
		if f.Namespace == ns && f != sf && len(f.Spec.Stages) > 0 && f.Spec.Stages[0].JoinsOn != "" {
			return f
		}
	}
	return nil
}

func (ix *index) joinedCampaigns() []dCampaign {
	var out []dCampaign
	runs := all[*v1alpha1.Run](ix, "Run")
	slices.SortFunc(runs, func(a, b *v1alpha1.Run) int { return strings.Compare(ts(b.Status.StartedAt), ts(a.Status.StartedAt)) })
	seen := map[string]bool{}
	for _, sfAny := range all[*v1alpha1.Flow](ix, "Flow") {
		ns := sfAny.Namespace
		if seen[ns] {
			continue
		}
		seen[ns] = true
		sf, sst := ix.startFlow(ns)
		if sf == nil || sf.Namespace != ns {
			continue
		}
		f := ix.joinedFlow(ns, sf)
		if f == nil {
			continue
		}
		joinsOn := f.Spec.Stages[0].JoinsOn
		joined := map[string]bool{}
		for _, r := range runs {
			if r.Namespace != ns || r.Spec.Flow != f.Name {
				continue
			}
			v := r.Spec.Inputs[joinsOn]
			if v == "" {
				continue
			}
			// the latest publication before it (a version published again joins its own run)
			var start *v1alpha1.Run
			for _, s := range runs {
				if s.Namespace == ns && s.Spec.Flow == sf.Name && hasID(s, v) && ts(s.Status.StartedAt) <= ts(r.Status.StartedAt) {
					joined[s.Name], start = true, s
					break
				}
			}
			if start == nil { // the publication still runs: its version is recorded when it ends
				if start = publishing(runs, joined, r, sf.Name, sst, &f.Spec.Stages[0]); start != nil {
					joined[start.Name] = true
				}
			}
			out = append(out, ix.joinedCampaign(f, r, v, start, sst))
		}
		// published, not yet joined (or failed before)
		for _, s := range runs {
			if s.Namespace != ns || s.Spec.Flow != sf.Name || joined[s.Name] {
				continue
			}
			phase, ph := "Remediating", "publishing"
			if s.Status.State == v1alpha1.Failed {
				phase, ph = "Failed", "failed"
			}
			c := dCampaign{Name: s.Name, Created: ts(s.Status.StartedAt),
				Spec: map[string]any{"advisories": advisoriesOf(s, sst), "targets": []map[string]string{}, "requestedBy": "", "stepMode": false},
				Status: map[string]any{"phase": phase, "progress": "0/0", "message": s.Status.Reason,
					"link": flowRunPath(ns, sf.Name, s.Name), "runs": []string{ns + "/" + s.Name}}}
			startedBy(&c, s, sst)
			targets := ix.startTargets(s, sst, ph)
			for i := range targets {
				targets[i].Start = c.Status["start"].(map[string]any)
				if phase == "Failed" {
					targets[i].Message = "Publish: " + s.Status.Reason
				}
			}
			c.Status["targets"] = targets
			out = append(out, c)
		}
	}
	return mergeCampaigns(out)
}

// publishing is the publication, still running, that run r joins (by its stage jst): the one of the
// same package (its param from advisory.package), of the version r's is built on when several run.
func publishing(runs []*v1alpha1.Run, joined map[string]bool, r *v1alpha1.Run, flow string, sst, jst *v1alpha1.FlowStage) *v1alpha1.Run {
	pkg := joinedPackage(r, jst)
	var out *v1alpha1.Run
	for _, s := range runs {
		if pkg == "" || s.Namespace != r.Namespace || s.Spec.Flow != flow || joined[s.Name] ||
			(s.Status.State != v1alpha1.Running && s.Status.State != v1alpha1.Pending) || ts(s.Status.StartedAt) > ts(r.Status.StartedAt) ||
			purlPath(s.Spec.Inputs[paramFrom(sst, "advisory.package")]) != pkg {
			continue
		}
		if base := s.Spec.Inputs[paramFrom(sst, "impact.version")]; base != "" && strings.HasPrefix(r.Spec.Inputs[jst.JoinsOn], base) {
			return s
		}
		if out == nil {
			out = s
		}
	}
	return out
}

// mergeCampaigns: one campaign per name and namespace. A campaign whose apps run different
// versions of the package is several publications (one per version), each joined by its own run;
// people started one campaign. Its targets keep their own runs and links.
func mergeCampaigns(cs []dCampaign) []dCampaign {
	var out []dCampaign
	at := map[string]int{}
	for _, c := range cs {
		runs, _ := c.Status["runs"].([]string)
		ns := ""
		if len(runs) > 0 {
			ns, _, _ = strings.Cut(runs[0], "/")
		}
		k := ns + "/" + c.Name
		i, ok := at[k]
		if !ok {
			at[k] = len(out)
			out = append(out, c)
			continue
		}
		m := &out[i]
		mt, _ := m.Status["targets"].([]dTarget)
		ct, _ := c.Status["targets"].([]dTarget)
		m.Status["targets"] = append(mt, ct...)
		st, _ := m.Spec["targets"].([]map[string]string)
		cst, _ := c.Spec["targets"].([]map[string]string)
		m.Spec["targets"] = append(st, cst...)
		mr, _ := m.Status["runs"].([]string)
		m.Status["runs"] = append(mr, runs...)
		if c.Created < m.Created {
			m.Created = c.Created
		}
		rank := map[any]int{"Failed": 3, "Remediating": 2, "Superseded": 1}
		if rank[c.Status["phase"]] > rank[m.Status["phase"]] {
			m.Status["phase"] = c.Status["phase"]
		}
		if msg, _ := c.Status["message"].(string); msg != "" {
			m.Status["message"] = msg
		}
		done, all := 0, 0
		for _, t := range m.Status["targets"].([]dTarget) {
			all++
			if t.Phase == "patched" {
				done++
			}
		}
		m.Status["progress"] = fmt.Sprintf("%d/%d", done, all)
	}
	return out
}

// joinedCampaign is one run of the joined flow f (joined on id v), started by start (may be nil).
func (ix *index) joinedCampaign(f *v1alpha1.Flow, r *v1alpha1.Run, v string, start *v1alpha1.Run, sst *v1alpha1.FlowStage) dCampaign {
	who := ""
	if r.Spec.Actor != nil {
		who = r.Spec.Actor.Who
	}
	c := dCampaign{Name: r.Name, Created: ts(r.Status.StartedAt),
		Spec:   map[string]any{"advisories": []string{}, "targets": []map[string]string{}, "requestedBy": who, "stepMode": false},
		Status: map[string]any{"link": flowRunPath(r.Namespace, f.Name, r.Name), "runs": []string{r.Namespace + "/" + r.Name}}}
	var advs []string
	if start != nil {
		startedBy(&c, start, sst)
		advs = advisoriesOf(start, sst)
		c.Status["runs"] = append(c.Status["runs"].([]string), start.Namespace+"/"+start.Name)
	}
	if len(advs) == 0 {
		// started elsewhere (not from an advisory): the advisories the version it joins on fixes,
		// else those on the package the run names (its params with roles package.namespace/name)
		advs = ix.advisoriesFixedBy(v)
		if st := &f.Spec.Stages[0]; len(advs) == 0 {
			advs = ix.advisoriesOnPackage(r.Namespace, r.Spec.Inputs[paramFrom(st, "package.namespace")], r.Spec.Inputs[paramFrom(st, "package.name")])
		}
	}
	if who == "" && start == nil {
		c.Spec["requestedBy"] = f.Spec.Stages[0].Title // no person started it: the flow that did
	}
	runPath := flowRunPath(r.Namespace, f.Name, r.Name)
	// the ticket the run opened: a step output naming a parent ticket
	var steps []*v1alpha1.StepRun
	for _, s := range all[*v1alpha1.StepRun](ix, "StepRun") {
		if s.Namespace == r.Namespace && s.Spec.Run == r.Name {
			steps = append(steps, s)
		}
	}
	tickets := all[*v1alpha1.WorkItem](ix, "WorkItem")
	parent := parentTicket(steps, tickets)
	// the step running now, for people
	current := ""
	for _, d := range f.Spec.Steps {
		for _, s := range steps {
			if current == "" && s.Spec.Step == d.ID && (s.Status.State == v1alpha1.Running || s.Status.State == v1alpha1.Pending) {
				current = d.Name
			}
		}
	}
	var targets []dTarget
	if parent != nil {
		var children []*v1alpha1.WorkItem
		for _, w := range tickets {
			if w.Namespace == parent.Namespace && w.Status.Parent == parent.Status.Number {
				children = append(children, w)
			}
		}
		slices.SortFunc(children, func(a, b *v1alpha1.WorkItem) int {
			return strings.Compare(a.Status.Identifiers["cmdbCI"], b.Status.Identifiers["cmdbCI"])
		})
		for _, w := range children {
			targets = append(targets, ix.joinedTarget(r, w, v, advs, runPath))
		}
	}
	if len(targets) == 0 && start != nil {
		// the apps the person chose, until the run lists its own
		targets = ix.startTargets(start, sst, "planning")
	}
	phase, done, superseded := "Completed", 0, false
	for i := range targets {
		t := &targets[i]
		if r.Status.State == v1alpha1.Failed && t.Phase != "patched" && t.Phase != "superseded" {
			t.Phase, t.Message = "failed", f.Name+": "+r.Status.Reason
		} else if t.Phase == "planning" && current != "" {
			t.Message = current
		}
		if t.Jobs == nil {
			t.Jobs = []map[string]string{{"phase": "plan", "name": runPath}}
		}
		if st, ok := c.Status["start"].(map[string]any); ok {
			t.Start = st
		}
		t.Order = campaignSteps
		if t.Adapt != nil {
			t.Order = adaptSteps
		}
		c.Spec["targets"] = append(c.Spec["targets"].([]map[string]string), map[string]string{"app": t.App})
		switch {
		case t.Phase == "failed":
			phase = "Failed"
		case t.Phase == "patched":
			done++
		case t.Phase == "superseded":
			superseded = true
		case phase != "Failed":
			phase = "Remediating"
		}
	}
	if phase == "Completed" && superseded {
		phase = "Superseded" // over: a newer fix replaced its change
	}
	if targets == nil {
		targets = []dTarget{}
		switch r.Status.State {
		case v1alpha1.Failed:
			phase = "Failed"
		case v1alpha1.Succeeded:
		default:
			phase = "Remediating"
		}
	}
	if len(advs) > 0 {
		c.Spec["advisories"] = advs
	}
	c.Status["targets"], c.Status["phase"], c.Status["progress"] = targets, phase, fmt.Sprintf("%d/%d", done, len(targets))
	if r.Status.State == v1alpha1.Failed {
		c.Status["message"] = r.Status.Reason
	}
	return c
}

// parentTicket is the ticket a run opened: a step output naming a parent ticket.
func parentTicket(steps []*v1alpha1.StepRun, tickets []*v1alpha1.WorkItem) *v1alpha1.WorkItem {
	for _, s := range steps {
		for _, out := range s.Status.Outputs {
			for _, w := range tickets {
				// a tenant's tool numbers its own tickets: another tenant's INC0001 is not this one
				if out != "" && w.Namespace == s.Namespace && w.Status.Role == "parent" && w.Status.Number == strings.TrimSpace(out) {
					return w
				}
			}
		}
	}
	return nil
}

// joinedTicket is the ticket of an app's change in a joined campaign: the child, for the app, of the
// ticket opened by the joined run whose id the change's title names (nil when none).
func (ix *index) joinedTicket(ch *v1alpha1.Change) *v1alpha1.WorkItem {
	sf, _ := ix.startFlow(ch.Namespace)
	if sf == nil || sf.Namespace != ch.Namespace {
		return nil
	}
	f := ix.joinedFlow(ch.Namespace, sf)
	if f == nil {
		return nil
	}
	app, _ := get[*v1alpha1.App](ix, ch.Namespace, "App/"+ch.Labels[v1alpha1.LabelApp])
	tickets := all[*v1alpha1.WorkItem](ix, "WorkItem")
	for _, r := range all[*v1alpha1.Run](ix, "Run") {
		v := r.Spec.Inputs[f.Spec.Stages[0].JoinsOn]
		if r.Namespace != ch.Namespace || r.Spec.Flow != f.Name || v == "" || !strings.Contains(ch.Status.Title, v) {
			continue
		}
		var steps []*v1alpha1.StepRun
		for _, s := range all[*v1alpha1.StepRun](ix, "StepRun") {
			if s.Namespace == r.Namespace && s.Spec.Run == r.Name {
				steps = append(steps, s)
			}
		}
		parent := parentTicket(steps, tickets)
		if parent == nil {
			continue
		}
		for _, w := range tickets {
			ci := w.Status.Identifiers["cmdbCI"]
			if w.Namespace == parent.Namespace && w.Status.Parent == parent.Status.Number && ci != "" &&
				(ci == ch.Labels[v1alpha1.LabelApp] || (app != nil && strings.HasSuffix(app.Spec.GitlabPath, "/"+ci))) {
				return w
			}
		}
	}
	return nil
}

// joinedTarget is one app's remediation: its child ticket w, the merge request naming v.
func (ix *index) joinedTarget(r *v1alpha1.Run, w *v1alpha1.WorkItem, v string, advs []string, runPath string) dTarget {
	ci := w.Status.Identifiers["cmdbCI"]
	t := dTarget{App: ci, Project: ci, Patch: []dPatch{}, Environments: []dTargetEnv{}}
	var app *v1alpha1.App
	for _, a := range all[*v1alpha1.App](ix, "App") {
		if a.Namespace == r.Namespace && (a.Name == ci || strings.HasSuffix(a.Spec.GitlabPath, "/"+ci)) {
			app = a
		}
	}
	if app != nil {
		t.App, t.Project = appKey(app.Namespace, app.Name), app.Spec.GitlabPath
	}
	t.Issue = &dRef{IID: w.Status.Number, URL: firstURL(w.Status.Links)}
	t.Plan = map[string]any{"job": runPath, "summary": w.Status.Title, "issue": map[string]any{"iid": t.Issue.IID, "url": t.Issue.URL}}
	t.Jobs = []map[string]string{{"phase": "plan", "name": runPath}}
	if app == nil {
		t.Phase = "planning"
		return t
	}
	// the app's merge request naming the version (the newest)
	var ch *v1alpha1.Change
	for _, x := range all[*v1alpha1.Change](ix, "Change") {
		if x.Namespace == app.Namespace && x.Labels[v1alpha1.LabelApp] == app.Name && v != "" && strings.Contains(x.Status.Title, v) &&
			(ch == nil || ts(x.Status.StartedAt) > ts(ch.Status.StartedAt)) {
			ch = x
		}
	}
	checks := ""
	if ch != nil {
		mr := &dTargetMR{IID: ch.Status.Identifiers["iid"], URL: linkOf(ch.Status.Links, "mr"), Title: ch.Status.Title,
			State: ch.Status.MRState, Checks: map[string]dCheck{}, Labels: []string{}, Author: ch.Status.Identifiers["author"]}
		if l := ch.Status.Identifiers["labels"]; l != "" {
			mr.Labels = strings.Split(l, ",")
		}
		if m := ch.Status.Merge; m != nil {
			mr.MergedBy, mr.MergedAt = mergerOf(m), ts(m.At)
		}
		if mc := ch.Status.MergeCommit; mc != nil {
			mr.MergeCommit, mr.MergeCommitURL = mc.SHA, mc.URL
		}
		if n := len(ch.Status.Commits); n > 0 {
			mr.CommitURL = ch.Status.Commits[n-1].URL
		}
		t.Branch = ch.Status.SourceBranch
		checks = "none"
		var prCheck *v1alpha1.Check
		for _, k := range all[*v1alpha1.Check](ix, "Check") {
			if k.Namespace == app.Namespace && k.Spec.Change == ch.Name {
				if k.Spec.Kind == "prPipeline" {
					prCheck = k
				}
				st := checkStatus(k.Status.State)
				mr.Checks[checkName(k.Spec.Kind)] = dCheck{Status: st, Description: k.Status.Summary, URL: firstURL(k.Status.Links)}
				switch {
				case st == "failed" || checks == "failed":
					checks = "failed"
				case st != "success" || checks == "running":
					checks = "running"
				default:
					checks = "success"
				}
			}
		}
		t.MergeRequest = mr
		t.Adapt = ix.adaptOf(app, t.Project, mr.IID, prCheck)
	}
	merged := t.MergeRequest != nil && t.MergeRequest.State == "merged"
	built := false
	var builtAt string
	if merged {
		mr := t.MergeRequest
		t.Approval = map[string]any{"by": mr.MergedBy, "at": mr.MergedAt, "where": "GitLab", "url": mr.URL}
		if b, ok := ix.buildOf(app.Namespace, mr.MergeCommit); ok && mr.MergeCommit != "" {
			u := linkOf(b.Status.Links, "pipelineRun")
			t.Build = map[string]any{"name": lastSegment(u), "status": b.Status.BuildState, "url": u, "start": ts(b.Status.StartedAt)}
			built = b.Status.State == v1alpha1.Succeeded
			builtAt = ts(b.Status.FinishedAt)
		}
	}
	ix.targetEnvironments(&t, app, map[string]string{"CVES": strings.Join(advs, ",")})
	// the library: the advisories' package, from what the app ran to the version joined on
	for _, a := range all[*v1alpha1.Advisory](ix, "Advisory") {
		if a.Namespace != app.Namespace || !slices.Contains(advs, strings.ToLower(a.Status.CVE)) || len(t.Patch) > 0 {
			continue
		}
		_, ga, _ := parsePurl(a.Status.Package + "@")
		from := ""
		for _, e := range t.Environments {
			for _, ver := range e.Versions {
				if from == "" && ver != v {
					from = ver
				}
			}
		}
		t.Patch = append(t.Patch, dPatch{Component: app.Name, Package: ga, From: from, To: v})
	}
	t.Next = nil
	// delivered: each environment runs the merge commit, or the ticket was closed after the merge and
	// the environment rolled out since the build (a ticket closed before, by a lifecycle rule, or on the
	// merge alone, says nothing about the delivery); what was delivered then stays so (a later reset
	// does not undo it)
	closedAfter := merged && w.Status.State == v1alpha1.Succeeded && ts(w.Status.FinishedAt) >= t.MergeRequest.MergedAt
	rolledOutSince := func(env string) bool {
		for _, d := range ix.deploymentsOf(app.Namespace, app.Name) {
			if d.Spec.Environment != env {
				continue
			}
			for _, h := range d.Status.History {
				if builtAt != "" && ts(&h.At) >= builtAt {
					return true
				}
			}
		}
		return false
	}
	resolved := built && len(t.Environments) > 0
	for i := range t.Environments {
		e := &t.Environments[i]
		e.State = "vulnerable"
		if built && ((closedAfter && rolledOutSince(e.Name)) || (e.Release != "" && strings.HasPrefix(t.MergeRequest.MergeCommit, e.Release))) {
			e.State, e.Release, e.Versions = "patched", shortSHA(t.MergeRequest.MergeCommit), []string{v}
			continue
		}
		resolved = false
		if built && t.Next == nil {
			// a promotion into it waiting for a person: merging it is the next step, where it is open
			if pd := ix.pending(app.Namespace, app.Name, e.Name); pd != nil && !pd.AutoMerge && pd.WaitingFor == "a person to merge it" && pd.MR.URL != "" {
				t.Next = map[string]any{"env": e.Name, "kind": "merge", "url": pd.MR.URL, "iid": pd.MR.IID}
				continue
			}
			// built: what it waits for is the deployment tool (Argo CD)
			next := map[string]any{"env": e.Name, "kind": "deploy"}
			for _, d := range ix.deploymentsOf(app.Namespace, app.Name) {
				if d.Spec.Environment == e.Name {
					if u := linkOf(d.Status.Links, "argoApp"); u != "" {
						next["url"] = u
					}
				}
			}
			t.Next = next
		}
	}
	if merged && !built {
		next := map[string]any{"env": "", "kind": "build"}
		if t.Build != nil {
			next["url"] = t.Build["url"]
		}
		t.Next = next
	}
	switch {
	case resolved:
		t.Phase, t.Next = "patched", nil
	case t.MergeRequest == nil:
		t.Phase, t.Message = "coding", "waiting for the dependency update's merge request"
	case t.MergeRequest.State == "closed" && ix.supersededBy(ch, v) != nil:
		n := ix.supersededBy(ch, v)
		t.Phase = "superseded"
		t.Note = &dNote{Text: "replaced by merge request !" + n.Status.Identifiers["iid"], URL: linkOf(n.Status.Links, "mr")}
	case t.MergeRequest.State == "closed":
		t.Phase, t.Message = "failed", "the merge request was closed"
	case merged && t.Next != nil && t.Next.(map[string]any)["kind"] == "merge":
		t.Phase = "promotion-review" // a person approves the promotion into an environment
	case merged:
		t.Phase = "delivering"
	case t.Adapt != nil && len(t.Adapt.Fixes) > 0 && t.Adapt.Fixes[len(t.Adapt.Fixes)-1].State == string(v1alpha1.Running):
		t.Phase = "fixing" // the agent pushes its fix onto the merge request
	case t.Adapt != nil && len(t.Adapt.Fixes) == 0 && t.Adapt.Plan != nil && t.Adapt.Plan.State == string(v1alpha1.Running):
		t.Phase = "agent-planning"
	case t.Adapt != nil && len(t.Adapt.Fixes) == 0 && t.Adapt.Issue != nil:
		t.Phase = "plan-review" // a person approves the plan on its issue
	case t.Adapt != nil && len(t.Adapt.Fixes) > 0 && t.Adapt.Checks == nil:
		t.Phase = "checks" // the fix's pipeline has not started yet
	case checks == "failed":
		t.Phase, t.Message = "needs-person", "a check failed"
	case checks == "success":
		t.Phase = "review"
		t.Next = map[string]any{"env": "", "kind": "merge", "url": t.MergeRequest.URL, "iid": t.MergeRequest.IID}
	default:
		t.Phase = "checks"
	}
	return t
}

// supersededBy is the app's newer merge request updating the same dependency as ch, which names
// version v (its title is ch's up to the version: the tool replaced ch with it), nil when none.
func (ix *index) supersededBy(ch *v1alpha1.Change, v string) *v1alpha1.Change {
	prefix, _, ok := strings.Cut(ch.Status.Title, v)
	if v == "" || !ok || strings.TrimSpace(prefix) == "" {
		return nil
	}
	var out *v1alpha1.Change
	for _, x := range all[*v1alpha1.Change](ix, "Change") {
		if x != ch && x.Namespace == ch.Namespace && x.Labels[v1alpha1.LabelApp] == ch.Labels[v1alpha1.LabelApp] &&
			strings.HasPrefix(x.Status.Title, prefix) && ts(x.Status.StartedAt) > ts(ch.Status.StartedAt) &&
			(out == nil || ts(x.Status.StartedAt) > ts(out.Status.StartedAt)) {
			out = x
		}
	}
	return out
}

func flowRunPath(ns, flow, run string) string {
	return "/eagleeye/flows/" + url.PathEscape(ns) + "/" + url.PathEscape(flow) + "?run=" + url.QueryEscape(run)
}

func hasID(r *v1alpha1.Run, v string) bool {
	for _, x := range r.Status.IDs {
		if x == v {
			return true
		}
	}
	return false
}

// startedBy gives a campaign the name, time and person of the run that started it.
func startedBy(c *dCampaign, s *v1alpha1.Run, st *v1alpha1.FlowStage) {
	if n := s.Spec.Inputs[paramFrom(st, "campaign")]; n != "" {
		c.Name = n
	}
	c.Created = ts(s.Status.StartedAt)
	if s.Spec.Actor != nil && s.Spec.Actor.Who != "" {
		c.Spec["requestedBy"] = s.Spec.Actor.Who
	}
	if advs := advisoriesOf(s, st); len(advs) > 0 {
		c.Spec["advisories"] = advs
	}
	u := firstURL(s.Status.Links)
	if u == "" && s.Spec.Conductor != nil {
		u = s.Spec.Conductor.URL
	}
	if i := strings.Index(u, "/k8s/"); i >= 0 {
		u = u[i:] // a console path opens in place
	}
	c.Status["start"] = map[string]any{"run": s.Name, "state": string(s.Status.State), "url": u}
}

// advisoriesOnPackage are the CVEs (lower case) of the advisories in ns on package namespace/name
// (a package URL's path, any ecosystem).
func (ix *index) advisoriesOnPackage(ns, pkgNamespace, name string) []string {
	out := []string{}
	if name == "" {
		return out
	}
	path := name
	if pkgNamespace != "" {
		path = pkgNamespace + "/" + name
	}
	for _, a := range all[*v1alpha1.Advisory](ix, "Advisory") {
		_, rest, _ := strings.Cut(strings.TrimPrefix(a.Status.Package, "pkg:"), "/")
		rest, _, _ = strings.Cut(rest, "@")
		if id := strings.ToLower(a.Status.CVE); a.Namespace == ns && id != "" && rest == path && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// advisoriesFixedBy are the CVEs (lower case) of the advisories whose fixed version is v.
func (ix *index) advisoriesFixedBy(v string) []string {
	out := []string{}
	if v == "" {
		return out
	}
	for _, a := range all[*v1alpha1.Advisory](ix, "Advisory") {
		if id := strings.ToLower(a.Status.CVE); id != "" && a.Status.FixedVersion == v && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func advisoriesOf(s *v1alpha1.Run, st *v1alpha1.FlowStage) []string {
	out := []string{}
	for _, id := range strings.Split(s.Spec.Inputs[paramFrom(st, "advisory")], ",") {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, strings.ToLower(id))
		}
	}
	return out
}

// toolName names the tool that ran a step, for people.
func toolName(s *v1alpha1.StepRun) string {
	if s.Spec.Conductor == nil {
		return ""
	}
	if s.Spec.Conductor.Kind == "tekton" {
		return "OpenShift Pipelines"
	}
	return s.Spec.Conductor.Kind
}

// startTargets are the apps a person started a campaign for, until the joined run lists its own:
// shown at once with the campaign's steps (publication first), at phase ph.
func (ix *index) startTargets(s *v1alpha1.Run, st *v1alpha1.FlowStage, ph string) []dTarget {
	out := []dTarget{}
	for _, key := range strings.Split(s.Spec.Inputs[paramFrom(st, "impact.apps")], ",") {
		if key = strings.TrimSpace(key); key == "" {
			continue
		}
		t := dTarget{App: key, Phase: ph, Patch: []dPatch{}, Environments: []dTargetEnv{}, Order: campaignSteps}
		if app, err := ix.appOf(key); err == nil {
			t.Project = app.Spec.GitlabPath
			for _, d := range ix.deploymentsOf(app.Namespace, app.Name) {
				t.Environments = append(t.Environments, dTargetEnv{Name: d.Spec.Environment, Namespace: envNamespace(d),
					State: "vulnerable", Versions: []string{}, Release: d.Status.Identifiers["revision"]})
			}
		}
		out = append(out, t)
	}
	return out
}

// campaignOrder: the steps of a campaign started in ns (nil when no flow joins its publications).
func (ix *index) campaignOrder(ns string) []string {
	if sf, _ := ix.startFlow(ns); sf != nil && ix.joinedFlow(sf.Namespace, sf) != nil {
		return campaignSteps
	}
	return nil
}

// shortSHA is a commit as releases are named (7 characters).
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
