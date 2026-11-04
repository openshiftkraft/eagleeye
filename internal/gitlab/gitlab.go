// Package gitlab is the small GitLab v4 client onboarding needs (with the onboarding bot's token):
// read a project, give it a project access token and a webhook, create and protect branches, and
// propose files as a merge request. Every write can be repeated: what exists is kept or updated.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// ErrNotFound is GitLab's 404.
var ErrNotFound = errors.New("not found")

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func project(p string) string { return "/projects/" + url.PathEscape(p) }

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+"/api/v4"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	h := c.HTTP
	if h == nil {
		h = http.DefaultClient
	}
	res, err := h.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s %s: %w", method, path, ErrNotFound)
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("gitlab %s %s: %s %s", method, path, res.Status, strings.TrimSpace(string(b)))
	}
	switch o := out.(type) {
	case nil:
	case *[]byte:
		*o = b
	default:
		return json.Unmarshal(b, out)
	}
	return nil
}

// Project is what onboarding needs of a GitLab project.
type Project struct {
	ID                int64  `json:"id"`
	Path              string `json:"path"`
	PathWithNamespace string `json:"path_with_namespace"`
	DefaultBranch     string `json:"default_branch"`
	WebURL            string `json:"web_url"`
	Namespace         struct {
		FullPath string `json:"full_path"`
	} `json:"namespace"`
}

// Project reads a project by its path.
func (c *Client) Project(ctx context.Context, p string) (Project, error) {
	var out Project
	err := c.do(ctx, http.MethodGet, project(p), nil, &out)
	return out, err
}

// File reads a file of the repo at ref.
func (c *Client) File(ctx context.Context, p, ref, path string) ([]byte, error) {
	var b []byte
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/repository/files/%s/raw?ref=%s", project(p), url.PathEscape(path), url.QueryEscape(ref)), nil, &b)
	return b, err
}

// Commit returns the commit ref points to.
func (c *Client) Commit(ctx context.Context, p, ref string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/repository/commits/%s", project(p), url.PathEscape(ref)), nil, &out)
	return out.ID, err
}

// ProjectAccessToken creates a project access token (Maintainer, api and write_repository, a year).
func (c *Client) ProjectAccessToken(ctx context.Context, p, name string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	err := c.do(ctx, http.MethodPost, project(p)+"/access_tokens", map[string]any{
		"name": name, "access_level": 40, "scopes": []string{"api", "read_repository", "write_repository"},
		"expires_at": time.Now().AddDate(0, 0, 360).Format("2006-01-02")}, &out)
	return out.Token, err
}

// Hook registers a project webhook (push, merge request and comment events) unless one with that
// URL exists. It reports whether it added one.
func (c *Client) Hook(ctx context.Context, p, hookURL, secret string) (bool, error) {
	var hooks []struct {
		URL string `json:"url"`
	}
	if err := c.do(ctx, http.MethodGet, project(p)+"/hooks", nil, &hooks); err != nil {
		return false, err
	}
	for _, h := range hooks {
		if h.URL == hookURL {
			return false, nil
		}
	}
	return true, c.do(ctx, http.MethodPost, project(p)+"/hooks", map[string]any{"url": hookURL, "token": secret,
		"push_events": true, "merge_requests_events": true, "note_events": true, "enable_ssl_verification": false}, nil)
}

// Branch creates branch from the default branch with a commit of its own (so that branches made
// together still differ), unless it exists, then protects it: merge only. It reports whether it
// created the branch.
func (c *Client) Branch(ctx context.Context, p, from, branch string) (bool, error) {
	created := false
	if _, err := c.Commit(ctx, p, branch); errors.Is(err, ErrNotFound) {
		err := c.do(ctx, http.MethodPost, project(p)+"/repository/commits", map[string]any{
			"branch": branch, "start_branch": from, "commit_message": "Start branch " + branch,
			"actions": []map[string]string{{"action": "create", "file_path": "manifests/.keep", "content": branch + "\n"}}}, nil)
		if err != nil {
			return false, err
		}
		created = true
	} else if err != nil {
		return false, err
	}
	enc := url.PathEscape(branch)
	if err := c.do(ctx, http.MethodGet, project(p)+"/protected_branches/"+enc, nil, nil); errors.Is(err, ErrNotFound) {
		return created, c.do(ctx, http.MethodPost, fmt.Sprintf("%s/protected_branches?name=%s&push_access_level=0&merge_access_level=40",
			project(p), url.QueryEscape(branch)), nil, nil)
	} else if err != nil {
		return created, err
	}
	return created, nil
}

// MergeRequest is what Propose opened (or found open).
type MergeRequest struct {
	IID    int64  `json:"iid"`
	WebURL string `json:"web_url"`
}

// Propose commits files (path -> content) on branch (made from target when missing) and opens a
// merge request into target, or returns the one already open. Existing files are updated, new ones
// created; a repeated proposal adds a commit only when something changed.
func (c *Client) Propose(ctx context.Context, p, target, branch, title, description string, files map[string]string) (MergeRequest, error) {
	start := target
	exists := false
	if _, err := c.Commit(ctx, p, branch); err == nil {
		start, exists = branch, true
	} else if !errors.Is(err, ErrNotFound) {
		return MergeRequest{}, err
	}
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var actions []map[string]string
	for _, path := range paths {
		content := files[path]
		action := "create"
		if cur, err := c.File(ctx, p, start, path); err == nil {
			if string(cur) == content {
				continue // already there
			}
			action = "update"
		}
		actions = append(actions, map[string]string{"action": action, "file_path": path, "content": content})
	}
	if len(actions) > 0 || !exists {
		body := map[string]any{"branch": branch, "commit_message": title, "actions": actions}
		if !exists {
			body["start_branch"] = target
		}
		if err := c.do(ctx, http.MethodPost, project(p)+"/repository/commits", body, nil); err != nil {
			return MergeRequest{}, err
		}
	}
	var open []MergeRequest
	q := url.Values{"state": {"opened"}, "source_branch": {branch}, "target_branch": {target}}
	if err := c.do(ctx, http.MethodGet, project(p)+"/merge_requests?"+q.Encode(), nil, &open); err != nil {
		return MergeRequest{}, err
	}
	if len(open) > 0 {
		return open[0], nil
	}
	var mr MergeRequest
	err := c.do(ctx, http.MethodPost, project(p)+"/merge_requests", map[string]any{
		"source_branch": branch, "target_branch": target, "title": title, "description": description,
		"remove_source_branch": true}, &mr)
	return mr, err
}
