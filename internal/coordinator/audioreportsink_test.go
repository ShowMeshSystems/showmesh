package coordinator

import (
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/nodeaudio"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

func TestAudioReportSinkStoresTheReportBeforeItIsRead(t *testing.T) {
	store := nodeaudio.NewStore()
	seen := 0
	sink := audioReportSink{AudioSink: store, onReport: func(nodeID string) {
		seen = len(store.NodeAudioObservations(nodeID))
	}}
	sink.Put("node-a", mqttproto.AudioPayload{HardwareEnumerated: true}, time.Now())
	if seen == 0 {
		t.Error("onReport ran without the report it was called for")
	}
}
