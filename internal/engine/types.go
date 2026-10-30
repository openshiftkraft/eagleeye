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

// Type describes what an engine type can do: what its adapter reads and which actions it takes.
// This is adapter knowledge, not workflow rules: workflows say what to do with it.
type Type struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// RefKeys are the keys a binding's ref may use; empty means any.
	RefKeys []string `json:"refKeys"`
	// Objects are the kinds of tool objects the adapter reads, for steps to observe.
	Objects []string `json:"objects"`
	// CanStart: the engine can start a flow (it can conduct).
	CanStart bool `json:"canStart"`
	// HasGates: the engine holds gates (approvals or checks) EagleEye can show and route to.
	HasGates bool `json:"hasGates"`
	// CanDeploy: the engine reports what an environment runs.
	CanDeploy bool `json:"canDeploy"`
}

var Types = map[string]Type{
	"ao": {Name: "ao", Title: "Ansible Automation Platform", RefKeys: []string{"workflow", "node", "jobTemplate"},
		Objects: []string{"workflowJob", "job", "approval"}, CanStart: true, HasGates: true},
	"tekton": {Name: "tekton", Title: "Tekton", RefKeys: []string{"pipeline", "task", "namespace", "approvalTask"},
		Objects: []string{"pipelineRun", "taskRun", "approvalTask"}, CanStart: true, HasGates: true},
	"gitlab-ci": {Name: "gitlab-ci", Title: "GitLab", RefKeys: []string{"project", "ref", "pipeline", "job", "environment"},
		Objects: []string{"issue", "branch", "commit", "mergeRequest", "pipeline", "job", "release", "tag"}, CanStart: true, HasGates: true},
	"argocd": {Name: "argocd", Title: "Argo CD", RefKeys: []string{"application", "namespace"},
		Objects: []string{"application"}, CanStart: true, HasGates: true, CanDeploy: true},
	"gitops-promoter": {Name: "gitops-promoter", Title: "GitOps Promoter", RefKeys: []string{"promotionStrategy", "key", "namespace"},
		Objects: []string{"promotionStrategy", "changeTransferPolicy", "commitStatus"}, HasGates: true},
	"events": {Name: "events", Title: "Events (any tool)", RefKeys: []string{"source", "type", "step"},
		Objects: []string{"event"}, HasGates: true},
	"tpa": {Name: "tpa", Title: "Trusted Profile Analyzer", RefKeys: []string{"label"},
		Objects: []string{"sbom", "vulnerability"}},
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
