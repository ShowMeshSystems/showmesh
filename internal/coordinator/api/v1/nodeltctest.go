package v1

// NodeLTCTestResponse is the body of GET /nodes/{nodeId}/audio/ltc-test.
// NotAllowedReason is empty exactly when Allowed is true.
type NodeLTCTestResponse struct {
	ServerTime       string `json:"serverTime"`
	NodeID           string `json:"nodeId"`
	Allowed          bool   `json:"allowed"`
	NotAllowedReason string `json:"notAllowedReason"`
	TimeLimitSeconds int    `json:"timeLimitSeconds"`

	// TestRunning is null when the node has not said, or not recently.
	TestRunning *bool `json:"testRunning"`
}

// NodeLTCTestStartRequest is the body of POST
// /nodes/{nodeId}/audio/ltc-test/start. An absent field uses the audio settings.
type NodeLTCTestStartRequest struct {
	StartTimecode *string `json:"startTimecode,omitempty"`
	FrameRate     *string `json:"frameRate,omitempty"`
}

// NodeLTCTestCommandResponse is the body both timecode test commands return.
type NodeLTCTestCommandResponse struct {
	ServerTime string                   `json:"serverTime"`
	Command    NodeLTCTestCommandResult `json:"command"`
}

// NodeLTCTestCommandResult is what the node answered. StartTimecode, FrameRate
// and TimeLimitSeconds describe the test a start asked for, and are absent
// from a stop.
type NodeLTCTestCommandResult struct {
	CommandID           string  `json:"commandId"`
	Action              string  `json:"action"`
	NodeID              string  `json:"nodeId"`
	Outcome             string  `json:"outcome"`
	Reason              string  `json:"reason"`
	StartTimecode       string  `json:"startTimecode,omitempty"`
	FrameRate           string  `json:"frameRate,omitempty"`
	TimeLimitSeconds    int     `json:"timeLimitSeconds,omitempty"`
	DispatchedAt        string  `json:"dispatchedAt"`
	ResolvedAt          *string `json:"resolvedAt"`
	AttributionDegraded bool    `json:"attributionDegraded"`
}
