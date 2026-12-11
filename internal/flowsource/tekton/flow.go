// Package tekton projects Tekton Pipelines into Flows: the Pipelines of a
// namespace annotated eagleeye.io/flow make up that flow, one stage each; their tasks are its
// steps. Everything comes from the Pipelines and a few eagleeye.io annotations.
package tekton

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
)

var (
	Pipeline = schema.GroupVersionKind{Group: "tekton.dev", Version: "v1", Kind: "Pipeline"}
	Task     = schema.GroupVersionKind{Group: "tekton.dev", Version: "v1", Kind: "Task"}
)

// Annotations.
const (
	AnnFlow        = "eagleeye.io/flow"
	AnnStage       = "eagleeye.io/stage"
	AnnJoinsOn     = "eagleeye.io/joins-on"
	AnnPhases      = "eagleeye.io/phases"
	AnnRoles       = "eagleeye.io/roles"
	AnnStartable   = "eagleeye.io/startable"
	AnnParams      = "eagleeye.io/params"
	AnnRefs        = "eagleeye.io/refs"
	AnnDocuments   = "eagleeye.io/documents"
	AnnLive        = "eagleeye.io/live"
	AnnLinks       = "eagleeye.io/links"
	AnnSandbox     = "eagleeye.io/sandbox"
	AnnResume      = "eagleeye.io/resume"
	LabelPhase     = "eagleeye.io/phase"
	AnnDelegates   = "eagleeye.io/delegates"
	AnnDelegateRef = "eagleeye.io/delegate-ref"
	AnnWaitsFor    = "eagleeye.io/waits-for"
	AnnWaitsOn     = "eagleeye.io/waits-on"
	Source         = "tekton"
)

// TaskInfo is what a step's Task says about itself.
type TaskInfo struct {
	Name        string
	Annotations map[string]string
}

// Tasks finds the Task a pipeline task uses (nil when it cannot be read).
type Tasks func(ns string, taskRef map[string]any) *TaskInfo

// Flows reads the namespace's Pipelines and projects those annotated eagleeye.io/flow. extra gives
// Pipelines more annotations (Pipeline name -> annotations, over their own), as configured for
// Pipelines EagleEye does not own; they are not written.
func Flows(ctx context.Context, c client.Reader, ns string, extra map[string]map[string]string) ([]*v1alpha1.Flow, error) {
	pls, err := kube.List(ctx, c, Pipeline, ns)
	if err != nil {
		return nil, err
	}
	for i := range pls {
		if add := extra[pls[i].GetName()]; len(add) > 0 {
			anns := pls[i].GetAnnotations()
			if anns == nil {
				anns = map[string]string{}
			}
			for k, v := range add {
				anns[k] = v
			}
			pls[i].SetAnnotations(anns)
		}
	}
	cache := map[string]*TaskInfo{}
	tasks := func(pns string, ref map[string]any) *TaskInfo {
		tns, name := pns, kube.Str(ref, "name")
		if kube.Str(ref, "resolver") == "cluster" {
			p := resolverParams(ref)
			if p["kind"] != "" && p["kind"] != "task" {
				return nil
			}
			tns, name = p["namespace"], p["name"]
		} else if kube.Str(ref, "resolver") != "" || (kube.Str(ref, "kind") != "" && kube.Str(ref, "kind") != "Task") {
			return nil
		}
		if name == "" || tns == "" {
			return nil
		}
		k := tns + "/" + name
		if t, ok := cache[k]; ok {
			return t
		}
		var t *TaskInfo
		if u, err := kube.Get(ctx, c, Task, tns, name); err == nil {
			t = &TaskInfo{Name: name, Annotations: u.GetAnnotations()}
		}
		cache[k] = t
		return t
	}
	return Project(pls, tasks), nil
}

