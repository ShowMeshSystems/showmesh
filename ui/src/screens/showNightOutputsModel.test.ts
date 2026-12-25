import { describe, expect, it } from 'vitest'
import type { AudioNodeSummary, EvidenceState, Model, Node } from '../api'
import { initialModel } from '../api/domain'
import { makeNode, makeResolumeInstance } from '../api/test-support/fixtures'
import { configurationNotes, foldOutputRows, nightOutputRows, outputStateCounts, type ConfiguredOutputs, type NightOutputRow } from './showNightOutputsModel'

const NOW = '2026-08-28T21:07:00Z'
const before = (seconds: number) => new Date(Date.parse(NOW) - seconds * 1000).toISOString()

type Options = { state?: EvidenceState; age?: number; reason?: string | null; validFor?: number | null }

function signal(kind: string, id: string, name: string, value: unknown, { state = 'current', age = 2, reason = null, validFor = 45 }: Options = {}) {
  return { resource: { kind, id }, signal: name, value, unit: null, state, reason, observedAt: before(age), collectedAt: before(age), source: 'test', quality: 'direct', validForSeconds: validFor } as never
}

const program = (id: string, value: unknown = 'usable', options?: Options) => signal('node', id, 'node.audio.program.state', value, options)

function audioSession(id: string, state: string, item: string | null, options?: Options) {
  return [
    signal('audio_session', id, 'audio_session.state', state, options),
    signal('audio_session', id, 'audio_session.source_role', 'cue', options),
    ...(item === null ? [] : [signal('audio_session', id, 'audio_session.playlist.item_id', item, options)]),
  ]
}

const timecode = (id: string, state: string, options?: Options) => signal('node', id, 'node.audio.ltc.generator.state', state, options)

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

function rows(over: Partial<Model>, config: Partial<ConfiguredOutputs> = {}): NightOutputRow[] {
  return nightOutputRows(model(over), configured(config), NOW)
}

function only(result: NightOutputRow[]): NightOutputRow {
  expect(result).toHaveLength(1)
  return result[0]!
}

const audioRow = (audio: unknown[], over: Partial<Node> = {}) => only(rows({ nodes: [makeNode('a', { audio: audio as never, ...over })] }, { audioNodes: list([audioNode('a')]) }))

describe('program audio', () => {
  it.each([
    ['playing', 'Playing', 'good'],
    ['paused', 'Paused', 'warn'],
    ['stopped', 'Stopped', 'pending'],
    ['failed', 'Failed', 'bad'],
    ['unknown', 'Not known', 'unknown'],
  ])('shows a %s session as %s', (state, label, tone) => {
    expect(audioRow([program('a'), ...audioSession('s', state, 'carol')]).status).toMatchObject({ kind: 'state', label, tone })
  })

  it('names what is playing, where it is, its gain, and the age of the report', () => {
    const row = audioRow([
      program('a'),
      ...audioSession('s', 'playing', 'carol'),
      signal('audio_session', 's', 'audio_session.position_ms', 60_000),
      signal('audio_session', 's', 'audio_session.gain.effective', -6),
    ])
    expect(row).toMatchObject({ playing: 'carol', detail: 'Cue at 1:02.0, gain -6.0 dB.', age: '2.0 s ago' })
  })

  it('says stopped only when a fresh report names no session', () => {
    expect(audioRow([program('a')])).toMatchObject({ status: { label: 'Stopped' }, detail: 'No audio session is running.' })
    expect(audioRow([program('a', 'usable', { state: 'stale', age: 300 })]).status).toMatchObject({ kind: 'absent', label: 'Old report' })
  })

  it('shows an output the node cannot use as failed, with the reason', () => {
    const row = audioRow([program('a', 'unavailable'), signal('node', 'a', 'node.audio.device.reason', 'No sound card found.')])
    expect(row).toMatchObject({ status: { label: 'Failed' }, detail: 'Program output is not available. No sound card found.' })
  })

  it('marks an old report old instead of showing its last value as current', () => {
    const row = audioRow([program('a'), ...audioSession('s', 'playing', 'carol', { state: 'stale', age: 300 })])
    expect(row).toMatchObject({ status: { kind: 'absent', absence: 'stale', label: 'Old report' }, playing: null, detail: 'Last reported: playing carol.', age: '5 m ago' })
  })

  it('marks a report old once it outlives its own validity, whatever its last state said', () => {
    expect(audioRow([program('a'), ...audioSession('s', 'playing', 'carol', { age: 60 })]).status.label).toBe('Old report')
  })

  it('does not call an output stopped while one session is old', () => {
    const row = audioRow([program('a'), ...audioSession('bed', 'stopped', null), ...audioSession('s', 'playing', 'carol'), signal('audio_session', 's', 'audio_session.stale', true)])
    expect(row.status.label).toBe('Old report')
  })

  it('keeps playing in front and still names a failed session', () => {
    const row = audioRow([program('a'), ...audioSession('x', 'failed', null), ...audioSession('s', 'playing', 'carol')])
    expect(row).toMatchObject({ status: { label: 'Playing' }, detail: 'Cue. Cue failed.' })
  })

  it('shows a configured node that never reported, or is not in the fleet, as not reporting', () => {
    expect(audioRow([])).toMatchObject({ status: { absence: 'unobserved', label: 'Not reporting' }, age: 'No report' })
    expect(audioRow([], { controlPlane: { state: 'offline', reason: null } }).detail).toBe('This node is offline. This node has not reported its audio.')
    expect(only(rows({}, { audioNodes: list([audioNode('gone')]) }))).toMatchObject({ where: 'gone', status: { label: 'Not reporting' } })
  })

  it('gives each of two nodes its own row and link', () => {
    const nodes = [makeNode('a', { label: 'Garage', audio: [program('a'), ...audioSession('s', 'playing', 'carol')] }), makeNode('b', { audio: [program('b')] })]
    const result = rows({ nodes }, { audioNodes: list([audioNode('a'), audioNode('b')]) })
    expect(result.map((row) => [row.where, row.to, row.status.label])).toEqual([
      ['Garage', '/monitor/fleet/node/a', 'Playing'],
      ['b', '/monitor/fleet/node/b', 'Stopped'],
    ])
  })
})

