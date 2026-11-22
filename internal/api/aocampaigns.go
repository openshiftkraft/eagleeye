package api

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Campaigns of flows AO conducts (internal/bridge/ao): one run per campaign, fanned out over
// targets (its loop items, StepRun input "item"). A target's ticket, change, checks, approval,
// merge, build and deployment are read from its steps' roles and ids, in the flow's order.

const itemInput = "item"

func (ix *index) aoCampaigns() []dCampaign {
	var out []dCampaign
	flows := all[*v1alpha1.Flow](ix, "Flow")
	slices.SortFunc(flows, func(a, b *v1alpha1.Flow) int { return strings.Compare(a.Namespace+a.Name, b.Namespace+b.Name) })
	for _, f := range flows {
		if f.Spec.Source != "ao" {
			continue
		}
		runs := all[*v1alpha1.Run](ix, "Run")
		slices.SortFunc(runs, func(a, b *v1alpha1.Run) int { return strings.Compare(ts(b.Status.StartedAt), ts(a.Status.StartedAt)) })
		// the runs that started them (a startable flow of the namespace, joined by the first stage's
		// joinsOn input: the id the start left)
		sf, sst := ix.startFlow(f.Namespace)
		if sf == f {
			sf = nil
		}
		joined := map[string]bool{}
		for _, r := range runs {
			if r.Namespace != f.Namespace || r.Spec.Flow != f.Name {
				continue
			}
			var start *v1alpha1.Run
			if sf != nil && len(f.Spec.Stages) > 0 && f.Spec.Stages[0].JoinsOn != "" {
				if v := r.Spec.Inputs[f.Spec.Stages[0].JoinsOn]; v != "" {
					// the latest start before it (a version published again is joined to its own run)
					for _, s := range runs {
						if s.Namespace == sf.Namespace && s.Spec.Flow == sf.Name && hasID(s, v) && ts(s.Status.StartedAt) <= ts(r.Status.StartedAt) {
							joined[s.Name], start = true, s
							break
						}
					}
				}
			}
			var advs []string
			if start != nil {
				advs = advisoriesOf(start, sst) // what the person chose: the conductor may not know it
			}
			c := ix.aoCampaign(f, r, advs)
			if start != nil {
				startedBy(&c, start, sst)
			}
			c.Status["runs"] = []string{r.Namespace + "/" + r.Name}
			if start != nil {
				c.Status["runs"] = append(c.Status["runs"].([]string), start.Namespace+"/"+start.Name)
			}
			if start != nil && len(c.Status["targets"].([]dTarget)) == 0 {
				// the conductor's first step (AO's Prepare) lists the apps: until then, the person's
				c.Status["targets"] = ix.startTargets(start, sst, f, "planning")
				// the conductor's run, on the step it is at
				for i := range c.Status["targets"].([]dTarget) {
					t := &c.Status["targets"].([]dTarget)[i]
					for _, e := range r.Status.Executions {
						if len(f.Spec.Phases) > 0 {
							t.Runs = append(t.Runs, map[string]string{"name": e.Flow, "state": string(e.State), "url": e.URL,
								"tool": toolOf(e.Engine), "phase": f.Spec.Phases[0]})
						}
						break
					}
				}
			}
			if st, ok := c.Status["start"].(map[string]any); ok {
				// the publication is the flow's first step, before the conductor's
				for i := range c.Status["targets"].([]dTarget) {
					t := &c.Status["targets"].([]dTarget)[i]
					t.Start = st
					if !slices.Contains(t.Order, "publish") {
						t.Order = append([]string{"publish"}, t.Order...)
					}
				}
			}
			out = append(out, c)
		}
		// started, not yet picked up by the conductor (or failed before)
		for _, s := range runs {
			if sf != nil && s.Namespace == sf.Namespace && s.Spec.Flow == sf.Name && !joined[s.Name] {
				phase := "Remediating"
				if s.Status.State == v1alpha1.Failed {
					phase = "Failed"
				}
				c := dCampaign{Name: s.Name, Created: ts(s.Status.StartedAt),
					Spec: map[string]any{"advisories": advisoriesOf(s, sst), "targets": []map[string]string{}, "requestedBy": "", "stepMode": false},
					Status: map[string]any{"targets": []dTarget{}, "phase": phase, "progress": "0/0", "message": s.Status.Reason,
						"link": flowRunPath(s.Namespace, sf.Name, s.Name)}}
				startedBy(&c, s, sst)
				c.Status["runs"] = []string{s.Namespace + "/" + s.Name}
				// the whole flow, its publication first, the conductor's steps not started yet
				ph := "publishing"
				if phase == "Failed" {
					ph = "failed"
				}
				c.Status["targets"] = ix.startTargets(s, sst, f, ph)
				for i := range c.Status["targets"].([]dTarget) {
					t := &c.Status["targets"].([]dTarget)[i]
					t.Start = c.Status["start"].(map[string]any)
					if phase == "Failed" {
						t.Message = "Publish: " + s.Status.Reason
					}
				}
				out = append(out, c)
			}
		}
	}
	return out
}

