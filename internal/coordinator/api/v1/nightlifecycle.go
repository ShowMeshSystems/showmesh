package v1

// Wire types for Track F seam F2's night-session lifecycle controller
// (RESTING-MODE.md §3/§4/§11, ADR-038). Distinct from nightsession.go's
// config-kind types, which are the authored definition a session pins,
// not the running session itself.

// NightEvidenceState follows ADR-020: a missing field states a state and
// a reason rather than being omitted. "not_available" marks a field this
// seam never fills (Track F seam F3's job), distinct from "unknown"
// (nothing has happened yet to produce a value).
type NightEvidenceState string

const (
	NightEvidenceRecorded      NightEvidenceState = "recorded"
	NightEvidenceUnknown       NightEvidenceState = "unknown"
	NightEvidenceNotConfigured NightEvidenceState = "not_configured"
	NightEvidenceNotAvailable  NightEvidenceState = "not_available"
)

// NightReadinessCheck is one named signal run-readiness evaluated - see
// the OpenAPI schema for the current, full list of checks. A healthy
// result on one check is never evidence any other check passed.
type NightReadinessCheck struct {
	Name string `json:"name"`
	// Label is the plain name an operator reads in place of Name.
	Label string `json:"label"`
	// State is observation.Health's vocabulary plus "not_verifiable" for
	// a check that can never be anything else - excluded from the
	// aggregate outcome but always listed.
	State string `json:"state"`
	// StateLabel is State in the words an operator reads.
	StateLabel string `json:"stateLabel"`
	// Reasons is one message per item. A healthy check has none.
	Reasons []string `json:"reasons"`
	// Reason is Reasons joined by a space. Deprecated: read Reasons. It
	// stays because a v1 field is never removed.
	Reason string `json:"reason"`
	// NightSessionCandidate is the one night session that would fix this
	// check. Absent when there is none or more than one.
	NightSessionCandidate *NightSessionCandidate `json:"nightSessionCandidate,omitempty"`
}

// NightSessionCandidate names a night session an operator can activate.
type NightSessionCandidate struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// NightReadiness is the current session's most recent run-readiness
// result, or the explicit absence of one. No precomputed age field
// (ADR-020 decision 6): CompletedAt plus the envelope's own serverTime is
// what a client compares.
type NightReadiness struct {
	State   NightEvidenceState `json:"state"`
	Reason  string             `json:"reason"`
	Outcome string             `json:"outcome,omitempty"`
	// OutcomeLabel is Outcome in the words an operator reads.
	OutcomeLabel string                `json:"outcomeLabel,omitempty"`
	EpochID      string                `json:"epochId,omitempty"`
	CompletedAt  string                `json:"completedAt,omitempty"`
	SameEpoch    bool                  `json:"sameEpoch"`
	Fresh        bool                  `json:"fresh"`
	Checks       []NightReadinessCheck `json:"checks"`
}

// NightPhaseEvidence names one optional or not-yet-implemented section.
type NightPhaseEvidence struct {
	State  NightEvidenceState `json:"state"`
	Reason string             `json:"reason"`
}

// NightBoundaryState states specifically whether a content-anchor
// boundary is armed, distinct from `transition`, which can read
// "recorded" for a purpose that carries no boundary at all.
type NightBoundaryState string

const (
	NightBoundaryArmed   NightBoundaryState = "armed"
	NightBoundaryInvalid NightBoundaryState = "invalid"
	NightBoundaryNone    NightBoundaryState = "none"
	NightBoundaryUnknown NightBoundaryState = "unknown"
)

// NightBoundary is the current state's own content-anchor boundary.
// ExpectedAt is non-nil only when State is [NightBoundaryArmed].
type NightBoundary struct {
	State      NightBoundaryState `json:"state"`
	ExpectedAt *string            `json:"expectedAt"`
	Reason     string             `json:"reason"`
}

