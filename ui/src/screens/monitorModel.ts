import type { AuditEntry, Capability, CompanionFacts, CompanionStatus, Evidence, EvidenceState, Event, FallbackProgramListEntry, FallbackProgramResponse, FPPInstance, Model, Node } from '../api'
import type { Connection, Tone } from '../kit'
import { countSignals, countStates, displayValue, EVIDENCE_LABEL, EVIDENCE_TONE, signalGroups, signalTally } from '../domain/evidence'
import {
  audioSettingSubstitution,
  audioSettingSubstitutionSentence,
  isSubstitutedState,
  SUBSTITUTION_DETAIL_SIGNALS,
} from '../domain/audioSettingsSubstitution'
import { unusedSessionIds } from './nodePlaybackModel'
import { ageMs, effectiveServerTimeIso, formatClock, formatDuration, parseIsoMs } from '../domain/time'
import { routeName } from './audioRouteModel'
import { describeApiError } from '../domain/session'

/** Connection state, in the terms Monitor's own pill labels use. */
export function monitorConnection(model: Model): Connection {
  return model.connection.kind === 'live'
    ? 'live'
    : model.connection.kind === 'reconnecting'
      ? 'degraded'
      : model.connection.kind === 'connecting'
        ? 'unknown'
        : 'lost'
}

export type FleetKind = 'all' | 'node' | 'fpp' | 'resolume' | 'companion'

export type FleetRow = {
  key: string
  kind: Exclude<FleetKind, 'all'>
  kindLabel: string
  name: string
  detail: string
  tone: Tone
  health: string
  healthNote: string | null
  lastReport: string
  to: string
}

const NODE_TONE: Record<string, Tone> = { online: 'good', offline: 'bad', unknown: 'unknown' }
const HEALTH_TONE: Record<string, Tone> = {
  healthy: 'good',
  degraded: 'warn',
  failed: 'bad',
  unknown: 'unknown',
  suppressed: 'pending',
}

function nodeDetail(node: Node): string {
  const parts: string[] = []
  const surfaces = new Set(node.render.filter((entry) => entry.resource.kind === 'surface').map((entry) => entry.resource.id))
  if (surfaces.size > 0) parts.push(`render · ${surfaces.size} ${surfaces.size === 1 ? 'surface' : 'surfaces'}`)
  if (node.audio.length > 0) parts.push('audio')
  const capabilities = node.capabilities.map((capability) => capability.id)
  if (parts.length === 0 && capabilities.length > 0) parts.push(capabilities.join(' · '))
  return parts.length === 0 ? 'no capability advertised' : parts.join(' · ')
}

function lastReport(iso: string | null, nowIso: string | null): string {
  const age = ageMs(iso, nowIso)
  if (age === null) return 'never'
  return `${formatDuration(age)} ago`
}

export type PluginNote = { problem: boolean; text: string }

/** What the ShowMesh plugin on one FPP is doing, in operator words. */
export function pluginNote(instance: FPPInstance, nowIso: string | null): PluginNote {
  const { state, lastReportedAt } = instance.plugin
  const name = instance.instanceId
  const age = ageMs(lastReportedAt, nowIso)
  switch (state) {
    case 'not_paired':
      return { problem: true, text: `The ShowMesh plugin on ${name} is not paired with this coordinator. Pair it from the plugin's page in FPP.` }
    case 'not_reported':
      return { problem: true, text: `The ShowMesh plugin on ${name} has not reported since it was paired. Check the coordinator address on the plugin's page in FPP.` }
    case 'stopped': {
      const minutes = age === null ? null : Math.max(1, Math.round(age / 60_000))
      const when = minutes === null ? 'a while ago' : `${minutes} ${minutes === 1 ? 'minute' : 'minutes'} ago`
      return { problem: true, text: `The ShowMesh plugin on ${name} last reported ${when}. Check that FPP is running and the plugin is enabled.` }
    }
    default:
      return { problem: false, text: age === null ? 'The plugin has reported.' : `The plugin last reported ${formatDuration(age)} ago.` }
  }
}

/**
 * One table instead of three lists. Kind is a column, because the question an
 * operator asks is about the installation, not about a resource type.
 */
