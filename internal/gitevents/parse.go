package gitevents

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Providers that send webhooks.
const (
	GitHub = "github"
	GitLab = "gitlab"
	Azure  = "azure"
)

// Providers lists them in the order the panel shows them.
var Providers = []string{GitHub, GitLab, Azure}

// ValidProvider reports whether p is a known provider.
func ValidProvider(p string) bool { return p == GitHub || p == GitLab || p == Azure }

// Setup says, for people, where to add the webhook and what to send.
var Setup = map[string]string{
	GitHub: "Repository or organization › Settings › Webhooks › Add webhook. Content type application/json, the secret below, event \"Pull requests\".",
	GitLab: "Project or group › Settings › Webhooks. The secret below as the secret token, trigger \"Merge request events\".",
	Azure:  "Project settings › Service hooks › Web Hooks, events \"Pull request created\" and \"Pull request updated\" (any change). Basic authentication: any user name, the secret below as the password.",
}

// MergedPR is what a webhook says about a pull request, the same for every
// provider: one that merged is summarized into memory; any links to the
// cards it names. Title and Body are masked before they are stored.
type MergedPR struct {
	Provider string `json:"provider"`
	// State is open, merged or closed (without merging).
	State        string `json:"state"`
	Repo         string `json:"repo"`     // normalized host/path, as projects store it
	RepoURL      string `json:"repo_url"` // web address of the repository
	Number       int    `json:"number"`
	Title        string `json:"title"`
	Body         string `json:"body,omitempty"`
	Author       string `json:"author,omitempty"`
	MergedBy     string `json:"merged_by,omitempty"`
	Source       string `json:"source,omitempty"` // branch merged
	Target       string `json:"target,omitempty"`
	URL          string `json:"url"`
	MergeSHA     string `json:"merge_sha,omitempty"`
	MergedAt     int64  `json:"merged_at,omitempty"`
	Additions    int    `json:"additions,omitempty"`
	Deletions    int    `json:"deletions,omitempty"`
	ChangedFiles int    `json:"changed_files,omitempty"`
	// FilesAPI is where the changed files are listed, on the provider's
	// API; the token of the hook, if any, is sent there.
	FilesAPI string `json:"files_api,omitempty"`
}

// Key identifies the merge: a pull request merges once, so a redelivery or
// a second event about it is a duplicate.
func (m MergedPR) Key() string { return m.Provider + "|" + m.Repo + "|" + strconv.Itoa(m.Number) }

