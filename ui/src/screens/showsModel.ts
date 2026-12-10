import type {
  ActionBinding,
  Asset,
  AudioNodeSummary,
  ConfigObjectSummary,
  ConfigShowActionTarget,
  ConfigShowCue,
  ConfigShowMacroStep,
  ConfigShowPlaylist,
  FPPInstance,
  FPPPlaylistDefinitionMetadata,
  MacroRunSummary,
  Model,
  Node,
  ResolvedFrom,
  ShowCueConfigResponse,
  ShowSurfaceConfigResponse,
} from '../api'
import type { Tone } from '../kit'
import { EVIDENCE_ABSENCE, EVIDENCE_LABEL, EVIDENCE_TONE } from '../domain/evidence'
import { describeSurfaceOutput } from './renderOutputModel'
import { ageMs, formatClock, formatDuration, millisToTimecode } from '../domain/time'

/** The id of the show `currentRuns` reports as active, or null when unknown. */
export function activeShowId(model: Model): string | null {
  const activeShow = model.currentRuns?.activeShow
  if (activeShow === undefined || activeShow === null || !activeShow.configured) return null
  return activeShow.show
}

export type ShowRow = {
  id: string
  label: string
  revision: number
  updatedAt: string
  active: boolean
}

export function showRows(objects: readonly ConfigObjectSummary[], model: Model): ShowRow[] {
  const active = activeShowId(model)
  return objects.map((object) => ({
    id: object.id,
    label: object.label,
    revision: object.currentRevision,
    updatedAt: object.updatedAt,
    active: active !== null && active === object.id,
  }))
}

export function showSavedLabel(updatedAt: string): string {
  return formatClock(updatedAt) ?? 'an unrecorded time'
}

/**
 * What one show contains, per its own configured objects. A fetch that fails
 * leaves the whole bundle unfetched rather than substituting zero for one part.
 */
export type ShowContents = {
  playlists: ConfigObjectSummary[]
  cues: ConfigObjectSummary[]
  surfaces: ConfigObjectSummary[]
  actions: ConfigObjectSummary[]
  macros: ConfigObjectSummary[]
  assets: Asset[]
}

export type ShowContentsCounts = {
  playlists: number
  cues: number
  surfaces: number
  assets: number
  /** The workspace's Automation tab covers both action and macro objects. */
  automation: number
}

/** A show the lists returned nothing for holds nothing, which the lists did determine. */
export const EMPTY_CONTENTS: ShowContents = {
  playlists: [],
  cues: [],
  surfaces: [],
  actions: [],
  macros: [],
  assets: [],
}

export function contentsCounts(contents: ShowContents): ShowContentsCounts {
  return {
    playlists: contents.playlists.length,
    cues: contents.cues.length,
    surfaces: contents.surfaces.length,
    assets: contents.assets.length,
    automation: contents.actions.length + contents.macros.length,
  }
}

export function contentsSummary(counts: ShowContentsCounts): string {
  if (counts.playlists === 0 && counts.cues === 0 && counts.surfaces === 0 && counts.assets === 0) return 'Empty'
  return `${counts.playlists} ${counts.playlists === 1 ? 'playlist' : 'playlists'} · ${counts.cues} ${counts.cues === 1 ? 'cue' : 'cues'} · ${counts.surfaces} ${counts.surfaces === 1 ? 'surface' : 'surfaces'} · ${counts.assets} ${counts.assets === 1 ? 'asset' : 'assets'}`
}

/** A cue id resolved to the label its own config object carries, never invented. */
export function cueLabel(cues: readonly ConfigObjectSummary[], cueId: string): string {
  return cues.find((cue) => cue.id === cueId)?.label ?? cueId
}

export type PlaylistRow = {
  id: string
  label: string
  runner: ConfigShowPlaylist['runner']
  runnerLabel: string
  entriesBound: number
  detail: string
}