export function fleetRows(model: Model, nowIso: string | null, nowMs: number = Date.now(), openedAtMs = 0): FleetRow[] {
  const rows: FleetRow[] = []

  for (const instance of model.fpp) {
    const plugin = pluginNote(instance, nowIso)
    const tone: Tone = HEALTH_TONE[instance.health] ?? 'unknown'
    rows.push({
      key: `fpp:${instance.instanceId}`,
      kind: 'fpp',
      kindLabel: 'FPP',
      name: instance.instanceId,
      detail: instance.instanceUuidChange === null ? instance.endpoint : `${instance.endpoint} · bindings held`,
      tone: plugin.problem && tone === 'good' ? 'warn' : tone,
      health: plugin.problem && tone === 'good' ? 'degraded' : instance.health,
      healthNote: plugin.problem ? plugin.text : `As FPP reports. ${plugin.text}`,
      lastReport: lastReport(instance.lastPollAt, nowIso),
      to: `/monitor/fleet/fpp/${instance.instanceId}`,
    })
  }

  for (const node of model.nodes) {
    const heard = node.evidence.heartbeat.observedAt ?? node.evidence.hello.observedAt
    rows.push({
      key: `node:${node.nodeId}`,
      kind: 'node',
      kindLabel: 'Node',
      name: node.label ?? node.nodeId,
      detail: nodeDetail(node),
      tone: NODE_TONE[node.controlPlane.state] ?? 'unknown',
      health: node.controlPlane.state,
      healthNote: node.controlPlane.reason,
      lastReport: lastReport(heard, nowIso),
      to: `/monitor/fleet/node/${node.nodeId}`,
    })
  }

  for (const instance of model.resolume) {
    rows.push({
      key: `resolume:${instance.instanceId}`,
      kind: 'resolume',
      kindLabel: 'Resolume',
      name: instance.instanceId,
      detail: instance.composition?.name ?? 'no composition stored',
      tone: HEALTH_TONE[instance.health] ?? 'unknown',
      health: instance.health,
      healthNote: 'as Arena reports',
      lastReport: lastReport(
        instance.observations.reduce<string | null>(
          (latest, entry) => (entry.observedAt !== null && (latest === null || entry.observedAt > latest) ? entry.observedAt : latest),
          null,
        ),
        nowIso,
      ),
      to: `/settings/resolume/${instance.instanceId}`,
    })
  }

  for (const view of companionViews(model, nowMs, openedAtMs)) {
    rows.push({
      key: view.key,
      kind: 'companion',
      kindLabel: 'Companion',
      name: view.companion.name,
      detail: view.facts === null ? 'no values held' : view.facts.version === '' ? 'version not sent' : `version ${view.facts.version}`,
      tone: view.tone,
      health: view.health,
      healthNote: view.note,
      lastReport: view.lastReport,
      to: `/monitor/fleet?resource=${encodeURIComponent(view.key)}`,
    })
  }

  return rows
}

export type CompanionView = {
  key: string
  companion: CompanionStatus
  /** `unread` means the latest read failed or the coordinator is unreachable. */
  state: 'reporting' | 'not_reporting' | 'unread' | 'reading'
  /** The latest facts. Old unless `state` is `reporting`. */
  facts: CompanionFacts | null
  tone: Tone
  health: string
  /** The one sentence about reporting. */
  message: string
  /** The row's second line. */
  note: string
  lastReport: string
  rate: { warn: boolean; message: string }
}

const COMPANION_UNREAD = 'Companion status could not be read. These are the last values read.'
const COMPANION_UNREAD_EMPTY = 'Companion status could not be read. No values from it are held.'
const COMPANION_SILENT =
  'This companion is not reporting. Check that ShowMesh Companion is running on that computer and can reach the coordinator.'
const COMPANION_RATE_SILENT = 'The timecode rates cannot be compared because this companion is not reporting.'

/** Whether the companion list can be shown as current, and why not. */
export type CompanionRead = { kind: 'current' } | { kind: 'reading' } | { kind: 'failed'; reason: string }

export function companionRead(model: Model, nowMs: number, openedAtMs = 0): CompanionRead {
  if (model.companionStatusFailure !== null) return { kind: 'failed', reason: describeApiError(model.companionStatusFailure.error) }
  const list = model.companionStatus
  if (list === null) return { kind: 'reading' }
  if (model.connection.kind !== 'live') return { kind: 'failed', reason: 'The coordinator is not connected.' }
  // Two missed reads. Any older and a healthy companion could age past the limit and be blamed for it.
  const tooOld = list.reportIntervalSeconds * 2000
  const askedAt = model.companionStatusAskedAt ?? nowMs
  if (nowMs - askedAt < tooOld) return { kind: 'current' }
  // A list held from before the screen opened gets the same allowance for its first read.
  if (askedAt < openedAtMs && nowMs - openedAtMs < tooOld) return { kind: 'reading' }
  return { kind: 'failed', reason: 'The coordinator has not answered recently.' }
}

