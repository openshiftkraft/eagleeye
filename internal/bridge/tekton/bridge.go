// Package tekton is the bridge from Tekton to the contract: it reads the
// PipelineRuns of a flow's Pipelines and their TaskRuns, and writes what happened as a Run and
// StepRuns. It only reads Tekton. Stages of a flow join the run of the earlier stages by the id
// their Pipeline names (eagleeye.io/joins-on).
package tekton

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	tadapter "github.com/openshiftkraft/eagleeye/internal/adapter/tekton"
)

var (
	TaskRun   = schema.GroupVersionKind{Group: "tekton.dev", Version: "v1", Kind: "TaskRun"}
	CustomRun = schema.GroupVersionKind{Group: "tekton.dev", Version: "v1beta1", Kind: "CustomRun"}
)

const (
	Name = "tekton-bridge"

	labelPipeline = "tekton.dev/pipeline"
	annResults    = "results.tekton.dev/record"
	pac           = "pipelinesascode.tekton.dev/"
	// Stamps a producer can put on a PipelineRun: who started it, and ids (eagleeye.io/id.<name>).
	annActor     = "eagleeye.io/actor"
	labelStarted = "eagleeye.io/started-by"
	idPrefix     = "eagleeye.io/id."
	// The result a task gives its records in.
	resultRecord = "EAGLEEYE_RECORD"
)

// Input is what the bridge reads in one namespace.
type Input struct {
	Flows        []*v1alpha1.Flow
	PipelineRuns []unstructured.Unstructured
	TaskRuns     map[string]*unstructured.Unstructured // by name
	CustomRuns   map[string]*unstructured.Unstructured
	// Runs already recorded: later stages join them even once earlier PipelineRuns are pruned.
	Runs       []v1alpha1.Run
	ConsoleURL string
}

// Observe reads namespace ns and returns its Runs and StepRuns.
func Observe(ctx context.Context, c client.Reader, ns string, flows []*v1alpha1.Flow, consoleURL string) ([]client.Object, error) {
	if len(flows) == 0 {
		return nil, nil
	}
	in := Input{Flows: flows, ConsoleURL: consoleURL, TaskRuns: map[string]*unstructured.Unstructured{},
		CustomRuns: map[string]*unstructured.Unstructured{}}
	var err error
	if in.PipelineRuns, err = kube.List(ctx, c, tadapter.PipelineRun, ns); err != nil {
		return nil, err
	}
	for gvk, into := range map[schema.GroupVersionKind]map[string]*unstructured.Unstructured{TaskRun: in.TaskRuns, CustomRun: in.CustomRuns} {
		l, err := kube.List(ctx, c, gvk, ns)
		if err != nil && !apierrors.IsNotFound(err) && !meta.IsNoMatchError(err) {
			return nil, err
		}
		for i := range l {
			into[l[i].GetName()] = &l[i]
		}
	}
	var runs v1alpha1.RunList
	if err := c.List(ctx, &runs, client.InNamespace(ns), client.MatchingLabels{v1alpha1.LabelSource: Name}); err != nil {
		return nil, err
	}
	in.Runs = runs.Items
	rs, ss := Bridge(in)
	out := make([]client.Object, 0, len(rs)+len(ss))
	for _, r := range rs {
		out = append(out, r)
	}
	for _, s := range ss {
		out = append(out, s)
	}
	return out, nil
}

type stageOf struct {
	flow  *v1alpha1.Flow
	stage v1alpha1.FlowStage
}

