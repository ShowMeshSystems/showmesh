package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// audioEngineStateSignalID, audioEngineStateUsable, and
// audioEngineStateUnavailableMirror are this file's own copy of
// internal/coordinator/collector/nodeaudio's
// SignalEngineState/StateUsable/StateUnavailable literals. This package
// must never import internal/coordinator/collector/... at all
// (TestPackageNeverImportsACollector, resolumeinstances_test.go): api
// holds no client capable of reaching a live device or transport, and it
// must stay that way structurally, not by convention. h.deps.Audio
// (NodeAudioLister, declared in this package's own interfaces.go) is the
// observation-store-shaped dependency this package already reads
// through; its production implementation lives in the collector package
// and is wired in from outside (cmd/showmesh-coordinator), so using it
// needs no import here. Reading these three literal values needs one, so
// they are copied rather than imported, matching audionode.go's own
// audioOutputLocalCapabilityID/audioOutputLTCCapabilityID convention one
// file over.
const (
	audioEngineStateSignalID          observation.SignalID = "node.audio.engine.state"
	audioEngineStateUsable            string               = "usable"
	audioEngineStateUnavailableMirror string               = "unavailable"
)

// audioClockAlignmentStateSignalID and audioClockAlignmentSignalID mirror
// nodeaudio.SignalClockAlignmentState/SignalClockAlignment, for the
// same structural reason audioEngineStateSignalID does above.
const (
	audioClockAlignmentStateSignalID observation.SignalID = "node.audio.clock.alignment.state"
	audioClockAlignmentSignalID      observation.SignalID = "node.audio.clock.alignment"
	audioClockAlignmentStateWithin   string               = "within_threshold"
	audioClockAlignmentStateBeyond   string               = "beyond_threshold"
)

// Track F seam F5's own readiness checks (RESTING-MODE.md §13), added to
// nightComputeReadinessChecks (nightsessioncontrol.go) alongside seam F3/
// F4's own. Only checked when resting.backgroundAudio is configured at
// all - omitting it is valid and disables no part of the rest/show loop
// (RESTING-MODE.md §2).
//
// §13 also names announcement asset freshness and a synchronized third-
// party output's own provisioning evidence. Both are reported
// not_verifiable here rather than invented: this seam's own night.session
// config carries no structured asset reference for an announcement (its
// content lives inside the bound show.action's own opaque target.params,
// which this package does not interpret), and night.session carries no
// configuration surface for a synchronized third-party output at all
// (RES-016 remains open research, not a shipped config kind) - there is
// nothing here to check either claim against.

// nightCheckBackgroundAudioAssets is §13's "required audio ... assets
// local and hash-current" bullet, narrowed to what this coordinator's own
// asset store answers: every configured item resolves to a CURRENT (non-
// superseded) asset of MediaType "audio" for its own (show, sequence,
// target) - the identical check nightBuildBackgroundPlaylistItems already
// performs before a dispatch, run here so a missing or wrong-typed asset
// is visible before start-night rather than only at the first dispatch
// failure.
//
// An item without a target needs the bed to resolve to a node list and the
// show to hold some audio upload of its sequence.
func (h *handlers) nightCheckBackgroundAudioAssets(ctx context.Context, show string, ba *config.NightSessionBackgroundAudio) nightReadinessCheck {
	name := "resting:background-audio-assets"
	_, resolvedFrom := ba.ResolvedPlaybackNodeIDs(h.showAudioNodes(ctx)(show))
	for _, item := range ba.Items {
		if item.Asset.Target == "" {
			if resolvedFrom == config.AudioNodeResolutionDefault {
				return nightReadinessCheck{name: name, health: nightHealthFailed(), reason: fmt.Sprintf(
					"No audio nodes are set for this show, so %s has nowhere to play. Set the show's audio nodes.", item.Asset.Sequence)}
			}
			_, ok, err := assetsync.BedAudioCopyFor(ctx, h.deps.Assets, show, item.Asset.Sequence, "", nil)
			if err != nil || !ok {
				return nightReadinessCheck{name: name, health: nightHealthFailed(), cause: err, reason: fmt.Sprintf(
					"No audio file is uploaded for %s. Upload it on the Assets page.", item.Asset.Sequence)}
			}
			continue
		}
		if _, err := h.nightBuildBackgroundPlaylistItems(ctx, show, item.Asset.Target, nil, []config.NightSessionBackgroundAudioItem{item}); err != nil {
			return nightReadinessCheck{name: name, health: nightHealthFailed(), cause: err, reason: fmt.Sprintf(
				"The background audio file for %s on node %s is missing or is not audio. Upload it or pick another.",
				item.Asset.Sequence, item.Asset.Target)}
		}
	}
	return nightReadinessCheck{name: name, health: nightHealthHealthy()}
}

