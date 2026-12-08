package store

import (
	"errors"
	"fmt"
	"strings"

	"github.com/phmotad/fireguild/internal/secret"
	"github.com/phmotad/fireguild/internal/tenant"
)

// sealedColumn is a column holding values sealed with the master key,
// and how each row names the place its value is bound to (secret.Seal's
// where). Keep it in step with the packages that seal: connect,
// gitevents and llm.
type sealedColumn struct {
	table, column string
	keys          []string // the primary key, read in this order
	where         func(k []string) string
}

var sealedColumns = []sealedColumn{
	{"llm_providers", "api_key", []string{"org", "name"}, func(k []string) string { return "llm:" + k[0] + ":" + k[1] }},
	{"git_hooks", "secret", []string{"org", "provider"}, func(k []string) string { return "git:" + k[0] + ":" + k[1] + ":secret" }},
	{"git_hooks", "token", []string{"org", "provider"}, func(k []string) string { return "git:" + k[0] + ":" + k[1] + ":token" }},
	{"connectors", "secret", []string{"org", "slug"}, func(k []string) string { return "connector:" + k[0] + ":" + k[1] }},
	{"connectors", "oauth_client_secret", []string{"org", "slug"}, func(k []string) string { return "connector:" + k[0] + ":" + k[1] + ":client" }},
	{"connector_accounts", "secret", []string{"org", "connector", "user_id"}, func(k []string) string {
		return "connector:" + k[0] + ":" + k[1] + ":user:" + k[2]
	}},
}

// RekeyReport says what Rekey did, by table.column.
type RekeyReport struct {
	Resealed map[string]int
	Already  int // values the new key already opens
}

// ErrUnsealable: a stored value neither key opens.
var ErrUnsealable = errors.New("a stored secret opens with neither key")

// Rekey seals every stored secret again with next, opening it with prev.
// Values next already opens are left alone, so it can run again after a
// failure. It is one transaction: all or nothing. The hub must be
// stopped (the caller holds the instance lock).
func (s *Store) Rekey(prev, next *secret.Box) (RekeyReport, error) {
	rep := RekeyReport{Resealed: map[string]int{}}
	if !prev.Enabled() || !next.Enabled() {
		return rep, secret.ErrNoKey
	}
	t, err := s.all(tenant.Admin).Begin()
	if err != nil {
		return rep, err
	}
	defer t.Rollback()
	for _, c := range sealedColumns {
		rows, err := t.Query(`SELECT ` + strings.Join(c.keys, ", ") + `, ` + c.column + ` FROM ` + c.table + ` WHERE ` + c.column + ` <> '' FOR UPDATE`)
		if err != nil {
			return rep, fmt.Errorf("%s.%s: %w", c.table, c.column, err)
		}
		type change struct {
			keys   []string
			sealed string
		}
		var changes []change
		for rows.Next() {
			k := make([]string, len(c.keys))
			var sealed string
			dest := make([]any, 0, len(k)+1)
			for i := range k {
				dest = append(dest, &k[i])
			}
			if err := rows.Scan(append(dest, &sealed)...); err != nil {
				rows.Close()
				return rep, err
			}
			where := c.where(k)
			if _, err := next.Open(sealed, where); err == nil {
				rep.Already++
				continue
			}
			plain, err := prev.Open(sealed, where)
			if err != nil {
				rows.Close()
				return rep, fmt.Errorf("%w: %s.%s at %s", ErrUnsealable, c.table, c.column, strings.Join(k, "/"))
			}
			resealed, err := next.Seal(plain, where)
			if err != nil {
				rows.Close()
				return rep, err
			}
			changes = append(changes, change{k, resealed})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return rep, err
		}
		for _, ch := range changes {
			cond := make([]string, len(c.keys))
			args := []any{ch.sealed}
			for i, k := range c.keys {
				cond[i] = fmt.Sprintf("%s = $%d", k, i+2)
				args = append(args, ch.keys[i])
			}
			if _, err := t.Exec(`UPDATE `+c.table+` SET `+c.column+` = $1 WHERE `+strings.Join(cond, " AND "), args...); err != nil {
				return rep, err
			}
			rep.Resealed[c.table+"."+c.column]++
		}
	}
	return rep, t.Commit()
}
