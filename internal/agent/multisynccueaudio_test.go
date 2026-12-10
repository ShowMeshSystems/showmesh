package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/audio"
	agentclock "github.com/showmeshsystems/showmesh/internal/agent/clock"
	"github.com/showmeshsystems/showmesh/internal/agent/heldcatalog"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/cueactivation"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
	"github.com/showmeshsystems/showmesh/pkg/multisync"
)

// This file covers ADR-051's node-side start path (multisynccueaudio.go)
// against a real *audio.Manager, a real *heldcatalog.FileStore, and a
// scriptable media clock, matching cueactivationaudio_test.go's own
// standing convention of proving behavior against real collaborators
// rather than mocks of them.

// scriptableClockSource is a media clock a test can advance independently
// of the Manager's own wall clock, mirroring internal/agent/audio's own
// (unexported, package-private) fakeClockSource one package over: this
// package cannot import that type, so it is reproduced here rather than
// exported solely for a test in a different package to reuse.
type scriptableClockSource struct {
	mu       sync.Mutex
	state    agentclock.State
	media    time.Time
	nowCalls int
	step     time.Duration // added to media after every read, so a wait for a future instant ends

	// beforeRead, if set, runs inside Now before it reads f.media, given
	// that call's 1-based number, so a test can block one call
	// deterministically instead of racing a real-time advance against it.
	beforeRead func(callNum int)
}

func newScriptableClockSource(start time.Time) *scriptableClockSource {
	return &scriptableClockSource{state: agentclock.StateLocked, media: start}
}

func (f *scriptableClockSource) Poll(context.Context) agentclock.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return agentclock.Status{State: f.state, Timescale: agentclock.TimescalePTP}
}

func (f *scriptableClockSource) Now(context.Context) agentclock.MediaTime {
	f.mu.Lock()
	f.nowCalls++
	n := f.nowCalls
	hook := f.beforeRead
	f.mu.Unlock()

	if hook != nil {
		hook(n)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.media
	f.media = f.media.Add(f.step)
	return agentclock.MediaTime{Time: now, Valid: true}
}

func (f *scriptableClockSource) setStep(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step = d
}

// Last reports no cached status: this fake always exercises the live Poll
// path, matching a node whose clock report loop has never run.
func (f *scriptableClockSource) Last() (agentclock.Status, time.Time, bool) {
	return agentclock.Status{}, time.Time{}, false
}

// setBeforeRead installs (or clears, with nil) this clock's own beforeRead
// hook.
func (f *scriptableClockSource) setBeforeRead(hook func(callNum int)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.beforeRead = hook
}

func (f *scriptableClockSource) reads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nowCalls
}

// waitForReads blocks until this clock has been read at least want times,
// so a test only advances the clock once the code under test has already
// sampled it, matching internal/agent/audio's own fakeClockSource.
// waitForReads exactly, one package over.
func (f *scriptableClockSource) waitForReads(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for f.reads() < want {
		if time.Now().After(deadline) {
			t.Fatalf("media clock was read %d times, waiting for %d", f.reads(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func (f *scriptableClockSource) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.media = f.media.Add(d)
}

// newTriggerTestCatalog saves a single-entry held catalog naming filename
// as cueID's one trigger, with an audio output at startOffsetMillis.
func newTriggerTestCatalog(t *testing.T, store *heldcatalog.FileStore, cueID, filename, assetID, wavFilename, hash string, startOffsetMillis int) {
	t.Helper()
	entry := cuecatalog.Entry{
		CueID: cueID, CueRevision: 1,
		Outputs: cuecatalog.Outputs{
			Audio: &cuecatalog.AudioOutput{
				Asset: assetID, Filename: wavFilename, AssetHashes: []string{hash},
				StartOffsetMillis: startOffsetMillis,
			},
		},
		Triggers: []string{filename},
	}
	saveHeld(t, store, "halloween-2026", 3, "rev-a", []cuecatalog.Entry{entry})
}

// resetTriggerRegistry installs a fresh cueActivationTriggerRegistry
// (package-level, audiostarttrigger.go) for the duration of one test, and
// restores it to nil afterward so tests never leak evidence into each
// other through this package-level var.
func resetTriggerRegistry(t *testing.T) *audioStartTriggerRegistry {
	t.Helper()
	reg := newAudioStartTriggerRegistry()
	cueActivationTriggerRegistry = reg
	t.Cleanup(func() { cueActivationTriggerRegistry = nil })
	return reg
}

// TestMultiSyncCueAudioArmedStartsAtArrivalPlusLead proves ADR-051
// decision 1's armed path: a Cue already prepared ahead of time under the
// prepare-ahead staging session starts on the sequence's own START
// packet, at arrival plus the configured lead, at the Cue's own
// startOffsetMillis plus that lead (where FPP's sequence has reached by
// then), presented on the SAME engine call
// ([Manager.PromoteAtPosition] reusing the staged handle, never a second
// decode).
func TestMultiSyncCueAudioArmedStartsAtArrivalPlusLead(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, fake := newTestAudioManager(t, dir, clk)
	media := newScriptableClockSource(time.Unix(5_000_000_000, 0))
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 100,
	})
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-armed", "wake-up.fseq", "cue-song-asset", "cue-song.wav", hash, 2500)

	// Arm: stage the exact audio under the prepare-ahead staging session,
	// exactly as the coordinator's own prepare-ahead dispatch does.
	stagedRef := pkgaudio.MediaRef{AssetID: "cue-song-asset", ContentHash: hash, RuntimeFilename: "cue-song.wav"}
	stagingID := pkgaudio.SessionID(cueactivation.PrepareStagingSessionID)
	if r := mgr.Apply(context.Background(), stagingID, "stage-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(stagedRef)}); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("staging apply refused: %+v", r)
	}
	if r := mgr.Prepare(context.Background(), stagingID, "stage-prepare", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("staging prepare refused: %+v", r)
	}
	stagedHandle, ok := fake.LastLoadedHandle()
	if !ok {
		t.Fatal("no Load was recorded after staging Apply+Prepare; test setup is broken")
	}

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)

	before := media.reads()
	done := make(chan struct{})
	go func() {
		defer close(done)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: "wake-up.fseq",
		})
	}()
	// One read for arrival (HandleSequencePacket, before any other work)
	// plus one for resolveScheduleLocked's own mediaNow -- see that
	// function's own doc comment.
	media.waitForReads(t, before+2)
	media.advance(200 * time.Millisecond) // past the 100ms configured lead

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleSequencePacket never returned after the media clock reached T0")
	}

	gotHandle, ok := fake.LastLoadedHandle()
	if !ok {
		t.Fatal("no Load was ever recorded")
	}
	if gotHandle != stagedHandle {
		t.Fatalf("last loaded handle = %q, want it unchanged at the staging handle %q: a second Load ran, meaning the staged handle was not actually reused", gotHandle, stagedHandle)
	}

	snaps := mgr.Snapshot(context.Background())
	var got *audio.SessionSnapshot
	for i := range snaps {
		if snaps[i].ID == cueActivationAudioSessionID {
			got = &snaps[i]
		}
	}
	if got == nil {
		t.Fatalf("no cue audio session snapshot found: %+v", snaps)
	}
	if got.State != pkgaudio.StatePlaying {
		t.Fatalf("session state = %s, want playing", got.State)
	}
	if got.PositionKnown && got.Position != 2600*time.Millisecond {
		t.Fatalf("session position = %v, want 2.6s (the Cue's 2.5s startOffsetMillis plus the 100ms lead)", got.Position)
	}

	rec, ok := cueActivationTriggerRegistry.get(cueActivationAudioSessionID)
	if !ok {
		t.Fatal("no start-trigger evidence recorded")
	}
	if rec.Trigger != pkgaudio.StartTriggerMultiSync {
		t.Fatalf("recorded trigger = %q, want %q", rec.Trigger, pkgaudio.StartTriggerMultiSync)
	}
	if rec.SequenceFilename != "wake-up.fseq" {
		t.Fatalf("recorded sequence filename = %q, want wake-up.fseq", rec.SequenceFilename)
	}
	if rec.LeadMs != 100 {
		t.Fatalf("recorded lead = %d, want 100", rec.LeadMs)
	}
	if rec.PreparedLate {
		t.Fatal("recorded preparedLate = true, want false: this Cue was armed ahead of time")
	}
}

