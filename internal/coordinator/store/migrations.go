package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrSchemaTooNew is wrapped by the error [migrate] returns when the
// database's PRAGMA user_version is higher than this binary's newest known
// migration. Per ADR-009 ("downgrade is refused"), an older binary must
// refuse to touch a newer database rather than silently run against a
// schema it does not fully understand.
var ErrSchemaTooNew = errors.New("store: database schema version is newer than this binary supports")

// migration is one forward-only, transactional schema change carrying either sql or fn, never both. The target
// version is the MAXIMUM in [migrations], never its length, because versions may be skipped. Use fn to rewrite
// stored JSON with the running code's own conversion: a second implementation in SQL would drift.
type migration struct {
	version int
	sql     string
	fn      func(ctx context.Context, tx *sql.Tx) error
}

// migrations is the full ordered history of this package's schema. Append,
// never edit or remove, an existing entry: modifying a migration that has
// already shipped would silently diverge two coordinators running the same
// binary version but whose databases reached this migration at different
// git revisions.
var migrations = []migration{
	{version: 1, sql: schemaV1},
	{version: 2, sql: schemaV2},
	{version: 3, sql: schemaV3},
	{version: 4, sql: schemaV4},
	{version: 5, sql: schemaV5},
	{version: 6, sql: schemaV6},
	{version: 7, sql: schemaV7},
	{version: 8, sql: schemaV8},
	{version: 9, sql: schemaV9},
	{version: 10, sql: schemaV10},
	{version: 14, sql: schemaV14},
	{version: 15, sql: schemaV15},
	{version: 16, sql: schemaV16},
	{version: 17, sql: schemaV17},
	{version: 18, sql: schemaV18},
	{version: 19, fn: migrateV19AudioSettingsGainToDb},
	{version: 20, fn: migrateV20AudioSettingsBackfillMissingRequiredFields},
	// v21, v22 and v23 are dead numbers: a migration at or below a store's stamped version never runs.
	{version: 24, fn: migrateV24AudioSettingsBackfillDuckFadeDurations},
	// v25 (ADR-048). Never reserve a number at or below the shipped maximum: it can never run.
	{version: 25, sql: schemaV25},
	// v26: renames commands.requested_revision to commands.caller_intent and formalizes its per-family
	// discriminator.
	{version: 26, fn: migrateV26RenameRequestedRevisionToCallerIntent},
	// v27: re-keys audio_sessions from `id` to `(node_id, id)` (see schemaV27).
	{version: 27, sql: schemaV27},
	// v28 (ADR-028 decision 1's amendment, 2026-09-01): widens assets_current
	// to include media_type (schemaV28's own doc comment).
	{version: 28, sql: schemaV28},
	// v29 (owner ruling 2026-09-02): records a persisted sequence-regression
	// discontinuity directly on the instance's own row
	// (migrateV29AddFPPPlaylistEntryObservationEvidenceBrokenColumn's own
	// doc comment).
	{version: 29, fn: migrateV29AddFPPPlaylistEntryObservationEvidenceBrokenColumn},
	// v30 (owner ruling, tombstone delete for every configuration kind):
	// adds config_objects.deleted_at, a nullable tombstone marker
	// (migrateV30AddConfigObjectDeletedAtColumn's own doc comment).
	{version: 30, fn: migrateV30AddConfigObjectDeletedAtColumn},
	// v31: rewrites every stored timestamp from schemaV1's original
	// trimmed time.RFC3339Nano text to timeLayout's fixed nine-digit-
	// fraction format (migrateV31FixedWidthTimestamps's own doc comment,
	// migration_v31.go), so a plain string ORDER BY on any of this
	// package's timestamp columns sorts in true chronological order.
	{version: 31, fn: migrateV31FixedWidthTimestamps},
	// v32: adds fpp_playlist_entry_observations.playlist_loop, FPP's own
	// mainPlaylist pass counter as the plugin reported it, NULL when it
	// reported none (migrateV32AddFPPPlaylistEntryObservationPlaylistLoop
	// Column's own doc comment, migration_v32.go). Ingestion compares it to
	// see a playlist loop back into an entry it already visited, which is
	// the only signal that does so on FPP 10.
	{version: 32, fn: migrateV32AddFPPPlaylistEntryObservationPlaylistLoopColumn},
	// v33 (owner ruling 2026-09-08, "credentials into SQLite"): adds
	// credentials, a general-purpose (kind, object_id, field) -> value
	// table (credentials.go's own doc comment). The fpp.mqtt broker
	// password is its first tenant, moving out of a 0600 file on the data
	// directory (migrateFPPMQTTSecretFileToStore, fppmqttsync.go) so a
	// single SQLite backup captures every credential this coordinator
	// holds, rather than a database plus a file an operator can forget. A
	// pure addition, like schemaV7/schemaV25/schemaV28: no existing table
	// is touched.
	{version: 33, sql: schemaV33},
	// v34: backfills audio.settings' two scheduled-start keys into older revisions; without it an upgraded
	// coordinator cannot decode them and stops pushing audio configuration. A repeated version number never
	// runs on a store already stamped at it.
	{version: 34, fn: migrateV34AudioSettingsBackfillScheduledStartFields},
	{version: 35, sql: schemaV35},
	// v36: adds node_cue_catalog_override, the operator's own recorded
	// acceptance of an H0.5 exclusive-claim conflict for one node's one
	// catalog revision (node_cue_catalog_override.go's own doc comment).
	// A pure addition, like schemaV17/schemaV25/schemaV33: no existing
	// table is touched.
	{version: 36, sql: schemaV36},
	// v37: re-keys node_asset_inventory to (node_id, content_hash, runtime_filename), so one node may report
	// one content hash under several runtime filenames (see schemaV37).
	{version: 37, sql: schemaV37},
	// v38 (owner ruling 2026-09-18, PCM show audio): adds audio_renditions,
	// one row per original audio asset content hash recording its 48kHz/
	// 16-bit/stereo WAV rendition (audio_renditions.go's own doc comment).
	// A pure addition, like schemaV17/schemaV25/schemaV33/schemaV36: no
	// existing table is touched, and an audio asset with no row yet simply
	// has no rendition, which the expected-set computation treats as "keep
	// naming the original" rather than an error.
	{version: 38, sql: schemaV38},
	// v39 (ADR-051 decisions 1 and 4): backfills audio.settings'
	// multisyncFallbackWindowMs and multisyncStartLeadMs keys into every
	// stored revision written before they were required
	// (migrateV39AudioSettingsBackfillMultisyncFields's own doc comment,
	// migration_v39.go). Same defect class as v20/v34: without it an
	// upgraded coordinator cannot decode its own stored revision and
	// stops pushing audio configuration to every node.
	{version: 39, fn: migrateV39AudioSettingsBackfillMultisyncFields},
	// v40: adds night_cycle_outcomes, one row per night session cycle
	// recording how its show ended (nightcycleoutcome.go's own doc
	// comment). A pure addition, like schemaV17/schemaV25/schemaV33/
	// schemaV36/schemaV38: no existing table is touched, and a cycle that
	// ran before this migration simply has no row.
	{version: 40, sql: schemaV40},
	// v41 (ADR-053, weather delay): adds weather_delay_state. No existing
	// table is touched.
	{version: 41, sql: schemaV41},
	// v42 (ADR-053, weather delay): adds weather_delay_state.started_by_name,
	// an operator-recognizable name beside started_by.
	{version: 42, fn: migrateV42AddWeatherDelayStateStartedByNameColumn},
	{version: 43, sql: schemaV43},
	// v44 (ADR-054): adds the level 1 stop hold to night_sessions. Existing
	// rows read back with no hold.
	{version: 44, fn: migrateV44AddNightSessionStopHoldColumns},
	// v45 (ADR-055): adds node_enrollment_codes.
	{version: 45, sql: schemaV45},
	// v46: adds night_cue_outbox.node_responded_at. Existing rows read back
	// with no node time.
	{version: 46, fn: migrateV46AddNightCueOutboxNodeRespondedAt},
	// v47 (ADR-048 decision 3): adds fallback_executor_keys. No existing
	// table is touched.
	{version: 47, sql: schemaV47},
	// v48 (ADR-048 decision 4): adds fallback_player_states. No existing
	// table is touched.
	{version: 48, sql: schemaV48},
	// v49: adds companion_reports. No existing table is touched.
	{version: 49, sql: schemaV49},
	// v50 (ADR-062): adds display_brightness_ceiling. No existing table is
	// touched.
	{version: 50, sql: schemaV50},
	// v51 (ADR-070): adds companion_status. No existing table is touched.
	{version: 51, sql: schemaV51},
}

