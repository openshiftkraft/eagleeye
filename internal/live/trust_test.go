package live

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// A tool behind a private CA is reachable once its CA is in eagleeye-trusted-ca or the engine's
// ca.crt, with no restart: each call reads the current configuration.
func TestTrust(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	scheme := runtime.NewScheme()
	clientgoscheme.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := context.Background()
	trust := TrustIn(c, "eagleeye-system", SecretsIn(c, "eagleeye-system"))
	get := func(engine string) error {
		hc, err := trust(ctx, engine)
		if err != nil {
			return err
		}
		res, err := hc.Get(srv.URL)
		if err == nil {
			res.Body.Close()
		}
		return err
	}

	if err := get("tpa"); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("untrusted: err = %v", err)
	}
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "eagleeye-engine-tpa", Namespace: "eagleeye-system"},
		Data: map[string][]byte{EngineCA: []byte(ca)}}
	c.Create(ctx, sec)
	if err := get("tpa"); err != nil {
		t.Errorf("engine ca.crt: %v", err)
	}
	if err := get("gitlab"); err == nil {
		t.Errorf("another engine trusts tpa's CA")
	}
	c.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: TrustedCA, Namespace: "eagleeye-system"},
		Data: map[string]string{"lab-ca.pem": ca}})
	if err := get("gitlab"); err != nil {
		t.Errorf("eagleeye-trusted-ca: %v", err)
	}
	sec.Data[EngineCA] = []byte("not a certificate")
	c.Update(ctx, sec)
	if _, err := trust(ctx, "tpa"); err == nil || !strings.Contains(err.Error(), "secret eagleeye-engine-tpa key ca.crt holds no PEM") {
		t.Errorf("bad PEM: err = %v", err)
	}
}