// TestMultiSyncCueAudioColdCuePreparesOnOpenStartsOnStartAndReportsLate
// proves ADR-051 decision 3's cold-start path: a Cue never armed ahead of
// time is applied and prepared on its sequence's own OPEN packet, starts
// on START, and reports preparedLate.
func TestMultiSyncCueAudioColdCuePreparesOnOpenStartsOnStartAndReportsLate(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, _ := newTestAudioManager(t, dir, clk)
	media := newScriptableClockSource(time.Unix(5_000_000_000, 0))
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 50,
	})
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-cold", "kpop-audio.fseq", "cue-song-asset", "cue-song.wav", hash, 0)

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)

	// OPEN: nothing was armed, so this must apply and prepare on the cue
	// session directly. handleOpen's own cold prepare runs on its own
	// goroutine (so a slow prepare never delays reading a later START),
	// so this test waits for it via the same waitOpen a real START would.
	trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
		Action: multisync.SyncActionOpen, FileType: multisync.SyncFileTypeSequence,
		Filename: "kpop-audio.fseq",
	})
	trigger.waitOpen("kpop-audio.fseq")

	identity, ok := mgr.LoadedMediaIdentity(cueActivationAudioSessionID)
	if !ok {
		t.Fatal("cue session holds no loaded handle after OPEN; the cold prepare did not run")
	}
	wantIdentity := audio.TargetMediaIdentity(pkgaudio.MediaRef{AssetID: "cue-song-asset", ContentHash: hash})
	if identity != wantIdentity {
		t.Fatalf("loaded identity after OPEN = %q, want %q", identity, wantIdentity)
	}

	before := media.reads()
	done := make(chan struct{})
	go func() {
		defer close(done)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: "kpop-audio.fseq",
		})
	}()
	media.waitForReads(t, before+2)
	media.advance(200 * time.Millisecond)

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleSequencePacket never returned after the media clock reached T0")
	}

	snaps := mgr.Snapshot(context.Background())
	var got *audio.SessionSnapshot
	for i := range snaps {
		if snaps[i].ID == cueActivationAudioSessionID {
			got = &snaps[i]
		}
	}
	if got == nil || got.State != pkgaudio.StatePlaying {
		t.Fatalf("session snapshots = %+v, want the cue session playing", snaps)
	}

	rec, ok := cueActivationTriggerRegistry.get(cueActivationAudioSessionID)
	if !ok {
		t.Fatal("no start-trigger evidence recorded")
	}
	if !rec.PreparedLate {
		t.Fatal("recorded preparedLate = false, want true: this Cue was never armed ahead of time")
	}
	if rec.Trigger != pkgaudio.StartTriggerMultiSync {
		t.Fatalf("recorded trigger = %q, want %q", rec.Trigger, pkgaudio.StartTriggerMultiSync)
	}
}

// TestMultiSyncCueAudioMediaPacketsIgnored proves ADR-051 decision 1's
// "Media START packets are ignored": a packet whose FileType is Media
// never starts anything, even when its Filename coincidentally matches a
// registered trigger.
func TestMultiSyncCueAudioMediaPacketsIgnored(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, _ := newTestAudioManager(t, dir, clk)
	mgr.SetClockSource(newScriptableClockSource(time.Unix(5_000_000_000, 0)))
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-media", "wake-up.fseq", "cue-song-asset", "cue-song.wav", hash, 0)

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	trigger.SetSources(catalogStore, mgr, dir, multisync.NewTimeline(clk.now, multisync.Config{}), nil)

	trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
		Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeMedia,
		Filename: "wake-up.fseq",
	})

	if snaps := mgr.Snapshot(context.Background()); len(snaps) != 0 {
		t.Fatalf("session snapshots = %+v, want none: a Media packet must never start a Cue's audio", snaps)
	}
}

