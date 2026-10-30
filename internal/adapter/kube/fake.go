package kube

import (
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/internal/decode"
)

// Fake is an in-memory cluster knowing the given foreign kinds (Tekton, Argo CD...) besides
// EagleEye's, for adapter tests.
func Fake(gvks []schema.GroupVersionKind, objs ...client.Object) client.Client {
	m := meta.NewDefaultRESTMapper(nil)
	for _, gvk := range gvks {
		plural, singular := meta.UnsafeGuessKindToResource(gvk)
		m.AddSpecific(gvk, plural, singular, meta.RESTScopeNamespace)
		m.AddSpecific(gvk.GroupVersion().WithKind(gvk.Kind+"List"), plural, singular, meta.RESTScopeNamespace)
	}
	core := schema.GroupVersionKind{Version: "v1", Kind: "Event"}
	m.AddSpecific(core, core.GroupVersion().WithResource("events"), core.GroupVersion().WithResource("event"), meta.RESTScopeNamespace)
	return fake.NewClientBuilder().WithScheme(decode.Scheme).
		WithRESTMapper(meta.MultiRESTMapper{m, decode.Mapper()}).WithObjects(objs...).Build()
}
