package audio

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// TestRestorePausedRestartPolicyIgnoresBookmark verifies that a paused
// playlist session whose ResumePolicy is "restart" comes back from a
// restart at position 0, not at its bookmarked position — restoreOne's
// Paused branch must gate resolveBookmarkPositionLocked on
// Resume == ResumePolicyResume exactly as its Playing/Preparing sibling
// branch already does. Before the fix, the Paused branch called
// resolveBookmarkPositionLocked unconditionally, so a restart session
// resumed from its old position instead of restarting from 0.
func TestRestorePausedRestartPolicyIgnoresBookmark(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	m := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ctx := context.Background()
	const id = pkgaudio.SessionID("night-session")

	playlist := twoItemPlaylist(t, dir) // Resume: ResumePolicyRestart
	m.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Playlist: pkgaudio.SetField(playlist)})
	m.Start(ctx, id, "inv-start", 2)

	c.advance(3 * time.Second)
	if r := m.Pause(ctx, id, "inv-pause", 3); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("pause unexpectedly refused: %+v", r)
	}
	s, _ := m.get(id)
	s.mu.Lock()
	if s.state != pkgaudio.StatePaused || s.bookmark == nil || s.bookmark.Position <= 0 {
		s.mu.Unlock()
		t.Fatalf("precondition: session should be paused with a positive bookmark; got state=%s bookmark=%+v", s.state, s.bookmark)
	}
	s.mu.Unlock()

	// "Restart": a fresh Manager and a fresh Engine over the same store,
	// matching TestRestartThenResumeRecoversAPausedSession's own rig.
	m2 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	s2, ok := m2.get(id)
	if !ok {
		t.Fatal("session was not restored")
	}
	s2.mu.Lock()
	restoredState, handle := s2.state, s2.handle
	s2.mu.Unlock()
	if restoredState != pkgaudio.StatePaused {
		t.Fatalf("restored state = %q, want paused", restoredState)
	}

	obs, err := m2.engine.Observe(ctx, handle)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.Position != 0 {
		t.Fatalf("restored position = %v, want 0 — a \"restart\" resume policy must never resume from the bookmark", obs.Position)
	}
}

// TestRestoreAllRetiresExpiredBedSession is the acceptance case for a
// session whose owning night session ended while its node was
// unreachable: a session whose Expiry has already passed by the time
// this agent restarts is never restarted, and its persisted record is
// removed rather than left to be retried forever.
func TestRestoreAllRetiresExpiredBedSession(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	m := newTestManagerInDir(dir, c)
	ctx := context.Background()
	const id = pkgaudio.SessionID("night-bg-orphan")

	ref := writeTestAsset(t, m.assetDir, "bed.wav", "asset-bed", []byte("content-bed"))
	startPlaying(t, m, ctx, id, ref, pkgaudio.SourceRoleBackground, pkgaudio.MixPolicyMix)

	rec, ok, err := m.store.Load(id)
	if err != nil || !ok {
		t.Fatalf("Load precondition: ok=%v err=%v", ok, err)
	}
	expired := c.now().Add(-time.Minute)
	rec.Desired.Expiry = &expired
	if err := m.store.Save(id, rec); err != nil {
		t.Fatalf("seed expired record: %v", err)
	}

	m2 := newTestManagerInDir(dir, c)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	if _, ok := m2.get(id); ok {
		t.Fatal("expired session was restored into memory, want retired")
	}
	if _, ok, err := m2.store.Load(id); err != nil || ok {
		t.Fatalf("expired session's persisted record survived retirement: ok=%v err=%v", ok, err)
	}
}

// TestExpiredSessionPlaysPausesAndResumesButIsNeverRestored covers what a
// node audio test relies on: an expiry already passed at start does not end
// the running session, but a restarted agent deletes it.
func TestExpiredSessionPlaysPausesAndResumesButIsNeverRestored(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	m := newTestManagerInDir(dir, c)
	ctx := context.Background()
	const id = pkgaudio.SessionID("node-test")

	ref := writeTestAsset(t, dir, "song.wav", "asset-song", []byte("content-song"))
	wantState := func(step string, want pkgaudio.State) {
		t.Helper()
		s, ok := m.get(id)
		if !ok {
			t.Fatalf("after %s: the session is gone", step)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.state != want {
			t.Fatalf("after %s: state = %s, want %s", step, s.state, want)
		}
	}
	m.Clear(ctx, id, "inv-clear", 1)
	m.Apply(ctx, id, "inv-apply", 2, pkgaudio.ApplyRequest{
		SourceRole: pkgaudio.SetField(pkgaudio.SourceRoleManual),
		Media:      pkgaudio.SetField(ref),
		MixPolicy:  pkgaudio.SetField(pkgaudio.MixPolicyMix),
		Expiry:     pkgaudio.SetField(c.now().Add(time.Millisecond)),
	})
	c.advance(100 * time.Millisecond)
	m.Start(ctx, id, "inv-start", 3)
	wantState("start", pkgaudio.StatePlaying)
	c.advance(100 * time.Millisecond)
	m.Pause(ctx, id, "inv-pause", 4)
	wantState("pause", pkgaudio.StatePaused)
	m.Resume(ctx, id, "inv-resume", 5, nil)
	wantState("resume", pkgaudio.StatePlaying)

	restarted := newTestManagerInDir(dir, c)
	if err := restarted.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}
	if _, ok := restarted.get(id); ok {
		t.Error("the session came back after a restart")
	}
	if _, ok, err := restarted.store.Load(id); err != nil || ok {
		t.Errorf("the stored session survived the restart: ok=%v err=%v", ok, err)
	}
}

// TestRestoreAllNeverRetiresALegacyRecordWithNoExpirySet is ruling 2's
// own required test: a record persisted before Expiry existed decodes
// with it nil, and restore must treat that exactly like "no deadline",
// never like "already expired".
func TestRestoreAllNeverRetiresALegacyRecordWithNoExpirySet(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	m := newTestManagerInDir(dir, c)
	ctx := context.Background()
	const id = pkgaudio.SessionID("night-bg-legacy")

	ref := writeTestAsset(t, m.assetDir, "bed.wav", "asset-bed", []byte("content-bed"))
	startPlaying(t, m, ctx, id, ref, pkgaudio.SourceRoleBackground, pkgaudio.MixPolicyMix)

	rec, ok, err := m.store.Load(id)
	if err != nil || !ok {
		t.Fatalf("Load precondition: ok=%v err=%v", ok, err)
	}
	if rec.Desired.Expiry != nil {
		t.Fatalf("precondition: Expiry = %v, want nil (never set)", rec.Desired.Expiry)
	}

	c.advance(24 * time.Hour) // however much real time passes, absent means never expire.
	m2 := newTestManagerInDir(dir, c)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	s2, ok := m2.get(id)
	if !ok {
		t.Fatal("legacy session with no Expiry ever set was retired, want restored")
	}
	s2.mu.Lock()
	state := s2.state
	s2.mu.Unlock()
	if state != pkgaudio.StatePlaying {
		t.Fatalf("restored state = %q, want playing", state)
	}
}

// TestStartRefusesBookmarkFromADifferentMediaAsset verifies that pausing
// media A, replacing it with media B via a second Apply on the same
// (media, non-playlist) session, and then Start must not resume B from
// A's bookmarked position: [Session.resolveBookmarkPositionLocked] must
// compare the SAME ItemID|AssetID|ContentHash identity
// [Manager.Start] already uses to decide a loaded engine handle is
// stale, not ItemID alone — a media session's ItemID is always the
// constant "media", so an ItemID-only comparison never distinguishes
// one Apply'd asset from another.
func TestStartRefusesBookmarkFromADifferentMediaAsset(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	m := newTestManagerInDir(dir, c)
	ctx := context.Background()
	const id = pkgaudio.SessionID("s1")

	refA := writeTestAsset(t, m.assetDir, "a.wav", "asset-a", []byte("content-a"))
	startPlaying(t, m, ctx, id, refA, pkgaudio.SourceRoleShow, pkgaudio.MixPolicyMix)
	c.advance(1500 * time.Millisecond)

	if r := m.Pause(ctx, id, "inv-pause", 3); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("pause unexpectedly refused: %+v", r)
	}
	s, _ := m.get(id)
	s.mu.Lock()
	if s.bookmark == nil || s.bookmark.Position < 1400*time.Millisecond {
		s.mu.Unlock()
		t.Fatalf("precondition: expected a bookmark near 1.5s, got %+v", s.bookmark)
	}
	s.mu.Unlock()

	refB := writeTestAsset(t, m.assetDir, "b.wav", "asset-b", []byte("content-b"))
	if r := m.Apply(ctx, id, "inv-apply-b", 4, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(refB)}); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("apply B unexpectedly refused: %+v", r)
	}

	// A stale bookmark refuses Start rather than silently seeking into it
	// (Manager.Start's own "Visible and self-healing" comment) and clears
	// itself so the very next Start is not refused forever by the same
	// dead reference — so this asserts the refusal, then starts again.
	if r := m.Start(ctx, id, "inv-start-2", 5); r.Outcome != pkgaudio.OutcomeRefused {
		t.Fatalf("start B against asset-a's bookmark = %+v, want refused (stale bookmark identity)", r)
	}
	if r := m.Start(ctx, id, "inv-start-3", 6); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start B unexpectedly refused after the stale bookmark was cleared: %+v", r)
	}

	s.mu.Lock()
	handle := s.handle
	s.mu.Unlock()
	obs, err := m.engine.Observe(ctx, handle)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.Position != 0 {
		t.Fatalf("position after starting a different asset = %v, want 0 — a bookmark taken against asset-a must never seek asset-b", obs.Position)
	}
}