// TestMultiSyncCueAudioUnknownFilenameIgnored proves a sequence filename
// not named as any Cue's trigger is silently ignored.
func TestMultiSyncCueAudioUnknownFilenameIgnored(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, _ := newTestAudioManager(t, dir, clk)
	mgr.SetClockSource(newScriptableClockSource(time.Unix(5_000_000_000, 0)))
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-known", "wake-up.fseq", "cue-song-asset", "cue-song.wav", hash, 0)

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	trigger.SetSources(catalogStore, mgr, dir, multisync.NewTimeline(clk.now, multisync.Config{}), nil)

	trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
		Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
		Filename: "unrelated-sequence.fseq",
	})

	if snaps := mgr.Snapshot(context.Background()); len(snaps) != 0 {
		t.Fatalf("session snapshots = %+v, want none: an unknown filename must never start a Cue's audio", snaps)
	}
}

// TestMultiSyncCueAudioStopStopsAfterGrace proves ADR-051's own STOP
// grace: the cue session keeps playing until five sequence frames have
// elapsed, then stops.
func TestMultiSyncCueAudioStopStopsAfterGrace(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, _ := newTestAudioManager(t, dir, clk)
	mgr.SetClockSource(newScriptableClockSource(time.Unix(5_000_000_000, 0)))
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-stop", "wake-up.fseq", "cue-song-asset", "cue-song.wav", hash, 0)

	// Play the cue session directly, bypassing the START path entirely --
	// this test is only about STOP's own grace behavior.
	ref := pkgaudio.MediaRef{AssetID: "cue-song-asset", ContentHash: hash, RuntimeFilename: "cue-song.wav"}
	if r := mgr.Apply(context.Background(), cueActivationAudioSessionID, "apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)}); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("apply refused: %+v", r)
	}
	if r := mgr.Start(context.Background(), cueActivationAudioSessionID, "start", 2); r.Outcome != pkgaudio.OutcomeStarted {
		t.Fatalf("start = %+v, want started", r)
	}

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	// A 10ms known step time makes the 5-frame grace 50ms -- fast enough
	// for a unit test's real-time sleeps without relying on the 250ms
	// unknown-step fallback.
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	timeline.SetStepTime(10 * time.Millisecond)
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)

	trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
		Action: multisync.SyncActionStop, FileType: multisync.SyncFileTypeSequence,
		Filename: "wake-up.fseq",
	})

	time.Sleep(20 * time.Millisecond)
	if snaps := mgr.Snapshot(context.Background()); len(snaps) != 1 || snaps[0].State != pkgaudio.StatePlaying {
		t.Fatalf("session state before the grace elapsed = %+v, want still playing", snaps)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		snaps := mgr.Snapshot(context.Background())
		if len(snaps) == 1 && snaps[0].State != pkgaudio.StatePlaying {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session state after the grace = %+v, want stopped", snaps)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// fixedFailedMultiSyncClockSource is an [audio.ClockSource] whose provider
// reports [agentclock.StateFailed], mirroring cueactivationaudio_test.go's
// own fixedFailedClockSource one package call site over.
type fixedFailedMultiSyncClockSource struct{}

func (fixedFailedMultiSyncClockSource) Poll(context.Context) agentclock.Status {
	return agentclock.Status{State: agentclock.StateFailed, Reason: "read-only management socket"}
}

func (fixedFailedMultiSyncClockSource) Now(context.Context) agentclock.MediaTime {
	return agentclock.MediaTime{Valid: false, Reason: "no clock reading while the provider has failed"}
}

// Last reports no cached status: this fixed source always exercises the
// live Poll path, matching a node whose clock report loop has never run.
func (fixedFailedMultiSyncClockSource) Last() (agentclock.Status, time.Time, bool) {
	return agentclock.Status{}, time.Time{}, false
}

// TestMultiSyncCueAudioUnlockedClockStartsOnArrivalWithReason proves
// ADR-051 decision 1's own fallback: "A node whose clock provider is not
// locked starts on arrival and says so, as today" -- the node still
// starts the Cue's audio (never silent), immediately rather than waiting
// out the lead, and logs why.
func TestMultiSyncCueAudioUnlockedClockStartsOnArrivalWithReason(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, _ := newTestAudioManager(t, dir, clk)
	mgr.SetClockSource(fixedFailedMultiSyncClockSource{})
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 100,
	})
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-unlocked", "wake-up.fseq", "cue-song-asset", "cue-song.wav", hash, 1000)

	logger, buf := capturingLogger()
	trigger := newMultiSyncCueAudioTrigger(logger, clk.now, nil)
	trigger.SetSources(catalogStore, mgr, dir, multisync.NewTimeline(clk.now, multisync.Config{}), nil)

	done := make(chan struct{})
	go func() {
		defer close(done)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: "wake-up.fseq",
		})
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleSequencePacket never returned: an unlocked clock must start on arrival immediately, never wait")
	}

	snaps := mgr.Snapshot(context.Background())
	var got *audio.SessionSnapshot
	for i := range snaps {
		if snaps[i].ID == cueActivationAudioSessionID {
			got = &snaps[i]
		}
	}
	if got == nil || got.State != pkgaudio.StatePlaying {
		t.Fatalf("session snapshots = %+v, want the cue session playing", snaps)
	}
	if got.PositionKnown && got.Position != 1000*time.Millisecond {
		t.Fatalf("session position = %v, want 1s (the Cue's startOffsetMillis)", got.Position)
	}

	rec, ok := cueActivationTriggerRegistry.get(cueActivationAudioSessionID)
	if !ok || rec.Trigger != pkgaudio.StartTriggerMultiSync {
		t.Fatalf("recorded trigger = %+v, want a multisync record", rec)
	}

	if !strings.Contains(buf.String(), pkgaudio.ReasonScheduledStartIgnored) || !strings.Contains(buf.String(), string(agentclock.StateFailed)) {
		t.Fatalf("log output = %q, want it to name %q and the clock provider's %q state", buf.String(), pkgaudio.ReasonScheduledStartIgnored, agentclock.StateFailed)
	}
}

