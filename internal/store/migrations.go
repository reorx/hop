package store

// migrations[i] takes the database from version i to i+1. Once released, an
// entry is never edited; changes are appended.
var migrations = []string{
	`
CREATE TABLE machines (
	id                INTEGER PRIMARY KEY,
	name              TEXT NOT NULL,
	group_name        TEXT NOT NULL DEFAULT '',
	note              TEXT NOT NULL DEFAULT '',
	status            TEXT NOT NULL CHECK (status IN ('invited', 'pending', 'active', 'revoked')),
	login_user        TEXT NOT NULL,
	invite_hash       TEXT UNIQUE,
	invite_expires_at TEXT,
	public_key        TEXT,
	fingerprint       TEXT UNIQUE,
	host_keys         TEXT NOT NULL DEFAULT '',
	hostname          TEXT NOT NULL DEFAULT '',
	os                TEXT NOT NULL DEFAULT '',
	arch              TEXT NOT NULL DEFAULT '',
	enrolled_ip       TEXT NOT NULL DEFAULT '',
	expires_at        TEXT,
	created_at        TEXT NOT NULL,
	enrolled_at       TEXT,
	confirmed_at      TEXT,
	revoked_at        TEXT,
	revoke_reason     TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE UNIQUE INDEX machines_current_name ON machines(name) WHERE status <> 'revoked';

CREATE TABLE people (
	id         INTEGER PRIMARY KEY,
	name       TEXT NOT NULL UNIQUE,
	created_at TEXT NOT NULL,
	removed_at TEXT
) STRICT;

CREATE TABLE person_keys (
	id           INTEGER PRIMARY KEY,
	person_id    INTEGER NOT NULL REFERENCES people(id),
	public_key   TEXT NOT NULL,
	fingerprint  TEXT NOT NULL UNIQUE,
	comment      TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	last_used_at TEXT
) STRICT;
CREATE INDEX person_keys_person ON person_keys(person_id);

CREATE TABLE presence (
	id         INTEGER PRIMARY KEY,
	machine_id INTEGER NOT NULL REFERENCES machines(id),
	online_at  TEXT NOT NULL,
	offline_at TEXT,
	remote_ip  TEXT NOT NULL DEFAULT '',
	reason     TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX presence_machine ON presence(machine_id, online_at);

CREATE TABLE sessions (
	id         INTEGER PRIMARY KEY,
	person_id  INTEGER NOT NULL REFERENCES people(id),
	machine_id INTEGER NOT NULL REFERENCES machines(id),
	started_at TEXT NOT NULL,
	ended_at   TEXT,
	bytes_up   INTEGER NOT NULL DEFAULT 0,
	bytes_down INTEGER NOT NULL DEFAULT 0,
	reason     TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX sessions_machine ON sessions(machine_id, started_at);

CREATE TABLE events (
	id         INTEGER PRIMARY KEY,
	at         TEXT NOT NULL,
	kind       TEXT NOT NULL,
	person_id  INTEGER REFERENCES people(id),
	machine_id INTEGER REFERENCES machines(id),
	detail     TEXT NOT NULL DEFAULT '{}'
) STRICT;
CREATE INDEX events_at ON events(at);
CREATE INDEX events_machine ON events(machine_id, at);

CREATE TABLE meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) STRICT;
`,
	`
CREATE TABLE web_sessions (
	id           INTEGER PRIMARY KEY,
	token_hash   TEXT NOT NULL UNIQUE,
	person_id    INTEGER NOT NULL REFERENCES people(id),
	created_at   TEXT NOT NULL,
	last_used_at TEXT NOT NULL,
	remote_ip    TEXT NOT NULL DEFAULT '',
	user_agent   TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX web_sessions_person ON web_sessions(person_id);

-- For the timelines, which are drawn again every few seconds. The condition of a
-- query must be written exactly like this for SQLite to use the index.
CREATE INDEX events_sshd ON events(machine_id, at, id, kind) WHERE kind IN ('sshd_down', 'sshd_up');
CREATE INDEX events_started ON events(at) WHERE kind = 'started';
CREATE INDEX events_stopped ON events(at) WHERE kind = 'stopped';
CREATE INDEX presence_server_stop ON presence(offline_at) WHERE reason = 'server_stop';
`,
}
