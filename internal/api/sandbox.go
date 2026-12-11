package api

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/openshell"
)

// An agent's run in a sandbox (eagleeye.io/sandbox on its flow): the rules its sandbox proposed
// after denied requests, which people decide in the sandbox runtime's own dashboard, and, once
// they did, the run continued where it stopped (eagleeye.io/resume): a new run of the same
// pipeline, as the person, with the run's params and the flow's resume params.

// SandboxReader finds the sandbox a run of namespace ns keyed key (nil: none).
type SandboxReader interface {
	Sandbox(ctx context.Context, ns, key string) (*openshell.Sandbox, error)
}

// SandboxView is a run's sandbox and what a person can do about it.
type SandboxView struct {
	Sandbox *openshell.Sandbox `json:"sandbox,omitempty"`
	// Pending rules wait for a person's decision (in the dashboard: Sandbox.ProposalsURL).
	Pending int `json:"pending"`
	// Approved rules let the sandbox reach more than its policy: a run blocked there may get
	// further when resumed (again, after a resumed run that did not).
	Approved int `json:"approved"`
	// Resumable: the run is over, its flow says how to continue it, no rule waits for a person and
	// one was approved, and the run failed or the approval came after it ended.
	Resumable bool `json:"resumable"`
}

// stageOf is the stage of flow f whose runs work in a sandbox or can be resumed, else its first.
func stageOf(f *v1alpha1.Flow) *v1alpha1.FlowStage {
	for i := range f.Spec.Stages {
		if st := &f.Spec.Stages[i]; st.Sandbox != "" || len(st.Resume) > 0 {
			return st
		}
	}
	if len(f.Spec.Stages) > 0 {
		return &f.Spec.Stages[0]
	}
	return nil
}

func runAndStage(ctx context.Context, c client.Reader, ns, name string) (*v1alpha1.Run, *v1alpha1.FlowStage, error) {
	var r v1alpha1.Run
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &r); err != nil {
		return nil, nil, err
	}
	var f v1alpha1.Flow
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: r.Spec.Flow}, &f); err != nil {
		return &r, nil, client.IgnoreNotFound(err)
	}
	return &r, stageOf(&f), nil
}

func over(r *v1alpha1.Run) bool {
	return r.Status.State == v1alpha1.Succeeded || r.Status.State == v1alpha1.Failed
}

// RunSandbox is the sandbox of run ns/name (read as the viewer: c) and its rules.
func RunSandbox(ctx context.Context, c client.Reader, sb SandboxReader, ns, name string) (*SandboxView, error) {
	r, st, err := runAndStage(ctx, c, ns, name)
	if err != nil {
		return nil, err
	}
	out := &SandboxView{}
	if st == nil {
		return out, nil
	}
	out.Resumable = len(st.Resume) > 0 && over(r)
	key := withParams(st.Sandbox, r.Spec.Inputs)
	if sb == nil || key == "" || strings.Contains(key, "${") {
		return out, nil
	}
	if out.Sandbox, err = sb.Sandbox(ctx, ns, key); err != nil || out.Sandbox == nil {
		return out, err
	}
	approvedSince := false // a rule approved after the run ended: it may get further now
	for _, rule := range out.Sandbox.Rules {
		switch rule.Status {
		case "pending":
			out.Pending++
		case "approved":
			out.Approved++
			if r.Status.FinishedAt != nil && rule.DecidedAt.After(r.Status.FinishedAt.Time) {
				approvedSince = true
			}
		}
	}
	// worth resuming: the run failed (blocked, or it gave up), or people approved rules after it
	// ended; not a run that did its work with what it had
	out.Resumable = out.Resumable && out.Pending == 0 && out.Approved > 0 &&
		(r.Status.State == v1alpha1.Failed || approvedSince)
	return out, nil
}