// TestMultiSyncCueAudioLeadSmallerThanOutputLatencyStillStarts proves a
// configured lead smaller than the engine's own calibrated output latency
// still starts (bumping T0 and reporting the lead actually applied),
// never a scheduled_start_in_past refusal for an already-armed cue.
func TestMultiSyncCueAudioLeadSmallerThanOutputLatencyStillStarts(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, fake := newTestAudioManager(t, dir, clk)
	base := time.Unix(5_000_000_000, 0)
	media := newScriptableClockSource(base)
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 10,
	})
	mgr.SetOutputLatency(500_000) // 500ms, well past the 10ms configured lead
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-latency", "wake-up.fseq", "cue-song-asset", "cue-song.wav", hash, 0)

	stagedRef := pkgaudio.MediaRef{AssetID: "cue-song-asset", ContentHash: hash, RuntimeFilename: "cue-song.wav"}
	stagingID := pkgaudio.SessionID(cueactivation.PrepareStagingSessionID)
	if r := mgr.Apply(context.Background(), stagingID, "stage-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(stagedRef)}); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("staging apply refused: %+v", r)
	}
	if r := mgr.Prepare(context.Background(), stagingID, "stage-prepare", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("staging prepare refused: %+v", r)
	}

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)

	before := media.reads()
	done := make(chan struct{})
	go func() {
		defer close(done)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: "wake-up.fseq",
		})
	}()
	// arrival, this hook's own output-latency check, and the engine's own
	// schedule check: three reads before the bumped instant is honored.
	media.waitForReads(t, before+3)
	media.advance(50 * time.Millisecond) // past the margin the bumped T0 needs

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleSequencePacket never returned after the media clock reached the bumped T0")
	}

	if _, ok := fake.LastLoadedHandle(); !ok {
		t.Fatal("no Load was ever recorded")
	}

	snaps := mgr.Snapshot(context.Background())
	var got *audio.SessionSnapshot
	for i := range snaps {
		if snaps[i].ID == cueActivationAudioSessionID {
			got = &snaps[i]
		}
	}
	if got == nil || got.State != pkgaudio.StatePlaying {
		t.Fatalf("session snapshots = %+v, want the cue session playing", snaps)
	}

	rec, ok := cueActivationTriggerRegistry.get(cueActivationAudioSessionID)
	if !ok {
		t.Fatal("no start-trigger evidence recorded")
	}
	if rec.PreparedLate {
		t.Fatal("recorded preparedLate = true, want false: this start reached its bumped instant, not the late fallback")
	}
	if rec.LeadMs <= 10 {
		t.Fatalf("recorded lead = %dms, want it bumped well past the configured 10ms", rec.LeadMs)
	}
}

// blockingLoadEngine is a [audio.FakeEngine] whose Load blocks on a test-
// controlled gate, standing in for a real engine's own cold decode taking
// measurable time, deterministically rather than via a real sleep.
type blockingLoadEngine struct {
	*audio.FakeEngine
	loadStarted chan struct{}
	release     chan struct{}
}

func (e *blockingLoadEngine) Available() (bool, string) { return true, "" }

func (e *blockingLoadEngine) Load(ctx context.Context, handle audio.EngineHandle, media pkgaudio.MediaRef, duration time.Duration) (audio.EngineObservation, error) {
	close(e.loadStarted)
	<-e.release
	return e.FakeEngine.Load(ctx, handle, media, duration)
}

// TestMultiSyncCueAudioStartArrivalStampedBeforeSlowOpenPrepare proves a
// START packet's own arrival is stamped at actual receipt, not after this
// hook waits for that same sequence's own slow OPEN prepare to finish.
func TestMultiSyncCueAudioStartArrivalStampedBeforeSlowOpenPrepare(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	fake := audio.NewFakeEngine(clk.now)
	blocking := &blockingLoadEngine{FakeEngine: fake, loadStarted: make(chan struct{}), release: make(chan struct{})}
	mgr := audio.NewManager(blocking, audio.NewFileSessionStore(dir), dir, fixedAudioDecoder{}, clk.now, nil)
	base := time.Unix(5_000_000_000, 0)
	media := newScriptableClockSource(base)
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 50,
	})
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-slow-open", "slow-open.fseq", "cue-song-asset", "cue-song.wav", hash, 0)

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)

	before := media.reads()
	// OPEN returns as soon as it registers the in-flight prepare: the cold
	// Load below is still blocked on blocking.release when this call
	// returns, proving OPEN never delays reading the next packet.
	trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
		Action: multisync.SyncActionOpen, FileType: multisync.SyncFileTypeSequence,
		Filename: "slow-open.fseq",
	})

	select {
	case <-blocking.loadStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("OPEN's own cold prepare never reached the engine's Load")
	}
	if got := media.reads(); got != before+1 {
		t.Fatalf("media clock read %d times after OPEN, want %d (OPEN's own arrival read)", got, before+1)
	}

	early := base.Add(500 * time.Millisecond)
	media.advance(500 * time.Millisecond)

	startDone := make(chan struct{})
	go func() {
		defer close(startDone)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: "slow-open.fseq",
		})
	}()
	media.waitForReads(t, before+2)

	select {
	case <-startDone:
		t.Fatal("START returned before OPEN's own slow prepare finished")
	default:
	}

	// The clock keeps moving while OPEN's prepare is still in flight: if
	// arrival had been captured late, it would read this value instead.
	media.advance(400 * time.Millisecond)
	media.setStep(50 * time.Millisecond)
	close(blocking.release)

	select {
	case <-startDone:
	case <-time.After(10 * time.Second):
		t.Fatal("START never returned after OPEN's own prepare finished")
	}

	rec, ok := cueActivationTriggerRegistry.get(cueActivationAudioSessionID)
	if !ok {
		t.Fatal("no start-trigger evidence recorded")
	}
	if rec.ArrivalNs != early.UnixNano() {
		t.Fatalf("recorded arrival = %d, want %d (the reading taken when START actually arrived)", rec.ArrivalNs, early.UnixNano())
	}

	snaps := mgr.Snapshot(context.Background())
	var got *audio.SessionSnapshot
	for i := range snaps {
		if snaps[i].ID == cueActivationAudioSessionID {
			got = &snaps[i]
		}
	}
	if got == nil || got.State != pkgaudio.StatePlaying {
		t.Fatalf("session snapshots = %+v, want the cue session playing", snaps)
	}
}