// schemaV1 creates nodes, node_lwt and node_health. The last two keep one row per node (latest only) and need
// the nodes row first (upsertNodeStub). Timestamps are TEXT RFC3339Nano UTC, formatted by this package and not
// by the driver, so the on-disk form does not depend on the driver version.
const schemaV1 = `
CREATE TABLE nodes (
	node_id           TEXT PRIMARY KEY,
	label             TEXT NOT NULL DEFAULT '',
	platform          TEXT NOT NULL DEFAULT '',
	agent_version     TEXT NOT NULL DEFAULT '',
	boot_id           TEXT NOT NULL DEFAULT '',
	started_at        TEXT,
	capabilities_json TEXT NOT NULL DEFAULT '[]',
	hello_observed_at TEXT,
	hello_provenance  TEXT NOT NULL DEFAULT '',
	hello_retained    INTEGER NOT NULL DEFAULT 0,
	first_seen_at     TEXT NOT NULL,
	updated_at        TEXT NOT NULL
);

CREATE TABLE node_lwt (
	node_id     TEXT PRIMARY KEY REFERENCES nodes(node_id) ON DELETE CASCADE,
	online      INTEGER NOT NULL,
	reason      TEXT NOT NULL DEFAULT '',
	observed_at TEXT NOT NULL,
	provenance  TEXT NOT NULL,
	retained    INTEGER NOT NULL DEFAULT 0,
	updated_at  TEXT NOT NULL
);

CREATE TABLE node_health (
	node_id     TEXT PRIMARY KEY REFERENCES nodes(node_id) ON DELETE CASCADE,
	boot_id     TEXT NOT NULL,
	sequence    INTEGER NOT NULL,
	agent_state TEXT NOT NULL DEFAULT '',
	uptime_ms   INTEGER NOT NULL DEFAULT 0,
	observed_at TEXT,
	provenance  TEXT NOT NULL DEFAULT '',
	retained    INTEGER NOT NULL DEFAULT 0,
	updated_at  TEXT NOT NULL
);
`

// schemaV2 makes node_lwt.observed_at nullable so an LWT delivery can say "age unknown". SQLite cannot drop
// NOT NULL in place, so the table is rebuilt and every row copied. schemaV1 stays untouched (append-only).
const schemaV2 = `
CREATE TABLE node_lwt_v2 (
	node_id     TEXT PRIMARY KEY REFERENCES nodes(node_id) ON DELETE CASCADE,
	online      INTEGER NOT NULL,
	reason      TEXT NOT NULL DEFAULT '',
	observed_at TEXT,
	provenance  TEXT NOT NULL,
	retained    INTEGER NOT NULL DEFAULT 0,
	updated_at  TEXT NOT NULL
);

INSERT INTO node_lwt_v2 (node_id, online, reason, observed_at, provenance, retained, updated_at)
	SELECT node_id, online, reason, observed_at, provenance, retained, updated_at FROM node_lwt;

DROP TABLE node_lwt;

ALTER TABLE node_lwt_v2 RENAME TO node_lwt;
`

// Stored evidence only: no state or staleness column in observations or events. A verdict is computed on read
// against the caller's clock (observation.Observation.StateAt). observations holds one row per key, never history.

// value_kind/value_text is a discriminated encoding, so an int64 above 2^53 keeps precision and an integral
// float stays distinct from an integer. observed_at is nullable so no default claims freshness (ADR-011).

// events is append-only. seq is AUTOINCREMENT so a deleted seq is never reused: a reused one would replay
// events past a client's `since` cursor. LatestEventSeq reads sqlite_sequence, not MAX(seq).

// schemaV3 adds observations and events. idx_events_recorded_at serves the pruner's age-based delete without
// assuming the clock never jumps back.
const schemaV3 = `
CREATE TABLE observations (
	resource_kind TEXT NOT NULL,
	resource_id   TEXT NOT NULL,
	signal        TEXT NOT NULL,
	value_kind    TEXT NOT NULL DEFAULT '',
	value_text    TEXT NOT NULL DEFAULT '',
	unit          TEXT NOT NULL DEFAULT '',
	observed_at   TEXT,
	collected_at  TEXT NOT NULL,
	source        TEXT NOT NULL DEFAULT '',
	quality       TEXT NOT NULL DEFAULT '',
	valid_for_ns  INTEGER NOT NULL DEFAULT 0,
	absence       TEXT NOT NULL DEFAULT '',
	reason        TEXT NOT NULL DEFAULT '',
	first_seen_at TEXT NOT NULL,
	updated_at    TEXT NOT NULL,
	PRIMARY KEY (resource_kind, resource_id, signal)
);

CREATE TABLE events (
	seq            INTEGER PRIMARY KEY AUTOINCREMENT,
	recorded_at    TEXT NOT NULL,
	occurred_at    TEXT,
	source         TEXT NOT NULL,
	resource_kind  TEXT NOT NULL,
	resource_id    TEXT NOT NULL,
	category       TEXT NOT NULL,
	severity       TEXT NOT NULL,
	summary        TEXT NOT NULL,
	details        TEXT NOT NULL DEFAULT '{}',
	correlation_id TEXT
);

CREATE INDEX idx_events_recorded_at ON events(recorded_at);
`

