package v1

// CompanionStatusReportRequest is the body of POST /companion-status.
// Every member except schemaVersion, companionId and name may be absent.
type CompanionStatusReportRequest struct {
	SchemaVersion int                             `json:"schemaVersion"`
	CompanionID   string                          `json:"companionId"`
	Name          string                          `json:"name"`
	Version       string                          `json:"version"`
	Capabilities  []CompanionCapability           `json:"capabilities"`
	Arming        *CompanionArmingReportRequest   `json:"arming"`
	Resolume      *CompanionResolumeReportRequest `json:"resolumeSupervision"`
	Timecode      *CompanionTimecodeReportRequest `json:"timecode"`
}

// CompanionArmingReportRequest says whether the companion is armed and why.
type CompanionArmingReportRequest struct {
	Armed  *bool  `json:"armed"`
	Reason string `json:"reason"`
}

// CompanionResolumeReportRequest is the companion's process supervision.
type CompanionResolumeReportRequest struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// CompanionTimecodeReportRequest is the timecode arriving at the
// companion's computer.
type CompanionTimecodeReportRequest struct {
	State             string  `json:"state"`
	Reason            string  `json:"reason"`
	DetectedFrameRate *string `json:"detectedFrameRate"`
	LastFrameAgeMs    *int64  `json:"lastFrameAgeMs"`
}

// CompanionCapability is one thing a companion says it can do.
type CompanionCapability struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

// CompanionShowTimecode is the show's configured timecode rate. FrameRate
// is null unless State is "set".
type CompanionShowTimecode struct {
	State     string  `json:"state"`
	FrameRate *string `json:"frameRate"`
}

// CompanionStatusReportResponse answers POST /companion-status.
type CompanionStatusReportResponse struct {
	ServerTime               string                `json:"serverTime"`
	ReportIntervalSeconds    int                   `json:"reportIntervalSeconds"`
	NotReportingAfterSeconds int                   `json:"notReportingAfterSeconds"`
	ShowTimecode             CompanionShowTimecode `json:"showTimecode"`
}

// CompanionArming is the reported arming: armed, disarmed or unknown.
type CompanionArming struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// CompanionResolumeSupervision is what the companion reports about the
// Resolume process. ReportedState is the companion's own word.
type CompanionResolumeSupervision struct {
	State         string `json:"state"`
	ReportedState string `json:"reportedState"`
	Reason        string `json:"reason"`
}

// CompanionTimecode is the timecode at the companion's computer when it
// sent the report.
type CompanionTimecode struct {
	State             string  `json:"state"`
	ReportedState     string  `json:"reportedState"`
	Reason            string  `json:"reason"`
	DetectedFrameRate *string `json:"detectedFrameRate"`
	LastFrameAgeMs    *int64  `json:"lastFrameAgeMs"`
}

// CompanionFacts is everything one report said.
type CompanionFacts struct {
	Version      string                       `json:"version"`
	Capabilities []CompanionCapability        `json:"capabilities"`
	Arming       CompanionArming              `json:"arming"`
	Resolume     CompanionResolumeSupervision `json:"resolumeSupervision"`
	Timecode     CompanionTimecode            `json:"timecode"`
}

// CompanionRateComparison compares the detected rate with the show's.
type CompanionRateComparison struct {
	Result  string `json:"result"`
	Message string `json:"message"`
}

// CompanionStatus is one companion under one account. Current is null when
// Reporting is false, and LastKnown is null when it is true.
type CompanionStatus struct {
	CompanionID    string                  `json:"companionId"`
	Name           string                  `json:"name"`
	PrincipalID    string                  `json:"principalId"`
	PrincipalName  string                  `json:"principalName"`
	Reporting      bool                    `json:"reporting"`
	LastReportAt   string                  `json:"lastReportAt"`
	Message        string                  `json:"message"`
	NameConflict   *string                 `json:"nameConflict"`
	RateComparison CompanionRateComparison `json:"rateComparison"`
	Current        *CompanionFacts         `json:"current"`
	LastKnown      *CompanionFacts         `json:"lastKnown"`
}

// CompanionStatusListResponse answers GET /companion-status.
type CompanionStatusListResponse struct {
	ServerTime               string                `json:"serverTime"`
	ReportIntervalSeconds    int                   `json:"reportIntervalSeconds"`
	NotReportingAfterSeconds int                   `json:"notReportingAfterSeconds"`
	ShowTimecode             CompanionShowTimecode `json:"showTimecode"`
	Companions               []CompanionStatus     `json:"companions"`
}

// CompanionStatusChangedEvent is the payload of "companionStatus.changed":
// the complete list, replacing the one a client holds.
type CompanionStatusChangedEvent struct {
	Seq          uint64                `json:"seq"`
	ServerTime   string                `json:"serverTime"`
	ShowTimecode CompanionShowTimecode `json:"showTimecode"`
	Companions   []CompanionStatus     `json:"companions"`
}
