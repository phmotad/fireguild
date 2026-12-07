package forge

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type call struct {
	Method, Path, Auth string
	Body               map[string]any
}

// recorder answers each request with the next canned reply and records it.
func recorder(t *testing.T, replies ...string) (*httptest.Server, *[]call) {
	var calls []call
	i := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c := call{Method: r.Method, Path: r.URL.RequestURI(), Auth: r.Header.Get("Authorization") + r.Header.Get("PRIVATE-TOKEN")}
		if len(b) > 0 {
			if err := json.Unmarshal(b, &c.Body); err != nil {
				t.Errorf("body is not JSON: %s", b)
			}
		}
		calls = append(calls, c)
		reply := "{}"
		if i < len(replies) {
			reply = replies[i]
		}
		i++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestGitHub(t *testing.T) {
	srv, calls := recorder(t,
		`{"number":7,"html_url":"https://github.com/acme/skills/pull/7"}`,
		`{"state":"closed","merged":true,"merged_by":{"login":"octocat"}}`,
		`{}`, `{}`, `{}`)
	f, err := New(Config{Provider: GitHub, URL: "https://github.com/acme/skills.git", APIURL: srv.URL}, "tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pr, err := f.Open(ctx, "proposal/x", "main", "T", "B")
	if err != nil || pr.Number != 7 || !strings.HasSuffix(pr.URL, "/pull/7") {
		t.Fatalf("%+v %v", pr, err)
	}
	st, err := f.Status(ctx, 7)
	if err != nil || st.State != Merged || st.By != "octocat" {
		t.Fatalf("%+v %v", st, err)
	}
	if err := f.Merge(ctx, 7, "abc", "Publish x\n\nbody"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(ctx, 7, "no"); err != nil {
		t.Fatal(err)
	}
	c := *calls
	want := []string{"POST /repos/acme/skills/pulls", "GET /repos/acme/skills/pulls/7", "PUT /repos/acme/skills/pulls/7/merge",
		"POST /repos/acme/skills/issues/7/comments", "PATCH /repos/acme/skills/pulls/7"}
	for i, w := range want {
		if c[i].Method+" "+c[i].Path != w || c[i].Auth != "Bearer tok" {
			t.Errorf("call %d: %s %s (%s), want %s", i, c[i].Method, c[i].Path, c[i].Auth, w)
		}
	}
	if c[0].Body["head"] != "proposal/x" || c[0].Body["base"] != "main" || c[2].Body["sha"] != "abc" || c[2].Body["commit_title"] != "Publish x" || c[4].Body["state"] != "closed" {
		t.Fatalf("bodies: %+v", c)
	}
	if f.GitAuth() != basic("x-access-token", "tok") {
		t.Fatal("git auth")
	}
}

func TestGitLab(t *testing.T) {
	srv, calls := recorder(t, `{"iid":3,"web_url":"https://gitlab.com/acme/ai/skills/-/merge_requests/3"}`, `{"state":"opened"}`, `{}`)
	f, err := New(Config{Provider: GitLab, URL: "https://gitlab.com/acme/ai/skills.git", APIURL: srv.URL + "/api/v4"}, "tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if pr, err := f.Open(ctx, "proposal/x", "main", "T", "B"); err != nil || pr.Number != 3 {
		t.Fatalf("%+v %v", pr, err)
	}
	if st, err := f.Status(ctx, 3); err != nil || st.State != Open {
		t.Fatalf("%+v %v", st, err)
	}
	if err := f.Merge(ctx, 3, "abc", "m"); err != nil {
		t.Fatal(err)
	}
	c := *calls
	if c[0].Path != "/api/v4/projects/acme%2Fai%2Fskills/merge_requests" || c[0].Auth != "tok" || c[0].Body["source_branch"] != "proposal/x" {
		t.Fatalf("open: %+v", c[0])
	}
	if c[2].Method != http.MethodPut || c[2].Path != "/api/v4/projects/acme%2Fai%2Fskills/merge_requests/3/merge" || c[2].Body["sha"] != "abc" {
		t.Fatalf("merge: %+v", c[2])
	}
}

func TestAzure(t *testing.T) {
	srv, calls := recorder(t, `{"pullRequestId":42}`, `{"status":"abandoned","closedBy":{"uniqueName":"ana@acme.com"}}`, `{}`)
	f, err := New(Config{Provider: Azure, URL: "https://dev.azure.com/acme/Platform/_git/skills", APIURL: srv.URL}, "pat", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pr, err := f.Open(ctx, "proposal/x", "main", "T", "B")
	if err != nil || pr.Number != 42 || pr.URL != "https://dev.azure.com/acme/Platform/_git/skills/pullrequest/42" {
		t.Fatalf("%+v %v", pr, err)
	}
	if st, err := f.Status(ctx, 42); err != nil || st.State != Closed || st.By != "ana@acme.com" {
		t.Fatalf("%+v %v", st, err)
	}
	if err := f.Merge(ctx, 42, "abc", "m"); err != nil {
		t.Fatal(err)
	}
	c := *calls
	base := "/acme/Platform/_apis/git/repositories/skills/pullrequests"
	if c[0].Path != base+"?api-version=7.1" || c[0].Body["sourceRefName"] != "refs/heads/proposal/x" || c[0].Auth != basic("", "pat") {
		t.Fatalf("open: %+v", c[0])
	}
	if c[2].Method != http.MethodPatch || c[2].Path != base+"/42?api-version=7.1" || c[2].Body["status"] != "completed" ||
		c[2].Body["lastMergeSourceCommit"].(map[string]any)["commitId"] != "abc" {
		t.Fatalf("merge: %+v", c[2])
	}
}

func TestConfigErrors(t *testing.T) {
	for _, c := range []Config{
		{Provider: GitHub, URL: "git@github.com:acme/skills.git"},
		{Provider: GitHub, URL: "http://github.com/acme/skills"},
		{Provider: GitHub, URL: "https://github.com/acme"},
		{Provider: Azure, URL: "https://dev.azure.com/acme/skills"},
		{Provider: "bitbucket", URL: "https://bitbucket.org/acme/skills"},
	} {
		if _, err := New(c, "tok", nil); err == nil {
			t.Errorf("%+v should be refused", c)
		}
	}
	if _, err := New(Config{Provider: GitHub, URL: "https://github.com/acme/skills", TokenEnv: "X"}, "", nil); err == nil {
		t.Error("an empty token is refused")
	}
	f, err := New(Config{Provider: GitHub, URL: "https://ghe.acme.com/acme/skills"}, "t", nil)
	if err != nil || f.(*github).base != "https://ghe.acme.com/api/v3/repos/acme/skills" {
		t.Fatalf("GitHub Enterprise API base: %v", err)
	}
}

func TestConflictIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Head branch was modified"}`, http.StatusConflict)
	}))
	defer srv.Close()
	f, _ := New(Config{Provider: GitHub, URL: "https://github.com/acme/skills", APIURL: srv.URL}, "t", nil)
	if err := f.Merge(context.Background(), 1, "abc", "m"); err == nil || !strings.Contains(err.Error(), "cannot be merged") {
		t.Fatalf("got %v", err)
	}
}
