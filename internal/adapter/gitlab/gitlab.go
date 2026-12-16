// Package gitlab reads the changes of every app's GitLab project (read only): each merge request
// into the default branch is a Change (commits, merge, the commit it made), and the issues it
// closes are WorkItems of that change. A commit carrying an "Assisted-by:" trailer was made with an
// agent. Configured cluster-wide (Secret eagleeye-engine-gitlab: type, url, token).
package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/adapter"
	"github.com/openshiftkraft/eagleeye/internal/adapter/kube"
	"github.com/openshiftkraft/eagleeye/internal/correlate"
)

// LabelChange links a WorkItem to the Change that closes it.
const LabelChange = "eagleeye.io/change"

// Recent is how many merge requests per project are followed (most recently updated first).
const Recent = 20

type Adapter struct {
	Engine  string
	BaseURL string
	Token   string
	HTTP    *http.Client
	Resolve func(context.Context) (*correlate.Resolver, error)
	// PolicyFile, when set, is read from each app's default branch as its remediation policy
	// (.lightwell/policy.json: remediation_owner, approval).
	PolicyFile string
}

var _ adapter.Source = (*Adapter)(nil)

func (a *Adapter) Name() string { return "eagleeye-" + a.Engine }

func (a *Adapter) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.BaseURL, "/")+"/api/v4"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", a.Token)
	hc := a.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("gitlab GET %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type user struct {
	Username string `json:"username"`
	Name     string `json:"name"`
}

type project struct {
	DefaultBranch     string `json:"default_branch"`
	WebURL            string `json:"web_url"`
	PathWithNamespace string `json:"path_with_namespace"`
}