// transitionCapabilityID returns the capability.ID that would confirm t,
// and false for [pkgaudio.ItemTransitionSequential], which
// [pkgaudio.ValidateItemTransitionSupport] never gates on output
// confirmation at all - see [audioNodeConfirmsTransition].
func transitionCapabilityID(t pkgaudio.ItemTransition) (capability.ID, bool) {
	switch t {
	case pkgaudio.ItemTransitionGapless:
		return "audio.transition.gapless", true
	case pkgaudio.ItemTransitionCrossfade:
		return "audio.transition.crossfade", true
	default:
		return "", false
	}
}

// audioNodeConfirmsTransition reads nodeID's live capability advertisement
// and reports whether it confirms t, per [transitionCapabilityID] - the
// real answer to the outputConfirms bool
// [pkgaudio.ValidateItemTransitionSupport] takes, in place of the
// hardcoded false this coordinator passed before that capability signal
// existed. Sequential needs no confirmation and reports (true, a
// synthetic Live evidence, nil) without reading inventory at all. For
// gapless or crossfade, the returned [audioNodeCapabilityEvidence] tells
// a caller whether that answer is trustworthy as current
// (evidence.Live); [nightAdvanceBackgroundAudio] (deciding whether to
// actually dispatch a session) can ignore that and just treat confirmed
// as the answer - refusing on unconfirmable evidence is the safe default
// either way - but a readiness check needs it to report unknown rather
// than failed.
func audioNodeConfirmsTransition(ctx context.Context, nodes NodeLister, now time.Time, nodeID string, t pkgaudio.ItemTransition) (confirmed bool, evidence audioNodeCapabilityEvidence, err error) {
	id, needsConfirmation := transitionCapabilityID(t)
	if !needsConfirmation {
		return true, audioNodeCapabilityEvidence{Live: true}, nil
	}
	evidence, err = audioNodeCapabilitySet(ctx, nodes, now, nodeID)
	if err != nil {
		return false, audioNodeCapabilityEvidence{}, err
	}
	if !evidence.Live {
		return false, evidence, nil
	}
	_, confirmed = evidence.Capabilities.Lookup(id)
	return confirmed, evidence, nil
}

// nightCheckBackgroundAudioItemTransition is §13's own item-transition
// capability bullet: sequential never needs confirmation and always
// passes; gapless and crossfade pass only when the configured output
// node's live Hello capability advertisement declares the matching
// audio.transition.* ID (nightAdvanceBackgroundAudio's identical check
// at dispatch time reads the same evidence). A session configured
// against an output that has current evidence and genuinely lacks the
// ability is reported failed HERE, at readiness, rather than only
// discovered when background audio never starts; a session configured
// against an output this coordinator cannot currently confirm anything
// about (never seen, never advertised, or not currently online) is
// reported unknown, matching api/openapi.yaml's NightReadinessCheck rule
// that missing evidence is never "failed".
func (h *handlers) nightCheckBackgroundAudioItemTransition(ctx context.Context, now time.Time, nodeID string, ba *config.NightSessionBackgroundAudio) nightReadinessCheck {
	name := "resting:background-audio-item-transition:" + nodeID
	t := pkgaudio.ItemTransition(ba.ItemTransition)
	confirms, evidence, err := audioNodeConfirmsTransition(ctx, h.deps.Nodes, now, nodeID, t)
	if err != nil {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), cause: err, reason: fmt.Sprintf(
			"The coordinator could not read what node %s supports. Run readiness again.", nodeID)}
	}
	if t == pkgaudio.ItemTransitionSequential {
		return nightReadinessCheck{name: name, health: nightHealthHealthy()}
	}
	if evidence.NeverPublished {
		return nightReadinessCheck{name: name, health: nightCheckStateNotVerifiable, reason: fmt.Sprintf(
			"Node %s has not reported what it supports. Update ShowMesh on the node.", nodeID)}
	}
	if !evidence.Live {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), reason: fmt.Sprintf(
			"Node %s: track changes could not be checked without a current report. Check the node.", nodeID)}
	}
	if verr := pkgaudio.ValidateItemTransitionSupport(t, confirms); verr != nil {
		return nightReadinessCheck{name: name, health: nightHealthFailed(), reason: fmt.Sprintf(
			"Node %s does not support %s track changes. Use one after another instead.", nodeID, ba.ItemTransition)}
	}
	return nightReadinessCheck{name: name, health: nightHealthHealthy()}
}

