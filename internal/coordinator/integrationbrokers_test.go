package coordinator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/packets"

	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// fakeLoginFiles is a password file held in memory, shared with fakeMQTTBroker.
type fakeLoginFiles struct {
	mu           sync.Mutex
	passwords    map[string]string
	checkErr     error
	provisionErr error
	provisioned  int
	undone       int
}

func newFakeLoginFiles(passwords map[string]string) *fakeLoginFiles {
	return &fakeLoginFiles{passwords: passwords}
}

func (f *fakeLoginFiles) set(user, password string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.passwords[user] = password
}

func (f *fakeLoginFiles) remove(user string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.passwords, user)
}

func (f *fakeLoginFiles) get(user string) (string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.passwords[user], f.provisioned
}

func (f *fakeLoginFiles) Check() error { return f.checkErr }
func (f *fakeLoginFiles) HasUser(u string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.passwords[u]
	return ok, nil
}
func (f *fakeLoginFiles) PasswordMatches(u, password string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	have, ok := f.passwords[u]
	return ok && have == password, nil
}
func (f *fakeLoginFiles) Provision(u string) (string, func() error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.provisionErr != nil {
		return "", nil, f.provisionErr
	}
	f.provisioned++
	f.passwords[u] = fmt.Sprintf("fresh-password-%d", f.provisioned)
	return f.passwords[u], func() error { f.undone++; return nil }, nil
}

type memLoginStore struct {
	values   map[string]string
	getErr   error
	setErr   error
	enrolled bool
	node     *store.NodeRecord
	nodeErr  error
}

func newMemLoginStore(password string) *memLoginStore {
	m := &memLoginStore{values: map[string]string{}}
	if password != "" {
		m.values["integration.broker/built-in/password"] = password
	}
	return m
}

func (m *memLoginStore) GetCredential(_ context.Context, kind, id, field string) (string, bool, error) {
	v, ok := m.values[kind+"/"+id+"/"+field]
	return v, ok, m.getErr
}
func (m *memLoginStore) SetCredential(_ context.Context, kind, id, field, value string) error {
	if m.setErr != nil {
		return m.setErr
	}
	m.values[kind+"/"+id+"/"+field] = value
	return nil
}
func (m *memLoginStore) LatestRedeemedNodeEnrollment(_ context.Context, nodeID string) (store.NodeEnrollmentCodeRecord, bool, error) {
	return store.NodeEnrollmentCodeRecord{NodeID: nodeID}, m.enrolled, nil
}
func (m *memLoginStore) GetNode(context.Context, string) (store.NodeRecord, error) {
	if m.nodeErr != nil {
		return store.NodeRecord{}, m.nodeErr
	}
	if m.node == nil {
		return store.NodeRecord{}, store.ErrNodeNotFound
	}
	return *m.node, nil
}

// fakeMQTTBroker answers CONNECT from files' passwords and, like Mosquitto,
// drops an older connection that uses the same client id.
type fakeMQTTBroker struct {
	url   string
	files *fakeLoginFiles

	mu        sync.Mutex
	refuseAll bool
	conns     map[string]net.Conn
	attempts  map[string]int
	evicted   int
	published int
}

func startFakeMQTTBroker(t *testing.T, files *fakeLoginFiles) *fakeMQTTBroker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeMQTTBroker{url: "tcp://" + ln.Addr().String(), files: files, conns: map[string]net.Conn{}, attempts: map[string]int{}}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeMQTTBroker) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	for {
		p, err := packets.ReadPacket(c)
		if err != nil {
			return
		}
		switch m := p.Content.(type) {
		case *packets.Connect:
			ack := packets.NewControlPacket(packets.CONNACK)
			ok, _ := f.files.PasswordMatches(m.Username, string(m.Password))
			f.mu.Lock()
			f.attempts[m.ClientID]++
			if !ok || f.refuseAll {
				ack.Content.(*packets.Connack).ReasonCode = packets.ConnackNotAuthorized
			} else {
				if old := f.conns[m.ClientID]; old != nil {
					f.evicted++
					_ = old.Close()
				}
				f.conns[m.ClientID] = c
			}
			f.mu.Unlock()
			if _, err := ack.WriteTo(c); err != nil {
				return
			}
		case *packets.Subscribe:
			ack := packets.NewControlPacket(packets.SUBACK)
			ack.Content.(*packets.Suback).PacketID = m.PacketID
			ack.Content.(*packets.Suback).Reasons = make([]byte, len(m.Subscriptions))
			_, _ = ack.WriteTo(c)
		case *packets.Unsubscribe:
			ack := packets.NewControlPacket(packets.UNSUBACK)
			ack.Content.(*packets.Unsuback).PacketID = m.PacketID
			ack.Content.(*packets.Unsuback).Reasons = make([]byte, len(m.Topics))
			_, _ = ack.WriteTo(c)
		case *packets.Publish:
			f.mu.Lock()
			f.published++
			f.mu.Unlock()
		case *packets.Pingreq:
			_, _ = packets.NewControlPacket(packets.PINGRESP).WriteTo(c)
		}
	}
}

