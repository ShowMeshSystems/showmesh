// Package coordinator wires the coordinator's config, SQLite store,
// inventory, MQTT broker connection, and HTTP server together and runs
// them until shutdown. Per ADR-001 it is never a scheduler and per ADR-008
// its loss (and the broker's) must never affect a running show.
package coordinator

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/api"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetstore"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/audioconfigpush"
	"github.com/showmeshsystems/showmesh/internal/coordinator/audiorendition"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/clockconfigpush"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/audioalignment"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/fpp"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/fppbrightness"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/fppplugin"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/nodeaudio"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/nodeclock"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/nodefallback"
	"github.com/showmeshsystems/showmesh/internal/coordinator/collector/noderender"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/displayceiling"
	"github.com/showmeshsystems/showmesh/internal/coordinator/enrollment"
	"github.com/showmeshsystems/showmesh/internal/coordinator/fallbackhold"
	"github.com/showmeshsystems/showmesh/internal/coordinator/fallbackreconcile"
	"github.com/showmeshsystems/showmesh/internal/coordinator/fppconnectpush"
	"github.com/showmeshsystems/showmesh/internal/coordinator/httpapi"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/macro"
	"github.com/showmeshsystems/showmesh/internal/coordinator/nightstatepush"
	"github.com/showmeshsystems/showmesh/internal/coordinator/preview"
	"github.com/showmeshsystems/showmesh/internal/coordinator/readiness"
	"github.com/showmeshsystems/showmesh/internal/coordinator/signingkey"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/internal/coordinator/versions"
	"github.com/showmeshsystems/showmesh/internal/version"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
	"github.com/showmeshsystems/showmesh/pkg/observation"
)

