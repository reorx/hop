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
	`
-- Whoever is there may do everything so far, and keeps that. People who were
-- removed and come back are new.
ALTER TABLE people ADD COLUMN role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member'));
UPDATE people SET role = 'admin' WHERE removed_at IS NULL;

CREATE TABLE grants (
	id         INTEGER PRIMARY KEY,
	person_id  INTEGER NOT NULL REFERENCES people(id),
	group_name TEXT CHECK (group_name <> ''),
	machine_id INTEGER REFERENCES machines(id),
	created_at TEXT NOT NULL,
	CHECK ((group_name IS NULL) <> (machine_id IS NULL))
) STRICT;
CREATE UNIQUE INDEX grants_group ON grants(person_id, group_name) WHERE group_name IS NOT NULL;
CREATE UNIQUE INDEX grants_machine ON grants(machine_id, person_id) WHERE machine_id IS NOT NULL;

-- Who may log in where, and why. This is the only place that has the rules.
CREATE VIEW access AS
SELECT p.id AS person_id, m.id AS machine_id, 'admin' AS via
FROM people p CROSS JOIN machines m
WHERE p.role = 'admin' AND p.removed_at IS NULL
UNION ALL
SELECT g.person_id, m.id, 'group'
FROM grants g JOIN people p ON p.id = g.person_id JOIN machines m ON m.group_name = g.group_name
WHERE p.role = 'member' AND p.removed_at IS NULL AND m.status <> 'revoked'
UNION ALL
SELECT g.person_id, m.id, 'machine'
FROM grants g JOIN people p ON p.id = g.person_id JOIN machines m ON m.id = g.machine_id
WHERE p.role = 'member' AND p.removed_at IS NULL AND m.status <> 'revoked';

-- direct: hop connects to the machine at address, host:port, instead of the
-- machine dialing in. alert_after is in seconds: NULL is the default, 0 is never.
ALTER TABLE machines ADD COLUMN mode TEXT NOT NULL DEFAULT 'dial' CHECK (mode IN ('dial', 'direct'));
ALTER TABLE machines ADD COLUMN address TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN alert_after INTEGER CHECK (alert_after >= 0);

CREATE TABLE alerts (
	id          INTEGER PRIMARY KEY,
	machine_id  INTEGER NOT NULL REFERENCES machines(id),
	kind        TEXT NOT NULL,
	detail      TEXT NOT NULL DEFAULT '{}',
	started_at  TEXT NOT NULL,
	sent_at     TEXT,
	ended_at    TEXT,
	end_sent_at TEXT
) STRICT;
CREATE INDEX alerts_machine ON alerts(machine_id, kind, started_at);
`,
	`
-- How the connection comes back when the machine starts, if the login user has set
-- it up in the home directory. NULL if root has installed a system service.
ALTER TABLE machines ADD COLUMN startup TEXT CHECK (startup IN ('service', 'cron', 'manual'));
`,
}
