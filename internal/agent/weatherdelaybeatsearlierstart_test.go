package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	"github.com/showmeshsystems/showmesh/internal/agent/heldcatalog"
	"github.com/showmeshsystems/showmesh/internal/agent/receipt"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/multisync"
	"github.com/showmeshsystems/showmesh/pkg/weatherdelay"
)

const wantWeatherReason = "A weather delay started before this node started the cue. Start the cue again after the delay if it is still wanted."

// weatherRaceHandler is audioRaceHandler on a node that holds a delay alert.
func weatherRaceHandler(t *testing.T, r *startRaceRig) (*CommandHandler, *WeatherDelayHolder) {
	t.Helper()
	t.Cleanup(weatherDelayBackground.Wait)
	holder := newAlertHolder(t, r.op.assetDir)
	r.op.weatherDelay = holder
	r.trigger.SetSources(r.op.catalogStore, r.mgr, r.op.assetDir, multisync.NewTimeline(r.clock.now, multisync.Config{}), holder)
	h := newCommandHandler(testNodeID, r.op.assetDir, "", nil, nil, nil, r.mgr, nil, nil, r.op.catalogStore, nil, nil, holder, r.clock.now, discardLogger())
	return h, holder
}

func newAlertHolder(t *testing.T, dir string) *WeatherDelayHolder {
	t.Helper()
	hash := writeAssetFixture(t, dir, "alert.wav", []byte("alert audio content"))
	holder := NewWeatherDelayHolder(dir, discardLogger())
	if err := holder.SetPlanLocal(weatherDelayTestPlan(weatherdelay.KindDelay, "alert-asset", hash, "alert.wav", 3)); err != nil {
		t.Fatal(err)
	}
	return holder
}

func delayStartCmd(key string) mqttproto.CmdPayload {
	return stopRaceCmd(key, "weatherdelay.start", map[string]any{"kind": weatherdelay.KindDelay})
}

func delayResumeCmd(key string) mqttproto.CmdPayload {
	return stopRaceCmd(key, "weatherdelay.resume", map[string]any{})
}

// startDelay starts a delay and returns once everything else is silenced.
func startDelay(t *testing.T, h *CommandHandler, clock *fakeClock) {
	t.Helper()
	wantConfirmed(t, deliver(t, h, clock, delayStartCmd("delay")))
	weatherDelayBackground.Wait()
}

func wantOnlyTheAlertPlaying(t *testing.T, mgr *audio.Manager) {
	t.Helper()
	alert := false
	for _, snap := range mgr.Snapshot(context.Background()) {
		if snap.State != pkgaudio.StatePlaying {
			continue
		}
		if snap.ID != weatherDelayAlertSessionID {
			t.Errorf("session %s plays over the weather alert", snap.ID)
		}
		alert = alert || snap.ID == weatherDelayAlertSessionID
	}
	if !alert {
		t.Error("the weather alert is not playing")
	}
}

func wantWeatherRefusal(t *testing.T, pub *fakePublisher) {
	t.Helper()
	res := startResult(t, pub)
	if res.Outcome == mqttproto.OutcomeConfirmed || res.Evidence == nil {
		t.Fatalf("the refused start answered %+v, want it not confirmed", res)
	}
	value, _ := res.Evidence.Value.(map[string]any)
	reasons, _ := value["reasons"].([]any)
	if len(reasons) != 1 || reasons[0] != wantWeatherReason {
		t.Fatalf("reasons = %v, want only %q", reasons, wantWeatherReason)
	}
}

func TestWeatherDelayBeatsACueStartStillLoading(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h, _ := weatherRaceHandler(t, r)
	file := holdFile(t, r.op.assetDir, "song-a.wav")
	start := deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a"))
	file.waitChecking(t)
	startDelay(t, h, r.clock)
	file.release(t)
	waitForPublish(t, start, 1)
	wantOnlyTheAlertPlaying(t, r.mgr)
	wantWeatherRefusal(t, start)
}