// Bridge turns the PipelineRuns of flow Pipelines into Runs and StepRuns.
func Bridge(in Input) ([]*v1alpha1.Run, []*v1alpha1.StepRun) {
	stages := map[string]stageOf{}
	for _, f := range in.Flows {
		for _, st := range f.Spec.Stages {
			stages[st.Pipeline] = stageOf{f, st}
		}
	}
	type prOf struct {
		pr *unstructured.Unstructured
		at stageOf
	}
	var prs []prOf
	for i := range in.PipelineRuns {
		pr := &in.PipelineRuns[i]
		if at, ok := stages[pr.GetLabels()[labelPipeline]]; ok {
			prs = append(prs, prOf{pr, at})
		}
	}
	sort.SliceStable(prs, func(i, j int) bool {
		if prs[i].at.stage.Stage != prs[j].at.stage.Stage {
			return prs[i].at.stage.Stage < prs[j].at.stage.Stage
		}
		ti, tj := prs[i].pr.GetCreationTimestamp(), prs[j].pr.GetCreationTimestamp()
		if !ti.Equal(&tj) {
			return ti.Before(&tj)
		}
		return prs[i].pr.GetName() < prs[j].pr.GetName()
	})

	runs := map[string]*v1alpha1.Run{}
	var order []string
	existing := map[string]*v1alpha1.Run{}
	index := map[string]string{} // flow|id=value -> run
	for i := range in.Runs {
		r := &in.Runs[i]
		existing[r.Name] = r
		for k, v := range r.Status.IDs {
			index[r.Spec.Flow+"|"+k+"="+v] = r.Name
		}
	}
	get := func(name string) *v1alpha1.Run {
		if r, ok := runs[name]; ok {
			return r
		}
		r := &v1alpha1.Run{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Run"}}
		if old, ok := existing[name]; ok { // keep what earlier, pruned PipelineRuns recorded
			r.Spec = *old.Spec.DeepCopy()
			r.Status.Executions = append(r.Status.Executions, old.Status.Executions...)
			r.Status.IDs = old.Status.IDs
		}
		r.Name = name
		runs[name] = r
		order = append(order, name)
		return r
	}

	var steps []*v1alpha1.StepRun
	seen := map[string]*runSeen{}
	for _, x := range prs {
		pr, f, st := x.pr, x.at.flow, x.at.stage
		ids := prIDs(pr, st.JoinsOn)
		name := pr.GetName()
		if st.Stage > 1 && st.JoinsOn != "" {
			if r, ok := index[f.Name+"|"+st.JoinsOn+"="+ids[st.JoinsOn]]; ok && ids[st.JoinsOn] != "" {
				name = r
			}
		}
		r := get(name)
		r.Namespace = pr.GetNamespace()
		r.Labels = map[string]string{v1alpha1.LabelFlow: f.Name, v1alpha1.LabelSource: Name}
		url := consoleURL(in.ConsoleURL, pr.GetNamespace(), "tekton.dev~v1~PipelineRun", pr.GetName())
		if name == pr.GetName() { // the run starts with this PipelineRun
			r.Spec.Flow = f.Name
			r.Spec.Inputs = params(kube.Slice(pr.Object, "spec", "params"))
			r.Spec.Actor = actor(pr)
			r.Spec.Conductor = &v1alpha1.ConductorRef{Kind: "tekton", Ref: pr.GetNamespace() + "/" + pr.GetName(), URL: url}
		}
		exec := v1alpha1.Execution{Engine: "tekton", Flow: st.Pipeline, ID: pr.GetNamespace() + "/" + pr.GetName(), URL: url,
			State: tadapter.State(pr.Object), StartedAt: kube.Time(pr.Object, "status", "startTime")}
		r.Status.Executions = upsertExec(r.Status.Executions, exec)

		mine := stepRuns(in, pr, f, name)
		steps = append(steps, mine...)
		rs := seen[name]
		if rs == nil {
			rs = &runSeen{flow: f, stages: map[string]stageRun{}}
			seen[name] = rs
		}
		rs.stages[st.Pipeline] = stageRun{state: exec.State, started: exec.StartedAt,
			finished: kube.Time(pr.Object, "status", "completionTime"), actor: actor(pr)}
		for _, s := range mine {
			rs.records = append(rs.records, s.Status.Records...)
		}
		for _, s := range mine {
			for k, v := range s.Status.IDs {
				if _, ok := ids[k]; !ok {
					ids[k] = v
				}
			}
		}
		if r.Status.IDs == nil {
			r.Status.IDs = map[string]string{}
		}
		for k, v := range ids {
			if _, ok := r.Status.IDs[k]; !ok && v != "" {
				r.Status.IDs[k] = v
			}
			index[f.Name+"|"+k+"="+v] = name
		}
	}

	out := make([]*v1alpha1.Run, 0, len(order))
	for _, name := range order {
		r := runs[name]
		sort.SliceStable(r.Status.Executions, func(i, j int) bool {
			a, b := r.Status.Executions[i].StartedAt, r.Status.Executions[j].StartedAt
			return a != nil && (b == nil || a.Before(b))
		})
		var states []v1alpha1.State
		for _, e := range r.Status.Executions {
			states = append(states, e.State)
		}
		r.Status.State = v1alpha1.Worst(states...)
		if len(r.Status.Executions) > 0 {
			r.Status.StartedAt = r.Status.Executions[0].StartedAt
		}
		if rs := seen[name]; rs != nil {
			for _, e := range r.Status.Executions { // stages recorded by earlier, pruned PipelineRuns
				if _, ok := rs.stages[e.Flow]; !ok {
					rs.stages[e.Flow] = stageRun{state: e.State, started: e.StartedAt}
				}
			}
			w := waits(r, rs)
			steps = append(steps, w...)
			for _, s := range w {
				if s.Status.State == v1alpha1.Waiting {
					r.Status.State = v1alpha1.Worst(r.Status.State, v1alpha1.Waiting)
				}
			}
		}
		out = append(out, r)
	}
	return out, steps
}

// runSeen is what one round saw of a run: its flow, its stages' executions, its records.
type runSeen struct {
	flow    *v1alpha1.Flow
	stages  map[string]stageRun // by pipeline
	records []v1alpha1.Record
}

type stageRun struct {
	state             v1alpha1.State
	started, finished *metav1.Time
	actor             *v1alpha1.Actor
}

// waits are the StepRuns of the run's waits between stages: Waiting once
// the stage before has succeeded, done when the stage after has started (by whom it says).
func waits(r *v1alpha1.Run, rs *runSeen) []*v1alpha1.StepRun {
	var out []*v1alpha1.StepRun
	for _, d := range rs.flow.Spec.Steps {
		if d.Wait == nil {
			continue
		}
		var before *stageRun
		for _, st := range rs.flow.Spec.Stages {
			if sr, ok := rs.stages[st.Pipeline]; ok && st.Stage == d.Stage-1 && sr.state == v1alpha1.Succeeded {
				sr := sr
				before = &sr
			}
		}
		after, started := rs.stages[d.Pipeline]
		if before == nil && !started {
			continue
		}
		s := &v1alpha1.StepRun{
			TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "StepRun"},
			ObjectMeta: metav1.ObjectMeta{Name: r.Name + "-" + d.ID, Namespace: r.Namespace, Labels: map[string]string{
				v1alpha1.LabelRun: r.Name, v1alpha1.LabelFlow: rs.flow.Name, v1alpha1.LabelSource: Name}},
			Spec: v1alpha1.StepRunSpec{Run: r.Name, Step: d.ID, Name: d.Name, Phase: d.Phase, Attempt: 1},
		}
		s.Status.State = v1alpha1.Waiting
		if before != nil {
			s.Status.StartedAt = before.finished
		}
		if started {
			s.Status.State, s.Status.FinishedAt = v1alpha1.Succeeded, after.started
			if after.actor != nil {
				s.Status.Records = []v1alpha1.Record{{Role: "action", Title: d.Name, Actor: after.actor}}
			}
		}
		// where the action happens: the latest record it is about (the branch, the MR)
		for i := len(rs.records) - 1; i >= 0 && d.Wait.On != ""; i-- {
			if rec := rs.records[i]; rec.Role == d.Wait.On && rec.URL != "" {
				s.Status.Links = []v1alpha1.Link{{Kind: rec.Role, URL: rec.URL, Label: rec.Title}}
				break
			}
		}
		out = append(out, s)
	}
	return out
}

