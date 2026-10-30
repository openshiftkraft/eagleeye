package api

// The workflow designer: engine types, checking a workflow's YAML, and reading and saving
// workflow templates (Workflows labelled eagleeye.io/template=true).

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/engine"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

// EngineTypes lists what each engine type's adapter reads and does, for the designer.
func EngineTypes() []engine.Type {
	out := make([]engine.Type, 0, len(engine.Types))
	for _, t := range engine.Types {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// FlowCheck is what the designer shows for a workflow's YAML: its problems and its graph.
type FlowCheck struct {
	Valid    bool                   `json:"valid"`
	Errors   []string               `json:"errors"`
	Warnings []string               `json:"warnings"`
	Name     string                 `json:"name,omitempty"`
	Spec     *v1alpha1.WorkflowSpec `json:"spec,omitempty"`
}

// CheckWorkflowYAML parses one Workflow and validates its graph; nothing is written.
func CheckWorkflowYAML(data []byte) (*FlowCheck, *v1alpha1.Workflow) {
	out := &FlowCheck{Errors: []string{}, Warnings: []string{}}
	objs, err := decode.Objects(data)
	if err != nil {
		out.Errors = append(out.Errors, err.Error())
		return out, nil
	}
	if len(objs) != 1 {
		out.Errors = append(out.Errors, fmt.Sprintf("want one Workflow, got %d objects", len(objs)))
		return out, nil
	}
	wf, ok := objs[0].(*v1alpha1.Workflow)
	if !ok {
		out.Errors = append(out.Errors, "want a Workflow, got "+objs[0].GetObjectKind().GroupVersionKind().Kind)
		return out, nil
	}
	out.Name, out.Spec = wf.Name, &wf.Spec
	errs, warns := workflow.CheckFlow(&wf.Spec)
	for _, e := range errs {
		out.Errors = append(out.Errors, e.Error())
	}
	out.Warnings = append(out.Warnings, warns...)
	out.Valid = len(out.Errors) == 0
	return out, wf
}

// WorkflowTemplate is a template in the designer's list.
type WorkflowTemplate struct {
	Namespace   string   `json:"namespace"`
	Name        string   `json:"name"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Steps       int      `json:"steps"`
	Engines     []string `json:"engines"`
}

// WorkflowTemplates lists the workflow templates the caller can read.
func WorkflowTemplates(ctx context.Context, c client.Reader) ([]WorkflowTemplate, error) {
	var wfs v1alpha1.WorkflowList
	if err := c.List(ctx, &wfs, client.MatchingLabels{onboard.TemplateLabel: "true"}); err != nil {
		return nil, err
	}
	out := []WorkflowTemplate{}
	for _, w := range wfs.Items {
		t := WorkflowTemplate{Namespace: w.Namespace, Name: w.Name, Title: w.Spec.Title,
			Description: w.Spec.Description, Steps: len(w.Spec.Steps), Engines: []string{}}
		for n := range w.Spec.Engines {
			t.Engines = append(t.Engines, n)
		}
		sort.Strings(t.Engines)
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// TemplateYAML returns a workflow template as the YAML a user edits.
func TemplateYAML(ctx context.Context, c client.Reader, ns, name string) ([]byte, error) {
	var w v1alpha1.Workflow
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &w); err != nil {
		return nil, err
	}
	clean := v1alpha1.Workflow{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Workflow"},
		ObjectMeta: metav1.ObjectMeta{Name: w.Name, Labels: w.Labels, Annotations: w.Annotations},
		Spec:       w.Spec,
	}
	delete(clean.Annotations, "kubectl.kubernetes.io/last-applied-configuration")
	b, err := yaml.Marshal(&clean)
	if err != nil {
		return nil, err
	}
	// creationTimestamp: null and an empty status are noise in the editor
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) != "creationTimestamp: null" && l != "status: {}" {
			lines = append(lines, l)
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

// SaveTemplate creates or updates a workflow template from its YAML, as the caller.
func SaveTemplate(ctx context.Context, c client.Client, ns, name string, data []byte) (*FlowCheck, error) {
	chk, wf := CheckWorkflowYAML(data)
	if !chk.Valid {
		return chk, nil
	}
	wf.Name, wf.Namespace = name, ns
	if wf.Labels == nil {
		wf.Labels = map[string]string{}
	}
	wf.Labels[onboard.TemplateLabel] = "true"
	var cur v1alpha1.Workflow
	switch err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &cur); {
	case apierrors.IsNotFound(err):
		return chk, c.Create(ctx, wf)
	case err != nil:
		return nil, err
	}
	wf.ResourceVersion = cur.ResourceVersion
	return chk, c.Update(ctx, wf)
}

func designerRoutes(mux *http.ServeMux, readerFor ReaderFor, writerFor WriterFor) {
	mux.HandleFunc("GET /api/engine-types", func(w http.ResponseWriter, r *http.Request) {
		if _, err := readerFor(r); err != nil {
			fail(w, err)
			return
		}
		reply(w, EngineTypes(), nil)
	})
	mux.HandleFunc("POST /api/workflows/check", func(w http.ResponseWriter, r *http.Request) {
		if _, err := readerFor(r); err != nil {
			fail(w, err)
			return
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			fail(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		chk, _ := CheckWorkflowYAML(data)
		reply(w, chk, nil)
	})
	mux.HandleFunc("GET /api/workflows/templates", list(readerFor, WorkflowTemplates))
	mux.HandleFunc("GET /api/workflows/templates/{namespace}/{name}", func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		b, err := TemplateYAML(r.Context(), c, r.PathValue("namespace"), r.PathValue("name"))
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/yaml")
		w.Write(b)
	})
	mux.HandleFunc("PUT /api/workflows/templates/{namespace}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if writerFor == nil {
			fail(w, fmt.Errorf("saving templates is not enabled"))
			return
		}
		c, err := writerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			fail(w, apierrors.NewBadRequest(err.Error()))
			return
		}
		chk, err := SaveTemplate(r.Context(), c, r.PathValue("namespace"), r.PathValue("name"), data)
		if err == nil && !chk.Valid {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
		reply(w, chk, err)
	})
}
