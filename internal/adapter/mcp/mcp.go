// Package mcp reads what agents did through an MCP gateway: its audit log (every tool call,
// refusals included, from the gateway pods' logs) joined by request id with the calls' traces in
// Tempo (agent, user, session, what a GitLab tool created). Calls are attributed to the app whose
// GitLab project they acted on (the result's URL, or an argument naming the project), and written
// as one AgentRun per app and MCP session. Configured cluster-wide (Secret eagleeye-engine-mcp:
// type mcp, tempoUrl, gatewayNamespace, gatewaySelector).
package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

// Window is how far back calls are read (Tempo searches at most 7 days at once).
const Window = 7 * 24 * time.Hour

// Kube is the cluster access the reader needs beyond objects: a bearer token for Tempo's
// gateway and the logs of pods.
type Kube struct {
	Token   func() (string, error)
	PodLogs func(ctx context.Context, ns, selector string, since time.Duration) ([]string, error)
}

type Adapter struct {
	Engine           string
	TempoURL         string // .../api/traces/v1/<tenant>/tempo
	GatewayNamespace string
	GatewaySelector  string
	// Traces names the tracing instance for the console's Observe -> Traces page: namespace,
	// name, tenant.
	Traces  map[string]string
	HTTP    *http.Client
	Kube    Kube
	Resolve func(context.Context) (*correlate.Resolver, error)

	mu   sync.Mutex
	args map[string]map[string]string // trace id -> arguments (traces never change)
	// the last search, reused for a minute (a 7-day search is not for every cycle)
	searched time.Time
	found    map[string]Call
}

var _ adapter.Source = (*Adapter)(nil)

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

// Call is one tool call, as the audit log and the traces tell it.
type Call struct {
	At         time.Time
	RequestID  string
	User       string
	Client     string
	Session    string
	Tool       string
	Server     string
	Status     int
	DurationMs int64
	Error      string
	ResultURL  string
	Title      string
	Arguments  map[string]string
	traceID    string
	Traces     []v1alpha1.CallTrace
}

// Outcome is the prototype's: refused, rate-limited, error (gateway), tool-error, ok.
func (c Call) Outcome() string {
	switch {
	case c.Status == 429:
		return "rate-limited"
	case c.Status == 401 || c.Status == 403:
		return "refused"
	case c.Status >= 400:
		return "error"
	case c.Error != "":
		return "tool-error"
	}
	return "ok"
}

var auditLine = regexp.MustCompile(`^\{"audit":"mcp".*\}$`)

type auditEntry struct {
	TS         string `json:"ts"`
	Method     string `json:"method"`
	User       string `json:"user"`
	DeniedUser string `json:"denied_user"`
	Client     string `json:"client"`
	DeniedCli  string `json:"denied_client"`
	Status     *int   `json:"status"`
	Tool       string `json:"tool"`
	Server     string `json:"server"`
	DurationMs int64  `json:"duration_ms"`
	RequestID  string `json:"request_id"`
}

// ParseAudit reads the gateway's audit lines (tools/call only).
func ParseAudit(lines []string) []Call {
	var out []Call
	for _, l := range lines {
		if !auditLine.MatchString(l) {
			continue
		}
		var e auditEntry
		if json.Unmarshal([]byte(l), &e) != nil || e.Method != "tools/call" {
			continue
		}
		c := Call{RequestID: e.RequestID, User: e.User, Client: e.Client, Tool: e.Tool, Server: e.Server, DurationMs: e.DurationMs}
		if c.User == "" {
			c.User = e.DeniedUser
		}
		if c.Client == "" {
			c.Client = e.DeniedCli
		}
		if e.Status != nil {
			c.Status = *e.Status
		}
		c.At, _ = time.Parse(time.RFC3339Nano, e.TS)
		out = append(out, c)
	}
	return out
}

// SessionID is the short id of the gateway's MCP session (a signed JWT): its jti.
func SessionID(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) == 3 {
		if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "=")); err == nil {
			var claims struct {
				JTI string `json:"jti"`
			}
			if json.Unmarshal(b, &claims) == nil && claims.JTI != "" {
				return claims.JTI[:min(8, len(claims.JTI))]
			}
		}
	}
	return token[:min(8, len(token))]
}

const toolSpans = `{ span.mcp.method.name = "tools/call" && span.http.request_id != nil } | select(` +
	`span.http.request_id, span.mcp.session.id, span.gen_ai.agent.name, span.enduser.id, span.error.type, ` +
	`span.gitlab.result.web_url, span.gitlab.result.title, resource.service.name)`