// releaseCountingEngine wraps [FakeEngine] and counts calls to Release —
// for a test to prove a handle was actually released, not merely
// overwritten by the next Load using the same key.
type releaseCountingEngine struct {
	*FakeEngine
	mu       sync.Mutex
	releases int
}

func (e *releaseCountingEngine) Release(ctx context.Context, handle EngineHandle) error {
	e.mu.Lock()
	e.releases++
	e.mu.Unlock()
	return e.FakeEngine.Release(ctx, handle)
}

func (e *releaseCountingEngine) releaseCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.releases
}

// TestRestoreAllIsIdempotent verifies that calling [Manager.RestoreAll]
// twice on the same Manager — two consecutive crashes during startup, or
// a hot reload — releases the previous in-memory session's engine handle
// before rebuilding it, rather than leaking it, and still leaves exactly
// one session behind in the same state either call alone would produce.
func TestRestoreAllIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	m := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ctx := context.Background()
	const id = pkgaudio.SessionID("s1")

	ref := writeTestAsset(t, dir, "a.wav", "asset-1", []byte("x"))
	m.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{
		SourceRole: pkgaudio.SetField(pkgaudio.SourceRoleShow),
		Media:      pkgaudio.SetField(ref),
	})
	if r := m.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start: unexpectedly refused: %+v", r)
	}

	engine := &releaseCountingEngine{FakeEngine: NewFakeEngine(c.now)}
	m2 := NewManager(engine, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)

	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("first RestoreAll: %v", err)
	}
	s1, ok := m2.get(id)
	if !ok {
		t.Fatal("session was not restored on the first call")
	}
	s1.mu.Lock()
	handle1 := s1.handle
	s1.mu.Unlock()

	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("second RestoreAll: %v", err)
	}
	if engine.releaseCount() == 0 {
		t.Fatal("second RestoreAll never released the first call's engine handle — it leaked")
	}

	s2, ok := m2.get(id)
	if !ok {
		t.Fatal("session missing after the second restore")
	}
	s2.mu.Lock()
	state2, handle2 := s2.state, s2.handle
	s2.mu.Unlock()
	if state2 != pkgaudio.StatePlaying {
		t.Fatalf("state after the second RestoreAll = %q, want Playing", state2)
	}
	// handle2 need not equal handle1: every [Session.engineHandleFor] call
	// mints a unique name (a per-manager counter, never persisted), so the
	// second restore's own fresh prepareLocked call is expected to load
	// under a different one. What must hold is that handle1 is genuinely
	// gone (proving the release above was real, not merely counted) and
	// handle2 is genuinely loaded and addressable, not stale.
	if _, err := m2.engine.Observe(ctx, handle1); err == nil {
		t.Fatalf("the first call's handle %q is still live after the second RestoreAll released it", handle1)
	}
	if _, err := m2.engine.Observe(ctx, handle2); err != nil {
		t.Fatalf("Observe on the session's handle after the second RestoreAll: %v", err)
	}

	m2.mu.Lock()
	count := len(m2.sessions)
	m2.mu.Unlock()
	if count != 1 {
		t.Fatalf("session count after two RestoreAll calls = %d, want 1", count)
	}
}

// TestRestoreAllResetsLTCOwnershipBeforeRebuilding verifies that
// [Manager.RestoreAll] clears any standing LTC ownership before it starts
// rebuilding sessions — a prior run that failed mid-loop can otherwise
// leave ownership pointing at a session identity this run has no way to
// address, permanently blocking every future claim.
func TestRestoreAllResetsLTCOwnershipBeforeRebuilding(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	m := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ctx := context.Background()
	const id = pkgaudio.SessionID("s1")

	ref := writeTestAsset(t, dir, "a.wav", "asset-1", []byte("x"))
	m.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{
		SourceRole: pkgaudio.SetField(pkgaudio.SourceRoleShow),
		Media:      pkgaudio.SetField(ref),
	})
	if r := m.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start: unexpectedly refused: %+v", r)
	}

	m2 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	configureLTC(m2, pkgaudio.LTCFrameRate30, "00:00:00:00")

	// Simulate a prior RestoreAll that failed partway through, leaving
	// ownership pointing at a session identity this run has never heard
	// of — nothing else on this path ever clears it.
	m2.ltc.id, m2.ltc.owned = "stale-owner", true

	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	m2.ltc.mu.Lock()
	owner, owned := m2.ltc.id, m2.ltc.owned
	m2.ltc.mu.Unlock()
	if !owned || owner != id {
		t.Fatalf("LTC ownership after RestoreAll = (id=%q owned=%v), want (id=%q owned=true): a stale claim from a prior failed run must not survive", owner, owned, id)
	}
}

// TestRestoreAllWithNoEngineBoundDoesNotFailPersistedState reproduces the
// node-reboot defect: RestoreAll always runs at agent startup before any
// audio.node binding can arrive over MQTT, so the real production Manager
// is built with a [SwitchableEngine] that has never had Set called on it.
// A restore that hits this "no binding yet" condition must not convert
// the ON-DISK persisted Playing session to Failed — that conversion is
// permanent damage a later binding cannot undo, because
// invalidateActiveSessions skips Failed sessions and nothing retries.
func TestRestoreAllWithNoEngineBoundDoesNotFailPersistedState(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)

	// First "boot": a real, available engine, session reaches Playing,
	// and its Playing record lands on disk.
	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ctx := context.Background()
	const id = pkgaudio.SessionID("reboot-session")

	ref := writeTestAsset(t, dir, "reboot.wav", "asset-reboot", []byte("content-reboot"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start: unexpectedly refused: %+v", r)
	}

	rec, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("precondition: persisted record missing after start: ok=%v err=%v", ok, err)
	}
	if rec.SessionState != pkgaudio.StatePlaying {
		t.Fatalf("precondition: persisted state = %q, want Playing", rec.SessionState)
	}

	// "Reboot": a fresh Manager built with a SwitchableEngine that has
	// never had Set called on it, exactly matching internal/agent/agent.go's
	// real startup ordering (RestoreAll runs before any audio.node binding
	// can arrive).
	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	rec2, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing after RestoreAll: ok=%v err=%v", ok, err)
	}
	if rec2.SessionState == pkgaudio.StateFailed {
		t.Fatalf("persisted state after a no-engine-bound RestoreAll = Failed, want the persisted desired state (Playing) to survive a reboot that happens before an audio.node binding arrives")
	}

	// Before the binding arrives, the session must be left exactly as
	// deferred: still Playing internally, but reporting RestorePending,
	// with no engine handle actually loaded.
	s2, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing from the rebooted manager", id)
	}
	s2.mu.Lock()
	stateBeforeBind, handleLoadedBeforeBind := s2.state, s2.handleLoaded
	s2.mu.Unlock()
	if stateBeforeBind != pkgaudio.StatePlaying {
		t.Fatalf("in-memory state before any binding = %q, want Playing (deferred, not failed)", stateBeforeBind)
	}
	if handleLoadedBeforeBind {
		t.Fatalf("session reports a loaded engine handle before any binding arrived, want none")
	}
	if reported := snapshotFor(t, m2, id).State; reported != pkgaudio.StateRestorePending {
		t.Fatalf("reported state before any binding = %q, want RestorePending", reported)
	}

	// Now the binding arrives, through the same [Manager.RebindEngine]
	// path production code uses (internal/agent/audioengine.go's
	// rebuild), and the deferred restore must actually fire: the session
	// must reach a REAL loaded, playing handle on the newly bound
	// engine, not merely retain its old, undisturbed in-memory state.
	real := NewFakeEngine(c.now)
	m2.RebindEngine(ctx, switchable, real, "audio.node binding delivered")

	// restoreOne (invoked again by the retry) replaces m2.sessions[id]
	// with a fresh *Session, exactly as it does on any restore — the
	// pointer captured before the bind is now stale, so re-fetch it
	// rather than asserting against the old, now-abandoned object.
	s2, ok = m2.get(id)
	if !ok {
		t.Fatalf("session %s missing from the manager after the deferred restore retried", id)
	}
	s2.mu.Lock()
	stateAfterBind, handleLoadedAfterBind, handle := s2.state, s2.handleLoaded, s2.handle
	s2.mu.Unlock()
	if stateAfterBind != pkgaudio.StatePlaying {
		t.Fatalf("in-memory session state after binding an engine = %q, want Playing (a later binding must resume the session, not leave it stuck)", stateAfterBind)
	}
	if !handleLoadedAfterBind {
		t.Fatalf("session has no loaded engine handle after the deferred restore should have fired")
	}
	if _, err := real.Observe(ctx, handle); err != nil {
		t.Fatalf("Observe on the resumed handle: %v (the deferred restore did not actually start playback on the newly bound engine)", err)
	}
}

