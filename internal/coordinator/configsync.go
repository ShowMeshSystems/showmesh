package coordinator

// This file is Step 7 seam A's own startup sequencing: the
// SHOWMESH_FPP_ENDPOINTS -> store migration (RES-008 D1) and the owner's
// 2026-08-12 disagreement rule, both of which must run before this
// coordinator constructs a single FPP collector — see Run in
// coordinator.go, which calls syncFPPEndpointsConfig immediately after
// identitySvc exists and before apiDeps/fppRunner are built.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// errFPPEndpointsDisagree is returned by syncFPPEndpointsConfig when
// SHOWMESH_FPP_ENDPOINTS is set and disagrees with the store's active
// fpp.endpoints configuration — the owner's 2026-08-12 decision: "refuse
// to start, naming which endpoint differs and where to change it." Run
// treats this exactly like any other fatal config error (log and exit 1),
// never a warning: the reasoning belongs here, in code, per this seam's
// spec — "the refusal lands at the moment of the mistake rather than at
// upgrade time, and the dangerous case is precisely an operator editing
// .env and expecting it to take effect. A silently ignored variable is the
// second source of truth RES-008 warns about."
var errFPPEndpointsDisagree = errors.New("coordinator: SHOWMESH_FPP_ENDPOINTS disagrees with the store's active fpp.endpoints configuration")

// syncFPPEndpointsConfig returns the authoritative endpoints: the store's once it exists, else
// env's, migrated with no principal. Differing env and store refuse to start; identical warns.
// migrationDeferred is true only when that write failed, which the store alone cannot show.
func syncFPPEndpointsConfig(ctx context.Context, st *store.Store, identitySvc identity.Service, envEndpoints []config.FPPEndpoint, now func() time.Time, logger *slog.Logger) (endpoints []config.FPPEndpoint, migrationDeferred bool, err error) {
	obj, err := st.GetConfigObject(ctx, config.FPPEndpointsConfigKind, config.FPPEndpointsConfigObjectID)
	switch {
	case errors.Is(err, store.ErrConfigObjectNotFound):
		return migrateFPPEndpointsFromEnv(ctx, identitySvc, envEndpoints, now, logger)
	case err != nil:
		return nil, false, fmt.Errorf("coordinator: read fpp.endpoints config object: %w", err)
	}

	// A zero CurrentRevision or a dangling revision pointer is logged and treated as no
	// active configuration: the coordinator must start and stay up (constraint 13).
	if obj.CurrentRevision == 0 {
		logger.Warn("fpp.endpoints config object exists but has no active revision (current_revision == 0); " +
			"treating this as no active fpp.endpoints configuration rather than refusing to start")
		return nil, false, nil
	}

	rev, err := st.GetConfigRevision(ctx, config.FPPEndpointsConfigKind, config.FPPEndpointsConfigObjectID, obj.CurrentRevision)
	if errors.Is(err, store.ErrConfigRevisionNotFound) {
		logger.Warn("fpp.endpoints config object's active revision pointer names a revision this store does not hold "+
			"(a store-integrity condition, not a normal startup state); treating this as no active fpp.endpoints "+
			"configuration rather than refusing to start",
			"current_revision", obj.CurrentRevision)
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("coordinator: read active fpp.endpoints config revision %d: %w", obj.CurrentRevision, err)
	}
	storedEndpoints, err := config.DecodeFPPEndpointsPayload(rev.PayloadJSON)
	if err != nil {
		return nil, false, fmt.Errorf("coordinator: decode active fpp.endpoints config payload: %w", err)
	}

	if len(envEndpoints) == 0 {
		// Nothing in the environment to compare against; the store is
		// already authoritative from a prior migration or API/CLI write.
		return storedEndpoints, false, nil
	}

	if config.FPPEndpointsEqual(storedEndpoints, envEndpoints) {
		logger.Warn("SHOWMESH_FPP_ENDPOINTS is still set and matches the store's active fpp.endpoints configuration exactly. " +
			"The store is now authoritative (RES-008 D1) — this variable is no longer read for anything and may be removed " +
			"from your environment.")
		return storedEndpoints, false, nil
	}

	return nil, false, fmt.Errorf("%w: %s", errFPPEndpointsDisagree, diffFPPEndpoints(storedEndpoints, envEndpoints))
}