type searchResult struct {
	Traces []struct {
		TraceID         string    `json:"traceID"`
		RootServiceName string    `json:"rootServiceName"`
		RootTraceName   string    `json:"rootTraceName"`
		StartUnixNano   string    `json:"startTimeUnixNano"`
		DurationMs      int64     `json:"durationMs"`
		SpanSet         *spanSet  `json:"spanSet"`
		SpanSets        []spanSet `json:"spanSets"`
	} `json:"traces"`
}

type spanSet struct {
	Spans []struct {
		SpanID     string `json:"spanID"`
		Attributes []attr `json:"attributes"`
	} `json:"spans"`
}

type attr struct {
	Key   string         `json:"key"`
	Value map[string]any `json:"value"`
}

func attrs(as []attr) map[string]string {
	out := map[string]string{}
	for _, a := range as {
		for _, v := range a.Value {
			out[a.Key] = fmt.Sprint(v)
		}
	}
	return out
}

func (a *Adapter) tempo(ctx context.Context, path string, q url.Values, out any) error {
	tok, err := a.Kube.Token()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.TempoURL, "/")+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	hc := a.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("tempo %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// traces merges the Tempo spans of the window into calls, by request id: the gateway's span gives
// the session, the tool server's (a GitLab tool) the agent, the user and what it made.
func (a *Adapter) traces(ctx context.Context, now time.Time) (map[string]*Call, error) {
	var res searchResult
	q := url.Values{"q": {toolSpans}, "start": {fmt.Sprint(now.Add(-Window).Unix())}, "end": {fmt.Sprint(now.Unix())},
		"limit": {"1000"}, "spss": {"5"}}
	if err := a.tempo(ctx, "/api/search", q, &res); err != nil {
		return nil, err
	}
	out := map[string]*Call{}
	for _, t := range res.Traces {
		sets := t.SpanSets
		if t.SpanSet != nil {
			sets = append(sets, *t.SpanSet)
		}
		for _, ss := range sets {
			for _, sp := range ss.Spans {
				at := attrs(sp.Attributes)
				rid := at["http.request_id"]
				if rid == "" {
					continue
				}
				c := out[rid]
				if c == nil {
					c = &Call{RequestID: rid, Tool: strings.TrimPrefix(t.RootTraceName, "tools/call "), DurationMs: t.DurationMs}
					var ns int64
					fmt.Sscan(t.StartUnixNano, &ns)
					c.At = time.Unix(0, ns).UTC()
					out[rid] = c
				}
				// the gateway's span carries the MCP session; the tool server's span the rest
				if s := at["mcp.session.id"]; s != "" {
					c.Session = SessionID(s)
					c.Traces = append(c.Traces, v1alpha1.CallTrace{Kind: "gateway", TraceID: t.TraceID, SpanID: sp.SpanID})
				} else {
					c.traceID = t.TraceID
					c.Server = at["service.name"]
					c.Traces = append([]v1alpha1.CallTrace{{Kind: "tool", TraceID: t.TraceID, SpanID: sp.SpanID}}, c.Traces...)
				}
				for k, dst := range map[string]*string{"gen_ai.agent.name": &c.Client, "enduser.id": &c.User,
					"error.type": &c.Error, "gitlab.result.web_url": &c.ResultURL, "gitlab.result.title": &c.Title} {
					if v := at[k]; v != "" {
						*dst = v
					}
				}
			}
		}
	}
	return out, nil
}

// arguments are the call's arguments the tool server recorded on its span (cached: traces never change).
func (a *Adapter) arguments(ctx context.Context, traceID string) map[string]string {
	a.mu.Lock()
	if a.args == nil {
		a.args = map[string]map[string]string{}
	}
	if v, ok := a.args[traceID]; ok {
		a.mu.Unlock()
		return v
	}
	a.mu.Unlock()
	var tr struct {
		Batches []struct {
			ScopeSpans []struct {
				Spans []struct {
					Attributes []attr `json:"attributes"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"batches"`
	}
	out := map[string]string{}
	if err := a.tempo(ctx, "/api/traces/"+traceID, url.Values{}, &tr); err != nil {
		return out // not cached: tried again next time
	}
	for _, b := range tr.Batches {
		for _, ss := range b.ScopeSpans {
			for _, sp := range ss.Spans {
				for k, v := range attrs(sp.Attributes) {
					if name, ok := strings.CutPrefix(k, "gen_ai.tool.call.arguments."); ok {
						out[name] = v
					}
				}
			}
		}
	}
	a.mu.Lock()
	a.args[traceID] = out
	a.mu.Unlock()
	return out
}

// projectOf is the GitLab project a call acted on: its result's, else an argument naming one.
func projectOf(c *Call, projects map[string]bool) string {
	if u, err := url.Parse(c.ResultURL); err == nil && c.ResultURL != "" {
		if p, _, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/-/"); ok && projects[strings.ToLower(p)] {
			return strings.ToLower(p)
		}
	}
	keys := make([]string, 0, len(c.Arguments))
	for k := range c.Arguments {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := strings.ToLower(c.Arguments[k])
		if dec, err := url.PathUnescape(v); err == nil {
			v = dec
		}
		if projects[v] {
			return v
		}
	}
	return ""
}

func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	res, err := a.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	apps := map[string][]correlate.AppRef{} // gitlab project -> apps
	for _, app := range res.Apps() {
		if app.GitlabPath != "" {
			apps[strings.ToLower(app.GitlabPath)] = append(apps[strings.ToLower(app.GitlabPath)], app)
		}
	}
	if len(apps) == 0 {
		return nil, nil
	}
	projects := map[string]bool{}
	for p := range apps {
		projects[p] = true
	}
	now := time.Now()
	if now.Sub(a.searched) > time.Minute {
		found, err := a.traces(ctx, now)
		if err != nil {
			return nil, err
		}
		a.found, a.searched = map[string]Call{}, now
		for k, v := range found {
			a.found[k] = *v
		}
	}
	calls := map[string]*Call{}
	for k, v := range a.found {
		c := v
		calls[k] = &c
	}
	// the audit log has every call (refusals too) for as long as the gateway pod lives
	if a.GatewaySelector != "" && a.Kube.PodLogs != nil {
		lines, err := a.Kube.PodLogs(ctx, a.GatewayNamespace, a.GatewaySelector, Window)
		if err != nil {
			return nil, err
		}
		for _, au := range ParseAudit(lines) {
			c := calls[au.RequestID]
			if c == nil {
				cc := au
				calls[au.RequestID] = &cc
				continue
			}
			c.At, c.Status, c.DurationMs, c.Server = au.At, au.Status, au.DurationMs, au.Server
			if au.User != "" {
				c.User = au.User
			}
			if au.Client != "" {
				c.Client = au.Client
			}
			if au.Tool != "" {
				c.Tool = au.Tool
			}
		}
	}
	runs := map[string]*v1alpha1.AgentRun{}
	for _, c := range calls {
		if c.traceID != "" {
			c.Arguments = a.arguments(ctx, c.traceID)
		}
		p := projectOf(c, projects)
		if p == "" {
			continue
		}
		for _, app := range apps[p] {
			key := app.Namespace + "/" + app.Name + "/" + c.Session
			r := runs[key]
			if r == nil {
				r = &v1alpha1.AgentRun{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentRun"},
					ObjectMeta: metav1.ObjectMeta{Name: app.Name + "-agent-" + kube.Slug(firstNonEmpty(c.Session, "nosession")),
						Namespace: app.Namespace, Labels: map[string]string{v1alpha1.LabelApp: app.Name}},
					Spec: v1alpha1.AgentRunSpec{Agent: firstNonEmpty(c.Client, "agent")}}
				r.Status.Identifiers = map[string]string{"sessionId": c.Session, "user": c.User}
				for k, v := range a.Traces { // where the views link traces to (console Observe -> Traces)
					r.Status.Identifiers["traces."+k] = v
				}
				r.Status.State = v1alpha1.Succeeded
				runs[key] = r
			}
			r.Status.Calls = append(r.Status.Calls, v1alpha1.ToolCall{At: metav1.NewTime(c.At), Server: c.Server, Tool: c.Tool,
				Target: c.Title, Outcome: c.Outcome(), DurationMs: c.DurationMs, URL: c.ResultURL, ResultTitle: c.Title,
				RequestID: c.RequestID, Status: int32(c.Status), Arguments: c.Arguments, Error: c.Error, Traces: c.Traces})
		}
	}
	out := make([]client.Object, 0, len(runs))
	for _, r := range runs {
		sort.Slice(r.Status.Calls, func(i, j int) bool { return r.Status.Calls[i].At.Before(&r.Status.Calls[j].At) })
		if n := len(r.Status.Calls); n > 0 {
			r.Status.StartedAt, r.Status.FinishedAt = &r.Status.Calls[0].At, &r.Status.Calls[n-1].At
		}
		out = append(out, r)
	}
	return out, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