func upsertExec(list []v1alpha1.Execution, e v1alpha1.Execution) []v1alpha1.Execution {
	for i := range list {
		if list[i].ID == e.ID {
			list[i] = e
			return list
		}
	}
	return append(list, e)
}

func consoleURL(base, ns, kind, name string) string {
	if base == "" {
		return ""
	}
	return fmt.Sprintf("%s/k8s/ns/%s/%s/%s", strings.TrimRight(base, "/"), ns, kind, name)
}

// prIDs are the ids a PipelineRun carries: Pipelines as Code's (sha, branch, mr), stamps
// (eagleeye.io/id.<name>), and the param named like the stage's join id.
func prIDs(pr *unstructured.Unstructured, joinsOn string) map[string]string {
	ids := map[string]string{}
	ann := pr.GetAnnotations()
	labels := pr.GetLabels()
	if v := ann[pac+"sha"]; v != "" {
		ids["sha"] = v
	}
	if v := ann[pac+"source-branch"]; v != "" {
		ids["branch"] = strings.TrimPrefix(v, "refs/heads/")
	}
	if v := ann[pac+"pull-request"]; v != "" {
		ids["mr"] = v
	}
	for _, m := range []map[string]string{labels, ann} {
		for k, v := range m {
			if id, ok := strings.CutPrefix(k, idPrefix); ok && v != "" {
				ids[id] = v
			}
		}
	}
	if joinsOn != "" && ids[joinsOn] == "" {
		for k, v := range params(kube.Slice(pr.Object, "spec", "params")) {
			if strings.EqualFold(k, joinsOn) {
				ids[joinsOn] = v
			}
		}
	}
	return ids
}

