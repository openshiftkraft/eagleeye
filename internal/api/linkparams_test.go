package api

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
)

func TestLinkParams(t *testing.T) {
	start := time.Date(2026, 12, 17, 10, 46, 0, 0, time.UTC)
	end := start.Add(4 * time.Minute)
	now := start.Add(time.Hour)
	r := &v1alpha1.Run{}
	r.Spec.Inputs = map[string]string{"run-id": "i1"}
	if p := linkParams(r, now); p["run-id"] != "i1" || p["run.start-ms"] != "" {
		t.Fatalf("not started: %v", p)
	}
	r.Status.StartedAt = &metav1.Time{Time: start}
	p := linkParams(r, now)
	if p["run.start-ms"] != "1797504300000" || p["run.end-ms"] != "1797508260000" {
		t.Fatalf("running: %v", p)
	}
	r.Status.FinishedAt = &metav1.Time{Time: end}
	p = linkParams(r, now)
	if p["run.end-ms"] != "1797504900000" {
		t.Fatalf("finished: %v", p)
	}
	if u := withParams("q&start=${run.start-ms}&end=${run.end-ms}", p); u != "q&start=1797504300000&end=1797504900000" {
		t.Fatalf("link: %s", u)
	}
}
