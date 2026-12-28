package api

// The Release Dashboard views (Release Dashboard, Traceability chain, CVE Remediation, SBOM) read the
// JSON shapes in console/src/components/dashboard/types.ts. This file builds those shapes from
// EagleEye objects.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

// An app is keyed app~namespace: the same app can be enrolled in several namespaces.
func appKey(ns, app string) string { return app + "~" + ns }

func splitKey(key string) (ns, app string) {
	app, ns, _ = strings.Cut(key, "~")
	return ns, app
}

func ts(t *metav1.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func tsv(t metav1.Time) string { return ts(&t) }

func linkOf(links []v1alpha1.Link, kind string) string {
	for _, l := range links {
		if l.Kind == kind {
			return l.URL
		}
	}
	return ""
}

func lastSegment(u string) string {
	u = strings.TrimRight(u, "/")
	return u[strings.LastIndex(u, "/")+1:]
}

// envNamespace is where the environment runs, from its console project link.
func envNamespace(d *v1alpha1.Deployment) string {
	if u := linkOf(d.Status.Links, "consoleProject"); u != "" {
		return lastSegment(u)
	}
	return d.Namespace
}

// actorOf maps an actor to the views' badge; an agent acts for the flow's conductor.
func actorOf(a v1alpha1.Actor, session, conductor string) dActor {
	switch a.Kind {
	case "person":
		return dActor{Kind: "user", Who: a.Who}
	case "agent":
		return dActor{Kind: "agent", Who: conductor, Client: a.Who, Session: session}
	}
	return dActor{Kind: "platform", Who: a.Who}
}

// ---------------------------------------------------------------- shapes (types.ts)

type dEnvRef struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type dAppSummary struct {
	Name          string    `json:"name"`
	DisplayName   string    `json:"displayName"`
	GitlabProject string    `json:"gitlabProject,omitempty"`
	Promotion     *string   `json:"promotion"`
	Environments  []dEnvRef `json:"environments"`
}

type dCommit struct {
	Short  string `json:"short"`
	SHA    string `json:"sha"`
	Title  string `json:"title"`
	Author string `json:"author"`
	At     string `json:"at"`
	URL    string `json:"url"`
}

type dIssue struct {
	IID   string `json:"iid"`
	Title string `json:"title"`
	URL   string `json:"url"`
	State string `json:"state"`
}

type dMR struct {
	IID      string   `json:"iid"`
	Title    string   `json:"title"`
	URL      string   `json:"url"`
	Author   string   `json:"author"`
	Labels   []string `json:"labels"`
	MergedAt string   `json:"mergedAt,omitempty"`
	MergedBy string   `json:"mergedBy,omitempty"`
	Issues   []dIssue `json:"issues"`
}

type dImage struct {
	Component string `json:"component"`
	Namespace string `json:"namespace"`
	// Repository is the image's repository path in its registry (its reference without host and tag).
	Repository  string  `json:"repository,omitempty"`
	Tag         *string `json:"tag"`
	Digest      string  `json:"digest"`
	Signed      bool    `json:"signed"`
	Attestation any     `json:"attestation"`
}

type dRun struct {
	Name     string `json:"name"`
	Pipeline string `json:"pipeline,omitempty"`
	Status   string `json:"status,omitempty"`
	Start    string `json:"start,omitempty"`
	End      string `json:"end,omitempty"`
	URL      string `json:"url"`
	Tests    string `json:"tests,omitempty"`
	// TestsURL is where the tests ran (the step's logs), when they reported TEST_OUTPUT.
	TestsURL string   `json:"testsUrl,omitempty"`
	Images   []dImage `json:"images"`
}

type dDeployment struct {
	ID            int       `json:"id"`
	SHA           string    `json:"sha"`
	Short         string    `json:"short"`
	At            string    `json:"at"`
	By            string    `json:"by,omitempty"`
	Commits       []dCommit `json:"commits"`
	MergeRequests []dMR     `json:"mergeRequests"`
	Build         *dRun     `json:"build"`
	Deploy        *dRun     `json:"deploy"`
	Promotion     any       `json:"promotion"`
	Release       any       `json:"release"`
}

type dComponent struct {
	Name        string `json:"name"`
	Image       string `json:"image"`
	Digest      string `json:"digest,omitempty"`
	Ready       int    `json:"ready"`
	Desired     int    `json:"desired"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
	Signed      *bool  `json:"signed"`
	Attestation any    `json:"attestation"`
	// Namespace is the EagleEye tenant namespace (where the Deployment CR lives).
	// The console uses it to route attestation viewer requests through the right
	// tenant's viewer proxy, alongside Repository.
	Namespace string `json:"namespace,omitempty"`
	// Repository is the image's path in its registry (reference without host and tag),
	// e.g. "oci/benefits-mgmt-app". Together with Namespace and Digest, the console
	// can link the shield icon to the attestation viewer detail page.
	Repository string `json:"repository,omitempty"`
}

type dCurrent struct {
	Revision   string       `json:"revision,omitempty"`
	Short      string       `json:"short,omitempty"`
	Title      string       `json:"title,omitempty"`
	DeployedAt string       `json:"deployedAt,omitempty"`
	Components []dComponent `json:"components"`
}

type dEvent struct {
	At      string `json:"at"`
	Source  string `json:"source"`
	Type    string `json:"type,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Object  string `json:"object,omitempty"`
	Message string `json:"message"`
}

type dArgo struct {
	Sync     string `json:"sync,omitempty"`
	Health   string `json:"health,omitempty"`
	Revision string `json:"revision,omitempty"`
}

type dEnvironment struct {
	Name        string        `json:"name"`
	Namespace   string        `json:"namespace"`
	URL         string        `json:"url,omitempty"`
	Current     *dCurrent     `json:"current"`
	Deployments []dDeployment `json:"deployments"`
	Events      []dEvent      `json:"events"`
	Argo        *dArgo        `json:"argo,omitempty"`
	Gates       []dGate       `json:"gates,omitempty"`
	Pending     *dPending     `json:"pending"`
	Errors      []string      `json:"errors"`
}

type dCallResult struct {
	WebURL string `json:"web_url,omitempty"`
	Title  string `json:"title,omitempty"`
}

type dCallTrace struct {
	Kind    string `json:"kind"`
	TraceID string `json:"traceId"`
	SpanID  string `json:"spanId,omitempty"`
}

type dTraces struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Tenant    string `json:"tenant"`
}

type dAgentCall struct {
	At         string            `json:"at"`
	User       string            `json:"user,omitempty"`
	Client     string            `json:"client,omitempty"`
	Session    string            `json:"session,omitempty"`
	Allowed    bool              `json:"allowed"`
	Status     int               `json:"status,omitempty"`
	Tool       string            `json:"tool,omitempty"`
	Server     string            `json:"server,omitempty"`
	DurationMs int64             `json:"durationMs,omitempty"`
	RequestID  string            `json:"requestId,omitempty"`
	Outcome    string            `json:"outcome,omitempty"`
	Result     *dCallResult      `json:"result,omitempty"`
	Arguments  map[string]string `json:"arguments,omitempty"`
	Error      string            `json:"error,omitempty"`
	Traces     []dCallTrace      `json:"traces,omitempty"`
}

type dCompare struct {
	From  string    `json:"from"`
	To    string    `json:"to"`
	Ahead []dCommit `json:"ahead"`
}

type dAppView struct {
	App           string         `json:"app"`
	DisplayName   string         `json:"displayName"`
	GitlabProject string         `json:"gitlabProject"`
	GitlabURL     string         `json:"gitlabUrl"`
	GeneratedAt   string         `json:"generatedAt"`
	Environments  []dEnvironment `json:"environments"`
	Compare       []dCompare     `json:"compare"`
	AgentActivity []dAgentCall   `json:"agentActivity"`
	// AgentRuns are the agent's runs on the app's code (its flow runs naming the app's project),
	// newest first, with where each is seen (its sandbox, its traces)
	AgentRuns       []dAgentRun       `json:"agentRuns"`
	Traces          *dTraces          `json:"traces,omitempty"`
	Promotion       *dPromotionMeta   `json:"promotion,omitempty"`
	ReleaseIdentity *dReleaseIdentity `json:"releaseIdentity,omitempty"`
	Errors          []string          `json:"errors"`
}

// ---------------------------------------------------------------- apps

func (ix *index) displayNames() map[string]string {
	count := map[string]int{}
	for _, a := range all[*v1alpha1.App](ix, "App") {
		count[a.Name]++
	}
	out := map[string]string{}
	for _, a := range all[*v1alpha1.App](ix, "App") {
		name := a.Name
		if count[a.Name] > 1 {
			name = a.Name + " · " + a.Namespace
		}
		out[appKey(a.Namespace, a.Name)] = name
	}
	return out
}

func (ix *index) deploymentsOf(ns, app string) []*v1alpha1.Deployment {
	var out []*v1alpha1.Deployment
	for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
		if d.Namespace == ns && d.Spec.App == app {
			out = append(out, d)
		}
	}
	order := ix.envOrder(ns, app)
	slices.SortFunc(out, func(a, b *v1alpha1.Deployment) int { return order(a.Spec.Environment, b.Spec.Environment) })
	return out
}

func DashboardApps(ctx context.Context, c client.Reader) ([]dAppSummary, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	names := ix.displayNames()
	out := []dAppSummary{}
	for _, a := range all[*v1alpha1.App](ix, "App") {
		s := dAppSummary{Name: appKey(a.Namespace, a.Name), DisplayName: names[appKey(a.Namespace, a.Name)],
			GitlabProject: a.Spec.GitlabPath, Environments: []dEnvRef{}}
		if m := ix.promotionMeta(a); m != nil {
			s.Promotion = &m.Type
		}
		for _, d := range ix.deploymentsOf(a.Namespace, a.Name) {
			s.Environments = append(s.Environments, dEnvRef{Name: d.Spec.Environment, Namespace: envNamespace(d)})
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b dAppSummary) int { return strings.Compare(a.DisplayName, b.DisplayName) })
	return out, nil
}