// schemaV4 adds source to observations' primary key, so two sources reporting one signal (fpp-rest and
// fpp-mqtt) keep two rows for read-time precedence instead of overwriting each other. The table is rebuilt
// and every row copied, since SQLite cannot alter a composite primary key.
const schemaV4 = `
CREATE TABLE observations_v4 (
	resource_kind TEXT NOT NULL,
	resource_id   TEXT NOT NULL,
	signal        TEXT NOT NULL,
	value_kind    TEXT NOT NULL DEFAULT '',
	value_text    TEXT NOT NULL DEFAULT '',
	unit          TEXT NOT NULL DEFAULT '',
	observed_at   TEXT,
	collected_at  TEXT NOT NULL,
	source        TEXT NOT NULL DEFAULT '',
	quality       TEXT NOT NULL DEFAULT '',
	valid_for_ns  INTEGER NOT NULL DEFAULT 0,
	absence       TEXT NOT NULL DEFAULT '',
	reason        TEXT NOT NULL DEFAULT '',
	first_seen_at TEXT NOT NULL,
	updated_at    TEXT NOT NULL,
	PRIMARY KEY (resource_kind, resource_id, signal, source)
);

INSERT INTO observations_v4 (
	resource_kind, resource_id, signal,
	value_kind, value_text, unit,
	observed_at, collected_at, source, quality, valid_for_ns,
	absence, reason,
	first_seen_at, updated_at
)
SELECT
	resource_kind, resource_id, signal,
	value_kind, value_text, unit,
	observed_at, collected_at, source, quality, valid_for_ns,
	absence, reason,
	first_seen_at, updated_at
FROM observations;

DROP TABLE observations;

ALTER TABLE observations_v4 RENAME TO observations;
`

// Never store a credential in the clear: password_hash is argon2id, token, session and bootstrap code columns
// are SHA-256 digests. What is stored survives backups and export bundles.

// Any future ADR-009 export must list all five tables as explicit exclusions. ADR-024 names fewer items; excluding
// the whole tables is this package's rule, since none is configuration (RES-008 6a D4/D5).

// audit_log is append-only: no UPDATE, only INSERT and retention's bounded DELETE. Dispatch and outcome are
// separate entries correlated by command_id (ADR-024 decision 11).

// Bumping principals.generation revokes every session and token in O(1); both tables stamp it at issue and
// reject older values. Tokens are as sensitive as sessions, so they get no exception.

// hint and principal_sessions.id are not secrets: listing or revoking never returns or accepts the secret.
// Deleting a principal cascades to its tokens and sessions.

// schemaV5 adds principals, principal_tokens, principal_sessions, audit_log and bootstrap (ADR-024).
// It is a pure addition.
const schemaV5 = `
CREATE TABLE principals (
	id            TEXT PRIMARY KEY,
	name          TEXT NOT NULL UNIQUE,
	kind          TEXT NOT NULL,
	role          TEXT NOT NULL,
	password_hash TEXT NOT NULL DEFAULT '',
	disabled      INTEGER NOT NULL DEFAULT 0,
	generation    INTEGER NOT NULL DEFAULT 0,
	created_at    TEXT NOT NULL,
	updated_at    TEXT NOT NULL
);

CREATE TABLE principal_tokens (
	id           TEXT PRIMARY KEY,
	principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
	digest       TEXT NOT NULL UNIQUE,
	hint         TEXT NOT NULL DEFAULT '',
	label        TEXT NOT NULL DEFAULT '',
	generation   INTEGER NOT NULL DEFAULT 0,
	created_at   TEXT NOT NULL,
	expires_at   TEXT,
	revoked_at   TEXT,
	last_used_at TEXT
);

CREATE INDEX idx_principal_tokens_principal_id ON principal_tokens(principal_id);

CREATE TABLE principal_sessions (
	id           TEXT PRIMARY KEY,
	principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
	digest       TEXT NOT NULL UNIQUE,
	device_label TEXT NOT NULL DEFAULT '',
	generation   INTEGER NOT NULL DEFAULT 0,
	created_at   TEXT NOT NULL,
	last_used_at TEXT NOT NULL,
	revoked_at   TEXT
);

CREATE INDEX idx_principal_sessions_principal_id ON principal_sessions(principal_id);

CREATE TABLE audit_log (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	recorded_at     TEXT NOT NULL,
	principal_id    TEXT NOT NULL DEFAULT '',
	principal_name  TEXT NOT NULL DEFAULT '',
	form            TEXT NOT NULL DEFAULT '',
	credential_id   TEXT NOT NULL DEFAULT '',
	client_addr     TEXT NOT NULL DEFAULT '',
	action          TEXT NOT NULL DEFAULT '',
	target          TEXT NOT NULL DEFAULT '',
	params_json     TEXT NOT NULL DEFAULT '{}',
	idempotency_key TEXT NOT NULL DEFAULT '',
	kind            TEXT NOT NULL,
	command_id      TEXT NOT NULL DEFAULT '',
	outcome         TEXT NOT NULL DEFAULT '',
	outcome_state   TEXT NOT NULL DEFAULT '',
	outcome_reason  TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_audit_log_recorded_at ON audit_log(recorded_at);
CREATE INDEX idx_audit_log_command_id ON audit_log(command_id);

CREATE TABLE bootstrap (
	id          INTEGER PRIMARY KEY CHECK (id = 1),
	code_digest TEXT NOT NULL,
	created_at  TEXT NOT NULL,
	expires_at  TEXT NOT NULL,
	claimed_at  TEXT
);
`

// config_revisions are immutable (ADR-009): no update method, and only config_objects.current_revision moves.
// Neither it nor node_declarations is ever pruned, because pruning would delete rollback or operator inventory.

// node_declarations.node_id has deliberately no foreign key to nodes: a declared node must survive its observed
// row being absent (RES-008 D6). NULL last_discovered_at means no complete run has seen it, never time zero.

// Only a discovery run with complete=1 may say a node is absent. An incomplete run is a row with a reason,
// never silence (ADR-020).

// commands follows ARCHITECTURE 8.1's envelope. Replay is detected by the UNIQUE idempotency_key violation,
// never SELECT-then-INSERT, which races. An unresolved command has a state and a reason, never a blank.

// desired_state uses the observations value encoding. NOTHING RECONCILES THIS TABLE: a loop re-issuing commands
// to close gaps would make ShowMesh a second scheduler, which ADR-001 forbids.

