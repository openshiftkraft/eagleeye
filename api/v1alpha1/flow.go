package v1alpha1

// The workflow as a graph of steps. Everything a workflow decides is
// here, in YAML: its steps, which tool implements each one, how a step's state is read from the
// tool, what it records for traceability, and the conditions to move from one step to the next.
// Expressions are CEL (the Kubernetes expression language).

// FlowStep is one step of the workflow graph.
type FlowStep struct {
	// ID is the step's key: transitions (next.to) and expressions (steps.<id>) use it.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ID string `json:"id"`
	// Name is what the views show: an action (Approval, Merge, Build).
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Phase groups steps in the views (e.g. plan, code, review, build, release).
	Phase string `json:"phase,omitempty"`
	// Run is what implements the step: a Tekton pipeline, an AAP job template, an AO node...
	Run *Binding `json:"run,omitempty"`
	// Observe is the tool object the step's state and record are read from (default: the
	// execution Run started).
	Observe *Observe `json:"observe,omitempty"`
	// Gate holds the step until it passes.
	Gate *FlowGate `json:"gate,omitempty"`
	// ForEach repeats the step for each element of a list (CEL), e.g. "environments"; the element
	// is "item" in the step's expressions.
	ForEach string `json:"forEach,omitempty"`
	// State maps the observed object to the step's state.
	State *StateRules `json:"state,omitempty"`
	// Record is what the step leaves in the run's trace.
	Record *RecordDef `json:"record,omitempty"`
	// Next are the transitions out of the step, tried in order; one without when is the default.
	// A step without next ends the flow.
	Next []Transition `json:"next,omitempty"`
}

// Observe names a kind of object in a tool, and which one belongs to the run.
type Observe struct {
	Engine string `json:"engine"`
	// Object is a kind of object the engine's adapter reads (GET /api/engine-types lists them).
	Object string `json:"object"`
	// Match selects the run's object (CEL over obj, run, item).
	Match string `json:"match,omitempty"`
}

// FlowGate holds a step: an approval, a health or policy check, a time window. The engine that
// holds it receives the decisions.
type FlowGate struct {
	Binding `json:",inline"`
	// +kubebuilder:validation:Enum=approval;check;health;policy;window
	Kind string `json:"kind"`
	// When the gate applies (CEL); default: always.
	When string `json:"when,omitempty"`
}

// StateRules map the observed object to the step's state (CEL, tried in the order failed,
// waiting, done, skipped, running).
type StateRules struct {
	Running string `json:"running,omitempty"`
	Waiting string `json:"waiting,omitempty"`
	Done    string `json:"done,omitempty"`
	Failed  string `json:"failed,omitempty"`
	Skipped string `json:"skipped,omitempty"`
}

// RecordDef is the trace entry a step leaves: what happened, who did it, where to see it.
type RecordDef struct {
	// Role tells the views what the record is (ticket, commit, change, check, review, merge,
	// build, sbom, deployment, release...).
	Role string `json:"role,omitempty"`
	// Title, URL and Actor are CEL.
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
	Actor string `json:"actor,omitempty"`
	// Fields are kept on the record (CEL values by name).
	Fields map[string]string `json:"fields,omitempty"`
}

// Transition moves the flow to another step.
type Transition struct {
	To string `json:"to"`
	// When the transition is taken (CEL); empty: the default.
	When string `json:"when,omitempty"`
	// Label is what the designer shows on the arrow.
	Label string `json:"label,omitempty"`
}

// InputDef is a value a run carries, given when it starts (or set by its first step).
type InputDef struct {
	Name     string `json:"name"`
	Title    string `json:"title,omitempty"`
	Required bool   `json:"required,omitempty"`
	Default  string `json:"default,omitempty"`
}
