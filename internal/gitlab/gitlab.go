// Package gitlab is the small GitLab v4 client onboarding needs: read an app repo's files, and
// propose its .eagleeye/ definition as a merge request.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/openshiftkraft/eagleeye/internal/onboard"
)

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

var _ onboard.Repo = (*Client)(nil)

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
		return fmt.Errorf("%s %s: %w", method, path, onboard.ErrNotFound)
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

// MergeRequest is what Propose opened.
type MergeRequest struct {
	IID    int64  `json:"iid"`
	WebURL string `json:"web_url"`
}

// Propose commits files (path -> content) on a new branch from target and opens a merge request.
// Existing files are updated, new ones created.
func (c *Client) Propose(ctx context.Context, p, target, branch, title string, files map[string]string) (MergeRequest, error) {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var actions []map[string]string
	for _, path := range paths {
		content := files[path]
		action := "create"
		if _, err := c.File(ctx, p, target, path); err == nil {
			action = "update"
		}
		actions = append(actions, map[string]string{"action": action, "file_path": path, "content": content})
	}
	if err := c.do(ctx, http.MethodPost, project(p)+"/repository/commits", map[string]any{
		"branch": branch, "start_branch": target, "commit_message": title, "actions": actions}, nil); err != nil {
		return MergeRequest{}, err
	}
	var mr MergeRequest
	err := c.do(ctx, http.MethodPost, project(p)+"/merge_requests", map[string]any{
		"source_branch": branch, "target_branch": target, "title": title,
		"description":          "Proposed by EagleEye onboarding: the app's `.eagleeye/` definition.",
		"remove_source_branch": true}, &mr)
	return mr, err
}
