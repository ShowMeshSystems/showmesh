package v1

// The installation-wide emergency-stop surface. Three trigger
// levels (stop, stop-power-down, hard-stop) each stop playout
// immediately and each carries its own optional, best-effort follow-up
// actions. hard-stop additionally requires the arm/fire deliberate-intent
// pair below; stop and stop-power-down dispatch directly.
//
// EmergencyStopResult.StopOutcomes and .FollowUps are reported as two
// SEPARATE arrays, with no single aggregate success flag folding them
// together: a follow-up action's own failure must never read, on the
// wire, as "the stop did not happen" (this build's own degrade-safely
// rule). A caller's exit code is driven by StopOutcomes alone.

// ConfigEmergencyStopLevelPayload is one level's own optional, ordered
// follow-up action list. See [ConfigEmergencyStopPayload].
type ConfigEmergencyStopLevelPayload struct {
	Actions       []string `json:"actions"`
	SkipSequences []string `json:"skipSequences,omitempty"`
}

// ConfigEmergencyStopPayload is the "show.emergencystop" configuration
// kind's decoded payload: the body PUT /config/show.emergencystop accepts
// (a full replacement: all three level keys required, each with its own
// required, possibly empty actions list), and the "payload" member of
// GET /config/show.emergencystop's response.
type ConfigEmergencyStopPayload struct {
	Stop          ConfigEmergencyStopLevelPayload `json:"stop"`
	StopPowerDown ConfigEmergencyStopLevelPayload `json:"stopPowerDown"`
	HardStop      ConfigEmergencyStopLevelPayload `json:"hardStop"`
}

// EmergencyStopConfigResponse is the body of GET and PUT
// /config/show.emergencystop. revision 0 / source "default" means nothing
// has ever been written and payload carries the built-in default (every
// level configured with no follow-up actions).
type EmergencyStopConfigResponse struct {
	ServerTime             string                     `json:"serverTime"`
	Kind                   string                     `json:"kind"`
	Revision               int64                      `json:"revision"`
	Payload                ConfigEmergencyStopPayload `json:"payload"`
	UpdatedAt              string                     `json:"updatedAt"`
	CreatedByPrincipalID   *string                    `json:"createdByPrincipalId"`
	CreatedByPrincipalName *string                    `json:"createdByPrincipalName"`
	Source                 string                     `json:"source"`
}

// EmergencyStopRequest is the body of POST .../emergency-stop/stop and
// POST .../emergency-stop/stop-power-down.
type EmergencyStopRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
}

// The three target kinds an emergency stop dispatches to, concurrently,
// at every level: fpp (stopPlaylist to every configured FPP instance),
// node (audio.node.silence to every declared audio.node), and resolume
// (resolume.blackout to every configured Resolume instance). These are
// the SAME spellings already used as store.CommandRecord.TargetKind
// across this tree (fppcommand_reconcile.go, resolumeaction.go,
// audionodesilence.go) - never a parallel vocabulary minted for this
// endpoint alone.
// EmergencyStopTargetKindRender is the fourth target kind (ADR-053
// decision 6): a render surface clear to every render node, reported like
// the other three.
const (
	EmergencyStopTargetKindFPP      = "fpp"
	EmergencyStopTargetKindNode     = "node"
	EmergencyStopTargetKindResolume = "resolume"
	EmergencyStopTargetKindRender   = "render"
)

// EmergencyStopInstanceOutcome is one target's own stop dispatch outcome,
// in [command]'s shared five-word vocabulary - a stopPlaylist against one
// configured FPP instance (targetKind "fpp"), an audio.node.silence
// against one declared audio.node (targetKind "node"), or a
// resolume.blackout against one configured Resolume instance (targetKind
// "resolume"). instanceId names the target within its own kind (the FPP
// instance id, the audio.node id, or the Resolume instance id) - never
// unique across kinds by itself, only the (targetKind, instanceId) pair
// is.
type EmergencyStopInstanceOutcome struct {
	InstanceID    string  `json:"instanceId"`
	TargetKind    string  `json:"targetKind"`
	Outcome       string  `json:"outcome"`
	OutcomeReason string  `json:"outcomeReason"`
	DispatchedAt  *string `json:"dispatchedAt"`
	Replay        bool    `json:"replay"`
}

