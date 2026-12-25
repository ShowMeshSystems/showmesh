package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/heldcatalog"
	"github.com/showmeshsystems/showmesh/internal/agent/pipeline"
	"github.com/showmeshsystems/showmesh/internal/agent/receipt"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/multisync"
)

// stopRaceCmd is one command as the coordinator sends it to this node.
func stopRaceCmd(key, action string, params map[string]any) mqttproto.CmdPayload {
	return mqttproto.CmdPayload{
		CommandID: "cmd-" + strings.ReplaceAll(key, ":", "-"), IdempotencyKey: key, Action: action,
		Target: mqttproto.CmdTarget{Kind: "node", ID: testNodeID}, Params: params,
		Issuer:             mqttproto.CmdIssuer{PrincipalID: "principal-1", PrincipalName: "operator"},
		ConfirmationMethod: confirmationMethodEvidence,
	}
}

// deliver hands cmd to h the way the MQTT subscription does, in call order.
func deliver(t *testing.T, h *CommandHandler, clock *fakeClock, cmd mqttproto.CmdPayload) *fakePublisher {
	t.Helper()
	topic, payload := buildCmdMessage(t, clock, cmd)
	pub := newFakePublisher()
	clock.advance(time.Millisecond)
	h.receive(context.Background(), pub, topic, payload)
	return pub
}

func sessionState(r *startRaceRig, id pkgaudio.SessionID) pkgaudio.State {
	for _, snap := range r.mgr.Snapshot(context.Background()) {
		if snap.ID == id {
			return snap.State
		}
	}
	return ""
}

// heldFile is an asset a node is part way through checking.
type heldFile struct {
	path, real string
	content    []byte
	pipe       *os.File
}

