package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/decode"
)

func change(name, title, state string, at time.Time) *v1alpha1.Change {
	c := &v1alpha1.Change{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "build-t",
		Labels: map[string]string{v1alpha1.LabelApp: "svc"}}}
	c.Status.Title, c.Status.MRState, c.Status.StartedAt = title, state, &metav1.Time{Time: at}
	c.Status.Identifiers = map[string]string{"iid": name[len(name)-1:]}
	return c
}

// A dependency update the tool closed and replaced with a newer one (same title up to the version)
// is superseded by it; a closed update with no newer one is not.
func TestSupersededBy(t *testing.T) {
	now := time.Now()
	old := change("svc-mr-1", "[Lightwell] Update dependency com.h2database:h2 to 1.4.200.rhlw-00001 - autoclosed", "closed", now)
	newer := change("svc-mr-2", "[Lightwell] Update dependency com.h2database:h2 to 1.4.200.rhlw-00002", "opened", now.Add(time.Minute))
	other := change("svc-mr-3", "[Lightwell] Update dependency org.json:json to 20231013.rhlw-00001", "opened", now.Add(2*time.Minute))
	c := fake.NewClientBuilder().WithScheme(decode.Scheme).WithObjects(old, newer, other).Build()
	ix, err := load(context.Background(), c, "")
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := get[*v1alpha1.Change](ix, "build-t", "Change/svc-mr-1")
	if n := ix.supersededBy(ch, "1.4.200.rhlw-00001"); n == nil || n.Name != "svc-mr-2" {
		t.Errorf("superseded by %v, want svc-mr-2", n)
	}
	ch2, _ := get[*v1alpha1.Change](ix, "build-t", "Change/svc-mr-2")
	if n := ix.supersededBy(ch2, "1.4.200.rhlw-00002"); n != nil {
		t.Errorf("the newest update is superseded by %s", n.Name)
	}
}

// A campaign remediating a package on an app blocks another on the same app and package, whichever
// advisory it starts from; a finished one, another app or another package does not.
func TestRunningFor(t *testing.T) {
	adv := func(name, cve, pkg string) *v1alpha1.Advisory {
		a := &v1alpha1.Advisory{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "eagleeye-security"}}
		a.Status.CVE, a.Status.Package = cve, pkg
		return a
	}
	const h2 = "pkg:maven/com.h2database/h2"
	c := fake.NewClientBuilder().WithScheme(decode.Scheme).WithObjects(
		adv("a1", "CVE-2022-23221", h2), adv("a2", "CVE-2022-45868", h2), adv("a3", "CVE-2022-42889", "pkg:maven/org.apache.commons/commons-text")).Build()
	ix, err := load(context.Background(), c, "")
	if err != nil {
		t.Fatal(err)
	}
	campaign := func(name, adv, phase string) dCampaign {
		return dCampaign{Name: name, Spec: map[string]any{"advisories": []string{adv}},
			Status: map[string]any{"targets": []dTarget{{App: "svc~build-t", Phase: phase}}}}
	}
	v := &dCveView{Campaigns: []dCampaign{campaign("running", "cve-2022-23221", "review"), campaign("done", "cve-2022-42889", "patched")}}
	err = ix.runningFor(v, h2, "svc~build-t")
	if !apierrors.IsConflict(err) || apierrors.ReasonForError(err) != metav1.StatusReasonConflict {
		t.Fatalf("err = %v, want a conflict", err)
	}
	if se, _ := err.(*apierrors.StatusError); se.ErrStatus.Code != http.StatusConflict ||
		se.ErrStatus.Message != "svc already has a campaign remediating com.h2database/h2: running" {
		t.Errorf("status = %+v", se.ErrStatus)
	}
	if err := ix.runningFor(v, h2, "other~build-t"); err != nil {
		t.Errorf("another app: %v", err)
	}
	if err := ix.runningFor(v, "pkg:maven/org.apache.commons/commons-text", "svc~build-t"); err != nil {
		t.Errorf("a finished campaign: %v", err)
	}
}

// A promotion whose gates hold on a branch the tool does not merge itself (Waiting) waits for a
// person: not auto-merged, with its merge request.
func TestPendingWaitsForPerson(t *testing.T) {
	p := &v1alpha1.Promotion{ObjectMeta: metav1.ObjectMeta{Name: "svc-e726cd8-prod", Namespace: "build-t"}}
	p.Spec.App, p.Spec.To = "svc", "prod"
	p.Status.State = v1alpha1.Waiting
	p.Status.Execution = &v1alpha1.Execution{ID: "!4", URL: "https://gitlab/acme/acme-deployment/-/merge_requests/4"}
	c := fake.NewClientBuilder().WithScheme(decode.Scheme).WithObjects(p).Build()
	ix, err := load(context.Background(), c, "")
	if err != nil {
		t.Fatal(err)
	}
	pd := ix.pending("build-t", "svc", "prod")
	if pd == nil || pd.AutoMerge || pd.WaitingFor != "a person to merge it" || pd.MR.IID != "4" {
		t.Errorf("pending = %+v", pd)
	}
}

// A campaign started outside EagleEye is titled by the advisories on the package its run names.
func TestAdvisoriesOnPackage(t *testing.T) {
	adv := func(name, ns, cve, pkg string) *v1alpha1.Advisory {
		a := &v1alpha1.Advisory{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
		a.Status.CVE, a.Status.Package = cve, pkg
		return a
	}
	c := fake.NewClientBuilder().WithScheme(decode.Scheme).WithObjects(
		adv("a1", "build-t", "CVE-2022-45688", "pkg:maven/org.json/json"),
		adv("a2", "build-t", "CVE-2022-45688", "pkg:maven/org.json/json"),
		adv("a3", "build-t", "CVE-2022-23221", "pkg:maven/com.h2database/h2"),
		adv("a4", "build-other", "CVE-2099-0001", "pkg:maven/org.json/json")).Build()
	ix, err := load(context.Background(), c, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := ix.advisoriesOnPackage("build-t", "org.json", "json"); len(got) != 1 || got[0] != "cve-2022-45688" {
		t.Errorf("advisories = %v", got)
	}
	if got := ix.advisoriesOnPackage("build-t", "", ""); len(got) != 0 {
		t.Errorf("no package: %v", got)
	}
}
