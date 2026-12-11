// Package tenants finds the tenants of a shared cluster and gives each one its EagleEye objects.
//
// A tenant is a namespace carrying the configured label; the label's value is its id. Its settings
// are the keys of a ConfigMap in that namespace. From them, configured templates give each tenant its
// objects: tool Secrets (eagleeye-engine-<name>), Apps, the Pipelines people start, their Roles. A
// tenant that appears is set up on the next round; one that goes away loses what was made for it.
// Nothing here knows a tool or a lab: the configuration says it all (ConfigMap eagleeye-tenants).
package tenants

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

const (
	// LabelTenant marks what was made for a tenant (its id).
	LabelTenant = "eagleeye.io/tenant"
	// LabelManaged marks what this package made, so it can be removed when its tenant is gone.
	LabelManaged = "eagleeye.io/managed-by"
	Managed      = "tenants"
)

// Config says how tenants are found and what each one gets.
type Config struct {
	// Selector is the namespace label naming a tenant: its value is the tenant id (${TENANT}).
	Selector string `json:"selector"`
	// Settings is the ConfigMap, in the tenant's namespace, whose keys become variables.
	Settings string `json:"settings"`
	// Namespace is where the tenant's flows are recorded and its EagleEye objects live.
	Namespace string `json:"namespace"`
	// Vars are more variables per tenant, computed first; they may use lookups
	// (SHOWROOM: "${route:user-${TENANT}-showroom}").
	Vars map[string]string `json:"vars,omitempty"`
	// Manifests are applied once per tenant (multi-document YAML with ${VAR}s).
	Manifests string `json:"manifests"`
	// Include names more manifests applied once per tenant: keys of Files (the other keys of the
	// configuration's ConfigMap).
	Include []string          `json:"include,omitempty"`
	Files   map[string]string `json:"-"`
	// Each applies manifests once per object of a kind (one App per repository...).
	Each []Each `json:"each,omitempty"`
	// Pipelines gives annotations to the tenant's Pipelines (in Namespace) as EagleEye reads them:
	// Pipeline name -> eagleeye.io/* annotations (with ${VAR}s). Pipelines a tenant does not own (the
	// lab's, managed by its GitOps) are thus projected into Flows without being written.
	Pipelines map[string]map[string]string `json:"pipelines,omitempty"`
}

// PipelineAnnotations are the tenant's Pipelines annotations (Pipelines), its variables expanded.
func (c *Config) PipelineAnnotations(t Tenant) map[string]map[string]string {
	out := map[string]map[string]string{}
	for name, anns := range c.Pipelines {
		m := map[string]string{}
		for k, v := range anns {
			m[k] = expand(v, t.Vars, nil)
		}
		out[expand(name, t.Vars, nil)] = m
	}
	return out
}

// Each lists objects of a kind; each one gives its own manifests, with ${NAME} (its name) and the
// variables Vars reads from it.
type Each struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace"`
	// Vars: variable -> field path ("spec.url"); "|path" keeps a URL's path without its leading
	// slash ("https://host/group/app" -> "group/app").
	Vars      map[string]string `json:"vars,omitempty"`
	Manifests string            `json:"manifests"`
}

// Parse reads a configuration (YAML).
func Parse(s string) (*Config, error) {
	var c Config
	if err := yaml.UnmarshalStrict([]byte(s), &c); err != nil {
		return nil, err
	}
	if c.Selector == "" || c.Namespace == "" {
		return nil, fmt.Errorf("tenants: selector and namespace are required")
	}
	return &c, nil
}

// Tenant is one tenant found on the cluster.
type Tenant struct {
	ID string
	// Home is the namespace carrying the label (its settings are there).
	Home string
	// Namespace is where its flows are recorded and its EagleEye objects live.
	Namespace string
	Vars      map[string]string
}