func resolverParams(ref map[string]any) map[string]string {
	out := map[string]string{}
	for _, p := range kube.Slice(ref, "params") {
		m, _ := p.(map[string]any)
		out[kube.Str(m, "name")] = kube.Str(m, "value")
	}
	return out
}

// Project turns Pipelines into Flows, one per eagleeye.io/flow value.
func Project(pipelines []unstructured.Unstructured, tasks Tasks) []*v1alpha1.Flow {
	byFlow := map[string][]*unstructured.Unstructured{}
	for i := range pipelines {
		p := &pipelines[i]
		if f := p.GetAnnotations()[AnnFlow]; f != "" {
			byFlow[f] = append(byFlow[f], p)
		}
	}
	names := make([]string, 0, len(byFlow))
	for f := range byFlow {
		names = append(names, f)
	}
	sort.Strings(names)
	var out []*v1alpha1.Flow
	for _, name := range names {
		pls := byFlow[name]
		sort.SliceStable(pls, func(i, j int) bool {
			si, sj := stage(pls[i]), stage(pls[j])
			if si != sj {
				return si < sj
			}
			return pls[i].GetName() < pls[j].GetName()
		})
		out = append(out, project(name, pls, tasks))
	}
	return out
}

func stage(p *unstructured.Unstructured) int {
	n, err := strconv.Atoi(strings.TrimSpace(p.GetAnnotations()[AnnStage]))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// ParseList reads "a: x, y; b: z" into ordered keys and their values.
func ParseList(s string) (keys []string, values map[string][]string) {
	values = map[string][]string{}
	for _, part := range strings.Split(s, ";") {
		k, v, ok := strings.Cut(part, ":")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			continue
		}
		if _, seen := values[k]; !seen {
			keys = append(keys, k)
		}
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				values[k] = append(values[k], x)
			}
		}
	}
	return keys, values
}

// titled reads "title: value; title: value" (a value may hold colons, not commas), nil when empty.
func titled(s string) map[string]string {
	keys, values := ParseList(s)
	if len(keys) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, k := range keys {
		if len(values[k]) > 0 {
			out[k] = values[k][0]
		}
	}
	return out
}

// invert maps each value of a parsed list to its key.
func invert(s string) (keys []string, of map[string]string) {
	keys, values := ParseList(s)
	of = map[string]string{}
	for _, k := range keys {
		for _, v := range values[k] {
			of[v] = k
		}
	}
	return keys, of
}

var taskRef = regexp.MustCompile(`\$\(tasks\.([a-z0-9]([-a-z0-9]*[a-z0-9])?)\.`)