// audioOutputCapabilityIDsForBackgroundAudio returns the capability.IDs
// a configured resting.backgroundAudio session concretely exercises on
// its output node, independent of the separate
// item-transition ability [nightCheckBackgroundAudioItemTransition]
// already reports under its own check name: audio.playback.background
// and audio.playback.playlist always (every apply carries source role
// background and a real playlist - nightBuildBackgroundApplyBody), and
// audio.playback.gain always (nightBGStepGain runs on every session
// start/gain step, unconditionally). audio.playback.loop is required
// only when the configured repeat mode actually asks for one - "none"
// never calls Advance with RepeatItem/RepeatPlaylist semantics.
//
// audio.playback.announcement, audio.mix.duck, audio.mix.interrupt, and
// audio.playback.seek/position are deliberately NOT required here: this
// controller issues no seek for background audio, and duck/interrupt/
// announcement describe the ANNOUNCEMENT session's own requirement on
// its own output node (which may or may not be this one) - a different
// session's readiness this check does not have evidence to speak for.
func audioOutputCapabilityIDsForBackgroundAudio(ba *config.NightSessionBackgroundAudio) []capability.ID {
	ids := []capability.ID{"audio.playback.background", "audio.playback.playlist", "audio.playback.gain"}
	if ba.Repeat == string(pkgaudio.RepeatItem) || ba.Repeat == string(pkgaudio.RepeatPlaylist) {
		ids = append(ids, "audio.playback.loop")
	}
	return ids
}

// audioNodeEngineStateNow reads nodeID's most recent node.audio.engine.state
// observation and reports what it currently says: usable=true when it is
// CURRENT and reads "usable"; unavailable=true when it is CURRENT and
// reads "unavailable" (real negative evidence). Neither is true when this
// coordinator holds no reliable evidence either way right now: the
// observation is absent (no audioreport has ever landed for this node -
// runAudioReport's own discovery phase runs synchronously before its
// first tick, so a real node's first report can land 60-90s after
// connect, not on some fast independent cadence a caller could assume),
// or present but not current (aged past its own ValidFor, or of unknown
// age). Absence is NOT evidence of unavailability: evidence that cannot
// exist yet says nothing about what it would eventually say, so a caller
// must not treat "neither" the same as "unavailable".
//
// This is independent of the Hello capability advertisement's own cycle
// (up to capabilityDetectionTimeout, 120s in this build, after a binding
// change), not necessarily faster (a real node's first audioreport can
// itself land 60-90s after connect, see the "neither" case above).
// Consulted ONLY to distinguish "the engine is confirmed usable but its
// Hello capability set has not caught up to that yet" (still probing)
// from "the engine is confirmed genuinely unavailable" when a live
// node's Hello capability set declares none of what a check needs;
// never used to invent a
// capability the Hello envelope itself never declared, and never a
// timestamp-derived guess (deliberately not StartedAt-based), since an
// inferred window is wrong across a restart, wrong under clock skew, and
// wrong whenever detection outruns whatever window was picked.
//
// This reads node.audio.engine.state's two EXISTING values as a new
// corroborating consumer, rather than adding a third value to that
// signal's own vocabulary: its own doc comment
// (nodeaudio.StateUsable/StateUnavailable in
// internal/coordinator/collector/nodeaudio/signals.go) already states
// the "not known yet" case belongs to [observation.StateNotCollected] on
// Absence, not a third state string, so a "probing" member there would
// contradict that signal's own documented shape. A repository-wide
// search for every reader of this signal (this package must never
// import the collector package that produces it -
// TestPackageNeverImportsACollector, resolumeinstances_test.go) found
// none that switches on its string value at all (only its presence is
// checked in one UI test fixture), so introducing this reader risks no
// existing default-branch misread.
func audioNodeEngineStateNow(audio NodeAudioLister, nodeID string, now time.Time) (usable, unavailable bool) {
	for _, o := range audio.NodeAudioObservations(nodeID) {
		if o.Signal != audioEngineStateSignalID {
			continue
		}
		if o.StateAt(now) != observation.StateCurrent {
			return false, false
		}
		switch o.Value {
		case audioEngineStateUsable:
			return true, false
		case audioEngineStateUnavailableMirror:
			return false, true
		default:
			// An unrecognized value is exactly as reliable as no
			// evidence at all: report neither rather than guessing.
			return false, false
		}
	}
	return false, false
}

