import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api'
import type { CompanionFacts, CompanionStatus, Event, FPPInstance, FPPPlaylistEntryObservation, Model, Node } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'
import { formatClock } from '../domain/time'
import { Monitor } from './Monitor'
import { activityRows, facetCounts, fleetRows, fleetSummary } from './monitorModel'

const PENDING = () => new Promise<never>(() => {})

const fallbackStubs = vi.hoisted(() => ({
  listFallbackPrograms: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getFallbackProgram: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
}))

// The node drawer embeds NodeDetail's own reads: stubbed here as pending so
// a node-selection test never depends on their resolved content.
const nodeStubs = vi.hoisted(() => ({
  listShowSurfacesForNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNodeAssetManifest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
}))

const reconciliationStubs = vi.hoisted(() => ({
  getFPPPlaylistEntryReconciliation: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  clearMismatchedFPPPlaylistEntryObservations: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
}))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    listFallbackPrograms: (...args: never[]) => fallbackStubs.listFallbackPrograms(...args),
    getFallbackProgram: (...args: never[]) => fallbackStubs.getFallbackProgram(...args),
    listShowSurfacesForNode: (...args: never[]) => nodeStubs.listShowSurfacesForNode(...args),
    getShowSurface: (...args: never[]) => nodeStubs.getShowSurface(...args),
    getNodeAssetManifest: (...args: never[]) => nodeStubs.getNodeAssetManifest(...args),
    getFPPPlaylistEntryReconciliation: (...args: never[]) => reconciliationStubs.getFPPPlaylistEntryReconciliation(...args),
    clearMismatchedFPPPlaylistEntryObservations: (...args: never[]) => reconciliationStubs.clearMismatchedFPPPlaylistEntryObservations(...args),
  }
})

const observation = (signal: string, state = 'current', kind = 'surface', id = 'front') =>
  ({
    resource: { kind, id },
    signal,
    value: 'x',
    unit: null,
    state,
    reason: null,
    observedAt: '2026-08-28T21:06:58Z',
    collectedAt: '2026-08-28T21:06:58Z',
    source: 'agent',
    quality: 'reported',
  }) as unknown as Node['render'][number]

function node(
  nodeId: string,
  state: 'online' | 'offline' | 'unknown',
  render: Node['render'] = [],
  audio: Node['audio'] = [],
  showParticipation?: Node['showParticipation'],
): Node {
  return {
    nodeId,
    label: nodeId,
    agentVersion: '0.9.4',
    capabilities: [{ id: 'transport.ndi.send', version: 1 }],
    controlPlane: { state, reason: state === 'offline' ? 'Last will received.' : null },
    evidence: { hello: observation('node.hello'), lastWill: observation('node.last_will'), heartbeat: observation('node.heartbeat') },
    declaration: {},
    showParticipation,
    render,
    audio,
    clock: [],
    fppConnect: [],
  } as unknown as Node
}

const fpp = (instanceId: string, health: FPPInstance['health'], uuidChanged = false) =>
  ({
    instanceId,
    endpoint: 'http://198.51.100.1',
    health,
    observations: [],
    lastPollAt: '2026-08-28T21:06:58Z',
    lastPollError: null,
    instanceUuidChange: uuidChanged ? { previousUuid: 'old', changedAt: '2026-08-28T20:54:00Z' } : null,
    playlistObservationRefused: null,
    plugin: { state: 'reporting', lastReportedAt: '2026-09-01T00:00:00Z' },
  }) as unknown as FPPInstance

function renderScreen(model: Partial<Model>, initialPath = '/monitor/fleet') {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model, serverTime: '2026-08-28T21:07:00Z', serverTimeReceivedAt: Date.now() }}>
      <MemoryRouter initialEntries={[initialPath]}>
        <Routes>
          <Route path="/monitor/fleet" element={<Monitor />} />
          <Route path="/monitor/fleet/node/:nodeId" element={<Monitor />} />
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

