package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// Kinds lists every kind of the metamodel, in workflow order.
var Kinds = []string{
	"Workflow", "Run", "Advisory", "App", "AppRun", "WorkItem", "AgentRun",
	"Change", "Check", "Gate", "Build", "Deployment", "SBOM", "PromotionFlow", "Promotion",
	"Flow", "StepRun", "TestRun",
}

// ---------------------------------------------------------------- Workflow

// EngineSpec declares a workflow engine (or event source) the workflow's steps are bound to.
type EngineSpec struct {
	// +kubebuilder:validation:Enum=ao;tekton;gitlab-ci;argocd;gitops-promoter;events;tpa
	Type        string `json:"type"`
	DisplayName string `json:"displayName,omitempty"`
	// Config is engine-specific: base URL, namespace, event source...
	Config map[string]string `json:"config,omitempty"`
}

type WorkflowSpec struct {
	// Title and Description are what the designer and the views show.
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	// Engines are the tools that run the steps, by the name steps refer to.
	Engines map[string]EngineSpec `json:"engines"`
	// A conductor, its flows, and two fixed step lists (until flows come from the conductor's
	// own definitions).
	Conductor   string   `json:"conductor,omitempty"`
	Correlation []string `json:"correlation,omitempty"`
	// Flows are the conductor's entry points (AO: start, merged, deploy workflows).
	Flows map[string]Binding `json:"flows,omitempty"`
	// +listType=map
	// +listMapKey=name
	RunSteps []StepDef `json:"runSteps,omitempty"`
	// +listType=map
	// +listMapKey=name
	AppSteps []StepDef  `json:"appSteps,omitempty"`
	SkipApp  []SkipRule `json:"skipApp,omitempty"`
}

// StepDef is a step the UI draws and the orchestrator node it maps to.
type StepDef struct {
	Name string `json:"name"`
	// Produces lists Kind or Kind.field filled by this step.
	Produces []string `json:"produces"`
	Agent    string   `json:"agent,omitempty"`
	// Run is what executes the step; Gate the approval or check that holds it.
	Run      *Binding `json:"run,omitempty"`
	Gate     *Binding `json:"gate,omitempty"`
	SkipWhen string   `json:"skipWhen,omitempty"`
	Auto     string   `json:"auto,omitempty"`
}

type SkipRule struct {
	When   string `json:"when"`
	State  State  `json:"state,omitempty"`
	Reason string `json:"reason"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eewf
// +kubebuilder:printcolumn:name="Conductor",type=string,JSONPath=`.spec.conductor`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Workflow struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              WorkflowSpec `json:"spec"`
	Status            Status       `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type WorkflowList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Workflow `json:"items"`
}

// ---------------------------------------------------------------- Run

type RunSpec struct {
	// Workflow is the old definition (until the dashboard reads Flows).
	Workflow string `json:"workflow,omitempty"`
	// Flow the run executes.
	Flow string `json:"flow,omitempty"`
	App  string `json:"app,omitempty"`
	// Inputs the run started with.
	Inputs map[string]string `json:"inputs,omitempty"`
	// Actor is who started it.
	Actor *Actor `json:"actor,omitempty"`
	// Conductor is the execution that started it (the first stage's PipelineRun).
	Conductor *ConductorRef `json:"conductor,omitempty"`
	// Parent is the run (namespace/name) this one is part of: a campaign, for an app's run.
	Parent string `json:"parent,omitempty"`
}

type Trigger struct {
	// +kubebuilder:validation:Enum=fixedArtifact;advisory;change
	Kind       string       `json:"kind"`
	Source     string       `json:"source,omitempty"`
	ReceivedAt *metav1.Time `json:"receivedAt,omitempty"`
}

type RunImpact struct {
	SBOMLabel  string         `json:"sbomLabel,omitempty"`
	Affected   int32          `json:"affected"`
	Classified Classification `json:"classified,omitempty"`
}

type Classification struct {
	AO             int32 `json:"ao"`
	Renovate       int32 `json:"renovate"`
	PolicyFailures int32 `json:"policyFailures"`
}

