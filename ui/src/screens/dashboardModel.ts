import type { FPPInstance, Model, Node, NightSessionState, ResolumeInstance } from '../api'
import type { Tone } from '../kit'
import { countSignals, signalGroups, type SignalCounts } from '../domain/evidence'
import { ageMs, formatClock, formatDuration } from '../domain/time'
import { nodesSilentDuringTest, SILENT_TEST_DETAIL, unconfirmedStopSummary } from './nodeAudioTestModel'
import { DEGRADED_WITHOUT_REASON, READINESS_NOT_RUN } from './showNightModel'

/**
 * The union of NodeShowParticipation's and InstanceShowParticipation's state
 * vocabularies, plus "absent" for an older coordinator that never sent the
 * field at all: rendered directly, never inferred and never folded.
 */
export type ParticipationState = Node['showParticipation']['state'] | FPPInstance['showParticipation']['state'] | 'absent'

export type AttentionItem = {
  key: string
  tone: Tone
  state: string
  fact: string
  subject: string
  to: string
  detail: string
  participation: ParticipationState
  /** Set when this row is a test that may still be playing, so a screen can offer its controls. */
  audioTestNodeId?: string
  /** The coordinator's reason, when the row is there for an unconfirmed stop. */
  audioTestStopReason?: string
  /** Only an FPP or Resolume attention row can be hidden by the unselected-instance filter. */
  hideable: boolean
}

function participationOf(
  showParticipation: Node['showParticipation'] | FPPInstance['showParticipation'] | undefined,
): ParticipationState {
  // The optional chain stays even though the schema marks the field required:
  // an older coordinator serving a newer UI never sends it at all.
  return showParticipation?.state ?? 'absent'
}

/** The coordinator's own participation word, exactly as reported; absent says nothing. */
export function participationLabel(participation: ParticipationState): string | null {
  return participation === 'absent' ? null : participation.replace('_', ' ')
}

/**
 * Health is each resource's own report. This never invents a verdict: an
 * instance the coordinator calls `unknown` is reported as unknown, never
 * folded into healthy.
 */
export function nodeAttention(nodes: readonly Node[], nowIso: string | null): AttentionItem[] {
  const items: AttentionItem[] = []
  for (const node of nodes) {
    const to = `/monitor/fleet/node/${node.nodeId}`
    const lastHeard = node.evidence.heartbeat.observedAt ?? node.evidence.hello.observedAt
    const age = ageMs(lastHeard, nowIso)
    const participation = participationOf(node.showParticipation)
    if (node.controlPlane.state === 'offline') {
      items.push({
        key: `node:${node.nodeId}`,
        tone: 'bad',
        state: age === null ? 'Offline' : `Offline · ${formatDuration(age)}`,
        subject: node.label ?? node.nodeId,
        fact: lastHeard === null ? 'stopped reporting' : `stopped reporting at ${formatClock(lastHeard) ?? 'an unknown time'}`,
        to,
        detail: node.controlPlane.reason ?? 'The coordinator has heard nothing from this node since.',
        participation,
        hideable: false,
      })
    } else if (node.controlPlane.state === 'unknown') {
      items.push({
        key: `node:${node.nodeId}`,
        tone: 'unknown',
        state: 'Unknown',
        subject: node.label ?? node.nodeId,
        fact: 'is neither online nor confirmed offline',
        to,
        detail:
          node.controlPlane.reason ??
          'The coordinator cannot tell whether this node is reporting. Treat it as offline.',
        participation,
        hideable: false,
      })
    }
  }
  return items
}

const HEALTH_TONE: Record<string, Tone> = { failed: 'bad', degraded: 'warn', unknown: 'unknown' }
const HEALTH_STATE: Record<string, string> = { failed: 'Failed', degraded: 'Degraded', unknown: 'Unknown' }

export function fppAttention(instances: readonly FPPInstance[]): AttentionItem[] {
  const items: AttentionItem[] = []
  for (const instance of instances) {
    const to = `/monitor/fleet/fpp/${instance.instanceId}`
    const participation = participationOf(instance.showParticipation)
    const tone = HEALTH_TONE[instance.health]
    if (tone !== undefined) {
      items.push({
        key: `fpp:${instance.instanceId}`,
        tone,
        state: HEALTH_STATE[instance.health] ?? instance.health,
        subject: instance.instanceId,
        fact: `is reporting ${instance.health}`,
        to,
        detail: instance.lastPollError ?? 'This is the FPP instance’s own health, as the coordinator last read it.',
        participation,
        hideable: true,
      })
    }
    if (instance.instanceUuidChange !== null) {
      items.push({
        key: `fpp-uuid:${instance.instanceId}`,
        tone: 'warn',
        state: 'Bindings held',
        subject: instance.instanceId,
        fact: 'changed its instance identity',
        to,
        detail:
          'Playlists bound to this instance are held until the change is acknowledged.',
        participation,
        hideable: true,
      })
    }
  }
  return items
}