/** Ages count on the coordinator's clock, and a companion goes silent with no new answer. */
export function companionViews(model: Model, nowMs: number, openedAtMs = 0): CompanionView[] {
  const list = model.companionStatus
  if (list === null) return []
  const nowIso = effectiveServerTimeIso(list.serverTime, model.companionStatusAskedAt, nowMs)
  const read = companionRead(model, nowMs, openedAtMs).kind
  return list.companions.map((companion) => {
    const age = ageMs(companion.lastReportAt, nowIso)
    const silent = !companion.reporting || (age !== null && age >= list.notReportingAfterSeconds * 1000)
    const state = read === 'reading' ? 'reading' : read === 'failed' ? 'unread' : silent ? 'not_reporting' : 'reporting'
    const facts = companion.current ?? companion.lastKnown
    // A report dated after the coordinator's own time means its clock stepped back.
    const lastReport = age === null ? 'unrecorded' : age < -1000 ? 'age unknown' : `${formatDuration(Math.max(0, age))} ago`
    const rate =
      state === 'reporting'
        ? { warn: companion.rateComparison.result === 'mismatch', message: companion.rateComparison.message }
        : { warn: false, message: state === 'not_reporting' ? COMPANION_RATE_SILENT : 'The timecode rates cannot be compared right now.' }
    const base = { key: `companion:${companion.principalId}:${companion.companionId}`, companion, state, facts, lastReport, rate } as const
    if (state === 'unread' || state === 'reading') {
      const sentence =
        state === 'reading' ? 'Reading companion status.' : facts === null ? COMPANION_UNREAD_EMPTY : COMPANION_UNREAD
      return { ...base, tone: 'unknown', health: 'unknown', message: sentence, note: sentence }
    }
    if (state === 'not_reporting') {
      // The coordinator's sentence is only true of its own answer, not of one that has since aged out.
      const message = companion.reporting ? COMPANION_SILENT : companion.message
      const note = facts === null ? 'No values from it are held.' : 'Its last values are old.'
      return { ...base, tone: 'warn', health: 'not reporting', message, note }
    }
    const arming = COMPANION_ARMING_NOTE[facts?.arming.state ?? 'unknown'] ?? COMPANION_ARMING_NOTE.unknown!
    const resolume = facts?.resolumeSupervision.state ?? 'unknown'
    const resolumeWarning = COMPANION_RESOLUME_WARNING[resolume] ?? null
    const resolumeNote = resolumeWarning ?? (resolume === 'disabled' ? `${COMPANION_RESOLUME_LABEL.disabled}.` : null)
    const warnings = [rate.warn ? rate.message : null, companion.nameConflict]
    const notes = [resolumeNote, ...warnings].filter((note) => note !== null)
    return {
      ...base,
      tone: resolumeWarning !== null || warnings.some((warning) => warning !== null) ? 'warn' : 'good',
      health: 'reporting',
      message: companion.message,
      note: notes.length === 0 ? arming : notes.join(' '),
    }
  })
}

// The API's arming state is whether the companion may start Resolume on its own.
const COMPANION_ARMING_LABEL: Record<string, string> = { armed: 'Allowed', disarmed: 'Not allowed' }
const COMPANION_ARMING_NOTE: Record<string, string> = {
  armed: 'May start Resolume',
  disarmed: 'Will not start Resolume',
  unknown: 'Not known whether it may start Resolume',
}

// Each of these describes the companion's computer only, never whether Resolume works or received timecode.
const COMPANION_RESOLUME_LABEL: Record<string, string> = {
  disabled: 'Watching Resolume is turned off',
  'not-configured': 'Watching Resolume is not set up',
  'path-missing': 'Resolume was not found where the companion looks for it',
  present: 'The Resolume program is running on that computer',
  'absent-disarmed': 'The Resolume program is not running. The companion will not start it',
  'absent-armed': 'The Resolume program is not running. The companion may start it',
  launching: 'The companion is starting Resolume',
  'launch-failed': 'The companion could not start Resolume',
  backoff: 'The companion is waiting before it tries to start Resolume again',
}

// States in which the companion cannot be relied on to have Resolume running.
const COMPANION_RESOLUME_WARNING: Record<string, string> = {
  'launch-failed': 'The companion could not start Resolume.',
  backoff: 'The companion is waiting before it tries to start Resolume again.',
  'path-missing':
    'Resolume was not found where the companion looks for it. Set the Resolume Arena application in ShowMesh Companion.',
  'not-configured': 'Watching Resolume is not set up. Set the Resolume Arena application in ShowMesh Companion.',
}

const COMPANION_TIMECODE_LABEL: Record<string, string> = {
  disabled: 'Reading timecode is turned off',
  'not-configured': 'Reading timecode is not set up',
  'not-started': 'Reading timecode has not started',
  'device-unavailable': 'The audio device is not available',
  'channel-unavailable': 'The audio channel is not available',
  'no-audio': 'No audio is arriving at that computer',
  'no-lock': 'Audio is arriving, but no timecode is being read from it',
  locked: 'Timecode is arriving at that computer',
  'decode-failed': 'The timecode could not be decoded',
}

const COMPANION_FRAME_RATE_LABEL: Record<string, string> = {
  '24': '24',
  '25': '25',
  '29.97-df': '29.97 drop-frame',
  '29.97-ndf': '29.97 non-drop',
  '30': '30',
}

function companionWord(labels: Record<string, string>, state: string, reported: string): string {
  const label = labels[state]
  if (label !== undefined) return label
  return reported === '' ? 'Unknown' : `Unknown. The companion sent “${reported}”`
}