// Run loads config, starts the MQTT connection manager and HTTP server, and
// blocks until a shutdown signal is received. It returns a process exit
// code.
func Run() int {
	cfg, err := config.LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "showmesh-coordinator: config error: %v\n", err)
		return 1
	}

	logger := newLogger(cfg.LogLevel)

	logger.Info("starting showmesh-coordinator",
		"version", version.Version,
		"commit", version.Commit,
		"build_date", version.BuildDate,
		"http_addr", cfg.HTTPAddr,
		"mqtt_broker", cfg.MQTTBroker,
		"mqtt_client_id", cfg.MQTTClientID,
		"mqtt_username_set", cfg.MQTTUsername != "",
		"data_dir", cfg.DataDir,
		"log_level", cfg.LogLevel,
		"api_reads_closed", cfg.CloseReads,
		"fpp_endpoint_count", len(cfg.FPPEndpoints),
	)

	// ADR-024 decision 2, carrying ADR-021 rule 3 forward: reads stay open
	// by default and closable by configuration, and whichever posture is
	// in effect gets a startup warning naming it. internal/coordinator/api.New
	// itself does not log this (it has no logger opinion about deployment
	// posture, only about request handling); this is the one place that
	// decision belongs. Unlike the retired SHOWMESH_API_TOKEN warning this
	// replaces, "reads closed" is not itself unconditionally safe to leave
	// unremarked either: an operator who sets SHOWMESH_API_CLOSE_READS=true
	// with zero principals yet provisioned has locked themselves out of
	// their own dashboard, which watchUnclaimedBootstrap's own loud,
	// repeated warning (started below) is what actually surfaces.
	if !cfg.CloseReads {
		logger.Warn("SHOWMESH_API_CLOSE_READS is not set: the /api/v1 read surface is served with NO AUTHENTICATION required. " +
			"Anyone who can reach this coordinator's HTTP port can read the full node inventory, FPP state, and event history. " +
			"Every write endpoint still requires an authenticated principal regardless (ADR-024 decision 2); " +
			"set SHOWMESH_API_CLOSE_READS=true to require one for reads too.")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Unlike the broker below — which per ADR-012 must start and stay up
	// with no broker reachable, forever, with no retry loop of its own to
	// add here — the SQLite store is a local deployment dependency, not a
	// network one. A database that fails to open or migrate (bad
	// permissions, a corrupt file, a schema newer than this binary knows;
	// see store.ErrSchemaTooNew) is a fault on this host right now that a
	// retry cannot fix, so this is a hard, non-retried, fatal startup
	// error, deliberately asymmetric with the broker's tolerance below. Do
	// not "fix" this into a retry loop to make it match the broker.
	st, err := store.Open(ctx, cfg.DataDir, logger)
	if err != nil {
		logger.Error("failed to open coordinator store", "error", err)
		return 1
	}

	// identitySvc is ADR-024's principal/session/token/bootstrap/audit
	// surface (internal/coordinator/identity), constructed once here over
	// the same *store.Store and the same real time.Now st itself was
	// opened with (store.Open's default clock — see identity.NewService's
	// doc comment for why the two must share a clock). cfg.DataDir is
	// where the bootstrap file lives (ADR-024 decision 9), the same
	// directory the SQLite database above already lives in.
	identitySvc := identity.NewService(st, time.Now, cfg.DataDir, identity.WithLogger(logger))

	// signingMgr is ADR-025 decisions 1 and 2's coordinator signing
	// authority (internal/coordinator/signingkey): an Ed25519 keypair
	// generated once per deployment, on first run, and persisted under
	// cfg.DataDir. It never leaves this data volume.
	signingMgr, err := signingkey.LoadOrGenerate(cfg.DataDir, signingkey.WithLogger(logger))
	if err != nil {
		logger.Error("failed to load or generate the coordinator signing key", "error", err)
		_ = st.Close()
		return 1
	}
	logger.Info("coordinator signing key ready", "public_key", base64.StdEncoding.EncodeToString(signingMgr.PublicKey()))

	// fallbackReconcile is Track J's J1 own background loop (ADR-048
	// decision 1): while healthy, it compiles, signs, and publishes each
	// participating FPP host's fallback program on change and on a fixed
	// interval. Constructed here, beside signingMgr, because it is the
	// only other thing this service needs besides st and identitySvc.
	fallbackReconcile := fallbackreconcile.NewService(st, signingMgr, identitySvc, logger, fallbackreconcile.DefaultInterval)
	// fallbackHolds keeps what each FPP plugin reports about running the
	// show from its fallback program (ADR-048 decision 4).
	fallbackHolds := fallbackhold.NewService(st, time.Now(), logger)

	// Step 7 seam A (RES-008 D1): the SHOWMESH_FPP_ENDPOINTS -> store
	// migration and the owner's 2026-08-12 disagreement rule, run BEFORE
	// anything below reads cfg.FPPEndpoints — see configsync.go. From this
	// point on, cfg.FPPEndpoints is overwritten with the AUTHORITATIVE
	// list (the store's active configuration, or the freshly migrated
	// environment value); nothing downstream — apiDeps, the FPP collector
	// construction loop, the FPPMQTTHosts cross-check below — may read the
	// raw env-parsed value again.
	// fppEndpointsMigrationDeferred is the migration-could-not-be-persisted
	// fact (configsync.go), threaded to api.Dependencies below so the
	// configuration read and write handlers can state it instead of
	// reporting a coordinator that nothing has ever configured.
	cfg, fppEndpointsMigrationDeferred, err := resolveAuthoritativeFPPEndpoints(ctx, st, identitySvc, cfg, time.Now, logger)
	if err != nil {
		logger.Error("failed to resolve the authoritative fpp.endpoints configuration", "error", err)
		_ = st.Close()
		return 1
	}

	// config.Config.Validate already cross-checked SHOWMESH_FPP_MQTT_HOSTS
	// against cfg.FPPEndpoints as parsed from the ENVIRONMENT (deferred,
	// not skipped, when that was empty — see
	// internal/coordinator/config's validateFPPMQTTConfig doc comment).
	// Now that cfg.FPPEndpoints is the store-authoritative list, which may
	// differ in EXISTENCE (env unset, store populated) from what config.Validate
	// saw, the identical rule is re-run here against the list this
	// coordinator will actually use — this is the "must keep working
	// against the store-sourced list ... and must not silently stop
	// running" requirement from this seam's own spec, not a redundant
	// check: it is the only place that requirement can be discharged once
	// SHOWMESH_FPP_ENDPOINTS is no longer the source of truth.
	if err := config.ValidateFPPMQTTHostIDs(cfg.FPPMQTTHosts, cfg.FPPEndpoints); err != nil {
		logger.Error("SHOWMESH_FPP_MQTT_HOSTS no longer cross-checks against the authoritative fpp.endpoints configuration", "error", err)
		_ = st.Close()
		return 1
	}

	// Track G seam G-2 (ADR-039): the SHOWMESH_RESOLUME_URL/SHOWMESH_RESOLUME_ID
	// -> store migration and the identical disagreement rule
	// resolveAuthoritativeFPPEndpoints already applies to its own
	// variable(s) — see resolumeinstancessync.go. From this point on,
	// envResolumeInstances is never read again: resolumeInstances is the
	// AUTHORITATIVE list (0 or 1 entries) everything downstream — the
	// boot-time collision re-check immediately below, and resolumeManager's
	// own initial reconcile further down — must use instead.
	var envResolumeInstances []config.ResolumeInstance
	if cfg.ResolumeURL != "" {
		envResolumeInstances = []config.ResolumeInstance{{ID: cfg.ResolumeID, URL: cfg.ResolumeURL}}
	}
	resolumeInstances, resolumeInstancesMigrationDeferred, err := resolveAuthoritativeResolumeInstances(ctx, st, identitySvc, envResolumeInstances, time.Now, logger)
	if err != nil {
		logger.Error("failed to resolve the authoritative resolume.instances configuration", "error", err)
		_ = st.Close()
		return 1
	}

	// Track D seam D-1's identical re-check, for the identical reason:
	// config.Config.Validate's own validateResolumeConfig only ever saw
	// cfg.FPPEndpoints and cfg.ResolumeURL/ResolumeID as parsed from the
	// ENVIRONMENT, which may differ in existence (env unset, store
	// populated) from what each side resolved to just above. A deployment
	// that migrated either variable into the store and removed it, then
	// later configured the other side to a value whose id now happens to
	// collide, would sail past config.Validate with nothing to compare
	// against — this is the only place left that can still catch it before
	// either collector is registered on the shared Runner below.
	//
	// resolumeConfiguredID is threaded into apiDeps.ResolumeID below —
	// see that field's own doc comment for why an empty string there means
	// exactly "no Resolume instance configured", never a value nothing can
	// actually collide with.
	if err := config.ValidateResolumeInstances(resolumeInstances, cfg.FPPEndpoints); err != nil {
		logger.Error("resolume.instances no longer cross-checks against the authoritative fpp.endpoints configuration", "error", err)
		_ = st.Close()
		return 1
	}
	var resolumeConfiguredID string
	if len(resolumeInstances) > 0 {
		resolumeConfiguredID = resolumeInstances[0].ID
	}

	// Owner ruling 2026-09-08 ("credentials into SQLite"): move the fpp.mqtt
	// broker password out of its legacy file and into the credentials
	// table, once, before anything below reads it. See
	// migrateFPPMQTTSecretFileToStore's own doc comment for why this must
	// run first and why it never refuses to start.
	migrateFPPMQTTSecretFileToStore(ctx, st, identitySvc, cfg.DataDir, time.Now, logger)

	// Track G seam G-3 (ADR-039): the SHOWMESH_FPP_MQTT_* -> store
	// migration and disagreement rule, mirroring resolume.instances above
	// — see fppmqttsync.go. From this point on, envFPPMQTT/envFPPMQTTPassword
	// are never read again: fppMQTTCfg/fppMQTTPassword are AUTHORITATIVE.
	envFPPMQTT := config.FPPMQTTConfig{
		BrokerURL: cfg.FPPMQTTBrokerURL, Username: cfg.FPPMQTTUsername,
		TopicPrefix: cfg.FPPMQTTTopicPrefix, Hosts: cfg.FPPMQTTHosts,
	}
	fppMQTTCfg, fppMQTTPassword, fppMQTTMigrationDeferred, err := resolveAuthoritativeFPPMQTT(ctx, st, identitySvc, envFPPMQTT, cfg.FPPMQTTPassword, time.Now, logger)
	if err != nil {
		logger.Error("failed to resolve the authoritative fpp.mqtt configuration", "error", err)
		_ = st.Close()
		return 1
	}
	// The identical re-check config.ValidateFPPMQTTHostIDs already performed
	// against the env-parsed list at config-load time, re-run against the
	// AUTHORITATIVE fpp.endpoints and fpp.mqtt lists — see the fpp.mqtt
	// hosts cross-check above this block for why env-parsed alone is not
	// enough once either side may be store-authoritative instead.
	if err := config.ValidateFPPMQTTHostIDs(fppMQTTCfg.Hosts, cfg.FPPEndpoints); err != nil {
		logger.Error("fpp.mqtt no longer cross-checks against the authoritative fpp.endpoints configuration", "error", err)
		_ = st.Close()
		return 1
	}

	// hub is assigned below, once api.New has built it, but inv (which can
	// start delivering MQTT messages the instant broker.NewBrokerManager
	// begins connecting) needs a notify callback wired in before that
	// happens. Capturing hub by reference in a closure — rather than
	// building inv after hub exists — keeps this file's construction order
	// matching every other package's existing top-to-bottom shape (store,
	// then inventory, then the broker) instead of reordering Step 2's own
	// wiring to satisfy Step 3. The closure never runs concurrently with
	// this assignment: nothing that can call it (the broker's message
	// delivery) starts until broker.NewBrokerManager is called, several
	// lines below where hub is actually set.
	var hub *api.Hub
	notifyHub := func() {
		if hub != nil {
			hub.Notify()
		}
	}

	// Track B seam B2b: the push cache behind
	// internal/coordinator/collector/noderender. Constructed here,
	// unconditionally (a render node is optional; this cache costs nothing
	// when nothing ever publishes to it), and handed to inv below so
	// HandleMessage's "render" case has somewhere to push a decoded report
	// — see inventory.WithRenderSink. renderCollector (registered on
	// fppRunner further down, once fppRunner exists) reads back out of the
	// SAME store, on its own poll cadence.
	renderStore := noderender.NewStore()

	// Track I seam I1: node.clock's own push cache, the identical shape
	// as audioStore below, one report type over. See nodeclock's
	// package doc comment. Constructed first because audioStore reads it
	// for node.audio.sync.* (ADR-052).
	clockStore := nodeclock.NewStore()
	// fallbackStore holds each node's fallback report (ADR-048 decision 3).
	fallbackStore := nodefallback.NewStore()

	// Track C seam C1a: audio's own push cache, the identical shape as
	// renderStore above, one report type over — see nodeaudio's package
	// doc comment. *store.Store already satisfies
	// nodeaudio.LocalClockSource directly, so a node never claims that two
	// of its outputs share one clock (that is operator-declared audio.node
	// configuration, read live on every poll).
	audioStore := nodeaudio.NewStore(
		nodeaudio.WithLocalClockSource(st),
		nodeaudio.WithClockStatusSource(clockStore),
	)

	// Wraps audioStore so an alignment sample lands on a node's
	// active audio_alignment_runs run without changing what audioStore
	// itself stores or how it is polled.
	alignmentRecorder := audioalignment.NewRecorder(audioStore, st, logger)

	// fppconnectpush's own push cache, the identical "record at
	// push time, read back on demand" shape as renderStore/audioStore
	// above, except recording this package's OWN resolved channel-range
	// outcome rather than a report relayed from a node — see
	// fppconnectpush.StatusStore's doc comment. Constructed here,
	// unconditionally, matching renderStore's identical "costs nothing
	// when nothing ever pushes to it" reasoning.
	fppConnectStatus := fppconnectpush.NewStatusStore()

	// bm is assigned below, once broker.NewBrokerManager has built it —
	// the identical "capture by reference in a closure" shape hub/notifyHub
	// use just above, for the identical reason: onHello can fire the
	// instant broker.NewBrokerManager begins connecting, before bm's own
	// assignment below runs. ADR-039/ADR-036: this is the node-hello half
	// of the audio.node/audio.settings config push, converging a node that
	// was offline during a write; see internal/coordinator/audioconfigpush.
	// Track I seam I1's node.clock push (internal/coordinator/
	// clockconfigpush) follows the identical precedent, best-effort
	// alongside it.
	var bm *broker.BrokerManager
	// helloAPI is set once the API exists; its startup pass covers hellos
	// that arrive before then.
	var helloAPI atomic.Pointer[api.API]
	onHello := func(nodeID string) {
		if bm == nil {
			return
		}
		go audioconfigpush.BestEffort(ctx, st, bm, time.Now, nodeID, logger)
		go clockconfigpush.BestEffort(ctx, st, bm, time.Now, nodeID, logger)
		// Track E phase 2 seam FC1a (ADR-044 decision 5): the identical
		// hello-triggered convergence, one config surface over; see
		// internal/coordinator/fppconnectpush.
		go fppconnectpush.BestEffort(ctx, st, bm, time.Now, nodeID, logger, fppConnectStatus)
		go nightstatepush.BestEffort(ctx, st, bm, time.Now, nodeID, logger)
		if a := helloAPI.Load(); a != nil {
			a.NodeHello(ctx, nodeID)
		}
	}

	// assetSync is constructed further down (it needs bm itself as its
	// Publisher), but inv's own construction needs assetSync's
	// TriggerIfResyncIntentPrecedes wired in as its ResyncIntentTrigger:
	// the identical forward-reference shape onHello/bm above already uses,
	// one dependency earlier, since inv itself is what bm's own
	// subscriptions are built from just below. resyncIntentTrigger takes
	// assetSync's CURRENT value on every call, not its value at closure
	// creation time, so a report arriving before assetSync exists (there
	// should be none this early, but nothing guarantees it) is silently a
	// no-op rather than a nil-pointer panic.
	var assetSync *assetsync.Service
	resyncIntentTrigger := inventory.ResyncIntentTriggerFunc(func(nodeID string, reportedAt time.Time) {
		if assetSync != nil {
			assetSync.TriggerIfResyncIntentPrecedes(nodeID, reportedAt)
		}
	})

	// weatherDelayAdopter needs apiDeps, built further down; a report that
	// arrives before then is dropped and the node's next heartbeat repeats it.
	var weatherDelayAdopter atomic.Pointer[api.WeatherDelayAdopter]
	onWeatherDelayReport := func(nodeID string, report mqttproto.HealthWeatherDelay) {
		if adopter := weatherDelayAdopter.Load(); adopter != nil {
			adopter.Report(nodeID, report)
		}
	}

	// A report that arrives before the API exists is only stored; the node's
	// next one is checked.
	audioReports := audioReportSink{AudioSink: alignmentRecorder, onReport: func(nodeID string) {
		if a := helloAPI.Load(); a != nil {
			a.NodeAudioReport(ctx, nodeID)
		}
	}}

	inv := inventory.New(st, logger, inventory.WithOnChange(notifyHub), inventory.WithOnHello(onHello), inventory.WithOnWeatherDelayReport(onWeatherDelayReport), inventory.WithRenderSink(renderStore), inventory.WithAudioSink(audioReports), inventory.WithClockSink(clockStore), inventory.WithFallbackSink(fallbackStore), inventory.WithResyncIntentTrigger(resyncIntentTrigger))

	// bm's OWN construction needs assetSync.HandleMessage
	// wired in as part of the ONE process-wide message handler, the
	// identical forward-reference shape as onHello/bm just above, the
	// other direction: assetSyncHandler is a closure taking the pointer's
	// CURRENT value on every call, not its value at closure-creation time,
	// so a message delivered before assetSync exists (there should be none
	// this early, but nothing guarantees it) is silently a no-op rather
	// than a nil-pointer panic. mqttproto.SubscribeResult is added to bm's
	// fixed subscription set here as a literal, matching
	// assetsync.Service.Subscriptions()'s own filter exactly, rather than
	// calling that method on an instance that does not exist yet.
	// assetSync itself is declared above, ahead of inv's own construction,
	// for resyncIntentTrigger's identical forward-reference need.
	assetSyncHandler := func(m broker.Message) {
		if assetSync != nil {
			assetSync.HandleMessage(m)
		}
	}
	subs := append(inv.Subscriptions(), broker.Subscription{Filter: mqttproto.SubscribeResult, QoS: 1})
	// reconnectNodeLister feeds broker.go's own reconnect dispatch:
	// st.ListNodes reduced to node IDs, the same *st every other
	// Dependencies field on this coordinator already reads directly.
	reconnectNodeLister := func(ctx context.Context) ([]string, error) {
		nodes, err := st.ListNodes(ctx)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(nodes))
		for i, n := range nodes {
			ids[i] = n.NodeID
		}
		return ids, nil
	}
	bm, err = broker.NewBrokerManager(ctx, cfg, logger, subs, func(m broker.Message) {
		inv.HandleMessage(m)
		assetSyncHandler(m)
	}, reconnectNodeLister)
	if err != nil {
		logger.Error("failed to start mqtt connection manager", "error", err)
		_ = st.Close()
		return 1
	}

	// Track G seam G-4 (ADR-039): the SHOWMESH_ASSET_CONTENT_BASE_URL/
	// SHOWMESH_ASSET_MAX_UPLOAD_BYTES/SHOWMESH_ASSET_SYNC_INTERVAL/
	// SHOWMESH_ASSET_INVENTORY_INTERVAL -> store migration and the identical
	// disagreement rule resolveAuthoritativeResolumeInstances already
	// applies to its own variable(s) — see assetsettingssync.go.
	// SHOWMESH_ASSET_DIR is never part of this (ADR-039 decision 2) and
	// stays read directly from cfg below.
	var envAssetSettings config.AssetSettings
	if cfg.AssetSettingsEnvVarsSet {
		envAssetSettings = config.AssetSettings{
			ContentBaseURL:    cfg.AssetContentBaseURL,
			MaxUploadBytes:    cfg.AssetMaxUploadBytes,
			SyncInterval:      cfg.AssetSyncInterval,
			InventoryInterval: cfg.AssetInventoryInterval,
		}
	}
	assetSettings, assetSettingsMigrationDeferred, err := resolveAuthoritativeAssetSettings(ctx, st, identitySvc, cfg.AssetSettingsEnvVarsSet, envAssetSettings, time.Now, logger)
	if err != nil {
		logger.Error("failed to resolve the authoritative assets.settings configuration", "error", err)
		_ = st.Close()
		return 1
	}

	// A loopback/localhost/unspecified content base URL is not refused
	// here (config.validateAssetConfig's own doc comment explains why:
	// test/integration's single-process harness legitimately uses one),
	// but it is never usable by a real remote render node either: every
	// node fetches asset bytes from ITSELF at that address, not from this
	// coordinator, and the first fetch just fails with no clue why. Warn
	// loudly on every startup this is true, whether the value just got
	// migrated from SHOWMESH_ASSET_CONTENT_BASE_URL or was already sitting
	// in the store from an earlier one.
	if config.ContentBaseURLIsLoopback(assetSettings.ContentBaseURL) {
		logger.Warn("assets.settings contentBaseUrl is a loopback/localhost/unspecified address; no render node "+
			"other than one running on this exact machine can ever fetch asset bytes from it. Fix it with "+
			"`showmeshctl assets settings set --content-base-url <url-every-node-can-reach>`.",
			"content_base_url", assetSettings.ContentBaseURL)
	}

	// Track E seam E5/E6: the asset manifest's sync service (ADR-028
	// decision 7). Constructed unconditionally, over the SAME
	// *broker.BrokerManager (bm) inventory just subscribed through, since
	// asset.fetch commands are dispatched on the control-plane broker
	// exactly like every other node command. Seeded with the AUTHORITATIVE
	// assets.settings resolved just above; assetSettingsSource/
	// runAssetSettingsReconciler (assetsettingsmanager.go) keep it current
	// without a restart from here on (ADR-039 decision 6). assetSync.Run
	// itself checks its own live Enabled() and skips dispatch work — never
	// returns — when it is false (see assetsync.Service.Run's own doc
	// comment) — there is no separate "if configured" gate here, matching
	// that method's own contract rather than duplicating its condition.
	assetSync = assetsync.NewService(st, bm, logger, toAssetSyncSettings(assetSettings))
	// Seeded with the boot-resolved settings so a deferred migration (or a
	// store read failing before the source's first successful read) keeps
	// the reconciler answering these values rather than the defaults.
	assetSettingsSrc := newAssetSettingsSource(st, logger, assetSettings)

	// The volume backend owns the asset bytes; SQLite holds only their
	// metadata (ADR-028). A backend that cannot be opened is fatal, because
	// the alternative is an upload surface that accepts a request and has
	// nowhere to put it.
	assetBackend, assetBackendErr := assetstore.NewVolumeBackend(cfg.AssetDir)
	if assetBackendErr != nil {
		logger.Error("failed to open the asset store directory", "dir", cfg.AssetDir, "error", assetBackendErr)
		return 1
	}

	// audioRendition is the owner ruling 2026-09-18 PCM-show-audio
	// background transcode service: it builds every audio asset's
	// 48kHz/16-bit/stereo WAV rendition off the request path, over the SAME
	// st/assetBackend the upload handler itself uses.
	audioRendition := audiorendition.NewService(st, assetBackend, logger)

	// fppRunner is constructed here — BEFORE apiDeps, not after it the way
	// this file had every other FPP collector wiring line ordered before
	// the 2026-08-13 post-dispatch poll nudge — so apiDeps.Nudger
	// (fppRunnerNudger, below) can wrap the real *collector.Runner instead
	// of a value that does not exist yet. No collector.Runner method used
	// here (Add, or NudgePoll's own Nudge) requires Run to have started,
	// so constructing the Runner early and adding every configured FPP
	// endpoint's collector to it further down (unchanged from before this
	// reordering) is safe regardless of when api.New or apiInst's own
	// construction happens relative to it.
	fppHTTPClient := &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		},
	}
	connections := newConnectionEvents(st, notifyHub, logger)
	fppRunner := collector.NewRunner(&fppSink{st: st, notify: notifyHub, logger: logger, connections: connections}, logger)

	// Track B seam B2b: renderStore (built above, already wired into inv)
	// gets its own read side here — a Collector sharing this same
	// fppRunner rather than a second Runner, matching how the Resolume
	// collector joins it too (see newResolumeWiring's own doc comment for
	// why one Runner is the standing pattern for "another observation
	// source, no reason for its own goroutine-management copy"). Renders
	// whatever renderStore currently holds into surface.* observations on
	// its own cadence; see noderender's package doc comment for why this
	// never touches the network and is unconditional (a coordinator with
	// no render node ever attached simply Polls an empty store forever).
	//
	// Seeded from st's own persisted rows (seedNodeRenderKnownSurfaces)
	// so a coordinator restart does not forget every surface a still-live
	// node reported before the restart — without this, the FIRST poll
	// after every restart would see nothing to diff against and could
	// never emit the dropped-surface absence noderender.Collector.Poll
	// depends on, turning every already-deployed surface row into a
	// permanent ghost.
	knownSurfaces, err := seedNodeRenderKnownSurfaces(ctx, st)
	if err != nil {
		logger.Warn("failed to seed node-render known-surfaces from the store; starting with none", "error", err)
	}
	fppRunner.Add(noderender.New(renderStore, noderender.WithKnownSurfaces(knownSurfaces)), noderender.DefaultPollInterval)

	// Track C seam C1a: audioStore's own read side, sharing fppRunner for
	// the identical reason renderStore's does (see noderender's own
	// comment above) — no per-node dynamic list to seed here (engine/
	// device/program/ltc are fixed, one-per-node signals), so this needs
	// no known-surfaces-style restart bookkeeping. WithSessionDeleter wires
	// st in so a session dropped between polls, or stranded before this
	// option existed, is deleted rather than left as a permanent row.
	fppRunner.Add(nodeaudio.New(audioStore, nodeaudio.WithSessionDeleter(st)), nodeaudio.DefaultPollInterval)

	// Track I seam I1: clockStore's own read side, sharing fppRunner for
	// the identical reason audioStore's does — no per-node dynamic list
	// to seed here either (node.clock.ptp.* are fixed, one-per-node
	// signals).
	fppRunner.Add(nodeclock.New(clockStore), nodeclock.DefaultPollInterval)
	fppRunner.Add(nodefallback.New(fallbackStore), nodefallback.DefaultPollInterval)

	// MQTT action brokers: the built-in broker through its own integration
	// login, plus every stored integration.broker. Connected before apiDeps
	// because the macro executor and the action dispatcher share the registry.
	brokerFiles := enrollment.NewBrokerFiles(cfg.BrokerConfigDir)
	builtInBrokerLogin := newBuiltInLogin(cfg, brokerFiles, st, logger)
	envBrokerFallback := migrateIntegrationBrokersFromEnv(ctx, st, identitySvc, cfg.IntegrationBrokers, time.Now, logger)
	integrationBrokerSet := newIntegrationBrokerSet(ctx, st, cfg.MQTTClientID, builtInBrokerLogin, cfg.IntegrationBrokers, envBrokerFallback, time.Now, logger)
	integrationBrokerSet.reconcile(ctx)
	integrationBrokers := integrationBrokerSet.registry

	// Track D seam D-2/B: the stored composition's tracked-object set
	// (internal/coordinator/collector/resolume's CompositionStore),
	// constructed here — regardless of whether any Resolume instance is
	// configured, and BEFORE resolumeMgr just below — for the reason
	// resolumeCompositionWiring's own doc comment gives: composition
	// upload has no relationship to whether a live Resolume instance is
	// configured, so this must not wait on that condition. Never fatal:
	// see newResolumeCompositionWiring's own doc comment for why a failure
	// to load here is logged and this coordinator still starts.
	resolumeCompositionWire := newResolumeCompositionWiring(ctx, st, logger)

	// Track D seam C: the write-time reference resolver
	// (config.ResolumeReferenceResolver), built over
	// resolumeCompositionWire.store directly above — unconditionally, like
	// that store itself, so a resolume show.action can be authored and
	// validated whether or not a live Resolume instance is configured
	// (resolumereferencewiring.go's own doc comment).
	resolumeReferences := newResolumeReferenceResolverAdapter(resolumeCompositionWire.store)

	// fppEndpoints resolves the ACTIVE fpp.endpoints revision on demand
	// rather than handing every consumer the list read at startup. See
	// internal/coordinator/fppendpoints.go's own file comment for the
	// measurement that made this necessary and the owner decision behind
	// it; the short version is that a removed endpoint used to keep
	// receiving commands until someone restarted this process.
	fppEndpoints := newFPPEndpointSource(st, logger)

	// The display's one brightness ceiling (ADR-062): it reads every FPP
	// through the brightness collectors below and writes any that differ.
	displayCeiling := displayceiling.New(displayceiling.Options{
		Store: st,
		Endpoints: func(ctx context.Context) ([]displayceiling.Endpoint, error) {
			eps := fppEndpoints.Current(ctx)
			out := make([]displayceiling.Endpoint, 0, len(eps))
			for _, ep := range eps {
				out = append(out, displayceiling.Endpoint{ID: ep.ID, URL: ep.URL})
			}
			return out, nil
		},
		PollInterval: fppbrightness.DefaultPollInterval,
		Logger:       logger,
	})
	observeBrightness := func(r fppbrightness.Reading) {
		displayCeiling.Observe(displayceiling.Reading{
			InstanceID: r.InstanceID, ReceivedAt: r.ReceivedAt, NotFound: r.NotFound, Err: r.Err,
			Ceiling: r.Ceiling, FadeActive: r.FadeActive, UpdatedAtMillis: r.UpdatedAtMillis,
			CeilingTarget: r.CeilingTarget, CeilingFadeEndMillis: r.CeilingFadeEndMillis, CeilingChangedAtMillis: r.CeilingChangedAtMillis,
		})
	}

	// Track G seam G-2 (ADR-039): resolumeManager owns the live
	// collector/watcher/action-dispatcher/recovery bundle for whichever
	// Resolume instance resolume.instances currently names (0 or 1), and
	// reconciles it against that configuration with no restart in either
	// direction — see resolumemanager.go's own file comment. It replaces
	// the old one-shot newResolumeWiring/newResolumeActionDispatcherAdapter/
	// newResolumeRecoveryWiring call sequence this coordinator used to run
	// exactly once, right here, for the process's whole life; every one of
	// those three constructors is now called by resolumeMgr itself, on
	// every reconfiguration.
	//
	// The built-in recovery principal is ensured to exist regardless of
	// whether an instance is currently configured — it costs one idempotent
	// SQLite read/insert at startup and keeps "the principal exists" true
	// even for a coordinator that connects Resolume later with no restart.
	ensureResolumeRecoveryPrincipal(ctx, identitySvc, logger)
	resolumeMgr := newResolumeManager(cfg, fppRunner, resolumeCompositionWire.store, st, identitySvc, logger, notifyHub)
	resolumeMgr.connections = connections
	// The FIRST reconcile runs synchronously, here, BEFORE the HTTP server
	// (further down) ever opens its listener — see resolumeMgr.Run's own
	// doc comment for why: a request served the instant the listener opens
	// must already see live state, never a manager that has not yet run
	// its first pass.
	resolumeMgr.reconcile(ctx, resolumeInstances)
	// Seeded with the boot-resolved instance list so a deferred migration
	// (or a store read failing before the source's first successful read)
	// never manufactures an empty list and tears the bundle above down.
	resolumeInstanceSrc := newResolumeInstanceSource(st, logger, resolumeInstances)

	// ADR-033: the installation-wide operating mode, resolved live from the
	// store on every pass rather than captured here (showmode.go). Nothing
	// on a command path reads this; ADR-033 decision 4 forbids a mode from
	// gating blackout, stop, or power-off, so the applier only writes an
	// atomic and publishes a retained message.
	showModeSrc := newShowModeSource(st, logger)

	// Track G seam G-3 (ADR-039): fppMQTTManager owns the live
	// *fppmqtt.Collector for whatever fpp.mqtt currently configures,
	// mirroring resolumeMgr immediately above — see fppmqttmanager.go's own
	// file comment. It replaces the old one-shot construction below cfg's
	// FPPEndpoints loop used to perform exactly once, for the process's
	// whole life.
	// Seeded with the boot-resolved configuration for the same reason the
	// Resolume source above is; the manager also answers CurrentHosts from
	// this source, so the fpp.endpoints collision check sees the stored
	// hosts even when no collector bundle is running.
	fppMQTTConfigSrc := newFPPMQTTConfigSource(st, logger, fppMQTTCfg, fppMQTTPassword)
	// fppMQTTMgr does NOT share fppRunner: it gets its own dedicated
	// *collector.Runner (fppMQTTRunner), delivering to an equivalent
	// fppSink over the identical st/notifyHub/logger, so it can be
	// nudged on a far shorter cadence than fppRunner's REST-tuned
	// [collector.DefaultNudgeMinInterval] without touching that shared
	// setting — see fppmqttmanager.go's push-path doc comment for why a
	// separate Runner, not a Runner-wide interval change, is the fix for
	// this collector's own poll latency.
	fppMQTTRunner := collector.NewRunner(&fppSink{st: st, notify: notifyHub, logger: logger}, logger,
		collector.WithNudgeMinInterval(fppMQTTPushNudgeMinInterval))
	fppMQTTMgr := newFPPMQTTManager(fppMQTTRunner, fppMQTTConfigSrc, logger)
	// The FIRST reconcile runs synchronously, here, for the identical
	// "no request may observe a partially-wired dependency" reason
	// resolumeMgr.reconcile above does.
	fppMQTTMgr.reconcile(ctx, fppMQTTCfg, fppMQTTPassword)

	// The push-fed plugin collector gets its OWN dedicated
	// *collector.Runner, never fppRunner above, specifically so its nudge
	// is not rate-limited by fppRunner's [collector.DefaultNudgeMinInterval]
	// (2s), a floor tuned for REST command-dispatch bursts against one
	// instance and much too coarse for "deliver within one second of an
	// HTTP POST arriving." A short nudge floor here is safe precisely
	// because this Runner polls nothing over the network — Poll only
	// renders state Observe already recorded — so nothing here can turn a
	// fast nudge into a poll storm against a live FPP host. Matches
	// fppMQTTPushNudgeMinInterval immediately above, on the identical
	// reasoning: this is a push-only Runner, not the REST poller
	// [collector.DefaultNudgeMinInterval] was sized to protect.
	fppPluginRunner := collector.NewRunner(&fppSink{st: st, notify: notifyHub, logger: logger}, logger,
		collector.WithNudgeMinInterval(fppMQTTPushNudgeMinInterval))
	fppPluginCollector := fppplugin.New(fppPluginEndpointResolver{st: st, endpoints: fppEndpoints}, func() {
		fppPluginRunner.Nudge(fppplugin.CollectorID)
	})
	fppPluginRunner.Add(fppPluginCollector, fppPluginCollector.PollInterval())

	// The FPP REST collector (Task C) and the versioned control API (Task
	// D) were each built against interfaces they declared themselves,
	// never against each other's or the store's concrete types (contract
	// section 5: "declare interfaces at the consumer, not the producer").
	// Everything from here to api.New is the adapter layer
	// (internal/coordinator/apiwiring.go) that makes the store and config
	// satisfy those interfaces.
	// weatherDelayState is shared by the API, the Resolume gate and the
	// republish loop, so a start whose write failed is held by all three.
	weatherDelayState := api.NewWeatherDelayStateKeeper(st)
	// weatherDelayGateCache is shared by the API and the enforcer loop, so
	// GET /api/v1/weather-delay sees the enforcer's gate readings.
	weatherDelayGateCache := api.NewWeatherDelayGateCache()
	weatherDelayNotifier := api.NewWeatherDelayNotifier(weatherDelayGateCache, logger)
	// weatherDelayNWSStatus is the stable handle GET /weather-delay reads
	// through while WeatherDelayTriggerLoop swaps the running poller
	// underneath it, see that type's own doc comment.
	weatherDelayNWSStatus := api.NewWeatherDelayNWSStatus()
	coordinatorPublicKey := base64.StdEncoding.EncodeToString(signingMgr.PublicKey())
	enrollmentSvc := enrollment.NewService(st, identitySvc, brokerFiles, enrollment.Config{
		BrokerMode: cfg.BrokerMode, NodeBrokerURL: cfg.NodeBrokerURL, PublicURL: cfg.PublicURL,
		NodeMQTTUsername: cfg.NodeMQTTUsername, NodeMQTTPassword: cfg.NodeMQTTPassword,
		CoordinatorPublicKey: coordinatorPublicKey,
	})
	if err := enrollmentSvc.CheckCanMint(); err != nil {
		logger.Warn("node enrollment cannot hand out broker logins until this is fixed", "reason", err.Error())
	}

	// The newest-release check: its answer is cached for the API and stored as
	// observations. Its settings are the stored release.settings kind (ADR-039).
	releaseSettings, releaseSettingsMigrationDeferred := resolveReleaseSettings(ctx, st, identitySvc, cfg.ReleaseSettingsEnvVarsSet,
		config.ReleaseSettings{Enabled: cfg.ReleaseCheckEnabled, CheckInterval: cfg.ReleaseCheckInterval}, time.Now, logger)
	// Release status is read over REST and not streamed, so the first stored
	// status needs no hub nudge; this keeps startup from forcing an early render.
	var releaseStatusStored atomic.Bool
	releaseChecker := versions.NewChecker(versions.NewGitHubFetcher("showmesh-coordinator/"+version.Version),
		versions.Settings{Enabled: releaseSettings.Enabled, Interval: releaseSettings.CheckInterval}, time.Now, logger, func(s versions.Status) {
			if err := st.ReplaceObservations(ctx, versions.Observations(s, version.Version, time.Now())); err != nil {
				logger.Error("coordinator: failed to store release check observations", "error", err)
				return
			}
			if releaseStatusStored.Swap(true) {
				notifyHub()
			}
		})

	previewSvc := preview.NewService(previewSettingsSource{st: st, nodes: func(ctx context.Context) ([]inventory.NodeView, error) {
		return inv.Snapshot(ctx, time.Now())
	}, logger: logger}, nil, time.Now, logger)

	apiDeps := api.Dependencies{
		Previews:                         previewSvc,
		Releases:                         releaseChecker,
		ReleaseSettingsEnvVarsSet:        cfg.ReleaseSettingsEnvVarsSet,
		ReleaseSettingsMigrationDeferred: releaseSettingsMigrationDeferred,
		NodeEnrollment:                   enrollmentSvc,
		CoordinatorPublicKey:             coordinatorPublicKey,
		// livenessObservingNodeLister (internal/coordinator/apiwiring.go)
		// wraps inv so every Snapshot call — not only one triggered by an
		// inbound MQTT message — also feeds each node's freshly computed
		// Liveness back into inv's own transition bookkeeping. Step 3
		// review finding 3.4: without this, a node whose heartbeats simply
		// stopped (no further message, no last will) transitioned online
		// -> offline by staleness alone with nothing recording it to event
		// history. See that type's doc comment for the full reasoning.
		Nodes:        livenessObservingNodeLister{inv: inv},
		FPP:          fppInstanceLister{st: st, endpoints: fppEndpoints},
		Observations: storeObservationLister{st: st},
		Events:       storeEventReader{st: st},
		// fppPluginCollector already satisfies
		// api.FPPPlaylistEntryObserver directly, no adapter needed, the
		// same "the real dependency already has this method set" pattern
		// several other fields in this literal use.
		FPPPlaylistEntryObserver: fppPluginCollector,
		// Track B seam B2b: renderStore already satisfies
		// api.NodeRenderLister's NodeRenderObservations method directly, no
		// adapter needed, the same "the real dependency already has this
		// method set" pattern api.ConfigStore's own wiring below uses.
		Render: renderStore,
		// Track C seam C1a/C1b: audioStore already satisfies
		// api.NodeAudioLister's NodeAudioObservations method directly, no
		// adapter needed, matching renderStore's identical wiring above.
		Audio: audioStore,
		// Track I seam I1: clockStore already satisfies api.
		// NodeClockLister's NodeClockObservations method directly, no
		// adapter needed, matching Audio's identical wiring above.
		Clock: clockStore,
		// fppConnectStatus is the SAME instance onHello's
		// fppconnectpush.BestEffort call above records into and
		// pushFPPConnectToAllNodes/pushFPPConnectToNode
		// (fppconnectsettingsconfig.go) record into on every write-driven
		// push — see api.Dependencies.FPPConnectStatus's own doc comment
		// for why this is a concrete field rather than a package-local
		// interface like Render/Audio.
		FPPConnectStatus: fppConnectStatus,
		// RenderPublisher is Track B seam B2b-front's own dependency: the
		// SAME *broker.BrokerManager (bm) assetSync's own Publisher was
		// built from above already satisfies api.RenderPublisher with no
		// adapter needed, the identical property assetSync's own wiring
		// comment notes for itself. Wiring it in is what makes
		// POST /api/v1/nodes/{nodeId}/render/surfaces/{surfaceId}/apply|
		// clear|restart do anything other than always answer an internal
		// error naming the missing wiring, against api.noRenderPublisher's
		// no-op default.
		RenderPublisher: bm,
		// AudioPublisher: the SAME bm already satisfies
		// api.AudioSessionPublisher (Publish plus AwaitResponse) with no
		// adapter, matching RenderPublisher's identical wiring immediately
		// above. AudioSessions is st itself — schemaV9's audio_sessions
		// table methods already match api.AudioSessionStore's one method
		// with no adapter either.
		AudioPublisher: bm,
		AudioSessions:  st,
		// InventoryRequester: the SAME bm already satisfies
		// api.InventoryRequester (RequestNodeInventory) with no adapter,
		// matching RenderPublisher/AudioPublisher's identical wiring
		// above. This is what makes POST /nodes/{nodeId}/assets/resync ask
		// the node for a fresh report instead of always answering the
		// no-op noInventoryRequester default's internal error.
		InventoryRequester: bm,
		// BrokerConnection: the SAME bm already satisfies
		// api.BrokerConnectionState (ConnectedSince) with no adapter,
		// matching RenderPublisher/AudioPublisher's identical wiring
		// immediately above.
		BrokerConnection: bm,
		// Step 5 (contract section 5.4): both FPP collector sources must be
		// visible in /api/v1/snapshot's collectors[] — a second source that
		// is invisible there is a source an operator cannot tell is broken.
		// multiCollectorStatusLister (apiwiring.go) concatenates the two;
		// fppMQTTMgr (Track G seam G-3) reports its own bundle live, so this
		// line can never disagree with whether FPP MQTT collection is
		// actually running.
		Collectors: multiCollectorStatusLister{
			fppCollectorStatusLister{endpoints: fppEndpoints},
			// Track G seam G-3: fppMQTTMgr reports its OWN current state
			// live, replacing the old fppMQTTCollectorStatusLister startup
			// snapshot — mirroring resolumeMgr immediately below.
			fppMQTTMgr,
			// Track G seam G-2: resolumeMgr reports its OWN current state
			// live (api.CollectorStatuses is called per request), so this
			// entry and the manager's own actual bundle can never disagree —
			// the identical guarantee the FPP MQTT comment above states for
			// its own pair, now true across a no-restart reconfiguration too.
			resolumeMgr,
		},
		// Identity is ADR-024's own dependency: wiring it in is what makes
		// POST/GET/DELETE /api/v1/session, POST /api/v1/bootstrap, and
		// GET /api/v1/audit do anything other than always answer 401/403
		// against api.noIdentityService's no-op default.
		Identity: identitySvc,
		// Config is Step 7 seam A's read half of the configuration write
		// surface (RES-008 D1) — *store.Store already satisfies
		// api.ConfigStore directly (see that interface's doc comment), no
		// adapter needed, the same way Identity is wired directly above.
		// The FPP plugin's two ingestion stores are st itself: its methods
		// already match both interfaces with no adapter, the same property
		// AudioSessions above relies on. Without these lines the nil-safe
		// defaults apply, under which the observation POST answers an
		// internal error naming the missing wiring and both GETs report an
		// empty list, so an installed plugin would post evidence a real
		// coordinator always refuses.
		FPPObservations:        st,
		FPPPlaylistDefinitions: st,
		Config:                 st,
		// Track E: *store.Store satisfies api.AssetStore directly, the same
		// way it satisfies Config above.
		Assets:       st,
		AssetBackend: assetBackend,
		// AssetManifests is seam E5's own dependency: *store.Store, not an
		// interface (see that field's own doc comment for why), wired the
		// same *st already used for Config/Assets/Commands/Discovery above.
		AssetManifests: st,
		// FallbackPrograms is Track J's J1 own dependency: the SAME
		// *st fallbackReconcile above publishes into, wired the same
		// AssetManifests/Config/Assets/Commands/Discovery already are.
		FallbackPrograms:      st,
		CompanionReports:      st,
		CompanionStatus:       st,
		FallbackProgramNudger: fallbackReconcile,
		FallbackHolds:         fallbackHolds,
		// FPPReconciliation wraps the SAME *st: api.StoreFPPReconciliation
		// is the adapter api.FPPReconciliationStore's own doc comment
		// describes, needed only so that field can carry a nil-safe
		// refusing default (unlike AssetManifests above). Clock is the
		// SAME clockStore Dependencies.Clock above is wired from
		// (ADR-049 decision 5's own clock-alignment readiness warning),
		// so a Playlist's readiness route and GET /api/v1/nodes can
		// never disagree about one node's reported clock status.
		FPPReconciliation: api.StoreFPPReconciliation{Store: st, Logger: logger, Clock: clockStore},
		// AssetSettings is Track G seam G-4's live, no-restart view of the
		// assets.settings configuration kind (ADR-039 decision 6): the SAME
		// *assetsync.Service constructed above straight in. It already
		// satisfies api.AssetSettingsSource AND api.AssetSyncNudger with no
		// adapter needed (assetmanifest.go's own compile-time assertions),
		// so the upload byte limit, the manifest staleness window, and the
		// sync-enabled note can never disagree with what Service.Run itself
		// is currently using — there is exactly one live holder of this
		// configuration kind, reached through one field. This replaces the
		// old AssetMaxUploadBytes/AssetInventoryInterval/AssetSyncEnabled
		// startup-snapshot fields, which could not change without a restart.
		AssetSettings: assetSync,
		// AssetSyncNudger wires the SAME *assetsync.Service constructed
		// above straight in: its Nudge method already satisfies
		// api.AssetSyncNudger with no adapter needed (the identical
		// property fppRunnerNudger's own doc comment notes for
		// *collector.Runner one field over). This is what makes an upload
		// or a show activation trigger a sync pass immediately instead of
		// waiting out the configured sync interval (up to 5 minutes) — the
		// capability existed and was tested but had no production caller
		// until this line.
		AssetSyncNudger: assetSync,
		// AudioRenditionNudger wires the SAME *audiorendition.Service
		// constructed above: its Nudge method already satisfies
		// api.AudioRenditionNudger with no adapter needed, mirroring
		// AssetSyncNudger's identical wiring one field up.
		AudioRenditionNudger: audioRendition,
		// AssetFetchFailures wires the SAME *assetsync.Service in a third
		// time: its LastFetchFailure method already satisfies
		// api.AssetFetchFailureSource with no adapter needed, so
		// assetmanifest.go's notReadyReason can say WHY a node's fetch
		// failed, not just that the node is still not_ready.
		AssetFetchFailures: assetSync,
		// AssetSettingsEnvVarsSet/AssetSettingsMigrationDeferred are Track G
		// seam G-4's mirror of ResolumeInstancesEnvVarSet/
		// ResolumeInstancesMigrationDeferred above — see those two fields'
		// own doc comments, which apply unchanged here.
		AssetSettingsEnvVarsSet:        cfg.AssetSettingsEnvVarsSet,
		AssetSettingsMigrationDeferred: assetSettingsMigrationDeferred,
		// FPPEndpointsEnvVarSet plumbs cfg.FPPEndpointsEnvSet — the RAW,
		// pre-migration fact of whether SHOWMESH_FPP_ENDPOINTS is set in
		// THIS PROCESS's environment — into the API package, which must
		// never read the environment itself (see [api.Dependencies]'s own
		// doc comment). Defect 3a (Step 7 seam A review): PUT
		// /api/v1/config/fpp.endpoints refuses with 409 while this is
		// true, because a write that succeeds now cannot actually survive
		// the coordinator's own disagreement rule (configsync.go) on the
		// very next restart — the refusal belongs at the moment of the
		// mistake, while this coordinator is still up and the operator can
		// still read why, not after a restart that never completes.
		FPPEndpointsEnvVarSet: cfg.FPPEndpointsEnvSet,
		// FPPEndpointsMigrationDeferred plumbs the other half of the same
		// fact: SHOWMESH_FPP_ENDPOINTS is set AND the migration of it into
		// the store could not be persisted on this boot, so this
		// coordinator is collecting from a list the store does not hold.
		// Without it the read handler cannot tell that state apart from a
		// coordinator nothing has ever configured, and the write handler's
		// 409 gives a remedy that would silently discard the endpoint list
		// (see both handlers in api/config.go).
		FPPEndpointsMigrationDeferred: fppEndpointsMigrationDeferred,
		// FPPMQTTHostIDs plumbs cfg.FPPMQTTHosts — the SHOWMESH_FPP_MQTT_HOSTS
		// mapping — into the API package for the identical reason: defect
		// 4 (Step 7 seam A review), PUT /api/v1/config/fpp.endpoints must
		// refuse an endpoint list that would break the MQTT host
		// cross-check startup already enforces fatally
		// ([config.ValidateFPPMQTTHostIDs] above), naming the host id at
		// write time rather than accepting 200 and refusing to boot on the
		// next restart.
		FPPMQTTHostIDs: cfg.FPPMQTTHosts,
		// ResolumeID plumbs resolumeConfiguredID (resolved from the
		// AUTHORITATIVE resolume.instances list, above) through to
		// api.Dependencies — see that field's own doc comment for why an
		// empty string means exactly "no Resolume instance configured".
		// This is now a startup snapshot ONLY: handlePutFPPEndpointsConfig
		// (api/config.go) additionally re-reads resolume.instances live at
		// write time (Track G seam G-2), so a Resolume instance connected
		// or changed after this coordinator started is still caught.
		ResolumeID: resolumeConfiguredID,
		// Deliberately no ResolumeCompositionID field here (Track D seam
		// D-2a review finding F): the stored composition's config_objects
		// id is a fixed constant inside the api package
		// (resolumeCompositionObjectIDConst in resolumecomposition.go),
		// not derived from any Resolume instance id. See that constant's
		// own doc comment.
		//
		// ResolumeActions, Resolume, and ResolumeRecovery are all wired to
		// the SAME resolumeMgr (Track G seam G-2, resolumemanager.go),
		// constructed once, above, before this coordinator's HTTP server
		// ever starts serving. Every request through any of the three sees
		// resolumeMgr's CURRENT bundle, live — unlike every other field in
		// this struct, these three can change what they answer while this
		// process runs, because resolume.instances applies without a
		// restart (ADR-036) and the old per-process nil defaults these used
		// to hold (noResolumeActionDispatcher, noResolumeLister,
		// noResolumeRecoveryProvider) were a startup-only snapshot of
		// exactly one condition: cfg.ResolumeURL != "".
		ResolumeActions:    api.WeatherDelayGatedResolumeActions(resolumeMgr, weatherDelayState),
		ResolumeReferences: resolumeReferences,
		Resolume:           resolumeMgr,
		ResolumeRecovery:   resolumeMgr,
		// ResolumeRecoverySettleSeconds is threaded through unconditionally
		// (matching FPPMQTTTopicPrefix's own "defaults regardless of
		// whether the feature is active" posture) since it costs nothing
		// when unused.
		ResolumeRecoverySettleSeconds: cfg.ResolumeRecoverySettle.Seconds(),
		// ResolumeInstancesEnvVarSet/ResolumeInstancesMigrationDeferred are
		// Track G seam G-2's mirror of FPPEndpointsEnvVarSet/
		// FPPEndpointsMigrationDeferred above — see those two fields' own
		// doc comments, which apply unchanged here.
		ResolumeInstancesEnvVarSet:         cfg.ResolumeURL != "",
		ResolumeInstancesMigrationDeferred: resolumeInstancesMigrationDeferred,
		// FPPMQTT is Track G seam G-3's live host map, read from fppMQTTMgr
		// (the SAME manager wired into Collectors above) rather than a
		// startup snapshot — see api.FPPMQTTHostLister's own doc comment.
		FPPMQTT: fppMQTTMgr,
		// FPPMQTTSecret is Track G seam G-3's write-only credential surface
		// (ADR-039 decision 7), backed by the credentials table. See
		// fppMQTTSecretAdapter (apiwiring.go).
		FPPMQTTSecret: fppMQTTSecretAdapter{st: st},
		// FPPMQTTEnvVarSet/FPPMQTTMigrationDeferred are
		// FPPEndpointsEnvVarSet/FPPEndpointsMigrationDeferred's mirror for
		// Track G seam G-3 — see those two fields' own doc comments.
		FPPMQTTEnvVarSet:         cfg.FPPMQTTBrokerURL != "",
		FPPMQTTMigrationDeferred: fppMQTTMigrationDeferred,
		// Commands is Step 7 seam C's own dependency: *store.Store already
		// satisfies api.CommandStore with no adapter (api.go's own
		// compile-time assertion) — wiring it in is what makes
		// POST /api/v1/fpp/{instanceId}/commands do anything other than
		// always answer 500 against api.noCommandStore's no-op default.
		Commands: st,
		// Discovery is BUILD-PLAN Step 7 seam B's dependency (RES-008
		// D2/D6): *store.Store already satisfies api.DeclarationStore
		// directly, with no adapter — see that interface's own doc
		// comment. Wiring it in is what makes POST /api/v1/discovery/runs
		// and POST/DELETE /api/v1/nodes/{nodeId}/declaration do anything
		// other than always answer a "not configured" internal error
		// against api.noDeclarationStore's no-op default.
		Discovery: st,
		// AlignmentRuns wires the /audio/alignment-runs routes to the
		// real store instead of api.noAlignmentRunStore's no-op default.
		AlignmentRuns: st,
		// NightSessions is Track F seam F2's own dependency: *store.Store
		// already satisfies api.NightSessionStore with no adapter — wiring
		// it in is what makes GET /api/v1/night/session and
		// POST /api/v1/night/commands/{command} do anything other than
		// always report "no session" against api.noNightSessionStore's
		// no-op default.
		NightSessions: st,
		// WeatherDelay reads and writes the stored state through the
		// keeper above instead of api.noWeatherDelayStore's no-op default.
		WeatherDelay: weatherDelayState,
		// DisplayCeiling serves GET /fpp/brightness and PUT
		// /fpp/brightness/ceiling from the reconciler above.
		DisplayCeiling: displayCeiling,
		// WeatherDelayTrigger: *store.Store already satisfies
		// api.WeatherDelayTriggerStore with no adapter, matching
		// NightSessions/Discovery/AlignmentRuns' identical wiring above.
		WeatherDelayTrigger: st,
		// WeatherDelayNWS is the same stable handle the trigger loop
		// started below writes into.
		WeatherDelayNWS: weatherDelayNWSStatus,
		// WeatherDelayPublisher: the SAME bm already satisfies
		// api.WeatherDelayPublisher (Publish plus AwaitResponse) with no
		// adapter, matching AudioPublisher's identical wiring above.
		WeatherDelayPublisher: bm,
		// WeatherDelayGateCache is shared with the enforcer loop started
		// below, see weatherDelayGateCache's own doc comment above.
		WeatherDelayGateCache: weatherDelayGateCache,
		WeatherDelayNotifier:  weatherDelayNotifier,
		// WeatherDelayNodeAddrs: a node's address for the direct start
		// comes from its own retained hello, never from operator config.
		WeatherDelayNodeAddrs: inv,
		// WeatherDelaySigner: signingMgr already satisfies
		// api.WeatherDelaySigner (Sign) with no adapter, the SAME key
		// fallbackReconcile above signs with (ADR-025).
		WeatherDelaySigner: signingMgr,
		// WeatherDelayAssetSync: assetSync already satisfies
		// api.WeatherDelayAssetSync (EnsureAssetOnNode plus
		// AssetPresence) with no adapter.
		WeatherDelayAssetSync: assetSync,
		// WeatherDelayEvents: *store.Store already satisfies
		// api.WeatherDelayEventAppender (AppendEvent) with no adapter.
		WeatherDelayEvents: st,
		// Nudger is the post-dispatch poll nudge's dependency (owner
		// decision, 2026-08-13; api.FPPPollNudger's own doc comment has
		// the full contract): fppRunnerNudger wraps the SAME
		// *collector.Runner constructed above, whose Add calls further
		// down register every configured FPP instance's own collector
		// under the identical instance ID this wraps NudgePoll against —
		// wiring it in is what turns
		// POST /api/v1/fpp/{instanceId}/commands' confirmation wait from
		// "always the collector's own ~15s cadence" into "usually one LAN
		// round trip, falling back to that same cadence whenever the
		// nudge is suppressed or fails" against api.noFPPPollNudger's
		// no-op default.
		Nudger:                      fppRunnerNudger{runner: fppRunner},
		IntegrationBrokers:          integrationBrokerSet,
		IntegrationBrokersEnvVarSet: len(cfg.IntegrationBrokers) > 0,
		// The SAME *broker.Registry macro.Dependencies.Brokers (below)
		// dispatches an mqtt-integration show.macro step through — see
		// [api.Dependencies.MQTTBrokers]'s own doc comment for why wiring
		// one registry into two independently-constructed Dependencies
		// values is safe.
		MQTTBrokers: integrationBrokers,
	}
	// Build the current-runs reader only after every store and collector read
	// adapter is present. The reader remains read-only and is shared by the
	// REST handler and the stream hub through api.Dependencies.
	apiDeps.CurrentRuns = api.NewCurrentRunsReader(apiDeps)
	// A hold may end without its plugin only on the coordinator's own
	// reading of the player, and that end is audited.
	fallbackHolds.SetPlayerReader(api.NewFallbackPlayerReader(apiDeps.Observations))
	fallbackHolds.SetAudit(identitySvc)

	// apiOpts is named (not inlined into api.New's own call, as it used to
	// be) because Step 9's macro executor needs the IDENTICAL Dependencies
	// and Options api.New itself uses to build its own second, in-process
	// dispatch core (api.NewFPPCommandDispatcher's own doc comment: "the
	// supported pattern for a coordinator wiring both this API's HTTP
	// surface and Step 9's macro executor... both then dispatch through
	// the identical core"). apiDeps.Macros is set further down, AFTER
	// macroExecutor exists, so it does not need a value yet at the point
	// macroDispatcher below is built — NewFPPCommandDispatcher never reads
	// Dependencies.Macros.
	apiOpts := api.Options{
		CloseReads:          cfg.CloseReads,
		SecureCookie:        cfg.SecureCookie,
		TrustClientAddr:     cfg.TrustClientAddr,
		LoginConcurrency:    cfg.LoginConcurrency,
		LoginQueueWait:      cfg.LoginQueueWait,
		LoginPerSourceDelay: cfg.LoginPerSourceDelay,
		LoginMaxDelay:       cfg.LoginMaxDelay,
		AllowedOrigins:      cfg.APIAllowedOrigins,
		Logger:              logger,
	}

	// Step 9: the macro executor (internal/coordinator/macro), built
	// against the SAME apiDeps/apiOpts api.New itself uses — see
	// api.NewFPPCommandDispatcher's own doc comment for why two
	// independently-constructed *handlers values sharing one Dependencies
	// behave identically to one shared value for every purpose this
	// dispatch core exists for. macroExecutor.Reconcile is called below,
	// synchronously, before this coordinator starts listening (ADR-031
	// decision 4), alongside api.ReconcileStrandedFPPCommands.
	macroDispatcher := api.NewFPPCommandDispatcher(apiDeps, apiOpts)
	// audioDispatcher is the audio integration's own mirror of
	// macroDispatcher immediately above: a second, independently-
	// constructed *handlers wrapping the SAME apiDeps/apiOpts
	// api.New itself uses, so a macro's audio step and every
	// audio.session.*/audio.gain.*/audio.output.* HTTP route dispatch
	// through the identical core — see api.NewAudioActionDispatcher's own
	// doc comment for why that is safe to build twice rather than sharing
	// one *handlers value.
	audioDispatcher := api.NewAudioActionDispatcher(apiDeps, apiOpts)
	macroExecutor := macro.NewExecutor(macro.Dependencies{
		Store:    st,
		Identity: identitySvc,
		Dispatch: macroDispatcher,
		Brokers:  integrationBrokers,

		IntegrationBrokers: integrationBrokerSet,
		// ResolumeActions is the SAME value apiDeps.ResolumeActions holds
		// (resolumeMgr, wired above) — Track D seam C's own "one dispatch
		// path" rule: a macro's Resolume step and the HTTP endpoint dispatch
		// through the identical api.ResolumeActionDispatcher, never two
		// independently-wired copies of it.
		ResolumeActions: apiDeps.ResolumeActions,
		AudioActions:    audioDispatcher,
		Notify:          notifyHub,
		Clock:           time.Now,
		Logger:          logger,
	}, macro.Options{})
	apiDeps.Macros = macroExecutor

	// cueActivationLoop is constructed here, BEFORE apiInst, so
	// apiDeps.CueActivationNudger can be set to it before api.New copies
	// apiDeps for its own HTTP-serving *handlers — the same "construct the
	// nudge target first, then wire it into the Dependencies literal every
	// consumer shares" ordering assetSync/apiDeps.AssetSyncNudger already
	// use above. This is what lets fppobservations.go's POST handler
	// (running inside apiInst) wake THIS loop, rather than a second,
	// unreachable copy. The goroutine that actually runs it is started
	// further down, alongside every other background reconcile loop.
	cueActivationLoop := api.NewCueActivationLoop(apiDeps, apiOpts)
	apiDeps.CueActivationNudger = cueActivationLoop
	fallbackHolds.SetNudge(cueActivationLoop.Nudge)
	apiDeps.CueActivationPinStatus = cueActivationLoop

	apiInst := api.New(apiDeps, apiOpts)
	hub = apiInst.Hub

	// Part 2 (catalog-currency auto-deploy)'s own wiring: *api.API
	// structurally satisfies fallbackreconcile.CatalogDeployer
	// (AutoDeployCueCatalog, api.go), so fallbackReconcile's own periodic
	// missing-acknowledgement detection can trigger a real deploy without
	// this package importing anything new or fallbackreconcile importing
	// api. See cuecatalogautodeploy.go's own doc comment for the dispatch
	// and safety-hold logic this delegates to.
	fallbackReconcile.SetCatalogDeployer(apiInst)
	fallbackReconcile.SetNodeAddresses(inv)

	// Resolve any command a PRIOR process left dispatched-but-unresolved
	// (a crash, a kill, or an abandoned client connection between dispatch
	// and outcome) before it can sit blank forever. Called SYNCHRONOUSLY,
	// so it completes before the goroutine that calls ListenAndServe below
	// is even started: running it as a bare goroutine let a live request
	// confirm the same command concurrently with this sweep and resolve it
	// twice.
	//
	// Deliberately NOT fatal on error: this is a bounded local SQLite
	// scan, which is what makes blocking acceptable, but ADR-024
	// constraint 23 draws the line at "you cannot act", never "you cannot
	// see" — a store misbehaving here has no principal to hold
	// accountable for refusing to boot, so a failure is logged and the
	// coordinator still proceeds to start listening.
	if n, rerr := api.ReconcileStrandedFPPCommands(ctx, apiDeps, time.Now, logger); rerr != nil {
		logger.Warn("failed to reconcile stranded fpp commands at startup", "error", rerr)
	} else if n > 0 {
		logger.Warn("resolved commands left stranded by a prior process", "count", n)
	}

	// ADR-031 decision 4 / STEP-9-SPEC.md section 6.5: any macro run left
	// "running" by a prior process is finished completed:false, never
	// resumed — called synchronously, alongside the identical stranded-
	// command sweep immediately above and for the identical reason (this
	// coordinator must not start listening, and so must not accept a new
	// run submission, until both sweeps have settled what a prior process
	// left behind). Deliberately NOT fatal on error, for the identical
	// reasoning ReconcileStrandedFPPCommands' own non-fatal treatment
	// states above: constraint 23 draws the line at "you cannot act",
	// never "you cannot see".
	if rerr := macroExecutor.Reconcile(ctx); rerr != nil {
		logger.Warn("failed to reconcile stranded macro runs at startup", "error", rerr)
	}

	// Review fix 1 (2026-08-15): the Resolume-action sibling of the sweep
	// immediately above, closing the identical gap for a second command
	// family — see api.ReconcileStrandedResolumeActions' own doc comment
	// (resolumeaction_reconcile.go) for why a Resolume row a prior process
	// left dispatched-but-unresolved used to replay a blank outcome
	// forever. Same synchronous, non-fatal call shape and the same
	// reasoning for why it is safe to call before ListenAndServe below.
	if n, rerr := api.ReconcileStrandedResolumeActions(ctx, apiDeps, time.Now, logger); rerr != nil {
		logger.Warn("failed to reconcile stranded resolume actions at startup", "error", rerr)
	} else if n > 0 {
		logger.Warn("resolved resolume actions left stranded by a prior process", "count", n)
	}

	// The action-invocation sibling of the two sweeps immediately above,
	// closing the identical gap for a third command family — see
	// api.ReconcileStrandedActionInvocations' own doc comment
	// (actioninvoke_reconcile.go).
	if n, rerr := api.ReconcileStrandedActionInvocations(ctx, apiDeps, time.Now, logger); rerr != nil {
		logger.Warn("failed to reconcile stranded action invocations at startup", "error", rerr)
	} else if n > 0 {
		logger.Warn("resolved action invocations left stranded by a prior process", "count", n)
	}

	// An audio test stop or a Silence whose answer a prior process never got
	// may have left a test playing. Recorded before serving begins.
	if n, rerr := api.ReconcileStrandedNodeAudioTestStops(ctx, apiDeps, time.Now, logger); rerr != nil {
		logger.Warn("failed to reconcile stranded audio test stops at startup", "error", rerr)
	} else if n > 0 {
		logger.Warn("resolved audio test stops left stranded by a prior process", "count", n)
	}

	// This loop self-heals a row that becomes stranded AFTER the one-shot
	// sweep above ran (actioninvoke.go's own persistErr branch — a
	// commands-table write failing right after a successful dispatch). It
	// is safe alongside live requests because it only touches rows older
	// than actionInvokeReconcileMinAge — see that constant's own doc
	// comment.
	go api.RunActionInvokeReconciliationLoop(ctx, apiDeps, time.Now, logger)

	// A re-sync request a node never answers otherwise sits "dispatched"
	// forever, so this loop times each one out after
	// resyncRequestTimeout — see api.RunResyncRequestReconciliationLoop's
	// own doc comment (resyncrequest_reconcile.go).
	go api.RunResyncRequestReconciliationLoop(ctx, apiDeps, time.Now, logger)

	// Track F seam F2 invariant 4: an ambiguous restart never launches a
	// show by guess — see api.ReconcileNightSessionOnStartup's own doc
	// comment. Same synchronous, non-fatal, before-ListenAndServe shape as
	// the three sweeps immediately above and for the identical reason.
	if rerr := api.ReconcileNightSessionOnStartup(ctx, apiDeps, time.Now, logger); rerr != nil {
		logger.Warn("failed to reconcile night session at startup", "error", rerr)
	}
	// fppHTTPClient and fppRunner were already constructed above (before
	// apiDeps), one shared *http.Client per contract/Task C's own guidance
	// ("callers SHOULD construct one *http.Client and pass it to every
	// fpp.New call") rather than one per instance — see that construction
	// site's own comment for why this reordering was necessary.
	for _, ep := range cfg.FPPEndpoints {
		// cfg.Validate already checked ep.ID's syntax and ep.URL's shape
		// (internal/coordinator/config's validateFPPEndpoints) using the
		// exact same rules fpp.New re-checks on its own — see that
		// function's doc comment for why the duplication is deliberate.
		// fpp.New failing here would mean those two checks have drifted
		// apart, which is a startup-worthy inconsistency in this binary,
		// not a per-endpoint condition to skip past silently.
		fppCollector, err := fpp.New(ep.ID, ep.URL, fpp.Options{HTTPClient: fppHTTPClient})
		if err != nil {
			logger.Error("failed to construct fpp collector", "instance_id", ep.ID, "error", err)
			_ = bm.Disconnect(ctx)
			_ = st.Close()
			return 1
		}
		fppRunner.Add(fppCollector, fpp.DefaultPollInterval)

		// The plugin's own brightness route, polled alongside the REST
		// collector on its own faster cadence. It is registered under its
		// own Runner key, never the bare endpoint id the REST collector
		// already holds.
		brightnessCollector, err := fppbrightness.New(ep.ID, ep.URL, fppbrightness.Options{HTTPClient: fppHTTPClient, OnReading: observeBrightness})
		if err != nil {
			logger.Error("failed to construct fpp brightness collector", "instance_id", ep.ID, "error", err)
			_ = bm.Disconnect(ctx)
			_ = st.Close()
			return 1
		}
		fppRunner.Add(brightnessCollector, fppbrightness.DefaultPollInterval)
	}

	// Keep that set matching the configuration while this process runs, so
	// an operator adding or removing an endpoint through the API does not
	// have to restart the coordinator for it to take effect. The listers
	// above already resolve the endpoint list live, which is what stops a
	// removed endpoint receiving commands; this is the other half, which
	// stops it being polled and starts polling a newly added one. Neither
	// half is correct alone — see internal/coordinator/fppendpoints.go.
	newFPPCollector := func(id, url string) (collector.Collector, error) {
		return fpp.New(id, url, fpp.Options{HTTPClient: fppHTTPClient})
	}
	go reconcileFPPCollectors(ctx, fppRunner, fppEndpoints, newFPPCollector, fppCollectorReconcileInterval, logger,
		func(id string) { connections.Forget(observation.ResourceFPP, id) })

	// The brightness collectors follow the same endpoint list through a
	// second pass of the same loop: it keys everything by the collector id
	// its own factory produced, so the two passes never remove each
	// other's registrations.
	newFPPBrightnessCollector := func(id, url string) (collector.Collector, error) {
		return fppbrightness.New(id, url, fppbrightness.Options{HTTPClient: fppHTTPClient, OnReading: observeBrightness})
	}
	go reconcileFPPCollectors(ctx, fppRunner, fppEndpoints, newFPPBrightnessCollector, fppCollectorReconcileInterval, logger)

	// Track G seam G-3 (ADR-039): fppMQTTMgr already constructed and
	// registered its collector, if configured, in its first synchronous
	// reconcile call above (mirroring resolumeMgr) — replacing the old
	// one-shot construction this block used to perform here. See
	// fppmqttmanager.go's own file comment.

	// The store and the broker each contribute independently to /readyz;
	// readiness.Aggregate is not-ready as soon as either is, per ADR-011 —
	// see its doc comment for why this stays a single readiness.Source
	// rather than a change to httpapi.NewServer's signature. The FPP
	// collector deliberately never joins this aggregate: an FPP switched off
	// in July must not make /readyz 503 and restart-loop the container
	// (contract section 3, Task C spec section 3 — "the FPP collector must
	// never make the coordinator not-ready"). An unreachable FPP is an
	// observation, reported through /api/v1/fpp, not a readiness fault.
	srv := httpapi.NewServer(cfg.HTTPAddr, readiness.Aggregate{bm, st}, logger)

	// Mount the versioned control API under /api/ as a plain http.Handler
	// (contract/Task F spec: "Pass the API in as an http.Handler mounted
	// under /api/; do not let httpapi learn what an observation is") —
	// httpapi.Server.Mount does exactly that and nothing more. Must happen
	// before ListenAndServe, per Mount's own doc comment.
	srv.Mount("/api/", apiInst.Handler)

	// hub.Run and fppRunner.Run each own a goroutine's worth of background
	// work tied to ctx (contract/Task F spec: "run Hub.Run(ctx) in a
	// goroutine tied to shutdown"; "start the collector runner ... stop
	// both cleanly on shutdown ... with no leaked goroutines"). Both are
	// started before the HTTP listener so a request or stream connection
	// can never race ahead of either being ready, and both are joined via
	// backgroundWG before this function returns — see the shutdown sequence
	// below — so a caller (and this task's own goroutine-count test) can
	// verify nothing is left running once Run returns.
	// spawnBackground pairs backgroundWG.Add(1) with the goroutine it
	// counts at a single call site, so a seam that starts a new background
	// loop here cannot add the goroutine without also adding to the count
	// (or the reverse): the two can no longer drift apart the way a
	// leading backgroundWG.Add(N) drifted from the goroutines below it.
	var backgroundWG sync.WaitGroup
	spawnBackground := func(fn func()) {
		backgroundWG.Add(1)
		go func() {
			defer backgroundWG.Done()
			fn()
		}()
	}
	spawnBackground(func() {
		hub.Run(ctx)
	})
	spawnBackground(func() {
		fppRunner.Run(ctx)
	})
	spawnBackground(func() {
		displayCeiling.Run(ctx)
	})
	spawnBackground(func() {
		fppPluginRunner.Run(ctx)
	})
	// assetSync.Run owns Track E seam E5/E6's own periodic gap-close loop
	// (assetsync/sync.go), joined via the identical backgroundWG so
	// shutdown waits for it cleanly like every other background loop here.
	// Track G seam G-4 (ADR-039 decision 6): it no longer returns early
	// when disabled — it keeps looping and picks up a later assets.settings
	// change (including the zero-to-one transition) with no restart.
	spawnBackground(func() {
		assetSync.Run(ctx)
	})
	// audioRendition.Run owns the PCM-show-audio background transcode
	// service's own reconcile loop: it also does the "coordinator startup
	// or reconcile pass" pass an existing audio asset uploaded before this
	// feature shipped needs, with no operator action. Joined via the
	// identical backgroundWG so shutdown waits for it cleanly like every
	// other background loop here.
	spawnBackground(func() {
		audioRendition.Run(ctx)
	})
	// runAssetSettingsReconciler is the OTHER half of that same no-restart
	// guarantee: it re-reads the active assets.settings configuration every
	// assetSettingsReconcileInterval and applies any change to assetSync
	// live (assetsettingsmanager.go). The FIRST value assetSync ever holds
	// came from assetSettings, resolved synchronously above before this
	// goroutine — or the HTTP server — ever starts, mirroring
	// resolumeMgr.reconcile's identical "no request observes a pre-reconcile
	// state" property.
	spawnBackground(func() {
		runAssetSettingsReconciler(ctx, assetSettingsSrc, assetSync)
	})
	// resolumeCompositionWire.Run owns Track D seam D-2/B's own periodic
	// refresh loop (resolumewiring.go), started unconditionally — see
	// resolumeCompositionWiring's own doc comment for why this does not
	// share resolumeMgr's "an instance is currently configured" gate.
	// Joined via the identical backgroundWG so shutdown waits for it
	// cleanly like every other background loop here.
	spawnBackground(func() {
		resolumeCompositionWire.Run(ctx)
	})
	// fallbackReconcile.Run owns Track J's J1 own periodic
	// compile-sign-publish loop (fallbackreconcile/reconcile.go), joined
	// via the identical backgroundWG so shutdown waits for it cleanly
	// like every other background loop here.
	spawnBackground(func() {
		fallbackReconcile.Run(ctx)
	})
	spawnBackground(func() {
		fallbackHolds.Run(ctx)
	})
	// watchUnclaimedBootstrap is ADR-024 decision 9's "loud and
	// persistent" unclaimed-bootstrap signal's other half — the log side,
	// alongside SessionResponse.bootstrapRequired's UI-banner side (see
	// internal/coordinator/api/session.go). It logs once immediately (so a
	// fresh coordinator's very first log lines already carry it, not only
	// GET /api/v1/session's own visibility once a browser opens) and then
	// repeats on bootstrapWarningInterval for as long as no principal
	// exists — decision 9's own reasoning for why one line at startup is
	// not enough: a volume loss or a move to a fresh host returns this
	// coordinator to zero principals with reads still open, so the
	// dashboard renders and nothing looks wrong unless something says so
	// loudly and keeps saying so.
	spawnBackground(func() {
		watchUnclaimedBootstrap(ctx, identitySvc, logger)
	})

	// nightLoop.Run owns Track F seam F3's own event-driven driver
	// (nightloop.go): it advances a night session out of the states F2's
	// own command handlers never leave on their own (transition-to-show,
	// live, transition-to-resting, resting-intershow), started
	// unconditionally like every other reconcile loop above — a session
	// only ever exists once an operator configures and starts one.
	nightLoop := api.NewNightLoop(apiDeps, apiOpts)
	spawnBackground(func() {
		nightLoop.Run(ctx)
	})

	// eventsForwarder publishes events to the integration broker named by
	// events.mqtt and does nothing while that setting is off.
	eventsForwarder := api.NewEventsMQTTForwarder(apiDeps, apiOpts)
	spawnBackground(func() {
		eventsForwarder.Run(ctx)
	})

	// weatherDelayEnforcer always runs: no configuration value may exempt a
	// player from it while a delay is active.
	weatherDelayEnforcer := api.NewWeatherDelayEnforcer(apiDeps, apiOpts)
	spawnBackground(func() {
		weatherDelayEnforcer.Run(ctx)
	})
	weatherDelayAdopter.Store(api.NewWeatherDelayAdopter(apiDeps, apiOpts))
	helloAPI.Store(apiInst)
	apiInst.StopNodeAudioTestsIfClosed(ctx)
	// weatherDelayTriggerLoop always runs: an unconfigured triggers.nws
	// (the default) leaves it applying only pending-decision deadlines,
	// of which there is never one until an inbound trigger raises one.
	weatherDelayTriggerLoop := api.NewWeatherDelayTriggerLoop(apiDeps, apiOpts, weatherDelayNWSStatus)
	spawnBackground(func() {
		weatherDelayTriggerLoop.Run(ctx)
	})
	api.ResumeWeatherDelayCancelNightShutdown(ctx, apiDeps, apiOpts)
	spawnBackground(func() {
		weatherDelayNotifier.Run(ctx)
	})

	// cueActivationLoop.Run owns Track H seam H4's own activation trigger
	// (cueactivationloop.go): it resolves and dispatches a cue.activate (or
	// an H0.2 mismatch effect) for every FPP instance this coordinator has
	// an accepted observation from, started unconditionally like every
	// other reconcile loop above. cueActivationLoop itself is constructed
	// further up (before apiInst, so apiDeps.CueActivationNudger could be
	// wired to it) — this only starts the goroutine that runs it.
	// fppobservations.go's POST handler nudging it does not give ingestion
	// execution authority: see [api.CueActivationNudger]'s own doc
	// comment.
	spawnBackground(func() {
		cueActivationLoop.Run(ctx)
	})

	// fppMQTTMgr.Run owns Track G seam G-3's own reconcile loop, mirroring
	// resolumeMgr.Run immediately below: it keeps the current
	// *fppmqtt.Collector bundle matching the active fpp.mqtt configuration,
	// live, with no restart in either direction, and tears it down on
	// ctx.Done() — see fppmqttmanager.go's own doc comment. Started
	// UNCONDITIONALLY, replacing the old cfg.FPPMQTTBrokerURL != "" gated
	// goroutine this block used to run: this loop is what notices a FIRST
	// broker being configured (the zero-to-one transition ADR-039 decision
	// 6 requires work with no restart). Counted via spawnBackground above,
	// like every other unconditional loop in this block.
	spawnBackground(func() {
		fppMQTTMgr.Run(ctx)
	})
	// fppMQTTRunner.Run drives the dedicated Runner constructed alongside
	// fppMQTTMgr above: its own collector is added/removed by
	// fppMQTTMgr.reconcile, never here, but the polling/nudge loop itself
	// still needs its own goroutine, joined via backgroundWG exactly like
	// fppRunner.Run.
	spawnBackground(func() {
		fppMQTTRunner.Run(ctx)
	})
	spawnBackground(func() {
		connections.Run(ctx)
	})

	// resolumeMgr.Run owns Track G seam G-2's own reconcile loop: it keeps
	// the current bundle (collector, watcher, action dispatcher, recovery)
	// matching the active resolume.instances configuration, live, with no
	// restart in either direction — see resolumemanager.go's own doc
	// comment. Started UNCONDITIONALLY, unlike the old
	// resolumeWire.watcher-gated goroutine this replaces: this loop is what
	// notices a FIRST instance being configured (the zero-to-one transition
	// ADR-039 decision 6 requires work with no restart), so it must run
	// even when nothing is configured yet at this exact line. Joined via
	// the identical backgroundWG so shutdown waits for it cleanly, and its
	// own ctx.Done() branch tears down whatever bundle is still active
	// before returning (resolumeManager.Run's own doc comment) — mirroring
	// reconcileFPPCollectors' identical "always running, adds/removes as
	// configuration changes" shape one field over. Counted via
	// spawnBackground above, alongside hub.Run and fppRunner.Run, rather
	// than a standalone conditional Add: it is unconditional, matching
	// them.
	spawnBackground(func() {
		resolumeMgr.Run(ctx, resolumeInstanceSrc)
	})

	// runShowMode owns ADR-033's own apply loop (showmode.go): it resolves
	// the active show.mode revision on its own cadence and makes this
	// build's two consumers agree with it, in BOTH directions and with no
	// restart. resolumeMgr is the footprint consumer, chosen over the
	// current bundle's FootprintControls directly because the bundle is
	// rebuilt whenever resolume.instances changes and the mode has to
	// survive that. bm is the node-delivery consumer: one retained,
	// installation-wide message, never a per-node command re-dispatch.
	spawnBackground(func() {
		runShowMode(ctx, showModeSrc, resolumeMgr, bm, time.Now, logger, showModeReconcileInterval)
	})

	// ADR-067: nodes gate sequence test triggers on this night flag.
	nightStateLoop := &nightstatepush.Loop{Store: st, Pub: bm, Now: time.Now, Logger: logger, Poll: 2 * time.Second, Resend: time.Minute}
	spawnBackground(func() { nightStateLoop.Run(ctx) })

	// runWeatherDelay owns ADR-053 decision 2's own republish loop
	// (weatherdelay.go): it re-publishes the current stored weather delay
	// state on a short interval, the same "keep the retained message
	// fresh" role runShowMode plays for show.mode one state over.
	spawnBackground(func() {
		runWeatherDelay(ctx, st, weatherDelayState, bm, assetSync, time.Now, logger, weatherDelayReconcileInterval)
	})

	spawnBackground(func() {
		releaseChecker.Run(ctx)
	})
	spawnBackground(func() {
		previewSvc.Run(ctx)
	})
	spawnBackground(func() {
		integrationBrokerSet.Run(ctx)
	})

	// The loops above are running and the listener starts now, so this is
	// when a plugin can first reach this run of the coordinator.
	fallbackHolds.MarkStarted(time.Now())
	serveErrCh := make(chan error, 1)
	go func() {
		logger.Info("http server listening", "addr", cfg.HTTPAddr)
		serveErrCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-serveErrCh:
		if err != nil && err != http.ErrServerClosed {
			logger.Error("http server failed", "error", err)
			return 1
		}
	}

	// Stop intercepting the shutdown signals now, not just via the deferred
	// call: restoring default signal behavior here lets an operator send a
	// second Ctrl-C to force-exit a shutdown that hangs below. The deferred
	// stop() remains as a harmless, idempotent safety net for early-return
	// paths above.
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http server shutdown error", "error", err)
	}

	// ctx is already cancelled by this point (it is the same signal-derived
	// context that made the select above wake up), so hub.Run and
	// fppRunner.Run are already unwinding; this blocks only long enough for
	// both to actually finish — closing every open SSE stream cleanly and
	// exiting every collector's poll loop — before the store and broker
	// they both still read from are torn down below. Waiting here, rather
	// than only via the deferred process exit, is what makes "no leaked
	// goroutines" something a test can assert instead of merely hope for.
	backgroundWG.Wait()

	// macroExecutor.Stop waits for any macro run goroutine's own bookkeeping
	// (a step's final store write, an audit append) to land before the
	// store it writes to is closed below; see that method's own doc
	// comment for what it deliberately does NOT do (cancel an in-flight
	// run; a running macro cannot be stopped by this or by anything else,
	// by construction). runShutdown gives Stop its own earlier sub-deadline
	// so a run still in flight cannot also starve the disconnects below of
	// their share of shutdownCtx.
	// ok is asserted rather than discarded: a deadline-free shutdownCtx
	// would make the zero time.Time below read as "already expired" and
	// silently turn an unbounded shutdown into zero budget for everything.
	shutdownDeadline, ok := shutdownCtx.Deadline()
	if !ok {
		shutdownDeadline = time.Now().Add(10 * time.Second)
	}
	stopErr := runShutdown(shutdownCtx, shutdownDeadline, macroExecutor.Stop, func(disconnectCtx context.Context) {
		integrationBrokerSet.Close(disconnectCtx)

		if err := bm.Disconnect(disconnectCtx); err != nil {
			logger.Warn("mqtt disconnect error", "error", err)
		}
	})
	// The message makes no causal claim: this branch is also reachable
	// with zero runs in flight, when earlier shutdown steps consumed the
	// whole budget and Stop's clamped context was born expired.
	if stopErr != nil {
		logger.Warn("macro executor stop did not finish within its shutdown budget", "error", stopErr)
	}

	if err := st.Close(); err != nil {
		logger.Warn("store close error", "error", err)
	}

	logger.Info("showmesh-coordinator exited cleanly")
	return 0
}