func (ix *index) appOf(key string) (*v1alpha1.App, error) {
	ns, name := splitKey(key)
	a, ok := get[*v1alpha1.App](ix, ns, "App/"+name)
	if !ok {
		return nil, notFound("apps", key)
	}
	return a, nil
}

// ticketOfChange is the child incident of the AppRun that made the change: the work item behind it.
// flowRun is what a flow run says about a change it made: the agent that made it, the ticket the
// run opened for it, and the conductor that ran it.
type flowRun struct {
	agent     *dActor
	ticket    *v1alpha1.WorkItem
	conductor string
}

// flowRunOfChange finds the flow run whose change step made merge request iid of project (a record
// of role change with ids project and mr), and reads that target's ticket (id incident or issue).
func (ix *index) flowRunOfChange(project, iid string) *flowRun {
	if project == "" || iid == "" {
		return nil
	}
	steps := all[*v1alpha1.StepRun](ix, "StepRun")
	for _, s := range steps {
		for _, rec := range s.Status.Records {
			if rec.Role != "change" || rec.IDs["mr"] != iid || !strings.EqualFold(rec.IDs["project"], project) {
				continue
			}
			fr := &flowRun{conductor: toolName(s)}
			if rec.Actor != nil && rec.Actor.Kind == "agent" {
				fr.agent = &dActor{Kind: "agent", Who: rec.Actor.Who, Client: rec.Actor.Who, Session: short(rec.IDs["agent-session"], 12)}
			}
			// the same target's steps (same run, same item) hold its ticket
			for _, o := range steps {
				if o.Namespace != s.Namespace || o.Spec.Run != s.Spec.Run || o.Spec.Inputs["item"] != s.Spec.Inputs["item"] {
					continue
				}
				for _, k := range []string{"incident", "issue"} {
					if n := o.Status.IDs[k]; n != "" && fr.ticket == nil {
						for _, w := range all[*v1alpha1.WorkItem](ix, "WorkItem") {
							if w.Namespace == o.Namespace && w.Status.Number == n {
								fr.ticket = w
							}
						}
					}
				}
			}
			return fr
		}
	}
	return nil
}

func (ix *index) ticketOfChange(ns, change string) *v1alpha1.WorkItem {
	for _, ar := range all[*v1alpha1.AppRun](ix, "AppRun") {
		if ar.Namespace == ns && ar.Status.Change == change {
			if wi, ok := get[*v1alpha1.WorkItem](ix, ns, "WorkItem/"+ar.Status.Ticket); ok {
				return wi
			}
		}
	}
	if ch, ok := get[*v1alpha1.Change](ix, ns, "Change/"+change); ok {
		return ix.joinedTicket(ch) // a campaign's ticket for the app (a publication's child incident)
	}
	return nil
}

func commitOf(cm v1alpha1.Commit) dCommit {
	return dCommit{Short: short(cm.SHA, 8), SHA: cm.SHA, Title: cm.Title, Author: cm.Actor.Who, At: tsv(cm.At), URL: cm.URL}
}

func (ix *index) mrOf(ch *v1alpha1.Change) dMR {
	m := dMR{
		IID: ch.Status.Identifiers["iid"], Title: ch.Status.Title, URL: linkOf(ch.Status.Links, "mr"),
		Labels: []string{}, Issues: []dIssue{},
	}
	if len(ch.Status.Commits) > 0 {
		m.Author = ch.Status.Commits[0].Actor.Who
	}
	if mg := ch.Status.Merge; mg != nil {
		m.MergedAt, m.MergedBy = ts(mg.At), mg.Actor
	}
	// the issues it closes (GitLab reader), else the ticket of the run that made it
	for _, wi := range ix.issuesOf(ch) {
		m.Issues = append(m.Issues, dIssue{IID: strings.TrimPrefix(wi.Status.Number, "#"), Title: wi.Status.Title,
			URL: linkOf(wi.Status.Links, "issue"), State: strings.ToLower(wi.Status.TicketState)})
	}
	if wi := ix.ticketOfChange(ch.Namespace, ch.Name); wi != nil && len(m.Issues) == 0 {
		m.Issues = append(m.Issues, dIssue{IID: wi.Status.Number, Title: wi.Status.Title,
			URL: linkOf(wi.Status.Links, "incident"), State: strings.ToLower(wi.Status.TicketState)})
	}
	return m
}

// buildStep is the chain's Build step: done once the build succeeded, current while it runs or
// when it failed.
func buildStep(b *v1alpha1.Build) dStep {
	switch b.Status.BuildState {
	case "Succeeded":
		return dStep{Key: "build", State: "done"}
	case "Failed":
		return dStep{Key: "build", State: "current", Failed: &dStepFailed{What: "the build failed", URL: linkOf(b.Status.Links, "pipelineRun")}}
	}
	return dStep{Key: "build", State: "current", Doing: "building and signing the images"}
}

// repositoryOf is an image reference's repository path: "host:5000/oci/app:tag@sha256:..." ->
// "oci/app" (the first component is a host when it has a dot or a port, or is localhost).
func repositoryOf(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	if host, rest, ok := strings.Cut(ref, "/"); ok && (strings.ContainsAny(host, ".:") || host == "localhost") {
		ref = rest
	}
	return ref
}

func runOfBuild(b *v1alpha1.Build) *dRun {
	r := &dRun{
		Name: lastSegment(linkOf(b.Status.Links, "pipelineRun")), Pipeline: b.Status.Identifiers["statusName"],
		Status: b.Status.BuildState, Start: ts(b.Status.StartedAt), End: ts(b.Status.FinishedAt),
		URL: linkOf(b.Status.Links, "pipelineRun"), Images: []dImage{}, Tests: b.Status.Identifiers["tests"],
	}
	for _, img := range b.Status.Images {
		r.Images = append(r.Images, dImage{Component: img.Name, Namespace: b.Namespace, Repository: repositoryOf(img.Ref),
			Digest: img.Digest, Signed: img.Signed != nil && *img.Signed})
	}
	return r
}

func (ix *index) environment(d *v1alpha1.Deployment, gitlabURL string) dEnvironment {
	e := dEnvironment{
		Name: d.Spec.Environment, Namespace: envNamespace(d), URL: linkOf(d.Status.Links, "route"),
		Deployments: []dDeployment{}, Events: []dEvent{}, Errors: []string{},
		Argo: &dArgo{Sync: d.Status.Sync, Health: d.Status.Health, Revision: d.Status.Identifiers["revision"]},
	}
	cur := &dCurrent{Components: []dComponent{}}
	if len(d.Status.History) > 0 {
		h := d.Status.History[0]
		cur.Revision, cur.Short, cur.Title, cur.DeployedAt = h.Revision, short(h.Revision, 8), h.Title, tsv(h.At)
	}
	if img := d.Status.Image; img != nil {
		ready := 0
		if d.Status.Health == "Healthy" {
			ready = 1
		}
		// Namespace and Repository let the console link the shield icon to the
		// attestation viewer detail page for this image (same fields as dImage).
		cur.Components = append(cur.Components, dComponent{
			Name: img.Name, Image: img.Ref, Digest: img.Digest, Ready: ready, Desired: 1,
			Namespace: d.Namespace, Repository: repositoryOf(img.Ref),
			UpdatedAt: cur.DeployedAt, Signed: img.Signed,
		})
	}
	e.Current = cur
	for i, h := range d.Status.History {
		dep := dDeployment{
			ID: len(d.Status.History) - i, SHA: h.Revision, Short: short(h.Revision, 8), At: tsv(h.At), By: "Argo CD",
			Commits: []dCommit{}, MergeRequests: []dMR{},
		}
		if ch, ok := get[*v1alpha1.Change](ix, d.Namespace, "Change/"+h.Change); ok {
			for _, cm := range ch.Status.Commits {
				dep.Commits = append(dep.Commits, commitOf(cm))
			}
			if mc := ch.Status.MergeCommit; mc != nil {
				dep.Commits = append(dep.Commits, commitOf(*mc))
			}
			dep.MergeRequests = append(dep.MergeRequests, ix.mrOf(ch))
		} else {
			// No change on record: the deployed commit is all we know.
			c := dCommit{Short: short(h.Revision, 8), SHA: h.Revision, Title: h.Title, Author: "-", At: tsv(h.At)}
			if gitlabURL != "" {
				c.URL = gitlabURL + "/-/commit/" + h.Revision
			}
			dep.Commits = append(dep.Commits, c)
		}
		if b, ok := get[*v1alpha1.Build](ix, d.Namespace, "Build/"+h.Build); ok {
			dep.Build = ix.withTests(runOfBuild(b), d.Namespace, "build", b.Status.Identifiers["commitSha"], "", "")
		}
		if h.Promotion != "" {
			if pv := ix.promoView(d.Namespace, h.Promotion); pv != nil {
				dep.Deploy = ix.withTests(ix.verifyOf(d.Namespace, pv.Hydrated), d.Namespace, "environment", pv.Hydrated, d.Spec.Environment, "") // the verification of what Argo CD deployed
				dep.Promotion = pv
				dep.By = pv.MergedBy
				if i == 0 { // the gates the running release went through
					e.Gates = pv.Gates
				}
			}
		}
		e.Deployments = append(e.Deployments, dep)
	}
	e.Pending = ix.pending(d.Namespace, d.Spec.App, d.Spec.Environment)
	for _, ev := range d.Status.Events {
		e.Events = append(e.Events, dEvent{At: tsv(ev.At), Source: ev.Source, Type: ev.Type, Reason: ev.Reason,
			Object: ev.Object, Message: ev.Message})
	}
	return e
}

var serverName = map[string]string{"gitlab": "GitLab MCP", "oc": "OpenShift (oc)", "tpa": "TPA", "skill": "OpenCode skill"}