// TestRestoreAllWithNoEngineBoundStillFailsAGenuineFailure proves "no
// engine bound yet" and "restore genuinely failed" stay distinct: a
// session whose asset is missing must still end up Failed on disk even
// while restoreOne never reaches the engine at all — prepareLocked's own
// ProbeAsset runs before any engine call, so this failure has nothing to
// do with SwitchableEngine's binding state, and deferring it would just
// hide a real defect (a lost asset) as a false "not yet".
func TestRestoreAllWithNoEngineBoundStillFailsAGenuineFailure(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)

	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ctx := context.Background()
	const id = pkgaudio.SessionID("missing-asset-session")

	ref := writeTestAsset(t, dir, "missing.wav", "asset-missing", []byte("content-missing"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start: unexpectedly refused: %+v", r)
	}
	if err := removeTestAsset(dir, "missing.wav"); err != nil {
		t.Fatalf("removeTestAsset: %v", err)
	}

	// "Reboot", same as the sibling test: a fresh Manager, an unbound
	// SwitchableEngine, no audio.node binding has arrived.
	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	rec, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing after RestoreAll: ok=%v err=%v", ok, err)
	}
	if rec.SessionState != pkgaudio.StateFailed {
		t.Fatalf("persisted state after restoring a session with a missing asset = %q, want Failed: a genuine restore failure must still be reported, not silently deferred as \"not yet\"", rec.SessionState)
	}

	m2.mu.Lock()
	_, pending := m2.pendingEngineRestore[id]
	m2.mu.Unlock()
	if pending {
		t.Fatalf("session %s is queued for a deferred retry after a genuine (non-engine-binding) failure, want it left resolved as Failed", id)
	}
}

// TestRebindEngineRetriesDeferredRestoreExactlyOnce proves the deferred
// restore fires exactly once per session: a second RebindEngine after
// the first successful retry must not re-run restoreOne against the
// already-resumed session. Instead the ordinary invalidateActiveSessions
// path handles it, exactly as it would for any other in-flight session
// on a genuine rebind — proving there is no lingering pendingEngineRestore
// entry left to double-fire on.
func TestRebindEngineRetriesDeferredRestoreExactlyOnce(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)

	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ctx := context.Background()
	const id = pkgaudio.SessionID("double-bind-session")

	ref := writeTestAsset(t, dir, "double.wav", "asset-double", []byte("content-double"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start: unexpectedly refused: %+v", r)
	}

	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}
	m2.mu.Lock()
	_, pendingBeforeBind := m2.pendingEngineRestore[id]
	m2.mu.Unlock()
	if !pendingBeforeBind {
		t.Fatalf("session %s not queued for deferred restore before any binding, want it pending", id)
	}

	first := NewFakeEngine(c.now)
	m2.RebindEngine(ctx, switchable, first, "first audio.node binding")

	m2.mu.Lock()
	_, pendingAfterFirstBind := m2.pendingEngineRestore[id]
	m2.mu.Unlock()
	if pendingAfterFirstBind {
		t.Fatalf("session %s still queued for deferred restore after the first bind resolved it, want it cleared", id)
	}

	s2, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing after the first bind", id)
	}
	s2.mu.Lock()
	stateAfterFirstBind, handleLoadedAfterFirstBind := s2.state, s2.handleLoaded
	s2.mu.Unlock()
	if stateAfterFirstBind != pkgaudio.StatePlaying || !handleLoadedAfterFirstBind {
		t.Fatalf("state after first bind = (state=%s handleLoaded=%v), want (Playing, true)", stateAfterFirstBind, handleLoadedAfterFirstBind)
	}

	// A second, genuine rebind: the session now has a real handle on
	// "first", so the ordinary invalidateActiveSessions path must fail
	// it as a route change — not restoreOne being invoked a second time
	// against a session that was never deferred on this bind.
	second := NewFakeEngine(c.now)
	m2.RebindEngine(ctx, switchable, second, RebindReasonEngineRebind)

	s2.mu.Lock()
	stateAfterSecondBind, faultAfterSecondBind := s2.state, s2.fault
	s2.mu.Unlock()
	if stateAfterSecondBind != pkgaudio.StateFailed || faultAfterSecondBind != pkgaudio.FaultRouteChanged {
		t.Fatalf("state after a second, genuine rebind = (state=%s fault=%s), want (Failed, %s): the ordinary invalidate-on-rebind path, not a re-fired deferred restore", stateAfterSecondBind, faultAfterSecondBind, pkgaudio.FaultRouteChanged)
	}

	m2.mu.Lock()
	pendingCount := len(m2.pendingEngineRestore)
	m2.mu.Unlock()
	if pendingCount != 0 {
		t.Fatalf("pendingEngineRestore has %d entries after the second bind, want 0 (nothing left to retry twice)", pendingCount)
	}
}

// TestRestoreAllWithNoEngineBoundDefersAPausedSession is the Paused
// branch's own copy of
// TestRestoreAllWithNoEngineBoundDoesNotFailPersistedState: restoreOne's
// Paused branch has its own, separate prepareLocked call and its own
// no-binding check, so a Paused session's persisted record must survive
// a reboot before any binding arrives exactly as a Playing one does, and
// must actually resume (Paused, with a loaded handle) once the binding
// lands.
func TestRestoreAllWithNoEngineBoundDefersAPausedSession(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)

	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ctx := context.Background()
	const id = pkgaudio.SessionID("paused-reboot-session")

	playlist := twoItemPlaylist(t, dir)
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Playlist: pkgaudio.SetField(playlist)})
	m1.Start(ctx, id, "inv-start", 2)
	c.advance(3 * time.Second)
	if r := m1.Pause(ctx, id, "inv-pause", 3); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("pause unexpectedly refused: %+v", r)
	}

	rec, ok, err := store.Load(id)
	if err != nil || !ok || rec.SessionState != pkgaudio.StatePaused {
		t.Fatalf("precondition: persisted state = %q ok=%v err=%v, want Paused", rec.SessionState, ok, err)
	}

	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	rec2, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing after RestoreAll: ok=%v err=%v", ok, err)
	}
	if rec2.SessionState == pkgaudio.StateFailed {
		t.Fatalf("persisted state after a no-engine-bound RestoreAll of a Paused session = Failed, want the persisted desired state (Paused) to survive")
	}

	// Before the binding arrives, this session must report RestorePending
	// too, not the persisted Paused: nothing is actually playing, and the
	// Playing-branch defect (silently reporting the persisted state
	// verbatim) applies identically here. The persisted record and the
	// in-memory s.state both stay Paused throughout — only the reported
	// snapshot changes — matching the Playing branch's own split.
	sBeforeBind, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing from the rebooted manager", id)
	}
	sBeforeBind.mu.Lock()
	stateBeforeBind := sBeforeBind.state
	sBeforeBind.mu.Unlock()
	if stateBeforeBind != pkgaudio.StatePaused {
		t.Fatalf("in-memory state before any binding = %q, want Paused (never itself set to RestorePending)", stateBeforeBind)
	}
	if reported := snapshotFor(t, m2, id).State; reported != pkgaudio.StateRestorePending {
		t.Fatalf("reported state before any binding = %q, want RestorePending", reported)
	}

	real := NewFakeEngine(c.now)
	m2.RebindEngine(ctx, switchable, real, "audio.node binding delivered")

	s2, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing after the deferred restore retried", id)
	}
	s2.mu.Lock()
	state, handleLoaded, handle := s2.state, s2.handleLoaded, s2.handle
	s2.mu.Unlock()
	if state != pkgaudio.StatePaused {
		t.Fatalf("in-memory state after binding an engine = %q, want Paused", state)
	}
	if !handleLoaded {
		t.Fatalf("session has no loaded engine handle after the deferred restore should have fired")
	}
	if _, err := real.Observe(ctx, handle); err != nil {
		t.Fatalf("Observe on the resumed handle: %v (the deferred restore did not actually reload the Paused session on the newly bound engine)", err)
	}
}

