import { describe, expect, it } from 'vitest'
import type { AudioNodeSummary, EvidenceState, Model, Node } from '../api'
import { initialModel } from '../api/domain'
import { makeNode, makeResolumeInstance } from '../api/test-support/fixtures'
import { configurationNotes, foldOutputRows, nightOutputRows, outputStateCounts, type ConfiguredOutputs, type NightOutputRow, type OutputClock } from './showNightOutputsModel'

const NOW = '2026-08-28T21:07:00Z'
const before = (seconds: number) => new Date(Date.parse(NOW) - seconds * 1000).toISOString()

type Options = { state?: EvidenceState; age?: number; reason?: string | null; validFor?: number | null }

function signal(kind: string, id: string, name: string, value: unknown, { state = 'current', age = 2, reason = null, validFor = 45 }: Options = {}) {
  return { resource: { kind, id }, signal: name, value, unit: null, state, reason, observedAt: before(age), collectedAt: before(age), source: 'test', quality: 'direct', validForSeconds: validFor } as never
}

/** What a node reports about its audio parts on every report: a working engine, and the given program output. */
const program = (id: string, value: unknown = 'usable', options?: Options) => signal('node', id, 'node.audio.program.state', value, options)
const engine = (id: string, value: unknown = 'usable', options?: Options) => signal('node', id, 'node.audio.engine.state', value, options)

function audioSession(id: string, state: string, item: string | null, options?: Options) {
  return [
    signal('audio_session', id, 'audio_session.state', state, options),
    signal('audio_session', id, 'audio_session.source_role', 'cue', options),
    ...(item === null ? [] : [signal('audio_session', id, 'audio_session.playlist.item_id', item, options)]),
  ]
}

const timecode = (id: string, state: string | null, options?: Options) => signal('node', id, 'node.audio.ltc.generator.state', state, options)

function surface(id: string, pipeline: unknown, mode: string | null, options?: Options) {
  return [
    signal('surface', id, 'surface.pipeline.state', pipeline, options),
    ...(mode === null ? [] : [signal('surface', id, 'surface.output.mode', mode, options), signal('surface', id, 'surface.content.fseq_filename', 'carol.fseq', options)]),
  ]
}

const audioNode = (id: string, ltcChannel?: number): AudioNodeSummary => ({ id, label: 'hw:0', programChannels: [1, 2], currentRevision: 1, updatedAt: NOW, ...(ltcChannel === undefined ? {} : { ltcChannel }) })
const list = <T,>(items: readonly T[] | null, error: string | null = null) => ({ items, error })
const configured = (over: Partial<ConfiguredOutputs> = {}): ConfiguredOutputs => ({ audioNodes: list([]), surfaces: list([]), resolume: list([]), ...over })
const model = (over: Partial<Model>): Model => ({ ...initialModel(), ...over })

const LIVE: OutputClock = { nowIso: NOW, live: true, lastLiveIso: NOW }
const lostFor = (seconds: number): OutputClock => ({ nowIso: NOW, live: false, lastLiveIso: before(seconds) })

function rows(over: Partial<Model>, config: Partial<ConfiguredOutputs> = {}, clock: OutputClock = LIVE): NightOutputRow[] {
  return nightOutputRows(model(over), configured(config), clock)
}

function only(result: NightOutputRow[]): NightOutputRow {
  expect(result).toHaveLength(1)
  return result[0]!
}

const audioRow = (audio: unknown[], over: Partial<Node> = {}, clock?: OutputClock) => only(rows({ nodes: [makeNode('a', { audio: audio as never, ...over })] }, { audioNodes: list([audioNode('a')]) }, clock))
const isFolded = (row: NightOutputRow) => foldOutputRows([...Array.from({ length: 8 }, (_, index) => ({ ...row, key: `ok${index}`, status: { kind: 'state', tone: 'good', label: 'Playing' } as const, keep: false })), row]).folded.includes(row)

