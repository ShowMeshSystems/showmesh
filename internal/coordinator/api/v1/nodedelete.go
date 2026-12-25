package v1

// Wire types for GET /nodes/{nodeId}/declaration/delete-preview and
// GET /config/audio.node/{id}/delete-preview.

// Outcomes of a [NodeDeleteObject].
const (
	NodeDeleteOutcomeDeleted = "deleted"
	NodeDeleteOutcomeChanged = "changed"
	NodeDeleteOutcomeKept    = "kept"
)

// NodeDeleteObject is one object the delete touches. Loses and After are
// sentences an operator reads: what it loses, and what it does afterward.
type NodeDeleteObject struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Show is the id of the show the object belongs to, empty for none.
	Show    string   `json:"show"`
	Outcome string   `json:"outcome"`
	Loses   []string `json:"loses"`
	After   []string `json:"after"`
}

// NodeDeleteShow is a show the delete leaves with no audio node set, or
// with no node to play on.
type NodeDeleteShow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary"`
}

// NodeDeletePreviewResponse is exactly what the matching delete would do.
// BlockedReason is empty when the delete would be accepted now.
type NodeDeletePreviewResponse struct {
	ServerTime            string             `json:"serverTime"`
	NodeID                string             `json:"nodeId"`
	Fingerprint           string             `json:"fingerprint"`
	Summary               string             `json:"summary"`
	BlockedReason         string             `json:"blockedReason"`
	Objects               []NodeDeleteObject `json:"objects"`
	ShowsWithoutAudioNode []NodeDeleteShow   `json:"showsWithoutAudioNode"`
}

// AudioNodeDeleteRequest is the required body of
// DELETE /api/v1/config/audio.node/{id}. See [DeleteNodeDeclarationRequest].
type AudioNodeDeleteRequest struct {
	Confirm            bool   `json:"confirm"`
	PreviewFingerprint string `json:"previewFingerprint,omitempty"`
}
