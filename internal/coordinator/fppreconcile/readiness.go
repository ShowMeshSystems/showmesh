package fppreconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/coordinator/versions"
	"github.com/showmeshsystems/showmesh/internal/version"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/fppidentity"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// ReadinessCondition was TRACK-H-H2-SPEC.md section 6's closed,
// five-member vocabulary for why an FPP-backed Playlist is not ready,
// checked in order and stopped at the first failing one — "an FPP-backed
// Playlist is ready when all of these hold, and reports the exact failing
// one when not." That vocabulary is now open (docs/build/
// IDENTIFIER-REGISTER.md's "Playlist readiness conditions" section) and
// has taken four additions since; see docs/build/
// TRACK-H-cues-and-playlists.md section H6 for the full account,
// including which conditions remain out of scope this season and why.
//
// [ReadinessDefinitionSuperseded] and [ReadinessEvidenceUnavailable]
// close the same gap. The [ReadinessObservationHashMismatch] check below
// only ever compares against the latest PLAYBACK observation, and FPP's
// own Playlist::GetInfo() legitimately returns no identity once a
// playlist goes idle, so the last observation of every run erases the
// only evidence that check reads: from the moment a playlist finishes
// until the next one starts, an edited-but-never-played FPP playlist read
// ready. ReadinessDefinitionSuperseded answers the same question from
// evidence that does not require playback at all (the plugin posts the
// full definition on every re-scan, not only on play);
// ReadinessEvidenceUnavailable makes "the observation-based check could
// not run" its own failing condition rather than a warning alongside
// Ready == true, because "I could not check" must never render the same
// as "I checked and it is fine."
//
// [ReadinessNodeCatalogStale] and [ReadinessExclusiveClaimConflict] reuse
// the existing resolvers rather than deriving a second one. This type's
// own const list below is the current, authoritative member count;
// nothing else in this codebase should restate a fixed number, since the
// list is still growing.
type ReadinessCondition string

const (
	// ReadinessDefinitionMissing: no definition is stored for the
	// binding's (instanceUuid, playlistHash).
	ReadinessDefinitionMissing ReadinessCondition = "definition-missing"
	// ReadinessDefinitionSuperseded: a newer stored definition exists for
	// the same instance and playlist name, under a hash different from
	// the binding's. This is evidence the FPP playlist was edited that
	// exists independent of playback — the plugin re-scans and re-posts
	// on its own schedule, not only when a playlist plays — so this
	// condition can fail readiness with FPP sitting idle and nothing
	// having been played since the edit, which [ReadinessObservationHashMismatch]
	// below cannot do. "Same playlist name" and "newer" are both decided
	// against the stored definitions themselves, never against the
	// binding's own copies of that data — see [PlaylistReadiness]'s own
	// condition-2 comment for why.
	//
	// This condition only ever compares the bound definition against
	// OTHER stored definitions; it says nothing about whether the bound
	// definition itself is still an accurate read of FPP right now. A
	// playlist that genuinely has not changed in months, and a playlist
	// whose plugin has stopped re-posting altogether (a dead or
	// unreachable plugin), produce the identical row set — no newer row
	// exists to compare against in either case — so both read as Ready
	// here. That is a deliberate, narrower boundary than
	// [ReadinessEvidenceUnavailable]'s, not an oversight: an observation
	// can be marked Unavailable by the collector itself when it received
	// something but could not identify it (contracts §1.4), giving this
	// package a positive "I could not check" signal to fail on. The
	// definitions table has no equivalent marker for "the plugin went
	// quiet" — silence here is indistinguishable from "confirmed
	// unchanged" — so promoting silence itself to a failure would also
	// fail every playlist that is genuinely unedited. Detecting a plugin
	// that has stopped reporting at all is a liveness question (see
	// internal/coordinator/inventory), not a per-playlist readiness
	// question, and belongs there, not here.
	ReadinessDefinitionSuperseded ReadinessCondition = "definition-superseded"
	// ReadinessEntryNotInDefinition: an entry's (section, position) does
	// not exist in the stored definition.
	ReadinessEntryNotInDefinition ReadinessCondition = "entry-not-in-definition"
	// ReadinessEntryFilenameMismatch: an entry's expected filename does
	// not match the definition at that position.
	ReadinessEntryFilenameMismatch ReadinessCondition = "entry-filename-mismatch"
	// ReadinessCueNotReady: a referenced Cue does not exist, has never
	// been activated, or belongs to a different show than the Playlist —
	// the narrow reading of "passes its own readiness" this seam takes,
	// since no richer per-Cue readiness check exists anywhere in this
	// codebase yet (see this file's own doc comment below).
	ReadinessCueNotReady ReadinessCondition = "cue-not-ready"
	// ReadinessObservationHashMismatch: the latest accepted observation
	// for this instance carries a playlistHash different from the
	// binding's. Section 6's own text: "a warning rather than a failure
	// when no observation has been received at all."
	ReadinessObservationHashMismatch ReadinessCondition = "observation-hash-mismatch"
	// ReadinessEvidenceUnavailable: an observation exists for this
	// instance but could not establish identity (contracts section 1.4),
	// so it carries no playlistHash to compare. Unlike "no observation
	// has been received at all" (still a warning: nothing has happened
	// yet to check), this is a required check that DID have evidence to
	// look at and could not conclude anything from it — "I could not
	// check" must not read as "I checked and it is fine."
	ReadinessEvidenceUnavailable ReadinessCondition = "evidence-unavailable"

	// ReadinessNodeRenderUnassigned: a referenced Cue declares
	// outputs.render, and a node holding one of the active show's
	// show.surface objects currently has no CONFIRMED render assignment for
	// it. Unlike ReadinessObservationHashMismatch, there is no warning
	// form: cue.activate's render path (internal/agent/
	// cueactivationrender.go's activateRender) refuses outright when a node
	// holds no assignment at all, so every sub-case below is equally
	// show-stopping as an OUTCOME.
	//
	// The CAUSE is not uniform, though, and naming it correctly is this
	// condition's whole reason for existing: the original defect was that
	// a real refusal reason got folded into a free-text array and the
	// operator was pointed at the wrong thing. Reporting "node X holds no
	// render assignment" whenever the node is simply not reporting —
	// powered off, unreachable, or silent since a coordinator restart —
	// would repeat that same defect
	// one layer up: an operator would hunt for a missing assignment on a
	// node that is actually down. So [Report.Reason] names which of these
	// actually holds, using node liveness evidence (internal/coordinator/
	// inventory's LWT+health derivation) alongside the render-assignment
	// signal itself:
	//
	//   - the node is not currently reporting at all (liveness is offline
	//     or unknown) — the assignment cannot be confirmed OR denied, and
	//     the reason says so instead of asserting the node holds none;
	//   - the node is reporting normally (liveness online) and has no
	//     current render assignment for this surface — a real, actionable
	//     unassignment; or
	//   - the node's own surface.pipeline.state evidence for this surface
	//     exists but has aged past its ValidFor window (stale) or carries
	//     no observation time (unknown age) — see nodeHoldsRenderAssignment
	//     for why this is folded into "unassigned" rather than given its
	//     own condition, and why that is a stated decision, not an
	//     oversight: a definite verdict must never be reported from
	//     evidence that was never actually current, the same freshness
	//     discipline this file's other conditions already apply.
	//
	// FailingCondition itself stays this one value in every sub-case —
	// the closed vocabulary section 6 defines is not reopened here — only
	// Reason varies.
	ReadinessNodeRenderUnassigned ReadinessCondition = "node-render-unassigned"

	// ReadinessNodeCatalogStale: a node holding at least one resolved
	// output for this Playlist's Show (render, audio, LTC, or
	// announcement — see [assetsync.ResolveCueCatalog]) has not
	// acknowledged the exact catalog revision the active show currently
	// requires, per [NodeCatalogAckStatus]'s three-way vocabulary
	// (catalog-current/catalog-stale/catalog-unacknowledged). Skipped
	// entirely — never a failure and never a warning — when this
	// Playlist's own Show is not the currently active show: a node only
	// ever holds a catalog for the active show, so there is nothing this
	// condition could compare against for any other Show (see
	// [nodeCatalogReadiness]'s own doc comment).
	ReadinessNodeCatalogStale ReadinessCondition = "node-catalog-stale"

	// ReadinessExclusiveClaimConflict: two Cues this Show's Playlists
	// could concurrently run hold a colliding H0.5 exclusive resource
	// claim (TRACK-H-cues-and-playlists.md section H0.5), exactly as
	// [assetsync.ResolveCueCatalog] already computes and the cue-catalog
	// deploy path already refuses on
	// (internal/coordinator/api/cuecatalogdeploy.go). This condition
	// reads that SAME computation rather than deriving a second one — see
	// [exclusiveClaimReadiness]'s own doc comment.
	ReadinessExclusiveClaimConflict ReadinessCondition = "exclusive-claim-conflict"

	// ReadinessAudioLTCEmitterAmbiguous: more than one audio.node holds
	// role "program+ltc" (ADR-045 decision 2, ADR-018's one clock domain).
	// Authoring refuses the second one, so reaching this state means two
	// nodes were declared while a third path was open, or one was rewritten
	// while the other was absent. [Report.Reason] names both node ids.
	ReadinessAudioLTCEmitterAmbiguous ReadinessCondition = "audio-ltc-emitter-ambiguous"

	// ReadinessAudioTargetUnbound: a referenced Cue's audio, LTC or
	// announcement output names a target node that holds no audio.node
	// object. Authoring refuses a target that names no configured
	// audio.node, so this is the state an installation reaches by deleting
	// or never re-declaring an audio.node a Cue already points at, and the
	// output would silently reach nobody.
	ReadinessAudioTargetUnbound ReadinessCondition = "audio-target-unbound"

	// ReadinessAudioTargetUnresolved: a referenced Cue's audio, LTC or
	// announcement output names NO target, and the installation has no node
	// for it to resolve to. An untargeted output goes to the sole
	// program+ltc node, or, when there is none, to the sole audio.node of
	// any role; an installation with two or more audio nodes and no
	// program+ltc among them leaves that output pointing nowhere. An LTC
	// output whose node has no LTC route or does not play the Cue's audio is
	// reported here too, unless another node playing that audio has a route.
	ReadinessAudioTargetUnresolved ReadinessCondition = "audio-target-unresolved"

	// ReadinessAssetsMissing: a node that must render or play one of this
	// Show's Cues does not currently hold an asset that has actually been
	// uploaded and resolved to it — [assetsync.BuildNodeManifest]'s Missing
	// list is non-empty for that node. This is a different question from
	// [ReadinessAudioTargetUnbound]/[ReadinessAudioTargetUnresolved]: those
	// ask whether a Cue's output resolves to a node AT ALL; this asks
	// whether the node it already resolved to actually holds the file.
	// See [assetsMissingReadiness]'s own doc comment for what this
	// condition deliberately leaves out.
	ReadinessAssetsMissing ReadinessCondition = "assets-missing"

	// ReadinessCueMultisyncTriggerMissing: a referenced Cue declares
	// outputs.audio and its resolved catalog entry's
	// [cuecatalog.Entry.Triggers] is empty (ADR-051 decision 2: "A Cue
	// with an audio output and no trigger is a readiness warning: it will
	// start from the fallback in decision 4"). Unlike every other
	// condition above, this one is deliberately never a FailingCondition
	// — see [cueMultisyncTriggerReadiness]'s own doc comment for why it
	// only ever contributes to Report.Warnings.
	ReadinessCueMultisyncTriggerMissing ReadinessCondition = "cue-multisync-trigger-missing"

	// ReadinessAudioNodesDefaulted (ADR-049 decision 10): the show has no
	// audioNodes configured, and an audio-bearing object (a Cue's audio or
	// announcement output, a night bed, or a show.action audio target)
	// resolves to [config.AudioNodeResolutionDefault] — the installation's
	// program+ltc node, or its sole audio.node — for lack of its own
	// explicit list. Never a FailingCondition: decision 1's default still
	// plays the audio; this only nudges toward naming the show's own
	// audio nodes once instead of relying on the fleet-wide fallback.
	ReadinessAudioNodesDefaulted ReadinessCondition = "audio-nodes-defaulted"

	// ReadinessFPPMultisyncDisabled: the FPP instance this Playlist is
	// bound to reports MultiSync turned off ([fppMultiSyncEnabledSignal]
	// false). ADR-051 decision 4's own readiness warning: no node can ever
	// start a Cue's audio from that instance's own MultiSync START packet
	// while this holds, so every activation runs the coordinator's
	// fallback. Never a failure — see [fppMultisyncDisabledReadiness]'s
	// own doc comment.
	ReadinessFPPMultisyncDisabled ReadinessCondition = "fpp-multisync-disabled"

	// ReadinessAudioNodeNotMultisyncRemote: a node this Playlist's Cues
	// resolve an audio output to is absent from the bound FPP instance's
	// own MultiSync systems list ([fppMultiSyncSystemHostnamesSignal]).
	// ADR-051 decision 4's other readiness warning: that instance's
	// MultiSync START packets never reach a node it does not know about
	// (FPP unicasts only to its own discovered remotes), so that node's
	// Cues also run the coordinator's fallback. Never a failure — see
	// [audioNodeNotMultisyncRemoteReadiness]'s own doc comment.
	ReadinessAudioNodeNotMultisyncRemote ReadinessCondition = "audio-node-not-multisync-remote"

	// ReadinessAudioLTCSeparateLocalClock: an audio.node's LTC route names
	// a different interface than its program route, and no
	// localClockOverride says the two interfaces share one clock. ADR-052
	// decision 4's readiness warning: two interfaces that are not locked
	// together run at their own sample rates, so timecode drifts against
	// the music across a cue. Never a failure. See
	// [audioLTCSeparateLocalClockReadiness]'s own doc comment.
	ReadinessAudioLTCSeparateLocalClock ReadinessCondition = "audio-ltc-separate-local-clock"

	// ReadinessVersionMismatch: a node's last reported agent version is one
	// the coordinator's compatibility rule does not accept. Never a failure.
	ReadinessVersionMismatch ReadinessCondition = "version-mismatch"
	// ReadinessAudioLTCCapableUnconfigured: a node advertises a discrete
	// LTC-capable route and its audio.node names no LTC channel. Warning
	// only, never a failure: a program-only node is a valid configuration.
	ReadinessAudioLTCCapableUnconfigured ReadinessCondition = "audio-ltc-capable-unconfigured"
	// ReadinessAudioRouteMissing: a node's stored program or LTC route is
	// among the routes the node reports as gone. Warning only, never a
	// failure.
	ReadinessAudioRouteMissing ReadinessCondition = "audio-route-missing"

	// ReadinessSequenceTestFileClaimed: the show's saved test list maps a
	// file another Cue now plays or renders (ADR-067). Warning only.
	ReadinessSequenceTestFileClaimed ReadinessCondition = "sequence-test-file-claimed"
)