// holdFile replaces name with a pipe, so checking it blocks until release.
func holdFile(t *testing.T, dir, name string) *heldFile {
	t.Helper()
	f := &heldFile{path: filepath.Join(dir, name), real: filepath.Join(dir, name+".real")}
	var err error
	if f.content, err = os.ReadFile(f.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.path, f.real); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(f.path, 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// waitChecking returns once the node is reading the file.
func (f *heldFile) waitChecking(t *testing.T) {
	t.Helper()
	pipe, err := os.OpenFile(f.path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.pipe = pipe
}

func (f *heldFile) release(t *testing.T) {
	t.Helper()
	if err := os.Rename(f.real, f.path); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pipe.Write(f.content); err != nil {
		t.Fatal(err)
	}
	_ = f.pipe.Close()
}

func audioRaceHandler(r *startRaceRig) *CommandHandler {
	return newCommandHandler(testNodeID, r.op.assetDir, "", nil, nil, nil, r.mgr, nil, nil, r.op.catalogStore, nil, nil, nil, r.clock.now, discardLogger())
}

func cueStartCmd(t *testing.T, activationID, cueID string) mqttproto.CmdPayload {
	return stopRaceCmd(activationID, "cue.activate",
		activationParams(t, testActivation(activationID, cueID, 1, "halloween-2026", 3, "rev-a", 0)))
}

func nodeSilenceCmd(key string) mqttproto.CmdPayload {
	return stopRaceCmd(key, string(pkgaudio.OperationNodeSilence), map[string]any{})
}

// deliverSilence sends a node silence and returns once the node has recorded it.
func deliverSilence(t *testing.T, h *CommandHandler, r *startRaceRig) *fakePublisher {
	t.Helper()
	before := receipt.With(context.Background(), r.clock.now())
	stop := deliver(t, h, r.clock, nodeSilenceCmd("stop"))
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, stopped := r.mgr.StoppedSinceReceived(before, cueActivationAudioSessionID); stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the node never recorded the silence")
		}
		time.Sleep(time.Millisecond)
	}
	return stop
}

// startBed plays a background bed through the node's own commands.
func startBed(t *testing.T, h *CommandHandler, r *startRaceRig, asset pkgaudio.MediaRef, step string, revision int) {
	t.Helper()
	params := mediaRefParams(asset)
	params["sourceRole"] = "background"
	wantConfirmed(t, deliver(t, h, r.clock, audioSessionCmd(string(pkgaudio.OperationSessionApply), "bed", "apply-"+step, revision, params)))
	wantConfirmed(t, deliver(t, h, r.clock, audioSessionCmd(string(pkgaudio.OperationSessionStart), "bed", "start-"+step, revision+1, nil)))
}

func TestStoppedCueStartLeavesABedStartedAfterTheStopPlaying(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h := audioRaceHandler(r)
	asset := writeTestAudioAsset(t, r.op.assetDir, "bed.wav", "bed", []byte("aaaaaaaa"))
	file := holdFile(t, r.op.assetDir, "song-a.wav")
	start := deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a"))
	file.waitChecking(t)
	waitForPublish(t, deliver(t, h, r.clock, nodeSilenceCmd("stop")), 1)
	startBed(t, h, r, asset, "after", 1)
	file.release(t)
	waitForPublish(t, start, 1)
	wantStoppedReason(t, start)
	if got := sessionState(r, "bed"); got != pkgaudio.StatePlaying {
		t.Fatalf("the bed started after the stop is %q, want playing", got)
	}
}

func TestStoppedMultiSyncStartLeavesABedStartedAfterTheStopPlaying(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h := audioRaceHandler(r)
	asset := writeTestAudioAsset(t, r.op.assetDir, "bed.wav", "bed", []byte("aaaaaaaa"))
	receivedAt := r.clock.now()
	waitForPublish(t, deliver(t, h, r.clock, nodeSilenceCmd("stop")), 1)
	startBed(t, h, r, asset, "after", 1)
	r.trigger.HandleSequencePacketAt(context.Background(), multisync.SyncPacket{
		Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence, Filename: "a.fseq",
	}, receivedAt)
	if got := sessionState(r, "bed"); got != pkgaudio.StatePlaying {
		t.Fatalf("the bed started after the stop is %q, want playing", got)
	}
}

func TestNextSongPlaysAfterNodeSilenceDuringASong(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h := audioRaceHandler(r)
	wantConfirmed(t, deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a")))
	wantConfirmed(t, deliver(t, h, r.clock, nodeSilenceCmd("stop")))
	if got := sessionState(r, cueActivationAudioSessionID); got != pkgaudio.StateStopped {
		t.Fatalf("the song is %q after the silence, want stopped", got)
	}
	next := testActivation("act-b", "cue-b", 1, "halloween-2026", 3, "rev-a", 0)
	next.EvidenceAt = next.EvidenceAt.Add(time.Minute)
	wantConfirmed(t, deliver(t, h, r.clock, stopRaceCmd("act-b", "cue.activate", activationParams(t, next))))
	if got := sessionState(r, cueActivationAudioSessionID); got != pkgaudio.StatePlaying {
		t.Fatalf("the next song is %q, want playing", got)
	}
}

func TestNodeSilenceBeatsACueStartInsideTheEngineLoad(t *testing.T) {
	r := newStartRaceRig(t)
	h := audioRaceHandler(r)
	start := deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a"))
	waitDone(t, r.engine.loadStarted, "the cue's load")
	stop := deliverSilence(t, h, r)
	close(r.engine.release)
	waitForPublish(t, stop, 1)
	waitForPublish(t, start, 1)
	wantStoppedReason(t, start)
	if _, starts := r.engine.counts(); starts != 0 {
		t.Fatalf("the engine was started %d time(s) after the stop was received, want 0", starts)
	}
	if got := sessionState(r, cueActivationAudioSessionID); got == pkgaudio.StatePlaying {
		t.Fatalf("the cue's audio is %q after the stop, want it silent", got)
	}
}

// The start loads the song itself here, so only its check after the load can
// see the stop.
func TestNodeSilenceBeatsAStartThatIsLoadingItsOwnFile(t *testing.T) {
	r := newStartRaceRig(t)
	h := audioRaceHandler(r)
	asset := writeTestAudioAsset(t, r.op.assetDir, "own.wav", "own", []byte("aaaaaaaa"))
	wantConfirmed(t, deliver(t, h, r.clock, audioSessionCmd(string(pkgaudio.OperationSessionApply), "bed", "apply", 1, mediaRefParams(asset))))
	start := deliver(t, h, r.clock, audioSessionCmd(string(pkgaudio.OperationSessionStart), "bed", "start", 2, nil))
	waitDone(t, r.engine.loadStarted, "the load")
	stop := deliverSilence(t, h, r)
	close(r.engine.release)
	waitForPublish(t, stop, 1)
	waitForPublish(t, start, 1)
	if _, starts := r.engine.counts(); starts != 0 {
		t.Fatalf("the engine was started %d time(s) after the stop was received, want 0", starts)
	}
}

func TestNodeSilenceBeatsACueStartStillLoading(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h := audioRaceHandler(r)
	file := holdFile(t, r.op.assetDir, "song-a.wav")
	start := deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a"))
	file.waitChecking(t)
	waitForPublish(t, deliver(t, h, r.clock, nodeSilenceCmd("stop")), 1)
	file.release(t)
	waitForPublish(t, start, 1)
	wantStoppedReason(t, start)
	if got := sessionState(r, cueActivationAudioSessionID); got == pkgaudio.StatePlaying {
		t.Fatalf("the cue's audio is %q after the stop, want it silent", got)
	}
}

func TestNodeSilenceBeatsAMultiSyncStartStillWaiting(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h := audioRaceHandler(r)
	entry, ok := r.trigger.lookup("a.fseq", r.op.catalogStore)
	if !ok {
		t.Fatal("a.fseq starts no cue")
	}
	releaseStart, _ := cueStartsInFlight.claim(context.Background(), cueActivationAudioSessionID, r.trigger.targetIdentity(entry), false)
	receivedAt := r.clock.now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.trigger.HandleSequencePacketAt(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence, Filename: "a.fseq",
		}, receivedAt)
	}()
	time.Sleep(200 * time.Millisecond)
	waitForPublish(t, deliver(t, h, r.clock, nodeSilenceCmd("stop")), 1)
	releaseStart()
	waitDone(t, done, "the START")
	if loads, _ := r.engine.counts(); loads != 0 {
		t.Fatalf("the stopped START loaded its song %d time(s), want 0", loads)
	}
	if got := sessionState(r, cueActivationAudioSessionID); got == pkgaudio.StatePlaying {
		t.Fatalf("the cue's audio is %q after the stop, want it silent", got)
	}

	// The refused START released its claim, and the next START plays.
	r.clock.advance(time.Millisecond)
	r.trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
		Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence, Filename: "a.fseq",
	})
	if got := sessionState(r, cueActivationAudioSessionID); got != pkgaudio.StatePlaying {
		t.Fatalf("the cue's audio is %q after a START received after the stop, want playing", got)
	}
}

