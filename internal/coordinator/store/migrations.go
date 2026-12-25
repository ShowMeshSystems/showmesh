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

// migration is one forward-only, transactionally-applied schema change.
// Migrations are numbered contiguously from 1 for every version that has
// ever shipped; the target schema version (what migrate writes to
// PRAGMA user_version once every pending migration has applied) is the
// MAXIMUM version value across every entry in [migrations], never the
// slice's own length. Those two were identical for this project's entire
// history up to Track F seam F2, because "contiguous from 1" made length
// and maximum the same number by construction — until a branch legitimately
// holds a real gap (a schema version reserved to a DIFFERENT, not-yet-merged
// branch), at which point a count stops being a maximum: a slice of 9
// entries whose versions are 1..8,10 has length 9 but maximum 10, and only
// the maximum is safe to stamp — see [migrate]'s own doc comment for what
// goes wrong if a count is stamped instead.
//
// A migration carries EITHER sql or fn, never both. fn exists for the one
// class of change SQL cannot express here: rewriting a stored JSON
// payload through a conversion that must stay identical to the one the
// running code uses. Doing that arithmetic in SQL would be a second
// implementation of a conversion this project deliberately keeps in
// exactly one place, and the two would drift.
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
	// v21, v22, and v23 are dead numbers: each sits at or below this
	// migration's own shipped maximum (24), so migrate()'s own
	// current == target short-circuit means a migration entry at any of
	// them can never run for a store some other binary already stamped
	// at 24 or higher, exactly the failure the v25 entry below this one
	// exists to fix. The audio_sessions re-key that once reserved v21 is
	// renumbered to v27, below, for the identical reason. This migration
	// itself took the next free number (24) rather than the lowest one
	// (21) specifically to avoid colliding with that reservation when it
	// landed; that choice is left as it shipped rather than rewritten
	// here, even though a number below the maximum is unusable regardless
	// of which branch reaches it first.
	{version: 24, fn: migrateV24AudioSettingsBackfillDuckFadeDurations},
	// v25 is Track J's J1 (ADR-048, TRACK-J-fpp-fallback.md J1): the next
	// free number after v24 landed on main first. Nothing at or below the
	// shipped maximum is ever reserved for future work again after this
	// point: a reservation below the stamp is a migration that can never
	// run, which is the exact mechanism this renumbering and v21/v22's
	// own now-dead reservations both demonstrate.
	{version: 25, sql: schemaV25},
	// v26 (owner ruling 2026-08-19): renaming commands.requested_revision
	// to commands.caller_intent and formalizing its per-family
	// discriminator. Renumbered from v22, itself renumbered from v13, for
	// the identical reason v25 was renumbered from v23: a reservation at
	// or below the shipped maximum can never run.
	{version: 26, fn: migrateV26RenameRequestedRevisionToCallerIntent},
	// v27: re-keys audio_sessions from `id TEXT PRIMARY KEY` to a
	// composite `(node_id, id)` primary key (schemaV27's own doc
	// comment). Renumbered from v21 for the identical reason v25 and v26
	// were renumbered: a reservation at or below the shipped maximum can
	// never run.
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
	// v34: backfills audio.settings' two scheduled-start keys into every
	// stored revision written before they were required
	// (migrateV34AudioSettingsBackfillScheduledStartFields' own doc
	// comment, migration_v34.go). Same defect class as v20: without it an
	// upgraded coordinator cannot decode its own stored revision and stops
	// pushing audio configuration to every node. Numbered 34, not 33,
	// because 33 shipped on main as schemaV33 and a repeated number never
	// runs against a store already stamped at it.
	{version: 34, fn: migrateV34AudioSettingsBackfillScheduledStartFields},
	{version: 35, sql: schemaV35},
	// v36: adds node_cue_catalog_override, the operator's own recorded
	// acceptance of an H0.5 exclusive-claim conflict for one node's one
	// catalog revision (node_cue_catalog_override.go's own doc comment).
	// A pure addition, like schemaV17/schemaV25/schemaV33: no existing
	// table is touched.
	{version: 36, sql: schemaV36},
	// v37 (rehearsal rig, 2026-09-17): re-keys node_asset_inventory
	// (schemaV8) from `PRIMARY KEY (node_id, content_hash)` to
	// `(node_id, content_hash, runtime_filename)`, so one node may report
	// holding one content hash under more than one runtime filename
	// (schemaV37's own doc comment, migrations.go).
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

// schemaV1 creates the three tables the Step 2 round 2 store task
// requires: nodes (identity, hello contents, and capabilities), node_lwt
// (last-will/online-state evidence), and node_health (heartbeat evidence,
// including the boot ID and sequence RecordHealth uses for duplicate/
// reorder detection). node_lwt and node_health both use node_id as their
// own primary key (one row per node — only the most recently accepted
// evidence is kept, never a history) and reference nodes(node_id), so a
// health or LWT message for a node that has never sent hello still needs a
// row in nodes first; see upsertNodeStub in queries.go.
//
// All timestamp columns are TEXT, RFC3339Nano in UTC (see timeToDB/
// dbToTime in queries.go), not SQLite's own datetime affinity: this
// package parses and formats every one of them itself, rather than
// depending on the driver's time.Time conversion, so the on-disk
// representation is stable regardless of driver version.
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

// schemaV2 makes node_lwt.observed_at nullable, so an LWT delivery can
// express "age unknown" the same way node_health.observed_at already does
// (that column was nullable from schemaV1; only node_lwt was missed — see
// the Step 2 round 2 review's LWT-freshness fix). SQLite's ALTER TABLE
// cannot drop a NOT NULL constraint directly, so this follows SQLite's
// documented "12 steps to altering a table" pattern: create the new table
// shape, copy every row across unchanged (existing rows already satisfy
// NOT NULL, so this copy can never violate the relaxed constraint), drop
// the old table, and rename the new one into its place. Per migrations.go's
// append-only rule, schemaV1 above is left untouched; this is a new,
// separate migration.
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

