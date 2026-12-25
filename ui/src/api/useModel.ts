/**
 * The one file in src/api allowed to import React (spec section 5): a
 * thin `useSyncExternalStore` wrapper around a single module-level
 * `ApiStore`. Everything else in src/api is framework-free and is
 * tested with no React present at all.
 *
 * `submitToken`/`clearToken` are exported alongside the hook because
 * they operate on the same singleton and there is nowhere else for
 * seam C to reach it — `ConnectionState`'s `unauthorized` variant
 * (domain.ts) is a dead end without some way to answer the prompt it
 * implies. Kept here rather than adding a third file so the singleton's
 * wiring stays in one place. Named `submitToken`/`clearToken` (not
 * `submitApiToken`/`clearApiToken`) to match seam C's documented
 * assumption in src/app/App.tsx, discovered once both seams' code
 * existed side by side.
 *
 * `login`/`logout`/`claimBootstrap` (ADR-024) are the same pattern for
 * the session/cookie credential form: thin pass-throughs to the one
 * `ApiStore` instance, so a form component never touches the store
 * class directly.
 */
import { useSyncExternalStore } from 'react'
import { ApiStore } from './store'
import type {
  ConfigDashboardLayoutPutRequest,
  ConfigPreviewCameraPutRequest,
  ConfigPreviewGatewayPutRequest,
  ConfigPreviewNDIPutRequest,
  DashboardLayoutConfigResponse,
  PreviewCameraConfigResponse,
  IntegrationBrokerPutRequest,
  IntegrationBrokerResponse,
  IntegrationBrokersListResponse,
  PreviewNDIConfigResponse,
  PreviewGatewayConfigResponse,
  PreviewsResponse,
  AcknowledgeFPPInstanceUUIDChangeResponse,
  AssetsSettingsConfigResponse,
  ConfigAssetsSettingsPutPayload,
  ConfigFPPEndpointsPayload,
  ConfigFPPMQTTPutRequest,
  ConfigFPPConnectSettingsPayload,
  FPPConnectSettingsConfigResponse,
  ConfigNightSessionActive,
  ConfigNightSessionWrite,
  ConfigRenderSettingsPayload,
  ConfigResolumeInstancesPayload,
  ConfigResolumeRecoveryPayload,
  ConfigRevisionsResponse,
  ConfigShowAction,
  ConfigShowActive,
  ConfigShowMacro,
  ConfigShowSurface,
  ConfigShowCue,

  ConfigShowPlaylist,
  ConfigMediaPlaylist,
  ConfigShowWrite,
  CreateNodeEnrollmentRequest,
  CreateNodeEnrollmentResponse,
  CreatePrincipalRequest,
  CurrentRunsResponse,
  EmergencyStopArmResponse,
  EmergencyStopResult,
  FPPBrightnessResponse,
  FPPBrightnessExcludedRangesResponse,
  FPPChannelRange,
  FPPCommandResult,
  FPPEndpointsConfigResponse,
  FPPMQTTConfigResponse,
  FPPPairingResponse,
  FPPPairingStateResponse,
  IssueTokenRequest,
  IssueTokenResponse,
  Model,
  NightCommandName,
  NightCommandResponse,
  NightInterlockOverride,
  NightSessionActiveConfigResponse,
  NightSessionConfigResponse,
  NightSessionResponse,
  NodeEnrollmentResponse,
  NodeEnrollmentsResponse,
  ObservationsResponse,
  PrincipalResponse,
  PrincipalsResponse,
  AlignedAudioStartResult,
  AudioSessionApplyParams,
  AudioSessionCommandResult,
  RenderCommandResult,
  RenderSettingsConfigResponse,
  ConfigShowModePayload,
  ShowModeConfigResponse,
  ResolumeCompositionResponse,
  ResolumeCompositionUploadResponse,
  ResolumeInstancesConfigResponse,
  ResolumeRecoveryConfigResponse,
  ResolumeRecoveryResponse,
  ResolumeRecoveryRestoreResponse,
  ServiceDescriptor,
  WeatherDelayActionResult,
  WeatherDelayStateResponse,
  WeatherDelayDecisionRequest,
  WeatherDelayDecisionResponse,
  WeatherDelayConfigResponse,
  EmergencyStopConfigResponse,
  ConfigEmergencyStopPayload,
  SitePowerConfigResponse,
  ConfigSitePowerPayload,
  EventsMQTTConfigResponse,
  ConfigEventsMQTTPutPayload,
  SequenceTestConfigResponse,
  ConfigSequenceTestPayload,
  FPPSequenceListResponse,
  SitePowerRunResponse,
  ConfigWeatherDelayPayload,
  SetPrincipalPasswordRequest,
  SetPrincipalRoleRequest,
  TokensResponse,
} from './domain'
import type { UploadProgress } from './resolumeCompositionUpload'
import type { components } from './generated/schema'
import type {
  ActionBinding,
  ActionInvocationResult,
  AudioAlignmentRunDetailResponse,
  AudioAlignmentRunListResponse,
  AudioAlignmentRunResponse,
  AudioNodeConfigResponse,
  AudioRoutingChoicesResponse,
  AudioSettingsConfigResponse,
  ConfigAudioNode,
  ConfigAudioSettingsPayload,
  ConfigNodeClock,
  CueActivateResponse,
  CueCatalogDeployResult,
  NodeClockConfigResponse,
  NodeResponse,
  ResolumeActionResult,
  ResyncNodeAssetsResult,
} from './domain'

