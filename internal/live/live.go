// Package live builds the adapter of each engine the workflows declare, from its config
// (engines.<name>.config) and its secrets (Secret eagleeye-engine-<name>).
package live

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/ao"
	"github.com/openshiftkraft/eagleeye/internal/adapter/argocd"
	"github.com/openshiftkraft/eagleeye/internal/adapter/gitlab"
	"github.com/openshiftkraft/eagleeye/internal/adapter/gitlabci"
	"github.com/openshiftkraft/eagleeye/internal/adapter/mcp"
	"github.com/openshiftkraft/eagleeye/internal/adapter/promoter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/snow"
	"github.com/openshiftkraft/eagleeye/internal/adapter/tekton"
	"github.com/openshiftkraft/eagleeye/internal/adapter/tpa"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
	"github.com/openshiftkraft/eagleeye/internal/events"
)

// KubeAccess is the cluster access readers need beyond objects (a token, pod logs); set by the
// operator at start.
var KubeAccess mcp.Kube

// connectTo lets a reader running outside the cluster reach in-cluster services through
// port-forwards: EAGLEEYE_CONNECT_TO="host:port=127.0.0.1:port,..." dials the local address while
// keeping the service's name for TLS (development only).
func connectTo(hc *http.Client) *http.Client {
	spec := os.Getenv("EAGLEEYE_CONNECT_TO")
	if spec == "" {
		return hc
	}
	m := map[string]string{}
	for _, pair := range strings.Split(spec, ",") {
		if from, to, ok := strings.Cut(strings.TrimSpace(pair), "="); ok {
			m[from] = to
		}
	}
	base, _ := hc.Transport.(*http.Transport)
	if base == nil {
		base = http.DefaultTransport.(*http.Transport)
	}
	t := base.Clone()
	d := &net.Dialer{Timeout: 10 * time.Second}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if to, ok := m[addr]; ok {
			addr = to
		}
		return d.DialContext(ctx, network, addr)
	}
	return &http.Client{Transport: t, Timeout: hc.Timeout}
}

// Secrets reads an engine's secret value (key of Secret eagleeye-engine-<engine>).
type Secrets func(ctx context.Context, engine, key string) (string, error)

// SecretsIn reads engine secrets from namespace ns.
func SecretsIn(c client.Reader, ns string) Secrets {
	return func(ctx context.Context, engine, key string) (string, error) {
		var s corev1.Secret
		if err := c.Get(ctx, client.ObjectKey{Namespace: ns, Name: "eagleeye-engine-" + engine}, &s); err != nil {
			return "", err
		}
		v, ok := s.Data[key]
		if !ok {
			return "", fmt.Errorf("secret eagleeye-engine-%s has no %s", engine, key)
		}
		return string(v), nil
	}
}

