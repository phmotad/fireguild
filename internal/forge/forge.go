// Package forge opens and decides pull requests on GitHub, GitLab and Azure
// Repos for an organization's skills repository.
//
// FireGuild only needs a handful of calls: open a pull request from a
// proposal branch, read its state, merge it, close it with a comment.
package forge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Providers.
const (
	GitHub = "github"
	GitLab = "gitlab"
	Azure  = "azure"
)

// State of a pull request.
const (
	Open   = "open"
	Merged = "merged"
	Closed = "closed"
)

// PR identifies a pull request.
type PR struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// Status is what the forge says about a pull request.
type Status struct {
	State string
	// By is who merged or closed it, as the forge names them.
	By string
}

// Forge is one hosted repository.
type Forge interface {
	Open(ctx context.Context, branch, base, title, body string) (PR, error)
	Status(ctx context.Context, n int) (Status, error)
	// Merge merges the pull request if its head is still headSHA.
	Merge(ctx context.Context, n int, headSHA, message string) error
	// Close closes the pull request without merging and leaves a comment.
	Close(ctx context.Context, n int, comment string) error
	Comment(ctx context.Context, n int, text string) error
	// GitAuth is the HTTP Authorization header value git uses to push and fetch.
	GitAuth() string
}

// Config describes a remote.
type Config struct {
	Provider string `yaml:"provider"`
	// URL is the https clone URL of the skills repository.
	URL string `yaml:"url"`
	// TokenEnv names the environment variable that holds the access token.
	TokenEnv string `yaml:"token_env"`
	// APIURL overrides the API base, for GitHub Enterprise or a
	// self-managed GitLab.
	APIURL string `yaml:"api_url"`
	// SyncInterval is how often FireGuild pulls main and checks open pull
	// requests (default 2m).
	SyncInterval time.Duration `yaml:"sync_interval"`
}

// New builds the forge client for a remote.
func New(c Config, token string, hc *http.Client) (Forge, error) {
	if token == "" {
		return nil, fmt.Errorf("the token variable %s is empty", c.TokenEnv)
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	u, err := url.Parse(strings.TrimSuffix(c.URL, "/"))
	if err != nil || u.Scheme != "https" && !(u.Scheme == "http" && isLocal(u.Hostname())) {
		return nil, fmt.Errorf("remote url must be an https clone URL, got %q", c.URL)
	}
	u.User = nil
	path := strings.Trim(strings.TrimSuffix(u.Path, ".git"), "/")
	api := strings.TrimSuffix(c.APIURL, "/")
	cl := client{hc: hc, token: token}
	switch c.Provider {
	case GitHub:
		owner, repo, ok := strings.Cut(path, "/")
		if !ok || strings.Contains(repo, "/") {
			return nil, fmt.Errorf("github url must be https://<host>/<owner>/<repo>, got %q", c.URL)
		}
		if api == "" {
			api = "https://api.github.com"
			if u.Host != "github.com" {
				api = u.Scheme + "://" + u.Host + "/api/v3"
			}
		}
		cl.base = api + "/repos/" + owner + "/" + repo
		cl.auth = func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		}
		return &github{client: cl}, nil
	case GitLab:
		if !strings.Contains(path, "/") {
			return nil, fmt.Errorf("gitlab url must be https://<host>/<group>/<project>, got %q", c.URL)
		}
		if api == "" {
			api = u.Scheme + "://" + u.Host + "/api/v4"
		}
		cl.base = api + "/projects/" + url.PathEscape(path)
		cl.auth = func(r *http.Request) { r.Header.Set("PRIVATE-TOKEN", token) }
		return &gitlab{client: cl, web: u.Scheme + "://" + u.Host + "/" + path}, nil
	case Azure:
		// https://dev.azure.com/<org>/<project>/_git/<repo>
		parts := strings.Split(path, "/")
		if len(parts) != 4 || parts[2] != "_git" {
			return nil, fmt.Errorf("azure url must be https://dev.azure.com/<org>/<project>/_git/<repo>, got %q", c.URL)
		}
		if api == "" {
			api = u.Scheme + "://" + u.Host
		}
		cl.base = api + "/" + parts[0] + "/" + parts[1] + "/_apis/git/repositories/" + parts[3]
		cl.auth = func(r *http.Request) { r.Header.Set("Authorization", basic("", token)) }
		return &azure{client: cl, web: u.Scheme + "://" + u.Host + "/" + path}, nil
	}
	return nil, fmt.Errorf("provider must be github, gitlab or azure, got %q", c.Provider)
}