type SchemaDiscoveryRunResponse = components['schemas']['DiscoveryRunResponse']
type SchemaFPPPlaylistEntryObservationsResponse = components['schemas']['FPPPlaylistEntryObservationsResponse']
type SchemaFPPClearMismatchedObservationsResponse = components['schemas']['FPPClearMismatchedObservationsResponse']
// TRACK-H-H2-SPEC.md §5/§6: the two read-only show-night verdicts.
type SchemaFPPPlaylistReadinessResponse = components['schemas']['FPPPlaylistReadinessResponse']
type SchemaFPPPlaylistEntryReconciliationResponse = components['schemas']['FPPPlaylistEntryReconciliationResponse']
// TRACK-H-H2-SPEC.md §3.6/§4: the stored FPP playlist-definition import
// evidence.
type SchemaFPPPlaylistDefinitionsListResponse = components['schemas']['FPPPlaylistDefinitionsListResponse']
type SchemaFPPPlaylistDefinitionResponse = components['schemas']['FPPPlaylistDefinitionResponse']
type SchemaFPPPlaylistDefinitionEntriesResponse = components['schemas']['FPPPlaylistDefinitionEntriesResponse']
type SchemaFPPDefinitionRepublishResponse = components['schemas']['FPPDefinitionRepublishResponse']
// ADR-048, Track J's J1: the fallback-program metadata list and one
// host's full signed-program read.
type SchemaFallbackProgramListResponse = components['schemas']['FallbackProgramListResponse']
type SchemaSystemVersionsResponse = components['schemas']['SystemVersionsResponse']
type SchemaReleaseSettingsConfigResponse = components['schemas']['ReleaseSettingsConfigResponse']
type SchemaConfigReleaseSettingsPutPayload = components['schemas']['ConfigReleaseSettingsPutPayload']
type SchemaFallbackProgramResponse = components['schemas']['FallbackProgramResponse']
type SchemaNodeDeclarationResponse = components['schemas']['NodeDeclarationResponse']
type NodeDeletePreview = components['schemas']['NodeDeletePreviewResponse']
type SchemaConfigObjectsListResponse = components['schemas']['ConfigObjectsListResponse']
type SchemaAudioNodeListResponse = components['schemas']['AudioNodeListResponse']
type SchemaShowActionConfigResponse = components['schemas']['ShowActionConfigResponse']
type SchemaShowMacroConfigResponse = components['schemas']['ShowMacroConfigResponse']
type SchemaShowSurfaceConfigResponse = components['schemas']['ShowSurfaceConfigResponse']
// Track H seam H6: show.cue authoring.
type SchemaShowCueConfigResponse = components['schemas']['ShowCueConfigResponse']

type SchemaShowPlaylistConfigResponse = components['schemas']['ShowPlaylistConfigResponse']
type SchemaShowPlaylistMovePreviewResponse = components['schemas']['ShowPlaylistMovePreviewResponse']
type SchemaMediaPlaylistConfigResponse = components['schemas']['MediaPlaylistConfigResponse']
type SchemaMacroRunResponse = components['schemas']['MacroRunResponse']
type SchemaMacroRunSubmitResponse = components['schemas']['MacroRunSubmitResponse']
type SchemaMacroRunsListResponse = components['schemas']['MacroRunsListResponse']
type SchemaResolumeInstancesResponse = components['schemas']['ResolumeInstancesResponse']
type SchemaResolumeInstanceResponse = components['schemas']['ResolumeInstanceResponse']
type SchemaResolumeActionsResponse = components['schemas']['ResolumeActionsResponse']
// Track G seam G-8: the Operator UI for Track E.
type SchemaShowConfigResponse = components['schemas']['ShowConfigResponse']
type SchemaShowActiveConfigResponse = components['schemas']['ShowActiveConfigResponse']
type SchemaAssetResponse = components['schemas']['AssetResponse']
type SchemaAssetsListResponse = components['schemas']['AssetsListResponse']
type SchemaAssetManifestResponse = components['schemas']['AssetManifestResponse']
type SchemaNodeAssetManifestResponse = components['schemas']['NodeAssetManifestResponse']
type SchemaAuditResponse = components['schemas']['AuditResponse']
type SchemaCueCatalogResponse = components['schemas']['CueCatalogResponse']

const store = new ApiStore({ baseUrl: '/api/v1' })
store.connect()

export function useModel(): Model {
  return useSyncExternalStore(store.subscribe, store.getSnapshot)
}

export function submitToken(token: string): void {
  store.submitToken(token)
}

export function clearToken(): void {
  store.clearToken()
}

export function login(name: string, password: string, deviceLabel: string): Promise<void> {
  return store.login(name, password, deviceLabel)
}

export function logout(sessionId?: string): Promise<void> {
  return store.logout(sessionId)
}

export function claimBootstrap(
  code: string,
  name: string,
  password: string,
  deviceLabel: string,
): Promise<void> {
  return store.claimBootstrap(code, name, password, deviceLabel)
}

// `GET /` (getServiceDescriptor): the coordinator's own build metadata.
// Same thin pass-through pattern as every method above.
export function getServiceDescriptor(): Promise<ServiceDescriptor> {
  return store.getServiceDescriptor()
}

// Step 7 seam A (RES-008 D1): the same thin pass-through pattern as
// login/logout/claimBootstrap above, for the configuration write surface —
// see store.ts's "Step 7 seam A" methods for why none of these three
// touches `Model`.
export function getFPPEndpointsConfig(): Promise<FPPEndpointsConfigResponse> {
  return store.getFPPEndpointsConfig()
}

export function putFPPEndpointsConfig(
  payload: ConfigFPPEndpointsPayload,
  precondition?: number | 'none',
): Promise<FPPEndpointsConfigResponse> {
  return store.putFPPEndpointsConfig(payload, precondition)
}

export function deleteFPPEndpoint(id: string, ifMatchRevision: number): Promise<FPPEndpointsConfigResponse> {
  return store.deleteFPPEndpoint(id, ifMatchRevision)
}

// Pairing an FPP plugin by code, and writing its brightness ceiling.
// Same thin pass-through pattern as every method above.
export function getFPPPairing(instanceId: string): Promise<FPPPairingStateResponse> {
  return store.getFPPPairing(instanceId)
}

export function postFPPPairing(instanceId: string, code: string): Promise<FPPPairingResponse> {
  return store.postFPPPairing(instanceId, code)
}

export function getFPPBrightness(): Promise<FPPBrightnessResponse> {
  return store.getFPPBrightness()
}

export function putFPPBrightnessCeiling(targetPercent: number, fadeSeconds: number): Promise<FPPBrightnessResponse> {
  return store.putFPPBrightnessCeiling(targetPercent, fadeSeconds)
}

export function putFPPBrightnessExcludedRanges(instanceId: string, ranges: FPPChannelRange[]): Promise<FPPBrightnessExcludedRangesResponse> {
  return store.putFPPBrightnessExcludedRanges(instanceId, ranges)
}

// TRACK-H-H2-SPEC.md §5.1: the stored playlist-entry observation recovery
// surface. Same thin pass-through pattern as every method above.
export function listFPPPlaylistEntryObservations(): Promise<SchemaFPPPlaylistEntryObservationsResponse> {
  return store.listFPPPlaylistEntryObservations()
}

export function deleteFPPPlaylistEntryObservation(instanceUuid: string): Promise<void> {
  return store.deleteFPPPlaylistEntryObservation(instanceUuid)
}

export function clearMismatchedFPPPlaylistEntryObservations(): Promise<SchemaFPPClearMismatchedObservationsResponse> {
  return store.clearMismatchedFPPPlaylistEntryObservations()
}

// The pending-instanceUuid-change acknowledgement. Same thin pass-through
// pattern as every method above.
export function acknowledgeFPPInstanceUUIDChange(
  instanceId: string,
): Promise<AcknowledgeFPPInstanceUUIDChangeResponse> {
  return store.acknowledgeFPPInstanceUUIDChange(instanceId)
}