// verify checks that the request comes from the provider: GitHub signs the
// body with the secret (HMAC-SHA256), GitLab sends the secret as a token,
// Azure DevOps as the password of basic authentication.
func verify(provider string, h http.Header, body []byte, secret string) bool {
	switch provider {
	case GitHub:
		sig, ok := strings.CutPrefix(h.Get("X-Hub-Signature-256"), "sha256=")
		got, err := hex.DecodeString(sig)
		if !ok || err != nil {
			return false
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		return hmac.Equal(got, mac.Sum(nil))
	case GitLab:
		return equal(h.Get("X-Gitlab-Token"), secret)
	case Azure:
		r := http.Request{Header: h}
		_, pass, ok := r.BasicAuth()
		return ok && equal(pass, secret)
	}
	return false
}

func equal(a, b string) bool { return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// States of a pull request.
const (
	StateOpen   = "open"
	StateMerged = "merged"
	StateClosed = "closed"
)

// parse reads a verified webhook. It returns the pull request, or nil and
// the reason the event is not about one's state (a ping, a label added).
func parse(provider string, h http.Header, body []byte) (*MergedPR, string, error) {
	switch provider {
	case GitHub:
		return parseGitHub(h, body)
	case GitLab:
		return parseGitLab(h, body)
	case Azure:
		return parseAzure(body)
	}
	return nil, "", fmt.Errorf("unknown provider %q", provider)
}

func parseGitHub(h http.Header, body []byte) (*MergedPR, string, error) {
	switch ev := h.Get("X-GitHub-Event"); ev {
	case "ping":
		return nil, "ping", nil
	case "pull_request":
	default:
		return nil, "event " + ev + " is not used", nil
	}
	var e struct {
		Action string `json:"action"`
		PR     struct {
			Number   int    `json:"number"`
			Title    string `json:"title"`
			Body     string `json:"body"`
			Merged   bool   `json:"merged"`
			HTMLURL  string `json:"html_url"`
			URL      string `json:"url"`
			MergeSHA string `json:"merge_commit_sha"`
			MergedAt string `json:"merged_at"`
			User     struct {
				Login string `json:"login"`
			} `json:"user"`
			MergedBy *struct {
				Login string `json:"login"`
			} `json:"merged_by"`
			Head struct {
				Ref string `json:"ref"`
			} `json:"head"`
			Base struct {
				Ref string `json:"ref"`
			} `json:"base"`
			Additions    int `json:"additions"`
			Deletions    int `json:"deletions"`
			ChangedFiles int `json:"changed_files"`
		} `json:"pull_request"`
		Repo struct {
			HTMLURL string `json:"html_url"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, "", fmt.Errorf("the body is not GitHub's JSON: %w", err)
	}
	state := ""
	switch e.Action {
	case "closed":
		state = StateClosed
		if e.PR.Merged {
			state = StateMerged
		}
	case "opened", "reopened", "edited", "synchronize", "ready_for_review", "converted_to_draft":
		state = StateOpen
	default:
		return nil, "pull request " + e.Action + " is not used", nil
	}
	m := &MergedPR{Provider: GitHub, State: state, Repo: normalizeRepo(e.Repo.HTMLURL), RepoURL: e.Repo.HTMLURL, Number: e.PR.Number,
		Title: e.PR.Title, Body: e.PR.Body, Author: e.PR.User.Login, Source: e.PR.Head.Ref, Target: e.PR.Base.Ref,
		URL: e.PR.HTMLURL, MergeSHA: e.PR.MergeSHA, MergedAt: unix(e.PR.MergedAt), Additions: e.PR.Additions,
		Deletions: e.PR.Deletions, ChangedFiles: e.PR.ChangedFiles}
	if e.PR.MergedBy != nil {
		m.MergedBy = e.PR.MergedBy.Login
	}
	if e.PR.URL != "" {
		m.FilesAPI = e.PR.URL + "/files?per_page=100"
	}
	return m, "", m.check()
}

func parseGitLab(h http.Header, body []byte) (*MergedPR, string, error) {
	if ev := h.Get("X-Gitlab-Event"); ev != "Merge Request Hook" && ev != "System Hook" {
		return nil, "event " + ev + " is not used", nil
	}
	var e struct {
		Kind string `json:"object_kind"`
		User struct {
			Username string `json:"username"`
		} `json:"user"`
		Project struct {
			ID     int    `json:"id"`
			WebURL string `json:"web_url"`
		} `json:"project"`
		MR struct {
			IID         int    `json:"iid"`
			Title       string `json:"title"`
			Description string `json:"description"`
			State       string `json:"state"`
			Action      string `json:"action"`
			URL         string `json:"url"`
			Source      string `json:"source_branch"`
			Target      string `json:"target_branch"`
			MergeSHA    string `json:"merge_commit_sha"`
			UpdatedAt   string `json:"updated_at"`
			LastCommit  struct {
				Author struct {
					Name string `json:"name"`
				} `json:"author"`
			} `json:"last_commit"`
		} `json:"object_attributes"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, "", fmt.Errorf("the body is not GitLab's JSON: %w", err)
	}
	if e.Kind != "merge_request" {
		return nil, "event " + e.Kind + " is not used", nil
	}
	state := ""
	switch e.MR.Action {
	case "merge":
		state = StateMerged
	case "close":
		state = StateClosed
	case "open", "reopen", "update":
		state = StateOpen
	default:
		return nil, "merge request " + firstNonEmpty(e.MR.Action, e.MR.State) + " is not used", nil
	}
	m := &MergedPR{Provider: GitLab, State: state, Repo: normalizeRepo(e.Project.WebURL), RepoURL: e.Project.WebURL, Number: e.MR.IID,
		Title: e.MR.Title, Body: e.MR.Description, Author: e.MR.LastCommit.Author.Name, MergedBy: e.User.Username,
		Source: e.MR.Source, Target: e.MR.Target, URL: e.MR.URL, MergeSHA: e.MR.MergeSHA, MergedAt: unix(e.MR.UpdatedAt)}
	if base := origin(e.Project.WebURL); base != "" && e.Project.ID > 0 {
		m.FilesAPI = fmt.Sprintf("%s/api/v4/projects/%d/merge_requests/%d/diffs?per_page=100", base, e.Project.ID, e.MR.IID)
	}
	return m, "", m.check()
}

func parseAzure(body []byte) (*MergedPR, string, error) {
	var e struct {
		EventType string `json:"eventType"`
		Resource  struct {
			ID          int    `json:"pullRequestId"`
			Status      string `json:"status"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Source      string `json:"sourceRefName"`
			Target      string `json:"targetRefName"`
			ClosedDate  string `json:"closedDate"`
			CreatedBy   struct {
				Name string `json:"displayName"`
			} `json:"createdBy"`
			ClosedBy struct {
				Name string `json:"displayName"`
			} `json:"closedBy"`
			LastMerge struct {
				ID string `json:"commitId"`
			} `json:"lastMergeCommit"`
			Repo struct {
				URL       string `json:"url"`
				WebURL    string `json:"webUrl"`
				RemoteURL string `json:"remoteUrl"`
			} `json:"repository"`
		} `json:"resource"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, "", fmt.Errorf("the body is not Azure DevOps' JSON: %w", err)
	}
	if !strings.HasPrefix(e.EventType, "git.pullrequest.") {
		return nil, "event " + e.EventType + " is not used", nil
	}
	r := e.Resource
	state := ""
	switch r.Status {
	case "completed":
		state = StateMerged
	case "abandoned":
		state = StateClosed
	case "active":
		state = StateOpen
	default:
		return nil, "pull request " + r.Status + " is not used", nil
	}
	web := firstNonEmpty(r.Repo.WebURL, r.Repo.RemoteURL)
	m := &MergedPR{Provider: Azure, State: state, Repo: normalizeRepo(firstNonEmpty(r.Repo.RemoteURL, r.Repo.WebURL)), RepoURL: web, Number: r.ID,
		Title: r.Title, Body: r.Description, Author: r.CreatedBy.Name, MergedBy: r.ClosedBy.Name,
		Source: strings.TrimPrefix(r.Source, "refs/heads/"), Target: strings.TrimPrefix(r.Target, "refs/heads/"),
		MergeSHA: r.LastMerge.ID, MergedAt: unix(r.ClosedDate)}
	if web != "" {
		m.URL = strings.TrimSuffix(web, "/") + "/pullrequest/" + strconv.Itoa(r.ID)
	}
	if r.Repo.URL != "" {
		m.FilesAPI = strings.TrimSuffix(r.Repo.URL, "/") + "/pullRequests/" + strconv.Itoa(r.ID) + "/iterations?api-version=7.1"
	}
	return m, "", m.check()
}

func (m *MergedPR) check() error {
	if m.Repo == "" || m.Number <= 0 || strings.TrimSpace(m.Title) == "" {
		return fmt.Errorf("the pull request has no repository, number or title")
	}
	return nil
}

func unix(s string) int64 {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Unix()
	}
	// GitLab: "2026-12-07 10:00:00 UTC"
	if t, err := time.Parse("2006-01-02 15:04:05 MST", s); err == nil {
		return t.Unix()
	}
	return 0
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