describe('Monitor · Fleet', () => {
  beforeEach(() => {
    fallbackStubs.listFallbackPrograms = () => PENDING()
    fallbackStubs.getFallbackProgram = () => PENDING()
    nodeStubs.listShowSurfacesForNode = () => PENDING()
    nodeStubs.getShowSurface = () => PENDING()
    nodeStubs.getNodeAssetManifest = () => PENDING()
  })
  afterEach(cleanup)

  it('renders the mock’s blocks in order', () => {
    renderScreen({})
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual([
      'Needs an operator',
      'Fleet',
      'Activity',
      'Versions',
    ])
  })

  it('lists a node that went quiet during an audio test, with Stop and Silence', () => {
    const quiet = {
      ...node('media-garage', 'online'),
      audio: [
        {
          resource: { kind: 'audio_session', id: 'node-test' },
          signal: 'audio_session.state',
          value: 'playing',
          state: 'stale',
          observedAt: '2026-08-28T21:00:00Z',
          collectedAt: '2026-08-28T21:00:00Z',
          validForSeconds: 45,
        },
      ] as unknown as Node['audio'],
    }
    renderScreen({ nodes: [quiet] })
    const section = screen.getByRole('region', { name: 'Needs an operator' })

    expect(within(section).getByText(/may still be playing an audio test/)).toHaveTextContent('Node media-garage may still be playing an audio test')
    expect(within(section).getByRole('button', { name: 'Stop' })).toBeInTheDocument()
    expect(within(section).getByRole('button', { name: 'Silence' })).toBeInTheDocument()
    expect(within(section).queryByText('Nothing has asked for an operator.')).not.toBeInTheDocument()
  })

  const stopEvent = (seq: number, category: string) =>
    ({
      seq: BigInt(seq),
      occurredAt: '2026-08-28T21:00:00Z',
      recordedAt: '2026-08-28T21:00:00Z',
      category,
      summary: 'Node media-garage did not confirm that its audio test stopped.',
      resource: { kind: 'node', id: 'media-garage' },
    }) as unknown as Event

  const stillPlaying = () => ({
    ...node('media-garage', 'online'),
    audio: [
      {
        resource: { kind: 'audio_session', id: 'node-test' },
        signal: 'audio_session.state',
        value: 'playing',
        state: 'current',
        observedAt: new Date().toISOString(),
        collectedAt: new Date().toISOString(),
        validForSeconds: 45,
      },
    ] as unknown as Node['audio'],
  })

  it('lists a node still reporting its test playing after an unconfirmed stop', () => {
    renderScreen({ nodes: [stillPlaying()], events: [stopEvent(1, 'audio.test.stop_unconfirmed')] })
    const section = screen.getByRole('region', { name: 'Needs an operator' })

    expect(within(section).getByText(/did not confirm that its audio test stopped/)).toBeInTheDocument()
    expect(within(section).queryByText(/no newer report/)).not.toBeInTheDocument()
    expect(within(section).getByRole('button', { name: 'Stop' })).toBeInTheDocument()
    expect(within(section).getByRole('button', { name: 'Silence' })).toBeInTheDocument()
  })

  it('drops that node once a later event says the test stopped', () => {
    renderScreen({ nodes: [stillPlaying()], events: [stopEvent(2, 'audio.test.stopped'), stopEvent(1, 'audio.test.stop_unconfirmed')] })

    expect(screen.queryByText(/may still be playing an audio test/)).not.toBeInTheDocument()
  })

  it('sorts a participating node above a non-participating node whose tone would otherwise put it first', () => {
    renderScreen({
      nodes: [
        node('offline-node', 'offline', [], [], { state: 'not_participating', show: 'halloween-2026', reason: null }),
        node('unknown-node', 'unknown', [], [], { state: 'participating', show: 'halloween-2026', reason: null }),
      ],
    })
    const section = screen.getByRole('region', { name: 'Needs an operator' })
    const rows = within(section).getAllByText(/-node$/).map((el) => el.textContent)
    expect(rows).toEqual(['unknown-node', 'offline-node'])
  })

  it.each([
    ['participating', "Participating in tonight's show."],
    ['not_participating', "Not participating in tonight's show."],
    ['unknown', 'Participation unknown.'],
    ['not_configured', 'No active show.'],
  ] as const)('renders the operator-facing sentence for %s on the row', (state, sentence) => {
    renderScreen({ nodes: [node('media-garage', 'offline', [], [], { state, show: 'halloween-2026', reason: null })] })
    expect(screen.getByText(sentence)).toBeInTheDocument()
  })

  it('puts the participation sentence before the consequence sentence, not after', () => {
    renderScreen({
      nodes: [node('media-garage', 'offline', [], [], { state: 'participating', show: 'halloween-2026', reason: null })],
    })
    const section = screen.getByRole('region', { name: 'Needs an operator' })
    const detail = within(section).getByText(/Participating in tonight's show\./).closest('p')
    expect(detail).not.toBeNull()
    const text = detail!.textContent ?? ''
    expect(text.indexOf("Participating in tonight's show.")).toBeLessThan(text.indexOf('Last will received.'))
  })

  it('says nothing about participation for an older coordinator that never sent the field', () => {
    renderScreen({ nodes: [node('media-garage', 'offline')] })
    expect(screen.queryByText(/Participating in|Not participating in|Participation unknown|No active show/)).not.toBeInTheDocument()
  })

  it('puts nodes, FPP and Resolume in one table with kind as a column', () => {
    renderScreen({ nodes: [node('media-front', 'online')], fpp: [fpp('barn-player', 'healthy')], resolume: [{ instanceId: 'arena', health: 'healthy', observations: [], composition: null } as never] })
    const table = screen.getByRole('region', { name: 'Fleet resources, scrollable' })
    expect(within(table).getByText('media-front')).toBeInTheDocument()
    expect(within(table).getByText('barn-player')).toBeInTheDocument()
    expect(within(table).getByText('arena')).toBeInTheDocument()
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Resource',
      'Kind',
      'Health',
      'Last report',
    ])
  })

  it('counts the fleet as inventory, not as attention', () => {
    const counts = facetCounts({
      ...initialModel(),
      nodes: [node('a', 'online', [observation('surface.pipeline.state')])],
      fpp: [fpp('b', 'healthy')],
    })
    expect(counts.fleet).toBe(2)
    expect(counts.signals).toBe(1)
    expect(counts.capabilities).toBe(1)
  })

  it('reports each resource’s own health rather than a combined verdict', () => {
    const rows = fleetRows({ ...initialModel(), fpp: [fpp('barn-player', 'healthy', true)] }, '2026-08-28T21:07:00Z')
    expect(rows[0]?.health).toBe('healthy')
    expect(rows[0]?.detail).toContain('bindings held')
  })

  it('keeps an FPP deep selection in the Fleet inspector and sends transport to Live Control', () => {
    renderScreen({
      fpp: [
        {
          ...fpp('barn-player', 'healthy', true),
          instanceUuid: 'new-uuid',
          observations: [observation('fpp.playlist.state')],
        } as FPPInstance,
      ],
    })

    fireEvent.click(screen.getByRole('row', { name: 'View barn-player' }))
    const inspector = screen.getByRole('dialog')
    expect(within(inspector).getByRole('heading', { name: 'barn-player', level: 2 })).toBeInTheDocument()
    expect(within(inspector).getByText('FPP · healthy as FPP reports')).toBeInTheDocument()
    expect(within(inspector).getByText('Bindings held')).toBeInTheDocument()
    expect(within(inspector).getByRole('link', { name: 'Open Live Control' })).toHaveAttribute('href', '/control')
  })

  it('clicking a node row opens the full node drawer at its route, portaled into document.body', () => {
    renderScreen({ nodes: [node('media-garage', 'online')] })
    fireEvent.click(screen.getByRole('row', { name: 'View media-garage' }))
    const dialog = screen.getByRole('dialog')
    expect(dialog.parentElement).toBe(document.body)
    expect(dialog.className).toContain('sm-drawer--wide')
    expect(within(dialog).getByRole('heading', { name: 'media-garage', level: 2 })).toBeInTheDocument()
    expect(within(dialog).getByRole('heading', { name: 'Identity', level: 2 })).toBeInTheDocument()
    expect(within(dialog).getByRole('heading', { name: 'Delete this node', level: 2 })).toBeInTheDocument()
  })

  it('deep-links the node drawer from the route and closing it navigates back to Fleet', () => {
    renderScreen({ nodes: [node('media-garage', 'online')] }, '/monitor/fleet/node/media-garage')
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByRole('heading', { name: 'media-garage', level: 2 })).toBeInTheDocument()

    fireEvent.keyDown(dialog, { key: 'Escape' })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Fleet', level: 2 })).toBeInTheDocument()
  })

  it('a stale node id in the route still opens the drawer with the not-found treatment', () => {
    renderScreen({}, '/monitor/fleet/node/gone-node')
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByText(/no record of this node/i)).toBeInTheDocument()
  })

  it('says what the fleet contains without arithmetic that does not close', () => {
    const rows = fleetRows(
      { ...initialModel(), nodes: [node('a', 'online')], fpp: [fpp('b', 'healthy')] },
      '2026-08-28T21:07:00Z',
    )
    expect(fleetSummary(rows)).toContain('2 resources')
    expect(fleetSummary(rows)).toContain('1 node, 1 FPP, 0 Resolume instances')
  })

  it('keeps operator actions and system events in one stream, with the scope caveat', () => {
    const events = [
      { seq: 2, recordedAt: '2026-08-28T21:02:20Z', occurredAt: '2026-08-28T21:02:20Z', source: 'coordinator', resource: { kind: 'node', id: 'n' }, category: 'action', severity: 'critical', summary: 'Projector strike refused', details: {}, correlationId: null },
      { seq: 1, recordedAt: '2026-08-28T21:02:14Z', occurredAt: null, source: 'erbartos', resource: { kind: 'coordinator', id: 'c' }, category: 'night', severity: 'informational', summary: 'Night session started', details: {}, correlationId: null },
    ] as unknown as Event[]
    renderScreen({ events, snapshotReceivedAt: Date.now() })
    expect(screen.getByText('Projector strike refused')).toBeInTheDocument()
    expect(activityRows(events, 5)).toHaveLength(2)
  })

  it('says a retention gap out loud when the stream has one', () => {
    const events = [
      { seq: 1, recordedAt: '2026-08-28T21:02:14Z', occurredAt: null, source: 'broker', resource: { kind: 'node', id: 'n' }, category: 'lifecycle', severity: 'warning', summary: 'last will', details: {}, correlationId: null },
    ] as unknown as Event[]
    renderScreen({ events, eventsGap: true, snapshotReceivedAt: Date.now() })
    expect(screen.getByText(/this list has a gap/)).toBeInTheDocument()
  })
})