// agentActivity lists the tool calls of the app's agent runs, newest first.
func (ix *index) agentActivity(ns, app string) []dAgentCall {
	out := []dAgentCall{}
	for _, a := range all[*v1alpha1.AgentRun](ix, "AgentRun") {
		agentApp, run := ix.agentApp(a)
		if a.Namespace != ns || agentApp != app {
			continue
		}
		_, conductor := ix.conductor(ns, run)
		session := a.Status.Identifiers["sessionId"]
		if run == "" { // calls through an MCP gateway: as its audit log and traces tell them
			for _, c := range a.Status.Calls {
				out = append(out, gatewayCall(a, c))
			}
			continue
		}
		for i, c := range a.Status.Calls {
			call := dAgentCall{
				At: tsv(c.At), User: conductor, Client: "OpenCode " + a.Spec.Agent, Session: short(session, 12),
				Allowed: c.Outcome != "refused", Status: 200, Tool: c.Tool, Server: serverName[c.Server],
				DurationMs: c.DurationMs, RequestID: fmt.Sprintf("%s-%d", session, i+1), Outcome: "ok",
				Arguments: map[string]string{"target": c.Target},
			}
			if call.Server == "" {
				call.Server = c.Server
			}
			switch c.Outcome {
			case "error":
				call.Outcome, call.Status = "tool-error", 500
			case "refused":
				call.Outcome, call.Status = "refused", 403
			}
			if c.URL != "" {
				call.Result = &dCallResult{WebURL: c.URL, Title: c.Target}
			}
			out = append(out, call)
		}
	}
	slices.SortFunc(out, func(a, b dAgentCall) int { return -strings.Compare(a.At, b.At) })
	return out
}

// gatewayCall is one call of an agent read from an MCP gateway (internal/adapter/mcp).
func gatewayCall(a *v1alpha1.AgentRun, c v1alpha1.ToolCall) dAgentCall {
	call := dAgentCall{At: tsv(c.At), User: a.Status.Identifiers["user"], Client: a.Spec.Agent,
		Session: a.Status.Identifiers["sessionId"], Allowed: c.Outcome != "refused" && c.Outcome != "rate-limited",
		Status: int(c.Status), Tool: c.Tool, Server: c.Server, DurationMs: c.DurationMs, RequestID: c.RequestID,
		Outcome: c.Outcome, Arguments: c.Arguments, Error: c.Error}
	if c.URL != "" || c.ResultTitle != "" {
		call.Result = &dCallResult{WebURL: c.URL, Title: c.ResultTitle}
	}
	for _, t := range c.Traces {
		call.Traces = append(call.Traces, dCallTrace{Kind: t.Kind, TraceID: t.TraceID, SpanID: t.SpanID})
	}
	return call
}

// tracesOf is the tracing instance the app's agent calls were read from (console Observe -> Traces).
func (ix *index) tracesOf(ns, app string) *dTraces {
	for _, a := range all[*v1alpha1.AgentRun](ix, "AgentRun") {
		if a.Namespace == ns && a.Labels[v1alpha1.LabelApp] == app && a.Status.Identifiers["traces.name"] != "" {
			return &dTraces{Namespace: a.Status.Identifiers["traces.namespace"], Name: a.Status.Identifiers["traces.name"],
				Tenant: a.Status.Identifiers["traces.tenant"]}
		}
	}
	return nil
}

// createdBy is the agent call that created url (an issue, a merge request), if an agent did.
func (ix *index) createdBy(ns, url string) (dActor, bool) {
	if url == "" {
		return dActor{}, false
	}
	for _, a := range all[*v1alpha1.AgentRun](ix, "AgentRun") {
		if a.Namespace != ns {
			continue
		}
		for _, c := range a.Status.Calls {
			// GitLab answers new issues as work items: the same issue under another path
			if strings.Replace(c.URL, "/-/work_items/", "/-/issues/", 1) == strings.Replace(url, "/-/work_items/", "/-/issues/", 1) &&
				c.Outcome == "ok" && strings.Contains(c.Tool, "create") {
				act := dActor{Kind: "agent", Who: a.Status.Identifiers["user"], Client: a.Spec.Agent,
					Session: a.Status.Identifiers["sessionId"]}
				for _, t := range c.Traces {
					act.Traces = append(act.Traces, dCallTrace{Kind: t.Kind, TraceID: t.TraceID, SpanID: t.SpanID})
				}
				return act, true
			}
		}
	}
	return dActor{}, false
}

// agentApp returns the app and the run an agent run worked for.
func (ix *index) agentApp(a *v1alpha1.AgentRun) (app, run string) {
	if app := a.Labels[v1alpha1.LabelApp]; app != "" { // read from the agent's gateway, by project
		return app, ""
	}
	ref := "AgentRun/" + a.Name
	for _, ar := range all[*v1alpha1.AppRun](ix, "AppRun") {
		if ar.Namespace != a.Namespace {
			continue
		}
		for _, st := range ar.Status.Steps {
			if st.Ref == ref {
				return ar.Spec.App, ar.Spec.Run
			}
		}
	}
	return "", ""
}

func DashboardApp(ctx context.Context, c client.Reader, key string) (*dAppView, error) {
	ns, _ := splitKey(key)
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	a, err := ix.appOf(key)
	if err != nil {
		return nil, err
	}
	gitlabURL := ix.projectURL(a)
	v := &dAppView{
		App: key, DisplayName: a.Name, GitlabProject: a.Spec.GitlabPath, GitlabURL: gitlabURL,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339), Environments: []dEnvironment{}, Compare: []dCompare{},
		AgentActivity: ix.agentActivity(a.Namespace, a.Name), Traces: ix.tracesOf(a.Namespace, a.Name), Errors: []string{},
		AgentRuns: ix.agentRuns(a),
	}
	deps := ix.deploymentsOf(a.Namespace, a.Name)
	for _, d := range deps {
		v.Environments = append(v.Environments, ix.environment(d, gitlabURL))
	}
	v.Compare = ix.compare(a, v.Environments)
	v.Promotion = ix.promotionMeta(a)
	v.ReleaseIdentity = ix.releaseIdentity(a, deps)
	return v, nil
}

// ---------------------------------------------------------------- traceability chain

type dActor struct {
	Kind    string       `json:"kind"`
	Who     string       `json:"who,omitempty"`
	Client  string       `json:"client,omitempty"`
	Session string       `json:"session,omitempty"`
	Traces  []dCallTrace `json:"traces,omitempty"`
}

type dChainIssue struct {
	dIssue
	Author    string `json:"author,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	Actor     dActor `json:"actor"`
}

type dChainCommit struct {
	dCommit
	Assisted bool `json:"assisted"`
}

type dChainMR struct {
	dMR
	CreatedAt string `json:"createdAt,omitempty"`
	Actor     dActor `json:"actor"`
}

type dMain struct {
	dCommit
	MergedBy string `json:"mergedBy,omitempty"`
	Actor    dActor `json:"actor"`
}

type dGate struct {
	Key         string `json:"key"`
	Phase       string `json:"phase"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
	// Links: more about the check (what it checked, the policy it applied...), by title
	Links []dLink `json:"links,omitempty"`
}

type dPromotion struct {
	// RepoURL: a promotion made by a commit to a deployment repo (its commits), not a promotion MR
	RepoURL    string  `json:"repoUrl,omitempty"`
	Repo       string  `json:"repo,omitempty"`
	Env        string  `json:"env"`
	State      string  `json:"state"`
	MR         any     `json:"mr"`
	Gates      []dGate `json:"gates"`
	WaitingFor string  `json:"waitingFor,omitempty"`
	Actor      dActor  `json:"actor"`
}

type dChainDeployment struct {
	Env             string `json:"env"`
	Namespace       string `json:"namespace"`
	At              string `json:"at,omitempty"`
	Verify          *dRun  `json:"verify"`
	ArgoURL         string `json:"argoUrl,omitempty"`
	EnvironmentsURL string `json:"environmentsUrl,omitempty"`
	// WorkloadURL is the deployed workload in the console, AppURL the running app (its Route)
	WorkloadURL string `json:"workloadUrl,omitempty"`
	Workload    string `json:"workload,omitempty"`
	AppURL      string `json:"appUrl,omitempty"`
}

type dStepAction struct {
	Who  string `json:"who"`
	What string `json:"what"`
	URL  string `json:"url,omitempty"`
}

type dStep struct {
	Key    string       `json:"key"`
	State  string       `json:"state"`
	Doing  string       `json:"doing,omitempty"`
	Action *dStepAction `json:"action,omitempty"`
	Failed *dStepFailed `json:"failed,omitempty"`
}

// dStepFailed: why the current step failed, and where.
type dStepFailed struct {
	What string `json:"what"`
	URL  string `json:"url,omitempty"`
}

type dStatus struct {
	Label string `json:"label"`
	Text  string `json:"text"`
}

type dSecurity struct {
	CVEs     []string `json:"cves"`
	Campaign string   `json:"campaign,omitempty"`
	Bot      bool     `json:"bot"`
}

type dBranch struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Actor dActor `json:"actor"`
}

type dChain struct {
	SHA          string             `json:"sha"`
	Short        string             `json:"short"`
	GitlabURL    string             `json:"gitlabUrl"`
	Issues       []dChainIssue      `json:"issues"`
	Branch       *dBranch           `json:"branch"`
	Commits      []dChainCommit     `json:"commits"`
	MergeRequest *dChainMR          `json:"mergeRequest"`
	Check        *dRun              `json:"check"`
	Main         dMain              `json:"main"`
	Build        *dRun              `json:"build"`
	Identity     any                `json:"identity"`
	Promotions   []dPromotion       `json:"promotions"`
	Deployments  []dChainDeployment `json:"deployments"`
	Release      any                `json:"release"`
	Change       string             `json:"change"`
	Security     *dSecurity         `json:"security,omitempty"`
	SupersededBy any                `json:"supersededBy"`
	Steps        []dStep            `json:"steps"`
	Status       dStatus            `json:"status"`
	// Adapt is the change's red path (its checks failed and an agent fixed it), when it took one.
	Adapt *dAdapt `json:"adapt,omitempty"`
}