// Report is [PlaylistReadiness]'s result.
type Report struct {
	PlaylistID string
	Ready      bool
	// FailingCondition is the exact one of the [ReadinessCondition]
	// values that made Ready false. Empty when Ready.
	FailingCondition ReadinessCondition
	// Reason explains FailingCondition. Empty when Ready and there is no
	// warning either.
	Reason string
	// Warnings holds one complete operator message per condition that did
	// not fail readiness but is still worth showing. Never nil, and never
	// joined into one string.
	Warnings []string
}

// PlaylistReadiness computes TRACK-H-H2-SPEC.md section 6 for one
// fpp-runner show.playlist binding, already resolved to its current
// object id, revision, and decoded payload by the caller (the read route
// that already fetched it to render the Playlist, or a test). p.Runner
// must be [config.ShowPlaylistRunnerFPP] with a non-nil p.FPP; anything
// else is a caller contract violation, not one of the eight conditions,
// and is reported as a plain error.
//
// Cue readiness (section 6's fifth condition, "passes its own
// readiness") is deliberately narrow here: exists, has an active
// revision, and belongs to the same show. No richer Cue readiness concept
// (render/audio/LTC path health, asset presence) exists anywhere in this
// codebase as of this seam — Track F's night readiness checks are the
// closest precedent, and they check FPP/asset evidence directly rather
// than through any shared "Cue readiness" function, because none exists
// yet. Building one is out of this seam's scope (H2 ships no activation);
// this is the narrower, safer reading of a spec phrase this codebase does
// not yet have infrastructure to answer more richly.
//
// clock is ADR-049 decision 5's clock-alignment evidence source (see
// [ClockObservationsLister]); nil is safe, so a caller or test unconcerned
// with audio clock alignment need not wire it.
func PlaylistReadiness(ctx context.Context, st *store.Store, logger *slog.Logger, clock ClockObservationsLister, playlistID string, revision int64, p config.ShowPlaylistPayload) (Report, error) {
	if p.Runner != config.ShowPlaylistRunnerFPP || p.FPP == nil {
		return Report{}, fmt.Errorf("fppreconcile: playlist readiness requires an fpp-runner playlist with an fpp binding, got runner %q", p.Runner)
	}
	report := Report{PlaylistID: playlistID, Ready: true, Warnings: []string{}}
	if len(p.Entries) == 0 {
		report.Warnings = append(report.Warnings, "No songs are bound to cues, so this playlist runs no cues. Bind a song in the playlist.")
	}

	// Condition 20 ([ReadinessSequenceTestFileClaimed]) runs first so a later
	// failing condition does not hide it.
	claimed, err := assetsync.SequenceTestClaimWarnings(ctx, st, p.Show)
	if err != nil {
		// A warning-only check must not take the readiness answer with it.
		if logger != nil {
			logger.Warn("fppreconcile: check saved test sequences", "show", p.Show, "error", err)
		}
		claimed = []string{assetsync.SequenceTestUncheckedWarning}
	}
	report.Warnings = append(report.Warnings, claimed...)

	// Condition 1: a definition is stored for (instanceUuid, playlistHash).
	defRec, err := st.GetFPPPlaylistDefinition(ctx, p.FPP.InstanceUUID, p.FPP.PlaylistHash)
	if errors.Is(err, store.ErrFPPPlaylistDefinitionNotFound) {
		report.Ready = false
		report.FailingCondition = ReadinessDefinitionMissing
		report.Reason = "The coordinator has no copy of this FPP playlist. Press Update from FPP."
		return report, nil
	}
	if err != nil {
		return Report{}, fmt.Errorf("fppreconcile: get playlist definition: %w", err)
	}

	// Condition 2: a newer definition is stored for this
	// instance under the same playlist name but a different hash — the
	// plugin re-scanned and re-posted after the operator edited the FPP
	// playlist. This is checked against the definition store directly,
	// never against an observation, so it answers the question with FPP
	// idle and nothing played since the edit (see [ReadinessDefinitionSuperseded]'s
	// own doc comment for why the observation-based check below cannot).
	//
	// "Same playlist" is matched against defRec.PlaylistName — the bound
	// definition's OWN stored name — never against p.FPP.PlaylistName
	// (the binding's copy of that name). The two are normally equal, but
	// nothing keeps them equal, and matching on the binding's copy
	// instead of the definition's own name means a definition whose name
	// has drifted from the binding would never surface as superseding:
	// the loop below would silently exclude every row that could prove
	// it. defRec is already the definition everything else in this
	// function is evaluated against, so its own name, not the binding's
	// possibly-stale copy of it, is the identity to match candidates on.
	//
	// "Newer" is decided by ReceivedAt, the coordinator's own insertion
	// timestamp — fpp_playlist_definitions is insert-only and never
	// overwrites a row (store/fppplaylistdefinitions.go's own doc
	// comment), so ReceivedAt reflects the true order the coordinator
	// learned about each definition. CapturedAt is not used for this
	// ordering: it is plugin-supplied wall-clock time, and a plugin
	// restart, host clock skew, or two definitions captured inside the
	// same coarse timestamp can all give a genuinely newer definition a
	// CapturedAt equal to or earlier than the bound one's. A candidate is
	// excluded here only when it is providably received BEFORE the bound
	// definition; equal-or-later is never treated as "ignore" — it is
	// still different content under the same playlist name, and is
	// reported as superseding rather than silently passed over.
	instanceDefs, err := st.ListFPPPlaylistDefinitionsByInstance(ctx, p.FPP.InstanceUUID)
	if err != nil {
		return Report{}, fmt.Errorf("fppreconcile: list playlist definitions for instance: %w", err)
	}
	var newest *store.FPPPlaylistDefinitionRecord
	for i := range instanceDefs {
		d := &instanceDefs[i]
		if d.PlaylistName != defRec.PlaylistName || d.PlaylistHash == p.FPP.PlaylistHash {
			continue
		}
		if d.ReceivedAt.Before(defRec.ReceivedAt) {
			continue
		}
		if newest == nil || d.ReceivedAt.After(newest.ReceivedAt) {
			newest = d
		}
	}
	if newest != nil {
		report.Ready = false
		report.FailingCondition = ReadinessDefinitionSuperseded
		report.Reason = playlistChangedReason
		return report, nil
	}

	entries, err := fppidentity.ParseDefinitionEntries(defRec.DefinitionJSON)
	if err != nil {
		return Report{}, fmt.Errorf("fppreconcile: parse stored definition entries: %w", err)
	}
	type sectionPosition struct {
		section  string
		position int
	}
	byKey := make(map[sectionPosition]fppidentity.DefinitionEntry, len(entries))
	for _, e := range entries {
		byKey[sectionPosition{section: e.Section, position: e.Position}] = e
	}

	// Conditions 3 and 4, in one pass over the binding's entries: every
	// entry's (section, position) must exist in the definition, and its
	// declared filenames (when any are declared) must match it there.
	for _, entry := range p.Entries {
		if entry.FPP == nil {
			continue
		}
		key := sectionPosition{section: entry.FPP.Section, position: entry.FPP.Position}
		def, ok := byKey[key]
		if !ok {
			report.Ready = false
			report.FailingCondition = ReadinessEntryNotInDefinition
			report.Reason = entryMissingReason(entry.FPP.Position)
			return report, nil
		}
		if entry.FPP.ExpectedSequenceFilename != "" && entry.FPP.ExpectedSequenceFilename != def.SequenceName {
			report.Ready = false
			report.FailingCondition = ReadinessEntryFilenameMismatch
			report.Reason = filenameMismatchReason(entry.FPP.Position, "sequence", entry.FPP.ExpectedSequenceFilename, def.SequenceName)
			return report, nil
		}
		if entry.FPP.ExpectedMediaFilename != "" && entry.FPP.ExpectedMediaFilename != def.MediaName {
			report.Ready = false
			report.FailingCondition = ReadinessEntryFilenameMismatch
			report.Reason = filenameMismatchReason(entry.FPP.Position, "media", entry.FPP.ExpectedMediaFilename, def.MediaName)
			return report, nil
		}
	}

	// Condition 5: every referenced Cue exists, belongs to the same Show,
	// and passes its own (narrow) readiness — see this function's own doc
	// comment.
	for _, entry := range p.Entries {
		if cond, reason, err := cueReady(ctx, st, logger, entry.Cue, p.Show); err != nil {
			return Report{}, err
		} else if cond != "" {
			report.Ready = false
			report.FailingCondition = cond
			report.Reason = reason
			return report, nil
		}
	}

	// Condition 6: the latest accepted observation, when one exists,
	// carries the same playlistHash. A warning, not a failure, when it names
	// another playlist, when it was received before the bound copy, or when no
	// observation has been received at all — "the normal afternoon
	// state, not a fault": there is nothing yet for this check to have
	// evaluated. An observation that exists but could not establish
	// identity (contracts section 1.4) is different: this check DID have
	// evidence to look at and could not conclude anything from it, so it
	// fails as [ReadinessEvidenceUnavailable] rather than warning:
	// "I could not check" must not read as "I checked and it is fine."
	//
	// This binding-specific check runs BEFORE the fleet-wide conditions
	// below on purpose: node-render-unassigned, exclusive-claim-conflict
	// and node-catalog-stale hold or fail identically for every Playlist
	// of a Show, so on an undeployed fleet a Playlist whose OWN binding
	// has drifted would otherwise never surface that. PlaylistReadiness
	// stops at the first failing condition, and every Playlist would
	// report the same fleet-wide failure instead. Checking this one first
	// means a binding problem is never masked by a fleet-wide one.
	obs, err := st.GetFPPPlaylistEntryObservation(ctx, p.FPP.InstanceUUID)
	switch {
	case errors.Is(err, store.ErrFPPPlaylistEntryObservationNotFound):
		report.Warnings = append(report.Warnings, "FPP has not reported what it is playing yet. This is normal before its first report.")
	case err != nil:
		return Report{}, fmt.Errorf("fppreconcile: get latest observation: %w", err)
	case obs.Unavailable != "":
		report.Ready = false
		report.FailingCondition = ReadinessEvidenceUnavailable
		report.Reason = "FPP's latest report did not name a playlist, so this one cannot be compared. Check again once FPP reports."
		return report, nil
	case obs.PlaylistHash == p.FPP.PlaylistHash:
	case obs.PlaylistName != "" && obs.PlaylistName != defRec.PlaylistName:
		report.Warnings = append(report.Warnings, otherPlaylistWarning(obs.PlaylistName, defRec.PlaylistName))
	case obs.ReceivedAt.Before(defRec.ReceivedAt):
		report.Warnings = append(report.Warnings, notPlayedSinceUpdateReason)
	default:
		report.Ready = false
		report.FailingCondition = ReadinessObservationHashMismatch
		report.Reason = playlistChangedReason
		return report, nil
	}

	// Condition 7: every node holding a show.surface object for this
	// Playlist's own Show must currently hold a render assignment for it,
	// PROVIDED some referenced Cue actually declares outputs.render:
	// config.DeriveShowCueClaims expands one Cue's render output through
	// every one of the Show's surfaces rather than naming one, so there is
	// no per-Cue surface to check against; the Show's own show.surface
	// objects are the only place "which surfaces this show's cues target"
	// can be answered. Skipped entirely when no entry's Cue declares a
	// render output, matching condition 5's own per-entry Cue lookups
	// (already known-good by this point: every entry above already passed
	// cueReady).
	if cond, reason, err := nodeRenderAssignmentReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else if cond != "" {
		report.Ready = false
		report.FailingCondition = cond
		report.Reason = reason
		return report, nil
	}

	// Condition 8: no two Cues this Show's Playlists could
	// concurrently run hold a colliding H0.5 exclusive claim.
	if cond, reason, warnings, err := exclusiveClaimReadiness(ctx, st, logger, p); err != nil {
		return Report{}, err
	} else if cond != "" {
		report.Ready = false
		report.FailingCondition = cond
		report.Reason = reason
		return report, nil
	} else {
		report.Warnings = append(report.Warnings, warnings...)
	}

	// Condition 9: every node participating in this Show's catalog has
	// acknowledged the active show's currently required catalog revision.
	if cond, reason, err := nodeCatalogReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else if cond != "" {
		report.Ready = false
		report.FailingCondition = cond
		report.Reason = reason
		return report, nil
	}

	// Condition 10: exactly one node may emit LTC, and every referenced
	// Cue's audio, LTC and announcement outputs must resolve to a node
	// that can receive them (ADR-045 decisions 1 and 2). The warning is
	// ADR-049 decision 5's own: a multi-node Cue whose targets exclude the
	// program+ltc node can never start aligned.
	if cond, reason, warnings, err := audioTargetReadiness(ctx, st, logger, p); err != nil {
		return Report{}, err
	} else if cond != "" {
		report.Ready = false
		report.FailingCondition = cond
		report.Reason = reason
		return report, nil
	} else {
		report.Warnings = append(report.Warnings, warnings...)
	}

	// Condition 11: every node that must render or play one of this Show's
	// Cues actually holds the asset that Cue resolves to, per
	// [assetsync.BuildNodeManifest].
	if cond, reason, err := assetsMissingReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else if cond != "" {
		report.Ready = false
		report.FailingCondition = cond
		report.Reason = reason
		return report, nil
	}

	// Condition 12: ADR-049 decision 5's clock-alignment warning: once a
	// Cue's audio and announcement outputs, together, target more than one
	// node, every node they reach is checked for the SAME clock-provider
	// lock state internal/agent/audio.Manager.StartAt honors when it
	// decides whether a scheduled multi-node start is usable. Never a
	// failure (see [audioTargetClockReadiness]'s own doc comment): it runs
	// after condition 11 so an asset failure is always reported on its own
	// terms, never silently replaced by a warning.
	if warnings, err := audioTargetClockReadiness(ctx, st, logger, clock, time.Now(), p); err != nil {
		return Report{}, err
	} else {
		report.Warnings = append(report.Warnings, warnings...)
	}

	// Condition 13 (ADR-051 decision 2): a referenced Cue declares
	// outputs.audio and its resolved catalog entry has no MultiSync
	// trigger. Never a failure — see [cueMultisyncTriggerReadiness]'s own
	// doc comment.
	if warning, err := cueMultisyncTriggerReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else if warning != "" {
		report.Warnings = append(report.Warnings, warning)
	}

	// Condition 14 (ADR-051 decision 4): the bound FPP instance has
	// MultiSync turned off. Never a failure — see
	// [fppMultisyncDisabledReadiness]'s own doc comment.
	if warning, err := fppMultisyncDisabledReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else if warning != "" {
		report.Warnings = append(report.Warnings, warning)
	}

	// Condition 15 (ADR-051 decision 4): a target audio node is absent
	// from that instance's own MultiSync systems list. Never a failure —
	// see [audioNodeNotMultisyncRemoteReadiness]'s own doc comment.
	if warning, err := audioNodeNotMultisyncRemoteReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else if warning != "" {
		report.Warnings = append(report.Warnings, warning)
	}

	// Condition 16 (ADR-052 decision 4): an audio.node sends LTC out a
	// different interface than its program audio, with nothing saying the
	// two share a clock. Never a failure. See
	// [audioLTCSeparateLocalClockReadiness]'s own doc comment.
	if warning, err := audioLTCSeparateLocalClockReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else if warning != "" {
		report.Warnings = append(report.Warnings, warning)
	}

	// Condition 17: one warning per version, naming the nodes this playlist uses
	// that run it, when the compatibility rule does not accept it. Never a failure.
	warnings, err := versionMismatchReadiness(ctx, st, p)
	if err != nil {
		return Report{}, err
	}
	report.Warnings = append(report.Warnings, warnings...)
	pluginWarnings, err := pluginVersionReadiness(ctx, st, p, time.Now())
	if err != nil {
		return Report{}, err
	}
	report.Warnings = append(report.Warnings, pluginWarnings...)

	// Condition 18: a node that can send timecode has none configured.
	// Never a failure. See [audioLTCCapableUnconfiguredReadiness].
	if warnings, err := audioLTCCapableUnconfiguredReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else {
		report.Warnings = append(report.Warnings, warnings...)
	}

	// Condition 19: a node reports its stored program or LTC interface as
	// gone. Never a failure. See [audioRouteMissingReadiness].
	if warnings, err := audioRouteMissingReadiness(ctx, st, p); err != nil {
		return Report{}, err
	} else {
		report.Warnings = append(report.Warnings, warnings...)
	}

	return report, nil
}