// schemaV6 adds config_objects, config_revisions, node_declarations, discovery_runs, commands and
// desired_state. It is a pure addition.
const schemaV6 = `
CREATE TABLE config_objects (
	kind             TEXT NOT NULL,
	id               TEXT NOT NULL,
	current_revision INTEGER NOT NULL DEFAULT 0,
	created_at       TEXT NOT NULL,
	updated_at       TEXT NOT NULL,
	PRIMARY KEY (kind, id)
);

CREATE TABLE config_revisions (
	kind                      TEXT NOT NULL,
	object_id                 TEXT NOT NULL,
	revision                  INTEGER NOT NULL,
	payload_json              TEXT NOT NULL,
	created_at                TEXT NOT NULL,
	created_by_principal_id   TEXT NOT NULL DEFAULT '',
	created_by_principal_name TEXT NOT NULL DEFAULT '',
	source                    TEXT NOT NULL DEFAULT '',
	note                      TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (kind, object_id, revision)
);

CREATE TABLE node_declarations (
	node_id                    TEXT PRIMARY KEY,
	label                      TEXT NOT NULL DEFAULT '',
	notes                      TEXT NOT NULL DEFAULT '',
	declared_at                TEXT NOT NULL,
	declared_by_principal_id   TEXT NOT NULL DEFAULT '',
	declared_by_principal_name TEXT NOT NULL DEFAULT '',
	last_discovery_run_id      TEXT NOT NULL DEFAULT '',
	last_discovered_at         TEXT,
	updated_at                 TEXT NOT NULL
);

CREATE TABLE discovery_runs (
	id                          TEXT PRIMARY KEY,
	started_at                  TEXT NOT NULL,
	finished_at                 TEXT,
	complete                    INTEGER NOT NULL DEFAULT 0,
	reason                      TEXT NOT NULL DEFAULT '',
	found_count                 INTEGER NOT NULL DEFAULT 0,
	initiated_by_principal_id   TEXT NOT NULL DEFAULT '',
	initiated_by_principal_name TEXT NOT NULL DEFAULT ''
);

CREATE TABLE commands (
	id                    TEXT PRIMARY KEY,
	idempotency_key       TEXT NOT NULL UNIQUE,
	action                TEXT NOT NULL,
	target_kind           TEXT NOT NULL DEFAULT '',
	target_id             TEXT NOT NULL DEFAULT '',
	params_json           TEXT NOT NULL DEFAULT '{}',
	issuer_principal_id   TEXT NOT NULL DEFAULT '',
	issuer_principal_name TEXT NOT NULL DEFAULT '',
	requested_revision    TEXT NOT NULL DEFAULT '',
	confirmation_method   TEXT NOT NULL DEFAULT '',
	deadline_at           TEXT,
	created_at            TEXT NOT NULL,
	dispatched_at         TEXT,
	resolved_at           TEXT,
	state                 TEXT NOT NULL,
	result_json           TEXT NOT NULL DEFAULT '{}',
	outcome_state         TEXT NOT NULL DEFAULT '',
	outcome_reason        TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_commands_created_at ON commands(created_at);

CREATE TABLE desired_state (
	resource_kind             TEXT NOT NULL,
	resource_id               TEXT NOT NULL,
	signal                    TEXT NOT NULL,
	value_kind                TEXT NOT NULL DEFAULT '',
	value_text                TEXT NOT NULL DEFAULT '',
	requested_at              TEXT NOT NULL,
	requested_by_principal_id TEXT NOT NULL DEFAULT '',
	command_id                TEXT NOT NULL DEFAULT '',
	deadline_at               TEXT,
	PRIMARY KEY (resource_kind, resource_id, signal)
);
`

// macro_runs pins macro_revision and each action_revision at submission, so an edit cannot change a run in
// flight (ADR-031). UNIQUE idempotency_key is the replay guard.

// Overlap refusal (ADR-031 decision 6) is a read-then-insert in one transaction, safe only because the pool has
// one connection. The idempotency lookup runs first, so a retry of a running run returns it rather than refusal.

// completed and confirmed are nullable with NO default: NULL means "not decided yet", never "no". Keep them
// separate facts (ADR-031 decision 3). FinishMacroRun sets both in one UPDATE.

// attribution_degraded is well defined as false from creation and may flip while the run is still running, so
// it is surfaced at once (ADR-031 decision 5). trigger is an unvalidated string.

// Every step row is written at run creation, so "not reached" differs from "no such step". Steps cascade with
// their run, which needs foreign_keys=on. Nil dispatched_at/resolved_at means "not yet".

// outcome is confirmed, unconfirmed, unconfirmable, failed, skipped, or empty for unresolved. outcome_state and
// outcome_reason have no default: createMacroRun requires them, so an interrupted step never renders blank.

// command_id is NULL for MQTT steps (never dispatched as commands) and undispatched FPP steps. It has no foreign
// key: commands are pruned independently, and a dangling id reads as CommandDetailNotRetained.

// safety_class and local_fallback_class are required, unvalidated, and pinned per step, because the audit
// exemption is decided per step (STEP-9-SPEC.md 2.5): one stop must not exempt a start in the same run.

// Step attribution_degraded is stored separately from the run's flag; neither is computed from the other.

// schemaV7 adds macro_runs and macro_run_steps, a pure addition. Runs are execution history, not config:
// the show.macro and show.action definitions stay in config_objects.
const schemaV7 = `
CREATE TABLE macro_runs (
	id                    TEXT PRIMARY KEY,
	macro_object_id       TEXT NOT NULL,
	macro_revision        INTEGER NOT NULL,
	show                  TEXT NOT NULL,
	trigger               TEXT NOT NULL,
	issuer_principal_id   TEXT NOT NULL DEFAULT '',
	issuer_principal_name TEXT NOT NULL DEFAULT '',
	idempotency_key       TEXT NOT NULL UNIQUE,
	created_at            TEXT NOT NULL,
	finished_at           TEXT,
	state                 TEXT NOT NULL,
	completed             INTEGER,
	confirmed             INTEGER,
	reason                TEXT NOT NULL DEFAULT '',
	attribution_degraded  INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX idx_macro_runs_created_at ON macro_runs(created_at);
CREATE INDEX idx_macro_runs_macro_object_id_state ON macro_runs(macro_object_id, state);

CREATE TABLE macro_run_steps (
	run_id                TEXT NOT NULL REFERENCES macro_runs(id) ON DELETE CASCADE,
	step_index            INTEGER NOT NULL,
	step_id               TEXT NOT NULL,
	action_object_id      TEXT NOT NULL,
	action_revision       INTEGER NOT NULL,
	integration           TEXT NOT NULL,
	safety_class          TEXT NOT NULL,
	local_fallback_class  TEXT NOT NULL,
	state                 TEXT NOT NULL,
	dispatched_at         TEXT,
	resolved_at           TEXT,
	outcome               TEXT NOT NULL DEFAULT '',
	outcome_state         TEXT NOT NULL,
	outcome_reason        TEXT NOT NULL,
	command_id            TEXT,
	attribution_degraded  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (run_id, step_index)
);
`

// assets holds metadata only, never bytes. assets_identity is permanent: a current hit is a no-op
// (ErrAssetExists) and a superseded one is un-superseded as rollback (ADR-028 decision 10).

// assets_current allows at most one unsuperseded row per target, so a missed supersede fails the INSERT.
// runtime_filename is in no index or lookup: different targets' files share a filename (ADR-028 decision 1).

// node_asset_inventory is evidence, replaced wholesale in one transaction. A missing node_asset_reports row
// means never heard from, unlike a report of nothing. complete is true only after a full walk and hash.

