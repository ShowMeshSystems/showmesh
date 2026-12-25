package main

import "time"

// Independent transcription of internal/coordinator/api/v1/nightlifecycle.go
// into this program's own wire-decoding layer (types_night.go's own
// standing rule).

type nightReadinessCheckWire struct {
	Name       string   `json:"name"`
	Label      string   `json:"label"`
	State      string   `json:"state"`
	StateLabel string   `json:"stateLabel"`
	Reasons    []string `json:"reasons"`
	// Reason is the deprecated joined form. Printing reads Reasons.
	Reason                string                     `json:"reason"`
	NightSessionCandidate *nightSessionCandidateWire `json:"nightSessionCandidate,omitempty"`
}

type nightSessionCandidateWire struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type nightReadinessWire struct {
	State        string                    `json:"state"`
	Reason       string                    `json:"reason"`
	Outcome      string                    `json:"outcome,omitempty"`
	OutcomeLabel string                    `json:"outcomeLabel,omitempty"`
	EpochID      string                    `json:"epochId,omitempty"`
	CompletedAt  string                    `json:"completedAt,omitempty"`
	SameEpoch    bool                      `json:"sameEpoch"`
	Fresh        bool                      `json:"fresh"`
	Checks       []nightReadinessCheckWire `json:"checks"`
}

type nightPhaseEvidenceWire struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// nightBoundaryWire is NightSessionState.boundary: distinct from
// nightPhaseEvidenceWire above, this states specifically whether a
// content-anchor boundary is armed, "none" when the current purpose
// carries no boundary at all.
type nightBoundaryWire struct {
	State      string  `json:"state"`
	ExpectedAt *string `json:"expectedAt"`
	Reason     string  `json:"reason"`
}

type nightCueWire struct {
	Name           string  `json:"name"`
	Phase          string  `json:"phase"`
	Role           string  `json:"role"`
	Action         string  `json:"action"`
	ActionRevision *int64  `json:"actionRevision"`
	State          string  `json:"state"`
	Outcome        string  `json:"outcome,omitempty"`
	Reason         string  `json:"reason,omitempty"`
	DispatchedAt   *string `json:"dispatchedAt"`
	ResolvedAt     *string `json:"resolvedAt"`
}

type nightCuesWire struct {
	State  string         `json:"state"`
	Reason string         `json:"reason"`
	Cues   []nightCueWire `json:"cues"`
}

type nightBackgroundAudioStepWire struct {
	Sequence       string  `json:"sequence"`
	Phase          string  `json:"phase"`
	CueName        string  `json:"cueName"`
	NodeID         string  `json:"nodeId"`
	Kind           string  `json:"kind"`
	ActionRevision int64   `json:"actionRevision"`
	State          string  `json:"state"`
	Outcome        string  `json:"outcome,omitempty"`
	Reason         string  `json:"reason,omitempty"`
	DispatchedAt   *string `json:"dispatchedAt"`
	ResolvedAt     *string `json:"resolvedAt"`
}

type nightBackgroundAudioPlanItemWire struct {
	Position int    `json:"position"`
	ItemID   string `json:"itemId"`
	Show     string `json:"show"`
	Sequence string `json:"sequence"`
	Target   string `json:"target"`
}

type nightBackgroundAudioPlanWire struct {
	State          string                             `json:"state"`
	Reason         string                             `json:"reason"`
	Configured     bool                               `json:"configured"`
	MediaPlaylist  string                             `json:"mediaPlaylist"`
	Repeat         string                             `json:"repeat"`
	Resume         string                             `json:"resume"`
	ItemTransition string                             `json:"itemTransition"`
	CrossfadeMs    *int                               `json:"crossfadeMs"`
	Nodes          []string                           `json:"nodes"`
	Items          []nightBackgroundAudioPlanItemWire `json:"items"`
}

type nightBackgroundAudioWire struct {
	State           string                         `json:"state"`
	Reason          string                         `json:"reason"`
	Steps           []nightBackgroundAudioStepWire `json:"steps"`
	PinnedMaxGainDb *float64                       `json:"pinnedMaxGainDb,omitempty"`
	NodesNotPlaying []nightBedNodeNotPlayingWire   `json:"nodesNotPlaying"`
	Plan            nightBackgroundAudioPlanWire   `json:"plan"`
}

// nightBedNodeNotPlayingWire is one node the bed is configured for and
// which is not playing it right now: NightBedNodeNotPlaying in
// api/openapi.yaml.
type nightBedNodeNotPlayingWire struct {
	NodeID string `json:"nodeId"`
	Reason string `json:"reason"`
}