// TRACK-H-H2-SPEC.md §5/§6: the two read-only show-night verdicts. Same
// thin pass-through pattern as every method above.
export function getFPPPlaylistReadiness(playlistId: string): Promise<SchemaFPPPlaylistReadinessResponse> {
  return store.getFPPPlaylistReadiness(playlistId)
}

export function getFPPPlaylistEntryReconciliation(
  instanceUuid: string,
): Promise<SchemaFPPPlaylistEntryReconciliationResponse> {
  return store.getFPPPlaylistEntryReconciliation(instanceUuid)
}

// TRACK-H-H2-SPEC.md §3.6/§4: the stored FPP playlist-definition import
// evidence surface. Same thin pass-through pattern as every method above.
export function listFPPPlaylistDefinitions(): Promise<SchemaFPPPlaylistDefinitionsListResponse> {
  return store.listFPPPlaylistDefinitions()
}

export function getFPPPlaylistDefinition(
  instanceUuid: string,
  playlistHash: string,
): Promise<SchemaFPPPlaylistDefinitionResponse> {
  return store.getFPPPlaylistDefinition(instanceUuid, playlistHash)
}

export function republishFPPPlaylistDefinitions(instanceId: string, requestId?: string): Promise<SchemaFPPDefinitionRepublishResponse> {
  return store.republishFPPPlaylistDefinitions(instanceId, requestId)
}

export function getFPPPlaylistDefinitionEntries(
  instanceUuid: string,
  playlistHash: string,
): Promise<SchemaFPPPlaylistDefinitionEntriesResponse> {
  return store.getFPPPlaylistDefinitionEntries(instanceUuid, playlistHash)
}

export function getFPPEndpointsConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getFPPEndpointsConfigRevisions()
}

// ADR-048, Track J's J1: the fallback-program readiness evidence. Same
// thin pass-through pattern as every method above.
export function listFallbackPrograms(): Promise<SchemaFallbackProgramListResponse> {
  return store.listFallbackPrograms()
}

export function getSystemVersions(): Promise<SchemaSystemVersionsResponse> {
  return store.getSystemVersions()
}

export function getReleaseSettingsConfig(): Promise<SchemaReleaseSettingsConfigResponse> {
  return store.getReleaseSettingsConfig()
}

export function putReleaseSettingsConfig(
  payload: SchemaConfigReleaseSettingsPutPayload,
  ifMatchRevision?: number,
): Promise<SchemaReleaseSettingsConfigResponse> {
  return store.putReleaseSettingsConfig(payload, ifMatchRevision)
}

export function getReleaseSettingsConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getReleaseSettingsConfigRevisions()
}

/** Refetches the model's companion status now; no change-stream frame follows a repeated report. */
export function refreshCompanionStatus(): void {
  store.refreshCompanionStatus()
}

/** Refetches the model's system versions now, for a caller that just changed what they report. */
export function refreshSystemVersions(): void {
  store.refreshSystemVersions()
}

export function getFallbackProgram(fppInstanceId: string): Promise<SchemaFallbackProgramResponse> {
  return store.getFallbackProgram(fppInstanceId)
}

// Track G seam G-2 (ADR-039): the same thin pass-through pattern, for the
// resolume.instances configuration write surface.
export function getResolumeInstancesConfig(): Promise<ResolumeInstancesConfigResponse> {
  return store.getResolumeInstancesConfig()
}

export function putResolumeInstancesConfig(
  payload: ConfigResolumeInstancesPayload,
  precondition?: number | 'none',
): Promise<ResolumeInstancesConfigResponse> {
  return store.putResolumeInstancesConfig(payload, precondition)
}

export function deleteResolumeInstance(id: string, ifMatchRevision: number): Promise<ResolumeInstancesConfigResponse> {
  return store.deleteResolumeInstance(id, ifMatchRevision)
}

export function getResolumeInstancesConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getResolumeInstancesConfigRevisions()
}

// Track G seam G-3 (ADR-039): the same thin pass-through pattern, for the
// fpp.mqtt configuration write surface. putFPPMQTTConfig's request shape
// is ConfigFPPMQTTPutRequest, not ConfigFPPMQTTPayload — every field is
// independently optional (decision 5), unlike every other config kind's
// PUT here.
export function getFPPMQTTConfig(): Promise<FPPMQTTConfigResponse> {
  return store.getFPPMQTTConfig()
}

export function putFPPMQTTConfig(
  request: ConfigFPPMQTTPutRequest,
  precondition?: number | 'none',
): Promise<FPPMQTTConfigResponse> {
  return store.putFPPMQTTConfig(request, precondition)
}

export function getFPPMQTTConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getFPPMQTTConfigRevisions()
}

export function getFPPConnectSettingsConfig(): Promise<FPPConnectSettingsConfigResponse> {
  return store.getFPPConnectSettingsConfig()
}

export function putFPPConnectSettingsConfig(payload: ConfigFPPConnectSettingsPayload): Promise<FPPConnectSettingsConfigResponse> {
  return store.putFPPConnectSettingsConfig(payload)
}

export function getFPPConnectSettingsConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getFPPConnectSettingsConfigRevisions()
}

// Track G seam G-4 (ADR-039): the same thin pass-through pattern, for the
// assets.settings configuration write surface. putAssetsSettingsConfig's
// payload is the SEPARATE PutPayload type — every field optional, unlike
// AssetsSettingsConfigResponse's own always-fully-populated payload.
export function getAssetsSettingsConfig(): Promise<AssetsSettingsConfigResponse> {
  return store.getAssetsSettingsConfig()
}

export function putAssetsSettingsConfig(
  payload: ConfigAssetsSettingsPutPayload,
): Promise<AssetsSettingsConfigResponse> {
  return store.putAssetsSettingsConfig(payload)
}

export function getAssetsSettingsConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getAssetsSettingsConfigRevisions()
}

// ADR-039/ADR-018: the same thin pass-through pattern, for the
// audio.settings engine-wide singleton and audio.node per-node object.
// Both are full-replacement kinds - one payload type serves both GET and
// PUT, unlike ConfigAssetsSettingsPutPayload above.
export function getAudioSettingsConfig(): Promise<AudioSettingsConfigResponse> {
  return store.getAudioSettingsConfig()
}

export function putAudioSettingsConfig(
  payload: ConfigAudioSettingsPayload,
): Promise<AudioSettingsConfigResponse> {
  return store.putAudioSettingsConfig(payload)
}

export function getAudioSettingsConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getAudioSettingsConfigRevisions()
}