// schemaV8 adds assets, node_asset_inventory and node_asset_reports (ADR-028). It is a pure addition.
// schemaV28 later widens both asset indexes with media_type.
const schemaV8 = `
CREATE TABLE assets (
    id                         TEXT PRIMARY KEY,
    show_id                    TEXT NOT NULL,
    sequence_id                TEXT NOT NULL,
    target_kind                TEXT NOT NULL,   -- 'node' | 'show'
    target_id                  TEXT NOT NULL,   -- node id, or '' when target_kind='show'
    media_type                 TEXT NOT NULL,   -- 'fseq' | 'audio' | 'media'
    content_hash               TEXT NOT NULL,   -- 'sha256:<hex>'
    runtime_filename           TEXT NOT NULL,
    size_bytes                 INTEGER NOT NULL,
    backend                    TEXT NOT NULL,   -- 'volume'
    storage_key                TEXT NOT NULL,
    created_at                 TEXT NOT NULL,
    created_by_principal_id    TEXT NOT NULL,
    created_by_principal_name  TEXT NOT NULL,
    superseded_at              TEXT
);

-- ADR-028 decision 1's original text: identity is show + logical sequence +
-- target + content hash. Widened by schemaV28 to also key on media_type;
-- this original shape is left as documentation of what a pre-v28 database
-- carries.
CREATE UNIQUE INDEX assets_identity
    ON assets (show_id, sequence_id, target_kind, target_id, content_hash);

-- Exactly one CURRENT asset per (show, sequence, target), enforced structurally
-- rather than by a convention a later query could forget. Widened by
-- schemaV28 to also key on media_type; this original shape is left as
-- documentation of what a pre-v28 database carries.
CREATE UNIQUE INDEX assets_current
    ON assets (show_id, sequence_id, target_kind, target_id)
    WHERE superseded_at IS NULL;

CREATE INDEX assets_by_target ON assets (target_kind, target_id);

-- What a node reports it actually holds. Evidence, not bookkeeping.
CREATE TABLE node_asset_inventory (
    node_id          TEXT NOT NULL,
    content_hash     TEXT NOT NULL,
    runtime_filename TEXT NOT NULL,
    size_bytes       INTEGER NOT NULL,
    verified_at      TEXT NOT NULL,
    PRIMARY KEY (node_id, content_hash)
);

-- The report ITSELF, so "we have never heard from this node" is distinguishable
-- from "this node holds nothing".
CREATE TABLE node_asset_reports (
    node_id     TEXT PRIMARY KEY,
    reported_at TEXT NOT NULL,
    complete    INTEGER NOT NULL,
    reason      TEXT NOT NULL
);
`

// schemaV9 holds one durable row per audio playback session, mirroring
// the coordinator's own view of desired state (pkg/audio.
// SessionDesiredState) so a coordinator restart can still tell a stale
// command replay from a fresh one without asking the node. The node's own
// agent is a session's actual authority: a running session must survive
// coordinator loss, so this table is the coordinator's durable RECORD of
// what it last told a session to be, not a second engine.
//
// id alone is this table's PRIMARY KEY only up to this migration:
// schemaV27 re-keys it to (node_id, id), because a session id is not
// globally unique (see schemaV27's own doc comment); do not copy this
// table's shape for a new migration without reading that one first.
const schemaV9 = `
CREATE TABLE audio_sessions (
    id           TEXT PRIMARY KEY,
    node_id      TEXT NOT NULL,
    desired_json TEXT NOT NULL,
    revision     INTEGER NOT NULL,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE INDEX audio_sessions_by_node ON audio_sessions (node_id);
`

// schemaV10 is Track F seam F2's own migration: the night-session
// lifecycle controller (RESTING-MODE.md, ADR-038) and its cue outbox
// (filled by Track F seam F4).
//
// night_sessions: one row per lifecycle session; a session's own id also
// serves as its preparation epoch (RESTING-MODE.md §4.1). night_readiness_
// results: one row per run-readiness call, never updated. night_cue_outbox
// is Track F seam F4's table, created here only; its UNIQUE index on
// (session_id, cycle, phase, cue_name) is RESTING-MODE.md §7.1.1's stable
// invocation identity, with phase included because enterShow and
// enterResting may each carry a cue of the same name in one cycle.
const schemaV10 = `
CREATE TABLE night_sessions (
    id                       TEXT PRIMARY KEY,
    config_object_id         TEXT NOT NULL,
    config_revision          INTEGER NOT NULL,
    state                    TEXT NOT NULL,
    state_entered_at         TEXT NOT NULL,
    readiness_id             TEXT NOT NULL DEFAULT '',
    final_show_requested     INTEGER NOT NULL DEFAULT 0,
    final_show_requested_at  TEXT,
    admission_closed         INTEGER NOT NULL DEFAULT 0,
    admission_closed_at      TEXT,
    shutdown_intent          TEXT NOT NULL DEFAULT '',
    cycle                    INTEGER NOT NULL DEFAULT 0,
    content_anchor_json      TEXT NOT NULL DEFAULT '',
    boundary_json            TEXT NOT NULL DEFAULT '',
    armed_show_id            TEXT NOT NULL DEFAULT '',
    show_committed           INTEGER NOT NULL DEFAULT 0,
    power_phase              TEXT NOT NULL DEFAULT '',
    degraded                 INTEGER NOT NULL DEFAULT 0,
    degraded_reason          TEXT NOT NULL DEFAULT '',
    prepare_site_idempotency_key TEXT NOT NULL DEFAULT '',
    attribution_degraded     INTEGER NOT NULL DEFAULT 0,
    -- The principal who authorized this session and the lifecycle command
    -- that did it: provenance for the controller's own autonomous
    -- dispatches, surviving a restart. The controller never dispatches AS
    -- this principal; it dispatches as a system actor tied to the session.
    issuer_principal_id      TEXT NOT NULL DEFAULT '',
    issuer_principal_name    TEXT NOT NULL DEFAULT '',
    issuer_form              TEXT NOT NULL DEFAULT '',
    issuer_credential_id     TEXT NOT NULL DEFAULT '',
    issuer_command           TEXT NOT NULL DEFAULT '',
    issuer_recorded_at       TEXT,
    created_at               TEXT NOT NULL,
    updated_at               TEXT NOT NULL
);

-- GetCurrentNightSession reads "the current session" as the most recently
-- created row; this index is what keeps that query cheap as history grows.
CREATE INDEX night_sessions_created_at ON night_sessions (created_at);

-- Replay support for prepare-site (the only command that creates
-- something new): a repeat with the same key returns the original
-- session rather than minting a second one.
CREATE UNIQUE INDEX night_sessions_prepare_idempotency
    ON night_sessions (prepare_site_idempotency_key)
    WHERE prepare_site_idempotency_key != '';

CREATE TABLE night_readiness_results (
    id            TEXT PRIMARY KEY,
    session_id    TEXT NOT NULL,
    epoch_id      TEXT NOT NULL,
    completed_at  TEXT NOT NULL,
    outcome       TEXT NOT NULL,
    checks_json   TEXT NOT NULL
);

CREATE INDEX night_readiness_by_session ON night_readiness_results (session_id, completed_at);

CREATE TABLE night_cue_outbox (
    id                TEXT PRIMARY KEY,
    session_id        TEXT NOT NULL,
    cycle             INTEGER NOT NULL,
    phase             TEXT NOT NULL,
    cue_name          TEXT NOT NULL,
    action_revision   INTEGER NOT NULL,
    state             TEXT NOT NULL,
    dispatched_at     TEXT,
    resolved_at       TEXT,
    outcome           TEXT NOT NULL DEFAULT '',
    outcome_reason    TEXT NOT NULL DEFAULT '',
    created_at        TEXT NOT NULL
);

-- A stable cue invocation identity, unique across (session, cycle, phase,
-- cue) — phase is part of the key because enterShow and enterResting are
-- separately author-validated lists that may legitimately share a cue
-- name (review finding: a shared name silently returned the OTHER list's
-- already-resolved row).
CREATE UNIQUE INDEX night_cue_outbox_identity ON night_cue_outbox (session_id, cycle, phase, cue_name);
`