type RunStatus struct {
	Status   `json:",inline"`
	Trigger  *Trigger   `json:"trigger,omitempty"`
	Advisory string     `json:"advisory,omitempty"`
	Impact   *RunImpact `json:"impact,omitempty"`
	AppRuns  []string   `json:"appRuns,omitempty"`
	Ticket   string     `json:"ticket,omitempty"`
	// +listType=map
	// +listMapKey=step
	Steps []StepStatus `json:"steps,omitempty"`
	// Executions are the engine runs behind this run, in every engine.
	// +listType=map
	// +listMapKey=id
	Executions []Execution `json:"executions,omitempty"`
	// IDs gathered from the run's steps: later stages and outside deliverables join by them.
	IDs map[string]string `json:"ids,omitempty"`
	// Skipped are the items (apps) the run considered and left out, and why.
	Skipped []SkippedItem `json:"skipped,omitempty"`
}

// SkippedItem is an item a run left out.
type SkippedItem struct {
	Item   string `json:"item"`
	Reason string `json:"reason,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eerun
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.reason`
// +kubebuilder:printcolumn:name="Advisory",type=string,JSONPath=`.status.advisory`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Run struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              RunSpec   `json:"spec"`
	Status            RunStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type RunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Run `json:"items"`
}

// ---------------------------------------------------------------- Advisory

type AdvisorySpec struct{}

type AdvisoryStatus struct {
	Status            `json:",inline"`
	Package           string `json:"package,omitempty"`
	FixedVersion      string `json:"fixedVersion,omitempty"`
	VulnerableVersion string `json:"vulnerableVersion,omitempty"`
	CVE               string `json:"cve,omitempty"`
	Severity          string `json:"severity,omitempty"`
	Summary           string `json:"summary,omitempty"`
	// Published is when the CVE was published; UpstreamFixed lists the upstream fixed versions,
	// FixedVersion being the Lightwell backport the trigger carried.
	Published     *metav1.Time `json:"published,omitempty"`
	UpstreamFixed []string     `json:"upstreamFixed,omitempty"`
	// Ranges are the affected versions of the package, one per release line it is fixed on.
	Ranges []VersionRange `json:"ranges,omitempty"`
}

