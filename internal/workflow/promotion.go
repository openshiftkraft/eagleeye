package workflow

import (
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/engine"
)

// GateKinds is the gate vocabulary the UI understands; each tool's gates map onto it.
var GateKinds = []string{"approval", "check", "health", "identity", "policy", "window"}

// TemplateVars are the placeholders bindings may use, filled per app and environment.
var TemplateVars = []string{"app", "env", "guid", "project"}

var placeholder = regexp.MustCompile(`\{\{\s*([a-zA-Z]+)\s*\}\}`)

// Render fills a binding's ref templates ({{app}}, {{env}}, {{guid}}).
func Render(b v1alpha1.Binding, vars map[string]string) v1alpha1.Binding {
	out := v1alpha1.Binding{Engine: b.Engine, Ref: map[string]string{}}
	for k, v := range b.Ref {
		out.Ref[k] = placeholder.ReplaceAllStringFunc(v, func(m string) string {
			return vars[placeholder.FindStringSubmatch(m)[1]]
		})
	}
	return out
}

func checkTemplates(at string, b v1alpha1.Binding) []error {
	var errs []error
	for k, v := range b.Ref {
		for _, m := range placeholder.FindAllStringSubmatch(v, -1) {
			if !slices.Contains(TemplateVars, m[1]) {
				errs = append(errs, fmt.Errorf("%s: ref %s uses unknown template {{%s}}", at, k, m[1]))
			}
		}
	}
	return errs
}

// ValidateFlow reports every problem of a promotion flow: environments, hops forming a DAG, hop
// engines, and gates on engines that hold gates.
func ValidateFlow(pf *v1alpha1.PromotionFlow) error {
	var errs []error
	sp := pf.Spec
	if len(sp.Environments) == 0 {
		errs = append(errs, errors.New("spec.environments is empty"))
	}
	envs := map[string]bool{}
	for i, e := range sp.Environments {
		at := fmt.Sprintf("environments[%d] %q", i, e.Name)
		if e.Name == "" || envs[e.Name] {
			errs = append(errs, fmt.Errorf("%s: empty or duplicate name", at))
		}
		envs[e.Name] = true
		if err := engine.CheckBinding(&e.Deploy, sp.Engines); err != nil {
			errs = append(errs, fmt.Errorf("%s deploy: %w", at, err))
		} else if t, _ := engine.TypeOf(e.Deploy.Engine, sp.Engines); !t.CanDeploy {
			errs = append(errs, fmt.Errorf("%s deploy: engine %q (%s) does not report deployments", at, e.Deploy.Engine, t.Name))
		}
		errs = append(errs, checkTemplates(at+" deploy", e.Deploy)...)
	}
	next := map[string][]string{}
	for i, p := range sp.Promotions {
		at := fmt.Sprintf("promotions[%d] %s→%s", i, p.From, p.To)
		if !envs[p.From] || !envs[p.To] {
			errs = append(errs, fmt.Errorf("%s: from and to must be declared environments", at))
		}
		if p.From == p.To {
			errs = append(errs, fmt.Errorf("%s: a hop needs two environments", at))
		}
		next[p.From] = append(next[p.From], p.To)
		if err := engine.CheckBinding(&p.By, sp.Engines); err != nil {
			errs = append(errs, fmt.Errorf("%s by: %w", at, err))
		}
		errs = append(errs, checkTemplates(at+" by", p.By)...)
		for j, g := range p.Gates {
			gat := fmt.Sprintf("%s gates[%d] %q", at, j, g.Name)
			if !slices.Contains(GateKinds, g.Kind) {
				errs = append(errs, fmt.Errorf("%s: kind %q is not one of %v", gat, g.Kind, GateKinds))
			}
			if err := engine.CheckBinding(&g.Source, sp.Engines); err != nil {
				errs = append(errs, fmt.Errorf("%s source: %w", gat, err))
			} else if t, _ := engine.TypeOf(g.Source.Engine, sp.Engines); !t.HasGates {
				errs = append(errs, fmt.Errorf("%s source: engine %q (%s) holds no gates", gat, g.Source.Engine, t.Name))
			}
			errs = append(errs, checkTemplates(gat+" source", g.Source)...)
		}
	}
	if cycle := findCycle(next); cycle != "" {
		errs = append(errs, fmt.Errorf("promotions loop through %s", cycle))
	}
	return errors.Join(errs...)
}

// findCycle returns an environment on a cycle of the hop graph, or "".
func findCycle(next map[string][]string) string {
	state := map[string]int{} // 1 visiting, 2 done
	var visit func(string) string
	visit = func(n string) string {
		switch state[n] {
		case 1:
			return n
		case 2:
			return ""
		}
		state[n] = 1
		for _, m := range next[n] {
			if c := visit(m); c != "" {
				return c
			}
		}
		state[n] = 2
		return ""
	}
	keys := make([]string, 0, len(next))
	for k := range next {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if c := visit(k); c != "" {
			return c
		}
	}
	return ""
}

// Order returns the environments in promotion order (a topological order of the hops, ties in
// declaration order).
func Order(pf *v1alpha1.PromotionFlow) []string {
	in := map[string]int{}
	for _, p := range pf.Spec.Promotions {
		if p.From != "" { // a hop from no environment (into the first one) does not order it
			in[p.To]++
		}
	}
	var out []string
	done := map[string]bool{}
	for len(out) < len(pf.Spec.Environments) {
		progressed := false
		for _, e := range pf.Spec.Environments {
			if done[e.Name] || in[e.Name] > 0 {
				continue
			}
			done[e.Name], progressed = true, true
			out = append(out, e.Name)
			for _, p := range pf.Spec.Promotions {
				if p.From == e.Name {
					in[p.To]--
				}
			}
		}
		if !progressed { // a cycle: keep the rest in declaration order
			for _, e := range pf.Spec.Environments {
				if !done[e.Name] {
					out = append(out, e.Name)
				}
			}
		}
	}
	return out
}
