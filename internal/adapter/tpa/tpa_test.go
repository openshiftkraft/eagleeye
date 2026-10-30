package tpa

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

// fakeTPA answers like the RHTPA 3 instance deployed on the test cluster.
func fakeTPA(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		switch {
		case r.URL.Path == "/realms/trustify/protocol/openid-connect/token":
			r.ParseForm()
			if r.Form.Get("client_secret") != "s3cret" {
				http.Error(w, "bad client", http.StatusUnauthorized)
				return
			}
			enc.Encode(map[string]string{"access_token": "tok"})
		case r.Header.Get("Authorization") != "Bearer tok":
			http.Error(w, "401", http.StatusUnauthorized)
		case r.URL.Path == "/api/v3/sbom":
			if r.URL.Query().Get("q") != "label:app=lw-demo-help-app" {
				enc.Encode(map[string]any{"items": []any{}})
				return
			}
			enc.Encode(map[string]any{"items": []any{map[string]any{"id": "urn:uuid:0192", "name": "Help-Im-Vulnerable",
				"ingested": "2026-10-30T15:40:00Z",
				"labels":   map[string]string{"app": "lw-demo-help-app", "digest": "sha256:9f86d081884c7d659a2feaa0c55ad015", "revision": "merge9", "type": "cyclonedx"}}}})
		case strings.HasPrefix(r.URL.Path, "/api/v3/sbom/urn:uuid:0192/packages"):
			enc.Encode(map[string]any{"total": 2, "items": []any{
				map[string]any{"purl": []any{map[string]string{"purl": "pkg:maven/com.fasterxml.woodstox/woodstox-core@6.0.3?type=jar"}}},
				map[string]any{"purl": []any{map[string]string{"purl": "pkg:maven/org.json/json@20220320?type=jar"}}}}})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestObserve(t *testing.T) {
	srv := fakeTPA(t)
	defer srv.Close()
	wf := &v1alpha1.Workflow{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app-workflow", Namespace: "eagleeye-apps"},
		Spec: v1alpha1.WorkflowSpec{Engines: map[string]v1alpha1.EngineSpec{"tpa": {Type: "tpa"}}}}
	app := &v1alpha1.App{ObjectMeta: metav1.ObjectMeta{Name: "lw-demo-help-app", Namespace: "eagleeye-apps"},
		Spec: v1alpha1.AppSpec{Workflow: wf.Name}}
	other := &v1alpha1.App{ObjectMeta: metav1.ObjectMeta{Name: "no-tpa", Namespace: "eagleeye-apps"}}
	res := correlate.FromObjects([]client.Object{app, other, wf})
	a := &Adapter{Engine: "tpa", BaseURL: srv.URL, IssuerURL: srv.URL + "/realms/trustify", ClientID: "cli", ClientSecret: "s3cret",
		Resolve: func(context.Context) (*correlate.Resolver, error) { return res, nil }}

	objs, err := a.Observe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 1 {
		t.Fatalf("objects = %d", len(objs))
	}
	s := objs[0].(*v1alpha1.SBOM)
	if s.Name != "lw-demo-help-app-9f86d081884c" || s.Spec.Subject != "sha256:9f86d081884c7d659a2feaa0c55ad015" ||
		len(s.Status.Packages) != 2 || s.Status.Packages[0] != "pkg:maven/com.fasterxml.woodstox/woodstox-core@6.0.3" ||
		s.Status.Identifiers["revision"] != "merge9" || s.Status.Links[0].Label != "TPA" {
		t.Errorf("sbom = %+v", s)
	}

	a.ClientSecret = "wrong"
	if _, err := a.Observe(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("bad secret: err = %v", err)
	}
}
