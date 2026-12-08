// Package tenant says, through a context, which organization's rows a
// database query may see. The store hands it to Postgres, whose row-level
// security policies (docs/spec/10, D16) refuse every other organization's
// rows: a query that forgets its org filter still leaks nothing.
package tenant

import "context"

type key struct{}

// all is the scope of the paths that cross organizations. It is no valid
// organization slug.
const all = "*"

// Org scopes ctx to one organization.
func Org(ctx context.Context, org string) context.Context {
	return context.WithValue(ctx, key{}, org)
}

// Reasons a query may see every organization. The list is closed on
// purpose: a new path that crosses organizations names itself here.
type Reason string

const (
	// Auth finds a token, an OAuth code or a hook by its secret, before the
	// organization is known.
	Auth Reason = "auth"
	// Instance is the superadmin's view of the whole instance.
	Instance Reason = "instance"
	// Person lists what one person has across their organizations.
	Person Reason = "person"
	// Worker is a background job that goes through every organization.
	Worker Reason = "worker"
	// Admin is the command line, run by whoever runs the server.
	Admin Reason = "admin"
)

// All lets ctx see every organization, for why.
func All(ctx context.Context, why Reason) context.Context {
	_ = why // the name documents the path; grep for it
	return context.WithValue(ctx, key{}, all)
}

// Of is the scope ctx carries: an organization, "*" for all, or "" for
// none (only tables without an org column are then visible).
func Of(ctx context.Context) string {
	s, _ := ctx.Value(key{}).(string)
	return s
}