// EmergencyStopFollowUpResult is one configured follow-up show.action's
// own best-effort invocation outcome. Outcome is empty (never a
// zero-value word) when the action id itself could not even be resolved.
// OutcomeReason always explains why.
type EmergencyStopFollowUpResult struct {
	ActionID      string `json:"actionId"`
	Label         string `json:"label,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	OutcomeReason string `json:"outcomeReason"`
}

// EmergencyStopNightSessionOutcome reports what, if anything, happened to
// the active night session as level stop-power-down's or hard-stop's own
// night-session component. Present is false when no night session was
// active: a real, valid, non-degraded outcome, not an error. Error is
// non-empty exactly when this component could not be attempted or did not
// complete; the stop itself still proceeded regardless (this build's own
// degrade-safely rule, applied to every component that supports the stop,
// not only to follow-up actions). When Error is set, Outcome carries
// whatever partial information is known and may be empty. Reason is set when
// the operator should know more: no power off actions ran, or part of the stop's
// record was not saved. It can be set with Present false.
type EmergencyStopNightSessionOutcome struct {
	Present   bool   `json:"present"`
	SessionID string `json:"sessionId,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Error     string `json:"error,omitempty"`
}

// EmergencyStopResult is the shared result shape every trigger route
// (stop, stop-power-down, and hard-stop's own fire) answers with.
//
// StopOutcomes carries all three target kinds (fpp, node, resolume)
// together, in no particular order - a caller groups by
// EmergencyStopInstanceOutcome.TargetKind if it wants a per-kind view (the
// UI does; showmeshctl does not). A failure to read one kind's own
// configured/declared target list is reported as one synthetic "failed"
// entry of THAT kind inside StopOutcomes, never as an empty result for
// that kind silently mistaken for "none configured".
//
// NoInstancesConfigured is the POSITIVE signal that zero FPP instances
// specifically are configured, distinct from a failure to read the
// configured FPP instance list. It keeps this FPP-only meaning now that
// stopOutcomes carries all three target kinds - it is one signal about
// one of three kinds, not "nothing was dispatched": a caller must read it
// rather than infer "no FPP instance was stopped" from an empty
// StopOutcomes array, and must not infer anything about node or resolume
// targets from it at all. A declared-node or configured-Resolume-instance
// list that is genuinely empty produces zero StopOutcomes entries of that
// kind with no dedicated flag of its own - see [EmergencyStopTargetKindNode]
// and [EmergencyStopTargetKindResolume]: a read FAILURE for either kind is
// always distinguishable from a genuine empty list because it always
// produces one synthetic "failed" entry of that kind, the identical
// invariant NoInstancesConfigured states for fpp.
//
// FollowUpConfigError is non-empty exactly when this level's own
// show.emergencystop configuration could not be read or decoded, in which
// case FollowUps is empty (no follow-up actions were attempted) but
// StopOutcomes still reflects a real dispatch attempt: the stop does not
// need this configuration to proceed.
type EmergencyStopResult struct {
	Level                 string                            `json:"level"`
	IdempotencyKey        string                            `json:"idempotencyKey"`
	StopOutcomes          []EmergencyStopInstanceOutcome    `json:"stopOutcomes"`
	NoInstancesConfigured bool                              `json:"noInstancesConfigured"`
	NightSession          *EmergencyStopNightSessionOutcome `json:"nightSession,omitempty"`
	FollowUps             []EmergencyStopFollowUpResult     `json:"followUps"`
	FollowUpConfigError   string                            `json:"followUpConfigError,omitempty"`
	// ShutdownSequences names the site shutdown sequences this level
	// started (ADR-065). They finish after the response; results go to
	// the audit log or, for a night's power down, to the night session.
	ShutdownSequences []string `json:"shutdownSequences"`
}

// EmergencyStopResponse is the body of POST .../emergency-stop/stop,
// POST .../emergency-stop/stop-power-down, and
// POST .../emergency-stop/hard-stop/fire.
type EmergencyStopResponse struct {
	ServerTime string              `json:"serverTime"`
	Result     EmergencyStopResult `json:"result"`
}

// EmergencyStopArmRequest is the body of
// POST .../emergency-stop/hard-stop/arm. Arming has no side effect on the
// show itself; idempotencyKey exists only for this endpoint's own
// request-shape consistency with every other write in this contract, not
// because arming needs replay protection the way fire does.
type EmergencyStopArmRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
}

// EmergencyStopArmResponse carries the single-use token
// POST .../emergency-stop/hard-stop/fire must present within expiresAt.
// Arming again before that deadline invalidates THIS token immediately.
// At most one live token per principal, so a caller cannot accumulate a
// pocketful of valid tokens and fire on an act that is no longer recent.
type EmergencyStopArmResponse struct {
	ServerTime string `json:"serverTime"`
	ArmToken   string `json:"armToken"`
	ExpiresAt  string `json:"expiresAt"`
}

// EmergencyStopFireRequest is the body of
// POST .../emergency-stop/hard-stop/fire.
type EmergencyStopFireRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
	ArmToken       string `json:"armToken"`
}