// TestRebindEngineConcurrentBindingsNeverPersistAnUnexplainedFailure
// reproduces the concurrency defect an adversarial review found in the
// first version of this fix: RebindEngine's invalidate/Set/retry was
// not one atomic operation, so two audio.node.configure commands
// delivered back to back (genuinely concurrent — MQTT dispatches each
// inbound command on its own goroutine) could interleave. One call's
// invalidateActiveSessions could run against a pre-swap snapshot while
// a second call's retry started a deferred session against the WRONG
// engine, and that session's own Start then failed against an engine
// that never saw its handle — persisting Failed with NO fault recorded
// (fault=none, reason=""), which is worse evidence than the original
// defect: an operator sees a dead session with no explanation at all.
//
// A LEGITIMATE two-binding sequence can still end a session Failed
// (recorded, not fixed, as a pre-existing rebind contract — see
// TestRebindEngineRetriesDeferredRestoreExactlyOnce and this package's
// PR description), but that path always goes through
// invalidateActiveSessions, which always calls setFaultLocked with
// [pkgaudio.FaultRouteChanged] and a real reason. So Failed with
// Fault == FaultNone is never legitimate — it is exactly the race
// signature. This test asserts that signature never appears across many
// concurrent-binding iterations, run under go test -race to also catch
// the underlying data race directly.
func TestRebindEngineConcurrentBindingsNeverPersistAnUnexplainedFailure(t *testing.T) {
	const iterations = 300
	const concurrentBindings = 12

	for iter := 0; iter < iterations; iter++ {
		dir := t.TempDir()
		c := newClock(time.Now())
		store := NewFileSessionStore(dir)
		ctx := context.Background()

		ids := []pkgaudio.SessionID{"s1", "s2", "s3"}
		m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
		for _, id := range ids {
			ref := writeTestAsset(t, dir, string(id)+fmt.Sprintf("-%d.wav", iter), "asset-"+string(id), []byte("content-"+string(id)))
			m1.Apply(ctx, id, pkgaudio.InvocationID(string(id)+"-apply"), 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
			if r := m1.Start(ctx, id, pkgaudio.InvocationID(string(id)+"-start"), 2); r.Outcome == pkgaudio.OutcomeRefused {
				t.Fatalf("iter %d: start for %s unexpectedly refused: %+v", iter, id, r)
			}
		}

		switchable := NewSwitchableEngine()
		m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
		if err := m2.RestoreAll(ctx); err != nil {
			t.Fatalf("iter %d: RestoreAll: %v", iter, err)
		}

		var wg sync.WaitGroup
		for i := 0; i < concurrentBindings; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				m2.RebindEngine(ctx, switchable, NewFakeEngine(c.now), fmt.Sprintf("concurrent binding %d", i))
			}(i)
		}
		wg.Wait()

		for _, id := range ids {
			rec, ok, err := store.Load(id)
			if err != nil || !ok {
				t.Fatalf("iter %d: persisted record missing for %s: ok=%v err=%v", iter, id, ok, err)
			}
			if rec.SessionState == pkgaudio.StateFailed && rec.Fault == pkgaudio.FaultNone {
				t.Fatalf("iter %d: session %s persisted as Failed with no fault (fault=%q reason=%q) — this is the interleaved-engine race signature, never a legitimate rebind invalidation", iter, id, rec.Fault, rec.FaultReason)
			}
		}
	}
}

// gatedLoadEngine wraps [FakeEngine] so a test can pause a Load call
// mid-flight (after the wrapped engine's own Load has actually
// succeeded) without holding any lock the test itself needs — unlike
// gating inside a real restoreOne call, which runs entirely under the
// session's own s.mu, so a second goroutine trying to inspect that same
// session (as invalidateActiveSessions does) would deadlock rather than
// race. That structural fact is itself why a full end-to-end race
// reproduction between two concurrent RebindEngine calls is not
// attempted here: any real interleaving window is either already
// serialized by a lock the mutex-under-test does not need to duplicate
// (session-level s.mu, or the pendingEngineRestore drain under m.mu),
// or requires reproducing a window of a few pure allocations with
// nothing to gate on. What IS directly testable, and is the actual
// property rebindMu exists to guarantee, is that no other RebindEngine
// call's body can make ANY progress — not even past
// invalidateActiveSessions — while this one is still inside
// retryDeferredRestores. That is what this test checks, via
// sync.Mutex.TryLock on the SAME rebindMu the production code uses
// (this file is in package audio, so rebindMu is reachable directly).
type gatedLoadEngine struct {
	*FakeEngine
	loadReached chan struct{}
	release     chan struct{}
}

func newGatedLoadEngine(now func() time.Time) *gatedLoadEngine {
	return &gatedLoadEngine{FakeEngine: NewFakeEngine(now), loadReached: make(chan struct{}), release: make(chan struct{})}
}

func (e *gatedLoadEngine) Load(ctx context.Context, handle EngineHandle, media pkgaudio.MediaRef, duration time.Duration) (EngineObservation, error) {
	obs, err := e.FakeEngine.Load(ctx, handle, media, duration)
	if err == nil {
		close(e.loadReached)
		<-e.release
	}
	return obs, err
}

// TestRebindEngineHoldsRebindMuAcrossItsWholeBody proves rebindMu is
// still held partway through RebindEngine's retryDeferredRestores step
// — deep inside the critical section, well after invalidateActiveSessions
// and engine.Set have already run — not merely across the first line or
// two. A goroutine holds RebindEngine paused (via gatedLoadEngine) at
// exactly that point; the test then calls rebindMu.TryLock() itself: it
// must fail, proving the mutex is genuinely still held, not merely
// acquired-and-released early. Without rebindMu (asserted below by
// reverting it), TryLock succeeds while RebindEngine is still paused —
// this fails.
func TestRebindEngineHoldsRebindMuAcrossItsWholeBody(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	ctx := context.Background()
	const id = pkgaudio.SessionID("mutex-proof-session")

	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ref := writeTestAsset(t, dir, "mutex-proof.wav", "asset-mutex-proof", []byte("content-mutex-proof"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start unexpectedly refused: %+v", r)
	}

	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	gated := newGatedLoadEngine(c.now)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m2.RebindEngine(ctx, switchable, gated, "binding under test")
	}()

	<-gated.loadReached // RebindEngine is now paused inside retryDeferredRestores, deep past invalidate+Set.
	if m2.rebindMu.TryLock() {
		m2.rebindMu.Unlock()
		close(gated.release)
		<-done
		t.Fatal("rebindMu.TryLock() succeeded while a RebindEngine call was still paused mid-retry — the mutex is not held across the whole body")
	}
	close(gated.release)
	<-done
}