describe('timecode', () => {
  const row = (audio: unknown[]) => rows({ nodes: [makeNode('a', { audio: audio as never })] }, { audioNodes: list([audioNode('a', 3)]) }).find((entry) => entry.key.startsWith('timecode'))!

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

  it('has no row for a node with no timecode channel, which reports unsupported', () => {
    expect(rows({ nodes: [makeNode('a', { audio: [program('a'), timecode('a', 'unsupported')] })] }, { audioNodes: list([audioNode('a')]) }).map((entry) => entry.name)).toEqual(['Program audio'])
  })
})

describe('video surfaces', () => {
  const wall = { id: 'wall', name: 'House wall', node: 'p' }
  const row = (render: unknown[]) => only(rows({ nodes: [makeNode('p', { render: render as never })] }, { surfaces: list([wall]) }))

  it.each([
    ['running', 'content', 'Playing', 'good'],
    ['running', 'blackout', 'Running', 'good'],
    ['running', 'stale', 'Wrong content', 'warn'],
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
  const row = (observations: unknown[]) => only(rows({ resolume: [makeResolumeInstance('arena', { observations: observations as never })] }, { resolume: list([{ id: 'arena' }]) }))

  it('shows the clips it last read as playing, with the age of that read', () => {
    const result = row([reach(true), clip('1', 'id 44', { age: 600 }), clip('2', 'none: no clip is connected on this layer', { age: 600 }), signal('resolume', 'arena', 'resolume.layer.1.ready', 'not_ready: layer_bypassed', { validFor: 900 })])
    expect(result).toMatchObject({ status: { label: 'Playing' }, playing: 'Clip id 44', age: '10 m ago' })
    expect(result.detail).toMatch(/^1 of 2 layers had a clip when last read\. 1 of those cannot be seen/)
  })

  it('shows stopped only when every layer was read and none has a clip', () => {
    expect(row([reach(true), clip('1', 'none: no clip')]).status.label).toBe('Stopped')
    expect(row([reach(true), clip('1', 'none: no clip'), clip('2', null, { state: 'collection_failed', reason: 'Timed out.' })]).status.label).toBe('Not reporting')
  })

  it('marks an old layer read old although Arena still answers', () => {
    expect(row([reach(true), clip('1', 'id 44', { state: 'stale', age: 3600 })])).toMatchObject({ status: { label: 'Old report' }, playing: null, age: '1 h ago' })
  })

  it('shows a failed check as not reachable, with the reason', () => {
    expect(row([reach(null, { state: 'collection_failed', reason: 'Connection refused.' })])).toMatchObject({ status: { label: 'Not reachable', tone: 'bad' }, detail: 'Connection refused.', age: 'Checked 2.0 s ago' })
  })

  it('gives the reason when Resolume is not read at all', () => {
    const reason = 'Resolume is controlled over OSC, so ShowMesh does not read it. Check Arena on its own screen.'
    expect(row([reach(null, { state: 'not_collected', reason })])).toMatchObject({ status: { label: 'Not reporting' }, detail: reason })
  })

  it('says its layers have not been read when only the connection reports', () => {
    expect(row([reach(true)])).toMatchObject({ status: { label: 'Not reporting' }, detail: 'Arena is answering, but its layers have not been read.' })
  })

  it('keeps a configured instance the live model does not carry', () => {
    expect(only(rows({}, { resolume: list([{ id: 'arena' }]) }))).toMatchObject({ status: { label: 'Not reporting' }, to: '/settings/resolume/arena' })
  })
})

describe('what is configured', () => {
  const nodes = [
    makeNode('a', { audio: [program('a'), timecode('a', 'running'), ...audioSession('s', 'playing', 'carol')], render: surface('wall', 'running', 'content') }),
    makeNode('b', { audio: [program('b'), timecode('b', 'unsupported')], render: surface('old', 'running', 'content', { state: 'stale', age: 900 }) }),
  ]

  it('has no rows with nothing configured and nothing reporting', () => {
    expect(rows({})).toEqual([])
    expect(configurationNotes(configured())).toEqual([])
  })

  it('lists an output that is running although nobody configured it, and not an idle or old one', () => {
    expect(rows({ nodes }).map((row) => row.key)).toEqual(['audio:a', 'surface:a:wall', 'timecode:a'])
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
