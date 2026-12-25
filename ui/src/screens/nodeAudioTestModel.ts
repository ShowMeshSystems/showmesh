import type { Asset, Model, Node, NodeAudioTestFile, NodeAudioTestResponse, ObservationEntry } from '../api'
import { parseIsoMs } from '../domain/time'
import { formatBytes, hashLabel } from './showsModel'

/** The session every node's audio test uses (api/openapi.yaml, GET /nodes/{nodeId}/audio/test). */
export const NODE_AUDIO_TEST_SESSION_ID = 'node-test'

const UNCONFIRMED = 'audio.test.stop_unconfirmed'
const CONFIRMED = 'audio.test.stopped'
const REPORT_SESSION_LIMIT = 16
const OVER_STATES = new Set(['stopped', 'completed', 'failed'])

/** A reading past its own validity is old, even before the coordinator has marked it so. */
export function isOld(entry: ObservationEntry, nowMs: number): boolean {
  if (entry.state !== 'current') return true
  const observed = parseIsoMs(entry.observedAt)
  return observed !== null && entry.validForSeconds !== null && nowMs - observed > entry.validForSeconds * 1000
}

export function testSessionState(node: Node): ObservationEntry | undefined {
  return node.audio.find(
    (e) => e.resource.kind === 'audio_session' && e.resource.id === NODE_AUDIO_TEST_SESSION_ID && e.signal === 'audio_session.state',
  )
}

export function engineReading(node: Node): ObservationEntry | undefined {
  return node.audio.find((e) => e.resource.kind === 'node' && e.signal === 'node.audio.engine.state')
}

export function isTestOver(word: string): boolean {
  return OVER_STATES.has(word)
}

/** The earlier of the node's sample time and the coordinator's receipt, so neither clock can make a reading look newer. */
export function reportedAt(entry: ObservationEntry): number {
  const observed = parseIsoMs(entry.observedAt) ?? 0
  return Math.min(observed, parseIsoMs(entry.collectedAt) ?? observed)
}

export type TestReport = 'over' | 'not_over' | 'old' | 'none'

/**
 * What the node's report says about its test, counting only readings after `sinceMs`.
 * `none` means nothing that new has arrived; only `over` proves no test is playing.
 */
export function testReport(node: Node, sinceMs: number, nowMs: number): TestReport {
  const engine = engineReading(node)
  if (engine === undefined) return 'none'
  if (node.controlPlane.state !== 'online' || isOld(engine, nowMs)) return 'old'
  if (reportedAt(engine) <= sinceMs) return 'none'
  const state = testSessionState(node)
  if (state === undefined) {
    const sessions = new Set(node.audio.filter((e) => e.resource.kind === 'audio_session').map((e) => e.resource.id))
    return sessions.size < REPORT_SESSION_LIMIT ? 'over' : 'none'
  }
  if (isOld(state, nowMs)) return 'old'
  if (reportedAt(state) <= sinceMs) return 'none'
  const word = String(state.value)
  return OVER_STATES.has(word) ? 'over' : 'not_over'
}

export type UnconfirmedStop = { reason: string; since: string | null }

/** The stop the coordinator says this node has not confirmed, or null when it reports none. */
export function unconfirmedStop(test: NodeAudioTestResponse | null): UnconfirmedStop | null {
  if (test?.stopUnconfirmed !== true) return null
  return {
    reason: test.stopUnconfirmedReason ?? 'A stop was not confirmed, so the test may still be playing. Stop it again, or silence the node.',
    since: test.stopUnconfirmedSince ?? null,
  }
}

function latestTestStopEvent(model: Model, nodeId: string): Model['events'][number] | null {
  let latest: Model['events'][number] | null = null
  for (const event of model.events) {
    if (event.resource.kind !== 'node' || event.resource.id !== nodeId) continue
    if (event.category !== UNCONFIRMED && event.category !== CONFIRMED) continue
    if (latest === null || BigInt(event.seq) > BigInt(latest.seq)) latest = event
  }
  return latest
}

/** The coordinator's reason for an unconfirmed stop that no later event here has ended, for screens that do not read each node. */
export function unconfirmedStopSummary(model: Model, nodeId: string): string | null {
  const latest = latestTestStopEvent(model, nodeId)
  return latest?.category === UNCONFIRMED ? latest.summary : null
}

/** Nodes whose last report had the test on and has gone old, so nothing has shown it over. */
export function nodesSilentDuringTest(model: Model, nowIso: string | null): Node[] {
  const nowMs = parseIsoMs(nowIso) ?? Date.now()
  return model.nodes.filter((node) => {
    const state = testSessionState(node)
    if (state === undefined || state.value === null || OVER_STATES.has(String(state.value)) || !isOld(state, nowMs)) return false
    const latest = latestTestStopEvent(model, node.nodeId)
    // A stop the coordinator confirmed after that last reading settles it.
    return !(latest?.category === CONFIRMED && (parseIsoMs(latest.occurredAt ?? latest.recordedAt) ?? 0) > reportedAt(state))
  })
}

export const SILENT_TEST_DETAIL = 'Its last report had the test on, and no newer report has arrived.'

/** One option per held file: its name, then whatever tells it apart from the others. */
export function audioTestFileLabel(file: NodeAudioTestFile, files: readonly NodeAudioTestFile[], assets: readonly Asset[]): string {
  const uses = [...new Set(assets.filter((a) => a.contentHash === file.contentHash).map((a) => `${a.show} / ${a.sequence}`))]
  const parts = [file.name]
  if (file.filename !== file.name) parts.push(file.filename)
  parts.push(...uses, formatBytes(file.sizeBytes))
  if (files.filter((other) => other.name === file.name).length > 1) parts.push(hashLabel(file.contentHash))
  return parts.join(' · ')
}