// schemaV14 holds only the latest accepted playlist-entry observation per FPP instance (RES-018); versions
// 11 to 13 are skipped. body_hash (SHA-256 of the normalized body) tells a replay from a conflict at the same
// sequence. Playlist identity columns default to empty or 0, so an "unavailable" observation is still a full row.
const schemaV14 = `
CREATE TABLE fpp_playlist_entry_observations (
    instance_uuid       TEXT PRIMARY KEY,
    schema_version      INTEGER NOT NULL,
    sequence            INTEGER NOT NULL,
    body_hash           TEXT NOT NULL,
    observation_json    TEXT NOT NULL,
    playlist_name       TEXT NOT NULL DEFAULT '',
    playlist_hash       TEXT NOT NULL DEFAULT '',
    section             TEXT NOT NULL DEFAULT '',
    position            INTEGER NOT NULL DEFAULT 0,
    entry_key           TEXT NOT NULL DEFAULT '',
    sequence_filename   TEXT NOT NULL DEFAULT '',
    media_filename      TEXT NOT NULL DEFAULT '',
    action              TEXT NOT NULL,
    unavailable         TEXT NOT NULL DEFAULT '',
    observed_at_millis  INTEGER NOT NULL,
    coalesced_since_previous_acknowledged INTEGER NOT NULL DEFAULT 0,
    received_at         TEXT NOT NULL
);
`

// schemaV15 is Track H seam H2's own migration: the coordinator-side
// store for FPP-PLUGIN-COORDINATOR-CONTRACTS.md §3's playlist definition
// publication, TRACK-H-H2-SPEC.md §3.
//
// One row per (instance_uuid, playlist_hash) — content-addressed, never
// overwritten (fppplaylistdefinitions.go's PutFPPPlaylistDefinition is an
// INSERT ... ON CONFLICT DO NOTHING, not an upsert). definition_json holds
// the CANONICAL bytes the coordinator itself produced, not the raw bytes
// a caller posted: H2 spec §3 says why storing the received bytes would
// leave "any question of which of two byte sequences the row represents."
// captured_at_millis mirrors fpp_playlist_entry_observations'
// observed_at_millis convention: the wire carries epoch milliseconds
// (contract §3.3's capturedAtMillis), so this column is INTEGER rather
// than this package's usual TEXT/RFC3339Nano.
const schemaV15 = `
CREATE TABLE fpp_playlist_definitions (
    instance_uuid       TEXT NOT NULL,
    playlist_hash       TEXT NOT NULL,
    playlist_name       TEXT NOT NULL,
    definition_json     TEXT NOT NULL,
    captured_at_millis  INTEGER NOT NULL,
    received_at         TEXT NOT NULL,
    PRIMARY KEY (instance_uuid, playlist_hash)
);

-- ListFPPPlaylistDefinitions and ListFPPPlaylistDefinitionsByInstance
-- both order by received_at DESC; this index keeps "newest first" and
-- retention's per-instance walk (pruneFPPPlaylistDefinitions) off a full
-- table scan as the table grows.
CREATE INDEX fpp_playlist_definitions_by_instance_received
    ON fpp_playlist_definitions (instance_uuid, received_at DESC);
`

// schemaV16 adds the coordinator-side store for one
// configured fpp.endpoints entry's observed uuid history (fppinstanceuuid.go's
// own doc comment explains the identity gap this closes and the two rules
// it must never violate). Keyed by endpoint_id, not uuid, precisely so a
// second endpoint reporting a uuid already claimed by another gets its own
// row rather than overwriting it (the duplicate-uuid rule). previous_uuid/changed_at and
// the change_acknowledged_* columns default to ” rather than being
// NULL-able, matching this package's existing convention for an optional
// TEXT column on a row that is otherwise always fully populated (see
// schemaV14's playlist_name/playlist_hash/etc.), fppinstanceuuid.go's own
// scan function treats ” as "absent" for these three columns.
const schemaV16 = `
CREATE TABLE fpp_instance_uuid_observations (
    endpoint_id                           TEXT PRIMARY KEY,
    uuid                                   TEXT NOT NULL,
    first_observed_at                     TEXT NOT NULL,
    last_observed_at                      TEXT NOT NULL,
    previous_uuid                         TEXT NOT NULL DEFAULT '',
    changed_at                            TEXT NOT NULL DEFAULT '',
    change_acknowledged_at                TEXT NOT NULL DEFAULT '',
    change_acknowledged_by_principal_id   TEXT NOT NULL DEFAULT '',
    change_acknowledged_by_principal_name TEXT NOT NULL DEFAULT '',
    updated_at                            TEXT NOT NULL
);

-- ListFPPInstanceUUIDDuplicates and GetFPPInstanceUUIDByUUID both look up
-- by uuid rather than by this table's primary key.
CREATE INDEX fpp_instance_uuid_observations_by_uuid
    ON fpp_instance_uuid_observations (uuid);
`

// schemaV17 is Track H seam H3's own migration: the coordinator-side store
// for a node's cue-catalog acknowledgement (TRACK-H-H3-SPEC.md section 4),
// mirroring node_asset_reports' exact shape (schemaV8, node_assets.go) —
// one row per node, upserted, so "the revision this node last reported
// holding" is a fact independent of whatever the coordinator resolves NOW.
// show_id and generation are stored alongside revision as the node's own
// evidence for what it was acknowledging, not re-derived from the
// coordinator's current state: an acknowledgement is a report of a past
// fact, and the comparison against "what the coordinator resolves now"
// happens at read time (assetsync/cuecatalog.go), never at write time.
const schemaV17 = `
CREATE TABLE node_cue_catalog_ack (
    node_id         TEXT PRIMARY KEY,
    revision        TEXT NOT NULL,
    show_id         TEXT NOT NULL,
    generation      INTEGER NOT NULL,
    acknowledged_at TEXT NOT NULL
);
`