// NightCue is one configured cue's outbox detail for the session's
// current cycle. State "not_dispatched" means no outbox row exists yet.
type NightCue struct {
	Name           string  `json:"name"`
	Phase          string  `json:"phase"` // "enterShow" | "enterResting" | "enterEndOfNight" | "fadeOut"
	Role           string  `json:"role"`
	Action         string  `json:"action"`
	ActionRevision *int64  `json:"actionRevision"`
	State          string  `json:"state"` // "not_dispatched" | "pending" | "dispatched" | "resolved" | "ambiguous"
	Outcome        string  `json:"outcome,omitempty"`
	Reason         string  `json:"reason,omitempty"`
	DispatchedAt   *string `json:"dispatchedAt"`
	ResolvedAt     *string `json:"resolvedAt"`
}

// NightCues is the current cycle's per-cue detail, or the stated reason it
// could not be read - never a silently empty list standing in for either
// "no cues configured" or "read failed" (ADR-020).
type NightCues struct {
	State  NightEvidenceState `json:"state"`
	Reason string             `json:"reason"`
	Cues   []NightCue         `json:"cues"`
}

// NightAudioSequence values for [NightBackgroundAudioStep.Sequence].
const (
	NightAudioSequenceBackground   = "background"
	NightAudioSequenceAnnouncement = "announcement"
)

// NightBackgroundAudioStep is one durable background-audio step this
// session's controller has recorded (Track F seam F5), across every
// cycle the session has lived through - the same evidence
// nightbackgroundaudio.go's own history read uses to decide its next
// action, surfaced so a stall is visible on the operator surface rather
// than only in a log line (RESTING-MODE.md section 14). An
// announcement's own clear and start steps appear here too, tagged
// Sequence "announcement": they are as durable and carry the same class
// of failure. What never appears here is any step making room for an
// announcement, because there is none - that policy is declared on the
// announcement's own playback session and enforced by the audio node.
type NightBackgroundAudioStep struct {
	// Sequence names which of this controller's two audio sequences the
	// step belongs to, so a failure is attributable without reading the
	// internal phase string: "background" for the resting bed's own
	// apply/gain/start/pause/resume/stop, "announcement" for an
	// announcement session's clear, apply, and start.
	Sequence string `json:"sequence"` // "background" | "announcement"
	Phase    string `json:"phase"`
	CueName  string `json:"cueName"`

	// NodeID is the audio.node this step addressed. The bed and an
	// announcement each accept a list of target nodes, and every one
	// of them, including the first, reports through this SAME array
	// (owner ruling: uniform reporting, no first-node exception), so a
	// refused step on one node is answerable from this field alone,
	// without reading Phase or knowing any sort order.
	NodeID         string  `json:"nodeId"`
	Kind           string  `json:"kind"`
	ActionRevision int64   `json:"actionRevision"`
	State          string  `json:"state"` // "pending" | "dispatched" | "resolved" | "ambiguous"
	Outcome        string  `json:"outcome,omitempty"`
	Reason         string  `json:"reason,omitempty"`
	DispatchedAt   *string `json:"dispatchedAt"`
	ResolvedAt     *string `json:"resolvedAt"`
}

// NightBackgroundAudio is resting.backgroundAudio's own durable step log
// for the current cycle, or the stated reason it could not be read.
// Empty Steps with State "recorded" means backgroundAudio is not
// configured at all, or has never been started this cycle - both
// legitimate, distinct from a read failure.
type NightBackgroundAudio struct {
	State NightEvidenceState `json:"state"`

	// Reason is usually only meaningful when State is not "recorded". The
	// one exception: Reason may be non-empty while State is "recorded",
	// in which case it describes PinnedMaxGainDb alone (why that one
	// field is nil) and says nothing about Steps, which are unaffected
	// and reported as read.
	Reason string                     `json:"reason"`
	Steps  []NightBackgroundAudioStep `json:"steps"`

	// PinnedMaxGainDb is the ceiling a session pinned when it started
	// (config.NightSessionBackgroundAudio.MaxGainDb at rec.ConfigRevision),
	// never the value night.session.resting's config currently holds,
	// which can differ across a later revision (owner ruling 2026-08-28).
	// Nil when the pinned revision configures no background audio, or on
	// a read failure (Reason explains which); State stays "recorded" in
	// both cases. On the current-session endpoints it is also nil for
	// every non-running state (Reason says nothing there; read the
	// top-level State instead); GET /night/sessions/{id} has no such gate
	// and reports the record's own pinned ceiling regardless of state
	// (owner ruling 2026-08-30). Never defaulted to a plausible-looking
	// value.
	PinnedMaxGainDb *float64 `json:"pinnedMaxGainDb"`

	// NodesNotPlaying names every speaker the background music is
	// configured to play on that is not playing it right now, read from
	// each node's own current report rather than from what this
	// coordinator last asked for. It is empty outside the states the bed
	// is meant to be audible in, and on the historical read of any
	// session, because neither has a "right now" to answer about. An
	// operator watching a night sees a speaker appear here when it drops
	// out and leave again when it is back.
	NodesNotPlaying []NightBedNodeNotPlaying `json:"nodesNotPlaying"`

	// Plan is what the session's pinned configuration revision will play,
	// readable before anything has started.
	Plan NightBackgroundAudioPlan `json:"plan"`
}

