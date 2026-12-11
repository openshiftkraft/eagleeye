package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// What a flow run reports as it happens (eagleeye.io/live on its flow): the lines of its log that
// start with the prefix the flow names, read as the viewer while the run goes on. Each line after
// the prefix is a JSON object (at, kind, text...) or plain text.

type LiveView struct {
	Title string `json:"title,omitempty"`
	// Lines from the one asked for (from), oldest first; Next is where the next read starts.
	Lines []map[string]any `json:"lines"`
	Next  int              `json:"next"`
	// Running while the run goes on: read again.
	Running bool `json:"running"`
}

// maxLiveLines bounds one reply: the page reads on from Next.
const maxLiveLines = 500

// RunLive reads the live lines of run ns/name from line from on, its log read with cs.
func RunLive(ctx context.Context, c client.Reader, cs kubernetes.Interface, ns, name string, from int) (*LiveView, error) {
	var r v1alpha1.Run
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &r); err != nil {
		return nil, err
	}
	out := &LiveView{Lines: []map[string]any{}, Next: from,
		Running: r.Status.State == v1alpha1.Running || r.Status.State == v1alpha1.Pending || r.Status.State == ""}
	var f v1alpha1.Flow
	if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: r.Spec.Flow}, &f); err != nil {
		if apierrors.IsNotFound(err) {
			return out, nil
		}
		return nil, err
	}
	prefix := ""
	for _, st := range f.Spec.Stages {
		titles := make([]string, 0, len(st.Live))
		for t := range st.Live {
			titles = append(titles, t)
		}
		slices.Sort(titles)
		if len(titles) > 0 && prefix == "" {
			out.Title, prefix = titles[0], st.Live[titles[0]]
		}
	}
	if prefix == "" || r.Spec.Conductor == nil {
		return out, nil
	}
	logs, err := runLogs(ctx, cs, ns, r.Spec.Conductor)
	if err != nil {
		return nil, err
	}
	n := 0
	for _, text := range logs {
		sc := bufio.NewScanner(strings.NewReader(text))
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			rest, ok := strings.CutPrefix(sc.Text(), prefix+" ")
			if !ok {
				continue
			}
			if n >= from && len(out.Lines) < maxLiveLines {
				line := map[string]any{}
				if json.Unmarshal([]byte(rest), &line) != nil {
					line = map[string]any{"text": rest}
				}
				out.Lines = append(out.Lines, line)
			}
			n++
		}
	}
	out.Next = from + len(out.Lines)
	if out.Next < n {
		out.Running = true // more to read now
	}
	return out, nil
}

// runLogs are the logs of the run's steps, in order: for Tekton, the containers of the pods of its
// PipelineRun (conductor ref namespace/name), steps only.
func runLogs(ctx context.Context, cs kubernetes.Interface, ns string, cond *v1alpha1.ConductorRef) ([]string, error) {
	if cond.Kind != "tekton" {
		return nil, nil
	}
	_, pr, _ := strings.Cut(cond.Ref, "/")
	pods, err := cs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: "tekton.dev/pipelineRun=" + pr})
	if err != nil {
		return nil, err
	}
	items := pods.Items
	slices.SortFunc(items, func(a, b corev1.Pod) int {
		return a.CreationTimestamp.Compare(b.CreationTimestamp.Time)
	})
	var out []string
	for _, p := range items {
		for _, ctr := range p.Spec.Containers {
			if !strings.HasPrefix(ctr.Name, "step-") {
				continue
			}
			b, err := cs.CoreV1().Pods(ns).GetLogs(p.Name, &corev1.PodLogOptions{Container: ctr.Name}).DoRaw(ctx)
			if err != nil {
				if apierrors.IsNotFound(err) || apierrors.IsBadRequest(err) {
					continue // not started yet, or gone
				}
				return nil, err
			}
			out = append(out, string(b))
		}
	}
	return out, nil
}

func liveRoutes(mux *http.ServeMux, readerFor ReaderFor, configFor ConfigFor) {
	mux.HandleFunc("GET /api/flowruns/{namespace}/{name}/live", func(w http.ResponseWriter, r *http.Request) {
		if configFor == nil {
			fail(w, fmt.Errorf("live logs are not served here"))
			return
		}
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		cfg, err := configFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		cs, err := kubernetes.NewForConfig(cfg)
		if err != nil {
			fail(w, err)
			return
		}
		from, _ := strconv.Atoi(r.URL.Query().Get("from"))
		v, err := RunLive(r.Context(), c, cs, r.PathValue("namespace"), r.PathValue("name"), max(from, 0))
		reply(w, v, err)
	})
}
