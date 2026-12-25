import type { Model, Node, ObservationEntry } from '../api'
import type { LtcFrameRate } from '../domain/ltc'
import { LTC_TIMECODE } from '../domain/ltc'
import { isOld, reportedAt } from './nodeAudioTestModel'
import { findSignal } from './nodePlaybackModel'
import { audioTestRereadKey } from './useNodeAudioTest'

const UNCONFIRMED = 'audio.ltc_test.stop_unconfirmed'
const CONFIRMED = 'audio.ltc_test.stopped'

/**
 * The unconfirmed stop that no later event here has ended. A start this tab saw
 * confirmed after it replaced that test, so the warning no longer applies.
 */
export function unconfirmedLtcStop(model: Model, nodeId: string): { reason: string; since: string } | null {
  let latest: Model['events'][number] | null = null
  for (const event of model.events) {
    if (event.resource.kind !== 'node' || event.resource.id !== nodeId) continue
    if (event.category !== UNCONFIRMED && event.category !== CONFIRMED) continue
    if (latest === null || BigInt(event.seq) > BigInt(latest.seq)) latest = event
  }
  if (latest?.category !== UNCONFIRMED) return null
  const since = latest.occurredAt ?? latest.recordedAt
  const started = recall('start', nodeId)
  if (started !== null && Date.parse(since) < Date.parse(started)) return null
  return { reason: latest.summary, since }
}

/** Kept for the tab, across remounts and reloads; in memory when storage will not take it. */
const memory = new Map<string, string>()
const key = (kind: 'command' | 'start', nodeId: string) => `showmesh.ltcTest.${kind}.${nodeId}`

function remember(kind: 'command' | 'start', nodeId: string, value: string): void {
  try {
    sessionStorage.setItem(key(kind, nodeId), value)
    memory.delete(key(kind, nodeId))
  } catch {
    memory.set(key(kind, nodeId), value)
  }
}

function recall(kind: 'command' | 'start', nodeId: string): string | null {
  const held = memory.get(key(kind, nodeId))
  if (held !== undefined) return held
  try {
    return sessionStorage.getItem(key(kind, nodeId))
  } catch {
    return null
  }
}

/** `resolvedAt` is the coordinator's time of the node's answer; `sentAt` is browser time, for a command with none. */
export type LtcCommandMark = { resolvedAt: string } | { sentAt: number }

export const recordLtcCommand = (nodeId: string, mark: LtcCommandMark) => remember('command', nodeId, JSON.stringify(mark))

export const recordLtcStart = (nodeId: string, dispatchedAt: string) => remember('start', nodeId, dispatchedAt)

/** Whether this report may describe the node as it was before the last command. */
export function predatesLtcCommand(nodeId: string, reading: LtcReading, nowMs: number): boolean {
  const stored = recall('command', nodeId)
  if (stored === null || reading.at === null) return false
  const mark = JSON.parse(stored) as LtcCommandMark
  // Both times are the coordinator's: the node sends the report after its answer.
  if ('resolvedAt' in mark) return reading.collectedAt === null || reading.collectedAt < Date.parse(mark.resolvedAt)
  return reading.at <= nowMs - (Date.now() - mark.sentAt)
}

/** Why this start time cannot be sent at this rate, or null. An empty rate is the saved one, which the coordinator checks. */
export function startTimeProblem(value: string, rate: LtcFrameRate | ''): string | null {
  const [hours = 0, minutes = 0, seconds = 0, frames = 0] = value.split(':').map(Number)
  if (!LTC_TIMECODE.test(value) || hours > 23 || minutes > 59 || seconds > 59) {
    return 'The start time is not a valid timecode. Use HH:MM:SS:FF, such as 01:00:00:00.'
  }
  // 29.97 counts 30 frames per timecode second.
  const count = rate === '' || rate === '29.97' ? 30 : Number(rate)
  if (frames < count) return null
  return `The frame number is too high. Use a frame from 00 to ${count - 1}.`
}

const signal = (node: Node, name: string) => findSignal(node.audio, 'node', node.nodeId, name)

export function ltcRereadKey(node: Node, model: Model): string {
  const own = node.audio
    .filter((e) => ['node.audio.ltc.generator.state', 'node.audio.ltc.test.running', 'audio_session.ltc.claim.state'].includes(e.signal))
    .map((e) => `${e.resource.id}=${String(e.value)}:${e.state}`)
    .join(',')
  return `${audioTestRereadKey(node, model)}|${own}`
}

export type LtcReading = {
  /** The generator state the node last reported, or null when it has never said. */
  word: string | null
  /** True when the node is offline or its report is too old to speak for now. */
  old: boolean
  /** Null when not known. */
  testRunning: boolean | null
  /** True only on a current claim that a show session holds timecode. */
  showHolds: boolean
  timecode: string | null
  frameRate: string | null
  reason: string | null
  /** When the node made this report, or null when there is none. */
  at: number | null
  /** When the coordinator received it. */
  collectedAt: number | null
}

export function ltcReading(node: Node, nowMs: number): LtcReading {
  const offline = node.controlPlane.state !== 'online'
  const fresh = (entry: ObservationEntry | undefined) => (entry === undefined || entry.value === null || offline || isOld(entry, nowMs) ? null : entry.value)
  const state = signal(node, 'node.audio.ltc.generator.state')
  const word = state === undefined || state.value === null ? null : String(state.value)
  const old = state !== undefined && word !== null && fresh(state) === null
  const running = signal(node, 'node.audio.ltc.test.running')
  const testRunning = fresh(running)
  const claimed = node.audio.some((e) => e.signal === 'audio_session.ltc.claim.state' && fresh(e) === 'held')
  const text = (name: string) => {
    const value = fresh(signal(node, name))
    return value === null ? null : String(value)
  }
  return {
    word,
    old,
    testRunning: typeof testRunning === 'boolean' ? testRunning : null,
    showHolds: claimed,
    timecode: text('node.audio.ltc.timecode'),
    frameRate: text('node.audio.ltc.frame_rate'),
    reason: text('node.audio.ltc.generator.reason'),
    at: state === undefined ? null : reportedAt(state),
    collectedAt: state?.collectedAt == null ? null : Date.parse(state.collectedAt),
  }
}