// nightCheckAudioOutputCapabilities is §13's own bullet, narrowed to what
// this configured resting.backgroundAudio session concretely needs (see
// [audioOutputCapabilityIDsForBackgroundAudio]): healthy when the output
// node's live Hello capability advertisement declares every one of them,
// failed naming whichever a node with CURRENT evidence genuinely does
// not declare, and unknown whenever that evidence cannot be trusted as
// current at all (never seen, never advertised, not presently online, or
// merely still probing per [audioNodeEngineConfirmedUsableNow]) -
// api/openapi.yaml's own NightReadinessCheck rule that missing evidence
// is never "failed". This check now has a real capability signal to
// check against; before it, this always reported not_verifiable.
func (h *handlers) nightCheckAudioOutputCapabilities(ctx context.Context, now time.Time, nodeID string, ba *config.NightSessionBackgroundAudio) nightReadinessCheck {
	name := "resting:background-audio-output-capabilities:" + nodeID
	evidence, err := audioNodeCapabilitySet(ctx, h.deps.Nodes, now, nodeID)
	if err != nil {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), cause: err, reason: fmt.Sprintf(
			"The coordinator could not read what node %s supports. Run readiness again.", nodeID)}
	}
	// A node that never published makes no claim, so this is not a failure.
	if evidence.NeverPublished {
		return nightReadinessCheck{name: name, health: nightCheckStateNotVerifiable, reason: fmt.Sprintf(
			"Node %s has not reported what it supports. Update ShowMesh on the node.", nodeID)}
	}
	if !evidence.Live {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), reason: fmt.Sprintf(
			"Node %s: audio output could not be checked without a current report. Check the node.", nodeID)}
	}
	needed := audioOutputCapabilityIDsForBackgroundAudio(ba)
	var missing []string
	for _, id := range needed {
		if _, ok := evidence.Capabilities.Lookup(id); !ok {
			missing = append(missing, nightAudioAbilityWords[id])
		}
	}
	if len(missing) == len(needed) {
		usable, unavailable := audioNodeEngineStateNow(h.deps.Audio, nodeID, now)
		switch {
		case usable:
			return nightReadinessCheck{name: name, health: nightHealthUnknown(), reason: fmt.Sprintf(
				"Node %s: supported audio features are not yet reported. Wait two minutes, then run readiness again.", nodeID)}
		case !unavailable:
			// No audio status yet is not proof the node cannot play.
			return nightReadinessCheck{name: name, health: nightHealthUnknown(), reason: fmt.Sprintf(
				"Node %s has sent no audio status yet. Check the node.", nodeID)}
		}
	}
	if len(missing) > 0 {
		return nightReadinessCheck{name: name, health: nightHealthFailed(), reason: fmt.Sprintf(
			"Node %s does not support %s. Update ShowMesh on the node or change the setting.", nodeID, nightNames(missing))}
	}
	return nightReadinessCheck{name: name, health: nightHealthHealthy()}
}

// nightCheckBackgroundAudioReadiness is seam F5's own resting.
// backgroundAudio readiness entry point (RESTING-MODE.md §13), covering
// both wire forms: the reference form's own missing-or-tombstoned check -
// DecodeNightSessionPayload's write-time refusal has no power over a
// playlist object deleted AFTER the session was saved - and, resolved
// either way, the same asset/item-transition/output-capability checks the
// inline form has always run.
func (h *handlers) nightCheckBackgroundAudioReadiness(ctx context.Context, now time.Time, show string, ba *config.NightSessionBackgroundAudio, trackLengths nightTrackLengthSource) []nightReadinessCheck {
	resolved := ba
	if ba.MediaPlaylist != "" {
		payload, _, ok := nightResolveMediaPlaylist(ctx, h.deps, ba.MediaPlaylist)
		if !ok {
			return []nightReadinessCheck{{
				name: "resting:background-audio-media-playlist", health: nightHealthFailed(),
				reason: fmt.Sprintf("Media playlist %s is missing or was deleted. Pick another in the night definition.", ba.MediaPlaylist),
			}}
		}
		resolved = nightMediaPlaylistBackgroundAudio(ba.MediaPlaylist, payload, ba.Targets, ba.ExcludeNodes)
	}
	showAudioNodes := h.showAudioNodes(ctx)(show)
	resolvedNodeIDs, resolvedFrom := resolved.ResolvedPlaybackNodeIDs(showAudioNodes)
	checks := []nightReadinessCheck{h.nightCheckBackgroundAudioAssets(ctx, show, resolved)}
	if resolvedFrom != config.AudioNodeResolutionDefault {
		checks = append(checks, h.nightCheckBackgroundAudioBedTargetCoverage(ctx, now, show, resolved, resolvedNodeIDs))
		checks = append(checks, h.nightCheckBackgroundAudioBedProgramLTCCoverage(ctx, resolvedNodeIDs))
	}
	if len(showAudioNodes) == 0 && resolvedFrom == config.AudioNodeResolutionDefault && len(resolvedNodeIDs) > 0 {
		checks = append(checks, nightReadinessCheck{
			name: "resting:background-audio-nodes-defaulted", health: nightHealthDegraded(),
			reason: "The show has no audio nodes set, so background audio plays on the default node. Set the show's audio nodes.",
		})
	}
	if check, ok := nightCheckBackgroundAudioItemTargets(resolved, resolvedNodeIDs, resolvedFrom); ok {
		checks = append(checks, check)
	}
	for _, nodeID := range resolvedNodeIDs {
		checks = append(checks, h.nightCheckBackgroundAudioNodeSetup(ctx, now, nodeID))
		checks = append(checks, h.nightCheckBackgroundAudioItemTransition(ctx, now, nodeID, resolved))
		checks = append(checks, h.nightCheckAudioOutputCapabilities(ctx, now, nodeID, resolved))
	}
	return append(checks, h.nightCheckBackgroundAudioTrackLengths(ctx, show, resolved, resolvedNodeIDs, showAudioNodes, trackLengths)...)
}

