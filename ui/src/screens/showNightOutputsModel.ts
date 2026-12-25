import type { AudioNodeSummary, Evidence, Model, Node, ObservationEntry, ResolumeInstance } from '../api'
import type { Absence, Tone } from '../kit'
import { ageMs, formatAge } from '../domain/time'
import { channelText } from './audioRouteModel'
import { surfaceObservations } from './liveControlModel'
import { findSignal, nodePlaybackStatus, type SessionPlaybackRow } from './nodePlaybackModel'
import { describeSurfaceOutput } from './renderOutputModel'
import { findSignal as findResolumeSignal, groupLayerReadiness } from './resolumeModel'

/** One configured list. `items` is null until a read succeeds, and keeps the last good read after a later one fails. */
export type ConfiguredList<T> = { items: readonly T[] | null; error: string | null }

export type ConfiguredSurface = { id: string; name: string; node: string }

export type ConfiguredOutputs = {
  audioNodes: ConfiguredList<AudioNodeSummary>
  surfaces: ConfiguredList<ConfiguredSurface>
  resolume: ConfiguredList<{ id: string }>
}

export type OutputStatus =
  | { kind: 'state'; tone: Tone; label: string; glyph?: string }
  | { kind: 'absent'; absence: Absence; label: string }

export type NightOutputRow = {
  key: string
  name: string
  /** Where the output is, and the screen that holds its detail. */
  where: string
  to: string
  status: OutputStatus
  detail: string | null
  playing: string | null
  /** How old the report behind `status` is. */
  age: string
}

type Doing = Pick<NightOutputRow, 'status' | 'detail' | 'playing' | 'age'>

type Reading =
  | { kind: 'fresh' | 'old'; value: string | number | boolean; age: number | null }
  | { kind: 'none'; reason: string | null }

type Entry = Pick<Evidence, 'value' | 'state' | 'reason' | 'observedAt' | 'validForSeconds'>

/** A report past its own validity reads as old even when no newer frame has arrived to say so. */
function read(entry: Entry | undefined, nowIso: string | null): Reading {
  if (entry === undefined || entry.value === null) return { kind: 'none', reason: entry?.reason ?? null }
  const age = ageMs(entry.observedAt, nowIso)
  if (entry.state === 'stale' || entry.state === 'unknown_age') return { kind: 'old', value: entry.value, age }
  if (entry.state !== 'current') return { kind: 'none', reason: entry.reason }
  const expired = age !== null && entry.validForSeconds !== null && age > entry.validForSeconds * 1000
  return { kind: expired ? 'old' : 'fresh', value: entry.value, age }
}

function ageText(age: number | null): string {
  return age === null ? 'Age not known' : formatAge(age)
}

const PLAYING: OutputStatus = { kind: 'state', tone: 'good', label: 'Playing', glyph: '▶' }
const STOPPED: OutputStatus = { kind: 'state', tone: 'pending', label: 'Stopped', glyph: '■' }
const FAILED: OutputStatus = { kind: 'state', tone: 'bad', label: 'Failed' }
const UNKNOWN: OutputStatus = { kind: 'state', tone: 'unknown', label: 'Not known' }

const SESSION_STATUS: Record<string, OutputStatus> = {
  playing: PLAYING,
  paused: { kind: 'state', tone: 'warn', label: 'Paused', glyph: '‖' },
  stopping: { kind: 'state', tone: 'pending', label: 'Stopping' },
  stopped: STOPPED,
  completed: STOPPED,
  ready: { kind: 'state', tone: 'pending', label: 'Ready' },
  preparing: { kind: 'state', tone: 'pending', label: 'Preparing' },
  restore_pending: { kind: 'state', tone: 'warn', label: 'Waiting to resume' },
  failed: FAILED,
}

/** Which session speaks for the node when none is playing: the one an operator most needs to see. */
const SESSION_ORDER = ['playing', 'failed', 'restore_pending', 'paused', 'stopping', 'preparing', 'ready', 'unknown', 'stopped', 'completed']