// NightBedNodeNotPlaying is one speaker the background music is
// configured for and which is not playing it, with the reason in
// operator-facing words.
type NightBedNodeNotPlaying struct {
	NodeID string `json:"nodeId"`
	Reason string `json:"reason"`
}

// NightBackgroundAudioPlan is the background audio a night session will
// play, read from its own pinned configuration revision. State "recorded"
// with Configured false means the revision configures no background audio;
// Configured true with no steps yet means it is configured but has not
// started this cycle.
type NightBackgroundAudioPlan struct {
	State      NightEvidenceState `json:"state"`
	Reason     string             `json:"reason"`
	Configured bool               `json:"configured"`

	// MediaPlaylist names the media playlist the bed plays, or is empty
	// when the pinned revision lists the items inline.
	MediaPlaylist  string                         `json:"mediaPlaylist"`
	Repeat         string                         `json:"repeat"`
	Resume         string                         `json:"resume"`
	ItemTransition string                         `json:"itemTransition"`
	CrossfadeMs    *int                           `json:"crossfadeMs"`
	Nodes          []string                       `json:"nodes"`
	Items          []NightBackgroundAudioPlanItem `json:"items"`
}

// NightBackgroundAudioPlanItem is one planned bed item; Position counts
// from 1 in playing order.
type NightBackgroundAudioPlanItem struct {
	Position int    `json:"position"`
	ItemID   string `json:"itemId"`
	Show     string `json:"show"`
	Sequence string `json:"sequence"`
	Target   string `json:"target,omitempty"`
}

// NightSessionState is the full lifecycle resource.
type NightSessionState struct {
	ID             string `json:"id"`
	ConfigObjectID string `json:"configObjectId"`
	ConfigRevision int64  `json:"configRevision"`

	State string `json:"state"`
	// StateLabel is State in the words an operator reads.
	StateLabel     string `json:"stateLabel"`
	StateEnteredAt string `json:"stateEnteredAt"`
	Cycle          int64  `json:"cycle"`

	FinalShowRequested   bool    `json:"finalShowRequested"`
	FinalShowRequestedAt *string `json:"finalShowRequestedAt"`
	AdmissionClosed      bool    `json:"admissionClosed"`
	AdmissionClosedAt    *string `json:"admissionClosedAt"`
	ShutdownIntent       string  `json:"shutdownIntent"` // "" | "fade-out" | "power-down"

	ArmedShowID   string `json:"armedShowId"`
	ShowCommitted bool   `json:"showCommitted"`

	Readiness NightReadiness `json:"readiness"`

	PowerPhase NightPhaseEvidence `json:"powerPhase"`
	Transition NightPhaseEvidence `json:"transition"`
	Boundary   NightBoundary      `json:"boundary"`

	Cues NightCues `json:"cues"`

	BackgroundAudio NightBackgroundAudio `json:"backgroundAudio"`

	// FinishedCycles lists every cycle this session has already completed,
	// oldest first. The current, still-open cycle (Cycle above) is never
	// included here: it has not ended yet. A cycle that ran before this
	// field existed has no recorded outcome and is simply absent, never a
	// synthesized "not recorded" entry.
	FinishedCycles []NightCycleOutcome `json:"finishedCycles"`

	// StopHold is present while a level 1 emergency stop holds the night
	// (ADR-054): the night loop starts nothing until resume-show.
	StopHold *NightStopHold `json:"stopHold,omitempty"`

	Degraded       bool   `json:"degraded"`
	DegradedReason string `json:"degradedReason,omitempty"`

	// FallbackHold is set while the session does not advance because an
	// FPP player it uses is held for its fallback program.
	FallbackHold *NightFallbackHold `json:"fallbackHold,omitempty"`

	// AttributionDegraded is true once any command on this session ran without
	// its audit entry being saved (ADR-024 decision 11), or an autonomous
	// dispatch ran with no authorizing principal recorded. Never cleared.
	AttributionDegraded bool `json:"attributionDegraded"`

	// Authorization is who authorized this session, for provenance. The
	// night controller dispatches as its own system actor, never as this
	// principal, so this is a record of authority and not a live
	// credential.
	Authorization NightAuthorization `json:"authorization"`

	// WithheldCommands names each night command the coordinator would refuse
	// now. Empty means none is known to be refused; absent means this is not
	// the current session. It is advice: commands are checked when they arrive.
	WithheldCommands []NightWithheldCommand `json:"withheldCommands,omitzero"`

	UpdatedAt string `json:"updatedAt"`
}

