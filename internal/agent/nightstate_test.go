package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/heldcatalog"
	"github.com/showmeshsystems/showmesh/internal/coordinator/nightstatepush"
	"github.com/showmeshsystems/showmesh/pkg/cuecatalog"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

func setNightOpen(t *testing.T, h *NightStateHolder, open bool) {
	t.Helper()
	res, err := h.set(context.Background(), map[string]any{"open": open}, time.Now)
	if err != nil || !res.Confirmed {
		t.Fatalf("night.state.set open=%v: result %+v, err %v", open, res, err)
	}
}

func TestNightStateDefaultsOpenAndSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	if !NewNightStateHolder(dir, discardLogger()).Open() {
		t.Fatal("a node that never received a night state must treat the night as open")
	}
	setNightOpen(t, NewNightStateHolder(dir, discardLogger()), false)
	if NewNightStateHolder(dir, discardLogger()).Open() {
		t.Fatal("closed night state was not reloaded from disk after a restart")
	}
	if _, err := NewNightStateHolder(dir, discardLogger()).set(context.Background(), map[string]any{"open": "yes"}, time.Now); err == nil {
		t.Fatal("a non-boolean open param was accepted")
	}
}

func TestMultiSyncTestTriggersFollowTheNightFlag(t *testing.T) {
	dir := t.TempDir()
	catalogStore := heldcatalog.NewFileStore(dir)
	audioOut := &cuecatalog.AudioOutput{Asset: "a"}
	if err := catalogStore.Save(heldcatalog.HeldCatalog{
		Show: "s", Generation: 1, Node: "n", Revision: "r1", ReceivedAt: time.Now(),
		Entries: []cuecatalog.Entry{
			{CueID: "playlist-cue", Outputs: cuecatalog.Outputs{Audio: audioOut}, Triggers: []string{"Shared.fseq"}},
			{CueID: "test-cue", Outputs: cuecatalog.Outputs{Audio: audioOut}, Triggers: []string{}, TestTriggers: []string{"New.fseq", "Shared.fseq"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	trigger := newMultiSyncCueAudioTrigger(discardLogger(), time.Now, nil)

	if _, ok := trigger.lookup("New.fseq", catalogStore); ok {
		t.Fatal("test trigger fired with no night state wired")
	}
	night := NewNightStateHolder(dir, discardLogger())
	trigger.SetNightState(night)
	if _, ok := trigger.lookup("New.fseq", catalogStore); ok {
		t.Fatal("test trigger fired while the night flag was absent")
	}
	setNightOpen(t, night, false)
	entry, ok := trigger.lookup("New.fseq", catalogStore)
	if !ok || entry.CueID != "test-cue" {
		t.Fatalf("lookup New.fseq with the night closed = %+v, %v; want test-cue", entry, ok)
	}
	if entry, _ := trigger.lookup("Shared.fseq", catalogStore); entry.CueID != "playlist-cue" {
		t.Fatalf("lookup Shared.fseq = %q, want the playlist trigger to win", entry.CueID)
	}
	setNightOpen(t, night, true)
	if _, ok := trigger.lookup("New.fseq", catalogStore); ok {
		t.Fatal("test trigger fired while the night was open")
	}
}

func TestMultiSyncTestOnlyCueNeverTakesAShowCuesFile(t *testing.T) {
	entry := func(id string, triggers, testTriggers []string) cuecatalog.Entry {
		return cuecatalog.Entry{CueID: id, Outputs: cuecatalog.Outputs{Audio: &cuecatalog.AudioOutput{Asset: id}}, Triggers: triggers, TestTriggers: testTriggers}
	}
	show := entry("opener", []string{"Opener.fseq"}, nil)
	for _, tc := range []struct {
		name    string
		entries []cuecatalog.Entry
		// want maps a filename to the Cue it starts, "" for none.
		wantOpen, wantClosed map[string]string
	}{
		{
			name: "current catalog",
			entries: []cuecatalog.Entry{
				show, entry("z-test-opener", []string{}, []string{"New.fseq"}), entry("z-test-resting", []string{}, []string{"RestingLoop.fseq"}),
			},
			wantOpen:   map[string]string{"Opener.fseq": "opener", "New.fseq": "", "RestingLoop.fseq": ""},
			wantClosed: map[string]string{"Opener.fseq": "opener", "New.fseq": "z-test-opener", "RestingLoop.fseq": "z-test-resting"},
		},
		{
			name:       "older catalog, test cue mapped to another file, sorted after",
			entries:    []cuecatalog.Entry{show, entry("z-test-opener", []string{"Opener.fseq"}, []string{"New.fseq"})},
			wantOpen:   map[string]string{"Opener.fseq": "opener", "New.fseq": ""},
			wantClosed: map[string]string{"Opener.fseq": "opener", "New.fseq": "z-test-opener"},
		},
		{
			name:       "older catalog, test cue mapped to the same file, sorted after",
			entries:    []cuecatalog.Entry{show, entry("z-test-opener", []string{"Opener.fseq"}, []string{"Opener.fseq"})},
			wantOpen:   map[string]string{"Opener.fseq": "opener"},
			wantClosed: map[string]string{"Opener.fseq": "opener"},
		},
		{
			name:       "older catalog, test cue mapped to the same file, sorted before",
			entries:    []cuecatalog.Entry{entry("a-test-opener", []string{"Opener.fseq"}, []string{"Opener.fseq"}), show},
			wantOpen:   map[string]string{"Opener.fseq": "opener"},
			wantClosed: map[string]string{"Opener.fseq": "opener"},
		},
		{
			name:       "show cue also mapped for testing keeps its file",
			entries:    []cuecatalog.Entry{entry("opener", []string{"Opener.fseq"}, []string{"Opener.fseq", "New.fseq"})},
			wantOpen:   map[string]string{"Opener.fseq": "opener", "New.fseq": ""},
			wantClosed: map[string]string{"Opener.fseq": "opener", "New.fseq": "opener"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			catalogStore := heldcatalog.NewFileStore(dir)
			if err := catalogStore.Save(heldcatalog.HeldCatalog{
				Show: "s", Generation: 1, Node: "n", Revision: "r1", ReceivedAt: time.Now(), Entries: tc.entries,
			}); err != nil {
				t.Fatal(err)
			}
			trigger := newMultiSyncCueAudioTrigger(discardLogger(), time.Now, nil)
			night := NewNightStateHolder(dir, discardLogger())
			trigger.SetNightState(night)
			for _, state := range []struct {
				open bool
				want map[string]string
			}{{true, tc.wantOpen}, {false, tc.wantClosed}} {
				setNightOpen(t, night, state.open)
				for filename, want := range state.want {
					if got, _ := trigger.lookup(filename, catalogStore); got.CueID != want {
						t.Errorf("night open=%v: %s starts %q, want %q", state.open, filename, got.CueID, want)
					}
				}
			}
		})
	}
}

func TestNightStateUnchangedLeavesTheFileUntouched(t *testing.T) {
	dir := t.TempDir()
	setNightOpen(t, NewNightStateHolder(dir, discardLogger()), false)
	h := NewNightStateHolder(dir, discardLogger())
	old := time.Unix(1000, 0)
	if err := os.Chtimes(h.path(), old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(h.path())
	if err != nil {
		t.Fatal(err)
	}
	setNightOpen(t, h, false)
	after, err := os.Stat(h.path())
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !after.ModTime().Equal(old) {
		t.Fatal("an unchanged night state rewrote the state file")
	}
}

func TestNightStateWritesTheDefaultOnceWhenNoRecordIsReadable(t *testing.T) {
	for name, content := range map[string]string{"missing": "", "unreadable": "not json"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, nightStateSubdir, nightStateFile)
			if content != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			setNightOpen(t, NewNightStateHolder(dir, discardLogger()), true)
			data, err := os.ReadFile(path)
			if err != nil || string(data) != `{"open":true}` {
				t.Fatalf("state file = %q, %v; want the open state recorded", data, err)
			}
		})
	}
}

func TestNightStateFailedWriteKeepsTheFlagAndAResendRetries(t *testing.T) {
	dir := t.TempDir()
	night := NewNightStateHolder(dir, discardLogger())
	// A plain file where the state directory belongs fails every write.
	blocker := filepath.Join(dir, nightStateSubdir)
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: time.Now()}
	h := newTestHandler(map[string]OperationFunc{"night.state.set": night.set}, clock)
	send := func() mqttproto.ResultPayload {
		t.Helper()
		pub := newFakePublisher()
		cmd := baseEchoCmd("cmd-1", "idem-night")
		cmd.Action = "night.state.set"
		cmd.Params = map[string]any{"open": false}
		topic, payload := buildCmdMessage(t, clock, cmd)
		h.HandleMessage(context.Background(), pub, topic, payload)
		calls := pub.snapshot()
		if len(calls) == 0 {
			t.Fatal("no result published")
		}
		return decodeResultFromCall(t, calls[0])
	}

	if result := send(); result.Outcome != mqttproto.OutcomeFailed {
		t.Fatalf("Outcome with a failing disk = %q, want %q", result.Outcome, mqttproto.OutcomeFailed)
	}
	if !night.Open() {
		t.Fatal("a failed write changed the night flag")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if result := send(); result.Outcome != mqttproto.OutcomeConfirmed {
		t.Fatalf("Outcome after the disk recovered = %q (%s), want %q", result.Outcome, result.Reason, mqttproto.OutcomeConfirmed)
	}
	if night.Open() || NewNightStateHolder(dir, discardLogger()).Open() {
		t.Fatal("the resent state was not applied and saved")
	}
}

type nightPushCapture struct{ topic, payload []byte }

func (c *nightPushCapture) Publish(_ context.Context, topic string, _ byte, _ bool, payload []byte) error {
	c.topic, c.payload = []byte(topic), payload
	return nil
}

func TestNightStateReorderedPushesHealOnceTheKeyBucketRolls(t *testing.T) {
	night := NewNightStateHolder(t.TempDir(), discardLogger())
	clock := &fakeClock{t: time.Unix(1200, 0).UTC()}
	h := newTestHandler(map[string]OperationFunc{"night.state.set": night.set}, clock)
	deliver := func(open bool, sessionID string) {
		t.Helper()
		var sent nightPushCapture
		if err := nightstatepush.Push(context.Background(), &sent, clock.now, testNodeID, open, sessionID); err != nil {
			t.Fatal(err)
		}
		h.HandleMessage(context.Background(), newFakePublisher(), string(sent.topic), sent.payload)
	}

	deliver(true, "s2")
	deliver(false, "s1") // a stale push landing late
	deliver(true, "s2")
	if night.Open() {
		t.Fatal("test setup: the resend inside the bucket should be answered from the cache")
	}
	clock.advance(10 * time.Minute)
	deliver(true, "s2")
	if !night.Open() {
		t.Fatal("the node kept the stale state after the key bucket rolled over")
	}
}

func TestNightStateUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	for name, tc := range map[string]struct{ from, to, wantOpen bool }{
		"opening applies anyway":    {from: false, to: true, wantOpen: true},
		"closing keeps the old one": {from: true, to: false, wantOpen: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			night := NewNightStateHolder(dir, discardLogger())
			setNightOpen(t, night, tc.from)
			stateDir := filepath.Dir(night.path())
			if err := os.Chmod(stateDir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(stateDir, 0o755) })

			_, err := night.set(context.Background(), map[string]any{"open": tc.to}, time.Now)
			var uncached *doNotCacheError
			if !errors.As(err, &uncached) {
				t.Fatalf("set with an unwritable directory returned %v, want an uncached failure", err)
			}
			if night.Open() != tc.wantOpen {
				t.Fatalf("Open() = %v, want %v", night.Open(), tc.wantOpen)
			}

			if err := os.Chmod(stateDir, 0o755); err != nil {
				t.Fatal(err)
			}
			setNightOpen(t, night, tc.to)
			if got := NewNightStateHolder(dir, discardLogger()).Open(); got != tc.to {
				t.Fatalf("saved state after the disk recovered = %v, want %v", got, tc.to)
			}
		})
	}
}

func TestNightStateFileWithoutAValueIsTreatedAsOpenAndRewritten(t *testing.T) {
	for _, content := range []string{"{}", "null", `{"open":null}`} {
		t.Run(content, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, nightStateSubdir, nightStateFile)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			night := NewNightStateHolder(dir, discardLogger())
			if !night.Open() {
				t.Fatal("a file without a value loaded as closed")
			}
			setNightOpen(t, night, true)
			if data, err := os.ReadFile(path); err != nil || string(data) != `{"open":true}` {
				t.Fatalf("state file = %q, %v; want it rewritten", data, err)
			}
		})
	}
}