// The read-only "Fallback program" group in the FPP inspector.
describe('Monitor · Fleet · FPP inspector · Fallback program', () => {
  beforeEach(() => {
    fallbackStubs.listFallbackPrograms = () => PENDING()
    fallbackStubs.getFallbackProgram = () => PENDING()
  })
  afterEach(cleanup)

  const withFallbackUuid = { ...fpp('barn-player', 'healthy'), instanceUuid: 'barn-uuid' } as FPPInstance

  function openInspector() {
    renderScreen({ fpp: [withFallbackUuid] })
    fireEvent.click(screen.getByRole('row', { name: 'View barn-player' }))
    return within(screen.getByRole('dialog'))
  }

  it('reads as loading before either fetch resolves', () => {
    const inspector = openInspector()
    expect(inspector.getByText("Reading the fallback program on this FPP.")).toBeInTheDocument()
  })

  it('says the coordinator does not support fallback programs on a 404 for the list', async () => {
    fallbackStubs.listFallbackPrograms = () => Promise.reject(new ApiError('not found', 404))
    const inspector = openInspector()
    await waitFor(() => expect(inspector.getByText(/does not support fallback programs/)).toBeInTheDocument())
  })

  it('says no fallback program exists for a host absent from the list', async () => {
    fallbackStubs.listFallbackPrograms = () => Promise.resolve({ serverTime: '2026-09-01T00:00:00Z', programs: [] })
    const inspector = openInspector()
    await waitFor(() => expect(inspector.getByText('No fallback program exists for this FPP.')).toBeInTheDocument())
  })

  it('says this device may not read fallback programs on a 403 for the host read, keeping the list metadata visible', async () => {
    fallbackStubs.listFallbackPrograms = () =>
      Promise.resolve({
        serverTime: '2026-09-01T00:00:00Z',
        programs: [
          {
            fppInstanceUuid: 'barn-uuid',
            packageId: 'pkg-barn',
            revision: 'rev-9',
            show: 'holiday-2026',
            generation: 4,
            expiresAt: '2026-09-02T00:00:00Z',
            compiledAt: '2026-09-01T00:00:00Z',
          },
        ],
      })
    fallbackStubs.getFallbackProgram = () => Promise.reject(new ApiError('forbidden', 403))
    const inspector = openInspector()
    await waitFor(() => expect(inspector.getByText('This device may not read fallback programs.')).toBeInTheDocument())
    expect(inspector.getByText('pkg-barn')).toBeInTheDocument()
    expect(inspector.getByText('rev-9')).toBeInTheDocument()
  })

  it('renders every loaded field: identity, show and generation, timestamps, acknowledgement and signature presence', async () => {
    fallbackStubs.listFallbackPrograms = () =>
      Promise.resolve({
        serverTime: '2026-09-01T00:00:00Z',
        programs: [
          {
            fppInstanceUuid: 'barn-uuid',
            packageId: 'pkg-barn',
            revision: 'rev-9',
            show: 'holiday-2026',
            generation: 4,
            expiresAt: '2026-09-02T00:00:00Z',
            compiledAt: '2026-09-01T00:00:00Z',
          },
        ],
      })
    fallbackStubs.getFallbackProgram = () =>
      Promise.resolve({
        serverTime: '2026-09-01T00:00:00Z',
        fppInstanceUuid: 'barn-uuid',
        published: true,
        signatureBase64: 'c2ln',
        acknowledgedStatus: 'fallback-program-current',
        acknowledgedPackageId: 'pkg-barn',
        acknowledgedAt: '2026-09-01T00:05:00Z',
      })
    const inspector = openInspector()

    await waitFor(() => expect(inspector.getByText('pkg-barn')).toBeInTheDocument())
    expect(inspector.getByText('rev-9')).toBeInTheDocument()
    expect(inspector.getByText('holiday-2026')).toBeInTheDocument()
    expect(inspector.getByText('4')).toBeInTheDocument()
    await waitFor(() => expect(inspector.getByText('Current')).toBeInTheDocument())
    expect(inspector.getByText('Present')).toBeInTheDocument()
  })
})