// schemaV3 adds the Step 3 observability tables this package's
// UpsertObservation/ListObservations (observations.go) and
// AppendEvent/ListEvents/LatestEventSeq (events.go) operate on.
//
// Neither table stores a derived verdict — no state/health/is_stale
// column. schemaV1's doc comment already states this package's central
// rule (evidence is stored, a verdict is computed on read against the
// caller's clock); observations and events are bound by exactly the same
// rule, just for pkg/observation's evidence model instead of node liveness.
// observation.Observation.StateAt is what does that computation once a row
// comes back out.
//
// observations is an upsert target, never a history — one row per
// (resource_kind, resource_id, signal), which is its primary key — per the
// Step 3 contract's "Observations are stored latest-only in Step 3; RES-013
// owns time-series retention." value_kind/value_text is a discriminated
// encoding of observation.Observation.Value (bool | string | int64 |
// float64), not a single JSON or NUMERIC column: SQLite's NUMERIC affinity
// (and a naive round-trip through JSON) would silently convert an int64
// above 2^53 to a float64 and lose precision, and would not distinguish an
// integral-valued float64 from an int64 on the way back out, since both
// would decode to the same JSON number. Reading value_kind first and
// parsing value_text accordingly (encodeObservationValue/
// decodeObservationValue in observations.go) makes the round trip exact
// instead of approximate. observed_at is nullable for the identical reason
// node_health.observed_at is (see schemaV2 and HelloRecord.ObservedAt's doc
// comment in model.go): a NOT NULL DEFAULT here would silently manufacture
// a false freshness claim, which is the one thing ADR-011 exists to
// prevent.
//
// events is append-only history, ordered by seq. seq is INTEGER PRIMARY
// KEY AUTOINCREMENT specifically, not a bare INTEGER PRIMARY KEY: SQLite
// treats a bare INTEGER PRIMARY KEY as an alias for rowid and is free to
// reuse a rowid once the row with the highest value has been deleted,
// while AUTOINCREMENT keeps its own monotonic high-water mark in the
// sqlite_sequence table that survives every row being deleted. That
// distinction is the entire reason AUTOINCREMENT is spelled out here: a
// reused seq would let a client's `since` cursor silently replay events it
// has already seen, which is indistinguishable, from the wire, from a
// duplicate delivery of a change the client would then act on twice.
// LatestEventSeq reads sqlite_sequence directly rather than MAX(seq), so it
// keeps reporting the true high-water mark even if every row were ever
// deleted, by pruning or any other means — see LatestEventSeq's own doc
// comment in events.go for why this package does not rely on its own
// pruning behavior to guarantee that case is ever actually reached.
//
// idx_events_recorded_at exists for the pruner's age-based deletion
// (`DELETE FROM events WHERE recorded_at < ?` in events.go): seq order and
// recorded_at order coincide for any coordinator whose clock does not jump
// backwards, but nothing here relies on that coincidence to avoid a full
// table scan on every prune. ListEvents itself needs no index beyond the
// seq primary key: it only ever filters on `seq > ?` ordered by seq, which
// the primary key already serves.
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

// schemaV4 adds source to observations' primary key, so two collector
// sources recording the same (resource_kind, resource_id, signal) coexist as
// two rows instead of silently overwriting one another at whichever
// collector's poll/publish cadence happens to write last.
//
// Step 5 is what makes this a live defect rather than a theoretical one:
// internal/coordinator/collector/fpp (source "fpp-rest") and
// internal/coordinator/collector/fppmqtt (source "fpp-mqtt") both produce
// the identically-named signal for the same FPP instance — see the Step 5
// contract section 4.3's "signal IDs are deliberately identical" — so under
// schemaV3's (resource_kind, resource_id, signal) key, whichever source
// upserted most recently would silently erase the other's evidence, and an
// operator watching health flicker between a 1s MQTT value and a 15s REST
// value would have no way to tell the two apart, because only one row could
// ever exist. Provenance destroyed at write time this way is also
// impossible to recover: the Step 5 contract's precedence rule (resolving
// which source wins, once, at read) is meaningless if there is only ever
// one row to resolve from — see ResolveObservations in
// internal/coordinator/api for that rule; this migration is what makes both
// candidates available for it to choose between in the first place.
//
// Follows the same SQLite "12 steps to altering a table" pattern schemaV2
// already established (SQLite's ALTER TABLE cannot add a column to an
// existing composite PRIMARY KEY in place): create the new table shape,
// copy every existing row across unchanged, drop the old table, rename the
// new one into its place. Every column keeps its exact schemaV3 name, type,
// and default; only the PRIMARY KEY clause changes, so the copy can never
// violate the new (strictly wider) key — a row that was unique under
// (resource_kind, resource_id, signal) is trivially still unique once
// source is appended to that same tuple.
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

// schemaV5 adds Step 6's identity, authorization, and audit tables
// (ADR-024): principals, principal_tokens, principal_sessions, audit_log,
// and bootstrap. This is a pure-addition migration — nothing from schemaV1
// through schemaV4 is touched — so unlike schemaV2 and schemaV4 it needs
// none of SQLite's "12 steps to altering a table" dance; every statement
// below is a plain CREATE.
//
// Every table here holds a credential-adjacent secret or the evidence of
// one, so three rules apply across all five and are recorded once here
// rather than repeated per table:
//
//  1. No column in this migration ever stores a credential in the clear.
//     principals.password_hash is an argon2id PHC string (identity
//     package's password.go), never the password itself.
//     principal_tokens.digest and principal_sessions.digest are SHA-256
//     hex digests of the bearer token / session cookie value (identity
//     package's token.go and session.go), never the raw value — the same
//     reasoning ADR-009 already applies to node health evidence applies
//     here to credentials: what is stored is what survives a backup or an
//     export bundle, and a raw secret surviving either is the failure this
//     schema is built to avoid. bootstrap.code_digest follows the same
//     rule for the single-use bootstrap code (ADR-024 decision 9); the raw
//     code exists only in the file the identity package writes to the
//     data volume, never in this database.
//
//  2. None of these five tables may be included in a future ADR-009 YAML
//     export bundle by omission. A password hash, a token digest, a
//     session row, or the bootstrap file all being "just data" to a naive
//     exporter is exactly the failure ADR-009's "excluded explicitly
//     rather than by omission" rule exists to catch; whoever implements
//     export must add all five to its exclusion list explicitly, and this
//     comment is what a future contributor grepping for "export" from this
//     migration should find.
//
//     Attribution, because this comment previously blurred it: ADR-024's
//     consequences name the specific things to exclude, which are password
//     hashes, token hashes, session records, the broker credential
//     mapping, and the bootstrap file. The whole-table rule above is
//     wider than that, since it also covers audit_log and the non-secret
//     columns of principals, and it is this package's own recommendation
//     rather than a quotation of the ADR. It is kept because an export
//     bundle is configuration and none of these five tables is
//     configuration, so excluding them wholesale costs nothing and
//     removes a judgement call from whoever writes the exporter. See
//     RES-008 section 6a decision D5, and note that D4 makes secret
//     export an explicit opt-in elsewhere in the bundle, which does not
//     reopen these five.
//
//  3. audit_log is append-only. No repository method in this package may
//     ever UPDATE a row in it — see audit.go, where every write is an
//     INSERT and the only other statement audit.go issues against this
//     table is retention's bounded DELETE (pruneAudit, mirroring
//     pruneEvents in retention.go). ADR-024 decision 11 requires dispatch
//     and outcome to be separate correlated entries rather than one row
//     mutated in place — command_id is what correlates them — precisely so
//     that no code path ever needs to UPDATE this table at all.
//
// principals.generation is decision 5's per-principal generation counter:
// principal_sessions.generation is stamped with the principal's current
// generation at the moment a session is created (see identity package's
// CreateSession), and [Store.AuthenticateSession] rejects any session whose
// stored generation is less than the principal's current one. A password
// change, an admin revoke-all, or a database restore is implemented as
// bumping principals.generation — see [Store.BumpPrincipalGeneration] — not
// as touching every existing session row, which is what makes revoke-all
// O(1) instead of O(sessions).
//
// principal_tokens.generation mirrors principal_sessions.generation exactly,
// stamped at issue time the same way ([Store.CreateToken]) and checked the
// same way ([identity.Service.AuthenticateToken]) — a review finding on this
// step's own implementation caught that a bearer token carried no
// generation at all, so a SetRole/SetDisabled/RevokeAllSessions generation
// bump closed a cookie-backed stream within one revalidation tick and did
// nothing to a token-backed one (decision 12's stale-scope bound did not
// hold for tokens, which includes the UI's own break-glass path). A token
// is exactly as sensitive as a session — it authenticates the identical set
// of actions — so it gets the identical treatment rather than a
// token-specific exception.
//
// principal_tokens.hint and principal_sessions.id are both deliberately
// NOT secrets, unlike digest: hint is a short, non-secret slice of the
// token's random component (enough for an operator to tell two tokens with
// the same label apart in a listing, nowhere near enough to reconstruct the
// token — see identity package's token.go), and principal_sessions.id is an
// opaque row identifier distinct from the session's own secret value,
// specifically so that listing or revoking a session never has to return
// or accept the bearer secret again after creation — see the identity
// package's Service doc comment for why Session.ID is not treated as
// interchangeable with the cookie value the way the Step 6 contract's
// literal type comment first suggested, and why this migration stores only
// digest, never the value ID would need to equal if it were.
//
// ON DELETE CASCADE on principal_id in principal_tokens and
// principal_sessions matches the FK style schemaV1 already established for
// node_lwt/node_health referencing nodes: deleting a principal (there is no
// repository method for this yet — Step 6 adds no delete-principal
// endpoint — but the constraint is cheap to have correct now rather than
// discovered missing later) takes its tokens and sessions with it rather
// than leaving orphaned rows an unrelated future principal's row could
// collide with if ids were ever reused.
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