export function getAudioNode(id: string): Promise<AudioNodeConfigResponse> {
  return store.getAudioNode(id)
}

export function getAudioRoutingChoices(nodeId: string): Promise<AudioRoutingChoicesResponse> {
  return store.getAudioRoutingChoices(nodeId)
}

export function putAudioNode(id: string, payload: ConfigAudioNode): Promise<AudioNodeConfigResponse> {
  return store.putAudioNode(id, payload)
}

export function getAudioNodeConfigRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getAudioNodeConfigRevisions(id)
}

export function previewAudioNodeDelete(id: string): Promise<NodeDeletePreview> {
  return store.previewAudioNodeDelete(id)
}

export function deleteAudioNode(id: string, previewFingerprint?: string): Promise<void> {
  return store.deleteAudioNode(id, previewFingerprint)
}

// Long-run program-to-LTC drift recordings. Same thin pass-through pattern.
export function listAudioAlignmentRuns(nodeId: string): Promise<AudioAlignmentRunListResponse> {
  return store.listAudioAlignmentRuns(nodeId)
}

export function startAudioAlignmentRun(nodeId: string): Promise<AudioAlignmentRunResponse> {
  return store.startAudioAlignmentRun(nodeId)
}

export function getAudioAlignmentRun(nodeId: string, runId: string, limit?: number): Promise<AudioAlignmentRunDetailResponse> {
  return store.getAudioAlignmentRun(nodeId, runId, limit)
}

export function stopAudioAlignmentRun(nodeId: string, runId: string, reason?: string): Promise<AudioAlignmentRunResponse> {
  return store.stopAudioAlignmentRun(nodeId, runId, reason)
}

// Track I seam I1, RES-019, ADR-039: node.clock per-node PTP configuration.
// Same thin pass-through pattern as audio.node above.
export function getNode(nodeId: string): Promise<NodeResponse> {
  return store.getNode(nodeId)
}

export function getNodeClock(id: string): Promise<NodeClockConfigResponse> {
  return store.getNodeClock(id)
}

export function putNodeClock(id: string, payload: ConfigNodeClock): Promise<NodeClockConfigResponse> {
  return store.putNodeClock(id, payload)
}

export function getNodeClockConfigRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getNodeClockConfigRevisions(id)
}

// Track D seam D-3a: Arena crash recovery. Same thin pass-through pattern.
export function getResolumeRecovery(): Promise<ResolumeRecoveryResponse> {
  return store.getResolumeRecovery()
}

export function getResolumeRecoveryConfig(): Promise<ResolumeRecoveryConfigResponse> {
  return store.getResolumeRecoveryConfig()
}

export function putResolumeRecoveryConfig(
  payload: ConfigResolumeRecoveryPayload,
): Promise<ResolumeRecoveryConfigResponse> {
  return store.putResolumeRecoveryConfig(payload)
}

export function restoreResolumeRecovery(): Promise<ResolumeRecoveryRestoreResponse> {
  return store.restoreResolumeRecovery()
}

export function getResolumeRecoveryConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getResolumeRecoveryConfigRevisions()
}

// Track B seam B2c (ADR-039): render.settings. Same thin pass-through
// pattern.
export function getRenderSettingsConfig(): Promise<RenderSettingsConfigResponse> {
  return store.getRenderSettingsConfig()
}

export function putRenderSettingsConfig(
  payload: ConfigRenderSettingsPayload,
): Promise<RenderSettingsConfigResponse> {
  return store.putRenderSettingsConfig(payload)
}

export function getRenderSettingsConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getRenderSettingsConfigRevisions()
}

// ADR-033: show.mode. Same thin pass-through pattern.
export function getShowModeConfig(): Promise<ShowModeConfigResponse> {
  return store.getShowModeConfig()
}

export function putShowModeConfig(payload: ConfigShowModePayload): Promise<ShowModeConfigResponse> {
  return store.putShowModeConfig(payload)
}

export function getShowModeConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getShowModeConfigRevisions()
}

// Step 7 seam C / Step 8: FPP primitive command dispatch. Same thin
// pass-through pattern as the others above — every method here maps to
// one row of docs/bench/fpp-command-vocabulary.md section 4's registry,
// via ApiStore's single dispatchFPPCommand (store.ts).
export function stopFPPPlaylist(instanceId: string): Promise<FPPCommandResult> {
  return store.stopFPPPlaylist(instanceId)
}

export function startFPPPlaylist(
  instanceId: string,
  playlist: string,
  repeat: boolean,
  ifBusy: 'refuse' | 'replace',
): Promise<FPPCommandResult> {
  return store.startFPPPlaylist(instanceId, playlist, repeat, ifBusy)
}

export function stopFPPPlaylistGracefully(instanceId: string, afterLoop: boolean): Promise<FPPCommandResult> {
  return store.stopFPPPlaylistGracefully(instanceId, afterLoop)
}

export function pauseFPPPlaylist(instanceId: string): Promise<FPPCommandResult> {
  return store.pauseFPPPlaylist(instanceId)
}

export function resumeFPPPlaylist(instanceId: string): Promise<FPPCommandResult> {
  return store.resumeFPPPlaylist(instanceId)
}

export function nextFPPPlaylistItem(instanceId: string): Promise<FPPCommandResult> {
  return store.nextFPPPlaylistItem(instanceId)
}

export function prevFPPPlaylistItem(instanceId: string): Promise<FPPCommandResult> {
  return store.prevFPPPlaylistItem(instanceId)
}

export function setFPPVolume(instanceId: string, volume: number): Promise<FPPCommandResult> {
  return store.setFPPVolume(instanceId, volume)
}

// The three-level emergency stop and its hard-stop arm/fire gate. Same
// thin pass-through pattern.

export function emergencyStop(): Promise<EmergencyStopResult> {
  return store.emergencyStop()
}

export function emergencyStopPowerDown(): Promise<EmergencyStopResult> {
  return store.emergencyStopPowerDown()
}

export function armEmergencyStopHardStop(): Promise<EmergencyStopArmResponse> {
  return store.armEmergencyStopHardStop()
}

export function fireEmergencyStopHardStop(armToken: string): Promise<EmergencyStopResult> {
  return store.fireEmergencyStopHardStop(armToken)
}

export function getWeatherDelayState(): Promise<WeatherDelayStateResponse> {
  return store.getWeatherDelayState()
}

export function startWeatherDelay(): Promise<WeatherDelayActionResult> {
  return store.startWeatherDelay()
}

export function cancelNightForWeather(): Promise<WeatherDelayActionResult> {
  return store.cancelNightForWeather()
}

export function resumeFromWeatherDelay(): Promise<WeatherDelayActionResult> {
  return store.resumeFromWeatherDelay()
}