// VersionRange is a range of affected versions: from Introduced ("0" or empty: the first), up to
// Fixed (not affected) or LastAffected (affected); neither: every later version.
type VersionRange struct {
	Introduced   string `json:"introduced,omitempty"`
	Fixed        string `json:"fixed,omitempty"`
	LastAffected string `json:"lastAffected,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eeadv
// +kubebuilder:printcolumn:name="Package",type=string,JSONPath=`.status.package`
// +kubebuilder:printcolumn:name="Fixed",type=string,JSONPath=`.status.fixedVersion`
// +kubebuilder:printcolumn:name="CVE",type=string,JSONPath=`.status.cve`
type Advisory struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AdvisorySpec   `json:"spec,omitempty"`
	Status            AdvisoryStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type AdvisoryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Advisory `json:"items"`
}

// ---------------------------------------------------------------- App

// AppSource is where the app's EagleEye definition lives: a .eagleeye/ folder in its own repo.
type AppSource struct {
	GitlabProject string `json:"gitlabProject"`
	// +kubebuilder:default=main
	Ref string `json:"ref,omitempty"`
	// +kubebuilder:default=.eagleeye
	Path string `json:"path,omitempty"`
}

type AppSpec struct {
	GitlabPath string `json:"gitlabPath"`
	// Source, when set, makes the onboarder read the app's definition from its repo.
	Source *AppSource `json:"source,omitempty"`
	// Workflow names the Workflow the app's runs follow (resolved from its source).
	Workflow string `json:"workflow,omitempty"`
	// PromotionFlow names the flow the app's releases go through, environment to environment.
	PromotionFlow string `json:"promotionFlow,omitempty"`
	// Environments override the flow's environment bindings for this app, by name.
	Environments []EnvironmentDef `json:"environments,omitempty"`
}

// Policy is .lightwell/policy.json as read from the app's default branch.
type Policy struct {
	// +kubebuilder:validation:Enum="";ao;renovate
	RemediationOwner string `json:"remediationOwner"`
	// +kubebuilder:validation:Enum="";auto_approve;needs_approval
	Approval string `json:"approval"`
	Valid    bool   `json:"valid"`
	// Error is missing_or_unreadable, invalid_json, invalid_schema or http_<code>.
	Error string `json:"error,omitempty"`
	// URL opens the policy file where it is kept.
	URL string `json:"url,omitempty"`
}

type AppStatus struct {
	Status `json:",inline"`
	Policy *Policy `json:"policy,omitempty"`
	// SourceCommit is the commit of the .eagleeye/ folder last synced.
	SourceCommit string `json:"sourceCommit,omitempty"`
	// Conditions: Synced (the source was read) and Valid (its definition validates).
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eeapp
// +kubebuilder:printcolumn:name="Path",type=string,JSONPath=`.spec.gitlabPath`
// +kubebuilder:printcolumn:name="Owner",type=string,JSONPath=`.status.policy.remediationOwner`
// +kubebuilder:printcolumn:name="Approval",type=string,JSONPath=`.status.policy.approval`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
type App struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AppSpec   `json:"spec"`
	Status            AppStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type AppList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []App `json:"items"`
}

// ---------------------------------------------------------------- AppRun

type AppRunSpec struct {
	Run string `json:"run"`
	App string `json:"app"`
}

type AppImpact struct {
	MatchedPurls []string `json:"matchedPurls,omitempty"`
	// +kubebuilder:validation:Enum="";pending_mr;already_current
	Outcome string `json:"outcome,omitempty"`
}

// PolicySnapshot is the app policy at classification time.
type PolicySnapshot struct {
	RemediationOwner string `json:"remediationOwner,omitempty"`
	Approval         string `json:"approval,omitempty"`
}

type AppRunStatus struct {
	Status `json:",inline"`
	Impact *AppImpact      `json:"impact,omitempty"`
	Policy *PolicySnapshot `json:"policy,omitempty"`
	// +listType=map
	// +listMapKey=step
	Steps  []StepStatus `json:"steps,omitempty"`
	Ticket string       `json:"ticket,omitempty"`
	Change string       `json:"change,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eeapprun
// +kubebuilder:printcolumn:name="Run",type=string,JSONPath=`.spec.run`
// +kubebuilder:printcolumn:name="App",type=string,JSONPath=`.spec.app`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.reason`
type AppRun struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AppRunSpec   `json:"spec"`
	Status            AppRunStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type AppRunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AppRun `json:"items"`
}

// ---------------------------------------------------------------- WorkItem

type WorkItemSpec struct {
	// +kubebuilder:validation:Enum=servicenow;gitlab
	Provider string `json:"provider"`
}

type WorkItemStatus struct {
	Status `json:",inline"`
	Number string `json:"number,omitempty"`
	// +kubebuilder:validation:Enum=parent;child
	Role        string `json:"role,omitempty"`
	Parent      string `json:"parent,omitempty"`
	Title       string `json:"title,omitempty"`
	TicketState string `json:"ticketState,omitempty"`
	Comments    int32  `json:"comments,omitempty"`
	// MentionedIn are the merge requests that mention it (GitLab: !iid).
	MentionedIn []string `json:"mentionedIn,omitempty"`
	// Commands are the slash commands people commented on it (GitLab: /approve-plan...), oldest first.
	Commands []Command `json:"commands,omitempty"`
}