// playlistChangedReason is the one wording for an FPP playlist edited after import.
const playlistChangedReason = "The FPP playlist changed since import. Press Update from FPP."

const notPlayedSinceUpdateReason = "FPP has not played the updated playlist yet."

func otherPlaylistWarning(played, bound string) string {
	return fmt.Sprintf("FPP last played %s, not %s. This playlist is checked again when FPP plays it.", played, bound)
}

// An entry that disagrees with its own bound copy is not fixed by Update from
// FPP, so these two name the edit that does fix it.
func entryMissingReason(position int) string {
	return fmt.Sprintf("Item %d has a cue but is not in this FPP playlist. Change any cue, change it back, then save to remove it.", position+1)
}

// filenameMismatchReason names the file an item was saved with and the one FPP's playlist has.
func filenameMismatchReason(position int, kind, want, got string) string {
	if got == "" {
		got = "none"
	}
	return fmt.Sprintf("Item %d was saved with %s file %s, but FPP has %s there. Unbind it, save, then bind it again.", position+1, kind, want, got)
}

// versionMismatchReadiness returns [ReadinessVersionMismatch]'s warnings, one
// per version, for the nodes one of p's cues has an output on. Like the
// other catalog conditions it reports nothing unless p's show is the active one.
func versionMismatchReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) ([]string, error) {
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: resolve active show: %w", err)
	}
	if !active.Configured || active.ShowID != p.Show {
		return nil, nil
	}
	playlistCues := make(map[string]bool, len(p.Entries))
	for _, e := range p.Entries {
		playlistCues[e.Cue] = true
	}
	nodes, err := st.ListNodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: list nodes: %w", err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })
	var mismatched []versions.NodeVersion
	for _, n := range nodes {
		if n.Hello == nil {
			continue
		}
		if versions.NodeWarning(n.NodeID, n.Hello.AgentVersion, version.Version) == "" {
			continue
		}
		catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, n.NodeID)
		if err != nil {
			return nil, fmt.Errorf("fppreconcile: resolve cue catalog for node %q: %w", n.NodeID, err)
		}
		for _, e := range catalog.Entries {
			o := e.Outputs
			if playlistCues[e.CueID] && (o.Render != nil || o.Audio != nil || o.LTC != nil || o.Announcement != nil) {
				mismatched = append(mismatched, versions.NodeVersion{NodeID: n.NodeID, Version: n.Hello.AgentVersion})
				break
			}
		}
	}
	return versions.NodeWarnings(mismatched, version.Version), nil
}

