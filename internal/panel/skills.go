package panel

import (
	"bytes"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/phmotad/fireguild/internal/proposals"
	"github.com/phmotad/fireguild/internal/skills"
)

// home lists the person's organizations.
func (pn *Panel) home(q *req) error {
	if len(q.orgs) == 1 && !q.user.Superadmin {
		http.Redirect(q.w, q.r, "/panel/o/"+q.orgs[0].Org+"/", http.StatusSeeOther)
		return nil
	}
	return q.render("home", "Organizations", "home", nil)
}

func (pn *Panel) overview(q *req) error {
	org, err := pn.Store.GetOrg(q.org)
	if err != nil {
		return err
	}
	var projects []string
	for slug := range q.p.Projects {
		projects = append(projects, slug)
	}
	sort.Strings(projects)
	visible := 0
	for _, s := range q.rt.Catalog.All() {
		if q.seesLayer(s.Layer) {
			visible++
		}
	}
	review := q.reviewable()
	if len(review) > 5 {
		review = review[:5]
	}
	title := org.Name
	if title == "" {
		title = q.org
	}
	return q.render("overview", title, "overview", map[string]any{
		"OrgInfo": org, "Teams": q.p.Teams, "Projects": projects, "ProjectRoles": q.p.Projects,
		"Skills": visible, "Review": review, "Server": pn.PublicURL, "Endpoint": pn.PublicURL + "/mcp",
		"Problems": q.rt.Catalog.Problems(),
	})
}

// settings changes organization policies (owners only).
func (pn *Panel) settings(q *req) error {
	if !q.owner() {
		return errForbidden
	}
	on := q.form("auto_publish_low") == "on"
	if err := pn.Store.SetAutoPublish(q.org, on); err != nil {
		return q.back("/panel/o/"+q.org+"/", err)
	}
	return q.done("/panel/o/"+q.org+"/", "Policy saved.", "org.policy", q.org, map[string]any{"auto_publish_low_risk": on})
}

type skillRow struct {
	*skills.Skill
	Layer string
	Risk  string
}

func (pn *Panel) skillList(q *req) error {
	query := strings.ToLower(strings.TrimSpace(q.r.URL.Query().Get("q")))
	layerFilter := q.r.URL.Query().Get("layer")
	var rows []skillRow
	layers := map[string]bool{}
	for _, s := range q.rt.Catalog.All() {
		if !q.seesLayer(s.Layer) {
			continue
		}
		layers[s.Layer.String()] = true
		if layerFilter != "" && s.Layer.String() != layerFilter {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(s.Name+" "+s.Front.Description+" "+strings.Join(s.Front.Tags, " ")), query) {
			continue
		}
		rows = append(rows, skillRow{Skill: s, Layer: s.Layer.String(), Risk: s.Front.Risk})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Layer != rows[j].Layer {
			return layerOrder(rows[i].Layer) < layerOrder(rows[j].Layer)
		}
		return rows[i].Name < rows[j].Name
	})
	var layerList []string
	for l := range layers {
		layerList = append(layerList, l)
	}
	sort.Slice(layerList, func(i, j int) bool { return layerOrder(layerList[i]) < layerOrder(layerList[j]) })
	return q.render("skills", "Skills", "skills", map[string]any{
		"Rows": rows, "Q": q.r.URL.Query().Get("q"), "Layer": layerFilter, "Layers": layerList,
	})
}

// layerOrder sorts org, then teams, projects and personal layers.
func layerOrder(l string) string {
	switch {
	case l == skills.KindOrg:
		return "0"
	case strings.HasPrefix(l, skills.KindTeam+":"):
		return "1" + l
	case strings.HasPrefix(l, skills.KindProject+":"):
		return "2" + l
	}
	return "3" + l
}

func (pn *Panel) skillShow(q *req) error {
	layer, err := skills.ParseLayer(q.r.URL.Query().Get("layer"))
	if err != nil || !q.seesLayer(layer) {
		fail(q.w, q.lang, http.StatusNotFound, "Not found", "This skill does not exist or you cannot see it.")
		return nil
	}
	s := q.rt.Catalog.Find(layer, q.r.URL.Query().Get("name"))
	if s == nil {
		fail(q.w, q.lang, http.StatusNotFound, "Not found", "This skill does not exist or you cannot see it.")
		return nil
	}
	file := q.r.URL.Query().Get("file")
	var content string
	var binary bool
	if file != "" && file != "SKILL.md" {
		b, _, err := s.ReadFile(file)
		if err != nil {
			return q.back("/panel/o/"+q.org+"/skills", err)
		}
		binary = !skills.IsText(b)
		content = string(b)
	}
	return q.render("skill", s.Name, "skills", map[string]any{
		"S": s, "Layer": layer.String(), "URI": q.rt.Catalog.URI(s, "SKILL.md"), "File": file,
		"Content": content, "Binary": binary, "CanRemove": q.p.CanPropose(layer) == nil,
	})
}