export function playlistRows(playlists: readonly { id: string; payload: ConfigShowPlaylist }[]): PlaylistRow[] {
  return playlists.map(({ id, payload }) => ({
    id,
    label: payload.name,
    runner: payload.runner,
    runnerLabel: payload.runner === 'fpp' ? 'FPP runner' : 'ShowMesh audio',
    entriesBound: payload.entries.length,
    detail:
      payload.runner === 'fpp'
        ? `FPP owns order and progression · ${payload.entries.length} ${payload.entries.length === 1 ? 'entry' : 'entries'} bound`
        : `ShowMesh owns order and progression · ${payload.entries.length} ${payload.entries.length === 1 ? 'entry' : 'entries'}${payload.showmeshAudio !== undefined && payload.showmeshAudio.repeat === 'all' ? ' · repeat all' : ''}`,
  }))
}

/** The FPP instance's own label for a binding's instanceUuid, or the raw uuid when it names nothing this coordinator has heard from. */
export function fppInstanceLabel(fpp: readonly FPPInstance[], instanceUuid: string): string {
  return fpp.find((instance) => instance.instanceUuid === instanceUuid)?.instanceId ?? instanceUuid
}

export function fppInstanceRoute(fpp: readonly FPPInstance[], instanceUuid: string): string | null {
  const instance = fpp.find((i) => i.instanceUuid === instanceUuid)
  return instance === undefined ? null : `/monitor/fleet/fpp/${instance.instanceId}`
}

export type CueOutputKind = 'render' | 'audio' | 'ltc' | 'announcement'

export const CUE_OUTPUT_CHIP: Record<CueOutputKind, string> = {
  render: 'RND',
  audio: 'AUD',
  ltc: 'LTC',
  announcement: 'ANN',
}

export function cueOutputKinds(outputs: ConfigShowCue['outputs']): CueOutputKind[] {
  const kinds: CueOutputKind[] = []
  if (outputs.render !== undefined) kinds.push('render')
  if (outputs.audio !== undefined) kinds.push('audio')
  if (outputs.ltc !== undefined) kinds.push('ltc')
  if (outputs.announcement !== undefined) kinds.push('announcement')
  return kinds
}

export function describeAnnouncementPolicy(announcement: NonNullable<ConfigShowCue['outputs']['announcement']>): string {
  if (announcement.policy === 'duck') {
    return announcement.duckGainDb === undefined ? 'Duck' : `Duck to ${announcement.duckGainDb} dB`
  }
  if (announcement.policy === 'mix') return 'Mix'
  return 'Interrupt'
}

export type CueGroup = 'announcement' | 'playlist' | 'unreachable'

export type CueRow = {
  id: string
  label: string
  revision: number
  updatedAt: string
  kinds: CueOutputKind[]
  group: CueGroup
  usedByPlaylists: string[]
  announcementPolicy: string | null
  /** This cue's audio asset (audio or announcement output) is not among the show's current assets. */
  assetMissing: boolean
  /** Show action ids this cue fires on activation, in firing order. */
  actions: string[]
}

/** True when a cue's audio output names a sequence not among this show's current assets. Announcement cues always carry an audio output (ADR-043), so this covers both. */
export function cueAssetMissing(outputs: ConfigShowCue['outputs'], assets: readonly Asset[]): boolean {
  if (outputs.audio === undefined) return false
  return !assets.some((asset) => asset.current && asset.sequence === outputs.audio?.asset)
}

/**
 * A cue with an announcement output is directly activatable and is grouped
 * there regardless of playlist membership (ADR-043: announcements are not
 * playlist entries). Everything else is grouped by whether any playlist in
 * this show binds it to an entry.
 */
export function cueRows(
  cues: readonly ShowCueConfigResponse[],
  playlists: readonly { payload: ConfigShowPlaylist }[],
  assets: readonly Asset[] = [],
): CueRow[] {
  const usedBy = new Map<string, string[]>()
  for (const playlist of playlists) {
    for (const entry of playlist.payload.entries) {
      const names = usedBy.get(entry.cue) ?? []
      if (!names.includes(playlist.payload.name)) names.push(playlist.payload.name)
      usedBy.set(entry.cue, names)
    }
  }

  return cues.map((cue) => {
    const kinds = cueOutputKinds(cue.payload.outputs)
    const names = usedBy.get(cue.id) ?? []
    const group: CueGroup = cue.payload.outputs.announcement !== undefined ? 'announcement' : names.length > 0 ? 'playlist' : 'unreachable'
    return {
      id: cue.id,
      label: cue.payload.name,
      revision: cue.revision,
      updatedAt: cue.updatedAt,
      kinds,
      group,
      usedByPlaylists: names,
      announcementPolicy: cue.payload.outputs.announcement !== undefined ? describeAnnouncementPolicy(cue.payload.outputs.announcement) : null,
      assetMissing: cueAssetMissing(cue.payload.outputs, assets),
      actions: cue.payload.outputs.actions ?? [],
    }
  })
}