func TestWeatherDelayBeatsACueStartInsideTheEngineLoad(t *testing.T) {
	r := newStartRaceRig(t)
	h, _ := weatherRaceHandler(t, r)
	start := deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a"))
	waitDone(t, r.engine.loadStarted, "the cue's load")
	delay := deliver(t, h, r.clock, delayStartCmd("delay"))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, starts := r.engine.counts(); starts == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the alert did not start while the cue was loading")
		}
	}
	close(r.engine.release)
	waitForPublish(t, start, 1)
	wantConfirmed(t, delay)
	weatherDelayBackground.Wait()
	wantOnlyTheAlertPlaying(t, r.mgr)
	wantWeatherRefusal(t, start)
	if _, starts := r.engine.counts(); starts != 1 {
		t.Fatalf("the engine was started %d time(s), want 1, the alert's", starts)
	}
}

func TestWeatherDelayBeatsAMultiSyncStartStillWaiting(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h, _ := weatherRaceHandler(t, r)
	entry, ok := r.trigger.lookup("a.fseq", r.op.catalogStore)
	if !ok {
		t.Fatal("a.fseq starts no cue")
	}
	start := multisync.SyncPacket{Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence, Filename: "a.fseq"}
	releaseStart, _ := cueStartsInFlight.claim(context.Background(), cueActivationAudioSessionID, r.trigger.targetIdentity(entry), false)
	receivedAt := r.clock.now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.trigger.HandleSequencePacketAt(context.Background(), start, receivedAt)
	}()
	time.Sleep(200 * time.Millisecond)
	startDelay(t, h, r.clock)
	releaseStart()
	waitDone(t, done, "the START")
	wantOnlyTheAlertPlaying(t, r.mgr)

	r.clock.advance(time.Millisecond)
	r.trigger.HandleSequencePacket(context.Background(), start)
	wantOnlyTheAlertPlaying(t, r.mgr)

	wantConfirmed(t, deliver(t, h, r.clock, delayResumeCmd("resume")))
	r.clock.advance(time.Millisecond)
	r.trigger.HandleSequencePacket(context.Background(), start)
	if got := sessionState(r, cueActivationAudioSessionID); got != pkgaudio.StatePlaying {
		t.Fatalf("the cue's audio is %q after a START received after the delay, want playing", got)
	}
}

func TestWeatherDelayBeatsAFallbackCueStartStillLoading(t *testing.T) {
	p, mgr, at := newFallbackAudioNode(t)
	t.Cleanup(weatherDelayBackground.Wait)
	dir := p.node.dir
	holder := newAlertHolder(t, dir)
	store := heldcatalog.NewFileStore(dir)
	op := &cueActivationOperation{assetDir: dir, catalogStore: store, nodeID: p.node.nodeID, audioMgr: mgr, weatherDelay: holder}
	p.node.ingress.setActivate(op.activate)
	clock := &fakeClock{t: at.Add(time.Second)}
	h := newCommandHandler(testNodeID, dir, "", nil, nil, nil, mgr, nil, nil, store, nil, nil, holder, clock.now, discardLogger())

	file := holdFile(t, dir, "song.wav")
	body := p.request()
	answered := make(chan fallbackResponseForTest, 1)
	go func() {
		_, resp := p.node.postActivation(body)
		answered <- resp
	}()
	file.waitChecking(t)
	startDelay(t, h, clock)
	file.release(t)
	resp := <-answered
	wantOnlyTheAlertPlaying(t, mgr)
	if resp.Accepted {
		t.Fatalf("the fallback start answered %+v, want it not accepted", resp)
	}
}