// NightWithheldCommand is one night command and the text its refusal would give.
type NightWithheldCommand struct {
	Command        string `json:"command"`
	WithheldReason string `json:"withheldReason"`
}

// NightStopHold is who stopped the show, when, and why.
type NightStopHold struct {
	Reason    string `json:"reason"`
	At        string `json:"at"`
	Principal string `json:"principal,omitempty"`
}

// NightCycleOutcome is one already-finished cycle of a night session: when
// its show started and ended, and how it ended. Reason is only ever
// non-empty for Outcome "stopped", "interrupted", or "unknown"; a
// "completed" cycle needs no explanation.
type NightCycleOutcome struct {
	Cycle     int64  `json:"cycle"`
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt"`
	Outcome   string `json:"outcome"` // "completed" | "stopped" | "interrupted" | "unknown"
	Reason    string `json:"reason,omitempty"`
}

// NightAuthorization states the authorizing principal or the explicit
// absence of one (ADR-020: absent evidence carries a state and a reason).
type NightAuthorization struct {
	State         NightEvidenceState `json:"state"`
	Reason        string             `json:"reason,omitempty"`
	PrincipalID   string             `json:"principalId,omitempty"`
	PrincipalName string             `json:"principalName,omitempty"`
	Command       string             `json:"command,omitempty"`
	RecordedAt    *string            `json:"recordedAt"`
}

// NightSessionResponse is the body of GET /api/v1/night/session and
// GET /api/v1/night/sessions/{id}.
// NightFallbackHold names the held FPP player and says, for an operator,
// why the session waits and what ends the wait.
type NightFallbackHold struct {
	FPPInstanceID   string `json:"fppInstanceId"`
	FPPInstanceUUID string `json:"fppInstanceUuid"`
	Reason          string `json:"reason"`
	Message         string `json:"message"`
}

type NightSessionResponse struct {
	ServerTime string            `json:"serverTime"`
	Session    NightSessionState `json:"session"`
}

// NightCommandResult is one night/commands/{command} response's "command"
// member. Outcome's idempotent_no_op is a real, distinct outcome.
type NightCommandResult struct {
	Command             string `json:"command"`
	Outcome             string `json:"outcome"` // "applied" | "idempotent_no_op"
	Reason              string `json:"reason,omitempty"`
	AttributionDegraded bool   `json:"attributionDegraded"`
}

// NightCommandResponse is POST /api/v1/night/commands/{command}'s 202
// body: acceptance plus the resulting session state, never a held
// connection waiting on a downstream outcome.
type NightCommandResponse struct {
	ServerTime string             `json:"serverTime"`
	Command    NightCommandResult `json:"command"`
	Session    NightSessionState  `json:"session"`
}

// NightSessionChangedEvent is the "nightSession.changed" stream frame -
// one kind, not one per transition. The stream is not resumable, so this
// carries the full NightSessionState a GET returns, never a delta.
type NightSessionChangedEvent struct {
	Seq        uint64            `json:"seq"`
	ServerTime string            `json:"serverTime"`
	Session    NightSessionState `json:"session"`
}