func TestNodeSilenceKeepsAWaitingCueStartFromLoadingItsSong(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h := audioRaceHandler(r)
	startBed(t, h, r, writeTestAudioAsset(t, r.op.assetDir, "bed.wav", "bed", []byte("aaaaaaaa")), "before", 1)
	entry, ok := r.trigger.lookup("a.fseq", r.op.catalogStore)
	if !ok {
		t.Fatal("a.fseq starts no cue")
	}
	releaseStart, _ := cueStartsInFlight.claim(context.Background(), cueActivationAudioSessionID, r.trigger.targetIdentity(entry), false)
	start := deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a"))
	// The start cuts the bed after its first check for a stop, then waits.
	for deadline := time.Now().Add(10 * time.Second); sessionState(r, "bed") != pkgaudio.StatePaused; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the cue start never cut the bed")
		}
	}
	before, _ := r.engine.counts()
	waitForPublish(t, deliver(t, h, r.clock, nodeSilenceCmd("stop")), 1)
	releaseStart()
	waitForPublish(t, start, 1)
	wantStoppedReason(t, start)
	if after, _ := r.engine.counts(); after != before {
		t.Fatalf("the stopped cue start loaded its song %d time(s), want 0", after-before)
	}
	if identity, loaded := r.mgr.LoadedMediaIdentity(cueActivationAudioSessionID); loaded {
		t.Fatalf("the show session still holds %q after the stop, want nothing loaded", identity)
	}
}