/** The inspector's rows for one companion, marked old whenever it is not reporting now. */
export function companionRows(view: CompanionView): InspectorRow[] {
  const { facts, companion } = view
  const old = view.state === 'reporting' ? null : EVIDENCE_LABEL.stale
  const row = (key: string, label: string, value: string, detail: string | null): InspectorRow => ({
    key,
    label,
    value,
    state: old,
    detail: detail === '' ? null : detail,
    tone: EVIDENCE_TONE.stale,
  })
  const identity: InspectorRow[] = [
    {
      key: 'last-report',
      label: 'Last report',
      value: `${formatClock(companion.lastReportAt) ?? 'unrecorded'} · ${view.lastReport}`,
      state: null,
      detail: null,
      tone: 'pending',
    },
    { key: 'account', label: 'Account', value: companion.principalName, state: null, detail: null, tone: 'pending' },
  ]
  if (facts === null) return identity
  const { arming, resolumeSupervision, timecode } = facts
  const rate = timecode.detectedFrameRate
  const frameAge = timecode.lastFrameAgeMs
  return [
    ...identity,
    row('version', 'Version', facts.version === '' ? 'not sent' : facts.version, null),
    row('arming', 'Starting Resolume', COMPANION_ARMING_LABEL[arming.state] ?? 'Unknown', arming.reason),
    row(
      'resolume',
      'Resolume program',
      companionWord(COMPANION_RESOLUME_LABEL, resolumeSupervision.state, resolumeSupervision.reportedState),
      resolumeSupervision.reason,
    ),
    row('timecode', 'Timecode', companionWord(COMPANION_TIMECODE_LABEL, timecode.state, timecode.reportedState), timecode.reason),
    row('rate', 'Detected rate', rate === null ? 'None detected' : COMPANION_FRAME_RATE_LABEL[rate] ?? 'Not recognized', null),
    row('frame', 'Last frame', frameAge === null ? 'None read' : `${frameAge < 1000 ? `${frameAge} ms` : formatDuration(frameAge)} before the last report`, null),
  ]
}

export function fleetSummary(rows: readonly FleetRow[]): string {
  const nodes = rows.filter((row) => row.kind === 'node').length
  const fpp = rows.filter((row) => row.kind === 'fpp').length
  const resolume = rows.filter((row) => row.kind === 'resolume').length
  const companions = rows.filter((row) => row.kind === 'companion').length
  const parts = [
    `${nodes} ${nodes === 1 ? 'node' : 'nodes'}`,
    `${fpp} FPP`,
    `${resolume} Resolume ${resolume === 1 ? 'instance' : 'instances'}`,
    ...(companions === 0 ? [] : [`${companions} ${companions === 1 ? 'companion' : 'companions'}`]),
  ]
  return `${rows.length} resources · ${parts.join(', ')}.`
}

const SEVERITY_TONE: Record<Event['severity'], Tone> = {
  informational: 'pending',
  warning: 'warn',
  critical: 'bad',
}

const SEVERITY_LABEL: Record<Event['severity'], string> = {
  informational: 'Informational',
  warning: 'Warning',
  critical: 'Critical',
}

export type ActivityRow = {
  key: string
  time: string
  summary: string
  source: string
  /** Whether the row is a system event or an operator action. */
  origin: 'event' | 'audit'
  /** The state word, only when there is one worth showing. Colour never travels alone. */
  state: string | null
  tone: Tone
}

export function activityRows(events: readonly Event[], limit: number): ActivityRow[] {
  return mergedActivityRows(events.slice(0, limit), [])
}

export type FacetCounts = { fleet: number; signals: number; capabilities: number }

/** Tab counts are inventory counts of the tab's primary object. */
export function facetCounts(model: Model): FacetCounts {
  const signals = countSignals(signalGroups(model))
  const capabilities = new Set(model.nodes.flatMap((node) => node.capabilities.map((capability) => capability.id)))
  return {
    fleet: model.nodes.length + model.fpp.length + model.resolume.length + (model.companionStatus?.companions.length ?? 0),
    signals: signals.total,
    capabilities: capabilities.size,
  }
}

export type InspectorRow = {
  key: string
  label: string
  /** The value itself, never wrapped in a status chip: a value is not a state. */
  value: string
  /** The state word, only when the value is not currently confirmed. */
  state: string | null
  detail: string | null
  tone: Tone
}

/**
 * A node's own Render/Audio evidence rows, restored for the drawer's
 * Signals section (Identity/Capabilities cover the rest of `nodeInspector`,
 * which this replaces). A group with no observations says the capability
 * was never advertised, not that its path is failing.
 */