func isLocal(host string) bool { return host == "127.0.0.1" || host == "localhost" || host == "::1" }

// ErrConflict is returned when a pull request cannot be merged as is.
var ErrConflict = errors.New("the pull request cannot be merged")

type client struct {
	hc    *http.Client
	base  string
	token string
	auth  func(*http.Request)
}

// call sends a JSON request and decodes a JSON answer into out (if not nil).
func (c client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.auth(req)
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotAcceptable {
		return fmt.Errorf("%w: %s %s: %d %s", ErrConflict, method, path, resp.StatusCode, short(b))
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, short(b))
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

func short(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func basic(user, token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+token))
}

// ---- GitHub ----

type github struct{ client }

func (g *github) GitAuth() string { return basic("x-access-token", g.token) }

func (g *github) Open(ctx context.Context, branch, base, title, body string) (PR, error) {
	var out struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	err := g.call(ctx, http.MethodPost, "/pulls", map[string]any{"title": title, "head": branch, "base": base, "body": body}, &out)
	return PR{Number: out.Number, URL: out.HTMLURL}, err
}

func (g *github) Status(ctx context.Context, n int) (Status, error) {
	var out struct {
		State    string `json:"state"`
		Merged   bool   `json:"merged"`
		MergedBy *struct {
			Login string `json:"login"`
		} `json:"merged_by"`
	}
	if err := g.call(ctx, http.MethodGet, fmt.Sprintf("/pulls/%d", n), nil, &out); err != nil {
		return Status{}, err
	}
	switch {
	case out.Merged:
		s := Status{State: Merged}
		if out.MergedBy != nil {
			s.By = out.MergedBy.Login
		}
		return s, nil
	case out.State == "closed":
		return Status{State: Closed}, nil
	}
	return Status{State: Open}, nil
}

func (g *github) Merge(ctx context.Context, n int, headSHA, message string) error {
	title, body, _ := strings.Cut(message, "\n")
	return g.call(ctx, http.MethodPut, fmt.Sprintf("/pulls/%d/merge", n), map[string]any{
		"merge_method": "merge", "sha": headSHA, "commit_title": title, "commit_message": strings.TrimSpace(body)}, nil)
}

func (g *github) Close(ctx context.Context, n int, comment string) error {
	if err := g.Comment(ctx, n, comment); err != nil {
		return err
	}
	return g.call(ctx, http.MethodPatch, fmt.Sprintf("/pulls/%d", n), map[string]any{"state": "closed"}, nil)
}