func (ix *index) aoCampaign(f *v1alpha1.Flow, r *v1alpha1.Run, chosen []string) dCampaign {
	byItem := map[string]map[string]*v1alpha1.StepRun{}
	common := map[string]*v1alpha1.StepRun{}
	var items []string
	// every run of a step, by item: a stage's steps are then taken from one conductor run (below)
	cands := map[string][]*v1alpha1.StepRun{}
	for _, s := range all[*v1alpha1.StepRun](ix, "StepRun") {
		if s.Namespace != r.Namespace || s.Spec.Run != r.Name {
			continue
		}
		if it := s.Spec.Inputs[itemInput]; it != "" {
			cands[it] = append(cands[it], s)
		}
		item := s.Spec.Inputs[itemInput]
		if item == "" {
			common[s.Spec.Step] = s
			continue
		}
		if byItem[item] == nil {
			byItem[item] = map[string]*v1alpha1.StepRun{}
			items = append(items, item)
		}
		// a later stage may run again for the same item (it joins by the app): the newest counts until
		// one succeeded, which then stays (a later deployment of the app, e.g. a reset, is not this
		// campaign's)
		if old := byItem[item][s.Spec.Step]; old == nil ||
			(old.Status.State != v1alpha1.Succeeded && ts(old.Status.StartedAt) < ts(s.Status.StartedAt)) ||
			(old.Status.State == v1alpha1.Succeeded && s.Status.State == v1alpha1.Succeeded && ts(s.Status.StartedAt) < ts(old.Status.StartedAt)) {
			byItem[item][s.Spec.Step] = s
		}
	}
	slices.Sort(items)
	// a stage run several times for an item (it joins by the app): its steps all come from the run
	// whose step was kept (the first that succeeded), not a mix with later runs
	stageOf := map[string]int{}
	for _, d := range f.Spec.Steps {
		stageOf[d.ID] = d.Stage
	}
	execOf := func(s *v1alpha1.StepRun) string {
		if s.Spec.Conductor != nil {
			return s.Spec.Conductor.URL
		}
		return ""
	}
	for _, item := range items {
		anchor := map[int]string{}
		for id, s := range byItem[item] {
			if s.Status.State == v1alpha1.Succeeded && execOf(s) != "" {
				if a, ok := anchor[stageOf[id]]; !ok || a > ts(s.Status.StartedAt)+"|"+execOf(s) {
					anchor[stageOf[id]] = ts(s.Status.StartedAt) + "|" + execOf(s)
				}
			}
		}
		for _, c := range cands[item] {
			a, ok := anchor[stageOf[c.Spec.Step]]
			if ok && strings.HasSuffix(a, "|"+execOf(c)) {
				byItem[item][c.Spec.Step] = c
			}
		}
	}
	cve := r.Status.IDs["cve"]
	if cve == "" {
		cve = r.Spec.Inputs["cve"]
	}
	advs := []string{}
	if len(chosen) > 0 {
		advs = chosen
	} else if strings.HasPrefix(strings.ToUpper(cve), "CVE-") && len(cve) > 4 {
		advs = append(advs, strings.ToLower(cve))
	}
	who := ""
	if r.Spec.Actor != nil {
		who = r.Spec.Actor.Who
	}
	c := dCampaign{Name: r.Name, Created: ts(r.Status.StartedAt),
		Spec: map[string]any{"advisories": advs, "targets": []map[string]string{}, "requestedBy": who, "stepMode": false},
		// the run's page: its flow with this run's steps
		Status: map[string]any{"link": flowRunPath(r.Namespace, f.Name, r.Name)}}
	var targets []dTarget
	phase, done := "Completed", 0
	for _, item := range items {
		steps := map[string]*v1alpha1.StepRun{}
		for k, v := range common {
			steps[k] = v
		}
		for k, v := range byItem[item] {
			steps[k] = v
		}
		t := ix.aoTarget(f, r, item, steps, advs)
		targets = append(targets, t)
		c.Spec["targets"] = append(c.Spec["targets"].([]map[string]string), map[string]string{"app": t.App})
		switch {
		case t.Phase == "failed":
			phase = "Failed"
		case t.Phase == "patched":
			done++
		case phase != "Failed":
			phase = "Remediating"
		}
	}
	total := len(targets)
	// the apps the run left out, and why (Renovate updates them)
	for _, sk := range r.Status.Skipped {
		t := dTarget{App: sk.Item, Project: sk.Item, Phase: "skipped", Patch: []dPatch{}, Environments: []dTargetEnv{},
			Note: &dNote{Text: sk.Reason, URL: flowRunPath(r.Namespace, f.Name, r.Name)}}
		for _, a := range all[*v1alpha1.App](ix, "App") {
			if strings.EqualFold(a.Spec.GitlabPath, sk.Item) {
				t.App = appKey(a.Namespace, a.Name)
				if p := a.Status.Policy; p != nil && p.URL != "" {
					t.Note.URL = p.URL
				}
			}
		}
		targets = append(targets, t)
	}
	if targets == nil {
		targets = []dTarget{}
		if r.Status.State == v1alpha1.Running || r.Status.State == v1alpha1.Pending {
			phase = "Remediating"
		} else if r.Status.State == v1alpha1.Failed {
			phase = "Failed"
		}
	}
	c.Status["targets"], c.Status["phase"], c.Status["progress"] = targets, phase, fmt.Sprintf("%d/%d", done, total)
	return c
}