export function answerWeatherDelayDecision(id: string, answer: WeatherDelayDecisionRequest['answer']): Promise<WeatherDelayDecisionResponse> {
  return store.answerWeatherDelayDecision(id, answer)
}

export function getWeatherDelayConfig(): Promise<WeatherDelayConfigResponse> {
  return store.getWeatherDelayConfig()
}

export function putWeatherDelayConfig(payload: ConfigWeatherDelayPayload): Promise<WeatherDelayConfigResponse> {
  return store.putWeatherDelayConfig(payload)
}

export function getWeatherDelayConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getWeatherDelayConfigRevisions()
}

export function getEmergencyStopConfig(): Promise<EmergencyStopConfigResponse> {
  return store.getEmergencyStopConfig()
}

export function putEmergencyStopConfig(payload: ConfigEmergencyStopPayload): Promise<EmergencyStopConfigResponse> {
  return store.putEmergencyStopConfig(payload)
}

export function getSitePowerConfig(): Promise<SitePowerConfigResponse> {
  return store.getSitePowerConfig()
}

export function putSitePowerConfig(payload: ConfigSitePowerPayload): Promise<SitePowerConfigResponse> {
  return store.putSitePowerConfig(payload)
}

export function getEventsMQTTConfig(): Promise<EventsMQTTConfigResponse> {
  return store.getEventsMQTTConfig()
}

export function putEventsMQTTConfig(payload: ConfigEventsMQTTPutPayload): Promise<EventsMQTTConfigResponse> {
  return store.putEventsMQTTConfig(payload)
}

export function getSequenceTestConfig(showId: string): Promise<SequenceTestConfigResponse> {
  return store.getSequenceTestConfig(showId)
}

export function listFPPSequences(): Promise<FPPSequenceListResponse> {
  return store.listFPPSequences()
}

export function putSequenceTestConfig(showId: string, payload: ConfigSequenceTestPayload, ifMatchRevision: number | 'none'): Promise<SequenceTestConfigResponse> {
  return store.putSequenceTestConfig(showId, payload, ifMatchRevision)
}

export function runSitePower(which: 'on' | 'off'): Promise<SitePowerRunResponse> {
  return store.runSitePower(which)
}

// Track B seam B2b-front: the three render.* dispatch endpoints. Same
// thin pass-through pattern.
export function applyRenderSurface(
  nodeId: string,
  surfaceId: string,
  sequenceId: string,
): Promise<RenderCommandResult> {
  return store.applyRenderSurface(nodeId, surfaceId, sequenceId)
}

export function clearRenderSurface(nodeId: string, surfaceId: string): Promise<RenderCommandResult> {
  return store.clearRenderSurface(nodeId, surfaceId)
}

export function restartRenderPipeline(nodeId: string, surfaceId: string): Promise<RenderCommandResult> {
  return store.restartRenderPipeline(nodeId, surfaceId)
}

// The first audio-dispatch slice. Same thin pass-through pattern.

export function pauseAudioSession(nodeId: string, sessionId: string, revision: bigint): Promise<AudioSessionCommandResult> {
  return store.pauseAudioSession(nodeId, sessionId, revision)
}

export function resumeAudioSession(nodeId: string, sessionId: string, revision: bigint): Promise<AudioSessionCommandResult> {
  return store.resumeAudioSession(nodeId, sessionId, revision)
}

export function stopAudioSession(nodeId: string, sessionId: string, revision: bigint): Promise<AudioSessionCommandResult> {
  return store.stopAudioSession(nodeId, sessionId, revision)
}

export function getNodeAudioTest(nodeId: string): Promise<components['schemas']['NodeAudioTestResponse']> {
  return store.getNodeAudioTest(nodeId)
}

export function playNodeAudioTest(nodeId: string, contentHash: string): Promise<AudioSessionCommandResult> {
  return store.playNodeAudioTest(nodeId, contentHash)
}

export function pauseNodeAudioTest(nodeId: string): Promise<AudioSessionCommandResult> {
  return store.pauseNodeAudioTest(nodeId)
}

export function resumeNodeAudioTest(nodeId: string): Promise<AudioSessionCommandResult> {
  return store.resumeNodeAudioTest(nodeId)
}

export function stopNodeAudioTest(nodeId: string): Promise<AudioSessionCommandResult> {
  return store.stopNodeAudioTest(nodeId)
}

export function getNodeLtcTest(nodeId: string): Promise<components['schemas']['NodeLtcTestResponse']> {
  return store.getNodeLtcTest(nodeId)
}

export function startNodeLtcTest(
  nodeId: string,
  body: components['schemas']['NodeLtcTestStartRequest'],
): Promise<components['schemas']['NodeLtcTestCommandResult']> {
  return store.startNodeLtcTest(nodeId, body)
}

export function stopNodeLtcTest(nodeId: string): Promise<components['schemas']['NodeLtcTestCommandResult']> {
  return store.stopNodeLtcTest(nodeId)
}

export function silenceAudioNode(nodeId: string): Promise<components['schemas']['AudioNodeSilenceResponse']['command']> {
  return store.silenceAudioNode(nodeId)
}

export function muteAudioSessionOutput(
  nodeId: string,
  sessionId: string,
  revision: bigint,
): Promise<AudioSessionCommandResult> {
  return store.muteAudioSessionOutput(nodeId, sessionId, revision)
}

export function unmuteAudioSessionOutput(
  nodeId: string,
  sessionId: string,
  revision: bigint,
): Promise<AudioSessionCommandResult> {
  return store.unmuteAudioSessionOutput(nodeId, sessionId, revision)
}

// Second audio-dispatch slice. Same thin pass-through pattern.

export function prepareAudioSession(nodeId: string, sessionId: string, revision: bigint): Promise<AudioSessionCommandResult> {
  return store.prepareAudioSession(nodeId, sessionId, revision)
}

export function startAudioSession(
  nodeId: string,
  sessionId: string,
  revision: bigint,
  scheduledAtNs?: bigint,
): Promise<AudioSessionCommandResult> {
  return store.startAudioSession(nodeId, sessionId, revision, scheduledAtNs)
}

export function alignedStartAudioSession(
  sessionId: string,
  revision: bigint,
  nodeIds: readonly string[],
): Promise<AlignedAudioStartResult> {
  return store.alignedStartAudioSession(sessionId, revision, nodeIds)
}

export function advanceAudioSession(nodeId: string, sessionId: string, revision: bigint): Promise<AudioSessionCommandResult> {
  return store.advanceAudioSession(nodeId, sessionId, revision)
}

export function clearAudioSession(nodeId: string, sessionId: string, revision: bigint): Promise<AudioSessionCommandResult> {
  return store.clearAudioSession(nodeId, sessionId, revision)
}

