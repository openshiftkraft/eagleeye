package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func TestDesignerCheckSaveRead(t *testing.T) {
	ctx := context.Background()
	sample, err := os.ReadFile("../../samples/workflows/issue-to-production-tekton.yaml")
	if err != nil {
		t.Fatal(err)
	}
	chk, _ := CheckWorkflowYAML(sample)
	if !chk.Valid || chk.Name != "issue-to-production-tekton" || len(chk.Spec.Steps) != 11 {
		t.Fatalf("check = %+v", chk)
	}
	bad, _ := CheckWorkflowYAML([]byte("apiVersion: eagleeye.io/v1alpha1\nkind: Workflow\nmetadata: {name: x}\nspec: {engines: {}, stepz: []}\n"))
	if bad.Valid || !strings.Contains(strings.Join(bad.Errors, " "), "stepz") {
		t.Errorf("unknown field: %+v", bad)
	}

	c := cluster(t)
	if _, err := SaveTemplate(ctx, c, "eagleeye-system", "my-flow", sample); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveTemplate(ctx, c, "eagleeye-system", "my-flow", sample); err != nil { // update
		t.Fatal(err)
	}
	ts, err := WorkflowTemplates(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	var mine *WorkflowTemplate
	for i := range ts {
		if ts[i].Name == "my-flow" {
			mine = &ts[i]
		}
	}
	if mine == nil || mine.Steps != 11 || mine.Title == "" || len(mine.Engines) != 4 {
		t.Fatalf("templates = %+v", ts)
	}
	y, err := TemplateYAML(ctx, c, "eagleeye-system", "my-flow")
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := CheckWorkflowYAML(y); !again.Valid || strings.Contains(string(y), "creationTimestamp") {
		t.Errorf("round trip: %+v\n%s", again, y)
	}
	var saved v1alpha1.Workflow
	c.Get(ctx, clientKey("eagleeye-system", "my-flow"), &saved)
	if saved.Labels["eagleeye.io/template"] != "true" {
		t.Errorf("labels = %v", saved.Labels)
	}
}

func TestDesignerHTTP(t *testing.T) {
	c := cluster(t)
	srv := httptest.NewServer(HandlerWith(Fixed(c), &Onboarding{}))
	defer srv.Close()
	res, err := http.Post(srv.URL+"/api/workflows/check", "application/yaml", strings.NewReader("kind: Nope"))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("check: %v %v", res, err)
	}
	res, _ = http.Get(srv.URL + "/api/engine-types")
	if res.StatusCode != http.StatusOK {
		t.Errorf("engine-types: %d", res.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/workflows/templates/eagleeye-system/x", strings.NewReader(""))
	if res, _ := http.DefaultClient.Do(req); res.StatusCode != http.StatusInternalServerError {
		t.Errorf("save without a writer: %d", res.StatusCode)
	}
}

func clientKey(ns, name string) client.ObjectKey { return client.ObjectKey{Namespace: ns, Name: name} }
