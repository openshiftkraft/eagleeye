package promoter

import "testing"

func TestActivePR(t *testing.T) {
	cur := map[string]any{"id": "1", "state": "merged", "prCreationTime": "2026-12-17T12:27:06Z",
		"url": "https://gitlab.example/acme/acme-deployment/-/merge_requests/1"}
	// merged by the promoter: its history entry has only the merge time
	pr := activePR(map[string]any{"prMergeTime": "2026-12-17T12:27:14Z"}, cur, true)
	if pr["id"] != "1" || pr["url"] != cur["url"] || pr["prMergeTime"] != "2026-12-17T12:27:14Z" {
		t.Fatalf("promoter-merged: %v", pr)
	}
	// merged by a person: no history entry
	if pr := activePR(nil, cur, true); pr["id"] != "1" {
		t.Fatalf("person-merged: %v", pr)
	}
	// a newer promotion proposed: the current PR is that one's, not the active one's
	if pr := activePR(map[string]any{"prMergeTime": "x"}, cur, false); pr["id"] != nil {
		t.Fatalf("proposed: %v", pr)
	}
	// a history entry with its own id stays as it is
	if pr := activePR(map[string]any{"id": "7"}, cur, true); pr["id"] != "7" {
		t.Fatalf("own id: %v", pr)
	}
	// the environment's first render: no PR anywhere
	if pr := activePR(map[string]any{}, map[string]any{}, true); pr["id"] != nil {
		t.Fatalf("first render: %v", pr)
	}
}