// nightCycleOutcomeWire is one already-finished cycle: NightCycleOutcome
// in api/openapi.yaml.
type nightCycleOutcomeWire struct {
	Cycle     int64  `json:"cycle"`
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt"`
	Outcome   string `json:"outcome"`
	Reason    string `json:"reason,omitempty"`
}

// nightAuthorizationWire is NightSessionState.authorization: who
// authorized this session, recorded for provenance across a coordinator
// restart. RecordedAt is null when State is "unknown" (nothing has been
// attributed yet).
type nightAuthorizationWire struct {
	State         string  `json:"state"`
	Reason        string  `json:"reason,omitempty"`
	PrincipalID   string  `json:"principalId,omitempty"`
	PrincipalName string  `json:"principalName,omitempty"`
	Command       string  `json:"command,omitempty"`
	RecordedAt    *string `json:"recordedAt"`
}

// nightWithheldCommandWire mirrors v1.NightWithheldCommand.
type nightWithheldCommandWire struct {
	Command        string `json:"command"`
	WithheldReason string `json:"withheldReason"`
}

type nightSessionStateWire struct {
	ID             string `json:"id"`
	ConfigObjectID string `json:"configObjectId"`
	ConfigRevision int64  `json:"configRevision"`

	State          string `json:"state"`
	StateLabel     string `json:"stateLabel"`
	StateEnteredAt string `json:"stateEnteredAt"`
	Cycle          int64  `json:"cycle"`

	FinalShowRequested   bool    `json:"finalShowRequested"`
	FinalShowRequestedAt *string `json:"finalShowRequestedAt"`
	AdmissionClosed      bool    `json:"admissionClosed"`
	AdmissionClosedAt    *string `json:"admissionClosedAt"`
	ShutdownIntent       string  `json:"shutdownIntent"`

	ArmedShowID   string `json:"armedShowId"`
	ShowCommitted bool   `json:"showCommitted"`

	Readiness nightReadinessWire `json:"readiness"`

	PowerPhase nightPhaseEvidenceWire `json:"powerPhase"`
	Transition nightPhaseEvidenceWire `json:"transition"`
	Boundary   nightBoundaryWire      `json:"boundary"`

	Cues nightCuesWire `json:"cues"`

	BackgroundAudio nightBackgroundAudioWire `json:"backgroundAudio"`

	FinishedCycles []nightCycleOutcomeWire `json:"finishedCycles"`

	StopHold            *nightStopHoldWire `json:"stopHold,omitempty"`
	Degraded            bool               `json:"degraded"`
	DegradedReason      string             `json:"degradedReason,omitempty"`
	FallbackHold        *nightFallbackHold `json:"fallbackHold,omitempty"`
	AttributionDegraded bool               `json:"attributionDegraded"`

	Authorization nightAuthorizationWire `json:"authorization"`

	WithheldCommands []nightWithheldCommandWire `json:"withheldCommands,omitempty"`

	UpdatedAt string `json:"updatedAt"`
}

type nightSessionLifecycleResponse struct {
	ServerTime time.Time             `json:"serverTime"`
	Session    nightSessionStateWire `json:"session"`
}

type nightCommandResultWire struct {
	Command             string `json:"command"`
	Outcome             string `json:"outcome"`
	Reason              string `json:"reason,omitempty"`
	AttributionDegraded bool   `json:"attributionDegraded"`
}

// nightCommandOverrideWire is one entry of the POST
// /night/commands/{command} request body's optional
// "interlockOverrides" array (Track F seam F6, RESTING-MODE.md §10.1).
type nightCommandOverrideWire struct {
	Rule   string `json:"rule"`
	Reason string `json:"reason"`
}

type nightCommandResponseWire struct {
	ServerTime time.Time              `json:"serverTime"`
	Command    nightCommandResultWire `json:"command"`
	Session    nightSessionStateWire  `json:"session"`
}

// nightStopHoldWire mirrors v1.NightStopHold.
type nightStopHoldWire struct {
	Reason    string `json:"reason"`
	At        string `json:"at"`
	Principal string `json:"principal,omitempty"`
}

// nightFallbackHold is the held FPP player a session is waiting on.
type nightFallbackHold struct {
	FPPInstanceID   string `json:"fppInstanceId"`
	FPPInstanceUUID string `json:"fppInstanceUuid"`
	Reason          string `json:"reason"`
	Message         string `json:"message"`
}
