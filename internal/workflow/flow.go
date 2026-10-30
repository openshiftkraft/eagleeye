package workflow

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/google/cel-go/cel"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/engine"
)

// ExprVars are the names a workflow's expressions can read:
//   - run: the run (name, inputs, started, trigger);
//   - inputs: the run's inputs by name;
//   - app: the app the run is for;
//   - obj: the object the step observes;
//   - item: the element of the step's forEach;
//   - steps: the steps so far by id (state, record, item);
//   - environments: the workflow's environments.
var ExprVars = []string{"run", "inputs", "app", "obj", "item", "steps", "environments"}

var exprEnv *cel.Env

func init() {
	var opts []cel.EnvOption
	for _, v := range ExprVars {
		opts = append(opts, cel.Variable(v, cel.DynType))
	}
	env, err := cel.NewEnv(opts...)
	if err != nil {
		panic(err)
	}
	exprEnv = env
}

// CheckExpr reports what is wrong with a CEL expression; empty is valid.
func CheckExpr(expr string) error {
	if strings.TrimSpace(expr) == "" {
		return nil
	}
	if _, iss := exprEnv.Compile(expr); iss.Err() != nil {
		return fmt.Errorf("%s", strings.ReplaceAll(iss.Err().Error(), "\n", " "))
	}
	return nil
}

// CheckFlow validates a workflow's graph: errors make it unusable, warnings point at what is
// probably a mistake (unreachable steps).
func CheckFlow(sp *v1alpha1.WorkflowSpec) (errs []error, warnings []string) {
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	expr := func(at, e string) {
		if err := CheckExpr(e); err != nil {
			add("%s: %v", at, err)
		}
	}
	binding := func(at string, b *v1alpha1.Binding, need func(engine.Type) (bool, string)) {
		if err := engine.CheckBinding(b, sp.Engines); err != nil {
			add("%s: %v", at, err)
			return
		}
		if need != nil {
			t, _ := engine.TypeOf(b.Engine, sp.Engines)
			if ok, what := need(t); !ok {
				add("%s: engine %q (%s) %s", at, b.Engine, t.Name, what)
			}
		}
	}

	for name, e := range sp.Engines {
		if _, ok := engine.Types[e.Type]; !ok {
			add("engines.%s: unknown type %q", name, e.Type)
		}
	}
	seenInput := map[string]bool{}
	for i, in := range sp.Inputs {
		if in.Name == "" || seenInput[in.Name] {
			add("inputs[%d]: empty or duplicate name %q", i, in.Name)
		}
		seenInput[in.Name] = true
	}
	seenEnv := map[string]bool{}
	for i, e := range sp.Environments {
		at := fmt.Sprintf("environments[%d] (%s)", i, e.Name)
		if e.Name == "" || seenEnv[e.Name] {
			add("%s: empty or duplicate name", at)
		}
		seenEnv[e.Name] = true
		if e.Deploy.Engine != "" {
			binding(at+" deploy", &e.Deploy, func(t engine.Type) (bool, string) { return t.CanDeploy, "does not report deployments" })
		}
	}

	if len(sp.Steps) == 0 {
		add("steps: a workflow needs at least one step")
		return errs, warnings
	}
	ids := map[string]int{}
	for i, s := range sp.Steps {
		if s.ID == "" {
			add("steps[%d]: id is empty", i)
		} else if _, dup := ids[s.ID]; dup {
			add("steps[%d]: duplicate id %q", i, s.ID)
		}
		ids[s.ID] = i
	}
	start := sp.Start
	if start == "" {
		start = sp.Steps[0].ID
	} else if _, ok := ids[start]; !ok {
		add("start: no step %q", start)
	}

	for i, s := range sp.Steps {
		at := fmt.Sprintf("steps[%d] (%s)", i, s.ID)
		if s.Name == "" {
			add("%s: name is empty", at)
		}
		if s.Run != nil {
			binding(at+" run", s.Run, nil)
		}
		if o := s.Observe; o != nil {
			t, ok := engine.TypeOf(o.Engine, sp.Engines)
			switch {
			case !ok:
				add("%s observe: engine %q is not declared in engines", at, o.Engine)
			case !slices.Contains(t.Objects, o.Object):
				add("%s observe: engine %q (%s) reads %s, not %q", at, o.Engine, t.Name, strings.Join(t.Objects, ", "), o.Object)
			}
			expr(at+" observe.match", o.Match)
		}
		if g := s.Gate; g != nil {
			binding(at+" gate", &g.Binding, func(t engine.Type) (bool, string) { return t.HasGates, "holds no gates" })
			if !slices.Contains(GateKinds, g.Kind) {
				add("%s gate: kind %q is not one of %v", at, g.Kind, GateKinds)
			}
			expr(at+" gate.when", g.When)
		}
		if s.Run == nil && s.Observe == nil && s.Gate == nil {
			add("%s: says nothing about where it happens (run, observe or gate)", at)
		}
		expr(at+" forEach", s.ForEach)
		if r := s.State; r != nil {
			for k, e := range map[string]string{"running": r.Running, "waiting": r.Waiting, "done": r.Done, "failed": r.Failed, "skipped": r.Skipped} {
				expr(at+" state."+k, e)
			}
		}
		if r := s.Record; r != nil {
			expr(at+" record.title", r.Title)
			expr(at+" record.url", r.URL)
			expr(at+" record.actor", r.Actor)
			for k, e := range r.Fields {
				expr(at+" record.fields."+k, e)
			}
		}
		defaults := 0
		for j, n := range s.Next {
			nat := fmt.Sprintf("%s next[%d]", at, j)
			if _, ok := ids[n.To]; !ok {
				add("%s: no step %q", nat, n.To)
			}
			if n.When == "" {
				defaults++
			}
			expr(nat+" when", n.When)
		}
		if defaults > 1 {
			add("%s next: %d transitions without when; one default at most", at, defaults)
		}
	}

	// steps the flow never reaches from its start
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		i, ok := ids[id]
		if !ok || seen[id] {
			return
		}
		seen[id] = true
		for _, n := range sp.Steps[i].Next {
			walk(n.To)
		}
	}
	walk(start)
	var unreached []string
	for _, s := range sp.Steps {
		if s.ID != "" && !seen[s.ID] {
			unreached = append(unreached, s.ID)
		}
	}
	sort.Strings(unreached)
	for _, id := range unreached {
		warnings = append(warnings, fmt.Sprintf("step %q is never reached from %q", id, start))
	}
	return errs, warnings
}