describe('program audio', () => {
  it.each([
    ['playing', 'Playing', 'good'],
    ['paused', 'Paused', 'warn'],
    ['stopped', 'Stopped', 'pending'],
    ['failed', 'Failed', 'bad'],
    ['unknown', 'Not known', 'unknown'],
  ])('shows a %s session as %s', (state, label, tone) => {
    expect(audioRow([engine('a'), program('a'), ...audioSession('s', state, 'carol')]).status).toMatchObject({ kind: 'state', label, tone })
  })

  it('names what is playing, where it is, its gain, and how long nothing changed', () => {
    const row = audioRow([
      engine('a'),
      program('a'),
      ...audioSession('s', 'playing', 'carol'),
      signal('audio_session', 's', 'audio_session.position_ms', 60_000),
      signal('audio_session', 's', 'audio_session.gain.effective', -6),
    ])
    expect(row).toMatchObject({ playing: 'carol', detail: 'Cue at 1:02.0, gain -6.0 dB.', age: '2.0 s ago' })
  })

  it('says stopped only when a fresh report names no session', () => {
    expect(audioRow([engine('a'), program('a')])).toMatchObject({ status: { label: 'Stopped' }, detail: 'No audio session is running.' })
    expect(audioRow([engine('a', 'usable', { state: 'stale', age: 300 }), program('a', 'usable', { state: 'stale', age: 300 })]).status).toMatchObject({ kind: 'absent', label: 'Old report' })
  })

  it('shows an output the node cannot use as failed, with the reason', () => {
    const row = audioRow([engine('a'), program('a', 'unavailable'), signal('node', 'a', 'node.audio.device.reason', 'No sound card found.')])
    expect(row).toMatchObject({ status: { label: 'Failed' }, detail: 'Program output is not available: No sound card found.' })
  })

  it('marks an old report old instead of showing its last value as current', () => {
    const row = audioRow([engine('a'), program('a'), ...audioSession('s', 'playing', 'carol', { state: 'stale', age: 300 })])
    expect(row).toMatchObject({ status: { kind: 'absent', absence: 'stale', label: 'Old report' }, playing: null, detail: 'Last reported: playing carol.', age: '5 m ago' })
  })

  it('keeps a report the connected coordinator still calls current, however long nothing changed', () => {
    const row = audioRow([engine('a'), program('a'), ...audioSession('s', 'playing', 'carol', { age: 600 })])
    expect(row).toMatchObject({ status: { label: 'Playing' }, age: '10 m ago' })
  })

  it('turns a report old itself only once the stream has been lost for longer than the report is good for', () => {
    const audio = [engine('a', 'usable', { age: 600 }), program('a', 'usable', { age: 600 }), ...audioSession('s', 'playing', 'carol', { age: 600 })]
    expect(audioRow(audio, {}, lostFor(10)).status.label).toBe('Playing')
    expect(audioRow(audio, {}, lostFor(60))).toMatchObject({ status: { label: 'Old report' }, age: '1 m ago' })
    expect(audioRow(audio, {}, { nowIso: NOW, live: false, lastLiveIso: null }).status.label).toBe('Old report')
  })

  it('shows no made-up time when the time is not known', () => {
    const row = audioRow([engine('a'), program('a'), { ...(signal('audio_session', 's', 'audio_session.state', 'playing') as object), observedAt: null }])
    expect(row).toMatchObject({ status: { label: 'Playing' }, age: 'Time not known' })
  })

  it('shows a dead audio engine as failed, whatever else the node says', () => {
    const dead = [engine('a', 'unavailable'), signal('node', 'a', 'node.audio.engine.reason', 'The device went away.'), program('a')]
    for (const audio of [dead, [...dead, ...audioSession('s', 'playing', 'carol')]]) {
      expect(audioRow(audio)).toMatchObject({ status: { label: 'Failed', tone: 'bad' }, detail: 'The audio engine is not available: The device went away.' })
    }
  })

  it.each([
    ['a failed session', [program('a'), ...audioSession('x', 'failed', null)], 'Cue failed.'],
    ['an old session', [program('a'), ...audioSession('x', 'playing', 'wizards', { state: 'stale', age: 300 })], 'Cue has an old report, last playing wizards.'],
    ['a session fault', [program('a'), ...audioSession('x', 'ready', null), signal('audio_session', 'x', 'audio_session.fault.kind', 'other')], 'Cue reports a fault.'],
    ['a session waiting to resume', [program('a'), ...audioSession('x', 'restore_pending', null)], 'Cue is waiting to resume.'],
    ['an output that is not available', [program('a', 'unavailable')], 'Program output is not available.'],
    ['an output that could not be checked', [program('a', null, { state: 'collection_failed', reason: 'No answer.' })], 'Program output could not be checked: No answer.'],
  ])('warns about %s behind a playing session, and never folds it', (_, extra, problem) => {
    const row = audioRow([engine('a'), ...extra, ...audioSession('bed', 'playing', 'carol')])
    expect(row.status).toMatchObject({ kind: 'state', tone: 'warn', label: 'Playing, check' })
    expect(row.detail).toContain(`${problem} Open the node for details.`)
    expect(isFolded(row)).toBe(false)
  })

  it.each([
    ['muted', 'none'],
    ['at the start of a fade-in', 'in_progress'],
  ])('keeps a bed that is %s at -60 dB plain Playing, and in view', (_, fade) => {
    const bed = (gain: number) => audioRow([engine('a'), program('a'), ...audioSession('bed', 'playing', 'carol'), signal('audio_session', 'bed', 'audio_session.gain.effective', gain), signal('audio_session', 'bed', 'audio_session.fade.state', fade)])
    expect(bed(-60)).toMatchObject({ status: { label: 'Playing', tone: 'good' }, detail: 'Cue, gain -60.0 dB.' })
    expect(isFolded(bed(-60))).toBe(false)
    expect(isFolded(bed(-30))).toBe(true)
  })

  it('turns old after the stream is lost when the clock of the node runs ahead', () => {
    const ahead = { age: -600 }
    const audio = [engine('a', 'usable', ahead), program('a', 'usable', ahead), ...audioSession('s', 'playing', 'carol', ahead)]
    expect(audioRow(audio, {}, lostFor(10)).status.label).toBe('Playing')
    expect(audioRow(audio, {}, lostFor(120))).toMatchObject({ status: { label: 'Old report' }, age: '2 m ago' })
  })

  it('keeps the failure of a dead engine once its report is old', () => {
    const old: Options = { state: 'stale', age: 300 }
    const dead = [engine('a', 'unavailable', old), signal('node', 'a', 'node.audio.engine.reason', 'The device went away.', old), program('a', 'usable', old)]
    const fault = 'The audio engine is not available: The device went away.'
    expect(audioRow(dead)).toMatchObject({ status: { label: 'Old report' }, detail: `Last reported: no audio session running. ${fault}` })
    expect(audioRow([...dead, ...audioSession('s', 'playing', 'carol', old)]).detail).toBe(`Last reported: playing carol. ${fault}`)
  })

  it('leaves a healthy playing row green, and lets it fold', () => {
    const row = audioRow([engine('a'), program('a'), ...audioSession('bed', 'playing', 'carol'), ...audioSession('x', 'stopped', null)])
    expect(row.status).toMatchObject({ label: 'Playing', tone: 'good' })
    expect(isFolded(row)).toBe(true)
  })

  it('shows a failed collection as failed, not as never collected', () => {
    const row = audioRow([engine('a'), program('a', null, { state: 'collection_failed', reason: 'No answer.' })])
    expect(row).toMatchObject({ status: { absence: 'failed', label: 'Collection failed' }, detail: 'No answer.' })
  })

  it('does not call an output stopped while one session is old', () => {
    const row = audioRow([engine('a'), program('a'), ...audioSession('bed', 'stopped', null), ...audioSession('s', 'playing', 'carol'), signal('audio_session', 's', 'audio_session.stale', true)])
    expect(row.status.label).toBe('Old report')
  })

  it('shows a configured node that never reported, or is not in the fleet, as not reporting', () => {
    expect(audioRow([])).toMatchObject({ status: { absence: 'unobserved', label: 'Not reporting' }, age: 'No report' })
    expect(audioRow([], { controlPlane: { state: 'offline', reason: null } }).detail).toBe('This node is offline. This node has not reported its audio.')
    expect(only(rows({}, { audioNodes: list([audioNode('gone')]) }))).toMatchObject({ where: 'gone', status: { label: 'Not reporting' } })
  })

  it('gives each of two nodes its own row and link', () => {
    const nodes = [makeNode('a', { label: 'Garage', audio: [engine('a'), program('a'), ...audioSession('s', 'playing', 'carol')] }), makeNode('b', { audio: [engine('b'), program('b')] })]
    const result = rows({ nodes }, { audioNodes: list([audioNode('a'), audioNode('b')]) })
    expect(result.map((row) => [row.where, row.to, row.status.label])).toEqual([
      ['Garage', '/monitor/fleet/node/a', 'Playing'],
      ['b', '/monitor/fleet/node/b', 'Stopped'],
    ])
  })
})