// FPP inspector · playlist-entry reconciliation verdict. FPP advances
// entries live; the verdict must follow model.fppPlaylistEntryObservations'
// per-instance sequence instead of only fetching once per selection.
describe('Monitor · Fleet · FPP inspector · playlist-entry reconciliation', () => {
  beforeEach(() => {
    fallbackStubs.listFallbackPrograms = () => PENDING()
    fallbackStubs.getFallbackProgram = () => PENDING()
  })
  afterEach(cleanup)

  const withUuid = { ...fpp('barn-player', 'healthy'), instanceUuid: 'barn-uuid' } as FPPInstance

  function observationAt(instanceUuid: string, sequence: number): FPPPlaylistEntryObservation {
    return {
      instanceUuid,
      endpointId: null,
      schemaVersion: 1,
      sequence,
      action: 'playing',
      observedAt: '2026-09-01T00:00:00Z',
      coalescedSincePreviousAcknowledged: 0,
      receivedAt: '2026-09-01T00:00:00Z',
    } as unknown as FPPPlaylistEntryObservation
  }

  function reconciliationAt(serverTime: string, outcome = 'resolved', reason = 'Matches the imported definition.') {
    return {
      instanceUuid: 'barn-uuid',
      outcome,
      reason,
      definitionAvailable: true,
      serverTime,
    }
  }

  function screenWith(observations: FPPPlaylistEntryObservation[]) {
    return (
      <ModelContext.Provider
        value={{
          ...initialModel(),
          fpp: [withUuid],
          fppPlaylistEntryObservations: observations,
          serverTime: '2026-09-01T00:07:00Z',
          serverTimeReceivedAt: Date.now(),
        }}
      >
        <MemoryRouter initialEntries={['/monitor/fleet']}>
          <Routes>
            <Route path="/monitor/fleet" element={<Monitor />} />
          </Routes>
        </MemoryRouter>
      </ModelContext.Provider>
    )
  }

  function renderWithObservations(observations: FPPPlaylistEntryObservation[]) {
    const result = render(screenWith(observations))
    fireEvent.click(screen.getByRole('row', { name: 'View barn-player' }))
    return result
  }

  it('refetches the reconciliation verdict when the selected instance’s observation sequence advances', async () => {
    let calls = 0
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => {
      calls += 1
      return Promise.resolve(reconciliationAt('2026-09-01T00:07:00Z'))
    }

    const { rerender } = renderWithObservations([observationAt('barn-uuid', 5)])
    await waitFor(() => expect(calls).toBe(1))

    rerender(screenWith([observationAt('barn-uuid', 6)]))

    await waitFor(() => expect(calls).toBe(2))

    // Let any further effect runs settle, so a dependency that keeps
    // retriggering the fetch (e.g. on the observation object instead of
    // its sequence) is caught rather than passing on the first count-2 tick.
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(calls).toBe(2)
  })

  it('does not refetch on a re-render whose observation is a new object with the same sequence', async () => {
    let calls = 0
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => {
      calls += 1
      return Promise.resolve(reconciliationAt('2026-09-01T00:07:00Z'))
    }

    const { rerender } = renderWithObservations([observationAt('barn-uuid', 5)])
    await waitFor(() => expect(calls).toBe(1))

    // Same sequence, new array and object identity: must not retrigger.
    rerender(screenWith([observationAt('barn-uuid', 5)]))

    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(calls).toBe(1)
  })

  it('does not refetch the selected instance’s verdict when a different instance’s sequence advances', async () => {
    let calls = 0
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => {
      calls += 1
      return Promise.resolve(reconciliationAt('2026-09-01T00:07:00Z'))
    }

    const { rerender } = renderWithObservations([observationAt('barn-uuid', 5), observationAt('other-uuid', 1)])
    await waitFor(() => expect(calls).toBe(1))

    rerender(screenWith([observationAt('barn-uuid', 5), observationAt('other-uuid', 2)]))

    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(calls).toBe(1)
  })

  it('never lets a slower, superseded fetch overwrite the verdict from a newer one', async () => {
    const resolvers: Array<(value: unknown) => void> = []
    let calls = 0
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () =>
      new Promise((resolve) => {
        calls += 1
        resolvers.push(resolve)
      })

    const { rerender } = renderWithObservations([observationAt('barn-uuid', 5)])
    await waitFor(() => expect(calls).toBe(1))

    rerender(screenWith([observationAt('barn-uuid', 6)]))
    await waitFor(() => expect(calls).toBe(2))

    // The newer (second) fetch's response arrives first, then the stale
    // first fetch's response arrives late: the stale one must never apply.
    resolvers[1]!(reconciliationAt('2026-09-01T00:08:00Z', 'resolved', 'Second, newer response.'))
    await waitFor(() => expect(screen.getByText('Second, newer response.')).toBeInTheDocument())

    resolvers[0]!(reconciliationAt('2026-09-01T00:07:00Z', 'unbound', 'First, stale response.'))
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(screen.getByText('Second, newer response.')).toBeInTheDocument()
    expect(screen.queryByText('First, stale response.')).not.toBeInTheDocument()
  })

  it('renders only "Checked <clock>", never an age, when the response serverTime is later than the inspector’s nowIso', async () => {
    // A response serverTime after screenWith's nowIso (the coordinator's
    // clock advancing between render and fetch resolution) must never
    // read as a negative age.
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => Promise.resolve(reconciliationAt('2026-09-01T00:07:05Z'))

    renderWithObservations([observationAt('barn-uuid', 5)])

    const checkedLine = await screen.findByText(/^Checked /)
    expect(checkedLine.textContent).toContain('Checked')
    expect(checkedLine.textContent).not.toMatch(/ago/)
    expect(checkedLine.textContent).not.toMatch(/in the future/)
  })

  it('renders the response’s own serverTime as the Checked clock, not nowIso’s', async () => {
    // screenWith's nowIso comes from serverTime '2026-09-01T00:07:00Z'; a
    // response serverTime hours later must render ITS clock, an exact
    // match that only passes if the template reads response.serverTime.
    const responseServerTime = '2026-09-01T03:45:00Z'
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => Promise.resolve(reconciliationAt(responseServerTime))

    renderWithObservations([observationAt('barn-uuid', 5)])

    const checkedLine = await screen.findByText(/^Checked /)
    expect(checkedLine.textContent).toBe(`Checked ${formatClock(responseServerTime)}`)
  })

  it('clears a stale reconciliation error once a later refetch for the same instance succeeds', async () => {
    let calls = 0
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => {
      calls += 1
      if (calls === 1) return Promise.reject(new ApiError('server error', 500))
      return Promise.resolve(reconciliationAt('2026-09-01T00:07:00Z', 'resolved', 'Recovered verdict.'))
    }

    const { rerender } = renderWithObservations([observationAt('barn-uuid', 5)])
    await waitFor(() => expect(screen.getByText('Reconciliation unavailable')).toBeInTheDocument())

    rerender(screenWith([observationAt('barn-uuid', 6)]))

    await waitFor(() => expect(screen.getByText('Recovered verdict.')).toBeInTheDocument())
    expect(screen.queryByText('Reconciliation unavailable')).not.toBeInTheDocument()
  })

  it('clears the previous verdict when a refetch fails after an earlier success, so only the failure strip shows', async () => {
    let calls = 0
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => {
      calls += 1
      if (calls === 1) return Promise.resolve(reconciliationAt('2026-09-01T00:07:00Z', 'resolved', 'First, good verdict.'))
      return Promise.reject(new ApiError('server error', 500))
    }

    const { rerender } = renderWithObservations([observationAt('barn-uuid', 5)])
    await waitFor(() => expect(screen.getByText('First, good verdict.')).toBeInTheDocument())

    rerender(screenWith([observationAt('barn-uuid', 6)]))

    await waitFor(() => expect(screen.getByText('Reconciliation unavailable')).toBeInTheDocument())
    expect(screen.queryByText('First, good verdict.')).not.toBeInTheDocument()
    expect(screen.queryByText(/^Checked /)).not.toBeInTheDocument()
  })

  it('clears a reconciliation error once the selected instance has no instanceUuid', async () => {
    const instanceNoUuid = { ...fpp('shed-player', 'healthy'), instanceUuid: null } as FPPInstance
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => Promise.reject(new ApiError('server error', 500))

    render(
      <ModelContext.Provider
        value={{
          ...initialModel(),
          fpp: [withUuid, instanceNoUuid],
          fppPlaylistEntryObservations: [observationAt('barn-uuid', 5)],
          serverTime: '2026-09-01T00:07:00Z',
          serverTimeReceivedAt: Date.now(),
        }}
      >
        <MemoryRouter initialEntries={['/monitor/fleet']}>
          <Routes>
            <Route path="/monitor/fleet" element={<Monitor />} />
          </Routes>
        </MemoryRouter>
      </ModelContext.Provider>,
    )

    fireEvent.click(screen.getByRole('row', { name: 'View barn-player' }))
    await waitFor(() => expect(screen.getByText('Reconciliation unavailable')).toBeInTheDocument())

    fireEvent.click(screen.getByRole('row', { name: 'View shed-player' }))

    expect(screen.queryByText('Reconciliation unavailable')).not.toBeInTheDocument()
  })

  it('hides A’s verdict and Checked line the instant B is selected, before B’s own fetch returns', async () => {
    const instanceB = { ...fpp('shed-player', 'healthy'), instanceUuid: 'shed-uuid' } as FPPInstance
    let callIndex = 0
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => {
      const index = callIndex++
      if (index === 0) return Promise.resolve(reconciliationAt('2026-09-01T00:07:00Z', 'resolved', 'A’s verdict.'))
      return new Promise(() => {})
    }

    render(
      <ModelContext.Provider
        value={{
          ...initialModel(),
          fpp: [withUuid, instanceB],
          fppPlaylistEntryObservations: [observationAt('barn-uuid', 5)],
          serverTime: '2026-09-01T00:07:00Z',
          serverTimeReceivedAt: Date.now(),
        }}
      >
        <MemoryRouter initialEntries={['/monitor/fleet']}>
          <Routes>
            <Route path="/monitor/fleet" element={<Monitor />} />
          </Routes>
        </MemoryRouter>
      </ModelContext.Provider>,
    )

    fireEvent.click(screen.getByRole('row', { name: 'View barn-player' }))
    await waitFor(() => expect(screen.getByText('A’s verdict.')).toBeInTheDocument())
    expect(screen.getByText(/^Checked /)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('row', { name: 'View shed-player' }))

    expect(screen.queryByText('A’s verdict.')).not.toBeInTheDocument()
    expect(screen.queryByText(/^Checked /)).not.toBeInTheDocument()
  })
})