type dChainRelease struct {
	SHA    string   `json:"sha"`
	Short  string   `json:"short"`
	Title  string   `json:"title,omitempty"`
	Author string   `json:"author,omitempty"`
	At     string   `json:"at,omitempty"`
	Envs   []string `json:"envs"`
	State  string   `json:"state"`
}

type dChainView struct {
	App         string          `json:"app"`
	DisplayName string          `json:"displayName,omitempty"`
	Releases    []dChainRelease `json:"releases"`
	Chain       *dChain         `json:"chain"`
	Traces      any             `json:"traces"`
}

// intoDefault: the change goes to the project's default branch (a release), not to an
// environment branch (a promotion).
func intoDefault(ch *v1alpha1.Change) bool {
	d := ch.Status.Identifiers["defaultBranch"]
	return d == "" || ch.Status.TargetBranch == d
}

// withTests fills a run's test line from the TestRuns of its scope (the build of a commit, an
// environment's verification, a change's checks): counts, and a link to where they ran.
func (ix *index) withTests(r *dRun, ns, scope, sha, env, change string) *dRun {
	if r == nil {
		return nil
	}
	var runs []*v1alpha1.TestRun
	for _, t := range all[*v1alpha1.TestRun](ix, "TestRun") {
		s := t.Spec
		if t.Namespace == ns && s.Scope == scope && (env == "" || s.Environment == env) && (change == "" || s.Change == change) &&
			(sha == "" || strings.HasPrefix(s.Commit, sha) || strings.HasPrefix(sha, s.Commit)) {
			runs = append(runs, t)
		}
	}
	if len(runs) == 0 {
		return r
	}
	// a change is tested again at each commit: its latest commit's tests are the ones that count
	latest := runs[0]
	for _, t := range runs {
		if t.Status.FinishedAt != nil && (latest.Status.FinishedAt == nil || latest.Status.FinishedAt.Before(t.Status.FinishedAt)) {
			latest = t
		}
	}
	var passed, failed, warned int32
	for _, t := range runs {
		if t.Spec.Commit != latest.Spec.Commit {
			continue
		}
		passed, failed, warned = passed+t.Status.Successes, failed+t.Status.Failures, warned+t.Status.Warnings
		if r.TestsURL == "" {
			r.TestsURL = firstURL(t.Status.Links)
		}
	}
	r.Tests = fmt.Sprintf("%d passed, %d failed", passed, failed)
	if warned > 0 {
		r.Tests += fmt.Sprintf(", %d warnings", warned)
	}
	return r
}

// verifyOf is the verification run of the commit an environment deployed (a check on that commit).
func (ix *index) verifyOf(ns, sha string) *dRun {
	if sha == "" {
		return nil
	}
	for _, chk := range all[*v1alpha1.Check](ix, "Check") {
		if c := chk.Status.Identifiers["sha"]; chk.Namespace == ns && chk.Spec.Kind == "verify" && chk.Spec.Change == "" &&
			c != "" && (strings.HasPrefix(c, sha) || strings.HasPrefix(sha, c)) {
			u := linkOf(chk.Status.Links, "pipelineRun")
			return &dRun{Name: lastSegment(u), Status: string(chk.Status.State), Start: ts(chk.Status.StartedAt),
				End: ts(chk.Status.FinishedAt), URL: u, Images: []dImage{}, Tests: chk.Status.Summary}
		}
	}
	return nil
}

// labelChange links a WorkItem to the Change that closes it (internal/adapter/gitlab).
const labelChange = "eagleeye.io/change"

// release is one thing that went (or is going) to main: a run's change, or a commit deployed
// without one.
type release struct {
	dChainRelease
	change  *v1alpha1.Change
	appRun  *v1alpha1.AppRun
	rollout *v1alpha1.Rollout
	deps    []*v1alpha1.Deployment
}

func (ix *index) releases(a *v1alpha1.App) []release {
	deps := ix.deploymentsOf(a.Namespace, a.Name)
	reached := func(revision string) ([]string, []*v1alpha1.Deployment) {
		var envs []string
		var ds []*v1alpha1.Deployment
		for _, d := range deps {
			for _, h := range d.Status.History {
				if h.Revision != "" && strings.HasPrefix(revision, h.Revision) {
					envs, ds = append(envs, d.Spec.Environment), append(ds, d)
				}
			}
		}
		return envs, ds
	}
	var out []release
	seen := map[string]bool{}
	// a release is a change: one a run made (AppRun), or a merge request read from the app's project
	type made struct {
		ch *v1alpha1.Change
		ar *v1alpha1.AppRun
	}
	var changes []made
	carried := map[string]bool{}
	for _, ar := range all[*v1alpha1.AppRun](ix, "AppRun") {
		if ar.Namespace != a.Namespace || ar.Spec.App != a.Name {
			continue
		}
		if ch, ok := get[*v1alpha1.Change](ix, a.Namespace, "Change/"+ar.Status.Change); ok {
			changes, carried[ch.Name] = append(changes, made{ch, ar}), true
		}
	}
	for _, ch := range all[*v1alpha1.Change](ix, "Change") {
		if ch.Namespace == a.Namespace && ch.Labels[v1alpha1.LabelApp] == a.Name && !carried[ch.Name] &&
			ch.Status.MRState != "closed" && intoDefault(ch) {
			changes = append(changes, made{ch, nil})
		}
	}
	for _, m := range changes {
		ch, ar := m.ch, m.ar
		r := release{change: ch, appRun: ar}
		r.Title, r.State, r.Envs = ch.Status.Title, "in progress", []string{}
		if len(ch.Status.Commits) > 0 {
			r.Author = ch.Status.Commits[0].Actor.Who
		}
		if mc := ch.Status.MergeCommit; mc != nil {
			r.SHA, r.At = mc.SHA, tsv(mc.At)
			r.Envs, r.deps = reached(mc.SHA)
			switch {
			case len(r.Envs) == len(deps) && len(deps) > 0:
				r.State = "released"
			case len(r.Envs) > 0:
				r.State = "in progress"
			default:
				r.State = "building"
			}
		} else {
			r.SHA, r.At = ch.Status.Identifiers["headSha"], ts(ch.Status.StartedAt)
		}
		if r.Envs == nil {
			r.Envs = []string{}
		}
		r.Short = short(r.SHA, 8)
		seen[r.Short] = true
		out = append(out, r)
	}
	for _, d := range deps {
		for i := range d.Status.History {
			h := &d.Status.History[i]
			if h.Change != "" || seen[short(h.Revision, 8)] {
				continue
			}
			// a revision nothing of the app's names (no build, run or image): a deployment repo's
			// commit, not a release of the app
			if h.Build == "" && h.Run == "" && h.Image == nil {
				continue
			}
			seen[short(h.Revision, 8)] = true
			r := release{rollout: h}
			r.SHA, r.Short, r.Title, r.At, r.State = h.Revision, short(h.Revision, 8), h.Title, tsv(h.At), "released"
			r.Envs, r.deps = reached(h.Revision)
			if len(r.Envs) < len(deps) {
				r.State = "in progress"
			}
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b release) int { return -strings.Compare(a.At, b.At) })
	return out
}

func DashboardChain(ctx context.Context, c client.Reader, key, sha string) (*dChainView, error) {
	ns, _ := splitKey(key)
	ix, err := load(ctx, c, ns)
	if err != nil {
		return nil, err
	}
	a, err := ix.appOf(key)
	if err != nil {
		return nil, err
	}
	rels := ix.releases(a)
	v := &dChainView{App: key, DisplayName: a.Name, Releases: []dChainRelease{}}
	if t := ix.tracesOf(a.Namespace, a.Name); t != nil {
		v.Traces = t
	}
	var pick *release
	for i := range rels {
		v.Releases = append(v.Releases, rels[i].dChainRelease)
		if pick == nil && (sha == "" || strings.HasPrefix(rels[i].SHA, sha)) {
			pick = &rels[i]
		}
	}
	if pick != nil {
		v.Chain = ix.chain(a, pick)
	}
	return v, nil
}