export function seekAudioSession(
  nodeId: string,
  sessionId: string,
  revision: bigint,
  positionMs: number,
): Promise<AudioSessionCommandResult> {
  return store.seekAudioSession(nodeId, sessionId, revision, positionMs)
}

export function setAudioSessionGain(
  nodeId: string,
  sessionId: string,
  revision: bigint,
  gainDb: number,
): Promise<AudioSessionCommandResult> {
  return store.setAudioSessionGain(nodeId, sessionId, revision, gainDb)
}

export function applyAudioSession(
  nodeId: string,
  sessionId: string,
  revision: bigint,
  params?: AudioSessionApplyParams,
): Promise<AudioSessionCommandResult> {
  return store.applyAudioSession(nodeId, sessionId, revision, params)
}

export function fadeAudioSessionGain(
  nodeId: string,
  sessionId: string,
  revision: bigint,
  targetGainDb: number,
  durationMs?: number,
): Promise<AudioSessionCommandResult> {
  return store.fadeAudioSessionGain(nodeId, sessionId, revision, targetGainDb, durationMs)
}

export function probeRenderTransport(nodeId: string, surfaceId: string): Promise<RenderCommandResult> {
  return store.probeRenderTransport(nodeId, surfaceId)
}

// GET /observations, the flat evidence list used to discover a
// real audio session id and its desired_revision. Same thin
// pass-through pattern as every method above.
export function listObservations(
  resourceKind?: 'node' | 'fpp' | 'coordinator' | 'resolume' | 'surface' | 'audio_session',
  resourceId?: string,
  signal?: string,
): Promise<ObservationsResponse> {
  return store.listObservations(resourceKind, resourceId, signal)
}

// Step 7 seam B (RES-008 D2/D6): node discovery and declaration. Same
// thin pass-through pattern as the others above.

export function runDiscovery(): Promise<SchemaDiscoveryRunResponse> {
  return store.runDiscovery()
}

export function declareNode(nodeId: string, label: string, notes: string): Promise<SchemaNodeDeclarationResponse> {
  return store.declareNode(nodeId, label, notes)
}

export function previewNodeDelete(nodeId: string): Promise<NodeDeletePreview> {
  return store.previewNodeDelete(nodeId)
}

export function deleteNodeDeclaration(nodeId: string, previewFingerprint?: string): Promise<void> {
  return store.deleteNodeDeclaration(nodeId, previewFingerprint)
}

// Step 9 (STEP-9-SPEC.md sections 5, 6): show.action / show.macro
// configuration objects and the macro run surface. Same thin
// pass-through pattern as every method above.

export function listConfigObjects(
  kind:
    | 'show.action'
    | 'show.macro'
    | 'show'
    | 'show.surface'
    | 'show.cue'
    | 'show.playlist'
    | 'media.playlist'
    | 'night.session'
    | 'node.clock'
    | 'preview.camera'
    | 'preview.ndi',
  show?: string,
): Promise<SchemaConfigObjectsListResponse>
// audio.node's list carries channel placement, a shape
// SchemaConfigObjectsListResponse has no field for - see store.ts's
// listConfigObjects' own overloads.
export function listConfigObjects(kind: 'audio.node'): Promise<SchemaAudioNodeListResponse>
export function listConfigObjects(
  kind:
    | 'show.action'
    | 'show.macro'
    | 'show'
    | 'show.surface'
    | 'show.cue'
    | 'show.playlist'
    | 'media.playlist'
    | 'night.session'
    | 'node.clock'
    | 'preview.camera'
    | 'preview.ndi'
    | 'audio.node',
  show?: string,
): Promise<SchemaConfigObjectsListResponse | SchemaAudioNodeListResponse> {
  if (kind === 'audio.node') return store.listConfigObjects(kind)
  return store.listConfigObjects(kind, show)
}

// Server-side node filter (GET /config/show.surface?node=) — see
// store.ts's listShowSurfacesForNode. Replaces the earlier
// listConfigObjects + per-row getShowSurface fan-out RenderSurfacePanel.tsx
// used to resolve which show.surface objects are assigned to a node.
export function listShowSurfacesForNode(nodeId: string): Promise<SchemaConfigObjectsListResponse> {
  return store.listShowSurfacesForNode(nodeId)
}

export function getShowSurface(id: string): Promise<SchemaShowSurfaceConfigResponse> {
  return store.getShowSurface(id)
}

export function getShowPlaylist(id: string): Promise<SchemaShowPlaylistConfigResponse> {
  return store.getShowPlaylist(id)
}

export function getShowPlaylistDefinitionMovePreview(id: string): Promise<SchemaShowPlaylistMovePreviewResponse> {
  return store.getShowPlaylistDefinitionMovePreview(id)
}

export function getShowAction(id: string): Promise<SchemaShowActionConfigResponse> {
  return store.getShowAction(id)
}

export function putShowAction(id: string, payload: ConfigShowAction): Promise<SchemaShowActionConfigResponse> {
  return store.putShowAction(id, payload)
}

export function getShowActionRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getShowActionRevisions(id)
}

export function deleteShowAction(id: string): Promise<void> {
  return store.deleteShowAction(id)
}

// The pre-show binding check and one action invocation, outside of any
// macro run (ADR-029). Same thin pass-through pattern as every method
// above.

export function getActionBinding(id: string): Promise<ActionBinding> {
  return store.getActionBinding(id)
}

export function listActionBindings(show?: string): Promise<ActionBinding[]> {
  return store.listActionBindings(show)
}

export function invokeAction(id: string): Promise<ActionInvocationResult> {
  return store.invokeAction(id)
}

export function activateCue(cueId: string): Promise<CueActivateResponse> {
  return store.activateCue(cueId)
}

export function getShowMacro(id: string): Promise<SchemaShowMacroConfigResponse> {
  return store.getShowMacro(id)
}

export function putShowMacro(id: string, payload: ConfigShowMacro): Promise<SchemaShowMacroConfigResponse> {
  return store.putShowMacro(id, payload)
}

export function getShowMacroRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getShowMacroRevisions(id)
}

export function deleteShowMacro(id: string): Promise<void> {
  return store.deleteShowMacro(id)
}

export function submitMacroRun(macroId: string): Promise<SchemaMacroRunSubmitResponse> {
  return store.submitMacroRun(macroId)
}

export function listMacroRuns(filter?: {
  macroId?: string
  state?: 'running' | 'finished'
  limit?: number
}): Promise<SchemaMacroRunsListResponse> {
  return store.listMacroRuns(filter)
}

export function getMacroRun(runId: string): Promise<SchemaMacroRunResponse> {
  return store.getMacroRun(runId)
}