// ---------------------------------------------------------------------
// Cue activation summary ("On activation this cue will...")
// ---------------------------------------------------------------------

export type CueActivationDraft = {
  render: { sequence: string } | null
  audio: { asset: string; startOffsetMillis: number; targets: string[] } | null
  ltc: { startOffsetMillis: number; target: string } | null
  announcement: { policy: 'duck' | 'mix' | 'interrupt'; duckGainDb: number; fadeMillis: number; targets: string[] } | null
  /** Labels of the show actions the cue fires, in firing order. */
  actions?: readonly string[]
  /** The installation's LTC frame rate, for formatting audio/ltc start offsets as timecode. Null when it has not been read. */
  ltcFps: number | null
}

export function joinFacts(parts: readonly string[]): string {
  if (parts.length === 0) return ''
  if (parts.length === 1) return parts[0] ?? ''
  if (parts.length === 2) return `${parts[0]} and ${parts[1]}`
  return `${parts.slice(0, -1).join(', ')}, and ${parts[parts.length - 1]}`
}

/**
 * States only facts the form itself holds: no output picked yet, an
 * unnamed sequence, an unselected asset and an unset target all say so
 * literally rather than being silently skipped.
 */
export function cueActivationSummary(draft: CueActivationDraft): string {
  const actions = draft.actions ?? []
  if (draft.render === null && draft.audio === null && draft.ltc === null && draft.announcement === null && actions.length === 0) {
    return 'Pick at least one output to see what this cue will do.'
  }

  const parts: string[] = []
  if (actions.length > 0) parts.push(`fire ${actions.join(', then ')}`)

  if (draft.render !== null) {
    parts.push(draft.render.sequence.trim() === '' ? 'render an unnamed sequence' : `render sequence ${draft.render.sequence.trim()}`)
  }

  if (draft.audio !== null) {
    const asset = draft.audio.asset.trim() === '' ? 'an unselected asset' : draft.audio.asset
    const offset = draft.audio.startOffsetMillis > 0 ? ` at ${millisToTimecode(draft.audio.startOffsetMillis, draft.ltcFps)}` : ''
    const target = draft.audio.targets.length > 0 ? ` on ${draft.audio.targets.join(', ')}` : ''
    parts.push(`play ${asset}${offset}${target}`)
  }

  if (draft.ltc !== null) {
    const target = draft.ltc.target !== '' ? ` on ${draft.ltc.target}` : ''
    parts.push(`emit LTC from ${millisToTimecode(draft.ltc.startOffsetMillis, draft.ltcFps)}${target}`)
  }

  if (draft.announcement !== null) {
    const target = draft.announcement.targets.length > 0 ? ` on ${draft.announcement.targets.join(', ')}` : ''
    if (draft.announcement.policy === 'duck') {
      parts.push(`duck the background bed to ${draft.announcement.duckGainDb} dB over ${draft.announcement.fadeMillis} ms${target}`)
    } else if (draft.announcement.policy === 'mix') {
      parts.push(`mix into the background bed over ${draft.announcement.fadeMillis} ms${target}`)
    } else {
      parts.push(`interrupt the background bed${target}`)
    }
  }

  if (draft.render === null) parts.push('leave FPP untouched')

  return `On activation this cue will ${joinFacts(parts)}.`
}

/** Slug rule for a client-derived config object id: lowercase, hyphenated, ascii. */
export function slugify(name: string): string {
  return name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
}

