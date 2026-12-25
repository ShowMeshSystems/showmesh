package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"runtime"
	"time"

	"github.com/showmeshsystems/showmesh/internal/agent/config"
	"github.com/showmeshsystems/showmesh/internal/version"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// advertiseTimeout bounds the on-connect hello and LWT-online publish pair so a hung publish cannot
// leak its goroutine. Capability detection never runs inside this budget (see scheduleCapabilityDetection).
const advertiseTimeout = 10 * time.Second

// capabilityDetectionTimeout bounds one background detection run
// (scheduleCapabilityDetection), independent of advertiseTimeout.
// detectCapabilities's own worst case is 2 real gst-launch-1.0 probes
// (render surface format, NDI send) plus detectAudioCapabilities's own
// worst case of up to 1 + 2*maxProbedDevices ([audio.Discover]'s engine
// probe, plus an unconstrained and an LTC-constrained probe per candidate
// route) — 11 probes today, each bounded by its own package's probeTimeout
// (8s), for 88s worst case. This budget must stay comfortably above that
// sum; widen it if either probe count or either probeTimeout grows.
var capabilityDetectionTimeout = 120 * time.Second

// willDisconnectReason is the Reason recorded on the Will payload
// registered at CONNECT time (see newMQTTConn). It describes what the
// broker firing this payload means, not what actually happened — the agent
// cannot know why it disconnected before the fact, only that if the broker
// ever publishes this payload verbatim, the disconnect was not a clean one
// (see shutdownCleanly for the clean-stop path, which publishes its own
// distinct reason and pre-empts this payload from ever being sent).
const willDisconnectReason = "unexpected disconnect: broker-fired last will"

// buildLWTEnvelope builds a showmesh.node.lwt/v1 envelope for nodeID,
// stamping SentAt from now. See mqttproto.LWTPayload's doc comment, and
// newMQTTConn's, for why a caller using this for the registered Will must
// not read the resulting SentAt as a time of death.
func buildLWTEnvelope(now func() time.Time, nodeID string, online bool, reason string) (mqttproto.Envelope, error) {
	return mqttproto.NewLWTEnvelope(now, nodeID, mqttproto.LWTPayload{Online: online, Reason: reason})
}

// platformString renders this process's platform in ARCHITECTURE section
// 6's "os-arch" style, e.g. "linux-amd64".
func platformString() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// isWildcardHost reports whether host is empty or a wildcard bind address.
func isWildcardHost(host string) bool {
	ip := net.ParseIP(host)
	return host == "" || (ip != nil && ip.IsUnspecified())
}

// isLocalOnlyHost reports whether host is a loopback or link-local address,
// which the coordinator on another host cannot dial.
func isLocalOnlyHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

// outboundAddress returns the local address this node's routing table
// would use to reach host, via a UDP "connect" (RFC-standard idiom: no
// packet is ever sent, only a route looked up and a local address bound).
// This is [resolveInboundListener]'s fallback source: this package's MQTT
// client (eclipse/paho.golang/autopaho) does not expose its own connection's
// local address, so the address this node would use to reach the SAME host
// (the broker) stands in for it.
func outboundAddress(host string) (string, error) {
	conn, err := net.Dial("udp", net.JoinHostPort(host, "9"))
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.IP.IsUnspecified() || isLocalOnlyHost(addr.IP.String()) {
		return "", fmt.Errorf("no usable local address toward %q", host)
	}
	return addr.IP.String(), nil
}

// resolveInboundListener computes [mqttproto.HelloPayload.InboundListener]:
// empty when the FPP Connect listener is not bound (status reports not
// listening, see runFPPConnectHTTPListener's own bind-failure path), the
// listener's own configured host when it is bound to one specific,
// non-wildcard address, otherwise the local address this node uses to
// reach its MQTT broker (never a wildcard or loopback address, which the
// coordinator, on a different host, could never dial back).
func resolveInboundListener(cfg config.Config, status *fppConnectHTTPStatus, logger *slog.Logger) string {
	if status == nil {
		return ""
	}
	listening, _, _ := status.get()
	if !listening {
		return ""
	}

	host, port, err := net.SplitHostPort(cfg.FPPConnectListenAddr)
	if err != nil {
		logger.Warn("failed to parse the fppconnect listen address while building this node's inbound listener address", "listen_addr", cfg.FPPConnectListenAddr, "error", err)
		return ""
	}
	if isLocalOnlyHost(host) {
		return ""
	}
	if !isWildcardHost(host) {
		return net.JoinHostPort(host, port)
	}

	brokerHost := cfg.MQTTBroker
	if u, err := url.Parse(cfg.MQTTBroker); err == nil && u.Hostname() != "" {
		brokerHost = u.Hostname()
	}
	ip, err := outboundAddress(brokerHost)
	if err != nil {
		logger.Warn("failed to resolve this node's outbound address toward its mqtt broker; this node's hello will report no inbound listener address", "broker_host", brokerHost, "error", err)
		return ""
	}
	return net.JoinHostPort(ip, port)
}

