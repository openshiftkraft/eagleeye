package onboarding

import (
	"context"
	"encoding/json"
	"fmt"

	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
)

var processedTemplates = schema.GroupVersionResource{Group: "template.openshift.io", Version: "v1", Resource: "processedtemplates"}

// APIProcessor processes templates with the API server (POST processedtemplates): nothing is created.
type APIProcessor struct{ Client dynamic.Interface }

func (a APIProcessor) Process(ctx context.Context, t *unstructured.Unstructured) ([]unstructured.Unstructured, error) {
	in := t.DeepCopy()
	for _, f := range []string{"resourceVersion", "uid", "managedFields", "creationTimestamp", "generation"} {
		unstructured.RemoveNestedField(in.Object, "metadata", f)
	}
	out, err := a.Client.Resource(processedTemplates).Namespace(t.GetNamespace()).Create(ctx, in, metav1.CreateOptions{})
	if err != nil {
		return nil, err
	}
	items, _, _ := unstructured.NestedSlice(out.Object, "objects")
	objs := make([]unstructured.Unstructured, 0, len(items))
	for _, x := range items {
		m, ok := x.(map[string]any)
		if !ok {
			continue
		}
		objs = append(objs, unstructured.Unstructured{Object: m})
	}
	return objs, nil
}

// User acts as one user (their token's config): applies and reads any kind, reviews access.
type User struct {
	dyn    dynamic.Interface
	mapper meta.RESTMapper
	cs     kubernetes.Interface
}

func NewUser(cfg *rest.Config) (*User, error) {
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &User{dyn: dyn, cs: cs, mapper: restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(dc))}, nil
}

func (u *User) resource(o *unstructured.Unstructured) (dynamic.ResourceInterface, *meta.RESTMapping, error) {
	gvk := o.GroupVersionKind()
	m, err := u.mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", gvk.Kind, err)
	}
	if m.Scope.Name() == meta.RESTScopeNameNamespace {
		return u.dyn.Resource(m.Resource).Namespace(o.GetNamespace()), m, nil
	}
	return u.dyn.Resource(m.Resource), m, nil
}

// Apply creates or updates o with server-side apply (field manager eagleeye-onboarding).
func (u *User) Apply(ctx context.Context, o *unstructured.Unstructured) error {
	r, _, err := u.resource(o)
	if err != nil {
		return err
	}
	b, err := json.Marshal(o.Object)
	if err != nil {
		return err
	}
	force := true
	_, err = r.Patch(ctx, o.GetName(), types.ApplyPatchType, b, metav1.PatchOptions{FieldManager: FieldManager, Force: &force})
	return err
}

// Get reads o (by its kind, namespace and name) into o.
func (u *User) Get(ctx context.Context, o *unstructured.Unstructured) error {
	r, _, err := u.resource(o)
	if err != nil {
		return err
	}
	got, err := r.Get(ctx, o.GetName(), metav1.GetOptions{})
	if err != nil {
		return err
	}
	o.Object = got.Object
	return nil
}

// May tells whether the user may create o (a SelfSubjectAccessReview); a kind the cluster does
// not know is a refusal.
func (u *User) May(ctx context.Context, o *unstructured.Unstructured) (bool, error) {
	_, m, err := u.resource(o)
	if err != nil {
		return false, nil
	}
	review := &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{
		ResourceAttributes: &authorizationv1.ResourceAttributes{Verb: "create", Group: m.Resource.Group,
			Resource: m.Resource.Resource, Namespace: o.GetNamespace(), Name: o.GetName()}}}
	out, err := u.cs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		return false, err
	}
	return out.Status.Allowed, nil
}

// Name is the user's name (SelfSubjectReview), "" when unknown.
func (u *User) Name(ctx context.Context) string {
	r, err := u.cs.AuthenticationV1().SelfSubjectReviews().Create(ctx, &authenticationv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return ""
	}
	return r.Status.UserInfo.Username
}
