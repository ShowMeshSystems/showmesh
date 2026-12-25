package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

const trackLengthAction = "audio.media.probe"

func probeItem(index int, state, fault string, durationKnown bool) map[string]any {
	return map[string]any{"index": index, "state": state, "fault": fault, "durationKnown": durationKnown}
}

func probeResult(items ...map[string]any) mqttproto.ResultPayload {
	list := make([]any, 0, len(items))
	for _, it := range items {
		list = append(list, it)
	}
	observedAt := testNow
	return mqttproto.ResultPayload{
		Outcome: mqttproto.OutcomeConfirmed,
		Evidence: &mqttproto.ResultEvidence{
			Signal: "audio_session.readiness.state", Value: map[string]any{"items": list},
			ObservedAt: &observedAt, CollectedAt: testNow,
		},
		ReceivedAt: testNow, RespondedAt: testNow,
	}
}

func refusedProbeResult() mqttproto.ResultPayload {
	return mqttproto.ResultPayload{Outcome: mqttproto.OutcomeRefused, Reason: "Unknown command.", ReceivedAt: testNow, RespondedAt: testNow}
}

// trackLengthRig is a show of two tracks, uploaded for node-a as
// asset-1.mp3 and asset-2.mp3.
func trackLengthRig(t *testing.T, targets ...string) (*handlers, *store.Store, *fakeAudioPublisher, *config.NightSessionBackgroundAudio) {
	t.Helper()
	h, st, pub, _ := nightBackgroundAudioTestHandlers(t)
	putBackgroundAudioAsset(t, st, "halloween", "bg-1", "node-a", "asset-1")
	putBackgroundAudioAsset(t, st, "halloween", "bg-2", "node-a", "asset-2")
	ba := twoItemBackgroundAudioConfig("node-a", config.NightSessionBackgroundRepeatPlaylist, config.NightSessionBackgroundResumeRestart, config.NightSessionItemTransitionSequential)
	ba.Targets = targets
	return h, st, pub, ba
}

func trackLengthChecks(h *handlers, ba *config.NightSessionBackgroundAudio, source nightTrackLengthSource) map[string]nightReadinessCheck {
	out := map[string]nightReadinessCheck{}
	for _, c := range h.nightCheckBackgroundAudioReadiness(context.Background(), testNow, "halloween", ba, source) {
		if node, ok := strings.CutPrefix(c.name, nightTrackLengthCheckPrefix); ok {
			out[node] = c
		}
	}
	return out
}

func probesSent(pub *fakeAudioPublisher) []dispatchedAudioCommand {
	var out []dispatchedAudioCommand
	for _, d := range pub.dispatchedSnapshot() {
		if d.Action == trackLengthAction {
			out = append(out, d)
		}
	}
	return out
}

func TestNightReadinessTrackLength_Verdicts(t *testing.T) {
	known := probeItem(0, "ready", "", true)
	for name, tc := range map[string]struct {
		result  mqttproto.ResultPayload
		health  nightCheckState
		outcome string
		reason  string
	}{
		"all known": {probeResult(known, probeItem(1, "ready", "", true)), nightHealthHealthy(), "ready", ""},
		"length unknown to the reader": {probeResult(known, probeItem(1, "fault", "duration_unknown", false)), nightHealthDegraded(), "ready_with_warnings",
			"Node node-a cannot read the length of asset-2.mp3. Upload the file again as a 16-bit WAV."},
		"no tool that reads it": {probeResult(known, probeItem(1, "ready", "", false)), nightHealthDegraded(), "ready_with_warnings",
			"Node node-a cannot read the length of asset-2.mp3. Upload the file again as a 16-bit WAV."},
		"old agent": {refusedProbeResult(), nightCheckStateNotVerifiable, "ready",
			"Track lengths could not be checked, because node node-a is too old. Update ShowMesh on the node."},
		"file missing": {probeResult(known, probeItem(1, "fault", "missing", false)), nightCheckStateNotVerifiable, "ready",
			"Track lengths on node node-a could not all be checked, because its files are not in sync."},
		"no playable audio": {probeResult(known, probeItem(1, "fault", "undecodable", false)), nightHealthDegraded(), "ready_with_warnings",
			"Node node-a cannot play asset-2.mp3. Upload the file again as a 16-bit WAV."},
		"unsupported format": {probeResult(known, probeItem(1, "fault", "unsupported_format", false)), nightHealthDegraded(), "ready_with_warnings",
			"Node node-a cannot play asset-2.mp3. Upload the file again as a 16-bit WAV."},
		"no GStreamer": {probeResult(known, probeItem(1, "unknown", "", false)), nightCheckStateNotVerifiable, "ready",
			"Track lengths on node node-a could not be checked without GStreamer. Install GStreamer on the node."},
		"a track left out of the answer": {probeResult(known), nightCheckStateNotVerifiable, "ready",
			"Node node-a has not finished reading its tracks. Wait a minute, then run readiness again, and check the node if this repeats."},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, pub, ba := trackLengthRig(t)
			pub.result = tc.result
			check, ok := trackLengthChecks(h, ba, nightTrackLengthAsk)["node-a"]
			if !ok || check.health != tc.health {
				t.Fatalf("check = %+v (found %v), want %q", check, ok, tc.health)
			}
			if got := strings.Join(check.messages(), " "); got != tc.reason {
				t.Fatalf("reason = %q, want %q", got, tc.reason)
			}
			if got := nightOutcomeFromChecks([]nightReadinessCheck{check}); got != tc.outcome {
				t.Fatalf("outcome = %q, want %q", got, tc.outcome)
			}
		})
	}
}