// ResumeRun continues run ns/name, as the caller (w): a new run of its pipeline with its params,
// those its flow's eagleeye.io/resume sets replaced, and its spec otherwise as it was.
func ResumeRun(ctx context.Context, rd client.Reader, w client.Client, ns, name string) (map[string]any, error) {
	r, st, err := runAndStage(ctx, rd, ns, name)
	if err != nil {
		return nil, err
	}
	if st == nil || len(st.Resume) == 0 {
		return nil, badRequest("run %s/%s cannot be resumed: its flow says not how (eagleeye.io/resume)", ns, name)
	}
	if !over(r) {
		return nil, badRequest("run %s/%s is still going", ns, name)
	}
	if r.Spec.Conductor == nil || r.Spec.Conductor.Kind != "tekton" {
		return nil, badRequest("run %s/%s was not run by Tekton", ns, name)
	}
	prNS, prName, ok := strings.Cut(r.Spec.Conductor.Ref, "/")
	if !ok {
		prNS, prName = ns, r.Spec.Conductor.Ref
	}
	old := &unstructured.Unstructured{}
	old.SetAPIVersion("tekton.dev/v1")
	old.SetKind("PipelineRun")
	if err := w.Get(ctx, client.ObjectKey{Namespace: prNS, Name: prName}, old); err != nil {
		return nil, err
	}
	spec, _, _ := unstructured.NestedMap(old.Object, "spec")
	if spec == nil {
		return nil, fmt.Errorf("pipelinerun %s/%s has no spec", prNS, prName)
	}
	delete(spec, "status") // a cancelled run's
	params, _, _ := unstructured.NestedSlice(spec, "params")
	set := maps.Clone(st.Resume)
	for i, p := range params {
		m, _ := p.(map[string]any)
		if v, ok := set[fmt.Sprint(m["name"])]; ok {
			params[i] = map[string]any{"name": m["name"], "value": v}
			delete(set, fmt.Sprint(m["name"]))
		}
	}
	for k, v := range set {
		params = append(params, map[string]any{"name": k, "value": v})
	}
	spec["params"] = params
	user := whoAmI(ctx, w)
	labels := map[string]any{}
	for k, v := range old.GetLabels() {
		if !strings.Contains(k, "tekton.dev/") { // Tekton's and its triggers' own
			labels[k] = v
		}
	}
	labels["eagleeye.io/started-by"] = labelValue(user)
	pipeline, _, _ := unstructured.NestedString(spec, "pipelineRef", "name")
	if pipeline == "" {
		pipeline = st.Pipeline
	}
	pr := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "tekton.dev/v1", "kind": "PipelineRun",
		"metadata": map[string]any{"generateName": pipeline + "-resume-", "namespace": prNS, "labels": labels,
			"annotations": map[string]any{"eagleeye.io/actor": user, "eagleeye.io/resumes": prName}},
		"spec": spec,
	}}
	if err := w.Create(ctx, pr); err != nil {
		return nil, err
	}
	return map[string]any{"name": pr.GetName(), "namespace": prNS, "requestedBy": user}, nil
}

func sandboxRoutes(mux *http.ServeMux, readerFor ReaderFor, writerFor WriterFor, sb SandboxReader) {
	mux.HandleFunc("GET /api/flowruns/{namespace}/{name}/sandbox", func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := RunSandbox(r.Context(), c, sb, r.PathValue("namespace"), r.PathValue("name"))
		reply(w, v, err)
	})
	mux.HandleFunc("POST /api/flowruns/{namespace}/{name}/resume", func(w http.ResponseWriter, r *http.Request) {
		if writerFor == nil {
			fail(w, fmt.Errorf("runs are not started here"))
			return
		}
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		wc, err := writerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := ResumeRun(r.Context(), c, wc, r.PathValue("namespace"), r.PathValue("name"))
		reply(w, v, err)
	})
}

// GatewaySandboxes reads sandboxes on the OpenShell gateway a cluster-wide tool Secret describes
// (eagleeye-engine-<name> in Namespace with type openshell, read as EagleEye: Own), connected on
// first use; none when there is no such Secret. Address, when set, replaces the Secret's url
// (local development: a port-forward).
type GatewaySandboxes struct {
	Own       client.Reader
	Namespace string
	Address   string
	mu        sync.Mutex
	gw        *openshell.Gateway
	tried     time.Time
}

func (g *GatewaySandboxes) connect(ctx context.Context) {
	var secs corev1.SecretList
	if err := g.Own.List(ctx, &secs, client.InNamespace(g.Namespace)); err != nil {
		slog.Warn("openshell gateway: tool secrets", "err", err)
		return
	}
	for _, s := range secs.Items {
		if !strings.HasPrefix(s.Name, "eagleeye-engine-") || string(s.Data["type"]) != "openshell" {
			continue
		}
		data := map[string]string{}
		for k, v := range s.Data {
			data[k] = string(v)
		}
		gw, err := openshell.New(data, g.Address)
		if err != nil {
			slog.Warn("openshell gateway", "secret", s.Name, "err", err)
			return
		}
		g.gw = gw
		return
	}
}

func (g *GatewaySandboxes) Sandbox(ctx context.Context, ns, key string) (*openshell.Sandbox, error) {
	g.mu.Lock()
	if g.gw == nil && time.Since(g.tried) > time.Minute {
		g.tried = time.Now()
		g.connect(ctx)
	}
	gw := g.gw
	g.mu.Unlock()
	if gw == nil {
		return nil, nil
	}
	return gw.Sandbox(ctx, ns, key)
}
