import type { Model, Node, ObservationEntry } from '../api'
import type { LtcFrameRate } from '../domain/ltc'
import { LTC_TIMECODE } from '../domain/ltc'
import { isOld, reportedAt } from './nodeAudioTestModel'
import { findSignal } from './nodePlaybackModel'
import { audioTestRereadKey } from './useNodeAudioTest'

const UNCONFIRMED = 'audio.ltc_test.stop_unconfirmed'
const CONFIRMED = 'audio.ltc_test.stopped'

/** The coordinator's sentence for an unconfirmed stop that no later event here has ended. */
export function unconfirmedLtcStop(model: Model, nodeId: string): string | null {
  let latest: Model['events'][number] | null = null
  for (const event of model.events) {
    if (event.resource.kind !== 'node' || event.resource.id !== nodeId) continue
    if (event.category !== UNCONFIRMED && event.category !== CONFIRMED) continue
    if (latest === null || BigInt(event.seq) > BigInt(latest.seq)) latest = event
  }
  return latest?.category === UNCONFIRMED ? latest.summary : null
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
  showHolds: boolean
  timecode: string | null
  frameRate: string | null
  reason: string | null
  /** When the node made this report, or null when there is none. */
  at: number | null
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
    showHolds: claimed || (testRunning === false && fresh(state) === 'running'),
    timecode: text('node.audio.ltc.timecode'),
    frameRate: text('node.audio.ltc.frame_rate'),
    reason: text('node.audio.ltc.generator.reason'),
    at: state === undefined ? null : reportedAt(state),
  }
}