// nightCheckBackgroundAudioBedTargetCoverage is ADR-049 decision 7's own
// readiness bullet, mirroring decision 5's identical rule for a Cue
// (assetsync/audiofallback.go): every node this bed's declared Targets list
// must actually HOLD, under the expected runtime filename, a copy of every
// configured item's file, whether that copy is its own registered row or
// borrowed from another listed target's row - the same registered-copy
// rule assetsync/nightaudiofallback.go applies at delivery time
// ([assetsync.BedAudioCopyFor], working from the SAME resolved
// ba this check was called with, not a second read of whatever night.session
// config revision happens to be current in the store right now).
//
// A registered row existing somewhere to borrow is necessary but not
// sufficient: this check also cross-checks each listed node's own fresh
// inventory report for the resolved copy's content hash UNDER ITS RUNTIME
// FILENAME, the same join [ComputeNodeManifest] applies before dispatching
// a fetch, so this check and the sync service's own dispatch decision can
// never disagree about whether a node holds a file a play command would
// name.
//
// Failed, naming the node, the item, the expected filename, and whatever
// filename (if any) that node's own inventory holds the same bytes under
// instead, whenever a listed node would be told to play a file it does not
// hold. Unknown, naming the node and why, whenever that node's own
// inventory report is missing, stale, or incomplete - such a report is not
// evidence of what the node holds OR lacks, so it is never a pass and never
// a failure. A bed with no declared Targets is never called here
// (nightCheckBackgroundAudioReadiness's own guard): it keeps today's
// per-node routing, where a node only ever needs the assets it is itself
// the target of, already covered by nightCheckBackgroundAudioAssets.
func (h *handlers) nightCheckBackgroundAudioBedTargetCoverage(ctx context.Context, now time.Time, show string, ba *config.NightSessionBackgroundAudio, targets []string) nightReadinessCheck {
	name := "resting:background-audio-bed-target-coverage"
	if h.deps.AssetManifests == nil {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), reason: nightNoFileRecordReason}
	}
	inventoryInterval := h.deps.AssetSettings.InventoryInterval()
	unreadable := func(nodeID string, err error) nightReadinessCheck {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), cause: err, reason: fmt.Sprintf(
			"The coordinator could not read which files node %s holds. Run readiness again.", nodeID)}
	}

	var missing []string
	var unverifiable []string
	for _, nodeID := range targets {
		manifest, err := assetsync.BuildNodeManifest(ctx, h.deps.AssetManifests, now, inventoryInterval, nodeID)
		if err != nil {
			return unreadable(nodeID, err)
		}
		nodeUnknown := manifest.State == assetsync.ManifestUnknown
		if nodeUnknown {
			unverifiable = append(unverifiable, fmt.Sprintf(
				"Node %s: current file inventory unavailable. Check the node, then run readiness again.", nodeID))
		}
		var inventory []store.NodeAssetInventoryRecord
		if !nodeUnknown {
			inventory, err = h.deps.AssetManifests.GetNodeAssetInventory(ctx, nodeID)
			if err != nil {
				return unreadable(nodeID, err)
			}
		}

		for _, item := range ba.Items {
			rec, ok, err := assetsync.BedAudioCopyFor(ctx, h.deps.Assets, show, item.Asset.Sequence, nodeID, targets)
			if err != nil {
				return unreadable(nodeID, err)
			}
			if !ok {
				missing = append(missing, fmt.Sprintf(
					"No node has the audio file for %s, so node %s cannot play it. Upload the file.", item.Asset.Sequence, nodeID))
				continue
			}
			// Compare against what the node is sent: the ready WAV rendition when one exists.
			media, err := assetsync.ResolveAudioMedia(ctx, h.deps.AssetManifests, rec.ID, rec.ContentHash, rec.RuntimeFilename, rec.SizeBytes)
			if err != nil {
				return unreadable(nodeID, err)
			}
			if nodeUnknown || nightInventoryHoldsUnderFilename(inventory, media.ContentHash, media.Filename) {
				continue
			}
			actual := nightInventoryFilenameForHash(inventory, media.ContentHash)
			if actual == "" {
				missing = append(missing, fmt.Sprintf(
					"Node %s does not have the audio file for %s yet. Resync the node's files.", nodeID, item.Asset.Sequence))
				continue
			}
			missing = append(missing, fmt.Sprintf(
				"Node %s holds the audio file for %s as %s, not %s. Resync the node's files.",
				nodeID, item.Asset.Sequence, actual, media.Filename))
		}
	}
	switch {
	case len(missing) > 0:
		return nightReadinessCheck{name: name, health: nightHealthFailed(), reasons: missing}
	case len(unverifiable) > 0:
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), reasons: unverifiable}
	default:
		return nightReadinessCheck{name: name, health: nightHealthHealthy()}
	}
}