// resolveAuthoritativeFPPEndpoints returns cfg with FPPEndpoints overwritten by
// [syncFPPEndpointsConfig]'s result, which everything downstream must use. It is separate from
// Run so a test can cover the assignment.
func resolveAuthoritativeFPPEndpoints(ctx context.Context, st *store.Store, identitySvc identity.Service, cfg config.Config, now func() time.Time, logger *slog.Logger) (config.Config, bool, error) {
	authoritativeFPPEndpoints, migrationDeferred, err := syncFPPEndpointsConfig(ctx, st, identitySvc, cfg.FPPEndpoints, now, logger)
	if err != nil {
		return cfg, false, err
	}
	cfg.FPPEndpoints = authoritativeFPPEndpoints
	// With the variable removed, a fresh data volume resolves to zero endpoints on an otherwise
	// healthy-looking startup, so "will collect from nothing" is a warning.
	if len(cfg.FPPEndpoints) == 0 {
		logger.Warn("resolved authoritative fpp.endpoints configuration (RES-008 D1): zero endpoints configured. " +
			"No FPP instances are configured and nothing will be collected. If this is unexpected, check that a " +
			"data volume was not restored from an empty or wrong backup, and that PUT /api/v1/config/fpp.endpoints " +
			"(or SHOWMESH_FPP_ENDPOINTS, on first boot) actually named your FPP hosts.")
	} else {
		logger.Info("resolved authoritative fpp.endpoints configuration (RES-008 D1)",
			"fpp_endpoint_count", len(cfg.FPPEndpoints))
	}
	return cfg, migrationDeferred, nil
}

// migrateFPPEndpointsFromEnv does the one-time env to store migration. A failed write persists
// nothing and does not stop startup (constraint 13; ADR-024 decision 11 holds by rollback).
// The deferral is reported by the API and retried only on the next boot.
func migrateFPPEndpointsFromEnv(ctx context.Context, identitySvc identity.Service, envEndpoints []config.FPPEndpoint, now func() time.Time, logger *slog.Logger) (endpoints []config.FPPEndpoint, migrationDeferred bool, err error) {
	if len(envEndpoints) == 0 {
		// Nothing configured anywhere: matches today's pre-migration
		// behavior exactly (no FPP collector runs).
		return nil, false, nil
	}

	payloadJSON, err := config.EncodeFPPEndpointsPayload(envEndpoints)
	if err != nil {
		return nil, false, fmt.Errorf("coordinator: encode fpp.endpoints migration payload: %w", err)
	}

	writeErr := identitySvc.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		if _, cerr := tx.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
			Kind:        config.FPPEndpointsConfigKind,
			ObjectID:    config.FPPEndpointsConfigObjectID,
			Revision:    1,
			PayloadJSON: payloadJSON,
			// CreatedByPrincipalID/CreatedByPrincipalName deliberately left
			// empty: a startup migration has no principal, and inventing
			// one (e.g. "system") would misattribute this row to a
			// principal that never authenticated — see
			// v1.FPPEndpointsConfigResponse's doc comment for how the API
			// renders that absence (null, not a fabricated name).
			Source: config.FPPEndpointsSourceEnvMigration,
			Note:   "migrated from SHOWMESH_FPP_ENDPOINTS at coordinator startup",
		}); cerr != nil {
			return identity.AuditEntry{}, cerr
		}
		if _, aerr := tx.ActivateConfigRevision(ctx, config.FPPEndpointsConfigKind, config.FPPEndpointsConfigObjectID, 1); aerr != nil {
			return identity.AuditEntry{}, aerr
		}
		return identity.AuditEntry{
			// Timestamp is the only field this entry carries beyond the
			// action/target/params triple: PrincipalID/PrincipalName/Form/
			// CredentialID all stay their zero value ("no principal"),
			// which is the honest attribution for a migration nothing
			// authenticated to trigger — see this function's doc comment.
			Timestamp: now(),
			Action:    "config.migrate",
			Target:    config.FPPEndpointsConfigKind,
			Params: map[string]any{
				"source":        config.FPPEndpointsSourceEnvMigration,
				"endpointCount": len(envEndpoints),
			},
			Kind: identity.AuditAdmin,
		}, nil
	})
	if writeErr != nil {
		reportDeferredFPPEndpointsMigration(logger, envEndpoints, writeErr)
		// envEndpoints, not nil: this boot must still collect from every configured host, rather than start
		// looking healthy and collect from nothing.
		return envEndpoints, true, nil
	}

	// Logged on the migrating boot, since the identical-values branch cannot run until the next.
	logger.Warn("migrated SHOWMESH_FPP_ENDPOINTS into the coordinator's store as fpp.endpoints revision 1 (RES-008 D1). " +
		"The store is now authoritative — this variable is no longer read for anything and may be removed from your " +
		"environment. Leaving it set is safe as long as it continues to match the store's active configuration; a later " +
		"restart with a DIFFERENT value refuses to start rather than silently overriding the store.")

	return envEndpoints, false, nil
}