func (ix *index) chain(a *v1alpha1.App, r *release) *dChain {
	gitlabURL := ix.projectURL(a)
	c := &dChain{
		SHA: r.SHA, Short: r.Short, GitlabURL: gitlabURL, Promotions: []dPromotion{}, Deployments: []dChainDeployment{},
		Change: "merge-request",
	}
	steps := []dStep{}
	if r.change == nil {
		// Deployed without a run: a direct commit to main.
		c.Change = "direct"
		c.Main = dMain{dCommit: dCommit{Short: r.Short, SHA: r.SHA, Title: r.Title, Author: "", At: r.At,
			URL: gitlabURL + "/-/commit/" + r.SHA}, Actor: dActor{Kind: "user"}}
		steps = append(steps, dStep{Key: "change", State: "done"}, dStep{Key: "main", State: "done"})
		if b, ok := ix.buildOf(a.Namespace, r.SHA); ok {
			c.Build = ix.withTests(runOfBuild(b), a.Namespace, "build", b.Status.Identifiers["commitSha"], "", "")
			steps = append(steps, buildStep(b))
		}
	} else {
		ch, ar := r.change, r.appRun
		session, conductor := "", ""
		// who opened the change: the run's agent, else the merge request's author
		agent := dActor{Kind: "user", Who: ch.Status.Identifiers["author"]}
		if ar != nil {
			if ag, ok := get[*v1alpha1.AgentRun](ix, a.Namespace, stepRef(ar, "Fix")); ok {
				session = short(ag.Status.Identifiers["sessionId"], 12)
			}
			_, conductor = ix.conductor(a.Namespace, ar.Spec.Run)
			agent = dActor{Kind: "agent", Who: conductor, Client: "impact-analyzer", Session: session}
		}
		// an issue or merge request an agent created (through the MCP gateway) is the agent's
		if act, ok := ix.createdBy(a.Namespace, linkOf(ch.Status.Links, "mr")); ok && ar == nil {
			agent = act
		}
		// a flow run whose change this merge request is (a conductor's run: AO): its agent and ticket
		fr := ix.flowRunOfChange(a.Spec.GitlabPath, ch.Status.Identifiers["iid"])
		if fr != nil && fr.agent != nil && ar == nil {
			agent = *fr.agent
		}
		for _, wi := range ix.issuesOf(ch) {
			actor := dActor{Kind: "user", Who: wi.Status.Identifiers["author"]}
			if act, ok := ix.createdBy(a.Namespace, linkOf(wi.Status.Links, "issue")); ok {
				actor = act
			}
			c.Issues = append(c.Issues, dChainIssue{
				dIssue: dIssue{IID: strings.TrimPrefix(wi.Status.Number, "#"), Title: wi.Status.Title, URL: linkOf(wi.Status.Links, "issue"),
					State: strings.ToLower(wi.Status.TicketState)},
				Author: wi.Status.Identifiers["author"], CreatedAt: ts(wi.Status.StartedAt), Actor: actor,
			})
		}
		if fr != nil && fr.ticket != nil && len(c.Issues) == 0 {
			wi := fr.ticket
			c.Issues = append(c.Issues, dChainIssue{
				dIssue: dIssue{IID: wi.Status.Number, Title: wi.Status.Title, URL: linkOf(wi.Status.Links, "incident"),
					State: strings.ToLower(wi.Status.TicketState)},
				Author: fr.conductor, CreatedAt: ts(wi.Status.StartedAt), Actor: dActor{Kind: "platform", Who: fr.conductor},
			})
		}
		if wi := ix.ticketOfChange(a.Namespace, ch.Name); wi != nil && len(c.Issues) == 0 {
			who := conductor
			if who == "" {
				who = wi.Status.Identifiers["createdBy"] // the tool that opened it
			}
			c.Issues = append(c.Issues, dChainIssue{
				dIssue: dIssue{IID: wi.Status.Number, Title: wi.Status.Title, URL: linkOf(wi.Status.Links, "incident"),
					State: strings.ToLower(wi.Status.TicketState)},
				Author: who, CreatedAt: ts(wi.Status.StartedAt),
				Actor: dActor{Kind: "platform", Who: who},
			})
		}
		mrURL := linkOf(ch.Status.Links, "mr")
		c.Branch = &dBranch{Name: ch.Status.SourceBranch, URL: mrURL + "/commits", Actor: agent}
		for _, cm := range ch.Status.Commits {
			c.Commits = append(c.Commits, dChainCommit{dCommit: commitOf(cm), Assisted: cm.Actor.Kind == "agent"})
		}
		mr := &dChainMR{dMR: ix.mrOf(ch), CreatedAt: ts(ch.Status.StartedAt), Actor: agent}
		c.MergeRequest = mr
		var prCheck *v1alpha1.Check
		for _, chk := range all[*v1alpha1.Check](ix, "Check") {
			if chk.Namespace != a.Namespace || chk.Spec.Change != ch.Name {
				continue
			}
			switch chk.Spec.Kind {
			case "prPipeline":
				prCheck = chk
				u := linkOf(chk.Status.Links, "pipelineRun")
				c.Check = &dRun{Name: lastSegment(u), Status: string(chk.Status.State), Start: ts(chk.Status.StartedAt),
					End: ts(chk.Status.FinishedAt), URL: u, Images: []dImage{}, Tests: chk.Status.Summary}
				c.Check = ix.withTests(c.Check, a.Namespace, "change", "", "", ch.Name)
			}
		}
		c.Adapt = ix.adaptOf(a, a.Spec.GitlabPath, mr.IID, prCheck)
		for _, chk := range all[*v1alpha1.Check](ix, "Check") {
			if chk.Namespace == a.Namespace && chk.Spec.Change == ch.Name && chk.Spec.Kind == "verify" && c.Check != nil {
				c.Check.Tests = chk.Status.Summary
			}
		}
		if mc := ch.Status.MergeCommit; mc != nil {
			c.Main = dMain{dCommit: commitOf(*mc), Actor: actorOf(mc.Actor, "", conductor)}
			if ch.Status.Merge != nil {
				c.Main.MergedBy = mergerOf(ch.Status.Merge)
			}
			steps = append(steps, dStep{Key: "change", State: "done"}, dStep{Key: "main", State: "done"})
		} else {
			c.Main = dMain{dCommit: dCommit{Short: "—", Title: "Not merged yet", URL: mrURL}, Actor: dActor{Kind: "user"}}
			change := dStep{Key: "change", State: "current"}
			if g, ok := get[*v1alpha1.Gate](ix, a.Namespace, stepRef(ar, "Approval")); (ok && g.Status.State == v1alpha1.Waiting) ||
				(ar == nil && ch.Status.MRState == "opened") {
				policy := ""
				if ar != nil && ar.Status.Policy != nil {
					policy = " (" + ar.Status.Policy.Approval + ")"
				}
				change.Action = &dStepAction{Who: "a person", What: fmt.Sprintf("merge !%s in GitLab%s", mr.IID, policy), URL: mrURL}
			} else {
				change.Doing = "verifying the merge request"
			}
			steps = append(steps, change, dStep{Key: "main", State: "next"})
		}
		b, ok := get[*v1alpha1.Build](ix, a.Namespace, stepRef(ar, "Build"))
		if !ok && ch.Status.MergeCommit != nil {
			b, ok = ix.buildOf(a.Namespace, ch.Status.MergeCommit.SHA)
		}
		if ok {
			c.Build = ix.withTests(runOfBuild(b), a.Namespace, "build", b.Status.Identifiers["commitSha"], "", "")
			steps = append(steps, buildStep(b))
		} else {
			steps = append(steps, dStep{Key: "build", State: "next"})
		}
		if ar != nil {
			c.Security = &dSecurity{CVEs: ix.cvesOf(ar), Campaign: ar.Spec.Run, Bot: true}
		}
	}
	var waitingStep *dStep
	deps := ix.deploymentsOf(a.Namespace, a.Name)
	// the build promoted the commit (it succeeded): the first environment not running it yet is the
	// one Argo CD is deploying it to
	built := c.Build != nil && c.Build.Status == "Succeeded"
	deploying := ""
	for _, d := range deps {
		if !slices.Contains(r.Envs, d.Spec.Environment) && built && linkOf(d.Status.Links, "deployRepo") != "" {
			deploying = d.Spec.Environment
			break
		}
	}
	for _, d := range deps {
		env := d.Spec.Environment
		reached := slices.Contains(r.Envs, env)
		who := "the platform"
		if r.appRun != nil {
			_, who = ix.conductor(a.Namespace, r.appRun.Spec.Run)
		}
		p, pending := ix.chainPromotion(a, r, env, reached, who)
		if pending != nil {
			c.Promotions = append(c.Promotions, p)
			steps = append(steps, *pending, dStep{Key: "deployment:" + env, State: "next"})
			if pending.Action != nil && waitingStep == nil {
				waitingStep = pending
			}
			continue
		}
		if r.appRun != nil && len(p.Gates) == 0 {
			// the run's health gates hold the deployment (AO await_deploy, Argo CD health...)
			for _, g := range all[*v1alpha1.Gate](ix, "Gate") {
				if g.Namespace != a.Namespace || g.Spec.Kind != "health" || g.Spec.Promotion != "" || d != deps[0] {
					continue
				}
				phase := map[v1alpha1.State]string{v1alpha1.Succeeded: "success", v1alpha1.Failed: "failure"}[g.Status.State]
				if phase == "" {
					phase = "pending"
				}
				p.Gates = append(p.Gates, dGate{Key: gateKey(g), Phase: phase, Description: g.Status.Notes,
					URL: firstURL(g.Status.Links)})
			}
		}
		if reached || env == deploying {
			p.State = "merged"
			dep := dStep{Key: "deployment:" + env, State: "done"}
			if !reached {
				dep = dStep{Key: "deployment:" + env, State: "current", Doing: "Argo CD is deploying " + short(r.SHA, 7)}
			}
			steps = append(steps, dStep{Key: "promotion:" + env, State: "done"}, dep)
			cd := dChainDeployment{Env: env, Namespace: envNamespace(d), ArgoURL: linkOf(d.Status.Links, "argoApp"),
				EnvironmentsURL: gitlabURL + "/-/environments"}
			if u := linkOf(d.Status.Links, "workload"); u != "" {
				// an app deployed by a shared application: its workload, not GitLab environments
				cd.EnvironmentsURL, cd.WorkloadURL, cd.AppURL = "", u, linkOf(d.Status.Links, "app")
				for _, l := range d.Status.Links {
					if l.Kind == "workload" {
						cd.Workload = l.Label
					}
					if l.Kind == "deployRepo" {
						p.RepoURL, p.Repo = l.URL, l.Label
						p.Actor = dActor{Kind: "platform", Who: "build pipeline"}
					}
				}
			}
			for _, h := range d.Status.History {
				if reached && strings.HasPrefix(r.SHA, h.Revision) {
					cd.At = tsv(h.At)
				}
			}
			// the environment-branch commit this release became there, and its verification run
			for _, pr := range all[*v1alpha1.Promotion](ix, "Promotion") {
				if pr.Namespace == a.Namespace && pr.Spec.App == a.Name && pr.Spec.To == env && strings.HasPrefix(r.SHA, pr.Spec.Release.Revision) {
					cd.Verify = ix.withTests(ix.verifyOf(a.Namespace, pr.Status.Identifiers["hydrated"]), a.Namespace, "environment",
						pr.Status.Identifiers["hydrated"], env, "")
				}
			}
			c.Deployments = append(c.Deployments, cd)
		} else {
			steps = append(steps, dStep{Key: "promotion:" + env, State: "next"}, dStep{Key: "deployment:" + env, State: "next"})
		}
		c.Promotions = append(c.Promotions, p)
	}
	// released = every environment runs it (no GitLab Release object is needed for that)
	rel := dStep{Key: "release", State: "next"}
	if len(r.Envs) > 0 && len(r.Envs) == len(deps) {
		rel.State = "done"
	}
	steps = append(steps, rel)
	c.Steps = steps

	running := "running in " + strings.ToUpper(strings.Join(r.Envs, ", "))
	switch {
	case waitingStep != nil:
		c.Status = dStatus{Label: "waiting-for-person", Text: running + "; waiting for a person to " + waitingStep.Action.What}
	case len(r.Envs) > 0 && len(r.Envs) == len(deps):
		c.Status = dStatus{Label: "released", Text: running}
	case deploying != "":
		c.Status = dStatus{Label: "in-progress", Text: "deploying to " + strings.ToUpper(deploying)}
	case len(r.Envs) > 0:
		c.Status = dStatus{Label: "in-progress", Text: running}
	case r.change != nil && r.change.Status.MergeCommit == nil:
		c.Status = dStatus{Label: "waiting-for-person", Text: "waiting for a person to merge"}
		if s := steps[0]; s.Action == nil {
			c.Status = dStatus{Label: "in-progress", Text: s.Doing}
		}
	default:
		c.Status = dStatus{Label: "building", Text: "building the merge commit"}
	}
	return c
}