export function nodeSignalGroups(node: Node): { name: string; rows: InspectorRow[]; absent: string | null }[] {
  const substitution = audioSettingSubstitution(node)
  const observationRows = (entries: Node['render'], prefix: string, limit = 6): InspectorRow[] =>
    entries.slice(0, limit).map((entry, index) => {
      if (substitution !== null && isSubstitutedState(entry)) {
        return {
          key: `${prefix}:${entry.signal}:${index}`,
          label: 'Audio setting',
          value: audioSettingSubstitutionSentence(node.label ?? node.nodeId, substitution),
          state: 'substituted',
          detail: substitution.reason === null ? null : `The node reported: ${substitution.reason}`,
          tone: 'warn' as Tone,
        }
      }
      const alignmentLabel =
        entry.signal === 'node.audio.clock.alignment.state' && entry.state === 'current'
          ? entry.value === 'beyond_threshold'
            ? 'beyond threshold'
            : entry.value === 'within_threshold'
              ? 'within threshold'
              : null
          : null
      return {
        key: `${prefix}:${entry.signal}:${index}`,
        label: entry.signal,
        value: entry.state === 'not_applicable' ? 'None' : entry.value === null ? 'no value' : displayValue(entry.value),
        state:
          alignmentLabel !== null
            ? alignmentLabel
            : entry.state === 'current'
              ? null
              : entry.state === 'not_applicable'
                ? EVIDENCE_LABEL.not_applicable
                : `${entry.state.replace('_', ' ')}${entry.observedAt === null ? '' : ` · ${formatClock(entry.observedAt) ?? ''}`}`,
        detail: entry.state === 'current' ? null : entry.reason,
        tone:
          entry.state === 'current'
            ? // beyond_threshold is a warning even while current.
              entry.signal === 'node.audio.clock.alignment.state' && entry.value === 'beyond_threshold'
              ? 'warn'
              : 'good'
            : entry.state === 'stale'
              ? 'warn'
              : entry.state === 'collection_failed'
                ? 'bad'
                : entry.state === 'not_collected'
                  ? 'unknown'
                  : 'pending',
      }
    })

  return [
    {
      name: 'Render',
      rows: observationRows(node.render, 'render'),
      absent:
        node.render.length === 0
          ? 'This node has never reported render state.'
          : null,
    },
    {
      name: 'Audio',
      // Unlimited: alignment rows must survive regardless of collector order.
      rows: observationRows(
        substitution === null ? node.audio : node.audio.filter((entry) => !SUBSTITUTION_DETAIL_SIGNALS.includes(entry.signal)),
        'audio',
        node.audio.length,
      ),
      absent:
        node.audio.length === 0
          ? 'This node has never advertised audio.'
          : null,
    },
    {
      name: 'Clock',
      rows: observationRows(node.clock, 'clock').map((row) => ({ ...row, label: row.label.replace(/^node\.clock\.ptp\./, '') })),
      absent:
        node.clock.length === 0
          ? 'This node has never reported its clock.'
          : null,
    },
  ]
}

/**
 * FPP remains a row in Fleet, not a separate Monitor destination. Its
 * inspector deliberately reports coordinator-held evidence without deriving
 * an FPP verdict or moving transport controls out of Live Control.
 */
export function fppInspector(instance: FPPInstance, nowIso: string | null): { title: string; subtitle: string; groups: { name: string; rows: InspectorRow[]; absent: string | null }[] } {
  const pollAge = ageMs(instance.lastPollAt, nowIso)
  const observations = instance.observations.slice(0, 12).map((entry, index) => ({
    key: `fpp:${entry.signal}:${index}`,
    label: entry.signal,
    value: signalValue(entry),
    state: entry.state === 'current' ? null : EVIDENCE_LABEL[entry.state],
    detail: entry.state === 'current' ? null : entry.reason,
    tone: EVIDENCE_TONE[entry.state],
  }))

  const identity: InspectorRow[] = [
    { key: 'endpoint', label: 'Endpoint', value: instance.endpoint, state: null, detail: null, tone: 'pending' },
    {
      key: 'last-poll',
      label: 'Last poll',
      value: instance.lastPollAt === null ? 'never reported' : `${formatClock(instance.lastPollAt) ?? 'unrecorded'}${pollAge === null ? '' : ` · ${formatDuration(pollAge)} ago`}`,
      state: instance.lastPollError === null ? null : 'Collection failed',
      detail: instance.lastPollError,
      tone: instance.lastPollError === null ? 'pending' : 'bad',
    },
    {
      key: 'instance-uuid',
      label: 'FPP UUID',
      value: instance.instanceUuid ?? 'not observed',
      state: instance.instanceUuidChange === null ? null : 'Bindings held',
      detail:
        instance.instanceUuidChange === null
          ? instance.instanceUuid === null
            ? 'FPP has not reported its UUID yet.'
            : null
          : `Changed from ${instance.instanceUuidChange.previousUuid} at ${formatClock(instance.instanceUuidChange.changedAt) ?? 'an unrecorded time'}. Acknowledge the replacement to rebind it.`,
      tone: instance.instanceUuidChange === null ? (instance.instanceUuid === null ? 'unknown' : 'pending') : 'warn',
    },
  ]

  return {
    title: instance.instanceId,
    subtitle: `FPP · ${instance.health} as FPP reports`,
    groups: [
      { name: 'FPP', rows: identity, absent: null },
      {
        name: 'Reported observations',
        rows: observations,
        absent:
          observations.length === 0
            ? 'This FPP has never reported.'
            : null,
      },
    ],
  }
}

// ---------------------------------------------------------------------
// FPP inspector: the fallback-program readiness group (ADR-048, Track
// J's J1). Read-only: acknowledgement is the installed FPP
// plugin's own evidence, never a value an operator credential may type.
// ---------------------------------------------------------------------

export type FallbackProgramRow = { key: string; label: string; value: string }

const FALLBACK_ACKNOWLEDGED_LABEL: Record<FallbackProgramResponse['acknowledgedStatus'], string> = {
  'fallback-program-current': 'Current',
  'fallback-program-stale': 'Stale',
  'fallback-program-rejected': 'Rejected',
  'fallback-program-unacknowledged': 'Not acknowledged',
}

const FALLBACK_ACKNOWLEDGED_TONE: Record<FallbackProgramResponse['acknowledgedStatus'], Tone> = {
  'fallback-program-current': 'good',
  'fallback-program-stale': 'warn',
  'fallback-program-rejected': 'bad',
  'fallback-program-unacknowledged': 'unknown',
}