// reportDeferredFPPEndpointsMigration logs the one channel an operator has
// for a migration that did not happen, at ERROR because nothing else on
// this startup path will look wrong: the coordinator comes up, the
// collector runs against the environment's endpoint list, and /readyz is
// OK. The two failure modes are named apart because their remedies differ;
// see [identity.ErrAuditWrite] for the distinction AuditedWrite preserves.
//
// Unlike seam C's degraded-attribution report (api/fppcommand_handler.go),
// this deliberately does NOT also write to stderr. That one exists because
// an unattributed state change really happened and the audit row that
// would have recorded it is gone, so a plain-text line on a second stream
// is the substitute record. Here the transaction rolled back and no state
// change exists to attribute, so this is a diagnostic, not a record, and
// the coordinator's own JSON logger is the right and only place for it.
func reportDeferredFPPEndpointsMigration(logger *slog.Logger, envEndpoints []config.FPPEndpoint, writeErr error) {
	cause := "the fpp.endpoints config revision itself could not be written"
	if errors.Is(writeErr, identity.ErrAuditWrite) {
		cause = "the fpp.endpoints config revision was written but its audit entry could not be recorded alongside it, so the whole transaction rolled back"
	}
	logger.Error("could not migrate SHOWMESH_FPP_ENDPOINTS into the coordinator's store (RES-008 D1): "+cause+". "+
		"Nothing was persisted and the coordinator is starting anyway, collecting from SHOWMESH_FPP_ENDPOINTS exactly as it "+
		"did before this migration existed; the migration is retried on every start. This usually means the data volume is "+
		"full, read-only, or the database is damaged: fix that and restart. Until the migration succeeds, DO NOT remove "+
		"SHOWMESH_FPP_ENDPOINTS: it is the only copy of this coordinator's endpoint list, and removing it would resolve this "+
		"coordinator to zero endpoints on its next restart. PUT /api/v1/config/fpp.endpoints is refused with 409 for as long "+
		"as that variable is set, which is true whether or not this migration succeeded.",
		"error", writeErr, "fpp_endpoint_count", len(envEndpoints))
}

// diffFPPEndpoints renders a human-readable description of exactly which
// endpoints differ between the store's active configuration and
// SHOWMESH_FPP_ENDPOINTS, for [errFPPEndpointsDisagree]'s error message —
// the owner's 2026-08-12 decision requires "naming which endpoint differs
// and where to change it," not merely stating that the two disagree.
func diffFPPEndpoints(stored, env []config.FPPEndpoint) string {
	storedByID := make(map[string]string, len(stored))
	for _, e := range stored {
		storedByID[e.ID] = e.URL
	}
	envByID := make(map[string]string, len(env))
	for _, e := range env {
		envByID[e.ID] = e.URL
	}

	msg := "the store's active fpp.endpoints configuration is authoritative (RES-008 D1); " +
		"either remove SHOWMESH_FPP_ENDPOINTS from your environment to accept it, or change it to match. Differences: "

	first := true
	appendDiff := func(s string) {
		if !first {
			msg += "; "
		}
		msg += s
		first = false
	}

	for id, envURL := range envByID {
		storedURL, ok := storedByID[id]
		switch {
		case !ok:
			appendDiff(fmt.Sprintf("id %q is in SHOWMESH_FPP_ENDPOINTS (url %q) but not in the store", id, envURL))
		case storedURL != envURL:
			appendDiff(fmt.Sprintf("id %q: SHOWMESH_FPP_ENDPOINTS has url %q, the store has %q", id, envURL, storedURL))
		}
	}
	for id, storedURL := range storedByID {
		if _, ok := envByID[id]; !ok {
			appendDiff(fmt.Sprintf("id %q is in the store (url %q) but not in SHOWMESH_FPP_ENDPOINTS", id, storedURL))
		}
	}
	return msg
}
