package fppmqtt

import (
	"context"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
)

// The declared method set of [subscriber] has no Publish (contract section 4.5). The Collector
// holds its connection only as that type, so publishing needs a type assertion, and a second
// check greps that none exists.
func TestSubscriberInterfaceHasNoPublishMethod(t *testing.T) {
	typ := reflect.TypeOf((*subscriber)(nil)).Elem()
	if typ.Kind() != reflect.Interface {
		t.Fatalf("subscriber is not an interface type: %v", typ.Kind())
	}

	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		if strings.Contains(strings.ToLower(name), "publish") {
			t.Errorf("subscriber interface declares method %q, which must never exist on the only handle this package holds to its live connection", name)
		}
	}

	if typ.NumMethod() != 1 || typ.Method(0).Name != "Subscribe" {
		t.Errorf("subscriber interface method set = %v methods (want exactly [Subscribe]); a wider method set on this interface is exactly the risk this test exists to catch, even if none of them happen to be named \"Publish\"",
			methodNames(typ))
	}

	// *autopaho.ConnectionManager (the real production type this
	// interface is satisfied by, per buildClientConfig/Run) DOES have a
	// Publish method — confirming that this package's read-only guarantee
	// comes from the narrow interface it chooses to use, not from the
	// underlying library lacking the capability altogether.
	cmType := reflect.TypeOf((*autopaho.ConnectionManager)(nil))
	if _, ok := cmType.MethodByName("Publish"); !ok {
		t.Fatalf("test assumption invalid: *autopaho.ConnectionManager no longer has a Publish method at all")
	}
}

func methodNames(typ reflect.Type) []string {
	names := make([]string, typ.NumMethod())
	for i := range names {
		names[i] = typ.Method(i).Name
	}
	return names
}