// nightInventoryHoldsUnderFilename reports whether inventory holds
// contentHash UNDER filename specifically - the same hash-and-filename
// join [ComputeNodeManifest] requires before treating an expected asset as
// held (see that function's own doc comment): the same bytes registered
// under a different name is a node that cannot actually play what gets
// dispatched.
func nightInventoryHoldsUnderFilename(inventory []store.NodeAssetInventoryRecord, contentHash, filename string) bool {
	for _, item := range inventory {
		if item.ContentHash == contentHash && item.RuntimeFilename == filename {
			return true
		}
	}
	return false
}

// nightInventoryFilenameForHash names, for an operator reading a
// bed-target-coverage failure, the runtime filename inventory holds
// contentHash under, if any - never for deliverability, only so the
// failure names both the expected and the actual filename. Empty when
// inventory holds nothing recognizable for that hash.
func nightInventoryFilenameForHash(inventory []store.NodeAssetInventoryRecord, contentHash string) string {
	for _, item := range inventory {
		if item.ContentHash == contentHash {
			return item.RuntimeFilename
		}
	}
	return ""
}

// nightCheckBackgroundAudioBedProgramLTCCoverage warns, mirroring
// audioTargetReadiness's Cue-side rule, when a bed's declared Targets
// name more than one node and exclude the program+ltc node.
func (h *handlers) nightCheckBackgroundAudioBedProgramLTCCoverage(ctx context.Context, targets []string) nightReadinessCheck {
	name := "resting:background-audio-bed-program-ltc"
	if len(targets) <= 1 {
		return nightReadinessCheck{name: name, health: nightHealthHealthy()}
	}
	for _, nodeID := range targets {
		holds, err := h.nodeHoldsMediaClock(ctx, nodeID)
		if err != nil {
			return nightReadinessCheck{name: name, health: nightHealthUnknown(), cause: err, reason: fmt.Sprintf(
				"The coordinator could not read the audio settings for node %s. Run readiness again.", nodeID)}
		}
		if holds {
			return nightReadinessCheck{name: name, health: nightHealthHealthy()}
		}
	}
	return nightReadinessCheck{name: name, health: nightHealthDegraded(), reason: fmt.Sprintf(
		"Background audio on %s leaves out the timecode node, so it cannot start in sync. It still plays.", nightNames(targets))}
}

