package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// The contract: a Flow is the shape of a flow, projected from its conductor's
// own definition (Tekton Pipelines); a Run is one execution of it, a StepRun one execution of one
// of its steps. Whoever runs a step writes its StepRun; EagleEye only reads them.

const (
	// LabelFlow marks Runs (and conductor runs) with their flow.
	LabelFlow = "eagleeye.io/flow"
	// LabelSource marks objects with the flow source that wrote them.
	LabelSource = "eagleeye.io/source"
	// LabelEnabled opts a namespace in: flows, runs and step runs are recorded there.
	LabelEnabled = "eagleeye.io/enabled"
)

// ---------------------------------------------------------------- Flow

type FlowSpec struct {
	Title string `json:"title,omitempty"`
	// Source is the conductor that defines and runs the flow (tekton).
	Source string `json:"source"`
	// Stages are the conductor definitions making up the flow, in order. Each starts on its own
	// event and joins the run of the earlier stages by a shared id.
	Stages []FlowStage `json:"stages"`
	// Phases in order: the boxes the views draw around the steps.
	Phases []string `json:"phases,omitempty"`
	// +listType=map
	// +listMapKey=id
	Steps []FlowStepDef `json:"steps"`
}

type FlowStage struct {
	Stage int `json:"stage"`
	// Pipeline (or the source's equivalent) defining the stage.
	Pipeline string `json:"pipeline"`
	Title    string `json:"title,omitempty"`
	// JoinsOn is the id joining this stage to the run of the earlier ones.
	JoinsOn string `json:"joinsOn,omitempty"`
	// Startable: EagleEye may start this stage on a user's request.
	Startable bool `json:"startable,omitempty"`
	// Refs name where a run of this stage says what it works on: ref -> param, or param.field
	// for a JSON param (eagleeye.io/refs, e.g. project: bundle.project_path; change: bundle.mr_iid;
	// issue: bundle.issue_iid; mode: mode).
	Refs map[string]string `json:"refs,omitempty"`
	// Documents a run of this stage writes, for people: title -> where it is, with ${param}
	// filled from the run's params (eagleeye.io/documents, e.g.
	// Backport brief: configmap/briefs/${group}_${artifact}_${version}.md).
	Documents map[string]string `json:"documents,omitempty"`
	// Live is what a run of this stage reports as it happens, for people: title -> the prefix of
	// its log lines that say it (eagleeye.io/live, e.g. Agent: AGENT), each line after the prefix
	// a JSON object (at, kind, text...) or plain text.
	Live map[string]string `json:"live,omitempty"`
	// Links are where a run of this stage is seen in other tools: title -> URL, with ${param}
	// filled from the run's params (eagleeye.io/links, e.g.
	// OpenShell: https://openshell.example.com/workspaces/t1/sandboxes/adapt-${run-id}?tab=logs).
	Links map[string]string `json:"links,omitempty"`
	// Sandbox is the key a run of this stage gives the sandbox its agent works in, with ${param}
	// filled from the run's params (eagleeye.io/sandbox, e.g. ${run-id}): the sandbox runtime's
	// sandbox labelled eagleeye.io/sandbox=<key> and eagleeye.io/namespace=<the run's namespace>.
	Sandbox string `json:"sandbox,omitempty"`
	// Resume continues a run of this stage once people decided what it was blocked on (rules its
	// sandbox proposed): a new run with the run's params and these set (eagleeye.io/resume, e.g.
	// resume: true).
	Resume map[string]string `json:"resume,omitempty"`
	Params []FlowParam       `json:"params,omitempty"`
}

type FlowParam struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Default     string `json:"default,omitempty"`
	Required    bool   `json:"required,omitempty"`
	// From is what EagleEye fills the param with when it starts the flow from a context
	// (annotation eagleeye.io/params): advisory (CVE ids), advisory.package, advisory.fixed,
	// app.project (GitLab path), app.name, campaign (its name), campaign.inputs (JSON files:
	// advisories, impact, app).
	From string `json:"from,omitempty"`
}

