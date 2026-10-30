// eagleeye-operator observes every source and applies what it sees as EagleEye objects.
// Phase 2: the fixture source only.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/fixtures"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/fixture"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

func main() {
	variant := flag.String("variant", "full-manual", "fixture variant to serve")
	namespace := flag.String("namespace", "", "namespace to apply into (default eagleeye-fixture-<variant>)")
	interval := flag.Duration("interval", 30*time.Second, "time between observations")
	once := flag.Bool("once", false, "observe and apply once, then exit")
	printOnly := flag.Bool("print", false, "print what would be applied, touch no cluster")
	flag.Parse()
	if *namespace == "" {
		*namespace = "eagleeye-fixture-" + *variant
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *variant, *namespace, *interval, *once, *printOnly); err != nil {
		slog.Error("eagleeye-operator", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, variant, ns string, interval time.Duration, once, printOnly bool) error {
	var wfs []client.Object
	for _, file := range fixtures.Workflows {
		wf, err := workflow.Load(fixtures.FS, file)
		if err != nil {
			return err
		}
		wfs = append(wfs, wf)
	}
	src, err := fixture.New(fixtures.FS, variant)
	if err != nil {
		return err
	}
	sources := []adapter.Source{src}

	if printOnly {
		objs, err := src.Observe(ctx)
		if err != nil {
			return err
		}
		for _, wf := range wfs {
			fmt.Printf("Workflow/%s\n", wf.GetName())
		}
		for _, o := range objs {
			fmt.Printf("%s/%s\t%s\n", o.GetObjectKind().GroupVersionKind().Kind, o.GetName(), state(o))
		}
		return nil
	}

	cfg, err := config.GetConfig()
	if err != nil {
		return err
	}
	c, err := client.New(cfg, client.Options{Scheme: decode.Scheme})
	if err != nil {
		return err
	}
	for {
		copies := make([]client.Object, len(wfs))
		for i, wf := range wfs {
			copies[i] = wf.DeepCopyObject().(client.Object)
		}
		if err := apply(ctx, c, "workflow", ns, copies); err != nil {
			slog.Error("apply workflow", "err", err)
		}
		for _, s := range sources {
			objs, err := s.Observe(ctx)
			if err == nil {
				err = apply(ctx, c, s.Name(), ns, objs)
			}
			if err != nil {
				slog.Error("source", "name", s.Name(), "err", err)
				continue
			}
			slog.Info("applied", "source", s.Name(), "namespace", ns, "objects", len(objs))
		}
		if once {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// apply writes each object, then its status, with server-side apply under the source's name.
func apply(ctx context.Context, c client.Client, owner, ns string, objs []client.Object) error {
	opts := []client.PatchOption{client.FieldOwner("eagleeye-" + owner), client.ForceOwnership}
	for _, o := range objs {
		o.SetNamespace(ns)
		o.SetManagedFields(nil)
		o.SetResourceVersion("")
		// Each patch carries only its own part: a typed body (null creationTimestamp, status on
		// the main resource, spec on the status subresource) makes every apply a write.
		main, status, err := split(o)
		if err != nil {
			return err
		}
		if err := c.Patch(ctx, main, client.Apply, opts...); err != nil {
			return fmt.Errorf("%s/%s: %w", o.GetObjectKind().GroupVersionKind().Kind, o.GetName(), err)
		}
		if status == nil {
			continue
		}
		if err := c.Status().Patch(ctx, status, client.Apply, client.FieldOwner("eagleeye-"+owner), client.ForceOwnership); err != nil {
			return fmt.Errorf("%s/%s status: %w", o.GetObjectKind().GroupVersionKind().Kind, o.GetName(), err)
		}
	}
	return nil
}

// split returns the apply body for the object (metadata and spec) and for its status subresource
// (nil when the status is empty).
func split(o client.Object) (main, status *unstructured.Unstructured, err error) {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
	if err != nil {
		return nil, nil, err
	}
	gvk := o.GetObjectKind().GroupVersionKind()
	body := func() *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		u.SetName(o.GetName())
		u.SetNamespace(o.GetNamespace())
		return u
	}

	main = body()
	main.SetLabels(o.GetLabels())
	if spec, ok := m["spec"]; ok {
		main.Object["spec"] = spec
	}
	if st, ok := m["status"].(map[string]any); ok && len(st) > 0 {
		status = body()
		status.Object["status"] = st
	}
	return main, status, nil
}

func state(o client.Object) v1alpha1.State {
	switch x := o.(type) {
	case *v1alpha1.Run:
		return x.Status.State
	case *v1alpha1.AppRun:
		return x.Status.State
	case *v1alpha1.Advisory:
		return x.Status.State
	case *v1alpha1.App:
		return x.Status.State
	case *v1alpha1.WorkItem:
		return x.Status.State
	case *v1alpha1.AgentRun:
		return x.Status.State
	case *v1alpha1.Change:
		return x.Status.State
	case *v1alpha1.Check:
		return x.Status.State
	case *v1alpha1.Gate:
		return x.Status.State
	case *v1alpha1.Build:
		return x.Status.State
	case *v1alpha1.Deployment:
		return x.Status.State
	}
	return ""
}
