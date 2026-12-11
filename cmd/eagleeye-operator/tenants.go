package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/internal/tenants"
)

// TenantsConfig is the ConfigMap (in the secrets namespace, key tenants.yaml) saying how tenants are
// found and what each one gets; without it there are no tenants.
const TenantsConfig = "eagleeye-tenants"

// tenantNamespaces are the namespaces of the tenants found in the last round: their flows are
// recorded like those of a namespace labelled eagleeye.io/enabled.
var tenantNamespaces sync.Map // namespace -> tenant id

// tenantPipelines are the annotations the tenants' configuration gives their Pipelines, by namespace
// (namespace -> Pipeline name -> annotations): the flow source reads them with the Pipelines.
var tenantPipelines sync.Map

// syncTenants finds the tenants, applies each one's objects and removes what was made for tenants
// that are gone. A tenant whose objects cannot be made is logged and left as it was.
func syncTenants(ctx context.Context, c client.Client, secretsNS string) {
	var cm corev1.ConfigMap
	if err := c.Get(ctx, client.ObjectKey{Namespace: secretsNS, Name: TenantsConfig}, &cm); err != nil {
		if client.IgnoreNotFound(err) != nil {
			slog.Error("tenants", "err", err)
		}
		return
	}
	cfg, err := tenants.Parse(cm.Data["tenants.yaml"])
	if err != nil {
		slog.Error("tenants", "config", TenantsConfig, "err", err)
		return
	}
	cfg.Files = cm.Data
	var nss corev1.NamespaceList
	if err := c.List(ctx, &nss, client.HasLabels{cfg.Selector}); err != nil {
		slog.Error("tenants", "err", err)
		return
	}
	labels := map[string]map[string]string{}
	settings := map[string]map[string]string{}
	for _, ns := range nss.Items {
		labels[ns.Name] = ns.Labels
		if cfg.Settings != "" {
			var s corev1.ConfigMap
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: cfg.Settings}, &s); err == nil {
				settings[ns.Name] = s.Data
			}
		}
	}
	lk := tenants.Lookups{
		Secret: func(ns, name, key string) (string, error) {
			var s corev1.Secret
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &s); err != nil {
				return "", err
			}
			v, ok := s.Data[key]
			if !ok {
				return "", fmt.Errorf("secret %s/%s has no %s", ns, name, key)
			}
			return string(v), nil
		},
		Route: func(ns, name string) (string, error) {
			list := &unstructured.UnstructuredList{}
			list.SetAPIVersion("route.openshift.io/v1")
			list.SetKind("RouteList")
			if err := c.List(ctx, list, client.InNamespace(ns)); err != nil {
				return "", err
			}
			for _, r := range list.Items {
				if name == "" || r.GetName() == name {
					host, _, _ := unstructured.NestedString(r.Object, "spec", "host")
					return "https://" + host, nil
				}
			}
			return "", fmt.Errorf("no route %s in %s", name, ns)
		},
		List: func(apiVersion, kind, ns string) ([]unstructured.Unstructured, error) {
			list := &unstructured.UnstructuredList{}
			list.SetAPIVersion(apiVersion)
			list.SetKind(kind + "List")
			if err := c.List(ctx, list, client.InNamespace(ns)); err != nil {
				return nil, err
			}
			return list.Items, nil
		},
	}
	found := cfg.Find(labels, settings)
	for i := range found {
		found[i].Vars["EAGLEEYE_NAMESPACE"] = secretsNS
	}
	kept := map[string]bool{}
	failed := map[string]bool{}
	seen := map[string]bool{}
	// tenants in parallel; an object is written only when its rendering changed (or every
	// reapplyAfter, in case it was changed behind EagleEye's back)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, t := range found {
		seen[t.ID] = true
		tenantNamespaces.Store(t.Namespace, t.ID)
		tenantPipelines.Store(t.Namespace, cfg.PipelineAnnotations(t))
		wg.Add(1)
		go func() {
			defer wg.Done()
			objs, err := cfg.Render(&t, lk)
			// its Pipelines' annotations with every variable resolved (cluster lookups included)
			tenantPipelines.Store(t.Namespace, cfg.PipelineAnnotations(t))
			if err != nil {
				mu.Lock()
				failed[t.ID] = true
				mu.Unlock()
				slog.Error("tenant", "id", t.ID, "err", err)
				return
			}
			written := 0
			for _, o := range objs {
				mu.Lock()
				if madeIn[o.GroupVersionKind()] == nil {
					madeIn[o.GroupVersionKind()] = map[string]bool{}
				}
				madeIn[o.GroupVersionKind()][o.GetNamespace()] = true
				kept[key(o)] = true
				mu.Unlock()
				o.SetManagedFields(nil)
				err := applyOnce("eagleeye-tenants", o, func() error {
					written++
					return c.Patch(ctx, o.DeepCopy(), client.Apply, client.FieldOwner("eagleeye-tenants"), client.ForceOwnership)
				})
				if err != nil {
					mu.Lock()
					failed[t.ID] = true
					mu.Unlock()
					slog.Error("tenant", "id", t.ID, "object", key(o), "err", err)
				}
			}
			if written > 0 {
				slog.Info("tenant", "id", t.ID, "home", t.Home, "namespace", t.Namespace, "settings", len(t.Vars), "objects", len(objs), "written", written)
			}
		}()
	}
	wg.Wait()
	tenantNamespaces.Range(func(k, v any) bool {
		if !seen[v.(string)] {
			tenantNamespaces.Delete(k)
			tenantPipelines.Delete(k)
		}
		return true
	})
	// what was made for a tenant and is no longer rendered (the tenant is gone, or the configuration
	// changed); a tenant that failed this round keeps its objects
	// listed in the namespaces it made them in (cluster-wide only for cluster-scoped objects): the
	// operator may read Secrets only in its own namespace
	for gvk, nss := range madeIn {
		var items []unstructured.Unstructured
		listed := true
		for ns := range nss {
			list := &unstructured.UnstructuredList{}
			list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
			if err := c.List(ctx, list, client.InNamespace(ns), client.MatchingLabels{tenants.LabelManaged: tenants.Managed}); err != nil {
				if !apierrors.IsNotFound(err) {
					slog.Error("tenants", "prune", gvk.Kind, "namespace", ns, "err", err)
					listed = false
				}
				continue
			}
			items = append(items, list.Items...)
		}
		if !listed {
			continue
		}
		list := &unstructured.UnstructuredList{Items: items}
		for i := range list.Items {
			o := &list.Items[i]
			if kept[key(o)] || failed[o.GetLabels()[tenants.LabelTenant]] {
				continue
			}
			if err := c.Delete(ctx, o); client.IgnoreNotFound(err) != nil {
				slog.Error("tenants", "delete", key(o), "err", err)
				continue
			}
			slog.Info("tenants: removed", "object", key(o), "tenant", o.GetLabels()[tenants.LabelTenant])
		}
	}
}

// madeIn: the namespaces each kind of tenant object was written in, since the operator started (where
// the prune looks).
var madeIn = map[schema.GroupVersionKind]map[string]bool{}

func key(o *unstructured.Unstructured) string {
	return strings.Join([]string{o.GetAPIVersion(), o.GetKind(), o.GetNamespace(), o.GetName()}, "/")
}