// aoTarget is one item's remediation.
func (ix *index) aoTarget(f *v1alpha1.Flow, r *v1alpha1.Run, item string, steps map[string]*v1alpha1.StepRun, advs []string) dTarget {
	t := dTarget{App: item, Project: item, Patch: []dPatch{}, Environments: []dTargetEnv{}}
	var app *v1alpha1.App
	for _, a := range all[*v1alpha1.App](ix, "App") {
		if strings.EqualFold(a.Spec.GitlabPath, item) {
			app, t.App = a, appKey(a.Namespace, a.Name)
		}
	}
	ids := map[string]string{}
	for _, d := range f.Spec.Steps {
		if s := steps[d.ID]; s != nil {
			for k, v := range s.Status.IDs {
				if _, ok := ids[k]; !ok {
					ids[k] = v
				}
			}
		}
	}
	for k, v := range r.Status.IDs { // the run's own (what it was started with)
		if _, ok := ids[k]; !ok {
			ids[k] = v
		}
	}
	byRole := func(role string) (*v1alpha1.FlowStepDef, *v1alpha1.StepRun) {
		for i := range f.Spec.Steps {
			if d := &f.Spec.Steps[i]; d.Role == role {
				if s := steps[d.ID]; s != nil && s.Status.State != v1alpha1.Skipped {
					return d, s
				}
			}
		}
		return nil, nil
	}
	jobURL := func(s *v1alpha1.StepRun) string {
		if s == nil {
			return ""
		}
		if u := linkOf(s.Status.Links, "aap-job"); u != "" {
			return u
		}
		if s.Spec.Conductor != nil {
			return s.Spec.Conductor.URL
		}
		return ""
	}
	var jobs []map[string]string
	// the ticket: the item's incident
	if inc := ids["incident"]; inc != "" {
		u := ""
		for _, w := range all[*v1alpha1.WorkItem](ix, "WorkItem") {
			if w.Status.Number == inc {
				u = firstURL(w.Status.Links)
			}
		}
		t.Issue = &dRef{IID: inc, URL: u}
	}
	if _, s := byRole("ticket"); s != nil {
		t.Plan = map[string]any{"job": jobURL(s), "summary": ids["title"]}
		if t.Issue != nil {
			t.Plan["issue"] = map[string]any{"iid": t.Issue.IID, "url": t.Issue.URL}
		}
		jobs = append(jobs, map[string]string{"phase": "plan", "name": jobURL(s)})
	}
	// the change the agent made
	if _, s := byRole("change"); s != nil {
		jobs = append(jobs, map[string]string{"phase": "code", "name": jobURL(s)})
		if len(s.Status.Records) > 0 {
			rec := s.Status.Records[0]
			t.Branch = rec.IDs["branch"]
			mr := &dTargetMR{IID: rec.IDs["mr"], URL: rec.URL, State: "opened", Checks: map[string]dCheck{}, Labels: []string{}}
			if rec.Actor != nil {
				mr.Author = rec.Actor.Who
			}
			if app != nil {
				if ch, ok := get[*v1alpha1.Change](ix, app.Namespace, "Change/"+app.Name+"-mr-"+mr.IID); ok {
					mr.Title, mr.State = ch.Status.Title, ch.Status.MRState
					if m := ch.Status.Merge; m != nil {
						mr.MergedBy, mr.MergedAt = m.Actor, ts(m.At)
					}
					if mc := ch.Status.MergeCommit; mc != nil {
						mr.MergeCommit = mc.SHA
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
	}
	// checks the flow runs itself
	for _, d := range f.Spec.Steps {
		if s := steps[d.ID]; s != nil && d.Role == "check" && t.MergeRequest != nil && s.Status.State != v1alpha1.Skipped {
			t.MergeRequest.Checks[d.Name] = dCheck{Status: checkStatus(s.Status.State), Description: s.Status.Reason, URL: jobURL(s)}
		}
	}
	// the approval: a decision on the item's policy, or a person merging
	merged := false
	if _, s := byRole("merge"); s != nil && s.Status.State == v1alpha1.Succeeded {
		merged = true
		where := toolName(s)
		t.Approval = map[string]any{"by": where, "at": ts(s.Status.FinishedAt), "where": where, "url": jobURL(s)}
		if t.MergeRequest != nil && t.MergeRequest.MergedBy == "" {
			t.MergeRequest.MergedBy = where
		}
	}
	for _, d := range f.Spec.Steps {
		if d.Wait != nil && d.Stage > 1 && hasStage(f, steps, d.Stage) {
			merged = merged || strings.EqualFold(d.Name, "merge")
		}
	}
	if t.MergeRequest != nil && merged {
		t.MergeRequest.State = "merged"
		if t.Approval == nil {
			t.Approval = map[string]any{"by": t.MergeRequest.MergedBy, "at": t.MergeRequest.MergedAt, "where": "GitLab", "url": t.MergeRequest.URL}
		}
	}
	// the build after the merge
	if _, s := byRole("build"); s != nil {
		u := linkOf(s.Status.Links, "pipeline")
		t.Build = map[string]any{"name": lastSegment(u), "status": s.Status.Outputs["status"], "url": u, "start": ts(s.Status.StartedAt)}
	}
	// the build of the merge commit (the app's push pipeline), as it happens: running until it ends
	if app != nil && t.MergeRequest != nil && t.MergeRequest.MergeCommit != "" {
		next := map[string]any{"env": "", "kind": "build"}
		if b, ok := ix.buildOf(app.Namespace, t.MergeRequest.MergeCommit); ok {
			u := linkOf(b.Status.Links, "pipelineRun")
			t.Build = map[string]any{"name": lastSegment(u), "status": b.Status.BuildState, "url": u, "start": ts(b.Status.StartedAt)}
			next["url"] = u
			if b.Status.State != v1alpha1.Succeeded {
				t.Next = next
			}
		} else {
			t.Next = next
		}
	}
	t.Phase, t.Message = aoPhase(f, steps, t, merged)
	t.Order = f.Spec.Phases
	// the workflow executions its steps ran in, as the run lists them (stage order)
	used := map[string]bool{}
	for _, s := range steps {
		if s.Spec.Conductor != nil {
			used[s.Spec.Conductor.URL] = true
		}
	}
	for _, e := range r.Status.Executions {
		if !used[e.URL] {
			continue
		}
		// the phase of its first step: where in the flow the run happens
		phase := ""
		for _, d := range f.Spec.Steps {
			if s := steps[d.ID]; phase == "" && d.Phase != "" && s != nil && s.Spec.Conductor != nil && s.Spec.Conductor.URL == e.URL {
				phase = d.Phase
			}
		}
		t.Runs = append(t.Runs, map[string]string{"name": e.Flow, "state": string(e.State), "url": e.URL, "tool": toolOf(e.Engine), "phase": phase})
	}
	if t.Phase == "review" && t.MergeRequest != nil {
		t.Approval = map[string]any{"waiting": true, "where": "GitLab", "url": t.MergeRequest.URL}
		t.Next = map[string]any{"env": "", "kind": "merge", "url": t.MergeRequest.URL, "iid": t.MergeRequest.IID}
	}
	if app != nil {
		ix.targetEnvironments(&t, app, map[string]string{"CVES": strings.Join(advs, ",")})
		// built and promoted, not yet deployed: what it waits for is the deployment tool (Argo CD)
		if n, ok := t.Next.(map[string]any); ok && n["kind"] == "promote" && n["url"] == nil {
			for _, d := range ix.deploymentsOf(app.Namespace, app.Name) {
				if d.Spec.Environment == n["env"] {
					if u := linkOf(d.Status.Links, "argoApp"); u != "" {
						n["url"], n["kind"] = u, "deploy"
					}
				}
			}
		}
		// applied: merged, then deployed by the flow (its deployment step succeeded after the merge).
		// What the campaign delivered stays as it was then: the environments show the merge commit,
		// patched, whatever runs there later (a reset). Before that, what runs there now, vulnerable.
		applied := false
		if _, s := byRole("deployment"); s != nil && s.Status.State == v1alpha1.Succeeded && t.MergeRequest != nil &&
			t.MergeRequest.MergeCommit != "" && t.MergeRequest.MergedAt != "" && ts(s.Status.StartedAt) >= t.MergeRequest.MergedAt {
			applied = true
		}
		for i := range t.Environments {
			e := &t.Environments[i]
			e.State = "vulnerable"
			if applied {
				e.State = "patched"
				e.Release = shortSHA(t.MergeRequest.MergeCommit)
				if fix := ids["fix"]; fix != "" {
					e.Versions = []string{fix}
				}
			}
		}
		if applied {
			t.Next = nil
		}
	}
	if len(jobs) > 0 {
		t.Jobs = jobs
	}
	return t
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

func advisoriesOf(s *v1alpha1.Run, st *v1alpha1.FlowStage) []string {
	out := []string{}
	for _, id := range strings.Split(s.Spec.Inputs[paramFrom(st, "advisory")], ",") {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, strings.ToLower(id))
		}
	}
	return out
}

func toolOf(kind string) string {
	if n := map[string]string{"ao": "Ansible Orchestrator", "tekton": "OpenShift Pipelines"}[kind]; n != "" {
		return n
	}
	return kind
}

// toolName names the tool that ran a step, for people.
func toolName(s *v1alpha1.StepRun) string {
	if s.Spec.Conductor == nil {
		return ""
	}
	if n := map[string]string{"ao": "Ansible Orchestrator", "tekton": "OpenShift Pipelines"}[s.Spec.Conductor.Kind]; n != "" {
		return n
	}
	return s.Spec.Conductor.Kind
}

// hasStage: the item has a step of that stage (the stage ran for it).
func hasStage(f *v1alpha1.Flow, steps map[string]*v1alpha1.StepRun, stage int) bool {
	for _, d := range f.Spec.Steps {
		if d.Stage == stage && steps[d.ID] != nil {
			return true
		}
	}
	return false
}

// aoPhase: where the item is, as the prototype's phases. Steps not taken (Skipped) are branches
// the conductor did not follow; a waiting step (a person must act) holds the item until the next
// stage starts.
func aoPhase(f *v1alpha1.Flow, steps map[string]*v1alpha1.StepRun, t dTarget, merged bool) (string, string) {
	last := 1
	for _, d := range f.Spec.Steps {
		if steps[d.ID] != nil && d.Stage > last {
			last = d.Stage
		}
	}
	for _, d := range f.Spec.Steps {
		s := steps[d.ID]
		if s == nil || d.Stage > last {
			continue
		}
		switch s.Status.State {
		case v1alpha1.Failed:
			return "failed", d.Name + ": " + s.Status.Reason
		case v1alpha1.Running, v1alpha1.Pending, v1alpha1.Waiting:
			switch d.Role {
			case "ticket":
				return "planning", d.Name
			case "change":
				return "coding", d.Name
			case "check":
				return "checks", d.Name
			case "merge":
				return "review", d.Name
			}
			if d.Phase != "" {
				return phaseWord(d.Phase), d.Name
			}
			return "checks", d.Name
		}
	}
	if !merged {
		if t.MergeRequest != nil {
			return "review", ""
		}
		return "planning", ""
	}
	for _, d := range f.Spec.Steps {
		if d.Role == "deployment" {
			if s := steps[d.ID]; s != nil && s.Status.State == v1alpha1.Succeeded {
				return "patched", ""
			}
		}
	}
	return "delivering", ""
}

func phaseWord(p string) string {
	switch p {
	case "plan", "prepare":
		return "planning"
	case "change":
		return "coding"
	case "merge":
		return "review"
	case "build", "deploy":
		return "delivering"
	}
	return "checks"
}

// startTargets are the apps a person started a campaign for, until the conductor lists its own
// (AO's Prepare): shown at once with the flow's steps (publication first), at phase ph.
func (ix *index) startTargets(s *v1alpha1.Run, st *v1alpha1.FlowStage, f *v1alpha1.Flow, ph string) []dTarget {
	out := []dTarget{}
	for _, key := range strings.Split(s.Spec.Inputs[paramFrom(st, "impact.apps")], ",") {
		if key = strings.TrimSpace(key); key == "" {
			continue
		}
		t := dTarget{App: key, Phase: ph, Patch: []dPatch{}, Environments: []dTargetEnv{},
			Order: append([]string{"publish"}, f.Spec.Phases...)}
		if ph == "planning" && len(f.Spec.Steps) > 0 {
			t.Message = f.Spec.Steps[0].Name // the conductor's first step, running
		}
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

// campaignOrder: the steps of a campaign started in ns, in order: the publication, then the phases
// of the flow conducting it (nil when no conductor's flow is there).
func (ix *index) campaignOrder(ns string) []string {
	for _, f := range all[*v1alpha1.Flow](ix, "Flow") {
		if f.Namespace == ns && f.Spec.Source == "ao" {
			return append([]string{"publish"}, f.Spec.Phases...)
		}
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
