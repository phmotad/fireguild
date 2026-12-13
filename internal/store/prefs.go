package store

import (
	"encoding/json"
	"fmt"
	"time"
)

// Prefs are a person's own panel preferences. An empty field means the
// default: the system's theme, comfortable density, the browser's
// language and the server's time zone.
type Prefs struct {
	Theme    string `json:"theme,omitempty"`
	Density  string `json:"density,omitempty"`
	Lang     string `json:"lang,omitempty"`
	TimeZone string `json:"tz,omitempty"`
}

// Themes, densities: the values Prefs accepts.
var (
	Themes    = []string{"light", "dark", "system"}
	Densities = []string{"comfortable", "compact"}
)

// Check refuses values the panel does not know. supported says which
// languages exist (internal/i18n).
func (p Prefs) Check(supported func(string) bool) error {
	if p.Theme != "" && !oneOf(p.Theme, Themes) {
		return fmt.Errorf("unknown theme %q", p.Theme)
	}
	if p.Density != "" && !oneOf(p.Density, Densities) {
		return fmt.Errorf("unknown density %q", p.Density)
	}
	if p.Lang != "" && !supported(p.Lang) {
		return fmt.Errorf("unknown language %q", p.Lang)
	}
	if p.TimeZone != "" {
		if _, err := time.LoadLocation(p.TimeZone); err != nil {
			return fmt.Errorf("unknown time zone %q", p.TimeZone)
		}
	}
	return nil
}

func oneOf(v string, list []string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Prefs reads a person's preferences.
func (s *Store) Prefs(user string) (Prefs, error) {
	var raw string
	err := s.db.QueryRow(`SELECT prefs FROM users WHERE id=?`, user).Scan(&raw)
	if err != nil {
		return Prefs{}, exists(err, "user", user)
	}
	var p Prefs
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return Prefs{}, nil // unreadable preferences fall back to the defaults
		}
	}
	return p, nil
}

// SetPrefs replaces a person's preferences; the caller checks them first.
func (s *Store) SetPrefs(user string, p Prefs) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE users SET prefs=? WHERE id=?`, string(b), user)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("user", user)
	}
	return nil
}