// FPP inspector · playlist observation refused notice, beside the clear button.
describe('Monitor · Fleet · FPP inspector · playlist observation refused', () => {
  beforeEach(() => {
    fallbackStubs.listFallbackPrograms = () => PENDING()
    fallbackStubs.getFallbackProgram = () => PENDING()
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => PENDING()
  })
  afterEach(cleanup)

  it('shows the refusal reason beside the clear button when the instance carries the condition', () => {
    const refused = {
      ...fpp('barn-player', 'healthy'),
      instanceUuid: 'barn-uuid',
      playlistObservationRefused: { reason: 'FPP reported a lower sequence than last accepted.', refusedAt: '2026-09-01T00:00:00Z' },
    } as FPPInstance
    renderScreen({ fpp: [refused] })
    fireEvent.click(screen.getByRole('row', { name: 'View barn-player' }))
    const inspector = within(screen.getByRole('dialog'))
    expect(inspector.getByText('Playlist reports are being refused')).toBeInTheDocument()
    expect(inspector.getByText((_, node) => node?.textContent?.includes('FPP reported a lower sequence than last accepted.') === true, { selector: 'p' })).toBeInTheDocument()
    expect(inspector.getByText(/^Last refused /)).toBeInTheDocument()
  })

  it('renders no refusal notice when the instance carries none', () => {
    const healthy = { ...fpp('barn-player', 'healthy'), instanceUuid: 'barn-uuid' } as FPPInstance
    renderScreen({ fpp: [healthy] })
    fireEvent.click(screen.getByRole('row', { name: 'View barn-player' }))
    expect(screen.queryByText('Playlist reports are being refused')).not.toBeInTheDocument()
  })

  it('opens the inspector when a sibling link changes the resource search param while Monitor is already mounted, as the top-bar banner does', () => {
    const refused = {
      ...fpp('barn-player', 'healthy'),
      instanceUuid: 'barn-uuid',
      playlistObservationRefused: { reason: 'FPP reported a lower sequence than last accepted.', refusedAt: '2026-09-01T00:00:00Z' },
    } as FPPInstance
    render(
      <ModelContext.Provider
        value={{ ...initialModel(), fpp: [refused], serverTime: '2026-08-28T21:07:00Z', serverTimeReceivedAt: Date.now() }}
      >
        <MemoryRouter initialEntries={['/monitor/fleet']}>
          <Link to="/monitor/fleet?resource=fpp%3Abarn-player">Open Monitor</Link>
          <Routes>
            <Route path="/monitor/fleet" element={<Monitor />} />
          </Routes>
        </MemoryRouter>
      </ModelContext.Provider>,
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('link', { name: 'Open Monitor' }))
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(within(screen.getByRole('dialog')).getByText('Playlist reports are being refused')).toBeInTheDocument()
  })
})