// schemaV6 adds Step 7's foundation tables (BUILD-PLAN Step 7, seam 0):
// configuration objects and their immutable revisions (RES-008 D1),
// declared node inventory (RES-008 D2), discovery runs, the command
// journal (ARCHITECTURE §8.1's envelope), and desired state (ADR-003's
// split, expressed in storage). This is a pure-addition migration —
// nothing from schemaV1 through schemaV5 is touched — so, like schemaV5,
// it needs none of SQLite's "12 steps to altering a table" dance; every
// statement below is a plain CREATE. This creates SIX tables, not five —
// config_objects and config_revisions are two separate tables sharing one
// file — with repository methods living in five files: config.go (both
// config tables), nodes_declared.go, discovery.go, commands.go, and
// desired_state.go, each with a *Store form and a *Tx form built over the
// identical querier-based body — see store/tx.go's [Tx] doc comment and
// [appendAuditEntry]'s pattern in audit.go, which every writer here
// follows.
//
// config_objects / config_revisions (RES-008 D1). ADR-009 makes revisions
// immutable: config_revisions has no UpdateConfigRevision method and must
// never grow one, exactly as audit_log (schemaV5) has no update path — the
// only mutable value in either table is config_objects.current_revision,
// which activates an already-written, never-edited revision. Seam A owns
// the payload schema (what payload_json actually contains per config kind)
// and the SHOWMESH_FPP_ENDPOINTS migration; this migration lands only the
// generic tables and the generic revision repository.
//
// config_revisions is NEVER pruned, by this migration or by any retention
// pass this package runs — pruning revisions would delete the rollback
// ADR-009 requires, so its unbounded growth is a recorded open item for
// RES-013 rather than a bound this package quietly imposes. node_declarations
// is the same: never pruned, for the reason its own paragraph below gives.
//
// node_declarations (RES-008 D2). node_id deliberately carries NO foreign
// key to nodes, and that absence is the point: nodes rows are observations
// from agent hellos (schemaV1) and disappear/reappear as agents connect and
// disconnect, while a declared node is an operator's durable inventory
// decision that must survive its observed row being absent — an
// ON DELETE CASCADE here would silently implement the auto-deletion
// RES-008 D6 forbids, exactly at the schema layer, the moment a node's
// nodes row happened to be purged or never existed yet. Powered-off
// equipment is normal outside display hours; this is the fourth time this
// codebase has needed "absence of evidence is not evidence of absence"
// recorded against a concrete schema decision (see schemaV3's ObservedAt
// nullability, schemaV2's LWT freshness fix, and the events/audit gap
// reporting), and the next person should inherit that reasoning rather
// than rediscover it. last_discovered_at is nullable for the identical
// reason every other "when was this last seen" column in this package is
// (schemaV1's health/LWT ObservedAt, schemaV3's observations.observed_at):
// NULL means "no complete discovery run has ever seen this node", never
// "seen at time zero" — a NOT NULL DEFAULT here would manufacture a false
// freshness claim, which is the one thing ADR-011 exists to prevent.
//
// discovery_runs. complete exists so seam B can apply Step 5's
// only-a-complete-poll-may-prune rule to node inventory instead of
// observations: only a discovery run with complete=1 may say anything
// about a node's absence, and reason exists so an incomplete run states
// WHY per ADR-020's absent-evidence rule, rather than a missing row
// standing in for "did not finish" — a run that fails partway is a row
// with complete=0 and a reason, never silence.
//
// commands. Columns are fixed by ARCHITECTURE §8.1's envelope — identifier,
// target, parameters, idempotency key, deadline, issuer, requested
// revision, confirmation method, result — so seam C's pkg/command types map
// onto this table without changing it. idempotency_key is UNIQUE, and
// replay detection is that constraint violation, never a SELECT followed
// by an INSERT: a read-then-write is a race by construction (this project
// has already shipped one test that passed or failed on scheduling rather
// than on correctness — see CLAUDE.md's Step 4/CI lessons), so
// [Store.InsertCommand]/[Tx.InsertCommand] surface a duplicate key as the
// distinguishable [ErrCommandIdempotencyKeyExists], carrying the existing
// row, rather than ever checking first. outcome_state uses
// pkg/observation's state vocabulary, matching audit_log.outcome_state
// (schemaV5): an unresolved command carries a state and a reason, never a
// null that renders as blank.
//
// desired_state (ADR-003's split, expressed in storage). value_kind/
// value_text is the identical discriminated encoding schemaV3's
// observations table uses and for the identical reason its doc comment
// gives: a single JSON or NUMERIC column loses an int64 above 2^53 and
// cannot tell an integral float from an integer on the way back —
// [encodeObservationValue]/[decodeObservationValue] (observations.go) are
// reused as-is rather than duplicated (desired_state.go has no second
// encode/decode pair). NOTHING RECONCILES THIS TABLE, and that is a
// standing constraint this migration records rather than a gap: a
// background loop comparing desired to observed and re-issuing commands to
// close any gap would make ShowMesh a second scheduler, which ADR-001
// forbids as this project's very first constraint. This table exists only
// so ADR-003's desired/observed split is expressible in storage and so a
// command's confirmation has a recorded target to compare against — that
// is the whole of what it is for in Step 7.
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