/** One pickable audio track. target is '' for a track (plays on the bed's nodes) and a node id only for an item pinned to that node's own upload. */
export type AudioAssetOption = { id: string; sequence: string; target: string }

/** Every current audio track in `assets`, one per sequence and whatever it was uploaded for, followed by each node's own upload so a pinned item still resolves. Shared by the night session's background-audio editor and Shows/Media Playlists. */
export function audioAssetOptions(assets: readonly { id: string; current: boolean; mediaType: string; targetKind: string; sequence: string; target: string }[]): AudioAssetOption[] {
  const audio = assets.filter((asset) => asset.current && asset.mediaType === 'audio')
  const sequences = Array.from(new Set(audio.map((asset) => asset.sequence))).sort((a, b) => a.localeCompare(b))
  return [
    ...sequences.map((sequence) => ({ id: `track:${sequence}`, sequence, target: '' })),
    ...audio.filter((asset) => asset.targetKind === 'node').map((asset) => ({ id: asset.id, sequence: asset.sequence, target: asset.target })),
  ]
}

/** Whether a stored item's (sequence, target) still names a current audio upload. An unset sequence is not dead. */
export function audioItemResolves(options: readonly AudioAssetOption[], sequence: string, target: string): boolean {
  return sequence === '' || options.some((option) => option.sequence === sequence && option.target === target)
}

export type AssetIdentityKey = string

/** The identity ADR-028 defines: (show, sequence, targetKind, target). Never the runtime filename. */
export function assetIdentityKey(asset: Pick<Asset, 'show' | 'sequence' | 'targetKind' | 'target'>): AssetIdentityKey {
  return `${asset.show}\u0000${asset.sequence}\u0000${asset.targetKind}\u0000${asset.target}`
}

/** Every asset row (current and superseded) sharing one identity, newest first. */
export function assetHistory(assets: readonly Asset[], identity: AssetIdentityKey): Asset[] {
  return assets.filter((a) => assetIdentityKey(a) === identity).sort((a, b) => b.createdAt.localeCompare(a.createdAt))
}

export function targetLabel(asset: Pick<Asset, 'targetKind' | 'target'>): string {
  return asset.targetKind === 'show' ? 'Show-wide' : asset.target
}

/** The newest time the coordinator received any definition of this FPP playlist, or null when it holds none. */
export function latestDefinitionReceivedMs(definitions: readonly FPPPlaylistDefinitionMetadata[], instanceUuid: string, playlistName: string): number | null {
  const times = definitions
    .filter((d) => d.instanceUuid === instanceUuid && d.playlistName === playlistName)
    .map((d) => Date.parse(d.receivedAt))
    .filter((ms) => !Number.isNaN(ms))
  return times.length === 0 ? null : Math.max(...times)
}

// ---------------------------------------------------------------------
// Presentation (show.surface)
// ---------------------------------------------------------------------

/** width * height * channels-per-pixel must equal channelRange.channelCount exactly (PUT /config/show.surface/{id}). */
export function channelsPerPixel(pixelFormat: 'rgb' | 'rgbw'): number {
  return pixelFormat === 'rgbw' ? 4 : 3
}

/** Render capability ids (pkg/capability/id.go) a node needs to be a plausible surface target. */
const RENDER_CAPABILITIES = new Set(['matrix.render', 'display.hdmi', 'transport.ndi.send'])

export function renderCapableNodes(nodes: readonly Node[]): Node[] {
  return nodes.filter((node) => node.capabilities.some((capability) => RENDER_CAPABILITIES.has(capability.id)))
}

export type SurfaceRenderStatus = {
  tone: Tone
  label: string
  detail: string | null
  /** `true` only when nothing has ever reported rendering this surface at all - distinct from a report that is stale or failing. */
  unclaimed: boolean
  /** The cue catalog deploy restores this surface: nothing claims it, or the node reports it failed or stopped. */
  needsRedeploy: boolean
}

/**
 * A surface's own render evidence, read from its assigned node's `render`
 * observations (never a per-surface fetch - the node already carries this in
 * the live model). No matching observation is a real, distinct state from a
 * stale or failed one: nothing has ever claimed to be rendering this surface.
 */