func TestBedAndNextCuePlayAfterTheDelayEnds(t *testing.T) {
	r := newStartRaceRig(t)
	close(r.engine.release)
	h, _ := weatherRaceHandler(t, r)
	asset := writeTestAudioAsset(t, r.op.assetDir, "bed.wav", "bed", []byte("aaaaaaaa"))
	startBed(t, h, r, asset, "before", 1)
	startDelay(t, h, r.clock)
	wantOnlyTheAlertPlaying(t, r.mgr)

	during := deliver(t, h, r.clock, cueStartCmd(t, "act-during", "cue-a"))
	waitForPublish(t, during, 1)
	value, _ := startResult(t, during).Evidence.Value.(map[string]any)
	if value["reason"] != weatherDelayActiveReason {
		t.Fatalf("a cue start during the delay answered %v, want %q", value, weatherDelayActiveReason)
	}

	wantConfirmed(t, deliver(t, h, r.clock, delayResumeCmd("resume")))
	startBed(t, h, r, asset, "after", 3)
	if got := sessionState(r, "bed"); got != pkgaudio.StatePlaying {
		t.Fatalf("the bed is %q after the delay, want playing", got)
	}
	wantConfirmed(t, deliver(t, h, r.clock, cueStartCmd(t, "act-a", "cue-a")))
	if got := sessionState(r, cueActivationAudioSessionID); got != pkgaudio.StatePlaying {
		t.Fatalf("the next cue's audio is %q after the delay, want playing", got)
	}
}

// The delay reaches a node by more than one path, so a second delivery can
// arrive while the first one's alert is still loading.
func TestSecondDelayStartDoesNotRefuseTheAlertStillLoading(t *testing.T) {
	r := newStartRaceRig(t)
	h, _ := weatherRaceHandler(t, r)
	first := deliver(t, h, r.clock, delayStartCmd("delay-1"))
	waitDone(t, r.engine.loadStarted, "the alert's load")
	between := receipt.With(context.Background(), r.clock.now())
	second := deliver(t, h, r.clock, delayStartCmd("delay-2"))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, stopped := r.mgr.StoppedSinceReceived(between, cueActivationAudioSessionID); stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the node never recorded the second delay start")
		}
	}
	close(r.engine.release)
	wantConfirmed(t, first)
	wantConfirmed(t, second)
	value, _ := startResult(t, first).Evidence.Value.(map[string]any)
	if value["alertPlaying"] != true {
		t.Fatalf("the first delay start answered %v, want its alert playing", value)
	}
	weatherDelayBackground.Wait()
	wantOnlyTheAlertPlaying(t, r.mgr)
}

// newDelaySurfaceRace is newSurfaceRace on a node that can hold a delay.
func newDelaySurfaceRace(t *testing.T) (*WeatherDelayHolder, *renderOperations, *fakeClock, string) {
	t.Helper()
	var holder *WeatherDelayHolder
	_, renderOps, clock, dir := newSurfaceRace(t, func(o *renderOperations, dir string) {
		holder = NewWeatherDelayHolder(dir, discardLogger())
		o.weatherDelay = holder
	})
	return holder, renderOps, clock, dir
}

