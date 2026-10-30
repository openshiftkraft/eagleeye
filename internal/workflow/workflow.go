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
	if wf.Spec.Orchestrator == "" {
		errs = append(errs, errors.New("spec.orchestrator is empty"))
	}
	if len(wf.Spec.AppSteps) == 0 {
		errs = append(errs, errors.New("spec.appSteps is empty"))
	}
	errs = append(errs, steps("runSteps", wf.Spec.RunSteps, wf.Spec.AOWorkflows)...)
	errs = append(errs, steps("appSteps", wf.Spec.AppSteps, wf.Spec.AOWorkflows)...)
	for i, r := range wf.Spec.SkipApp {
		if r.When == "" || r.Reason == "" {
			errs = append(errs, fmt.Errorf("skipApp[%d]: when and reason are required", i))
		}
	}
	return errors.Join(errs...)
}

func steps(field string, defs []v1alpha1.StepDef, aoWorkflows map[string]v1alpha1.AOWorkflow) []error {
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
			if kind == "Gate" && (s.AO == nil || s.AO.Node == "" || s.AO.Node == "TBD") {
				errs = append(errs, fmt.Errorf("%s: a Gate step needs its AO approval node", at))
			}
		}
		if s.AO != nil && s.AO.Workflow != "" {
			if _, ok := aoWorkflows[s.AO.Workflow]; !ok {
				errs = append(errs, fmt.Errorf("%s: AO workflow %q not in aoWorkflows", at, s.AO.Workflow))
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
