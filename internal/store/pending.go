package store

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Migration is a schema change this build would make.
type Migration struct {
	Number int `json:"number"`
	// Changes are its statements, one line each.
	Changes []string `json:"changes"`
}

var statement = regexp.MustCompile(`(?im)^\s*((?:CREATE|ALTER|DROP|UPDATE|INSERT INTO|DELETE FROM|COMMENT ON)\b[^(;\n]*)`)

func describe(sqlText string) []string {
	var out []string
	for _, m := range statement.FindAllStringSubmatch(sqlText, -1) {
		out = append(out, strings.Join(strings.Fields(m[1]), " "))
	}
	return out
}

// Pending reads the schema level of the database at url, without changing
// it, and the migrations this build would run there. A new database is at
// level 0. A database newer than this build is an error.
func Pending(url string) (int, []Migration, error) {
	d, err := sql.Open("pgx", url)
	if err != nil {
		return 0, nil, err
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var exists bool
	if err := d.QueryRowContext(ctx, `SELECT to_regclass('fireguild_schema') IS NOT NULL`).Scan(&exists); err != nil {
		return 0, nil, fmt.Errorf("database: %w", err)
	}
	current := 0
	if exists {
		if err := d.QueryRowContext(ctx, `SELECT COALESCE(max(version), 0) FROM fireguild_schema`).Scan(&current); err != nil {
			return 0, nil, err
		}
	}
	if current > len(migrations) {
		return current, nil, fmt.Errorf("the database is at schema %d, newer than this build (%d): upgrade FireGuild", current, len(migrations))
	}
	var out []Migration
	for i := current; i < len(migrations); i++ {
		out = append(out, Migration{Number: i + 1, Changes: describe(migrations[i])})
	}
	return current, out, nil
}