// TestStartDuringBootWindowRefusesRatherThanFails proves Manager.Start
// treats "no engine bound yet" as a refusal, not a permanent failure,
// for a session that never went through restoreOne at all — a fresh
// session Applied and Started while this node has not yet received its
// audio.node binding, the same boot window restoreOne's own deferral
// exists for. Before this fix, Start's own prepareLocked/engine.Start
// failure paths were untouched by the rest of this change: they set
// StateFailed and dispatch always persists after exec(), so the
// persisted record was overwritten with Failed even though
// pendingEngineRestore still held the session — the retry that
// eventually ran found Failed on disk, fell through restoreOne's
// switch, and did nothing.
func TestStartDuringBootWindowRefusesRatherThanFails(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	switchable := NewSwitchableEngine()
	m := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ctx := context.Background()
	const id = pkgaudio.SessionID("boot-window-session")

	ref := writeTestAsset(t, dir, "boot.wav", "asset-boot", []byte("content-boot"))
	m.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})

	r := m.Start(ctx, id, "inv-start", 2)
	if r.Outcome != pkgaudio.OutcomeRefused {
		t.Fatalf("Start outcome with no engine bound = %s (reason=%q), want Refused", r.Outcome, r.Reason)
	}

	rec, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing: ok=%v err=%v", ok, err)
	}
	if rec.SessionState == pkgaudio.StateFailed {
		t.Fatalf("persisted state after Start with no engine bound = Failed, want the pre-Start state to survive so the pending retry can still resume it")
	}

	s, ok := m.get(id)
	if !ok {
		t.Fatalf("session %s missing", id)
	}
	s.mu.Lock()
	state := s.state
	s.mu.Unlock()
	if state == pkgaudio.StateFailed {
		t.Fatalf("in-memory state after Start with no engine bound = Failed, want it left unchanged")
	}

	// Now bind: a real command retried after the binding arrives must
	// actually reach Playing with a loaded handle. The reported OUTCOME
	// is Unconfirmable, not Started — FakeEngine.Available() always
	// reports false (see FakeEngineUnavailableReason), so
	// gateAvailability rewrites every successful outcome the same way
	// every other test against FakeEngine observes; the state machine's
	// own internal state is what proves this actually worked.
	real := NewFakeEngine(c.now)
	m.RebindEngine(ctx, switchable, real, "audio.node binding delivered")
	if r := m.Start(ctx, id, "inv-start-2", 3); r.Outcome != pkgaudio.OutcomeUnconfirmable {
		t.Fatalf("Start after binding = %s (reason=%q), want Unconfirmable (FakeEngine is never Available)", r.Outcome, r.Reason)
	}
	s.mu.Lock()
	stateAfterBind, handleLoadedAfterBind, handle := s.state, s.handleLoaded, s.handle
	s.mu.Unlock()
	if stateAfterBind != pkgaudio.StatePlaying || !handleLoadedAfterBind {
		t.Fatalf("state after Start following a binding = (state=%s handleLoaded=%v), want (Playing, true)", stateAfterBind, handleLoadedAfterBind)
	}
	if _, err := real.Observe(ctx, handle); err != nil {
		t.Fatalf("Observe on the started handle: %v (Start after binding did not actually drive the new engine)", err)
	}
}

// startAlwaysFailsEngine wraps [FakeEngine] so Load succeeds normally
// (registering the handle) but every Start always fails with a fixed,
// non-sentinel error, modeling a genuine engine refusal during a retry,
// as opposed to [ErrNoEngineBinding]. [FakeEngine.InjectFailure] cannot
// express this on its own: it is a one-shot arm-on-any-call, and Load
// (which restoreOne calls first) would consume it before Start ever ran.
// Unconditional on the handle: both this type's callers restore exactly
// one session, so there is never a second handle whose Start must
// succeed, and the exact handle name is not predictable here since every
// [Session.engineHandleFor] call now mints a unique one.
type startAlwaysFailsEngine struct {
	*FakeEngine
	err error
}

func (e *startAlwaysFailsEngine) Start(ctx context.Context, handle EngineHandle, position time.Duration) (EngineObservation, error) {
	return EngineObservation{}, e.err
}

// loadAlwaysFailsEngine wraps [FakeEngine] so every Load always fails
// with a fixed error, modeling a real engine that refuses to build (no
// advertised probe evidence, say) regardless of which handle it is asked
// to load. Unconditional on the handle for the same reason
// [startAlwaysFailsEngine] is: its callers each restore exactly one
// session, and the exact handle name is not predictable here since every
// [Session.engineHandleFor] call now mints a unique one.
type loadAlwaysFailsEngine struct {
	*FakeEngine
	err error
}

func (e *loadAlwaysFailsEngine) Load(ctx context.Context, handle EngineHandle, media pkgaudio.MediaRef, duration time.Duration) (EngineObservation, error) {
	return EngineObservation{}, e.err
}

// TestRebindEngineRetryStartFailureRequeuesInsteadOfFailing proves
// Must-fix-1b: a Start failure during a deferred-restore retry that is
// NOT ErrNoEngineBinding (a genuine engine refusal) re-queues the
// session in pendingEngineRestore rather than persisting Failed —
// deliberately conservative, since a session resuming in the very call
// that just bound a new engine is not where this package makes a single
// failed attempt permanent.
func TestRebindEngineRetryStartFailureRequeuesInsteadOfFailing(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	ctx := context.Background()
	const id = pkgaudio.SessionID("retry-start-failure-session")

	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ref := writeTestAsset(t, dir, "retry-fail.wav", "asset-retry-fail", []byte("content-retry-fail"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start unexpectedly refused: %+v", r)
	}

	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	failingEngine := &startAlwaysFailsEngine{
		FakeEngine: NewFakeEngine(c.now),
		err:        errWrap(pkgaudio.ErrEngineFreeze),
	}
	m2.RebindEngine(ctx, switchable, failingEngine, "binding with a broken engine")

	rec, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing: ok=%v err=%v", ok, err)
	}
	if rec.SessionState == pkgaudio.StateFailed {
		t.Fatalf("persisted state after a genuine retry-path Start failure = Failed, want it left as Playing and re-queued instead")
	}

	m2.mu.Lock()
	_, pending := m2.pendingEngineRestore[id]
	m2.mu.Unlock()
	if !pending {
		t.Fatalf("session %s not re-queued in pendingEngineRestore after a genuine retry-path Start failure", id)
	}

	s, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing", id)
	}
	s.mu.Lock()
	fault, faultReason := s.fault, s.faultReason
	s.mu.Unlock()
	if fault == pkgaudio.FaultNone {
		t.Fatalf("session fault after a genuine retry-path Start failure = none, want a real reason recorded (got reason=%q)", faultReason)
	}
}

