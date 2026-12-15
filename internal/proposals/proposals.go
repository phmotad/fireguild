// Package proposals turns skill drafts into reviewed changes of the skills
// repository. Every proposal is a git branch; publishing merges it into main.
package proposals

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/forge"
	"github.com/phmotad/fireguild/internal/gitrepo"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/skills"
)

// Status values.
const (
	StatusPending   = "pending"
	StatusPublished = "published"
	StatusRejected  = "rejected"
)

// Proposal is a proposed skill change.
type Proposal struct {
	ID     string   `json:"id"`
	Org    string   `json:"org"`
	Author string   `json:"author"`
	Layer  string   `json:"layer"`
	Skill  string   `json:"skill"`
	Risk   string   `json:"risk"`
	Status string   `json:"status"`
	Reason string   `json:"reason,omitempty"`
	Branch string   `json:"branch"`
	Commit string   `json:"commit"`
	Files  []string `json:"files"`
	// Remove marks a proposal to delete the skill from its layer; its
	// branch removes the skill's directory and Files is empty.
	Remove    bool      `json:"remove,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	DecidedAt time.Time `json:"decided_at,omitzero"`
	DecidedBy string    `json:"decided_by,omitempty"`
	Note      string    `json:"note,omitempty"`
	// PR is the pull request on the remote, when the org has one.
	PR    int    `json:"pr,omitempty"`
	PRURL string `json:"pr_url,omitempty"`
	// MergeRequestedBy is set when a merge was asked of the forge but has
	// not landed yet (Azure completes pull requests in the background).
	MergeRequestedBy string `json:"merge_requested_by,omitempty"`
}

// Reviewer is whoever decides on a proposal.
type Reviewer interface {
	ReviewerID() string
	CanReview(layer skills.Layer, risk string) bool
}

// System is a trusted reviewer: the local CLI or a publishing policy. It may
// decide anything, including proposals it did not author.
type System struct{ ID string }

// ReviewerID implements Reviewer.
func (s System) ReviewerID() string { return s.ID }

// CanReview implements Reviewer.
func (System) CanReview(skills.Layer, string) bool { return true }

// CanDecide reports whether r may decide p: the review policy allows it.
// Authors who may review the layer decide their own proposals too; the
// audit log records who proposed and who decided.
func CanDecide(r Reviewer, p *Proposal) bool {
	layer, err := skills.ParseLayer(p.Layer)
	return err == nil && r.CanReview(layer, p.Risk)
}

// Service manages proposals for one organization.
type Service struct {
	Org     string
	Repo    *gitrepo.Repo
	Catalog *skills.Catalog
	Audit   *audit.Log
	Dir     string // where proposal records are stored
	// AutoPublishLow says whether low-risk personal proposals are published
	// without review. It is read on every proposal so policy changes apply at once.
	AutoPublishLow func() bool
	// Forge, when set, makes every proposal a pull request on the remote
	// of Repo, and publishing a merge there. Nil keeps proposals local.
	Forge forge.Forge
	// PanelURL links pull requests back to the panel (optional).
	PanelURL string

	mu sync.Mutex
}

// forgeTimeout bounds every call to the forge.
const forgeTimeout = 60 * time.Second

// ErrForbidden is returned when the principal may not act on a layer.
var ErrForbidden = identity.ErrForbidden

// Propose validates a draft, commits it on its own branch and, if it is low
// risk and the policy allows, publishes it right away.
func (s *Service) Propose(p identity.Principal, layerStr, name string, files map[string][]byte, reason string) (*Proposal, error) {
	layer, err := skills.ParseLayer(layerStr)
	if err != nil {
		return nil, err
	}
	if err := p.CanPropose(layer); err != nil {
		return nil, err
	}
	draft, err := skills.ValidateDraft(name, layer, files)
	if err != nil {
		return nil, err
	}
	risk := skills.Risk(draft, layer.Kind != skills.KindOrg && s.Catalog.RequiredOrgSkill(name))

	id, err := newID()
	if err != nil {
		return nil, err
	}
	prop := &Proposal{
		ID: id, Org: s.Org, Author: p.UserID, Layer: layer.String(), Skill: name,
		Risk: risk, Status: StatusPending, Reason: strings.TrimSpace(reason),
		Branch: "proposal/" + id, CreatedAt: time.Now().UTC(),
	}
	for f := range files {
		prop.Files = append(prop.Files, f)
	}
	sort.Strings(prop.Files)

	if s.Forge != nil {
		// Branch from the freshest main; a failure here only means an older base.
		if changed, err := s.Repo.Pull(); err == nil && changed {
			s.Catalog.Invalidate()
		}
	}
	msg := fmt.Sprintf("Propose %s in %s\n\nProposal: %s\nAuthor: %s\nRisk: %s\n\n%s", name, layer, id, p.UserID, risk, prop.Reason)
	commit, err := s.Repo.CommitDir(prop.Branch, layer.Dir()+"/"+name, files, msg)
	if err != nil {
		return nil, err
	}
	prop.Commit = commit
	if s.Forge != nil {
		if err := s.openPR(prop); err != nil {
			_ = s.Repo.DeleteBranch(prop.Branch)
			return nil, fmt.Errorf("could not open the pull request: %w", err)
		}
	}
	if err := s.save(prop); err != nil {
		return nil, err
	}
	detail := map[string]any{"skill": name, "layer": prop.Layer, "risk": risk}
	if prop.PRURL != "" {
		detail["pr"] = prop.PRURL
	}
	if err := s.Audit.Record(audit.Event{Org: s.Org, Actor: p.UserID, Action: "skill.propose", Target: prop.ID,
		Detail: detail}); err != nil {
		return nil, err
	}

	if risk == skills.RiskLow && layer.Kind == skills.KindUser && s.AutoPublishLow != nil && s.AutoPublishLow() {
		return s.decide(prop.ID, System{ID: "policy:auto-publish-low"}, true, "low risk, published by policy")
	}
	return prop, nil
}

// ProposeRemoval proposes deleting a published skill from a layer. It is
// reviewed like any other proposal: personal skills are low risk (and may
// go at once by policy), team skills medium, org and required skills high.
func (s *Service) ProposeRemoval(p identity.Principal, layerStr, name, reason string) (*Proposal, error) {
	layer, err := skills.ParseLayer(layerStr)
	if err != nil {
		return nil, err
	}
	if err := p.CanPropose(layer); err != nil {
		return nil, err
	}
	if s.Forge != nil {
		if changed, err := s.Repo.Pull(); err == nil && changed {
			s.Catalog.Invalidate()
		}
	}
	current := s.Catalog.Find(layer, name)
	if current == nil {
		return nil, fmt.Errorf("there is no skill %q in %s", name, layer)
	}
	risk := skills.RiskLow
	switch {
	case layer.Kind == skills.KindOrg, current.Front.Required:
		risk = skills.RiskHigh
	case layer.Kind == skills.KindTeam:
		risk = skills.RiskMedium
	}

	id, err := newID()
	if err != nil {
		return nil, err
	}
	prop := &Proposal{
		ID: id, Org: s.Org, Author: p.UserID, Layer: layer.String(), Skill: name,
		Risk: risk, Status: StatusPending, Reason: strings.TrimSpace(reason),
		Branch: "proposal/" + id, Files: []string{}, Remove: true, CreatedAt: time.Now().UTC(),
	}
	msg := fmt.Sprintf("Propose removing %s from %s\n\nProposal: %s\nAuthor: %s\nRisk: %s\n\n%s", name, layer, id, p.UserID, risk, prop.Reason)
	commit, err := s.Repo.CommitDir(prop.Branch, layer.Dir()+"/"+name, nil, msg)
	if err != nil {
		return nil, err
	}
	prop.Commit = commit
	if s.Forge != nil {
		if err := s.openPR(prop); err != nil {
			_ = s.Repo.DeleteBranch(prop.Branch)
			return nil, fmt.Errorf("could not open the pull request: %w", err)
		}
	}
	if err := s.save(prop); err != nil {
		return nil, err
	}
	detail := map[string]any{"skill": name, "layer": prop.Layer, "risk": risk, "remove": true}
	if prop.PRURL != "" {
		detail["pr"] = prop.PRURL
	}
	if err := s.Audit.Record(audit.Event{Org: s.Org, Actor: p.UserID, Action: "skill.propose", Target: prop.ID,
		Detail: detail}); err != nil {
		return nil, err
	}
	if risk == skills.RiskLow && layer.Kind == skills.KindUser && s.AutoPublishLow != nil && s.AutoPublishLow() {
		return s.decide(prop.ID, System{ID: "policy:auto-publish-low"}, true, "low risk, published by policy")
	}
	return prop, nil
}

// publishAction is the audit action of an approved proposal.
func publishAction(p *Proposal) string {
	if p.Remove {
		return "skill.remove"
	}
	return "skill.publish"
}

// Approve publishes a pending proposal.
func (s *Service) Approve(id string, a Reviewer, note string) (*Proposal, error) {
	return s.decide(id, a, true, note)
}

// Reject closes a pending proposal without publishing it.
func (s *Service) Reject(id string, a Reviewer, note string) (*Proposal, error) {
	return s.decide(id, a, false, note)
}

func (s *Service) decide(id string, a Reviewer, approve bool, note string) (*Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prop, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if prop.Status != StatusPending {
		return nil, fmt.Errorf("proposal %s is already %s", id, prop.Status)
	}
	if !CanDecide(a, prop) {
		return nil, fmt.Errorf("%w: %s may not decide this %s-risk proposal in %s", ErrForbidden, a.ReviewerID(), prop.Risk, prop.Layer)
	}
	action := "skill.reject"
	msg := fmt.Sprintf("Publish %s in %s\n\nProposal: %s\nApproved-by: %s", prop.Skill, prop.Layer, prop.ID, a.ReviewerID())
	if prop.Remove {
		msg = fmt.Sprintf("Remove %s from %s\n\nProposal: %s\nApproved-by: %s", prop.Skill, prop.Layer, prop.ID, a.ReviewerID())
	}
	switch {
	case approve && s.Forge != nil:
		if prop.PR == 0 {
			// Proposed before the remote was attached: main only moves on the remote now.
			if err := s.openPR(prop); err != nil {
				return nil, fmt.Errorf("could not open the pull request: %w", err)
			}
			if err := s.save(prop); err != nil {
				return nil, err
			}
		}
		landed, err := s.mergePR(prop, msg, note)
		if err != nil {
			return nil, err
		}
		if !landed {
			prop.MergeRequestedBy = a.ReviewerID()
			if err := s.save(prop); err != nil {
				return nil, err
			}
			return prop, s.Audit.Record(audit.Event{Org: s.Org, Actor: a.ReviewerID(), Action: "skill.merge.requested", Target: prop.ID,
				Detail: map[string]any{"skill": prop.Skill, "layer": prop.Layer, "pr": prop.PRURL}})
		}
		action = publishAction(prop)
		prop.Status = StatusPublished
	case approve:
		action = publishAction(prop)
		if _, err := s.Repo.Merge(prop.Branch, msg); err != nil {
			return nil, err
		}
		prop.Status = StatusPublished
		s.Catalog.Invalidate()
	default:
		if s.Forge != nil && prop.PR != 0 {
			ctx, cancel := context.WithTimeout(context.Background(), forgeTimeout)
			text := "Rejected in FireGuild by " + a.ReviewerID() + "."
			if note != "" {
				text += "\n\n" + note
			}
			err := s.Forge.Close(ctx, prop.PR, text)
			cancel()
			if err != nil {
				return nil, fmt.Errorf("could not close the pull request: %w", err)
			}
		}
		prop.Status = StatusRejected
	}
	prop.DecidedAt, prop.DecidedBy, prop.Note = time.Now().UTC(), a.ReviewerID(), note
	if err := s.save(prop); err != nil {
		return nil, err
	}
	_ = s.Repo.DeleteBranch(prop.Branch)
	if s.Forge != nil {
		_ = s.Repo.DeleteRemoteBranch(prop.Branch)
	}
	if err := s.Audit.Record(audit.Event{Org: s.Org, Actor: a.ReviewerID(), Action: action, Target: prop.ID,
		Detail: map[string]any{"skill": prop.Skill, "layer": prop.Layer, "note": note}}); err != nil {
		return nil, err
	}
	return prop, nil
}

// Get loads one proposal.
func (s *Service) Get(id string) (*Proposal, error) {
	if !validID(id) {
		return nil, fmt.Errorf("unknown proposal %q", id)
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("unknown proposal %q", id)
	}
	if err != nil {
		return nil, err
	}
	var p Proposal
	return &p, json.Unmarshal(b, &p)
}

// List returns proposals, newest first, filtered by status when given.
func (s *Service) List(status string) ([]*Proposal, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*Proposal
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		p, err := s.Get(id)
		if err != nil {
			continue
		}
		if status == "" || p.Status == status {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *Service) save(p *Proposal) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.Dir, p.ID+".json.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.Dir, p.ID+".json"))
}

func newID() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b), nil
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r == '-') {
			return false
		}
	}
	return true
}

// FileAt returns a file of the proposal, as committed on its branch.
func (s *Service) FileAt(p *Proposal, rel string) ([]byte, error) {
	if !slices.Contains(p.Files, rel) {
		return nil, fmt.Errorf("proposal %s has no file %s", p.ID, rel)
	}
	layer, err := skills.ParseLayer(p.Layer)
	if err != nil {
		return nil, err
	}
	return s.Repo.Show(p.Commit, layer.Dir()+"/"+p.Skill+"/"+rel)
}

// ---- Pull requests ----

func (s *Service) openPR(prop *Proposal) error {
	if err := s.Repo.Push(prop.Branch); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), forgeTimeout)
	defer cancel()
	title := fmt.Sprintf("[FireGuild] %s in %s", prop.Skill, prop.Layer)
	var b strings.Builder
	if prop.Remove {
		title = fmt.Sprintf("[FireGuild] remove %s from %s", prop.Skill, prop.Layer)
		fmt.Fprintf(&b, "Removal of skill **%s** from layer `%s` proposed by **%s**. Risk: **%s**.\n\n", prop.Skill, prop.Layer, prop.Author, prop.Risk)
	} else {
		fmt.Fprintf(&b, "Skill **%s** proposed for layer `%s` by **%s**. Risk: **%s**.\n\n", prop.Skill, prop.Layer, prop.Author, prop.Risk)
	}
	if prop.Reason != "" {
		fmt.Fprintf(&b, "> %s\n\n", strings.ReplaceAll(prop.Reason, "\n", "\n> "))
	}
	fmt.Fprintf(&b, "Proposal `%s`.", prop.ID)
	if s.PanelURL != "" {
		fmt.Fprintf(&b, " Review it in FireGuild: %s/panel/o/%s/proposals/%s", s.PanelURL, s.Org, prop.ID)
	}
	if prop.Remove {
		b.WriteString("\n\nMerging this pull request removes the skill; closing it rejects the proposal.")
	} else {
		b.WriteString("\n\nMerging this pull request publishes the skill; closing it rejects the proposal.")
	}
	pr, err := s.Forge.Open(ctx, prop.Branch, gitrepo.MainBranch, title, b.String())
	if err != nil {
		_ = s.Repo.DeleteRemoteBranch(prop.Branch)
		return err
	}
	prop.PR, prop.PRURL = pr.Number, pr.URL
	return nil
}

// mergePR merges on the forge and pulls main. It reports whether the
// proposal's commit is on main now.
func (s *Service) mergePR(prop *Proposal, msg, note string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), forgeTimeout)
	defer cancel()
	if note != "" {
		_ = s.Forge.Comment(ctx, prop.PR, note)
	}
	if err := s.Forge.Merge(ctx, prop.PR, prop.Commit, msg); err != nil {
		if errors.Is(err, forge.ErrConflict) {
			return false, fmt.Errorf("the forge refused the merge (conflict, failing checks or branch protection); see %s: %w", prop.PRURL, err)
		}
		return false, err
	}
	if changed, err := s.Repo.Pull(); err != nil {
		return false, err
	} else if changed {
		s.Catalog.Invalidate()
	}
	return s.Repo.Published(prop.Commit), nil
}

// Sync pulls main from the remote and settles proposals whose pull
// requests were merged or closed on the forge. It returns the proposals
// it settled.
func (s *Service) Sync(ctx context.Context) ([]*Proposal, error) {
	if s.Forge == nil {
		return nil, nil
	}
	changed, err := s.Repo.Pull()
	if err != nil {
		return nil, err
	}
	if changed {
		s.Catalog.Invalidate()
	}
	pending, err := s.List(StatusPending)
	if err != nil {
		return nil, err
	}
	var settled []*Proposal
	for _, p := range pending {
		if p.PR == 0 {
			continue
		}
		st, err := s.Forge.Status(ctx, p.PR)
		if err != nil {
			return settled, fmt.Errorf("proposal %s: %w", p.ID, err)
		}
		if st.State == forge.Open {
			continue
		}
		if done, err := s.settle(p.ID, st); err != nil {
			return settled, err
		} else if done != nil {
			settled = append(settled, done)
		}
	}
	return settled, nil
}

func (s *Service) settle(id string, st forge.Status) (*Proposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.Get(id)
	if err != nil || p.Status != StatusPending {
		return nil, err
	}
	by := "forge"
	if st.By != "" {
		by = "forge:" + st.By
	}
	action := "skill.reject"
	if st.State == forge.Merged {
		if !s.Repo.Published(p.Commit) {
			return nil, nil // merged, but main has not caught up yet
		}
		action, p.Status = publishAction(p), StatusPublished
		if p.MergeRequestedBy != "" {
			by = p.MergeRequestedBy
		}
		s.Catalog.Invalidate()
	} else {
		p.Status = StatusRejected
	}
	p.DecidedAt, p.DecidedBy = time.Now().UTC(), by
	if err := s.save(p); err != nil {
		return nil, err
	}
	_ = s.Repo.DeleteBranch(p.Branch)
	return p, s.Audit.Record(audit.Event{Org: s.Org, Actor: by, Action: action, Target: p.ID,
		Detail: map[string]any{"skill": p.Skill, "layer": p.Layer, "pr": p.PRURL, "via": "forge"}})
}