// projectURL is the app's GitLab project: from its onboarding, else from its changes.
func (ix *index) projectURL(a *v1alpha1.App) string {
	if u := linkOf(a.Status.Links, "project"); u != "" {
		return u
	}
	for _, ch := range all[*v1alpha1.Change](ix, "Change") {
		if ch.Namespace == a.Namespace && ch.Labels[v1alpha1.LabelApp] == a.Name {
			if u := linkOf(ch.Status.Links, "project"); u != "" {
				return u
			}
		}
	}
	return ""
}

// issuesOf are the issues the change closes.
func (ix *index) issuesOf(ch *v1alpha1.Change) []*v1alpha1.WorkItem {
	var out []*v1alpha1.WorkItem
	for _, wi := range all[*v1alpha1.WorkItem](ix, "WorkItem") {
		if wi.Namespace == ch.Namespace && wi.Labels[labelChange] == ch.Name {
			out = append(out, wi)
		}
	}
	return out
}

// buildOf is the build of a commit (its images).
func (ix *index) buildOf(ns, sha string) (*v1alpha1.Build, bool) {
	for _, b := range all[*v1alpha1.Build](ix, "Build") {
		if c := b.Status.Identifiers["commitSha"]; b.Namespace == ns && c != "" && (strings.HasPrefix(sha, c) || strings.HasPrefix(c, sha)) {
			return b, true
		}
	}
	return nil, false
}

func stepRef(ar *v1alpha1.AppRun, step string) string {
	if ar == nil {
		return ""
	}
	for _, s := range ar.Status.Steps {
		if s.Step == step {
			return s.Ref
		}
	}
	return ""
}

func (ix *index) cvesOf(ar *v1alpha1.AppRun) []string {
	run, ok := get[*v1alpha1.Run](ix, ar.Namespace, "Run/"+ar.Spec.Run)
	if !ok {
		return []string{}
	}
	if adv, ok := get[*v1alpha1.Advisory](ix, ar.Namespace, "Advisory/"+run.Status.Advisory); ok && adv.Status.CVE != "" {
		return []string{adv.Status.CVE}
	}
	return []string{}
}

// ---------------------------------------------------------------- SBOM

type dSbomPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Purl    string `json:"purl"`
}

type dSbomView struct {
	ID        string            `json:"id"`
	Name      string            `json:"name,omitempty"`
	Ingested  string            `json:"ingested,omitempty"`
	GitlabURL string            `json:"gitlabUrl,omitempty"`
	Labels    map[string]string `json:"labels"`
	Packages  []dSbomPackage    `json:"packages"`
}

func DashboardSBOM(ctx context.Context, c client.Reader, digest string) (*dSbomView, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	// an SBOM about the image, or (SBOMs named after the app, not the image) the one the
	// environments running that image were matched with
	named := map[string]bool{}
	for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
		imgs := []*v1alpha1.Image{d.Status.Image}
		for _, h := range d.Status.History {
			imgs = append(imgs, h.Image)
		}
		for _, img := range imgs {
			if img != nil && img.Digest == digest && img.SBOM != "" {
				named[d.Namespace+"/"+img.SBOM] = true
			}
		}
	}
	sboms := all[*v1alpha1.SBOM](ix, "SBOM")
	slices.SortStableFunc(sboms, func(x, y *v1alpha1.SBOM) int { // an SBOM about the image first
		if (x.Spec.Subject == digest) == (y.Spec.Subject == digest) {
			return 0
		}
		if x.Spec.Subject == digest {
			return -1
		}
		return 1
	})
	for _, s := range sboms {
		if s.Spec.Subject != digest && !named[s.Namespace+"/"+s.Name] {
			continue
		}
		v := &dSbomView{ID: s.Name, Name: s.Name, Ingested: ts(s.Status.StartedAt), Packages: []dSbomPackage{},
			Labels: map[string]string{"app": appKey(s.Namespace, s.Spec.App), "component": s.Spec.App, "digest": digest,
				"source": s.Status.Origin}}
		if a, ok := get[*v1alpha1.App](ix, s.Namespace, "App/"+s.Spec.App); ok {
			v.GitlabURL = ix.projectURL(a)
		}
		for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
			for _, h := range d.Status.History {
				if d.Namespace == s.Namespace && h.Image != nil && h.Image.Digest == digest {
					v.Labels["revision"], v.Labels["image"] = h.Revision, h.Image.Ref
				}
			}
		}
		for _, p := range s.Status.Packages {
			_, name, ver := parsePurl(p)
			v.Packages = append(v.Packages, dSbomPackage{Name: name, Version: ver, Purl: p})
		}
		return v, nil
	}
	return nil, notFound("sboms", digest)
}

// ---------------------------------------------------------------- CVE remediation

type dEvidence struct {
	Source   string `json:"source"`
	SBOM     string `json:"sbom,omitempty"`
	Revision string `json:"revision,omitempty"`
}

type dImpactRow struct {
	App         string    `json:"app"`
	Component   string    `json:"component"`
	Environment string    `json:"environment"`
	Namespace   string    `json:"namespace"`
	Image       string    `json:"image"`
	Digest      string    `json:"digest,omitempty"`
	Package     string    `json:"package"`
	Ecosystem   string    `json:"ecosystem"`
	Version     string    `json:"version"`
	State       string    `json:"state"`
	FixVersion  string    `json:"fixVersion,omitempty"`
	FixKind     string    `json:"fixKind,omitempty"`
	Evidence    dEvidence `json:"evidence"`
}

type dBackport struct {
	Line    string `json:"line"`
	Version string `json:"version"`
}

type dAdvPackage struct {
	Ecosystem string      `json:"ecosystem"`
	Name      string      `json:"name"`
	Fixed     []string    `json:"fixed"`
	Backports []dBackport `json:"backports"`
}

type dReference struct {
	Type string `json:"type,omitempty"`
	URL  string `json:"url"`
}

type dUnscanned struct {
	App         string `json:"app"`
	Environment string `json:"environment"`
	Component   string `json:"component"`
}

type dCounts struct {
	Vulnerable   int      `json:"vulnerable"`
	Fixed        int      `json:"fixed"`
	AffectedApps []string `json:"affectedApps"`
	Unscanned    int      `json:"unscanned"`
}

type dAdvisory struct {
	Name          string        `json:"name"`
	ID            string        `json:"id"`
	Severity      string        `json:"severity,omitempty"`
	Source        string        `json:"source,omitempty"`
	Summary       string        `json:"summary,omitempty"`
	Published     string        `json:"published,omitempty"`
	Received      string        `json:"received,omitempty"`
	References    []dReference  `json:"references"`
	Packages      []dAdvPackage `json:"packages"`
	Impact        []dImpactRow  `json:"impact"`
	Unscanned     []dUnscanned  `json:"unscanned"`
	SummaryCounts dCounts       `json:"summaryCounts"`
	LastAnalyzed  string        `json:"lastAnalyzed,omitempty"`
}

type dCveApp struct {
	Name         string    `json:"name"`
	DisplayName  string    `json:"displayName"`
	Project      string    `json:"project"`
	Delivery     string    `json:"delivery"`
	Environments []dEnvRef `json:"environments"`
	DashboardApp string    `json:"dashboardApp"`
	// Owner is who remediates the app when not EagleEye's flows (renovate), from its policy.
	Owner     string `json:"owner,omitempty"`
	PolicyURL string `json:"policyUrl,omitempty"`
}

type dTargetEnv struct {
	Name      string   `json:"name"`
	Namespace string   `json:"namespace"`
	State     string   `json:"state"`
	Versions  []string `json:"versions"`
	Release   string   `json:"release,omitempty"`
}

type dCheck struct {
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
}

type dTargetMR struct {
	IID         string            `json:"iid"`
	URL         string            `json:"url"`
	Title       string            `json:"title"`
	State       string            `json:"state"`
	Checks      map[string]dCheck `json:"checks"`
	MergedBy    string            `json:"mergedBy,omitempty"`
	MergedAt    string            `json:"mergedAt,omitempty"`
	MergeCommit string            `json:"mergeCommit,omitempty"`
	// CommitURL is the change's last commit; MergeCommitURL the merge it made on the target branch.
	CommitURL      string   `json:"commitUrl,omitempty"`
	MergeCommitURL string   `json:"mergeCommitUrl,omitempty"`
	Author         string   `json:"author,omitempty"`
	Labels         []string `json:"labels"`
}

type dPatch struct {
	Component string `json:"component"`
	Package   string `json:"package"`
	From      string `json:"from"`
	To        string `json:"to"`
}

type dRef struct {
	IID string `json:"iid"`
	URL string `json:"url"`
}

