package ao

// AO as the conductor of a flow: the workflows of one AO project, mapped by a
// FlowConfig, are projected into a Flow; each execution of the first stage is a Run, the later
// stages' executions join it by the target they are about. A loop fans a run out over targets
// (apps): each loop iteration's steps are StepRuns of that target (spec.inputs.item).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	tektonflow "github.com/openshiftkraft/eagleeye/internal/flowsource/tekton"
)

// endedActivities keeps the activities of executions that ended, by execution id.
var endedActivities sync.Map

// ConductorName is the field manager and source label of what the AO conductor writes.
const ConductorName = "ao-conductor"

// InputItem is the StepRun input naming the target (loop item) a step ran for.
const InputItem = "item"

// Node is a workflow node as AO defines it.
type Node struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Parameters map[string]any `json:"parameters"`
}

// Edge links two nodes; FromPort is the branch taken (true, false, iterate, complete).
type Edge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	FromPort string `json:"from_port"`
}

// WorkflowDef is a published workflow version's definition.
type WorkflowDef struct {
	Name     string `json:"name"`
	Nodes    []Node `json:"nodes"`
	Edges    []Edge `json:"edges"`
	Triggers []Node `json:"triggers"`
}

// Workflow is a workflow of the project with its definition.
type Workflow struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Version     json.Number  `json:"current_version"`
	Published   json.Number  `json:"published_version_number"`
	Description string       `json:"description"`
	Def         *WorkflowDef `json:"-"`
}

// Observation is what was read from AO for one project.
type Observation struct {
	Workflows  map[string]*Workflow // by name
	Executions []Execution          // newest first
	Activities map[string][]Activity
}

