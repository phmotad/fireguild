// Package proposals turns skill drafts into reviewed changes of the skills
// repository. Every proposal is a git branch; publishing merges it into main.
package proposals

import (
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
	ID        string    `json:"id"`
	Org       string    `json:"org"`
	Author    string    `json:"author"`
	Layer     string    `json:"layer"`
	Skill     string    `json:"skill"`
	Risk      string    `json:"risk"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason,omitempty"`
	Branch    string    `json:"branch"`
	Commit    string    `json:"commit"`
	Files     []string  `json:"files"`
	CreatedAt time.Time `json:"created_at"`
	DecidedAt time.Time `json:"decided_at,omitzero"`
	DecidedBy string    `json:"decided_by,omitempty"`
	Note      string    `json:"note,omitempty"`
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

// CanDecide reports whether r may decide p: the review policy allows it and,
// unless r is the system, r is not the author (four eyes).
func CanDecide(r Reviewer, p *Proposal) bool {
	if _, sys := r.(System); !sys && r.ReviewerID() == p.Author {
		return false
	}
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

	mu sync.Mutex
}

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

	msg := fmt.Sprintf("Propose %s in %s\n\nProposal: %s\nAuthor: %s\nRisk: %s\n\n%s", name, layer, id, p.UserID, risk, prop.Reason)
	commit, err := s.Repo.CommitDir(prop.Branch, layer.Dir()+"/"+name, files, msg)
	if err != nil {
		return nil, err
	}
	prop.Commit = commit
	if err := s.save(prop); err != nil {
		return nil, err
	}
	if err := s.Audit.Record(audit.Event{Org: s.Org, Actor: p.UserID, Action: "skill.propose", Target: prop.ID,
		Detail: map[string]any{"skill": name, "layer": prop.Layer, "risk": risk}}); err != nil {
		return nil, err
	}

	if risk == skills.RiskLow && layer.Kind == skills.KindUser && s.AutoPublishLow != nil && s.AutoPublishLow() {
		return s.decide(prop.ID, System{ID: "policy:auto-publish-low"}, true, "low risk, published by policy")
	}
	return prop, nil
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
	if approve {
		action = "skill.publish"
		msg := fmt.Sprintf("Publish %s in %s\n\nProposal: %s\nApproved-by: %s", prop.Skill, prop.Layer, prop.ID, a.ReviewerID())
		if _, err := s.Repo.Merge(prop.Branch, msg); err != nil {
			return nil, err
		}
		prop.Status = StatusPublished
		s.Catalog.Invalidate()
	} else {
		prop.Status = StatusRejected
	}
	prop.DecidedAt, prop.DecidedBy, prop.Note = time.Now().UTC(), a.ReviewerID(), note
	if err := s.save(prop); err != nil {
		return nil, err
	}
	_ = s.Repo.DeleteBranch(prop.Branch)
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