// TestRestoreAllPlayingStartFailureRecordsAFault proves the Playing/
// Preparing branch's own engine.Start failure sets a fault, matching
// the Paused branch's own long-standing practice — the asymmetry an
// adversarial review found: before this fix, a Playing session whose
// Start failed during restore persisted Failed with Fault == FaultNone,
// which is worse evidence than no fix at all, since an operator sees a
// dead session with no explanation.
func TestRestoreAllPlayingStartFailureRecordsAFault(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	ctx := context.Background()
	const id = pkgaudio.SessionID("playing-start-failure-session")

	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ref := writeTestAsset(t, dir, "playing-fail.wav", "asset-playing-fail", []byte("content-playing-fail"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start unexpectedly refused: %+v", r)
	}

	failingEngine := &startAlwaysFailsEngine{
		FakeEngine: NewFakeEngine(c.now),
		err:        errWrap(pkgaudio.ErrEngineFreeze),
	}
	m2 := NewManager(failingEngine, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	rec, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing: ok=%v err=%v", ok, err)
	}
	if rec.SessionState != pkgaudio.StateFailed {
		t.Fatalf("persisted state after a genuine Start failure = %q, want Failed", rec.SessionState)
	}
	if rec.Fault == pkgaudio.FaultNone {
		t.Fatalf("persisted fault after a genuine Start failure = none, want a real fault recorded (reason=%q)", rec.FaultReason)
	}
}

// TestDeferredRestoreSetsADeliberateFault proves a session
// deferRestoreLocked defers reports WHY it is not actually driving
// audio, deliberately (queueForRetryLocked's own setFaultLocked call),
// not merely because prepareLocked's internal fault-setting happened to
// leave one behind on its way out. In-memory only: nothing is persisted
// on this path (see TestRestoreAllWithNoEngineBoundDoesNotFailPersistedState),
// so the fault is read from the live session, not the store.
func TestDeferredRestoreSetsADeliberateFault(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	ctx := context.Background()
	const id = pkgaudio.SessionID("deferred-fault-session")

	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ref := writeTestAsset(t, dir, "deferred-fault.wav", "asset-deferred-fault", []byte("content-deferred-fault"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start unexpectedly refused: %+v", r)
	}

	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	s, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing after RestoreAll", id)
	}
	s.mu.Lock()
	state, fault, faultReason := s.state, s.fault, s.faultReason
	s.mu.Unlock()
	if state != pkgaudio.StatePlaying {
		t.Fatalf("in-memory state after a deferred restore = %q, want Playing (never itself set to RestorePending)", state)
	}
	if reported := snapshotFor(t, m2, id).State; reported != pkgaudio.StateRestorePending {
		t.Fatalf("reported state after a deferred restore = %q, want RestorePending", reported)
	}
	if fault == pkgaudio.FaultNone {
		t.Fatalf("in-memory fault after a deferred restore = none, want a deliberate reason recorded")
	}
	if faultReason == "" {
		t.Fatalf("in-memory fault reason after a deferred restore is empty, want a deliberate explanation")
	}
}

// TestDeferredRestoreSurvivesAnEngineThatRefusesToBuild reproduces a
// node-reboot defect: the retained audio.node binding can be
// redelivered before discovery has published probe evidence for that
// route, so the newly bound engine correctly refuses to build (a real
// error, never [ErrNoEngineBinding]). Before the fix, restoreOne's
// prepareLocked-failure branch went straight to Failed regardless of
// retry, so that refusal permanently consumed the pending restore, and
// a later binding, one discovery had actually run against, could never
// resume the session. The restore must be triggered by an engine
// actually becoming available, not merely by a binding arriving.
func TestDeferredRestoreSurvivesAnEngineThatRefusesToBuild(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	ctx := context.Background()
	const id = pkgaudio.SessionID("refused-build-session")

	a := writeTestAsset(t, dir, "refused-build.wav", "asset-refused-build", []byte("content-refused-build"))
	playlist := pkgaudio.PlaylistRef{
		OwnerKind: "show", OwnerID: string(id), OwnerRevision: 1,
		Repeat: pkgaudio.RepeatNone, Resume: pkgaudio.ResumePolicyResume,
		RequestedTransition: pkgaudio.ItemTransitionSequential,
		Items:               []pkgaudio.PlaylistItem{{ItemID: "item-a", Index: 0, Media: a}},
	}

	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Playlist: pkgaudio.SetField(playlist)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start: unexpectedly refused: %+v", r)
	}
	c.advance(3 * time.Second)

	// "Reboot": a fresh Manager, an unbound SwitchableEngine, no
	// audio.node binding has arrived yet.
	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}
	m2.mu.Lock()
	_, pendingBeforeBind := m2.pendingEngineRestore[id]
	m2.mu.Unlock()
	if !pendingBeforeBind {
		t.Fatalf("session %s not queued for deferred restore before any binding, want it pending", id)
	}

	// The retained audio.node binding is redelivered before discovery
	// has published probe evidence: the newly bound engine correctly
	// refuses to build.
	unavailable := &loadAlwaysFailsEngine{
		FakeEngine: NewFakeEngine(c.now),
		err:        fmt.Errorf("gstengine: engine is not available: this node has no advertised probe evidence"),
	}
	m2.RebindEngine(ctx, switchable, unavailable, "audio.node binding delivered before probe evidence")

	rec, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing after the refused bind: ok=%v err=%v", ok, err)
	}
	if rec.SessionState == pkgaudio.StateFailed {
		t.Fatalf("persisted state after an engine that refuses to build = Failed, want the session left pending for a later binding")
	}
	m2.mu.Lock()
	_, pendingAfterRefusal := m2.pendingEngineRestore[id]
	m2.mu.Unlock()
	if !pendingAfterRefusal {
		t.Fatalf("session %s not queued for deferred restore after the engine refused to build, want it still pending: a binding that fails to build must not consume the pending restore", id)
	}

	// The build refusal must not leave the session reporting the
	// persisted Playing either: it is still not actually driving audio.
	sAfterRefusal, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing after the refused bind", id)
	}
	sAfterRefusal.mu.Lock()
	stateAfterRefusal := sAfterRefusal.state
	sAfterRefusal.mu.Unlock()
	if stateAfterRefusal != pkgaudio.StatePlaying {
		t.Fatalf("in-memory state after a build refusal = %q, want Playing (re-queued, never itself set to RestorePending)", stateAfterRefusal)
	}
	if reported := snapshotFor(t, m2, id).State; reported != pkgaudio.StateRestorePending {
		t.Fatalf("reported state after a build refusal = %q, want RestorePending (re-queued, not reported Playing)", reported)
	}

	// A later audio.node push, once discovery has actually run: the
	// engine builds successfully.
	available := NewFakeEngine(c.now)
	m2.RebindEngine(ctx, switchable, available, "audio.node binding delivered after probe evidence")

	s2, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing after the successful bind", id)
	}
	s2.mu.Lock()
	state, handleLoaded, gotHandle := s2.state, s2.handleLoaded, s2.handle
	s2.mu.Unlock()
	if state != pkgaudio.StatePlaying {
		t.Fatalf("in-memory state after an engine finally became available = %q, want Playing", state)
	}
	if !handleLoaded {
		t.Fatalf("session has no loaded engine handle after the deferred restore should have fired")
	}
	if _, err := available.Observe(ctx, gotHandle); err != nil {
		t.Fatalf("Observe on the resumed handle: %v (a session playing before a reboot must end up playing once an engine actually becomes available)", err)
	}
}

// TestDeferredRestoreOfAPausedSessionSurvivesAnEngineThatRefusesToBuild
// is the Paused branch's own copy of
// TestDeferredRestoreSurvivesAnEngineThatRefusesToBuild: restoreOne's
// Paused branch has its own, separate prepareLocked call and its own
// retry-vs-fail decision on a build refusal, so a build refusal there
// must equally re-queue the pending restore rather than consume it.
func TestDeferredRestoreOfAPausedSessionSurvivesAnEngineThatRefusesToBuild(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	ctx := context.Background()
	const id = pkgaudio.SessionID("refused-build-paused-session")

	playlist := twoItemPlaylist(t, dir)
	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Playlist: pkgaudio.SetField(playlist)})
	m1.Start(ctx, id, "inv-start", 2)
	c.advance(3 * time.Second)
	if r := m1.Pause(ctx, id, "inv-pause", 3); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("pause unexpectedly refused: %+v", r)
	}

	rec, ok, err := store.Load(id)
	if err != nil || !ok || rec.SessionState != pkgaudio.StatePaused {
		t.Fatalf("precondition: persisted state = %q ok=%v err=%v, want Paused", rec.SessionState, ok, err)
	}

	// "Reboot": a fresh Manager, an unbound SwitchableEngine.
	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}
	m2.mu.Lock()
	_, pendingBeforeBind := m2.pendingEngineRestore[id]
	m2.mu.Unlock()
	if !pendingBeforeBind {
		t.Fatalf("session %s not queued for deferred restore before any binding, want it pending", id)
	}

	// The retained audio.node binding is redelivered before discovery
	// has published probe evidence: the newly bound engine correctly
	// refuses to build.
	unavailable := &loadAlwaysFailsEngine{
		FakeEngine: NewFakeEngine(c.now),
		err:        fmt.Errorf("gstengine: engine is not available: this node has no advertised probe evidence"),
	}
	m2.RebindEngine(ctx, switchable, unavailable, "audio.node binding delivered before probe evidence")

	rec2, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing after the refused bind: ok=%v err=%v", ok, err)
	}
	if rec2.SessionState == pkgaudio.StateFailed {
		t.Fatalf("persisted state after an engine that refuses to build = Failed, want the session left pending for a later binding")
	}
	m2.mu.Lock()
	_, pendingAfterRefusal := m2.pendingEngineRestore[id]
	m2.mu.Unlock()
	if !pendingAfterRefusal {
		t.Fatalf("session %s not queued for deferred restore after the engine refused to build, want it still pending: a binding that fails to build must not consume the pending restore", id)
	}

	// The build refusal must not leave the session reporting the
	// persisted Paused either: it is still not actually driving audio.
	sAfterRefusal, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing after the refused bind", id)
	}
	sAfterRefusal.mu.Lock()
	stateAfterRefusal := sAfterRefusal.state
	sAfterRefusal.mu.Unlock()
	if stateAfterRefusal != pkgaudio.StatePaused {
		t.Fatalf("in-memory state after a build refusal = %q, want Paused (re-queued, never itself set to RestorePending)", stateAfterRefusal)
	}
	if reported := snapshotFor(t, m2, id).State; reported != pkgaudio.StateRestorePending {
		t.Fatalf("reported state after a build refusal = %q, want RestorePending (re-queued, not reported Paused)", reported)
	}

	// A later audio.node push, once discovery has actually run: the
	// engine builds successfully.
	available := NewFakeEngine(c.now)
	m2.RebindEngine(ctx, switchable, available, "audio.node binding delivered after probe evidence")

	s2, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing after the successful bind", id)
	}
	s2.mu.Lock()
	state, handleLoaded, gotHandle := s2.state, s2.handleLoaded, s2.handle
	s2.mu.Unlock()
	if state != pkgaudio.StatePaused {
		t.Fatalf("in-memory state after an engine finally became available = %q, want Paused", state)
	}
	if !handleLoaded {
		t.Fatalf("session has no loaded engine handle after the deferred restore should have fired")
	}
	if _, err := available.Observe(ctx, gotHandle); err != nil {
		t.Fatalf("Observe on the resumed handle: %v (a paused session must end up resumed on the engine once one actually becomes available)", err)
	}
}

