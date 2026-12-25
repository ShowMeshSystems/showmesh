import type { Asset, Model, Node, NodeAudioTestFile } from '../api'
import { parseIsoMs } from '../domain/time'
import { formatBytes, hashLabel } from './showsModel'

/** The session every node's audio test uses (api/openapi.yaml, GET /nodes/{nodeId}/audio/test). */
export const NODE_AUDIO_TEST_SESSION_ID = 'node-test'

const UNCONFIRMED = 'audio.test.stop_unconfirmed'
const CONFIRMED = 'audio.test.stopped'
const REPORT_MARGIN_MS = 10_000
const REPORT_SESSION_LIMIT = 16
const OVER_STATES = new Set(['stopped', 'completed', 'failed'])

/** True only when a current report, observed after `sinceMs`, shows the node's test is over. */
function reportShowsTestOver(node: Node, sinceMs: number): boolean {
  if (node.controlPlane.state !== 'online') return false
  const newer = (observedAt: string | null) => (parseIsoMs(observedAt) ?? 0) > sinceMs + REPORT_MARGIN_MS
  const engine = node.audio.find((e) => e.resource.kind === 'node' && e.signal === 'node.audio.engine.state')
  if (engine === undefined || engine.state !== 'current' || !newer(engine.observedAt)) return false
  const state = node.audio.find(
    (e) => e.resource.kind === 'audio_session' && e.resource.id === NODE_AUDIO_TEST_SESSION_ID && e.signal === 'audio_session.state',
  )
  if (state !== undefined) return state.state === 'current' && newer(state.observedAt) && OVER_STATES.has(String(state.value))
  const sessions = new Set(node.audio.filter((e) => e.resource.kind === 'audio_session').map((e) => e.resource.id))
  return sessions.size < REPORT_SESSION_LIMIT
}

/** Nodes whose test stop was not confirmed, as far as the events and reports this page holds can show. */
export function nodesWithUnconfirmedTestStop(model: Model): Node[] {
  return model.nodes.filter((node) => {
    let latest: Model['events'][number] | null = null
    for (const event of model.events) {
      if (event.resource.kind !== 'node' || event.resource.id !== node.nodeId) continue
      if (event.category !== UNCONFIRMED && event.category !== CONFIRMED) continue
      if (latest === null || BigInt(event.seq) > BigInt(latest.seq)) latest = event
    }
    if (latest === null || latest.category !== UNCONFIRMED) return false
    return !reportShowsTestOver(node, parseIsoMs(latest.occurredAt ?? latest.recordedAt) ?? 0)
  })
}

/** One option per held file: its name, then whatever tells it apart from the others. */
export function audioTestFileLabel(file: NodeAudioTestFile, files: readonly NodeAudioTestFile[], assets: readonly Asset[]): string {
  const uses = [...new Set(assets.filter((a) => a.contentHash === file.contentHash).map((a) => `${a.show} / ${a.sequence}`))]
  const parts = [file.name]
  if (file.filename !== file.name) parts.push(file.filename)
  parts.push(...uses, formatBytes(file.sizeBytes))
  if (files.filter((other) => other.name === file.name).length > 1) parts.push(hashLabel(file.contentHash))
  return parts.join(' · ')
}