export function surfaceRenderStatus(nodes: readonly Node[], nodeId: string, surfaceId: string, nowIso: string | null): SurfaceRenderStatus {
  const node = nodes.find((n) => n.nodeId === nodeId)
  if (node === undefined) {
    return { tone: 'unknown', label: 'Node not seen', detail: 'The assigned node has not connected to this coordinator.', unclaimed: true, needsRedeploy: true }
  }
  const entries = node.render.filter((entry) => entry.resource.kind === 'surface' && entry.resource.id === surfaceId)
  const stateEntry = entries.find((entry) => entry.signal === 'surface.pipeline.state')
  if (stateEntry === undefined) {
    return {
      tone: 'unknown',
      label: 'Not claimed',
      detail: `${node.label ?? node.nodeId} has never reported rendering this surface.`,
      unclaimed: true,
      needsRedeploy: true,
    }
  }
  const tone = EVIDENCE_TONE[stateEntry.state]
  const age = ageMs(stateEntry.observedAt, nowIso)
  const ageLabel = age === null ? null : `${formatDuration(age)} ago`
  if (stateEntry.state === 'current') {
    const output = describeSurfaceOutput(entries)
    const unassigned = stateEntry.value === 'failed' || stateEntry.value === 'stopped'
    return { tone: output.tone, label: output.label, detail: output.detail ?? ageLabel, unclaimed: false, needsRedeploy: unassigned }
  }
  return {
    tone,
    label: `${EVIDENCE_LABEL[stateEntry.state]}${ageLabel === null ? '' : ` · ${ageLabel}`}`,
    detail: stateEntry.reason ?? (EVIDENCE_ABSENCE[stateEntry.state] === 'unobserved' ? 'Never reported.' : null),
    unclaimed: false,
    needsRedeploy: false,
  }
}

export type ChannelSpan = { id: string; label: string; start: number; end: number }

/**
 * Spans sorted by start, plus the id of every span that overlaps another span on the same node.
 * The coordinator refuses such an overlap on the same node and show at save time; this only flags it for display.
 */
export function channelSpans(surfaces: readonly { id: string; label: string; node: string; startChannel: number; channelCount: number }[]): {
  spans: ChannelSpan[]
  overlapping: Set<string>
} {
  const spans = surfaces
    .map((s) => ({ id: s.id, label: s.label, start: s.startChannel, end: s.startChannel + s.channelCount - 1 }))
    .sort((a, b) => a.start - b.start)
  const byNode = new Map<string, ChannelSpan[]>()
  surfaces.forEach((s) => {
    const span = { id: s.id, label: s.label, start: s.startChannel, end: s.startChannel + s.channelCount - 1 }
    byNode.set(s.node, [...(byNode.get(s.node) ?? []), span])
  })
  const overlapping = new Set<string>()
  for (const group of byNode.values()) {
    for (let i = 0; i < group.length; i += 1) {
      for (let j = i + 1; j < group.length; j += 1) {
        const a = group[i]
        const b = group[j]
        if (a !== undefined && b !== undefined && a.start <= b.end && b.start <= a.end) {
          overlapping.add(a.id)
          overlapping.add(b.id)
        }
      }
    }
  }
  return { spans, overlapping }
}

// ---------------------------------------------------------------------
// Automation (show.action, show.macro)
// ---------------------------------------------------------------------

export function bindingsByAction(bindings: readonly ActionBinding[]): Map<string, ActionBinding> {
  return new Map(bindings.map((binding) => [binding.actionId, binding]))
}

export function bindingTone(state: ActionBinding['state'] | undefined): Tone {
  if (state === 'ok') return 'good'
  if (state === 'broken') return 'bad'
  return 'unknown'
}

export function bindingLabel(state: ActionBinding['state'] | undefined): string {
  if (state === undefined) return 'Not checked'
  return state
}

const INTEGRATION_LABEL: Record<ConfigShowActionTarget['integration'], string> = {
  fpp: 'FPP',
  mqtt: 'MQTT',
  resolume: 'Resolume',
  audio: 'Audio',
}

export function actionIntegrationLabel(integration: ConfigShowActionTarget['integration']): string {
  return INTEGRATION_LABEL[integration]
}

