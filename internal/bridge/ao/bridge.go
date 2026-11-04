// Package ao is the bridge from Automation Orchestrator to the contract (-3):
// an AO execution started with eagleeye_parent (by a conductor task such as ao-run) is a
// delegated phase; each of its activities becomes a StepRun under that parent. It only reads AO.
package ao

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
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
)

const Name = "ao-bridge"

// ended keeps the steps of executions that ended, by execution id.
var ended sync.Map

type Client struct {
	BaseURL, ClientID, ClientSecret string
	HTTP                            *http.Client
}

func (c *Client) do(ctx context.Context, method, path string, form url.Values, token string, out any) error {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, body)
	if err != nil {
		return err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("ao %s %s: %s", method, path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Execution and Activity are the parts of AO's API the bridge reads.
type Execution struct {
	ID           string         `json:"id"`
	WorkflowID   string         `json:"workflow_id"`
	Version      json.Number    `json:"workflow_version"`
	WorkflowName string         `json:"workflow_name"`
	Status       string         `json:"status"`
	CreatedAt    string         `json:"created_at"`
	CompletedAt  string         `json:"completed_at"`
	InputData    map[string]any `json:"input_data"`
	Definition   *Definition    `json:"workflow_definition"`
}

// Definition is the part of a workflow definition the bridge reads: its nodes' titles.
type Definition struct {
	Nodes []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"nodes"`
}

type Activity struct {
	ID          string         `json:"id"`
	Name        string         `json:"activity_name"`
	NodeType    string         `json:"node_type"`
	Status      string         `json:"status"`
	StartedAt   string         `json:"started_at"`
	CompletedAt string         `json:"completed_at"`
	Output      map[string]any `json:"output_data"`
	Error       any            `json:"error_details"`
	RetryCount  int            `json:"retry_count"`
}

// Observe reads AO's recent executions that carry eagleeye_parent and returns their activities
// as StepRuns, in the namespace of their parent. Only namespaces in enabled are written.
func (c *Client) Observe(ctx context.Context, enabled map[string]bool) ([]client.Object, error) {
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/auth/token", url.Values{"grant_type": {"client_credentials"},
		"client_id": {c.ClientID}, "client_secret": {c.ClientSecret}}, "", &tok); err != nil {
		return nil, err
	}
	var list struct {
		Resources []Execution `json:"resources"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/executions?limit=100&sort=-created_at", nil, tok.AccessToken, &list); err != nil {
		return nil, err
	}
	// an execution does not carry its definition: node titles come from its workflow version
	versions := map[string]*Definition{}
	var out []client.Object
	for _, ex := range list.Resources {
		parent, _ := ex.InputData["eagleeye_parent"].(string)
		conductor, ref, ok := strings.Cut(parent, ":")
		ns, _, _ := strings.Cut(ref, "/")
		if !ok || !enabled[ns] {
			continue
		}
		// an execution that ended does not change: its steps are kept, not read again
		if steps, ok := ended.Load(ex.ID); ok {
			for _, st := range steps.([]*v1alpha1.StepRun) {
				out = append(out, st.DeepCopy())
			}
			continue
		}
		var full Execution
		if err := c.do(ctx, http.MethodGet, "/api/v1/executions/"+ex.ID, nil, tok.AccessToken, &full); err != nil {
			return nil, err
		}
		if full.Definition == nil && full.WorkflowID != "" {
			key := full.WorkflowID + "/" + full.Version.String()
			if _, seen := versions[key]; !seen {
				var v struct {
					Definition *Definition `json:"workflow_definition"`
				}
				if err := c.do(ctx, http.MethodGet, "/api/v1/workflows/"+full.WorkflowID+"/versions/"+url.PathEscape(full.Version.String()), nil, tok.AccessToken, &v); err == nil {
					versions[key] = v.Definition
				} else {
					versions[key] = nil // titles fall back to node ids
				}
			}
			full.Definition = versions[key]
		}
		var acts struct {
			Resources []Activity `json:"resources"`
		}
		if err := c.do(ctx, http.MethodGet, "/api/v1/executions/"+ex.ID+"/activities", nil, tok.AccessToken, &acts); err != nil {
			return nil, err
		}
		steps := StepRuns(c.BaseURL, ns, v1alpha1.ParentRef{Conductor: conductor, Ref: ref}, &full, acts.Resources)
		for _, s := range steps {
			out = append(out, s)
		}
		switch full.Status {
		case "completed", "completed_with_errors", "failed", "cancelled":
			ended.Store(ex.ID, steps)
		}
	}
	return out, nil
}

// StepRuns turns an execution's activities into StepRuns under parent.
func StepRuns(base, ns string, parent v1alpha1.ParentRef, ex *Execution, acts []Activity) []*v1alpha1.StepRun {
	names := map[string]string{}
	if ex.Definition != nil {
		for _, n := range ex.Definition.Nodes {
			names[n.ID] = n.Name
		}
	}
	link := strings.TrimRight(base, "/") + "/executions/" + ex.ID
	var out []*v1alpha1.StepRun
	for _, a := range acts {
		if a.NodeType == "webhook_trigger" || a.NodeType == "manual_trigger" || a.NodeType == "eda_trigger" {
			continue
		}
		title := names[a.Name]
		if title == "" {
			title = a.Name
		}
		s := &v1alpha1.StepRun{
			TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "StepRun"},
			ObjectMeta: metav1.ObjectMeta{Name: "ao-" + short(ex.ID) + "-" + kube.Slug(strings.ReplaceAll(a.Name, "_", "-")),
				Namespace: ns, Labels: map[string]string{v1alpha1.LabelSource: Name}},
			Spec: v1alpha1.StepRunSpec{Step: a.Name, Name: title, Attempt: a.RetryCount + 1, Parent: &parent,
				Conductor: &v1alpha1.ConductorRef{Kind: "ao", Ref: ex.ID + "/" + a.ID, URL: link}},
		}
		s.Status.State, s.Status.Reason = state(a)
		s.Status.StartedAt = when(a.StartedAt)
		s.Status.FinishedAt = when(a.CompletedAt)
		s.Status.Outputs = flat(a.Output)
		s.Status.Links = []v1alpha1.Link{{Kind: "ao-execution", URL: link}}
		if who, _ := a.Output["decided_by"].(string); who != "" {
			s.Status.Records = []v1alpha1.Record{{Role: "approval", Title: fmt.Sprint(a.Output["decision"]), URL: link,
				Actor: &v1alpha1.Actor{Kind: "person", Who: who}}}
		}
		out = append(out, s)
	}
	return out
}