// Read fetches the project's workflows, their definitions, its recent executions and their
// activities. Executions that ended are read once (cache by id).
func (c *Client) Read(ctx context.Context, cfg *FlowConfig) (*Observation, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	var projects struct {
		Resources []struct{ ID, Name string } `json:"resources"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects?limit=100", nil, tok, &projects); err != nil {
		return nil, err
	}
	pid := ""
	for _, p := range projects.Resources {
		if p.Name == cfg.Project {
			pid = p.ID
		}
	}
	if pid == "" {
		return nil, fmt.Errorf("ao project %q not found (or not visible to these credentials)", cfg.Project)
	}
	q := "project_id=" + url.QueryEscape(pid)
	var wfs struct {
		Resources []*Workflow `json:"resources"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/workflows?limit=100&"+q, nil, tok, &wfs); err != nil {
		return nil, err
	}
	o := &Observation{Workflows: map[string]*Workflow{}, Activities: map[string][]Activity{}}
	for _, w := range wfs.Resources {
		v := w.Published
		if v == "" || v == "0" {
			v = w.Version
		}
		var ver struct {
			Def *WorkflowDef `json:"workflow_definition"`
		}
		if err := c.do(ctx, http.MethodGet, "/api/v1/workflows/"+w.ID+"/versions/"+url.PathEscape(v.String()), nil, tok, &ver); err != nil {
			return nil, err
		}
		w.Def = ver.Def
		o.Workflows[w.Name] = w
	}
	var exs struct {
		Resources []Execution `json:"resources"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/executions?limit=100&sort=-created_at&"+q, nil, tok, &exs); err != nil {
		return nil, err
	}
	o.Executions = exs.Resources
	for _, ex := range o.Executions {
		if acts, ok := endedActivities.Load(ex.ID); ok {
			o.Activities[ex.ID] = acts.([]Activity)
			continue
		}
		var acts struct {
			Resources []Activity `json:"resources"`
		}
		if err := c.do(ctx, http.MethodGet, "/api/v1/executions/"+ex.ID+"/activities?limit=100", nil, tok, &acts); err != nil {
			return nil, err
		}
		o.Activities[ex.ID] = acts.Resources
		if over(ex.Status) {
			endedActivities.Store(ex.ID, acts.Resources)
		}
	}
	return o, nil
}

func (c *Client) token(ctx context.Context) (string, error) {
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/auth/token", url.Values{"grant_type": {"client_credentials"},
		"client_id": {c.ClientID}, "client_secret": {c.ClientSecret}}, "", &tok); err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

func over(status string) bool {
	switch status {
	case "completed", "completed_with_errors", "failed", "cancelled":
		return true
	}
	return false
}

// ---------------------------------------------------------------- Flow

// ProjectFlow turns the configured workflows into one Flow (stages in order). base is AO's URL: each
// stage links to its workflow there.
func ProjectFlow(cfg *FlowConfig, o *Observation, base string) *v1alpha1.Flow {
	f := &v1alpha1.Flow{
		TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Flow"},
		ObjectMeta: metav1.ObjectMeta{Name: cfg.Name, Namespace: cfg.Namespace,
			Labels: map[string]string{v1alpha1.LabelSource: ConductorName}, Annotations: map[string]string{}},
		Spec: v1alpha1.FlowSpec{Title: cfg.Title, Source: "ao"},
	}
	if cfg.Mapping != "" {
		f.Annotations[AnnMapping] = cfg.Mapping
	}
	for i, sc := range cfg.Stages {
		if w := o.Workflows[sc.Workflow]; w != nil && base != "" {
			f.Annotations[AnnStageURL+fmt.Sprint(i+1)] = strings.TrimRight(base, "/") + "/workflows/" + w.ID
		}
	}
	phaseKeys, phaseOf := invertList(cfg.Phases)
	f.Spec.Phases = phaseKeys
	_, roles := tektonflow.ParseList(cfg.Roles)
	for i, sc := range cfg.Stages {
		stage := i + 1
		w := o.Workflows[sc.Workflow]
		st := v1alpha1.FlowStage{Stage: stage, Pipeline: sc.Workflow, Title: sc.Workflow, JoinsOn: strings.Join(sc.JoinsOn, ",")}
		f.Spec.Stages = append(f.Spec.Stages, st)
		if sc.WaitsFor != "" {
			f.Spec.Steps = append(f.Spec.Steps, v1alpha1.FlowStepDef{ID: kube.Slug(sc.WaitsFor), Name: sc.WaitsFor,
				Stage: stage, Pipeline: sc.Workflow, Phase: phaseOf[kube.Slug(sc.WaitsFor)], Wait: &v1alpha1.FlowWait{}})
		}
		if w == nil || w.Def == nil {
			continue
		}
		body := loopBody(w.Def, cfg.Items)
		triggers := map[string]bool{}
		for _, t := range w.Def.Triggers {
			triggers[t.ID] = true
		}
		// the loop is not a step: it is how the steps inside it repeat (once per item). Its edges become
		// edges from what comes before it: "for each <item>" into its body, "after all" out of it.
		var loopPreds []string
		if cfg.Items != nil {
			for _, e := range w.Def.Edges {
				if e.To == cfg.Items.Node && !triggers[e.From] {
					loopPreds = append(loopPreds, e.From)
				}
			}
		}
		for _, n := range w.Def.Nodes {
			if cfg.Items != nil && n.ID == cfg.Items.Node {
				continue
			}
			d := v1alpha1.FlowStepDef{ID: n.ID, Name: n.Name, Stage: stage, Pipeline: sc.Workflow, Task: n.ID,
				Uses: uses(n), Phase: phaseOf[n.ID]}
			if r := roles[n.ID]; len(r) > 0 {
				d.Role = r[0]
			}
			if cond, _ := n.Parameters["condition"].(string); cond != "" {
				d.When = []string{cond}
			}
			if body[n.ID] && cfg.Items != nil {
				d.Matrix = []string{cfg.Items.Key}
			}
			for _, e := range w.Def.Edges {
				if e.To != n.ID || triggers[e.From] {
					continue
				}
				if cfg.Items != nil && e.From == cfg.Items.Node {
					word := cfg.Items.Label
					if word == "" {
						word = itemWord(cfg.Items.Key)
					}
					if e.FromPort == "complete" {
						continue // after all items: shown by its place at the end, not by an edge across the loop
					}
					label := "for each " + word
					for _, p := range loopPreds {
						d.After = append(d.After, v1alpha1.FlowEdge{Step: p, Label: label})
					}
					continue
				}
				d.After = append(d.After, v1alpha1.FlowEdge{Step: e.From, Label: portLabel(e.FromPort)})
			}
			f.Spec.Steps = append(f.Spec.Steps, d)
		}
	}
	return f
}

// itemWord names the loop's items for people: gitlab_path -> gitlab path.
func itemWord(key string) string { return strings.ReplaceAll(key, "_", " ") }

func uses(n Node) string {
	if jt, _ := n.Parameters["job_template_name"].(string); jt != "" {
		return jt
	}
	return n.Type
}

func portLabel(p string) string {
	switch p {
	case "true":
		return "yes"
	case "false":
		return "no"
	case "iterate":
		return "each"
	case "complete":
		return "after all"
	}
	return p
}

// invertList reads "phase: a, b; ..." into ordered phases and the phase of each node.
func invertList(s string) ([]string, map[string]string) {
	keys, values := tektonflow.ParseList(s)
	of := map[string]string{}
	for _, k := range keys {
		for _, v := range values[k] {
			of[v] = k
		}
	}
	return keys, of
}

// loopBody: the nodes reached from the loop node's iterate port.
func loopBody(d *WorkflowDef, items *ItemsConfig) map[string]bool {
	body := map[string]bool{}
	if items == nil {
		return body
	}
	var next []string
	for _, e := range d.Edges {
		if e.From == items.Node && e.FromPort == "iterate" {
			next = append(next, e.To)
		}
	}
	for len(next) > 0 {
		n := next[0]
		next = next[1:]
		if body[n] || n == items.Node {
			continue
		}
		body[n] = true
		for _, e := range d.Edges {
			if e.From == n {
				next = append(next, e.To)
			}
		}
	}
	return body
}

// ---------------------------------------------------------------- Runs

// Target is one loop item of a run: its id, its fields and its steps' results by node.
type Target struct {
	ID      string
	Fields  map[string]any
	Results map[string]map[string]any // node -> result (status, artifacts, job_url...)
}

// Conduct turns the project's executions into Runs and StepRuns.
func Conduct(cfg *FlowConfig, o *Observation, base string) []client.Object {
	if len(cfg.Stages) == 0 {
		return nil
	}
	stageOf := map[string]int{} // workflow id -> stage (1-based)
	defs := map[int]*WorkflowDef{}
	for i, sc := range cfg.Stages {
		if w := o.Workflows[sc.Workflow]; w != nil {
			stageOf[w.ID] = i + 1
			defs[i+1] = w.Def
		}
	}
	type run struct {
		r       *v1alpha1.Run
		ex      Execution
		targets []*Target
		steps   []*v1alpha1.StepRun
		joined  []Execution
	}
	var runs []*run
	// oldest first: later stages join the newest run started before them
	exs := append([]Execution(nil), o.Executions...)
	sort.SliceStable(exs, func(i, j int) bool { return exs[i].CreatedAt < exs[j].CreatedAt })
	for _, ex := range exs {
		if cfg.Since != "" && ex.CreatedAt < cfg.Since {
			continue
		}
		stage := stageOf[ex.WorkflowID]
		acts := o.Activities[ex.ID]
		switch {
		case stage == 1:
			rr := &run{ex: ex}
			rr.r = newRun(cfg, ex, acts, base)
			rr.targets = targets(cfg, defs[1], acts)
			rr.steps = stepRuns(cfg, defs[1], ex, acts, rr.r.Name, rr.targets, base)
			runs = append(runs, rr)
		case stage > 1:
			sc := cfg.Stages[stage-1]
			for i := len(runs) - 1; i >= 0; i-- {
				t := joins(runs[i].targets, sc.JoinsOn, ex.InputData)
				if t == nil {
					continue
				}
				for _, a := range acts {
					if res := resultOf(a); res != nil {
						t.Results[a.Name] = res
					}
				}
				runs[i].steps = append(runs[i].steps, stageSteps(cfg, defs[stage], ex, acts, runs[i].r.Name, t, base)...)
				runs[i].joined = append(runs[i].joined, ex)
				runs[i].r.Status.Executions = append(runs[i].r.Status.Executions, execOf(ex, base, stage))
				break
			}
		}
	}
	var out []client.Object
	for _, rr := range runs {
		rollup(cfg, rr.r, rr.ex, rr.joined, rr.targets)
		out = append(out, rr.r)
		for _, s := range rr.steps {
			out = append(out, s)
		}
	}
	return out
}

func newRun(cfg *FlowConfig, ex Execution, acts []Activity, base string) *v1alpha1.Run {
	r := &v1alpha1.Run{
		TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Run"},
		ObjectMeta: metav1.ObjectMeta{Name: "ao-" + short(ex.ID), Namespace: cfg.Namespace,
			Labels: map[string]string{v1alpha1.LabelSource: ConductorName, v1alpha1.LabelFlow: cfg.Name}},
		Spec: v1alpha1.RunSpec{Flow: cfg.Name, Inputs: pick(ex.InputData, cfg.Inputs),
			Actor:     &v1alpha1.Actor{Kind: "platform", Who: "Ansible Orchestrator"},
			Conductor: &v1alpha1.ConductorRef{Kind: "ao", Ref: ex.ID, URL: execURL(base, ex.ID)}},
	}
	r.Status.StartedAt = when(ex.CreatedAt)
	r.Status.Links = []v1alpha1.Link{{Kind: "ao-execution", URL: execURL(base, ex.ID), Label: ex.WorkflowName}}
	r.Status.Executions = []v1alpha1.Execution{execOf(ex, base, 1)}
	r.Status.IDs = pickAs(ex.InputData, cfg.IDs)
	for _, a := range acts {
		art, _ := a.Output["artifacts"].(map[string]any)
		for k, v := range pickAs(art, cfg.IDs) {
			if r.Status.IDs == nil {
				r.Status.IDs = map[string]string{}
			}
			r.Status.IDs[k] = v // what a step found wins over what the trigger said
		}
		// the items the run left out (renovate_skips: [{gitlab_path: ...}, ...])
		if cfg.Items != nil {
			for _, sk := range cfg.Items.Skipped {
				list, _ := art[sk.Key].([]any)
				for _, x := range list {
					m, _ := x.(map[string]any)
					if id := text(m[cfg.Items.Key]); id != "" {
						r.Status.Skipped = append(r.Status.Skipped, v1alpha1.SkippedItem{Item: id, Reason: sk.Reason})
					}
				}
			}
		}
	}
	return r
}

func execOf(ex Execution, base string, stage int) v1alpha1.Execution {
	e := v1alpha1.Execution{ID: ex.ID, Engine: "ao", Flow: ex.WorkflowName, Step: fmt.Sprintf("stage %d", stage),
		URL: execURL(base, ex.ID), StartedAt: when(ex.CreatedAt)}
	e.State, _ = execState(ex.Status)
	return e
}

func execURL(base, id string) string { return strings.TrimRight(base, "/") + "/executions/" + id }

func execState(status string) (v1alpha1.State, string) {
	switch status {
	case "completed":
		return v1alpha1.Succeeded, ""
	case "completed_with_errors", "failed", "cancelled":
		return v1alpha1.Failed, status
	case "running", "pending", "queued":
		return v1alpha1.Running, ""
	}
	return v1alpha1.Pending, status
}

// targets reads the loop's items (the expression in its parameters, resolved from the activity that
// produced them) and assigns each iteration result to its item.
func targets(cfg *FlowConfig, d *WorkflowDef, acts []Activity) []*Target {
	if cfg.Items == nil || d == nil {
		return nil
	}
	byNode := map[string]Activity{}
	for _, a := range acts {
		byNode[a.Name] = a
	}
	var items []any
	for _, n := range d.Nodes {
		if n.ID != cfg.Items.Node {
			continue
		}
		expr, _ := n.Parameters["items"].(string)
		items = resolve(expr, byNode)
	}
	var out []*Target
	for _, it := range items {
		m, _ := it.(map[string]any)
		id := text(m[cfg.Items.Key])
		if id == "" {
			continue
		}
		out = append(out, &Target{ID: id, Fields: m, Results: map[string]map[string]any{}})
	}
	loop := byNode[cfg.Items.Node]
	ir, _ := loop.Output["iteration_results"].(map[string]any)
	count := 0
	if n, ok := loop.Output["iteration_count"].(float64); ok {
		count = int(n)
	}
	// iteration_results: "node.field" -> one value per iteration the node ran in
	perNode := map[string][]map[string]any{}
	for k, v := range ir {
		node, field, ok := strings.Cut(k, ".")
		vals, _ := v.([]any)
		if !ok {
			continue
		}
		for i, x := range vals {
			for len(perNode[node]) <= i {
				perNode[node] = append(perNode[node], map[string]any{})
			}
			perNode[node][i][field] = x
		}
	}
	for node, results := range perNode {
		for i, res := range results {
			t := matchTarget(out, res, cfg.Items.Match)
			if t == nil && len(results) == count && i < len(out) && count == len(out) {
				t = out[i] // one result per iteration: in item order
			}
			if t == nil && len(out) == 1 {
				t = out[0]
			}
			if t != nil {
				t.Results[node] = res
			}
		}
	}
	return out
}

// resolve reads "${node.artifacts.key}" from the activity of node.
var exprRef = regexp.MustCompile(`^\$\{([A-Za-z0-9_]+)\.(.+)\}$`)

func resolve(expr string, byNode map[string]Activity) []any {
	m := exprRef.FindStringSubmatch(strings.TrimSpace(expr))
	if m == nil {
		return nil
	}
	var cur any = byNode[m[1]].Output
	for _, p := range strings.Split(m[2], ".") {
		obj, _ := cur.(map[string]any)
		cur = obj[p]
	}
	list, _ := cur.([]any)
	return list
}

// matchTarget: the item sharing a value with the result's artifacts, on the match keys.
func matchTarget(ts []*Target, res map[string]any, keys []string) *Target {
	art, _ := res["artifacts"].(map[string]any)
	for _, t := range ts {
		for _, k := range keys {
			if v := text(art[k]); v != "" && v == text(t.Fields[k]) {
				return t
			}
		}
	}
	return nil
}

// joins finds the target a later stage's execution is about: every joinsOn input equals the
// target's field or one of its results' artifacts.
func joins(ts []*Target, keys []string, input map[string]any) *Target {
	if len(keys) == 0 {
		return nil
	}
	for _, t := range ts {
		ok := true
		for _, k := range keys {
			want := text(input[k])
			if want == "" || !t.has(k, want) {
				ok = false
				break
			}
		}
		if ok {
			return t
		}
	}
	return nil
}

func (t *Target) has(k, v string) bool {
	if text(t.Fields[k]) == v {
		return true
	}
	for _, res := range t.Results {
		art, _ := res["artifacts"].(map[string]any)
		if text(art[k]) == v {
			return true
		}
	}
	return false
}

func resultOf(a Activity) map[string]any {
	if a.Status == "skipped" || a.Output == nil {
		return nil
	}
	res := map[string]any{}
	for k, v := range a.Output {
		res[k] = v
	}
	res["status"] = a.Status
	return res
}

// stepRuns writes the first stage's steps: outside the loop one per node, inside one per target.
func stepRuns(cfg *FlowConfig, d *WorkflowDef, ex Execution, acts []Activity, run string, ts []*Target, base string) []*v1alpha1.StepRun {
	if d == nil {
		return nil
	}
	body := loopBody(d, cfg.Items)
	byNode := map[string]Activity{}
	for _, a := range acts {
		byNode[a.Name] = a
	}
	loopDone := cfg.Items != nil && over(byNode[cfg.Items.Node].Status)
	var out []*v1alpha1.StepRun
	for _, n := range d.Nodes {
		if !body[n.ID] {
			a, ok := byNode[n.ID]
			if !ok {
				continue
			}
			s := step(cfg, n, ex, run, "", base)
			fillFrom(cfg, s, n, resultOf(a), a.Status, a.StartedAt, a.CompletedAt)
			if a.Error != nil && s.Status.State == v1alpha1.Failed {
				s.Status.Reason = text(a.Error)
			}
			out = append(out, s)
			continue
		}
		// the iteration under way: AO adds an iteration's results when it ends, so a node's live
		// activity is the first item (in order) without a result for it
		live := ""
		if a, ok := byNode[n.ID]; ok && !over(a.Status) && a.Status != "skipped" {
			for _, t := range ts {
				if t.Results[n.ID] == nil {
					live = t.ID
					break
				}
			}
		}
		for _, t := range ts {
			s := step(cfg, n, ex, run, t.ID, base)
			res := t.Results[n.ID]
			status := text(res["status"])
			switch {
			case t.ID == live:
				a := byNode[n.ID]
				fillFrom(cfg, s, n, nil, a.Status, a.StartedAt, "")
				out = append(out, s)
				continue
			case res != nil:
			case loopDone || over(ex.Status):
				status = "skipped"
			default:
				status = "pending"
			}
			fillFrom(cfg, s, n, res, status, text(res["started"]), text(res["finished"]))
			out = append(out, s)
		}
	}
	return out
}

// stageSteps writes a later stage's steps, all about one target.
func stageSteps(cfg *FlowConfig, d *WorkflowDef, ex Execution, acts []Activity, run string, t *Target, base string) []*v1alpha1.StepRun {
	if d == nil {
		return nil
	}
	byNode := map[string]Activity{}
	for _, a := range acts {
		byNode[a.Name] = a
	}
	var out []*v1alpha1.StepRun
	for _, n := range d.Nodes {
		a, ok := byNode[n.ID]
		if !ok {
			continue
		}
		s := step(cfg, n, ex, run, t.ID, base)
		fillFrom(cfg, s, n, resultOf(a), a.Status, a.StartedAt, a.CompletedAt)
		out = append(out, s)
	}
	return out
}

func step(cfg *FlowConfig, n Node, ex Execution, run, item, base string) *v1alpha1.StepRun {
	name := "ao-" + short(ex.ID) + "-" + kube.Slug(strings.ReplaceAll(n.ID, "_", "-"))
	if item != "" {
		name += "-" + kube.Slug(item[strings.LastIndex(item, "/")+1:])
	}
	_, phaseOf := invertList(cfg.Phases)
	s := &v1alpha1.StepRun{
		TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "StepRun"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cfg.Namespace,
			Labels: map[string]string{v1alpha1.LabelSource: ConductorName, v1alpha1.LabelFlow: cfg.Name}},
		Spec: v1alpha1.StepRunSpec{Run: run, Step: n.ID, Name: n.Name, Phase: phaseOf[n.ID], Attempt: 1,
			Conductor: &v1alpha1.ConductorRef{Kind: "ao", Ref: ex.ID + "/" + n.ID, URL: execURL(base, ex.ID)}},
	}
	if item != "" {
		s.Spec.Inputs = map[string]string{InputItem: item}
	}
	return s
}

// fillFrom sets a step's state, times, outputs, ids, links and records from its result.
func fillFrom(cfg *FlowConfig, s *v1alpha1.StepRun, n Node, res map[string]any, status, started, finished string) {
	s.Status.State, s.Status.Reason = state(Activity{Status: status, NodeType: n.Type})
	s.Status.StartedAt = when(started)
	s.Status.FinishedAt = when(finished)
	if res == nil {
		return
	}
	art, _ := res["artifacts"].(map[string]any)
	s.Status.Outputs = flat(safe(art))
	if r, ok := res["evaluated_result"]; ok {
		if s.Status.Outputs == nil {
			s.Status.Outputs = map[string]string{}
		}
		s.Status.Outputs["result"] = text(r)
	}
	if js := text(res["job_status"]); js != "" && js != "successful" && s.Status.State == v1alpha1.Succeeded {
		s.Status.State, s.Status.Reason = v1alpha1.Failed, js
	}
	// "key=value" in failed: a step that makes something (has a role) and whose artifacts say so
	// failed, though its job succeeded
	_, roleOf := tektonflow.ParseList(cfg.Roles)
	for _, f := range cfg.Failed {
		if len(roleOf[n.ID]) == 0 {
			break
		}
		if k, v, ok := strings.Cut(f, "="); ok && s.Status.State == v1alpha1.Succeeded && text(art[strings.TrimSpace(k)]) == strings.TrimSpace(v) {
			s.Status.State, s.Status.Reason = v1alpha1.Failed, strings.TrimSpace(v)
			for _, r := range cfg.Reasons {
				if x := text(art[r]); x != "" {
					s.Status.Reason = x
					break
				}
			}
		}
	}
	s.Status.IDs = pickAs(art, cfg.IDs)
	if job := text(res["job_url"]); job != "" {
		s.Status.Links = append(s.Status.Links, v1alpha1.Link{Kind: "aap-job", URL: job, Label: uses(n)})
	}
	keys := make([]string, 0, len(cfg.Links))
	for k := range cfg.Links {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if u := text(art[k]); strings.HasPrefix(u, "http") {
			s.Status.Links = append(s.Status.Links, v1alpha1.Link{Kind: cfg.Links[k], URL: u})
		}
	}
	_, roles := tektonflow.ParseList(cfg.Roles)
	_, actors := tektonflow.ParseList(cfg.Actors)
	if r := roles[n.ID]; len(r) > 0 && s.Status.State == v1alpha1.Succeeded {
		rec := v1alpha1.Record{Role: r[0], IDs: s.Status.IDs}
		for _, l := range s.Status.Links {
			if l.Kind != "aap-job" {
				rec.URL = l.URL
				break
			}
		}
		if a := actors[n.ID]; len(a) > 0 {
			rec.Actor = &v1alpha1.Actor{Kind: "agent", Who: a[0]}
		}
		s.Status.Records = []v1alpha1.Record{rec}
	}
}

// rollup: the run is running while an execution runs, waits while a target waits for a person,
// failed when a target ended on a failure, otherwise succeeded once the first stage is over.
func rollup(cfg *FlowConfig, r *v1alpha1.Run, start Execution, joined []Execution, ts []*Target) {
	st, reason := execState(start.Status)
	running := st == v1alpha1.Running
	for _, ex := range joined {
		if s, _ := execState(ex.Status); s == v1alpha1.Running {
			running = true
		}
	}
	waiting, failed := 0, 0
	// a target merged (its merge step done, or a later stage started for it) and not yet through
	// the last stage is still being delivered
	_, roles := tektonflow.ParseList(cfg.Roles)
	final := cfg.Stages[len(cfg.Stages)-1].Workflow
	for _, t := range ts {
		merged, delivered, bad := false, len(cfg.Stages) < 2, false
		for node, res := range t.Results {
			if r := roles[node]; len(r) > 0 && r[0] == "merge" && text(res["status"]) == "completed" {
				merged = true
			}
			bad = bad || cfg.has(cfg.Failed, node)
		}
		for _, ex := range joined {
			if t.joinedBy(ex) {
				merged = true
				if ex.WorkflowName == final && over(ex.Status) {
					delivered = true
				}
			}
		}
		if merged && !delivered && !bad {
			running = true
		}
	}
	for _, t := range ts {
		w, f := false, false
		for node := range t.Results {
			w = w || cfg.has(cfg.Waiting, node)
			f = f || cfg.has(cfg.Failed, node)
		}
		// a later stage moved the target on: what it waited for happened
		if w && len(t.Results) > 0 {
			for _, ex := range joined {
				if ex.CreatedAt > start.CreatedAt && t.joinedBy(ex) {
					w = false
				}
			}
		}
		if f {
			failed++
		} else if w {
			waiting++
		}
	}
	switch {
	case running:
		r.Status.State, r.Status.Reason = v1alpha1.Running, ""
	case waiting > 0:
		r.Status.State, r.Status.Reason = v1alpha1.Waiting, fmt.Sprintf("%d waiting", waiting)
	case failed > 0:
		r.Status.State, r.Status.Reason = v1alpha1.Failed, fmt.Sprintf("%d failed", failed)
	default:
		r.Status.State, r.Status.Reason = st, reason
	}
	if !running && over(start.Status) {
		last := when(start.CompletedAt)
		for _, ex := range joined {
			if t := when(ex.CompletedAt); t != nil && (last == nil || t.After(last.Time)) {
				last = t
			}
		}
		if r.Status.State != v1alpha1.Waiting {
			r.Status.FinishedAt = last
		}
	}
}

func (t *Target) joinedBy(ex Execution) bool {
	for _, v := range ex.InputData {
		if s := text(v); s != "" && s == t.ID {
			return true
		}
	}
	return false
}

// pick keeps the scalar values of keys, as text; never anything that looks like a secret.
func pick(m map[string]any, keys []string) map[string]string {
	out := map[string]string{}
	for _, k := range keys {
		if secretKey.MatchString(k) {
			continue
		}
		if v := text(m[k]); v != "" && v != "n/a" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// pickAs keeps the values of the keys of names, under their names.
func pickAs(m map[string]any, names map[string]string) map[string]string {
	out := map[string]string{}
	for k, name := range names {
		for _, v := range pick(m, []string{k}) {
			out[name] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

var secretKey = regexp.MustCompile(`(?i)token|secret|password|passwd|credential`)

// safe drops secret-looking keys from an artifacts map.
func safe(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range m {
		if !secretKey.MatchString(k) {
			out[k] = v
		}
	}
	return out
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprint(int64(x))
		}
		return fmt.Sprint(x)
	case bool:
		return fmt.Sprint(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}