describe('Monitor · Needs an operator · clear mismatched FPP observations', () => {
  const commander: Model['session'] = {
    serverTime: '2026-08-28T21:07:00Z',
    authenticated: true,
    principal: { id: 'p1', name: 'operator-1', kind: 'human', role: 'operator' },
    session: { id: 's1', deviceLabel: 'porch tablet', createdAt: '2026-08-28T20:00:00Z' },
    credentialForm: 'session',
    scopes: ['fpp:command'],
    scopesState: 'current',
    bootstrapRequired: false,
  } as Model['session']
  const refused = (instanceId: string) =>
    ({
      ...fpp(instanceId, 'healthy'),
      instanceUuid: `${instanceId}-uuid`,
      playlistObservationRefused: { reason: 'refused', refusedAt: '2026-09-01T00:00:00Z' },
    }) as FPPInstance
  beforeEach(() => {
    fallbackStubs.listFallbackPrograms = () => PENDING()
    fallbackStubs.getFallbackProgram = () => PENDING()
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => PENDING()
  })
  afterEach(cleanup)

  it('is hidden when no FPP is mismatched', () => {
    renderScreen({ session: commander, fpp: [fpp('barn-player', 'healthy')] })
    expect(screen.queryByRole('button', { name: 'Clear mismatched FPP observations' })).not.toBeInTheDocument()
  })

  it('is disabled without fpp:command', () => {
    renderScreen({ session: { ...commander!, scopes: [] }, fpp: [refused('barn-player')] })
    expect(screen.getByRole('button', { name: 'Clear mismatched FPP observations' })).toBeDisabled()
  })

  it('clears every mismatched FPP in one click and says how many', async () => {
    const calls: unknown[] = []
    reconciliationStubs.clearMismatchedFPPPlaylistEntryObservations = () => {
      calls.push(1)
      return Promise.resolve({ clearedInstanceUuids: ['a-uuid', 'b-uuid'], serverTime: '2026-08-28T21:07:00Z' })
    }
    renderScreen({ session: commander, fpp: [refused('a'), refused('b'), fpp('c', 'healthy')] })
    fireEvent.click(screen.getByRole('button', { name: 'Clear mismatched FPP observations' }))
    expect(await screen.findByText('Cleared observations for 2 FPPs.')).toBeInTheDocument()
    expect(calls).toHaveLength(1)
  })

  it('shows the refusal when the clear fails', async () => {
    reconciliationStubs.clearMismatchedFPPPlaylistEntryObservations = () => Promise.reject(new ApiError('Sign in to clear observations.', 403))
    renderScreen({ session: commander, fpp: [refused('a')] })
    fireEvent.click(screen.getByRole('button', { name: 'Clear mismatched FPP observations' }))
    expect(await screen.findByText('Clear refused')).toBeInTheDocument()
  })
})

describe('Monitor · Fleet · FPP plugin silence', () => {
  beforeEach(() => {
    fallbackStubs.listFallbackPrograms = () => PENDING()
    fallbackStubs.getFallbackProgram = () => PENDING()
    reconciliationStubs.getFPPPlaylistEntryReconciliation = () => Promise.reject(new ApiError('FPP has not reported a playlist entry.', 404))
  })
  afterEach(cleanup)

  function renderPlugin(plugin: FPPInstance['plugin']) {
    const instance = { ...fpp('fpp-main', 'healthy'), instanceUuid: 'main-uuid', plugin } as FPPInstance
    render(
      <ModelContext.Provider value={{ ...initialModel(), fpp: [instance], serverTime: '2026-09-01T00:30:00Z', serverTimeReceivedAt: Date.now() }}>
        <MemoryRouter initialEntries={['/monitor/fleet']}>
          <Routes>
            <Route path="/monitor/fleet" element={<Monitor />} />
          </Routes>
        </MemoryRouter>
      </ModelContext.Provider>,
    )
    fireEvent.click(screen.getByRole('row', { name: 'View fpp-main' }))
  }

  it.each([
    ['not_paired', null, "The ShowMesh plugin on fpp-main is not paired with this coordinator. Pair it from the plugin's page in FPP."],
    ['not_reported', null, "The ShowMesh plugin on fpp-main has not reported since it was paired. Check the coordinator address on the plugin's page in FPP."],
    ['stopped', '2026-09-01T00:10:00Z', 'The ShowMesh plugin on fpp-main last reported 20 minutes ago. Check that FPP is running and the plugin is enabled.'],
  ] as const)('degrades the fleet row and names the fix when the plugin is %s', async (state, lastReportedAt, text) => {
    renderPlugin({ state, lastReportedAt })
    expect(screen.getAllByText(text).length).toBeGreaterThanOrEqual(2)
    expect(screen.getByText('degraded')).toBeInTheDocument()
    await act(async () => {})
    expect(screen.queryByText('Reconciliation unavailable')).not.toBeInTheDocument()
  })

  it('shows a quiet idle line, not an error, for a reporting plugin and an idle FPP', async () => {
    renderPlugin({ state: 'reporting', lastReportedAt: '2026-09-01T00:00:00Z' })
    await waitFor(() => expect(screen.getByText(/^fpp-main is idle\. The plugin last reported its playlists/)).toBeInTheDocument())
    expect(screen.queryByText('Reconciliation unavailable')).not.toBeInTheDocument()
    expect(screen.queryByText('Plugin not reporting')).not.toBeInTheDocument()
    expect(screen.getAllByText('healthy').length).toBeGreaterThan(0)
  })
})