// schemaV18 is Track H seam H4's own migration: entry_occurrence_sequence
// on fpp_playlist_entry_observations, the entry-START identity
// [cueactivate.activationID] (internal/coordinator/cueactivate/decide.go)
// hashes so a looping FPP playlist re-activates its Cues rather than
// replaying the first lap's stored outcome forever.
//
// fpp_playlist_entry_observations keeps only the LATEST accepted
// observation per instance (schemaV14's own doc comment); the raw wire
// `sequence` column is not usable for this by itself because it is a
// per-EVENT counter that also advances on an ordinary MultiSync position
// tick within one ongoing entry ("playing"), not only on a fresh entry
// start. entry_occurrence_sequence is instead computed at ingestion
// (fppobservations.go's handlePostFPPPlaylistEntryObservation): it is set
// to the accepted observation's own `sequence` whenever the observation's
// action is `start` or no prior row (or a different entry_key) exists, and
// carried forward from the prior row's value otherwise — so it is stable
// across repeat ticks inside one occurrence and changes on every genuine
// re-entry, including a playlist looping back to an entry it already
// visited (whose entry_key is otherwise identical to the first visit).
//
// Defaulted to 0 rather than nullable, matching every other identity
// column on this table (schemaV14's own convention): a pre-migration row
// (none exist in practice, this table is never seeded outside a live
// coordinator) would read as occurrence 0, which is a safe, ordinary value
// here rather than a sentinel.
const schemaV18 = `
ALTER TABLE fpp_playlist_entry_observations
    ADD COLUMN entry_occurrence_sequence INTEGER NOT NULL DEFAULT 0;
`

// schemaV25 stores the last published fallback program per FPP host (a complete replacement, ADR-048) with the
// signed bytes verbatim, since re-serializing may not match. Acknowledgements are the host's own report, compared
// at read time. IF NOT EXISTS because tests rewind user_version to 18 and replay every later migration.
const schemaV25 = `
CREATE TABLE IF NOT EXISTS fallback_programs (
    fpp_instance_uuid TEXT PRIMARY KEY,
    package_id        TEXT NOT NULL,
    revision          TEXT NOT NULL,
    show_id           TEXT NOT NULL,
    generation        INTEGER NOT NULL,
    program_json      TEXT NOT NULL,
    signature_b64     TEXT NOT NULL,
    expires_at        TEXT NOT NULL,
    compiled_at       TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS fallback_program_acknowledgements (
    fpp_instance_uuid    TEXT PRIMARY KEY,
    package_id           TEXT NOT NULL,
    revision             TEXT NOT NULL,
    verification_result  TEXT NOT NULL,
    installed_at         TEXT NOT NULL,
    acknowledged_at      TEXT NOT NULL
);
`

// Renames commands.requested_revision to caller_intent, keeping every value byte for byte with no backfill;
// see [ParseCallerIntent]. It is replay-safe because tests rewind user_version: only "already renamed" is
// tolerated, and any other column combination is an error, so a missing or malformed table is not hidden.
func migrateV26RenameRequestedRevisionToCallerIntent(ctx context.Context, tx *sql.Tx) error {
	var hasOldName, hasNewName int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('commands') WHERE name = 'requested_revision'`,
	).Scan(&hasOldName); err != nil {
		return fmt.Errorf("check commands.requested_revision exists: %w", err)
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('commands') WHERE name = 'caller_intent'`,
	).Scan(&hasNewName); err != nil {
		return fmt.Errorf("check commands.caller_intent exists: %w", err)
	}
	switch {
	case hasOldName == 1 && hasNewName == 0:
		if _, err := tx.ExecContext(ctx, `ALTER TABLE commands RENAME COLUMN requested_revision TO caller_intent`); err != nil {
			return fmt.Errorf("rename commands.requested_revision to caller_intent: %w", err)
		}
		return nil
	case hasOldName == 0 && hasNewName == 1:
		// Already renamed: the one replay shape this function exists to
		// tolerate.
		return nil
	default:
		return fmt.Errorf("commands table is in an unexpected state for the caller_intent rename: requested_revision present=%v, caller_intent present=%v", hasOldName == 1, hasNewName == 1)
	}
}

// schemaV27 re-keys audio_sessions to (node_id, id): cue and blackAndSilence session ids are global constants,
// so nodes sharing one row overwrote or dropped each other's state. Rows are copied unchanged, keeping revisions.
// The primary key already indexes node_id, so audio_sessions_by_node is not recreated.
const schemaV27 = `
CREATE TABLE audio_sessions_v27 (
    node_id      TEXT NOT NULL,
    id           TEXT NOT NULL,
    desired_json TEXT NOT NULL,
    revision     INTEGER NOT NULL,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (node_id, id)
);

INSERT INTO audio_sessions_v27 (node_id, id, desired_json, revision, created_at, updated_at)
    SELECT node_id, id, desired_json, revision, created_at, updated_at FROM audio_sessions;

DROP TABLE audio_sessions;

ALTER TABLE audio_sessions_v27 RENAME TO audio_sessions;
`

// schemaV28 adds media_type to both unique asset indexes, so an FSEQ and an audio asset for one sequence can
// both be current (amends ADR-028 decision 1). getAssetByIdentity must scope by media_type too, or a re-upload
// under another type hits a raw UNIQUE error. Widening cannot be violated by existing rows.
const schemaV28 = `
DROP INDEX assets_current;

CREATE UNIQUE INDEX assets_current
    ON assets (show_id, sequence_id, target_kind, target_id, media_type)
    WHERE superseded_at IS NULL;

DROP INDEX assets_identity;

CREATE UNIQUE INDEX assets_identity
    ON assets (show_id, sequence_id, target_kind, target_id, media_type, content_hash);
`