// Track D seam D-2a (ADR-032): the Resolume composition upload surface.
// Same thin pass-through pattern as the others above.

export function getResolumeComposition(): Promise<ResolumeCompositionResponse> {
  return store.getResolumeComposition()
}

export function uploadResolumeComposition(
  file: File,
  onProgress: (progress: UploadProgress) => void,
): Promise<ResolumeCompositionUploadResponse> {
  return store.uploadResolumeComposition(file, onProgress)
}

// Track D seam D-4: Resolume as an observability resource (seam E) and
// the seven-action vocabulary (D-3/seam B). Same thin pass-through
// pattern as every method above.

export function listResolumeInstances(): Promise<SchemaResolumeInstancesResponse> {
  return store.listResolumeInstances()
}

export function getResolumeInstance(instanceId: string): Promise<SchemaResolumeInstanceResponse> {
  return store.getResolumeInstance(instanceId)
}

export function listResolumeActions(): Promise<SchemaResolumeActionsResponse> {
  return store.listResolumeActions()
}

export function launchResolumeClip(params: {
  clip: string
  deck?: string
  layer?: string
  persistent?: boolean
}): Promise<ResolumeActionResult> {
  return store.launchResolumeClip(params)
}

export function clearResolumeLayer(layer: string): Promise<ResolumeActionResult> {
  return store.clearResolumeLayer(layer)
}

export function launchResolumeColumn(column: string, deck: string): Promise<ResolumeActionResult> {
  return store.launchResolumeColumn(column, deck)
}

export function selectResolumeDeck(deck: string): Promise<ResolumeActionResult> {
  return store.selectResolumeDeck(deck)
}

export function blackoutResolume(): Promise<ResolumeActionResult> {
  return store.blackoutResolume()
}

export function setResolumeLayerBypass(layer: string, bypassed: boolean): Promise<ResolumeActionResult> {
  return store.setResolumeLayerBypass(layer, bypassed)
}

export function setResolumeLayerMaster(layer: string, master: number): Promise<ResolumeActionResult> {
  return store.setResolumeLayerMaster(layer, master)
}

// -- Track G seam G-5: identity administration over the API -------------

export function listPrincipals(): Promise<PrincipalsResponse> {
  return store.listPrincipals()
}

export function createPrincipal(payload: CreatePrincipalRequest): Promise<PrincipalResponse> {
  return store.createPrincipal(payload)
}

export function setPrincipalRole(id: string, payload: SetPrincipalRoleRequest): Promise<PrincipalResponse> {
  return store.setPrincipalRole(id, payload)
}

export function deletePrincipal(id: string): Promise<void> {
  return store.deletePrincipal(id)
}

export function disablePrincipal(id: string): Promise<PrincipalResponse> {
  return store.disablePrincipal(id)
}

export function enablePrincipal(id: string): Promise<PrincipalResponse> {
  return store.enablePrincipal(id)
}

export function resetPrincipalPassword(id: string, payload: SetPrincipalPasswordRequest): Promise<PrincipalResponse> {
  return store.resetPrincipalPassword(id, payload)
}

export function listPrincipalTokens(id: string): Promise<TokensResponse> {
  return store.listPrincipalTokens(id)
}

export function issuePrincipalToken(id: string, payload: IssueTokenRequest): Promise<IssueTokenResponse> {
  return store.issuePrincipalToken(id, payload)
}

export function revokePrincipalToken(id: string, tokenId: string): Promise<void> {
  return store.revokePrincipalToken(id, tokenId)
}

// -- ADR-055: node enrollment codes --------------------------------------

export function createNodeEnrollment(payload: CreateNodeEnrollmentRequest): Promise<CreateNodeEnrollmentResponse> {
  return store.createNodeEnrollment(payload)
}

export function listNodeEnrollments(): Promise<NodeEnrollmentsResponse> {
  return store.listNodeEnrollments()
}

export function cancelNodeEnrollment(id: string): Promise<NodeEnrollmentResponse | undefined> {
  return store.cancelNodeEnrollment(id)
}

// Track G seam G-8: the Operator UI for Track E (ADR-027, ADR-026,
// ADR-028). Same thin pass-through pattern as every method above.

export function getShow(id: string): Promise<SchemaShowConfigResponse> {
  return store.getShow(id)
}

export function putShow(id: string, payload: ConfigShowWrite): Promise<SchemaShowConfigResponse> {
  return store.putShow(id, payload)
}

export function getShowRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getShowRevisions(id)
}

export function deleteShow(id: string): Promise<void> {
  return store.deleteShow(id)
}

export function putShowSurface(id: string, payload: ConfigShowSurface): Promise<SchemaShowSurfaceConfigResponse> {
  return store.putShowSurface(id, payload)
}

export function getShowSurfaceRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getShowSurfaceRevisions(id)
}

export function deleteShowSurface(id: string): Promise<void> {
  return store.deleteShowSurface(id)
}

// Track H seam H6: show.cue authoring. Same thin pass-through pattern as
// every method above.

export function getShowCue(id: string): Promise<SchemaShowCueConfigResponse> {
  return store.getShowCue(id)
}

export function putShowCue(id: string, payload: ConfigShowCue): Promise<SchemaShowCueConfigResponse> {
  return store.putShowCue(id, payload)
}

export function getShowCueRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getShowCueRevisions(id)
}

export function deleteShowCue(id: string): Promise<void> {
  return store.deleteShowCue(id)
}

export function putShowPlaylist(id: string, payload: ConfigShowPlaylist, ifMatchRevision?: number): Promise<SchemaShowPlaylistConfigResponse> {
  return store.putShowPlaylist(id, payload, ifMatchRevision)
}

export function getShowPlaylistRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getShowPlaylistRevisions(id)
}

export function deleteShowPlaylist(id: string): Promise<void> {
  return store.deleteShowPlaylist(id)
}

export function getMediaPlaylist(id: string): Promise<SchemaMediaPlaylistConfigResponse> {
  return store.getMediaPlaylist(id)
}

export function putMediaPlaylist(id: string, payload: ConfigMediaPlaylist): Promise<SchemaMediaPlaylistConfigResponse> {
  return store.putMediaPlaylist(id, payload)
}

export function getMediaPlaylistRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getMediaPlaylistRevisions(id)
}

export function deleteMediaPlaylist(id: string): Promise<void> {
  return store.deleteMediaPlaylist(id)
}

export function getShowActive(): Promise<SchemaShowActiveConfigResponse> {
  return store.getShowActive()
}

export function putShowActive(payload: ConfigShowActive): Promise<SchemaShowActiveConfigResponse> {
  return store.putShowActive(payload)
}

export function getShowActiveRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getShowActiveRevisions()
}