// deliver sends a live message to the client that connected as clientID.
func (f *fakeMQTTBroker) deliver(t *testing.T, clientID, topic, payload string) {
	t.Helper()
	p := packets.NewControlPacket(packets.PUBLISH)
	p.Content.(*packets.Publish).Topic = topic
	p.Content.(*packets.Publish).Payload = []byte(payload)
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := p.WriteTo(f.conns[clientID]); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeMQTTBroker) publishCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.published
}

func (f *fakeMQTTBroker) attemptsBy(clientID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts[clientID]
}

func (f *fakeMQTTBroker) accepted() (clientIDs []string, evicted int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.conns {
		clientIDs = append(clientIDs, id)
	}
	sort.Strings(clientIDs)
	return clientIDs, f.evicted
}

func waitForBroker(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting until %s", what)
}

func brokerState(s *integrationBrokerSet, id string) broker.BrokerState {
	bm, err := s.registry.Get(id)
	if err != nil {
		return broker.BrokerState{}
	}
	return bm.State()
}

type testClock struct{ at time.Time }

func (c *testClock) now() time.Time { return c.at }

func newTestBrokerSet(t *testing.T, cfg config.Config, files *fakeLoginFiles, login *memLoginStore, fallback []config.IntegrationBroker) (*integrationBrokerSet, *store.Store, *testClock) {
	t.Helper()
	st, _ := newTestAssetSettingsSyncDeps(t)
	ctx, cancel := context.WithCancel(context.Background())
	clock := &testClock{at: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)}
	s := newIntegrationBrokerSet(ctx, st, "test", newBuiltInLogin(cfg, files, login, discardLogger()), cfg.IntegrationBrokers, fallback, clock.now, discardLogger())
	t.Cleanup(func() {
		cancel()
		closeCtx, done := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer done()
		s.Close(closeCtx)
	})
	return s, st, clock
}

var builtInCfg = config.Config{BrokerMode: "builtin", MQTTBroker: "tcp://127.0.0.1:1"}

func builtInCfgAt(url string) config.Config {
	return config.Config{BrokerMode: "builtin", MQTTBroker: url}
}

func TestBuiltInIntegrationBrokerCreatesItsLoginOnce(t *testing.T) {
	files, st, ctx := newFakeLoginFiles(map[string]string{}), newMemLoginStore(""), context.Background()
	login := newBuiltInLogin(builtInCfg, files, st, discardLogger())

	b, notice := login.ensure(ctx)
	want := config.IntegrationBroker{ID: "built-in", URL: "tcp://127.0.0.1:1", Username: "integration", Password: "fresh-password-1", TopicPrefix: "showmesh-actions/"}
	if b == nil || *b != want || notice != "" || files.provisioned != 1 {
		t.Fatalf("broker = %+v, notice %q, provisioned %d times, want %+v", b, notice, files.provisioned, want)
	}
	if again, _ := login.ensure(ctx); again == nil || files.provisioned != 1 || again.Password != "fresh-password-1" {
		t.Fatalf("second start provisioned %d times and returned %+v, want the stored login reused", files.provisioned, again)
	}
	files.remove("integration")
	if login.ensure(ctx); files.provisioned != 2 {
		t.Fatalf("a login missing from the password file was not recreated: provisioned %d times", files.provisioned)
	}
}

