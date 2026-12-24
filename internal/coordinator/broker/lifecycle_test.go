package broker

import (
	"context"
	"net"
	"runtime"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/packets"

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