/** A one-line summary of what an action's target names, in the mock's own vocabulary. */
export function actionTargetSummary(target: ConfigShowActionTarget): string {
  switch (target.integration) {
    case 'fpp':
      return [target.primitive, target.instanceId].filter((v) => v !== undefined && v !== '').join(' · ') || 'fpp primitive not set'
    case 'mqtt':
      if (target.publish !== undefined) {
        return `${target.publish.topic} · qos ${target.publish.qos}${target.publish.retain ? ' · retained' : ''}`
      }
      return target.broker !== undefined ? `broker ${target.broker}` : 'mqtt target not set'
    case 'resolume':
      return target.action ?? 'resolume action not set'
    case 'audio':
      return [target.audioAction, target.audioNodeId].filter((v) => v !== undefined && v !== '').join(' · ') || 'audio target not set'
  }
}

/** The macros (by label) whose steps reference this action, in this show. */
export function macrosUsingAction(macros: readonly { payload: { label: string; steps: readonly ConfigShowMacroStep[] } }[], actionId: string): string[] {
  return macros.filter((macro) => macro.payload.steps.some((step) => step.action === actionId)).map((macro) => macro.payload.label)
}

export type MacroBindingSummary = { ok: number; broken: number; unknown: number; total: number }

export function macroBindingSummary(steps: readonly ConfigShowMacroStep[], bindings: ReadonlyMap<string, ActionBinding>): MacroBindingSummary {
  const summary: MacroBindingSummary = { ok: 0, broken: 0, unknown: 0, total: steps.length }
  for (const step of steps) {
    const state = bindings.get(step.action)?.state
    if (state === 'ok') summary.ok += 1
    else if (state === 'broken') summary.broken += 1
    else summary.unknown += 1
  }
  return summary
}

/** The most recently created run for a macro, from the live model's bounded run window - never a per-macro fetch. */
export function lastRunForMacro(macroRuns: readonly MacroRunSummary[], macroId: string): MacroRunSummary | null {
  return macroRuns
    .filter((run) => run.macroObjectId === macroId)
    .reduce<MacroRunSummary | null>((latest, run) => (latest === null || run.createdAt > latest.createdAt ? run : latest), null)
}

/** One macro's own label plus the 1-based step numbers that reference an action, for an action-edit pane's "Used by" line. */
export type MacroUsage = { label: string; stepNumbers: number[] }

export function macroUsagesForAction(macros: readonly { payload: { label: string; steps: readonly ConfigShowMacroStep[] } }[], actionId: string): MacroUsage[] {
  const usages: MacroUsage[] = []
  for (const macro of macros) {
    const stepNumbers = macro.payload.steps.reduce<number[]>((acc, step, index) => {
      if (step.action === actionId) acc.push(index + 1)
      return acc
    }, [])
    if (stepNumbers.length > 0) usages.push({ label: macro.payload.label, stepNumbers })
  }
  return usages
}

/** The coordinator refuses a safetyClass that disagrees with the target's own registered class, so three of the four integrations derive it; mqtt registers none and stays a live choice. */
export type SafetyClass = 'none' | 'blackout' | 'stop' | 'powerOff'

/** FPPCommandDecision11ClassForAction (internal/coordinator/api/fppcommand_dispatch.go): only stopPlaylist and stopPlaylistGracefully are "stop", every other fpp primitive is "none". */
const FPP_STOP_PRIMITIVES = new Set(['stopPlaylist', 'stopPlaylistGracefully'])

export function fppDerivedSafetyClass(primitive: string): SafetyClass {
  return FPP_STOP_PRIMITIVES.has(primitive) ? 'stop' : 'none'
}

/** resolumeActionDeclaredSafetyClass (internal/coordinator/config/showaction.go): blackout and clearLayer are "blackout", the other five resolume actions are "none". */
const RESOLUME_BLACKOUT_ACTIONS = new Set(['blackout', 'clearLayer'])

export function resolumeDerivedSafetyClass(action: string): SafetyClass {
  return RESOLUME_BLACKOUT_ACTIONS.has(action) ? 'blackout' : 'none'
}