export function fallbackAcknowledgedLabel(status: FallbackProgramResponse['acknowledgedStatus']): string {
  return FALLBACK_ACKNOWLEDGED_LABEL[status]
}

export function fallbackAcknowledgedTone(status: FallbackProgramResponse['acknowledgedStatus']): Tone {
  return FALLBACK_ACKNOWLEDGED_TONE[status]
}

/**
 * The package/revision/show/generation/timestamp metadata `GET
 * /fallback-programs` reports for one host — everything the operator
 * reads before a show that does not require the admin/scheduler-only
 * `fpp:fallback` scope. Never the signed program body itself.
 */
export function fallbackProgramMetadataRows(entry: FallbackProgramListEntry): FallbackProgramRow[] {
  return [
    { key: 'package', label: 'Package', value: entry.packageId },
    { key: 'revision', label: 'Version', value: entry.revision },
    { key: 'show', label: 'Show', value: entry.show },
    { key: 'generation', label: 'Generation', value: String(entry.generation) },
    { key: 'compiled', label: 'Compiled', value: formatClock(entry.compiledAt) ?? 'unrecorded' },
    { key: 'expires', label: 'Expires', value: formatClock(entry.expiresAt) ?? 'unrecorded' },
  ]
}

export type FallbackProgramAcknowledgement = {
  tone: Tone
  label: string
  /** `null` when `acknowledgedPackageId` is absent (unacknowledged). */
  acknowledgedPackage: string | null
  /** `null` when `acknowledgedAt` is absent (unacknowledged). */
  acknowledgedAt: string | null
  signaturePresent: boolean
}

/**
 * The `GET /fallback-programs/{fppInstanceId}` acknowledgement fields —
 * behind `fpp:fallback`, so a caller only reaches this once that read
 * has actually succeeded. Signature *presence* only, never the
 * signature itself (the guide's "never invent" rule cuts both ways:
 * rendering a truncated signature would invent legibility the value
 * never had).
 */
export function fallbackProgramAcknowledgement(detail: FallbackProgramResponse): FallbackProgramAcknowledgement {
  return {
    tone: fallbackAcknowledgedTone(detail.acknowledgedStatus),
    label: fallbackAcknowledgedLabel(detail.acknowledgedStatus),
    acknowledgedPackage: detail.acknowledgedPackageId ?? null,
    acknowledgedAt: detail.acknowledgedAt !== undefined ? (formatClock(detail.acknowledgedAt) ?? 'unrecorded') : null,
    signaturePresent: detail.signatureBase64 !== undefined,
  }
}

// ---------------------------------------------------------------------
// Signals facet: every observation across every resource, in one table.
// ---------------------------------------------------------------------

export type SignalRow = {
  key: string
  resource: string
  resourceTo: string
  kind: Exclude<FleetKind, 'all'>
  signal: string
  value: string
  tone: Tone
  /** The wire state. `state` below is the word shown, which is not always an evidence label. */
  evidence: EvidenceState
  state: string
  observed: string
  /** True for a signal of an audio session that is stopped and no longer used. */
  unused: boolean
}

function signalValue(entry: Evidence): string {
  if (entry.state === 'not_applicable') return 'None'
  if (entry.value === null) return 'not reported'
  return entry.unit === null || entry.unit === '' ? displayValue(entry.value) : `${entry.value} ${entry.unit}`
}

function signalObserved(entry: Evidence, nowIso: string | null): string {
  if (entry.observedAt === null) return 'never'
  const age = ageMs(entry.observedAt, nowIso)
  return age === null ? (formatClock(entry.observedAt) ?? 'unrecorded') : `${formatDuration(age)} ago`
}

function evidenceRows(
  entries: readonly Evidence[],
  keyPrefix: string,
  resource: string,
  resourceTo: string,
  kind: Exclude<FleetKind, 'all'>,
  nowIso: string | null,
): SignalRow[] {
  return entries.map((entry, index) => {
    const beyondThreshold = entry.signal === 'node.audio.clock.alignment.state' && entry.state === 'current' && entry.value === 'beyond_threshold'
    const withinThreshold = entry.signal === 'node.audio.clock.alignment.state' && entry.state === 'current' && entry.value === 'within_threshold'
    return {
      key: `${keyPrefix}:${index}`,
      resource,
      resourceTo,
      kind,
      signal: entry.signal,
      value: signalValue(entry),
      evidence: entry.state,
      tone: beyondThreshold ? 'warn' : EVIDENCE_TONE[entry.state],
      state: beyondThreshold ? 'beyond threshold' : withinThreshold ? 'within threshold' : EVIDENCE_LABEL[entry.state],
      observed: signalObserved(entry, nowIso),
      unused: false,
    }
  })
}

/**
 * Every observation the coordinator holds, across nodes, FPP and Resolume,
 * in the Fleet table's own idiom: resource, kind and last report as
 * columns, kind as the narrowing dimension.
 */
