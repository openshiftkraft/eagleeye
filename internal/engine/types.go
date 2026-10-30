// Package engine knows the engine types steps can be bound to, and routes actions to the engine
// that owns them. EagleEye never conducts: an engine conducts each flow.
package engine

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Type describes what an engine type can do and which ref keys its bindings take.
type Type struct {
	Name string
	// RefKeys are the keys a binding's ref may use; empty means any.
	RefKeys []string
	// CanStart: the engine can start a flow (it can conduct).
	CanStart bool
	// HasGates: the engine holds gates (approvals or checks) EagleEye can show and route to.
	HasGates bool
	// CanDeploy: the engine reports what an environment runs.
	CanDeploy bool
}

var Types = map[string]Type{
	"ao":              {Name: "ao", RefKeys: []string{"workflow", "node", "jobTemplate"}, CanStart: true, HasGates: true},
	"tekton":          {Name: "tekton", RefKeys: []string{"pipeline", "task", "namespace", "approvalTask"}, CanStart: true, HasGates: true},
	"gitlab-ci":       {Name: "gitlab-ci", RefKeys: []string{"project", "ref", "pipeline", "job", "environment"}, CanStart: true, HasGates: true},
	"argocd":          {Name: "argocd", RefKeys: []string{"application", "namespace"}, CanStart: true, HasGates: true, CanDeploy: true},
	"gitops-promoter": {Name: "gitops-promoter", RefKeys: []string{"promotionStrategy", "key", "namespace"}, HasGates: true},
	"events":          {Name: "events", RefKeys: []string{"source", "type", "step"}, HasGates: true},
	"tpa":             {Name: "tpa", RefKeys: []string{"label"}},
	"fixture":         {Name: "fixture", CanStart: true, HasGates: true, CanDeploy: true},
}

// CheckBinding reports what is wrong with b given the declared engines.
func CheckBinding(b *v1alpha1.Binding, engines map[string]v1alpha1.EngineSpec) error {
	spec, ok := engines[b.Engine]
	if !ok {
		return fmt.Errorf("engine %q is not declared in spec.engines", b.Engine)
	}
	t, ok := Types[spec.Type]
	if !ok {
		return fmt.Errorf("engine %q has unknown type %q", b.Engine, spec.Type)
	}
	if len(t.RefKeys) == 0 {
		return nil
	}
	var bad []string
	for k := range b.Ref {
		if !slices.Contains(t.RefKeys, k) {
			bad = append(bad, k)
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("engine %q (%s) takes ref keys %s, not %s", b.Engine, spec.Type,
			strings.Join(t.RefKeys, ", "), strings.Join(bad, ", "))
	}
	return nil
}

// TypeOf returns the type of the named engine.
func TypeOf(name string, engines map[string]v1alpha1.EngineSpec) (Type, bool) {
	spec, ok := engines[name]
	if !ok {
		return Type{}, false
	}
	t, ok := Types[spec.Type]
	return t, ok
}
