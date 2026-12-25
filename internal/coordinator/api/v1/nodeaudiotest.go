package v1

// NodeAudioTestFile is one audio file a node holds now. Name is the uploaded
// file's own name; Filename, ContentHash and SizeBytes are what the node holds.
type NodeAudioTestFile struct {
	ContentHash string `json:"contentHash"`
	Name        string `json:"name"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"sizeBytes"`
}

// NodeAudioTestResponse is the body of GET /nodes/{nodeId}/audio/test.
// NotAllowedReason is empty exactly when Allowed is true.
type NodeAudioTestResponse struct {
	ServerTime       string `json:"serverTime"`
	NodeID           string `json:"nodeId"`
	SessionID        string `json:"sessionId"`
	Allowed          bool   `json:"allowed"`
	NotAllowedReason string `json:"notAllowedReason"`

	// FilesReportedAt is null when the node has never reported its files.
	FilesReportedAt *string             `json:"filesReportedAt"`
	FilesReason     string              `json:"filesReason"`
	Files           []NodeAudioTestFile `json:"files"`

	// The four StopUnconfirmed fields are absent unless a stop was sent and
	// the node has not shown since that the test is over. By is "operator" or
	// "automatic", and Reason is the text to show.
	StopUnconfirmed       bool    `json:"stopUnconfirmed,omitempty"`
	StopUnconfirmedSince  *string `json:"stopUnconfirmedSince,omitempty"`
	StopUnconfirmedBy     string  `json:"stopUnconfirmedBy,omitempty"`
	StopUnconfirmedReason string  `json:"stopUnconfirmedReason,omitempty"`
}

// NodeAudioTestPlayRequest is the body of POST /nodes/{nodeId}/audio/test/play.
type NodeAudioTestPlayRequest struct {
	ContentHash string `json:"contentHash"`
}
