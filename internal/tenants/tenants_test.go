package tenants

import (
	"fmt"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const cfg = `
selector: example.io/guid
settings: tenant-settings
namespace: build-${TENANT}
vars: {SHOW: "${route:user-${TENANT}-showroom}/x"}
include: [extra.yaml]
manifests: |
  apiVersion: v1
  kind: Secret
  metadata: {name: eagleeye-engine-tpa-${TENANT}, namespace: eagleeye-system}
  stringData:
    type: tpa
    url: ${TPA_URL}
    clientSecret: ${secret:build-${TENANT}/oidc-cli/client-secret}
    showroom: ${route:user-${TENANT}-showroom}
  ---
  apiVersion: tekton.dev/v1
  kind: Pipeline
  metadata: {name: publish, namespace: ${NAMESPACE}}
  spec:
    tasks: [{name: t, params: [{name: v, value: $(params.v)}], taskSpec: {steps: [{name: s, script: 'echo ${HOME}'}]}}]
each:
  - apiVersion: pipelinesascode.tekton.dev/v1alpha1
    kind: Repository
    namespace: build-${TENANT}
    vars: {PATH: spec.url|path}
    manifests: |
      apiVersion: eagleeye.io/v1alpha1
      kind: App
      metadata: {name: ${NAME}, namespace: ${NAMESPACE}}
      spec: {gitlabPath: ${PATH}}
`

func TestFindAndRender(t *testing.T) {
	c, err := Parse(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.Files = map[string]string{"extra.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: extra, namespace: ${NAMESPACE}}\ndata: {show: ${SHOW}}\n"}
	labels := map[string]map[string]string{
		"tenant-b": {"example.io/guid": "bbb"},
		"tenant-a": {"example.io/guid": "aaa"},
		"snow-a":   {"example.io/guid": "aaa"}, // another of its namespaces: its settings are in tenant-a
		"nexus-a":  {"example.io/guid": "aaa"}, // sorts first and holds a smaller settings ConfigMap
		"other":    {"x": "y"},
	}
	settings := map[string]map[string]string{
		"tenant-a": {"TPA_URL": "https://tpa-aaa", "HOOK": "home"},
		"nexus-a":  {"HOOK": "nexus", "NEXUS_ONLY": "n"},
	}
	settings["tenant-a"]["MORE"] = "m"
	ts := c.Find(labels, settings)
	if len(ts) != 2 || ts[0].ID != "aaa" || ts[0].Home != "tenant-a" || ts[0].Namespace != "build-aaa" || ts[1].Home != "tenant-b" {
		t.Fatalf("tenants: %+v", ts)
	}
	if v := ts[0].Vars; v["HOOK"] != "home" || v["NEXUS_ONLY"] != "n" || v["TPA_URL"] != "https://tpa-aaa" {
		t.Fatalf("merged vars: %v", v)
	}
	lk := Lookups{
		Secret: func(ns, name, key string) (string, error) { return ns + "/" + name + "/" + key, nil },
		Route:  func(ns, name string) (string, error) { return "https://" + ns + ".apps", nil },
		List: func(apiVersion, kind, ns string) ([]unstructured.Unstructured, error) {
			r := unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"url": "https://gitlab/acme-" + ns + "/app1"}}}
			r.SetName("app1")
			return []unstructured.Unstructured{r}, nil
		},
	}
	objs, err := c.Render(&ts[0], lk)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 4 {
		t.Fatalf("objects: %d", len(objs))
	}
	sd := objs[0].Object["stringData"].(map[string]any)
	if sd["url"] != "https://tpa-aaa" || sd["clientSecret"] != "build-aaa/oidc-cli/client-secret" || sd["showroom"] != "https://user-aaa-showroom.apps" {
		t.Fatalf("secret: %v", sd)
	}
	if objs[0].GetLabels()[LabelTenant] != "aaa" || objs[0].GetLabels()[LabelManaged] != Managed {
		t.Fatalf("labels: %v", objs[0].GetLabels())
	}
	// Tekton's $(params.v) and a script's ${HOME} are not ours: kept as they are
	p := fmt.Sprint(objs[1].Object["spec"])
	if objs[1].GetNamespace() != "build-aaa" || !strings.Contains(p, "$(params.v)") || !strings.Contains(p, "${HOME}") {
		t.Fatalf("pipeline: %s %s", objs[1].GetNamespace(), p)
	}
	if fmt.Sprint(objs[2].Object["data"]) != "map[show:https://user-aaa-showroom.apps/x]" {
		t.Fatalf("included: %v", objs[2].Object)
	}
	if objs[3].GetName() != "app1" || fmt.Sprint(objs[3].Object["spec"]) != "map[gitlabPath:acme-build-aaa/app1]" {
		t.Fatalf("app: %v", objs[3].Object)
	}
	// a lookup that fails: nothing for that tenant
	lk.Secret = func(ns, name, key string) (string, error) { return "", fmt.Errorf("no secret %s", name) }
	if _, err := c.Render(&ts[0], lk); err == nil {
		t.Fatal("want an error")
	}
}