// nightCheckAnnouncementAssets is §13's own announcement-asset bullet (ADR-049 decisions 7 and 9):
// healthy when every announcement-role cue's own media reference is deliverable to every one of its bound action's listed nodes;
// failed, naming the node and file, when a listed node genuinely cannot get it; not_verifiable, naming the cue and action, otherwise.
func (h *handlers) nightCheckAnnouncementAssets(ctx context.Context, cues []config.NightSessionCue, payload config.NightSessionPayload) nightReadinessCheck {
	name := "announcement-assets"
	var announcements int
	var unverifiable []string
	var undeliverable []string
	var causes []error
	for _, cue := range cues {
		if cue.Role != config.NightSessionCueRoleAnnouncement {
			continue
		}
		announcements++
		action, _, err := nightResolveShowAction(ctx, h.deps.Config, cue.Action)
		if err != nil {
			causes = append(causes, err)
			unverifiable = append(unverifiable, fmt.Sprintf("The coordinator could not read the action for cue %s. Run readiness again.", cue.Name))
			continue
		}
		if !nightAnnouncementTargetDeclarable(action.Target) {
			unverifiable = append(unverifiable, fmt.Sprintf("Cue %s uses an action that does not play audio, so there is no file to check.", cue.Name))
			continue
		}
		media := nightAnnouncementMediaRef(action.Target.Params)
		if !media.Complete() {
			unverifiable = append(unverifiable, fmt.Sprintf("The action for cue %s does not name a complete audio file. Edit the action.", cue.Name))
			continue
		}
		if len(action.Target.AudioNodeIDs) == 0 {
			unverifiable = append(unverifiable, fmt.Sprintf("The action for cue %s names no node to play on. Edit the action.", cue.Name))
			continue
		}
		if h.deps.AssetManifests == nil {
			unverifiable = append(unverifiable, nightNoFileRecordReason)
			continue
		}
		missing, cerr := assetsync.AnnouncementNodesWithoutCopy(ctx, h.deps.AssetManifests, payload.Show, action.Target.AudioNodeIDs, assetsync.AnnouncementMedia(media))
		if cerr != nil {
			causes = append(causes, cerr)
			unverifiable = append(unverifiable, fmt.Sprintf("The coordinator could not check the audio file for cue %s. Run readiness again.", cue.Name))
			continue
		}
		if len(missing) > 0 {
			undeliverable = append(undeliverable, fmt.Sprintf("Cue %s plays %s, and %s cannot get it. Upload the file.", cue.Name, media.Filename, nightNames(missing)))
		}
	}
	switch {
	case announcements == 0:
		return nightReadinessCheck{name: name, health: nightCheckStateNotConfigured}
	case len(undeliverable) > 0:
		return nightReadinessCheck{name: name, health: nightHealthFailed(), reasons: undeliverable}
	case len(unverifiable) > 0:
		return nightReadinessCheck{name: name, health: nightCheckStateNotVerifiable, reasons: nightUnique(unverifiable), cause: errors.Join(causes...)}
	default:
		return nightReadinessCheck{name: name, health: nightHealthHealthy()}
	}
}

// nightCheckAnnouncementPolicyEnforceable reports whether every
// configured announcement cue can actually play and actually make the
// room its configured policy asks for. The node resolves duck and
// interrupt from the source role and mix policy declared on the
// announcement's own playback session, at the moment that session
// STARTS, so three separate things have to hold and each is checked
// here rather than discovered on the night.
//
// The bound action must be audio.session.apply: that is the dispatch the
// declaration rides on, and it is the one this controller pairs with an
// audio.session.start of its own (nightannouncement.go). An action bound
// straight to audio.session.start has nothing to start, since nothing
// applied the session first.
//
// The operator's own action params must not contradict the cue's
// configured policy. They win at dispatch, by design, so a show.action
// declaring mixPolicy "mix" under a cue configured to duck silently
// discards the cue's policy. Reported here rather than resolved in
// either direction: neither value is safe to overrule on the operator's
// behalf.
//
// A declared source role must be able to outrank a background bed.
// pkgaudio.OutranksForMixing is the exact comparison the node makes, so
// a role of "background" ducks strictly-lower-than-background, meaning
// nothing at all.
func (h *handlers) nightCheckAnnouncementPolicyEnforceable(ctx context.Context, cues []config.NightSessionCue, payload config.NightSessionPayload) nightReadinessCheck {
	backgroundAudioConfigured := payload.Resting.BackgroundAudio != nil
	name := "announcement-policy-enforceable"
	var announcements int
	var notApply, contradicted, cannotOutrank []string
	for _, cue := range cues {
		if cue.Role != config.NightSessionCueRoleAnnouncement {
			continue
		}
		announcements++
		action, _, err := nightResolveShowAction(ctx, h.deps.Config, cue.Action)
		if err != nil {
			return nightReadinessCheck{name: name, health: nightHealthUnknown(), cause: err,
				reason: fmt.Sprintf("The coordinator could not read the action for cue %s. Run readiness again.", cue.Name)}
		}
		if !nightAnnouncementTargetDeclarable(action.Target) {
			notApply = append(notApply, fmt.Sprintf("Cue %s is not set to play audio, so it will not play. Use an audio action.", cue.Name))
			continue
		}
		if declared, ok := action.Target.Params["mixPolicy"].(string); ok && declared != "" && declared != nightAnnouncementPolicy(cue, payload) {
			contradicted = append(contradicted, fmt.Sprintf("Cue %s is set to %s, but its action is set to %s. Make them match.", cue.Name, nightAnnouncementPolicy(cue, payload), declared))
		}
		if declared, ok := action.Target.Params["sourceRole"].(string); ok && declared != "" {
			if !pkgaudio.OutranksForMixing(pkgaudio.SourceRole(declared), pkgaudio.SourceRoleBackground) {
				cannotOutrank = append(cannotOutrank, fmt.Sprintf("Cue %s cannot lower the background audio, so the audio plays over it. Fix its action.", cue.Name))
			}
		}
	}
	switch {
	case announcements == 0:
		return nightReadinessCheck{name: name, health: nightCheckStateNotConfigured}
	case len(notApply) > 0:
		return nightReadinessCheck{name: name, health: nightHealthFailed(), reasons: notApply}
	case len(contradicted) > 0:
		return nightReadinessCheck{name: name, health: nightHealthFailed(), reasons: contradicted}
	case len(cannotOutrank) > 0 && backgroundAudioConfigured:
		return nightReadinessCheck{name: name, health: nightHealthFailed(), reasons: cannotOutrank}
	default:
		return nightReadinessCheck{name: name, health: nightHealthHealthy()}
	}
}

