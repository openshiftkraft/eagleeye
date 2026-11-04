package mcp

import (
	"encoding/base64"
	"testing"
)

func TestParseAudit(t *testing.T) {
	calls := ParseAudit([]string{
		`{"audit":"mcp","ts":"2026-11-03T20:00:00Z","method":"tools/call","user":"dev1","client":"claude-code","status":200,"tool":"gitlab_create_issue","server":"gitlab","duration_ms":120,"request_id":"r1"}`,
		`{"audit":"mcp","ts":"2026-11-03T20:01:00Z","method":"tools/call","denied_user":"viewer1","denied_client":"claude-code","status":403,"tool":"gitlab_create_issue","request_id":"r2"}`,
		`{"audit":"mcp","ts":"2026-11-03T20:02:00Z","method":"tools/list","request_id":"r3"}`,
		`not an audit line`,
	})
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2 (tools/call only)", len(calls))
	}
	if c := calls[0]; c.User != "dev1" || c.Status != 200 || c.DurationMs != 120 || c.Outcome() != "ok" {
		t.Errorf("first = %+v", c)
	}
	if c := calls[1]; c.User != "viewer1" || c.Outcome() != "refused" {
		t.Errorf("refused call = %+v, outcome %s", c, c.Outcome())
	}
	if (Call{Status: 200, Error: "NotFound"}).Outcome() != "tool-error" || (Call{Status: 429}).Outcome() != "rate-limited" {
		t.Error("outcomes")
	}
}

func TestSessionID(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"jti":"b1e99e70-8362"}`))
	if got := SessionID("eyJh." + payload + ".sig"); got != "b1e99e70" {
		t.Errorf("session = %q", got)
	}
}

func TestProjectOf(t *testing.T) {
	projects := map[string]bool{"eagleeye-samples/stock-service": true}
	c := &Call{ResultURL: "https://gitlab.example/eagleeye-samples/stock-service/-/merge_requests/4"}
	if p := projectOf(c, projects); p != "eagleeye-samples/stock-service" {
		t.Errorf("from result: %q", p)
	}
	c = &Call{Arguments: map[string]string{"project_id": "eagleeye-samples%2Fstock-service"}}
	if p := projectOf(c, projects); p != "eagleeye-samples/stock-service" {
		t.Errorf("from arguments: %q", p)
	}
	if p := projectOf(&Call{ResultURL: "https://gitlab.example/jc/stock-service/-/issues/1"}, projects); p != "" {
		t.Errorf("another project's call attributed to %q", p)
	}
}