describe('timecode', () => {
  const row = (audio: unknown[], clock?: OutputClock) => rows({ nodes: [makeNode('a', { audio: audio as never })] }, { audioNodes: list([audioNode('a', 3)]) }, clock).find((entry) => entry.key.startsWith('timecode'))!

  it('shows the timecode and rate while it runs', () => {
    const running = row([timecode('a', 'running'), signal('node', 'a', 'node.audio.ltc.timecode', '01:00:02:10'), signal('node', 'a', 'node.audio.ltc.frame_rate', '25')])
    expect(running).toMatchObject({ name: 'Timecode ch 3', status: { label: 'Running' }, playing: '01:00:02:10', detail: '25 fps.' })
  })

  it.each([
    ['stopped', 'Stopped', 'pending'],
    ['failed', 'Failed', 'bad'],
    ['unsupported', 'Not supported', 'bad'],
  ])('shows %s with its reason', (state, label, tone) => {
    expect(row([timecode('a', state), signal('node', 'a', 'node.audio.ltc.generator.reason', 'Because.')])).toMatchObject({ status: { label, tone }, detail: 'Because.', playing: null })
  })

  it('separates an old report and no report from stopped', () => {
    expect(row([timecode('a', 'running', { state: 'stale', age: 90 })])).toMatchObject({ status: { label: 'Old report' }, playing: null, detail: 'Last reported: running.' })
    expect(row([]).status.label).toBe('Not reporting')
  })

  it('trusts the connected coordinator, and fails with a dead engine', () => {
    expect(row([timecode('a', 'stopped', { age: 600 })])).toMatchObject({ status: { label: 'Stopped' }, age: '10 m ago' })
    expect(row([timecode('a', 'stopped', { age: 600 })], lostFor(60)).status.label).toBe('Old report')
    expect(row([engine('a', 'unavailable'), timecode('a', 'stopped')]).status.label).toBe('Failed')
    const old: Options = { state: 'stale', age: 300 }
    expect(row([engine('a', 'unavailable', old), timecode('a', 'stopped', old)])?.detail).toBe('Last reported: stopped. The audio engine is not available.')
    expect(row([timecode('a', null, { state: 'collection_failed', reason: 'No answer.' })]).status).toMatchObject({ absence: 'failed' })
  })

  it('has no row for a node with no timecode channel, which reports unsupported', () => {
    expect(rows({ nodes: [makeNode('a', { audio: [engine('a'), program('a'), timecode('a', 'unsupported')] })] }, { audioNodes: list([audioNode('a')]) }).map((entry) => entry.name)).toEqual(['Program audio'])
  })
})

