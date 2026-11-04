package live

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The certificates engines trust on top of the system CAs, read on every round so a new one
// takes effect without a rebuild or restart:
//   - ConfigMap eagleeye-cluster-ca: the cluster's trust bundle, injected by OpenShift
//     (label config.openshift.io/inject-trusted-cabundle);
//   - ConfigMap eagleeye-service-ca: the CA of in-cluster services' certificates, injected by
//     OpenShift (annotation service.beta.openshift.io/inject-cabundle);
//   - ConfigMap eagleeye-trusted-ca: CAs added for EagleEye, any keys, PEM;
//   - key ca.crt of Secret eagleeye-engine-<name>: a CA for that engine only.
const (
	ClusterCA = "eagleeye-cluster-ca"
	ServiceCA = "eagleeye-service-ca"
	TrustedCA = "eagleeye-trusted-ca"
	EngineCA  = "ca.crt"
)

// Trust returns the HTTP client an engine calls its tool with.
type Trust func(ctx context.Context, engine string) (*http.Client, error)

// TrustIn reads the trust ConfigMaps from namespace ns and the engines' ca.crt through secrets.
// Clients are reused while the certificates don't change.
func TrustIn(c client.Reader, ns string, secrets Secrets) Trust {
	var mu sync.Mutex
	clients := map[[32]byte]*http.Client{}
	return func(ctx context.Context, engine string) (*http.Client, error) {
		type pem struct{ from, data string }
		var pems []pem
		for _, name := range []string{ClusterCA, ServiceCA, TrustedCA} {
			var cm corev1.ConfigMap
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &cm); apierrors.IsNotFound(err) {
				continue
			} else if err != nil {
				return nil, err
			}
			keys := make([]string, 0, len(cm.Data))
			for k := range cm.Data {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				pems = append(pems, pem{"configmap " + name + " key " + k, cm.Data[k]})
			}
		}
		if v, err := secrets(ctx, engine, EngineCA); err == nil {
			pems = append(pems, pem{"secret eagleeye-engine-" + engine + " key " + EngineCA, v})
		}
		if len(pems) == 0 {
			return http.DefaultClient, nil
		}
		h := sha256.New()
		for _, p := range pems {
			h.Write([]byte(p.data))
		}
		var sum [32]byte
		copy(sum[:], h.Sum(nil))
		mu.Lock()
		defer mu.Unlock()
		if hc, ok := clients[sum]; ok {
			return hc, nil
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		for _, p := range pems {
			if !pool.AppendCertsFromPEM([]byte(p.data)) {
				return nil, fmt.Errorf("engine %s: %s holds no PEM certificate", engine, p.from)
			}
		}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{RootCAs: pool}
		hc := &http.Client{Transport: tr, Timeout: time.Minute}
		clients[sum] = hc
		return hc, nil
	}
}
