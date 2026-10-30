package engine

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
)

// recorder is an engine that records the actions it receives.
type recorder struct {
	name    string
	decided []string
	started []v1alpha1.Binding
}

func (r *recorder) Name() string                                     { return r.name }
func (r *recorder) Observe(context.Context) ([]client.Object, error) { return nil, nil }
func (r *recorder) DecideGate(_ context.Context, g *v1alpha1.Gate, _ adapter.Decision) error {
	r.decided = append(r.decided, g.Name)
	return nil
}
func (r *recorder) Start(_ context.Context, b v1alpha1.Binding, _ map[string]string) (v1alpha1.Execution, error) {
	r.started = append(r.started, b)
	return v1alpha1.Execution{Engine: r.name, ID: "1"}, nil
}

func TestRouter(t *testing.T) {
	wf := &v1alpha1.Workflow{Spec: v1alpha1.WorkflowSpec{
		Engines:   map[string]v1alpha1.EngineSpec{"ao": {Type: "ao"}, "gitlab": {Type: "gitlab-ci"}},
		Conductor: "ao",
		Flows:     map[string]v1alpha1.Binding{"start": {Engine: "ao", Ref: map[string]string{"workflow": "start"}}},
	}}
	ao, gl := &recorder{name: "ao"}, &recorder{name: "gitlab"}
	if _, err := NewRouter(wf, map[string]adapter.Engine{"ao": ao}); err == nil {
		t.Error("router built without an adapter for gitlab")
	}
	r, err := NewRouter(wf, map[string]adapter.Engine{"ao": ao, "gitlab": gl})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	gate := &v1alpha1.Gate{ObjectMeta: metav1.ObjectMeta{Name: "merge-approval"},
		Spec: v1alpha1.GateSpec{Binding: v1alpha1.Binding{Engine: "gitlab"}}}
	if err := r.DecideGate(ctx, gate, adapter.Decision{Approve: true}); err != nil {
		t.Fatal(err)
	}
	if len(gl.decided) != 1 || len(ao.decided) != 0 {
		t.Errorf("gitlab gate decided by ao=%v gitlab=%v", ao.decided, gl.decided)
	}
	if _, err := r.StartRun(ctx, map[string]string{"guid": "k7m2p"}); err != nil {
		t.Fatal(err)
	}
	if len(ao.started) != 1 || len(gl.started) != 0 || ao.started[0].Ref["workflow"] != "start" {
		t.Errorf("start went to ao=%v gitlab=%v", ao.started, gl.started)
	}
}