// pluginVersionReadiness is [ReadinessVersionMismatch] for FPP plugins: one
// warning per version, over the players p's active show uses. A show with no
// recorded selection uses every player.
func pluginVersionReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload, now time.Time) ([]string, error) {
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: resolve active show: %w", err)
	}
	if !active.Configured || active.ShowID != p.Show {
		return nil, nil
	}
	ids, selected, err := showFPPSelection(ctx, st, p.Show)
	if err != nil {
		return nil, err
	}
	used := make(map[string]bool, len(ids))
	for _, id := range ids {
		used[id] = true
	}
	obs, err := st.ListObservations(ctx, store.ObservationFilter{
		ResourceKind: observation.ResourceFPP, Signal: versions.SignalPluginVersion,
	})
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: list plugin versions: %w", err)
	}
	var players []versions.PluginVersion
	for _, o := range obs {
		if selected && !used[o.Resource.ID] {
			continue
		}
		if v, ok := versions.CurrentPluginVersion([]observation.Observation{o}, now); ok {
			players = append(players, versions.PluginVersion{PlayerID: o.Resource.ID, Version: v})
		}
	}
	return versions.PluginWarnings(players), nil
}

// showFPPSelection reads the FPP players a show records. A show with no
// stored definition records no selection.
func showFPPSelection(ctx context.Context, st *store.Store, showID string) ([]string, bool, error) {
	obj, err := st.GetConfigObject(ctx, config.ShowConfigKind, showID)
	if errors.Is(err, store.ErrConfigObjectNotFound) || (err == nil && obj.CurrentRevision == 0) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("fppreconcile: get show %q: %w", showID, err)
	}
	rev, err := st.GetConfigRevision(ctx, config.ShowConfigKind, showID, obj.CurrentRevision)
	if err != nil {
		return nil, false, fmt.Errorf("fppreconcile: read show %q: %w", showID, err)
	}
	show, verr := config.DecodeShowPayload(rev.PayloadJSON, func(string) bool { return true })
	if verr != nil {
		return nil, false, fmt.Errorf("fppreconcile: decode show %q: %s", showID, verr.Detail)
	}
	ids, selected := show.FPPParticipation()
	return ids, selected, nil
}

// nodeRenderAssignmentReadiness implements condition 7 (see
// [PlaylistReadiness]'s own doc comment). It runs only when at least one of
// p's entries references a Cue declaring outputs.render; otherwise this
// Playlist has no render obligation to check and it returns ("", "", nil)
// immediately.
func nodeRenderAssignmentReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (ReadinessCondition, string, error) {
	declaresRender := false
	for _, entry := range p.Entries {
		render, ok, err := cueDeclaresRenderOutput(ctx, st, entry.Cue)
		if err != nil {
			return "", "", err
		}
		if ok && render {
			declaresRender = true
			break
		}
	}
	if !declaresRender {
		return "", "", nil
	}

	surfaces, err := st.ListConfigObjects(ctx, config.ShowSurfaceConfigKind)
	if err != nil {
		return "", "", fmt.Errorf("fppreconcile: list show.surface config objects: %w", err)
	}

	now := time.Now()
	liveness, err := nodeLivenessLookup(ctx, st, now)
	if err != nil {
		return "", "", err
	}

	for _, obj := range surfaces {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := st.GetConfigRevision(ctx, config.ShowSurfaceConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return "", "", fmt.Errorf("fppreconcile: get show.surface %q revision: %w", obj.ID, err)
		}
		surface, verr := config.DecodeShowSurfacePayload(rev.PayloadJSON, alwaysTrueForReadiness, alwaysTrueForReadiness)
		if verr != nil {
			// A stored payload that no longer decodes is not this
			// condition's question to answer; it would already have
			// surfaced (loudly) wherever that surface is actually applied
			// or dispatched to. Skip it rather than fail readiness on a
			// concern condition 6 does not own.
			continue
		}
		if surface.Show != p.Show {
			continue
		}
		assigned, reason, err := nodeHoldsRenderAssignment(ctx, st, now, liveness, surface.Node, obj.ID)
		if err != nil {
			return "", "", err
		}
		if !assigned {
			return ReadinessNodeRenderUnassigned, reason, nil
		}
	}
	return "", "", nil
}