func TestNightReadinessTrackLength_OneTrackAsksNothing(t *testing.T) {
	h, _, pub, ba := trackLengthRig(t)
	pub.result = probeResult(probeItem(0, "ready", "", false))
	ba.Items = ba.Items[:1]
	if checks := trackLengthChecks(h, ba, nightTrackLengthAsk); len(checks) != 0 || len(probesSent(pub)) != 0 {
		t.Fatalf("checks = %+v, probes = %+v, want neither for one track", checks, probesSent(pub))
	}
}

func TestNightReadinessTrackLength_TwoNodesOneBad(t *testing.T) {
	h, _, pub, ba := trackLengthRig(t, "node-a", "node-b")
	pub.resultsByNode = map[string]mqttproto.ResultPayload{
		"node-a": probeResult(probeItem(0, "ready", "", true), probeItem(1, "ready", "", true)),
		"node-b": probeResult(probeItem(0, "fault", "duration_unknown", false), probeItem(1, "ready", "", true)),
	}
	checks := trackLengthChecks(h, ba, nightTrackLengthAsk)
	if checks["node-a"].health != nightHealthHealthy() {
		t.Fatalf("node-a = %+v, want healthy", checks["node-a"])
	}
	b := checks["node-b"]
	if b.health != nightHealthDegraded() || len(b.reasons) != 1 || !containsAllSubstrings(b.reasons[0], "node-b", "asset-1.mp3") {
		t.Fatalf("node-b = %+v, want one warning naming node-b and asset-1.mp3", b)
	}
}