// Words turns a task name into words: create-branch -> Create branch.
func Words(s string) string {
	s = strings.ReplaceAll(s, "-", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func project(name string, pls []*unstructured.Unstructured, tasks Tasks) *v1alpha1.Flow {
	f := &v1alpha1.Flow{
		TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Flow"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: pls[0].GetNamespace(),
			Labels: map[string]string{v1alpha1.LabelSource: Source}},
		Spec: v1alpha1.FlowSpec{Source: Source},
	}
	used := map[string]bool{}
	phaseSeen := map[string]bool{}
	addPhase := func(p string) {
		if p != "" && !phaseSeen[p] {
			phaseSeen[p] = true
			f.Spec.Phases = append(f.Spec.Phases, p)
		}
	}
	var prevEnds []string
	for _, p := range pls {
		ann := p.GetAnnotations()
		st := v1alpha1.FlowStage{Stage: stage(p), Pipeline: p.GetName(), JoinsOn: ann[AnnJoinsOn],
			Startable: ann[AnnStartable] == "true", Title: kube.Str(p.Object, "spec", "displayName")}
		if st.Title == "" {
			st.Title = Words(p.GetName())
		}
		// what a run of this stage works on (project, change, issue...): where its params say it
		if refKeys, refs := ParseList(ann[AnnRefs]); len(refKeys) > 0 {
			st.Refs = map[string]string{}
			for _, k := range refKeys {
				if len(refs[k]) > 0 {
					st.Refs[k] = refs[k][0]
				}
			}
		}
		// the documents a run of this stage writes (a brief, a report...): title -> where; what it
		// reports as it happens: title -> the prefix of its log lines; where it is seen in other
		// tools: title -> URL, each with ${param} filled from the run's params
		st.Documents, st.Live, st.Links = titled(ann[AnnDocuments]), titled(ann[AnnLive]), titled(ann[AnnLinks])
		// the sandbox its agent works in (its key), and how a run blocked there is continued
		st.Sandbox, st.Resume = strings.TrimSpace(ann[AnnSandbox]), titled(ann[AnnResume])
		_, fills := ParseList(ann[AnnParams])
		for _, x := range kube.Slice(p.Object, "spec", "params") {
			m, _ := x.(map[string]any)
			d, has := m["default"]
			fp := v1alpha1.FlowParam{Name: kube.Str(m, "name"), Description: kube.Str(m, "description"), Default: text(d), Required: !has}
			if v := fills[fp.Name]; len(v) > 0 {
				fp.From = v[0]
			}
			st.Params = append(st.Params, fp)
		}
		f.Spec.Stages = append(f.Spec.Stages, st)
		// $(params.X) shown as X's default
		var pairs []string
		for _, prm := range st.Params {
			if prm.Default != "" {
				pairs = append(pairs, "$(params."+prm.Name+")", prm.Default)
			}
		}
		defaults := strings.NewReplacer(pairs...)

		phaseKeys, phaseOf := invert(ann[AnnPhases])
		for _, k := range phaseKeys {
			addPhase(k)
		}
		roleOf := map[string]string{} // "task: role; ..."
		roleTasks, roles := ParseList(ann[AnnRoles])
		for _, task := range roleTasks {
			if len(roles[task]) > 0 {
				roleOf[task] = roles[task][0]
			}
		}

		ids := map[string]string{} // pipeline task -> step id
		idOf := func(task string) string {
			if id, ok := ids[task]; ok {
				return id
			}
			id := task
			if used[id] {
				id = p.GetName() + "-" + task
			}
			used[id] = true
			ids[task] = id
			return id
		}
		var steps []v1alpha1.FlowStepDef
		hasNext := map[string]bool{}
		read := func(list []any, finally bool) {
			for _, x := range list {
				t, _ := x.(map[string]any)
				task := kube.Str(t, "name")
				s := v1alpha1.FlowStepDef{ID: idOf(task), Name: kube.Str(t, "displayName"), Description: kube.Str(t, "description"),
					Stage: st.Stage, Pipeline: p.GetName(), Task: task, Finally: finally, Role: roleOf[task], Phase: phaseOf[task]}
				if s.Name == "" {
					s.Name = Words(task)
				}
				if l := kube.Str(t, "taskSpec", "metadata", "labels", LabelPhase); l != "" {
					s.Phase = l
				}
				ref := kube.Map(t, "taskRef")
				switch {
				case kube.Str(ref, "kind") == "ApprovalTask":
					s.Gate, s.Uses = true, "approval"
				case ref != nil:
					s.Uses = kube.Str(ref, "name")
					if s.Uses == "" {
						s.Uses = resolverParams(ref)["name"]
					}
					if ti := tasks(p.GetNamespace(), ref); ti != nil {
						if tool := ti.Annotations[AnnDelegates]; tool != "" {
							d := &v1alpha1.Delegation{Tool: tool}
							if pn := ti.Annotations[AnnDelegateRef]; pn != "" {
								d.Ref = defaults.Replace(paramValue(t, pn))
							}
							s.Delegates = d
						}
					}
				}
				for _, w := range kube.Slice(t, "when") {
					s.When = append(s.When, when(w))
				}
				for _, mp := range kube.Slice(t, "matrix", "params") {
					m, _ := mp.(map[string]any)
					s.Matrix = append(s.Matrix, kube.Str(m, "name"))
				}
				// edges: runAfter, and the tasks whose results it reads
				after := map[string]bool{}
				var order []string
				add := func(task string) {
					if !after[task] && task != s.Task {
						after[task] = true
						order = append(order, task)
					}
				}
				for _, a := range kube.Slice(t, "runAfter") {
					add(fmt.Sprint(a))
				}
				raw, _ := json.Marshal(map[string]any{"p": t["params"], "w": t["when"], "m": t["matrix"]})
				for _, m := range taskRef.FindAllStringSubmatch(string(raw), -1) {
					add(m[1])
				}
				label := ""
				if len(s.When) > 0 {
					label = "if"
				}
				for _, a := range order {
					s.After = append(s.After, v1alpha1.FlowEdge{Step: idOf(a), Label: label})
					hasNext[a] = true
				}
				steps = append(steps, s)
			}
		}
		read(kube.Slice(p.Object, "spec", "tasks"), false)
		nTasks := len(steps)
		read(kube.Slice(p.Object, "spec", "finally"), true)

		// the action a person takes before this stage starts: a step of its own
		if w := ann[AnnWaitsFor]; w != "" && len(prevEnds) > 0 {
			id := kube.Slug(w)
			if used[id] {
				id = p.GetName() + "-" + id
			}
			used[id] = true
			ws := v1alpha1.FlowStepDef{ID: id, Name: w, Stage: st.Stage, Pipeline: p.GetName(), Gate: true,
				Phase: phaseOf[id], Wait: &v1alpha1.FlowWait{On: ann[AnnWaitsOn]}}
			for _, e := range prevEnds {
				ws.After = append(ws.After, v1alpha1.FlowEdge{Step: e})
			}
			prevEnds = []string{id}
			steps = append([]v1alpha1.FlowStepDef{ws}, steps...)
			nTasks++
		}
		var ends []string // the stage's last steps: those nothing follows, or its finally tasks
		for i := range steps[:nTasks] {
			if steps[i].Wait == nil && !hasNext[steps[i].Task] {
				ends = append(ends, steps[i].ID)
			}
		}
		for i := range steps {
			s := &steps[i]
			switch {
			case s.Finally:
				for _, e := range ends {
					s.After = append(s.After, v1alpha1.FlowEdge{Step: e, Label: "finally"})
				}
			case s.Wait == nil && len(s.After) == 0 && len(prevEnds) > 0:
				label := "next stage"
				if st.JoinsOn != "" {
					label = "same " + st.JoinsOn
				}
				for _, e := range prevEnds {
					s.After = append(s.After, v1alpha1.FlowEdge{Step: e, Label: label})
				}
			}
		}
		if nTasks < len(steps) {
			ends = nil
			for _, s := range steps[nTasks:] {
				ends = append(ends, s.ID)
			}
		}
		prevEnds = ends
		for _, s := range steps {
			addPhase(s.Phase)
		}
		f.Spec.Steps = append(f.Spec.Steps, steps...)
	}
	return f
}

func paramValue(t map[string]any, name string) string {
	for _, x := range kube.Slice(t, "params") {
		m, _ := x.(map[string]any)
		if kube.Str(m, "name") == name {
			return text(m["value"])
		}
	}
	return ""
}

// when renders a when expression in the conductor's words.
func when(x any) string {
	m, _ := x.(map[string]any)
	if c := kube.Str(m, "cel"); c != "" {
		return c
	}
	var vals []string
	for _, v := range kube.Slice(m, "values") {
		vals = append(vals, fmt.Sprint(v))
	}
	return strings.TrimSpace(fmt.Sprintf("%s %s %s", kube.Str(m, "input"), kube.Str(m, "operator"), strings.Join(vals, ", ")))
}

// text renders a param value: strings as they are, arrays and objects as JSON.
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
