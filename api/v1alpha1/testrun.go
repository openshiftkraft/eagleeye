package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// ---------------------------------------------------------------- TestRun

// TestRunSpec says what a test run tested: an app's commit, in a build, an environment or a
// change. Joined to the rest by commit SHA (and change name for a merge request's checks).
type TestRunSpec struct {
	App string `json:"app"`
	// Scope is where the tests ran: build (the commit's build), environment (a deployed
	// environment's verification), change (a merge request's checks).
	// +kubebuilder:validation:Enum=build;environment;change
	Scope       string `json:"scope"`
	Commit      string `json:"commit,omitempty"`
	Environment string `json:"environment,omitempty"`
	Change      string `json:"change,omitempty"`
	// Task is the step that ran the tests (the pipeline task's name).
	Task string `json:"task,omitempty"`
}

// TestRunStatus is the outcome, as the step reported it in the TEST_OUTPUT convention (Konflux:
// a task result with JSON {result, timestamp, successes, failures, warnings, note}).
type TestRunStatus struct {
	Status `json:",inline"`
	// +kubebuilder:validation:Enum="";SUCCESS;FAILURE;WARNING;SKIPPED;ERROR
	Result    string `json:"result,omitempty"`
	Successes int32  `json:"successes"`
	Failures  int32  `json:"failures"`
	Warnings  int32  `json:"warnings"`
	Note      string `json:"note,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=eagleeye,shortName=eetest
// +kubebuilder:printcolumn:name="App",type=string,JSONPath=`.spec.app`
// +kubebuilder:printcolumn:name="Scope",type=string,JSONPath=`.spec.scope`
// +kubebuilder:printcolumn:name="Env",type=string,JSONPath=`.spec.environment`
// +kubebuilder:printcolumn:name="Result",type=string,JSONPath=`.status.result`
// +kubebuilder:printcolumn:name="Passed",type=integer,JSONPath=`.status.successes`
// +kubebuilder:printcolumn:name="Failed",type=integer,JSONPath=`.status.failures`
type TestRun struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              TestRunSpec   `json:"spec"`
	Status            TestRunStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type TestRunList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TestRun `json:"items"`
}

func init() {
	SchemeBuilder.Register(&TestRun{}, &TestRunList{})
}