// Command is a slash command someone commented on a work item.
type Command struct {
	Command string      `json:"command"`
	By      string      `json:"by,omitempty"`
	At      metav1.Time `json:"at"`
	URL     string      `json:"url,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eewi
// +kubebuilder:printcolumn:name="Number",type=string,JSONPath=`.status.number`
// +kubebuilder:printcolumn:name="Role",type=string,JSONPath=`.status.role`
// +kubebuilder:printcolumn:name="Ticket",type=string,JSONPath=`.status.ticketState`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
type WorkItem struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              WorkItemSpec   `json:"spec"`
	Status            WorkItemStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type WorkItemList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []WorkItem `json:"items"`
}

// ---------------------------------------------------------------- AgentRun

type AgentRunSpec struct {
	// Runtime is the agent's runtime when known (opencode, claude-code...).
	Runtime string `json:"runtime,omitempty"`
	// Agent is the agent's name, as it identifies itself (MCP client, gen_ai.agent.name).
	Agent string `json:"agent"`
	Skill string `json:"skill,omitempty"`
}

// ToolCall is one tool the agent used (GitLab MCP, oc, TPA, a skill).
type ToolCall struct {
	At     metav1.Time `json:"at"`
	Server string      `json:"server"`
	Tool   string      `json:"tool"`
	// Target is what the call acted on, in a few words (branch, file, job, route).
	Target string `json:"target,omitempty"`
	// Outcome: ok, tool-error (the tool failed), refused (not allowed), rate-limited, error.
	// +kubebuilder:validation:Enum=ok;error;refused;tool-error;rate-limited
	Outcome    string `json:"outcome"`
	DurationMs int64  `json:"durationMs,omitempty"`
	// URL and ResultTitle are what the call made or returned (an issue, a merge request).
	URL         string `json:"url,omitempty"`
	ResultTitle string `json:"resultTitle,omitempty"`
	// RequestID joins the call across the gateway's audit log and its traces; Status is the
	// gateway's HTTP status; Arguments are the call's arguments as traced.
	RequestID string            `json:"requestId,omitempty"`
	Status    int32             `json:"status,omitempty"`
	Arguments map[string]string `json:"arguments,omitempty"`
	// Error is the tool's error type; Traces the call's traces (tool server, gateway).
	Error  string      `json:"error,omitempty"`
	Traces []CallTrace `json:"traces,omitempty"`
}

// CallTrace is one trace of a tool call in the tracing backend.
type CallTrace struct {
	// +kubebuilder:validation:Enum=tool;gateway
	Kind    string `json:"kind"`
	TraceID string `json:"traceId"`
	SpanID  string `json:"spanId,omitempty"`
}

type AgentRunStatus struct {
	Status `json:",inline"`
	// +kubebuilder:validation:Enum="";pending_mr;already_current;verified;failed
	Outcome string     `json:"outcome,omitempty"`
	Summary string     `json:"summary,omitempty"`
	Calls   []ToolCall `json:"calls,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eeagent
// +kubebuilder:printcolumn:name="Agent",type=string,JSONPath=`.spec.agent`
// +kubebuilder:printcolumn:name="Outcome",type=string,JSONPath=`.status.outcome`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
type AgentRun struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              AgentRunSpec   `json:"spec"`
	Status            AgentRunStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type AgentRunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AgentRun `json:"items"`
}

// ---------------------------------------------------------------- Change

type ChangeSpec struct {
	// +kubebuilder:validation:Enum=gitlab
	Provider string `json:"provider"`
}

// Handoff is the agent-handoff JSON block at the end of the MR description.
type Handoff struct {
	ArtifactID      string `json:"artifact_id"`
	NewVersion      string `json:"new_version"`
	SourceBranch    string `json:"source_branch"`
	TargetBranch    string `json:"target_branch"`
	ProjectID       int64  `json:"project_id"`
	MergeRequestIID int64  `json:"merge_request_iid"`
}

type Merge struct {
	// +kubebuilder:validation:Enum=person;automation
	By    string       `json:"by"`
	Actor string       `json:"actor,omitempty"`
	At    *metav1.Time `json:"at,omitempty"`
}

type Commit struct {
	SHA   string      `json:"sha"`
	Title string      `json:"title"`
	Actor Actor       `json:"actor"`
	At    metav1.Time `json:"at"`
	URL   string      `json:"url,omitempty"`
}

type ChangeStatus struct {
	Status       `json:",inline"`
	Title        string `json:"title,omitempty"`
	SourceBranch string `json:"sourceBranch,omitempty"`
	TargetBranch string `json:"targetBranch,omitempty"`
	// +kubebuilder:validation:Enum="";opened;merged;closed
	MRState      string   `json:"mrState,omitempty"`
	Handoff      *Handoff `json:"handoff,omitempty"`
	HandoffValid bool     `json:"handoffValid,omitempty"`
	Merge        *Merge   `json:"merge,omitempty"`
	// Commits on the source branch, oldest first.
	Commits []Commit `json:"commits,omitempty"`
	// MergeCommit is the commit the merge made on the target branch.
	MergeCommit *Commit `json:"mergeCommit,omitempty"`
	// Lost: the target branch no longer holds the merge commit (its history was rewritten), and
	// the push that did it.
	Lost *Lost `json:"lost,omitempty"`
}