func TestBuiltInIntegrationBrokerIsNotOfferedWhenItCannotBeManaged(t *testing.T) {
	ctx := context.Background()
	external := builtInCfg
	external.BrokerMode = "external"
	if l := newBuiltInLogin(external, newFakeLoginFiles(map[string]string{}), newMemLoginStore(""), discardLogger()); l != nil {
		t.Fatal("external broker mode manages the built-in login")
	}
	unmanaged := newFakeLoginFiles(map[string]string{})
	unmanaged.checkErr = errors.New("not mounted")
	if b, _ := newBuiltInLogin(builtInCfg, unmanaged, newMemLoginStore(""), discardLogger()).ensure(ctx); b != nil || unmanaged.provisioned != 0 {
		t.Fatalf("unmanaged broker files offered %+v and provisioned %d times", b, unmanaged.provisioned)
	}
	files, st := newFakeLoginFiles(map[string]string{}), newMemLoginStore("")
	st.setErr = errors.New("disk full")
	if b, _ := newBuiltInLogin(builtInCfg, files, st, discardLogger()).ensure(ctx); b != nil || files.undone != 1 {
		t.Fatalf("a login that could not be saved offered %+v and was undone %d times, want nil and undone once", b, files.undone)
	}
}

func TestReplacedConnectionKeepsItsOwnClientID(t *testing.T) {
	mqtt := startFakeMQTTBroker(t, newFakeLoginFiles(map[string]string{"": ""}))
	s, st, _ := newTestBrokerSet(t, config.Config{BrokerMode: "external"}, nil, nil, nil)
	ctx := context.Background()

	putStoredBroker(t, st, "ha", mqtt.url, 1)
	s.reconcile(ctx)
	waitForBroker(t, "the first connection is up", func() bool { return brokerState(s, "ha").Connected })
	old, _ := s.registry.Get("ha")

	putStoredBroker(t, st, "ha", mqtt.url+"/", 2)
	putStoredBroker(t, st, "ha-2", mqtt.url, 1)
	s.reconcile(ctx)
	waitForBroker(t, "the replacement and the similarly named broker are up", func() bool {
		return brokerState(s, "ha").Connected && brokerState(s, "ha-2").Connected
	})
	if now, _ := s.registry.Get("ha"); now == old {
		t.Fatal("the changed broker kept its old connection")
	}
	ids, evicted := mqtt.accepted()
	if want := []string{"test-integration-ha", "test-integration-ha-2", "test-integration-ha_2"}; !slices.Equal(ids, want) || evicted != 0 {
		t.Fatalf("client ids = %v with %d evictions, want %v and none", ids, evicted, want)
	}
	if !old.State().Connected {
		t.Fatal("the replaced connection dropped while an action could still be waiting on it")
	}
}

func TestActionWaitingOnAReplacedConnectionGetsItsAnswer(t *testing.T) {
	if replacedIntegrationBrokerGrace <= broker.MaxResponseDeadline {
		t.Fatalf("a replaced connection closes after %v, before the longest wait of %v ends", replacedIntegrationBrokerGrace, broker.MaxResponseDeadline)
	}
	mqtt := startFakeMQTTBroker(t, newFakeLoginFiles(map[string]string{"": ""}))
	s, st, _ := newTestBrokerSet(t, config.Config{BrokerMode: "external"}, nil, nil, nil)
	ctx := context.Background()
	putStoredBroker(t, st, "ha", mqtt.url, 1)
	s.reconcile(ctx)
	waitForBroker(t, "the first connection is up", func() bool { return brokerState(s, "ha").Connected })

	type answer struct {
		payload string
		err     error
	}
	got := make(chan answer, 1)
	go func() {
		m, err := s.registry.AwaitResponse(ctx, "ha", broker.ResponseRequest{
			PublishTopic: "ask", PublishPayload: []byte("on"), ResponseTopic: "answer",
			Deadline: 10 * time.Second, Match: func(broker.Message) bool { return true },
		})
		got <- answer{string(m.Payload), err}
	}()
	waitForBroker(t, "the action is published", func() bool { return mqtt.publishCount() == 1 })

	putStoredBroker(t, st, "ha", mqtt.url+"/", 2)
	s.reconcile(ctx)
	waitForBroker(t, "the replacement is up", func() bool { return brokerState(s, "ha").Connected })
	mqtt.deliver(t, "test-integration-ha", "answer", "done")
	if a := <-got; a.err != nil || a.payload != "done" {
		t.Fatalf("waiting action got %q, %v, want its answer", a.payload, a.err)
	}
	if _, evicted := mqtt.accepted(); evicted != 0 {
		t.Fatalf("the replacement evicted the waiting connection %d times", evicted)
	}
}

