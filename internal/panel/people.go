package panel

import (
	"time"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/sessions"
	"github.com/phmotad/fireguild/internal/store"
)

// peopleOn: the page needs cards or sessions to say anything.
func (q *req) peopleOn() bool { return q.pn.Cards != nil || q.pn.Sessions != nil }

// weekOf returns the Monday that starts the week of day (YYYY-MM-DD, or
// "" for this week), in loc.
func weekOf(day string, now time.Time, loc *time.Location) time.Time {
	t := now.In(loc)
	if d, err := time.ParseInLocation("2006-01-02", day, loc); err == nil {
		t = d
	}
	t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	return t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7))
}

func (pn *Panel) location() *time.Location {
	if pn.Memory != nil && pn.Memory.Location() != nil {
		return pn.Memory.Location()
	}
	return time.Local
}

// peoplePage lists the organization's people, by name: no counts, no
// order by what they did (docs/spec/07: no ranking).
func (pn *Panel) peoplePage(q *req) error {
	if !q.peopleOn() {
		return errForbidden
	}
	members, err := pn.Store.ListMembers(q.org)
	if err != nil {
		return err
	}
	var people []store.Member
	for _, m := range members {
		if m.Kind != identity.KindService {
			people = append(people, m)
		}
	}
	return q.render("people", "People", "people", map[string]any{"People": people})
}

// personPage shows what someone's agents and they did in a week, as far as
// the viewer may see it.
func (pn *Panel) personPage(q *req) error {
	if !q.peopleOn() {
		return errForbidden
	}
	ctx := q.r.Context()
	user := q.r.PathValue("user")
	members, err := pn.Store.ListMembers(q.org)
	if err != nil {
		return err
	}
	var who *store.Member
	for i := range members {
		if members[i].UserID == user {
			who = &members[i]
		}
	}
	if who == nil {
		return store.ErrNotFound
	}
	loc := pn.location()
	start := weekOf(q.r.URL.Query().Get("week"), time.Now(), loc)
	end := start.AddDate(0, 0, 7)
	data := map[string]any{"Who": who, "Start": start, "End": end.AddDate(0, 0, -1), "Mine": user == q.p.UserID,
		"Prev": start.AddDate(0, 0, -7).Format("2006-01-02"), "Next": end.Format("2006-01-02"),
		"IsThisWeek": start.Equal(weekOf("", time.Now(), loc))}
	if pn.Sessions != nil {
		list, err := pn.Sessions.List(ctx, sessions.Viewer{P: q.p}, sessions.Filter{User: user, Since: start, Until: end, Limit: 100})
		if err != nil {
			return err
		}
		data["Sessions"] = list
	}
	if pn.Cards != nil {
		worked, err := pn.Cards.Worked(ctx, q.p, user, start, end)
		if err != nil {
			return err
		}
		data["Worked"] = worked
		var prs []cards.Link
		for _, w := range worked {
			prs = append(prs, w.PRs...)
		}
		data["PRs"] = prs
		open, err := pn.Cards.List(ctx, q.p, cards.Filter{Assignee: user, Open: true, Limit: 50})
		if err != nil {
			return err
		}
		data["Assigned"] = open
	}
	if pn.Memory != nil {
		items, err := pn.Memory.List(ctx, q.p, memory.Filter{Author: user, Since: start, Until: end, Limit: 50})
		if err != nil {
			return err
		}
		data["Memory"] = items
	}
	name := who.UserID
	if who.Name != "" {
		name = who.Name
	}
	return q.render("person", name, "people", data)
}