// schemaV7 adds Step 9's macro execution history (Wave 1a; ADR-031, the
// "macro execution model" record). This is a pure-addition migration —
// nothing from schemaV1 through schemaV6 is touched — so, like schemaV5
// and schemaV6, it needs none of SQLite's "12 steps to altering a table"
// dance; every statement below is a plain CREATE. Repository methods live
// in macro_runs.go, following the *Store/*Tx-form-over-one-querier-body
// pattern every writer since schemaV6 uses (see tx.go's [Tx] doc comment).
//
// STEP-9-SPEC.md §3 is explicit that this is new storage, not a config
// kind: "show.macro" and "show.action" (Track E's namespace, owned by this
// step per STEP-9-SPEC.md §5.1) are DEFINITIONS, stored as ordinary
// config_objects/config_revisions rows (schemaV6) with no new table of
// their own. A macro RUN is different — it is execution history with
// per-step outcomes, timestamps, and a link to a dispatched commands row
// — so it needs the two tables below.
//
// macro_runs. One row per submitted run (ADR-031 decision 1: a run is
// asynchronous — POST creates this row and returns immediately; nothing
// ever blocks waiting for it to reach state='finished').
//
//   - macro_revision is the macro's config_revisions.revision PINNED AT
//     SUBMISSION, never re-read from config_objects.current_revision once
//     the run exists: ADR-031's own text is "a run pins the macro revision
//     and each action revision at submission, so editing a macro at 16:58
//     cannot change what the 17:00 run does halfway through." Same reason
//     macro_run_steps.action_revision below is pinned per step.
//
//   - idempotency_key is UNIQUE, exactly like commands.idempotency_key
//     (schemaV6): replay detection for a run is that constraint, and
//     macro_runs.go's createMacroRun follows commands.go's insertCommand
//     precedent of never trusting a SELECT-then-INSERT as the actual
//     race-free source of truth for it, for the identical reason
//     (CLAUDE.md's Step 4 lesson: a read-then-write is a race by
//     construction). What is NEW here relative to insertCommand is a
//     second guard layered on top — see the next paragraph — which *is*
//     implemented as a SELECT-then-conditional-INSERT, but is safe for a
//     reason specific to this package rather than in spite of it.
//
//   - ADR-031 decision 6's overlap refusal ("a run submitted while another
//     run of the same macro is running is refused") is NOT a second UNIQUE
//     constraint (e.g. a partial unique index on (macro_object_id) WHERE
//     state='running'). It is checked by macro_runs.go's createMacroRun
//     reading macro_runs for an existing running row for the same
//     macro_object_id, then conditionally inserting, ALL inside one
//     transaction. That read-then-conditionally-write shape is exactly
//     queries.go's RecordHealth precedent (its own doc comment: "the read
//     ... and the conditional write happen in one transaction, which is
//     exactly what Store.SetMaxOpenConns(1) in open() exists to make safe
//     against a second concurrent call") — this package's connection pool
//     is capped at exactly one connection, so two concurrent
//     Store.CreateMacroRun calls cannot interleave their reads and writes
//     no matter how the Go scheduler orders them; the second call's
//     BeginTx blocks until the first's commits or rolls back. A second,
//     redundant UNIQUE index was deliberately not added: it would either
//     duplicate a guarantee the connection cap already provides, or (if
//     the cap were ever relaxed) fail in a way a partial index's ambiguous
//     "UNIQUE constraint failed" error string could not itself distinguish
//     from an idempotency_key collision without a second round of
//     substring matching layered on isUniqueConstraintErr's existing one
//     (identity.go) — see macro_runs.go's createMacroRun doc comment for
//     why idempotency lookup deliberately runs BEFORE the overlap check:
//     a legitimate retry of an already-accepted submission (same
//     idempotency_key) must return the existing run — even one still
//     state='running' — never a spurious "already in flight" refusal of
//     itself.
//
//   - completed and confirmed are INTEGER with NO "NOT NULL DEFAULT",
//     deliberately, and are the single most important columns in this
//     migration. ADR-031 decision 3 requires them kept as two separate
//     facts, never collapsed into one another or derived from each other,
//     and CLAUDE.md's own recurring defect across this project's history
//     is exactly a value that means "unknown" rendering as a value that
//     means "no" — an observations.observed_at NOT NULL DEFAULT would have
//     manufactured a false freshness claim (schemaV3), a bare boolean
//     health column would have done the identical thing for liveness
//     (ADR-011), and a NOT NULL DEFAULT 0 on either of these two columns
//     would do it again here: a run still in flight would report
//     "completed: false, confirmed: false" — indistinguishable from a run
//     that finished and failed both — rather than "not decided yet",
//     which is the true state of a running run per ADR-031 decision 3's
//     "before a run finishes, neither is known." NULL here means exactly
//     that, decoded by macro_runs.go's dbToBoolPtr into a Go *bool (nil ==
//     unknown), matching the *time.Time-for-"genuinely unknown" pattern
//     this package already uses throughout (schemaV1's HelloRecord.
//     ObservedAt, schemaV6's CommandRecord.DeadlineAt/DispatchedAt/
//     ResolvedAt). [Store.FinishMacroRun] is the only writer that ever
//     sets either column, and it always sets both to a definite value in
//     the same UPDATE — there is no code path in this package that leaves
//     a finished run with one of the pair still NULL.
//
//   - attribution_degraded IS NOT NULL DEFAULT 0, unlike completed/
//     confirmed, because ADR-031 decision 5's cost ("a macro containing
//     both a stop and a start dispatches the start with degraded
//     attribution too... it must be recorded on the wire as
//     attributionDegraded: true") is a fact about how the run's steps were
//     actually dispatched, not an outcome verdict — it is well-defined
//     (false) from the moment the row is created, unlike completed/
//     confirmed which are meaningless until the run is over.
//     [Store.SetMacroRunAttributionDegraded] flips it to true mid-run, the
//     moment the executor (Wave 2) actually hits an audit-write failure on
//     an exempt run — a capability this migration's column supports beyond
//     STEP-9-SPEC.md §6.1's literal ask of "recorded at finish", so an
//     operator watching a STILL-RUNNING macro through the read API sees
//     degraded attribution as soon as it happens rather than only once the
//     run completes; see decision 5's own text, "it must be surfaced,"
//     which this migration reads as not limited to post-hoc surfacing.
//
//   - trigger records who/what caused the run to start ("api" | "plugin" |
//     "cli" | "ui" per STEP-9-SPEC.md §6.1), which is what lets Wave 3's
//     plugin-vs-human-operator distinction exist on the wire at all — a
//     column this package stores as an opaque string and does not validate
//     the vocabulary of, matching commands.go's Action/TargetKind and
//     config.go's Source, none of which this package enforces an enum on
//     either.
//
// macro_run_steps. One row per step of a run, written once at creation
// time (all of them, in [Store.CreateMacroRun]/[Tx.CreateMacroRun]'s one
// transaction) and updated in place as each step dispatches and resolves
// — never inserted incrementally as the executor works through the run,
// so a caller reading a run mid-execution always sees every step it will
// ever have, distinguishing "not reached yet" (state carries whatever the
// executor initializes an unstarted step to) from "this run only has 3
// steps" structurally rather than by the row simply not existing yet.
//
//   - PRIMARY KEY (run_id, step_index): step_index is the step's fixed
//     position in the macro's step list at the pinned revision, assigned
//     once at creation and never renumbered.
//
//   - run_id REFERENCES macro_runs(id) ON DELETE CASCADE, matching
//     schemaV1's node_lwt/node_health FK-to-nodes style (never
//     node_declarations' or config_revisions' deliberate FK *absence* —
//     see schemaV6's doc comment for why those two are different): a
//     macro_run_steps row has no meaning independent of the run it
//     belongs to, so retention.go's pruneMacroRuns only ever issues a
//     DELETE against macro_runs itself and relies on this CASCADE (which
//     requires PRAGMA foreign_keys=on, already set unconditionally by
//     store.go's open() and proven enforced by TestOpenAppliesPragmas) to
//     take that run's steps with it — see STEP-9-SPEC.md's Wave 1a brief,
//     "deleting a run's steps with it."
//
//   - action_revision is pinned at submission for the identical reason
//     macro_runs.macro_revision is (see above): resolved once, against the
//     action object's config_revisions row current at creation time, and
//     never re-read from config_objects.current_revision thereafter.
//
//   - dispatched_at/resolved_at are nullable TEXT, matching
//     commands.dispatched_at/resolved_at (schemaV6) exactly and for the
//     identical reason (CommandRecord's doc comment in commands.go): nil
//     means "not yet", never a zero time standing in for it.
//
//   - outcome is the ADR-029-decision-4-preserving five-value vocabulary
//     STEP-9-SPEC.md §6.4 names — confirmed | unconfirmed | unconfirmable |
//     failed | skipped — plus "" for a step that has not resolved yet, which
//     is a legitimate, intentional member of THIS column's own vocabulary
//     (a step's final classification genuinely does not exist until it
//     resolves) and is why outcome alone keeps its DEFAULT ”.
//
//     outcome_state and outcome_reason are a DIFFERENT claim, corrected
//     2026-08-14 by this step's own review (finding 8): the paragraph
//     that used to stand here asserted "outcome_state/outcome_reason mirror
//     commands.outcome_state/outcome_reason... an unresolved step carries a
//     state and a reason, never a null that renders as blank" as a property
//     of this schema, and nothing enforced it. TEXT NOT NULL DEFAULT ”
//     prevents SQL NULL but permits ”, which renders identically blank —
//     createMacroRun validated every other required per-step field
//     (StepID, ActionObjectID, Integration, SafetyClass,
//     LocalFallbackClass, State) but not these two, so a step created
//     "pending" and never touched by [Store.UpdateMacroRunStepOutcome]
//     (because the process handling its run died first — a coordinator
//     restart mid-run, ADR-031 decision 4) kept outcome_state and
//     outcome_reason at ” forever: the run itself gets finished
//     completed:false by the startup reconciler, but nothing ever touched
//     macro_run_steps, so any step past the point of interruption rendered
//     as a permanently blank row. That is fppcommand_reconcile.go's own
//     original defect (see that file's doc comment: "the UI rendered
//     'Pending: this command has not yet resolved' forever"), reintroduced
//     one table over, one step down.
//
//     Fixed three ways, all in macro_runs.go: (1) createMacroRun now
//     requires OutcomeState and OutcomeReason non-empty at step creation,
//     the same way SafetyClass/LocalFallbackClass already were — see
//     [MacroRunStepOutcomeStatePending]/[MacroRunStepOutcomeReasonPending]
//     for the stated "not yet resolved" values a caller (Wave 1b/2) is
//     expected to create every step with, so "" is never even the
//     as-created value; (2) [Store.ListUnresolvedMacroRunSteps] and
//     [Store.ResolveUnresolvedMacroRunSteps] give the startup reconciler
//     (Wave 2, ADR-031 decision 4) the affordance
//     [api.ReconcileStrandedFPPCommands]'s own "resolve rather than retry"
//     shape needs one level down, at the step rather than the command, so a
//     run finished by the reconciler leaves no step behind still carrying
//     its creation-time placeholder; (3) safety_class/local_fallback_class's
//     DEFAULT ” was ALSO removed from the schema below, for the identical
//     "the Go layer already requires non-empty, so a schema DEFAULT that
//     nothing can reach is a shape that gets copied" reasoning this
//     paragraph itself is proof of (see the safety_class/local_fallback_class
//     paragraph above and STEP-9-SPEC review finding 9). outcome_state and
//     outcome_reason follow the same schema change, below.
//
//     What this migration does NOT do: validate outcome_state against
//     pkg/observation's State vocabulary, or outcome_reason against
//     anything at all — matching every other "not validated by this
//     package" precedent in this file. Presence, not vocabulary, is what
//     was missing and is what is fixed.
//
//   - command_id is nullable TEXT (not TEXT NOT NULL DEFAULT ”, unlike
//     e.g. node_declarations.last_discovery_run_id's empty-string
//     sentinel for "no discovery run yet") because "" is not a real
//     ambiguity risk for a discovery run id (an empty string could never
//     collide with a real one, so the sentinel is safe there), but this
//     column specifically needs to distinguish two genuinely different
//     reasons for having no value: an MQTT step (STEP-9-SPEC.md §7) never
//     dispatches through commands at all and will NEVER have one, versus
//     an FPP step that has not dispatched YET and will get one once it
//     does. NULL states the former; the latter round-trips through NULL
//     too until dispatch, but only ever transitions NULL -> a real id,
//     never NULL -> "" -> a real id, so there is exactly one "no value"
//     representation for both, decoded via macro_runs.go's
//     dbToStringPtr/stringPtrToDB the same *string-means-nullable pattern
//     completed/confirmed use for bool.
//
//     command_id going missing out from under a step is not a bug: commands
//     (schemaV6) is pruned by retention.go's pruneCommands while this
//     table is not individually pruned (it only disappears via CASCADE when
//     its own run is pruned), so a run older than the command retention
//     window can point at a command_id that no longer resolves. Nothing in
//     this migration or in macro_runs.go papers over that with a foreign
//     key: there is deliberately none here, matching node_declarations'
//     and config_revisions' precedent of a bare id column with no
//     REFERENCES clause where the referenced row's own lifecycle is allowed
//     to outlive or be pruned independently of the pointer to it (see
//     schemaV6's doc comment). macro_runs.go's ResolveMacroRunStepCommand
//     is the read-path primitive that turns "command_id is set but GetCommand
//     returns ErrCommandNotFound" into a named, distinguishable state
//     (CommandDetailNotRetained) rather than making a caller reinvent that
//     interpretation, or worse, silently treat a failed lookup the same as
//     command_id having been NULL all along.
//
//   - safety_class and local_fallback_class are TEXT NOT NULL, with NO
//     DEFAULT (corrected 2026-08-14 by this step's own review, finding 9: a
//     caller must supply both non-empty — see createMacroRun's validation —
//     and the only INSERT this package ever issues against this table binds
//     both columns explicitly, so a DEFAULT here was reachable by nothing;
//     it was also the wrong shape to leave in place even though nothing
//     could reach it, because "optional, defaults to the value the Go layer
//     treats as an error" is exactly the copy-pasted-into-the-next-migration
//     risk this package's schema comments exist to head off. This migration
//     itself still does not constrain either column's VOCABULARY, matching
//     integration/state's existing "not validated by this package"
//     precedent below — only presence is enforced at the schema layer now,
//     not the closed-enum membership STEP-9-SPEC.md §5.3/§5.4 define, which
//     stays Wave 2's job.) STEP-9-SPEC.md §2.5, corrected
//     2026-08-14, moved ADR-024 decision 11's audit exemption from a
//     per-RUN property to a per-STEP one: the first draft made a run exempt
//     if any step was, which let a `stopPlaylist` step launder an
//     unattributable `startPlaylist` elsewhere in the same run when the
//     audit store was down. Recording the run's OWN single
//     attribution_degraded column (below) is no longer sufficient once the
//     exemption itself is decided per step: a reader needs to know which
//     step's dispatch was exempt and which safety class earned it, not just
//     that the run as a whole was touched by degraded attribution
//     somewhere. safety_class is the pinned value of the step's action's
//     own required safetyClass field (STEP-9-SPEC.md §5.3: none | blackout
//     | stop | powerOff) at ActionRevision; local_fallback_class is the
//     macro step's own required localFallback.class (§5.4: none |
//     coordinator-required | silence). Both are resolved and pinned once,
//     at CreateMacroRun time, for the identical reason ActionRevision
//     itself is pinned (see macro_runs.macro_revision's paragraph above):
//     an operator editing the action's safety class or the macro's fallback
//     label at 16:58 must not change what a run already in flight reports
//     about itself.
//
//   - This table's own attribution_degraded (INTEGER NOT NULL DEFAULT 0,
//     not nullable, identical reasoning to macro_runs.attribution_degraded
//     above: it is well-defined false from creation, unlike completed/
//     confirmed) is the per-step half of that same correction: flipped by
//     [Store.SetMacroRunStepAttributionDegraded] the moment THIS step
//     specifically dispatched with degraded attribution, independent of
//     macro_runs.attribution_degraded, which the executor (Wave 2) is
//     expected to also set on the run per ADR-031 decision 5's "recorded on
//     the step and raised onto the run": this package stores both facts
//     and computes neither from the other.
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

