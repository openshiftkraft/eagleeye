package onboard

import (
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

var placeholder = regexp.MustCompile(`\{\{\s*([a-zA-Z]+)\s*\}\}`)

// fill replaces the placeholders vars knows and keeps the others ({{env}} is filled per
// environment by the adapters).
func fill(s string, vars map[string]string) string {
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := vars[placeholder.FindStringSubmatch(m)[1]]; ok {
			return v
		}
		return m
	})
}

func fillBinding(b *v1alpha1.Binding, vars map[string]string) {
	if b == nil {
		return
	}
	for k, v := range b.Ref {
		b.Ref[k] = fill(v, vars)
	}
}

func fillEngines(engines map[string]v1alpha1.EngineSpec, vars map[string]string) {
	for n, e := range engines {
		cfg := map[string]string{}
		for k, v := range e.Config {
			cfg[k] = fill(v, vars)
		}
		if len(cfg) > 0 {
			e.Config = cfg
		}
		engines[n] = e
	}
}

// ResolveWorkflow applies overrides to a copy of the template and fills its templates with vars.
func ResolveWorkflow(tmpl *v1alpha1.Workflow, o *WorkflowOverrides, vars map[string]string) (v1alpha1.WorkflowSpec, error) {
	sp := *tmpl.Spec.DeepCopy()
	var errs []error
	if o != nil {
		if o.Conductor != "" {
			sp.Conductor = o.Conductor
		}
		if sp.Engines == nil {
			sp.Engines = map[string]v1alpha1.EngineSpec{}
		}
		for n, e := range o.Engines {
			sp.Engines[n] = *e.DeepCopy()
		}
		if sp.Flows == nil && len(o.Flows) > 0 {
			sp.Flows = map[string]v1alpha1.Binding{}
		}
		for n, b := range o.Flows {
			sp.Flows[n] = *b.DeepCopy()
		}
		var err error
		if sp.RunSteps, err = mergeSteps(sp.RunSteps, o.RunSteps); err != nil {
			errs = append(errs, fmt.Errorf("runSteps: %w", err))
		}
		if sp.AppSteps, err = mergeSteps(sp.AppSteps, o.AppSteps); err != nil {
			errs = append(errs, fmt.Errorf("appSteps: %w", err))
		}
	}
	fillEngines(sp.Engines, vars)
	for n, b := range sp.Flows {
		fillBinding(&b, vars)
		sp.Flows[n] = b
	}
	for _, steps := range [][]v1alpha1.StepDef{sp.RunSteps, sp.AppSteps} {
		for i := range steps {
			fillBinding(steps[i].Run, vars)
			fillBinding(steps[i].Gate, vars)
		}
	}
	return sp, errors.Join(errs...)
}

func mergeSteps(steps []v1alpha1.StepDef, overrides []StepOverride) ([]v1alpha1.StepDef, error) {
	var errs []error
	for _, o := range overrides {
		i := slices.IndexFunc(steps, func(s v1alpha1.StepDef) bool { return s.Name == o.Name })
		if o.Remove {
			if i < 0 {
				errs = append(errs, fmt.Errorf("remove %q: no such step", o.Name))
				continue
			}
			steps = slices.Delete(steps, i, i+1)
			continue
		}
		s := v1alpha1.StepDef{Name: o.Name}
		if i >= 0 {
			s = steps[i]
			steps = slices.Delete(steps, i, i+1)
		}
		if o.Produces != nil {
			s.Produces = o.Produces
		}
		if o.Agent != "" {
			s.Agent = o.Agent
		}
		if o.Run != nil {
			s.Run = o.Run.DeepCopy()
		}
		if o.Gate != nil {
			s.Gate = o.Gate.DeepCopy()
		}
		if o.SkipWhen != "" {
			s.SkipWhen = o.SkipWhen
		}
		if o.Auto != "" {
			s.Auto = o.Auto
		}
		at := i // in place by default
		switch {
		case o.InsertAfter == "^":
			at = 0
		case o.InsertAfter != "":
			j := slices.IndexFunc(steps, func(x v1alpha1.StepDef) bool { return x.Name == o.InsertAfter })
			if j < 0 {
				errs = append(errs, fmt.Errorf("%q: insertAfter %q: no such step", o.Name, o.InsertAfter))
				j = len(steps) - 1
			}
			at = j + 1
		case i < 0:
			at = len(steps)
		}
		steps = slices.Insert(steps, at, s)
	}
	return steps, errors.Join(errs...)
}