// The cue has video and audio, and the node holds no alert sound: the delay
// still refuses both outputs, with one reason.
func TestDelayBlackoutBeatsACueStartStillLoading(t *testing.T) {
	holder, renderOps, clock, dir := newDelaySurfaceRace(t)
	t.Cleanup(weatherDelayBackground.Wait)
	resetTriggerRegistry(t)
	mgr, _ := newWeatherDelayTestManager(t, dir, clock)
	store := heldcatalog.NewFileStore(dir)
	held, ok, err := store.Load()
	if err != nil || !ok {
		t.Fatalf("load held catalog: %v, %v", ok, err)
	}
	song := writeAssetFixture(t, dir, "song.wav", []byte("pretend this is a song"))
	held.Entries[0].Outputs.Audio = &cuecatalog.AudioOutput{Asset: "song", Filename: "song.wav", AssetHashes: []string{song}}
	if err := store.Save(held); err != nil {
		t.Fatal(err)
	}
	h := newCommandHandler(testNodeID, dir, "", nil, renderOps, nil, mgr, nil, nil, store, nil, nil, holder, clock.now, discardLogger())
	black := surfaceHoldBlackSource{o: renderOps, surfaceID: "surface-1"}

	file := holdFile(t, dir, "new.fseq")
	start := deliver(t, h, clock, cueStartCmd(t, "act-2", "cue-2"))
	file.waitChecking(t)
	startDelay(t, h, clock)
	if !black.HoldBlack() {
		t.Fatal("the surface is lit after the delay started")
	}
	waitForPublish(t, deliver(t, h, clock, blackoutCmd("delay-blackout", "surface-1")), 1)
	file.release(t)
	waitForPublish(t, start, 1)
	wantWeatherRefusal(t, start)
	if !black.HoldBlack() || !savedBlack(t, dir, "surface-1") {
		t.Fatal("the cue start lit the surface during the delay")
	}

	wantConfirmed(t, deliver(t, h, clock, delayResumeCmd("resume")))
	if !black.HoldBlack() {
		t.Fatal("the refused cue start lit the surface once the delay ended")
	}
}

func TestDelayBlackoutBeatsASurfaceApplyStillLoading(t *testing.T) {
	holder, renderOps, clock, dir := newDelaySurfaceRace(t)
	h := newCommandHandler(testNodeID, dir, "", nil, renderOps, nil, nil, nil, nil, heldcatalog.NewFileStore(dir), nil, nil, holder, clock.now, discardLogger())
	hash, err := hashFile(dir + "/new.fseq")
	if err != nil {
		t.Fatal(err)
	}
	file := holdFile(t, dir, "new.fseq")
	apply := deliver(t, h, clock, stopRaceCmd("apply", "render.surface.apply",
		fseqApplyParams("surface-1", "new.fseq", hash, 1, cueActivationRenderChannelCount, 2, 2, "rgb", 40)))
	file.waitChecking(t)
	startDelay(t, h, clock)
	waitForPublish(t, deliver(t, h, clock, blackoutCmd("delay-blackout", "surface-1")), 1)
	file.release(t)
	waitForPublish(t, apply, 1)
	if !(surfaceHoldBlackSource{o: renderOps, surfaceID: "surface-1"}).HoldBlack() || !savedBlack(t, dir, "surface-1") {
		t.Fatal("an apply received before the delay lit the surface")
	}
}

// The signed HTTP start and the retained state message start a delay without a
// node command, and must beat an earlier cue start as well.
func TestEveryDelayPathRefusesAnEarlierStart(t *testing.T) {
	wantRefused := func(t *testing.T, mgr *audio.Manager, earlier time.Time) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			reason, stopped := mgr.StoppedSinceReceived(receipt.With(context.Background(), earlier), cueActivationAudioSessionID)
			if stopped {
				if reason != wantWeatherReason {
					t.Fatalf("reason = %q, want %q", reason, wantWeatherReason)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the delay does not refuse a cue start received before it")
			}
			time.Sleep(time.Millisecond)
		}
	}
	t.Run("signed HTTP start", func(t *testing.T) {
		f := newWeatherDelayHTTPTestFixture(t, false)
		t.Cleanup(weatherDelayBackground.Wait)
		earlier := time.Now()
		body, err := json.Marshal(f.sign(t, weatherdelay.KindDelay, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		if resp := postStart(t, f.srvURL, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		wantRefused(t, f.mgr, earlier)
	})
	t.Run("retained state message", func(t *testing.T) {
		f := newWeatherDelayFixture(t)
		earlier := f.clock.now()
		f.ops.receiveState(context.Background(), mqttproto.WeatherDelayMessage{
			Active: true, Kind: weatherdelay.KindDelay, Revision: 6, Plan: f.plan,
		}, earlier.Add(time.Millisecond))
		wantRefused(t, f.mgr, earlier)
		for deadline := time.Now().Add(10 * time.Second); f.sessionState(weatherDelayAlertSessionID) != pkgaudio.StatePlaying; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the alert never played")
			}
		}
		// Held until the start sequence has begun its background pass.
		f.holder.alertStartMu.Lock()
		f.holder.alertStartMu.Unlock() //nolint:staticcheck // waiting only
	})
}