describe('video surfaces', () => {
  const wall = { id: 'wall', name: 'House wall', node: 'p' }
  const row = (render: unknown[], clock?: OutputClock) => only(rows({ nodes: [makeNode('p', { render: render as never })] }, { surfaces: list([wall]) }, clock))

  it.each([
    ['running', 'content', 'Playing', 'good'],
    ['running', 'blackout', 'Running', 'good'],
    ['running', 'stale', 'Wrong content', 'warn'],
    ['running', null, 'Running, check', 'warn'],
    ['running', 'failure', 'Failed', 'bad'],
    ['stopped', null, 'Stopped', 'bad'],
    ['failed', null, 'Failed', 'bad'],
    ['something-new', null, 'Not known', 'unknown'],
  ])('shows a %s pipeline in mode %s as %s', (pipeline, mode, label, tone) => {
    expect(row(surface('wall', pipeline, mode)).status).toMatchObject({ kind: 'state', label, tone })
  })

  it('names the sequence it draws', () => {
    expect(row(surface('wall', 'running', 'content'))).toMatchObject({ name: 'House wall', playing: 'carol.fseq' })
  })

  it('separates an old report and no report', () => {
    expect(row(surface('wall', 'running', 'content', { state: 'stale', age: 120 }))).toMatchObject({ status: { label: 'Old report' }, playing: null, detail: 'Last reported: drawing carol.fseq.' })
    expect(row([]).status.label).toBe('Not reporting')
  })

  it('trusts the connected coordinator, and separates a failed collection from none', () => {
    expect(row(surface('wall', 'running', 'idle', { age: 600 }))).toMatchObject({ status: { label: 'Running', tone: 'good' }, age: '10 m ago' })
    expect(row(surface('wall', 'running', 'idle', { age: 600 }), lostFor(60)).status.label).toBe('Old report')
    const failed = [signal('surface', 'wall', 'surface.pipeline.state', null, { state: 'collection_failed', reason: 'No answer.', age: 600 })]
    expect(row(failed)).toMatchObject({ status: { kind: 'absent', absence: 'failed', label: 'Collection failed' }, detail: 'No answer.' })
    expect(row(failed, lostFor(60)).status.label).toBe('Old report')
  })

  it('keeps the configured row when the surface reports from another node', () => {
    const result = rows({ nodes: [makeNode('q', { render: surface('wall', 'running', 'content') })] }, { surfaces: list([wall]) })
    expect(result.map((entry) => [entry.where, entry.status.label])).toEqual([
      ['p', 'Not reporting'],
      ['q', 'Playing'],
    ])
  })
})