// TestQueuedRestoreCommandDuringPendingWindowMustNotCorruptPersistedState
// reproduces a defect a review found in this package's own restore-
// pending reporting: an earlier version of queueForRetryLocked set
// s.state itself to StateRestorePending while a restore was queued, and
// [Session.dispatch] persists after every accepted command (including a
// refusal) via [Session.persistedLocked], which writes s.state verbatim.
// Any command reaching a pending session -- an ordinary Apply, say --
// therefore burned "restore_pending" onto the on-disk record
// permanently: [Manager.restoreOne]'s own switch has no case for that
// value, so a LATER reboot with a real engine available neither resumes
// the session nor fails it -- it is silently abandoned. This is the same
// class of failure (a reboot destroying persisted session state) this
// whole cluster of audio work exists to have fixed.
//
// Before the fix, this test's final assertions see
// state=StateRestorePending, handleLoaded=false at "boot 3" where they
// must see Playing, true: the corrupted record reaches restoreOne's
// switch, matches no case, and the session is neither restored nor
// re-queued.
func TestQueuedRestoreCommandDuringPendingWindowMustNotCorruptPersistedState(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	ctx := context.Background()
	const id = pkgaudio.SessionID("pending-window-command-session")

	// "Boot 1": a real, available engine, session reaches Playing, its
	// Playing record lands on disk.
	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ref := writeTestAsset(t, dir, "pending-window.wav", "asset-pending-window", []byte("content-pending-window"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start: unexpectedly refused: %+v", r)
	}

	// "Boot 2": no audio.node binding has arrived yet -- the restore
	// defers, and this session's id lands in m.pendingEngineRestore.
	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll (boot 2): %v", err)
	}

	// A command reaches this session WHILE the restore is still pending --
	// an ordinary operator Apply, accepted and executed like any other.
	// This is exactly Session.dispatch's own persist-after-every-
	// accepted-command contract; it must not be special-cased away by
	// this session's temporary pending status.
	if r := m2.Apply(ctx, id, "inv-during-pending", 3, pkgaudio.ApplyRequest{}); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("apply during the pending window: unexpectedly refused: %+v", r)
	}

	rec, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing after the apply: ok=%v err=%v", ok, err)
	}
	if err := rec.SessionState.Validate(); err != nil {
		t.Fatalf("persisted state after a command during the pending window = %q, which is not even a valid audio.State: %v", rec.SessionState, err)
	}
	if rec.SessionState != pkgaudio.StatePlaying {
		t.Fatalf("persisted state after a command during the pending window = %q, want Playing (this session's actual state before the reboot, untouched by the pending report)", rec.SessionState)
	}

	// "Boot 3": a real, available engine finally arrives. A session whose
	// persisted record survived the pending window intact must resume
	// exactly as it would have if no command had ever reached it during
	// that window.
	real := NewFakeEngine(c.now)
	m3 := NewManager(real, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m3.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll (boot 3): %v", err)
	}
	s3, ok := m3.get(id)
	if !ok {
		t.Fatalf("session %s missing from boot 3's manager -- abandoned, not restored and not failed", id)
	}
	s3.mu.Lock()
	state, handleLoaded, handle := s3.state, s3.handleLoaded, s3.handle
	s3.mu.Unlock()
	if state != pkgaudio.StatePlaying {
		t.Fatalf("in-memory state at boot 3 = %q, want Playing: a command during the pending window must never change what a later, real reboot resumes to", state)
	}
	if !handleLoaded {
		t.Fatalf("session has no loaded engine handle at boot 3 -- the persisted state was corrupted, so restoreOne's switch never even attempted a restore")
	}
	if _, err := real.Observe(ctx, handle); err != nil {
		t.Fatalf("Observe on the resumed handle at boot 3: %v (the session must actually be driving the engine, not merely reporting Playing)", err)
	}
}

// TestDuckReleaseDuringPendingWindowMustNotCorruptPersistedState
// reproduces the second vector a review flagged for the same class of
// defect TestQueuedRestoreCommandDuringPendingWindowMustNotCorruptPersistedState
// covers: [Manager.removeDuckerLocked] calls persistBestEffortLocked
// unconditionally whenever a ducking session's set changes, reached from
// [Manager.restoreDucked] with NO operator command at all -- the
// natural-completion watcher (RunWatcher/watchTick) calls it the moment
// a DIFFERENT session (the one that was ducking this one) completes. A
// session with a restore still queued must survive that release exactly
// as it survives an operator command reaching it directly.
func TestDuckReleaseDuringPendingWindowMustNotCorruptPersistedState(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Now())
	store := NewFileSessionStore(dir)
	ctx := context.Background()
	const id = pkgaudio.SessionID("ducked-pending-session")
	const duckerID = pkgaudio.SessionID("ducker-session")

	// "Boot 1": id reaches Playing and is (synthetically) ducked by
	// duckerID; its own persisted record lands on disk carrying
	// DuckedByAll=[duckerID].
	m1 := NewManager(NewFakeEngine(c.now), store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	ref := writeTestAsset(t, dir, "ducked-pending.wav", "asset-ducked-pending", []byte("content-ducked-pending"))
	m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(ref)})
	if r := m1.Start(ctx, id, "inv-start", 2); r.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("start: unexpectedly refused: %+v", r)
	}
	s1, ok := m1.get(id)
	if !ok {
		t.Fatalf("session %s missing on boot 1", id)
	}
	s1.mu.Lock()
	s1.duckedByAll = map[pkgaudio.SessionID]struct{}{duckerID: {}}
	s1.persistBestEffortLocked("test setup: simulate an active duck")
	s1.mu.Unlock()

	// "Boot 2": no audio.node binding yet -- the restore defers, and id
	// lands in m.pendingEngineRestore.
	switchable := NewSwitchableEngine()
	m2 := NewManager(switchable, store, dir, staticDecoder{duration: 10 * time.Second}, c.now, nil)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	// The ducking session completes elsewhere and releases id, exactly
	// as [Manager.restoreDucked] does from the natural-completion
	// watcher -- no operator command reaches id at all.
	s2, ok := m2.get(id)
	if !ok {
		t.Fatalf("session %s missing after RestoreAll", id)
	}
	s2.mu.Lock()
	m2.removeDuckerLocked(ctx, s2, duckerID)
	s2.mu.Unlock()

	rec, ok, err := store.Load(id)
	if err != nil || !ok {
		t.Fatalf("persisted record missing after the duck release: ok=%v err=%v", ok, err)
	}
	if err := rec.SessionState.Validate(); err != nil {
		t.Fatalf("persisted state after a duck release during the pending window = %q, which is not even a valid audio.State: %v", rec.SessionState, err)
	}
	if rec.SessionState != pkgaudio.StatePlaying {
		t.Fatalf("persisted state after a duck release during the pending window = %q, want Playing (untouched by the pending report)", rec.SessionState)
	}
}

// scheduledRestoreFixture starts a two-item scheduled playlist session on
// m1 against media, and returns the accepted T0, for the restore-rebuild
// tests below.
func scheduledRestoreFixture(t *testing.T, ctx context.Context, m1 *Manager, media *fakeClockSource, id pkgaudio.SessionID, dir string) time.Time {
	t.Helper()
	itemA := writeTestAsset(t, dir, "sched-a.wav", "asset-sched-a", []byte("item-a"))
	itemB := writeTestAsset(t, dir, "sched-b.wav", "asset-sched-b", []byte("item-b"))
	playlist := pkgaudio.PlaylistRef{
		OwnerKind: "show", OwnerID: string(id), OwnerRevision: 1,
		Repeat: pkgaudio.RepeatNone, Resume: pkgaudio.ResumePolicyRestart, RequestedTransition: pkgaudio.ItemTransitionSequential,
		Items: []pkgaudio.PlaylistItem{
			{ItemID: "item-a", Index: 0, Media: itemA},
			{ItemID: "item-b", Index: 1, Media: itemB},
		},
	}
	if out := m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Playlist: pkgaudio.SetField(playlist)}); out.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("Apply refused: %s", out.Reason)
	}

	t0 := media.Now(ctx).Time.Add(20 * time.Millisecond)
	before := media.reads()
	done := make(chan pkgaudio.OutcomeResult, 1)
	go func() {
		done <- m1.StartAt(ctx, id, "inv-start", 2, t0.UnixNano())
	}()
	media.waitForReads(t, before+1)
	media.advance(20 * time.Millisecond)
	select {
	case out := <-done:
		if out.Outcome != pkgaudio.OutcomeStarted {
			t.Fatalf("StartAt = %q (%s), want started", out.Outcome, out.Reason)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StartAt never returned after the media clock reached T0")
	}
	return t0
}

