// Package events is EagleEye's event intake: tools without an adapter report their steps and
// gates as CloudEvents, mapped to steps through the workflow's `events` engines.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// Event types.
const (
	ExecutionStarted  = "io.eagleeye.execution.started"
	StepFinished      = "io.eagleeye.step.finished"
	GateWaiting       = "io.eagleeye.gate.waiting"
	GateDecided       = "io.eagleeye.gate.decided"
	ExecutionFinished = "io.eagleeye.execution.finished"
)

var types = []string{ExecutionStarted, StepFinished, GateWaiting, GateDecided, ExecutionFinished}

// Event is a CloudEvent (spec 1.0) with EagleEye data.
type Event struct {
	SpecVersion string    `json:"specversion"`
	Type        string    `json:"type"`
	Source      string    `json:"source"`
	ID          string    `json:"id"`
	Time        time.Time `json:"time,omitzero"`
	Data        Data      `json:"data"`
}

// Data says which run and step the event is about and what happened.
type Data struct {
	// Run is the EagleEye run, namespace/name (the conductor propagates it as eagleeye.io/run).
	Run string `json:"run"`
	// App names the app run the step belongs to; empty for a run step.
	App     string          `json:"app,omitempty"`
	Step    string          `json:"step"`
	State   v1alpha1.State  `json:"state,omitempty"`
	Reason  string          `json:"reason,omitempty"`
	Summary string          `json:"summary,omitempty"`
	URL     string          `json:"url,omitempty"`
	Actor   *v1alpha1.Actor `json:"actor,omitempty"`
	// Execution is the tool's run behind the step (execution.* events).
	Execution *struct {
		ID  string `json:"id"`
		URL string `json:"url,omitempty"`
	} `json:"execution,omitempty"`
	// Gate is set on gate.* events; DecideURL is where EagleEye posts a person's decision.
	Gate *struct {
		Name string `json:"name"`
		Kind string `json:"kind,omitempty"`
	} `json:"gate,omitempty"`
	DecideURL string `json:"decideUrl,omitempty"`
}

// Intake receives events and records them on the runs, writing with EagleEye's own identity.
type Intake struct {
	C client.Client
	// Tokens maps each allowed source to its bearer token.
	Tokens map[string]string
	// Hold is how long an event whose run does not exist yet is kept.
	Hold time.Duration
	now  func() time.Time

	mu    sync.Mutex
	early []held
}

type held struct {
	ev    Event
	until time.Time
}

func New(c client.Client, tokens map[string]string) *Intake {
	return &Intake{C: c, Tokens: tokens, Hold: 10 * time.Minute, now: time.Now}
}

// errStatus carries the HTTP status an event is refused with.
type errStatus struct {
	code int
	msg  string
}

func (e errStatus) Error() string { return e.msg }

func refuse(code int, format string, args ...any) error {
	return errStatus{code: code, msg: fmt.Sprintf(format, args...)}
}

var errNoRun = errors.New("run not found yet")

func (in *Intake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ev, err := parse(r)
	if err == nil {
		err = in.authorize(r, ev.Source)
	}
	if err == nil {
		err = in.Apply(r.Context(), ev)
	}
	var es errStatus
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, errNoRun):
		in.hold(ev)
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprintln(w, "held until the run exists")
	case errors.As(err, &es):
		http.Error(w, es.msg, es.code)
	default:
		slog.Error("event", "source", ev.Source, "id", ev.ID, "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (in *Intake) authorize(r *http.Request, source string) error {
	want, ok := in.Tokens[source]
	if !ok {
		return refuse(http.StatusForbidden, "source %q is not allowed", source)
	}
	if got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); got != want || want == "" {
		return refuse(http.StatusUnauthorized, "bad token for source %q", source)
	}
	return nil
}

// parse reads a structured (application/cloudevents+json) or binary (ce-* headers) CloudEvent.
func parse(r *http.Request) (Event, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return Event{}, err
	}
	var ev Event
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/cloudevents+json") {
		if err := json.Unmarshal(body, &ev); err != nil {
			return ev, refuse(http.StatusBadRequest, "event: %v", err)
		}
	} else {
		ev = Event{SpecVersion: r.Header.Get("ce-specversion"), Type: r.Header.Get("ce-type"),
			Source: r.Header.Get("ce-source"), ID: r.Header.Get("ce-id")}
		if t, err := time.Parse(time.RFC3339, r.Header.Get("ce-time")); err == nil {
			ev.Time = t
		}
		if err := json.Unmarshal(body, &ev.Data); err != nil {
			return ev, refuse(http.StatusBadRequest, "event data: %v", err)
		}
	}
	switch {
	case ev.SpecVersion != "1.0":
		return ev, refuse(http.StatusBadRequest, "specversion must be 1.0")
	case ev.Source == "" || ev.ID == "":
		return ev, refuse(http.StatusBadRequest, "source and id are required")
	case !contains(types, ev.Type):
		return ev, refuse(http.StatusBadRequest, "type %q is not one of %v", ev.Type, types)
	case !strings.Contains(ev.Data.Run, "/") || ev.Data.Step == "":
		return ev, refuse(http.StatusBadRequest, "data.run (namespace/name) and data.step are required")
	}
	return ev, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (in *Intake) hold(ev Event) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.early = append(in.early, held{ev: ev, until: in.now().Add(in.Hold)})
}

