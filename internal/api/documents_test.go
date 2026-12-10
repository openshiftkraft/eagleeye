package api

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
)

// A run's documents: where its flow says, its params filled in; one not written yet is left out.
func TestRunDocuments(t *testing.T) {
	// the API's own scheme and mapper: a kind or resource the API cannot read fails here
	scheme := decode.Scheme
	ns := "build-t1"
	flow := &v1alpha1.Flow{ObjectMeta: metav1.ObjectMeta{Name: "intake", Namespace: ns}, Spec: v1alpha1.FlowSpec{
		Stages: []v1alpha1.FlowStage{{Stage: 1, Documents: map[string]string{
			"Backport brief": "configmap/briefs/${group}_${artifact}_${version}.md",
			"Report":         "configmap/reports/${missing}.md",
		}}}}}
	run := func(name, version string) *v1alpha1.Run {
		return &v1alpha1.Run{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Spec: v1alpha1.RunSpec{Flow: "intake",
			Inputs: map[string]string{"group": "com.h2database", "artifact": "h2", "version": version}}}
	}
	cm := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "briefs", "namespace": ns},
		"data":     map[string]any{"com.h2database_h2_2.1.214.rhlw-00001.md": "# Backport brief"}}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithRESTMapper(decode.Mapper()).
		WithObjects(flow, run("r1", "2.1.214.rhlw-00001"), run("r2", "1.4.200.rhlw-00002"), cm).Build()

	docs, err := RunDocuments(context.Background(), c, ns, "r1")
	if err != nil || len(docs) != 1 || docs[0].Title != "Backport brief" || docs[0].Name != "com.h2database_h2_2.1.214.rhlw-00001.md" ||
		docs[0].Markdown != "# Backport brief" {
		t.Fatalf("r1: %+v %v", docs, err)
	}
	if docs, err := RunDocuments(context.Background(), c, ns, "r2"); err != nil || len(docs) != 0 {
		t.Fatalf("r2 (not written yet): %+v %v", docs, err)
	}
}
