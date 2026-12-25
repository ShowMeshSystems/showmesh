package coordinator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/enrollment"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

const (
	integrationBrokerReconcileInterval = 10 * time.Second
	// replacedIntegrationBrokerGrace outlives the longest response wait, so an
	// action already waiting on a replaced connection still gets its answer.
	replacedIntegrationBrokerGrace     = 130 * time.Second
	integrationBrokerDisconnectTimeout = 5 * time.Second
	// builtInLoginRetryInterval is the least time between two attempts to
	// write the built-in broker's login, so a repeated failure or an outside
	// writer cannot make the broker reload constantly.
	builtInLoginRetryInterval = time.Minute
	// builtInRejectionGrace covers the broker's reload after a password file
	// change plus the connection's first retries.
	builtInRejectionGrace = 30 * time.Second
	// builtInReconnectLimit is the longest wait between connection attempts to
	// the built-in broker, so actions recover soon after the operator restarts it.
	builtInReconnectLimit = time.Minute
)

// Operator notices, served beside the broker list.
const (
	builtInIDInVariableNotice = "SHOWMESH_INTEGRATION_BROKERS names a broker built-in, an id reserved for the built-in broker, so messages to built-in are not sent. " +
		"Remove the variable, restart the coordinator, add that broker under another id, then move its actions to the new id; actions not moved will use ShowMesh's own broker."
	builtInLoginIsNodeNotice = "A node named integration uses the broker login reserved for MQTT actions, so the built-in broker is not available to actions. " +
		"Enroll that node under another id, then remove the integration line from the broker's passwd file."
	builtInLoginOwnerUnknownNotice = "The coordinator could not check whether a node uses the integration broker login, so the built-in broker is not available to actions. " +
		"Check the coordinator log for the cause."
	builtInLoginNotSetUpNotice = "The coordinator could not set up its integration login on the built-in broker, so that broker is not available to actions. " +
		"Fix the cause named in the coordinator log, or set SHOWMESH_BROKER_MODE=external and restart the coordinator if you use your own broker."
	builtInLoginRefusedNotice = "The built-in broker refuses the integration login although its passwd file holds the right password, so actions on it fail. " +
		"Restart the built-in broker; ShowMesh reconnects within about a minute."
	builtInLoginReplacedNotice = "The integration login in the built-in broker's passwd file was changed again, so actions on that broker fail. " +
		"ShowMesh recreates the login within a minute; stop whatever else writes that file."
	builtInLoginWriteFailedNotice = "The built-in broker refuses the integration login and ShowMesh could not recreate it, so actions on that broker fail. " +
		"Fix the cause named in the coordinator log; ShowMesh tries again every minute."
)

// builtInLoginRefusedLog replaces the connection's own message, which names
// the settings of the coordinator's login instead of this one.
const builtInLoginRefusedLog = "the built-in broker refused the integration login used for MQTT actions; " +
	"ShowMesh keeps trying, and Settings, MQTT brokers says if you need to act"

// disconnectIntegrationBroker bounds a disconnect, which otherwise waits
// forever on a connection that never came up.
func disconnectIntegrationBroker(bm *broker.BrokerManager) error {
	ctx, cancel := context.WithTimeout(context.Background(), integrationBrokerDisconnectTimeout)
	defer cancel()
	return bm.Disconnect(ctx)
}

// integrationBrokerStore is the slice of *store.Store the broker set reads.
type integrationBrokerStore interface {
	ListConfigObjects(ctx context.Context, kind string) ([]store.ConfigObjectRecord, error)
	GetConfigRevision(ctx context.Context, kind, id string, revision int64) (store.ConfigRevisionRecord, error)
	GetCredential(ctx context.Context, kind, objectID, field string) (string, bool, error)
}

type runningIntegrationBroker struct {
	cfg config.IntegrationBroker
	bm  *broker.BrokerManager
}

// integrationBrokerSet keeps registry connected to the brokers an mqtt action
// may name: the built-in broker, when available, plus every stored
// integration.broker, or the unmigrated environment list when migration failed.
type integrationBrokerSet struct {
	st           integrationBrokerStore
	registry     *broker.Registry
	clientIDBase string
	login        *builtInLogin
	envFallback  []config.IntegrationBroker
	logger       *slog.Logger
	now          func() time.Time
	connect      func(ctx context.Context, b config.IntegrationBroker, clientID string) (*broker.BrokerManager, error)
	wake         chan struct{}
	// reconnectLimit is builtInReconnectLimit, shorter in tests.
	reconnectLimit time.Duration

	// Used only by reconcile, which never runs twice at once.
	connections      map[string]int
	nextLoginAttempt time.Time
	rejectedSince    time.Time

	mu            sync.Mutex
	running       map[string]runningIntegrationBroker
	builtIn       *config.IntegrationBroker
	builtInNotice string
	envNotice     string
}

