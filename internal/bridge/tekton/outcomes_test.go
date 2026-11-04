package tekton

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func TestTestRunFromTestOutput(t *testing.T) {
	app := &v1alpha1.App{}
	app.Name, app.Namespace = "shop", "shop-gitops"
	tr := unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "shop-main-x-test", "namespace": "shop-ci",
			"labels": map[string]any{"tekton.dev/pipelineTask": "test", "tekton.dev/pipelineRun": "shop-main-x"}},
		"status": map[string]any{"results": []any{
			map[string]any{"name": "TEST_OUTPUT", "value": `{"result":"FAILURE","timestamp":"1700000000","successes":5,"failures":2,"warnings":1,"note":"2 failed"}`},
		}},
	}}
	got := testRun(app, tr, "environment", "qa", "", "abcdef1234567", "https://console.example")
	if got == nil {
		t.Fatal("no TestRun from TEST_OUTPUT")
	}
	s := got.Status
	if got.Name != "shop-test-abcdef1-qa" || got.Spec.Scope != "environment" || got.Spec.Environment != "qa" || got.Spec.Task != "test" ||
		s.Result != "FAILURE" || s.Successes != 5 || s.Failures != 2 || s.Warnings != 1 || s.State != v1alpha1.Failed ||
		len(s.Links) != 1 || s.Links[0].URL != "https://console.example/k8s/ns/shop-ci/tekton.dev~v1~TaskRun/shop-main-x-test/logs" {
		t.Errorf("TestRun = %s %+v %+v", got.Name, got.Spec, s)
	}
	tr.Object["status"] = map[string]any{"results": []any{map[string]any{"name": "summary", "value": "3 tests"}}}
	if testRun(app, tr, "build", "", "", "abc", "") != nil {
		t.Error("a TaskRun without TEST_OUTPUT made a TestRun")
	}
}