// ResolveFlow applies overrides to a copy of the promotion flow template and fills its templates.
func ResolveFlow(tmpl *v1alpha1.PromotionFlow, o *FlowOverrides, vars map[string]string) (v1alpha1.PromotionFlowSpec, error) {
	sp := *tmpl.Spec.DeepCopy()
	var errs []error
	if o != nil {
		if sp.Engines == nil {
			sp.Engines = map[string]v1alpha1.EngineSpec{}
		}
		for n, e := range o.Engines {
			sp.Engines[n] = *e.DeepCopy()
		}
		for _, eo := range o.Environments {
			i := slices.IndexFunc(sp.Environments, func(e v1alpha1.EnvironmentDef) bool { return e.Name == eo.Name })
			switch {
			case eo.Remove && i < 0:
				errs = append(errs, fmt.Errorf("environments: remove %q: no such environment", eo.Name))
			case eo.Remove:
				sp.Environments = slices.Delete(sp.Environments, i, i+1)
				// hops touching a removed environment go with it
				sp.Promotions = slices.DeleteFunc(sp.Promotions, func(p v1alpha1.PromotionDef) bool { return p.From == eo.Name || p.To == eo.Name })
			case i >= 0:
				if eo.Deploy != nil {
					sp.Environments[i].Deploy = *eo.Deploy.DeepCopy()
				}
			default:
				e := v1alpha1.EnvironmentDef{Name: eo.Name}
				if eo.Deploy != nil {
					e.Deploy = *eo.Deploy.DeepCopy()
				}
				at := len(sp.Environments)
				if eo.InsertAfter != "" {
					if j := slices.IndexFunc(sp.Environments, func(x v1alpha1.EnvironmentDef) bool { return x.Name == eo.InsertAfter }); j >= 0 {
						at = j + 1
					} else {
						errs = append(errs, fmt.Errorf("environments: %q: insertAfter %q: no such environment", eo.Name, eo.InsertAfter))
					}
				}
				sp.Environments = slices.Insert(sp.Environments, at, e)
			}
		}
		for _, po := range o.Promotions {
			i := slices.IndexFunc(sp.Promotions, func(p v1alpha1.PromotionDef) bool { return p.From == po.From && p.To == po.To })
			switch {
			case po.Remove && i < 0:
				errs = append(errs, fmt.Errorf("promotions: remove %s→%s: no such hop", po.From, po.To))
			case po.Remove:
				sp.Promotions = slices.Delete(sp.Promotions, i, i+1)
			case i >= 0:
				if po.By != nil {
					sp.Promotions[i].By = *po.By.DeepCopy()
				}
				if po.Gates != nil {
					sp.Promotions[i].Gates = po.Gates
				}
			default:
				p := v1alpha1.PromotionDef{From: po.From, To: po.To, Gates: po.Gates}
				if po.By != nil {
					p.By = *po.By.DeepCopy()
				}
				sp.Promotions = append(sp.Promotions, p)
			}
		}
	}
	fillEngines(sp.Engines, vars)
	for i := range sp.Environments {
		fillBinding(&sp.Environments[i].Deploy, vars)
	}
	for i := range sp.Promotions {
		fillBinding(&sp.Promotions[i].By, vars)
		for j := range sp.Promotions[i].Gates {
			fillBinding(&sp.Promotions[i].Gates[j].Source, vars)
		}
	}
	return sp, errors.Join(errs...)
}