// TestMultiSyncCueAudioRefusedInPastStartFallsBackWithLateness proves a
// START whose computed T0 has already passed starts immediately instead
// of being refused, recording PreparedLate and how late it was.
func TestMultiSyncCueAudioRefusedInPastStartFallsBackWithLateness(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, fake := newTestAudioManager(t, dir, clk)
	base := time.Unix(5_000_000_000, 0)
	media := newScriptableClockSource(base)
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 100,
	})
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-late", "late-start.fseq", "cue-song-asset", "cue-song.wav", hash, 1500)

	// Stage the exact media so handleStart takes its usePromote branch,
	// exactly as TestMultiSyncCueAudioArmedStartsAtArrivalPlusLead does.
	stagedRef := pkgaudio.MediaRef{AssetID: "cue-song-asset", ContentHash: hash, RuntimeFilename: "cue-song.wav"}
	stagingID := pkgaudio.SessionID(cueactivation.PrepareStagingSessionID)
	if r := mgr.Apply(context.Background(), stagingID, "stage-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(stagedRef)}); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("staging apply refused: %+v", r)
	}
	if r := mgr.Prepare(context.Background(), stagingID, "stage-prepare", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("staging prepare refused: %+v", r)
	}

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)

	// Block the schedule check's own read (call 2; call 1 is arrival)
	// until the clock has already advanced past T0, so the refusal is
	// deterministic rather than a race against a real-time advance.
	gate := make(chan struct{})
	media.setBeforeRead(func(n int) {
		if n == 2 {
			<-gate
		}
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: "late-start.fseq",
		})
	}()
	media.waitForReads(t, 1)
	media.advance(1100 * time.Millisecond) // 1000ms past the 100ms lead
	media.setStep(50 * time.Millisecond)
	close(gate)

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleSequencePacket never returned after the media clock passed T0")
	}

	if _, ok := fake.LastLoadedHandle(); !ok {
		t.Fatal("no Load was ever recorded")
	}

	snaps := mgr.Snapshot(context.Background())
	var got *audio.SessionSnapshot
	for i := range snaps {
		if snaps[i].ID == cueActivationAudioSessionID {
			got = &snaps[i]
		}
	}
	if got == nil || got.State != pkgaudio.StatePlaying {
		t.Fatalf("session snapshots = %+v, want the cue session playing", snaps)
	}
	handle, _ := fake.LastLoadedHandle()
	obs, err := fake.Observe(context.Background(), handle)
	if err != nil {
		t.Fatalf("observe: %v", err)
	}
	// The song was 1.5s in at arrival; this one joins 1.1s+ later, 150ms ahead.
	if obs.Position < 2650*time.Millisecond || obs.Position > 3000*time.Millisecond {
		t.Fatalf("started at %v, want where the song had reached (about 2.65s), not the cue's 1.5s offset", obs.Position)
	}

	rec, ok := cueActivationTriggerRegistry.get(cueActivationAudioSessionID)
	if !ok {
		t.Fatal("no start-trigger evidence recorded")
	}
	if !rec.PreparedLate {
		t.Fatal("recorded preparedLate = false, want true: this start missed its computed instant")
	}
	if want := (obs.Position - 1600*time.Millisecond).Milliseconds(); rec.LatenessMs != want {
		t.Fatalf("recorded lateness = %dms, want %dms (how far past T0 its first sample played)", rec.LatenessMs, want)
	}
	if rec.Trigger != pkgaudio.StartTriggerMultiSync {
		t.Fatalf("recorded trigger = %q, want %q", rec.Trigger, pkgaudio.StartTriggerMultiSync)
	}
}

// TestMultiSyncCueAudioStartSignalsAudioReportTrigger proves a MultiSync
// start requests an immediate audio report, the same non-blocking send
// command.go's own audioReportTrigger use makes after a dispatched
// command: the coordinator's own fallback wait otherwise misses this
// node's report on its 15s resting cadence (see this file's own doc
// comment and audioreport.go).
func TestMultiSyncCueAudioStartSignalsAudioReportTrigger(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, fake := newTestAudioManager(t, dir, clk)
	media := newScriptableClockSource(time.Unix(5_000_000_000, 0))
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 100,
	})
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-armed", "wake-up.fseq", "cue-song-asset", "cue-song.wav", hash, 2500)

	stagedRef := pkgaudio.MediaRef{AssetID: "cue-song-asset", ContentHash: hash, RuntimeFilename: "cue-song.wav"}
	stagingID := pkgaudio.SessionID(cueactivation.PrepareStagingSessionID)
	if r := mgr.Apply(context.Background(), stagingID, "stage-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(stagedRef)}); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("staging apply refused: %+v", r)
	}
	if r := mgr.Prepare(context.Background(), stagingID, "stage-prepare", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("staging prepare refused: %+v", r)
	}
	if _, ok := fake.LastLoadedHandle(); !ok {
		t.Fatal("no Load was recorded after staging Apply+Prepare; test setup is broken")
	}

	audioReportTrigger := make(chan struct{}, 1)
	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, audioReportTrigger)
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)

	before := media.reads()
	done := make(chan struct{})
	go func() {
		defer close(done)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: "wake-up.fseq",
		})
	}()
	media.waitForReads(t, before+2)
	media.advance(200 * time.Millisecond)

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleSequencePacket never returned after the media clock reached T0")
	}

	select {
	case <-audioReportTrigger:
	default:
		t.Fatal("audioReportTrigger was not signalled after a MultiSync start")
	}
}