// macroExecutorStopReserve is how much of the overall shutdown deadline
// [runShutdown] reserves for what runs after macroExecutor.Stop, so a run
// still in flight when shutdown begins (Stop cannot cancel one; see its own
// doc comment) cannot also consume the budget the broker disconnects need.
// 3s is A SHOWMESH HYPOTHESIS, not a measured value: a clean MQTT
// DISCONNECT is far under it, and it leaves Stop the larger share.
const macroExecutorStopReserve = 3 * time.Second

// macroStopContext derives Stop's own sub-deadline from the shared shutdown
// deadline, reserving reserve for whatever runs after Stop returns. If less
// than reserve is already left, it returns a context deadlined at now
// instead of one already in the past.
func macroStopContext(parent context.Context, deadline time.Time, reserve time.Duration) (context.Context, context.CancelFunc) {
	stopBy := deadline.Add(-reserve)
	if now := time.Now(); stopBy.Before(now) {
		stopBy = now
	}
	return context.WithDeadline(parent, stopBy)
}

// runShutdown runs stop against its own earlier sub-deadline (see
// [macroStopContext]) and then afterStop against the full shared deadline,
// so stop's consumption can never eat afterStop's share. afterStop gets
// whatever remains of the shared deadline: real time whenever stop was
// what expired, and an already-expired context only if the steps BEFORE
// runShutdown consumed the entire budget themselves. Returns stop's error;
// afterStop reports its own errors itself since it may run more than one
// step.
func runShutdown(ctx context.Context, deadline time.Time, stop func(context.Context) error, afterStop func(context.Context)) error {
	stopCtx, cancelStop := macroStopContext(ctx, deadline, macroExecutorStopReserve)
	defer cancelStop()
	stopErr := stop(stopCtx)

	afterCtx, cancelAfter := context.WithDeadline(ctx, deadline)
	defer cancelAfter()
	afterStop(afterCtx)

	return stopErr
}