func TestNightReadinessTrackLength_AsksAboutTheRenditionTheNodeHolds(t *testing.T) {
	h, st, pub, ba := trackLengthRig(t)
	ctx := context.Background()
	if err := st.SetAudioRenditionRendering(ctx, "sha256:asset-2"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAudioRenditionReady(ctx, "sha256:asset-2", store.AudioRenditionReady{ContentHash: "sha256:rendered", SizeBytes: 999}); err != nil {
		t.Fatal(err)
	}
	pub.result = probeResult(probeItem(0, "ready", "", true), probeItem(1, "ready", "", false))
	check := trackLengthChecks(h, ba, nightTrackLengthAsk)["node-a"]

	sent := probesSent(pub)
	if len(sent) != 1 {
		t.Fatalf("probes = %+v, want one", sent)
	}
	second := sent[0].Params["items"].([]any)[1].(map[string]any)
	if second["contentHash"] != "sha256:rendered" || second["filename"] != "asset-2.wav" || second["sizeBytes"] != float64(999) {
		t.Fatalf("second item = %+v, want the rendition's own hash, name and size", second)
	}
	if !strings.Contains(strings.Join(check.reasons, " "), "asset-2.wav") {
		t.Fatalf("check = %+v, want it to name asset-2.wav", check)
	}
}

func TestNightReadinessTrackLength_NoAnswerIsNotAWarning(t *testing.T) {
	h, _, pub, ba := trackLengthRig(t)
	pub.awaitErr = errors.New("no response")
	check := trackLengthChecks(h, ba, nightTrackLengthAsk)["node-a"]
	if check.health != nightCheckStateNotVerifiable || !strings.Contains(check.reasons[0], "has not finished") {
		t.Fatalf("check = %+v, want not_verifiable saying the node has not finished", check)
	}
}

// A silent node costs one shared wait, does not hide the other node's answer,
// and its late answer is used by the next pass.
func TestNightReadinessTrackLength_LateAnswerIsKept(t *testing.T) {
	h, _, pub, ba := trackLengthRig(t, "node-a", "node-b")
	h.nightTrackLengths.wait = 50 * time.Millisecond
	release := make(chan struct{})
	pub.blockUntilByNode = map[string]<-chan struct{}{"node-b": release}
	pub.result = probeResult(probeItem(0, "ready", "", true), probeItem(1, "ready", "", false))

	first := trackLengthChecks(h, ba, nightTrackLengthAsk)
	if first["node-a"].health != nightHealthDegraded() || first["node-b"].health != nightCheckStateNotVerifiable {
		t.Fatalf("first pass = %+v, want node-a warned and node-b not checked", first)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.nightTrackLengths.mu.Lock()
		_, waiting := h.nightTrackLengths.asked["node-b"]
		h.nightTrackLengths.mu.Unlock()
		if !waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the late answer was never recorded")
		}
		time.Sleep(time.Millisecond)
	}
	before := len(probesSent(pub))
	second := trackLengthChecks(h, ba, nightTrackLengthAsk)
	if second["node-b"].health != nightHealthDegraded() {
		t.Fatalf("node-b = %+v, want the late answer used", second["node-b"])
	}
	for _, d := range probesSent(pub)[before:] {
		if d.NodeID == "node-b" {
			t.Fatalf("node-b was asked again instead of using its late answer")
		}
	}
}

// A repaired node must clear the warning, and a known length is not read again.
func TestNightReadinessTrackLength_AsksAgainOnlyForWhatWasNotKnown(t *testing.T) {
	h, _, pub, ba := trackLengthRig(t)
	pub.result = probeResult(probeItem(0, "ready", "", true), probeItem(1, "ready", "", false))
	if c := trackLengthChecks(h, ba, nightTrackLengthAsk)["node-a"]; c.health != nightHealthDegraded() {
		t.Fatalf("check = %+v, want a warning first", c)
	}
	pub.result = probeResult(probeItem(0, "ready", "", true))
	if c := trackLengthChecks(h, ba, nightTrackLengthAsk)["node-a"]; c.health != nightHealthHealthy() {
		t.Fatalf("check = %+v, want the repair to clear the warning", c)
	}
	sent := probesSent(pub)
	items := sent[len(sent)-1].Params["items"].([]any)
	if len(sent) != 2 || len(items) != 1 || items[0].(map[string]any)["filename"] != "asset-2.mp3" {
		t.Fatalf("probes = %+v, want the second to ask only about asset-2.mp3", sent)
	}
	trackLengthChecks(h, ba, nightTrackLengthAsk)
	if got := len(probesSent(pub)); got != 2 {
		t.Fatalf("probes = %d, want none once every length is known", got)
	}
}

// A late answer from before a repair must not be shown as if it were current.
func TestNightReadinessTrackLength_OldLateAnswerIsAskedAgain(t *testing.T) {
	bad := nightTrackFile{contentHash: "sha256:a", filename: "a.mp3"}
	good := nightTrackFile{contentHash: "sha256:b", filename: "b.mp3"}
	files := []nightTrackFile{bad, good}
	l := &nightTrackLengths{}
	id := l.commandFor(testNow, "node-a", files)
	l.record(testNow, "node-a", id, files, []nightTrackLengthVerdict{nightTrackLengthUnreadable, nightTrackLengthKnown})

	if ask := l.toAsk(testNow.Add(nightTrackLengthLateMaxAge), "node-a", files); len(ask) != 0 {
		t.Fatalf("asked %+v, want a recent late answer used", ask)
	}
	ask := l.toAsk(testNow.Add(nightTrackLengthLateMaxAge+time.Second), "node-a", files)
	if len(ask) != 1 || ask[0] != bad {
		t.Fatalf("asked %+v, want only the file whose length is not known", ask)
	}
}