func list(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// Build returns the adapter of engine name.
func Build(ctx context.Context, name string, spec v1alpha1.EngineSpec, c client.Client, secrets Secrets, trust Trust,
	resolve func(context.Context) (*correlate.Resolver, error)) (adapter.Source, error) {
	// settings not in the workflow (cluster-wide ones like a GitLab URL) come from the engine's Secret
	cfg := map[string]string{}
	for k, v := range spec.Config {
		cfg[k] = v
	}
	for _, k := range []string{"url", "clientId", "namespaces", "projects", "namespace", "consoleUrl", "source", "issuerUrl", "label",
		"tempoUrl", "gatewayNamespace", "gatewaySelector", "tracesNamespace", "tracesName", "tracesTenant",
		"match", "advisories", "minSeverity", "guid", "policyFile"} {
		if cfg[k] == "" {
			if v, err := secrets(ctx, name, k); err == nil {
				cfg[k] = v
			}
		}
	}
	need := func(keys ...string) error {
		var missing []string
		for _, k := range keys {
			if cfg[k] == "" {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("engine %s (%s): config needs %s", name, spec.Type, strings.Join(missing, ", "))
		}
		return nil
	}
	// engines calling a tool over HTTPS get a client trusting the configured certificates
	httpClient := func() (*http.Client, error) {
		if trust == nil {
			return http.DefaultClient, nil
		}
		return trust(ctx, name)
	}
	switch spec.Type {
	case "ao":
		if err := need("url", "clientId"); err != nil {
			return nil, err
		}
		secret, err := secrets(ctx, name, "clientSecret")
		if err != nil {
			return nil, err
		}
		hc, err := httpClient()
		if err != nil {
			return nil, err
		}
		hooks := map[string]string{}
		for k, v := range cfg {
			if flow, ok := strings.CutPrefix(k, "webhook."); ok {
				hooks[flow] = v
			}
		}
		return &ao.Adapter{Engine: name, BaseURL: cfg["url"], ClientID: cfg["clientId"], ClientSecret: secret,
			Webhooks: hooks, HTTP: hc, Resolve: resolve}, nil
	case "tekton":
		if err := need("namespaces"); err != nil {
			return nil, err
		}
		return &tekton.Adapter{Engine: name, C: c, Namespaces: list(cfg["namespaces"]), ConsoleURL: cfg["consoleUrl"], Resolve: resolve}, nil
	case "gitlab-ci":
		if err := need("url", "projects"); err != nil {
			return nil, err
		}
		token, err := secrets(ctx, name, "token")
		if err != nil {
			return nil, err
		}
		hc, err := httpClient()
		if err != nil {
			return nil, err
		}
		return &gitlabci.Adapter{Engine: name, BaseURL: cfg["url"], Token: token, Projects: list(cfg["projects"]), HTTP: hc, Resolve: resolve}, nil
	case "gitlab":
		if err := need("url"); err != nil {
			return nil, err
		}
		token, err := secrets(ctx, name, "token")
		if err != nil {
			return nil, err
		}
		hc, err := httpClient()
		if err != nil {
			return nil, err
		}
		return &gitlab.Adapter{Engine: name, BaseURL: cfg["url"], Token: token, HTTP: hc, Resolve: resolve,
			PolicyFile: cfg["policyFile"]}, nil
	case "mcp":
		if err := need("tempoUrl"); err != nil {
			return nil, err
		}
		hc, err := httpClient()
		if err != nil {
			return nil, err
		}
		return &mcp.Adapter{Engine: name, TempoURL: cfg["tempoUrl"], GatewayNamespace: cfg["gatewayNamespace"],
			GatewaySelector: cfg["gatewaySelector"], HTTP: connectTo(hc), Kube: KubeAccess, Resolve: resolve,
			Traces: map[string]string{"namespace": cfg["tracesNamespace"], "name": cfg["tracesName"], "tenant": cfg["tracesTenant"]}}, nil
	case "argocd":
		ns := cfg["namespace"]
		if ns == "" {
			ns = "openshift-gitops"
		}
		return &argocd.Adapter{Engine: name, C: c, Namespace: ns, ArgoURL: cfg["url"], ConsoleURL: cfg["consoleUrl"], Resolve: resolve}, nil
	case "gitops-promoter":
		return &promoter.Adapter{Engine: name, C: c, Namespace: cfg["namespace"], Resolve: resolve}, nil
	case "tpa":
		if err := need("url", "issuerUrl"); err != nil {
			return nil, err
		}
		secret, err := secrets(ctx, name, "clientSecret")
		if err != nil {
			return nil, err
		}
		hc, err := httpClient()
		if err != nil {
			return nil, err
		}
		id := cfg["clientId"]
		if id == "" {
			id = "cli"
		}
		return &tpa.Adapter{Engine: name, BaseURL: cfg["url"], IssuerURL: cfg["issuerUrl"], ClientID: id, ClientSecret: secret,
			HTTP: hc, Resolve: resolve, AllApps: cfg["allApps"] == "true", Label: cfg["label"], Match: cfg["match"],
			Namespace: cfg["namespace"], Advisories: cfg["advisories"] != "" && cfg["advisories"] != "false", MinSeverity: cfg["minSeverity"],
			Keep: keepList(cfg["advisories"]), ConsoleURL: cfg["consoleUrl"]}, nil
	case "snow-mock":
		if err := need("url", "namespace"); err != nil {
			return nil, err
		}
		hc, err := httpClient()
		if err != nil {
			return nil, err
		}
		return &snow.Adapter{Engine: name, BaseURL: cfg["url"], ConsoleURL: cfg["consoleUrl"], Namespace: cfg["namespace"],
			Guid: cfg["guid"], HTTP: hc}, nil
	case "events":
		if err := need("source"); err != nil {
			return nil, err
		}
		return &events.Engine{Source: cfg["source"]}, nil
	}
	return nil, fmt.Errorf("engine %s: no live adapter for type %q", name, spec.Type)
}

// Engines builds one adapter per engine the workflows and promotion flows declare (engines with the
// same name must agree), plus the tools configured cluster-wide: a Secret eagleeye-engine-<name> in
// secretsNS with a "type" key (they serve every app). Engines that cannot be built are reported,
// not fatal: the others still run.
func Engines(ctx context.Context, c client.Client, secretsNS string, secrets Secrets, trust Trust) (map[string]adapter.Source, []error) {
	resolve := func(ctx context.Context) (*correlate.Resolver, error) { return correlate.Load(ctx, c) }
	specs := map[string]v1alpha1.EngineSpec{}
	var errs []error
	var wfs v1alpha1.WorkflowList
	var pfs v1alpha1.PromotionFlowList
	if err := c.List(ctx, &wfs); err != nil {
		return nil, []error{err}
	}
	if err := c.List(ctx, &pfs); err != nil {
		return nil, []error{err}
	}
	add := func(owner string, engines map[string]v1alpha1.EngineSpec) {
		for n, s := range engines {
			if prev, ok := specs[n]; ok && prev.Type != s.Type {
				errs = append(errs, fmt.Errorf("%s: engine %s is %s here but %s elsewhere", owner, n, s.Type, prev.Type))
				continue
			}
			specs[n] = mergeSpec(specs[n], s)
		}
	}
	for _, wf := range wfs.Items {
		add("workflow "+wf.Name, wf.Spec.Engines)
	}
	for _, pf := range pfs.Items {
		add("promotion flow "+pf.Name, pf.Spec.Engines)
	}
	var secs corev1.SecretList
	if err := c.List(ctx, &secs, client.InNamespace(secretsNS)); err == nil {
		for _, s := range secs.Items {
			name, ok := strings.CutPrefix(s.Name, "eagleeye-engine-")
			if t := string(s.Data["type"]); ok && t != "" {
				add("secret "+s.Name, map[string]v1alpha1.EngineSpec{name: {Type: t, Config: map[string]string{"allApps": "true"}}})
			}
		}
	}
	names := make([]string, 0, len(specs))
	for n := range specs {
		names = append(names, n)
	}
	sort.Strings(names)
	out := map[string]adapter.Source{}
	for _, n := range names {
		e, err := Build(ctx, n, specs[n], c, secrets, trust, resolve)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out[n] = e
	}
	return out, errs
}

// keepList: "true" keeps every advisory, a comma list only those ids.
func keepList(s string) []string {
	if s == "true" || s == "false" {
		return nil
	}
	return list(s)
}

// listKeys are config keys holding comma lists: the same engine in several apps' workflows covers
// all their namespaces and projects.
var listKeys = map[string]bool{"namespaces": true, "projects": true}

// mergeSpec merges the config of an engine declared by several workflows: lists are joined, other
// keys keep the first value set.
func mergeSpec(a, b v1alpha1.EngineSpec) v1alpha1.EngineSpec {
	if a.Type == "" {
		return b
	}
	cfg := map[string]string{}
	for k, v := range a.Config {
		cfg[k] = v
	}
	for k, v := range b.Config {
		switch {
		case listKeys[k] && cfg[k] != "":
			seen := map[string]bool{}
			var items []string
			for _, x := range append(list(cfg[k]), list(v)...) {
				if !seen[x] {
					seen[x] = true
					items = append(items, x)
				}
			}
			cfg[k] = strings.Join(items, ",")
		case cfg[k] == "":
			cfg[k] = v
		}
	}
	if a.DisplayName == "" {
		a.DisplayName = b.DisplayName
	}
	a.Config = cfg
	return a
}