// newIntegrationBrokerSet takes login nil when no action may reach the
// built-in broker, and envBrokers as SHOWMESH_INTEGRATION_BROKERS declares them.
func newIntegrationBrokerSet(ctx context.Context, st integrationBrokerStore, clientIDBase string, login *builtInLogin, envBrokers, envFallback []config.IntegrationBroker, now func() time.Time, logger *slog.Logger) *integrationBrokerSet {
	s := &integrationBrokerSet{
		st: st, registry: broker.NewRegistry(), clientIDBase: clientIDBase,
		login: login, envFallback: envFallback, logger: logger, now: now,
		reconnectLimit: builtInReconnectLimit, connections: map[string]int{},
		running: map[string]runningIntegrationBroker{}, wake: make(chan struct{}, 1),
	}
	s.connect = s.connectBroker
	if namesBuiltInBroker(envBrokers) {
		s.envNotice = builtInIDInVariableNotice
		logger.Warn(s.envNotice)
	}
	if login != nil {
		s.ensureBuiltIn(ctx)
	}
	return s
}

// nextClientID never returns the same id twice, so a replaced connection that
// is still finishing its waits is not evicted by its replacement. The
// underscore cannot occur in a broker id, so two brokers cannot collide.
func (s *integrationBrokerSet) nextClientID(id string) string {
	s.connections[id]++
	clientID := s.clientIDBase + "-integration-" + id
	if n := s.connections[id]; n > 1 {
		clientID += "_" + strconv.Itoa(n)
	}
	return clientID
}

func (s *integrationBrokerSet) connectBroker(ctx context.Context, b config.IntegrationBroker, clientID string) (*broker.BrokerManager, error) {
	var opts []broker.Option
	if b.ID == config.BuiltInIntegrationBrokerID {
		opts = append(opts, broker.WithMaxReconnectDelay(s.reconnectLimit), broker.WithRefusedMessage(builtInLoginRefusedLog))
	}
	return broker.NewBrokerManager(ctx, config.Config{
		MQTTBroker:   b.URL,
		MQTTClientID: clientID,
		MQTTUsername: b.Username,
		MQTTPassword: b.Password,
	}, s.logger, nil, nil, nil, opts...)
}

// ensureBuiltIn offers the built-in broker, or records why it cannot and when
// to try again.
func (s *integrationBrokerSet) ensureBuiltIn(ctx context.Context) {
	b, notice := s.login.ensure(ctx)
	if b == nil {
		s.nextLoginAttempt = s.now().Add(builtInLoginRetryInterval)
	}
	s.setBuiltIn(b, notice)
}

// setBuiltIn records the built-in broker entry and what the operator must know about it.
func (s *integrationBrokerSet) setBuiltIn(b *config.IntegrationBroker, notice string) {
	s.mu.Lock()
	changed := s.builtInNotice != notice
	s.builtIn, s.builtInNotice = b, notice
	s.mu.Unlock()
	if changed && notice != "" {
		s.logger.Warn(notice)
	}
}

// checkBuiltIn repairs the built-in broker's login after its password file
// changed, and offers the broker again once whatever kept it away is fixed.
func (s *integrationBrokerSet) checkBuiltIn(ctx context.Context) {
	if s.login == nil {
		return
	}
	s.mu.Lock()
	current, notice := s.builtIn, s.builtInNotice
	conn, connected := s.running[config.BuiltInIntegrationBrokerID]
	s.mu.Unlock()
	now := s.now()
	if current == nil {
		if !now.Before(s.nextLoginAttempt) {
			s.ensureBuiltIn(ctx)
		}
		return
	}
	if !connected {
		return
	}
	state := conn.bm.State()
	if !state.Rejected {
		if state.Connected {
			s.rejectedSince = time.Time{}
			s.setBuiltIn(current, "")
		}
		return
	}

	matches, err := s.login.files.PasswordMatches(current.Username, current.Password)
	switch {
	case err != nil:
		if notice != builtInLoginWriteFailedNotice {
			s.logger.Warn("could not check the integration login in the built-in broker's password file", "error", err)
		}
		s.setBuiltIn(current, builtInLoginWriteFailedNotice)
	case matches:
		if s.rejectedSince.IsZero() {
			s.rejectedSince = now
		}
		if now.Sub(s.rejectedSince) >= builtInRejectionGrace {
			s.setBuiltIn(current, builtInLoginRefusedNotice)
		}
	case now.Before(s.nextLoginAttempt):
		if notice == "" {
			s.setBuiltIn(current, builtInLoginReplacedNotice)
		}
	default:
		s.nextLoginAttempt = now.Add(builtInLoginRetryInterval)
		s.rejectedSince = time.Time{}
		password, err := s.login.recreate(ctx)
		if err != nil {
			s.logger.Warn("could not recreate the built-in broker's integration login", "error", err)
			s.setBuiltIn(current, builtInLoginWriteFailedNotice)
			return
		}
		s.setBuiltIn(s.login.entry(password), "")
	}
}