// skillRemove proposes removing a skill; the proposal is reviewed like any
// other, so the page it lands on says whether it is already gone.
func (pn *Panel) skillRemove(q *req) error {
	layer, name := q.form("layer"), q.form("name")
	back := "/panel/o/" + q.org + "/skill?layer=" + url.QueryEscape(layer) + "&name=" + url.QueryEscape(name)
	p, err := q.rt.Proposals.ProposeRemoval(q.p, layer, name, q.form("reason"))
	if err != nil {
		return q.back(back, err)
	}
	if p.Status == proposals.StatusPublished {
		q.flash("ok:" + q.t("Skill removed."))
	} else {
		q.flash("ok:" + q.t("Removal proposed; it waits for review."))
	}
	http.Redirect(q.w, q.r, "/panel/o/"+q.org+"/proposals/"+p.ID, http.StatusSeeOther)
	return nil
}

// canSeeProposal: the author, anyone who may decide it, and admins.
func (q *req) canSeeProposal(p *proposals.Proposal) bool {
	return p.Author == q.user.ID || q.admin() || proposals.CanDecide(q.p, p)
}

func (pn *Panel) proposalList(q *req) error {
	all, err := q.rt.Proposals.List("")
	if err != nil {
		return err
	}
	status := q.r.URL.Query().Get("status")
	if status == "" {
		status = proposals.StatusPending
	}
	var rows []map[string]any
	for _, p := range all {
		if p.Status != status || !q.canSeeProposal(p) {
			continue
		}
		rows = append(rows, map[string]any{"P": p, "CanDecide": proposals.CanDecide(q.p, p), "Mine": p.Author == q.user.ID})
	}
	return q.render("proposals", "Proposals", "proposals", map[string]any{"Rows": rows, "Status": status})
}

type proposalFile struct {
	Path, Content, State string
	Binary               bool
}

func (pn *Panel) proposalShow(q *req) error {
	p, err := q.rt.Proposals.Get(q.r.PathValue("id"))
	if err != nil || !q.canSeeProposal(p) {
		fail(q.w, q.lang, http.StatusNotFound, "Not found", "This proposal does not exist or you cannot see it.")
		return nil
	}
	layer, _ := skills.ParseLayer(p.Layer)
	current := q.rt.Catalog.Find(layer, p.Skill)
	var files []proposalFile
	for _, f := range p.Files {
		b, err := q.rt.Proposals.FileAt(p, f)
		if err != nil {
			files = append(files, proposalFile{Path: f, State: "unavailable"})
			continue
		}
		pf := proposalFile{Path: f, Content: string(b), Binary: !skills.IsText(b), State: "new"}
		// Once published, the catalog has this very version: there is
		// nothing left to compare it with.
		if p.Status == proposals.StatusPublished {
			pf.State = ""
		} else if current != nil {
			if old, _, err := current.ReadFile(f); err == nil {
				pf.State = "changed"
				if bytes.Equal(old, b) {
					pf.State = "unchanged"
				}
			}
		}
		files = append(files, pf)
	}
	var removed []string
	if current != nil && p.Status == proposals.StatusPending {
		for _, f := range current.Files {
			if !contains(p.Files, f.Path) {
				removed = append(removed, f.Path)
			}
		}
	}
	why := ""
	if p.Status == proposals.StatusPending && !proposals.CanDecide(q.p, p) {
		switch {
		case p.Risk == skills.RiskHigh && !q.admin():
			why = q.t("High-risk proposals are reviewed by owners and admins.")
		default:
			why = q.t("You do not maintain the layer %s.", p.Layer)
		}
	}
	return q.render("proposal", p.Skill, "proposals", map[string]any{
		"P": p, "Files": files, "Removed": removed, "CanDecide": proposals.CanDecide(q.p, p) && p.MergeRequestedBy == "", "Why": why,
		"Exists": current != nil,
	})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (pn *Panel) proposalDecide(q *req) error {
	id := q.r.PathValue("id")
	back := "/panel/o/" + q.org + "/proposals/" + id
	note := q.form("note")
	var err error
	switch q.form("decision") {
	case "approve":
		_, err = q.rt.Proposals.Approve(id, q.p, note)
	case "reject":
		_, err = q.rt.Proposals.Reject(id, q.p, note)
	default:
		return q.back(back, errBadForm)
	}
	if err != nil {
		return q.back(back, err)
	}
	// The proposals service writes the audit event itself.
	q.flash("ok:" + q.t("Decision saved."))
	http.Redirect(q.w, q.r, back, http.StatusSeeOther)
	return nil
}