/** audioActionDeclaredSafetyClass (internal/coordinator/config/showaction.go): session.stop and session.clear are "stop", output.mute is "blackout", every other audio action is "none". */
const AUDIO_STOP_ACTIONS = new Set(['audio.session.stop', 'audio.session.clear'])

export function audioDerivedSafetyClass(audioAction: string): SafetyClass {
  if (AUDIO_STOP_ACTIONS.has(audioAction)) return 'stop'
  if (audioAction === 'audio.output.mute') return 'blackout'
  return 'none'
}

/** A content hash, shortened the one way every screen shows it. */
export function hashLabel(contentHash: string): string {
  const hex = contentHash.startsWith('sha256:') ? contentHash.slice('sha256:'.length) : contentHash
  if (hex.length <= 8) return hex
  return `${hex.slice(0, 4)}…${hex.slice(-2)}`
}

/**
 * An audio asset's rendition state (Asset.rendition), in the one line
 * every screen shows it: the fixed format and playable duration once
 * ready, or a fact stating why not yet - never a raw status string.
 */
export function renditionSummary(rendition: Asset['rendition']): string {
  if (!rendition) return 'Not built yet. Nodes still play the original file.'
  switch (rendition.status) {
    case 'ready':
      return `${rendition.format ?? 'wav48k16s'}, ${formatDuration(rendition.durationMillis ?? 0)}`
    case 'rendering':
      return 'Building now. Nodes still play the original file.'
    case 'failed':
      return `Could not be built: ${rendition.failureReason ?? 'unknown reason'}. Nodes still play the original file.`
    default:
      return rendition.status
  }
}

/** A reported byte count, shown the one way every screen shows it. Derived, never rounded away: the exact figure stays in the title. */
export function formatBytes(bytes: number): string {
  if (bytes < 1000) return `${bytes} B`
  const units = ['kB', 'MB', 'GB', 'TB']
  let value = bytes / 1000
  let unit = 0
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000
    unit += 1
  }
  return `${value.toFixed(1)} ${units[unit]}`
}

// ---------------------------------------------------------------------
// ADR-049 decision 10: the show names its audio nodes once, and a cue
// audio/announcement output, the night bed, and a show.action audio
// target each inherit that list unless they carry their own explicit one
// or exclude a node from it.
// ---------------------------------------------------------------------

/**
 * ADR-045/ADR-049 decision 1's original default target: the installation's
 * program+ltc node (the one node whose ltcChannel is reported), or its sole
 * audio.node when none holds that role. Null when neither can be determined.
 */
export function installationDefaultAudioNode(nodes: readonly AudioNodeSummary[]): string | null {
  const ltcNode = nodes.find((node) => node.ltcChannel !== undefined)
  if (ltcNode !== undefined) return ltcNode.id
  return nodes.length === 1 ? (nodes[0]?.id ?? null) : null
}

export type ResolvedAudioNodes = { nodes: string[]; from: ResolvedFrom }

/** ADR-049 decision 10's resolution order: this object's own explicit list, else the show's audioNodes minus this object's own excludeNodes, else the installation default. */
export function resolveAudioNodes(params: {
  explicitList: readonly string[]
  showAudioNodes: readonly string[]
  excludeNodes: readonly string[]
  defaultNodeId: string | null
}): ResolvedAudioNodes {
  if (params.explicitList.length > 0) return { nodes: [...params.explicitList], from: 'explicit' }
  if (params.showAudioNodes.length > 0) {
    const excluded = new Set(params.excludeNodes)
    return { nodes: params.showAudioNodes.filter((id) => !excluded.has(id)), from: 'show' }
  }
  return { nodes: params.defaultNodeId === null ? [] : [params.defaultNodeId], from: 'default' }
}

/** Nodes that play a cue as show audio because they are not announcement nodes. Empty when the cue has no announcement. */
export function nodesWithoutAnnouncement(params: { hasAnnouncement: boolean; audioNodes: readonly string[]; announcementNodes: readonly string[] }): string[] {
  if (!params.hasAnnouncement) return []
  const announced = new Set(params.announcementNodes)
  return params.audioNodes.filter((id) => !announced.has(id))
}