export function resolumeAttention(instances: readonly ResolumeInstance[]): AttentionItem[] {
  const items: AttentionItem[] = []
  for (const instance of instances) {
    const tone = HEALTH_TONE[instance.health]
    if (tone === undefined) continue
    items.push({
      key: `resolume:${instance.instanceId}`,
      tone,
      state: HEALTH_STATE[instance.health] ?? instance.health,
      subject: instance.instanceId,
      fact: `is reporting ${instance.health}`,
      to: '/monitor/fleet/resolume',
      detail: 'This is what Arena reports about itself, not a ShowMesh-side verdict.',
      participation: participationOf(instance.showParticipation),
      hideable: true,
    })
  }
  return items
}

const TONE_ORDER: Record<Tone, number> = { bad: 0, warn: 1, unknown: 2, pending: 3, good: 4 }

/** Only `participating` sorts first; every other value, `absent` included, shares the rest. */
function participationRank(participation: ParticipationState): number {
  return participation === 'participating' ? 0 : 1
}

function audioTestAttention(model: Model, nowIso: string | null): AttentionItem[] {
  const silent = new Set(nodesSilentDuringTest(model, nowIso).map((node) => node.nodeId))
  return model.nodes.flatMap((node): AttentionItem[] => {
    const stopReason = unconfirmedStopSummary(model, node.nodeId)
    if (stopReason === null && !silent.has(node.nodeId)) return []
    return [
      {
        key: `audio-test:${node.nodeId}`,
        tone: 'warn',
        state: 'Check audio',
        subject: `Node ${node.label ?? node.nodeId}`,
        fact: 'may still be playing an audio test',
        to: `/monitor/fleet/node/${node.nodeId}`,
        detail: stopReason ?? SILENT_TEST_DETAIL,
        participation: participationOf(node.showParticipation),
        hideable: false,
        audioTestNodeId: node.nodeId,
        ...(stopReason === null ? {} : { audioTestStopReason: stopReason }),
      },
    ]
  })
}

/**
 * Participation is the primary key so anything the coordinator says
 * participates in tonight's show sorts above the rest; tone stays the
 * secondary key, so it still orders both the participants and everyone else.
 */
export function attentionItems(model: Model, nowIso: string | null): AttentionItem[] {
  return [...audioTestAttention(model, nowIso), ...nodeAttention(model.nodes, nowIso), ...fppAttention(model.fpp), ...resolumeAttention(model.resolume)].sort(
    (a, b) => participationRank(a.participation) - participationRank(b.participation) || TONE_ORDER[a.tone] - TONE_ORDER[b.tone],
  )
}

export type AttentionPartition = {
  visible: AttentionItem[]
  hidden: AttentionItem[]
}

/**
 * An unselected FPP or Resolume item hides by default; a node item is never
 * hideable. The item count stays whatever attentionItems returned; this only
 * decides which of those same items render.
 */
export function partitionAttentionItems(items: readonly AttentionItem[]): AttentionPartition {
  const visible: AttentionItem[] = []
  const hidden: AttentionItem[] = []
  for (const item of items) {
    const isUnselected = item.hideable && item.participation === 'not_participating'
    ;(isUnselected ? hidden : visible).push(item)
  }
  return { visible, hidden }
}

export type FleetCounts = {
  nodesOnline: number
  nodesTotal: number
  nodesUnknown: number
  fppHealthy: number
  fppTotal: number
  resolumeHealthy: number
  resolumeTotal: number
  signals: SignalCounts
}

export function fleetCounts(model: Model): FleetCounts {
  return {
    nodesOnline: model.nodes.filter((node) => node.controlPlane.state === 'online').length,
    nodesTotal: model.nodes.length,
    nodesUnknown: model.nodes.filter((node) => node.controlPlane.state === 'unknown').length,
    fppHealthy: model.fpp.filter((instance) => instance.health === 'healthy').length,
    fppTotal: model.fpp.length,
    resolumeHealthy: model.resolume.filter((instance) => instance.health === 'healthy').length,
    resolumeTotal: model.resolume.length,
    signals: countSignals(signalGroups(model)),
  }
}

export type ReadinessVerdict = {
  tone: Tone
  state: string
  fact: string
  detail: string | null
  /** The night command this verdict withholds, rendered as the identifier it is. */
  gated?: boolean
  action: boolean
}

/**
 * The next start's readiness, as the coordinator recorded it. A readiness
 * run from an earlier epoch, or one that is not fresh, gates the start: it
 * is not a soft pass.
 */
