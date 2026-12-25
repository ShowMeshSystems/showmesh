// Package coordinator wires the config, store, inventory, broker and HTTP server
// and runs them until shutdown. It is never a scheduler (ADR-001), and its loss or
// the broker's must never affect a running show (ADR-008).
package coordinator

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"slices"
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

	// Open reads get a startup warning (ADR-024 decision 2). Closed reads with no
	// principal yet lock the operator out; watchUnclaimedBootstrap surfaces that.
	if !cfg.CloseReads {
		logger.Warn("SHOWMESH_API_CLOSE_READS is not set: the /api/v1 read surface is served with NO AUTHENTICATION required. " +
			"Anyone who can reach this coordinator's HTTP port can read the full node inventory, FPP state, and event history. " +
			"Every write endpoint still requires an authenticated principal regardless (ADR-024 decision 2); " +
			"set SHOWMESH_API_CLOSE_READS=true to require one for reads too.")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// A store that fails to open or migrate is fatal: it is a local fault a retry
	// cannot fix, unlike an unreachable broker (ADR-012).
	// Do not turn this into a retry loop to match the broker's tolerance.
	st, err := store.Open(ctx, cfg.DataDir, logger)
	if err != nil {
		logger.Error("failed to open coordinator store", "error", err)
		return 1
	}

	// identitySvc must use the same clock as st.
	// cfg.DataDir also holds the bootstrap file, beside the database.
	identitySvc := identity.NewService(st, time.Now, cfg.DataDir, identity.WithLogger(logger))

	// signingMgr's Ed25519 keypair is generated once per deployment and never leaves
	// the data volume (ADR-025).
	signingMgr, err := signingkey.LoadOrGenerate(cfg.DataDir, signingkey.WithLogger(logger))
	if err != nil {
		logger.Error("failed to load or generate the coordinator signing key", "error", err)
		_ = st.Close()
		return 1
	}
	logger.Info("coordinator signing key ready", "public_key", base64.StdEncoding.EncodeToString(signingMgr.PublicKey()))

	// fallbackReconcile compiles, signs and publishes each participating FPP host's
	// fallback program, on change and on an interval (ADR-048 decision 1).
	fallbackReconcile := fallbackreconcile.NewService(st, signingMgr, identitySvc, logger, fallbackreconcile.DefaultInterval)
	// fallbackHolds keeps what each FPP plugin reports about running the
	// show from its fallback program (ADR-048 decision 4).
	fallbackHolds := fallbackhold.NewService(st, time.Now(), logger)

	// This must run before anything reads cfg.FPPEndpoints: it replaces the list with the
	// store's authoritative one, so do not read the environment value again. A migration
	// that could not be saved is passed to the API, so it is not reported as unconfigured.
	cfg, fppEndpointsMigrationDeferred, err := resolveAuthoritativeFPPEndpoints(ctx, st, identitySvc, cfg, time.Now, logger)
	if err != nil {
		logger.Error("failed to resolve the authoritative fpp.endpoints configuration", "error", err)
		_ = st.Close()
		return 1
	}

	// config.Validate checked SHOWMESH_FPP_MQTT_HOSTS against the environment's endpoint
	// list only. The store's list may differ, so this re-check must stay: it is the only
	// one against the list this coordinator uses.
	if err := config.ValidateFPPMQTTHostIDs(cfg.FPPMQTTHosts, cfg.FPPEndpoints); err != nil {
		logger.Error("SHOWMESH_FPP_MQTT_HOSTS no longer cross-checks against the authoritative fpp.endpoints configuration", "error", err)
		_ = st.Close()
		return 1
	}

	// The store migration for Resolume instances (ADR-039). After this, use only
	// resolumeInstances, never envResolumeInstances: the collision check and
	// resolumeMgr's first reconcile both need the authoritative list.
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

	// Re-check id collisions against the authoritative lists, which config.Validate may
	// not have seen. This must run before either collector is registered on a Runner.
	// An empty resolumeConfiguredID means no Resolume instance is configured.
	if err := config.ValidateResolumeInstances(resolumeInstances, cfg.FPPEndpoints); err != nil {
		logger.Error("resolume.instances no longer cross-checks against the authoritative fpp.endpoints configuration", "error", err)
		_ = st.Close()
		return 1
	}
	var resolumeConfiguredID string
	if len(resolumeInstances) > 0 {
		resolumeConfiguredID = resolumeInstances[0].ID
	}

	// Move the fpp.mqtt password file into the store before anything reads it.
	// A failure here never stops startup; see migrateFPPMQTTSecretFileToStore.
	migrateFPPMQTTSecretFileToStore(ctx, st, identitySvc, cfg.DataDir, time.Now, logger)

	// The store migration for fpp.mqtt (ADR-039). After this, use only fppMQTTCfg and
	// fppMQTTPassword, never the environment values.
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
	// Re-run the host id check with the authoritative fpp.mqtt and fpp.endpoints lists.
	if err := config.ValidateFPPMQTTHostIDs(fppMQTTCfg.Hosts, cfg.FPPEndpoints); err != nil {
		logger.Error("fpp.mqtt no longer cross-checks against the authoritative fpp.endpoints configuration", "error", err)
		_ = st.Close()
		return 1
	}

	// The broker can deliver before the hub exists. A notification that early is
	// dropped: no stream can be open yet, and the hub's own tick reads the store.
	hubRef := lateRef[api.Hub]{name: "hub", logger: logger}
	notifyHub := func() {
		if hub := hubRef.Get(); hub != nil {
			hub.Notify()
		}
	}

	// renderStore is built before inv, which pushes render reports into it.
	// A collector added to fppRunner below reads it.
	renderStore := noderender.NewStore()

	// clockStore is built first because audioStore reads it for node.audio.sync.* (ADR-052).
	clockStore := nodeclock.NewStore()
	// fallbackStore holds each node's fallback report (ADR-048 decision 3).
	fallbackStore := nodefallback.NewStore()

	// A node never infers that two of its outputs share a clock: that is operator-declared
	// audio.node configuration, read from st on every poll.
	audioStore := nodeaudio.NewStore(
		nodeaudio.WithLocalClockSource(st),
		nodeaudio.WithClockStatusSource(clockStore),
	)

	// The recorder adds alignment samples to a node's active alignment run without
	// changing what audioStore stores or how it is polled.
	alignmentRecorder := audioalignment.NewRecorder(audioStore, st, logger)

	// fppConnectStatus holds the coordinator's own channel-range push outcomes.
	fppConnectStatus := fppconnectpush.NewStatusStore()

	// Run's own loops and the work a node hello starts go through spawnBackground,
	// so shutdown waits for them and names any still running. Other goroutines the
	// api package starts itself are not covered.
	background := newBackgroundTasks()
	spawnBackground := background.start

	// A hello can arrive before NewBrokerManager returns, so onHello does nothing until
	// then. The hello pushes converge a node that was offline during a config write.
	helloBroker := lateRef[broker.BrokerManager]{name: "broker manager", logger: logger}
	// helloAPI is set once the API exists; its startup pass covers hellos
	// that arrive before then.
	var helloAPI atomic.Pointer[api.API]
	onHello := func(nodeID string) {
		bm := helloBroker.Get()
		if bm == nil {
			return
		}
		spawnBackground("hello push: audio config", func() { audioconfigpush.BestEffort(ctx, st, bm, time.Now, nodeID, logger) })
		spawnBackground("hello push: clock config", func() { clockconfigpush.BestEffort(ctx, st, bm, time.Now, nodeID, logger) })
		spawnBackground("hello push: fpp connect", func() {
			fppconnectpush.BestEffort(ctx, st, bm, time.Now, nodeID, logger, fppConnectStatus)
		})
		spawnBackground("hello push: night state", func() { nightstatepush.BestEffort(ctx, st, bm, time.Now, nodeID, logger) })
		if a := helloAPI.Load(); a != nil {
			spawnBackground("hello: audio test stop", func() { a.NodeHello(ctx, nodeID) })
		}
	}

	// assetSync needs bm, which needs inv, so the callbacks read it through assetSyncRef.
	// A message that arrives before it exists is ignored: assetSync keeps its re-sync
	// intents and dispatched fetches in memory, so there is nothing yet to match.
	assetSyncRef := lateRef[assetsync.Service]{name: "asset sync", logger: logger}
	resyncIntentTrigger := inventory.ResyncIntentTriggerFunc(func(nodeID string, reportedAt time.Time) {
		if assetSync := assetSyncRef.Get(); assetSync != nil {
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

	// The same forward reference for bm's single message handler. SubscribeResult is
	// added by hand and must match assetsync.Service.Subscriptions.
	assetSyncHandler := func(m broker.Message) {
		if assetSync := assetSyncRef.Get(); assetSync != nil {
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
	bm, err := broker.NewBrokerManager(ctx, cfg, logger, subs, func(m broker.Message) {
		inv.HandleMessage(m)
		assetSyncHandler(m)
	}, reconnectNodeLister)
	if err != nil {
		logger.Error("failed to start mqtt connection manager", "error", err)
		_ = st.Close()
		return 1
	}
	helloBroker.Set(bm)

	// The store migration for asset settings (ADR-039). SHOWMESH_ASSET_DIR is never
	// migrated (decision 2) and is still read from cfg.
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

	// A loopback content base URL is allowed, because the single-process test harness
	// uses one, but no remote node can fetch from it. So warn on every start.
	if config.ContentBaseURLIsLoopback(assetSettings.ContentBaseURL) {
		logger.Warn("assets.settings contentBaseUrl is a loopback/localhost/unspecified address; no render node "+
			"other than one running on this exact machine can ever fetch asset bytes from it. Fix it with "+
			"`showmeshctl assets settings set --content-base-url <url-every-node-can-reach>`.",
			"content_base_url", assetSettings.ContentBaseURL)
	}

	// assetSync is constructed even when sync is disabled: Run keeps looping and picks
	// up a later settings change without a restart (ADR-039 decision 6).
	assetSync := assetsync.NewService(st, bm, logger, toAssetSyncSettings(assetSettings))
	assetSyncRef.Set(assetSync)
	// Seeded with the boot-resolved settings so a deferred migration (or a
	// store read failing before the source's first successful read) keeps
	// the reconciler answering these values rather than the defaults.
	assetSettingsSrc := newAssetSettingsSource(st, logger, assetSettings)

	// A backend that cannot be opened is fatal: otherwise uploads would be accepted
	// with nowhere to put them.
	assetBackend, assetBackendErr := assetstore.NewVolumeBackend(cfg.AssetDir)
	if assetBackendErr != nil {
		logger.Error("failed to open the asset store directory", "dir", cfg.AssetDir, "error", assetBackendErr)
		return 1
	}

	// audioRendition builds each audio asset's 48 kHz, 16-bit stereo WAV off the
	// request path.
	audioRendition := audiorendition.NewService(st, assetBackend, logger)

	// fppRunner must be built before apiDeps, so the nudger can wrap it.
	// Adding collectors and nudging do not require Run to have started.
	fppHTTPClient := &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		},
	}
	connections := newConnectionEvents(st, notifyHub, logger)
	fppRunner := collector.NewRunner(&fppSink{st: st, notify: notifyHub, logger: logger, connections: connections}, logger)

	// Seed known surfaces from the store before the first poll. Without this, a surface
	// dropped across a restart is never marked absent and stays as a ghost row.
	knownSurfaces, err := seedNodeRenderKnownSurfaces(ctx, st)
	if err != nil {
		logger.Warn("failed to seed node-render known-surfaces from the store; starting with none", "error", err)
	}
	fppRunner.Add(noderender.New(renderStore, noderender.WithKnownSurfaces(knownSurfaces)), noderender.DefaultPollInterval)

	// WithSessionDeleter deletes sessions that drop between polls, or were already
	// stranded, so they do not stay as permanent rows.
	fppRunner.Add(nodeaudio.New(audioStore, nodeaudio.WithSessionDeleter(st)), nodeaudio.DefaultPollInterval)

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

	// Built before resolumeMgr, and whether or not an instance is configured, because
	// composition upload does not depend on one. A load failure is not fatal.
	resolumeCompositionWire := newResolumeCompositionWiring(ctx, st, logger)

	// Also unconditional, so a Resolume show.action can be authored and validated
	// with no live instance.
	resolumeReferences := newResolumeReferenceResolverAdapter(resolumeCompositionWire.store)

	// fppEndpoints resolves the active list on demand. A list captured at startup keeps
	// sending commands to a removed endpoint.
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

	// resolumeMgr rebuilds the Resolume bundle whenever resolume.instances changes.
	// The recovery principal is ensured even with no instance, so one connected later has it.
	ensureResolumeRecoveryPrincipal(ctx, identitySvc, logger)
	resolumeMgr := newResolumeManager(cfg, fppRunner, resolumeCompositionWire.store, st, identitySvc, logger, notifyHub)
	resolumeMgr.connections = connections
	// The first reconcile must run before the HTTP server listens, so no request sees
	// a manager that has not run yet.
	resolumeMgr.reconcile(ctx, resolumeInstances)
	// Seeded with the boot list so a deferred migration or an early store read failure
	// never yields an empty list and tears the bundle down.
	resolumeInstanceSrc := newResolumeInstanceSource(st, logger, resolumeInstances)

	// The show mode is read live from the store. Nothing on a command path may read it:
	// a mode must not gate blackout, stop or power-off (ADR-033 decision 4).
	showModeSrc := newShowModeSource(st, logger)

	// Seeded with the boot configuration for the same reason as the Resolume source above.
	// CurrentHosts reads this source, so collision checks see stored hosts with no bundle.
	fppMQTTConfigSrc := newFPPMQTTConfigSource(st, logger, fppMQTTCfg, fppMQTTPassword)
	// FPP MQTT has its own Runner so it can be nudged far more often without changing
	// fppRunner's REST-tuned nudge floor.
	fppMQTTRunner := collector.NewRunner(&fppSink{st: st, notify: notifyHub, logger: logger}, logger,
		collector.WithNudgeMinInterval(fppMQTTPushNudgeMinInterval))
	fppMQTTMgr := newFPPMQTTManager(fppMQTTRunner, fppMQTTConfigSrc, logger)
	// The first reconcile runs synchronously, so no request sees a partly wired dependency.
	fppMQTTMgr.reconcile(ctx, fppMQTTCfg, fppMQTTPassword)

	// The push-fed plugin collector has its own Runner so fppRunner's 2 s nudge floor
	// does not delay it. A short floor is safe only because its Poll makes no network
	// calls; do not give it to a Runner that polls a live FPP host.
	fppPluginRunner := collector.NewRunner(&fppSink{st: st, notify: notifyHub, logger: logger}, logger,
		collector.WithNudgeMinInterval(fppMQTTPushNudgeMinInterval))
	fppPluginCollector := fppplugin.New(fppPluginEndpointResolver{st: st, endpoints: fppEndpoints}, func() {
		fppPluginRunner.Nudge(fppplugin.CollectorID)
	})
	fppPluginRunner.Add(fppPluginCollector, fppPluginCollector.PollInterval())

	// Below are the adapters to the API's interfaces. weatherDelayState is shared by the API,
	// the Resolume gate and the republish loop, so all three hold a start whose write failed.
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
		// The wrapper records liveness on every Snapshot. Without it, a node that goes
		// silent turns offline with no event in history.
		Nodes:        livenessObservingNodeLister{inv: inv},
		FPP:          fppInstanceLister{st: st, endpoints: fppEndpoints},
		Observations: storeObservationLister{st: st},
		Events:       storeEventReader{st: st},

		FPPPlaylistEntryObserver: fppPluginCollector,

		Render: renderStore,

		Audio: audioStore,

		Clock: clockStore,
		// The same instance that onHello and every write-driven push record into.
		FPPConnectStatus: fppConnectStatus,

		RenderPublisher: bm,

		AudioPublisher: bm,
		AudioSessions:  st,

		InventoryRequester: bm,

		BrokerConnection: bm,
		// Both FPP collector sources must appear in collectors[], or an operator cannot
		// tell that one is broken.
		Collectors: multiCollectorStatusLister{
			fppCollectorStatusLister{endpoints: fppEndpoints},
			// These managers report their current bundle on each request.
			fppMQTTMgr,
			resolumeMgr,
		},

		Identity: identitySvc,
		// Keep the two FPP stores wired: under the nil-safe defaults the observation POST
		// fails and both GETs are empty, so an installed plugin is always refused.
		FPPObservations:        st,
		FPPPlaylistDefinitions: st,
		Config:                 st,

		Assets:       st,
		AssetBackend: assetBackend,

		AssetManifests: st,

		FallbackPrograms:      st,
		CompanionReports:      st,
		CompanionStatus:       st,
		FallbackProgramNudger: fallbackReconcile,
		FallbackHolds:         fallbackHolds,
		// Clock is the same clockStore as above, so playlist readiness and GET /api/v1/nodes
		// never disagree about a node's clock.
		FPPReconciliation: api.StoreFPPReconciliation{Store: st, Logger: logger, Clock: clockStore},
		// The live *assetsync.Service, so upload limits and staleness windows match what
		// Run is using (ADR-039 decision 6).
		AssetSettings: assetSync,
		// Uploads and show activations trigger a sync pass at once instead of waiting for
		// the sync interval.
		AssetSyncNudger: assetSync,

		AudioRenditionNudger: audioRendition,

		AssetFetchFailures: assetSync,

		AssetSettingsEnvVarsSet:        cfg.AssetSettingsEnvVarsSet,
		AssetSettingsMigrationDeferred: assetSettingsMigrationDeferred,
		// Whether SHOWMESH_FPP_ENDPOINTS is set in this process; the API must not read the
		// environment. PUT fpp.endpoints answers 409 while it is set, because the write
		// would stop the next startup.
		FPPEndpointsEnvVarSet: cfg.FPPEndpointsEnvSet,
		// Set when the environment list could not be saved to the store. Without it the API
		// reports "never configured", and the 409 remedy would discard the list.
		FPPEndpointsMigrationDeferred: fppEndpointsMigrationDeferred,
		// PUT fpp.endpoints must refuse a list that would fail the startup MQTT host check,
		// or the next restart would not boot.
		FPPMQTTHostIDs: cfg.FPPMQTTHosts,
		// A startup snapshot only: the fpp.endpoints write handler also reads Resolume
		// instances live, to catch one connected later.
		ResolumeID: resolumeConfiguredID,
		// Do not add a ResolumeCompositionID field: the composition's object id is a fixed
		// constant in the api package, not derived from an instance id.
		// The three resolumeMgr-backed fields answer from the current bundle (ADR-036).
		ResolumeActions:    api.WeatherDelayGatedResolumeActions(resolumeMgr, weatherDelayState),
		ResolumeReferences: resolumeReferences,
		Resolume:           resolumeMgr,
		ResolumeRecovery:   resolumeMgr,

		ResolumeRecoverySettleSeconds: cfg.ResolumeRecoverySettle.Seconds(),

		ResolumeInstancesEnvVarSet:         cfg.ResolumeURL != "",
		ResolumeInstancesMigrationDeferred: resolumeInstancesMigrationDeferred,

		FPPMQTT: fppMQTTMgr,

		FPPMQTTSecret: fppMQTTSecretAdapter{st: st},

		FPPMQTTEnvVarSet:         cfg.FPPMQTTBrokerURL != "",
		FPPMQTTMigrationDeferred: fppMQTTMigrationDeferred,

		Commands: st,

		Discovery: st,
		// AlignmentRuns wires the /audio/alignment-runs routes to the
		// real store instead of api.noAlignmentRunStore's no-op default.
		AlignmentRuns: st,

		NightSessions: st,
		// WeatherDelay reads and writes the stored state through the
		// keeper above instead of api.noWeatherDelayStore's no-op default.
		WeatherDelay: weatherDelayState,
		// DisplayCeiling serves GET /fpp/brightness and PUT
		// /fpp/brightness/ceiling from the reconciler above.
		DisplayCeiling: displayCeiling,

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
		// The wrapped runner's collector ids are the FPP instance ids, so a command can
		// nudge its own instance's poll instead of waiting out the cadence.
		Nudger:                      fppRunnerNudger{runner: fppRunner},
		IntegrationBrokers:          integrationBrokerSet,
		IntegrationBrokersEnvVarSet: len(cfg.IntegrationBrokers) > 0,

		MQTTBrokers: integrationBrokers,
	}
	// Build after every store and collector read adapter in apiDeps is set.
	apiDeps.CurrentRuns = api.NewCurrentRunsReader(apiDeps)
	// A hold may end without its plugin only on the coordinator's own
	// reading of the player, and that end is audited.
	fallbackHolds.SetPlayerReader(api.NewFallbackPlayerReader(apiDeps.Observations))
	fallbackHolds.SetAudit(identitySvc)

	// apiOpts is shared by api.New and the in-process dispatchers, so both use one
	// dispatch path. Macros is set later; the FPP dispatcher never reads it.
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

	// The macro executor dispatches through the same Dependencies and Options as the
	// HTTP API.
	macroDispatcher := api.NewFPPCommandDispatcher(apiDeps, apiOpts)
	audioDispatcher := api.NewAudioActionDispatcher(apiDeps, apiOpts)
	macroExecutor := macro.NewExecutor(macro.Dependencies{
		Store:    st,
		Identity: identitySvc,
		Dispatch: macroDispatcher,
		Brokers:  integrationBrokers,

		IntegrationBrokers: integrationBrokerSet,
		// The same value the HTTP endpoint uses: there is one Resolume dispatch path.
		ResolumeActions: apiDeps.ResolumeActions,
		AudioActions:    audioDispatcher,
		Notify:          notifyHub,
		Clock:           time.Now,
		Logger:          logger,
	}, macro.Options{})
	apiDeps.Macros = macroExecutor

	// Build and wire cueActivationLoop before api.New, which copies apiDeps. Otherwise
	// the observation POST handler cannot wake the loop that runs.
	cueActivationLoop := api.NewCueActivationLoop(apiDeps, apiOpts)
	apiDeps.CueActivationNudger = cueActivationLoop
	fallbackHolds.SetNudge(cueActivationLoop.Nudge)
	apiDeps.CueActivationPinStatus = cueActivationLoop

	apiInst := api.New(apiDeps, apiOpts)
	hub := apiInst.Hub
	hubRef.Set(hub)

	// Lets fallbackReconcile deploy a cue catalog without importing api.
	fallbackReconcile.SetCatalogDeployer(apiInst)
	fallbackReconcile.SetNodeAddresses(inv)

	// Resolve commands a prior process left unresolved, synchronously before serving:
	// run concurrently, a live request can resolve one twice.
	// Not fatal: a failure must never stop the operator seeing the show (ADR-024).
	if n, rerr := api.ReconcileStrandedFPPCommands(ctx, apiDeps, time.Now, logger); rerr != nil {
		logger.Warn("failed to reconcile stranded fpp commands at startup", "error", rerr)
	} else if n > 0 {
		logger.Warn("resolved commands left stranded by a prior process", "count", n)
	}

	// Likewise finish macro runs left "running", without resuming them, before a new run
	// can be submitted (ADR-031 decision 4). Not fatal.
	if rerr := macroExecutor.Reconcile(ctx); rerr != nil {
		logger.Warn("failed to reconcile stranded macro runs at startup", "error", rerr)
	}

	// The same sweep for Resolume actions, or a stranded row replays a blank outcome.
	if n, rerr := api.ReconcileStrandedResolumeActions(ctx, apiDeps, time.Now, logger); rerr != nil {
		logger.Warn("failed to reconcile stranded resolume actions at startup", "error", rerr)
	} else if n > 0 {
		logger.Warn("resolved resolume actions left stranded by a prior process", "count", n)
	}

	// The same sweep for action invocations.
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

	// Catches rows stranded after startup. It is safe beside live requests only because
	// it skips rows younger than actionInvokeReconcileMinAge.
	spawnBackground("action invocation reconcile", func() {
		api.RunActionInvokeReconciliationLoop(ctx, apiDeps, time.Now, logger)
	})

	// Times out re-sync requests a node never answers.
	spawnBackground("re-sync request reconcile", func() {
		api.RunResyncRequestReconciliationLoop(ctx, apiDeps, time.Now, logger)
	})

	// Must run before any FPP collector starts: it reads the last report the
	// previous process stored. The night loop below decides, from new
	// reports, whether the night carries on. Non-fatal like the sweeps above.
	nightRestart, rerr := api.ReconcileNightSessionOnStartup(ctx, apiDeps, time.Now, logger)
	if rerr != nil {
		logger.Warn("failed to reconcile night session at startup", "error", rerr)
	}
	for _, ep := range cfg.FPPEndpoints {
		// config validation applies the same rules as fpp.New, so a failure here means the
		// two have drifted. That stops startup rather than skipping the endpoint.
		fppCollector, err := fpp.New(ep.ID, ep.URL, fpp.Options{HTTPClient: fppHTTPClient})
		if err != nil {
			logger.Error("failed to construct fpp collector", "instance_id", ep.ID, "error", err)
			_ = bm.Disconnect(ctx)
			_ = st.Close()
			return 1
		}
		fppRunner.Add(fppCollector, fpp.DefaultPollInterval)

		// The brightness collector needs its own Runner key: the REST collector already
		// holds the bare endpoint id.
		brightnessCollector, err := fppbrightness.New(ep.ID, ep.URL, fppbrightness.Options{HTTPClient: fppHTTPClient, OnReading: observeBrightness})
		if err != nil {
			logger.Error("failed to construct fpp brightness collector", "instance_id", ep.ID, "error", err)
			_ = bm.Disconnect(ctx)
			_ = st.Close()
			return 1
		}
		fppRunner.Add(brightnessCollector, fppbrightness.DefaultPollInterval)
	}

	// Make the polled set follow endpoint changes. Live lookup alone would dispatch to
	// a new endpoint that nothing polls; see fppendpoints.go.
	newFPPCollector := func(id, url string) (collector.Collector, error) {
		return fpp.New(id, url, fpp.Options{HTTPClient: fppHTTPClient})
	}
	spawnBackground("fpp collector reconcile", func() {
		reconcileFPPCollectors(ctx, fppRunner, fppEndpoints, newFPPCollector, fppCollectorReconcileInterval, logger,
			func(id string) { connections.Forget(observation.ResourceFPP, id) })
	})

	// A second pass for brightness. Each pass removes only ids it added itself, so the
	// two never remove each other's collectors.
	newFPPBrightnessCollector := func(id, url string) (collector.Collector, error) {
		return fppbrightness.New(id, url, fppbrightness.Options{HTTPClient: fppHTTPClient, OnReading: observeBrightness})
	}
	spawnBackground("fpp brightness collector reconcile", func() {
		reconcileFPPCollectors(ctx, fppRunner, fppEndpoints, newFPPBrightnessCollector, fppCollectorReconcileInterval, logger)
	})

	// Readiness is the broker and the store (ADR-011). Do not add the FPP collector: an
	// FPP switched off must not fail /readyz and restart-loop the container.
	srv := httpapi.NewServer(cfg.HTTPAddr, readiness.Aggregate{bm, st}, logger)

	// Mount must happen before ListenAndServe.
	srv.Mount("/api/", apiInst.Handler)

	// Start these loops before the HTTP listener.
	spawnBackground("stream hub", func() {
		hub.Run(ctx)
	})
	spawnBackground("collectors", func() {
		fppRunner.Run(ctx)
	})
	spawnBackground("display ceiling", func() {
		displayCeiling.Run(ctx)
	})
	spawnBackground("fpp plugin collectors", func() {
		fppPluginRunner.Run(ctx)
	})
	// assetSync.Run keeps looping while disabled, so a later settings change applies
	// without a restart (ADR-039 decision 6).
	spawnBackground("asset sync", func() {
		assetSync.Run(ctx)
	})
	// Also renditions assets uploaded before renditions existed, with no operator action.
	spawnBackground("audio renditions", func() {
		audioRendition.Run(ctx)
	})
	// Applies later assets.settings changes to assetSync without a restart.
	spawnBackground("asset settings", func() {
		runAssetSettingsReconciler(ctx, assetSettingsSrc, assetSync)
	})
	// Unconditional: it does not need a configured Resolume instance.
	spawnBackground("resolume composition", func() {
		resolumeCompositionWire.Run(ctx)
	})
	spawnBackground("fallback programs", func() {
		fallbackReconcile.Run(ctx)
	})
	spawnBackground("fallback holds", func() {
		fallbackHolds.Run(ctx)
	})
	// Repeats the unclaimed-bootstrap warning (ADR-024 decision 9): a lost or new data
	// volume returns to zero principals with reads open, and nothing else looks wrong.
	spawnBackground("unclaimed bootstrap warning", func() {
		watchUnclaimedBootstrap(ctx, identitySvc, logger)
	})

	// The night loop advances a session through the states no command leaves.
	nightLoop := api.NewNightLoop(apiDeps, apiOpts)
	nightLoop.CheckRestart(nightRestart)
	spawnBackground("night loop", func() {
		nightLoop.Run(ctx)
	})

	// eventsForwarder publishes events to the integration broker named by
	// events.mqtt and does nothing while that setting is off.
	eventsForwarder := api.NewEventsMQTTForwarder(apiDeps, apiOpts)
	spawnBackground("events forwarder", func() {
		eventsForwarder.Run(ctx)
	})

	// weatherDelayEnforcer always runs: no configuration value may exempt a
	// player from it while a delay is active.
	weatherDelayEnforcer := api.NewWeatherDelayEnforcer(apiDeps, apiOpts)
	spawnBackground("weather delay enforcer", func() {
		weatherDelayEnforcer.Run(ctx)
	})
	weatherDelayAdopter.Store(api.NewWeatherDelayAdopter(apiDeps, apiOpts))
	helloAPI.Store(apiInst)
	apiInst.StopNodeAudioTestsIfClosed(ctx)
	// weatherDelayTriggerLoop always runs: an unconfigured triggers.nws
	// (the default) leaves it applying only pending-decision deadlines,
	// of which there is never one until an inbound trigger raises one.
	weatherDelayTriggerLoop := api.NewWeatherDelayTriggerLoop(apiDeps, apiOpts, weatherDelayNWSStatus)
	spawnBackground("weather delay triggers", func() {
		weatherDelayTriggerLoop.Run(ctx)
	})
	api.ResumeWeatherDelayCancelNightShutdown(ctx, apiDeps, apiOpts)
	spawnBackground("weather delay notifier", func() {
		weatherDelayNotifier.Run(ctx)
	})

	// Runs the loop built before apiInst. A nudge from observation ingestion gives
	// ingestion no execution authority.
	spawnBackground("cue activation loop", func() {
		cueActivationLoop.Run(ctx)
	})

	// Must start unconditionally: this loop notices the first broker being configured
	// (ADR-039 decision 6).
	spawnBackground("fpp mqtt manager", func() {
		fppMQTTMgr.Run(ctx)
	})
	// fppMQTTMgr adds and removes this Runner's collector; the Runner still needs to run.
	spawnBackground("fpp mqtt collectors", func() {
		fppMQTTRunner.Run(ctx)
	})
	spawnBackground("connection events", func() {
		connections.Run(ctx)
	})

	// Must start unconditionally: this loop notices the first instance being configured
	// (ADR-039 decision 6). It tears its bundle down when ctx ends.
	spawnBackground("resolume manager", func() {
		resolumeMgr.Run(ctx, resolumeInstanceSrc)
	})

	// Pass resolumeMgr, not its current bundle, so the mode survives a rebuild. Nodes get
	// one retained installation-wide message, never per-node command re-dispatch (ADR-033).
	spawnBackground("show mode", func() {
		runShowMode(ctx, showModeSrc, resolumeMgr, bm, time.Now, logger, showModeReconcileInterval)
	})

	// ADR-067: nodes gate sequence test triggers on this night flag.
	nightStateLoop := &nightstatepush.Loop{Store: st, Pub: bm, Now: time.Now, Logger: logger, Poll: 2 * time.Second, Resend: time.Minute}
	spawnBackground("night state push", func() { nightStateLoop.Run(ctx) })

	// Republishes the stored weather delay so the retained message stays fresh (ADR-053).
	spawnBackground("weather delay publish", func() {
		runWeatherDelay(ctx, st, weatherDelayState, bm, assetSync, time.Now, logger, weatherDelayReconcileInterval)
	})

	spawnBackground("release checker", func() {
		releaseChecker.Run(ctx)
	})
	spawnBackground("preview", func() {
		previewSvc.Run(ctx)
	})
	spawnBackground("integration brokers", func() {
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

	// Restore default signal handling now, so a second Ctrl-C can force-exit a hung
	// shutdown.
	stop()

	shutdownSteps{
		stopHTTP:       srv.Shutdown,
		background:     background,
		stopMacros:     macroExecutor.Stop,
		closeBrokers:   integrationBrokerSet.Close,
		disconnectMQTT: bm.Disconnect,
		closeStore:     st.Close,
	}.run(logger)

	logger.Info("showmesh-coordinator exited cleanly")
	return 0
}

// shutdownBudget covers every step from the HTTP server to the disconnects. It
// must stay well under the container's 30 s stop limit.
const shutdownBudget = 10 * time.Second

// backgroundWaitLimit is measured from the start of shutdown. It leaves macro
// runs 2 s for their final writes before macroExecutorStopReserve begins.
const backgroundWaitLimit = 5 * time.Second

// shutdownSteps holds what run stops, in the order it stops them.
type shutdownSteps struct {
	stopHTTP       func(context.Context) error
	background     *backgroundTasks
	stopMacros     func(context.Context) error
	closeBrokers   func(context.Context)
	disconnectMQTT func(context.Context) error
	closeStore     func() error
}

func (s shutdownSteps) run(logger *slog.Logger) {
	deadline := time.Now().Add(shutdownBudget)
	shutdownCtx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	waitCtx, cancelWait := context.WithTimeout(shutdownCtx, backgroundWaitLimit)
	defer cancelWait()

	s.background.stop()
	if err := s.stopHTTP(shutdownCtx); err != nil {
		logger.Warn("http server shutdown error", "error", err)
	}

	// Wait for background work before closing the broker and store it uses.
	if unfinished := s.background.wait(waitCtx); len(unfinished) > 0 {
		logger.Warn("background tasks have not returned; shutdown continues without them",
			"tasks", unfinished, "limit", backgroundWaitLimit.String())
	}

	// Stop waits for macro runs' final writes, so it must precede closeStore; it cannot cancel a run.
	// It gets an earlier deadline, leaving time to disconnect.
	stopErr := runShutdown(shutdownCtx, deadline, s.stopMacros, func(disconnectCtx context.Context) {
		s.closeBrokers(disconnectCtx)

		if err := s.disconnectMQTT(disconnectCtx); err != nil {
			logger.Warn("mqtt disconnect error", "error", err)
		}
	})
	// The message makes no causal claim: this branch is also reachable
	// with zero runs in flight, when earlier shutdown steps consumed the
	// whole budget and Stop's clamped context was born expired.
	if stopErr != nil {
		logger.Warn("macro executor stop did not finish within its shutdown budget", "error", stopErr)
	}

	if err := s.closeStore(); err != nil {
		logger.Warn("store close error", "error", err)
	}
}

// backgroundTasks counts running tasks by name. One lock covers both start's
// check and its count, so after stop returns the count can only fall.
type backgroundTasks struct {
	mu       sync.Mutex
	stopping bool
	running  map[string]int
	idle     chan struct{}
}

func newBackgroundTasks() *backgroundTasks {
	return &backgroundTasks{running: map[string]int{}, idle: make(chan struct{})}
}

// start runs fn on its own goroutine, or does nothing once stop was called.
func (b *backgroundTasks) start(name string, fn func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopping {
		return
	}
	b.running[name]++
	go func() {
		defer b.finish(name)
		fn()
	}()
}

func (b *backgroundTasks) finish(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running[name]--; b.running[name] == 0 {
		delete(b.running, name)
	}
	if b.stopping && len(b.running) == 0 {
		close(b.idle)
	}
}

// stop makes every later start do nothing. Call it once.
func (b *backgroundTasks) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopping = true
	if len(b.running) == 0 {
		close(b.idle)
	}
}

// wait blocks until every task has returned or ctx ends, and returns the sorted
// names of those still running. Call stop first.
func (b *backgroundTasks) wait(ctx context.Context) []string {
	select {
	case <-b.idle:
	case <-ctx.Done():
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Sorted(maps.Keys(b.running))
}

// lateRef holds a value that callbacks may ask for before startup has built it.
// Get returns nil until Set, and logs the first such call at debug level.
type lateRef[T any] struct {
	name   string
	logger *slog.Logger
	value  atomic.Pointer[T]
	early  sync.Once
}

func (r *lateRef[T]) Set(v *T) { r.value.Store(v) }

func (r *lateRef[T]) Get() *T {
	v := r.value.Load()
	if v == nil {
		r.early.Do(func() {
			r.logger.Debug("a callback ran before startup finished and was skipped", "waiting_for", r.name)
		})
	}
	return v
}

// macroExecutorStopReserve keeps part of the shutdown deadline for the disconnects,
// since Stop cannot cancel a run. 3s is A SHOWMESH HYPOTHESIS, not measured.
const macroExecutorStopReserve = 3 * time.Second

// macroStopContext returns Stop's deadline: the shared one less reserve, but never
// earlier than now.
func macroStopContext(parent context.Context, deadline time.Time, reserve time.Duration) (context.Context, context.CancelFunc) {
	stopBy := deadline.Add(-reserve)
	if now := time.Now(); stopBy.Before(now) {
		stopBy = now
	}
	return context.WithDeadline(parent, stopBy)
}

// runShutdown gives stop an earlier deadline so it cannot use afterStop's share.
// It returns stop's error; afterStop reports its own.
func runShutdown(ctx context.Context, deadline time.Time, stop func(context.Context) error, afterStop func(context.Context)) error {
	stopCtx, cancelStop := macroStopContext(ctx, deadline, macroExecutorStopReserve)
	defer cancelStop()
	stopErr := stop(stopCtx)

	afterCtx, cancelAfter := context.WithDeadline(ctx, deadline)
	defer cancelAfter()
	afterStop(afterCtx)

	return stopErr
}

// bootstrapWarningInterval is how often the unclaimed-bootstrap warning repeats.
// A SHOWMESH HYPOTHESIS, not measured.
const bootstrapWarningInterval = 5 * time.Minute

// watchUnclaimedBootstrap warns at once, then every bootstrapWarningInterval while
// there are zero principals, until ctx is cancelled.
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

// Only this timer path may call EnsureBootstrap repeatedly: if a network request can,
// an expired code is reissued on demand and its expiry means nothing (ADR-024).
// Never log the code or anything read from the bootstrap file.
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

// seedNodeRenderKnownSurfaces groups persisted surface states by reporting node.
// Rows whose source is not a node render source are skipped.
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