type mergeRequest struct {
	IID            int64      `json:"iid"`
	Title          string     `json:"title"`
	State          string     `json:"state"` // opened, merged, closed
	SourceBranch   string     `json:"source_branch"`
	TargetBranch   string     `json:"target_branch"`
	WebURL         string     `json:"web_url"`
	SHA            string     `json:"sha"`
	MergeCommitSHA string     `json:"merge_commit_sha"`
	SquashSHA      string     `json:"squash_commit_sha"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	MergedAt       *time.Time `json:"merged_at"`
	Labels         []string   `json:"labels"`
	Author         user       `json:"author"`
	MergedBy       *user      `json:"merged_by"`
	// merged by GitLab once its pipeline succeeded (auto-merge, set by MergedBy)
	MergeWhenPipelineSucceeds bool `json:"merge_when_pipeline_succeeds"`
}

type commit struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Message    string    `json:"message"`
	AuthorName string    `json:"author_name"`
	CreatedAt  time.Time `json:"created_at"`
	WebURL     string    `json:"web_url"`
}

type issue struct {
	IID       int64     `json:"iid"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	WebURL    string    `json:"web_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Author    user      `json:"author"`
}

// unchanged keeps what was read about a merge request or an issue (its commits, the issues it
// closes, its notes) until GitLab says it changed (updated_at): an unchanged one is not read again
// every round. Keyed by GitLab and path; one entry per object.
var unchanged sync.Map

type kept struct {
	version string
	value   any
}

// cachedGet reads path into out, or takes it from the last read while version is the same.
func cachedGet[T any](ctx context.Context, a *Adapter, path, version string, out *T) error {
	key := a.BaseURL + path
	if v, ok := unchanged.Load(key); ok && v.(kept).version == version {
		*out = v.(kept).value.(T)
		return nil
	}
	if err := a.get(ctx, path, out); err != nil {
		return err
	}
	unchanged.Store(key, kept{version: version, value: *out})
	return nil
}

var assisted = regexp.MustCompile(`(?mi)^Assisted-by:\s*(.+)$`)

// Actor of a commit: its author, an agent when the commit says it was assisted.
func commitActor(c commit) v1alpha1.Actor {
	if m := assisted.FindStringSubmatch(c.Message); m != nil {
		return v1alpha1.Actor{Kind: "agent", Who: strings.TrimSpace(m[1])}
	}
	return v1alpha1.Actor{Kind: "person", Who: c.AuthorName}
}

func mt(t *time.Time) *metav1.Time {
	if t == nil {
		return nil
	}
	m := metav1.NewTime(*t)
	return &m
}

func (a *Adapter) Observe(ctx context.Context) ([]client.Object, error) {
	res, err := a.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	// apps in parallel (a few at a time): a round takes about as long as the slowest app, not
	// the sum of every app's calls
	apps := res.Apps()
	outs := make([][]client.Object, len(apps))
	errs := make([]error, len(apps))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, app := range apps {
		if app.GitlabPath == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			outs[i], errs[i] = a.observeApp(ctx, app)
		}()
	}
	wg.Wait()
	var out []client.Object
	for i := range apps {
		if errs[i] != nil {
			return nil, errs[i]
		}
		out = append(out, outs[i]...)
	}
	return out, nil
}

// observeApp reads one app's project: its merge requests, their commits and closed issues, its
// policy file and releases.
func (a *Adapter) observeApp(ctx context.Context, app correlate.AppRef) ([]client.Object, error) {
	var out []client.Object
	p := "/projects/" + url.PathEscape(app.GitlabPath)
	var prj project
	if err := a.get(ctx, p, &prj); err != nil {
		return nil, err
	}
	var mrs []mergeRequest
	q := url.Values{"target_branch": {prj.DefaultBranch}, "state": {"all"}, "order_by": {"updated_at"},
		"per_page": {fmt.Sprint(Recent)}}
	if err := a.get(ctx, p+"/merge_requests?"+q.Encode(), &mrs); err != nil {
		return nil, err
	}
	// merged MRs into other branches (promotions): who merged them
	var others []mergeRequest
	if err := a.get(ctx, p+"/merge_requests?"+url.Values{"state": {"merged"}, "order_by": {"updated_at"},
		"per_page": {fmt.Sprint(Recent)}}.Encode(), &others); err != nil {
		return nil, err
	}
	for _, mr := range others {
		if mr.TargetBranch != prj.DefaultBranch {
			out = append(out, Objects(app, prj.WebURL, prj.DefaultBranch, mr, nil, nil)...)
		}
	}
	for _, mr := range mrs {
		var commits []commit
		version := mr.UpdatedAt.String() + mr.SHA + mr.State
		if err := cachedGet(ctx, a, fmt.Sprintf("%s/merge_requests/%d/commits", p, mr.IID), version, &commits); err != nil {
			return nil, err
		}
		var issues []issue
		if err := cachedGet(ctx, a, fmt.Sprintf("%s/merge_requests/%d/closes_issues", p, mr.IID), version, &issues); err != nil {
			return nil, err
		}
		objs := Objects(app, prj.WebURL, prj.DefaultBranch, mr, commits, issues)
		if mr.State == "merged" && mr.TargetBranch == prj.DefaultBranch {
			if lost, err := a.lost(ctx, p, prj, mr); err != nil {
				return nil, err
			} else if lost != nil {
				for _, o := range objs {
					if ch, ok := o.(*v1alpha1.Change); ok {
						ch.Status.Lost = lost
					}
				}
			}
		}
		out = append(out, objs...)
	}
	if a.PolicyFile != "" {
		pol, err := a.policy(ctx, p, prj.DefaultBranch)
		if err != nil {
			return nil, err
		}
		pol.URL = strings.TrimSuffix(prj.WebURL, "/") + "/-/blob/" + prj.DefaultBranch + "/" + a.PolicyFile
		o := &v1alpha1.App{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "App"},
			ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: app.Namespace}}
		o.Status.Policy = pol
		out = append(out, o)
	}
	items, err := a.issues(ctx, app, p, prj.PathWithNamespace)
	if err != nil {
		return nil, err
	}
	out = mergeIssues(out, items)
	rel, err := a.releases(ctx, app, p, prj.WebURL)
	if err != nil {
		return nil, err
	}
	out = append(out, rel...)
	return out, nil
}

// policy is the app's remediation policy file on its default branch.
func (a *Adapter) policy(ctx context.Context, p, branch string) (*v1alpha1.Policy, error) {
	b, err := a.raw(ctx, p+"/repository/files/"+url.QueryEscape(a.PolicyFile)+"/raw?ref="+url.QueryEscape(branch))
	if err != nil {
		return nil, err
	}
	if b == nil {
		return &v1alpha1.Policy{Error: "missing_or_unreadable"}, nil
	}
	var f struct {
		Owner    string `json:"remediation_owner"`
		Approval string `json:"approval"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return &v1alpha1.Policy{Error: "invalid_json"}, nil
	}
	switch {
	case f.Owner != "" && f.Owner != "ao" && f.Owner != "renovate",
		f.Approval != "" && f.Approval != "auto_approve" && f.Approval != "needs_approval":
		return &v1alpha1.Policy{Error: "invalid_schema"}, nil
	}
	return &v1alpha1.Policy{RemediationOwner: f.Owner, Approval: f.Approval, Valid: true}, nil
}