// cueDeclaresRenderOutput reports whether cueID's stored Cue declares
// outputs.render. ok is false when the Cue does not exist or its current
// revision cannot be read/decoded — condition 4 (cueReady), which always
// runs before this one within [PlaylistReadiness], has already reported
// any such Cue as ReadinessCueNotReady and returned early, so this
// function reaching a "not ok" case here would mean that invariant broke;
// it fails safe (treated as "no render output declared") rather than
// erroring a second time for the same underlying problem.
func cueDeclaresRenderOutput(ctx context.Context, st *store.Store, cueID string) (render bool, ok bool, err error) {
	obj, err := st.GetConfigObject(ctx, config.ShowCueConfigKind, cueID)
	if errors.Is(err, store.ErrConfigObjectNotFound) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("fppreconcile: get cue %q: %w", cueID, err)
	}
	if obj.CurrentRevision == 0 {
		return false, false, nil
	}
	rev, err := st.GetConfigRevision(ctx, config.ShowCueConfigKind, cueID, obj.CurrentRevision)
	if errors.Is(err, store.ErrConfigRevisionNotFound) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("fppreconcile: get cue %q revision %d: %w", cueID, obj.CurrentRevision, err)
	}
	var payload config.ShowCuePayload
	if err := json.Unmarshal([]byte(rev.PayloadJSON), &payload); err != nil {
		return false, false, nil
	}
	return payload.Outputs.Render != nil, true, nil
}

// readinessRenderPipelineStateSignal mirrors internal/coordinator/
// collector/noderender.SignalSurfacePipelineState's exact wire spelling,
// and readinessRenderNodeSourceFor mirrors that same package's SourceFor,
// without importing it: this package is a dependency of
// internal/coordinator/api (FPPReconciliationStore), and that package's
// own TestPackageNeverImportsACollector forbids importing any
// internal/coordinator/collector/... package transitively, matching
// internal/coordinator/api/renderdispatch.go's own renderSignalPipelineState
// and renderNodeSourceFor, reimplemented there for the identical reason.
// Both sides of the format are pinned by that file's own
// TestRenderNodeSourceForMatchesNodeRenderPackage.
const readinessRenderPipelineStateSignal = observation.SignalID("surface.pipeline.state")

func readinessRenderNodeSourceFor(nodeID string) string {
	return "node-render:" + nodeID
}

// nodeLivenessInfo is one node's derived liveness verdict, captured at a
// fixed instant so every surface checked within the same
// [nodeRenderAssignmentReadiness] call sees a consistent view rather than
// each surface's lookup racing the clock independently.
type nodeLivenessInfo struct {
	liveness inventory.Liveness
	reason   string
}

// nodeLivenessLookup snapshots every node's current liveness verdict
// (internal/coordinator/inventory's LWT+health derivation) at now, keyed by
// node id, for [nodeHoldsRenderAssignment] to consult when it cannot tell
// from the render-assignment evidence alone whether a node is genuinely
// unassigned or simply not reporting. inventory.New is cheap to construct
// (no goroutines, no broker wiring — see its own doc comment) and reused
// per condition-6 evaluation rather than per surface, so this is one
// ListNodes scan per readiness check, not one per surface.
func nodeLivenessLookup(ctx context.Context, st *store.Store, now time.Time) (map[string]nodeLivenessInfo, error) {
	views, err := inventory.New(st, nil).Snapshot(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: snapshot node liveness: %w", err)
	}
	byNode := make(map[string]nodeLivenessInfo, len(views))
	for _, v := range views {
		byNode[v.NodeID] = nodeLivenessInfo{liveness: v.Liveness, reason: v.LivenessReason}
	}
	return byNode, nil
}

// livenessOrUnknown returns liveness[nodeID], or an [inventory.LivenessUnknown]
// fallback carrying its own reason when nodeID has no store row at all — a
// node inventory has never heard from (no hello, no LWT, no health ever
// recorded) is absent from [inventory.Manager.Snapshot]'s result entirely,
// not merely present with empty evidence, but that absence means exactly
// the same thing [inventory] would derive from a zero-value record: no
// last-will evidence of an online state.
func livenessOrUnknown(liveness map[string]nodeLivenessInfo, nodeID string) nodeLivenessInfo {
	if info, ok := liveness[nodeID]; ok {
		return info
	}
	return nodeLivenessInfo{liveness: inventory.LivenessUnknown, reason: "this node has never been observed"}
}

// nodeHoldsRenderAssignment reports whether nodeID currently has a
// CONFIRMED, current render assignment for surfaceID — i.e. whether
// cue.activate's render path (internal/agent/cueactivationrender.go's
// activateRender) has something to activate onto — and, when it does not,
// a reason naming the specific cause rather than asserting one outcome for
// three different situations. See [ReadinessNodeRenderUnassigned]'s own
// doc comment for why naming the cause, not just the outcome, is this
// condition's whole reason for existing.
//
// Filtered to nodeID's own source, matching internal/coordinator/api/
// renderdispatch.go's evaluateRenderSurfaceState: two nodes can both hold
// a row for the same surfaceID during a reassignment, and a stale reading
// from the WRONG node must never stand in for this one's own evidence.
//
// Three sub-cases all report assigned == false, with different reasons:
//
//  1. A value-bearing observation exists for nodeID's own source but has
//     aged past its ValidFor window (StateStale) or carries no observation
//     time (StateUnknownAge). This package's own decision — stated here,
//     not left implicit — is to treat that the same as "unassigned" rather
//     than invent a fourth outcome: an aged-out reading is not confirming
//     evidence of anything, and a Playlist must not read as ready on the
//     strength of a signal that stopped being current — the same
//     freshness discipline this file's other conditions already apply,
//     and this condition must not be the one place that skips it.
//  2. No observation row exists at all, or the node explicitly reported
//     dropping the surface (Absence != ""), AND the node's own liveness
//     evidence says it is currently reporting (online): a real,
//     actionable unassignment — the node is there, and it has none.
//  3. The same absence, but the node's liveness evidence says otherwise
//     (offline, or unknown — never heard from, or its evidence is itself
//     stale/contradictory): the assignment cannot be confirmed OR denied,
//     and the reason says exactly that instead of asserting the node
//     "holds no render assignment," which would send an operator hunting
//     for a config problem on a node that is simply not there.
func nodeHoldsRenderAssignment(ctx context.Context, st *store.Store, now time.Time, liveness map[string]nodeLivenessInfo, nodeID, surfaceID string) (assigned bool, reason string, err error) {
	obs, err := st.ListObservations(ctx, store.ObservationFilter{
		ResourceKind: observation.ResourceSurface,
		ResourceID:   surfaceID,
		Signal:       readinessRenderPipelineStateSignal,
	})
	if err != nil {
		return false, "", fmt.Errorf("fppreconcile: list surface.pipeline.state observations for surface %q: %w", surfaceID, err)
	}
	wantSource := readinessRenderNodeSourceFor(nodeID)
	var found observation.Observation
	var hasEvidence bool
	for _, o := range obs {
		if o.Source != wantSource {
			continue
		}
		found, hasEvidence = o, true
		break
	}

	if hasEvidence && found.Absence == "" {
		if state := found.StateAt(now); state != observation.StateCurrent {
			return false, fmt.Sprintf(
				"Node %s has not reported surface %s recently, so its assignment is not confirmed. Check the node.",
				nodeID, surfaceID), nil
		}
		// A fresh failed or stopped reading is evidence of no working assignment.
		switch value, _ := found.Value.(string); value {
		case mqttproto.RenderPipelineStateFailed, mqttproto.RenderPipelineStateStopped:
			return false, fmt.Sprintf(
				"Node %s reports surface %s as %s, so cues cannot show on it. Deploy the cue catalog to the node.",
				nodeID, surfaceID, value), nil
		}
		return true, "", nil
	}

	// Either no row was ever recorded for this node's own source, or the
	// node explicitly reported dropping the surface. Which one that
	// actually means for the node depends on whether the node itself is
	// reporting at all right now — the render-assignment signal alone
	// cannot tell the two apart, but node liveness can.
	info := livenessOrUnknown(liveness, nodeID)
	if info.liveness == inventory.LivenessOnline {
		return false, fmt.Sprintf(
			"Node %s has nothing assigned to surface %s, which this show's cues use. Assign the surface.", nodeID, surfaceID), nil
	}
	return false, fmt.Sprintf(
		"Node %s is not reporting, so its assignment for surface %s cannot be confirmed. Check the node.",
		nodeID, surfaceID), nil
}

// alwaysTrueForReadiness satisfies [config.DecodeShowSurfacePayload]'s
// showExists/nodeDeclared callbacks for a payload already read from the
// store by its own object id: it already exists by construction, the same
// reasoning internal/coordinator/api/renderdispatch.go's own alwaysTrue
// documents.
func alwaysTrueForReadiness(string) bool { return true }

