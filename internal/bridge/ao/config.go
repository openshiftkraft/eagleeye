package ao

import (
	"fmt"
	"strings"

	"sigs.k8s.io/yaml"
)

// LabelConductor marks the ConfigMaps (in the secrets namespace) that describe a flow AO conducts:
// eagleeye.io/conductor=ao, key flow.yaml. The mapping lives in EagleEye, not in AO: the tool's
// definitions are read as they are.
const LabelConductor = "eagleeye.io/conductor"

// FlowConfig maps one AO project's workflows to a Flow and its runs.
type FlowConfig struct {
	// Project is the AO project whose workflows and executions are read.
	Project string `json:"project"`
	// Namespace receives the Flow, Runs and StepRuns (its readers see them).
	Namespace string `json:"namespace"`
	// Credentials is the Secret (secrets namespace) with url, client_id, client_secret.
	Credentials string `json:"credentials"`
	// Since (RFC 3339) ignores the executions created before it (a reset: AO keeps its history).
	Since string `json:"since,omitempty"`
	// Name and Title of the Flow.
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	// Stages are AO workflows in order: the first starts a run, the others join it.
	Stages []StageConfig `json:"stages"`
	// Items is the loop that fans a run out over targets (apps).
	Items *ItemsConfig `json:"items,omitempty"`
	// Phases "phase: node, node; ..." and Roles "node: role; ..." as on Tekton Pipelines.
	Phases string `json:"phases,omitempty"`
	Roles  string `json:"roles,omitempty"`
	// Actors "node: agent name; ..." for steps done by someone other than the platform.
	Actors string `json:"actors,omitempty"`
	// Failed and Waiting: nodes whose execution means the target failed, or waits for a person.
	// A "key=value" entry in Failed fails a step whose artifacts say so (its job succeeded).
	Failed []string `json:"failed,omitempty"`
	// Reasons: artifact keys explaining a failure.
	Reasons []string `json:"reasons,omitempty"`
	Waiting []string `json:"waiting,omitempty"`
	// Inputs are the trigger inputs kept on the Run (never secrets).
	Inputs []string `json:"inputs,omitempty"`
	// IDs: artifact (or input) keys kept as ids, by the id name EagleEye uses (mr, incident,
	// branch, cve, ...), for joins and links.
	IDs map[string]string `json:"ids,omitempty"`
	// Links maps an artifact key holding a URL to the kind of link it is.
	Links map[string]string `json:"links,omitempty"`
	// Mapping is where this configuration is stored (namespace/name of its ConfigMap); set by the reader.
	Mapping string `json:"-"`
}

// Annotations on a Flow AO conducts: where its definition is (the mapping, each stage's workflow).
const (
	AnnMapping  = "eagleeye.io/mapping"
	AnnStageURL = "eagleeye.io/stage-url."
)

// StageConfig is one AO workflow of the flow.
type StageConfig struct {
	Workflow string `json:"workflow"`
	// JoinsOn: trigger inputs that must equal the target's values to join its run.
	JoinsOn []string `json:"joinsOn,omitempty"`
	// WaitsFor names what happens between the previous stage and this one (a merge, a deploy).
	WaitsFor string `json:"waitsFor,omitempty"`
}

// ItemsConfig: the loop node, the item key naming a target, and the artifact keys that tell
// which target a loop iteration's result belongs to.
type ItemsConfig struct {
	Node  string   `json:"node"`
	Key   string   `json:"key"`
	Match []string `json:"match,omitempty"`
	// Label names an item for people (app): "for each app".
	Label string `json:"label,omitempty"`
	// Skipped: artifacts listing the items a run considered and left out (each entry holds the
	// item key), and why, in words.
	Skipped []SkippedConfig `json:"skipped,omitempty"`
}

// SkippedConfig is an artifact listing left-out items.
type SkippedConfig struct {
	Key    string `json:"key"`
	Reason string `json:"reason,omitempty"`
}

// ParseFlowConfig reads a ConfigMap's flow.yaml.
func ParseFlowConfig(data string) (*FlowConfig, error) {
	var c FlowConfig
	if err := yaml.UnmarshalStrict([]byte(data), &c); err != nil {
		return nil, err
	}
	switch {
	case c.Project == "", c.Namespace == "", c.Credentials == "", c.Name == "":
		return nil, fmt.Errorf("flow.yaml needs project, namespace, credentials and name")
	case len(c.Stages) == 0:
		return nil, fmt.Errorf("flow.yaml needs stages")
	case c.Items != nil && (c.Items.Node == "" || c.Items.Key == ""):
		return nil, fmt.Errorf("items needs node and key")
	}
	if c.Items != nil && len(c.Items.Match) == 0 {
		c.Items.Match = []string{c.Items.Key}
	}
	return &c, nil
}

func (c *FlowConfig) has(list []string, node string) bool {
	for _, x := range list {
		if strings.TrimSpace(x) == node {
			return true
		}
	}
	return false
}