func TestRejectedBuiltInLoginIsRecreatedWithoutARestart(t *testing.T) {
	for name, change := range map[string]func(*fakeLoginFiles){
		"another password": func(f *fakeLoginFiles) { f.set("integration", "changed-by-hand") },
		"login removed":    func(f *fakeLoginFiles) { f.remove("integration") },
	} {
		t.Run(name, func(t *testing.T) {
			files, login := newFakeLoginFiles(map[string]string{"integration": "stored"}), newMemLoginStore("stored")
			mqtt := startFakeMQTTBroker(t, files)
			change(files)
			s, _, _ := newTestBrokerSet(t, builtInCfgAt(mqtt.url), files, login, nil)
			ctx := context.Background()
			if name == "login removed" {
				// The start already recreated it, so remove it again behind the running set.
				change(files)
			}
			before := files.provisioned

			s.reconcile(ctx)
			waitForBroker(t, "the login is rejected", func() bool { return brokerState(s, "built-in").Rejected })
			s.reconcile(ctx)
			waitForBroker(t, "the recreated login connects", func() bool { return brokerState(s, "built-in").Connected })

			password, provisioned := files.get("integration")
			stored, _, _ := login.GetCredential(ctx, "integration.broker", "built-in", "password")
			b, ok := s.BuiltIn()
			if provisioned != before+1 || !ok || b.Password != password || stored != password {
				t.Fatalf("provisioned %d more times; entry, store and file agree = %v", provisioned-before, ok && b.Password == password && stored == password)
			}
			if n := s.Notices(); len(n) != 0 {
				t.Fatalf("notices = %q, want none after the repair", n)
			}
		})
	}
}

func TestRejectedLoginThatMatchesIsNotRewrittenAndIsReported(t *testing.T) {
	files := newFakeLoginFiles(map[string]string{"integration": "stored"})
	mqtt := startFakeMQTTBroker(t, files)
	mqtt.refuseAll = true
	s, _, clock := newTestBrokerSet(t, builtInCfgAt(mqtt.url), files, newMemLoginStore("stored"), nil)
	ctx := context.Background()
	s.reconcile(ctx)
	waitForBroker(t, "the login is rejected", func() bool { return brokerState(s, "built-in").Rejected })

	s.reconcile(ctx)
	if n := s.Notices(); len(n) != 0 {
		t.Fatalf("notices = %q, want none while the broker may still be reloading", n)
	}
	clock.at = clock.at.Add(builtInRejectionGrace)
	s.reconcile(ctx)
	if n := s.Notices(); !slices.Equal(n, []string{builtInLoginRefusedNotice}) {
		t.Fatalf("notices = %q", n)
	}
	if password, provisioned := files.get("integration"); password != "stored" || provisioned != 0 {
		t.Fatalf("a matching password was rewritten %d times", provisioned)
	}
}

