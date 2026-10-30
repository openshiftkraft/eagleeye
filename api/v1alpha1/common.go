package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// State is the one UI vocabulary every adapter maps its tool's states to (metamodel §3).
// +kubebuilder:validation:Enum=Pending;Running;Waiting;Succeeded;Failed;Skipped
type State string

const (
	Pending   State = "Pending"
	Running   State = "Running"
	Waiting   State = "Waiting"
	Succeeded State = "Succeeded"
	Failed    State = "Failed"
	Skipped   State = "Skipped"
)

const (
	LabelRun = "eagleeye.io/run"
	LabelApp = "eagleeye.io/app"
)

// Link points to the view or tool where a state, step or event happens.
type Link struct {
	Kind  string `json:"kind"`
	URL   string `json:"url"`
	Label string `json:"label,omitempty"`
}

// Source records which adapter last wrote an object and when.
type Source struct {
	Adapter    string      `json:"adapter"`
	ObservedAt metav1.Time `json:"observedAt"`
}

// Status is shared by every kind.
type Status struct {
	State      State        `json:"state,omitempty"`
	Reason     string       `json:"reason,omitempty"`
	StartedAt  *metav1.Time `json:"startedAt,omitempty"`
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
	// +listType=map
	// +listMapKey=url
	Links []Link `json:"links,omitempty"`
	// Identifiers are shown only behind "Details" in the UI.
	Identifiers map[string]string `json:"identifiers,omitempty"`
	Source      *Source           `json:"source,omitempty"`
}

// Actor is who did something: a person, an agent (on its own or for a person), or the platform.
type Actor struct {
	// +kubebuilder:validation:Enum=person;agent;platform
	Kind string `json:"kind"`
	Who  string `json:"who,omitempty"`
}

// StepStatus is one workflow step of a Run or AppRun.
type StepStatus struct {
	Step   string `json:"step"`
	State  State  `json:"state"`
	Reason string `json:"reason,omitempty"`
	Actor  *Actor `json:"actor,omitempty"`
	// Ref is Kind/name of the object behind the step.
	Ref string `json:"ref,omitempty"`
	// +listType=map
	// +listMapKey=url
	Links []Link `json:"links,omitempty"`
}