const facts = (over: Partial<CompanionFacts> = {}): CompanionFacts => ({
  version: '1.2.0',
  capabilities: [],
  arming: { state: 'armed', reason: 'Armed by the schedule.' },
  resolumeSupervision: { state: 'present', reportedState: 'present', reason: '' },
  timecode: { state: 'locked', reportedState: 'locked', reason: '', detectedFrameRate: '30', lastFrameAgeMs: 40 },
  ...over,
})

const companion = (over: Partial<CompanionStatus> = {}): CompanionStatus => ({
  companionId: 'booth',
  name: 'Booth computer',
  principalId: 'p1',
  principalName: 'booth-account',
  reporting: true,
  lastReportAt: '2026-08-28T21:06:58Z',
  message: 'This companion is reporting.',
  nameConflict: null,
  rateComparison: { result: 'match', message: 'The rates match.' },
  current: facts(),
  lastKnown: null,
  ...over,
})

const companionModel = (companions: CompanionStatus[], over: Partial<Model> = {}): Partial<Model> => ({
  connection: { kind: 'live', connectedAt: 0 },
  companionStatus: {
    serverTime: '2026-08-28T21:07:00Z',
    reportIntervalSeconds: 5,
    notReportingAfterSeconds: 15,
    showTimecode: { state: 'set', frameRate: '30' },
    companions,
  },
  companionStatusAskedAt: Date.now(),
  ...over,
})

const stopped = companion({
  reporting: false,
  message: 'This companion is not reporting. Check that it is running.',
  rateComparison: { result: 'not_comparable', message: 'The rates cannot be compared.' },
  current: null,
  lastKnown: facts(),
})

const companionPath = '/monitor/fleet?resource=companion%3Ap1%3Abooth'