func TestRejectedBuiltInConnectionRecoversSoonAfterTheBrokerAccepts(t *testing.T) {
	files := newFakeLoginFiles(map[string]string{"integration": "stored"})
	mqtt := startFakeMQTTBroker(t, files)
	mqtt.refuseAll = true
	s, _, clock := newTestBrokerSet(t, builtInCfgAt(mqtt.url), files, newMemLoginStore("stored"), nil)
	if s.reconnectLimit != time.Minute {
		t.Fatalf("a rejected connection waits up to %v between attempts, want a minute", s.reconnectLimit)
	}
	s.reconnectLimit = 20 * time.Millisecond
	ctx := context.Background()
	s.reconcile(ctx)
	waitForBroker(t, "the login is rejected", func() bool { return brokerState(s, "built-in").Rejected })
	for range 5 {
		s.reconcile(ctx)
		clock.at = clock.at.Add(builtInLoginRetryInterval)
	}
	if n := s.Notices(); !slices.Equal(n, []string{builtInLoginRefusedNotice}) {
		t.Fatalf("notices = %q", n)
	}

	mqtt.mu.Lock()
	mqtt.refuseAll = false
	mqtt.mu.Unlock()
	waitForBroker(t, "the connection recovers", func() bool { return brokerState(s, "built-in").Connected })
	s.reconcile(ctx)
	if n := s.Notices(); len(n) != 0 {
		t.Fatalf("notices = %q, want none after recovery", n)
	}
	if password, provisioned := files.get("integration"); password != "stored" || provisioned != 0 {
		t.Fatalf("a matching password was rewritten %d times", provisioned)
	}
	if ids, _ := mqtt.accepted(); !slices.Equal(ids, []string{"test-integration-built-in"}) {
		t.Fatalf("client ids = %v, want the same connection retried", ids)
	}
}

func TestOnlyTheBuiltInBrokerIsRetriedEveryMinute(t *testing.T) {
	files := newFakeLoginFiles(map[string]string{"integration": "stored"})
	mqtt := startFakeMQTTBroker(t, files)
	mqtt.refuseAll = true
	s, st, _ := newTestBrokerSet(t, builtInCfgAt(mqtt.url), files, newMemLoginStore("stored"), nil)
	s.reconnectLimit = 20 * time.Millisecond
	putStoredBroker(t, st, "ha", mqtt.url, 1)
	s.reconcile(context.Background())
	waitForBroker(t, "both are tried and built-in is tried again", func() bool {
		return mqtt.attemptsBy("test-integration-ha") > 0 && mqtt.attemptsBy("test-integration-built-in") >= 5
	})
	if n := mqtt.attemptsBy("test-integration-ha"); n != 1 {
		t.Fatalf("the other broker was tried %d times at the built-in broker's pace, want once", n)
	}
}

func TestFailedLoginSetupAtStartupIsReportedAndRetried(t *testing.T) {
	broken := errors.New("broken")
	for name, tc := range map[string]struct {
		passwords map[string]string
		stored    string
		fail      func(*fakeLoginFiles, *memLoginStore, error)
		writes    int
	}{
		"files unreadable, login matches": {map[string]string{"integration": "stored"}, "stored", func(f *fakeLoginFiles, _ *memLoginStore, err error) { f.checkErr = err }, 0},
		"store unreadable, login matches": {map[string]string{"integration": "stored"}, "stored", func(_ *fakeLoginFiles, m *memLoginStore, err error) { m.getErr = err }, 0},
		"files not writable":              {map[string]string{}, "", func(f *fakeLoginFiles, _ *memLoginStore, err error) { f.provisionErr = err }, 1},
		"login cannot be saved":           {map[string]string{}, "", func(_ *fakeLoginFiles, m *memLoginStore, err error) { m.setErr = err }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			files, login := newFakeLoginFiles(tc.passwords), newMemLoginStore(tc.stored)
			tc.fail(files, login, broken)
			s, _, clock := newTestBrokerSet(t, builtInCfg, files, login, nil)
			ctx := context.Background()
			check := func(when string, offered bool, notices ...string) {
				t.Helper()
				s.reconcile(ctx)
				if _, ok := s.BuiltIn(); ok != offered || !slices.Equal(s.Notices(), notices) {
					t.Fatalf("%s: offered = %v, notices = %q", when, ok, s.Notices())
				}
			}
			check("after the failed start", false, builtInLoginNotSetUpNotice)
			clock.at = clock.at.Add(builtInLoginRetryInterval)
			check("after a failed retry", false, builtInLoginNotSetUpNotice)

			tc.fail(files, login, nil)
			_, before := files.get("integration")
			clock.at = clock.at.Add(builtInLoginRetryInterval - time.Second)
			check("fixed, before the next retry", false, builtInLoginNotSetUpNotice)
			clock.at = clock.at.Add(time.Second)
			check("fixed, at the next retry", true)

			password, after := files.get("integration")
			if b, _ := s.BuiltIn(); after-before != tc.writes || b.Password != password || (tc.writes == 0 && password != "stored") {
				t.Fatalf("wrote the login %d times, want %d; offered password matches the file = %v", after-before, tc.writes, b.Password == password)
			}
		})
	}
}