type FlowStepDef struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Phase       string `json:"phase,omitempty"`
	Stage       int    `json:"stage"`
	// Pipeline and Task locate the step in its conductor definition (pipeline task name).
	Pipeline string `json:"pipeline"`
	Task     string `json:"task"`
	// Uses is what implements it (the Task's name).
	Uses string `json:"uses,omitempty"`
	// Role of the record it leaves (ticket, branch, build, change, deployment...).
	Role string `json:"role,omitempty"`
	// After are the steps it follows, with what the edge shows.
	After []FlowEdge `json:"after,omitempty"`
	// When are the step's conditions, in the conductor's words.
	When []string `json:"when,omitempty"`
	// Finally: runs at the end, whatever happened.
	Finally bool `json:"finally,omitempty"`
	// Matrix lists the params the step fans out over (one execution per combination).
	Matrix []string `json:"matrix,omitempty"`
	// Gate: the step waits for a person (an approval).
	Gate bool `json:"gate,omitempty"`
	// Delegates: the step is a run in another tool.
	Delegates *Delegation `json:"delegates,omitempty"`
	// Wait: the step is the action a person takes between two stages (a push, a merge); the
	// next stage starting is its end.
	Wait *FlowWait `json:"wait,omitempty"`
}

// FlowWait is a wait between stages.
type FlowWait struct {
	// On is the role of the record the action is about (branch, mr): the step links to it.
	On string `json:"on,omitempty"`
}

type FlowEdge struct {
	Step  string `json:"step"`
	Label string `json:"label,omitempty"`
}

// Delegation is a step whose execution is a run in another tool (AO, AAP, GitLab CI, an agent).
type Delegation struct {
	Tool string `json:"tool"`
	// Ref is what runs there (an AO workflow, a job template).
	Ref string `json:"ref,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:categories=eagleeye,shortName=eef
// +kubebuilder:printcolumn:name="Source",type=string,JSONPath=`.spec.source`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Flow struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              FlowSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type FlowList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Flow `json:"items"`
}

// ---------------------------------------------------------------- StepRun

// ConductorRef points at the execution in the tool that ran something.
type ConductorRef struct {
	// Kind of conductor: tekton, ao, aap, gitlab-ci...
	Kind string `json:"kind"`
	// Ref identifies the execution there (namespace/TaskRun, an AO execution id...).
	Ref string `json:"ref"`
	URL string `json:"url,omitempty"`
}

// ParentRef is the delegating step a StepRun runs inside: its conductor and execution
// (e.g. tekton, team-a/build-deploy-dev-x7k2p-deploy-dev), as eagleeye_parent gave it.
type ParentRef struct {
	Conductor string `json:"conductor"`
	Ref       string `json:"ref"`
}

type StepRunSpec struct {
	// Run is the Run this belongs to (same namespace); may be left out when Parent is set.
	Run string `json:"run,omitempty"`
	// Step is the step's id in the Flow (or the tool's own step name, under a parent).
	Step      string            `json:"step"`
	Name      string            `json:"name,omitempty"`
	Phase     string            `json:"phase,omitempty"`
	Attempt   int               `json:"attempt,omitempty"`
	Parent    *ParentRef        `json:"parent,omitempty"`
	Conductor *ConductorRef     `json:"conductor,omitempty"`
	Inputs    map[string]string `json:"inputs,omitempty"`
}

// Record is a deliverable or event a step left: what, where to see it, who, and the ids that
// link it to other records.
type Record struct {
	Role  string            `json:"role,omitempty"`
	Title string            `json:"title,omitempty"`
	URL   string            `json:"url,omitempty"`
	Actor *Actor            `json:"actor,omitempty"`
	IDs   map[string]string `json:"ids,omitempty"`
}

// ArchiveRef points at the conductor's full record (Tekton Results...).
type ArchiveRef struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

type StepRunStatus struct {
	Status  `json:",inline"`
	Outputs map[string]string `json:"outputs,omitempty"`
	IDs     map[string]string `json:"ids,omitempty"`
	Records []Record          `json:"records,omitempty"`
	Archive *ArchiveRef       `json:"archive,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eestep
// +kubebuilder:printcolumn:name="Run",type=string,JSONPath=`.spec.run`
// +kubebuilder:printcolumn:name="Step",type=string,JSONPath=`.spec.step`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type StepRun struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              StepRunSpec   `json:"spec"`
	Status            StepRunStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type StepRunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []StepRun `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Flow{}, &FlowList{}, &StepRun{}, &StepRunList{})
}