// Retry applies the held events whose run now exists, and drops the expired ones.
func (in *Intake) Retry(ctx context.Context) {
	in.mu.Lock()
	early := in.early
	in.early = nil
	in.mu.Unlock()
	for _, h := range early {
		err := in.Apply(ctx, h.ev)
		switch {
		case errors.Is(err, errNoRun) && in.now().Before(h.until):
			in.mu.Lock()
			in.early = append(in.early, h)
			in.mu.Unlock()
		case err != nil && !errors.Is(err, errNoRun):
			slog.Error("held event", "source", h.ev.Source, "id", h.ev.ID, "err", err)
		}
	}
}

// Held reports how many events wait for their run.
func (in *Intake) Held() int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return len(in.early)
}

// Apply records ev on its run: the step's state, actor and link; the execution; the gate.
func (in *Intake) Apply(ctx context.Context, ev Event) error {
	ns, name, _ := strings.Cut(ev.Data.Run, "/")
	var run v1alpha1.Run
	if err := in.C.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &run); err != nil {
		if apierrors.IsNotFound(err) {
			return errNoRun
		}
		return err
	}
	var wf v1alpha1.Workflow
	if err := in.C.Get(ctx, client.ObjectKey{Namespace: ns, Name: run.Spec.Workflow}, &wf); err != nil {
		return fmt.Errorf("workflow %s: %w", run.Spec.Workflow, err)
	}
	engine := ""
	for n, e := range wf.Spec.Engines {
		if e.Type == "events" && e.Config["source"] == ev.Source {
			engine = n
		}
	}
	if engine == "" {
		return refuse(http.StatusUnprocessableEntity, "workflow %s declares no events engine for source %q", wf.Name, ev.Source)
	}
	defs := wf.Spec.RunSteps
	if ev.Data.App != "" {
		defs = wf.Spec.AppSteps
	}
	bound := false
	for _, d := range defs {
		if d.Name == ev.Data.Step && ((d.Run != nil && d.Run.Engine == engine) || (d.Gate != nil && d.Gate.Engine == engine)) {
			bound = true
		}
	}
	if !bound {
		return refuse(http.StatusUnprocessableEntity, "step %q is not bound to engine %q in workflow %s", ev.Data.Step, engine, wf.Name)
	}

	at := metav1.NewTime(ev.Time)
	if ev.Time.IsZero() {
		at = metav1.NewTime(in.now().UTC().Truncate(time.Second))
	}
	state := ev.Data.State
	switch {
	case ev.Type == GateWaiting:
		state = v1alpha1.Waiting
	case state == "" && ev.Type == ExecutionStarted:
		state = v1alpha1.Running
	case state == "":
		return refuse(http.StatusBadRequest, "data.state is required for %s", ev.Type)
	}
	step := v1alpha1.StepStatus{Step: ev.Data.Step, State: state, Reason: ev.Data.Reason, Actor: ev.Data.Actor}
	if ev.Data.URL != "" {
		step.Links = []v1alpha1.Link{{Kind: "event", URL: ev.Data.URL, Label: engineLabel(wf, engine)}}
	}

	if ev.Data.Gate != nil && (ev.Type == GateWaiting || ev.Type == GateDecided) {
		gname, err := in.gate(ctx, ns, name, engine, ev, state, at)
		if err != nil {
			return err
		}
		step.Ref = "Gate/" + gname
	}
	if ev.Data.App == "" {
		return in.updateRun(ctx, ns, name, func(st *v1alpha1.RunStatus) {
			st.Steps = upsertStep(st.Steps, step)
			if x := ev.Data.Execution; x != nil {
				st.Executions = upsertExecution(st.Executions, v1alpha1.Execution{Engine: engine, Step: ev.Data.Step,
					ID: x.ID, URL: x.URL, State: state, StartedAt: &at})
			}
		})
	}
	if x := ev.Data.Execution; x != nil {
		if err := in.updateRun(ctx, ns, name, func(st *v1alpha1.RunStatus) {
			st.Executions = upsertExecution(st.Executions, v1alpha1.Execution{Engine: engine, Step: ev.Data.Step,
				ID: x.ID, URL: x.URL, State: state, StartedAt: &at})
		}); err != nil {
			return err
		}
	}
	return in.updateAppRun(ctx, ns, name, ev.Data.App, func(st *v1alpha1.AppRunStatus) {
		st.Steps = upsertStep(st.Steps, step)
		st.State = v1alpha1.Worst(v1alpha1.StepStates(st.Steps)...)
	})
}

