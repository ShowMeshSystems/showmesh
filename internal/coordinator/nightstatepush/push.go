// Package nightstatepush tells nodes whether a night session is open
// (ADR-067), over the node command topic: on change, on node hello, and on a
// slow resend so a missed send heals. Best effort; nothing waits on it.
package nightstatepush

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/capability"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

// Action is the node command this package sends.
const Action = "night.state.set"

const pushIssuer = "showmesh-coordinator-night-state"

const publishTimeout = 5 * time.Second

// keyBucket is how long resends of one state reuse an idempotency key.
const keyBucket = 10 * time.Minute

// Publisher is *broker.BrokerManager's publish method.
type Publisher interface {
	Publish(ctx context.Context, topic string, qos byte, retain bool, payload []byte) error
}

// The node answers a known key from its cache without applying it, so pushes
// that land out of order leave it wrong. The time bucket in the key bounds that:
// the first resend in a new bucket is applied.
func idempotencyKeyFor(nodeID string, open bool, sessionID string, at time.Time) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%t\x00%s\x00%d", nodeID, open, sessionID, at.Truncate(keyBucket).Unix())
	return fmt.Sprintf("%s/%s/%s", Action, nodeID, hex.EncodeToString(h.Sum(nil))[:16])
}

// gatesTestTriggers reports whether the node acts on the night state at all.
func gatesTestTriggers(n store.NodeRecord) bool {
	if n.Hello == nil {
		return false
	}
	_, ok := n.Hello.Capabilities.Lookup(capability.CueTestTriggers)
	return ok
}

// Push sends {"open": open} to nodeID. sessionID names the night session
// open was read from.
func Push(ctx context.Context, pub Publisher, now func() time.Time, nodeID string, open bool, sessionID string) error {
	topic, err := mqttproto.CmdTopic(nodeID)
	if err != nil {
		return err
	}
	cmd := mqttproto.CmdPayload{
		CommandID: uuid.NewString(), IdempotencyKey: idempotencyKeyFor(nodeID, open, sessionID, now()), Action: Action,
		Target: mqttproto.CmdTarget{Kind: "node", ID: nodeID}, Params: map[string]any{"open": open},
		Issuer:             mqttproto.CmdIssuer{PrincipalID: pushIssuer, PrincipalName: pushIssuer},
		ConfirmationMethod: "evidence",
	}
	env, err := mqttproto.NewCmdEnvelope(now, nodeID, cmd)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	pctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	return pub.Publish(pctx, topic, mqttproto.CmdDeliveryPolicy.QoS, mqttproto.CmdDeliveryPolicy.Retain, raw)
}

// BestEffort pushes the current night state to one node if it gates test
// triggers, logging failures.
func BestEffort(ctx context.Context, st *store.Store, pub Publisher, now func() time.Time, nodeID string, logger *slog.Logger) {
	err := bestEffort(ctx, st, pub, now, nodeID)
	if err != nil && logger != nil {
		logger.Warn("night state push failed", "node_id", nodeID, "error", err)
	}
}

func bestEffort(ctx context.Context, st *store.Store, pub Publisher, now func() time.Time, nodeID string) error {
	n, err := st.GetNode(ctx, nodeID)
	if errors.Is(err, store.ErrNodeNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get node: %w", err)
	}
	if !gatesTestTriggers(n) {
		return nil
	}
	open, sessionID, err := assetsync.CurrentNightSession(ctx, st)
	if err != nil {
		return err
	}
	return Push(ctx, pub, now, nodeID, open, sessionID)
}

// Loop pushes the night state to every node that gates test triggers when it
// changes and every Resend otherwise. Poll is how often the night session is read.
type Loop struct {
	Store  *store.Store
	Pub    Publisher
	Now    func() time.Time
	Logger *slog.Logger
	Poll   time.Duration
	Resend time.Duration

	sent     bool
	lastOpen bool
	lastAll  time.Time
}

// Run runs passes until ctx ends.
func (l *Loop) Run(ctx context.Context) {
	ticker := time.NewTicker(l.Poll)
	defer ticker.Stop()
	for {
		l.Pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Pass reads the night state once and pushes it when it changed or the
// resend interval elapsed.
func (l *Loop) Pass(ctx context.Context) {
	open, sessionID, err := assetsync.CurrentNightSession(ctx, l.Store)
	if err != nil {
		l.warn("night state push: read night session failed", "error", err)
		return
	}
	now := l.Now()
	if l.sent && open == l.lastOpen && now.Sub(l.lastAll) < l.Resend {
		return
	}
	nodes, err := l.Store.ListNodes(ctx)
	if err != nil {
		l.warn("night state push: list nodes failed", "error", err)
		return
	}
	for _, n := range nodes {
		if !gatesTestTriggers(n) {
			continue
		}
		if err := Push(ctx, l.Pub, l.Now, n.NodeID, open, sessionID); err != nil {
			l.warn("night state push failed", "node_id", n.NodeID, "open", open, "error", err)
		}
	}
	l.sent, l.lastOpen, l.lastAll = true, open, now
}

func (l *Loop) warn(msg string, args ...any) {
	if l.Logger != nil {
		l.Logger.Warn(msg, args...)
	}
}
