// Package workflow loads and checks YAML workflow definitions.
package workflow

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/engine"
)

// Load reads one Workflow from file in fsys and validates it.
func Load(fsys fs.FS, file string) (*v1alpha1.Workflow, error) {
	data, err := fs.ReadFile(fsys, file)
	if err != nil {
		return nil, err
	}
	objs, err := decode.Objects(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if len(objs) != 1 {
		return nil, fmt.Errorf("%s: want one Workflow, got %d objects", file, len(objs))
	}
	wf, ok := objs[0].(*v1alpha1.Workflow)
	if !ok {
		return nil, fmt.Errorf("%s: want a Workflow, got %s", file, objs[0].GetObjectKind().GroupVersionKind().Kind)
	}
	if err := Validate(wf); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return wf, nil
}

// Validate reports every problem in a workflow definition, not just the first.
func Validate(wf *v1alpha1.Workflow) error {
	var errs []error
	sp := wf.Spec
	if len(sp.Steps) > 0 { // the graph (flow.go)
		errs, _ = CheckFlow(&sp)
		return errors.Join(errs...)
	}
	if len(sp.Engines) == 0 {
		errs = append(errs, errors.New("spec.engines is empty"))
	}
	if t, ok := engine.TypeOf(sp.Conductor, sp.Engines); !ok {
		errs = append(errs, fmt.Errorf("spec.conductor %q is not a declared engine", sp.Conductor))
	} else if !t.CanStart {
		errs = append(errs, fmt.Errorf("spec.conductor %q (%s) cannot start a flow", sp.Conductor, t.Name))
	}
	for name, b := range sp.Flows {
		if err := engine.CheckBinding(&b, sp.Engines); err != nil {
			errs = append(errs, fmt.Errorf("flows.%s: %w", name, err))
		}
	}
	if len(sp.AppSteps) == 0 {
		errs = append(errs, errors.New("spec.appSteps is empty"))
	}
	errs = append(errs, steps("runSteps", sp.RunSteps, sp.Engines)...)
	errs = append(errs, steps("appSteps", sp.AppSteps, sp.Engines)...)
	for i, r := range sp.SkipApp {
		if r.When == "" || r.Reason == "" {
			errs = append(errs, fmt.Errorf("skipApp[%d]: when and reason are required", i))
		}
	}
	return errors.Join(errs...)
}

func steps(field string, defs []v1alpha1.StepDef, engines map[string]v1alpha1.EngineSpec) []error {
	var errs []error
	seen := map[string]bool{}
	for i, s := range defs {
		at := fmt.Sprintf("%s[%d] %q", field, i, s.Name)
		if s.Name == "" {
			errs = append(errs, fmt.Errorf("%s: name is empty", at))
		}
		if seen[s.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate step name", at))
		}
		seen[s.Name] = true
		if len(s.Produces) == 0 {
			errs = append(errs, fmt.Errorf("%s: produces is empty", at))
		}
		for _, p := range s.Produces {
			kind, _, _ := strings.Cut(p, ".")
			if !slices.Contains(v1alpha1.Kinds, kind) {
				errs = append(errs, fmt.Errorf("%s: produces unknown kind %q", at, kind))
			}
			if kind == "Gate" && s.Gate == nil {
				errs = append(errs, fmt.Errorf("%s: a Gate step needs a gate binding", at))
			}
		}
		if s.Run != nil {
			if err := engine.CheckBinding(s.Run, engines); err != nil {
				errs = append(errs, fmt.Errorf("%s run: %w", at, err))
			}
		}
		if s.Gate != nil {
			if err := engine.CheckBinding(s.Gate, engines); err != nil {
				errs = append(errs, fmt.Errorf("%s gate: %w", at, err))
			} else if t, _ := engine.TypeOf(s.Gate.Engine, engines); !t.HasGates {
				errs = append(errs, fmt.Errorf("%s gate: engine %q (%s) holds no gates", at, s.Gate.Engine, t.Name))
			}
		}
	}
	return errs
}

// StepNames returns the names of defs, in order.
func StepNames(defs []v1alpha1.StepDef) []string {
	out := make([]string, len(defs))
	for i, d := range defs {
		out[i] = d.Name
	}
	return out
}
