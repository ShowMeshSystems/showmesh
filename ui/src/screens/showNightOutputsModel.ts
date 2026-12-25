import type { AudioNodeSummary, Evidence, EvidenceState, Model, Node, ObservationEntry, ResolumeInstance } from '../api'
import type { Absence, Tone } from '../kit'
import { EVIDENCE_LABEL } from '../domain/evidence'
import { CLOCK_SKEW_WARNING_THRESHOLD_MS, ageMs, formatDuration } from '../domain/time'
import { channelText } from './audioRouteModel'
import { surfaceObservations } from './liveControlModel'
import { findSignal, nodePlaybackStatus, sourceRoleWord, type SessionPlaybackRow } from './nodePlaybackModel'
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
  /**
   * How long ago the values behind `status` were last received. It is neither the age of the report nor of the
   * state: nothing is sent when a node only confirms its values, and any change on a node sends all of them again.
   */
  age: string
  /** Never fold this row, although its status is good. */
  keep?: boolean
}

type Doing = Pick<NightOutputRow, 'status' | 'detail' | 'playing' | 'age' | 'keep'>

/** The coordinator's time, and whether its stream is still telling this page about changes. */
export type OutputClock = {
  nowIso: string | null
  live: boolean
  /** When the stream was last connected, as far as this page saw. */
  lastLiveIso: string | null
}

type Reading =
  | { kind: 'fresh' | 'old'; value: string | number | boolean; age: number | null }
  | { kind: 'none'; state: EvidenceState | null; reason: string | null; age: number | null; expired: boolean }

type Entry = Pick<Evidence, 'value' | 'state' | 'reason' | 'observedAt' | 'collectedAt' | 'validForSeconds'>

const DEFAULT_VALID_SECONDS = 45

/**
 * A connected coordinator says when a value goes stale, but sends nothing for one it only confirms again.
 * So `observedAt` ages while the value is still good, and only a lost stream makes this page expire a report itself.
 */
function sinceConfirmed(atIso: string | null, validForSeconds: number | null, clock: OutputClock): { age: number | null; expired: boolean } {
  const age = ageMs(atIso, clock.nowIso)
  if (clock.live) return { age, expired: false }
  const lost = ageMs(clock.lastLiveIso, clock.nowIso)
  // A node whose clock runs ahead gives a negative age, which says nothing about when it last reported.
  const usable = age !== null && age >= 0 ? age : null
  const since = usable === null ? lost : lost === null ? usable : Math.min(usable, lost)
  const expired = since === null || since > (validForSeconds ?? DEFAULT_VALID_SECONDS) * 1000
  return { age: expired ? since : age, expired }
}

function read(entry: Entry | undefined, clock: OutputClock): Reading {
  if (entry === undefined) return { kind: 'none', state: null, reason: null, age: null, expired: false }
  if (entry.value !== null && (entry.state === 'stale' || entry.state === 'unknown_age')) {
    return { kind: 'old', value: entry.value, age: entry.state === 'stale' ? ageMs(entry.observedAt, clock.nowIso) : null }
  }
  if (entry.value === null || entry.state !== 'current') {
    return { kind: 'none', state: entry.state, reason: entry.reason, ...sinceConfirmed(entry.collectedAt, null, clock) }
  }
  const { age, expired } = sinceConfirmed(entry.observedAt, entry.validForSeconds, clock)
  return { kind: expired ? 'old' : 'fresh', value: entry.value, age }
}

/** A small negative age is ordinary clock difference between a node and the coordinator. */
function durationText(age: number | null): string | null {
  return age === null || age < -CLOCK_SKEW_WARNING_THRESHOLD_MS ? null : formatDuration(Math.max(0, age))
}

function receivedText(age: number | null): string {
  const duration = durationText(age)
  return duration === null ? 'Time not known' : `${duration} ago`
}

const PLAYING: OutputStatus = { kind: 'state', tone: 'good', label: 'Playing', glyph: '▶' }
const STOPPED: OutputStatus = { kind: 'state', tone: 'pending', label: 'Stopped', glyph: '■' }
const FAILED: OutputStatus = { kind: 'state', tone: 'bad', label: 'Failed' }
const UNKNOWN: OutputStatus = { kind: 'state', tone: 'unknown', label: 'Not known' }
const NOT_REACHABLE: OutputStatus = { kind: 'state', tone: 'bad', label: 'Not reachable' }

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
const SESSION_ORDER = ['playing', 'failed', 'unknown', 'restore_pending', 'paused', 'stopping', 'preparing', 'ready', 'stopped', 'completed']