export function listAssets(filter?: {
  show?: string
  sequence?: string
  node?: string
}): Promise<SchemaAssetsListResponse> {
  return store.listAssets(filter)
}

export function uploadAsset(
  file: File,
  fields: { show: string; sequence: string; mediaType: 'fseq' | 'audio' | 'media'; targetKind: 'node' | 'show'; target?: string },
  onProgress: (progress: UploadProgress) => void,
): Promise<SchemaAssetResponse> {
  return store.uploadAsset(file, fields, onProgress)
}

export function deleteAsset(id: string): Promise<void> {
  return store.deleteAsset(id)
}

export function assetContentUrl(id: string): string {
  return store.assetContentUrl(id)
}

export function getAssetContent(id: string): Promise<Blob> {
  return store.getAssetContent(id)
}

export function getAssetManifest(): Promise<SchemaAssetManifestResponse> {
  return store.getAssetManifest()
}

export function getNodeAssetManifest(nodeId: string): Promise<SchemaNodeAssetManifestResponse> {
  return store.getNodeAssetManifest(nodeId)
}

export function resyncNodeAssets(nodeId: string): Promise<ResyncNodeAssetsResult> {
  return store.resyncNodeAssets(nodeId)
}

export function listAudit(filter?: {
  order?: 'asc' | 'desc'
  since?: number
  before?: number
  limit?: number
}): Promise<SchemaAuditResponse> {
  return store.listAudit(filter)
}

// Track H seam H6: the resolved Cue catalog a node holds, and the
// operator's own deploy control. Same thin pass-through pattern.

export function getNodeCueCatalog(nodeId: string): Promise<SchemaCueCatalogResponse> {
  return store.getNodeCueCatalog(nodeId)
}

export function deployNodeCueCatalog(nodeId: string, override?: boolean): Promise<CueCatalogDeployResult> {
  return store.deployNodeCueCatalog(nodeId, override)
}

// Track F seam F2/F1: the night-session lifecycle controller and the
// night.session/night.session.active configuration kinds. Same thin
// pass-through pattern as every method above.

export function getCurrentNightSession(): Promise<NightSessionResponse> {
  return store.getCurrentNightSession()
}

export function getCurrentRuns(): Promise<CurrentRunsResponse> {
  return store.getCurrentRuns()
}

export function getNightSessionById(id: string): Promise<NightSessionResponse> {
  return store.getNightSessionById(id)
}

export function dispatchNightCommand(
  command: NightCommandName,
  idempotencyKey?: string,
  interlockOverrides?: readonly NightInterlockOverride[],
  skipEnterShowLead?: boolean,
  stopFppPlayback?: boolean,
  force?: boolean,
): Promise<NightCommandResponse> {
  return store.dispatchNightCommand(command, idempotencyKey, interlockOverrides, skipEnterShowLead, stopFppPlayback, force)
}

export function getNightSessionConfig(id: string): Promise<NightSessionConfigResponse> {
  return store.getNightSessionConfig(id)
}

export function putNightSessionConfig(
  id: string,
  payload: ConfigNightSessionWrite,
): Promise<NightSessionConfigResponse> {
  return store.putNightSessionConfig(id, payload)
}

export function getNightSessionConfigRevisions(id: string): Promise<ConfigRevisionsResponse> {
  return store.getNightSessionConfigRevisions(id)
}

export function deleteNightSessionConfig(id: string): Promise<void> {
  return store.deleteNightSessionConfig(id)
}

export function getNightSessionConfigRevision(id: string, revision: number): Promise<NightSessionConfigResponse> {
  return store.getNightSessionConfigRevision(id, revision)
}

export function getNightSessionActiveConfig(): Promise<NightSessionActiveConfigResponse> {
  return store.getNightSessionActiveConfig()
}

export function putNightSessionActiveConfig(
  payload: ConfigNightSessionActive,
): Promise<NightSessionActiveConfigResponse> {
  return store.putNightSessionActiveConfig(payload)
}

export function getNightSessionActiveConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getNightSessionActiveConfigRevisions()
}

// Dashboard video previews: thin pass-throughs, as above.
export function getPreviews(): Promise<PreviewsResponse> {
  return store.getPreviews()
}

export function postPreviewOffer(key: string, offerSdp: string, signal?: AbortSignal): Promise<string> {
  return store.postPreviewOffer(key, offerSdp, signal)
}

export function getPreviewSnapshot(key: string, signal?: AbortSignal): Promise<Blob> {
  return store.getPreviewSnapshot(key, signal)
}

export function getPreviewGatewayConfig(): Promise<PreviewGatewayConfigResponse> {
  return store.getPreviewGatewayConfig()
}

export function putPreviewGatewayConfig(request: ConfigPreviewGatewayPutRequest): Promise<PreviewGatewayConfigResponse> {
  return store.putPreviewGatewayConfig(request)
}

export function listIntegrationBrokers(): Promise<IntegrationBrokersListResponse> {
  return store.listIntegrationBrokers()
}

export function putIntegrationBroker(id: string, request: IntegrationBrokerPutRequest, ifMatchRevision: number | 'none'): Promise<IntegrationBrokerResponse> {
  return store.putIntegrationBroker(id, request, ifMatchRevision)
}

export function deleteIntegrationBroker(id: string): Promise<void> {
  return store.deleteIntegrationBroker(id)
}

export function getPreviewCamera(id: string): Promise<PreviewCameraConfigResponse> {
  return store.getPreviewCamera(id)
}

export function putPreviewCamera(id: string, request: ConfigPreviewCameraPutRequest): Promise<PreviewCameraConfigResponse> {
  return store.putPreviewCamera(id, request)
}

export function deletePreviewCamera(id: string): Promise<void> {
  return store.deletePreviewCamera(id)
}

export function getPreviewNDI(id: string): Promise<PreviewNDIConfigResponse> {
  return store.getPreviewNDI(id)
}

export function putPreviewNDI(id: string, request: ConfigPreviewNDIPutRequest): Promise<PreviewNDIConfigResponse> {
  return store.putPreviewNDI(id, request)
}

export function deletePreviewNDI(id: string): Promise<void> {
  return store.deletePreviewNDI(id)
}

export function getDashboardLayout(): Promise<DashboardLayoutConfigResponse> {
  return store.getDashboardLayout()
}

export function putDashboardLayout(payload: ConfigDashboardLayoutPutRequest, ifMatchRevision: number | 'none'): Promise<DashboardLayoutConfigResponse> {
  return store.putDashboardLayout(payload, ifMatchRevision)
}

export function getPreviewGatewayConfigRevisions(): Promise<ConfigRevisionsResponse> {
  return store.getPreviewGatewayConfigRevisions()
}