describe('Resolume', () => {
  const reach = (value: unknown, options?: Options) => signal('resolume', 'arena', 'resolume.reachable', value, options)
  const clip = (layer: string, value: unknown, options: Options = {}) => signal('resolume', 'arena', `resolume.layer.${layer}.active_clip`, value, { validFor: 900, ...options })
  const row = (observations: unknown[], clock?: OutputClock) => only(rows({ resolume: [makeResolumeInstance('arena', { observations: observations as never })] }, { resolume: list([{ id: 'arena' }]) }, clock))
  const ready = (layer: string, value: string, options: Options = {}) => signal('resolume', 'arena', `resolume.layer.${layer}.ready`, value, { validFor: 900, ...options })

  const identified = (value: string, options: Options = {}) => signal('resolume', 'arena', 'resolume.composition.identified', value, { validFor: 900, ...options })

  it('says when it was not known whether a clip could be seen, and does not fold it', () => {
    const unclear = row([reach(true), identified('identified'), clip('1', 'id 44'), ready('1', 'unknown: master not read')])
    expect(unclear).toMatchObject({ status: { label: 'Answering', tone: 'good' } })
    expect(unclear.detail).toContain('As of 2.0 s ago, it was not known whether 1 of 1 layers with a clip could be seen.')
    expect(isFolded(unclear)).toBe(false)
    expect(isFolded(row([reach(true), identified('identified'), clip('1', 'id 44'), ready('1', 'ready')]))).toBe(true)
  })

  it('says only that Arena answers, and dates what its layers had', () => {
    const row1 = row([reach(true, { age: 600 }), clip('1', 'id 44', { age: 600 }), clip('2', 'none: no clip is connected on this layer', { age: 600 }), ready('1', 'ready')])
    expect(row1).toMatchObject({ status: { label: 'Answering', tone: 'good' }, playing: null, detail: 'As of 10 m ago, 1 of 2 layers had a clip: id 44.', age: '10 m ago' })
    expect(row([reach(true), clip('1', 'none: no clip')])).toMatchObject({ status: { label: 'Answering' }, detail: 'As of 2.0 s ago, 0 of 1 layers had a clip.' })
  })

  it.each([
    ['a clip that could not be seen', [clip('1', 'id 44'), ready('1', 'not_ready: layer_bypassed')], '1 of 1 layers with a clip could not be seen'],
    ['the same clip once that read is old', [clip('1', 'id 44', { state: 'stale', age: 3600 }), ready('1', 'not_ready: layer_bypassed', { state: 'stale', age: 3600 })], 'As of 1 h ago, 1 of 1 layers with a clip could not be seen'],
    ['a composition that was not the expected one', [identified('not_identified: clips are missing', { age: 180 }), clip('1', 'id 44'), ready('1', 'ready')], 'As of 3 m ago, the loaded composition was not the expected one.'],
    ['the wrong composition before any layer is read', [identified('not_identified: clips are missing', { age: 180 })], 'As of 3 m ago, the loaded composition was not the expected one.'],
    ['a layer that could not be read', [clip('1', 'id 44'), clip('2', null, { state: 'collection_failed', reason: 'Timed out.' })], '1 of 2 layers could not be read: Timed out.'],
  ])('warns about %s, and never folds it', (_, layers, problem) => {
    const flagged = row([reach(true), ...layers])
    expect(flagged.status).toMatchObject({ label: 'Answering, check', tone: 'warn' })
    expect(flagged.detail).toContain(problem)
    expect(flagged.detail).toContain("Check Arena on its own screen, or open this Resolume's settings.")
    expect(isFolded(flagged)).toBe(false)
  })

  it('stays answering with an old layer read, and does not fold it', () => {
    const old = row([reach(true), clip('1', 'id 44', { state: 'stale', age: 3600 })])
    expect(old).toMatchObject({ status: { label: 'Answering' }, detail: 'As of 1 h ago, 1 of 1 layers had a clip: id 44.' })
    expect(isFolded(old)).toBe(false)
  })

  it('turns old only when the stream is lost', () => {
    expect(row([reach(true, { validFor: 30, age: 600 })], lostFor(60)).status.label).toBe('Old report')
    expect(row([reach(null, { state: 'collection_failed', age: 600 })], lostFor(60)).status.label).toBe('Old report')
  })

  it('shows a failed check as not reachable, with the reason', () => {
    expect(row([reach(null, { state: 'collection_failed', reason: 'Connection refused.' })])).toMatchObject({ status: { label: 'Not reachable', tone: 'bad' }, detail: 'Connection refused.', age: '2.0 s ago' })
  })

  it('gives the reason when Resolume is not read at all', () => {
    const reason = 'Resolume is controlled over OSC, so ShowMesh does not read it. Check Arena on its own screen.'
    expect(row([reach(null, { state: 'not_collected', reason })])).toMatchObject({ status: { label: 'Not reporting' }, detail: reason })
  })

  it('says its layers have not been read when only the connection reports', () => {
    expect(row([reach(true)])).toMatchObject({ status: { label: 'Answering' }, detail: 'Its layers have not been read.' })
  })

  it('keeps a configured instance the live model does not carry', () => {
    expect(only(rows({}, { resolume: list([{ id: 'arena' }]) }))).toMatchObject({ status: { label: 'Not reporting' }, to: '/settings/resolume/arena' })
  })
})