export function signalRows(model: Model, nowIso: string | null): SignalRow[] {
  const rows: SignalRow[] = []
  for (const node of model.nodes) {
    const resource = node.label ?? node.nodeId
    const to = `/monitor/fleet/node/${node.nodeId}`
    rows.push(...evidenceRows(node.render, `node:${node.nodeId}:render`, resource, to, 'node', nowIso))
    const unused = unusedSessionIds(node.audio)
    rows.push(
      ...evidenceRows(node.audio, `node:${node.nodeId}:audio`, resource, to, 'node', nowIso).map((row, index) => {
        const entry = node.audio[index]
        return entry !== undefined && entry.resource.kind === 'audio_session' && unused.has(entry.resource.id) ? { ...row, unused: true } : row
      }),
    )
    rows.push(...evidenceRows(node.clock, `node:${node.nodeId}:clock`, resource, to, 'node', nowIso))
    rows.push(...evidenceRows(node.fppConnect, `node:${node.nodeId}:fppConnect`, resource, to, 'node', nowIso))
  }
  for (const instance of model.fpp) {
    rows.push(
      ...evidenceRows(
        instance.observations,
        `fpp:${instance.instanceId}`,
        instance.instanceId,
        `/monitor/fleet/fpp/${instance.instanceId}`,
        'fpp',
        nowIso,
      ),
    )
  }
  for (const instance of model.resolume) {
    rows.push(
      ...evidenceRows(
        instance.observations,
        `resolume:${instance.instanceId}`,
        instance.instanceId,
        `/monitor/fleet/resolume/${instance.instanceId}`,
        'resolume',
        nowIso,
      ),
    )
  }
  return rows
}

export function signalSummary(rows: readonly SignalRow[]): string {
  const counts = countStates(rows.map((row) => row.evidence))
  const parts = signalTally(counts).map((entry) => `${entry.count} ${entry.word}`)
  return `${counts.total} signals · ${parts.join(', ')}.`
}

// ---------------------------------------------------------------------
// Capabilities facet: what each node has advertised, grouped by node.
// ---------------------------------------------------------------------

export type CapabilityGroup = {
  key: string
  nodeId: string
  /** Id and label together, deduplicated when the label is just the id. */
  heading: string
  nodeTo: string
  capabilities: readonly Capability[]
}

export function capabilityGroups(model: Model): CapabilityGroup[] {
  return model.nodes.map((node) => ({
    key: node.nodeId,
    nodeId: node.nodeId,
    heading: node.label !== null && node.label !== node.nodeId ? `${node.label} · ${node.nodeId}` : node.nodeId,
    nodeTo: `/monitor/fleet/node/${node.nodeId}`,
    capabilities: node.capabilities,
  }))
}

function formatAttributeValue(value: unknown): string {
  if (value === null || value === undefined) return 'none'
  if (Array.isArray(value)) return value.map(formatAttributeValue).join(', ')
  if (typeof value === 'object') return Object.entries(value as Record<string, unknown>).map(([key, entry]) => `${key}: ${formatAttributeValue(entry)}`).join(', ')
  return String(value)
}

/** One run of a capability line. `title` is the full device string behind a short name. */
export interface CapabilityLinePart {
  text: string
  title?: string
}

/** One audio output: its route by short name, then the rest of what it reports. */
function outputParts(output: unknown): CapabilityLinePart[] {
  const entry = typeof output === 'object' && output !== null ? (output as Record<string, unknown>) : {}
  const { route, shortName, ...rest } = entry
  if (typeof route !== 'string') return [{ text: formatAttributeValue(output) }]
  const name = routeName(route, typeof shortName === 'string' ? shortName : undefined)
  const tail = Object.keys(rest).length === 0 ? '' : `, ${formatAttributeValue(rest)}`
  return [{ text: 'route: ' }, { text: name, title: route }, ...(tail === '' ? [] : [{ text: tail }])]
}

/** One capability, as one line: id, version, and its attributes in plain words, never a raw JSON blob. */
export function capabilityLineParts(capability: Capability): CapabilityLinePart[] {
  const head = `${capability.id} · v${capability.version}`
  const entries = Object.entries(capability.attributes ?? {})
  if (entries.length === 0) return [{ text: head }]
  const parts: CapabilityLinePart[] = [{ text: `${head} · ` }]
  entries.forEach(([key, value], index) => {
    const lead = `${index === 0 ? '' : ', '}${key}: `
    if (capability.id !== 'audio.output.local' || key !== 'outputs' || !Array.isArray(value)) {
      parts.push({ text: `${lead}${formatAttributeValue(value)}` })
      return
    }
    parts.push({ text: lead })
    ;(value as unknown[]).forEach((output, outputIndex) => {
      if (outputIndex > 0) parts.push({ text: ', ' })
      parts.push(...outputParts(output))
    })
  })
  return parts
}

// ---------------------------------------------------------------------
// Activity facet: system events (open) and operator actions (need
// audit:read), merged into one time-ordered stream.
// ---------------------------------------------------------------------

type TimedRow = ActivityRow & { atMs: number }

/**
 * Every command-family outcome word the API defines on an audit entry's
 * `outcome` (FPPCommandResult, ResolumeActionResult, AudioSessionResult,
 * EmergencyStopInstanceOutcome/FollowUpResult, NightPhase/AudioPhase step
 * outcomes, CatalogDispatchResult), keyed to a tone by what actually
 * happened, never by an unrelated evidence-freshness signal. A word this
 * map has not seen yet reads as `unknown`, never a silent `good`.
 */