// startResult decodes the node's published answer to a cue start.
func startResult(t *testing.T, pub *fakePublisher) mqttproto.ResultPayload {
	t.Helper()
	env, err := mqttproto.DecodeEnvelope(pub.snapshot()[0].payload)
	if err != nil {
		t.Fatal(err)
	}
	res, err := mqttproto.DecodeResultPayload(env)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func wantStoppedReason(t *testing.T, pub *fakePublisher) {
	t.Helper()
	res := startResult(t, pub)
	if res.Outcome == mqttproto.OutcomeConfirmed || res.Evidence == nil {
		t.Fatalf("the stopped start answered %+v, want it not confirmed", res)
	}
	value, _ := res.Evidence.Value.(map[string]any)
	reasons, _ := value["reasons"].([]any)
	if len(reasons) != 1 || reasons[0] != receipt.StoppedReason {
		t.Fatalf("reasons = %v, want only %q", reasons, receipt.StoppedReason)
	}
}

func wantConfirmed(t *testing.T, pub *fakePublisher) {
	t.Helper()
	waitForPublish(t, pub, 1)
	if res := startResult(t, pub); res.Outcome != mqttproto.OutcomeConfirmed {
		t.Fatalf("answered %+v, want confirmed", res)
	}
}

func TestCueStartReceivedAfterNodeSilencePlays(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h := audioRaceHandler(r)
	waitForPublish(t, deliver(t, h, r.clock, nodeSilenceCmd("stop")), 1)
	wantConfirmed(t, deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a")))
	if got := sessionState(r, cueActivationAudioSessionID); got != pkgaudio.StatePlaying {
		t.Fatalf("the cue's audio is %q, want playing", got)
	}
}

func TestOrdinaryStopDoesNotBlockAnEarlierCueStart(t *testing.T) {
	for _, session := range []string{string(cueActivationAudioSessionID), "another-session"} {
		t.Run(session, func(t *testing.T) {
			r := newStartRaceRig(t)
			close(r.engine.release)
			h := audioRaceHandler(r)
			asset := writeTestAudioAsset(t, r.op.assetDir, "earlier.wav", "earlier", []byte("aaaaaaaa"))
			wantConfirmed(t, deliver(t, h, r.clock,
				audioSessionCmd(string(pkgaudio.OperationSessionApply), session, "apply", 1, mediaRefParams(asset))))
			file := holdFile(t, r.op.assetDir, "song-a.wav")
			start := deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a"))
			file.waitChecking(t)
			wantConfirmed(t, deliver(t, h, r.clock,
				audioSessionCmd(string(pkgaudio.OperationSessionStop), session, "stop", 2, nil)))
			file.release(t)
			wantConfirmed(t, start)
			if got := sessionState(r, cueActivationAudioSessionID); got != pkgaudio.StatePlaying {
				t.Fatalf("the cue's audio is %q, want playing", got)
			}
		})
	}
}

// newSurfaceRace has a node drawing old.fseq on surface-1, and cue-2 whose
// sequence is new.fseq. Each configure runs before any frame writer starts.
func newSurfaceRace(t *testing.T, configure ...func(*renderOperations, string)) (*CommandHandler, *renderOperations, *fakeClock, string) {
	t.Helper()
	dir := t.TempDir()
	clock := &fakeClock{t: time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)}
	renderOps := newTestRenderOperations(newRenderTestSupervisor(t, clock), pipeline.NewAssignmentStore(dir), dir, clock)
	for _, apply := range configure {
		apply(renderOps, dir)
	}
	setupActivatedSurface(t, renderOps, dir, "old.fseq", clock)
	hash, err := hashFile(writeSynthFSEQ(t, dir, "new.fseq", cueActivationRenderChannelCount, 10, 25))
	if err != nil {
		t.Fatal(err)
	}
	catalogStore := heldcatalog.NewFileStore(dir)
	saveHeld(t, catalogStore, "halloween-2026", 3, "rev-a", []cuecatalog.Entry{{
		CueID: "cue-2", CueRevision: 1,
		Outputs: cuecatalog.Outputs{Render: &cuecatalog.RenderOutput{Sequence: "seq-new", Filename: "new.fseq", AssetHashes: []string{hash}}},
	}})
	h := newCommandHandler(testNodeID, dir, "", nil, renderOps, nil, nil, nil, nil, catalogStore, nil, nil, nil, clock.now, discardLogger())
	return h, renderOps, clock, dir
}

func blackoutCmd(key, surfaceID string) mqttproto.CmdPayload {
	return stopRaceCmd(key, "render.surface.blackout", map[string]any{"surfaceId": surfaceID})
}

func savedBlack(t *testing.T, dir, surfaceID string) bool {
	t.Helper()
	held, err := pipeline.NewHoldBlackStore(dir).Load()
	if err != nil {
		t.Fatal(err)
	}
	return held[surfaceID]
}

func TestSurfaceBlackoutBeatsACueStartStillLoading(t *testing.T) {
	h, renderOps, clock, dir := newSurfaceRace(t)
	file := holdFile(t, dir, "new.fseq")
	start := deliver(t, h, clock, cueStartCmd(t, "act-2", "cue-2"))
	file.waitChecking(t)
	waitForPublish(t, deliver(t, h, clock, blackoutCmd("rendersurfaceblackout:stop", "surface-1")), 1)
	file.release(t)
	waitForPublish(t, start, 1)

	if !renderOps.isHeldBlack("surface-1") || !savedBlack(t, dir, "surface-1") {
		t.Fatal("the cue's start cleared the blackout, want the surface still black")
	}
	wantStoppedReason(t, start)
}

// The blackout lands while the start is writing that the surface is lit, after
// the start's first check. Only the check after that write can see it.
func TestSurfaceBlackoutBeatsACueStartAtItsLastStep(t *testing.T) {
	h, renderOps, clock, dir := newSurfaceRace(t)
	waitForPublish(t, deliver(t, h, clock, blackoutCmd("earlier", "surface-1")), 1)
	startCtx := receipt.With(context.Background(), clock.now().Add(time.Millisecond))
	stopCtx := receipt.With(context.Background(), clock.now().Add(2*time.Millisecond))

	saved := holdFile(t, filepath.Join(dir, ".render-state"), "held-black.json")
	stopped := make(chan bool, 1)
	go func() {
		got, err := renderOps.lightForStart(startCtx, "surface-1")
		if err != nil {
			t.Errorf("lightForStart: %v", err)
		}
		stopped <- got
	}()
	saved.waitChecking(t)
	renderOps.blackOutReceived(stopCtx, "surface-1")
	saved.release(t)

	if !<-stopped {
		t.Fatal("lightForStart did not report the blackout")
	}
	if !renderOps.isHeldBlack("surface-1") || !savedBlack(t, dir, "surface-1") {
		t.Fatal("the surface was lit after the blackout")
	}
}

func TestBlackoutKeepsAnEarlierSurfaceApplyBlackAndTheNextOneLightsIt(t *testing.T) {
	h, renderOps, clock, dir := newSurfaceRace(t)
	hash, err := hashFile(filepath.Join(dir, "new.fseq"))
	if err != nil {
		t.Fatal(err)
	}
	apply := func(key string) mqttproto.CmdPayload {
		return stopRaceCmd(key, "render.surface.apply",
			fseqApplyParams("surface-1", "new.fseq", hash, 1, cueActivationRenderChannelCount, 2, 2, "rgb", 40))
	}
	file := holdFile(t, dir, "new.fseq")
	first := deliver(t, h, clock, apply("apply-1"))
	file.waitChecking(t)
	waitForPublish(t, deliver(t, h, clock, blackoutCmd("stop", "surface-1")), 1)
	file.release(t)
	waitForPublish(t, first, 1)
	if !renderOps.isHeldBlack("surface-1") || !savedBlack(t, dir, "surface-1") {
		t.Fatal("an apply received before the blackout lit the surface")
	}

	waitForPublish(t, deliver(t, h, clock, apply("apply-2")), 1)
	if renderOps.isHeldBlack("surface-1") || savedBlack(t, dir, "surface-1") {
		t.Fatal("the surface is still black after an apply received after the blackout")
	}
}

// A cue loop blackout for a refused cue is followed by the next cue's start.
func TestCueStartReceivedAfterABlackoutLightsTheSurface(t *testing.T) {
	for _, key := range []string{"rendersurfaceblackout:stop", "cueact-blackout-refused"} {
		t.Run(key, func(t *testing.T) {
			h, renderOps, clock, dir := newSurfaceRace(t)
			waitForPublish(t, deliver(t, h, clock, blackoutCmd(key, "surface-1")), 1)
			wantConfirmed(t, deliver(t, h, clock, cueStartCmd(t, "act-2", "cue-2")))
			if renderOps.isHeldBlack("surface-1") || savedBlack(t, dir, "surface-1") {
				t.Fatal("the surface is still black after a start received after the blackout")
			}
		})
	}
}

func TestBlackoutOfAnotherSurfaceDoesNotBlockAnEarlierCueStart(t *testing.T) {
	h, renderOps, clock, dir := newSurfaceRace(t)
	file := holdFile(t, dir, "new.fseq")
	start := deliver(t, h, clock, cueStartCmd(t, "act-2", "cue-2"))
	file.waitChecking(t)
	waitForPublish(t, deliver(t, h, clock, blackoutCmd("stop", "surface-2")), 1)
	file.release(t)
	wantConfirmed(t, start)
	if renderOps.isHeldBlack("surface-1") || !renderOps.isHeldBlack("surface-2") {
		t.Fatal("want surface-1 lit and surface-2 black")
	}
}
