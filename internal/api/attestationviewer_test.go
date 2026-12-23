package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
)

const hexA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func viewerSecret(name, ns, u string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "eagleeye-system"},
		Data: map[string][]byte{"type": []byte("attestation-viewer"), "namespace": []byte(ns), "url": []byte(u),
			"repositoryPrefix": []byte("oci/")}}
}

// a viewer who reads build-a and not build-b
func tenantReader() client.Reader {
	return fake.NewClientBuilder().WithScheme(decode.Scheme).WithRESTMapper(decode.Mapper()).
		WithInterceptorFuncs(interceptor.Funcs{List: func(ctx context.Context, c client.WithWatch, l client.ObjectList, o ...client.ListOption) error {
			lo := (&client.ListOptions{}).ApplyOptions(o)
			if _, ok := l.(*v1alpha1.RunList); ok && lo.Namespace != "build-a" {
				return apierrors.NewForbidden(schema.GroupResource{Group: "eagleeye.io", Resource: "runs"}, "", nil)
			}
			return c.List(ctx, l, o...)
		}}).Build()
}

func attestationServer(t *testing.T) (*httptest.Server, *[]string) {
	var calls []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "upstream=1")
		w.Write([]byte(`[]`))
	}))
	t.Cleanup(up.Close)
	own := fake.NewClientBuilder().WithObjects(
		viewerSecret("eagleeye-engine-attestation-viewer-a", "build-a", up.URL),
		viewerSecret("eagleeye-engine-attestation-viewer-b", "build-b", up.URL),
		viewerSecret("eagleeye-engine-attestation-viewer-bad", "build-c", "file:///etc/passwd"),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "eagleeye-engine-tpa-a", Namespace: "eagleeye-system"},
			Data: map[string][]byte{"type": []byte("tpa"), "namespace": []byte("build-a"), "url": []byte(up.URL)}},
	).Build()
	mux := http.NewServeMux()
	attestationViewerRoutes(mux, Fixed(tenantReader()), &AttestationViewers{Own: own, Namespace: "eagleeye-system"})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s, &calls
}

func call(t *testing.T, s *httptest.Server, method, path string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, s.URL+path, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

// The tenants are those with a viewer whose namespace the caller can read.
func TestAttestationTenants(t *testing.T) {
	s, _ := attestationServer(t)
	code, body, _ := call(t, s, "GET", "/api/attestation-viewer/tenants")
	if code != 200 || strings.TrimSpace(body) != `{"tenants":["build-a"]}` {
		t.Fatalf("only build-a (b: forbidden, c: no valid url): %d %s", code, body)
	}
}

// A call reaches the viewer of its tenant, with the viewer's own path, and only its body comes back.
func TestAttestationCall(t *testing.T) {
	s, calls := attestationServer(t)
	code, body, h := call(t, s, "GET", "/api/attestation-viewer/referrers?namespace=build-a&repository=oci/stock-service&digest=sha256:"+hexA)
	if code != 200 || body != `[]` || h.Get("Set-Cookie") != "" {
		t.Fatalf("answer: %d %q %v", code, body, h)
	}
	code, _, _ = call(t, s, "POST", "/api/attestation-viewer/verify?namespace=build-a&repository=oci/stock-service&digest="+hexA+
		"&type="+url.QueryEscape("https://lightwell.redhat.com/dependency-signatures/v1"))
	if code != 200 {
		t.Fatalf("verify: %d", code)
	}
	want := []string{
		"GET /api/referrers/stock-service/" + hexA,
		"POST /api/verify/stock-service/" + hexA + "?type=https%3A%2F%2Flightwell.redhat.com%2Fdependency-signatures%2Fv1",
	}
	if strings.Join(*calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("viewer calls:\n%s\nwant:\n%s", strings.Join(*calls, "\n"), strings.Join(want, "\n"))
	}
}

// Another tenant's viewer, a namespace without one, a path or a host in the parameters: refused before
// any call.
func TestAttestationRefused(t *testing.T) {
	s, calls := attestationServer(t)
	for path, want := range map[string]int{
		"/api/attestation-viewer/images?namespace=build-b":                                                       http.StatusForbidden,
		"/api/attestation-viewer/images?namespace=x:1@kubernetes.default.svc:443/":                               http.StatusNotFound,
		"/api/attestation-viewer/images":                                                                         http.StatusNotFound,
		"/api/attestation-viewer/referrers?namespace=build-a&repository=../../admin&digest=" + hexA:              http.StatusBadRequest,
		"/api/attestation-viewer/referrers?namespace=build-a&repository=x@169.254.169.254/latest&digest=" + hexA: http.StatusBadRequest,
		"/api/attestation-viewer/referrers?namespace=build-a&repository=oci/app&digest=sha256:zz":                http.StatusBadRequest,
		"/api/attestation-viewer/payload?namespace=build-a&repository=oci/app&digest=" + hexA + "&referrer=../x": http.StatusBadRequest,
	} {
		if code, body, _ := call(t, s, "GET", path); code != want {
			t.Errorf("%s: %d %s, want %d", path, code, body, want)
		}
	}
	if code, _, _ := call(t, s, "POST", "/api/attestation-viewer/verify?namespace=build-a&repository=oci/app&digest="+hexA+"&type=a%20b"); code != http.StatusBadRequest {
		t.Errorf("verify with a bad type: %d", code)
	}
	if code, _, _ := call(t, s, "DELETE", "/api/attestation-viewer/images?namespace=build-a"); code != http.StatusMethodNotAllowed {
		t.Errorf("only the viewer's own methods: %d", code)
	}
	if len(*calls) != 0 {
		t.Errorf("no call reaches a viewer: %v", *calls)
	}
}

func TestRepositoryOf(t *testing.T) {
	for ref, want := range map[string]string{
		"nexus-oci-x.apps.example.com/oci/stock-service:abc@sha256:" + hexA: "oci/stock-service",
		"registry:5000/oci/app@sha256:" + hexA:                              "oci/app",
		"localhost/app:1":                                                   "app",
		"library/app:1":                                                     "library/app",
		"":                                                                  "",
	} {
		if got := repositoryOf(ref); got != want {
			t.Errorf("repositoryOf(%q) = %q, want %q", ref, got, want)
		}
	}
}