function sessionRank(state: string): number {
  const rank = SESSION_ORDER.indexOf(state)
  return rank === -1 ? SESSION_ORDER.indexOf('unknown') : rank
}

function sentences(...parts: readonly (string | null)[]): string | null {
  const kept = parts.filter((part): part is string => part !== null && part !== '')
  return kept.length === 0 ? null : kept.map((part) => (/[.!?]$/.test(part) ? part : `${part}.`)).join(' ')
}

function capitalized(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

function notReporting(detail: string | null, fallback: string): Doing {
  return { status: { kind: 'absent', absence: 'unobserved', label: 'Not reporting' }, detail: sentences(detail ?? fallback), playing: null, age: 'No report' }
}

function oldReport(last: string | null, age: number | null): Doing {
  return {
    status: age === null ? UNKNOWN : { kind: 'absent', absence: 'stale', label: 'Old report' },
    detail: last === null ? null : sentences(`Last reported: ${last}`),
    playing: null,
    age: ageText(age),
  }
}

/** Adds that the node is offline, which explains a missing or old report. */
function withNode(doing: Doing, node: Node): Doing {
  if (doing.status.kind !== 'absent' || node.controlPlane.state !== 'offline') return doing
  return { ...doing, detail: sentences('This node is offline', doing.detail) }
}

const NO_NODE = 'The coordinator has no report from this node.'

type SessionReading = { row: SessionPlaybackRow; state: string; age: number | null; old: boolean }

function sessionReadings(node: Node, rows: readonly SessionPlaybackRow[], nowIso: string | null): SessionReading[] {
  return rows.flatMap((row) => {
    const signal = (name: string) => findSignal(node.audio, 'audio_session', row.sessionId, name)
    const state = read(signal('audio_session.state'), nowIso)
    if (state.kind === 'none') return []
    // The node sets this when it repeats what it last knew instead of a new reading.
    const repeated = signal('audio_session.stale')?.value === true
    return [{ row, state: String(state.value), age: state.age, old: state.kind === 'old' || repeated }]
  })
}

function itemOf(session: SessionReading): string | null {
  return session.row.item.kind === 'value' && session.row.item.value !== '' ? session.row.item.value : null
}

function roleOf(session: SessionReading): string {
  return session.row.sourceRole.kind === 'value' ? session.row.sourceRole.value : `session ${session.row.sessionId}`
}

function playingSessionDetail(node: Node, session: SessionReading, nowIso: string | null): string {
  const position = session.row.position.kind === 'value' ? ` at ${session.row.position.value.text}` : ''
  const gain = read(findSignal(node.audio, 'audio_session', session.row.sessionId, 'audio_session.gain.effective'), nowIso)
  const level = gain.kind === 'fresh' && typeof gain.value === 'number' ? `, gain ${gain.value.toFixed(1)} dB` : ''
  return `${capitalized(roleOf(session))}${position}${level}`
}

function audioDoing(node: Node, nowIso: string | null, nowMs: number): Doing {
  const nodeSignal = (name: string) => findSignal(node.audio, 'node', node.nodeId, name)
  const program = read(nodeSignal('node.audio.program.state'), nowIso)
  const sessions = sessionReadings(node, nodePlaybackStatus(node, nowMs).sessions, nowIso)
  const current = sessions.filter((session) => !session.old).sort((a, b) => sessionRank(a.state) - sessionRank(b.state))
  const old = sessions.filter((session) => session.old).sort((a, b) => sessionRank(a.state) - sessionRank(b.state))

  const playing = current.filter((session) => session.state === 'playing')
  if (playing.length > 0) {
    const items = playing.map(itemOf).filter((item): item is string => item !== null)
    const failed = current.filter((session) => session.state === 'failed')
    return {
      status: PLAYING,
      detail: sentences(...playing.map((session) => playingSessionDetail(node, session, nowIso)), ...failed.map((session) => `${capitalized(roleOf(session))} failed`)),
      playing: items.length === 0 ? null : items.join(', '),
      age: ageText(Math.max(...playing.map((session) => session.age ?? 0))),
    }
  }
  // An old session may still be playing, so nothing newer can call this output stopped.
  const lastKnown = old[0]
  if (lastKnown !== undefined) {
    const item = read(findSignal(node.audio, 'audio_session', lastKnown.row.sessionId, 'audio_session.playlist.item_id'), nowIso)
    const word = SESSION_STATUS[lastKnown.state]?.label ?? lastKnown.state
    return oldReport(`${word.toLowerCase()}${item.kind === 'none' || item.value === '' ? '' : ` ${String(item.value)}`}`, lastKnown.age)
  }
  if (program.kind === 'fresh' && program.value === 'unavailable') {
    const reason = read(nodeSignal('node.audio.device.reason'), nowIso)
    return { status: FAILED, detail: sentences('Program output is not available', reason.kind === 'fresh' ? String(reason.value) : null), playing: null, age: ageText(program.age) }
  }
  const lead = current[0]
  if (lead !== undefined) {
    const fault = read(findSignal(node.audio, 'audio_session', lead.row.sessionId, 'audio_session.fault.reason'), nowIso)
    const status = SESSION_STATUS[lead.state] ?? UNKNOWN
    return {
      status,
      detail: sentences(capitalized(roleOf(lead)), lead.state === 'failed' && fault.kind === 'fresh' ? String(fault.value) : null),
      playing: status === STOPPED ? null : itemOf(lead),
      age: ageText(lead.age),
    }
  }
  if (program.kind === 'none') return notReporting(program.reason, 'This node has not reported its audio.')
  if (program.kind === 'old') return oldReport('no audio session running', program.age)
  return { status: STOPPED, detail: 'No audio session is running.', playing: null, age: ageText(program.age) }
}

const TIMECODE_STATUS: Record<string, OutputStatus> = {
  running: { kind: 'state', tone: 'good', label: 'Running', glyph: '▶' },
  stopped: STOPPED,
  failed: FAILED,
  unsupported: { kind: 'state', tone: 'bad', label: 'Not supported' },
}

function timecodeDoing(node: Node, nowIso: string | null, nowMs: number): Doing {
  const nodeSignal = (name: string) => findSignal(node.audio, 'node', node.nodeId, name)
  const state = read(nodeSignal('node.audio.ltc.generator.state'), nowIso)
  if (state.kind === 'none') return notReporting(state.reason, 'This node has not reported its timecode.')
  const word = String(state.value)
  if (state.kind === 'old') return oldReport((TIMECODE_STATUS[word]?.label ?? word).toLowerCase(), state.age)
  const reason = read(nodeSignal('node.audio.ltc.generator.reason'), nowIso)
  const rate = read(nodeSignal('node.audio.ltc.frame_rate'), nowIso)
  const timecode = nodePlaybackStatus(node, nowMs).ltcTimecode
  const running = word === 'running'
  return {
    status: TIMECODE_STATUS[word] ?? UNKNOWN,
    detail: running ? (rate.kind === 'fresh' ? `${String(rate.value)} fps.` : null) : sentences(reason.kind === 'fresh' ? String(reason.value) : null),
    playing: running && timecode.kind === 'value' ? timecode.value.text : null,
    age: ageText(state.age),
  }
}

/** Short words for a render pipeline that is not running. A running one is worded by its tone. */
const PIPELINE_STATUS: Record<string, { label: string; glyph?: string }> = {
  starting: { label: 'Starting' },
  restarting: { label: 'Restarting' },
  superseded: { label: 'Showing the previous show' },
  stopped: { label: 'Stopped', glyph: '■' },
  failed: { label: 'Failed' },
  unsupported: { label: 'Not supported' },
}

function surfaceDoing(observations: readonly Evidence[], nowIso: string | null): Doing {
  const pipeline = read(observations.find((entry) => entry.signal === 'surface.pipeline.state'), nowIso)
  if (pipeline.kind === 'none') return notReporting(pipeline.reason, 'This surface has not reported.')
  if (pipeline.kind === 'old') {
    const last = describeSurfaceOutput(observations)
    return oldReport(`${last.label.toLowerCase()}${last.playing === null ? '' : ` ${last.playing}`}`, pipeline.age)
  }
  const output = describeSurfaceOutput(observations.filter((entry) => read(entry, nowIso).kind === 'fresh'))
  const age = ageText(pipeline.age)
  if (pipeline.value !== 'running') {
    const word = PIPELINE_STATUS[String(pipeline.value)]
    return { status: word === undefined ? UNKNOWN : { kind: 'state', tone: output.tone, ...word }, detail: sentences(output.detail), playing: null, age }
  }
  const status: OutputStatus =
    output.playing !== null
      ? PLAYING
      : output.tone === 'good'
        ? { kind: 'state', tone: 'good', label: 'Running' }
        : output.tone === 'warn'
          ? { kind: 'state', tone: 'warn', label: 'Wrong content' }
          : FAILED
  return { status, detail: sentences(output.label, output.detail), playing: output.playing, age }
}

function resolumeDoing(instance: ResolumeInstance, nowIso: string | null): Doing {
  const entry = findResolumeSignal(instance, 'resolume.reachable')
  const reachable = read(entry, nowIso)
  if (entry?.state === 'collection_failed') {
    const checked = ageMs(entry.collectedAt, nowIso)
    return {
      status: { kind: 'state', tone: 'bad', label: 'Not reachable' },
      detail: sentences(entry.reason),
      playing: null,
      age: checked === null ? 'No report' : `Checked ${formatAge(checked)}`,
    }
  }
  if (reachable.kind === 'none') return notReporting(reachable.reason, 'Resolume has not reported.')
  if (reachable.kind === 'old') return oldReport(reachable.value === true ? 'answering' : 'not answering', reachable.age)
  if (reachable.value !== true) return { status: { kind: 'state', tone: 'bad', label: 'Not reachable' }, detail: null, playing: null, age: ageText(reachable.age) }

  const layers = groupLayerReadiness(instance).map((layer) => ({ clip: read(layer.activeClip, nowIso), ready: read(layer.ready, nowIso) }))
  const hasClip = (clip: Reading) => clip.kind !== 'none' && !String(clip.value).startsWith('none')
  const count = (some: number) => `${some} of ${layers.length} ${layers.length === 1 ? 'layer' : 'layers'} had a clip when last read`
  const current = layers.filter((layer) => layer.clip.kind === 'fresh')
  const showing = current.filter((layer) => hasClip(layer.clip))
  const oldest = (group: typeof layers) => {
    const ages = group.flatMap((layer) => (layer.clip.kind !== 'none' && layer.clip.age !== null ? [layer.clip.age] : []))
    return ages.length === 0 ? null : Math.max(...ages)
  }
  if (showing.length > 0) {
    const blocked = showing.filter((layer) => layer.ready.kind === 'fresh' && String(layer.ready.value).startsWith('not_ready')).length
    return {
      status: PLAYING,
      detail: sentences(count(showing.length), blocked === 0 ? null : `${blocked} of those cannot be seen because the layer or its group is bypassed or faded out`),
      playing: showing.map((layer) => (layer.clip.kind === 'none' ? '' : `Clip ${String(layer.clip.value)}`)).join(', '),
      age: ageText(oldest(showing)),
    }
  }
  const old = layers.filter((layer) => layer.clip.kind === 'old')
  if (old.length > 0) {
    const doing = oldReport(null, oldest(old))
    return { ...doing, detail: sentences('Arena is answering', count(old.filter((layer) => hasClip(layer.clip)).length)) }
  }
  const missing = layers.find((layer) => layer.clip.kind === 'none')
  if (missing !== undefined || layers.length === 0) {
    const reason = missing?.clip.kind === 'none' ? missing.clip.reason : (findResolumeSignal(instance, 'resolume.composition.identified')?.reason ?? null)
    return { ...notReporting(null, ''), detail: sentences('Arena is answering, but its layers have not been read', reason) }
  }
  return { status: STOPPED, detail: 'No layer had a clip when last read.', playing: null, age: ageText(oldest(current)) }
}

/** An output nobody configured is listed while it reports, and also when the configured list is not known. */
function listsExtra(list: ConfiguredList<unknown>, doing: Doing): boolean {
  if (doing.status.kind === 'state' && doing.status !== UNKNOWN) return true
  return list.items === null && doing.age !== 'No report'
}

function nodeLink(nodeId: string): string {
  return `/monitor/fleet/node/${encodeURIComponent(nodeId)}`
}

/** One row per configured output, plus any other output that is reporting, from what was reported and never from a command. */
export function nightOutputRows(model: Model, configured: ConfiguredOutputs, nowIso: string | null): NightOutputRow[] {
  const nowMs = nowIso === null ? Date.now() : Date.parse(nowIso)
  const nodes = new Map(model.nodes.map((node) => [node.nodeId, node]))
  const nodeName = (id: string) => nodes.get(id)?.label ?? id
  const fromNode = (id: string, describe: (node: Node) => Doing): Doing => {
    const node = nodes.get(id)
    return node === undefined ? notReporting(null, NO_NODE) : withNode(describe(node), node)
  }

  const audioRow = (id: string, doing: Doing): NightOutputRow => ({ key: `audio:${id}`, name: 'Program audio', where: nodeName(id), to: nodeLink(id), ...doing })
  const audioConfigured = configured.audioNodes.items ?? []
  const audio = audioConfigured.map((summary) => audioRow(summary.id, fromNode(summary.id, (node) => audioDoing(node, nowIso, nowMs))))
  for (const node of model.nodes) {
    if (audioConfigured.some((summary) => summary.id === node.nodeId)) continue
    const doing = withNode(audioDoing(node, nowIso, nowMs), node)
    // A node with a sound card but no audio settings is not an output until it holds a session.
    const holdsSession = nodePlaybackStatus(node, nowMs).sessions.length > 0
    if ((holdsSession || configured.audioNodes.items === null) && listsExtra(configured.audioNodes, doing)) audio.push(audioRow(node.nodeId, doing))
  }

  const surfaceRow = (nodeId: string, id: string, name: string, doing: Doing): NightOutputRow => ({
    key: `surface:${nodeId}:${id}`,
    name,
    where: nodeName(nodeId),
    to: nodeLink(nodeId),
    ...doing,
  })
  const surfacesConfigured = configured.surfaces.items ?? []
  const video = surfacesConfigured.map((surface) =>
    surfaceRow(surface.node, surface.id, surface.name === '' ? surface.id : surface.name, fromNode(surface.node, (node) => surfaceDoing(surfaceObservations(node).get(surface.id) ?? [], nowIso))),
  )
  for (const node of model.nodes) {
    for (const [id, observations] of surfaceObservations(node)) {
      if (surfacesConfigured.some((surface) => surface.id === id && surface.node === node.nodeId)) continue
      const doing = withNode(surfaceDoing(observations, nowIso), node)
      if (listsExtra(configured.surfaces, doing)) video.push(surfaceRow(node.nodeId, id, id, doing))
    }
  }

  const timecodeRow = (id: string, doing: Doing, channel?: number): NightOutputRow => ({
    key: `timecode:${id}`,
    name: channel === undefined ? 'Timecode' : `Timecode ${channelText([channel])}`,
    where: nodeName(id),
    to: nodeLink(id),
    ...doing,
  })
  const timecodeConfigured = audioConfigured.filter((summary) => summary.ltcChannel !== undefined)
  const timecode = timecodeConfigured.map((summary) => timecodeRow(summary.id, fromNode(summary.id, (node) => timecodeDoing(node, nowIso, nowMs)), summary.ltcChannel))
  for (const node of model.nodes) {
    if (timecodeConfigured.some((summary) => summary.id === node.nodeId)) continue
    const state = findTimecodeState(node.audio, node.nodeId)
    // Every node without a timecode output says "unsupported", and "stopped" is its idle state.
    const hasOutput = state === 'running' || state === 'failed' || (configured.audioNodes.items === null && state === 'stopped')
    const doing = withNode(timecodeDoing(node, nowIso, nowMs), node)
    if (hasOutput && listsExtra(configured.audioNodes, doing)) timecode.push(timecodeRow(node.nodeId, doing))
  }

  const resolumeRow = (id: string, doing: Doing): NightOutputRow => ({
    key: `resolume:${id}`,
    name: 'Resolume',
    where: id,
    to: `/settings/resolume/${encodeURIComponent(id)}`,
    ...doing,
  })
  // The live model lists every instance the coordinator runs, reporting or not.
  const resolumeIds = [...new Set([...(configured.resolume.items ?? []).map((instance) => instance.id), ...model.resolume.map((instance) => instance.instanceId)])]
  const resolume = resolumeIds.map((id) => {
    const instance = model.resolume.find((candidate) => candidate.instanceId === id)
    return resolumeRow(id, instance === undefined ? notReporting(null, 'The coordinator has no report from this Resolume.') : resolumeDoing(instance, nowIso))
  })

  return [...audio, ...video, ...timecode, ...resolume]
}

function findTimecodeState(entries: readonly ObservationEntry[], nodeId: string): string | null {
  const value = findSignal(entries, 'node', nodeId, 'node.audio.ltc.generator.state')?.value
  return typeof value === 'string' ? value : null
}

export type ConfigurationNote = { key: string; fact: string; reason: string }

/** One note per configured list whose latest read failed, saying what the section can still show. */
export function configurationNotes(configured: ConfiguredOutputs): ConfigurationNote[] {
  const note = (key: string, what: string, list: ConfiguredList<unknown>): ConfigurationNote[] =>
    list.error === null
      ? []
      : [
          {
            key,
            fact: list.items === null ? `The list of ${what} could not be read. Only the ones that report are shown.` : `The list of ${what} could not be read again. The last list is shown.`,
            reason: list.error,
          },
        ]
  return [
    ...note('audio', 'audio nodes', configured.audioNodes),
    ...note('surfaces', "the active show's surfaces", configured.surfaces),
    ...note('resolume', 'Resolume instances', configured.resolume),
  ]
}

/** Rows shown before the rest fold away. */
export const OUTPUT_ROW_LIMIT = 8

function needsLook(row: NightOutputRow): boolean {
  return row.status.kind === 'absent' || row.status.tone === 'bad' || row.status.tone === 'warn' || row.status.tone === 'unknown'
}

/** The rows to show folded, in their own order. A row that needs a look is never folded away. */
export function foldOutputRows(rows: readonly NightOutputRow[]): { shown: NightOutputRow[]; folded: NightOutputRow[] } {
  let room = Math.max(0, OUTPUT_ROW_LIMIT - rows.filter(needsLook).length)
  const shown: NightOutputRow[] = []
  const folded: NightOutputRow[] = []
  for (const row of rows) {
    if (needsLook(row)) shown.push(row)
    else if (room > 0) {
      room -= 1
      shown.push(row)
    } else folded.push(row)
  }
  return { shown, folded }
}

/** "9 playing, 2 stopped": what a group of rows is doing, by state word. */
export function outputStateCounts(rows: readonly NightOutputRow[]): string {
  const counts = new Map<string, number>()
  for (const row of rows) counts.set(row.status.label, (counts.get(row.status.label) ?? 0) + 1)
  return [...counts].map(([label, count]) => `${count} ${label.toLowerCase()}`).join(', ')
}
