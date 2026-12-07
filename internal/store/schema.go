package store

// migrations upgrade the schema; index i brings the database to version
// i+1. Times are Unix seconds (BIGINT), so the code reads the same values
// it wrote whatever the server's time zone.
var migrations = []string{
	`
CREATE TABLE users (
	id            TEXT PRIMARY KEY,
	name          TEXT NOT NULL DEFAULT '',
	email         TEXT NOT NULL DEFAULT '',
	kind          TEXT NOT NULL DEFAULT 'person',
	superadmin    BOOLEAN NOT NULL DEFAULT false,
	disabled      BOOLEAN NOT NULL DEFAULT false,
	password_hash TEXT NOT NULL DEFAULT '',
	created_at    BIGINT NOT NULL
);
CREATE TABLE orgs (
	slug             TEXT PRIMARY KEY,
	name             TEXT NOT NULL DEFAULT '',
	auto_publish_low BOOLEAN NOT NULL DEFAULT true,
	created_at       BIGINT NOT NULL
);
CREATE TABLE members (
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	role       TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	PRIMARY KEY (org, user_id)
);
CREATE TABLE teams (
	org  TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	slug TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (org, slug)
);
CREATE TABLE team_members (
	org     TEXT NOT NULL,
	team    TEXT NOT NULL,
	user_id TEXT NOT NULL,
	role    TEXT NOT NULL,
	PRIMARY KEY (org, team, user_id),
	FOREIGN KEY (org, team) REFERENCES teams(org, slug) ON DELETE CASCADE,
	FOREIGN KEY (org, user_id) REFERENCES members(org, user_id) ON DELETE CASCADE
);
CREATE TABLE projects (
	org          TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	slug         TEXT NOT NULL,
	name         TEXT NOT NULL DEFAULT '',
	description  TEXT NOT NULL DEFAULT '',
	visibility   TEXT NOT NULL DEFAULT 'internal',
	default_role TEXT NOT NULL DEFAULT 'contributor',
	created_at   BIGINT NOT NULL,
	PRIMARY KEY (org, slug)
);
CREATE TABLE project_repos (
	org     TEXT NOT NULL,
	project TEXT NOT NULL,
	repo    TEXT NOT NULL,
	PRIMARY KEY (org, repo),
	FOREIGN KEY (org, project) REFERENCES projects(org, slug) ON DELETE CASCADE
);
CREATE TABLE project_grants (
	org          TEXT NOT NULL,
	project      TEXT NOT NULL,
	subject_kind TEXT NOT NULL,
	subject      TEXT NOT NULL,
	role         TEXT NOT NULL,
	PRIMARY KEY (org, project, subject_kind, subject),
	FOREIGN KEY (org, project) REFERENCES projects(org, slug) ON DELETE CASCADE
);
CREATE TABLE tokens (
	id           TEXT PRIMARY KEY,
	hash         TEXT NOT NULL UNIQUE,
	org          TEXT NOT NULL,
	user_id      TEXT NOT NULL,
	name         TEXT NOT NULL DEFAULT '',
	scopes       TEXT NOT NULL,
	project      TEXT NOT NULL DEFAULT '',
	expires_at   BIGINT,
	created_at   BIGINT NOT NULL,
	last_used_at BIGINT,
	revoked_at   BIGINT,
	kind         TEXT NOT NULL DEFAULT 'pat',
	client_id    TEXT NOT NULL DEFAULT '',
	family       TEXT NOT NULL DEFAULT '',
	resource     TEXT NOT NULL DEFAULT '',
	FOREIGN KEY (org, user_id) REFERENCES members(org, user_id) ON DELETE CASCADE
);
CREATE INDEX tokens_member ON tokens(org, user_id);
CREATE INDEX tokens_family ON tokens(family);
CREATE TABLE oauth_clients (
	id            TEXT PRIMARY KEY,
	name          TEXT NOT NULL DEFAULT '',
	redirect_uris TEXT NOT NULL,
	created_at    BIGINT NOT NULL
);
CREATE TABLE oauth_codes (
	hash         TEXT PRIMARY KEY,
	client_id    TEXT NOT NULL,
	redirect_uri TEXT NOT NULL,
	challenge    TEXT NOT NULL,
	user_id      TEXT NOT NULL,
	org          TEXT NOT NULL,
	scopes       TEXT NOT NULL,
	project      TEXT NOT NULL DEFAULT '',
	resource     TEXT NOT NULL,
	expires_at   BIGINT NOT NULL,
	used         BOOLEAN NOT NULL DEFAULT false
);
CREATE TABLE web_sessions (
	hash       TEXT PRIMARY KEY,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	csrf       TEXT NOT NULL,
	expires_at BIGINT NOT NULL
);
CREATE TABLE invites (
	hash       TEXT PRIMARY KEY,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at BIGINT NOT NULL,
	used_at    BIGINT
);
`,
}