// schemaV8 adds Track E's asset store tables (ADR-028): assets holds one
// row of metadata per artifact — never bytes, which live in the pluggable
// backend the assetstore package addresses (decision 4) — and
// node_asset_inventory/node_asset_reports hold what a node actually
// reports it holds. Repository methods live in assets.go and
// node_assets.go, following the *Store/*Tx-form-over-one-querier-body
// pattern every writer since schemaV6 uses (see tx.go's [Tx] doc comment).
// This is a pure-addition migration — nothing from schemaV1 through
// schemaV7 is touched.
//
// assets_identity (ADR-028 decision 1, in its original text: "identity is
// show plus logical sequence plus target plus content hash") is the
// permanent, never-pruned identity of an artifact: it has no WHERE
// clause, so re-registering a hash already seen under that identity never
// inserts a second row. assets.go's createAsset resolves the hit two ways:
// still current is the idempotent no-op (ErrAssetExists); superseded is
// ADR-028 decision 10's rollback, which un-supersedes that row instead of
// inserting a new one. Widened by schemaV28 to also key on media_type,
// alongside assets_current; this original shape is left as documentation
// of what a pre-v28 database carries.
//
// assets_current is the structural half of that same decision: at most one
// row per (show_id, sequence_id, target_kind, target_id) may have
// superseded_at IS NULL, so "two current assets for one target" cannot
// exist even transiently — a query bug or a missed supersede on some
// future write path fails the INSERT instead of silently serving two
// answers. runtime_filename is deliberately outside both indexes and every
// lookup this package performs: ADR-028 decision 1's whole point is that
// xLights gives three different artifacts for three different targets the
// identical filename, so a store keyed on it would resolve one node's
// asset to another node's content.
//
// node_asset_inventory is evidence, not desired state — what a node's own
// agent last reported actually being on its disk, replaced wholesale on
// every sync report (assets.go's ReplaceNodeAssetInventory: delete this
// node's rows, insert the new set, all in one transaction, so a reader
// never observes a half-replaced inventory).
//
// node_asset_reports exists so "we have never heard from this node" (no
// row) is distinguishable from "this node reported holding nothing"
// (a row with zero corresponding node_asset_inventory rows) — the fourth
// time this package has needed a table whose mere absence of a row is
// itself the meaningful, distinct state (see migrations.go's schemaV6
// doc comment on node_declarations for the earlier three). complete is
// INTEGER NOT NULL, unlike macro_runs.completed's deliberately nullable
// pair (schemaV7): an inventory report is never "not yet decided" the way
// an in-flight run's outcome is — the agent either finished a directory
// walk and hashed every file, or it did not, and reason states which, per
// spec §4.2 ("never reports complete: true off a partial walk").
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

