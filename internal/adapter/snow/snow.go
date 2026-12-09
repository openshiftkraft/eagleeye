// Package snow reads the Lightwell workshop's ServiceNow mock (snow-mock, REST /api/v1/incidents):
// a tenant's incidents (parents and their per-app children) become WorkItems. It only reads.
package snow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
)

type Adapter struct {
	Engine string
	// BaseURL serves the API; ConsoleURL the UI people open (defaults to BaseURL).
	BaseURL, ConsoleURL string
	// Namespace receives the WorkItems; Guid selects the tenant's incidents.
	Namespace, Guid string
	HTTP            *http.Client
}

var _ adapter.Source = (*Adapter)(nil)

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

type incident struct {
	Number           string `json:"number"`
	ShortDescription string `json:"short_description"`
	State            string `json:"state"`
	Parent           string `json:"parent_incident"`
	CmdbCI           string `json:"cmdb_ci"`
	OpenedAt         string `json:"opened_at"`
	UpdatedOn        string `json:"updated_on"`
	ClosedAt         string `json:"closed_at"`
	CreatedBy        string `json:"created_by"`
	Priority         string `json:"priority"`
}

func (a *Adapter) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.BaseURL, "/")+path, nil)
	if err != nil {
		return err
	}
	hc := a.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("snow GET %s: %s", path, res.Status)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// Observe lists the tenant's incidents with their comment counts.
func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	q := url.Values{"limit": {"200"}, "sort_by": {"opened_at"}, "sort_order": {"desc"}}
	if a.Guid != "" {
		q.Set("guid", a.Guid)
	}
	var list struct {
		Result []incident `json:"result"`
	}
	if err := a.get(ctx, "/api/v1/incidents?"+q.Encode(), &list); err != nil {
		return nil, err
	}
	ui := strings.TrimRight(a.ConsoleURL, "/")
	if ui == "" {
		ui = strings.TrimRight(a.BaseURL, "/")
	}
	// comment counts, a few incidents at a time: one call each, the slow part of a round
	counts := make([]int, len(list.Result))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, in := range list.Result {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var comments struct {
				Result []json.RawMessage `json:"result"`
			}
			_ = a.get(ctx, "/api/v1/incidents/"+url.PathEscape(in.Number)+"/comments", &comments)
			counts[i] = len(comments.Result)
		}()
	}
	wg.Wait()
	var out []client.Object
	for i, in := range list.Result {
		w := &v1alpha1.WorkItem{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "WorkItem"},
			ObjectMeta: metav1.ObjectMeta{Name: strings.ToLower(in.Number), Namespace: a.Namespace},
			Spec:       v1alpha1.WorkItemSpec{Provider: "servicenow"}}
		s := &w.Status
		s.Number, s.Title, s.TicketState, s.Parent = in.Number, in.ShortDescription, in.State, in.Parent
		s.Role = "parent"
		if in.Parent != "" {
			s.Role = "child"
		}
		s.Comments = int32(counts[i])
		s.State = v1alpha1.Running
		switch strings.ToLower(in.State) {
		case "resolved", "closed":
			s.State = v1alpha1.Succeeded
		case "canceled", "cancelled":
			s.State = v1alpha1.Skipped
		}
		s.StartedAt, s.FinishedAt = when(in.OpenedAt), when(in.ClosedAt)
		s.Links = []v1alpha1.Link{{Kind: "incident", URL: ui + "/#incidents/" + url.PathEscape(in.Number), Label: in.Number}}
		s.Identifiers = map[string]string{"cmdbCI": in.CmdbCI, "priority": in.Priority, "createdBy": in.CreatedBy}
		out = append(out, w)
	}
	return out, nil
}

func when(s string) *metav1.Time {
	if s == "" {
		return nil
	}
	for _, l := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(l, s); err == nil {
			mt := metav1.NewTime(t)
			return &mt
		}
	}
	return nil
}