func TestNightReadinessTrackLength_SilentNodeIsAskedUnderTheSameCommand(t *testing.T) {
	l := &nightTrackLengths{}
	files := []nightTrackFile{{contentHash: "sha256:a", filename: "a.mp3"}}
	first := l.commandFor(testNow, "node-a", files)
	if again := l.commandFor(testNow.Add(time.Minute), "node-a", files); again != first {
		t.Fatal("an unanswered question got a new command id, so the node would read its files twice")
	}
	if later := l.commandFor(testNow.Add(nightTrackLengthAskMaxAge+time.Second), "node-a", files); later == first {
		t.Fatal("an old question kept its command id")
	}
}

func trackLengthNightFixture(t *testing.T) (*API, *store.Store, string, func(time.Duration), *fakeObservationLister, *fakeAudioPublisher) {
	t.Helper()
	advance, now := mutableClock(testNow)
	svc, st, _ := newTestIdentityServiceWithStore(t, now)
	admin := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", "admin").ID)
	operator := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "operator-1", "operator").ID)
	deps, obs := nightControlTestDeps(svc, st)
	deps.FPP = nightWireFPPForReadiness(t)
	backend := nightTestAssetBackend(t)
	deps.AssetBackend = backend
	deps.Assets, deps.AssetManifests, deps.Commands = st, st, st
	pub := &fakeAudioPublisher{}
	deps.AudioPublisher = pub
	api := New(deps, Options{Clock: now, Logger: testLogger(), NightReadinessMaxAge: time.Minute})
	mustPutShow(t, api, admin, "halloween-2026", `{"name":"halloween-2026"}`)
	mustPutShowAction(t, api, admin, "lighting-fade-out", validShowActionFPPBody)
	mustCreateNightSessionFSEQAsset(t, st, backend, "halloween-2026", "resting-loop", "player-01")
	putBackgroundAudioAsset(t, st, "halloween-2026", "bg-1", "node-a", "asset-1")
	putBackgroundAudioAsset(t, st, "halloween-2026", "bg-2", "node-a", "asset-2")
	mustPutNightSession(t, api, admin, "halloween-main", strings.Replace(validNightSessionBody, `"endOfNightRepeat": true`,
		`"endOfNightRepeat": true, "backgroundAudio": {"items": [
			{"itemId": "track-1", "show": "halloween-2026", "sequence": "bg-1", "target": "node-a"},
			{"itemId": "track-2", "show": "halloween-2026", "sequence": "bg-2", "target": "node-a"}
		], "repeat": "playlist", "resume": "restart", "itemTransition": "sequential", "maxGainDb": -10}`, 1))
	mustActivateNightSession(t, api, admin, "halloween-main")
	return api, st, operator, advance, obs, pub
}

// Start night reruns an old readiness result. A node that would hang on the
// question must not be asked, and the warning it gave earlier must stay.
func TestStartNight_SlowNodeDoesNotDelayTrackLengthReadiness(t *testing.T) {
	api, _, token, advance, obs, pub := trackLengthNightFixture(t)
	pub.result = probeResult(probeItem(0, "ready", "", true), probeItem(1, "ready", "", false))
	runToPreshow(t, api, token, obs, testNow)
	sent := len(probesSent(pub))
	if sent != 1 {
		t.Fatalf("probes after run-readiness = %d, want 1", sent)
	}

	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	pub.mu.Lock()
	pub.blockUntilByNode = map[string]<-chan struct{}{"node-a:" + trackLengthAction: never}
	pub.mu.Unlock()
	advance(2 * time.Minute)
	setHealthyFPPReachable(obs, testNow.Add(2*time.Minute))

	start := time.Now()
	got := mustNightCommand(t, api, token, "start-night")
	if elapsed := time.Since(start); elapsed > nightTrackLengthWait/2 {
		t.Fatalf("start-night took %s with a slow node", elapsed)
	}
	if got.Command.Outcome != nightOutcomeApplied || got.Session.State != nightStateTransitionToShow {
		t.Fatalf("start-night = %+v in %q, want applied", got.Command, got.Session.State)
	}
	if n := len(probesSent(pub)); n != sent {
		t.Fatalf("start-night sent %d probes, want none", n-sent)
	}
	for _, c := range got.Session.Readiness.Checks {
		if c.Name == nightTrackLengthCheckPrefix+"node-a" {
			if c.State != "degraded" || !strings.Contains(c.Reason, "asset-2.mp3") || c.Label != "Background audio track length on node-a" {
				t.Fatalf("check = %+v, want the earlier warning kept", c)
			}
			return
		}
	}
	t.Fatalf("checks = %+v, want the track length check", got.Session.Readiness.Checks)
}