// Lost is the push that rewrote a branch without a merged change.
type Lost struct {
	At  *metav1.Time `json:"at,omitempty"`
	By  string       `json:"by,omitempty"`
	URL string       `json:"url,omitempty"`
	// Commit is the branch head that push left.
	Commit string `json:"commit,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eechange
// +kubebuilder:printcolumn:name="MR",type=string,JSONPath=`.status.mrState`
// +kubebuilder:printcolumn:name="Merged by",type=string,JSONPath=`.status.merge.by`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
type Change struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              ChangeSpec   `json:"spec"`
	Status            ChangeStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type ChangeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Change `json:"items"`
}

// ---------------------------------------------------------------- Check

type CheckSpec struct {
	Change   string `json:"change"`
	AgentRun string `json:"agentRun,omitempty"`
	// +kubebuilder:validation:Enum=verify;ephemeralSmoke;prPipeline;sbomVerify
	Kind string `json:"kind"`
}

type CheckStatus struct {
	Status  `json:",inline"`
	Summary string `json:"summary,omitempty"`
	// Runs are every run of the check, oldest first (the status above is the latest's).
	Runs []CheckRun `json:"runs,omitempty"`
}

// CheckRun is one run of a check.
type CheckRun struct {
	Name       string       `json:"name"`
	State      State        `json:"state,omitempty"`
	SHA        string       `json:"sha,omitempty"`
	StartedAt  *metav1.Time `json:"startedAt,omitempty"`
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
	URL        string       `json:"url,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eecheck
// +kubebuilder:printcolumn:name="Kind",type=string,JSONPath=`.spec.kind`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Summary",type=string,JSONPath=`.status.summary`
type Check struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              CheckSpec   `json:"spec"`
	Status            CheckStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type CheckList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Check `json:"items"`
}

// ---------------------------------------------------------------- Gate

type GateSpec struct {
	// Binding is the engine that holds and enforces the gate, and the gate in it
	// (ao node, tekton approvalTask, gitlab-ci job, gitops-promoter key, argocd application).
	Binding `json:",inline"`
	// Kind is what the gate is, in the UI's words.
	// +kubebuilder:validation:Enum=approval;check;health;identity;policy;window
	Kind string `json:"kind,omitempty"`
	// Promotion names the Promotion this gate holds, for promotion gates.
	Promotion string `json:"promotion,omitempty"`
}

type GateStatus struct {
	Status `json:",inline"`
	// +kubebuilder:validation:Enum="";policy;eda;person
	DecidedBy string `json:"decidedBy,omitempty"`
	Decider   string `json:"decider,omitempty"`
	Notes     string `json:"notes,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eegate
// +kubebuilder:printcolumn:name="Engine",type=string,JSONPath=`.spec.engine`
// +kubebuilder:printcolumn:name="Kind",type=string,JSONPath=`.spec.kind`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Decided by",type=string,JSONPath=`.status.decidedBy`
type Gate struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              GateSpec   `json:"spec"`
	Status            GateStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type GateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Gate `json:"items"`
}

// ---------------------------------------------------------------- Build

type BuildSpec struct {
	// Change is the change that made the build, when the builder knows it; a build of a pushed commit
	// joins its change by commit (status.identifiers.commitSha).
	Change string `json:"change,omitempty"`
}

// Image is a container image a build produced or an environment runs.
type Image struct {
	Name   string `json:"name"`
	Ref    string `json:"ref"`
	Digest string `json:"digest"`
	// Signed is unknown (unset) until a signature source is connected.
	Signed *bool `json:"signed,omitempty"`
	// SBOM is the name of the SBOM object of this image.
	SBOM string `json:"sbom,omitempty"`
}

type BuildStatus struct {
	Status `json:",inline"`
	// +kubebuilder:validation:Enum="";Succeeded;Failed;Cancelled;TimedOut
	BuildState string  `json:"buildState,omitempty"`
	Images     []Image `json:"images,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eebuild
// +kubebuilder:printcolumn:name="Build",type=string,JSONPath=`.status.buildState`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
type Build struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              BuildSpec   `json:"spec,omitempty"`
	Status            BuildStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type BuildList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Build `json:"items"`
}