// exclusiveClaimReadiness implements condition 8 (see [PlaylistReadiness]'s
// own doc comment): TRACK-H-cues-and-playlists.md section H0.6's "Readiness
// rejects... conflicting claims across the Playlists a Show can run
// concurrently." It is evaluated against p.Show directly, not against
// whichever show.active happens to be configured right now — matching
// [participatingNodesForShow] in internal/coordinator/cueactivate/decide.go's
// own reasoning ("Generation is irrelevant to which nodes participate"):
// an H0.5 claim collision is a fact about how p.Show's Cues and Playlists
// are AUTHORED, not about runtime activation, so it is worth catching
// before this Show is ever made active, not only once it is.
//
// It reuses [assetsync.ResolveCueCatalog]'s own conflict detection
// (Catalog.Conflicts) — the SAME computation
// internal/coordinator/api/cuecatalogdeploy.go already refuses a deploy
// on — rather than deriving a second one: TRACK-H-cues-and-playlists.md's
// own H0.5 ruling ("a claim conflict is a readiness fact about the
// catalog, not a resolution failure") is exactly what makes it safe to
// read Conflicts here instead of failing the whole resolution.
//
// Every declared node is checked (not only nodes p.Entries themselves
// touch): a claim conflict between two Cues is a fact about the Show as a
// whole, and the SAME conflict is visible on every node whose catalog
// includes both colliding Cues, so scoping to p's own entries would only
// mean this Playlist's own readiness sometimes fails to see a conflict
// entirely owned by two OTHER Playlists of the same Show — exactly the
// case H0.6's "across the Playlists a Show can run concurrently" calls
// out. Nodes are visited in id order and the first conflict found is
// reported, so which pair is named is deterministic rather than dependent
// on store iteration order.
//
// [assetsync.ResolveCueCatalog] decodes EVERY stored show.cue in the
// WHOLE store (every Show, not only p.Show) before it ever gets to
// filtering by show — internal/coordinator/assetsync is out of this
// seam's bounds to change, so that ordering cannot be fixed here. Left
// unhandled, one undecodable show.cue anywhere would turn this condition
// into a hard error for every Playlist of every Show, the exact "local
// fault becomes a total one" shape this lane exists to remove. This
// function instead recognizes that one specific, stable failure shape
// (see [undecodableCueID]) and reports it the way a genuinely
// unverifiable condition is reported elsewhere in this file (compare
// PlaylistReadiness's own observation-unavailable handling): a named,
// non-fatal Warning rather than Ready=false — this function cannot tell
// whether the corrupted Cue could ever collide with p.Show's own claims,
// so it neither asserts a conflict nor silently claims there is none. Any
// OTHER error from ResolveCueCatalog (a genuine store failure, for
// instance) still fails this condition hard, exactly as before.
func exclusiveClaimReadiness(ctx context.Context, st *store.Store, logger *slog.Logger, p config.ShowPlaylistPayload) (cond ReadinessCondition, reason string, warnings []string, err error) {
	active := assetsync.ActiveShow{Configured: true, ShowID: p.Show}
	nodes, err := st.ListNodeDeclarations(ctx)
	if err != nil {
		return "", "", nil, fmt.Errorf("fppreconcile: list node declarations: %w", err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })

	// A recorded override is always written against the REAL active show's
	// generation; the generation-0 `active` above is synthetic (this
	// function's own doc comment) so its catalog.Revision can never equal
	// a real override's stored revision. Resolved once, outside the loop.
	realActive, realActiveErr := assetsync.ResolveActiveShow(ctx, st)
	if realActiveErr != nil {
		return "", "", nil, fmt.Errorf("fppreconcile: resolve active show: %w", realActiveErr)
	}
	realActiveMatches := realActive.Configured && realActive.ShowID == p.Show

	for _, n := range nodes {
		catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, n.NodeID)
		if err != nil {
			if cueID, ok := undecodableCueID(err); ok {
				if logger != nil {
					logger.Warn("fppreconcile: exclusive-claim-conflict could not be fully evaluated; a stored show.cue could not be decoded", "cueId", cueID, "error", err)
				}
				return "", "", []string{fmt.Sprintf("Cue %s's settings could not be read, so a clash with another cue could not be checked. Save the cue again.", cueID)}, nil
			}
			return "", "", nil, fmt.Errorf("fppreconcile: resolve cue catalog for node %q: %w", n.NodeID, err)
		}
		if len(catalog.Conflicts) == 0 {
			continue
		}
		// A recorded acceptance downgrades this to a warning only when it
		// covers n's currently resolved conflict(s) at the real required
		// revision; anything else still fails readiness outright.
		if realActiveMatches {
			realCatalog, err := assetsync.ResolveCueCatalog(ctx, st, realActive, n.NodeID)
			if err != nil {
				return "", "", nil, fmt.Errorf("fppreconcile: resolve real cue catalog for node %q: %w", n.NodeID, err)
			}
			covered, overrideRec, overrideErr := CueCatalogOverrideStatus(ctx, st, n.NodeID, realCatalog)
			if overrideErr != nil {
				return "", "", nil, overrideErr
			}
			if covered {
				warnings = append(warnings, CueCatalogOverrideWarning(n.NodeID, realCatalog, overrideRec))
				continue
			}
		}
		return ReadinessExclusiveClaimConflict, conflictReason(catalog.Conflicts[0]), nil, nil
	}
	return "", "", warnings, nil
}

// undecodableCueID recognizes the one, stable error text
// [assetsync.ResolveCueCatalog] returns when a stored show.cue revision
// anywhere in the store fails to decode ("assetsync: resolve cue catalog:
// decode stored show.cue %q: ..."), extracting the offending cue id.
// assetsync exposes no sentinel error for this shape, and this package
// must not add one to it (out of this seam's bounds) — matching that one
// stable prefix is the only lever [exclusiveClaimReadiness] has to tell
// "a specific stored cue is corrupted" apart from any other resolver
// failure, which must keep failing this condition hard rather than being
// silently swallowed. ok is false, and cueID is meaningless, for any
// error that does not match.
func undecodableCueID(err error) (cueID string, ok bool) {
	const prefix = `assetsync: resolve cue catalog: decode stored show.cue "`
	rest, ok := strings.CutPrefix(err.Error(), prefix)
	if !ok {
		return "", false
	}
	id, _, ok := strings.Cut(rest, `":`)
	if !ok {
		return "", false
	}
	return id, true
}

// nodeCatalogReadiness implements condition 9 (see [PlaylistReadiness]'s
// own doc comment): TRACK-H-cues-and-playlists.md section H0.6's
// "Readiness rejects... a node without the authorized catalog revision."
//
// Unlike [exclusiveClaimReadiness], this condition genuinely needs the
// REAL currently active show, not merely p.Show: a node's cue-catalog
// acknowledgement ([NodeCatalogAckStatus]) is only ever compared against
// the exact revision [assetsync.ResolveCueCatalog] computes for the
// active show's own generation (TRACK-H-H3-SPEC.md section 3.1), and
// fabricating a generation for a Show that is not actually active would
// compare a node's real acknowledgement against a revision the
// coordinator never actually asked it to hold — a false "stale" report,
// which is worse than not checking at all. So when p.Show is not the
// currently active show, this condition has nothing correct to compare
// against and is skipped entirely: neither a failure nor a warning, the
// same "not this condition's question to answer" posture
// [nodeRenderAssignmentReadiness] takes for a surface payload that no
// longer decodes.
//
// A node participates when a cue that is not test-only has an output on it.
// Other nodes are skipped, as [NodeCatalogAckStatus] skips an empty revision.
func nodeCatalogReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (ReadinessCondition, string, error) {
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		return "", "", fmt.Errorf("fppreconcile: resolve active show: %w", err)
	}
	if !active.Configured || active.ShowID != p.Show {
		return "", "", nil
	}

	nodes, err := st.ListNodeDeclarations(ctx)
	if err != nil {
		return "", "", fmt.Errorf("fppreconcile: list node declarations: %w", err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })
	for _, n := range nodes {
		catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, n.NodeID)
		if err != nil {
			return "", "", fmt.Errorf("fppreconcile: resolve cue catalog for node %q: %w", n.NodeID, err)
		}
		if !catalog.HasReadinessOutput() {
			continue
		}
		status, _, _, err := NodeCatalogAckStatus(ctx, st, n.NodeID, catalog.Revision)
		if err != nil {
			return "", "", fmt.Errorf("fppreconcile: resolve node catalog ack status for %q: %w", n.NodeID, err)
		}
		if status != v1.CueCatalogStatusCurrent {
			return ReadinessNodeCatalogStale, fmt.Sprintf(
				"Node %s has not confirmed the current cue list. Deploy the cue list to it.", n.NodeID), nil
		}
	}
	return "", "", nil
}

// cueMultisyncTriggerReadiness implements condition 13 (see
// [PlaylistReadiness]'s own doc comment): ADR-051 decision 2's "A Cue with
// an audio output and no trigger is a readiness warning: it will start
// from the fallback in decision 4." It reuses [assetsync.ResolveCueCatalog]'s
// own resolved [cuecatalog.Entry.Triggers] rather than re-deriving trigger
// logic a second way, matching this file's other conditions that reuse
// resolvers instead (assetsMissingReadiness, nodeCatalogReadiness).
//
// Deliberately never a failing condition, unlike every other condition in
// this file: a Cue with no trigger still plays correctly, only later and
// only by the coordinator's own fallback path (ADR-051 decision 4) rather
// than on the node's own MultiSync trigger — a degraded, not broken,
// outcome, so it is reported as a warning, on
// [audioTargetClockReadiness]'s own precedent for a condition that can
// never itself make Ready false.
//
// Skipped entirely when p.Show is not the currently active show
// ([assetsync.ResolveCueCatalog] only resolves a meaningful catalog for
// the active show's generation), matching [nodeCatalogReadiness]'s and
// [assetsMissingReadiness]'s identical reasoning.
//
// Every declared node is checked, in id order, and the first Cue with an
// audio output and no trigger is named — deterministic regardless of
// store iteration order, matching this file's other fleet-wide
// conditions.
func cueMultisyncTriggerReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (string, error) {
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		return "", fmt.Errorf("fppreconcile: resolve active show: %w", err)
	}
	if !active.Configured || active.ShowID != p.Show {
		return "", nil
	}

	nodes, err := st.ListNodeDeclarations(ctx)
	if err != nil {
		return "", fmt.Errorf("fppreconcile: list node declarations: %w", err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })

	for _, n := range nodes {
		catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, n.NodeID)
		if err != nil {
			return "", fmt.Errorf("fppreconcile: resolve cue catalog for node %q: %w", n.NodeID, err)
		}
		for _, e := range catalog.ReadinessEntries() {
			if e.Outputs.Audio != nil && len(e.Triggers) == 0 {
				return fmt.Sprintf(
					"Cue %s has no FPP sequence, so the coordinator starts its audio.", e.CueID), nil
			}
		}
	}
	return "", nil
}