// migrateV29AddFPPPlaylistEntryObservationEvidenceBrokenColumn (owner ruling
// 2026-09-02, cue-deactivate-on-jump) adds a marker column to
// fpp_playlist_entry_observations recording a persisted sequence-regression
// discontinuity for one instance.
//
// evidence_broken_at_millis is NULL whenever this instance's stored
// observation is believed to still be corroborated, and the epoch
// milliseconds at which a sequence-regression refusal was recorded
// (fppobservations.go's handlePostFPPPlaylistEntryObservation, contract
// §1.5) otherwise. It is deliberately a column on THIS row, never a read of
// the audit_log entry that same refusal also writes: the audit write is
// best-effort (WriteAudit's own error is logged and swallowed, correct for
// a forensic record), so treating it as a control input would let a database
// write failure silently degrade a real discontinuity back into looking
// like ordinary silence, exactly when the store is already unhealthy. This
// column's own write goes through identity.AuditedWrite instead, in the
// same transaction as its own audit entry, so the two commit or fail
// together and a failure is never swallowed.
//
// cueactivate.Decide reads this field directly off the
// store.FPPPlaylistEntryObservationRecord it already takes, before routing
// on whatever fppreconcile.Reconcile computed from this same (now
// possibly-stale) row: a broken marker outranks that classification,
// because there is no outcome a discontinuity-broken row can report that is
// still safe to trust once its continuity is known to be broken.
//
// Cleared on this instance's next ACCEPTED observation, unconditionally
// (putFPPPlaylistEntryObservation's own ON CONFLICT DO UPDATE SET, and
// implicitly on a fresh INSERT) — never exclusively by the existing
// DELETE .../playlist-entry-observations/{instanceUuid} operator reset
// route. That route still works: deleting the whole row removes this column
// with it, so the very next post (nothing left to compare its sequence
// against) is unconditionally accepted and starts clean. But an operator
// reset is not the only way this instance's evidence can genuinely recover:
// if the plugin's own sequence counter climbs back past the pre-restart
// high-water mark on its own, that later post is accepted on its own
// merits, and the same evidentiary bar this coordinator already trusts
// enough to ACTIVATE a Cue from is more than enough to clear a strictly
// weaker distrust flag. Gating clearance on the operator action alone would
// leave this coordinator reporting "evidence broken" after FPP has already
// demonstrated positive, accepted evidence to the contrary — silence-shaped
// caution applied to a case that is no longer silent.
//
// Nullable rather than defaulted to a sentinel epoch (schemaV14's own
// identity columns use 0-as-absent; this one does not): 0 is itself a real,
// reachable epoch-millis value in principle, and this table is never seeded
// outside a live coordinator, so there is no pre-migration row whose absent
// value needs a safe non-NULL default the way schemaV18's
// entry_occurrence_sequence did.
//
// A Go function, unlike schemaV18's identical single-ALTER-TABLE-on-this-
// table shape, for the same reason migrateV26RenameRequestedRevisionTo
// CallerIntent is one: internal/coordinator/audioconfigpush's own tests
// rewind PRAGMA user_version to 18 and reopen the store to force every
// later migration to run again, and a bare ALTER TABLE ... ADD COLUMN fails
// outright on that second pass ("duplicate column name") once the column
// already exists. Checking first and no-opping when it is already present
// is what makes replay safe, the same property CREATE TABLE IF NOT EXISTS
// gives schemaV25's own tables and the explicit column-presence check gives
// v26's rename.
func migrateV29AddFPPPlaylistEntryObservationEvidenceBrokenColumn(ctx context.Context, tx *sql.Tx) error {
	var hasColumn int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('fpp_playlist_entry_observations') WHERE name = 'evidence_broken_at_millis'`,
	).Scan(&hasColumn); err != nil {
		return fmt.Errorf("check fpp_playlist_entry_observations.evidence_broken_at_millis exists: %w", err)
	}
	if hasColumn > 0 {
		// Already added: the one replay shape this function exists to
		// tolerate.
		return nil
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE fpp_playlist_entry_observations ADD COLUMN evidence_broken_at_millis INTEGER`); err != nil {
		return fmt.Errorf("add fpp_playlist_entry_observations.evidence_broken_at_millis: %w", err)
	}
	return nil
}

// Adds nullable config_objects.deleted_at, a tombstone that never touches config_revisions (ADR-009). Singleton
// kinds are never tombstoned: no DELETE route exists for them. It is a Go function so that replay after tests
// rewind user_version does not fail with "duplicate column name".
func migrateV30AddConfigObjectDeletedAtColumn(ctx context.Context, tx *sql.Tx) error {
	var hasColumn int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('config_objects') WHERE name = 'deleted_at'`,
	).Scan(&hasColumn); err != nil {
		return fmt.Errorf("check config_objects.deleted_at exists: %w", err)
	}
	if hasColumn > 0 {
		// Already added: the one replay shape this function exists to
		// tolerate.
		return nil
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE config_objects ADD COLUMN deleted_at TEXT`); err != nil {
		return fmt.Errorf("add config_objects.deleted_at: %w", err)
	}
	return nil
}

// schemaV33 creates credentials: a general-purpose, kind-agnostic
// (kind, object_id, field) -> value table (credentials.go's own doc
// comment). A pure addition needing no transformation of existing rows.
// IF NOT EXISTS, matching schemaV25's own precedent: this package's own
// tests rewind PRAGMA user_version to 18 and replay every later migration
// to prove replay safety, and a bare CREATE TABLE fails outright on that
// second pass ("table already exists") once the table already exists.
const schemaV33 = `
CREATE TABLE IF NOT EXISTS credentials (
	kind       TEXT NOT NULL,
	object_id  TEXT NOT NULL,
	field      TEXT NOT NULL,
	value      TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (kind, object_id, field)
);
`

// schemaV37 re-keys node_asset_inventory to (node_id, content_hash, runtime_filename): asset sync may place one
// hash under two filenames on a node, and rejecting that report stales the node and blocks cue activation.
// The table is rebuilt; the wider key cannot be violated by existing rows.
const schemaV37 = `
CREATE TABLE node_asset_inventory_v37 (
    node_id          TEXT NOT NULL,
    content_hash     TEXT NOT NULL,
    runtime_filename TEXT NOT NULL,
    size_bytes       INTEGER NOT NULL,
    verified_at      TEXT NOT NULL,
    PRIMARY KEY (node_id, content_hash, runtime_filename)
);

INSERT INTO node_asset_inventory_v37 (node_id, content_hash, runtime_filename, size_bytes, verified_at)
    SELECT node_id, content_hash, runtime_filename, size_bytes, verified_at FROM node_asset_inventory;

DROP TABLE node_asset_inventory;

ALTER TABLE node_asset_inventory_v37 RENAME TO node_asset_inventory;
`

// maxMigrationVersion is the version [migrate] stamps: the highest in [migrations], never len(migrations).
// Version numbers are skipped, so a count would hide a migration behind current == target.
func maxMigrationVersion() int {
	max := 0
	for _, m := range migrations {
		if m.version > max {
			max = m.version
		}
	}
	return max
}

// migrate applies every pending migration inside one transaction and
// refuses (wrapping [ErrSchemaTooNew]) if db's current schema version is
// newer than this binary's newest known migration. Idempotent: once the
// database is at the newest known version, calling it again is a no-op.
func migrate(ctx context.Context, db *sql.DB) error {
	target := maxMigrationVersion()

	var current int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&current); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}

	if current > target {
		return fmt.Errorf("%w: database is at schema version %d, this binary only knows up to %d",
			ErrSchemaTooNew, current, target)
	}
	if current == target {
		return nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin migration transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op once Commit succeeds

	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		if m.fn != nil {
			if err := m.fn(ctx, tx); err != nil {
				return fmt.Errorf("store: apply migration %d: %w", m.version, err)
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("store: apply migration %d: %w", m.version, err)
		}
	}

	// PRAGMA statements do not accept bound parameters in SQLite; target is
	// this package's own computed maximum migration version (see
	// [migrate]'s own doc comment for why that is a maximum and not a
	// count), never external input, so building the statement with
	// fmt.Sprintf is safe here.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, target)); err != nil {
		return fmt.Errorf("store: set schema version: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit migration transaction: %w", err)
	}
	return nil
}
