package broker

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/packets"
	"github.com/eclipse/paho.golang/paho"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
)

// startAcceptingBroker answers CONNECT and SUBSCRIBE as fast as it can.
func startAcceptingBroker(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				for {
					p, err := packets.ReadPacket(c)
					if err != nil {
						return
					}
					switch m := p.Content.(type) {
					case *packets.Connect:
						_, _ = packets.NewControlPacket(packets.CONNACK).WriteTo(c)
					case *packets.Subscribe:
						ack := packets.NewControlPacket(packets.SUBACK)
						ack.Content.(*packets.Suback).PacketID = m.PacketID
						ack.Content.(*packets.Suback).Reasons = make([]byte, len(m.Subscriptions))
						_, _ = ack.WriteTo(c)
					}
				}
			}()
		}
	}()
	return "tcp://" + ln.Addr().String()
}

func TestReplacedManagersLeaveNoGoroutinesBehind(t *testing.T) {
	url := startAcceptingBroker(t)
	// The caller's context stays alive, as it does for a replaced connection.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out waiting for %s; %d goroutines", what, runtime.NumGoroutine())
			}
		}
	}
	baseline := runtime.NumGoroutine()
	for range 20 {
		bm, err := NewBrokerManager(ctx, config.Config{MQTTBroker: url, MQTTClientID: "test"}, testLogger(), []Subscription{{Filter: "a/b"}}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		waitFor("the connection", func() bool { return bm.State().Connected })
		disconnectCtx, done := context.WithTimeout(ctx, 5*time.Second)
		if err := bm.Disconnect(disconnectCtx); err != nil {
			t.Error(err)
		}
		done()
	}
	waitFor("goroutines to return to the baseline", func() bool { return runtime.NumGoroutine() <= baseline })
}

func TestConnectionUpWaitsUntilTheManagerIsBuilt(t *testing.T) {
	entered, finished := make(chan struct{}), make(chan any, 1)
	ranEarly := false
	original := newConnection
	t.Cleanup(func() { newConnection = original })
	newConnection = func(ctx context.Context, cfg autopaho.ClientConfig) (*autopaho.ConnectionManager, error) {
		up := cfg.OnConnectionUp
		cfg.OnConnectionUp = func(cm *autopaho.ConnectionManager, ack *paho.Connack) {
			defer func() { finished <- recover() }()
			close(entered)
			up(cm, ack)
		}
		cm, err := original(ctx, cfg)
		<-entered
		select {
		case <-finished:
			ranEarly = true
		case <-time.After(200 * time.Millisecond):
		}
		return cm, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bm, err := NewBrokerManager(ctx, config.Config{MQTTBroker: startAcceptingBroker(t), MQTTClientID: "test"}, testLogger(), []Subscription{{Filter: "a/b"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bm.Disconnect(ctx) }()
	if ranEarly {
		t.Fatal("the connection-up callback ran before the manager had its connection")
	}
	select {
	case p := <-finished:
		if p != nil {
			t.Fatalf("the connection-up callback panicked: %v", p)
		}
	case <-ctx.Done():
		t.Fatal("the connection-up callback never finished")
	}
}

func TestMaxReconnectDelayLimitsTheWaitBetweenAttempts(t *testing.T) {
	original := newConnection
	t.Cleanup(func() { newConnection = original })
	var got autopaho.ClientConfig
	newConnection = func(ctx context.Context, cfg autopaho.ClientConfig) (*autopaho.ConnectionManager, error) {
		got = cfg
		return original(ctx, cfg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	bm, err := NewBrokerManager(ctx, config.Config{MQTTBroker: startAcceptingBroker(t), MQTTClientID: "test"}, testLogger(), nil, nil, nil, WithMaxReconnectDelay(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bm.Disconnect(ctx) }()
	for attempt, want := range []time.Duration{0, 5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute, time.Minute} {
		if d := got.ReconnectBackoff(attempt); d != want {
			t.Errorf("wait before attempt %d = %v, want %v", attempt, d, want)
		}
	}
	if d := got.ReconnectBackoff(1000); d != time.Minute {
		t.Errorf("wait before attempt 1000 = %v, want a minute", d)
	}
}

func TestRepeatedConnectFailuresAreLoggedOnceOnlyWhenAsked(t *testing.T) {
	original := newConnection
	t.Cleanup(func() { newConnection = original })
	refused := &autopaho.ConnackError{ReasonCode: packets.ConnackNotAuthorized, Reason: "not authorized"}
	reset := func(port string) error {
		return errors.New("read tcp 127.0.0.1:" + port + "->127.0.0.1:1883: connection reset by peer")
	}
	for name, tc := range map[string]struct {
		opts []Option
		want []int
	}{
		"coordinator's own connection": {nil, []int{3, 5, 6}},
		"with a refused message":       {[]Option{WithRefusedMessage("other login refused")}, []int{1, 2, 3}},
	} {
		t.Run(name, func(t *testing.T) {
			var cfg autopaho.ClientConfig
			newConnection = func(ctx context.Context, c autopaho.ClientConfig) (*autopaho.ConnectionManager, error) {
				cfg = c
				return original(ctx, c)
			}
			var mu sync.Mutex
			var lines []string
			logger := slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
				mu.Lock()
				defer mu.Unlock()
				if s := string(p); strings.Contains(s, "level=ERROR") || strings.Contains(s, "attempt failed") {
					lines = append(lines, s)
				}
				return len(p), nil
			}), nil))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			bm, err := NewBrokerManager(ctx, config.Config{MQTTBroker: startAcceptingBroker(t), MQTTClientID: "test"}, logger, nil, nil, nil, tc.opts...)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = bm.Disconnect(ctx) }()
			for !bm.State().Connected && ctx.Err() == nil {
				time.Sleep(time.Millisecond)
			}
			check := func(when string, want int) {
				t.Helper()
				mu.Lock()
				defer mu.Unlock()
				if len(lines) != want {
					t.Fatalf("%s: %d lines logged, want %d: %q", when, len(lines), want, lines)
				}
			}

			for range 3 {
				cfg.OnConnectError(refused)
			}
			check("three refusals", tc.want[0])
			if named := strings.Contains(lines[0], "SHOWMESH_MQTT_USERNAME"); named != (tc.opts == nil) {
				t.Errorf("refusal names the coordinator's own login settings = %v: %s", named, lines[0])
			}
			cfg.OnConnectError(reset("50001"))
			cfg.OnConnectError(reset("50002"))
			check("another cause, twice from different ports", tc.want[1])
			cfg.OnConnectionUp(nil, nil)
			cfg.OnConnectError(reset("50003"))
			check("the same cause after a recovery", tc.want[2])
		})
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