func actor(pr *unstructured.Unstructured) *v1alpha1.Actor {
	for _, who := range []string{pr.GetAnnotations()[annActor], pr.GetLabels()[labelStarted], pr.GetAnnotations()[pac+"sender"]} {
		if who != "" {
			return &v1alpha1.Actor{Kind: "person", Who: who}
		}
	}
	return nil
}

// params reads [{name, value}] into a map; arrays and objects as JSON.
func params(list []any) map[string]string {
	if len(list) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, x := range list {
		m, _ := x.(map[string]any)
		out[kube.Str(m, "name")] = text(m["value"])
	}
	return out
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// stepRuns are the StepRuns of one PipelineRun: one per TaskRun or CustomRun it made, one per
// task it skipped.
func stepRuns(in Input, pr *unstructured.Unstructured, f *v1alpha1.Flow, run string) []*v1alpha1.StepRun {
	pipeline := pr.GetLabels()[labelPipeline]
	def := func(task string) v1alpha1.FlowStepDef {
		for _, s := range f.Spec.Steps {
			if s.Pipeline == pipeline && s.Task == task {
				return s
			}
		}
		return v1alpha1.FlowStepDef{ID: task, Name: task}
	}
	ns := pr.GetNamespace()
	newStep := func(name, task string) *v1alpha1.StepRun {
		d := def(task)
		return &v1alpha1.StepRun{
			TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "StepRun"},
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{
				v1alpha1.LabelRun: run, v1alpha1.LabelFlow: f.Name, v1alpha1.LabelSource: Name}},
			Spec: v1alpha1.StepRunSpec{Run: run, Step: d.ID, Name: d.Name, Phase: d.Phase, Attempt: 1},
		}
	}
	var out []*v1alpha1.StepRun
	for _, x := range kube.Slice(pr.Object, "status", "childReferences") {
		ref, _ := x.(map[string]any)
		name, task := kube.Str(ref, "name"), kube.Str(ref, "pipelineTaskName")
		s := newStep(name, task)
		kind, gvk, obj := "TaskRun", "tekton.dev~v1~TaskRun", in.TaskRuns[name]
		if kube.Str(ref, "kind") == "CustomRun" {
			kind, gvk, obj = "CustomRun", "tekton.dev~v1beta1~CustomRun", in.CustomRuns[name]
		}
		url := consoleURL(in.ConsoleURL, ns, gvk, name)
		s.Spec.Conductor = &v1alpha1.ConductorRef{Kind: "tekton", Ref: ns + "/" + name, URL: url}
		if url != "" {
			s.Status.Links = []v1alpha1.Link{{Kind: strings.ToLower(kind), URL: url}}
		}
		s.Status.State = v1alpha1.Pending
		if obj != nil {
			fill(s, obj, kind, def(task), url)
		}
		out = append(out, s)
	}
	for _, x := range kube.Slice(pr.Object, "status", "skippedTasks") {
		m, _ := x.(map[string]any)
		task := kube.Str(m, "name")
		s := newStep(pr.GetName()+"-"+task, task)
		s.Status.State, s.Status.Reason = v1alpha1.Skipped, kube.Str(m, "reason")
		out = append(out, s)
	}
	return out
}