// nightCheckAudioAlignment is one entry per configured "audio.node" object
// (skipping a tombstoned object, CurrentRevision == 0), reading that node's
// node.audio.clock.alignment.state. Never reports failed, only healthy,
// degraded, unknown, or not_verifiable.
func (h *handlers) nightCheckAudioAlignment(ctx context.Context, now time.Time) []nightReadinessCheck {
	objs, err := h.deps.Config.ListConfigObjects(ctx, config.AudioNodeConfigKind)
	if err != nil {
		return []nightReadinessCheck{{name: "audio:alignment", health: nightHealthUnknown(), cause: err,
			reason: "The coordinator could not read the list of audio nodes. Run readiness again."}}
	}
	var checks []nightReadinessCheck
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		checks = append(checks, h.nightCheckAudioAlignmentForNode(ctx, now, obj.ID))
	}
	return checks
}

// nightCheckAudioAlignmentForNode is [nightCheckAudioAlignment]'s per-node
// check. beyond_threshold is degraded, never failed: a drifting show still
// runs. not_verifiable only when the state observation exists with absence
// not_collected; missing, stale, or collection_failed evidence is unknown.
func (h *handlers) nightCheckAudioAlignmentForNode(ctx context.Context, now time.Time, nodeID string) nightReadinessCheck {
	name := "audio:alignment:" + nodeID

	var stateObs, alignObs *observation.Observation
	for _, o := range h.deps.Audio.NodeAudioObservations(nodeID) {
		switch o.Signal {
		case audioClockAlignmentStateSignalID:
			o := o
			stateObs = &o
		case audioClockAlignmentSignalID:
			o := o
			alignObs = &o
		}
	}

	if stateObs == nil {
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), reason: fmt.Sprintf(
			"Node %s has never reported its timecode alignment. Check the node.", nodeID)}
	}
	switch stateObs.StateAt(now) {
	case observation.StateNotCollected, observation.StateNotApplicable:
		return nightReadinessCheck{name: name, health: nightCheckStateNotVerifiable, reason: fmt.Sprintf(
			"Node %s: timecode alignment measurement is unavailable.", nodeID)}
	case observation.StateCurrent:
		// falls through to the within/beyond verdict below
	default:
		return nightReadinessCheck{name: name, health: nightHealthUnknown(), reason: fmt.Sprintf(
			"The timecode alignment reading from node %s is out of date. Check the node.", nodeID)}
	}

	switch stateObs.Value {
	case audioClockAlignmentStateWithin:
		return nightReadinessCheck{name: name, health: nightHealthHealthy()}
	case audioClockAlignmentStateBeyond:
		reason := fmt.Sprintf("Node %s is out of alignment by more than the limit. The night still starts.", nodeID)
		settings, _, err := resolveAudioSettings(ctx, h.deps.Config)
		if err == nil && alignObs != nil && alignObs.StateAt(now) == observation.StateCurrent {
			reason = fmt.Sprintf("Node %s is %v ms out of alignment, over the %d ms limit. The night still starts.",
				nodeID, alignObs.Value, settings.DriftIgnoreThresholdMs)
		}
		return nightReadinessCheck{name: name, health: nightHealthDegraded(), reason: reason}
	default:
		return nightReadinessCheck{name: name, health: nightCheckStateNotVerifiable, reason: fmt.Sprintf(
			"Node %s reported an alignment state this coordinator does not know. Update the coordinator.", nodeID)}
	}
}