// schemaV14 is the playlist-entry observation migration: the coordinator-side store for
// FPP-PLUGIN-COORDINATOR-CONTRACTS.md §1's playlist-entry observation
// ingestion. Versions 11 through 13 are reserved by other, not-yet-merged
// branches (see docs/build/IDENTIFIER-REGISTER.md) — this is a deliberate
// gap, not a mistake, per [migration]'s own doc comment on why the target
// version is a maximum over [migrations], never a count.
//
// One row per FPP instance, holding only the latest accepted observation,
// never a history (RES-018 requires current-state convergence, not a
// complete event history; see §1.1's GET endpoint doc comment).
//
// body_hash is the SHA-256 of the canonical accepted request body: it is
// what lets fppobservations.go tell an identical-sequence replay (§1.6
// step 9) apart from a genuine conflict at the same sequence, without
// re-deriving the canonical body from the stored columns.
//
// The playlist identity columns default to the empty string / zero rather
// than being nullable, matching §1.4: an "unavailable" observation still
// has a well-defined row, just with these columns unset.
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

// schemaV25 is Track J's J1 own migration (ADR-048,
// TRACK-J-fpp-fallback.md J1): the coordinator-side store for a
// compiled, signed fallback program and its per-FPP-host
// acknowledgement, one row per fpp_instance_uuid in each table, on
// node_cue_catalog_ack's exact upsert shape (schemaV17) next door:
// "the fact this host was last given/acknowledged," never re-derived
// from the coordinator's current state.
//
// fallback_programs holds the LAST PUBLISHED package for a host, not a
// history: publication is a wholesale replacement (ADR-048 decision 1,
// "It is a complete replacement, not a patch"), so a fresh compile
// upserts this row rather than appending one. program_json is the
// signed program's [fallbackprogram.SignedProgram], marshaled whole, so
// a re-fetch (a plugin re-polling GET) always reproduces exactly the
// bytes that were signed. A second, independent re-serialization at
// read time could not be guaranteed byte-identical to the signed
// payload the way replaying the stored bytes can.
//
// fallback_program_acknowledgements holds the host's own evidence of
// what it verified and installed, reported separately from
// fallback_programs for the identical reason node_cue_catalog_ack is
// its own table rather than a column on the resolved catalog: an
// acknowledgement is a report of a past fact from the other side, and
// the comparison against "what the coordinator has published now"
// happens at read time, never at write time.
//
// Both CREATE TABLE statements use IF NOT EXISTS, unlike every other
// bare CREATE TABLE in this file: internal/coordinator/audioconfigpush's
// own tests deliberately stamp PRAGMA user_version back to 18 or 19 and
// reopen the store to force migrations 19 and 20 (Go functions that
// rewrite payloads, safe to replay) to run again. schemaV25 is the first
// SQL migration to sit above that rewind point, so replaying it against
// a database that already has these tables must tolerate finding them
// present rather than fail. The other 31 CREATE TABLEs in this file
// have never sat above a rewind point a test actually exercises.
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