const AUDIT_OUTCOME_TONE: Record<string, Tone> = {
  confirmed: 'good',
  started: 'good',
  completed: 'good',
  restored: 'good',
  applied: 'good',
  ready: 'good',
  resolved: 'good',
  unconfirmed: 'warn',
  unconfirmable: 'warn',
  ambiguous: 'warn',
  partial: 'warn',
  not_ready: 'warn',
  'stale-import': 'warn',
  'evidence-mismatch': 'warn',
  refused: 'bad',
  failed: 'bad',
  'identity-unavailable': 'bad',
  'unknown-entry': 'bad',
  'cross-show': 'bad',
  position: 'pending',
  stopped: 'pending',
  nothing_to_do: 'pending',
  idempotent_no_op: 'pending',
  skipped: 'pending',
  unbound: 'pending',
  unknown: 'unknown',
}

function humanizeOutcome(outcome: string): string {
  return outcome.replace(/[-_]/g, ' ').replace(/^./, (c) => c.toUpperCase())
}

/** `null` on every entry that is not an outcome-kind entry (`outcome` is `""`). */
function auditOutcomeInfo(outcome: string): { tone: Tone; label: string } | null {
  if (outcome === '') return null
  return { tone: AUDIT_OUTCOME_TONE[outcome] ?? 'unknown', label: humanizeOutcome(outcome) }
}

const EVENT_SOURCE_LABEL: ReadonlyMap<string, string> = new Map([
  ['night', 'Night'],
  ['night-loop', 'Night'],
  ['fpp-connection', 'FPP players'],
  ['resolume-connection', 'Resolume'],
  ['weather-delay', 'Weather delay'],
  ['mqtt-inventory', 'Nodes'],
  ['asset-sync', 'File sync'],
  ['audio-test', 'Audio test'],
  ['macro-executor', 'Macros'],
  ['fallback-player-state', 'Fallback playback'],
])

function eventRow(event: Event): TimedRow {
  const at = event.occurredAt ?? event.recordedAt
  return {
    key: `event:${event.seq}`,
    time: formatClock(at) ?? 'unrecorded',
    summary: event.summary,
    source: EVENT_SOURCE_LABEL.get(event.source) ?? event.source,
    origin: 'event',
    state: event.severity === 'informational' ? null : SEVERITY_LABEL[event.severity],
    tone: SEVERITY_TONE[event.severity],
    atMs: parseIsoMs(at) ?? 0,
  }
}

function auditSummary(entry: AuditEntry): string {
  const fact = entry.outcomeReason !== '' ? entry.outcomeReason : `${entry.action} on ${entry.target}`
  const summary = entry.outcome === '' ? fact : `${fact} (${entry.outcome})`
  const actions = cueActivationActionsSummary(entry)
  return actions === null ? summary : `${summary} ${actions}`
}

/** A cue.activate outcome entry's show action outcomes, each with its state and reason when recorded. */
export function cueActivationActionsSummary(entry: AuditEntry): string | null {
  if (entry.action !== 'cue.activate') return null
  const raw = (entry.params as Record<string, unknown>)['actions']
  if (!Array.isArray(raw) || raw.length === 0) return null
  const parts = raw.map((item) => {
    const a = item as { actionId?: unknown; label?: unknown; outcome?: unknown; outcomeState?: unknown; outcomeReason?: unknown }
    const name = typeof a.label === 'string' && a.label !== '' ? a.label : String(a.actionId ?? 'unnamed action')
    let part = `${name} ${typeof a.outcome === 'string' ? a.outcome : 'unreported'}`
    if (typeof a.outcomeState === 'string' && a.outcomeState !== '') part += `, ${a.outcomeState}`
    if (typeof a.outcomeReason === 'string' && a.outcomeReason !== '') part += `: ${a.outcomeReason}`
    return part
  })
  return `Show actions: ${parts.join('; ')}.`
}

function auditRow(entry: AuditEntry): TimedRow {
  const outcome = auditOutcomeInfo(entry.outcome)
  return {
    key: `audit:${entry.id}`,
    time: formatClock(entry.timestamp) ?? 'unrecorded',
    summary: auditSummary(entry),
    source: entry.principalName,
    origin: 'audit',
    state: outcome?.label ?? null,
    tone: outcome?.tone ?? 'pending',
    atMs: parseIsoMs(entry.timestamp) ?? 0,
  }
}

/**
 * System events and operator actions, in one time-ordered table. Audit
 * entries are supplied only when the caller could read them; an empty
 * `audit` array never means "no operator acted", only "not merged in".
 */
export function mergedActivityRows(events: readonly Event[], audit: readonly AuditEntry[]): ActivityRow[] {
  const rows = [...events.map(eventRow), ...audit.map(auditRow)]
  rows.sort((a, b) => b.atMs - a.atMs)
  return rows.map((row) => ({ key: row.key, time: row.time, summary: row.summary, source: row.source, origin: row.origin, state: row.state, tone: row.tone }))
}