describe('what is configured', () => {
  const nodes = [
    makeNode('a', { audio: [engine('a'), program('a'), timecode('a', 'running'), ...audioSession('s', 'playing', 'carol')], render: surface('wall', 'running', 'content') }),
    makeNode('b', { audio: [engine('b'), program('b'), timecode('b', 'unsupported')], render: surface('old', 'running', 'content', { state: 'stale', age: 900 }) }),
  ]

  it('has no rows with nothing configured and nothing reporting', () => {
    expect(rows({})).toEqual([])
    expect(configurationNotes(configured())).toEqual([])
  })

  it('lists an output that has reported although nobody configured it, and not an idle node', () => {
    expect(rows({ nodes }).map((row) => row.key)).toEqual(['audio:a', 'surface:a:wall', 'surface:b:old', 'timecode:a'])
  })

  it('keeps an output nobody configured when its report goes old', () => {
    const options: Options = { state: 'stale', age: 900 }
    const gone = makeNode('a', { audio: [engine('a', 'usable', options), program('a', 'usable', options), timecode('a', 'running', options), ...audioSession('s', 'playing', 'carol', options)], render: surface('wall', 'running', 'content', options) })
    expect(rows({ nodes: [gone] }).map((row) => [row.key, row.status.label])).toEqual([
      ['audio:a', 'Old report'],
      ['surface:a:wall', 'Old report'],
      ['timecode:a', 'Old report'],
    ])
  })

  it('shows everything that reports when the lists could not be read, and says so', () => {
    const failed = { audioNodes: list<AudioNodeSummary>(null, 'refused'), surfaces: list<never>(null, 'refused'), resolume: list([{ id: 'arena' }], 'refused') }
    expect(rows({ nodes }, failed).map((row) => row.key)).toEqual(['audio:a', 'audio:b', 'surface:a:wall', 'surface:b:old', 'timecode:a', 'resolume:arena'])
    expect(configurationNotes(configured(failed)).map((note) => note.fact)).toEqual([
      'The list of audio nodes could not be read. Only the ones that report are shown.',
      "The list of the active show's surfaces could not be read. Only the ones that report are shown.",
      'The list of Resolume instances could not be read again. The last list is shown.',
    ])
  })
})

describe('a long list', () => {
  const row = (key: string, label: string, tone: 'good' | 'bad'): NightOutputRow => ({ key, name: key, where: '', to: '', status: { kind: 'state', label, tone }, detail: null, playing: null, age: '' })

  it('folds only rows that need no look, and keeps the order', () => {
    const many = [...Array.from({ length: 10 }, (_, index) => row(`ok${index}`, 'Playing', 'good')), row('broken', 'Failed', 'bad')]
    const { shown, folded } = foldOutputRows(many)
    expect(shown.map((entry) => entry.key)).toEqual(['ok0', 'ok1', 'ok2', 'ok3', 'ok4', 'ok5', 'ok6', 'broken'])
    expect(outputStateCounts(folded)).toBe('3 playing')
  })

  it('never folds failed rows, however many there are', () => {
    expect(foldOutputRows(Array.from({ length: 12 }, (_, index) => row(`f${index}`, 'Failed', 'bad'))).folded).toEqual([])
  })
})