// contains caches whether a branch head holds a commit (project, head, commit): neither changes.
var contains sync.Map

// lostBy caches the push that rewrote a branch without a merged MR (project, merge commit).
var lostBy sync.Map

// lost is the push that rewrote the default branch without the MR's merge commit; nil while the
// branch holds it.
func (a *Adapter) lost(ctx context.Context, p string, prj project, mr mergeRequest) (*v1alpha1.Lost, error) {
	sha := mr.MergeCommitSHA
	if sha == "" {
		sha = mr.SquashSHA
	}
	if sha == "" || mr.MergedAt == nil {
		return nil, nil
	}
	if l, ok := lostBy.Load(p + "@" + sha); ok {
		return l.(*v1alpha1.Lost), nil
	}
	var br struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	if err := a.get(ctx, p+"/repository/branches/"+url.PathEscape(prj.DefaultBranch), &br); err != nil {
		return nil, err
	}
	if ok, err := a.holds(ctx, p, br.Commit.ID, sha); err != nil || ok {
		return nil, err
	}
	// the first push to the branch after the merge that left it without the commit
	var events []struct {
		CreatedAt time.Time `json:"created_at"`
		Author    user      `json:"author"`
		PushData  struct {
			Ref      string `json:"ref"`
			RefType  string `json:"ref_type"`
			CommitTo string `json:"commit_to"`
		} `json:"push_data"`
	}
	q := url.Values{"action": {"pushed"}, "sort": {"asc"}, "per_page": {"100"},
		"after": {mr.MergedAt.AddDate(0, 0, -1).Format("2006-01-02")}}
	if err := a.get(ctx, p+"/events?"+q.Encode(), &events); err != nil {
		return nil, err
	}
	l := &v1alpha1.Lost{}
	for _, e := range events {
		if e.PushData.Ref != prj.DefaultBranch || e.PushData.RefType != "branch" || e.PushData.CommitTo == "" || !e.CreatedAt.After(*mr.MergedAt) {
			continue
		}
		ok, err := a.holds(ctx, p, e.PushData.CommitTo, sha)
		if err != nil {
			return nil, err
		}
		if !ok {
			at := metav1.NewTime(e.CreatedAt)
			l = &v1alpha1.Lost{At: &at, By: e.Author.Username, Commit: e.PushData.CommitTo,
				URL: strings.TrimSuffix(prj.WebURL, "/") + "/-/commit/" + e.PushData.CommitTo}
			break
		}
	}
	if l.At != nil {
		lostBy.Store(p+"@"+sha, l)
	}
	return l, nil
}

// holds reports whether head has commit in its history.
func (a *Adapter) holds(ctx context.Context, p, head, commit string) (bool, error) {
	key := p + "@" + head + ">" + commit
	if v, ok := contains.Load(key); ok {
		return v.(bool), nil
	}
	var base struct {
		ID string `json:"id"`
	}
	q := url.Values{"refs[]": {head, commit}}
	if err := a.get(ctx, p+"/repository/merge_base?"+q.Encode(), &base); err != nil {
		return false, err
	}
	ok := base.ID == commit
	contains.Store(key, ok)
	return ok, nil
}