// publishHello publishes cfg's identity and the given caps to the retained hello topic and returns their
// count. It never detects, so detection cannot delay a hello. inboundListener is
// [mqttproto.HelloPayload.InboundListener], empty when this node runs no inbound listener.
func publishHello(ctx context.Context, pub Publisher, cfg config.Config, bootID string, startedAt time.Time, caps capability.Set, inboundListener string) (int, error) {
	topic, err := mqttproto.HelloTopic(cfg.NodeID)
	if err != nil {
		return 0, fmt.Errorf("building hello topic: %w", err)
	}
	caps = withSoftwareCapabilities(caps)

	env, err := mqttproto.NewHelloEnvelope(time.Now, cfg.NodeID, mqttproto.HelloPayload{
		Label:           cfg.NodeLabel,
		Platform:        platformString(),
		AgentVersion:    version.Version,
		BootID:          bootID,
		StartedAt:       startedAt,
		Capabilities:    caps,
		InboundListener: inboundListener,
	})
	if err != nil {
		return 0, fmt.Errorf("building hello envelope: %w", err)
	}

	payload, err := json.Marshal(env)
	if err != nil {
		return 0, fmt.Errorf("marshaling hello envelope: %w", err)
	}

	if err := pub.Publish(ctx, topic, mqttproto.HelloDeliveryPolicy.QoS, mqttproto.HelloDeliveryPolicy.Retain, payload); err != nil {
		return 0, err
	}
	return len(caps), nil
}

// publishLWT publishes an online/reason LWT payload to nodeID's LWT topic,
// using mqttproto.LWTDeliveryPolicy's retain and QoS.
func publishLWT(ctx context.Context, pub Publisher, nodeID string, online bool, reason string) error {
	topic, err := mqttproto.LWTTopic(nodeID)
	if err != nil {
		return fmt.Errorf("building lwt topic: %w", err)
	}

	env, err := buildLWTEnvelope(time.Now, nodeID, online, reason)
	if err != nil {
		return fmt.Errorf("building lwt envelope: %w", err)
	}

	payload, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshaling lwt envelope: %w", err)
	}

	return pub.Publish(ctx, topic, mqttproto.LWTDeliveryPolicy.QoS, mqttproto.LWTDeliveryPolicy.Retain, payload)
}

// publishOnline publishes "online: true" to nodeID's LWT topic. Called on
// every successful connect, including reconnects — see newMQTTConn's
// OnConnectionUp.
func publishOnline(ctx context.Context, pub Publisher, nodeID string) error {
	return publishLWT(ctx, pub, nodeID, true, "connected")
}

// publishOffline publishes "online: false" to nodeID's LWT topic with the
// given reason. Used by shutdownCleanly for a planned stop; the registered
// Will (see newMQTTConn) covers the unplanned case and is never invoked by
// this function directly.
func publishOffline(ctx context.Context, pub Publisher, nodeID, reason string) error {
	return publishLWT(ctx, pub, nodeID, false, reason)
}

// capabilitiesForImmediateHello never probes, so nothing that can block is on this path. An operator
// override in cfg.Capabilities wins; otherwise it is the last detected set, empty before the first run.
func capabilitiesForImmediateHello(cfg config.Config) capability.Set {
	if len(cfg.Capabilities) != 0 {
		return cfg.Capabilities
	}
	cached, _ := detectedCapabilityCache.snapshot()
	return cached
}