func TestRepeatedLoginSetupFailureIsLoggedOnce(t *testing.T) {
	var log bytes.Buffer
	files := newFakeLoginFiles(map[string]string{})
	files.checkErr = errors.New("cause one")
	login := newBuiltInLogin(builtInCfg, files, newMemLoginStore(""), slog.New(slog.NewTextHandler(&log, nil)))
	for range 3 {
		login.ensure(context.Background())
	}
	files.checkErr = errors.New("cause two")
	login.ensure(context.Background())
	if one, two := strings.Count(log.String(), "cause one"), strings.Count(log.String(), "cause two"); one != 1 || two != 1 {
		t.Fatalf("logged the first cause %d times and the second %d times, want once each", one, two)
	}
	files.checkErr = nil
	login.ensure(context.Background())
	files.checkErr = errors.New("cause two")
	login.ensure(context.Background())
	if two := strings.Count(log.String(), "cause two"); two != 2 {
		t.Fatalf("logged a cause that came back after a recovery %d times, want twice", two)
	}
}

func TestBuiltInLoginRewritesAreLimited(t *testing.T) {
	files := newFakeLoginFiles(map[string]string{"integration": "stored"})
	mqtt := startFakeMQTTBroker(t, files)
	files.set("integration", "other-1")
	s, _, clock := newTestBrokerSet(t, builtInCfgAt(mqtt.url), files, newMemLoginStore("stored"), nil)
	ctx := context.Background()
	rejected := func() bool { return brokerState(s, "built-in").Rejected }

	s.reconcile(ctx)
	waitForBroker(t, "the login is rejected", rejected)
	mqtt.mu.Lock()
	mqtt.refuseAll = true
	mqtt.mu.Unlock()
	s.reconcile(ctx)
	files.set("integration", "other-2")
	waitForBroker(t, "the recreated login is rejected", rejected)
	for range 3 {
		s.reconcile(ctx)
	}
	if _, provisioned := files.get("integration"); provisioned != 1 || !slices.Equal(s.Notices(), []string{builtInLoginReplacedNotice}) {
		t.Fatalf("provisioned %d times with notices %q, want one write and a notice", provisioned, s.Notices())
	}

	clock.at = clock.at.Add(builtInLoginRetryInterval)
	files.mu.Lock()
	files.provisionErr = errors.New("read-only file system")
	files.mu.Unlock()
	s.reconcile(ctx)
	if n := s.Notices(); !slices.Equal(n, []string{builtInLoginWriteFailedNotice}) {
		t.Fatalf("notices = %q, want the failed write reported", n)
	}
}

func TestIntegrationLoginOfANodeIsLeftAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*memLoginStore)
		notice  string
	}{
		"redeemed enrollment": {func(m *memLoginStore) { m.enrolled = true }, builtInLoginIsNodeNotice},
		"stored hello":        {func(m *memLoginStore) { m.node = &store.NodeRecord{Hello: &store.HelloRecord{}} }, builtInLoginIsNodeNotice},
		"unreadable store":    {func(m *memLoginStore) { m.nodeErr = errors.New("database is locked") }, builtInLoginOwnerUnknownNotice},
	} {
		t.Run(name, func(t *testing.T) {
			files, login := newFakeLoginFiles(map[string]string{"integration": "the-node's"}), newMemLoginStore("")
			tc.prepare(login)
			s, _, clock := newTestBrokerSet(t, builtInCfg, files, login, nil)
			ctx := context.Background()
			s.reconcile(ctx)
			clock.at = clock.at.Add(builtInLoginRetryInterval)
			s.reconcile(ctx)

			if password, provisioned := files.get("integration"); password != "the-node's" || provisioned != 0 {
				t.Fatalf("the node's password was replaced: provisioned %d times", provisioned)
			}
			if _, ok := s.BuiltIn(); ok || len(s.registry.IDs()) != 0 {
				t.Fatalf("built-in offered = %v, registered %v", ok, s.registry.IDs())
			}
			if n := s.Notices(); !slices.Equal(n, []string{tc.notice}) {
				t.Fatalf("notices = %q", n)
			}

			files.remove("integration")
			files.checkErr = errors.New("not mounted")
			clock.at = clock.at.Add(builtInLoginRetryInterval)
			s.reconcile(ctx)
			if n := s.Notices(); !slices.Equal(n, []string{builtInLoginNotSetUpNotice}) {
				t.Fatalf("notices = %q, want the unreadable files reported", n)
			}
			files.checkErr = nil
			clock.at = clock.at.Add(builtInLoginRetryInterval)
			s.reconcile(ctx)
			if _, ok := s.BuiltIn(); !ok || len(s.Notices()) != 0 {
				t.Fatalf("after the old login was removed: offered = %v, notices = %q", ok, s.Notices())
			}
		})
	}
}