// raw reads a path as it is; nil when it does not exist.
func (a *Adapter) raw(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.BaseURL, "/")+"/api/v4"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", a.Token)
	hc := a.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("gitlab GET %s: %s", path, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// maxManifests keeps a Deployment well under the API server's object size limit.
const maxManifests = 256 * 1024

// branchReleases keeps what a branch head held: a commit does not change, by project and head.
var branchReleases sync.Map

// releases reads release.json and manifests/all.yaml at the head of each environment's branch.
func (a *Adapter) releases(ctx context.Context, app correlate.AppRef, p, webURL string) ([]client.Object, error) {
	if app.Flow == nil {
		return nil, nil
	}
	var out []client.Object
	for _, env := range app.Flow.Spec.Environments {
		// the branch its deployer reads, in its repository when that is another project here
		branch, p, webURL := env.Deploy.Ref["branch"], p, webURL
		if branch == "" {
			branch = "environment/" + env.Name
		}
		if prj := a.projectOf(env.Deploy.Ref["repoURL"]); prj != "" {
			p, webURL = "/projects/"+url.PathEscape(prj), strings.TrimRight(a.BaseURL, "/")+"/"+prj
		}
		body, err := a.raw(ctx, p+"/repository/branches/"+url.PathEscape(branch))
		if err != nil {
			return nil, err
		}
		if body == nil {
			continue
		}
		var b struct {
			Commit struct {
				ID string `json:"id"`
			} `json:"commit"`
		}
		if err := json.Unmarshal(body, &b); err != nil {
			return nil, err
		}
		rel, err := a.release(ctx, p, webURL, branch, b.Commit.ID)
		if err != nil {
			return nil, err
		}
		d := kube.Deployment(app.Namespace, app.Name+"-"+env.Name)
		d.Spec = v1alpha1.DeploymentSpec{App: app.Name, Environment: env.Name}
		d.Status.Release = rel
		out = append(out, d)
	}
	return out, nil
}

// projectOf is the project path of a repository URL on this GitLab, or "" for another host.
func (a *Adapter) projectOf(repoURL string) string {
	u, err := url.Parse(repoURL)
	b, err2 := url.Parse(a.BaseURL)
	if repoURL == "" || err != nil || err2 != nil || u.Host != b.Host {
		return ""
	}
	return strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
}

func (a *Adapter) release(ctx context.Context, p, webURL, branch, head string) (*v1alpha1.EnvironmentRelease, error) {
	key := p + "@" + branch + "@" + head
	if r, ok := branchReleases.Load(key); ok {
		return r.(*v1alpha1.EnvironmentRelease).DeepCopy(), nil
	}
	rel := &v1alpha1.EnvironmentRelease{Branch: branch, Head: head, HeadURL: webURL + "/-/commit/" + head}
	file := func(name string) ([]byte, error) {
		return a.raw(ctx, p+"/repository/files/"+url.PathEscape(name)+"/raw?ref="+head)
	}
	body, err := file("release.json")
	if err != nil {
		return nil, err
	}
	if body != nil {
		var f struct {
			DrySHA        string            `json:"drySha"`
			Images        map[string]string `json:"images"`
			ManifestsHash string            `json:"manifestsHash"`
		}
		if json.Unmarshal(body, &f) == nil {
			rel.DrySHA, rel.Images, rel.ManifestsHash = f.DrySHA, f.Images, f.ManifestsHash
			if f.DrySHA != "" {
				rel.CommitURL = webURL + "/-/commit/" + f.DrySHA
			}
		}
	}
	man, err := file("manifests/all.yaml")
	if err != nil {
		return nil, err
	}
	if len(man) <= maxManifests {
		rel.Manifests = string(man)
	}
	branchReleases.Store(key, rel.DeepCopy())
	return rel, nil
}

// ChangeName is the name the views and the other readers share for an app's merge request.
func ChangeName(app string, iid int64) string { return fmt.Sprintf("%s-mr-%d", app, iid) }

// Objects are the Change of one merge request and the WorkItems of the issues it closes.
func Objects(app correlate.AppRef, projectURL, defaultBranch string, mr mergeRequest, commits []commit, issues []issue) []client.Object {
	name := ChangeName(app.Name, mr.IID)
	labels := map[string]string{v1alpha1.LabelApp: app.Name}
	ch := &v1alpha1.Change{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "Change"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: app.Namespace, Labels: labels},
		Spec:       v1alpha1.ChangeSpec{Provider: "gitlab"}}
	created := metav1.NewTime(mr.CreatedAt)
	ch.Status.Title, ch.Status.SourceBranch, ch.Status.TargetBranch, ch.Status.MRState = mr.Title, mr.SourceBranch, mr.TargetBranch, mr.State
	ch.Status.StartedAt, ch.Status.FinishedAt = &created, mt(mr.MergedAt)
	ch.Status.Links = []v1alpha1.Link{{Kind: "mr", URL: mr.WebURL, Label: fmt.Sprintf("MR !%d", mr.IID)},
		{Kind: "project", URL: projectURL, Label: "GitLab"}}
	ch.Status.Identifiers = map[string]string{"iid": fmt.Sprint(mr.IID), "headSha": mr.SHA, "author": mr.Author.Username,
		"defaultBranch": defaultBranch}
	if len(mr.Labels) > 0 {
		ch.Status.Identifiers["labels"] = strings.Join(mr.Labels, ",")
	}
	ch.Status.State = map[string]v1alpha1.State{"merged": v1alpha1.Succeeded, "closed": v1alpha1.Failed}[mr.State]
	if ch.Status.State == "" {
		ch.Status.State = v1alpha1.Waiting
	}
	for i := len(commits) - 1; i >= 0; i-- { // GitLab lists newest first
		c := commits[i]
		ch.Status.Commits = append(ch.Status.Commits, v1alpha1.Commit{SHA: c.ID, Title: c.Title, URL: c.WebURL,
			At: metav1.NewTime(c.CreatedAt), Actor: commitActor(c)})
	}
	if mr.State == "merged" {
		by := ""
		if mr.MergedBy != nil {
			by = mr.MergedBy.Username
		}
		ch.Status.Merge = &v1alpha1.Merge{By: "person", Actor: by, At: mt(mr.MergedAt)}
		mergedBy := v1alpha1.Actor{Kind: "person", Who: by}
		if mr.MergeWhenPipelineSucceeds { // GitLab merged it when the pipeline succeeded: who set that is Actor
			ch.Status.Merge.By = "automation"
			mergedBy = v1alpha1.Actor{Kind: "platform", Who: "GitLab auto-merge"}
		}
		sha, title := mr.MergeCommitSHA, fmt.Sprintf("Merge branch '%s' into '%s'", mr.SourceBranch, mr.TargetBranch)
		if sha == "" && mr.SquashSHA != "" {
			sha, title = mr.SquashSHA, mr.Title
		}
		if sha == "" && len(commits) > 0 { // fast-forward: main is the branch's last commit
			sha, title = commits[0].ID, commits[0].Title
		}
		if sha != "" {
			at := created
			if mr.MergedAt != nil {
				at = metav1.NewTime(*mr.MergedAt)
			}
			ch.Status.MergeCommit = &v1alpha1.Commit{SHA: sha, URL: projectURL + "/-/commit/" + sha, Title: title,
				Actor: mergedBy, At: at}
			ch.Status.Identifiers["mergeCommitSha"] = sha
		}
	}
	out := []client.Object{ch}
	for _, is := range issues {
		wi := &v1alpha1.WorkItem{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "WorkItem"},
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-issue-%d", app.Name, is.IID), Namespace: app.Namespace,
				Labels: map[string]string{v1alpha1.LabelApp: app.Name, LabelChange: name}},
			Spec: v1alpha1.WorkItemSpec{Provider: "gitlab"}}
		at := metav1.NewTime(is.CreatedAt)
		wi.Status.Number, wi.Status.Role, wi.Status.Title, wi.Status.TicketState = fmt.Sprintf("#%d", is.IID), "child", is.Title, is.State
		wi.Status.StartedAt = &at
		wi.Status.Links = []v1alpha1.Link{{Kind: "issue", URL: is.WebURL, Label: fmt.Sprintf("#%d", is.IID)}}
		wi.Status.Identifiers = map[string]string{"author": is.Author.Username}
		wi.Status.State = v1alpha1.Running
		if is.State == "closed" {
			wi.Status.State = v1alpha1.Succeeded
		}
		out = append(out, wi)
	}
	return out
}

