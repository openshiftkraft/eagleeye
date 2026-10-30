// Package kube holds what the adapters of Kubernetes-native engines (Tekton, Argo CD, GitOps
// Promoter) share: reading their resources as unstructured objects and building EagleEye ones.
package kube

import (
	"context"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// List lists one kind as unstructured objects.
func List(ctx context.Context, c client.Reader, gvk schema.GroupVersionKind, ns string, opts ...client.ListOption) ([]unstructured.Unstructured, error) {
	l := &unstructured.UnstructuredList{}
	l.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
	if ns != "" {
		opts = append(opts, client.InNamespace(ns))
	}
	if err := c.List(ctx, l, opts...); err != nil {
		return nil, err
	}
	return l.Items, nil
}

// Get reads one object as unstructured.
func Get(ctx context.Context, c client.Reader, gvk schema.GroupVersionKind, ns, name string) (*unstructured.Unstructured, error) {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	return u, c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, u)
}

// Str reads a string field; Slice and Map read lists and objects (nil when absent).
func Str(u map[string]any, path ...string) string {
	s, _, _ := unstructured.NestedString(u, path...)
	return s
}

func Slice(u map[string]any, path ...string) []any {
	s, _, _ := unstructured.NestedSlice(u, path...)
	return s
}

func Map(u map[string]any, path ...string) map[string]any {
	m, _, _ := unstructured.NestedMap(u, path...)
	return m
}

// Time parses an RFC 3339 field.
func Time(u map[string]any, path ...string) *metav1.Time {
	t, err := time.Parse(time.RFC3339, Str(u, path...))
	if err != nil {
		return nil
	}
	mt := metav1.NewTime(t)
	return &mt
}

// Condition returns the status and reason of a status condition.
func Condition(u map[string]any, typ string) (status, reason string) {
	for _, c := range Slice(u, "status", "conditions") {
		m, _ := c.(map[string]any)
		if Str(m, "type") == typ {
			return Str(m, "status"), Str(m, "reason")
		}
	}
	return "", ""
}

func objectMeta(kind, ns, name string) (metav1.TypeMeta, metav1.ObjectMeta) {
	return metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: kind}, metav1.ObjectMeta{Name: name, Namespace: ns}
}

// Run, AppRun, Gate, Deployment and Promotion return empty EagleEye objects with only their identity
// set, for an adapter to fill the fields it owns.
func Run(ns, name string) *v1alpha1.Run {
	tm, om := objectMeta("Run", ns, name)
	return &v1alpha1.Run{TypeMeta: tm, ObjectMeta: om}
}

func AppRun(ns, name string) *v1alpha1.AppRun {
	tm, om := objectMeta("AppRun", ns, name)
	return &v1alpha1.AppRun{TypeMeta: tm, ObjectMeta: om}
}

func Gate(ns, name string) *v1alpha1.Gate {
	tm, om := objectMeta("Gate", ns, name)
	return &v1alpha1.Gate{TypeMeta: tm, ObjectMeta: om}
}

func Deployment(ns, name string) *v1alpha1.Deployment {
	tm, om := objectMeta("Deployment", ns, name)
	return &v1alpha1.Deployment{TypeMeta: tm, ObjectMeta: om}
}

func Promotion(ns, name string) *v1alpha1.Promotion {
	tm, om := objectMeta("Promotion", ns, name)
	return &v1alpha1.Promotion{TypeMeta: tm, ObjectMeta: om}
}

// Slug turns a display name into a name segment: "Change approval" -> change-approval.
func Slug(s string) string {
	return strings.Trim(strings.NewReplacer(" ", "-", "_", "-", "/", "-", ".", "-").Replace(strings.ToLower(s)), "-")
}

func Short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// UpsertStep sets a step, once per name (steps are a keyed list).
func UpsertStep(steps []v1alpha1.StepStatus, s v1alpha1.StepStatus) []v1alpha1.StepStatus {
	for i := range steps {
		if steps[i].Step == s.Step {
			steps[i] = s
			return steps
		}
	}
	return append(steps, s)
}