describe('Monitor · Companion', () => {
  afterEach(() => {
    cleanup()
    vi.useRealTimers()
  })

  const inspector = () => screen.getByRole('heading', { name: 'Booth computer' }).parentElement as HTMLElement

  it('shows a reporting companion with its version, arming, Resolume and timecode facts', () => {
    renderScreen(companionModel([companion()]), companionPath)
    const panel = within(inspector())
    expect(panel.getByText('1.2.0')).toBeInTheDocument()
    expect(panel.getByText('Armed by the schedule.')).toBeInTheDocument()
    expect(panel.getByText('The Resolume program is running on that computer')).toBeInTheDocument()
    expect(panel.getByText('Timecode is arriving at that computer')).toBeInTheDocument()
    expect(panel.getByText('40 ms before the last report')).toBeInTheDocument()
    expect(panel.queryByText('Stale')).not.toBeInTheDocument()
  })

  it('marks every value of a stopped companion as old and keeps it off the Attention list', () => {
    renderScreen(companionModel([stopped]), companionPath)
    const chips = within(inspector()).getAllByText('Stale')
    expect(chips).toHaveLength(6)
    for (const chip of chips) expect(chip.closest('.sm-status')).toHaveClass('sm-status--warn')
    expect(within(inspector()).getByText(stopped.message)).toBeInTheDocument()
    const attention = screen.getByRole('region', { name: 'Needs an operator' })
    expect(within(attention).queryByText(/Booth computer/)).not.toBeInTheDocument()
  })

  it('turns a reporting companion into not reporting as its age passes the limit', () => {
    vi.useFakeTimers()
    renderScreen(companionModel([companion({ lastReportAt: '2026-08-28T21:06:52Z' })]), companionPath)
    expect(within(inspector()).getByText('reporting')).toBeInTheDocument()
    act(() => {
      vi.advanceTimersByTime(8_000)
    })
    expect(within(inspector()).getByText('not reporting')).toBeInTheDocument()
    expect(within(inspector()).getByText(/16 s ago/)).toBeInTheDocument()
    expect(within(inspector()).getAllByText('Stale').length).toBeGreaterThan(0)
  })

  it('blames the read, not the companion, when the last answer is too old', () => {
    vi.useFakeTimers()
    renderScreen(companionModel([companion()]), companionPath)
    act(() => {
      vi.advanceTimersByTime(14_000)
    })
    expect(within(inspector()).getByText('unknown')).toBeInTheDocument()
    expect(screen.queryByText(/is not reporting/)).not.toBeInTheDocument()
    expect(screen.getByText(/The coordinator has not answered recently\./)).toBeInTheDocument()
  })

  it('does not present held values as current while the coordinator is not connected', () => {
    renderScreen(companionModel([companion()], { connection: { kind: 'connecting' } }), companionPath)
    expect(within(inspector()).getByText('unknown')).toBeInTheDocument()
    expect(screen.getByText(/The coordinator is not connected\./)).toBeInTheDocument()
  })

  const fleetTable = () => screen.getByRole('region', { name: 'Fleet resources, scrollable' })

  it('puts the mismatch warning in the fleet row', () => {
    const message = "Timecode at the companion's computer is 25, but the show's rate is 30."
    renderScreen(companionModel([companion({ rateComparison: { result: 'mismatch', message } })]))
    expect(within(fleetTable()).getByText(message)).toBeInTheDocument()
  })

  it.each([
    ['launch-failed', 'The companion could not start Resolume.', 'warn'],
    ['backoff', 'The companion is waiting before it tries to start Resolume again.', 'warn'],
    ['disabled', 'Watching Resolume is turned off.', 'good'],
    [
      'path-missing',
      'Resolume was not found where the companion looks for it. Set the Resolume Arena application in ShowMesh Companion.',
      'warn',
    ],
    ['not-configured', 'Watching Resolume is not set up. Set the Resolume Arena application in ShowMesh Companion.', 'warn'],
  ] as const)('carries the Resolume fact in the fleet row for %s', (state, note, tone) => {
    const current = facts({ resolumeSupervision: { state, reportedState: state, reason: '' } })
    renderScreen(companionModel([companion({ current })]))
    expect(within(fleetTable()).getByText(note)).toBeInTheDocument()
    expect(within(fleetTable()).queryByText('May start Resolume')).not.toBeInTheDocument()
    expect(within(fleetTable()).getByText('reporting').closest('.sm-status')).toHaveClass(`sm-status--${tone}`)
  })

  it('gives no age to a report dated after the coordinator time', () => {
    renderScreen(companionModel([{ ...stopped, lastReportAt: '2026-08-28T22:07:00Z' }]))
    expect(within(fleetTable()).getByText('age unknown')).toBeInTheDocument()
    expect(within(fleetTable()).queryByText(/ago/)).not.toBeInTheDocument()
  })

  it('reads before it reports a failure for a list held from before the screen opened', () => {
    vi.useFakeTimers()
    renderScreen(companionModel([companion()], { companionStatusAskedAt: Date.now() - 60_000 }))
    expect(screen.getByText('Reading companion status.', { selector: '.sm-strip__fact' })).toBeInTheDocument()
    expect(screen.queryByText('Read failed')).not.toBeInTheDocument()
    expect(within(fleetTable()).getByText('Reading companion status.')).toBeInTheDocument()
    act(() => {
      vi.advanceTimersByTime(11_000)
    })
    expect(screen.getByText('Read failed')).toBeInTheDocument()
  })

  it('does not claim to hold values for an unread companion with none', () => {
    renderScreen(companionModel([{ ...stopped, lastKnown: null }], { companionStatusFailure: { error: new Error('boom') } }))
    expect(within(fleetTable()).getByText('Companion status could not be read. No values from it are held.')).toBeInTheDocument()
    expect(screen.queryByText(/These are the last values read/)).not.toBeInTheDocument()
  })

  it('says nothing is held for a companion with no stored values', () => {
    renderScreen(companionModel([{ ...stopped, lastKnown: null }]))
    expect(within(fleetTable()).getByText('no values held')).toBeInTheDocument()
    expect(within(fleetTable()).getByText('No values from it are held.')).toBeInTheDocument()
  })

  it('counts age on the coordinator clock when the browser clock differs', () => {
    const base = companionModel([companion()])
    renderScreen(
      { ...base, companionStatus: { ...base.companionStatus!, serverTime: '2031-01-01T00:00:00Z', companions: [companion({ lastReportAt: '2030-12-31T23:59:58Z' })] } },
      companionPath,
    )
    expect(within(inspector()).getByText('reporting')).toBeInTheDocument()
  })

  it('says one calm line when no companion has ever reported', () => {
    renderScreen(companionModel([]))
    expect(screen.getByText('No companion has reported. A companion is optional.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Access' })).toHaveAttribute('href', '/access')
    expect(screen.queryByText('Read failed')).not.toBeInTheDocument()
  })

  it('shows a failed read differently from no companion', () => {
    renderScreen({ companionStatusFailure: { error: new Error('boom') } })
    expect(screen.getByText(/Companion status could not be read\./)).toBeInTheDocument()
    expect(screen.queryByText(/No companion has reported/)).not.toBeInTheDocument()
  })

  it('does not present held values as current after a later read fails', () => {
    renderScreen(companionModel([companion()], { companionStatusFailure: { error: new Error('boom') } }), companionPath)
    expect(within(inspector()).getByText('unknown')).toBeInTheDocument()
    expect(within(inspector()).getAllByText('Stale').length).toBeGreaterThan(0)
  })

  it('warns with both rates on a mismatch', () => {
    const message = "Timecode at the companion's computer is 25, but the show's rate is 30. Set both to the same rate."
    renderScreen(companionModel([companion({ rateComparison: { result: 'mismatch', message } })]), companionPath)
    expect(within(inspector()).getByText('Timecode rate differs from the show')).toBeInTheDocument()
    expect(within(inspector()).getByText(message)).toBeInTheDocument()
  })

  it('does not warn when the rates cannot be compared', () => {
    const message = 'No timecode rate is set for the show.'
    renderScreen(companionModel([companion({ rateComparison: { result: 'not_comparable', message } })]), companionPath)
    expect(within(inspector()).getByText(message)).toBeInTheDocument()
    expect(screen.queryByText('Timecode rate differs from the show')).not.toBeInTheDocument()
  })

  it('shows a state word it does not know as unknown with the word', () => {
    const current = facts({ resolumeSupervision: { state: 'unknown', reportedState: 'resting', reason: '' } })
    renderScreen(companionModel([companion({ current })]), companionPath)
    expect(within(inspector()).getByText('Unknown. The companion sent “resting”')).toBeInTheDocument()
  })

  it('lists two companions separately', () => {
    renderScreen(companionModel([companion(), companion({ principalId: 'p2', name: 'Garage computer' })]))
    const table = screen.getByRole('region', { name: 'Fleet resources, scrollable' })
    expect(within(table).getByText('Booth computer')).toBeInTheDocument()
    expect(within(table).getByText('Garage computer')).toBeInTheDocument()
    expect(screen.getByText(/2 companions/)).toBeInTheDocument()
  })
})