// migrateV26RenameRequestedRevisionToCallerIntent renames
// commands.requested_revision to commands.caller_intent (owner ruling
// 2026-08-19): the column has held four unrelated writer shapes since
// Step 9. Two are genuinely revision-shaped (a show.action invocation's
// plain revision, and a macro run's own "macro:" tagged reference, which
// embeds one); the other two are not revisions at all, but two
// DIFFERENTLY SHAPED caller-identity JSON structs, one per dispatch route
// (render, cue-catalog deploy), each carrying no revision at their own
// top level. A name built around "revision" was never true for those
// last two writers. The rename itself is metadata-only (SQLite 3.25+,
// bundled by this project's modernc.org/sqlite): every existing value,
// tagged or not, is preserved byte-for-byte, and no backfill runs. See
// [ParseCallerIntent] (caller_intent.go) for the discriminator this
// rename exists to make possible, and its own doc comment for why an
// untagged pre-v26 row is never reinterpreted as one of the tagged kinds,
// including between these two structurally similar JSON shapes.
//
// A Go function rather than bare SQL, unlike every other rename in this
// file, because this one has to tolerate being replayed against a
// database that already ran it: internal/coordinator/audioconfigpush's
// own tests rewind PRAGMA user_version to 18 (see schemaV25's own doc
// comment for the identical precedent with migrations 19 and 20) and
// reopen the store to force later migrations to run again. A bare
// ALTER TABLE commands RENAME COLUMN requested_revision TO caller_intent
// fails outright on that second pass, because the column it names no
// longer exists under that name; checking first and no-opping when it is
// already renamed is what makes replay safe, the same property CREATE
// TABLE IF NOT EXISTS gives schemaV25's own tables.
//
// Checking only "does requested_revision still exist" is not enough: that
// is also 0 if the commands table itself is missing or malformed, which
// is a genuine problem this migration must surface, not swallow. So this
// checks BOTH column names and only tolerates the one combination replay
// can actually produce (caller_intent already there, requested_revision
// gone); any other combination, including a real failure from the rename
// itself, is returned as an error rather than treated as "nothing to do".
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

// schemaV27 re-keys audio_sessions (schemaV9) from `id TEXT PRIMARY KEY`
// to a composite `(node_id, id)` primary key. This migration is numbered
// 27, not 21: migrate skips every version at or below a store's stamped
// PRAGMA user_version, and 21 already sits at or below main's shipped
// maximum, so a released binary would never run it under that number.
// The defect it fixes is that
// a session id is not globally unique — the cue and blackAndSilence
// session ids are global constants (STEP-9-SPEC.md / TRACK-C-audio-node.md's
// fixed session-id vocabulary), so two audio nodes each dispatching the
// same session id shared one row under schemaV9's bare `id` key:
// whichever node wrote second either silently overwrote the first node's
// desired state (if its own revision happened to be higher) or had ITS
// OWN write silently dropped by PutAudioSession's anti-rewind guard (if
// not) — that guard compares revisions within a row that, after this
// migration, can never again be shared by two nodes.
//
// Follows the same SQLite "12 steps to altering a table" pattern schemaV2/
// schemaV4 already established (SQLite's ALTER TABLE cannot change an
// existing PRIMARY KEY in place): create the new table shape, copy every
// existing row across unchanged — including desired_json, revision,
// created_at, and updated_at exactly as stored, so no in-flight session's
// history or revision counter is disturbed by this migration — drop the
// old table, and rename the new one into its place.
//
// audio_sessions_by_node (schemaV9) is not recreated: SQLite maintains an
// implicit index over a table's PRIMARY KEY, and (node_id, id) already
// serves every "WHERE node_id = ?" lookup ListAudioSessionsByNode issues,
// so a separate single-column index on node_id would be redundant with
// the key itself.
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

