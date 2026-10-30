// Package ao is the adapter of Automation Orchestrator (Ansible Automation Platform), with the API
// lw-sdlc-opencode's playbooks use: OAuth client credentials, EDA webhooks to start a workflow,
// approvals to observe and decide gates.
package ao

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

// Adapter observes and acts on one AO instance, declared in workflows as engine Engine.
type Adapter struct {
	Engine       string
	BaseURL      string
	ClientID     string
	ClientSecret string
	// Webhooks maps a flow's ref workflow (start, merged, deploy) to its EDA webhook path.
	Webhooks map[string]string
	HTTP     *http.Client
	// Resolve gives the correlation index at observation time.
	Resolve func(context.Context) (*correlate.Resolver, error)
}

var _ adapter.Engine = (*Adapter)(nil)

// Approval is an AO approval node instance (GET /api/v1/approvals).
type Approval struct {
	ID             string `json:"id"`
	ExecutionID    string `json:"execution_id"`
	ApprovalNodeID string `json:"approval_node_id"`
	Status         string `json:"status"` // pending, approved, rejected
	Prompt         string `json:"prompt"`
	DecisionNotes  string `json:"decision_notes"`
	DecidedBy      string `json:"decided_by,omitempty"`
}

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

func (a *Adapter) client() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return http.DefaultClient
}

func (a *Adapter) token(ctx context.Context) (string, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {a.ClientID}, "client_secret": {a.ClientSecret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url("/api/v1/auth/token"), strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := a.do(req, &out); err != nil {
		return "", fmt.Errorf("ao token: %w", err)
	}
	return out.AccessToken, nil
}

func (a *Adapter) url(path string) string { return strings.TrimRight(a.BaseURL, "/") + path }

func (a *Adapter) do(req *http.Request, out any) error {
	res, err := a.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s %s", req.Method, req.URL.Path, res.Status, strings.TrimSpace(string(body)))
	}
	if out != nil && len(body) > 0 {
		return json.Unmarshal(body, out)
	}
	return nil
}

func (a *Adapter) call(ctx context.Context, method, path string, in, out any) error {
	tok, err := a.token(ctx)
	if err != nil {
		return err
	}
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.url(path), body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return a.do(req, out)
}

// Approvals lists AO's approvals.
func (a *Adapter) Approvals(ctx context.Context) ([]Approval, error) {
	var out struct {
		Resources []Approval `json:"resources"`
	}
	err := a.call(ctx, http.MethodGet, "/api/v1/approvals", nil, &out)
	return out.Resources, err
}

var stateOf = map[string]v1alpha1.State{"pending": v1alpha1.Waiting, "approved": v1alpha1.Succeeded, "rejected": v1alpha1.Failed}

// GateName is the EagleEye name of an AO approval for an app: <app>-<node>, underscores as dashes.
func GateName(app, node string) string { return app + "-" + strings.ReplaceAll(node, "_", "-") }

// Observe turns AO approvals into Gates on the right app run, and their executions into the Run's
// executions. Only the fields AO knows are set; the operator applies them under Name().
func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	res, err := a.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	approvals, err := a.Approvals(ctx)
	if err != nil {
		return nil, err
	}
	var out []client.Object
	runs := map[string]*v1alpha1.Run{}
	for _, ap := range approvals {
		t, ok := res.ByText(ap.Prompt)
		if !ok || t.App == "" {
			continue
		}
		g := &v1alpha1.Gate{
			TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Gate"},
			ObjectMeta: metav1.ObjectMeta{Name: GateName(t.App, ap.ApprovalNodeID), Namespace: t.Namespace},
			Spec: v1alpha1.GateSpec{Kind: "approval", Binding: v1alpha1.Binding{Engine: a.Engine,
				Ref: map[string]string{"node": ap.ApprovalNodeID}}},
			Status: v1alpha1.GateStatus{Status: v1alpha1.Status{
				State: stateOf[ap.Status],
				Links: []v1alpha1.Link{
					{Kind: "approval", URL: a.url("/approvals/" + ap.ID), Label: "Approval"},
					{Kind: "execution", URL: a.url("/executions/" + ap.ExecutionID), Label: "AO run"},
				},
				Identifiers: map[string]string{"approvalId": ap.ID, "executionId": ap.ExecutionID},
			}, Notes: ap.DecisionNotes},
		}
		if ap.Status != "pending" && ap.DecidedBy != "" {
			g.Status.DecidedBy, g.Status.Decider = "person", ap.DecidedBy
		}
		out = append(out, g)
		r := runs[t.Key()]
		if r == nil {
			r = &v1alpha1.Run{
				TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Run"},
				ObjectMeta: metav1.ObjectMeta{Name: t.Run, Namespace: t.Namespace},
			}
			runs[t.Key()] = r
			out = append(out, r)
		}
		seen := false
		for _, e := range r.Status.Executions {
			seen = seen || e.ID == ap.ExecutionID
		}
		if !seen {
			r.Status.Executions = append(r.Status.Executions, v1alpha1.Execution{
				Engine: a.Engine, ID: ap.ExecutionID, URL: a.url("/executions/" + ap.ExecutionID)})
		}
	}
	return out, nil
}

// DecideGate approves or rejects the AO approval behind the gate.
func (a *Adapter) DecideGate(ctx context.Context, g *v1alpha1.Gate, d adapter.Decision) error {
	id := g.Status.Identifiers["approvalId"]
	if id == "" {
		return fmt.Errorf("gate %s has no AO approval id: %w", g.Name, adapter.ErrNotFound)
	}
	if g.Status.State != v1alpha1.Waiting {
		return fmt.Errorf("gate %s is %s: %w", g.Name, g.Status.State, adapter.ErrNotWaiting)
	}
	status := "rejected"
	if d.Approve {
		status = "approved"
	}
	notes := strings.TrimSpace(fmt.Sprintf("EagleEye: %s by %s. %s", status, d.By, d.Notes))
	return a.call(ctx, http.MethodPatch, "/api/v1/approvals/"+url.PathEscape(id),
		map[string]string{"status": status, "decision_notes": notes}, nil)
}

// Start posts params to the EDA webhook of the binding's workflow (start, merged, deploy).
func (a *Adapter) Start(ctx context.Context, b v1alpha1.Binding, params map[string]string) (v1alpha1.Execution, error) {
	flow := b.Ref["workflow"]
	path := a.Webhooks[flow]
	if path == "" {
		return v1alpha1.Execution{}, fmt.Errorf("ao %s: no webhook for workflow %q", a.Engine, flow)
	}
	var out struct {
		ExecutionID string `json:"execution_id"`
	}
	if err := a.call(ctx, http.MethodPost, "/api/v1/webhooks/eda/"+path, params, &out); err != nil {
		return v1alpha1.Execution{}, err
	}
	return v1alpha1.Execution{Engine: a.Engine, Flow: flow, ID: out.ExecutionID,
		URL: a.url("/executions/" + out.ExecutionID), State: v1alpha1.Running}, nil
}