// buildClientConfig sets no WillMessage: a last will is a publish the broker sends on this
// client's behalf, so it would break the read-only guarantee.
func TestNoWillMessageConfigured(t *testing.T) {
	c, err := New(Options{
		BrokerURL: "tcp://127.0.0.1:1",
		Hosts:     map[string]string{"main": "fpp-player"},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	serverURL, err := url.Parse(c.brokerURL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}

	cfg := c.buildClientConfig(context.Background(), serverURL)
	if cfg.WillMessage != nil {
		t.Errorf("buildClientConfig().WillMessage = %+v, want nil (an LWT is itself a publish)", cfg.WillMessage)
	}
}

// TestBuildClientConfigUsesCleanStartNoSessionExpiry covers the rest of
// contract section 4.1's connection shape: "CleanStart true, no session
// expiry."
func TestBuildClientConfigUsesCleanStartNoSessionExpiry(t *testing.T) {
	c, err := New(Options{
		BrokerURL: "tcp://127.0.0.1:1",
		Hosts:     map[string]string{"main": "fpp-player"},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	serverURL, err := url.Parse(c.brokerURL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}

	cfg := c.buildClientConfig(context.Background(), serverURL)
	if !cfg.CleanStartOnInitialConnection {
		t.Errorf("buildClientConfig().CleanStartOnInitialConnection = false, want true")
	}
	if cfg.SessionExpiryInterval != 0 {
		t.Errorf("buildClientConfig().SessionExpiryInterval = %d, want 0 (no session expiry)", cfg.SessionExpiryInterval)
	}
}

// mqttTopicMatches applies MQTT wildcard rules ('+' one level, a final '#' all the rest).
// A substring check is not enough: "falcon/player/fpp-player/#" never mentions "command"
// yet delivers ".../command/run".
func mqttTopicMatches(filter, topic string) bool {
	filterLevels := strings.Split(filter, "/")
	topicLevels := strings.Split(topic, "/")

	for i, f := range filterLevels {
		if f == "#" {
			// '#' matches this level and everything after it, including
			// zero further levels — valid only as the last filter level,
			// which is the only shape this package or its tests ever
			// construct.
			return true
		}
		if i >= len(topicLevels) {
			// Filter has more levels than the topic and did not end in
			// '#': no match.
			return false
		}
		if f == "+" {
			continue // matches exactly this one level, whatever it is
		}
		if f != topicLevels[i] {
			return false
		}
	}
	// Every filter level matched; the topic matches only if it has no
	// extra levels beyond what the filter accounted for.
	return len(filterLevels) == len(topicLevels)
}

// No filter subscribeAll (the only Subscribe caller) sends may match, under real MQTT
// wildcard rules, a live command topic or anything under "falcon/control/".
func TestSubscriptionFiltersNeverIncludeCommandTopics(t *testing.T) {
	c, err := New(Options{
		BrokerURL: "tcp://127.0.0.1:1",
		Hosts:     map[string]string{"main": "fpp-player", "remote": "fpp-remote-a"},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	var captured []string
	fake := &fakeSubscriber{}
	c.subscribeAll(context.Background(), fake)
	for _, sub := range fake.subscriptions {
		captured = append(captured, sub.Topic)
	}

	if len(captured) == 0 {
		t.Fatalf("subscribeAll issued no subscriptions at all; test setup is broken")
	}

	// Concrete, real topics a live FPP or the operator's own control
	// surface actually publishes to (section 0) — not filters themselves,
	// resolved against captured via real MQTT matching semantics, never a
	// substring search.
	forbiddenTopics := []string{
		"falcon/player/fpp-player/command/run",
		"falcon/player/fpp-player/command/preset/triggered",
		"falcon/player/fpp-remote-a/command/run",
		"falcon/player/fpp-remote-a/command/preset/triggered",
		"falcon/control/power",
		"falcon/control/projectors",
		"falcon/control/transmitter",
		"falcon/control/brightness",
	}

	for _, filter := range captured {
		for _, topic := range forbiddenTopics {
			if mqttTopicMatches(filter, topic) {
				t.Errorf("subscription filter %q matches forbidden live topic %q under real MQTT wildcard semantics", filter, topic)
			}
		}
	}
}

// TestPublishHandlerNeverStoresCommandTopicPayload is the second, deeper
// layer of the same guarantee: even IF a broker delivered a command topic
// to this client (e.g. via a broader subscription this package does not
// actually create), the publish handler must never store or process it.
// This exercises newPublishHandler directly rather than relying solely on
// "we never subscribe to it" holding forever.
func TestPublishHandlerNeverStoresCommandTopicPayload(t *testing.T) {
	c, err := New(Options{
		BrokerURL: "tcp://127.0.0.1:1",
		Hosts:     map[string]string{"main": "fpp-player"},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	deliver(c, "falcon/player/fpp-player/command/run", []byte(`{"command":"Stop Now"}`), false)

	snap := c.store.snapshot("main")
	if _, stored := snap["command/run"]; stored {
		t.Errorf("a command/run publish was stored in the message store; it must be silently discarded, never processed")
	}
	if len(snap) != 0 {
		t.Errorf("message store for instance %q = %v, want empty (no topic outside topicSpecs was ever stored)", "main", snap)
	}
}

// fakeSubscriber records every Subscribe call without needing a real
// broker connection, mirroring internal/coordinator/broker's own
// subscriber-fake test pattern.
type fakeSubscriber struct {
	subscriptions []subscribeOptionRecord
}

// subscribeOptionRecord keeps every subscription option subscribeAll asks for, including
// RetainAsPublished, which TestSubscribeAllSetsRetainAsPublishedFalse depends on.
type subscribeOptionRecord struct {
	Topic             string
	QoS               byte
	RetainAsPublished bool
}

func (f *fakeSubscriber) Subscribe(_ context.Context, s *paho.Subscribe) (*paho.Suback, error) {
	for _, opt := range s.Subscriptions {
		f.subscriptions = append(f.subscriptions, subscribeOptionRecord{
			Topic:             opt.Topic,
			QoS:               opt.QoS,
			RetainAsPublished: opt.RetainAsPublished,
		})
	}
	return nil, nil
}

// RetainAsPublished must be false, so RETAIN is set only on replayed retained values. This
// fleet publishes every topic retained, so true would mark every live message retained and
// leave every signal unknown_age, never current.
func TestSubscribeAllSetsRetainAsPublishedFalse(t *testing.T) {
	c, err := New(Options{
		BrokerURL: "tcp://127.0.0.1:1",
		Hosts:     map[string]string{"main": "fpp-player", "remote": "fpp-remote-a"},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	fake := &fakeSubscriber{}
	c.subscribeAll(context.Background(), fake)
	if len(fake.subscriptions) == 0 {
		t.Fatalf("subscribeAll issued no subscriptions at all; test setup is broken")
	}

	for _, sub := range fake.subscriptions {
		if sub.RetainAsPublished {
			t.Errorf("subscription %q has RetainAsPublished = true, want false: this fleet publishes every topic retained (contract section 1.2), so true would set the RETAIN flag on every live forward too, making every configured host's signals render unknown_age forever — the ghost rule applied fleet-wide", sub.Topic)
		}
	}
}