// cueReady implements condition 5's narrow Cue check (see
// [PlaylistReadiness]'s own doc comment): exists, has an active revision,
// and belongs to playlistShow. Returns ("", "", nil) when ready.
//
// A stored revision that fails to decode is demoted to
// [ReadinessCueNotReady] rather than failed as an error: an operator
// still needs a readiness answer for the rest of the Playlist. Because
// that demotion swallows the actual decode error, it is logged at warn
// level, naming the cue id, so the corruption is not otherwise invisible.
const cueUnreadableReason = "Cue %s's settings could not be read. Save the cue again."

func cueReady(ctx context.Context, st *store.Store, logger *slog.Logger, cueID, playlistShow string) (ReadinessCondition, string, error) {
	obj, err := st.GetConfigObject(ctx, config.ShowCueConfigKind, cueID)
	if errors.Is(err, store.ErrConfigObjectNotFound) {
		return ReadinessCueNotReady, fmt.Sprintf("Cue %s no longer exists. Bind this song to another cue.", cueID), nil
	}
	if err != nil {
		return "", "", fmt.Errorf("fppreconcile: get cue %q: %w", cueID, err)
	}
	if obj.CurrentRevision == 0 {
		return ReadinessCueNotReady, fmt.Sprintf("Cue %s has no saved settings. Save the cue, then check again.", cueID), nil
	}
	rev, err := st.GetConfigRevision(ctx, config.ShowCueConfigKind, cueID, obj.CurrentRevision)
	if errors.Is(err, store.ErrConfigRevisionNotFound) {
		return ReadinessCueNotReady, fmt.Sprintf(cueUnreadableReason, cueID), nil
	}
	if err != nil {
		return "", "", fmt.Errorf("fppreconcile: get cue %q revision %d: %w", cueID, obj.CurrentRevision, err)
	}
	var cuePayload config.ShowCuePayload
	if err := json.Unmarshal([]byte(rev.PayloadJSON), &cuePayload); err != nil {
		if logger != nil {
			logger.Warn("fppreconcile: stored cue revision could not be decoded; reporting cue-not-ready", "cueId", cueID, "error", err)
		}
		return ReadinessCueNotReady, fmt.Sprintf(cueUnreadableReason, cueID), nil
	}
	if cuePayload.Show != playlistShow {
		return ReadinessCueNotReady, fmt.Sprintf("Cue %s belongs to another show. Bind this song to a cue from this show.", cueID), nil
	}
	return "", "", nil
}

// fppMultiSyncEnabledSignal is internal/coordinator/collector/fpp.
// SignalMultiSyncEnabled, and fppMultiSyncSystemHostnamesSignal is that
// same package's SignalMultiSyncSystemHostnames — both copied as literals
// for the identical reason [nodeClockStateSignal] is, immediately above:
// this package must not import a collector (TestPackageNeverImportsACollector's
// rule, stated for the api package and followed here identically, since
// internal/coordinator/api imports this package).
const (
	fppMultiSyncEnabledSignal         observation.SignalID = "fpp.multisync.enabled"
	fppMultiSyncSystemHostnamesSignal observation.SignalID = "fpp.multisync.system_hostnames"
)

// latestFPPObservation returns the reading of sig for the bound FPP instance.
// Readings are stored under the endpoint id, once per source: within one
// endpoint a value beats an absence, and the endpoint collected last wins.
func latestFPPObservation(ctx context.Context, st *store.Store, instanceUUID string, sig observation.SignalID) (observation.Observation, bool, error) {
	endpoints, err := st.GetFPPInstanceUUIDByUUID(ctx, instanceUUID)
	if err != nil {
		return observation.Observation{}, false, fmt.Errorf("fppreconcile: find the endpoint for instance %q: %w", instanceUUID, err)
	}
	var latest observation.Observation
	var newest time.Time
	found := false
	for _, ep := range endpoints {
		obs, err := st.ListObservations(ctx, store.ObservationFilter{
			ResourceKind: observation.ResourceFPP, ResourceID: ep.EndpointID, Signal: sig,
		})
		if err != nil {
			return observation.Observation{}, false, fmt.Errorf("fppreconcile: list %s observations for endpoint %q: %w", sig, ep.EndpointID, err)
		}
		if len(obs) == 0 {
			continue
		}
		best, collected := obs[0], obs[0].CollectedAt
		for _, o := range obs[1:] {
			if preferFPPReading(o, best) {
				best = o
			}
			if o.CollectedAt.After(collected) {
				collected = o.CollectedAt
			}
		}
		if !found || collected.After(newest) {
			latest, newest, found = best, collected, true
		}
	}
	return latest, found, nil
}

// preferFPPReading reports whether a beats b, two sources' rows for one
// signal, by the API's own precedence: a timed value, then an untimed value,
// then an absence; the later observation, then REST.
func preferFPPReading(a, b observation.Observation) bool {
	tier := func(o observation.Observation) int {
		switch {
		case o.Value == nil:
			return 3
		case o.ObservedAt == nil:
			return 2
		}
		return 1
	}
	if ta, tb := tier(a), tier(b); ta != tb {
		return ta < tb
	}
	if tier(a) == 1 && !a.ObservedAt.Equal(*b.ObservedAt) {
		return a.ObservedAt.After(*b.ObservedAt)
	}
	return a.Source == "fpp-rest"
}

// staleAsOf is " as of 2 days ago" for a reading past its freshness window,
// and empty for any other.
func staleAsOf(o observation.Observation, now time.Time) string {
	if o.StateAt(now) != observation.StateStale {
		return ""
	}
	age := now.Sub(*o.ObservedAt)
	n, unit := int(age/time.Second), "second"
	switch {
	case age >= 48*time.Hour:
		n, unit = int(age/(24*time.Hour)), "day"
	case age >= 2*time.Hour:
		n, unit = int(age/time.Hour), "hour"
	case age >= 2*time.Minute:
		n, unit = int(age/time.Minute), "minute"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf(" as of %d %s ago", n, unit)
}

// fppMultisyncDisabledReadiness implements condition 14 (see
// [PlaylistReadiness]'s own doc comment): ADR-051 decision 4's "Readiness
// warns when the bound FPP instance has MultiSync disabled." It reads
// [fppMultiSyncEnabledSignal], the same evidence [cueMultisyncTriggerReadiness]'s
// sibling condition is paired with in the ADR, live off the coordinator's
// own regular FPP poll — this never issues a request of its own and never
// blocks a tick on one, matching that collector's own independent-request
// cadence.
//
// Never a failure, and never asserted from missing or failed evidence: a
// disabled instance still plays every Cue's audio correctly, only from the
// coordinator's own fallback (decision 4) rather than a node's own
// MultiSync START handling, and "no observation yet" or "the last poll
// failed" must never be reported as if MultiSync were confirmed disabled.
func fppMultisyncDisabledReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (string, error) {
	obs, ok, err := latestFPPObservation(ctx, st, p.FPP.InstanceUUID, fppMultiSyncEnabledSignal)
	if err != nil {
		return "", err
	}
	if !ok || obs.Absence != "" {
		return "", nil
	}
	enabled, ok := obs.Value.(bool)
	if !ok || enabled {
		return "", nil
	}
	has := "has MultiSync off"
	if asOf := staleAsOf(obs, time.Now()); asOf != "" {
		has = "had MultiSync off" + asOf
	}
	return "FPP " + has + ", so the coordinator starts every cue's audio. Turn MultiSync on for tighter sync.", nil
}

// audioNodeNotMultisyncRemoteReadiness implements condition 15 (see
// [PlaylistReadiness]'s own doc comment): ADR-051 decision 4's "Readiness
// warns when... a target audio node is missing from [the bound FPP
// instance's] MultiSync systems list." It reads
// [fppMultiSyncSystemHostnamesSignal] — every hostname the bound instance's
// own /api/fppd/multiSyncSystems response currently lists — and compares it
// directly against each node this Playlist's Cues resolve an audio output
// to: a ShowMesh audio node's own hostname, as FPP sees it, is always that
// node's own node ID verbatim (internal/agent/multisync.go's
// discoverResponse, pinned by RES-003/ADR-044), so no separate identity
// mapping is needed here.
//
// Skipped entirely when p.Show is not the currently active show, matching
// [cueMultisyncTriggerReadiness]'s identical reasoning, and never asserted
// from missing or failed systems-list evidence — "no poll has succeeded
// yet" must never read as "confirmed this node is not a remote." Every
// declared node is checked, in id order, and the first Cue with an audio
// output whose node is missing is named, matching this file's other
// deterministic fleet-wide conditions.
func audioNodeNotMultisyncRemoteReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (string, error) {
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		return "", fmt.Errorf("fppreconcile: resolve active show: %w", err)
	}
	if !active.Configured || active.ShowID != p.Show {
		return "", nil
	}

	obs, ok, err := latestFPPObservation(ctx, st, p.FPP.InstanceUUID, fppMultiSyncSystemHostnamesSignal)
	if err != nil {
		return "", err
	}
	if !ok || obs.Absence != "" {
		return "", nil
	}
	hostnameList, ok := obs.Value.(string)
	if !ok {
		return "", nil
	}
	remotes := make(map[string]bool)
	for _, h := range strings.Split(hostnameList, "; ") {
		if h != "" {
			remotes[h] = true
		}
	}

	nodes, err := st.ListNodeDeclarations(ctx)
	if err != nil {
		return "", fmt.Errorf("fppreconcile: list node declarations: %w", err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })
	lists, asOf := "does not list", staleAsOf(obs, time.Now())
	if asOf != "" {
		lists = "did not list"
	}
	remote := "as a MultiSync remote" + asOf

	for _, n := range nodes {
		catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, n.NodeID)
		if err != nil {
			return "", fmt.Errorf("fppreconcile: resolve cue catalog for node %q: %w", n.NodeID, err)
		}
		if remotes[n.NodeID] {
			continue
		}
		var cues []string
		for _, e := range catalog.ReadinessEntries() {
			if e.Outputs.Audio != nil {
				cues = append(cues, e.CueID)
			}
		}
		switch len(cues) {
		case 0:
		case 1:
			return fmt.Sprintf(
				"FPP %s node %s %s, so the coordinator starts cue %s's audio there.",
				lists, n.NodeID, remote, cues[0]), nil
		default:
			return fmt.Sprintf(
				"FPP %s node %s %s, so the coordinator starts audio there.", lists, n.NodeID, remote), nil
		}
	}
	return "", nil
}

