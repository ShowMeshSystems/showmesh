package coordinator

import (
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// audioReportSink stores each node audio report, then calls onReport.
type audioReportSink struct {
	inventory.AudioSink
	onReport func(nodeID string)
}

func (s audioReportSink) Put(nodeID string, payload mqttproto.AudioPayload, receivedAt time.Time) {
	s.AudioSink.Put(nodeID, payload, receivedAt)
	s.onReport(nodeID)
}
