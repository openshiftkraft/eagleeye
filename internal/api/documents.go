package api

import (
	"context"
	"net/http"
	"os"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// The documents a flow run wrote for people (eagleeye.io/documents on its flow): a brief, a
// report... read where the flow says, as the viewer.

type DocumentView struct {
	Title    string `json:"title"`
	Name     string `json:"name"`
	Markdown string `json:"markdown"`
}

// RunDocuments are the documents of run ns/name that exist (a document its run has not written
// yet is left out).
func RunDocuments(ctx context.Context, c client.Reader, ns, name string) ([]DocumentView, error) {
	var r v1alpha1.Run
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &r); err != nil {
		return nil, err
	}
	var f v1alpha1.Flow
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: r.Spec.Flow}, &f); err != nil {
		if apierrors.IsNotFound(err) {
			return []DocumentView{}, nil
		}
		return nil, err
	}
	out := []DocumentView{}
	for _, st := range f.Spec.Stages {
		titles := make([]string, 0, len(st.Documents))
		for t := range st.Documents {
			titles = append(titles, t)
		}
		slices.Sort(titles)
		for _, title := range titles {
			where := withParams(st.Documents[title], r.Spec.Inputs)
			kind, rest, _ := strings.Cut(where, "/")
			cm, key, ok := strings.Cut(rest, "/")
			if kind != "configmap" || !ok || strings.Contains(where, "${") {
				continue // another store, or a param the run does not have
			}
			// read generically: the API's scheme holds only EagleEye's kinds
			m := &unstructured.Unstructured{}
			m.SetAPIVersion("v1")
			m.SetKind("ConfigMap")
			if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: cm}, m); err != nil {
				if apierrors.IsNotFound(err) {
					continue
				}
				return nil, err
			}
			if md, ok, _ := unstructured.NestedString(m.Object, "data", key); ok {
				out = append(out, DocumentView{Title: title, Name: key, Markdown: md})
			}
		}
	}
	return out, nil
}

// withParams replaces ${param} with the run's param values.
func withParams(s string, params map[string]string) string {
	return os.Expand(s, func(k string) string {
		if v, ok := params[k]; ok {
			return v
		}
		return "${" + k + "}"
	})
}

func documentRoutes(mux *http.ServeMux, readerFor ReaderFor) {
	mux.HandleFunc("GET /api/flowruns/{namespace}/{name}/documents", one(readerFor, RunDocuments))
}