/** "a", "a and b", "a, b and c". */
export function joinNames(names: readonly string[]): string {
  if (names.length <= 1) return names.join('')
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

/** The two sentences shown for audio-only nodes: what they will do, then what to change. */
export function audioOnlyNodesWarning(nodeNames: readonly string[]): { headline: string; explanation: string } {
  const plural = nodeNames.length > 1
  const names = joinNames(nodeNames)
  return {
    headline: `${names} will play this as show audio and stop${plural ? '' : 's'} the audio already playing.`,
    explanation: `Add ${plural ? 'them' : names} to the announcement nodes to play it over that audio.`,
  }
}

/** The resolved-nodes line every audio-bearing shape shows: which nodes, and where the list came from. `ownLabel` names the object, e.g. "this cue". */
export function resolvedNodesFact(resolved: ResolvedAudioNodes, ownLabel: string): string {
  const source = resolved.from === 'explicit' ? `${ownLabel}'s own list` : resolved.from === 'show' ? 'from the show' : 'installation default'
  return resolved.nodes.length === 0 ? `Plays on no node (${source}).` : `Plays on ${resolved.nodes.join(', ')} (${source}).`
}

/** Mirrors the coordinator's excludeNodes refusals (ADR-049 decision 10): an excluded id not in the show's own list, and excluding every node in it. */
export function excludeNodesError(showAudioNodes: readonly string[], excludeNodes: readonly string[]): string | null {
  if (excludeNodes.length === 0) return null
  const showSet = new Set(showAudioNodes)
  const unknown = excludeNodes.filter((id) => !showSet.has(id))
  if (unknown.length > 0) {
    return `${joinFacts(unknown)} ${unknown.length === 1 ? 'is not' : 'are not'} in the show's audio nodes.`
  }
  if (showAudioNodes.length > 0 && showAudioNodes.every((id) => excludeNodes.includes(id))) {
    return 'Excluding every node in the show list leaves nothing to play on.'
  }
  return null
}

/** Mirrors the coordinator's refusal of excludeNodes alongside an explicit node list on the same object (ADR-049 decision 10). */
export function explicitListExcludeConflictError(explicitList: readonly string[], excludeNodes: readonly string[]): string | null {
  if (explicitList.length > 0 && excludeNodes.length > 0) {
    return 'Exclude has no effect with an audio node list. Clear one of them.'
  }
  return null
}

/** Every node the coordinator deploys a show's catalog to, in first-seen order: surfaces, each cue's resolved audio and announcement nodes, and LTC targets. */
export function showDeclaredNodes(params: {
  surfaces: readonly ShowSurfaceConfigResponse[]
  showAudioNodes: readonly string[]
  cues: readonly ShowCueConfigResponse[]
  defaultNodeId: string | null
}): string[] {
  const resolve = (output: { targets?: string[]; excludeNodes?: string[] } | undefined) =>
    output === undefined
      ? []
      : resolveAudioNodes({ explicitList: output.targets ?? [], showAudioNodes: params.showAudioNodes, excludeNodes: output.excludeNodes ?? [], defaultNodeId: params.defaultNodeId }).nodes
  const nodes = [
    ...params.surfaces.map((s) => s.payload.node),
    ...params.showAudioNodes,
    ...params.cues.flatMap((c) => [...resolve(c.payload.outputs.audio), ...resolve(c.payload.outputs.announcement), c.payload.outputs.ltc?.target ?? '']),
  ]
  return [...new Set(nodes.filter((n) => n !== ''))]
}

/** The status word for a ready playlist: warnings are counted, never hidden under a plain Ready. */
export function readyLabel(warnings: number): string {
  if (warnings === 0) return 'Ready'
  return warnings === 1 ? 'Ready, 1 warning' : `Ready, ${warnings} warnings`
}

/** Ready with warnings is amber, so a green tick always means nothing to read. */
export function readinessTone(ready: boolean, warnings: number): 'good' | 'warn' | 'bad' {
  if (!ready) return 'bad'
  return warnings > 0 ? 'warn' : 'good'
}