// scheduleCapabilityDetection triggers detection through [capabilityGate], never concurrently or with a stale
// result winning, then republishes hello. It does nothing under an operator override. ctx must be the
// agent's lifetime context, so detection outlives advertiseTimeout and the connect or rebuild that asked.
func scheduleCapabilityDetection(ctx context.Context, pub Publisher, cfg config.Config, bootID string, startedAt time.Time, status *fppConnectHTTPStatus, logger *slog.Logger) {
	if len(cfg.Capabilities) != 0 {
		return
	}
	capabilityGate.trigger(func(gen uint64) {
		runCapabilityDetection(ctx, pub, cfg, bootID, startedAt, status, logger, gen)
	})
}

// runCapabilityDetection is [capabilityDetectionGate]'s own run body for
// one detect+publish cycle tagged with gen: it probes, then checks gen is
// still current BEFORE storing or publishing anything, so a cycle a
// newer trigger has already superseded drops its own result silently
// instead of overwriting a fresher one that finished first (or will
// finish after it). Called only via [capabilityDetectionGate.trigger],
// never directly.
func runCapabilityDetection(ctx context.Context, pub Publisher, cfg config.Config, bootID string, startedAt time.Time, status *fppConnectHTTPStatus, logger *slog.Logger, gen uint64) {
	detectCtx, cancel := context.WithTimeout(ctx, capabilityDetectionTimeout)
	defer cancel()
	caps := capabilityDetector(detectCtx)

	if !capabilityGate.isCurrent(gen) {
		logger.Info("dropped a superseded capability detection result", "node_id", cfg.NodeID, "generation", gen)
		return
	}
	detectedCapabilityCache.store(caps)

	pubCtx, cancel2 := context.WithTimeout(ctx, advertiseTimeout)
	defer cancel2()
	inboundListener := resolveInboundListener(cfg, status, logger)
	if n, err := publishHello(pubCtx, pub, cfg, bootID, startedAt, caps, inboundListener); err != nil {
		logPublishFailure(logger, "hello (post-detection republish)", cfg.NodeID, err)
	} else {
		logger.Info("republished hello after capability detection", "node_id", cfg.NodeID, "capability_count", n)
	}
}

// publishAdvertisement publishes the retained hello, then retained "online: true", on every connect.
// Each is best-effort and only logged: OnConnectionUp must not block. It never probes, so a hung
// gst-launch-1.0 cannot cost the node its hello.
func publishAdvertisement(ctx context.Context, pub Publisher, cfg config.Config, bootID string, startedAt time.Time, status *fppConnectHTTPStatus, logger *slog.Logger) {
	pubCtx, cancel := context.WithTimeout(ctx, advertiseTimeout)
	defer cancel()

	caps := capabilitiesForImmediateHello(cfg)
	inboundListener := resolveInboundListener(cfg, status, logger)
	if n, err := publishHello(pubCtx, pub, cfg, bootID, startedAt, caps, inboundListener); err != nil {
		logPublishFailure(logger, "hello", cfg.NodeID, err)
	} else {
		logger.Info("published hello", "node_id", cfg.NodeID, "capability_count", n)
	}

	if err := publishOnline(pubCtx, pub, cfg.NodeID); err != nil {
		logPublishFailure(logger, "lwt online=true", cfg.NodeID, err)
	} else {
		logger.Info("published lwt online=true", "node_id", cfg.NodeID)
	}

	// No "go" here: scheduleCapabilityDetection only ever triggers
	// capabilityGate, which decides for itself whether to start a new
	// detection goroutine or coalesce this into an already-running one,
	// and returns immediately either way.
	scheduleCapabilityDetection(ctx, pub, cfg, bootID, startedAt, status, logger)
}

// logPublishFailure logs a failed publish of what (a short description,
// e.g. "hello" or "lwt online=true"), distinguishing an ADR-024 decision 10
// ACL rejection — a permanent condition where the broker accepted the
// connection and discarded the message — from every other publish failure,
// which is logged as a transient error the caller's own retry path (the
// next reconnect, for hello/online; the next tick, for a heartbeat) is
// expected to resolve on its own. See ErrPublishNotAuthorized's doc comment
// in mqtt.go.
func logPublishFailure(logger *slog.Logger, what, nodeID string, err error) {
	if errors.Is(err, ErrPublishNotAuthorized) {
		logger.Error("failed to publish "+what+": rejected by broker ACL (not authorized); this node's control-plane visibility is degraded until the credential/ACL is fixed",
			"node_id", nodeID, "error", err)
		return
	}
	logger.Error("failed to publish "+what, "node_id", nodeID, "error", err)
}
