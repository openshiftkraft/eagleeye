// Package onboard turns an app repo's .eagleeye/ folder into the app's Workflow and PromotionFlow:
// a template with overrides (the default) or a fully custom definition.
package onboard

import (
	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Files of the .eagleeye/ folder.
const (
	AppFile       = "app.yaml"
	WorkflowFile  = "workflow.yaml"
	PromotionFile = "promotion.yaml"
)

// App is .eagleeye/app.yaml.
type App struct {
	// Name is the app's name in EagleEye; default: the GitLab project's last path segment.
	Name   string  `json:"name,omitempty"`
	Policy *Policy `json:"policy,omitempty"`
	// Workflow is the template the app's runs follow, with overrides, or a custom file.
	Workflow WorkflowChoice `json:"workflow"`
	// Promotion is the app's promotion flow, if it goes through several environments.
	Promotion *FlowChoice `json:"promotion,omitempty"`
}

// Policy is who remediates the app and whether a person approves the merge.
type Policy struct {
	RemediationOwner string `json:"remediationOwner,omitempty"`
	Approval         string `json:"approval,omitempty"`
}

// WorkflowChoice: template (+ overrides) or file (a whole Workflow spec in workflow.yaml).
type WorkflowChoice struct {
	Template  string             `json:"template,omitempty"`
	File      string             `json:"file,omitempty"`
	Overrides *WorkflowOverrides `json:"overrides,omitempty"`
}

// WorkflowOverrides change a template by name: engines and flows replace or add, steps merge
// field by field, insert after a named step, or are removed.
type WorkflowOverrides struct {
	Conductor string                         `json:"conductor,omitempty"`
	Engines   map[string]v1alpha1.EngineSpec `json:"engines,omitempty"`
	Flows     map[string]v1alpha1.Binding    `json:"flows,omitempty"`
	RunSteps  []StepOverride                 `json:"runSteps,omitempty"`
	AppSteps  []StepOverride                 `json:"appSteps,omitempty"`
}

// StepOverride: a step by name. Fields it sets replace the template's; a new name is appended, or
// placed after InsertAfter ("^" for first); Remove drops the step.
type StepOverride struct {
	Name        string            `json:"name"`
	Produces    []string          `json:"produces,omitempty"`
	Agent       string            `json:"agent,omitempty"`
	Run         *v1alpha1.Binding `json:"run,omitempty"`
	Gate        *v1alpha1.Binding `json:"gate,omitempty"`
	SkipWhen    string            `json:"skipWhen,omitempty"`
	Auto        string            `json:"auto,omitempty"`
	InsertAfter string            `json:"insertAfter,omitempty"`
	Remove      bool              `json:"remove,omitempty"`
}

// FlowChoice: template (+ overrides) or file (a whole PromotionFlow spec in promotion.yaml).
type FlowChoice struct {
	Template  string         `json:"template,omitempty"`
	File      string         `json:"file,omitempty"`
	Overrides *FlowOverrides `json:"overrides,omitempty"`
}

// FlowOverrides change a promotion flow template: engines by name, environments by name
// (InsertAfter, Remove), hops by from/to (Remove).
type FlowOverrides struct {
	Engines      map[string]v1alpha1.EngineSpec `json:"engines,omitempty"`
	Environments []EnvironmentOverride          `json:"environments,omitempty"`
	Promotions   []PromotionOverride            `json:"promotions,omitempty"`
}

type EnvironmentOverride struct {
	Name        string            `json:"name"`
	Deploy      *v1alpha1.Binding `json:"deploy,omitempty"`
	InsertAfter string            `json:"insertAfter,omitempty"`
	Remove      bool              `json:"remove,omitempty"`
}

type PromotionOverride struct {
	From   string             `json:"from"`
	To     string             `json:"to"`
	By     *v1alpha1.Binding  `json:"by,omitempty"`
	Gates  []v1alpha1.GateDef `json:"gates,omitempty"`
	Remove bool               `json:"remove,omitempty"`
}
