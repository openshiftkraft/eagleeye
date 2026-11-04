// Package templates projects the onboarding template catalog (OpenShift Templates labelled
// eagleeye.io/template) into a Flow, so the Flows page shows end to end what an onboarded app's
// delivery does: the build template's Pipeline, then for each environment of the promotion
// template's PromotionStrategy, its promotion (the gates Pipeline), the merge (by the tool, or a
// person), its verification (the verify template's Pipeline). The Pipelines are those the templates
// put in the app's repo; they are drawn by the Tekton projection (internal/flowsource/tekton).
package templates

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/flowsource/tekton"
	"github.com/openshiftkraft/eagleeye/internal/onboarding"
)

// Source labels the Flows this package writes; Name is the end-to-end flow's name.
const (
	Source = "template-flows"
	Name   = "delivery-kit"
)

type tmpl struct {
	name, kind string
	params     map[string]string // defaults, to show ${ENV_1} as dev
	pipelines  []unstructured.Unstructured
	strategy   map[string]any
}

var param = regexp.MustCompile(`\$\{\{?([A-Z0-9_]+)\}?\}`)

// read takes a template's defaults, the Pipelines among its repo files, its PromotionStrategy.
func read(t unstructured.Unstructured) tmpl {
	out := tmpl{name: t.GetName(), kind: t.GetAnnotations()[onboarding.AnnKind], params: map[string]string{}}
	ps, _, _ := unstructured.NestedSlice(t.Object, "parameters")
	for _, x := range ps {
		m, _ := x.(map[string]any)
		name, _ := m["name"].(string)
		v, _ := m["value"].(string)
		if v == "" {
			v = "<" + strings.ToLower(name) + ">"
		}
		out.params[name] = v
	}
	fill := func(s string) string {
		return param.ReplaceAllStringFunc(s, func(r string) string {
			if v, ok := out.params[param.FindStringSubmatch(r)[1]]; ok {
				return v
			}
			return r
		})
	}
	objs, _, _ := unstructured.NestedSlice(t.Object, "objects")
	for _, x := range objs {
		o, _ := x.(map[string]any)
		u := unstructured.Unstructured{Object: o}
		switch {
		case u.GetKind() == "ConfigMap" && hasKey(u.GetAnnotations(), onboarding.AnnRepoDir):
			data, _, _ := unstructured.NestedStringMap(o, "data")
			files := make([]string, 0, len(data))
			for f := range data {
				files = append(files, f)
			}
			sort.Strings(files)
			for _, f := range files {
				var p map[string]any
				if !strings.HasSuffix(f, ".yaml") || yaml.Unmarshal([]byte(fill(data[f])), &p) != nil || p["kind"] != "Pipeline" {
					continue
				}
				out.pipelines = append(out.pipelines, unstructured.Unstructured{Object: p})
			}
		case u.GetKind() == "PromotionStrategy":
			b, _ := json.Marshal(o)
			var s map[string]any
			_ = json.Unmarshal([]byte(fill(string(b))), &s)
			out.strategy = s
		}
	}
	return out
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

// stagePipeline is a copy of p as one stage of the end-to-end flow: its tasks renamed with prefix
// (a Pipeline repeated per environment), shown under phase, after a wait when waitsFor is set.
func stagePipeline(p unstructured.Unstructured, name, title string, stage int, phase, prefix, waitsFor string) unstructured.Unstructured {
	tasks, _, _ := unstructured.NestedSlice(p.Object, "spec", "tasks")
	finally, _, _ := unstructured.NestedSlice(p.Object, "spec", "finally")
	rename := map[string]string{}
	for _, x := range append(append([]any{}, tasks...), finally...) {
		m, _ := x.(map[string]any)
		if n, _ := m["name"].(string); n != "" {
			rename[n] = prefix + n
		}
	}
	b, _ := json.Marshal(map[string]any{"tasks": tasks, "finally": finally})
	s := string(b)
	for old, nu := range rename {
		s = strings.ReplaceAll(s, "$(tasks."+old+".", "$(tasks."+nu+".")
	}
	var spec map[string]any
	_ = json.Unmarshal([]byte(s), &spec)
	var ids []string
	for _, key := range []string{"tasks", "finally"} {
		list, _ := spec[key].([]any)
		for _, x := range list {
			m, _ := x.(map[string]any)
			old, _ := m["name"].(string)
			if _, ok := m["displayName"]; !ok {
				m["displayName"] = tekton.Words(old)
			}
			m["name"] = rename[old]
			ids = append(ids, rename[old])
			if ra, ok := m["runAfter"].([]any); ok {
				for i, r := range ra {
					if rs, _ := r.(string); rename[rs] != "" {
						ra[i] = rename[rs]
					}
				}
			}
		}
	}
	params, _, _ := unstructured.NestedSlice(p.Object, "spec", "params")
	out := unstructured.Unstructured{Object: map[string]any{"apiVersion": "tekton.dev/v1", "kind": "Pipeline",
		"metadata": map[string]any{"name": name},
		"spec":     map[string]any{"displayName": title, "params": params, "tasks": spec["tasks"], "finally": spec["finally"]}}}
	ann := map[string]string{tekton.AnnFlow: Name, tekton.AnnStage: fmt.Sprint(stage), tekton.AnnPhases: phase + ": " + strings.Join(ids, ", ")}
	if waitsFor != "" {
		ann[tekton.AnnWaitsFor] = waitsFor
	}
	out.SetAnnotations(ann)
	return out
}

// Flows reads the catalog of namespace ns and returns its end-to-end flow (none when the catalog
// has no build template).
func Flows(ctx context.Context, c client.Reader, ns string) ([]*v1alpha1.Flow, error) {
	l := &unstructured.UnstructuredList{}
	l.SetGroupVersionKind(onboarding.TemplateGVK.GroupVersion().WithKind("TemplateList"))
	if err := c.List(ctx, l, client.InNamespace(ns), client.MatchingLabels{onboarding.LabelTemplate: "true"}); err != nil {
		return nil, err
	}
	sort.Slice(l.Items, func(i, j int) bool { return l.Items[i].GetName() < l.Items[j].GetName() })
	byKind := map[string]tmpl{}
	for _, t := range l.Items {
		r := read(t)
		if _, seen := byKind[r.kind]; !seen && (len(r.pipelines) > 0 || r.strategy != nil) {
			byKind[r.kind] = r // the first template of each kind (by name) stands for it
		}
	}
	build, promo, verify := byKind["build"], byKind["promotion"], byKind["verify"]
	if len(build.pipelines) == 0 {
		return nil, nil
	}
	var pls []unstructured.Unstructured
	stage := 1
	pls = append(pls, stagePipeline(build.pipelines[0], "build", "Build", stage, "Build", "", ""))
	var used []string
	for _, t := range []tmpl{build, promo, verify} {
		if t.name != "" {
			used = append(used, t.name)
		}
	}
	envs, _, _ := unstructured.NestedSlice(promo.strategy, "spec", "environments")
	for i, e := range envs {
		m, _ := e.(map[string]any)
		branch, _ := m["branch"].(string)
		env := branch[strings.LastIndex(branch, "/")+1:]
		auto, ok := m["autoMerge"].(bool)
		auto = auto || !ok
		up := strings.ToUpper(env)
		merge := "Merge to " + up + " by a person"
		if auto {
			merge = "Merge to " + up + " by GitOps Promoter"
		}
		if len(promo.pipelines) > 0 {
			stage++
			from := "Promotion MR to " + up
			if i == 0 {
				from = "Hydrated release: promotion MR to " + up
			}
			pls = append(pls, stagePipeline(promo.pipelines[0], env+"-gates", "Gates "+up, stage, up, env+"-gates-", from))
		}
		if len(verify.pipelines) > 0 {
			stage++
			pls = append(pls, stagePipeline(verify.pipelines[0], env+"-verify", "Verify "+up, stage, up, env+"-verify-", merge))
		}
	}
	flows := tekton.Project(pls, func(string, map[string]any) *tekton.TaskInfo { return nil })
	for _, f := range flows {
		f.Namespace = ns
		f.Labels = map[string]string{v1alpha1.LabelSource: Source}
		f.Spec.Title = "Delivery kit: " + strings.Join(used, ", ")
		f.Spec.Source = "onboarding templates"
	}
	return flows, nil
}