type dTarget struct {
	App          string         `json:"app"`
	Project      string         `json:"project,omitempty"`
	Phase        string         `json:"phase"`
	Message      string         `json:"message,omitempty"`
	Branch       string         `json:"branch,omitempty"`
	Tests        string         `json:"tests,omitempty"`
	Patch        []dPatch       `json:"patch"`
	Issue        *dRef          `json:"issue,omitempty"`
	MergeRequest *dTargetMR     `json:"mergeRequest,omitempty"`
	PipelineRun  map[string]any `json:"pipelineRun,omitempty"`
	Environments []dTargetEnv   `json:"environments"`
	Plan         map[string]any `json:"plan,omitempty"`
	Approval     map[string]any `json:"approval,omitempty"`
	Build        map[string]any `json:"build,omitempty"`
	Next         any            `json:"next"`
	// Jobs are the agent's runs, by phase (a console path to each).
	Jobs []map[string]string `json:"jobs,omitempty"`
	// Order is the flow's phases in order (the steps follow it); Start the run that started the
	// campaign (a publication).
	Order []string       `json:"order,omitempty"`
	Start map[string]any `json:"start,omitempty"`
	// Runs are the conductor's executions behind this target (AO workflows), in order.
	Runs []map[string]string `json:"runs,omitempty"`
	// Note says why the status is what it is (a skip, a lost fix), with where to see it.
	Note *dNote `json:"note,omitempty"`
	// Adapt is the change's red path: failed checks, the agent's plan, its approval, the fixes.
	Adapt *dAdapt `json:"adapt,omitempty"`
}

type dNote struct {
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
}

type dCampaign struct {
	Name    string         `json:"name"`
	Created string         `json:"created"`
	Advance int            `json:"advance"`
	Spec    map[string]any `json:"spec"`
	Status  map[string]any `json:"status"`
}

type dCveView struct {
	Advisories []dAdvisory `json:"advisories"`
	Apps       []dCveApp   `json:"apps"`
	Campaigns  []dCampaign `json:"campaigns"`
	CanPatch   bool        `json:"canPatch"`
	GitlabURL  string      `json:"gitlabUrl"`
}

func DashboardCVE(ctx context.Context, c client.Reader) (*dCveView, error) {
	ix, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	names := ix.displayNames()
	v := &dCveView{Advisories: []dAdvisory{}, Apps: []dCveApp{}, Campaigns: []dCampaign{}}
	now := time.Now().UTC().Format(time.RFC3339)

	for _, a := range all[*v1alpha1.App](ix, "App") {
		key := appKey(a.Namespace, a.Name)
		ca := dCveApp{Name: key, DisplayName: names[key], Project: a.Spec.GitlabPath, Delivery: "argocd",
			Environments: []dEnvRef{}, DashboardApp: key}
		if p := a.Status.Policy; p != nil && p.Valid && p.RemediationOwner != "" && p.RemediationOwner != "ao" {
			ca.Owner, ca.PolicyURL = p.RemediationOwner, p.URL
		}
		for _, d := range ix.deploymentsOf(a.Namespace, a.Name) {
			ca.Environments = append(ca.Environments, dEnvRef{Name: d.Spec.Environment, Namespace: envNamespace(d)})
		}
		v.Apps = append(v.Apps, ca)
		if v.GitlabURL == "" {
			if u := ix.projectURL(a); u != "" {
				v.GitlabURL = u[:strings.Index(u, a.Spec.GitlabPath)-1]
			}
		}
	}
	slices.SortFunc(v.Apps, func(a, b dCveApp) int { return strings.Compare(a.DisplayName, b.DisplayName) })

	// The backports that exist, by package (group:artifact): the versions remediation runs
	// published (ids package and fix) and those advisories name as their fix (x.y.z.rhlw-N).
	backports := map[string][]dBackport{}
	addBackport := func(ga, v string) {
		base, _, ok := strings.Cut(v, ".rhlw-")
		if ga == "" || !ok || slices.ContainsFunc(backports[ga], func(b dBackport) bool { return b.Version == v }) {
			return
		}
		backports[ga] = append(backports[ga], dBackport{Line: line(base), Version: v})
	}
	for _, r := range all[*v1alpha1.Run](ix, "Run") {
		addBackport(strings.ReplaceAll(r.Status.IDs["package"], "/", ":"), r.Status.IDs["fix"])
	}
	pubs := ix.publications()
	for _, p := range pubs {
		addBackport(strings.ReplaceAll(p.pkg, "/", ":"), p.version)
	}
	for _, adv := range all[*v1alpha1.Advisory](ix, "Advisory") {
		_, ga, _ := parsePurl(adv.Status.Package + "@")
		addBackport(ga, adv.Status.FixedVersion)
	}
	// One advisory per name, its impact over every namespace holding it.
	byName := map[string]*dAdvisory{}
	var order []string
	for _, adv := range all[*v1alpha1.Advisory](ix, "Advisory") {
		da, ok := byName[adv.Name]
		first := !ok // the same advisory in several namespaces: its impact is counted once
		if !ok {
			_, ga, _ := parsePurl(adv.Status.Package + "@")
			da = &dAdvisory{
				Name: adv.Name, ID: adv.Status.CVE, Severity: severity(adv.Status.Severity), Source: adv.Status.Identifiers["feed"],
				Summary: adv.Status.Summary, Published: ts(adv.Status.Published),
				References: []dReference{}, Impact: []dImpactRow{}, Unscanned: []dUnscanned{}, LastAnalyzed: now,
				Packages: []dAdvPackage{{Ecosystem: ecosystem(adv.Status.Package), Name: ga, Fixed: adv.Status.UpstreamFixed,
					Backports: append([]dBackport{}, backports[ga]...)}},
				SummaryCounts: dCounts{AffectedApps: []string{}},
			}
			if da.ID == "" {
				da.ID = advisoryTitle(adv)
			}
			if da.Packages[0].Fixed == nil {
				da.Packages[0].Fixed = []string{}
			}
			for _, l := range adv.Status.Links {
				da.References = append(da.References, dReference{Type: l.Kind, URL: l.URL})
			}
			slices.SortStableFunc(da.References, func(a, b dReference) int { // the advisory (its TPA page) first
				rank := func(r dReference) int {
					if r.Type == "advisory" {
						return 0
					}
					return 1
				}
				return rank(a) - rank(b)
			})
			byName[adv.Name], order = da, append(order, adv.Name)
		}
		for _, r := range ix.runsOf(adv) {
			if r.Status.Trigger != nil && (da.Received == "" || ts(r.Status.Trigger.ReceivedAt) < da.Received) {
				da.Received = ts(r.Status.Trigger.ReceivedAt)
			}
		}
		_, ga, _ := parsePurl(adv.Status.Package + "@")
		// the versions remediation runs delivered (their "fix" id)
		remediated := map[string]bool{}
		for _, r := range all[*v1alpha1.Run](ix, "Run") {
			if f := r.Status.IDs["fix"]; f != "" {
				remediated[f] = true
			}
		}
		// an advisory concerns every app the viewer can see, wherever it is received
		for _, d := range all[*v1alpha1.Deployment](ix, "Deployment") {
			if !first {
				break
			}
			key := appKey(d.Namespace, d.Spec.App)
			img := d.Status.Image
			s, ver := ix.sbomVersion(d.Namespace, img, adv.Status.Package)
			if s == nil {
				da.Unscanned = append(da.Unscanned, dUnscanned{App: key, Environment: d.Spec.Environment, Component: d.Spec.App})
				da.SummaryCounts.Unscanned++
				continue
			}
			if ver == "" {
				continue
			}
			vulnerable, fix := affected(adv, ver)
			delivered := remediated[ver] || isPublished(pubs, d.Namespace, adv.Status.Package, ver)
			row := dImpactRow{
				App: key, Component: d.Spec.App, Environment: d.Spec.Environment, Namespace: envNamespace(d),
				Image: img.Ref, Digest: img.Digest, Package: ga, Ecosystem: ecosystem(adv.Status.Package), Version: ver, State: "vulnerable",
				FixVersion: fix, FixKind: "upstream",
				Evidence: dEvidence{Source: "sbom", SBOM: s.Name, Revision: d.Status.Identifiers["revision"]},
			}
			if delivered {
				row.FixVersion, row.FixKind = ver, "lightwell-backport" // the version a remediation delivered: fixed
			} else if strings.Contains(fix, ".rhlw-") {
				row.FixKind = "lightwell-backport"
			} else {
				// a backport on the line it runs fixes it without an upgrade
				for _, b := range backports[ga] {
					if b.Line == line(ver) {
						row.FixVersion, row.FixKind = b.Version, "lightwell-backport"
					}
				}
			}
			if delivered || !vulnerable {
				row.State = "fixed"
				da.SummaryCounts.Fixed++
			} else {
				da.SummaryCounts.Vulnerable++
				if !slices.Contains(da.SummaryCounts.AffectedApps, key) {
					da.SummaryCounts.AffectedApps = append(da.SummaryCounts.AffectedApps, key)
				}
			}
			da.Impact = append(da.Impact, row)
		}
	}
	for _, n := range order {
		v.Advisories = append(v.Advisories, *byName[n])
	}

	for _, r := range all[*v1alpha1.Run](ix, "Run") {
		if len(r.Status.AppRuns) == 0 {
			continue
		}
		v.Campaigns = append(v.Campaigns, ix.campaign(r))
	}
	v.Campaigns = append(v.Campaigns, ix.flowCampaigns()...)
	v.Campaigns = append(v.Campaigns, ix.joinedCampaigns()...)
	if f, _ := ix.startFlow(""); f != nil {
		v.CanPatch = true // a campaign flow is defined: the view offers to start one
	}
	// campaigns a person removed from the view (the run each is read from annotated hidden)
	v.Campaigns = slices.DeleteFunc(v.Campaigns, func(c dCampaign) bool {
		runs, _ := c.Status["runs"].([]string)
		if len(runs) == 0 {
			return false
		}
		ns, name, _ := strings.Cut(runs[0], "/")
		r, ok := get[*v1alpha1.Run](ix, ns, "Run/"+name)
		return ok && r.Annotations[HiddenAnnotation] == "true"
	})
	slices.SortFunc(v.Campaigns, func(a, b dCampaign) int { return -strings.Compare(a.Created, b.Created) })
	return v, nil
}