func (g *github) Comment(ctx context.Context, n int, text string) error {
	return g.call(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/comments", n), map[string]any{"body": text}, nil)
}

// ---- GitLab ----

type gitlab struct {
	client
	web string
}

func (g *gitlab) GitAuth() string { return basic("oauth2", g.token) }

func (g *gitlab) Open(ctx context.Context, branch, base, title, body string) (PR, error) {
	var out struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	err := g.call(ctx, http.MethodPost, "/merge_requests", map[string]any{
		"source_branch": branch, "target_branch": base, "title": title, "description": body, "remove_source_branch": true}, &out)
	return PR{Number: out.IID, URL: out.WebURL}, err
}

func (g *gitlab) Status(ctx context.Context, n int) (Status, error) {
	var out struct {
		State    string `json:"state"`
		MergedBy *struct {
			Username string `json:"username"`
		} `json:"merged_by"`
		ClosedBy *struct {
			Username string `json:"username"`
		} `json:"closed_by"`
	}
	if err := g.call(ctx, http.MethodGet, fmt.Sprintf("/merge_requests/%d", n), nil, &out); err != nil {
		return Status{}, err
	}
	switch out.State {
	case "merged":
		s := Status{State: Merged}
		if out.MergedBy != nil {
			s.By = out.MergedBy.Username
		}
		return s, nil
	case "closed":
		s := Status{State: Closed}
		if out.ClosedBy != nil {
			s.By = out.ClosedBy.Username
		}
		return s, nil
	}
	return Status{State: Open}, nil
}

func (g *gitlab) Merge(ctx context.Context, n int, headSHA, message string) error {
	return g.call(ctx, http.MethodPut, fmt.Sprintf("/merge_requests/%d/merge", n), map[string]any{
		"sha": headSHA, "merge_commit_message": message, "should_remove_source_branch": true}, nil)
}

func (g *gitlab) Close(ctx context.Context, n int, comment string) error {
	if err := g.Comment(ctx, n, comment); err != nil {
		return err
	}
	return g.call(ctx, http.MethodPut, fmt.Sprintf("/merge_requests/%d", n), map[string]any{"state_event": "close"}, nil)
}

func (g *gitlab) Comment(ctx context.Context, n int, text string) error {
	return g.call(ctx, http.MethodPost, fmt.Sprintf("/merge_requests/%d/notes", n), map[string]any{"body": text}, nil)
}

// ---- Azure Repos ----

type azure struct {
	client
	web string
}

const azureVersion = "api-version=7.1"

func (a *azure) GitAuth() string { return basic("fireguild", a.token) }

func (a *azure) Open(ctx context.Context, branch, base, title, body string) (PR, error) {
	var out struct {
		ID int `json:"pullRequestId"`
	}
	err := a.call(ctx, http.MethodPost, "/pullrequests?"+azureVersion, map[string]any{
		"sourceRefName": "refs/heads/" + branch, "targetRefName": "refs/heads/" + base, "title": title, "description": trim(body, 4000)}, &out)
	return PR{Number: out.ID, URL: fmt.Sprintf("%s/pullrequest/%d", a.web, out.ID)}, err
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (a *azure) Status(ctx context.Context, n int) (Status, error) {
	var out struct {
		Status   string `json:"status"`
		ClosedBy *struct {
			UniqueName string `json:"uniqueName"`
		} `json:"closedBy"`
	}
	if err := a.call(ctx, http.MethodGet, fmt.Sprintf("/pullrequests/%d?%s", n, azureVersion), nil, &out); err != nil {
		return Status{}, err
	}
	by := ""
	if out.ClosedBy != nil {
		by = out.ClosedBy.UniqueName
	}
	switch out.Status {
	case "completed":
		return Status{State: Merged, By: by}, nil
	case "abandoned":
		return Status{State: Closed, By: by}, nil
	}
	return Status{State: Open}, nil
}

// Merge asks Azure to complete the pull request. Completion runs in the
// background: the pull request may stay active for a moment, and a policy
// can still block it. Sync settles the proposal either way.
func (a *azure) Merge(ctx context.Context, n int, headSHA, message string) error {
	return a.call(ctx, http.MethodPatch, fmt.Sprintf("/pullrequests/%d?%s", n, azureVersion), map[string]any{
		"status":                "completed",
		"lastMergeSourceCommit": map[string]any{"commitId": headSHA},
		"completionOptions":     map[string]any{"mergeStrategy": "noFastForward", "mergeCommitMessage": message, "deleteSourceBranch": true},
	}, nil)
}

func (a *azure) Close(ctx context.Context, n int, comment string) error {
	if err := a.Comment(ctx, n, comment); err != nil {
		return err
	}
	return a.call(ctx, http.MethodPatch, fmt.Sprintf("/pullrequests/%d?%s", n, azureVersion), map[string]any{"status": "abandoned"}, nil)
}

func (a *azure) Comment(ctx context.Context, n int, text string) error {
	return a.call(ctx, http.MethodPost, fmt.Sprintf("/pullrequests/%d/threads?%s", n, azureVersion), map[string]any{
		"comments": []map[string]any{{"parentCommentId": 0, "content": text, "commentType": 1}}, "status": 1}, nil)
}