func TestNodeSilenceBeatsADelayAlertStillLoading(t *testing.T) {
	for _, path := range []string{"signed HTTP start", "retained state message"} {
		t.Run(path, func(t *testing.T) {
			r := newStartRaceRig(t)
			h, holder := weatherRaceHandler(t, r)
			ops := &weatherDelayOperations{holder: holder, audioMgr: r.mgr, assetDir: r.op.assetDir}
			started := make(chan struct{})
			if path == "signed HTTP start" {
				pub, priv, err := ed25519.GenerateKey(nil)
				if err != nil {
					t.Fatal(err)
				}
				f := &weatherDelayHTTPTestFixture{priv: priv}
				body, err := json.Marshal(f.sign(t, weatherdelay.KindDelay, r.clock.now()))
				if err != nil {
					t.Fatal(err)
				}
				handler := newFPPConnectHandler(fakeFPPConnectView{}, "node-1", newTestFPPConnectHeldStore(t),
					weatherDelayHTTPConfig{ops: ops, publicKey: pub}, r.clock.now, discardLogger())
				go func() {
					defer close(started)
					handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, weatherDelayStartPath, bytes.NewReader(body)))
				}()
			} else {
				msg := mqttproto.WeatherDelayMessage{Active: true, Kind: weatherdelay.KindDelay, Revision: 6, Plan: holder.Current().Plan}
				ops.receiveState(context.Background(), msg, r.clock.now())
				go func() {
					defer close(started)
					<-r.engine.loadStarted
					holder.alertStartMu.Lock() // held by the start sequence until it ends
					defer holder.alertStartMu.Unlock()
				}()
			}
			waitDone(t, r.engine.loadStarted, "the alert's load")
			stop := deliverSilence(t, h, r)
			close(r.engine.release)
			waitForPublish(t, stop, 1)
			waitDone(t, started, "the delay's start sequence")
			weatherDelayBackground.Wait()
			if _, starts := r.engine.counts(); starts != 0 {
				t.Fatalf("the engine was started %d time(s) after the silence, want 0", starts)
			}
			if got := sessionState(r, weatherDelayAlertSessionID); got == pkgaudio.StatePlaying {
				t.Fatalf("the alert is %q after the silence, want it silent", got)
			}
		})
	}
}

func TestAnOlderSilenceDoesNotStopTheAlertRepeating(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(weatherDelayBackground.Wait)
	clock := &fakeClock{t: time.Date(2026, 9, 19, 20, 0, 0, 0, time.UTC)}
	mgr, _ := newWeatherDelayTestManagerWithDecoder(t, dir, clock, weatherDelayDurationDecoder{})
	h := newCommandHandler(testNodeID, dir, "", nil, nil, nil, mgr, nil, nil, nil, nil, nil, newAlertHolder(t, dir), clock.now, discardLogger())
	wantConfirmed(t, deliver(t, h, clock, nodeSilenceCmd("older")))
	startDelay(t, h, clock)

	clock.advance(weatherDelayTestItemDuration + time.Second)
	ticks := make(chan time.Time, 1)
	ticks <- clock.now()
	close(ticks)
	mgr.RunWatcher(context.Background(), ticks)

	for _, snap := range mgr.Snapshot(context.Background()) {
		if snap.ID == weatherDelayAlertSessionID && (snap.ItemIndex != 1 || snap.State != pkgaudio.StatePlaying) {
			t.Fatalf("the alert is %q at item %d, want playing at item 1", snap.State, snap.ItemIndex)
		}
	}
	wantOnlyTheAlertPlaying(t, mgr)
}