// Lookups resolve what a template asks of the cluster: ${secret:ns/name/key}, ${route:ns[/name]}
// (the route's https URL; the first one of the namespace when no name is given).
type Lookups struct {
	Secret func(ns, name, key string) (string, error)
	Route  func(ns, name string) (string, error)
	// List returns the objects Each iterates over.
	List func(apiVersion, kind, ns string) ([]unstructured.Unstructured, error)
}

// Find returns the tenants (sorted by id). Several namespaces may carry the same id (a tenant's
// namespaces may all be labelled) and several may hold a settings ConfigMap: the tenant's home is the
// one whose settings have the most keys, and its variables are all its settings merged, the home's
// winning. settings maps a namespace to its settings ConfigMap's data.
func (c *Config) Find(labels map[string]map[string]string, settings map[string]map[string]string) []Tenant {
	byID := map[string]*Tenant{}
	withSettings := map[string][]string{}
	nss := make([]string, 0, len(labels))
	for ns := range labels {
		nss = append(nss, ns)
	}
	sort.Strings(nss)
	for _, ns := range nss {
		id := labels[ns][c.Selector]
		if id == "" {
			continue
		}
		if byID[id] == nil {
			byID[id] = &Tenant{ID: id, Home: ns}
		}
		if _, ok := settings[ns]; ok {
			withSettings[id] = append(withSettings[id], ns)
		}
	}
	for id, list := range withSettings {
		t := byID[id]
		home := list[0]
		for _, ns := range list[1:] {
			if len(settings[ns]) > len(settings[home]) {
				home = ns
			}
		}
		t.Home = home
		t.Vars = map[string]string{}
		for _, ns := range append(list, home) {
			for k, v := range settings[ns] {
				t.Vars[k] = v
			}
		}
	}
	out := make([]Tenant, 0, len(byID))
	for _, t := range byID {
		if t.Vars == nil {
			t.Vars = map[string]string{}
		}
		t.Vars["TENANT"] = t.ID
		t.Vars["TENANT_NAMESPACE"] = t.Home
		t.Namespace = expand(c.Namespace, t.Vars, nil)
		t.Vars["NAMESPACE"] = t.Namespace
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Render gives a tenant's objects, labelled with its id, and resolves its variables in t (what they
// look up in the cluster included, for its Pipelines' annotations). A lookup that fails is an
// error: the tenant is not set up half-way.
func (c *Config) Render(t *Tenant, lk Lookups) ([]*unstructured.Unstructured, error) {
	var errs []string
	resolve := func(kind, arg string) string {
		v, err := lookup(lk, kind, arg)
		if err != nil {
			errs = append(errs, err.Error())
		}
		return v
	}
	vars := map[string]string{}
	for k, v := range t.Vars {
		vars[k] = v
	}
	names := make([]string, 0, len(c.Vars))
	for k := range c.Vars {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		vars[k] = expand(c.Vars[k], vars, resolve)
	}
	t.Vars = vars
	objs, err := decode(expand(c.Manifests, t.Vars, resolve))
	if err != nil {
		return nil, fmt.Errorf("tenant %s: manifests: %w", t.ID, err)
	}
	for _, name := range c.Include {
		body, ok := c.Files[name]
		if !ok {
			return nil, fmt.Errorf("tenant %s: include %s: not in the configuration", t.ID, name)
		}
		more, err := decode(expand(body, t.Vars, resolve))
		if err != nil {
			return nil, fmt.Errorf("tenant %s: %s: %w", t.ID, name, err)
		}
		objs = append(objs, more...)
	}
	for _, e := range c.Each {
		if lk.List == nil {
			break
		}
		items, err := lk.List(e.APIVersion, e.Kind, expand(e.Namespace, t.Vars, nil))
		if err != nil {
			return nil, fmt.Errorf("tenant %s: list %s: %w", t.ID, e.Kind, err)
		}
		sort.Slice(items, func(i, j int) bool { return items[i].GetName() < items[j].GetName() })
		for _, it := range items {
			vars := map[string]string{}
			for k, v := range t.Vars {
				vars[k] = v
			}
			vars["NAME"] = it.GetName()
			for k, path := range e.Vars {
				vars[k] = field(it.Object, path)
			}
			more, err := decode(expand(e.Manifests, vars, resolve))
			if err != nil {
				return nil, fmt.Errorf("tenant %s: %s %s: %w", t.ID, e.Kind, it.GetName(), err)
			}
			objs = append(objs, more...)
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("tenant %s: %s", t.ID, strings.Join(errs, "; "))
	}
	for _, o := range objs {
		if o.GetNamespace() == "" { // namespaced kinds only: what has no namespace goes to the tenant's
			o.SetNamespace(t.Namespace)
		}
		l := o.GetLabels()
		if l == nil {
			l = map[string]string{}
		}
		l[LabelTenant] = t.ID
		l[LabelManaged] = Managed
		o.SetLabels(l)
	}
	return objs, nil
}

func lookup(lk Lookups, kind, arg string) (string, error) {
	parts := strings.Split(arg, "/")
	switch kind {
	case "secret":
		if len(parts) != 3 || lk.Secret == nil {
			return "", fmt.Errorf("${secret:%s}: want namespace/name/key", arg)
		}
		return lk.Secret(parts[0], parts[1], parts[2])
	case "route":
		if len(parts) > 2 || lk.Route == nil {
			return "", fmt.Errorf("${route:%s}: want namespace[/name]", arg)
		}
		name := ""
		if len(parts) == 2 {
			name = parts[1]
		}
		return lk.Route(parts[0], name)
	}
	return "", fmt.Errorf("${%s:%s}: unknown lookup", kind, arg)
}

// expand replaces ${VAR} and ${kind:arg} (a lookup, when resolve is given; its argument may itself
// hold ${VAR}s, expanded first). An unknown variable is kept as it is (a Tekton $(params.x) or a
// shell ${x} in a script stays untouched).
func expand(s string, vars map[string]string, resolve func(kind, arg string) string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "${")
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		// the matching brace, nested ${...} allowed inside a lookup's argument
		depth, j := 0, i+2
		for ; j < len(s); j++ {
			if strings.HasPrefix(s[j:], "${") {
				depth++
				j++
			} else if s[j] == '}' {
				if depth == 0 {
					break
				}
				depth--
			}
		}
		if j >= len(s) {
			b.WriteString(s[i:])
			return b.String()
		}
		inner := s[i+2 : j]
		if kind, arg, ok := strings.Cut(inner, ":"); ok && resolve != nil && (kind == "secret" || kind == "route") {
			b.WriteString(resolve(kind, expand(arg, vars, nil)))
		} else if v, ok := vars[inner]; ok {
			b.WriteString(v)
		} else {
			b.WriteString(s[i : j+1])
		}
		s = s[j+1:]
	}
}

// field reads a dotted path of an object ("spec.url"), with an optional "|path" filter.
func field(obj map[string]any, path string) string {
	path, filter, _ := strings.Cut(path, "|")
	var cur any = obj
	for _, p := range strings.Split(strings.TrimSpace(path), ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[p]
	}
	s, _ := cur.(string)
	switch strings.TrimSpace(filter) {
	case "path":
		if u, err := url.Parse(s); err == nil {
			return strings.Trim(u.Path, "/")
		}
	}
	return s
}

func decode(s string) ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	d := utilyaml.NewYAMLOrJSONDecoder(bytes.NewBufferString(s), 4096)
	for {
		u := &unstructured.Unstructured{}
		if err := d.Decode(&u.Object); err != nil {
			if err == io.EOF {
				return out, nil
			}
			return nil, err
		}
		if len(u.Object) == 0 {
			continue
		}
		if u.GetKind() == "" || u.GetName() == "" {
			return nil, fmt.Errorf("a manifest without kind or name")
		}
		out = append(out, u)
	}
}
