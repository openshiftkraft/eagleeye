package main

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// watchedGroup is the API group read from watches instead of the API server: Tekton's
// PipelineRuns and TaskRuns change as people watch them, and listing them each round (about 1 MB
// per namespace) made the views lag the cluster by several seconds.
const watchedGroup = "tekton.dev"

// watched reads Tekton objects from an informer cache (kept current by watches) and everything
// else, and every write, through the API server.
type watched struct {
	client.Client
	cache cache.Cache
}

// withWatches starts the cache; its informers are created on the first read of each kind.
func withWatches(ctx context.Context, cfg *rest.Config, scheme *runtime.Scheme, c client.Client) (client.Client, error) {
	ca, err := cache.New(cfg, cache.Options{Scheme: scheme, Mapper: c.RESTMapper()})
	if err != nil {
		return nil, fmt.Errorf("watch cache: %w", err)
	}
	go func() { _ = ca.Start(ctx) }()
	if !ca.WaitForCacheSync(ctx) {
		return nil, fmt.Errorf("watch cache did not start")
	}
	return watched{Client: c, cache: ca}, nil
}

func isWatched(o runtime.Object) bool {
	switch u := o.(type) {
	case *unstructured.Unstructured:
		return u.GroupVersionKind().Group == watchedGroup
	case *unstructured.UnstructuredList:
		return u.GroupVersionKind().Group == watchedGroup
	}
	return false
}

func (w watched) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if isWatched(obj) {
		return w.cache.Get(ctx, key, obj, opts...)
	}
	return w.Client.Get(ctx, key, obj, opts...)
}

func (w watched) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if isWatched(list) {
		return w.cache.List(ctx, list, opts...)
	}
	return w.Client.List(ctx, list, opts...)
}