// schemaV28 widens BOTH schemaV8 unique indexes on assets to include
// media_type, because ADR-028 decision 1's original text named identity as
// "show plus logical sequence plus target plus content hash" and never
// mentioned media type: an FSEQ and an audio asset uploaded under the same
// sequence id competed for the one assets_current slot the old index
// allowed, so the second upload superseded the first regardless of media
// type, and a later render or audio resolution (assetsync/cuecatalog.go's
// resolveAssetFor, sorting every current asset for the sequence by content
// hash with no media-type filter) could then hand a cue's render output
// the audio file's name, or vice versa, decided by hash sort order rather
// than by what the output actually needed. ADR-028 decision 1 is amended
// alongside this migration: media type joins identity.
//
// assets_current: at most one CURRENT row per (show_id, sequence_id,
// target_kind, target_id, media_type), rather than per (show_id,
// sequence_id, target_kind, target_id) alone, so an FSEQ and an audio
// asset for one sequence may both be current at once.
//
// assets_identity: store/assets.go's getAssetByIdentity (createAsset's
// step 1, the idempotent-reupload and rollback precheck) is scoped to
// media_type alongside this migration, so its query and this index must
// agree on what counts as one identity or the precheck stops matching
// what the index actually enforces. Left disagreeing, registering the
// identical bytes under the same tuple but a different media type (an
// operator's mediaType form field error re-submitting a file already
// uploaded under the other type, not a sha256 collision) would pass the
// precheck, since getAssetByIdentity would find nothing under the stated
// media type, and then fail the INSERT on the OLD index's bare
// show/sequence/target/hash key: a raw UNIQUE constraint violation
// surfaced to the operator instead of the documented idempotent-no-op or
// rollback response. Widening this index alongside assets_current keeps
// store/assets.go's own "the identity check above already ruled out an
// assets_identity collision" invariant (createAsset's step-3 comment)
// true regardless of media type, rather than leaving it true only by
// the accident of every existing upload happening to use distinct bytes
// per media type.
//
// Both widenings are pure, not a data fix, for the identical reason:
// every row either old index already accepted has exactly one media type
// per (show, sequence, target[, content hash]) tuple by construction,
// since neither old index allowed anything else to coexist under it, so
// every existing current or historical row still satisfies its new, more
// permissive index unchanged. SQLite rebuilds each index against the
// existing table in place, no ALTER TABLE and no data migration is
// needed, and TestMigrateV28FromPreV28DatabaseWithExistingRows proves it
// against a seeded pre-v28 database.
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

// migrateV30AddConfigObjectDeletedAtColumn (owner ruling, tombstone delete
// for every configuration kind) adds config_objects.deleted_at: a nullable
// RFC3339Nano timestamp, NULL for a live object, set the moment an
// operator deletes a per-object configuration kind (audio.node, show,
// show.surface, show.action, show.macro, show.cue, show.playlist,
// night.session). config_revisions is untouched: a tombstone is a fact
// about config_objects' mutable pointer, never a revision of its own, so
// ADR-009's immutable revision history reads back unchanged before,
// during, and after a delete.
//
// A pure addition: every existing row's deleted_at is implicitly NULL, so
// every row this store already holds is a live object after this
// migration runs, exactly as it was before it. No data fix follows.
//
// The twelve singleton configuration kinds (fpp.endpoints, resolume.
// instances, fpp.mqtt, assets.settings, show.emergencystop, show.active,
// show.mode, audio.settings, fppconnect.settings, render.settings,
// resolume.recovery, night.session.active) never have this column set:
// this store's own repository methods (config.go) never call
// TombstoneConfigObject for them, because the API layer registers no
// DELETE route for a singleton path at all.
//
// A Go function, not a plain ALTER TABLE (schemaV18's shape, which this
// migration wrongly followed at first): internal/coordinator/audioconfigpush's
// own tests rewind PRAGMA user_version and reopen the store to force every
// later migration to run again, and a bare ALTER TABLE ... ADD COLUMN fails
// outright on that second pass ("duplicate column name") once the column
// already exists. Checking first and no-opping when it is already present
// is what makes replay safe, exactly like migrateV29AddFPPPlaylistEntry
// ObservationEvidenceBrokenColumn immediately above.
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

// schemaV37 re-keys node_asset_inventory (schemaV8) from
// `PRIMARY KEY (node_id, content_hash)` to a composite
// `(node_id, content_hash, runtime_filename)` primary key, so one node may
// report holding one content hash under more than one runtime filename.
//
// The rehearsal rig hit this on 2026-09-17: asset sync deliberately
// dispatches a second copy of an already-held content hash under a second
// runtime filename when a node is told to play another node's upload
// (ADR-028 decision 2's "the runtime filename is preserved" applied per
// target). The agent then reports both filenames for the one hash, and
// node_assets.go's replaceNodeAssetInventory tried to insert both rows
// under schemaV8's bare (node_id, content_hash) key, failing the whole
// report on a UNIQUE constraint violation
// ("node_asset_inventory.node_id, node_asset_inventory.content_hash").
// Every report for that node was then discarded, its stored report went
// stale, and cue activation refused every dispatch to it on
// [assetsync.StalenessWindow] — an announcement never reached the node.
//
// Follows the same SQLite "12 steps to altering a table" pattern schemaV2/
// schemaV4/schemaV27 already established (SQLite's ALTER TABLE cannot
// change an existing PRIMARY KEY in place): create the new table shape,
// copy every existing row across unchanged, drop the old table, and rename
// the new one into its place. This is a pure widening, not a data fix,
// matching schemaV28's identical reasoning: the new key is a strict
// superset of the old one, so a row already unique under (node_id,
// content_hash) is trivially still unique once runtime_filename is
// appended to that same tuple, and no existing row can violate it.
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

// maxMigrationVersion is the maximum [migration.version] across
// [migrations] — [migrate]'s own target. A maximum, not len(migrations):
// the two agree only while no version number is ever skipped, and a gap
// (this package's own schemaV10 entry skips 9) would let a count stamp
// the wrong value, silently hiding a later-inserted migration behind
// current == target. Factored out so tests assert against the exact
// value migrate stamps.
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
