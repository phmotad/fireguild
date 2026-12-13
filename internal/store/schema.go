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
	// 2: memory (docs/spec/05-memory.md). Text search uses a language-neutral
	// configuration (simple + unaccent): teams write in several languages
	// and search for exact names, card ids and error messages.
	`
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS unaccent;
CREATE TEXT SEARCH CONFIGURATION fireguild (COPY = simple);
ALTER TEXT SEARCH CONFIGURATION fireguild
	ALTER MAPPING FOR hword, hword_part, word WITH unaccent, simple;

CREATE TABLE memory_items (
	id               TEXT PRIMARY KEY,
	org              TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	project          TEXT NOT NULL DEFAULT '',
	team             TEXT NOT NULL DEFAULT '',
	owner            TEXT NOT NULL DEFAULT '',
	layer            TEXT NOT NULL,
	kind             TEXT NOT NULL,
	status           TEXT NOT NULL,
	visibility       TEXT NOT NULL,
	title            TEXT NOT NULL,
	body             TEXT NOT NULL,
	provenance       JSONB NOT NULL DEFAULT '{}',
	confidence       REAL NOT NULL DEFAULT 0.5,
	content_hash     TEXT NOT NULL,
	day              TEXT NOT NULL DEFAULT '',
	created_by       TEXT NOT NULL,
	created_at       BIGINT NOT NULL,
	updated_at       BIGINT NOT NULL,
	last_verified_at BIGINT,
	retrieved_count  INTEGER NOT NULL DEFAULT 0,
	useful_count     INTEGER NOT NULL DEFAULT 0,
	version          INTEGER NOT NULL DEFAULT 1,
	superseded_by    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX memory_items_scope ON memory_items(org, project, kind, status);
CREATE INDEX memory_items_hash ON memory_items(org, content_hash);
CREATE UNIQUE INDEX memory_items_working_day ON memory_items(org, owner, project, day) WHERE layer = 'working';

CREATE TABLE memory_versions (
	item_id    TEXT NOT NULL REFERENCES memory_items(id) ON DELETE CASCADE,
	version    INTEGER NOT NULL,
	title      TEXT NOT NULL,
	body       TEXT NOT NULL,
	status     TEXT NOT NULL,
	changed_by TEXT NOT NULL,
	changed_at BIGINT NOT NULL,
	reason     TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (item_id, version)
);

CREATE TABLE memory_chunks (
	id        BIGSERIAL PRIMARY KEY,
	item_id   TEXT NOT NULL REFERENCES memory_items(id) ON DELETE CASCADE,
	org       TEXT NOT NULL,
	ord       INTEGER NOT NULL,
	title     TEXT NOT NULL,
	text      TEXT NOT NULL,
	tsv       tsvector GENERATED ALWAYS AS (
		setweight(to_tsvector('fireguild', title), 'A') || setweight(to_tsvector('fireguild', text), 'B')
	) STORED,
	embedding vector,
	dims      INTEGER NOT NULL DEFAULT 0,
	model     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX memory_chunks_item ON memory_chunks(item_id);
CREATE INDEX memory_chunks_tsv ON memory_chunks USING GIN (tsv);
CREATE INDEX memory_chunks_pending ON memory_chunks(org) WHERE embedding IS NULL;

CREATE TABLE memory_edges (
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	src_type   TEXT NOT NULL,
	src_id     TEXT NOT NULL,
	rel        TEXT NOT NULL,
	dst_type   TEXT NOT NULL,
	dst_id     TEXT NOT NULL,
	created_by TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	PRIMARY KEY (org, src_type, src_id, rel, dst_type, dst_id)
);
CREATE INDEX memory_edges_dst ON memory_edges(org, dst_type, dst_id);
`,
	// 3: feedback on memory items, which feeds curation and the reference set.
	`
CREATE TABLE memory_feedback (
	id         BIGSERIAL PRIMARY KEY,
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	item_id    TEXT NOT NULL REFERENCES memory_items(id) ON DELETE CASCADE,
	user_id    TEXT NOT NULL,
	signal     TEXT NOT NULL,
	comment    TEXT NOT NULL DEFAULT '',
	query      TEXT NOT NULL DEFAULT '',
	created_at BIGINT NOT NULL
);
CREATE INDEX memory_feedback_item ON memory_feedback(item_id);
CREATE INDEX memory_feedback_org ON memory_feedback(org, created_at);
`,
	// 4: raw events from agent hooks (docs/spec/05-memory.md, ingestion),
	// kept for a retention period and summarized per session.
	`
CREATE TABLE memory_events (
	id         BIGSERIAL PRIMARY KEY,
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	user_id    TEXT NOT NULL,
	client     TEXT NOT NULL,
	session_id TEXT NOT NULL,
	project    TEXT NOT NULL DEFAULT '',
	type       TEXT NOT NULL,
	payload    JSONB NOT NULL DEFAULT '{}',
	ts         BIGINT NOT NULL
);
CREATE INDEX memory_events_session ON memory_events(org, session_id, id);
CREATE INDEX memory_events_ts ON memory_events(ts);
`,
	// 5: the reference set and its runs (docs/spec/06-curation.md,
	// evaluation). A case is a question someone asked, the items that should
	// come back and whose eyes search with.
	`
CREATE TABLE memory_eval_cases (
	id         BIGSERIAL PRIMARY KEY,
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	user_id    TEXT NOT NULL,
	project    TEXT NOT NULL DEFAULT '',
	query      TEXT NOT NULL,
	expected   TEXT[] NOT NULL,
	source     TEXT NOT NULL,
	created_by TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	UNIQUE (org, user_id, project, query)
);
CREATE TABLE memory_eval_runs (
	id          BIGSERIAL PRIMARY KEY,
	org         TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	run_at      BIGINT NOT NULL,
	run_by      TEXT NOT NULL,
	cases       INT NOT NULL,
	skipped     INT NOT NULL,
	hit_at_5    DOUBLE PRECISION NOT NULL,
	mrr         DOUBLE PRECISION NOT NULL,
	flagged_top DOUBLE PRECISION NOT NULL,
	setup       JSONB NOT NULL DEFAULT '{}',
	misses      JSONB NOT NULL DEFAULT '[]'
);
CREATE INDEX memory_eval_runs_org ON memory_eval_runs(org, id);
`,
	// 6: language models per organization (docs/spec/10, D13): provider
	// accounts with sealed keys, the models of each task in order of
	// preference, the policy and what each call used.
	`
CREATE TABLE llm_providers (
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	name       TEXT NOT NULL,
	preset     TEXT NOT NULL,
	kind       TEXT NOT NULL,
	base_url   TEXT NOT NULL,
	api_key    TEXT NOT NULL DEFAULT '',
	key_hint   TEXT NOT NULL DEFAULT '',
	local      BOOLEAN NOT NULL DEFAULT FALSE,
	updated_by TEXT NOT NULL,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY (org, name)
);
CREATE TABLE llm_routes (
	org       TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	task      TEXT NOT NULL,
	position  INT NOT NULL,
	provider  TEXT NOT NULL,
	model     TEXT NOT NULL,
	price_in  DOUBLE PRECISION NOT NULL DEFAULT 0,
	price_out DOUBLE PRECISION NOT NULL DEFAULT 0,
	PRIMARY KEY (org, task, position)
);
CREATE TABLE llm_settings (
	org              TEXT PRIMARY KEY REFERENCES orgs(slug) ON DELETE CASCADE,
	monthly_budget   DOUBLE PRECISION NOT NULL DEFAULT 0,
	local_only       BOOLEAN NOT NULL DEFAULT FALSE,
	embed_provider   TEXT NOT NULL DEFAULT '',
	embed_model      TEXT NOT NULL DEFAULT '',
	embed_dimensions INT NOT NULL DEFAULT 0
);
CREATE TABLE llm_usage (
	id            BIGSERIAL PRIMARY KEY,
	org           TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	task          TEXT NOT NULL,
	provider      TEXT NOT NULL,
	model         TEXT NOT NULL,
	input_tokens  INT NOT NULL DEFAULT 0,
	output_tokens INT NOT NULL DEFAULT 0,
	cost          DOUBLE PRECISION NOT NULL DEFAULT 0,
	ok            BOOLEAN NOT NULL,
	error         TEXT NOT NULL DEFAULT '',
	at            BIGINT NOT NULL
);
CREATE INDEX llm_usage_org ON llm_usage(org, at);
`,
	// 7: git webhooks (docs/spec/05-memory.md, consolidation). The secret
	// and the optional API token are sealed with FIREGUILD_SECRET_KEY.
	// A delivery keeps the merged pull request until it is summarized.
	`
CREATE TABLE git_hooks (
	org         TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	provider    TEXT NOT NULL,
	secret      TEXT NOT NULL,
	secret_hint TEXT NOT NULL,
	token       TEXT NOT NULL DEFAULT '',
	token_hint  TEXT NOT NULL DEFAULT '',
	updated_by  TEXT NOT NULL,
	updated_at  BIGINT NOT NULL,
	PRIMARY KEY (org, provider)
);
CREATE TABLE git_deliveries (
	id           BIGSERIAL PRIMARY KEY,
	org          TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	provider     TEXT NOT NULL,
	key          TEXT NOT NULL,
	repo         TEXT NOT NULL,
	number       INT NOT NULL,
	title        TEXT NOT NULL,
	project      TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL,
	attempts     INT NOT NULL DEFAULT 0,
	next_at      BIGINT NOT NULL DEFAULT 0,
	error        TEXT NOT NULL DEFAULT '',
	note         TEXT NOT NULL DEFAULT '',
	item_id      TEXT NOT NULL DEFAULT '',
	payload      JSONB NOT NULL,
	received_at  BIGINT NOT NULL,
	processed_at BIGINT NOT NULL DEFAULT 0,
	UNIQUE (org, key)
);
CREATE INDEX git_deliveries_queue ON git_deliveries(status, next_at);
CREATE INDEX git_deliveries_org ON git_deliveries(org, received_at);
`,
	// 8: the daily consolidation of each organization's memory, one run
	// per local day (docs/spec/05-memory.md, consolidation).
	`
CREATE TABLE consolidation_runs (
	org         TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	day         TEXT NOT NULL,
	status      TEXT NOT NULL,
	sources     INT NOT NULL DEFAULT 0,
	batches     INT NOT NULL DEFAULT 0,
	proposals   INT NOT NULL DEFAULT 0,
	cost        DOUBLE PRECISION NOT NULL DEFAULT 0,
	note        TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	started_by  TEXT NOT NULL DEFAULT '',
	started_at  BIGINT NOT NULL,
	finished_at BIGINT NOT NULL DEFAULT 0,
	PRIMARY KEY (org, day)
);
`,
	`
ALTER TABLE memory_items ADD COLUMN last_retrieved_at BIGINT NOT NULL DEFAULT 0;

CREATE TABLE repo_file_changes (
	org     TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	project TEXT NOT NULL,
	path    TEXT NOT NULL,
	change  TEXT NOT NULL,
	lines   INT NOT NULL DEFAULT 0,
	pr_url  TEXT NOT NULL DEFAULT '',
	at      BIGINT NOT NULL
);
CREATE INDEX repo_file_changes_path ON repo_file_changes(org, project, path, at);

CREATE TABLE curation_runs (
	org         TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	week        TEXT NOT NULL,
	status      TEXT NOT NULL,
	checked     INT NOT NULL DEFAULT 0,
	proposals   INT NOT NULL DEFAULT 0,
	applied     INT NOT NULL DEFAULT 0,
	cost        DOUBLE PRECISION NOT NULL DEFAULT 0,
	note        TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	started_by  TEXT NOT NULL DEFAULT '',
	started_at  BIGINT NOT NULL,
	finished_at BIGINT NOT NULL DEFAULT 0,
	PRIMARY KEY (org, week)
);

CREATE TABLE curation_proposals (
	id         BIGSERIAL PRIMARY KEY,
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	week       TEXT NOT NULL,
	kind       TEXT NOT NULL,
	risk       TEXT NOT NULL,
	status     TEXT NOT NULL,
	project    TEXT NOT NULL DEFAULT '',
	items      TEXT[] NOT NULL,
	draft      TEXT NOT NULL DEFAULT '',
	reason     TEXT NOT NULL DEFAULT '',
	created_at BIGINT NOT NULL,
	decided_by TEXT NOT NULL DEFAULT '',
	decided_at BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX curation_proposals_open ON curation_proposals(org, status, created_at);

CREATE TABLE curation_pairs (
	org       TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	a         TEXT NOT NULL,
	b         TEXT NOT NULL,
	hash_a    TEXT NOT NULL,
	hash_b    TEXT NOT NULL,
	verdict   TEXT NOT NULL,
	judged_at BIGINT NOT NULL,
	PRIMARY KEY (org, a, b)
);
`,
	// 10: connectors of the gateway (docs/spec/04, 11).
	`
CREATE TABLE connectors (
	org         TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	slug        TEXT NOT NULL,
	title       TEXT NOT NULL DEFAULT '',
	kind        TEXT NOT NULL,
	url         TEXT NOT NULL,
	auth        TEXT NOT NULL DEFAULT 'none',
	header      TEXT NOT NULL DEFAULT '',
	secret      TEXT NOT NULL DEFAULT '',
	secret_hint TEXT NOT NULL DEFAULT '',
	disabled    BOOLEAN NOT NULL DEFAULT false,
	synced_at   BIGINT NOT NULL DEFAULT 0,
	sync_error  TEXT NOT NULL DEFAULT '',
	created_by  TEXT NOT NULL,
	created_at  BIGINT NOT NULL,
	updated_by  TEXT NOT NULL,
	updated_at  BIGINT NOT NULL,
	PRIMARY KEY (org, slug)
);

CREATE TABLE connector_tools (
	org          TEXT NOT NULL,
	connector    TEXT NOT NULL,
	name         TEXT NOT NULL,
	title        TEXT NOT NULL DEFAULT '',
	description  TEXT NOT NULL DEFAULT '',
	input_schema TEXT NOT NULL DEFAULT '{}',
	annotations  TEXT NOT NULL DEFAULT '',
	hash         TEXT NOT NULL,
	enabled      BOOLEAN NOT NULL DEFAULT false,
	approved_hash TEXT NOT NULL DEFAULT '',
	gone         BOOLEAN NOT NULL DEFAULT false,
	seen_at      BIGINT NOT NULL,
	PRIMARY KEY (org, connector, name),
	FOREIGN KEY (org, connector) REFERENCES connectors(org, slug) ON DELETE CASCADE
);

CREATE TABLE connector_grants (
	org        TEXT NOT NULL,
	connector  TEXT NOT NULL,
	kind       TEXT NOT NULL,
	subject    TEXT NOT NULL,
	created_by TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	PRIMARY KEY (org, connector, kind, subject),
	FOREIGN KEY (org, connector) REFERENCES connectors(org, slug) ON DELETE CASCADE
);

CREATE TABLE connector_calls (
	id          BIGSERIAL PRIMARY KEY,
	org         TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	user_id     TEXT NOT NULL,
	token_id    TEXT NOT NULL DEFAULT '',
	client      TEXT NOT NULL DEFAULT '',
	project     TEXT NOT NULL DEFAULT '',
	connector   TEXT NOT NULL,
	tool        TEXT NOT NULL,
	credential  TEXT NOT NULL,
	args_hash   TEXT NOT NULL,
	status      TEXT NOT NULL,
	error       TEXT NOT NULL DEFAULT '',
	duration_ms BIGINT NOT NULL,
	at          BIGINT NOT NULL
);
CREATE INDEX connector_calls_recent ON connector_calls(org, at DESC);
`,
	// 11: each person's credential for a connector (docs/spec/04).
	`
ALTER TABLE connectors ADD COLUMN oauth_client_id TEXT NOT NULL DEFAULT '';
ALTER TABLE connectors ADD COLUMN oauth_client_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE connectors ADD COLUMN oauth_client_source TEXT NOT NULL DEFAULT '';
ALTER TABLE connectors ADD COLUMN oauth_meta TEXT NOT NULL DEFAULT '';

CREATE TABLE connector_accounts (
	org        TEXT NOT NULL,
	connector  TEXT NOT NULL,
	user_id    TEXT NOT NULL,
	kind       TEXT NOT NULL,
	secret     TEXT NOT NULL,
	hint       TEXT NOT NULL DEFAULT '',
	expires_at BIGINT NOT NULL DEFAULT 0,
	error      TEXT NOT NULL DEFAULT '',
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY (org, connector, user_id),
	FOREIGN KEY (org, connector) REFERENCES connectors(org, slug) ON DELETE CASCADE,
	FOREIGN KEY (org, user_id) REFERENCES members(org, user_id) ON DELETE CASCADE
);

CREATE TABLE connector_oauth_states (
	state      TEXT PRIMARY KEY,
	org        TEXT NOT NULL,
	connector  TEXT NOT NULL,
	user_id    TEXT NOT NULL,
	verifier   TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	FOREIGN KEY (org, connector) REFERENCES connectors(org, slug) ON DELETE CASCADE
);
`,
	// 12: OpenAPI connectors: where calls go, an uploaded spec, and each
	// tool's operation.
	`
ALTER TABLE connectors ADD COLUMN base_url TEXT NOT NULL DEFAULT '';
ALTER TABLE connectors ADD COLUMN spec TEXT NOT NULL DEFAULT '';
ALTER TABLE connector_tools ADD COLUMN op TEXT NOT NULL DEFAULT '';
`,
	// 13: per-tool policy, approvals of single calls, and tool profiles.
	// Tools enabled before keep running without approval.
	`
ALTER TABLE connector_tools ADD COLUMN policy TEXT NOT NULL DEFAULT 'allow';
ALTER TABLE connector_calls ADD COLUMN approval TEXT NOT NULL DEFAULT '';

CREATE TABLE connector_approvals (
	id         TEXT PRIMARY KEY,
	org        TEXT NOT NULL,
	user_id    TEXT NOT NULL,
	connector  TEXT NOT NULL,
	tool       TEXT NOT NULL,
	args_hash  TEXT NOT NULL,
	args       TEXT NOT NULL DEFAULT '',
	status     TEXT NOT NULL,
	created_at BIGINT NOT NULL,
	decided_at BIGINT NOT NULL DEFAULT 0,
	FOREIGN KEY (org, connector) REFERENCES connectors(org, slug) ON DELETE CASCADE,
	FOREIGN KEY (org, user_id) REFERENCES members(org, user_id) ON DELETE CASCADE
);
CREATE INDEX connector_approvals_user ON connector_approvals(org, user_id, status);

CREATE TABLE connector_profiles (
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	name       TEXT NOT NULL,
	tools      TEXT NOT NULL DEFAULT '',
	updated_by TEXT NOT NULL,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY (org, name)
);
`,
	// 14: Code Mode runs, and the calls each one made.
	`
CREATE TABLE code_runs (
	id          TEXT PRIMARY KEY,
	org         TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	user_id     TEXT NOT NULL,
	token_id    TEXT NOT NULL DEFAULT '',
	client      TEXT NOT NULL DEFAULT '',
	project     TEXT NOT NULL DEFAULT '',
	code        TEXT NOT NULL,
	status      TEXT NOT NULL,
	error       TEXT NOT NULL DEFAULT '',
	calls       INTEGER NOT NULL DEFAULT 0,
	duration_ms BIGINT NOT NULL DEFAULT 0,
	at          BIGINT NOT NULL
);
CREATE INDEX code_runs_org ON code_runs(org, at DESC);
ALTER TABLE connector_calls ADD COLUMN run_id TEXT NOT NULL DEFAULT '';
`,
	// 15: the project's own cards (docs/spec/07, D8): a key per project for
	// readable ids (APP-12), its columns, the cards and what happened to them.
	`
CREATE TABLE card_projects (
	org         TEXT NOT NULL,
	project     TEXT NOT NULL,
	key         TEXT NOT NULL,
	next_number INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (org, project),
	UNIQUE (org, key),
	FOREIGN KEY (org, project) REFERENCES projects(org, slug) ON DELETE CASCADE
);
CREATE TABLE card_columns (
	org      TEXT NOT NULL,
	project  TEXT NOT NULL,
	id       TEXT NOT NULL,
	name     TEXT NOT NULL,
	position INTEGER NOT NULL,
	done     BOOLEAN NOT NULL DEFAULT false,
	PRIMARY KEY (org, project, id),
	FOREIGN KEY (org, project) REFERENCES card_projects(org, project) ON DELETE CASCADE
);
CREATE TABLE cards (
	org         TEXT NOT NULL,
	project     TEXT NOT NULL,
	number      INTEGER NOT NULL,
	title       TEXT NOT NULL,
	body        TEXT NOT NULL DEFAULT '',
	column_id   TEXT NOT NULL,
	position    DOUBLE PRECISION NOT NULL,
	assignee    TEXT NOT NULL DEFAULT '',
	labels      TEXT NOT NULL DEFAULT '',
	external_id TEXT NOT NULL DEFAULT '',
	archived    BOOLEAN NOT NULL DEFAULT false,
	created_by  TEXT NOT NULL,
	created_at  BIGINT NOT NULL,
	updated_by  TEXT NOT NULL,
	updated_at  BIGINT NOT NULL,
	PRIMARY KEY (org, project, number),
	FOREIGN KEY (org, project) REFERENCES card_projects(org, project) ON DELETE CASCADE
);
CREATE INDEX cards_column ON cards(org, project, column_id, position);
CREATE INDEX cards_assignee ON cards(org, assignee) WHERE assignee <> '';
CREATE TABLE card_activity (
	id      BIGSERIAL PRIMARY KEY,
	org     TEXT NOT NULL,
	project TEXT NOT NULL,
	number  INTEGER NOT NULL,
	actor   TEXT NOT NULL,
	client  TEXT NOT NULL DEFAULT '',
	action  TEXT NOT NULL,
	detail  TEXT NOT NULL DEFAULT '',
	at      BIGINT NOT NULL,
	FOREIGN KEY (org, project, number) REFERENCES cards(org, project, number) ON DELETE CASCADE
);
CREATE INDEX card_activity_card ON card_activity(org, project, number, id);
`,
	// 16: what each card is linked to (branches, pull requests, agent
	// sessions), and the column a merged pull request moves it to:
	// '*' is the first done column, '' leaves it where it is.
	`
CREATE TABLE card_links (
	org        TEXT NOT NULL,
	project    TEXT NOT NULL,
	number     INTEGER NOT NULL,
	kind       TEXT NOT NULL,
	key        TEXT NOT NULL,
	title      TEXT NOT NULL DEFAULT '',
	url        TEXT NOT NULL DEFAULT '',
	state      TEXT NOT NULL DEFAULT '',
	repo       TEXT NOT NULL DEFAULT '',
	actor      TEXT NOT NULL DEFAULT '',
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY (org, project, number, kind, key),
	FOREIGN KEY (org, project, number) REFERENCES cards(org, project, number) ON DELETE CASCADE
);
CREATE INDEX card_links_key ON card_links(org, kind, key);
ALTER TABLE card_projects ADD COLUMN merge_column TEXT NOT NULL DEFAULT '*';
`,
	// 17: who sees agent sessions (docs/spec/07, D14): the organization's
	// default (project '') and each project's choice: full, summary or
	// private.
	`
CREATE TABLE session_visibility (
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	project    TEXT NOT NULL DEFAULT '',
	mode       TEXT NOT NULL,
	updated_by TEXT NOT NULL,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY (org, project)
);
CREATE INDEX memory_events_user ON memory_events(org, user_id, ts);
`,
	// 18: failed sign-ins, per account and per address, for throttling
	// (docs/spec/08).
	`
CREATE TABLE login_failures (
	key          TEXT PRIMARY KEY,
	failures     INTEGER NOT NULL,
	last_at      BIGINT NOT NULL,
	locked_until BIGINT NOT NULL DEFAULT 0
);
`,
	// 19: each person's own panel preferences (theme, density, language,
	// time zone), as JSON; '{}' means the defaults.
	`
ALTER TABLE users ADD COLUMN prefs TEXT NOT NULL DEFAULT '{}';
`,
}