// TestMultiSyncCueAudioStartCutsPlayingBackgroundBed proves the owner
// ruling that a resting or preshow bed must never keep playing once any
// show sequence starts: a background session still Playing when a show
// cue's START packet arrives is stopped immediately, and is still
// resumable afterward through the ordinary commanded [audio.Manager.
// Resume] path (never refused as suspended by an interrupter).
func TestMultiSyncCueAudioStartCutsPlayingBackgroundBed(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 18, 20, 0, 0, 0, time.UTC)}
	mgr, _ := newTestAudioManager(t, dir, clk)
	media := newScriptableClockSource(time.Unix(5_000_000_000, 0))
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 50,
	})
	resetTriggerRegistry(t)

	bgHash := writeAssetFixture(t, dir, "bed.wav", []byte("pretend this is bed audio content"))
	// A night session's own bed session id ("night-bg-<night session id>",
	// see internal/coordinator/api/nightbackgroundaudio.go's
	// nightBackgroundAudioSessionID), never the stale, unused
	// cueactivation.BackgroundSessionID: CutBackgroundBed must cut
	// whichever session is actually Playing with source role background.
	bgID := pkgaudio.SessionID("night-bg-night-1")
	bgMedia := pkgaudio.MediaRef{AssetID: "bed-asset", ContentHash: bgHash, RuntimeFilename: "bed.wav"}
	if r := mgr.Apply(context.Background(), bgID, "bg-apply", 1, pkgaudio.ApplyRequest{
		SourceRole: pkgaudio.SetField(pkgaudio.SourceRoleBackground),
		Media:      pkgaudio.SetField(bgMedia),
	}); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("background apply refused: %+v", r)
	}
	if r := mgr.Prepare(context.Background(), bgID, "bg-prepare", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("background prepare refused: %+v", r)
	}
	if r := mgr.Start(context.Background(), bgID, "bg-start", 3); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("background start refused: %+v", r)
	}
	if snap := findSessionSnapshot(t, mgr.Snapshot(context.Background()), bgID); snap.State != pkgaudio.StatePlaying {
		t.Fatalf("background bed is not playing before the show cue starts: %+v", snap)
	}

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-first", "first-cue.fseq", "cue-song-asset", "cue-song.wav", hash, 0)

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)

	before := media.reads()
	done := make(chan struct{})
	go func() {
		defer close(done)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: "first-cue.fseq",
		})
	}()
	media.waitForReads(t, before+2)
	media.advance(200 * time.Millisecond)

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleSequencePacket never returned after the media clock reached T0")
	}

	if snap := findSessionSnapshot(t, mgr.Snapshot(context.Background()), cueActivationAudioSessionID); snap.State != pkgaudio.StatePlaying {
		t.Fatalf("show cue session snapshot = %+v, want playing", snap)
	}
	if snap := findSessionSnapshot(t, mgr.Snapshot(context.Background()), bgID); snap.State != pkgaudio.StatePaused {
		t.Fatalf("background bed state = %+v, want paused: it must be cut the instant the show cue starts", snap)
	}

	resumeOutcome := mgr.Resume(context.Background(), bgID, "bg-resume", 4, nil)
	if resumeOutcome.Outcome != pkgaudio.OutcomeStarted {
		t.Fatalf("background bed resume outcome = %+v, want started: the existing resume path must still work against a bed cut this way", resumeOutcome)
	}
	if snap := findSessionSnapshot(t, mgr.Snapshot(context.Background()), bgID); snap.State != pkgaudio.StatePlaying {
		t.Fatalf("background bed state after resume = %+v, want playing", snap)
	}
}

// TestMultiSyncCueAudioStartUsesEachCuesLTCOffset proves a MultiSync
// START applies the Cue's own LTC start offset, and that the next Cue's
// offset replaces it rather than inheriting the earlier one. The 50ms lead
// moves each start one 25 fps frame into the song.
func TestMultiSyncCueAudioStartUsesEachCuesLTCOffset(t *testing.T) {
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 9, 17, 20, 0, 0, 0, time.UTC)}
	mgr, fake := newTestAudioManager(t, dir, clk)
	media := newScriptableClockSource(time.Unix(5_000_000_000, 0))
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 50,
	})
	resetTriggerRegistry(t)

	hashA := writeAssetFixture(t, dir, "song-a.wav", []byte("pretend this is song a"))
	hashB := writeAssetFixture(t, dir, "song-b.wav", []byte("pretend this is song b"))
	entry := func(cueID, filename, assetID, wav, hash string, ltc *cuecatalog.LTCOutput) cuecatalog.Entry {
		return cuecatalog.Entry{
			CueID: cueID, CueRevision: 1,
			Outputs: cuecatalog.Outputs{
				Audio: &cuecatalog.AudioOutput{Asset: assetID, Filename: wav, AssetHashes: []string{hash}},
				LTC:   ltc,
			},
			Triggers: []string{filename},
		}
	}
	catalogStore := heldcatalog.NewFileStore(dir)
	saveHeld(t, catalogStore, "halloween-2026", 3, "rev-a", []cuecatalog.Entry{
		entry("neverender", "neverender.fseq", "song-a-asset", "song-a.wav", hashA, &cuecatalog.LTCOutput{StartOffsetMillis: 4 * 3600 * 1000}),
		entry("time-warp", "time-warp.fseq", "song-b-asset", "song-b.wav", hashB, &cuecatalog.LTCOutput{StartOffsetMillis: 3600 * 1000}),
	})

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	trigger.SetSources(catalogStore, mgr, dir, multisync.NewTimeline(clk.now, multisync.Config{}), nil)

	media.setStep(10 * time.Millisecond)
	start := func(filename string) {
		t.Helper()
		clk.advance(time.Second)
		trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
			Action: multisync.SyncActionStart, FileType: multisync.SyncFileTypeSequence,
			Filename: filename,
		})
	}

	for _, tc := range []struct {
		filename string
		want     pkgaudio.LTCTimecode
	}{
		{"neverender.fseq", "04:00:00:01"},
		{"time-warp.fseq", "01:00:00:01"},
	} {
		start(tc.filename)
		spec, requested := fake.LastLTCRequest()
		if !requested {
			t.Fatalf("%s: no LTC run was requested", tc.filename)
		}
		if spec.StartTimecode != tc.want {
			t.Fatalf("%s: LTC start timecode = %s, want %s", tc.filename, spec.StartTimecode, tc.want)
		}
	}
}