// bootstrapWarningInterval is how often [watchUnclaimedBootstrap] re-logs
// its warning while no principal has claimed the bootstrap code. A
// SHOWMESH HYPOTHESIS, not a measured value: frequent enough that an
// operator who only skims recent scrollback still catches it within one
// visit to this coordinator's logs, infrequent enough not to spam a log
// that is also carrying everything else this coordinator does.
const bootstrapWarningInterval = 5 * time.Minute

// watchUnclaimedBootstrap logs a loud warning immediately and then every
// bootstrapWarningInterval for as long as identitySvc reports zero
// principals, until ctx is cancelled. See its call site's doc comment for
// why this exists as a repeating log rather than a single startup line.
func watchUnclaimedBootstrap(ctx context.Context, identitySvc identity.Service, logger *slog.Logger) {
	logBootstrapStateIfUnclaimed(ctx, identitySvc, logger)

	ticker := time.NewTicker(bootstrapWarningInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			logBootstrapStateIfUnclaimed(ctx, identitySvc, logger)
		}
	}
}

// logBootstrapStateIfUnclaimed logs ADR-024 decision 9's unclaimed-
// bootstrap warning if and only if identitySvc currently reports zero
// principals, and — before checking — ensures a valid bootstrap code and
// file exist via identity.Service.EnsureBootstrap. This is deliberately
// the ONLY place in this codebase that calls EnsureBootstrap on a
// recurring basis: watchUnclaimedBootstrap's caller runs it once
// immediately at startup and then every bootstrapWarningInterval,
// entirely on this coordinator's own internal timer, never in response to
// any request a network caller can trigger or accelerate. A review
// finding caught that GET /api/v1/session used to trigger the identical
// generation side effect through HasAnyPrincipal, which meant an
// unauthenticated caller polling that endpoint silently reissued an
// expired bootstrap code on the very next request, making the code's own
// expiry (ADR-024 decision 9: "carries an expiry") bound nothing in
// practice — see identity.Service.HasAnyPrincipal's and
// identity.Service.EnsureBootstrap's own doc comments for the full split.
// Never the code itself, and never anything read from the bootstrap
// file — OBSERVABILITY section 13's "never log a secret" rule, which this
// function's silence about the code's actual value is what satisfies.
func logBootstrapStateIfUnclaimed(ctx context.Context, identitySvc identity.Service, logger *slog.Logger) {
	if err := identitySvc.EnsureBootstrap(ctx); err != nil {
		logger.Warn("failed to ensure a bootstrap code is available", "error", err)
	}

	has, err := identitySvc.HasAnyPrincipal(ctx)
	if err != nil {
		logger.Warn("failed to check whether this coordinator has any administrator principal yet", "error", err)
		return
	}
	if has {
		return
	}
	logger.Warn("this coordinator has NO administrator principal yet: the write surface is unusable and the dashboard is showing " +
		"you an UNCLAIMED coordinator with reads still open (ADR-024 decision 9). Read the one-time bootstrap code from " +
		"the data volume (identity.BootstrapFileName under SHOWMESH_DATA_DIR) and claim it with POST /api/v1/bootstrap, " +
		"or run `showmesh-coordinator bootstrap` directly against this coordinator's data volume, before relying on this " +
		"coordinator for a real show.")
}

