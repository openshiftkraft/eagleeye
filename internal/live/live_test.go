package live

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter/ao"
	"github.com/openshiftkraft/eagleeye/internal/adapter/gitlabci"
)

func TestEngines(t *testing.T) {
	scheme := runtime.NewScheme()
	clientgoscheme.AddToScheme(scheme)
	v1alpha1.AddToScheme(scheme)
	wf := &v1alpha1.Workflow{ObjectMeta: metav1.ObjectMeta{Name: "wf", Namespace: "eagleeye-system"}, Spec: v1alpha1.WorkflowSpec{
		Conductor: "ao",
		Engines: map[string]v1alpha1.EngineSpec{
			"ao":     {Type: "ao", Config: map[string]string{"url": "https://aap", "clientId": "eagleeye", "webhook.start": "lw-start"}},
			"gitlab": {Type: "gitlab-ci", Config: map[string]string{"url": "https://gitlab", "projects": "a/b, c/d"}},
			"tekton": {Type: "tekton"}, // missing namespaces
			"snow":   {Type: "events", Config: map[string]string{"source": "servicenow"}},
		}}}
	pf := &v1alpha1.PromotionFlow{ObjectMeta: metav1.ObjectMeta{Name: "pf", Namespace: "eagleeye-system"}, Spec: v1alpha1.PromotionFlowSpec{
		Engines: map[string]v1alpha1.EngineSpec{"argocd": {Type: "argocd"}, "gitlab": {Type: "tekton"}}}}
	secret := func(engine string, data map[string]string) *corev1.Secret {
		s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "eagleeye-engine-" + engine, Namespace: "eagleeye-system"}, Data: map[string][]byte{}}
		for k, v := range data {
			s.Data[k] = []byte(v)
		}
		return s
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(wf, pf,
		secret("ao", map[string]string{"clientSecret": "s3cret"}), secret("gitlab", map[string]string{"token": "glpat"})).Build()

	engines, errs := Engines(context.Background(), c, "eagleeye-system", SecretsIn(c, "eagleeye-system"), nil)
	msg := ""
	for _, e := range errs {
		msg += e.Error() + "\n"
	}
	for _, want := range []string{"engine gitlab is tekton here but gitlab-ci elsewhere", "engine tekton (tekton): config needs namespaces"} {
		if !strings.Contains(msg, want) {
			t.Errorf("errors lack %q:\n%s", want, msg)
		}
	}
	a, ok := engines["ao"].(*ao.Adapter)
	if !ok || a.ClientSecret != "s3cret" || a.Webhooks["start"] != "lw-start" {
		t.Errorf("ao = %+v", engines["ao"])
	}
	g, ok := engines["gitlab"].(*gitlabci.Adapter)
	if !ok || g.Token != "glpat" || len(g.Projects) != 2 {
		t.Errorf("gitlab = %+v", engines["gitlab"])
	}
	if engines["argocd"] == nil || engines["snow"] == nil || engines["tekton"] != nil {
		t.Errorf("engines = %v", engines)
	}
}

func TestMergeSpec(t *testing.T) {
	m := mergeSpec(v1alpha1.EngineSpec{Type: "tekton", Config: map[string]string{"namespaces": "a-ci", "consoleUrl": "https://c"}},
		v1alpha1.EngineSpec{Type: "tekton", DisplayName: "Tekton", Config: map[string]string{"namespaces": "b-ci,a-ci", "consoleUrl": "https://other"}})
	if m.Config["namespaces"] != "a-ci,b-ci" || m.Config["consoleUrl"] != "https://c" || m.DisplayName != "Tekton" {
		t.Errorf("merged = %+v", m)
	}
}