// note is a comment on an issue (system notes are GitLab's own: "mentioned in merge request !2").
type note struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	System    bool      `json:"system"`
	CreatedAt time.Time `json:"created_at"`
	Author    user      `json:"author"`
}

var (
	// mentionedIn is GitLab's system note when a merge request mentions an issue.
	mentionedIn = regexp.MustCompile(`mentioned in merge request (\S*)!(\d+)`)
	// slashCommand is a comment that is a command (/approve-plan, /tweak-plan ...), as people type them.
	slashCommand = regexp.MustCompile(`^\s*/([a-z][a-z0-9-]*)`)
)

// issues are the project's recently updated issues, with the merge requests that mention them and
// the slash commands people commented on them.
func (a *Adapter) issues(ctx context.Context, app correlate.AppRef, p, project string) ([]*v1alpha1.WorkItem, error) {
	var list []issue
	q := url.Values{"state": {"all"}, "order_by": {"updated_at"}, "per_page": {fmt.Sprint(Recent)}}
	if err := a.get(ctx, p+"/issues?"+q.Encode(), &list); err != nil {
		return nil, err
	}
	var out []*v1alpha1.WorkItem
	for _, is := range list {
		var notes []note
		if err := cachedGet(ctx, a, fmt.Sprintf("%s/issues/%d/notes?sort=asc&per_page=100", p, is.IID), is.UpdatedAt.String()+is.State, &notes); err != nil {
			return nil, err
		}
		wi := &v1alpha1.WorkItem{TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "WorkItem"},
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("%s-issue-%d", app.Name, is.IID), Namespace: app.Namespace,
				Labels: map[string]string{v1alpha1.LabelApp: app.Name}},
			Spec: v1alpha1.WorkItemSpec{Provider: "gitlab"}}
		at := metav1.NewTime(is.CreatedAt)
		s := &wi.Status
		s.Number, s.Role, s.Title, s.TicketState, s.StartedAt = fmt.Sprintf("#%d", is.IID), "child", is.Title, is.State, &at
		s.Links = []v1alpha1.Link{{Kind: "issue", URL: is.WebURL, Label: fmt.Sprintf("#%d", is.IID)}}
		s.Identifiers = map[string]string{"author": is.Author.Username}
		s.State = v1alpha1.Running
		if is.State == "closed" {
			s.State = v1alpha1.Succeeded
		}
		for _, n := range notes {
			if n.System {
				// a merge request of this project ("!2"), or of another ("group/project!2")
				if m := mentionedIn.FindStringSubmatch(n.Body); m != nil && (m[1] == "" || m[1] == project) && !slices.Contains(s.MentionedIn, "!"+m[2]) {
					s.MentionedIn = append(s.MentionedIn, "!"+m[2])
				}
				continue
			}
			s.Comments++
			if m := slashCommand.FindStringSubmatch(n.Body); m != nil {
				s.Commands = append(s.Commands, v1alpha1.Command{Command: m[1], By: n.Author.Username, At: metav1.NewTime(n.CreatedAt),
					URL: fmt.Sprintf("%s#note_%d", is.WebURL, n.ID)})
			}
		}
		out = append(out, wi)
	}
	return out, nil
}

// mergeIssues adds the project's issues to what its merge requests made: an issue a merge request
// closes is already there (with its change), and gains what the issue's notes say.
func mergeIssues(out []client.Object, items []*v1alpha1.WorkItem) []client.Object {
	for _, wi := range items {
		found := false
		for _, o := range out {
			if w, ok := o.(*v1alpha1.WorkItem); ok && w.Name == wi.Name && w.Namespace == wi.Namespace {
				w.Status.MentionedIn, w.Status.Commands, w.Status.Comments = wi.Status.MentionedIn, wi.Status.Commands, wi.Status.Comments
				found = true
			}
		}
		if !found {
			out = append(out, wi)
		}
	}
	return out
}
