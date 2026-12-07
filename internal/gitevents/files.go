package gitevents

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/phmotad/fireguild/internal/store"
)

var normalizeRepo = store.NormalizeRepo

// File is one changed file of a merged pull request.
type File struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"` // before a rename
	Status    string `json:"status,omitempty"`   // added, modified, removed, renamed
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Patch     string `json:"-"`
}

// Limits of what is read from the provider and sent to a model.
const (
	maxFiles     = 100
	maxPatch     = 4000  // per file
	maxPatches   = 24000 // in all
	maxAPIAnswer = 8 << 20
)

// origin is scheme://host of an address.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// safeAPI accepts https, and http only on this machine (tests, a local
// GitLab): the token must not travel in clear text.
func safeAPI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	h := u.Hostname()
	return u.Scheme == "https" || u.Scheme == "http" && (h == "127.0.0.1" || h == "localhost" || h == "::1")
}

// files lists the changed files. GitHub answers for public repositories
// without a token; GitLab and Azure DevOps need one.
func (s *Service) files(ctx context.Context, m MergedPR, token string) ([]File, error) {
	if m.FilesAPI == "" {
		return nil, nil
	}
	if !safeAPI(m.FilesAPI) {
		return nil, fmt.Errorf("the provider's API address %q is not https", origin(m.FilesAPI))
	}
	if token == "" && m.Provider != GitHub {
		return nil, nil
	}
	switch m.Provider {
	case GitHub:
		var out []struct {
			Filename  string `json:"filename"`
			Previous  string `json:"previous_filename"`
			Status    string `json:"status"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
			Patch     string `json:"patch"`
		}
		if err := s.get(ctx, m.Provider, m.FilesAPI, token, &out); err != nil {
			return nil, err
		}
		files := make([]File, 0, len(out))
		for _, f := range out {
			files = append(files, File{Path: f.Filename, OldPath: f.Previous, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Patch: f.Patch})
		}
		return files, nil
	case GitLab:
		var out []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
			Diff    string `json:"diff"`
			New     bool   `json:"new_file"`
			Deleted bool   `json:"deleted_file"`
			Renamed bool   `json:"renamed_file"`
		}
		if err := s.get(ctx, m.Provider, m.FilesAPI, token, &out); err != nil {
			return nil, err
		}
		files := make([]File, 0, len(out))
		for _, f := range out {
			st := "modified"
			switch {
			case f.New:
				st = "added"
			case f.Deleted:
				st = "removed"
			case f.Renamed:
				st = "renamed"
			}
			add, del := countLines(f.Diff)
			old := ""
			if f.Renamed {
				old = f.OldPath
			}
			files = append(files, File{Path: firstNonEmpty(f.NewPath, f.OldPath), OldPath: old, Status: st, Additions: add, Deletions: del, Patch: f.Diff})
		}
		return files, nil
	case Azure:
		var its struct {
			Value []struct {
				ID int `json:"id"`
			} `json:"value"`
		}
		if err := s.get(ctx, m.Provider, m.FilesAPI, token, &its); err != nil {
			return nil, err
		}
		if len(its.Value) == 0 {
			return nil, nil
		}
		last := its.Value[len(its.Value)-1].ID
		base, _, _ := strings.Cut(m.FilesAPI, "?")
		var ch struct {
			Entries []struct {
				Type     string `json:"changeType"`
				Original string `json:"originalPath"`
				Item     struct {
					Path     string `json:"path"`
					IsFolder bool   `json:"isFolder"`
				} `json:"item"`
			} `json:"changeEntries"`
		}
		if err := s.get(ctx, m.Provider, base+"/"+strconv.Itoa(last)+"/changes?api-version=7.1&$top=100", token, &ch); err != nil {
			return nil, err
		}
		var files []File
		for _, e := range ch.Entries {
			if e.Item.IsFolder || e.Item.Path == "" {
				continue
			}
			st := map[string]string{"add": "added", "delete": "removed", "rename": "renamed"}[strings.Split(e.Type, ",")[0]]
			files = append(files, File{Path: strings.TrimPrefix(e.Item.Path, "/"), OldPath: strings.TrimPrefix(e.Original, "/"), Status: firstNonEmpty(st, "modified")})
		}
		return files, nil
	}
	return nil, nil
}

func (s *Service) get(ctx context.Context, provider, addr, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		switch provider {
		case GitHub:
			req.Header.Set("Authorization", "Bearer "+token)
		case GitLab:
			req.Header.Set("PRIVATE-TOKEN", token)
		case Azure:
			req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(":"+token)))
		}
	}
	if provider == GitHub {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	res, err := s.hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s API: %w", provider, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAPIAnswer))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		msg := strings.Join(strings.Fields(string(b)), " ")
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		return fmt.Errorf("%s API answered %d: %s", provider, res.StatusCode, msg)
	}
	return json.Unmarshal(b, out)
}

func countLines(diff string) (add, del int) {
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		case strings.HasPrefix(l, "+"):
			add++
		case strings.HasPrefix(l, "-"):
			del++
		}
	}
	return add, del
}
