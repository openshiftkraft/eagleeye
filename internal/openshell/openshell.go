// Package openshell reads what EagleEye shows of an OpenShell gateway: an agent's sandbox, found by
// the key its flow run gave it (label eagleeye.io/sandbox), and the network rules proposed for it
// after its requests were denied: pending (a person decides them in the OpenShell dashboard),
// approved or rejected, and when.
//
// It reads as EagleEye's own gateway identity (OAuth2 client credentials, a Platform Admin: every
// workspace), configured by the cluster-wide tool Secret eagleeye-engine-openshell (url, issuer,
// clientId, clientSecret, caCert, consoleUrl). Callers show it only for runs their viewer can read.
package openshell

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	"golang.org/x/oauth2/clientcredentials"
)

// LabelSandbox is the label a flow run gives its sandbox, its key (eagleeye.io/sandbox on the flow
// says how a run names it), with LabelNamespace the run's namespace.
const (
	LabelSandbox   = "eagleeye.io/sandbox"
	LabelNamespace = "eagleeye.io/namespace"
)

// Rule is a network rule proposed for a sandbox after a denied request.
type Rule struct {
	Name      string    `json:"name"`
	Binary    string    `json:"binary,omitempty"`
	Endpoints []string  `json:"endpoints,omitempty"`
	Rationale string    `json:"rationale,omitempty"`
	Status    string    `json:"status"`
	Hits      int32     `json:"hits,omitempty"`
	At        time.Time `json:"at"`
	DecidedAt time.Time `json:"decidedAt,omitempty"`
}

// Sandbox is an agent's sandbox and its rules.
type Sandbox struct {
	Name      string `json:"name"`
	Workspace string `json:"workspace"`
	Phase     string `json:"phase,omitempty"`
	// URL opens it in the dashboard; ProposalsURL its proposed rules.
	URL          string `json:"url,omitempty"`
	ProposalsURL string `json:"proposalsUrl,omitempty"`
	Rules        []Rule `json:"rules"`
}

// Gateway reads sandboxes and their rules; safe for concurrent use.
type Gateway struct {
	client  *v1.Client
	console string
	mu      sync.Mutex
	cache   map[string]cached
}

type cached struct {
	at time.Time
	sb *Sandbox
}

// cacheFor bounds how often one sandbox is read (pages poll every few seconds).
const cacheFor = 5 * time.Second

// New connects to the gateway described by the tool Secret's data. address, when set, replaces the
// Secret's url (local development through a port-forward: localhost:<port>).
func New(data map[string]string, address string) (*Gateway, error) {
	for _, k := range []string{"url", "issuer", "clientId", "clientSecret"} {
		if data[k] == "" {
			return nil, fmt.Errorf("openshell: %s missing", k)
		}
	}
	addr := address
	if addr == "" {
		u, err := url.Parse(data["url"])
		if err != nil {
			return nil, fmt.Errorf("openshell: url: %w", err)
		}
		addr = u.Host
	}
	cc := clientcredentials.Config{ClientID: data["clientId"], ClientSecret: data["clientSecret"],
		TokenURL: strings.TrimSuffix(data["issuer"], "/") + "/protocol/openid-connect/token"}
	auth, err := v1.RefreshableToken(cc.TokenSource(context.Background()), v1.WithLeeway(30*time.Second))
	if err != nil {
		return nil, fmt.Errorf("openshell: token: %w", err)
	}
	tls := &v1.TLSConfig{}
	if ca := data["caCert"]; ca != "" {
		f, err := os.CreateTemp("", "openshell-ca-*.pem")
		if err != nil {
			return nil, err
		}
		if _, err := f.WriteString(ca); err != nil {
			return nil, err
		}
		f.Close()
		tls.CAFile = f.Name()
	}
	c, err := v1.NewClient(v1.Config{Address: addr, Auth: auth, TLS: tls})
	if err != nil {
		return nil, fmt.Errorf("openshell: client: %w", err)
	}
	return &Gateway{client: c, console: strings.TrimSuffix(data["consoleUrl"], "/"), cache: map[string]cached{}}, nil
}

// Sandbox is the sandbox a run of namespace ns keyed key, nil when there is none (yet).
func (g *Gateway) Sandbox(ctx context.Context, ns, key string) (*Sandbox, error) {
	ck := ns + "/" + key
	g.mu.Lock()
	if c, ok := g.cache[ck]; ok && time.Since(c.at) < cacheFor {
		g.mu.Unlock()
		return c.sb, nil
	}
	g.mu.Unlock()
	sb, err := g.read(ctx, ns, key)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	g.cache[ck] = cached{at: time.Now(), sb: sb}
	g.mu.Unlock()
	return sb, nil
}

func (g *Gateway) read(ctx context.Context, ns, key string) (*Sandbox, error) {
	all, err := g.client.Sandboxes().ListAll(ctx, "", v1.ListOptions{AllWorkspaces: true,
		LabelSelector: LabelSandbox + "=" + key + "," + LabelNamespace + "=" + ns})
	if err != nil {
		return nil, fmt.Errorf("openshell: sandboxes: %w", err)
	}
	if len(all) == 0 {
		return nil, nil
	}
	s := all[0]
	out := &Sandbox{Name: s.Name, Workspace: s.Workspace, Phase: fmt.Sprint(s.Status.Phase), Rules: []Rule{}}
	if g.console != "" {
		out.URL = fmt.Sprintf("%s/workspaces/%s/sandboxes/%s", g.console, url.PathEscape(s.Workspace), url.PathEscape(s.Name))
		out.ProposalsURL = out.URL + "?tab=proposals"
	}
	d, err := g.client.Policy().GetDraft(ctx, s.Workspace, s.Name)
	if err != nil {
		return nil, fmt.Errorf("openshell: rules of %s: %w", s.Name, err)
	}
	superseded := map[string]bool{}
	for _, c := range d.Chunks {
		if c.SupersedesChunkID != "" {
			superseded[c.SupersedesChunkID] = true
		}
	}
	for _, c := range d.Chunks {
		if superseded[c.ID] {
			continue // refined by a later chunk
		}
		r := Rule{Name: c.RuleName, Binary: c.Binary, Rationale: c.Rationale, Status: c.Status, Hits: c.HitCount,
			At: c.CreatedAt, DecidedAt: c.DecidedAt}
		if c.ProposedRule != nil {
			for _, e := range c.ProposedRule.Endpoints {
				r.Endpoints = append(r.Endpoints, fmt.Sprintf("%s:%d", e.Host, e.Port))
			}
		}
		out.Rules = append(out.Rules, r)
	}
	sort.SliceStable(out.Rules, func(i, j int) bool { return out.Rules[i].At.Before(out.Rules[j].At) })
	return out, nil
}

// Close ends the connection.
func (g *Gateway) Close() error { return g.client.Close() }
