//go:build cgo

package gstengine

import (
	"context"
	"errors"
	"strings"
	"testing"

	agentaudio "github.com/showmeshsystems/showmesh/internal/agent/audio"
)

func TestLTCNoChannelErrorMatchesOnlyAnUnconfiguredNode(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		engine *Engine
		want   bool
	}{
		{"no LTC channel configured", &Engine{availOK: true}, true},
		{"configured channel never built", &Engine{cfg: Config{LTCChannel: 3}}, false},
		{"unavailable engine", NewUnavailable("no probe evidence"), false},
	} {
		e := tc.engine
		startObs, startErr := e.StartLTC(ctx, agentaudio.LTCSpec{})
		stopObs, stopErr := e.StopLTC(ctx)
		for op, got := range map[string]struct {
			obs agentaudio.LTCObservation
			err error
		}{"StartLTC": {startObs, startErr}, "StopLTC": {stopObs, stopErr}} {
			if got.err == nil || errors.Is(got.err, agentaudio.ErrNoLTCOutput) != tc.want {
				t.Errorf("%s: %s error = %v, want matches ErrNoLTCOutput = %v", tc.name, op, got.err, tc.want)
			}
			if got.err != nil && strings.Contains(got.err.Error(), ltcNoChannelReason) != tc.want {
				t.Errorf("%s: %s error = %v, names a missing channel = %v", tc.name, op, got.err, !tc.want)
			}
			if got.obs.State != agentaudio.LTCUnsupported || got.obs.Reason != ltcNoChannelReason {
				t.Errorf("%s: %s observation = %+v, want unsupported with the no-channel reason", tc.name, op, got.obs)
			}
		}
	}
}