func engineLabel(wf v1alpha1.Workflow, engine string) string {
	if d := wf.Spec.Engines[engine].DisplayName; d != "" {
		return d
	}
	return engine
}

// upsertStep replaces the step with the same name, keeping what the event does not say.
func upsertStep(steps []v1alpha1.StepStatus, s v1alpha1.StepStatus) []v1alpha1.StepStatus {
	for i := range steps {
		if steps[i].Step != s.Step {
			continue
		}
		old := steps[i]
		if s.Ref == "" {
			s.Ref = old.Ref
		}
		if s.Actor == nil {
			s.Actor = old.Actor
		}
		for _, l := range old.Links {
			if len(s.Links) == 0 || l.URL != s.Links[0].URL {
				s.Links = append(s.Links, l)
			}
		}
		steps[i] = s
		return steps
	}
	return append(steps, s)
}

func upsertExecution(execs []v1alpha1.Execution, e v1alpha1.Execution) []v1alpha1.Execution {
	for i := range execs {
		if execs[i].ID == e.ID {
			if execs[i].StartedAt != nil {
				e.StartedAt = execs[i].StartedAt
			}
			execs[i] = e
			return execs
		}
	}
	return append(execs, e)
}

func (in *Intake) updateRun(ctx context.Context, ns, name string, f func(*v1alpha1.RunStatus)) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var r v1alpha1.Run
		if err := in.C.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &r); err != nil {
			return err
		}
		f(&r.Status)
		return in.C.Status().Update(ctx, &r)
	})
}

func (in *Intake) updateAppRun(ctx context.Context, ns, run, app string, f func(*v1alpha1.AppRunStatus)) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var list v1alpha1.AppRunList
		if err := in.C.List(ctx, &list, client.InNamespace(ns)); err != nil {
			return err
		}
		for i := range list.Items {
			ar := &list.Items[i]
			if ar.Spec.Run == run && ar.Spec.App == app {
				f(&ar.Status)
				return in.C.Status().Update(ctx, ar)
			}
		}
		return refuse(http.StatusUnprocessableEntity, "run %s/%s has no app %q", ns, run, app)
	})
}

// gate records the tool's gate as a Gate object; DecideURL lets the events engine route a decision.
func (in *Intake) gate(ctx context.Context, ns, run, engine string, ev Event, state v1alpha1.State, at metav1.Time) (string, error) {
	name := strings.ToLower(strings.Join([]string{run, ev.Data.App, ev.Data.Step, ev.Data.Gate.Name}, "-"))
	name = strings.NewReplacer(" ", "-", "_", "-", "--", "-").Replace(name)
	kind := ev.Data.Gate.Kind
	if kind == "" {
		kind = "approval"
	}
	var g v1alpha1.Gate
	err := in.C.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &g)
	if apierrors.IsNotFound(err) {
		g = v1alpha1.Gate{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{v1alpha1.LabelRun: run}},
			Spec: v1alpha1.GateSpec{Kind: kind, Binding: v1alpha1.Binding{Engine: engine,
				Ref: map[string]string{"source": ev.Source, "step": ev.Data.Step}}},
		}
		if err := in.C.Create(ctx, &g); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	return name, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := in.C.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &g); err != nil {
			return err
		}
		g.Status.State = state
		if state == v1alpha1.Waiting {
			g.Status.StartedAt = &at
		} else {
			g.Status.FinishedAt = &at
			if ev.Data.Actor != nil {
				g.Status.DecidedBy, g.Status.Decider = ev.Data.Actor.Kind, ev.Data.Actor.Who
				if g.Status.DecidedBy == "agent" || g.Status.DecidedBy == "platform" {
					g.Status.DecidedBy = "eda" // the tool decided, not a person
				}
			}
		}
		if ev.Data.Summary != "" {
			g.Status.Notes = ev.Data.Summary
		}
		if ev.Data.URL != "" && len(g.Status.Links) == 0 {
			g.Status.Links = []v1alpha1.Link{{Kind: "event", URL: ev.Data.URL, Label: ev.Data.Gate.Name}}
		}
		if ev.Data.DecideURL != "" {
			if g.Status.Identifiers == nil {
				g.Status.Identifiers = map[string]string{}
			}
			g.Status.Identifiers["decideUrl"] = ev.Data.DecideURL
		}
		return in.C.Status().Update(ctx, &g)
	})
}