// ---------------------------------------------------------------- Deployment

type DeploymentSpec struct {
	App         string `json:"app"`
	Environment string `json:"environment"`
}

// Rollout is one change of what an environment runs, traced back to where it came from.
type Rollout struct {
	At       metav1.Time `json:"at"`
	Revision string      `json:"revision"`
	Image    *Image      `json:"image,omitempty"`
	Health   string      `json:"health,omitempty"`
	// Run, Build and Change name the EagleEye objects behind the rollout, when it came from a run.
	Run       string `json:"run,omitempty"`
	Build     string `json:"build,omitempty"`
	Change    string `json:"change,omitempty"`
	Promotion string `json:"promotion,omitempty"`
	Title     string `json:"title,omitempty"`
}

// Event is an Argo CD or Kubernetes event of the environment.
type Event struct {
	At metav1.Time `json:"at"`
	// +kubebuilder:validation:Enum=argocd;kubernetes
	Source  string `json:"source"`
	Type    string `json:"type,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Object  string `json:"object,omitempty"`
	Message string `json:"message"`
}

type DeploymentStatus struct {
	Status `json:",inline"`
	Sync   string `json:"sync,omitempty"`
	Health string `json:"health,omitempty"`
	// Image is what the environment runs now.
	Image *Image `json:"image,omitempty"`
	// History holds the rollouts, newest first.
	History []Rollout `json:"history,omitempty"`
	// Events holds the latest events, newest first.
	Events []Event `json:"events,omitempty"`
	// Release is what the environment's branch holds, for the release identity view.
	Release *EnvironmentRelease `json:"release,omitempty"`
}

// EnvironmentRelease is the head of an environment branch: its release.json and rendered manifests.
type EnvironmentRelease struct {
	Branch  string `json:"branch"`
	Head    string `json:"head"`
	HeadURL string `json:"headUrl,omitempty"`
	// DrySHA is the source commit the branch was rendered from.
	DrySHA        string            `json:"drySha,omitempty"`
	CommitURL     string            `json:"commitUrl,omitempty"`
	Images        map[string]string `json:"images,omitempty"`
	ManifestsHash string            `json:"manifestsHash,omitempty"`
	// Manifests are left out when too large to keep on the object.
	Manifests string `json:"manifests,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eedeploy
// +kubebuilder:printcolumn:name="App",type=string,JSONPath=`.spec.app`
// +kubebuilder:printcolumn:name="Env",type=string,JSONPath=`.spec.environment`
// +kubebuilder:printcolumn:name="Sync",type=string,JSONPath=`.status.sync`
// +kubebuilder:printcolumn:name="Health",type=string,JSONPath=`.status.health`
type Deployment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              DeploymentSpec   `json:"spec"`
	Status            DeploymentStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type DeploymentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Deployment `json:"items"`
}

// ---------------------------------------------------------------- SBOM

type SBOMSpec struct {
	// Subject is what the SBOM describes: an image digest, or a repository for a source SBOM.
	Subject string `json:"subject"`
	App     string `json:"app,omitempty"`
}