// audioLTCSeparateLocalClockReadiness implements condition 16 (see
// [PlaylistReadiness]'s own doc comment): ADR-052 decision 4's drift
// warning. A node whose LTC route names a different interface than its
// program route has two sample clocks, and nothing locks one to the other
// unless an operator's localClockOverride says external word clock does;
// timecode then drifts against the music. Warning only: the show still
// plays, and the operator decides what to do about the timecode.
//
// Scoped exactly like [audioNodeNotMultisyncRemoteReadiness] one function
// up, and for the same reason: only a node this Playlist's own Cues
// resolve an audio output to, and only while p.Show is the active show,
// so an unrelated node's declaration never lands on this Playlist's
// report. Silent for a program-only node, for one interface carrying
// both, and whenever an override is set. A stored object this coordinator
// cannot read is skipped rather than reported: "I could not check" must
// not read as a confirmed drift.
func audioLTCSeparateLocalClockReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) (string, error) {
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		return "", fmt.Errorf("fppreconcile: resolve active show: %w", err)
	}
	if !active.Configured || active.ShowID != p.Show {
		return "", nil
	}

	nodes, err := st.ListNodeDeclarations(ctx)
	if err != nil {
		return "", fmt.Errorf("fppreconcile: list node declarations: %w", err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })

	for _, n := range nodes {
		catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, n.NodeID)
		if err != nil {
			return "", fmt.Errorf("fppreconcile: resolve cue catalog for node %q: %w", n.NodeID, err)
		}
		carriesAudio := false
		for _, e := range catalog.ReadinessEntries() {
			if e.Outputs.Audio != nil {
				carriesAudio = true
				break
			}
		}
		if !carriesAudio {
			continue
		}
		payload, ok, err := activeAudioNodePayload(ctx, st, n.NodeID)
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		if warning := audioNodeLocalClockWarning(n.NodeID, payload); warning != "" {
			return warning, nil
		}
	}
	return "", nil
}

// audioLTCCapableUnconfiguredReadiness is condition 18, scoped like
// [audioLTCSeparateLocalClockReadiness]. A node whose Hello advertises an
// LTC-capable route and whose audio.node names no LTC channel runs without
// timecode it could have produced; omitting the LTC fields stays valid.
func audioLTCCapableUnconfiguredReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) ([]string, error) {
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: resolve active show: %w", err)
	}
	if !active.Configured || active.ShowID != p.Show {
		return nil, nil
	}
	nodes, err := st.ListNodeDeclarations(ctx)
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: list node declarations: %w", err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })

	var warnings []string
	for _, n := range nodes {
		catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, n.NodeID)
		if err != nil {
			return nil, fmt.Errorf("fppreconcile: resolve cue catalog for node %q: %w", n.NodeID, err)
		}
		carriesAudio := false
		for _, e := range catalog.ReadinessEntries() {
			if e.Outputs.Audio != nil {
				carriesAudio = true
				break
			}
		}
		if !carriesAudio {
			continue
		}
		payload, ok, err := activeAudioNodePayload(ctx, st, n.NodeID)
		if err != nil {
			return nil, err
		}
		if !ok || payload.LTCChannel != 0 || payload.LTCRoute != "" {
			continue
		}
		rec, err := st.GetNode(ctx, n.NodeID)
		if errors.Is(err, store.ErrNodeNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("fppreconcile: read node %q: %w", n.NodeID, err)
		}
		if rec.Hello != nil && advertisesLTCRoute(rec.Hello.Capabilities, payload.ProgramRoute) {
			warnings = append(warnings, fmt.Sprintf(
				"Node %s can send timecode but none is configured. Add an LTC channel in Node routing if this node should.", n.NodeID))
		}
	}
	return warnings, nil
}

// advertisesLTCRoute reports whether caps carries an audio.output.ltc
// capability naming programRoute: LTC can only leave through the route that
// carries program audio.
func advertisesLTCRoute(caps capability.Set, programRoute string) bool {
	c, ok := caps.Lookup("audio.output.ltc")
	if !ok {
		return false
	}
	routes, _ := c.Attributes["routes"].([]any)
	for _, r := range routes {
		if name, _ := r.(string); name == programRoute {
			return true
		}
	}
	return false
}

// activeAudioNodePayload reads nodeID's active audio.node object with
// encoding/json rather than [config.DecodeAudioNodePayload]: this check
// must be able to read a stored object whose routes differ, which that
// decode refuses. ok is false when there is nothing readable to check.
func activeAudioNodePayload(ctx context.Context, st *store.Store, nodeID string) (config.AudioNodePayload, bool, error) {
	obj, err := st.GetConfigObject(ctx, config.AudioNodeConfigKind, nodeID)
	if errors.Is(err, store.ErrConfigObjectNotFound) {
		return config.AudioNodePayload{}, false, nil
	}
	if err != nil {
		return config.AudioNodePayload{}, false, fmt.Errorf("fppreconcile: read audio.node %q: %w", nodeID, err)
	}
	if obj.CurrentRevision == 0 {
		return config.AudioNodePayload{}, false, nil
	}
	rev, err := st.GetConfigRevision(ctx, config.AudioNodeConfigKind, nodeID, obj.CurrentRevision)
	if errors.Is(err, store.ErrConfigRevisionNotFound) {
		return config.AudioNodePayload{}, false, nil
	}
	if err != nil {
		return config.AudioNodePayload{}, false, fmt.Errorf("fppreconcile: read audio.node %q revision %d: %w", nodeID, obj.CurrentRevision, err)
	}
	var payload config.AudioNodePayload
	if err := json.Unmarshal([]byte(rev.PayloadJSON), &payload); err != nil {
		return config.AudioNodePayload{}, false, nil
	}
	return payload, true, nil
}

// audioNodeLocalClockWarning is condition 16's decision for one decoded
// object, separated so it is testable without a store and readable on its
// own: empty means nothing to warn about. The comparison is between
// INTERFACES, not route strings: two devices on one card share its sample
// clock.
func audioNodeLocalClockWarning(nodeID string, p config.AudioNodePayload) string {
	if p.LTCRoute == "" || p.LocalClockOverride != "" {
		return ""
	}
	ltc, program := config.AudioNodeRouteInterface(p.LTCRoute), config.AudioNodeRouteInterface(p.ProgramRoute)
	if ltc == program {
		return ""
	}
	return fmt.Sprintf(
		"Node %s sends LTC and program audio out different interfaces, so timecode drifts. Put LTC on the program interface.",
		nodeID)
}

// audioRouteMissingReadiness is condition 19, scoped like
// [audioLTCSeparateLocalClockReadiness]. The node's own capability
// advertisement lists a held route it has stopped finding; a node that has
// not advertised, or advertises no such route, says nothing here.
func audioRouteMissingReadiness(ctx context.Context, st *store.Store, p config.ShowPlaylistPayload) ([]string, error) {
	active, err := assetsync.ResolveActiveShow(ctx, st)
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: resolve active show: %w", err)
	}
	if !active.Configured || active.ShowID != p.Show {
		return nil, nil
	}
	nodes, err := st.ListNodeDeclarations(ctx)
	if err != nil {
		return nil, fmt.Errorf("fppreconcile: list node declarations: %w", err)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].NodeID < nodes[j].NodeID })

	var warnings []string
	for _, n := range nodes {
		catalog, err := assetsync.ResolveCueCatalog(ctx, st, active, n.NodeID)
		if err != nil {
			return nil, fmt.Errorf("fppreconcile: resolve cue catalog for node %q: %w", n.NodeID, err)
		}
		carriesAudio := false
		for _, e := range catalog.ReadinessEntries() {
			if e.Outputs.Audio != nil {
				carriesAudio = true
				break
			}
		}
		if !carriesAudio {
			continue
		}
		payload, ok, err := activeAudioNodePayload(ctx, st, n.NodeID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		rec, err := st.GetNode(ctx, n.NodeID)
		if errors.Is(err, store.ErrNodeNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("fppreconcile: read node %q: %w", n.NodeID, err)
		}
		if rec.Hello == nil {
			continue
		}
		gone := GoneAudioRoutes(rec.Hello.Capabilities)
		if gone[payload.ProgramRoute] {
			warnings = append(warnings, fmt.Sprintf(
				"Node %s no longer reports its program interface %s. Reconnect it or pick another route in Node routing.",
				n.NodeID, config.AudioNodeRouteInterface(payload.ProgramRoute)))
		}
		if payload.LTCRoute != "" && payload.LTCRoute != payload.ProgramRoute && gone[payload.LTCRoute] {
			warnings = append(warnings, fmt.Sprintf(
				"Node %s no longer reports its LTC interface %s. Reconnect it or pick another route in Node routing.",
				n.NodeID, config.AudioNodeRouteInterface(payload.LTCRoute)))
		}
	}
	return warnings, nil
}

// GoneAudioRoutes is the set of routes caps lists under audio.output.local's
// missingRoutes attribute.
func GoneAudioRoutes(caps capability.Set) map[string]bool {
	c, ok := caps.Lookup("audio.output.local")
	if !ok {
		return nil
	}
	items, _ := c.Attributes["missingRoutes"].([]any)
	gone := map[string]bool{}
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			if route, ok := m["route"].(string); ok {
				gone[route] = true
			}
		}
	}
	return gone
}
