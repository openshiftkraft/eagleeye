package tenants

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// The Lightwell tenants (the chart's files/tenants.yaml, rendered as the chart does with and without
// OpenShell, Promoter and the attestation viewers) render for a tenant: every object has a kind, a
// name and a namespace.
func TestLightwellSample(t *testing.T) {
	for _, on := range []bool{false, true} {
		values := map[string]any{"openshell": map[string]any{"enabled": on}, "promotion": map[string]any{"enabled": on},
			"attestationViewer": map[string]any{"enabled": on}}
		t.Run(map[bool]string{false: "lab-only", true: "openshell-promoter-attestations"}[on], func(t *testing.T) { lightwell(t, values, on) })
	}
}

func lightwell(t *testing.T, values map[string]any, viewer bool) {
	dir := "../../deploy/chart/eagleeye/files"
	raw, err := os.ReadFile(filepath.Join(dir, "tenants.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := template.Must(template.New("tenants").Parse(string(raw))).Execute(&b, map[string]any{"Values": values}); err != nil {
		t.Fatal(err)
	}
	c, err := Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	c.Files = map[string]string{}
	for _, f := range c.Include {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		c.Files[f] = string(b)
	}
	ts := c.Find(map[string]map[string]string{"lightwell-tenant-abcde": {"lightwell.guid": "abcde"}},
		map[string]map[string]string{"lightwell-tenant-abcde": {"GUID": "abcde", "TPA_URL": "https://tpa-abcde", "SNOW_URL": "https://snow",
			"KEYCLOAK_URL": "https://sso", "KEYCLOAK_TPA_REALM": "sso", "TPA_OAUTH_CLIENT_ID": "tpa-cli", "GITLAB_URL": "https://gitlab"}})
	ts[0].Vars["EAGLEEYE_NAMESPACE"] = "eagleeye-system"
	objs, err := c.Render(&ts[0], Lookups{
		Secret: func(ns, name, key string) (string, error) { return "s", nil },
		Route:  func(ns, name string) (string, error) { return "https://showroom", nil },
		List: func(apiVersion, kind, ns string) ([]unstructured.Unstructured, error) {
			if kind == "Route" { // the tenant's attestation viewer
				if ns != "attestation-viewer-abcde" {
					t.Errorf("viewer routes listed in %s", ns)
				}
				r := unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"to": map[string]any{"name": "attestation-viewer"}}}}
				r.SetName("attestation-viewer")
				return []unstructured.Unstructured{r}, nil
			}
			r := unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"url": "https://gitlab/acme-abcde/app1"}}}
			r.SetName("app1")
			return []unstructured.Unstructured{r}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		t.Logf("%s %s/%s", o.GetKind(), o.GetNamespace(), o.GetName())
		if o.GetNamespace() == "" {
			t.Errorf("%s %s: no namespace", o.GetKind(), o.GetName())
		}
	}
	// TPA and Snow Secrets, the publish Roles in the tenant's Nexus and TPA namespaces, the publish
	// Task and Pipeline, one App per repository, and the attestation viewer's Secret when it is on
	want := 9
	if viewer {
		want = 10
		v := objs[len(objs)-1]
		data, _, _ := unstructured.NestedStringMap(v.Object, "stringData")
		if v.GetName() != "eagleeye-engine-attestation-viewer-abcde" || v.GetNamespace() != "eagleeye-system" ||
			data["type"] != "attestation-viewer" || data["namespace"] != "build-abcde" ||
			data["url"] != "http://attestation-viewer.attestation-viewer-abcde.svc:8080" {
			t.Errorf("viewer Secret: %s/%s %v", v.GetNamespace(), v.GetName(), data)
		}
	}
	if len(objs) != want {
		t.Fatalf("objects: %d, want %d", len(objs), want)
	}
}