// Notices returns what the operator must act on before actions reach every broker they name.
func (s *integrationBrokerSet) Notices() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, n := range []string{s.envNotice, s.builtInNotice} {
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}

// BuiltIn returns the built-in broker entry while actions may use it.
func (s *integrationBrokerSet) BuiltIn() (config.IntegrationBroker, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.builtIn == nil {
		return config.IntegrationBroker{}, false
	}
	return *s.builtIn, true
}

// IntegrationBrokers returns every broker an action may name right now, built-in first.
func (s *integrationBrokerSet) IntegrationBrokers(ctx context.Context) ([]config.IntegrationBroker, error) {
	var out []config.IntegrationBroker
	if b, ok := s.BuiltIn(); ok {
		out = append(out, b)
	}
	if s.envFallback != nil {
		return append(out, s.envFallback...), nil
	}
	stored, err := readStoredIntegrationBrokers(ctx, s.st)
	if err != nil {
		return nil, err
	}
	return append(out, stored...), nil
}

// Notify asks for a reconcile now instead of at the next tick.
func (s *integrationBrokerSet) Notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run reconciles once immediately, then on every tick or Notify until ctx ends.
func (s *integrationBrokerSet) Run(ctx context.Context) {
	ticker := time.NewTicker(integrationBrokerReconcileInterval)
	defer ticker.Stop()
	for {
		s.reconcile(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// reconcile connects added or changed brokers and drops removed ones. A read
// failure leaves every running connection in place.
func (s *integrationBrokerSet) reconcile(ctx context.Context) {
	s.checkBuiltIn(ctx)
	desired, err := s.IntegrationBrokers(ctx)
	if err != nil {
		s.logger.Warn("could not read the integration brokers; keeping the current connections", "error", err)
		return
	}
	want := make(map[string]config.IntegrationBroker, len(desired))
	for _, b := range desired {
		want[b.ID] = b
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for id, cur := range s.running {
		if b, ok := want[id]; ok && b == cur.cfg {
			continue
		}
		s.registry.Unregister(id)
		delete(s.running, id)
		retire := cur.bm
		time.AfterFunc(replacedIntegrationBrokerGrace, func() { _ = disconnectIntegrationBroker(retire) })
		s.logger.Info("integration broker removed or changed; its old connection closes shortly", "broker", id)
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, ok := s.running[id]; ok {
			continue
		}
		b := want[id]
		bm, err := s.connect(ctx, b, s.nextClientID(id))
		if err != nil {
			s.logger.Warn("could not set up the integration broker connection; retrying at the next check", "broker", id, "error", err)
			continue
		}
		if err := s.registry.Register(id, bm); err != nil {
			_ = disconnectIntegrationBroker(bm)
			s.logger.Warn("could not register the integration broker", "broker", id, "error", err)
			continue
		}
		s.running[id] = runningIntegrationBroker{cfg: b, bm: bm}
		s.logger.Info("integration broker connected", "broker", id)
	}
}

// Close disconnects every running connection.
func (s *integrationBrokerSet) Close(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, cur := range s.running {
		s.registry.Unregister(id)
		if err := cur.bm.Disconnect(ctx); err != nil {
			s.logger.Warn("integration broker disconnect error", "broker", id, "error", err)
		}
	}
	s.running = map[string]runningIntegrationBroker{}
}

// readStoredIntegrationBrokers returns every active integration.broker with its password, sorted by id.
func readStoredIntegrationBrokers(ctx context.Context, st integrationBrokerStore) ([]config.IntegrationBroker, error) {
	objs, err := st.ListConfigObjects(ctx, config.IntegrationBrokerConfigKind)
	if err != nil {
		return nil, err
	}
	out := make([]config.IntegrationBroker, 0, len(objs))
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := st.GetConfigRevision(ctx, config.IntegrationBrokerConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return nil, err
		}
		p, err := config.DecodeIntegrationBrokerPayload(rev.PayloadJSON)
		if err != nil {
			return nil, err
		}
		pw, _, err := st.GetCredential(ctx, config.IntegrationBrokerConfigKind, obj.ID, config.IntegrationBrokerPasswordCredentialField)
		if err != nil {
			return nil, err
		}
		out = append(out, config.IntegrationBroker{ID: obj.ID, URL: p.URL, Username: p.Username, Password: pw})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// builtInLoginFiles is the slice of *enrollment.BrokerFiles the built-in login needs.
type builtInLoginFiles interface {
	Check() error
	HasUser(username string) (bool, error)
	PasswordMatches(username, password string) (bool, error)
	Provision(username string) (string, func() error, error)
}

// builtInLoginStore keeps the integration login's password and knows which nodes exist.
type builtInLoginStore interface {
	GetCredential(ctx context.Context, kind, objectID, field string) (string, bool, error)
	SetCredential(ctx context.Context, kind, objectID, field, value string) error
	LatestRedeemedNodeEnrollment(ctx context.Context, nodeID string) (store.NodeEnrollmentCodeRecord, bool, error)
	GetNode(ctx context.Context, nodeID string) (store.NodeRecord, error)
}

// builtInLogin keeps the built-in broker's integration login in the broker
// files and the credential store.
type builtInLogin struct {
	url    string
	files  builtInLoginFiles
	st     builtInLoginStore
	logger *slog.Logger
	// lastFailure keeps a cause that repeats every minute to one log line.
	lastFailure string
}

// newBuiltInLogin returns nil when no action may reach the built-in broker:
// it is not this deployment's broker, or the variable claims its id.
func newBuiltInLogin(cfg config.Config, files builtInLoginFiles, st builtInLoginStore, logger *slog.Logger) *builtInLogin {
	if cfg.BrokerMode != enrollment.BrokerModeBuiltin || namesBuiltInBroker(cfg.IntegrationBrokers) {
		return nil
	}
	return &builtInLogin{url: cfg.MQTTBroker, files: files, st: st, logger: logger}
}

func namesBuiltInBroker(brokers []config.IntegrationBroker) bool {
	return slices.ContainsFunc(brokers, func(b config.IntegrationBroker) bool { return b.ID == config.BuiltInIntegrationBrokerID })
}

// ensure returns the built-in broker entry, creating its login first when the
// broker files lack it. A login that belongs to a node is never touched. When
// the entry is nil, the notice says what to do.
func (l *builtInLogin) ensure(ctx context.Context) (*config.IntegrationBroker, string) {
	b, notice, err := l.tryEnsure(ctx)
	switch {
	case err == nil:
		l.lastFailure = ""
	case err.Error() != l.lastFailure:
		l.lastFailure = err.Error()
		l.logger.Warn("the built-in broker is not offered for MQTT actions", "error", err)
	}
	return b, notice
}

func (l *builtInLogin) tryEnsure(ctx context.Context) (*config.IntegrationBroker, string, error) {
	if err := l.files.Check(); err != nil {
		return nil, builtInLoginNotSetUpNotice, err
	}
	password, stored, err := l.st.GetCredential(ctx, config.IntegrationBrokerConfigKind, config.BuiltInIntegrationBrokerID, config.IntegrationBrokerPasswordCredentialField)
	if err != nil {
		return nil, builtInLoginNotSetUpNotice, fmt.Errorf("read the stored integration login: %w", err)
	}
	hasUser, err := l.files.HasUser(config.BuiltInIntegrationBrokerUsername)
	if err != nil {
		return nil, builtInLoginNotSetUpNotice, err
	}
	stored = stored && password != ""
	if stored && hasUser {
		return l.entry(password), "", nil
	}
	if hasUser {
		node, err := l.loginBelongsToNode(ctx)
		if err != nil {
			return nil, builtInLoginOwnerUnknownNotice, fmt.Errorf("check whether a node uses the integration login: %w", err)
		}
		if node {
			return nil, builtInLoginIsNodeNotice, nil
		}
	}
	password, err = l.recreate(ctx)
	if err != nil {
		return nil, builtInLoginNotSetUpNotice, fmt.Errorf("create the integration login: %w", err)
	}
	return l.entry(password), "", nil
}

func (l *builtInLogin) loginBelongsToNode(ctx context.Context) (bool, error) {
	_, enrolled, err := l.st.LatestRedeemedNodeEnrollment(ctx, config.BuiltInIntegrationBrokerUsername)
	if err != nil || enrolled {
		return enrolled, err
	}
	node, err := l.st.GetNode(ctx, config.BuiltInIntegrationBrokerUsername)
	if errors.Is(err, store.ErrNodeNotFound) {
		return false, nil
	}
	return err == nil && node.Hello != nil, err
}

// recreate writes a new password to the broker files and stores it, or leaves
// both as they were.
func (l *builtInLogin) recreate(ctx context.Context) (string, error) {
	password, undo, err := l.files.Provision(config.BuiltInIntegrationBrokerUsername)
	if err != nil {
		return "", err
	}
	if err := l.st.SetCredential(ctx, config.IntegrationBrokerConfigKind, config.BuiltInIntegrationBrokerID, config.IntegrationBrokerPasswordCredentialField, password); err != nil {
		return "", errors.Join(err, undo())
	}
	l.logger.Info("created the built-in broker's integration login for MQTT actions")
	return password, nil
}

func (l *builtInLogin) entry(password string) *config.IntegrationBroker {
	return &config.IntegrationBroker{
		ID: config.BuiltInIntegrationBrokerID, URL: l.url, Username: config.BuiltInIntegrationBrokerUsername,
		Password: password, TopicPrefix: config.BuiltInIntegrationTopicPrefix,
	}
}

var _ builtInLoginFiles = (*enrollment.BrokerFiles)(nil)

// migrateIntegrationBrokersFromEnv stores SHOWMESH_INTEGRATION_BROKERS once,
// when nothing is stored yet (ADR-039 decision 3). It returns the environment
// list as a fallback when the store cannot take it, and never refuses to start.
// An entry named built-in is neither stored nor in the fallback.
func migrateIntegrationBrokersFromEnv(ctx context.Context, st *store.Store, identitySvc identity.Service, env []config.IntegrationBroker, now func() time.Time, logger *slog.Logger) (fallback []config.IntegrationBroker) {
	env = slices.DeleteFunc(slices.Clone(env), func(b config.IntegrationBroker) bool { return b.ID == config.BuiltInIntegrationBrokerID })
	if len(env) == 0 {
		return nil
	}
	objs, err := st.ListConfigObjects(ctx, config.IntegrationBrokerConfigKind)
	if err != nil {
		logger.Error("could not read the stored integration brokers; using SHOWMESH_INTEGRATION_BROKERS for this run", "error", err)
		return env
	}
	if len(objs) > 0 {
		logger.Warn("SHOWMESH_INTEGRATION_BROKERS is still set. The stored brokers are used and this variable is ignored; remove it and restart to allow edits.")
		return nil
	}
	err = identitySvc.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
		for _, b := range env {
			payload, perr := config.EncodeIntegrationBrokerPayload(config.IntegrationBrokerPayload{URL: b.URL, Username: b.Username, PasswordSet: b.Password != ""})
			if perr != nil {
				return identity.AuditEntry{}, perr
			}
			if _, cerr := tx.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
				Kind: config.IntegrationBrokerConfigKind, ObjectID: b.ID, Revision: 1, PayloadJSON: payload,
				Source: config.IntegrationBrokerSourceMigration,
				Note:   "migrated from SHOWMESH_INTEGRATION_BROKERS at coordinator startup",
			}); cerr != nil {
				return identity.AuditEntry{}, cerr
			}
			if _, aerr := tx.ActivateConfigRevision(ctx, config.IntegrationBrokerConfigKind, b.ID, 1); aerr != nil {
				return identity.AuditEntry{}, aerr
			}
			if b.Password != "" {
				if serr := tx.SetCredential(ctx, config.IntegrationBrokerConfigKind, b.ID, config.IntegrationBrokerPasswordCredentialField, b.Password); serr != nil {
					return identity.AuditEntry{}, serr
				}
			}
		}
		return identity.AuditEntry{
			Timestamp: now(), Action: "config.migrate", Target: config.IntegrationBrokerConfigKind,
			Params: map[string]any{"source": config.IntegrationBrokerSourceMigration, "brokerCount": len(env)},
			Kind:   identity.AuditAdmin,
		}, nil
	})
	if err != nil {
		logger.Error("could not store SHOWMESH_INTEGRATION_BROKERS as integration brokers. The coordinator is using the "+
			"variable for this run and retries on the next start; do not remove it yet.", "error", err)
		return env
	}
	logger.Warn("stored SHOWMESH_INTEGRATION_BROKERS as integration brokers. Remove the variable and restart to allow edits.")
	return nil
}