func state(a Activity) (v1alpha1.State, string) {
	switch a.Status {
	case "completed":
		if d, _ := a.Output["decision"].(string); d == "rejected" {
			return v1alpha1.Failed, "rejected"
		}
		return v1alpha1.Succeeded, ""
	case "failed", "cancelled":
		return v1alpha1.Failed, a.Status
	case "skipped":
		return v1alpha1.Skipped, ""
	case "waiting":
		return v1alpha1.Waiting, ""
	case "running", "retrying":
		if a.NodeType == "approval" {
			return v1alpha1.Waiting, ""
		}
		return v1alpha1.Running, ""
	}
	return v1alpha1.Pending, ""
}

func short(id string) string {
	id = strings.ReplaceAll(id, "-", "")
	if len(id) > 10 {
		return id[:10]
	}
	return id
}

func when(s string) *metav1.Time {
	if s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			mt := metav1.NewTime(t)
			return &mt
		}
	}
	return nil
}

// flat keeps an activity's outputs as text (objects as JSON); long values are cut.
func flat(m map[string]any) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range m {
		if v == nil {
			continue
		}
		s, ok := v.(string)
		if !ok {
			b, _ := json.Marshal(v)
			s = string(b)
		}
		if len(s) > 500 {
			s = s[:500] + "…"
		}
		out[k] = s
	}
	return out
}