// seedNodeRenderKnownSurfaces reads back every persisted surface.pipeline.
// state row and groups it by the node that reported it (via
// noderender.NodeFromSource), for noderender.WithKnownSurfaces. This is
// what lets noderender.Collector.Poll emit a dropped-surface absence on the
// very first poll after a restart, rather than only once one more real
// delivery has arrived to compare against — a row from a source this
// package's SourceFor never produced (e.g. none yet, a fresh store) is
// silently skipped, not an error.
func seedNodeRenderKnownSurfaces(ctx context.Context, st *store.Store) (map[string]map[string]struct{}, error) {
	rows, err := st.ListObservations(ctx, store.ObservationFilter{
		ResourceKind: observation.ResourceSurface,
		Signal:       noderender.SignalSurfacePipelineState,
	})
	if err != nil {
		return nil, fmt.Errorf("list persisted surface.pipeline.state observations: %w", err)
	}
	known := make(map[string]map[string]struct{})
	for _, o := range rows {
		nodeID, ok := noderender.NodeFromSource(o.Source)
		if !ok {
			continue
		}
		if known[nodeID] == nil {
			known[nodeID] = make(map[string]struct{})
		}
		known[nodeID][o.Resource.ID] = struct{}{}
	}
	return known, nil
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})
	return slog.New(handler)
}
