package store

import (
	"time"

	"github.com/showmeshsystems/showmesh/pkg/capability"
)

// Provenance records where one stored observation's evidence came from (ADR-011): a live agent
// publish, a retained-store replay, or the legacy last-will label.
type Provenance string

const (
	// ProvenanceAgentReport is a live (non-retained, MQTT RETAIN=0) publish
	// received while the sending node was actively connected: proof of
	// life at ObservedAt.
	ProvenanceAgentReport Provenance = "agent_report"

	// ProvenanceBrokerLastWill is never written; it keeps stored "broker_last_will" rows readable. A
	// subscriber cannot tell a broker-fired Will from a client's own publish on the LWT topic, so that
	// topic is classified live or retained like any other.
	ProvenanceBrokerLastWill Provenance = "broker_last_will"

	// ProvenanceRetainedBrokerState is a retained-store replay (MQTT
	// RETAIN=1) of a hello or health message: the broker's record of the
	// last value published, with no information about how long ago that
	// was. Per the shared contract this must never be read as proof of
	// current life; see [HelloRecord.ObservedAt] and
	// [HealthRecord.ObservedAt].
	ProvenanceRetainedBrokerState Provenance = "retained_broker_state"
)

// HelloRecord is one node's stored capability advertisement, decoded from
// mqttproto.HelloPayload plus the evidence metadata the shared contract
// requires.
type HelloRecord struct {
	Label        string
	Platform     string
	AgentVersion string
	BootID       string
	StartedAt    time.Time
	Capabilities capability.Set

	// ObservedAt is nil when this hello's most recent delivery was a
	// retained replay (Provenance == ProvenanceRetainedBrokerState): per
	// the shared contract, a retained delivery's age is unknown, and
	// storing a receipt time here would silently smuggle a false freshness
	// claim into the model. Non-nil only for a live delivery (Provenance
	// == ProvenanceAgentReport).
	ObservedAt *time.Time
	Provenance Provenance
	Retained   bool
}

// LWTRecord is a node's last-will evidence. A retained delivery has unknown age, so ObservedAt is
// nil with [ProvenanceRetainedBrokerState]; stamping receipt time would present old state as fresh.
// A live one has ObservedAt and [ProvenanceAgentReport].
type LWTRecord struct {
	Online     bool
	Reason     string
	ObservedAt *time.Time
	Provenance Provenance
	Retained   bool
}

// HealthRecord is one node's most recently accepted health heartbeat.
// "Accepted" already excludes a duplicate or reordered delivery within the
// same boot session (see [Store.RecordHealth]); only the highest-sequence
// record for the current boot ID is ever the one stored.
type HealthRecord struct {
	BootID     string
	Sequence   uint64
	AgentState string
	UptimeMS   int64

	// ObservedAt is nil for a retained delivery; see
	// [HelloRecord.ObservedAt]'s doc comment, which applies identically
	// here.
	ObservedAt *time.Time
	Provenance Provenance
	Retained   bool
}

// NodeRecord is everything the store knows about one node: its identity
// and hello contents (if any hello has ever been observed), its last-will
// evidence (if any), and its most recently accepted health heartbeat (if
// any). A nil field means "never observed" — it is never used to mean
// "observed as zero/empty"; a node can legitimately exist in inventory
// (e.g. from a health or LWT message that arrived before its hello did)
// with Hello == nil.
//
// NodeRecord deliberately carries no derived liveness verdict. See the
// package doc comment for why that is computed by
// internal/coordinator/inventory on read, plus the caller's current time,
// rather than stored here.
type NodeRecord struct {
	NodeID string

	Hello  *HelloRecord
	LWT    *LWTRecord
	Health *HealthRecord

	// FirstSeenAt and UpdatedAt are store bookkeeping timestamps (the
	// store's own clock, not observation evidence): when a row for this
	// node first existed, and when it was last written to, for any reason.
	FirstSeenAt time.Time
	UpdatedAt   time.Time
}