function sessionRank(state: string): number {
  const rank = SESSION_ORDER.indexOf(state)
  return rank === -1 ? SESSION_ORDER.indexOf('unknown') : rank
}

const OPEN_NODE = 'Open the node for details'
const OPEN_RESOLUME = "Check Arena on its own screen, or open this Resolume's settings"

/** Raises a good or idle state to a warning when it has problems, and follows them with what to do. */
function withProblems(status: OutputStatus, problems: readonly string[], action: string): { status: OutputStatus; problems: readonly string[] } {
  if (problems.length === 0 || status.kind === 'absent' || (status.tone !== 'good' && status.tone !== 'pending')) return { status, problems }
  return { status: { kind: 'state', tone: 'warn', label: `${status.label}, check` }, problems: [...problems, action] }
}

function sentences(...parts: readonly (string | null)[]): string | null {
  const kept = parts.filter((part): part is string => part !== null && part !== '')
  return kept.length === 0 ? null : kept.map((part) => (/[.!?]$/.test(part) ? part : `${part}.`)).join(' ')
}

function capitalized(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

function notReporting(detail: string): Doing {
  return { status: { kind: 'absent', absence: 'unobserved', label: 'Not reporting' }, detail: sentences(detail), playing: null, age: 'No report' }
}

function oldReport(last: string | null, age: number | null): Doing {
  return {
    status: { kind: 'absent', absence: 'stale', label: 'Old report' },
    detail: last === null ? null : sentences(`Last reported: ${last}`),
    playing: null,
    age: receivedText(age),
  }
}

/** A signal with no value. A failed read is not the same as one that was never collected. */
function noValue(reading: Extract<Reading, { kind: 'none' }>, fallback: string): Doing {
  if (reading.state === 'collection_failed') {
    if (reading.expired) return oldReport('collection failed', reading.age)
    return { status: { kind: 'absent', absence: 'failed', label: EVIDENCE_LABEL.collection_failed }, detail: sentences(reading.reason), playing: null, age: receivedText(reading.age) }
  }
  if (reading.state === 'unsupported') {
    return { ...notReporting(reading.reason ?? fallback), status: { kind: 'absent', absence: 'unavailable', label: EVIDENCE_LABEL.unsupported } }
  }
  return notReporting(reading.reason ?? fallback)
}

/** Adds that the node is offline, which explains a missing or old report. */
function withNode(doing: Doing, node: Node): Doing {
  if (doing.status.kind !== 'absent' || node.controlPlane.state !== 'offline') return doing
  return { ...doing, detail: sentences('This node is offline', doing.detail) }
}

const NO_NODE = 'The coordinator has no report from this node.'

/** The node's text for a signal, whatever its age, or null when it has none. */
function textOf(entry: Entry | undefined): string | null {
  return entry === undefined || entry.value === null || entry.value === '' ? null : String(entry.value)
}

type SessionReading = { row: SessionPlaybackRow; role: string; state: string; item: string | null; fault: string | null; faulted: boolean; age: number | null; old: boolean }

function sessionReadings(node: Node, rows: readonly SessionPlaybackRow[], clock: OutputClock): SessionReading[] {
  return rows.map((row) => {
    const signal = (name: string) => findSignal(node.audio, 'audio_session', row.sessionId, name)
    const state = read(signal('audio_session.state'), clock)
    // The node sets this when it repeats what it last knew instead of a new reading.
    const repeated = signal('audio_session.stale')?.value === true
    const role = textOf(signal('audio_session.source_role'))
    const fault = textOf(signal('audio_session.fault.kind'))
    return {
      row,
      role: capitalized(role === null ? `session ${row.sessionId}` : sourceRoleWord(role)),
      state: state.kind === 'none' ? 'unknown' : String(state.value),
      item: textOf(signal('audio_session.playlist.item_id')),
      fault: textOf(signal('audio_session.fault.reason')),
      faulted: fault !== null && fault !== 'none',
      age: state.age,
      old: state.kind === 'old' || (state.kind === 'none' && state.expired) || repeated,
    }
  })
}

function lastKnownText(session: SessionReading): string {
  const word = (SESSION_STATUS[session.state]?.label ?? UNKNOWN.label).toLowerCase()
  return session.item === null ? word : `${word} ${session.item}`
}

function because(fact: string, reason: string | null): string {
  return reason === null ? fact : `${fact}: ${reason}`
}

/** What is wrong with one session, or null. */
function sessionProblem(session: SessionReading): string | null {
  if (session.old) return `${session.role} has an old report, last ${lastKnownText(session)}`
  if (session.state === 'failed') return because(`${session.role} failed`, session.fault)
  if (session.faulted) return because(`${session.role} reports a fault`, session.fault)
  if (session.state === 'restore_pending') return `${session.role} is waiting to resume`
  return SESSION_STATUS[session.state] === undefined ? `${session.role} is in a state that is not known` : null
}

function gainOf(node: Node, session: SessionReading, clock: OutputClock): number | null {
  const gain = read(findSignal(node.audio, 'audio_session', session.row.sessionId, 'audio_session.gain.effective'), clock)
  return gain.kind === 'fresh' && typeof gain.value === 'number' ? gain.value : null
}

/** The gain of a muted session, and where fades start and end. Silent, but not a fault. */
const SILENCE_FLOOR_DB = -60

function playingSessionDetail(node: Node, session: SessionReading, clock: OutputClock): string {
  const position = session.row.position.kind === 'value' ? ` at ${session.row.position.value.text}` : ''
  const gain = gainOf(node, session, clock)
  return `${session.role}${position}${gain === null ? '' : `, gain ${gain.toFixed(1)} dB`}`
}

function longest(ages: readonly (number | null)[]): number | null {
  const known = ages.filter((age): age is number => age !== null)
  return known.length === 0 ? null : Math.max(...known)
}

/** What is wrong with a node-level audio part whose good value is "usable", or null. */
function partProblem(part: Reading, name: string, reason: string | null): string | null {
  if (part.kind === 'none') return part.state === 'collection_failed' ? because(`${name} could not be checked`, part.reason) : `${name} has not been reported`
  if (part.kind === 'old') return `${name} has an old report`
  return part.value === 'usable' ? null : because(`${name} is not available`, reason)
}

function engineFault(node: Node): string {
  return because('The audio engine is not available', textOf(findSignal(node.audio, 'node', node.nodeId, 'node.audio.engine.reason')))
}

/** The engine's failure when the last report, now old, still had one. */
function oldEngineFault(engine: Reading, node: Node): string | null {
  return engine.kind === 'old' && engine.value === 'unavailable' ? engineFault(node) : null
}

function audioDoing(node: Node, clock: OutputClock, nowMs: number): Doing {
  const nodeSignal = (name: string) => findSignal(node.audio, 'node', node.nodeId, name)
  // The engine is checked on every report. The program output is only checked when the agent starts.
  const engine = read(nodeSignal('node.audio.engine.state'), clock)
  const program = read(nodeSignal('node.audio.program.state'), clock)
  if (engine.kind === 'fresh' && engine.value === 'unavailable') {
    return { status: FAILED, detail: sentences(engineFault(node)), playing: null, age: receivedText(engine.age) }
  }

  const sessions = sessionReadings(node, nodePlaybackStatus(node, nowMs).sessions, clock).sort((a, b) => sessionRank(a.state) - sessionRank(b.state))
  const current = sessions.filter((session) => !session.old)
  const parts = [partProblem(engine, 'The audio engine', null), partProblem(program, 'Program output', textOf(nodeSignal('node.audio.device.reason')))]
  const problemsBeside = (lead: SessionReading | null) => [...parts, ...sessions.filter((session) => session !== lead).map(sessionProblem)].filter((problem): problem is string => problem !== null)

  const playing = current.filter((session) => session.state === 'playing')
  if (playing.length > 0) {
    const items = playing.map((session) => session.item).filter((item): item is string => item !== null)
    const { status, problems } = withProblems(PLAYING, problemsBeside(null), OPEN_NODE)
    return {
      status,
      detail: sentences(...problems, ...playing.map((session) => playingSessionDetail(node, session, clock))),
      playing: items.length === 0 ? null : items.join(', '),
      age: receivedText(longest(playing.map((session) => session.age))),
      keep: playing.every((session) => (gainOf(node, session, clock) ?? 0) <= SILENCE_FLOOR_DB),
    }
  }
  if (program.kind === 'fresh' && program.value === 'unavailable') {
    return { status: FAILED, detail: sentences(...problemsBeside(null)), playing: null, age: receivedText(program.age) }
  }
  // An old session may still be playing, so nothing newer can call this output stopped.
  const lastKnown = sessions.find((session) => session.old)
  if (lastKnown !== undefined) {
    const failures = current.filter((session) => session.state === 'failed' || session.faulted).map(sessionProblem)
    const doing = oldReport(lastKnownText(lastKnown), lastKnown.age)
    return { ...doing, detail: sentences(doing.detail, oldEngineFault(engine, node), ...failures) }
  }
  const lead = current[0]
  if (lead !== undefined) {
    const own = lead.state === 'failed' || lead.faulted ? sessionProblem(lead) : null
    const found = [own, ...problemsBeside(lead)].filter((problem): problem is string => problem !== null)
    const { status, problems } = withProblems(SESSION_STATUS[lead.state] ?? UNKNOWN, found, OPEN_NODE)
    return {
      status,
      detail: sentences(...problems, own === null ? lead.role : null),
      playing: SESSION_STATUS[lead.state] === STOPPED ? null : lead.item,
      age: receivedText(lead.age),
    }
  }
  for (const part of [engine, program]) if (part.kind === 'none') return noValue(part, 'This node has not reported its audio.')
  for (const part of [engine, program]) {
    if (part.kind !== 'old') continue
    const doing = oldReport('no audio session running', part.age)
    return { ...doing, detail: sentences(doing.detail, oldEngineFault(engine, node)) }
  }
  return { status: STOPPED, detail: 'No audio session is running.', playing: null, age: receivedText(engine.age) }
}

const TIMECODE_STATUS: Record<string, OutputStatus> = {
  running: { kind: 'state', tone: 'good', label: 'Running', glyph: '▶' },
  stopped: STOPPED,
  failed: FAILED,
  unsupported: { kind: 'state', tone: 'bad', label: 'Not supported' },
}

function timecodeDoing(node: Node, clock: OutputClock, nowMs: number): Doing {
  const nodeSignal = (name: string) => findSignal(node.audio, 'node', node.nodeId, name)
  const state = read(nodeSignal('node.audio.ltc.generator.state'), clock)
  if (state.kind === 'none') return noValue(state, 'This node has not reported its timecode.')
  const word = String(state.value)
  const engine = read(nodeSignal('node.audio.engine.state'), clock)
  if (state.kind === 'old') {
    const doing = oldReport((TIMECODE_STATUS[word]?.label ?? UNKNOWN.label).toLowerCase(), state.age)
    return { ...doing, detail: sentences(doing.detail, oldEngineFault(engine, node)) }
  }
  const age = receivedText(state.age)
  if ((word === 'running' || word === 'stopped') && engine.kind === 'fresh' && engine.value === 'unavailable') {
    return { status: FAILED, detail: sentences(engineFault(node)), playing: null, age }
  }
  const reason = read(nodeSignal('node.audio.ltc.generator.reason'), clock)
  const rate = read(nodeSignal('node.audio.ltc.frame_rate'), clock)
  const timecode = nodePlaybackStatus(node, nowMs).ltcTimecode
  const running = word === 'running'
  return {
    status: TIMECODE_STATUS[word] ?? UNKNOWN,
    detail: running ? (rate.kind === 'fresh' ? `${String(rate.value)} fps.` : null) : sentences(reason.kind === 'fresh' ? String(reason.value) : null),
    playing: running && timecode.kind === 'value' ? timecode.value.text : null,
    age,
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

function surfaceDoing(observations: readonly Evidence[], clock: OutputClock): Doing {
  const signal = (name: string) => read(observations.find((entry) => entry.signal === name), clock)
  const pipeline = signal('surface.pipeline.state')
  if (pipeline.kind === 'none') return noValue(pipeline, 'This surface has not reported.')
  if (pipeline.kind === 'old') {
    const last = describeSurfaceOutput(observations)
    return oldReport(`${last.label.toLowerCase()}${last.playing === null ? '' : ` ${last.playing}`}`, pipeline.age)
  }
  const output = describeSurfaceOutput(observations.filter((entry) => read(entry, clock).kind === 'fresh'))
  const age = receivedText(pipeline.age)
  if (pipeline.value !== 'running') {
    const word = PIPELINE_STATUS[String(pipeline.value)]
    return { status: word === undefined ? UNKNOWN : { kind: 'state', tone: output.tone, ...word }, detail: sentences(output.detail), playing: null, age }
  }
  // A running pipeline whose output is not reported may be drawing anything.
  const unreported = signal('surface.output.mode').kind === 'fresh' ? [] : ['What it is drawing is not reported']
  const drawing: OutputStatus =
    output.playing !== null
      ? PLAYING
      : output.tone === 'good'
        ? { kind: 'state', tone: 'good', label: 'Running' }
        : output.tone === 'warn'
          ? { kind: 'state', tone: 'warn', label: 'Wrong content' }
          : FAILED
  const { status, problems } = withProblems(drawing, unreported, OPEN_NODE)
  return { status, detail: problems.length > 0 ? sentences(...problems) : sentences(output.label, output.detail), playing: output.playing, age }
}

function asOf(age: number | null): string {
  const duration = durationText(age)
  return duration === null ? 'When last read' : `As of ${duration} ago`
}

/** Whether the loaded composition was the expected one, dated like the layers. */
function compositionProblem(instance: ResolumeInstance, clock: OutputClock): string | null {
  const identified = read(findResolumeSignal(instance, 'resolume.composition.identified'), clock)
  if (identified.kind === 'none' || !String(identified.value).startsWith('not_identified')) return null
  return `${asOf(identified.age)}, the loaded composition was not the expected one`
}

/** The layers as they were when Arena's composition was last read, always with that age: Arena may have changed since. */
function resolumeLayers(instance: ResolumeInstance, clock: OutputClock): { facts: string[]; problems: string[]; keep: boolean } {
  const layers = groupLayerReadiness(instance).map((layer) => ({ clip: read(layer.activeClip, clock), ready: textOf(layer.ready) }))
  const known = layers.flatMap(({ clip, ready }) => (clip.kind === 'none' ? [] : [{ clip: String(clip.value), age: clip.age, ready, old: clip.kind === 'old' }]))
  const unread = layers.flatMap(({ clip }) => (clip.kind === 'none' ? [clip] : []))
  const failed = unread.filter((clip) => clip.state === 'collection_failed')
  const problems = failed.length === 0 ? [] : [because(`${failed.length} of ${layers.length} layers could not be read`, failed[0]?.reason ?? null)]
  if (known.length === 0) {
    const reason = unread[0]?.reason ?? findResolumeSignal(instance, 'resolume.composition.identified')?.reason ?? null
    return { facts: failed.length > 0 ? [] : [because('Its layers have not been read', reason)], problems, keep: false }
  }
  const showing = known.filter((layer) => !layer.clip.startsWith('none'))
  const withReadiness = (word: string) => showing.filter((layer) => layer.ready?.startsWith(word) === true).length
  const blocked = withReadiness('not_ready')
  const unclear = withReadiness('unknown')
  const when = asOf(longest(known.map((layer) => layer.age)))
  if (blocked > 0) problems.push(`${when}, ${blocked} of ${showing.length} layers with a clip could not be seen, because the layer or its group was bypassed or faded out`)
  const clips = showing.length === 0 ? '' : `: ${showing.map((layer) => layer.clip).join(', ')}`
  const facts = [`${when}, ${showing.length} of ${known.length} layers had a clip${clips}`]
  if (unclear > 0) facts.push(`${when}, it was not known whether ${unclear} of ${showing.length} layers with a clip could be seen`)
  return { facts, problems, keep: unclear > 0 || known.some((layer) => layer.old) }
}

function resolumeDoing(instance: ResolumeInstance, clock: OutputClock): Doing {
  const reachable = read(findResolumeSignal(instance, 'resolume.reachable'), clock)
  if (reachable.kind === 'none') {
    if (reachable.state !== 'collection_failed') return noValue(reachable, 'Resolume has not reported.')
    if (reachable.expired) return oldReport('not reachable', reachable.age)
    return { status: NOT_REACHABLE, detail: sentences(reachable.reason), playing: null, age: receivedText(reachable.age) }
  }
  if (reachable.kind === 'old') return oldReport(reachable.value === true ? 'answering' : 'not reachable', reachable.age)
  const age = receivedText(reachable.age)
  if (reachable.value !== true) return { status: NOT_REACHABLE, detail: null, playing: null, age }
  const layers = resolumeLayers(instance, clock)
  const composition = compositionProblem(instance, clock)
  const found = composition === null ? layers.problems : [composition, ...layers.problems]
  const { status, problems } = withProblems({ kind: 'state', tone: 'good', label: 'Answering' }, found, OPEN_RESOLUME)
  return {
    status,
    detail: sentences(...problems, ...layers.facts),
    playing: null,
    age,
    keep: layers.keep,
  }
}

/** An output nobody configured is listed once it has reported, and stays when that report goes old or fails. */
function hasReported(doing: Doing): boolean {
  return doing.status.kind !== 'absent' || doing.status.absence !== 'unobserved'
}

function nodeLink(nodeId: string): string {
  return `/monitor/fleet/node/${encodeURIComponent(nodeId)}`
}

/** One row per configured output, plus any other output that is reporting, from what was reported and never from a command. */
export function nightOutputRows(model: Model, configured: ConfiguredOutputs, clock: OutputClock): NightOutputRow[] {
  const nowMs = clock.nowIso === null ? Date.now() : Date.parse(clock.nowIso)
  const nodes = new Map(model.nodes.map((node) => [node.nodeId, node]))
  const nodeName = (id: string) => nodes.get(id)?.label ?? id
  const fromNode = (id: string, describe: (node: Node) => Doing): Doing => {
    const node = nodes.get(id)
    return node === undefined ? notReporting(NO_NODE) : withNode(describe(node), node)
  }

  const audioRow = (id: string, doing: Doing): NightOutputRow => ({ key: `audio:${id}`, name: 'Program audio', where: nodeName(id), to: nodeLink(id), ...doing })
  const audioConfigured = configured.audioNodes.items ?? []
  const audio = audioConfigured.map((summary) => audioRow(summary.id, fromNode(summary.id, (node) => audioDoing(node, clock, nowMs))))
  for (const node of model.nodes) {
    if (audioConfigured.some((summary) => summary.id === node.nodeId)) continue
    const doing = withNode(audioDoing(node, clock, nowMs), node)
    // A node with a sound card but no audio settings is not an output until it holds a session.
    const holdsSession = nodePlaybackStatus(node, nowMs).sessions.length > 0
    const mayBeOutput = configured.audioNodes.items === null && findSignal(node.audio, 'node', node.nodeId, 'node.audio.program.state')?.value === 'usable'
    if ((holdsSession || mayBeOutput) && hasReported(doing)) audio.push(audioRow(node.nodeId, doing))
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
    surfaceRow(surface.node, surface.id, surface.name === '' ? surface.id : surface.name, fromNode(surface.node, (node) => surfaceDoing(surfaceObservations(node).get(surface.id) ?? [], clock))),
  )
  for (const node of model.nodes) {
    for (const [id, observations] of surfaceObservations(node)) {
      if (surfacesConfigured.some((surface) => surface.id === id && surface.node === node.nodeId)) continue
      const doing = withNode(surfaceDoing(observations, clock), node)
      if (hasReported(doing)) video.push(surfaceRow(node.nodeId, id, id, doing))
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
  const timecode = timecodeConfigured.map((summary) => timecodeRow(summary.id, fromNode(summary.id, (node) => timecodeDoing(node, clock, nowMs)), summary.ltcChannel))
  for (const node of model.nodes) {
    if (timecodeConfigured.some((summary) => summary.id === node.nodeId)) continue
    const state = findTimecodeState(node.audio, node.nodeId)
    // Every node without a timecode output says "unsupported", and "stopped" is its idle state.
    const hasOutput = state === 'running' || state === 'failed' || (configured.audioNodes.items === null && state === 'stopped')
    const doing = withNode(timecodeDoing(node, clock, nowMs), node)
    if (hasOutput && hasReported(doing)) timecode.push(timecodeRow(node.nodeId, doing))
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
    return resolumeRow(id, instance === undefined ? notReporting('The coordinator has no report from this Resolume.') : resolumeDoing(instance, clock))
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
  return row.keep === true || row.status.kind === 'absent' || row.status.tone === 'bad' || row.status.tone === 'warn' || row.status.tone === 'unknown'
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

/** "9 playing · 2 stopped": what a group of rows is doing, by state word. */
export function outputStateCounts(rows: readonly NightOutputRow[]): string {
  const counts = new Map<string, number>()
  for (const row of rows) counts.set(row.status.label, (counts.get(row.status.label) ?? 0) + 1)
  return [...counts].map(([label, count]) => `${count} ${label.toLowerCase()}`).join(' · ')
}