export function nextStartVerdict(session: NightSessionState | null, nowIso: string | null): ReadinessVerdict | null {
  if (session === null) return null
  const readiness = session.readiness
  if (readiness.state === 'not_configured') {
    return {
      tone: 'unknown',
      state: 'Not configured',
      fact: 'No night session is configured.',
      detail: readiness.reason !== '' ? readiness.reason : null,
      action: false,
    }
  }
  if (readiness.state !== 'recorded' || readiness.outcome === undefined) {
    return {
      tone: 'unknown',
      state: 'Readiness unknown',
      fact: readiness.reason !== '' ? readiness.reason : READINESS_NOT_RUN,
      detail: null,
      action: true,
    }
  }
  const passed = readiness.checks.filter((check) => check.state === 'healthy').length
  const at = formatClock(readiness.completedAt ?? null)
  const age = ageMs(readiness.completedAt ?? null, nowIso)
  const when = at === null ? 'at an unrecorded time' : `at ${at}`
  const ago = age === null ? '' : `, ${formatDuration(age)} ago`

  // ready and ready_with_warnings both mean "will start" on the server
  // (nightStartNightTx never inspects outcome; only sameEpoch/fresh and any
  // configured interlock actually withhold start-night). Only the epoch and
  // freshness gate genuinely withholds the start, independent of outcome,
  // so a warned-but-stale or warned-but-earlier-epoch result still gates,
  // for that reason, never for the outcome itself.
  const willStart = readiness.outcome === 'ready' || readiness.outcome === 'ready_with_warnings'
  if (willStart && readiness.fresh && readiness.sameEpoch) {
    const warned = readiness.outcome === 'ready_with_warnings'
    return {
      tone: warned ? 'warn' : 'good',
      state: warned ? 'Next start warned' : 'Next start clear',
      fact: warned
        ? `Readiness passed with a warning ${when}${ago}. The night will start. Review it first.`
        : `Readiness passed ${when}${ago}, ${passed} of ${readiness.checks.length} checks.`,
      detail: null,
      action: warned,
    }
  }
  const why: string[] = []
  if (!willStart) why.push(`it ${(readiness.outcomeLabel ?? 'Could not be determined').toLowerCase()}`)
  if (!readiness.sameEpoch) why.push('it ran before the site was last prepared')
  if (!readiness.fresh) why.push('it is no longer fresh')
  return {
    tone: 'warn',
    state: 'Next start gated',
    fact: `Readiness last ran ${when}${ago}, and ${why.join(', ')}.`,
    detail: null,
    gated: true,
    action: true,
  }
}

const RUNNING_STATES = new Set(['live', 'transition-to-show', 'fading-out'])

export function showInProgress(session: NightSessionState | null): ReadinessVerdict | null {
  if (session === null) return null
  if (session.degraded) {
    return {
      tone: 'warn',
      state: 'Degraded',
      fact: 'The show is running with something missing.',
      detail: session.degradedReason ?? DEGRADED_WITHOUT_REASON,
      action: false,
    }
  }
  if (RUNNING_STATES.has(session.state)) {
    return {
      tone: 'good',
      state: 'Running',
      fact: 'The show in progress has every output it needs.',
      detail: `Cycle ${session.cycle} · ${session.stateLabel}`,
      action: false,
    }
  }
  return {
    tone: 'unknown',
    state: session.stateLabel,
    fact: 'No show is in progress.',
    detail: `${session.stateLabel} since ${formatClock(session.stateEnteredAt) ?? 'an unrecorded time'}.`,
    action: false,
  }
}

export function nodesDetail(counts: FleetCounts): string {
  if (counts.nodesTotal === 0) return 'none declared'
  const offline = counts.nodesTotal - counts.nodesOnline - counts.nodesUnknown
  const parts: string[] = []
  if (offline > 0) parts.push(`${offline} offline`)
  if (counts.nodesUnknown > 0) parts.push(`${counts.nodesUnknown} unknown`)
  return parts.length === 0 ? 'all online' : parts.join(' · ')
}

export function fppDetail(instances: readonly FPPInstance[]): string {
  if (instances.length === 0) return 'none configured'
  const held = instances.filter((instance) => instance.instanceUuidChange !== null).length
  const unhealthy = instances.filter((instance) => instance.health !== 'healthy').length
  const parts = [unhealthy === 0 ? 'healthy' : `${unhealthy} not healthy`]
  if (held > 0) parts.push(`${held} import held`)
  return parts.join(' · ')
}

export function resolumeDetail(counts: FleetCounts): string {
  if (counts.resolumeTotal === 0) return 'none configured'
  const unhealthy = counts.resolumeTotal - counts.resolumeHealthy
  return unhealthy === 0 ? 'all healthy' : `${unhealthy} not healthy`
}

/**
 * One offline node moves the whole fleet's freshness, so the tile's count
 * is misread without naming where the staleness sits.
 */
export function staleSignalLeader(model: Model): { label: string; count: number } | null {
  let best: { label: string; count: number } | null = null
  for (const node of model.nodes) {
    const count = countSignals([node.render, node.audio, node.clock, node.fppConnect]).stale
    if (count > 0 && (best === null || count > best.count)) {
      best = { label: node.label ?? node.nodeId, count }
    }
  }
  const total = countSignals(signalGroups(model)).stale
  if (best === null || total === 0 || best.count < total / 2) return null
  return best
}