func TestIntegrationLoginWithNoNodeBehindItIsReplaced(t *testing.T) {
	files, login := newFakeLoginFiles(map[string]string{"integration": "from-before-the-restore"}), newMemLoginStore("")
	login.node = &store.NodeRecord{LWT: &store.LWTRecord{}}
	if b, notice := newBuiltInLogin(builtInCfg, files, login, discardLogger()).ensure(context.Background()); b == nil || notice != "" || files.provisioned != 1 {
		t.Fatalf("broker = %+v, notice %q, provisioned %d times, want a new login", b, notice, files.provisioned)
	}
}

func TestVariableNamingBuiltInKeepsActionsOffTheBuiltInBroker(t *testing.T) {
	env := []config.IntegrationBroker{{ID: "built-in", URL: "tcp://10.0.0.5:1883"}, {ID: "ha", URL: "tcp://127.0.0.1:2"}}
	cfg := builtInCfg
	cfg.IntegrationBrokers = env
	st, svc := newTestAssetSettingsSyncDeps(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	check := func(t *testing.T, fallback []config.IntegrationBroker) {
		t.Helper()
		files := newFakeLoginFiles(map[string]string{"integration": "stored"})
		s := newIntegrationBrokerSet(ctx, st, "test", newBuiltInLogin(cfg, files, newMemLoginStore("stored"), discardLogger()), env, fallback, time.Now, discardLogger())
		s.reconcile(ctx)
		if got := s.registry.IDs(); !slices.Equal(got, []string{"ha"}) {
			t.Fatalf("registered %v, want only ha", got)
		}
		if _, ok := s.BuiltIn(); ok || !slices.Equal(s.Notices(), []string{builtInIDInVariableNotice}) {
			t.Fatalf("built-in offered = %v, notices = %q", ok, s.Notices())
		}
	}
	unwritable, unwritableSvc, unwritableDir := newTestAssetSettingsSyncDepsWithDataDir(t)
	makeTableUnwritable(t, unwritableDir, "audit_log")
	t.Run("migration cannot be stored", func(t *testing.T) {
		check(t, migrateIntegrationBrokersFromEnv(ctx, unwritable, unwritableSvc, env, time.Now, discardLogger()))
	})
	for _, start := range []string{"first start", "later start with brokers stored"} {
		t.Run(start, func(t *testing.T) {
			check(t, migrateIntegrationBrokersFromEnv(ctx, st, svc, env, time.Now, discardLogger()))
		})
	}
}

func TestBrokerNoticesAreReadableDuringReconcile(t *testing.T) {
	files := newFakeLoginFiles(map[string]string{})
	s, _, _ := newTestBrokerSet(t, builtInCfg, files, newMemLoginStore(""), nil)
	ctx, done := context.Background(), make(chan struct{})
	go func() {
		defer close(done)
		for i := range 50 {
			s.setBuiltIn(s.login.entry(strconv.Itoa(i)), strconv.Itoa(i))
		}
	}()
	for range 50 {
		s.BuiltIn()
		s.Notices()
		if _, err := s.IntegrationBrokers(ctx); err != nil {
			t.Error(err)
		}
	}
	<-done
}

func putStoredBroker(t *testing.T, st *store.Store, id, url string, revision int64) {
	t.Helper()
	ctx := context.Background()
	payload, err := config.EncodeIntegrationBrokerPayload(config.IntegrationBrokerPayload{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateConfigRevision(ctx, store.ConfigRevisionRecord{Kind: config.IntegrationBrokerConfigKind, ObjectID: id, Revision: revision, PayloadJSON: payload, Source: "api"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ActivateConfigRevision(ctx, config.IntegrationBrokerConfigKind, id, revision); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationBrokerSetFollowsTheStoredBrokers(t *testing.T) {
	ctx := context.Background()
	s, st, _ := newTestBrokerSet(t, builtInCfg, newFakeLoginFiles(map[string]string{}), newMemLoginStore(""), nil)
	var connected []string
	s.connect = func(ctx context.Context, b config.IntegrationBroker, clientID string) (*broker.BrokerManager, error) {
		connected = append(connected, b.ID+"="+b.URL)
		return s.connectBroker(ctx, b, clientID)
	}

	s.reconcile(ctx)
	if got := s.registry.IDs(); len(got) != 1 || got[0] != "built-in" {
		t.Fatalf("registered %v, want only built-in", got)
	}

	putStoredBroker(t, st, "ha", "tcp://127.0.0.1:2", 1)
	s.reconcile(ctx)
	if _, err := s.registry.Get("ha"); err != nil {
		t.Fatalf("added broker not registered: %v", err)
	}

	putStoredBroker(t, st, "ha", "tcp://127.0.0.1:3", 2)
	s.reconcile(ctx)
	if last := connected[len(connected)-1]; last != "ha=tcp://127.0.0.1:3" {
		t.Fatalf("changed broker was not reconnected: %v", connected)
	}

	if _, err := st.TombstoneConfigObject(ctx, config.IntegrationBrokerConfigKind, "ha"); err != nil {
		t.Fatal(err)
	}
	s.reconcile(ctx)
	if _, err := s.registry.Get("ha"); !errors.Is(err, broker.ErrUnknownBroker) {
		t.Fatalf("removed broker still resolves: %v", err)
	}
	if len(connected) != 3 {
		t.Fatalf("connections = %v, want built-in, ha, and ha again after its change", connected)
	}
}

func TestIntegrationBrokersMigrateFromTheVariableOnce(t *testing.T) {
	st, svc := newTestAssetSettingsSyncDeps(t)
	ctx := context.Background()
	env := []config.IntegrationBroker{{ID: "home-automation", URL: "tcp://10.0.0.5:1883", Username: "showmesh", Password: "pw"}}

	if fallback := migrateIntegrationBrokersFromEnv(ctx, st, svc, env, time.Now, discardLogger()); fallback != nil {
		t.Fatalf("fallback = %+v, want nil after a stored migration", fallback)
	}
	stored, err := readStoredIntegrationBrokers(ctx, st)
	if err != nil || len(stored) != 1 || stored[0] != env[0] {
		t.Fatalf("stored = %+v, %v, want the variable's broker with its password", stored, err)
	}
	rev, err := st.GetConfigRevision(ctx, config.IntegrationBrokerConfigKind, "home-automation", 1)
	if err != nil || rev.Source != config.IntegrationBrokerSourceMigration {
		t.Fatalf("revision = %+v, %v", rev, err)
	}

	changed := []config.IntegrationBroker{{ID: "other", URL: "tcp://10.0.0.9:1883"}}
	if fallback := migrateIntegrationBrokersFromEnv(ctx, st, svc, changed, time.Now, discardLogger()); fallback != nil {
		t.Fatalf("second start fallback = %+v", fallback)
	}
	if stored, _ := readStoredIntegrationBrokers(ctx, st); len(stored) != 1 || stored[0].ID != "home-automation" {
		t.Fatalf("a later start changed the stored brokers: %+v", stored)
	}
}

func TestIntegrationBrokerMigrationFallsBackWhenItCannotBeStored(t *testing.T) {
	st, svc, dir := newTestAssetSettingsSyncDepsWithDataDir(t)
	makeTableUnwritable(t, dir, "audit_log")
	env := []config.IntegrationBroker{{ID: "home-automation", URL: "tcp://10.0.0.5:1883"}}
	fallback := migrateIntegrationBrokersFromEnv(context.Background(), st, svc, env, time.Now, discardLogger())
	if len(fallback) != 1 || fallback[0].ID != "home-automation" {
		t.Fatalf("fallback = %+v, want the variable's brokers", fallback)
	}
}