// TestRestorePlayingRebuildsItemScheduleWhenMediaClockIsValid is R1's own
// restore case: an agent restart mid a scheduled multi-item session must
// rebuild the item-boundary schedule from what was persisted, not drop
// it silently and fall back to per-node decoder-end drift.
func TestRestorePlayingRebuildsItemScheduleWhenMediaClockIsValid(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Unix(1_700_000_000, 0))
	store := NewFileSessionStore(dir)
	dec := newPerFileDecoder(knownDurationResult(2 * time.Second))
	media := newFakeClockSource(time.Unix(4_000_000_000, 0))
	ctx := context.Background()
	const id = pkgaudio.SessionID("bed-restore-schedule")

	engine1 := newScheduleTestEngine(c.now)
	m1 := NewManager(engine1, store, dir, dec, c.now, nil)
	m1.SetClockSource(media)
	t0 := scheduledRestoreFixture(t, ctx, m1, media, id, dir)

	s1, ok := m1.get(id)
	if !ok || func() bool { s1.mu.Lock(); defer s1.mu.Unlock(); return s1.schedule == nil }() {
		t.Fatal("precondition: schedule not established before restart")
	}

	// "Restart": a fresh Manager and engine over the same store, the same
	// media clock still valid and continuing from where it left off.
	engine2 := newScheduleTestEngine(c.now)
	m2 := NewManager(engine2, store, dir, dec, c.now, nil)
	m2.SetClockSource(media)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	s2, ok := m2.get(id)
	if !ok {
		t.Fatal("session was not restored")
	}
	s2.mu.Lock()
	if s2.schedule == nil {
		s2.mu.Unlock()
		t.Fatal("schedule was not rebuilt after a restart with a valid media clock")
	}
	if !s2.schedule.itemStartAt.Equal(t0) {
		t.Fatalf("rebuilt T_i = %v, want %v (the persisted scheduled start)", s2.schedule.itemStartAt, t0)
	}
	wantBoundary := t0.Add(2 * time.Second)
	if !s2.schedule.boundaryKnown || !s2.schedule.boundaryAt.Equal(wantBoundary) {
		t.Fatalf("rebuilt boundary = %v (known=%v), want %v", s2.schedule.boundaryAt, s2.schedule.boundaryKnown, wantBoundary)
	}
	s2.mu.Unlock()

	// Functional proof: the media clock reaching the boundary advances the
	// session via the rebuilt schedule, not decoder-end drift.
	media.advance(2 * time.Second)
	m2.watchTick(ctx)

	s2.mu.Lock()
	currentItemID := s2.currentItemID
	s2.mu.Unlock()
	if currentItemID != "item-b" {
		t.Fatalf("current item after the rebuilt boundary = %q, want item-b", currentItemID)
	}
	if got := engine2.startCount(); got != 2 {
		t.Fatalf("Start call count = %d, want 2 (restore's own Start, then the scheduled boundary's)", got)
	}
}

// TestRestorePlayingFallsBackToDecoderEndWhenMediaClockIsInvalid is R1's
// other restore case: a media clock this node cannot read at restore
// time must not be anchored anyway, since that would leave watchTick's
// own boundary check permanently unable to fire while suppressing its
// decoder-end fallback, stalling the item forever. The session instead
// falls back to decoder-end advance, with a named warning logged.
func TestRestorePlayingFallsBackToDecoderEndWhenMediaClockIsInvalid(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Unix(1_700_000_000, 0))
	store := NewFileSessionStore(dir)
	dec := newPerFileDecoder(knownDurationResult(2 * time.Second))
	media := newFakeClockSource(time.Unix(4_000_000_000, 0))
	ctx := context.Background()
	const id = pkgaudio.SessionID("bed-restore-no-clock")

	engine1 := newScheduleTestEngine(c.now)
	m1 := NewManager(engine1, store, dir, dec, c.now, nil)
	m1.SetClockSource(media)
	scheduledRestoreFixture(t, ctx, m1, media, id, dir)

	// "Restart": this node's media clock is not readable this time
	// (provider down, or not yet locked).
	media.mu.Lock()
	media.valid = false
	media.reason = "clock not locked"
	media.mu.Unlock()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	engine2 := newScheduleTestEngine(c.now)
	m2 := NewManager(engine2, store, dir, dec, c.now, logger)
	m2.SetClockSource(media)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	s2, ok := m2.get(id)
	if !ok {
		t.Fatal("session was not restored")
	}
	s2.mu.Lock()
	scheduleIsNil := s2.schedule == nil
	s2.mu.Unlock()
	if !scheduleIsNil {
		t.Fatal("schedule was rebuilt despite an unreadable media clock, want nil (decoder-end fallback)")
	}
	if !strings.Contains(logBuf.String(), string(id)) || !strings.Contains(logBuf.String(), "media clock") {
		t.Fatalf("no warning naming the session and the media clock fallback reason; log = %q", logBuf.String())
	}
}

// TestRestoredSingleMediaSessionPastItsBoundaryDoesNotPanic is the
// restore case of the single-media boundary regression: a persisted
// single-media (non-playlist) session that was scheduled and playing,
// restored after its item's boundary has already passed on the media
// clock, must not panic when the watcher tick reaches
// [Manager.scheduledAdvanceLocked] -- restoreItemScheduleLocked rebuilds
// an item schedule for this session exactly as it does for a playlist,
// and that schedule has no successor.
func TestRestoredSingleMediaSessionPastItsBoundaryDoesNotPanic(t *testing.T) {
	dir := t.TempDir()
	c := newClock(time.Unix(1_700_000_000, 0))
	store := NewFileSessionStore(dir)
	dec := newPerFileDecoder(knownDurationResult(2 * time.Second))
	media := newFakeClockSource(time.Unix(4_000_000_000, 0))
	ctx := context.Background()
	const id = pkgaudio.SessionID("solo-restore-schedule")

	mediaRef := writeTestAsset(t, dir, "solo-restore.wav", "asset-solo-restore", []byte("solo"))

	engine1 := newScheduleTestEngine(c.now)
	m1 := NewManager(engine1, store, dir, dec, c.now, nil)
	m1.SetClockSource(media)
	if out := m1.Apply(ctx, id, "inv-apply", 1, pkgaudio.ApplyRequest{Media: pkgaudio.SetField(mediaRef)}); out.Outcome == pkgaudio.OutcomeRefused {
		t.Fatalf("Apply refused: %s", out.Reason)
	}

	t0 := media.Now(ctx).Time.Add(20 * time.Millisecond)
	before := media.reads()
	done := make(chan pkgaudio.OutcomeResult, 1)
	go func() {
		done <- m1.StartAt(ctx, id, "inv-start", 2, t0.UnixNano())
	}()
	media.waitForReads(t, before+1)
	media.advance(20 * time.Millisecond)
	select {
	case out := <-done:
		if out.Outcome != pkgaudio.OutcomeStarted {
			t.Fatalf("StartAt = %q (%s), want started", out.Outcome, out.Reason)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StartAt never returned after the media clock reached T0")
	}

	// Reach the boundary on the media clock before "restarting" --
	// exactly the persisted state a real restart after the crash landed
	// in: a scheduled item boundary already in the past.
	media.advance(2 * time.Second)

	engine2 := newScheduleTestEngine(c.now)
	m2 := NewManager(engine2, store, dir, dec, c.now, nil)
	m2.SetClockSource(media)
	if err := m2.RestoreAll(ctx); err != nil {
		t.Fatalf("RestoreAll: %v", err)
	}

	s2, ok := m2.get(id)
	if !ok {
		t.Fatal("session was not restored")
	}
	s2.mu.Lock()
	scheduleKnown := s2.schedule != nil && s2.schedule.boundaryKnown
	s2.mu.Unlock()
	if !scheduleKnown {
		t.Fatal("precondition: restored single-media session has no known-boundary schedule")
	}

	// The regression: driving the watcher tick against an already-passed
	// boundary must not panic.
	m2.watchTick(ctx)

	s2.mu.Lock()
	scheduleDropped := s2.schedule == nil
	s2.mu.Unlock()
	if !scheduleDropped {
		t.Fatal("schedule survived reaching its boundary with no successor")
	}

	// The decoder's own end still completes the item, on a later tick.
	c.advance(2500 * time.Millisecond)
	m2.watchTick(ctx)
	s2.mu.Lock()
	defer s2.mu.Unlock()
	if s2.state != pkgaudio.StateCompleted {
		t.Fatalf("state after the restored boundary = %q, want completed", s2.state)
	}
}