// fill sets a StepRun from its TaskRun or CustomRun.
func fill(s *v1alpha1.StepRun, obj *unstructured.Unstructured, kind string, d v1alpha1.FlowStepDef, url string) {
	s.Status.State = tadapter.State(obj.Object)
	if kind == "CustomRun" && s.Status.State == v1alpha1.Running {
		s.Status.State = v1alpha1.Waiting // an approval, waiting for a person
	}
	if s.Status.State == v1alpha1.Failed {
		_, s.Status.Reason = kube.Condition(obj.Object, "Succeeded")
	}
	s.Status.StartedAt = kube.Time(obj.Object, "status", "startTime")
	s.Status.FinishedAt = kube.Time(obj.Object, "status", "completionTime")
	s.Spec.Attempt = len(kube.Slice(obj.Object, "status", "retriesStatus")) + 1
	s.Spec.Inputs = params(kube.Slice(obj.Object, "spec", "params"))
	results := kube.Slice(obj.Object, "status", "results")
	s.Status.Outputs = params(results)
	s.Status.IDs, s.Status.Records = recordsOf(s.Status.Outputs, d, url)
	if a := obj.GetAnnotations()[annResults]; a != "" {
		s.Status.Archive = &v1alpha1.ArchiveRef{Kind: "tekton-results", Name: a}
	}
}

// recordsOf reads a task's ids and records from its results: an
// EAGLEEYE_RECORD result first, then Chains type hints, then the step itself with its role.
func recordsOf(out map[string]string, d v1alpha1.FlowStepDef, url string) (map[string]string, []v1alpha1.Record) {
	ids := map[string]string{}
	set := func(k, v string) {
		if v != "" && ids[k] == "" {
			ids[k] = v
		}
	}
	var recs []v1alpha1.Record
	if raw := out[resultRecord]; raw != "" {
		var many []v1alpha1.Record
		var one v1alpha1.Record
		if err := json.Unmarshal([]byte(raw), &many); err != nil {
			if json.Unmarshal([]byte(raw), &one) == nil {
				many = []v1alpha1.Record{one}
			}
		}
		for _, r := range many {
			if r.URL == "" {
				r.URL = url
			}
			for k, v := range r.IDs {
				set(k, v)
			}
			recs = append(recs, r)
		}
	}
	set("digest", out["IMAGE_DIGEST"])
	set("image", out["IMAGE_URL"])
	set("sha", out["COMMIT"])
	for k, v := range out {
		if strings.HasSuffix(k, "_ARTIFACT_OUTPUTS") || strings.HasSuffix(k, "_ARTIFACT_OUTPUT") {
			var a struct{ URI, Digest string }
			if json.Unmarshal([]byte(v), &a) == nil {
				set("image", a.URI)
				set("digest", a.Digest)
			}
		}
	}
	if len(recs) == 0 {
		switch {
		case out["IMAGE_URL"] != "":
			role := d.Role
			if role == "" {
				role = "build"
			}
			recs = append(recs, v1alpha1.Record{Role: role, Title: out["IMAGE_URL"], URL: url,
				IDs: map[string]string{"image": out["IMAGE_URL"], "digest": out["IMAGE_DIGEST"]}})
		case d.Role != "":
			r := v1alpha1.Record{Role: d.Role, Title: d.Name, URL: url}
			if len(ids) > 0 {
				r.IDs = map[string]string{}
				for k, v := range ids {
					r.IDs[k] = v
				}
			}
			recs = append(recs, r)
		}
	}
	if len(ids) == 0 {
		ids = nil
	}
	return ids, recs
}