// restartLoadEngine counts every Load and runs onLoad, if set, inside it, so
// a test can make a reload cost media-clock time the way a real decode does.
type restartLoadEngine struct {
	activationAvailableEngine
	mu     sync.Mutex
	loads  int
	onLoad func()
}

func (e *restartLoadEngine) Load(ctx context.Context, handle audio.EngineHandle, media pkgaudio.MediaRef, duration time.Duration) (audio.EngineObservation, error) {
	e.mu.Lock()
	e.loads++
	onLoad := e.onLoad
	e.mu.Unlock()
	if onLoad != nil {
		onLoad()
	}
	return e.activationAvailableEngine.Load(ctx, handle, media, duration)
}

func (e *restartLoadEngine) setOnLoad(f func()) {
	e.mu.Lock()
	e.onLoad = f
	e.mu.Unlock()
}

func (e *restartLoadEngine) loadCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.loads
}

type restartRig struct {
	trigger *multiSyncCueAudioTrigger
	mgr     *audio.Manager
	engine  *restartLoadEngine
	clk     *fakeClock
	media   *scriptableClockSource
	dir     string
	out     cuecatalog.AudioOutput
}

// newRestartRig holds cue-restart, triggered by wake-up.fseq, with nothing
// playing yet.
func newRestartRig(t *testing.T) *restartRig {
	t.Helper()
	dir := t.TempDir()
	clk := &fakeClock{t: time.Date(2026, 10, 20, 20, 0, 0, 0, time.UTC)}
	engine := &restartLoadEngine{activationAvailableEngine: activationAvailableEngine{audio.NewFakeEngine(clk.now)}}
	mgr := audio.NewManager(engine, audio.NewFileSessionStore(dir), dir, fixedAudioDecoder{}, clk.now, nil)
	media := newScriptableClockSource(time.Unix(5_000_000_000, 0))
	media.setStep(time.Millisecond)
	mgr.SetClockSource(media)
	mgr.SetSettings(audio.Settings{
		DefaultFadeCurve: pkgaudio.FadeCurveLinear, DefaultFadeDurationMs: 500,
		LTCFrameRate: pkgaudio.LTCFrameRate25, LTCDefaultStartOffset: "00:00:00:00",
		MultisyncStartLeadMs: 5,
	})
	resetTriggerRegistry(t)

	hash := writeAssetFixture(t, dir, "cue-song.wav", []byte("pretend this is wav audio content"))
	catalogStore := heldcatalog.NewFileStore(dir)
	newTriggerTestCatalog(t, catalogStore, "cue-restart", "wake-up.fseq", "cue-song-asset", "cue-song.wav", hash, 0)

	trigger := newMultiSyncCueAudioTrigger(discardLogger(), clk.now, nil)
	timeline := multisync.NewTimeline(clk.now, multisync.Config{})
	timeline.SetStepTime(10 * time.Millisecond)
	trigger.SetSources(catalogStore, mgr, dir, timeline, nil)
	return &restartRig{
		trigger: trigger, mgr: mgr, engine: engine, clk: clk, media: media, dir: dir,
		out: cuecatalog.AudioOutput{Asset: "cue-song-asset", Filename: "cue-song.wav", AssetHashes: []string{hash}},
	}
}

// activate fires cue-restart from the coordinator, as an operator re-fire does.
func (r *restartRig) activate(t *testing.T, activationID string) {
	t.Helper()
	act := testActivation(activationID, "cue-restart", 1, "halloween-2026", 3, "rev-a", 0)
	act.EvidenceAt = r.clk.now()
	if _, _, err := activateAudio(context.Background(), r.mgr, r.dir, act, r.out, nil, nil, r.clk.now); err != nil {
		t.Fatalf("activate %s: %v", activationID, err)
	}
}

// restartTestRig plays cue-restart's song from a cold MultiSync START and
// lets it run 30 seconds, so a later restart is visible as a position jump.
func restartTestRig(t *testing.T) (*multiSyncCueAudioTrigger, *audio.Manager, *fakeClock, *scriptableClockSource) {
	t.Helper()
	r := newRestartRig(t)
	sendSequencePacket(r.trigger, multisync.SyncActionStart)
	r.clk.advance(30 * time.Second)
	if pos := cueSessionPosition(t, r.mgr); pos < 29*time.Second {
		t.Fatalf("position before the restart = %v, want about 30s", pos)
	}
	return r.trigger, r.mgr, r.clk, r.media
}

func sendSequencePacket(trigger *multiSyncCueAudioTrigger, action multisync.SyncAction) {
	trigger.HandleSequencePacket(context.Background(), multisync.SyncPacket{
		Action: action, FileType: multisync.SyncFileTypeSequence, Filename: "wake-up.fseq",
	})
}

func cueSessionPosition(t *testing.T, mgr *audio.Manager) time.Duration {
	t.Helper()
	for _, snap := range mgr.Snapshot(context.Background()) {
		if snap.ID == cueActivationAudioSessionID {
			if snap.State != pkgaudio.StatePlaying {
				t.Fatalf("cue session state = %s, want playing", snap.State)
			}
			return snap.Position
		}
	}
	t.Fatal("no cue session")
	return 0
}