func severity(s string) string {
	switch strings.ToLower(s) {
	case "medium", "moderate":
		return "MODERATE"
	}
	return strings.ToUpper(s)
}

// line is the release line a backport belongs to: 6.0.3.rhlw-00001 → 6.0.
func line(version string) string {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return version
	}
	return parts[0] + "." + parts[1]
}

var campaignPhase = map[v1alpha1.State]string{
	v1alpha1.Pending: "Remediating", v1alpha1.Running: "Remediating", v1alpha1.Waiting: "AwaitingReview",
	v1alpha1.Succeeded: "Completed", v1alpha1.Failed: "Failed", v1alpha1.Skipped: "Skipped",
}

var targetPhase = map[v1alpha1.State]string{
	v1alpha1.Pending: "pending", v1alpha1.Running: "delivering", v1alpha1.Waiting: "review",
	v1alpha1.Succeeded: "patched", v1alpha1.Failed: "failed", v1alpha1.Skipped: "skipped",
}

// ecosystem is the OSV ecosystem name of a package URL (pkg:npm/... -> npm, pkg:maven/... -> Maven).
func ecosystem(purl string) string {
	eco, _, _ := parsePurl(purl + "@")
	if name, ok := map[string]string{"maven": "Maven", "pypi": "PyPI", "golang": "Go", "cargo": "crates.io", "nuget": "NuGet",
		"gem": "RubyGems", "composer": "Packagist"}[eco]; ok {
		return name
	}
	return eco
}

func (ix *index) campaign(r *v1alpha1.Run) dCampaign {
	adv, _ := get[*v1alpha1.Advisory](ix, r.Namespace, "Advisory/"+r.Status.Advisory)
	targets := []dTarget{}
	specTargets := []map[string]string{}
	patched, total := 0, 0
	for _, name := range r.Status.AppRuns {
		ar, ok := get[*v1alpha1.AppRun](ix, r.Namespace, "AppRun/"+name)
		if !ok {
			continue
		}
		key := appKey(r.Namespace, ar.Spec.App)
		specTargets = append(specTargets, map[string]string{"app": key})
		t := dTarget{App: key, Phase: targetPhase[ar.Status.State], Message: ar.Status.Reason, Patch: []dPatch{},
			Environments: []dTargetEnv{}}
		if a, ok := get[*v1alpha1.App](ix, r.Namespace, "App/"+ar.Spec.App); ok {
			t.Project = a.Spec.GitlabPath
		}
		from := ""
		if ar.Status.Impact != nil && len(ar.Status.Impact.MatchedPurls) > 0 {
			_, _, from = parsePurl(ar.Status.Impact.MatchedPurls[0])
		}
		if adv != nil {
			_, ga, _ := parsePurl(adv.Status.Package + "@")
			t.Patch = append(t.Patch, dPatch{Component: ar.Spec.App, Package: ga, From: from, To: adv.Status.FixedVersion})
		}
		if wi, ok := get[*v1alpha1.WorkItem](ix, r.Namespace, "WorkItem/"+ar.Status.Ticket); ok {
			t.Issue = &dRef{IID: wi.Status.Number, URL: linkOf(wi.Status.Links, "incident")}
			t.Plan = map[string]any{"legacy": true, "issue": t.Issue}
		}
		if g, ok := get[*v1alpha1.Gate](ix, r.Namespace, stepRef(ar, "Approval")); ok && g.Status.State == v1alpha1.Succeeded {
			t.Approval = map[string]any{"legacy": true, "by": g.Status.Decider, "at": ts(g.Status.FinishedAt)}
		} else if ar.Status.State != v1alpha1.Skipped && ar.Status.State != v1alpha1.Failed {
			t.Approval = map[string]any{"legacy": true}
		}
		if ch, ok := get[*v1alpha1.Change](ix, r.Namespace, "Change/"+ar.Status.Change); ok {
			t.Branch = ch.Status.SourceBranch
			mr := &dTargetMR{IID: ch.Status.Identifiers["iid"], URL: linkOf(ch.Status.Links, "mr"), Title: ch.Status.Title,
				State: ch.Status.MRState, Checks: map[string]dCheck{}, Labels: []string{}}
			if len(ch.Status.Commits) > 0 {
				mr.Author = ch.Status.Commits[0].Actor.Who
			}
			if m := ch.Status.Merge; m != nil {
				mr.MergedBy, mr.MergedAt = mergerOf(m), ts(m.At)
			}
			if mc := ch.Status.MergeCommit; mc != nil {
				mr.MergeCommit = mc.SHA
			}
			for _, chk := range all[*v1alpha1.Check](ix, "Check") {
				if chk.Namespace == r.Namespace && chk.Spec.Change == ch.Name {
					status := map[v1alpha1.State]string{v1alpha1.Succeeded: "success", v1alpha1.Failed: "failed"}[chk.Status.State]
					if status == "" {
						status = "running"
					}
					mr.Checks[checkName(chk.Spec.Kind)] = dCheck{Status: status, Description: chk.Status.Summary,
						URL: firstURL(chk.Status.Links)}
					if chk.Spec.Kind == "verify" {
						t.Tests = chk.Status.Summary
					}
				}
			}
			t.MergeRequest = mr
		}
		engine, conductor := ix.conductor(r.Namespace, r.Name)
		for _, e := range r.Status.Executions {
			if e.Engine == engine && t.PipelineRun == nil {
				t.PipelineRun = map[string]any{"name": conductor + " run", "status": string(e.State), "url": e.URL}
			}
		}
		if b, ok := get[*v1alpha1.Build](ix, r.Namespace, stepRef(ar, "Build")); ok {
			u := linkOf(b.Status.Links, "pipelineRun")
			t.Build = map[string]any{"name": lastSegment(u), "status": b.Status.BuildState, "url": u, "start": ts(b.Status.StartedAt)}
		}
		for _, d := range ix.deploymentsOf(r.Namespace, ar.Spec.App) {
			total++
			e := dTargetEnv{Name: d.Spec.Environment, Namespace: envNamespace(d), State: "unknown", Versions: []string{},
				Release: d.Status.Identifiers["revision"]}
			if adv != nil {
				if s, ver := ix.sbomVersion(d.Namespace, d.Status.Image, adv.Status.Package); s != nil && ver != "" {
					e.Versions = append(e.Versions, ver)
					e.State = "vulnerable"
					if ver == adv.Status.FixedVersion {
						e.State = "patched"
						patched++
					}
				}
			}
			t.Environments = append(t.Environments, e)
		}
		targets = append(targets, t)
	}
	advs := []string{}
	if adv != nil {
		advs = append(advs, adv.Name)
	}
	name := r.Namespace + "/" + r.Name
	return dCampaign{
		Name: name, Created: ts(r.Status.StartedAt),
		Spec: map[string]any{"advisories": advs, "targets": specTargets, "requestedBy": "Nexus → EDA", "stepMode": false},
		Status: map[string]any{"phase": campaignPhase[r.Status.State], "summary": r.Status.Reason,
			"progress": fmt.Sprintf("%d/%d", patched, total), "targets": targets, "updated": ts(r.Status.FinishedAt)},
	}
}

func firstURL(links []v1alpha1.Link) string {
	if len(links) > 0 {
		return links[0].URL
	}
	return ""
}

// ---------------------------------------------------------------- routes

func dashboardRoutes(mux *http.ServeMux, readerFor ReaderFor, writerFor WriterFor) {
	mux.HandleFunc("GET /api/dashboard/apps", list(readerFor, DashboardApps))
	mux.HandleFunc("GET /api/dashboard/apps/{app}", func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := DashboardApp(r.Context(), c, r.PathValue("app"))
		reply(w, v, err)
	})
	mux.HandleFunc("GET /api/dashboard/apps/{app}/chain", func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := DashboardChain(r.Context(), c, r.PathValue("app"), r.URL.Query().Get("sha"))
		reply(w, v, err)
	})
	mux.HandleFunc("GET /api/dashboard/sbom", func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := DashboardSBOM(r.Context(), c, r.URL.Query().Get("digest"))
		reply(w, v, err)
	})
	mux.HandleFunc("GET /api/dashboard/cve", func(w http.ResponseWriter, r *http.Request) {
		c, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		v, err := DashboardCVE(r.Context(), c)
		reply(w, v, err)
	})
	// Advancing a campaign step by step: not offered by the campaign flow (its waits are decided in
	// the tools: the plan in AO, the merge in GitLab).
	notYet := func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "starting a remediation goes to the flow's conductor engine, not connected yet", http.StatusNotImplemented)
	}
	// a campaign starts the campaign flow, as the caller
	mux.HandleFunc("POST /api/dashboard/cve/campaigns", func(w http.ResponseWriter, r *http.Request) {
		rd, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		if writerFor == nil {
			notYet(w, r)
			return
		}
		wc, err := writerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		var req startCampaignRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			fail(w, badRequest("body: %v", err))
			return
		}
		v, err := StartCampaign(r.Context(), rd, wc, req)
		reply(w, v, err)
	})
	mux.HandleFunc("DELETE /api/dashboard/cve/campaigns/{ns}/{run}", func(w http.ResponseWriter, r *http.Request) {
		rd, err := readerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		if writerFor == nil {
			notYet(w, r)
			return
		}
		wc, err := writerFor(r)
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, map[string]string{"run": r.PathValue("run")}, HideCampaign(r.Context(), rd, wc, r.PathValue("ns"), r.PathValue("run")))
	})
	mux.HandleFunc("POST /api/dashboard/cve/campaigns/{name}/advance", notYet)
}