type SBOMStatus struct {
	Status `json:",inline"`
	// Origin is where the SBOM comes from, e.g. tpa.
	Origin string `json:"origin,omitempty"`
	Format string `json:"format,omitempty"`
	// Labels are the TPA labels, e.g. sdlc-demo-<guid>.
	Labels []string `json:"labels,omitempty"`
	// Packages are package URLs (purl, no qualifiers), as many as fit; Total counts all components.
	Packages []string `json:"packages,omitempty"`
	Total    int32    `json:"total,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eesbom
// +kubebuilder:printcolumn:name="App",type=string,JSONPath=`.spec.app`
// +kubebuilder:printcolumn:name="Subject",type=string,JSONPath=`.spec.subject`
// +kubebuilder:printcolumn:name="Total",type=integer,JSONPath=`.status.total`
type SBOM struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              SBOMSpec   `json:"spec"`
	Status            SBOMStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type SBOMList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []SBOM `json:"items"`
}

// ---------------------------------------------------------------- PromotionFlow

// EnvironmentDef is an environment and the engine that reports what runs there.
type EnvironmentDef struct {
	Name string `json:"name"`
	// Deploy is the engine that deploys and reports it (argocd application...). Refs may use
	// {{app}}, {{env}} and {{guid}}.
	Deploy Binding `json:"deploy,omitempty"`
}

// GateDef is a gate on a promotion: what it is, and the engine that holds and enforces it.
type GateDef struct {
	Name string `json:"name"`
	// +kubebuilder:validation:Enum=approval;check;health;identity;policy;window
	Kind   string  `json:"kind"`
	Source Binding `json:"source"`
}

// PromotionDef is one hop of the flow: how a release goes from one environment to the next.
type PromotionDef struct {
	From string `json:"from"`
	To   string `json:"to"`
	// By is the engine that performs the hop (gitops-promoter, argocd, gitlab-ci, tekton, ao, events).
	By    Binding   `json:"by"`
	Gates []GateDef `json:"gates,omitempty"`
}

type PromotionFlowSpec struct {
	Engines map[string]EngineSpec `json:"engines"`
	// Environments in promotion order; Promotions are the hops, any DAG (fan-out allowed).
	Environments []EnvironmentDef `json:"environments"`
	Promotions   []PromotionDef   `json:"promotions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eeflow
type PromotionFlow struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              PromotionFlowSpec `json:"spec"`
	Status            Status            `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type PromotionFlowList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []PromotionFlow `json:"items"`
}

// ---------------------------------------------------------------- Promotion

// ReleaseRef is what is promoted: the commit and the images built from it.
type ReleaseRef struct {
	Revision string  `json:"revision"`
	Title    string  `json:"title,omitempty"`
	Images   []Image `json:"images,omitempty"`
	// Run and Change name the EagleEye objects the release came from, when it came from a run.
	Run    string `json:"run,omitempty"`
	Change string `json:"change,omitempty"`
}

type PromotionSpec struct {
	App     string     `json:"app"`
	Flow    string     `json:"flow"`
	From    string     `json:"from"`
	To      string     `json:"to"`
	Release ReleaseRef `json:"release"`
}

type PromotionStatus struct {
	Status `json:",inline"`
	// Execution is the hop in its engine: the promotion MR, the sync, the pipeline...
	Execution *Execution `json:"execution,omitempty"`
	// Actor merged or approved the hop.
	Actor *Actor `json:"actor,omitempty"`
	// Gates names the Gate objects holding this promotion.
	Gates []string `json:"gates,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eepromo
// +kubebuilder:printcolumn:name="App",type=string,JSONPath=`.spec.app`
// +kubebuilder:printcolumn:name="From",type=string,JSONPath=`.spec.from`
// +kubebuilder:printcolumn:name="To",type=string,JSONPath=`.spec.to`
// +kubebuilder:printcolumn:name="Release",type=string,JSONPath=`.spec.release.revision`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
type Promotion struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              PromotionSpec   `json:"spec"`
	Status            PromotionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type PromotionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Promotion `json:"items"`
}

func init() {
	SchemeBuilder.Register(
		&Workflow{}, &WorkflowList{},
		&Run{}, &RunList{},
		&Advisory{}, &AdvisoryList{},
		&App{}, &AppList{},
		&AppRun{}, &AppRunList{},
		&WorkItem{}, &WorkItemList{},
		&AgentRun{}, &AgentRunList{},
		&Change{}, &ChangeList{},
		&Check{}, &CheckList{},
		&Gate{}, &GateList{},
		&Build{}, &BuildList{},
		&Deployment{}, &DeploymentList{},
		&SBOM{}, &SBOMList{},
		&PromotionFlow{}, &PromotionFlowList{},
		&Promotion{}, &PromotionList{},
	)
}