// TestMultiSyncCueAudioSequenceRestartStartsAudioOver covers backing up to
// the start of a sequence: FPP sends STOP then START for the same file while
// its song is still playing, and the song must start over.
func TestMultiSyncCueAudioSequenceRestartStartsAudioOver(t *testing.T) {
	trigger, mgr, clk, _ := restartTestRig(t)

	sendSequencePacket(trigger, multisync.SyncActionStop)
	clk.advance(time.Millisecond)
	sendSequencePacket(trigger, multisync.SyncActionOpen)
	trigger.waitOpen("wake-up.fseq")
	sendSequencePacket(trigger, multisync.SyncActionStart)

	if pos := cueSessionPosition(t, mgr); pos > time.Second {
		t.Fatalf("position after the restart = %v, want the song back at its start", pos)
	}
}

// TestMultiSyncCueAudioRepeatedStartDoesNotRestart keeps a duplicate START
// with no STOP before it from restarting a song already playing.
func TestMultiSyncCueAudioRepeatedStartDoesNotRestart(t *testing.T) {
	trigger, mgr, _, _ := restartTestRig(t)

	sendSequencePacket(trigger, multisync.SyncActionStart)

	if pos := cueSessionPosition(t, mgr); pos < 29*time.Second {
		t.Fatalf("position after a repeated START = %v, want about 30s", pos)
	}
}

// TestMultiSyncCueAudioStartAfterNewerStartDoesNotRestart leaves alone a
// song something else started after the STOP, such as a coordinator
// activation that reached the node before the MultiSync START did.
func TestMultiSyncCueAudioStartAfterNewerStartDoesNotRestart(t *testing.T) {
	trigger, mgr, clk, _ := restartTestRig(t)

	sendSequencePacket(trigger, multisync.SyncActionStop)
	cueActivationTriggerRegistry.set(cueActivationAudioSessionID, audioStartTriggerRecord{
		Trigger: pkgaudio.StartTriggerCoordinator, CueID: "cue-restart",
	})
	clk.advance(time.Millisecond)
	sendSequencePacket(trigger, multisync.SyncActionStart)

	if pos := cueSessionPosition(t, mgr); pos < 29*time.Second {
		t.Fatalf("position after START = %v, want the newer start left playing at about 30s", pos)
	}
}

// TestMultiSyncCueAudioStartAfterCoordinatorRefireDoesNotRestartAgain covers
// an operator re-firing a coordinator-started Cue between FPP's STOP and
// START: the re-fire already started the song over, so START must not.
func TestMultiSyncCueAudioStartAfterCoordinatorRefireDoesNotRestartAgain(t *testing.T) {
	r := newRestartRig(t)
	r.activate(t, "act-first")
	r.clk.advance(30 * time.Second)

	sendSequencePacket(r.trigger, multisync.SyncActionStop)
	r.clk.advance(time.Millisecond)
	r.activate(t, "act-refire")
	r.clk.advance(10 * time.Second)
	sendSequencePacket(r.trigger, multisync.SyncActionStart)

	if pos := cueSessionPosition(t, r.mgr); pos < 9*time.Second || pos > 11*time.Second {
		t.Fatalf("position after START = %v, want the re-fired song left playing at about 10s", pos)
	}
}

// TestMultiSyncCueAudioRestartStartsOnTimeWithoutReloading makes a reload
// cost two seconds: a restart that reloaded the song would miss its start
// and join two seconds in.
func TestMultiSyncCueAudioRestartStartsOnTimeWithoutReloading(t *testing.T) {
	r := newRestartRig(t)
	sendSequencePacket(r.trigger, multisync.SyncActionStart)
	r.clk.advance(30 * time.Second)
	loads := r.engine.loadCount()
	r.engine.setOnLoad(func() { r.media.advance(2 * time.Second) })

	sendSequencePacket(r.trigger, multisync.SyncActionStop)
	r.clk.advance(time.Millisecond)
	sendSequencePacket(r.trigger, multisync.SyncActionOpen)
	r.trigger.waitOpen("wake-up.fseq")
	sendSequencePacket(r.trigger, multisync.SyncActionStart)

	if got := r.engine.loadCount(); got != loads {
		t.Fatalf("engine loads after the restart = %d, want %d: the restart reloaded the song", got, loads)
	}
	if pos := cueSessionPosition(t, r.mgr); pos > 500*time.Millisecond {
		t.Fatalf("position after the restart = %v, want the song back at its start on time", pos)
	}
}

// TestMultiSyncCueAudioRefusedRestartKeepsPlayingAndSaysSo covers a restart
// the audio session refuses: the song keeps playing and the node logs why.
func TestMultiSyncCueAudioRefusedRestartKeepsPlayingAndSaysSo(t *testing.T) {
	r := newRestartRig(t)
	logger, logs := capturingLogger()
	r.trigger.logger = logger
	sendSequencePacket(r.trigger, multisync.SyncActionStart)
	r.clk.advance(30 * time.Second)

	// A command from a later revision leaves every step the restart mints stale.
	future := r.clk.now().Add(time.Hour)
	if out := r.mgr.Seek(context.Background(), cueActivationAudioSessionID, "test-later-seek", pkgaudio.Revision(cueactivation.AudioSessionRevision(future, 0)), 30*time.Second); audioOutcomeFailed(out) {
		t.Fatalf("seek = %+v", out)
	}

	sendSequencePacket(r.trigger, multisync.SyncActionStop)
	r.clk.advance(time.Millisecond)
	sendSequencePacket(r.trigger, multisync.SyncActionStart)

	if pos := cueSessionPosition(t, r.mgr); pos < 29*time.Second {
		t.Fatalf("position after a refused restart = %v, want the song still playing at about 30s", pos)
	}
	if !strings.Contains(logs.String(), "could not start over") {
		t.Fatalf("log = %q, want the refused restart logged", logs.String())
	}
}
