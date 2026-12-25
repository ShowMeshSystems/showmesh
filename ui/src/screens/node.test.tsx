import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api'
import type { ConfigObjectSummary, Model, Node, NodeAssetManifest, ObservationEntry, SessionResponse, ShowSurfaceConfigResponse } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'
import { formatDateClock } from '../domain/time'

const stubs = vi.hoisted(() => ({
  listConfigObjects: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNodeAudioTest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  playNodeAudioTest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  pauseNodeAudioTest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  resumeNodeAudioTest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  stopNodeAudioTest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  silenceAudioNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNodeLtcTest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  startNodeLtcTest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  stopNodeLtcTest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioSettingsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putShowSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteShowSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowSurfaceRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listShowSurfacesForNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNodeAssetManifest: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  declareNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteNodeDeclaration: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  previewNodeDelete: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  runDiscovery: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  applyRenderSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  clearRenderSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  restartRenderPipeline: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  probeRenderTransport: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  resyncNodeAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listAudioAlignmentRuns: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  startAudioAlignmentRun: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioAlignmentRun: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  stopAudioAlignmentRun: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNodeCueCatalog: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deployNodeCueCatalog: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
}))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    listConfigObjects: (...args: never[]) => stubs.listConfigObjects(...args),
    getNodeAudioTest: (...args: never[]) => stubs.getNodeAudioTest(...args),
    playNodeAudioTest: (...args: never[]) => stubs.playNodeAudioTest(...args),
    pauseNodeAudioTest: (...args: never[]) => stubs.pauseNodeAudioTest(...args),
    resumeNodeAudioTest: (...args: never[]) => stubs.resumeNodeAudioTest(...args),
    stopNodeAudioTest: (...args: never[]) => stubs.stopNodeAudioTest(...args),
    silenceAudioNode: (...args: never[]) => stubs.silenceAudioNode(...args),
    getNodeLtcTest: (...args: never[]) => stubs.getNodeLtcTest(...args),
    startNodeLtcTest: (...args: never[]) => stubs.startNodeLtcTest(...args),
    stopNodeLtcTest: (...args: never[]) => stubs.stopNodeLtcTest(...args),
    getAudioNode: (...args: never[]) => stubs.getAudioNode(...args),
    getAudioSettingsConfig: (...args: never[]) => stubs.getAudioSettingsConfig(...args),
    listAssets: (...args: never[]) => stubs.listAssets(...args),
    putShowSurface: (...args: never[]) => stubs.putShowSurface(...args),
    deleteShowSurface: (...args: never[]) => stubs.deleteShowSurface(...args),
    getShowSurfaceRevisions: (...args: never[]) => stubs.getShowSurfaceRevisions(...args),
    listShowSurfacesForNode: (...args: never[]) => stubs.listShowSurfacesForNode(...args),
    getShowSurface: (...args: never[]) => stubs.getShowSurface(...args),
    getNodeAssetManifest: (...args: never[]) => stubs.getNodeAssetManifest(...args),
    declareNode: (...args: never[]) => stubs.declareNode(...args),
    deleteNodeDeclaration: (...args: never[]) => stubs.deleteNodeDeclaration(...args),
    previewNodeDelete: (...args: never[]) => stubs.previewNodeDelete(...args),
    runDiscovery: (...args: never[]) => stubs.runDiscovery(...args),
    applyRenderSurface: (...args: never[]) => stubs.applyRenderSurface(...args),
    clearRenderSurface: (...args: never[]) => stubs.clearRenderSurface(...args),
    restartRenderPipeline: (...args: never[]) => stubs.restartRenderPipeline(...args),
    probeRenderTransport: (...args: never[]) => stubs.probeRenderTransport(...args),
    resyncNodeAssets: (...args: never[]) => stubs.resyncNodeAssets(...args),
    listAudioAlignmentRuns: (...args: never[]) => stubs.listAudioAlignmentRuns(...args),
    startAudioAlignmentRun: (...args: never[]) => stubs.startAudioAlignmentRun(...args),
    getAudioAlignmentRun: (...args: never[]) => stubs.getAudioAlignmentRun(...args),
    stopAudioAlignmentRun: (...args: never[]) => stubs.stopAudioAlignmentRun(...args),
    getNodeCueCatalog: (...args: never[]) => stubs.getNodeCueCatalog(...args),
    deployNodeCueCatalog: (...args: never[]) => stubs.deployNodeCueCatalog(...args),
  }
})

const { NodeDetail } = await import('./NodeDetail')

function node(overrides: Partial<Node> = {}): Node {
  return {
    nodeId: 'media-garage',
    label: 'Garage bay projector host',
    platform: null,
    agentVersion: '0.9.4',
    bootId: 'a3f91c2',
    startedAt: null,
    firstSeenAt: '2026-08-12T09:41:00Z',
    updatedAt: '2026-08-30T20:41:00Z',
    capabilities: [{ id: 'display.hdmi', version: 1, attributes: { outputs: 2 } }],
    controlPlane: { state: 'online', reason: null },
    evidence: {
      heartbeat: { observedAt: '2026-08-30T20:41:00Z', state: 'current' },
      hello: { observedAt: '2026-08-12T09:41:00Z', state: 'current' },
      lastWill: { observedAt: null, state: 'not_collected' },
    },
    declaration: {
      declared: true,
      label: 'Garage bay projector host',
      notes: null,
      declaredAt: '2026-08-12T09:41:00Z',
      declaredByPrincipalId: 'p1',
      declaredByPrincipalName: 'erbartos',
      discoveryState: 'present',
      discoveryReason: null,
      lastDiscoveryRunId: 'run1',
      lastDiscoveredAt: '2026-08-30T20:00:00Z',
      notSeenAsOfRunId: null,
      notSeenAsOfRunFinishedAt: null,
    },
    render: [],
    audio: [],
    clock: [],
    fppConnect: [],
    ...overrides,
  } as unknown as Node
}

function signedIn(scopes: string[]): SessionResponse {
  return {
    serverTime: '2026-08-30T21:00:00Z',
    authenticated: true,
    principal: { id: 'p1', name: 'erbartos', kind: 'human', role: 'operator' },
    session: { id: 's1', deviceLabel: 'porch tablet', createdAt: '2026-08-30T21:00:00Z' },
    credentialForm: 'session',
    scopes,
    scopesState: 'current',
    bootstrapRequired: false,
  } as unknown as SessionResponse
}

function surfaceSummary(overrides: Partial<ConfigObjectSummary> = {}): ConfigObjectSummary {
  return { id: 'garage-door', label: 'Garage door', show: 'winter-ridge-2026', currentRevision: 6, updatedAt: '2026-08-30T20:41:00Z', ...overrides }
}

function surfaceResponse(overrides: Partial<ShowSurfaceConfigResponse['payload']> = {}): ShowSurfaceConfigResponse {
  return {
    serverTime: '2026-08-30T21:00:00Z',
    kind: 'show.surface',
    id: 'garage-door',
    revision: 6,
    payload: {
      show: 'winter-ridge-2026',
      name: 'Garage door',
      node: 'media-garage',
      channelRange: { startChannel: 15361, channelCount: 4096 },
      geometry: { width: 32, height: 32, pixelFormat: 'rgbw' },
      frameRate: 40,
      output: { transport: 'hdmi', hdmi: { display: 'HDMI-1' } },
      ...overrides,
    },
    updatedAt: '2026-08-30T20:41:00Z',
    createdByPrincipalId: 'p1',
    createdByPrincipalName: 'erbartos',
    source: 'api',
  } as unknown as ShowSurfaceConfigResponse
}

function manifest(overrides: Partial<NodeAssetManifest> = {}): NodeAssetManifest {
  return {
    node: 'media-garage',
    state: 'not_ready',
    reason: 'One expected asset has not arrived.',
    missing: [],
    gaps: [],
    extra: [],
    observedAt: '2026-08-30T20:41:00Z',
    ...overrides,
  } as unknown as NodeAssetManifest
}

function screenTree(nodes: Node[], model: Partial<Model> = {}) {
  return (
    <ModelContext.Provider
      value={{
        ...initialModel(),
        nodes,
        session: signedIn(['config:write']),
        serverTime: '2026-08-30T21:07:00Z',
        serverTimeReceivedAt: Date.now(),
        ...model,
      }}
    >
      <MemoryRouter initialEntries={['/monitor/fleet/node/media-garage']}>
        <Routes>
          <Route path="/monitor/fleet/node/:nodeId" element={<NodeDetail />} />
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>
  )
}

function renderScreen(nodes: Node[], model: Partial<Model> = {}) {
  return render(screenTree(nodes, model))
}

describe('Node detail', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    stubs.listConfigObjects = () => new Promise(() => {})
    stubs.putShowSurface = () => new Promise(() => {})
    stubs.deleteShowSurface = () => new Promise(() => {})
    stubs.getShowSurfaceRevisions = () => new Promise(() => {})
    stubs.listShowSurfacesForNode = () => new Promise(() => {})
    stubs.getShowSurface = () => new Promise(() => {})
    stubs.getNodeAssetManifest = () => new Promise(() => {})
    stubs.declareNode = () => new Promise(() => {})
    stubs.deleteNodeDeclaration = () => new Promise(() => {})
    stubs.previewNodeDelete = () => new Promise(() => {})
    stubs.runDiscovery = () => new Promise(() => {})
    stubs.applyRenderSurface = () => new Promise(() => {})
    stubs.listAssets = () => new Promise(() => {})
    stubs.clearRenderSurface = () => new Promise(() => {})
    stubs.restartRenderPipeline = () => new Promise(() => {})
    stubs.probeRenderTransport = () => new Promise(() => {})
    stubs.resyncNodeAssets = () => new Promise(() => {})
    stubs.listAudioAlignmentRuns = () => new Promise(() => {})
    stubs.startAudioAlignmentRun = () => new Promise(() => {})
    stubs.getAudioAlignmentRun = () => new Promise(() => {})
    stubs.stopAudioAlignmentRun = () => new Promise(() => {})
  })

  it('renders the drawer title and the mock’s section labels in order', () => {
    renderScreen([node()])
    const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)
    expect(headings).toEqual([
      'Garage bay projector host',
      'Identity',
      'Signals',
      'Drift recording',
      'Capabilities',
      'Surfaces on this node',
      'Assets held locally',
      'Delete this node',
    ])
  })

  it('says a node never advertised audio rather than showing it as failing, in the Signals section', () => {
    renderScreen([node({ audio: [] })])
    expect(screen.getByText(/never advertised audio/)).toBeInTheDocument()
  })

  it('never wraps a Signals row value in a status chip', () => {
    renderScreen([
      node({
        render: [
          {
            resource: { kind: 'surface', id: 'front' },
            signal: 'surface.frames.rate',
            value: 'x',
            unit: null,
            state: 'stale',
            reason: 'value has not been reconfirmed within its 45s validity window',
            observedAt: '2026-08-30T20:15:00Z',
            collectedAt: '2026-08-30T20:15:00Z',
            source: 'agent',
            quality: 'reported',
          },
        ] as unknown as Node['render'],
      }),
    ])
    expect(screen.getByText('x')).toBeInTheDocument()
    expect(screen.getByText(/^stale/)).toBeInTheDocument()
    expect(screen.getByText(/value has not been reconfirmed within its 45s validity window/)).toBeInTheDocument()
  })

  it('says the agent went away when a last will was received', () => {
    renderScreen([
      node({
        controlPlane: { state: 'offline', reason: 'No heartbeat within the expected interval.' },
        evidence: {
          heartbeat: { observedAt: '2026-08-30T20:15:00Z', state: 'stale' },
          hello: { observedAt: '2026-08-12T09:41:00Z', state: 'current' },
          lastWill: { observedAt: '2026-08-30T20:41:07Z', state: 'current', value: false },
        } as unknown as Node['evidence'],
      }),
    ])
    expect(screen.getByText(/Last will received at/)).toBeInTheDocument()
    expect(screen.getByText(/The agent stopped\./)).toBeInTheDocument()
  })

  it('does not claim the agent went away when the last-will record still says online', () => {
    renderScreen([
      node({
        controlPlane: { state: 'offline', reason: 'No heartbeat within the expected interval.' },
        evidence: {
          heartbeat: { observedAt: '2026-08-30T20:15:00Z', state: 'stale' },
          hello: { observedAt: '2026-08-12T09:41:00Z', state: 'current' },
          lastWill: { observedAt: '2026-08-30T20:41:07Z', state: 'current', value: true },
        } as unknown as Node['evidence'],
      }),
    ])
    expect(screen.queryByText(/Last will received at/)).not.toBeInTheDocument()
    expect(screen.getByText(/The cause is unknown/)).toBeInTheDocument()
  })

  it('does not claim a last will when the evidence is not_collected', () => {
    renderScreen([
      node({
        controlPlane: { state: 'offline', reason: 'No heartbeat within the expected interval.' },
        evidence: {
          heartbeat: { observedAt: '2026-08-30T20:15:00Z', state: 'stale' },
          hello: { observedAt: '2026-08-12T09:41:00Z', state: 'current' },
          lastWill: { observedAt: null, state: 'not_collected' },
        } as unknown as Node['evidence'],
      }),
    ])
    expect(screen.queryByText(/Last will received at/)).not.toBeInTheDocument()
    expect(screen.getByText(/The agent stopped or the network dropped/)).toBeInTheDocument()
  })

  it('renders capabilities from the node’s own list and states the no-audio-routing fact', () => {
    renderScreen([node({ capabilities: [{ id: 'display.hdmi', version: 1, attributes: { outputs: 2 } }] })])
    expect(screen.getAllByText('display.hdmi').length).toBeGreaterThan(0)
    expect(screen.getByText(/This node has no audio output\./)).toBeInTheDocument()
    expect(screen.getByText(/reports a count but no names/)).toBeInTheDocument()
  })

  it('lists the manifest’s missing, gaps and extra entries', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:07:00Z',
        manifest: manifest({
          missing: [{ assetId: 'a1', sequence: 'rooftop-finale', filename: 'rooftop-finale.fseq', contentHash: 'sha256:b1e7', sizeBytes: 4096 }],
          gaps: [{ sequence: 'carol-of-the-bells', surfaces: ['garage-door'] }],
          extra: [{ contentHash: 'sha256:aaaa', filename: 'stray.fseq', sizeBytes: 512 }],
        }),
      })
    renderScreen([node()])
    await waitFor(() => expect(screen.getByText('rooftop-finale.fseq')).toBeInTheDocument())
    expect(screen.getByText('carol-of-the-bells')).toBeInTheDocument()
    expect(screen.getByText('stray.fseq')).toBeInTheDocument()
    expect(screen.queryByText(/matches/i)).not.toBeInTheDocument()
  })

  it('renders state "unknown" as the check not being performed, never as not ready', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest({ state: 'unknown', reason: 'No inventory report has ever arrived.' }) })
    renderScreen([node()])
    await waitFor(() => expect(screen.getByText('Unknown')).toBeInTheDocument())
    expect(screen.getAllByText('No verdict').length).toBeGreaterThan(0)
    expect(screen.queryByText('Not ready')).not.toBeInTheDocument()
  })

  it('marks Re-sync all inert and states the offline reason when the node is offline', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    renderScreen([node({ controlPlane: { state: 'offline', reason: 'No heartbeat within the expected interval.' } })])
    await waitFor(() => expect(screen.getByRole('button', { name: 'Re-sync all' })).toBeDisabled())
    expect(screen.getByText('Sync cannot run while the node is offline.')).toBeInTheDocument()
  })

  it('Re-sync all calls the resync route, then reloads the manifest and states its real outstanding-request state', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    let manifestCalls = 0
    stubs.getNodeAssetManifest = () => {
      manifestCalls += 1
      const withRequest =
        manifestCalls > 1
          ? {
              resyncRequest: {
                commandId: 'cmd-1', state: 'dispatched' as const, outcomeReason: null,
                issuedAt: '2026-08-30T21:08:00Z', resolvedAt: null,
              },
            }
          : {}
      return Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest(withRequest) })
    }
    let calledWith: string | null = null
    stubs.resyncNodeAssets = (nodeId: string) => {
      calledWith = nodeId
      return Promise.resolve({ node: nodeId, acceptedAt: '2026-08-30T21:08:00Z' })
    }
    renderScreen([node()], { session: signedIn(['config:write', 'asset:write']) })
    const button = await screen.findByRole('button', { name: 'Re-sync all' })
    fireEvent.click(button)
    await waitFor(() => expect(screen.getByText('Waiting for the node')).toBeInTheDocument())
    expect(calledWith).toBe('media-garage')
    expect(screen.queryByText(/Re-sync accepted/)).not.toBeInTheDocument()
  })

  it('states a resolved re-sync request as confirmed, with the coordinator’s own reason', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:07:00Z',
        manifest: manifest({
          resyncRequest: {
            commandId: 'cmd-1', state: 'resolved', outcomeReason: 'a fresh inventory report was received at 2026-08-30T21:08:05Z and the repair was requested against it',
            issuedAt: '2026-08-30T21:08:00Z', resolvedAt: '2026-08-30T21:08:05Z',
          },
        }),
      })
    renderScreen([node()])
    await waitFor(() => expect(screen.getByText('Confirmed')).toBeInTheDocument())
    expect(screen.getByText(/a fresh inventory report was received/)).toBeInTheDocument()
  })

  it('states a timed-out re-sync request as failed, with the sweep’s own reason', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:07:00Z',
        manifest: manifest({
          resyncRequest: {
            commandId: 'cmd-1', state: 'failed', outcomeReason: 'the node did not report a fresh inventory within 30s',
            issuedAt: '2026-08-30T21:08:00Z', resolvedAt: '2026-08-30T21:08:30Z',
          },
        }),
      })
    renderScreen([node()])
    await waitFor(() => expect(screen.getByText('Failed')).toBeInTheDocument())
    expect(screen.getByText(/did not report a fresh inventory/)).toBeInTheDocument()
  })

  it('shows no re-sync request note when this node has never had one', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    renderScreen([node()])
    await screen.findByRole('button', { name: 'Re-sync all' })
    expect(screen.queryByText('Waiting for the node')).not.toBeInTheDocument()
    expect(screen.queryByText('Confirmed')).not.toBeInTheDocument()
    expect(screen.queryByText('Failed')).not.toBeInTheDocument()
  })

  describe('deleting the node', () => {
    const preview = (overrides: Record<string, unknown> = {}) => ({
      serverTime: '2026-08-30T21:07:00Z',
      nodeId: 'media-garage',
      fingerprint: 'fp-1',
      summary: 'Deleting media-garage removes 2 items and changes 1 other.',
      blockedReason: '',
      objects: [
        { kind: 'node', id: 'media-garage', name: 'Garage', show: '', outcome: 'deleted', loses: ['The node is no longer declared.'], after: [] },
        { kind: 'show', id: 'xmas', name: 'Christmas', show: 'xmas', outcome: 'changed', loses: ["The show's audio nodes no longer include media-garage."], after: [] },
        { kind: 'show.cue', id: 'c1', name: 'Opening', show: 'xmas', outcome: 'changed', loses: [], after: ['The timecode comes from porch at the default start offset.'] },
      ],
      showsWithoutAudioNode: [{ id: 'xmas', name: 'Christmas', summary: 'This show is left with no audio node set.' }],
      ...overrides,
    })

    function open(options: Parameters<typeof renderScreen>[1] = {}) {
      stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
      stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
      renderScreen([node()], options)
    }
    const typeId = (value = 'media-garage') => fireEvent.change(screen.getByLabelText('Type media-garage to confirm'), { target: { value } })
    const button = () => screen.getByRole('button', { name: 'Delete node' })

    it('reads the list only once the operator types, and stays disabled while reading', () => {
      const load = vi.fn(() => new Promise(() => {}))
      stubs.previewNodeDelete = load
      open()
      expect(load).not.toHaveBeenCalled()
      typeId()
      typeId('media-garag')
      typeId()
      expect(load).toHaveBeenCalledTimes(1)
      expect(screen.getByText('Reading what deleting changes.')).toBeInTheDocument()
      expect(button()).toBeDisabled()
    })

    it('shows the list and deletes only what it listed once the id is typed', async () => {
      stubs.previewNodeDelete = () => Promise.resolve(preview())
      const remove = vi.fn(() => Promise.resolve())
      stubs.deleteNodeDeclaration = remove
      open()
      typeId('media')
      expect(await screen.findByText('Show Christmas (2)')).toBeInTheDocument()
      expect(screen.getByText('Not in a show (1)')).toBeInTheDocument()
      expect(screen.getByText('This show is left with no audio node set.').closest('.sm-notice')).not.toBeNull()
      expect(screen.getByText('The timecode comes from porch at the default start offset.')).toBeInTheDocument()
      expect(screen.queryByText('Nothing else names this node.')).not.toBeInTheDocument()
      expect(button()).toBeDisabled()
      typeId()
      fireEvent.click(button())
      await waitFor(() => expect(remove).toHaveBeenCalledWith('media-garage', 'fp-1'))
    })

    it('says nothing else names the node', async () => {
      stubs.previewNodeDelete = () => Promise.resolve(preview({ objects: [preview().objects[0]], showsWithoutAudioNode: [] }))
      open()
      typeId()
      expect(await screen.findByText('Nothing else names this node.')).toBeInTheDocument()
      expect(button()).not.toBeDisabled()
    })

    it('stays disabled on a failed read and reads again on Retry', async () => {
      stubs.previewNodeDelete = () => Promise.reject(new ApiError('The list could not be built.', 500))
      open()
      typeId()
      expect(await screen.findByText('The list could not be built.')).toBeInTheDocument()
      expect(button()).toBeDisabled()
      stubs.previewNodeDelete = () => Promise.resolve(preview())
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
      await waitFor(() => expect(button()).not.toBeDisabled())
    })

    it('shows the coordinator’s refusal and reads the list again', async () => {
      const load = vi.fn().mockResolvedValueOnce(preview()).mockResolvedValue(preview({ blockedReason: 'FPP is playing. Stop it, then delete.' }))
      stubs.previewNodeDelete = load
      stubs.deleteNodeDeclaration = () => Promise.reject(new ApiError('Something changed since the list was shown.', 409))
      open()
      typeId()
      await waitFor(() => expect(button()).not.toBeDisabled())
      fireEvent.click(button())
      expect(await screen.findByText('Something changed since the list was shown.')).toBeInTheDocument()
      expect(await screen.findByText('FPP is playing. Stop it, then delete.')).toBeInTheDocument()
      expect(load).toHaveBeenCalledTimes(2)
    })

    it('empties the id after a refusal and then sends the new fingerprint', async () => {
      stubs.previewNodeDelete = vi.fn().mockResolvedValueOnce(preview()).mockResolvedValue(preview({ fingerprint: 'fp-2' }))
      const remove = vi.fn().mockRejectedValueOnce(new ApiError('The list has changed.', 409)).mockResolvedValue(undefined)
      stubs.deleteNodeDeclaration = remove
      open()
      typeId()
      await waitFor(() => expect(button()).not.toBeDisabled())
      fireEvent.click(button())
      expect(await screen.findByText('The list has changed.')).toBeInTheDocument()
      expect(await screen.findByText('Show Christmas (2)')).toBeInTheDocument()
      expect(screen.getByLabelText('Type media-garage to confirm')).toHaveValue('')
      expect(button()).toBeDisabled()
      typeId()
      fireEvent.click(button())
      await waitFor(() => expect(remove).toHaveBeenLastCalledWith('media-garage', 'fp-2'))
    })

    it('keeps the button usable beside a blocked reason and shows a repeated sentence once', async () => {
      const blocked = 'FPP is playing. Stop it, then delete.'
      stubs.previewNodeDelete = () => Promise.resolve(preview({ blockedReason: blocked }))
      stubs.deleteNodeDeclaration = () => Promise.reject(new ApiError(blocked, 409))
      open()
      typeId()
      expect(await screen.findByText(blocked)).toBeInTheDocument()
      expect(button()).not.toBeDisabled()
      fireEvent.click(button())
      expect(await screen.findByText('Delete failed')).toBeInTheDocument()
      await screen.findByText('Show Christmas (2)')
      expect(screen.getAllByText(blocked)).toHaveLength(1)
    })

    it('shows an unknown kind and result as sent, and a name equal to its kind once', async () => {
      const object = { show: '', loses: [], after: [] }
      stubs.previewNodeDelete = () =>
        Promise.resolve(
          preview({
            objects: [
              { ...object, kind: 'new.kind', id: 'n1', name: 'Thing', outcome: 'moved' },
              { ...object, kind: 'node-enrollment', id: 'e1', name: 'Enrollment code', outcome: 'kept' },
              { ...object, kind: 'show.weatherdelay', id: 'w1', name: 'Weather delay', outcome: 'changed' },
            ],
            showsWithoutAudioNode: [],
          }),
        )
      open()
      typeId()
      expect(await screen.findByRole('cell', { name: 'new.kind: Thing' })).toBeInTheDocument()
      expect(screen.getByRole('cell', { name: 'moved' })).toBeInTheDocument()
      expect(screen.getByRole('cell', { name: 'Enrollment code' })).toBeInTheDocument()
      expect(screen.getByRole('cell', { name: 'Weather delay' })).toBeInTheDocument()
    })

    it('clears the field and the list when the page moves to another node', async () => {
      stubs.previewNodeDelete = () => Promise.resolve(preview())
      stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
      stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
      render(
        <ModelContext.Provider
          value={{ ...initialModel(), session: signedIn(['config:write']), nodes: [node(), node({ nodeId: 'porch' })] }}
        >
          <MemoryRouter initialEntries={['/nodes/media-garage']}>
            <Link to="/nodes/porch">Other node</Link>
            <Routes>
              <Route path="/nodes/:nodeId" element={<NodeDetail />} />
            </Routes>
          </MemoryRouter>
        </ModelContext.Provider>,
      )
      typeId()
      expect(await screen.findByText('Show Christmas (2)')).toBeInTheDocument()
      fireEvent.click(screen.getByRole('link', { name: 'Other node' }))
      expect(screen.getByLabelText('Type porch to confirm')).toHaveValue('')
      expect(screen.queryByText('Show Christmas (2)')).not.toBeInTheDocument()
      expect(button()).toBeDisabled()
    })

    it('reads nothing and stays disabled without config:write', () => {
      const load = vi.fn(() => new Promise(() => {}))
      stubs.previewNodeDelete = load
      open({ session: signedIn([]) })
      typeId()
      expect(button()).toBeDisabled()
      expect(button()).toHaveAttribute('title')
      expect(load).not.toHaveBeenCalled()
    })
  })

  it('saves the label edit through declareNode and reports a failure without blanking the block', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    stubs.declareNode = vi.fn().mockRejectedValue(new Error('The coordinator refused this write.'))
    renderScreen([node()])
    const input = screen.getByLabelText('Label')
    fireEvent.change(input, { target: { value: 'New label' } })
    fireEvent.click(screen.getByRole('button', { name: /Save label/ }))
    await waitFor(() => expect(screen.getByText(/refused this write/)).toBeInTheDocument())
    expect(screen.getByText('Identity')).toBeInTheDocument()
    expect(stubs.declareNode).toHaveBeenCalledWith('media-garage', 'New label', '')
  })

  it('declares an undeclared node from the Declared row without a label edit', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    stubs.declareNode = vi.fn().mockResolvedValue({})
    const undeclared = node()
    renderScreen([{ ...undeclared, declaration: { ...undeclared.declaration, declared: false, declaredAt: null, declaredByPrincipalId: null, declaredByPrincipalName: null } }])
    expect(screen.getByText('Not declared')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Declare node' }))
    await waitFor(() => expect(stubs.declareNode).toHaveBeenCalledWith('media-garage', 'Garage bay projector host', ''))
  })

  it('shows no Declare button on a declared node', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    renderScreen([node()])
    expect(screen.queryByRole('button', { name: 'Declare node' })).not.toBeInTheDocument()
  })

  it('renders surfaces assigned to this node with their own geometry and rendering state', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
    stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    renderScreen([node()])
    await waitFor(() => expect(screen.getByText('Garage door')).toBeInTheDocument())
    expect(screen.getByText(/32×32 rgbw/)).toBeInTheDocument()
    expect(screen.getByText('winter-ridge-2026')).toBeInTheDocument()
  })

  describe('surface editor', () => {
    const listOf = (kind: string, objects: { id: string; label?: string; show?: string }[]) => ({
      serverTime: '2026-08-30T21:07:00Z',
      kind,
      objects: objects.map((o) => ({ id: o.id, label: o.label ?? `Show ${o.id}`, show: o.show ?? o.id, currentRevision: 1, updatedAt: '2026-08-30T20:41:00Z' })),
    })
    const lookups = (showIds: string[], surfaceIds: { id: string; show?: string }[] = []) => (kind: string) =>
      Promise.resolve(kind === 'show' ? listOf('show', showIds.map((id) => ({ id }))) : listOf('show.surface', surfaceIds))
    const emptySurfaces = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
    const notFound = () => Promise.reject(new ApiError('No such surface.', 404))
    const openAdd = async () => {
      await waitFor(() => expect(screen.getByRole('button', { name: 'Add surface' })).toBeEnabled())
      fireEvent.click(screen.getByRole('button', { name: 'Add surface' }))
    }
    const fillNewSurface = async (name = 'Front') => {
      await waitFor(() => expect(screen.getByLabelText('Show')).not.toBeDisabled())
      fireEvent.change(screen.getByLabelText('Name'), { target: { value: name } })
      fireEvent.change(screen.getByLabelText('NDI source name'), { target: { value: 'front-ndi' } })
    }

    it('opens the editor from Add surface with this node fixed and no show chosen when several shows exist', async () => {
      stubs.listShowSurfacesForNode = emptySurfaces
      stubs.listConfigObjects = lookups(['a', 'b'])
      renderScreen([node()])
      await openAdd()
      const nodeField = await screen.findByLabelText('Node')
      expect(nodeField).toHaveValue('media-garage')
      expect(nodeField).toBeDisabled()
      expect(screen.getByLabelText('Show')).toHaveValue('')
      expect(screen.getByRole('button', { name: 'Create surface' })).toBeDisabled()
    })

    it('defaults the show to the active show, else to the only show', async () => {
      stubs.listShowSurfacesForNode = emptySurfaces
      stubs.listConfigObjects = lookups(['a', 'b'])
      renderScreen([node()], { currentRuns: { activeShow: { configured: true, show: 'b' } } } as unknown as Partial<Model>)
      await openAdd()
      await waitFor(() => expect(screen.getByLabelText('Show')).toHaveValue('b'))
      cleanup()

      stubs.listConfigObjects = lookups(['only'])
      renderScreen([node()])
      await openAdd()
      await waitFor(() => expect(screen.getByLabelText('Show')).toHaveValue('only'))
    })

    it('opens the editor while the surface list is still loading', async () => {
      stubs.listShowSurfacesForNode = () => new Promise(() => {})
      stubs.listConfigObjects = lookups(['only'])
      renderScreen([node()])
      fireEvent.click(screen.getByRole('button', { name: 'Add surface' }))
      await waitFor(() => expect(screen.getByLabelText('Show')).toHaveValue('only'))
    })

    it('opens the editor after the surface list failed to read', async () => {
      stubs.listShowSurfacesForNode = () => Promise.reject(new ApiError('Coordinator unreachable.', 503))
      stubs.listConfigObjects = lookups(['only'])
      renderScreen([node()])
      await waitFor(() => expect(screen.getByText('Coordinator unreachable.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Add surface' }))
      await waitFor(() => expect(screen.getByLabelText('Show')).toHaveValue('only'))
    })

    it('offers Try again when the show list cannot be read, and recovers', async () => {
      stubs.listShowSurfacesForNode = emptySurfaces
      stubs.listConfigObjects = () => Promise.reject(new ApiError('Coordinator unreachable.', 503))
      renderScreen([node()])
      await openAdd()
      await waitFor(() => expect(screen.getAllByText('Coordinator unreachable.').length).toBeGreaterThan(0))
      stubs.listConfigObjects = lookups(['only'])
      const section = document.getElementById('nd-surf')?.closest('section') as HTMLElement
      fireEvent.click(await within(section).findByRole('button', { name: 'Try again' }))
      await waitFor(() => expect(screen.getByLabelText('Show')).toHaveValue('only'))
    })

    it('closes the editor with Close', async () => {
      stubs.listShowSurfacesForNode = emptySurfaces
      stubs.listConfigObjects = lookups(['only'])
      renderScreen([node()])
      await openAdd()
      await waitFor(() => expect(screen.getByLabelText('Show')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'Close' }))
      expect(screen.queryByLabelText('Show')).not.toBeInTheDocument()
    })

    it('saves with the chosen show and this node, then reloads the list', async () => {
      const list = vi.fn().mockResolvedValue({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [] })
      stubs.listShowSurfacesForNode = list
      stubs.listConfigObjects = lookups(['only'])
      stubs.getShowSurface = notFound
      stubs.putShowSurface = vi.fn().mockResolvedValue(surfaceResponse({ name: 'Front' }))
      stubs.getShowSurfaceRevisions = () => new Promise(() => {})
      renderScreen([node()])
      await openAdd()
      await fillNewSurface()
      fireEvent.click(screen.getByRole('button', { name: 'Create surface' }))
      await waitFor(() => expect(stubs.putShowSurface).toHaveBeenCalled())
      const [id, payload] = (stubs.putShowSurface as ReturnType<typeof vi.fn>).mock.calls[0] as [string, { show: string; node: string }]
      expect(id).toBe('front')
      expect(payload.show).toBe('only')
      expect(payload.node).toBe('media-garage')
      await waitFor(() => expect(list.mock.calls.length).toBeGreaterThan(1))
      expect(screen.getByRole('button', { name: 'Save surface' })).toBeInTheDocument()
    })

    it('after a create, tracks the new surface: its row is selected and Add surface opens a fresh editor', async () => {
      const created = surfaceResponse({ name: 'Front', output: { transport: 'ndi', ndi: { sourceName: 'front-ndi' } } } as never)
      created.id = 'front'
      let stored = false
      stubs.listShowSurfacesForNode = () =>
        Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: stored ? [surfaceSummary({ id: 'front', label: 'Front' })] : [] })
      stubs.listConfigObjects = lookups(['winter-ridge-2026'])
      stubs.getShowSurface = (id: never) => (stored && (id as string) === 'front' ? Promise.resolve(created) : notFound())
      stubs.putShowSurface = () => {
        stored = true
        return Promise.resolve(created)
      }
      stubs.getShowSurfaceRevisions = () => new Promise(() => {})
      renderScreen([node()])
      await openAdd()
      await fillNewSurface()
      fireEvent.click(screen.getByRole('button', { name: 'Create surface' }))
      const row = await screen.findByRole('row', { name: 'Edit Front' })
      await waitFor(() => expect(row).toHaveAttribute('aria-current', 'true'))
      expect(screen.getByRole('button', { name: 'Save surface' })).toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: 'Add surface' }))
      await waitFor(() => expect(screen.getByRole('button', { name: 'Create surface' })).toBeInTheDocument())
      expect(screen.getByLabelText('Name')).toHaveValue('')
      expect(screen.getByRole('row', { name: 'Edit Front' })).not.toHaveAttribute('aria-current')
    })

    it('shows the coordinator message verbatim when a save is refused', async () => {
      const refusal = 'Another surface on this node already uses channels 1 to 100 in this show.'
      stubs.listShowSurfacesForNode = emptySurfaces
      stubs.listConfigObjects = lookups(['only'])
      stubs.getShowSurface = notFound
      stubs.putShowSurface = () => Promise.reject(new ApiError(refusal, 409))
      renderScreen([node()])
      await openAdd()
      await fillNewSurface()
      fireEvent.click(screen.getByRole('button', { name: 'Create surface' }))
      await waitFor(() => expect(screen.getByText(refusal)).toBeInTheDocument())
    })

    it('blocks an id that already names a surface on another node or show', async () => {
      stubs.listShowSurfacesForNode = emptySurfaces
      stubs.listConfigObjects = lookups(['only'], [{ id: 'front', show: 'other-show' }])
      stubs.putShowSurface = vi.fn()
      renderScreen([node()])
      await openAdd()
      await fillNewSurface('Front')
      const create = screen.getByRole('button', { name: 'Create surface' })
      await waitFor(() => expect(create).toBeDisabled())
      expect(create).toHaveAttribute('title', 'The id "front" already names another surface. Choose a different id.')
    })

    it('opens an existing surface, links its row to the show, and reloads the list after a delete', async () => {
      const list = vi.fn().mockResolvedValue({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
      stubs.listShowSurfacesForNode = list
      stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
      stubs.listConfigObjects = lookups(['winter-ridge-2026'], [{ id: 'garage-door' }])
      stubs.getShowSurfaceRevisions = () => new Promise(() => {})
      stubs.deleteShowSurface = vi.fn().mockResolvedValue(undefined)
      renderScreen([node()])
      await waitFor(() => expect(screen.getByText('Garage door')).toBeInTheDocument())
      expect(screen.getByRole('link', { name: 'winter-ridge-2026' })).toHaveAttribute('href', '/shows/winter-ridge-2026/presentation?surface=garage-door')
      fireEvent.click(screen.getByText('Garage door'))
      await waitFor(() => expect(screen.getByRole('button', { name: 'Save surface' })).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type Garage door to confirm'), { target: { value: 'Garage door' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete surface' }))
      await waitFor(() => expect(stubs.deleteShowSurface).toHaveBeenCalledWith('garage-door'))
      await waitFor(() => expect(list.mock.calls.length).toBeGreaterThan(1))
      expect(screen.queryByRole('button', { name: 'Save surface' })).not.toBeInTheDocument()
    })
  })

  const activeShow = (show: string | null) =>
    ({ serverTime: '2026-08-30T21:07:00Z', activeShow: show === null ? { configured: false } : { configured: true, show }, runs: [] }) as never

  const fseq = (sequence: string, overrides: Record<string, unknown> = {}) => ({
    id: `asset-${sequence}`, show: 'winter-ridge-2026', sequence, targetKind: 'node', target: 'media-garage', mediaType: 'fseq', current: true, ...overrides,
  })

  function renderSequences(assets: unknown[] | Error, model: Partial<Model> = {}) {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
    stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
    stubs.listAssets = vi.fn(() => (assets instanceof Error ? Promise.reject(assets) : Promise.resolve({ serverTime: '', assets })))
    stubs.applyRenderSurface = vi.fn().mockResolvedValue({ outcome: 'confirmed', outcomeReason: 'ok', pipelineFailed: false })
    return renderScreen([node()], { session: signedIn(['config:write', 'render:command']), currentRuns: activeShow('winter-ridge-2026'), ...model })
  }

  const optionTexts = (element: HTMLElement) => Array.from((element as HTMLSelectElement).options).map((option) => option.textContent)

  it('offers only the active show sequences with exactly one current FSEQ for this node', async () => {
    renderSequences([
      fseq('preshow-loop'),
      fseq('barn', { targetKind: 'show', target: '' }),
      fseq('twice'),
      fseq('twice', { targetKind: 'show', target: '' }),
      fseq('elsewhere', { target: 'other-node' }),
      fseq('old', { current: false }),
      fseq('song', { mediaType: 'audio' }),
    ])
    await screen.findByRole('option', { name: 'preshow-loop' })
    expect(optionTexts(screen.getByLabelText('Sequence id'))).toEqual(['Select a sequence…', 'barn', 'preshow-loop'])
    expect(stubs.listAssets).toHaveBeenCalledWith({ show: 'winter-ridge-2026' })
    expect(screen.getByRole('button', { name: 'Apply' })).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Sequence id'), { target: { value: 'barn' } })
    fireEvent.click(screen.getByRole('button', { name: 'Apply' }))
    await waitFor(() => expect(stubs.applyRenderSurface).toHaveBeenCalledWith('media-garage', 'garage-door', 'barn'))
  })

  it('keeps typing available when the sequences cannot be read', async () => {
    renderSequences(new Error('no route to host'))
    expect(await screen.findByText("The show's sequences could not be read. Type the sequence id.")).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Sequence id'), { target: { value: ' typed-one ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Apply' }))
    await waitFor(() => expect(stubs.applyRenderSurface).toHaveBeenCalledWith('media-garage', 'garage-door', 'typed-one'))
  })

  it('picks up a sequence uploaded while the screen is open, keeping the chosen one', async () => {
    renderSequences([fseq('preshow-loop')])
    await screen.findByRole('option', { name: 'preshow-loop' })
    fireEvent.change(screen.getByLabelText('Sequence id'), { target: { value: 'preshow-loop' } })
    let finish: (value: unknown) => void = () => {}
    stubs.listAssets = () => new Promise((resolve) => { finish = resolve })
    fireEvent.click(screen.getByRole('button', { name: 'Reload sequences' }))
    expect(screen.getByRole('button', { name: 'Reading…' })).toBeDisabled()
    expect(screen.getByLabelText('Sequence id')).toHaveValue('preshow-loop')
    finish({ serverTime: '', assets: [fseq('preshow-loop'), fseq('uploaded')] })
    await screen.findByRole('option', { name: 'uploaded' })
    expect(screen.getByLabelText('Sequence id')).toHaveValue('preshow-loop')
  })

  it('offers the reload when the list is empty, and typing when the reload fails', async () => {
    renderSequences([])
    await screen.findByText(/No sequence has exactly one FSEQ file/)
    stubs.listAssets = () => Promise.reject(new Error('no route to host'))
    fireEvent.click(screen.getByRole('button', { name: 'Reload sequences' }))
    expect(await screen.findByText("The show's sequences could not be read. Type the sequence id.")).toBeInTheDocument()
    expect(screen.getByLabelText('Sequence id').tagName).toBe('INPUT')
  })

  it('keeps typing available when the active show cannot be read', async () => {
    renderSequences([], { currentRuns: null, currentRunsFetchFailed: true })
    expect(await screen.findByText('The active show could not be read. Type the sequence id.')).toBeInTheDocument()
    expect(screen.getByLabelText('Sequence id').tagName).toBe('INPUT')
  })

  it.each([
    ['no sequence qualifies', {}, 'No sequence has exactly one FSEQ file for this node. Upload the FSEQ, or remove the extras.'],
    ['no show is active', { currentRuns: activeShow(null) }, 'No show is active. Activate a show first.'],
    ['another show is active', { currentRuns: activeShow('other-show') }, 'This surface belongs to show winter-ridge-2026, which is not active. Activate that show first.'],
  ])('says what is needed when %s', async (_name, model, text) => {
    renderSequences([], model)
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Apply' })).toBeDisabled()
  })

  it('keeps a chosen sequence visible and marked once it is no longer offered', async () => {
    const view = renderSequences([fseq('preshow-loop')])
    await screen.findByRole('option', { name: 'preshow-loop' })
    fireEvent.change(screen.getByLabelText('Sequence id'), { target: { value: 'preshow-loop' } })
    view.rerender(screenTree([node()], { session: signedIn(['config:write', 'render:command']), currentRuns: activeShow('other-show') }))
    expect(screen.getByLabelText('Sequence id')).toHaveValue('preshow-loop')
    expect(screen.getByRole('option', { name: 'preshow-loop, not found' })).toBeInTheDocument()
  })

  it('dispatches the four render controls against the surface assigned to this node', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
    stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    const result = { outcome: 'confirmed', outcomeReason: 'The node reported running.', pipelineFailed: false }
    stubs.applyRenderSurface = vi.fn().mockResolvedValue(result)
    stubs.clearRenderSurface = vi.fn().mockResolvedValue(result)
    stubs.restartRenderPipeline = vi.fn().mockResolvedValue(result)
    stubs.probeRenderTransport = vi.fn().mockResolvedValue(result)
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [fseq('preshow-loop')] })
    renderScreen([node()], { session: signedIn(['config:write', 'render:command']), currentRuns: activeShow('winter-ridge-2026') })

    await screen.findByRole('option', { name: 'preshow-loop' })
    fireEvent.change(screen.getByLabelText('Sequence id'), { target: { value: 'preshow-loop' } })
    fireEvent.click(screen.getByRole('button', { name: 'Apply' }))
    await waitFor(() => expect(stubs.applyRenderSurface).toHaveBeenCalledWith('media-garage', 'garage-door', 'preshow-loop'))
    // Every control is disabled until the previous command answers.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Clear' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Clear' }))
    await waitFor(() => expect(stubs.clearRenderSurface).toHaveBeenCalledWith('media-garage', 'garage-door'))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Restart pipeline' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Restart pipeline' }))
    await waitFor(() => expect(stubs.restartRenderPipeline).toHaveBeenCalledWith('media-garage', 'garage-door'))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Probe transport' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Probe transport' }))
    await waitFor(() => expect(stubs.probeRenderTransport).toHaveBeenCalledWith('media-garage', 'garage-door'))
  })

  it('shows the node’s own reason when the node did not carry out an apply', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
    stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    const reason = 'render.surface.apply: starting frame writer: fseq: requested channel range is not covered by this file'
    stubs.applyRenderSurface = vi.fn().mockResolvedValue({ outcome: 'unconfirmed', outcomeState: 'current', outcomeReason: reason, pipelineFailed: false })
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [fseq('preshow-loop')] })
    renderScreen([node()], { session: signedIn(['config:write', 'render:command']), currentRuns: activeShow('winter-ridge-2026') })

    await screen.findByRole('option', { name: 'preshow-loop' })
    fireEvent.change(screen.getByLabelText('Sequence id'), { target: { value: 'preshow-loop' } })
    fireEvent.click(screen.getByRole('button', { name: 'Apply' }))
    await waitFor(() => expect(screen.getByText(reason)).toBeInTheDocument())
    expect(screen.getByText('Not confirmed')).toBeInTheDocument()
    expect(screen.queryByText('Confirmed')).not.toBeInTheDocument()
  })

  it('renders a current beyond_threshold alignment row as a warn status, not a blank state', () => {
    renderScreen([
      node({
        audio: [
          {
            resource: { kind: 'node', id: 'media-garage' },
            signal: 'node.audio.clock.alignment.state',
            value: 'beyond_threshold',
            unit: null,
            state: 'current',
            reason: null,
            observedAt: '2026-08-30T20:41:00Z',
            collectedAt: '2026-08-30T20:41:00Z',
            source: 'node-audio:media-garage',
            quality: 'reported',
          },
        ] as unknown as Node['audio'],
      }),
    ])
    const status = screen.getByText('beyond threshold')
    expect(status.closest('.sm-status')).toHaveClass('sm-status--warn')
  })

  it('renders a current within_threshold alignment row as a good status', () => {
    renderScreen([
      node({
        audio: [
          {
            resource: { kind: 'node', id: 'media-garage' },
            signal: 'node.audio.clock.alignment.state',
            value: 'within_threshold',
            unit: null,
            state: 'current',
            reason: null,
            observedAt: '2026-08-30T20:41:00Z',
            collectedAt: '2026-08-30T20:41:00Z',
            source: 'node-audio:media-garage',
            quality: 'reported',
          },
        ] as unknown as Node['audio'],
      }),
    ])
    const status = screen.getByText('within threshold')
    expect(status.closest('.sm-status')).toHaveClass('sm-status--good')
  })

  it('renders a substituted audio setting as a warning sentence in operator words', () => {
    renderScreen([
      node({
        audio: [
          { resource: { kind: 'node', id: 'media-garage' }, signal: 'node.audio.settings.state', value: 'substituted', unit: null, state: 'current', reason: null, observedAt: '2026-08-30T20:41:00Z', collectedAt: '2026-08-30T20:41:00Z', source: 'node-audio:media-garage', quality: 'reported' },
          { resource: { kind: 'node', id: 'media-garage' }, signal: 'node.audio.settings.substituted_fields', value: 'DuckFadeDurationMs', unit: null, state: 'current', reason: null, observedAt: '2026-08-30T20:41:00Z', collectedAt: '2026-08-30T20:41:00Z', source: 'node-audio:media-garage', quality: 'reported' },
          { resource: { kind: 'node', id: 'media-garage' }, signal: 'node.audio.settings.reason', value: 'DuckFadeDurationMs 0 is not positive', unit: null, state: 'current', reason: null, observedAt: '2026-08-30T20:41:00Z', collectedAt: '2026-08-30T20:41:00Z', source: 'node-audio:media-garage', quality: 'reported' },
        ] as unknown as Node['audio'],
      }),
    ])
    expect(screen.getByText(/could not apply Duck fade duration/)).toBeInTheDocument()
    expect(screen.getByText('substituted').closest('.sm-status')).toHaveClass('sm-status--warn')
    expect(screen.queryByText('node.audio.settings.substituted_fields')).not.toBeInTheDocument()
  })

  it('shows the not-found treatment naming the id when the node is not in the model', () => {
    renderScreen([])
    expect(screen.getAllByText(/media-garage/).length).toBeGreaterThan(0)
    expect(screen.getByText(/no record of this node/i)).toBeInTheDocument()
  })
})

describe('Node detail · Drift recording', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    stubs.listShowSurfacesForNode = () => new Promise(() => {})
    stubs.getShowSurface = () => new Promise(() => {})
    stubs.getNodeAssetManifest = () => new Promise(() => {})
    stubs.listAudioAlignmentRuns = () => new Promise(() => {})
    stubs.startAudioAlignmentRun = () => new Promise(() => {})
    stubs.getAudioAlignmentRun = () => new Promise(() => {})
    stubs.stopAudioAlignmentRun = () => new Promise(() => {})
  })

  function run(overrides: Partial<{ id: string; stoppedAt: string | null; stoppedBy: string | null; stoppedByPrincipalId: string | null }> = {}) {
    return {
      id: overrides.id ?? 'run-1',
      nodeId: 'media-garage',
      startedAt: '2026-08-30T20:00:00Z',
      stoppedAt: overrides.stoppedAt !== undefined ? overrides.stoppedAt : '2026-08-30T21:00:00Z',
      startedBy: 'erbartos',
      startedByPrincipalId: 'p1',
      stoppedBy: overrides.stoppedBy !== undefined ? overrides.stoppedBy : 'erbartos',
      stoppedByPrincipalId: overrides.stoppedByPrincipalId !== undefined ? overrides.stoppedByPrincipalId : 'p1',
      stopReason: null,
    }
  }

  function detail(runOverrides: Parameters<typeof run>[0] = {}, summaryOverrides: Partial<{
    sampleCount: number
    maxExcursionOffsetMs: number | null
    maxExcursionSampledAt: string | null
    driftRateMsPerHour: number | null
    driftRateUnavailableReason: string
  }> = {}) {
    return {
      serverTime: '2026-08-30T21:07:00Z',
      run: run(runOverrides),
      samples: [],
      truncated: false,
      summary: {
        sampleCount: summaryOverrides.sampleCount ?? 120,
        firstSampleAt: '2026-08-30T20:00:00Z',
        lastSampleAt: '2026-08-30T21:00:00Z',
        maxExcursionOffsetMs: summaryOverrides.maxExcursionOffsetMs !== undefined ? summaryOverrides.maxExcursionOffsetMs : 4.2,
        maxExcursionSampledAt: summaryOverrides.maxExcursionSampledAt !== undefined ? summaryOverrides.maxExcursionSampledAt : '2026-08-30T20:45:00Z',
        driftRateMsPerHour: summaryOverrides.driftRateMsPerHour !== undefined ? summaryOverrides.driftRateMsPerHour : 0.8,
        ...(summaryOverrides.driftRateUnavailableReason !== undefined ? { driftRateUnavailableReason: summaryOverrides.driftRateUnavailableReason } : {}),
      },
    }
  }

  function audioNode(overrides: Partial<Node> = {}) {
    return node({ capabilities: [{ id: 'audio.output.local', version: 1, attributes: {} }], ...overrides })
  }

  const withAudioCommand = { session: signedIn(['audio:command']) }

  const driftStop = () =>
    within(screen.getByRole('heading', { level: 2, name: 'Drift recording' }).closest('section')!).getByRole('button', { name: 'Stop' })

  it('renders with no runs', async () => {
    stubs.listAudioAlignmentRuns = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', runs: [] })

    renderScreen([audioNode()], withAudioCommand)

    expect(await screen.findByRole('button', { name: 'Start drift recording' })).toBeInTheDocument()
    expect(screen.getByText('No completed drift recording exists for this node.')).toBeInTheDocument()
  })

  it('shows the section as an audio-output absence for a node with no audio capability, rather than an unusable control', async () => {
    renderScreen([node()])

    await waitFor(() => expect(screen.getByRole('heading', { level: 2, name: 'Drift recording' })).toBeInTheDocument())
    expect(screen.getByText(/cannot record drift/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Start drift recording' })).not.toBeInTheDocument()
  })

  it('disables Start and names the missing audio:command scope for a session that only holds config:write', async () => {
    stubs.listAudioAlignmentRuns = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', runs: [] })

    renderScreen([audioNode()], { session: signedIn(['config:write']) })

    const button = await screen.findByRole('button', { name: 'Start drift recording' })
    expect(button).toBeDisabled()
    expect(button).toHaveAttribute('title', expect.stringContaining('audio:command'))
  })

  it('start dispatches and the new run appears', async () => {
    let listCalls = 0
    stubs.listAudioAlignmentRuns = () => {
      listCalls += 1
      return Promise.resolve({
        serverTime: '2026-08-30T21:07:00Z',
        runs: listCalls === 1 ? [] : [run({ id: 'run-2', stoppedAt: null, stoppedBy: null, stoppedByPrincipalId: null })],
      })
    }
    let started = false
    stubs.startAudioAlignmentRun = () => {
      started = true
      return Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', run: run({ id: 'run-2', stoppedAt: null, stoppedBy: null, stoppedByPrincipalId: null }) })
    }
    stubs.getAudioAlignmentRun = () => Promise.resolve(detail({ id: 'run-2', stoppedAt: null, stoppedBy: null, stoppedByPrincipalId: null }))

    renderScreen([audioNode()], withAudioCommand)

    await waitFor(() => expect(screen.getByRole('button', { name: 'Start drift recording' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Start drift recording' }))

    await waitFor(() => expect(started).toBe(true))
    await waitFor(() => expect(driftStop()).toBeInTheDocument())
    expect(screen.getByText(/Started/)).toBeInTheDocument()
    expect(await screen.findByText(/120 samples/)).toBeInTheDocument()
  })

  it('shows the coordinator’s refusal when a start is refused with a 409', async () => {
    stubs.listAudioAlignmentRuns = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', runs: [] })
    const start = vi.fn().mockRejectedValue(new ApiError('this node already has an active audio alignment run', 409, 'https://showmesh.dev/problems/conflict'))
    stubs.startAudioAlignmentRun = start

    renderScreen([audioNode()], withAudioCommand)

    fireEvent.click(await screen.findByRole('button', { name: 'Start drift recording' }))
    expect(await screen.findByText('this node already has an active audio alignment run')).toBeInTheDocument()
    expect(start).toHaveBeenCalledWith('media-garage')
  })

  it('stop dispatches against the active run', async () => {
    let listCalls = 0
    stubs.listAudioAlignmentRuns = () => {
      listCalls += 1
      return Promise.resolve({
        serverTime: '2026-08-30T21:07:00Z',
        runs: listCalls === 1 ? [run({ id: 'run-2', stoppedAt: null, stoppedBy: null, stoppedByPrincipalId: null })] : [run({ id: 'run-2' })],
      })
    }
    let stoppedRunId: string | null = null
    stubs.stopAudioAlignmentRun = (_nodeId: string, runId: string) => {
      stoppedRunId = runId
      return Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', run: run({ id: 'run-2' }) })
    }
    stubs.getAudioAlignmentRun = () => Promise.resolve(detail({ id: 'run-2' }))

    renderScreen([audioNode()], withAudioCommand)

    await waitFor(() => expect(driftStop()).toBeInTheDocument())
    fireEvent.click(driftStop())

    await waitFor(() => expect(stoppedRunId).toBe('run-2'))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Start drift recording' })).toBeInTheDocument())
  })

  it('refetches the run list on a failed stop rather than leaving a stale active run showing', async () => {
    let listCalls = 0
    stubs.listAudioAlignmentRuns = () => {
      listCalls += 1
      return Promise.resolve({
        serverTime: '2026-08-30T21:07:00Z',
        runs: listCalls === 1 ? [run({ id: 'run-2', stoppedAt: null, stoppedBy: null, stoppedByPrincipalId: null })] : [run({ id: 'run-2' })],
      })
    }
    stubs.stopAudioAlignmentRun = () => Promise.reject(new Error('network error'))
    stubs.getAudioAlignmentRun = () => Promise.resolve(detail({ id: 'run-2' }))

    renderScreen([audioNode()], withAudioCommand)

    await waitFor(() => expect(driftStop()).toBeInTheDocument())
    fireEvent.click(driftStop())

    // The section reloads after the refusal, so read the strip once the new list is in.
    expect(await screen.findByRole('button', { name: 'Start drift recording' })).toBeInTheDocument()
    expect(screen.getByText('Stop failed')).toBeInTheDocument()
    expect(listCalls).toBeGreaterThan(1)
  })

  it('reports a run list read failure honestly', async () => {
    stubs.listAudioAlignmentRuns = () => Promise.reject(new Error('coordinator unreachable'))

    renderScreen([audioNode()], withAudioCommand)

    expect(await screen.findByText('coordinator unreachable')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Start drift recording' })).not.toBeInTheDocument()
  })

  it('renders a null drift rate with its reason, never a zero', async () => {
    stubs.listAudioAlignmentRuns = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', runs: [run()] })
    stubs.getAudioAlignmentRun = () =>
      Promise.resolve(detail({}, { sampleCount: 1, maxExcursionOffsetMs: null, maxExcursionSampledAt: null, driftRateMsPerHour: null, driftRateUnavailableReason: 'fewer than two samples' }))

    renderScreen([audioNode()], withAudioCommand)

    await waitFor(() => expect(screen.getByText(/drift rate unavailable/)).toBeInTheDocument())
    expect(screen.getByText(/fewer than two samples/)).toBeInTheDocument()
    expect(screen.getByText(/1 sample/)).toBeInTheDocument()
    expect(screen.queryByText(/max excursion/)).not.toBeInTheDocument()
  })

  it('renders sample count and both summary numbers when the API returns them', async () => {
    stubs.listAudioAlignmentRuns = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', runs: [run()] })
    stubs.getAudioAlignmentRun = () => Promise.resolve(detail())

    renderScreen([audioNode()], withAudioCommand)

    await waitFor(() => expect(screen.getByText(/120 samples/)).toBeInTheDocument())
    expect(screen.getByText(/max excursion 4.2 ms/)).toBeInTheDocument()
    expect(screen.getByText(/drift 0.8 ms\/hour/)).toBeInTheDocument()
  })

  it('requests only 1 sample per run detail read, since the summary covers the full series regardless of limit', async () => {
    stubs.listAudioAlignmentRuns = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', runs: [run()] })
    let seenLimit: number | undefined
    stubs.getAudioAlignmentRun = (_nodeId: string, _runId: string, limit?: number) => {
      seenLimit = limit
      return Promise.resolve(detail())
    }

    renderScreen([audioNode()], withAudioCommand)

    await waitFor(() => expect(seenLimit).toBe(1))
  })

  it('uses a date-and-clock format for run times, since a run can span days', async () => {
    stubs.listAudioAlignmentRuns = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', runs: [run()] })
    stubs.getAudioAlignmentRun = () => Promise.resolve(detail())

    renderScreen([audioNode()], withAudioCommand)

    const expectedStart = formatDateClock('2026-08-30T20:00:00Z')
    await waitFor(() => expect(screen.getByText(new RegExp(expectedStart!.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')))).toBeInTheDocument())
  })
})

describe('Node detail · Sync status', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    stubs.listShowSurfacesForNode = () => new Promise(() => {})
    stubs.getShowSurface = () => new Promise(() => {})
    stubs.getNodeAssetManifest = () => new Promise(() => {})
  })

  function evidence(signal: string, overrides: Partial<ObservationEntry> = {}): ObservationEntry {
    return {
      resource: { kind: 'node', id: 'media-garage' },
      signal,
      value: null,
      unit: null,
      state: 'current',
      reason: null,
      observedAt: '2026-08-30T20:41:00Z',
      collectedAt: '2026-08-30T20:41:00Z',
      source: 'test',
      quality: 'direct',
      validForSeconds: 30,
      ...overrides,
    }
  }

  function audioNodeWithSync(overrides: Partial<Node> = {}) {
    return node({
      capabilities: [{ id: 'audio.output.local', version: 1, attributes: {} }],
      audio: [
        evidence('node.audio.clock.local', { value: 'usb-audio-0' }),
        evidence('node.audio.clock.local.source', { value: 'derived' }),
        evidence('node.audio.sync.state', { value: 'locked' }),
        evidence('node.audio.sync.follows', { value: 'PTP 000fd4fffe06553a:0' }),
        evidence('node.audio.sync.offset_ns', { value: 200 }),
      ],
      clock: [evidence('node.clock.ptp.frequency_ppm', { value: 15.29 })],
      ...overrides,
    })
  }

  async function missingRouteLines() {
    const copy = 'Route M4: the device is not connected. Reconnect it or pick another route in Node routing.'
    const lines = () => screen.queryAllByRole('paragraph').filter((line) => line.textContent === copy)
    await waitFor(() => expect(lines()).not.toHaveLength(0))
    return lines()
  }

  it('names a held route the node reports as gone', async () => {
    renderScreen([
      node({
        capabilities: [
          {
            id: 'audio.output.local',
            version: 1,
            attributes: { missingRoutes: [{ route: 'hw:CARD=M4,DEV=0', reason: 'Interface hw:CARD=M4 is no longer found on this node.' }] },
          },
        ],
      }),
    ])

    expect(await missingRouteLines()).toHaveLength(1)
  })

  it('names a card once when its program and LTC routes are both gone', async () => {
    const reason = 'Interface hw:CARD=M4 is no longer found on this node.'
    renderScreen([
      node({
        capabilities: [
          {
            id: 'audio.output.local',
            version: 1,
            attributes: {
              missingRoutes: [
                { route: 'hw:CARD=M4,DEV=0', reason },
                { route: 'hw:CARD=M4,DEV=1', reason },
              ],
            },
          },
        ],
      }),
    ])

    expect(await missingRouteLines()).toHaveLength(1)
  })

  it('shows the sync block for a node that carries the audio capability', async () => {
    renderScreen([audioNodeWithSync()])

    const heading = await screen.findByRole('heading', { level: 2, name: 'Clock and sync' })
    const section = heading.closest('section')!
    expect(within(section).getByText('Sync: Locked. Follows PTP 000fd4fffe06553a:0, δ 0.2 µs')).toBeInTheDocument()
    expect(within(section).getByText('Clock steered +15.29 ppm')).toBeInTheDocument()
    expect(within(section).getByText('usb-audio-0')).toBeInTheDocument()
  })

  it('shows nothing for a node with no audio capability', async () => {
    renderScreen([node()])

    await waitFor(() => expect(screen.getByRole('heading', { level: 2, name: 'Identity' })).toBeInTheDocument())
    expect(screen.queryByRole('heading', { level: 2, name: 'Clock and sync' })).not.toBeInTheDocument()
  })
})

describe('Node detail · Now playing', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-08-30T21:07:00Z'))
  })

  afterEach(() => {
    vi.useRealTimers()
    cleanup()
    vi.restoreAllMocks()
    stubs.listShowSurfacesForNode = () => new Promise(() => {})
    stubs.getShowSurface = () => new Promise(() => {})
    stubs.getNodeAssetManifest = () => new Promise(() => {})
  })

  function sessionEvidence(sessionId: string, signal: string, overrides: Partial<ObservationEntry> = {}): ObservationEntry {
    return {
      resource: { kind: 'audio_session', id: sessionId },
      signal,
      value: null,
      unit: null,
      state: 'current',
      reason: null,
      observedAt: '2026-08-30T21:06:55Z',
      collectedAt: '2026-08-30T21:06:55Z',
      source: 'test',
      quality: 'direct',
      validForSeconds: 30,
      ...overrides,
    }
  }

  function audioNodeWithSession(overrides: Partial<Node> = {}) {
    return node({
      capabilities: [{ id: 'audio.output.local', version: 1, attributes: {} }],
      audio: [
        sessionEvidence('background', 'audio_session.source_role', { value: 'background' }),
        sessionEvidence('background', 'audio_session.playlist.item_id', { value: 'song-42' }),
        sessionEvidence('background', 'audio_session.state', { value: 'playing' }),
        sessionEvidence('background', 'audio_session.position_ms', { value: 10_000 }),
      ],
      ...overrides,
    })
  }

  it('renders the section for a node with the audio capability, showing item, state and position', async () => {
    renderScreen([audioNodeWithSession()])

    const heading = await screen.findByRole('heading', { level: 2, name: 'Now playing' })
    const section = heading.closest('section')!
    expect(within(section).getByText('background')).toBeInTheDocument()
    expect(within(section).getByText('background bed')).toBeInTheDocument()
    expect(within(section).getByText('song-42')).toBeInTheDocument()
    expect(within(section).getByText('playing')).toBeInTheDocument()
    expect(within(section).getByText(/0:15\.0/)).toBeInTheDocument()
  })

  it('shows nothing for a node with no audio capability', async () => {
    renderScreen([node()])

    await waitFor(() => expect(screen.getByRole('heading', { level: 2, name: 'Identity' })).toBeInTheDocument())
    expect(screen.queryByRole('heading', { level: 2, name: 'Now playing' })).not.toBeInTheDocument()
  })

  it('shows the no-session absence for an audio node reporting no session', async () => {
    renderScreen([audioNodeWithSession({ audio: [] })])

    const heading = await screen.findByRole('heading', { level: 2, name: 'Now playing' })
    const section = heading.closest('section')!
    expect(within(section).getByText('No audio session is running on this node.')).toBeInTheDocument()
  })
})

describe('Node detail · Cue catalog override', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    stubs.listShowSurfacesForNode = () => new Promise(() => {})
    stubs.getShowSurface = () => new Promise(() => {})
    stubs.getNodeAssetManifest = () => new Promise(() => {})
    stubs.getNodeCueCatalog = () => new Promise(() => {})
    stubs.deployNodeCueCatalog = () => new Promise(() => {})
  })

  function catalogResponse() {
    return {
      serverTime: '2026-08-30T21:07:00Z',
      node: 'media-garage',
      configured: true,
      show: 'winter-ridge-2026',
      generation: 3,
      revision: 'rev-9',
      entries: [],
      acknowledgedStatus: 'catalog-current',
    }
  }

  const conflictDetail =
    'the Cue catalog resolved for node "media-garage" cannot be deployed: cues "cue-a" and "cue-b" both hold exclusive claim ' +
    '"program-audio-route:media-garage:usb-interface"; a concurrent claim is refused, never silently preempted (H0.5). Fix the ' +
    'authoring conflict, or resend with override: true to deploy anyway and accept the conflict.'

  function claimConflictError() {
    return new ApiError(conflictDetail, 409, 'https://showmesh.dev/problems/cue-catalog-claim-conflict')
  }

  // Acceptance: "Deploy anyway" appears only after the overridable 409,
  // showing the real conflict text from that response.
  it('shows "Deploy anyway" naming the real conflict after an overridable 409', async () => {
    stubs.getNodeCueCatalog = () => Promise.resolve(catalogResponse())
    stubs.deployNodeCueCatalog = () => Promise.reject(claimConflictError())

    renderScreen([node()])

    await waitFor(() => expect(screen.getByRole('button', { name: 'Deploy cue catalog' })).toBeInTheDocument())
    expect(screen.queryByRole('button', { name: 'Deploy anyway' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Deploy cue catalog' }))

    await waitFor(() => expect(screen.getByRole('button', { name: 'Deploy anyway' })).toBeInTheDocument())
    expect(screen.getByText(new RegExp('cue-a.*cue-b', 's'))).toBeInTheDocument()
    expect(screen.getByText(new RegExp('program-audio-route:media-garage:usb-interface'))).toBeInTheDocument()
  })

  it('says a surface has no assignment and redeploys the cue catalog without naming a sequence', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
    stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    stubs.getNodeCueCatalog = () => Promise.resolve(catalogResponse())
    stubs.deployNodeCueCatalog = vi.fn().mockResolvedValue({ outcome: 'confirmed', reason: 'The node confirmed the catalog.', revision: 3 })
    renderScreen([node()], { session: signedIn(['config:write', 'render:command']) })

    await waitFor(() => expect(screen.getByRole('button', { name: 'Redeploy cue catalog' })).toBeEnabled())
    expect(screen.getByText(/is not rendering this surface/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Redeploy cue catalog' }))
    await waitFor(() => expect(stubs.deployNodeCueCatalog).toHaveBeenCalledWith('media-garage', undefined))
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Confirmed'))
  })

  it.each([
    ['winter-ridge-2026', true],
    ['halloween-2026', false],
  ])('shows why a surface failed, and offers the redeploy only for the active show (active: %s)', async (show, offered) => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
    stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    stubs.getNodeCueCatalog = () => Promise.resolve(catalogResponse())
    const reading = (signal: string, value: string) => ({ resource: { kind: 'surface', id: 'garage-door' }, signal, value, state: 'current', observedAt: '2026-08-30T21:06:59Z' })
    const render = [reading('surface.pipeline.state', 'failed'), reading('surface.pipeline.reason', 'It was cleared.')] as unknown as Node['render']
    renderScreen([node({ render })], {
      session: signedIn(['config:write', 'render:command']),
      currentRuns: { activeShow: { configured: true, show } } as unknown as Model['currentRuns'],
    })

    const row = await screen.findByRole('row', { name: 'Edit Garage door' })
    expect(within(row).getByText('It was cleared.')).toBeInTheDocument()
    expect(screen.queryAllByRole('button', { name: 'Redeploy cue catalog' })).toHaveLength(offered ? 1 : 0)
  })

  it('keeps the missing-assignment redeploy disabled when no cue catalog is configured', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
    stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    stubs.getNodeCueCatalog = () => Promise.resolve({ ...catalogResponse(), configured: false })
    renderScreen([node()], { session: signedIn(['config:write', 'render:command']) })

    const redeploy = await screen.findByRole('button', { name: 'Redeploy cue catalog' })
    // It is also disabled while the catalog loads, so wait for the reason.
    await waitFor(() => expect(redeploy).toHaveAttribute('title', 'No active-show cue catalog is configured.'))
    expect(redeploy).toBeDisabled()
  })

  it('offers Deploy anyway from the missing-assignment redeploy after a claim conflict', async () => {
    stubs.listShowSurfacesForNode = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', kind: 'show.surface', objects: [surfaceSummary()] })
    stubs.getShowSurface = () => Promise.resolve(surfaceResponse())
    stubs.getNodeAssetManifest = () => Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', manifest: manifest() })
    stubs.getNodeCueCatalog = () => Promise.resolve(catalogResponse())
    stubs.deployNodeCueCatalog = vi.fn().mockRejectedValueOnce(claimConflictError()).mockResolvedValue({ outcome: '', revision: 3 })
    renderScreen([node()], { session: signedIn(['config:write', 'render:command']) })

    await waitFor(() => expect(screen.getByRole('button', { name: 'Redeploy cue catalog' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Redeploy cue catalog' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Deploy anyway' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Deploy anyway' }))
    const dialog = await screen.findByRole('dialog', { name: /deploy anyway/i })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Deploy anyway' }))
    await waitFor(() => expect(stubs.deployNodeCueCatalog).toHaveBeenLastCalledWith('media-garage', true))
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Still resolving'))
  })

  // Acceptance: "Deploy anyway" opens an in-page confirmation naming the
  // conflict, never a native window.confirm, and issues no deploy on cancel.
  it('opens a kit confirmation naming the conflict and issues no deploy when cancelled', async () => {
    stubs.getNodeCueCatalog = () => Promise.resolve(catalogResponse())
    let deployCalls = 0
    stubs.deployNodeCueCatalog = (_nodeId: string, override?: boolean) => {
      deployCalls += 1
      if (override === undefined) return Promise.reject(claimConflictError())
      return Promise.resolve({
        commandId: 'cmd-1', idempotencyKey: 'idem-1', node: 'media-garage', replay: false,
        show: 'winter-ridge-2026', generation: 3, revision: 'rev-9', outcome: 'confirmed',
        acknowledgedRevision: 'rev-9', dispatchedAt: '2026-08-30T21:07:00Z', resolvedAt: '2026-08-30T21:07:01Z',
      })
    }
    const confirmSpy = vi.spyOn(window, 'confirm')

    renderScreen([node()])
    await waitFor(() => expect(screen.getByRole('button', { name: 'Deploy cue catalog' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Deploy cue catalog' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Deploy anyway' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: 'Deploy anyway' }))
    const dialog = await screen.findByRole('dialog', { name: /deploy anyway/i })
    expect(within(dialog).getByText(new RegExp('cue-a.*cue-b', 's'))).toBeInTheDocument()
    expect(confirmSpy).not.toHaveBeenCalled()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(deployCalls).toBe(1)
  })

  // Acceptance: confirming in the dialog issues the deploy with
  // override=true, and the dialog does not appear until it is clicked.
  it('issues the deploy with override=true only after the dialog confirmation is accepted', async () => {
    stubs.getNodeCueCatalog = () => Promise.resolve(catalogResponse())
    let seenOverride: unknown
    stubs.deployNodeCueCatalog = (_nodeId: string, override?: boolean) => {
      if (override === undefined) return Promise.reject(claimConflictError())
      seenOverride = override
      return Promise.resolve({
        commandId: 'cmd-1', idempotencyKey: 'idem-1', node: 'media-garage', replay: false,
        show: 'winter-ridge-2026', generation: 3, revision: 'rev-9', outcome: 'confirmed',
        acknowledgedRevision: 'rev-9', dispatchedAt: '2026-08-30T21:07:00Z', resolvedAt: '2026-08-30T21:07:01Z',
      })
    }

    renderScreen([node()])
    await waitFor(() => expect(screen.getByRole('button', { name: 'Deploy cue catalog' })).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Deploy cue catalog' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Deploy anyway' })).toBeInTheDocument())
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Deploy anyway' }))
    const dialog = await screen.findByRole('dialog', { name: /deploy anyway/i })
    expect(seenOverride).toBeUndefined()

    fireEvent.click(within(dialog).getByRole('button', { name: 'Deploy anyway' }))
    await waitFor(() => expect(seenOverride).toBe(true))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})

describe('Node detail · reached at its route', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    stubs.listShowSurfacesForNode = () => new Promise(() => {})
    stubs.getShowSurface = () => new Promise(() => {})
    stubs.getNodeAssetManifest = () => new Promise(() => {})
  })

  // D-021/D-022: this route no longer renders NodeDetail as a full page;
  // it opens the same content as a wide Drawer over Monitor > Fleet.
  it('opens the wide drawer with node content, not a standalone page', async () => {
    const { Monitor } = await import('./Monitor')
    render(
      <ModelContext.Provider
        value={{
          ...initialModel(),
          nodes: [node()],
          session: signedIn(['config:write']),
          serverTime: '2026-08-30T21:07:00Z',
          serverTimeReceivedAt: Date.now(),
        }}
      >
        <MemoryRouter initialEntries={['/monitor/fleet/node/media-garage']}>
          <Routes>
            <Route path="/monitor/fleet" element={<Monitor />} />
            <Route path="/monitor/fleet/node/:nodeId" element={<Monitor />} />
          </Routes>
        </MemoryRouter>
      </ModelContext.Provider>,
    )
    const dialog = screen.getByRole('dialog')
    expect(dialog.className).toContain('sm-drawer--wide')
    expect(within(dialog).getByRole('heading', { name: 'Garage bay projector host', level: 2 })).toBeInTheDocument()
    expect(within(dialog).getByRole('heading', { name: 'Identity', level: 2 })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Fleet', level: 2 })).toBeInTheDocument()
  })
})

describe('Node detail · Audio test', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-08-30T21:07:00Z'))
  })

  afterEach(() => {
    vi.useRealTimers()
    cleanup()
    sessionStorage.clear()
    for (const name of ['getNodeAudioTest', 'playNodeAudioTest', 'pauseNodeAudioTest', 'resumeNodeAudioTest', 'stopNodeAudioTest', 'silenceAudioNode', 'listAssets'] as const) {
      stubs[name] = () => new Promise(() => {})
    }
  })

  const audio = { session: signedIn(['audio:command']) }
  const idle = /^The node reported no audio test .+ ago\.$/

  function response(overrides: Record<string, unknown> = {}) {
    return {
      serverTime: '2026-08-30T21:07:00Z',
      nodeId: 'media-garage',
      sessionId: 'node-test',
      allowed: true,
      notAllowedReason: '',
      filesReportedAt: '2026-08-30T21:06:00Z',
      filesReason: '',
      files: [
        { contentHash: 'sha256:aaaaaaaaaaaa1111', name: 'intro.wav', filename: 'intro.wav', sizeBytes: 100 },
        { contentHash: 'sha256:bbbbbbbbbbbb2222', name: 'intro.wav', filename: 'intro.wav', sizeBytes: 100 },
      ],
      ...overrides,
    }
  }

  function ready(overrides: Record<string, unknown> = {}) {
    stubs.getNodeAudioTest = () => Promise.resolve(response(overrides))
    stubs.listAssets = () => Promise.resolve({ assets: [{ contentHash: 'sha256:bbbbbbbbbbbb2222', show: 'winter', sequence: 'opener' }] })
  }

  function reading(signal: string, value: unknown, observedAt = '2026-08-30T21:06:55Z'): ObservationEntry {
    return {
      resource: { kind: 'audio_session', id: 'node-test' },
      signal,
      value: value as ObservationEntry['value'],
      unit: null,
      state: 'current',
      reason: null,
      observedAt,
      collectedAt: observedAt,
      source: 'test',
      quality: 'direct',
      validForSeconds: 30,
    }
  }

  function audioNode(readings: ObservationEntry[] = []) {
    return node({ capabilities: [{ id: 'audio.output.local', version: 1, attributes: {} }], audio: readings })
  }

  const testing = (state: string, observedAt?: string) =>
    audioNode([reading('audio_session.state', state, observedAt), reading('audio_session.position_ms', 10_000, observedAt)])

  async function section() {
    return (await screen.findByRole('heading', { level: 2, name: 'Audio test' })).closest('section')!
  }

  const button = (root: HTMLElement, name: string) => within(root).getByRole('button', { name })

  const command = (outcome: string, reason = '') => Promise.resolve({ outcome, reason })

  it('tells same-named files apart and plays the chosen one once per press', async () => {
    ready()
    const play = vi.fn(() => new Promise(() => {}))
    stubs.playNodeAudioTest = play
    renderScreen([audioNode()], audio)
    const root = await section()

    const select = await within(root).findByLabelText('File to play')
    expect(await within(root).findByRole('option', { name: /winter \/ opener/ })).toBeInTheDocument()
    expect(select).toHaveValue('')
    expect(button(root, 'Play')).toBeDisabled()
    fireEvent.change(select, { target: { value: 'sha256:bbbbbbbbbbbb2222' } })
    fireEvent.click(button(root, 'Play'))
    fireEvent.click(button(root, 'Starting…'))

    expect(play).toHaveBeenCalledTimes(1)
    expect(play).toHaveBeenCalledWith('media-garage', 'sha256:bbbbbbbbbbbb2222')
    expect(button(root, 'Stop')).toBeEnabled()
    // With no report at all, the page claims neither playing nor idle.
    expect(within(root).getByText('Not known yet')).toBeInTheDocument()
    expect(within(root).queryByText(idle)).not.toBeInTheDocument()
    expect(button(root, 'Pause')).toBeEnabled()
  })

  it('pauses a playing test, then stops it', async () => {
    ready()
    const pause = vi.fn(() => command('position'))
    const stop = vi.fn(() => command('stopped'))
    stubs.pauseNodeAudioTest = pause
    stubs.stopNodeAudioTest = stop
    renderScreen([testing('playing')], audio)
    const root = await section()

    expect(within(root).getByText('playing')).toBeInTheDocument()
    expect(within(root).getByText(/0:15\.0/)).toBeInTheDocument()
    fireEvent.click(button(root, 'Pause'))
    fireEvent.click(button(root, 'Stop'))
    await waitFor(() => expect(stop).toHaveBeenCalledWith('media-garage'))
    expect(pause).toHaveBeenCalledWith('media-garage')
  })

  it('offers Resume for a paused test', async () => {
    ready()
    const resume = vi.fn(() => command('started'))
    stubs.resumeNodeAudioTest = resume
    renderScreen([testing('paused')], audio)
    const root = await section()

    await within(root).findByLabelText('File to play')
    fireEvent.click(button(root, 'Resume'))
    await waitFor(() => expect(resume).toHaveBeenCalledWith('media-garage'))
  })

  it('shows the coordinator reason when a test is not allowed and keeps Stop usable', async () => {
    ready({ allowed: false, notAllowedReason: 'A night session is open, so audio tests are off.' })
    renderScreen([audioNode()], audio)
    const root = await section()

    expect(await within(root).findByText('A night session is open, so audio tests are off.')).toBeInTheDocument()
    expect(button(root, 'Play')).toBeDisabled()
    expect(button(root, 'Stop')).toBeEnabled()
  })

  it('says to upload or re-sync when the node holds no audio file', async () => {
    ready({ files: [] })
    renderScreen([audioNode()], audio)
    const root = await section()

    expect(await within(root).findByText(/Upload a file, or re-sync the node/)).toBeInTheDocument()
    expect(button(root, 'Play')).toBeDisabled()
  })

  it.each([
    ['a refusal', () => command('refused', 'The node does not hold that file.'), 'Not done', 'The node does not hold that file.'],
    ['a refused request', () => Promise.reject(new ApiError('Other audio is active.', 409, 'x')), 'Not done', 'Other audio is active.'],
    ['no reply from the node', () => command('unconfirmable', 'The node did not answer in time.'), 'Not confirmed', 'The node did not answer in time. The test may be playing.'],
    ['a request timeout', () => Promise.reject(new ApiError('The request timed out.')), 'Not confirmed', 'The request timed out. The test may be playing.'],
    ['a server error', () => Promise.reject(new ApiError('Something broke.', 500, 'x')), 'Not confirmed', 'Something broke. The test may be playing.'],
  ])('shows the message for %s and keeps the chosen file', async (_case, outcome, label, message) => {
    ready()
    stubs.playNodeAudioTest = outcome
    renderScreen([audioNode()], audio)
    const root = await section()

    const select = await within(root).findByLabelText('File to play')
    fireEvent.change(select, { target: { value: 'sha256:bbbbbbbbbbbb2222' } })
    fireEvent.click(button(root, 'Play'))

    expect(await within(root).findByText(message)).toBeInTheDocument()
    expect(within(root).getByText(label)).toBeInTheDocument()
    expect(select).toHaveValue('sha256:bbbbbbbbbbbb2222')
  })

  it.each(['completed', 'stopped'])('reads as idle once the node reports the test %s', async (state) => {
    ready()
    renderScreen([reported(state)], audio)
    const root = await section()

    expect(await within(root).findByText(idle)).toBeInTheDocument()
  })

  it('marks an old report as old', async () => {
    ready()
    renderScreen([testing('playing', '2026-08-30T21:05:00Z')], audio)
    const root = await section()

    expect(within(root).getByText('Last reported playing. A test may be playing.')).toBeInTheDocument()
    expect(button(root, 'Pause')).toBeEnabled()
  })

  it('says this coordinator does not support the test on a 404', async () => {
    stubs.getNodeAudioTest = () => Promise.reject(new ApiError('no route matches "/api/v1/nodes/media-garage/audio/test"', 404, undefined))
    renderScreen([audioNode()], audio)
    const root = await section()

    expect(await within(root).findByText(/does not support the audio test/)).toBeInTheDocument()
    expect(within(root).queryByRole('button', { name: 'Play' })).not.toBeInTheDocument()
  })

  it('disables the controls and names the scope without audio:command', async () => {
    renderScreen([audioNode()], { session: signedIn(['config:write']) })
    const root = await section()

    expect(within(root).getByText(/"audio:command"/)).toBeInTheDocument()
    expect(button(root, 'Play')).toBeDisabled()
    expect(button(root, 'Stop')).toBeDisabled()
  })

  it('has no section for a node without audio', () => {
    renderScreen([node()], audio)

    expect(screen.queryByRole('heading', { level: 2, name: 'Audio test' })).not.toBeInTheDocument()
  })

  function event(seq: number, category: string): Model['events'][number] {
    return {
      seq: BigInt(seq) as unknown as Model['events'][number]['seq'],
      recordedAt: '2026-08-30T21:00:00Z',
      occurredAt: '2026-08-30T21:00:00Z',
      source: 'audio-test',
      resource: { kind: 'node', id: 'media-garage' },
      category,
      severity: 'warning',
      summary: 's',
      details: {},
      correlationId: null,
    }
  }

  const warning = /may still be playing an audio test/

  const stopReason = 'Node media-garage did not confirm that its audio test stopped, so the test may still be playing. Stop it again, or silence the node.'
  const unconfirmed = {
    stopUnconfirmed: true,
    stopUnconfirmedSince: '2026-08-30T21:00:00Z',
    stopUnconfirmedBy: 'operator',
    stopUnconfirmedReason: stopReason,
  }
  const standingRow = async () => (await screen.findByText(warning)).closest<HTMLElement>('.sm-attn')!

  it('keeps a standing row with the reason, Stop and Silence, and rereads after each', async () => {
    const read = vi.fn(() => Promise.resolve(response(unconfirmed)))
    const stop = vi.fn(() => command('unconfirmable', 'The node did not answer in time.'))
    const silence = vi.fn(() => command('confirmed'))
    stubs.getNodeAudioTest = read
    stubs.stopNodeAudioTest = stop
    stubs.silenceAudioNode = silence
    renderScreen([audioNode()], audio)

    const row = await standingRow()
    expect(row).toHaveTextContent(stopReason)
    expect(row).toHaveTextContent(/First sent .+\./)
    fireEvent.click(button(row, 'Stop'))
    await waitFor(() => expect(read).toHaveBeenCalledTimes(2))
    fireEvent.click(button(row, 'Silence'))
    await waitFor(() => expect(read).toHaveBeenCalledTimes(3))
    expect(stop).toHaveBeenCalledWith('media-garage')
    expect(silence).toHaveBeenCalledWith('media-garage')
  })

  it.each(['completed', 'stopped', 'failed'])('does not read as %s or idle while a stop is unconfirmed', async (state) => {
    ready(unconfirmed)
    renderScreen([reported(state)], audio)
    const root = await section()

    expect(await within(root).findByText('Stop not confirmed')).toBeInTheDocument()
    expect(within(root).queryByText(idle)).not.toBeInTheDocument()
    expect(within(root).queryByText('Failed')).not.toBeInTheDocument()
    expect(button(root, 'Stop')).toBeEnabled()
    expect(button(root, 'Silence')).toBeEnabled()
  })

  it('does not show a ready state beside an unconfirmed stop', async () => {
    ready(unconfirmed)
    renderScreen([reported('ready')], audio)
    const root = await section()

    expect(await within(root).findByText('Stop not confirmed')).toBeInTheDocument()
    expect(within(root).queryByText('ready')).not.toBeInTheDocument()
  })

  it('keeps the row, with Stop and Silence usable, when Play is pressed', async () => {
    ready(unconfirmed)
    renderScreen([audioNode()], audio)
    const root = await section()
    fireEvent.change(await within(root).findByLabelText('File to play'), { target: { value: 'sha256:aaaaaaaaaaaa1111' } })

    fireEvent.click(button(root, 'Play'))

    const row = await standingRow()
    expect(button(row, 'Stop')).toBeEnabled()
    expect(button(row, 'Silence')).toBeEnabled()
  })

  it('drops the row once a reread says the stop is no longer unconfirmed', async () => {
    ready(unconfirmed)
    stubs.silenceAudioNode = () => command('confirmed')
    renderScreen([reported('stopped')], audio)
    const row = await standingRow()

    ready()
    fireEvent.click(button(row, 'Silence'))

    await waitFor(() => expect(screen.queryByText(warning)).not.toBeInTheDocument())
  })

  it('keeps the row and claims nothing is over when a reread fails', async () => {
    ready(unconfirmed)
    const view = renderScreen([reported('stopped')], audio)
    await standingRow()

    stubs.getNodeAudioTest = () => Promise.reject(new Error('coordinator unreachable'))
    view.rerender(screenTree([reported('stopped')], { ...audio, weatherDelayFrames: 1 }))

    expect(await within(await section()).findByText('coordinator unreachable')).toBeInTheDocument()
    expect(screen.getByText(warning)).toBeInTheDocument()
    expect(screen.queryByText(idle)).not.toBeInTheDocument()
  })

  it.each([
    ['the first read fails', false],
    ['a reread fails', true],
  ])('reads as not known, not idle, when %s', async (_name, readOnce) => {
    if (readOnce) ready()
    else stubs.getNodeAudioTest = () => Promise.reject(new Error('coordinator unreachable'))
    const view = renderScreen([reported('completed')], audio)
    const root = await section()
    if (readOnce) {
      await within(root).findByText(idle)
      stubs.getNodeAudioTest = () => Promise.reject(new Error('coordinator unreachable'))
      view.rerender(screenTree([reported('completed')], { ...audio, weatherDelayFrames: 1 }))
    }

    expect(await within(root).findByText('coordinator unreachable')).toBeInTheDocument()
    expect(within(root).getByText('Whether an earlier stop was confirmed is not known. A test may be playing.')).toBeInTheDocument()
    expect(within(root).queryByText(idle)).not.toBeInTheDocument()
  })

  it('takes the row from the node read, not from the events this page holds', async () => {
    ready()
    renderScreen([reported('stopped')], { ...audio, events: [event(1, 'audio.test.stop_unconfirmed')] })

    await within(await section()).findByText(idle)
    expect(screen.queryByText(warning)).not.toBeInTheDocument()
  })

  it('says Not confirmed when a refused Play says its stop went unanswered', async () => {
    const message = 'Audio tests closed while this one was starting, and node media-garage did not confirm that it stopped. Stop the test again.'
    ready()
    stubs.playNodeAudioTest = () => Promise.reject(new ApiError(message, 409, 'x'))
    renderScreen([audioNode()], audio)
    const root = await section()
    fireEvent.change(await within(root).findByLabelText('File to play'), { target: { value: 'sha256:aaaaaaaaaaaa1111' } })

    fireEvent.click(button(root, 'Play'))

    expect(await within(root).findByText(message)).toBeInTheDocument()
    expect(within(root).getByText('Not confirmed')).toBeInTheDocument()
    expect(within(root).queryByText('Not done')).not.toBeInTheDocument()
  })

  const engine = (observedAt = '2026-08-30T21:06:55Z'): ObservationEntry => ({
    ...reading('node.audio.engine.state', 'ready', observedAt),
    resource: { kind: 'node', id: 'media-garage' },
  })

  function reported(state: string, observedAt?: string) {
    return audioNode([engine(observedAt), reading('audio_session.state', state, observedAt), reading('audio_session.position_ms', 0, observedAt)])
  }

  it('shows idle after a command only once the node has reported since', async () => {
    ready()
    stubs.playNodeAudioTest = () => command('started')
    const view = renderScreen([reported('completed')], audio)
    const root = await section()
    expect(await within(root).findByText(idle)).toBeInTheDocument()

    fireEvent.change(await within(root).findByLabelText('File to play'), { target: { value: 'sha256:aaaaaaaaaaaa1111' } })
    fireEvent.click(button(root, 'Play'))
    await waitFor(() => expect(button(root, 'Play')).toBeEnabled())
    expect(within(root).getByText('Not known yet')).toBeInTheDocument()
    expect(button(root, 'Pause')).toBeEnabled()
    expect(button(root, 'Stop')).toBeEnabled()

    view.rerender(screenTree([reported('completed', '2026-08-30T21:07:05Z')], audio))
    expect(await within(root).findByText(idle)).toBeInTheDocument()
  })

  it('offers Silence beside Stop and holds Play while either is in flight', async () => {
    ready()
    const silence = vi.fn(() => new Promise(() => {}))
    stubs.silenceAudioNode = silence
    renderScreen([audioNode()], audio)
    const root = await section()
    fireEvent.change(await within(root).findByLabelText('File to play'), { target: { value: 'sha256:aaaaaaaaaaaa1111' } })
    expect(button(root, 'Play')).toBeEnabled()

    fireEvent.click(button(root, 'Silence'))

    expect(silence).toHaveBeenCalledWith('media-garage')
    expect(button(root, 'Play')).toBeDisabled()
    expect(button(root, 'Stop')).toBeEnabled()
  })

  it('holds Play while a Stop is in flight', async () => {
    ready()
    renderScreen([audioNode()], audio)
    const root = await section()
    fireEvent.change(await within(root).findByLabelText('File to play'), { target: { value: 'sha256:aaaaaaaaaaaa1111' } })

    fireEvent.click(button(root, 'Stop'))

    expect(button(root, 'Play')).toBeDisabled()
  })

  it('will not silence without audio:command, in the section or on the standing row', async () => {
    const old: ObservationEntry = { ...reading('audio_session.state', 'playing', '2026-08-30T20:59:00Z'), state: 'stale' }
    renderScreen([audioNode([old])], { session: signedIn(['config:write']) })
    const root = await section()

    expect(button(root, 'Silence')).toBeDisabled()
    expect(button(screen.getByText(warning).closest<HTMLElement>('.sm-attn')!, 'Silence')).toBeDisabled()
  })

  it('keeps Stop and Silence when a 404 is about the node, not the route', async () => {
    stubs.getNodeAudioTest = () => Promise.reject(new ApiError('Node media-garage is not known to this coordinator.', 404, 'x'))
    renderScreen([audioNode()], audio)
    const root = await section()

    expect(await within(root).findByText('Node media-garage is not known to this coordinator.')).toBeInTheDocument()
    expect(button(root, 'Stop')).toBeEnabled()
    expect(button(root, 'Silence')).toBeEnabled()
  })

  const changes: [string, Node, Partial<Model>][] = [
    ['the night session', audioNode(), { nightSession: { id: 'night-1', state: 'live' } as unknown as Model['nightSession'] }],
    ['the weather delay', audioNode(), { weatherDelayFrames: 1 }],
    ['the node going offline', { ...audioNode(), controlPlane: { state: 'offline', reason: null } }, {}],
    ['a session the node reports', audioNode([reading('audio_session.state', 'playing')]), {}],
    ['a new event for the node', audioNode(), { events: [event(9, 'asset_sync')] }],
  ]

  it.each(changes)('rereads the list when %s changes', async (_name, changed, model) => {
    const read = vi.fn(() => Promise.resolve(response()))
    stubs.getNodeAudioTest = read
    const view = renderScreen([audioNode()], audio)
    await within(await section()).findByLabelText('File to play')

    view.rerender(screenTree([changed], { ...audio, ...model }))

    await waitFor(() => expect(read).toHaveBeenCalledTimes(2))
  })

  it('clears the choice when the chosen file leaves the list', async () => {
    ready()
    const view = renderScreen([audioNode()], audio)
    const root = await section()
    const select = await within(root).findByLabelText('File to play')
    fireEvent.change(select, { target: { value: 'sha256:bbbbbbbbbbbb2222' } })

    ready({ files: [{ contentHash: 'sha256:cccccccccccc3333', name: 'a-new.wav', filename: 'a-new.wav', sizeBytes: 1 }] })
    view.rerender(screenTree([audioNode()], { ...audio, weatherDelayFrames: 1 }))

    await within(root).findByRole('option', { name: /a-new/ })
    expect(select).toHaveValue('')
    expect(button(root, 'Play')).toBeDisabled()
  })

  it('ignores an older read that answers after a newer one', async () => {
    let answerFirst: (value: unknown) => void = () => {}
    stubs.getNodeAudioTest = () => new Promise((resolve) => (answerFirst = resolve))
    const view = renderScreen([audioNode()], audio)
    const root = await section()

    stubs.getNodeAudioTest = () => Promise.resolve(response({ allowed: false, notAllowedReason: 'Show mode is on.' }))
    view.rerender(screenTree([audioNode()], { ...audio, weatherDelayFrames: 1 }))
    await within(root).findByText('Show mode is on.')
    await act(async () => answerFirst(response()))

    expect(within(root).getByText('Show mode is on.')).toBeInTheDocument()
  })

  it('keeps the last list and says why when a reread fails', async () => {
    ready()
    const view = renderScreen([audioNode()], audio)
    const root = await section()
    await within(root).findByLabelText('File to play')

    stubs.getNodeAudioTest = () => Promise.reject(new Error('coordinator unreachable'))
    view.rerender(screenTree([audioNode()], { ...audio, weatherDelayFrames: 1 }))

    expect(await within(root).findByText('coordinator unreachable')).toBeInTheDocument()
    expect(within(root).getByLabelText('File to play')).toBeInTheDocument()
  })

  it('rereads every 30 seconds while the page is visible, without rereading the asset list', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    vi.setSystemTime(new Date('2026-08-30T21:07:00Z'))
    const read = vi.fn(() => Promise.resolve(response()))
    const assets = vi.fn(() => Promise.resolve({ assets: [] }))
    stubs.getNodeAudioTest = read
    stubs.listAssets = assets
    renderScreen([audioNode()], audio)
    await act(async () => {})
    const assetReads = assets.mock.calls.length

    await act(async () => void vi.advanceTimersByTime(30_000))
    expect(read).toHaveBeenCalledTimes(2)
    expect(assets).toHaveBeenCalledTimes(assetReads)

    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    await act(async () => void vi.advanceTimersByTime(60_000))
    expect(read).toHaveBeenCalledTimes(2)
    hidden.mockRestore()
  })

  it.each([
    ['lists a node whose last report had the test on and is now old', 'playing', 'stale', [], true],
    ['does not list an old report of a stopped test', 'stopped', 'stale', [], false],
    ['does not list a current report of a playing test', 'playing', 'current', [], false],
    ['does not list an old report followed by a confirmed stop', 'playing', 'stale', ['audio.test.stopped'], false],
  ] as const)('%s', (_name, state, evidence, categories, shown) => {
    const entry: ObservationEntry = { ...reading('audio_session.state', state, '2026-08-30T20:59:00Z'), state: evidence, validForSeconds: null }
    renderScreen([audioNode([entry])], { events: categories.map((category) => event(1, category)) })

    expect(screen.queryByText(warning) !== null).toBe(shown)
  })

  const noButton = (root: HTMLElement, name: string) => expect(within(root).queryByRole('button', { name })).not.toBeInTheDocument()

  it.each(['started', 'unconfirmable'])('stops reading as paused once Resume answers %s, until the node reports again', async (outcome) => {
    ready()
    stubs.resumeNodeAudioTest = () => command(outcome, outcome === 'started' ? '' : 'The node did not answer in time.')
    const view = renderScreen([reported('paused')], audio)
    const root = await section()
    await within(root).findByLabelText('File to play')

    fireEvent.click(button(root, 'Resume'))

    await waitFor(() => expect(within(root).queryByRole('button', { name: /^Resum/ })).not.toBeInTheDocument())
    expect(within(root).getByText('Not known yet')).toBeInTheDocument()
    expect(within(root).queryByText('paused')).not.toBeInTheDocument()
    expect(button(root, 'Pause')).toBeEnabled()

    view.rerender(screenTree([reported('playing', '2026-08-30T21:07:05Z')], audio))
    expect(within(root).getByText('playing')).toBeInTheDocument()
  })

  it('keeps Pause, not Resume, for a paused reading that has gone old', async () => {
    ready()
    renderScreen([reported('paused', '2026-08-30T21:05:00Z')], audio)
    const root = await section()

    expect(button(root, 'Pause')).toBeEnabled()
    noButton(root, 'Resume')
  })

  it('stops showing a test as playing live once Stop is confirmed', async () => {
    ready()
    stubs.stopNodeAudioTest = () => command('stopped')
    renderScreen([reported('playing')], audio)
    const root = await section()

    fireEvent.click(button(root, 'Stop'))

    await waitFor(() => expect(button(root, 'Stop')).toBeEnabled())
    expect(within(root).getByText('Not known yet')).toBeInTheDocument()
    expect(within(root).queryByText('playing')).not.toBeInTheDocument()
  })

  it('remembers the last command after leaving the page and coming back', async () => {
    ready()
    stubs.stopNodeAudioTest = () => command('unconfirmable', 'The node did not answer in time.')
    const view = renderScreen([reported('completed')], audio)
    fireEvent.click(button(await section(), 'Stop'))
    await waitFor(async () => expect(button(await section(), 'Stop')).toBeEnabled())
    view.unmount()

    renderScreen([reported('completed')], audio)
    const root = await section()

    expect(within(root).getByText('Not known yet')).toBeInTheDocument()
    expect(within(root).queryByText(idle)).not.toBeInTheDocument()
    expect(button(root, 'Pause')).toBeEnabled()
  })

  it('never reads a loaded file as idle', async () => {
    ready()
    renderScreen([reported('ready')], audio)
    const root = await section()

    expect(within(root).getByText('ready')).toBeInTheDocument()
    expect(within(root).queryByText(idle)).not.toBeInTheDocument()
  })

  it.each(['playing', 'paused', 'stopped'])('reads an offline node reporting %s as old', async (state) => {
    ready()
    renderScreen([{ ...reported(state), controlPlane: { state: 'offline', reason: null } }], audio)
    const root = await section()

    expect(within(root).getByText(`Last reported ${state}. A test may be playing.`)).toBeInTheDocument()
    noButton(root, 'Resume')
  })

  it('reads an offline node with no test session as old, not idle', async () => {
    ready()
    renderScreen([{ ...audioNode([engine()]), controlPlane: { state: 'offline', reason: null } }], audio)
    const root = await section()

    expect(within(root).getByText('Stale')).toBeInTheDocument()
    expect(within(root).queryByText(idle)).not.toBeInTheDocument()
  })

  it('ignores an older read that fails after a newer one answered', async () => {
    let failFirst: (reason: unknown) => void = () => {}
    stubs.getNodeAudioTest = () => new Promise((_resolve, reject) => (failFirst = reject))
    const view = renderScreen([audioNode()], audio)
    const root = await section()

    stubs.getNodeAudioTest = () => Promise.resolve(response())
    view.rerender(screenTree([audioNode()], { ...audio, weatherDelayFrames: 1 }))
    await within(root).findByLabelText('File to play')
    await act(async () => failFirst(new Error('coordinator unreachable')))

    expect(within(root).queryByText('coordinator unreachable')).not.toBeInTheDocument()
  })

  it('rereads when the page becomes visible again', async () => {
    const read = vi.fn(() => Promise.resolve(response()))
    stubs.getNodeAudioTest = read
    renderScreen([audioNode()], audio)
    await within(await section()).findByLabelText('File to play')

    await act(async () => void document.dispatchEvent(new Event('visibilitychange')))

    expect(read).toHaveBeenCalledTimes(2)
  })

  it('rereads when only the night session’s state changes', async () => {
    const read = vi.fn(() => Promise.resolve(response()))
    stubs.getNodeAudioTest = read
    const night = (state: string) => ({ ...audio, nightSession: { id: 'night-1', state } as unknown as Model['nightSession'] })
    const view = renderScreen([audioNode()], night('preshow'))
    await within(await section()).findByLabelText('File to play')

    view.rerender(screenTree([audioNode()], night('live')))

    await waitFor(() => expect(read).toHaveBeenCalledTimes(2))
  })
})

describe('Node detail · Timecode test', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-08-30T21:07:00Z'))
  })

  afterEach(() => {
    vi.useRealTimers()
    cleanup()
    sessionStorage.clear()
    for (const name of ['getNodeLtcTest', 'startNodeLtcTest', 'stopNodeLtcTest', 'getAudioNode', 'getAudioSettingsConfig'] as const) {
      stubs[name] = () => new Promise(() => {})
    }
  })

  const session = { session: signedIn(['audio:command', 'config:write']) }
  const operator = { session: signedIn(['audio:command']) }

  function signal(name: string, value: unknown, observedAt = '2026-08-30T21:06:55Z'): ObservationEntry {
    return {
      resource: { kind: 'node', id: 'media-garage' },
      signal: name,
      value: value as ObservationEntry['value'],
      unit: null,
      state: 'current',
      reason: null,
      observedAt,
      collectedAt: observedAt,
      source: 'test',
      quality: 'direct',
      validForSeconds: 30,
    }
  }

  const ltcNode = (readings: ObservationEntry[] = [], offered = true) =>
    node({
      capabilities: [
        { id: 'audio.output.local', version: 1, attributes: {} },
        ...(offered ? [{ id: 'audio.ltc.test', version: 1, attributes: {} }] : []),
      ],
      audio: readings,
    })

  const sending = (test: boolean, observedAt?: string) => [
    signal('node.audio.ltc.generator.state', 'running', observedAt),
    signal('node.audio.ltc.test.running', test, observedAt),
    signal('node.audio.ltc.timecode', '01:00:05:12', observedAt),
    signal('node.audio.ltc.frame_rate', '25', observedAt),
  ]
  const quiet = [signal('node.audio.ltc.generator.state', 'stopped'), signal('node.audio.ltc.test.running', false)]

  function ready(overrides: Record<string, unknown> = {}) {
    stubs.getNodeLtcTest = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:07:00Z', nodeId: 'media-garage', allowed: true, notAllowedReason: '', timeLimitSeconds: 600, testRunning: false, ...overrides })
    stubs.getAudioSettingsConfig = () => Promise.resolve({ payload: { ltcDefaultStartOffset: '10:00:00:00', ltcFrameRate: '25' } })
  }

  async function section() {
    return (await screen.findByRole('heading', { level: 2, name: 'Timecode test' })).closest('section')!
  }
  const button = (root: HTMLElement, name: string) => within(root).getByRole('button', { name })
  const startEnabled = (root: HTMLElement) => waitFor(() => expect(button(root, 'Start')).toBeEnabled())
  const answer = (outcome: string, reason = '', resolvedAt: string | null = '2026-08-30T21:06:50Z') =>
    Promise.resolve({ outcome, reason, resolvedAt, dispatchedAt: '2026-08-30T21:06:49Z' })

  it('starts with the saved settings, sends them, and stops', async () => {
    ready()
    // The node's report is older than these answers, as before the next one arrives.
    const start = vi.fn(() => answer('started', '', '2026-08-30T21:06:58Z'))
    const stop = vi.fn(() => answer('stopped', '', '2026-08-30T21:06:59Z'))
    stubs.startNodeLtcTest = start
    stubs.stopNodeLtcTest = stop
    renderScreen([ltcNode(quiet)], session)
    const root = await section()

    await startEnabled(root)
    expect(await within(root).findByDisplayValue('10:00:00:00')).toBeInTheDocument()
    expect(within(root).getByLabelText('Frame rate')).toHaveValue('25')
    expect(within(root).getByText('A test ends by itself 10 minutes after it starts.')).toBeInTheDocument()
    fireEvent.click(button(root, 'Start'))
    await waitFor(() => expect(start).toHaveBeenCalledWith('media-garage', { startTimecode: '10:00:00:00', frameRate: '25' }))
    expect(await within(root).findByText('The node says the test has started.')).toBeInTheDocument()

    fireEvent.click(button(root, 'Stop'))
    await waitFor(() => expect(stop).toHaveBeenCalledWith('media-garage'))
    expect(await within(root).findByText('The node says the test is stopped.')).toBeInTheDocument()
  })

  it('omits both fields when the saved settings cannot be read', async () => {
    ready()
    const start = vi.fn(() => answer('started'))
    stubs.startNodeLtcTest = start
    renderScreen([ltcNode(quiet)], operator)
    const root = await section()
    await startEnabled(root)

    expect(within(root).getByText('Leave empty to use the saved audio settings. A change applies at the next Start.')).toBeInTheDocument()

    fireEvent.click(button(root, 'Start'))

    await waitFor(() => expect(start).toHaveBeenCalledWith('media-garage', {}))
  })

  it.each([
    ['not a timecode', '1:00', /is not a valid timecode/],
    ['a frame too high for the rate', '01:00:00:25', 'The frame number is too high. Use a frame from 00 to 24.'],
  ])('refuses %s at the field and sends nothing', async (_name, value, message) => {
    ready()
    const start = vi.fn(() => answer('started'))
    stubs.startNodeLtcTest = start
    renderScreen([ltcNode(quiet)], session)
    const root = await section()
    await within(root).findByDisplayValue('10:00:00:00')

    fireEvent.change(within(root).getByLabelText('Start time'), { target: { value } })

    expect(within(root).getByText(message)).toBeInTheDocument()
    expect(button(root, 'Start')).toBeDisabled()
    fireEvent.click(button(root, 'Start'))
    expect(start).not.toHaveBeenCalled()
  })

  it('shows the coordinator’s reason, disables Start and keeps Stop', async () => {
    ready({ allowed: false, notAllowedReason: 'Show mode is on, so timecode tests are off. Switch to program mode to run a test.' })
    renderScreen([ltcNode(quiet)], session)
    const root = await section()

    expect(await within(root).findByText(/^Show mode is on/)).toBeInTheDocument()
    expect(button(root, 'Start')).toBeDisabled()
    expect(button(root, 'Stop')).toBeEnabled()
  })

  it('shows what the node reports while a test runs, with the report’s age', async () => {
    ready({ testRunning: true })
    renderScreen([ltcNode(sending(true))], session)
    const root = await section()

    expect(within(root).getByText('01:00:05:12')).toBeInTheDocument()
    expect(within(root).getByText('25 fps')).toBeInTheDocument()
    expect(within(root).getByText('test running')).toBeInTheDocument()
    expect(within(root).getByText('5.0 s old')).toBeInTheDocument()
  })

  it('says the test ended when a show holds timecode, and keeps Stop', async () => {
    ready()
    const view = renderScreen([ltcNode(sending(true))], session)
    const root = await section()
    const claim = { ...signal('audio_session.ltc.claim.state', 'held'), resource: { kind: 'audio_session' as const, id: 'show-1' } }
    view.rerender(screenTree([ltcNode([...sending(false), claim])], session))

    expect(await within(root).findByText('The timecode test has ended.')).toBeInTheDocument()
    expect(within(root).getByText('A show session is sending timecode. Stop here does not stop it.')).toBeInTheDocument()
    expect(button(root, 'Stop')).toBeEnabled()
  })

  it('does not guess a show or an end when timecode runs with no test and no claim', async () => {
    ready()
    const view = renderScreen([ltcNode(sending(true))], session)
    const root = await section()
    view.rerender(screenTree([ltcNode(sending(false))], session))

    expect(await within(root).findByText(/the source is not known/)).toBeInTheDocument()
    expect(within(root).queryByText(/A show session/)).not.toBeInTheDocument()
    expect(within(root).queryByText('The timecode test has ended.')).not.toBeInTheDocument()
    await waitFor(() => expect(button(root, 'Stop')).toBeEnabled())
  })

  it('uses a report received after the node’s answer, though before the browser had it', async () => {
    ready()
    stubs.startNodeLtcTest = () => answer('started')
    renderScreen([ltcNode(sending(true))], session)
    const root = await section()
    await startEnabled(root)

    fireEvent.click(button(root, 'Start'))

    expect(await within(root).findByText('The node says the test has started.')).toBeInTheDocument()
    expect(within(root).getByText('01:00:05:12')).toBeInTheDocument()
    expect(within(root).queryByText(/has not reported since/)).not.toBeInTheDocument()
  })

  it('discards a report received before the node’s answer', async () => {
    ready()
    stubs.startNodeLtcTest = () => answer('started', '', '2026-08-30T21:06:58Z')
    renderScreen([ltcNode(sending(true))], session)
    const root = await section()
    await startEnabled(root)

    fireEvent.click(button(root, 'Start'))

    expect(await within(root).findByText(/has not reported since the last command/)).toBeInTheDocument()
  })

  it('shows an unanswered start’s sentence unchanged and waits for a newer report', async () => {
    ready()
    const reason = 'Node media-garage did not answer in time, so test timecode may be running. Stop the test, or it ends by itself within 10 minutes.'
    stubs.startNodeLtcTest = () => answer('unconfirmable', reason, null)
    renderScreen([ltcNode(quiet)], session)
    const root = await section()
    await startEnabled(root)

    fireEvent.click(button(root, 'Start'))

    expect(await within(root).findByText(reason)).toBeInTheDocument()
    expect(within(root).getByText(/has not reported since the last command/)).toBeInTheDocument()
  })

  it('does not repeat that timecode may be running', async () => {
    ready()
    const reason = 'Test timecode may still be running on this node. Stop the test again.'
    stubs.stopNodeLtcTest = () => answer('unconfirmable', reason)
    renderScreen([ltcNode(quiet)], session)
    const root = await section()

    fireEvent.click(button(root, 'Stop'))

    expect(await within(root).findByText(reason)).toBeInTheDocument()
  })

  it('allows Stop while a Start is still pending', async () => {
    ready()
    const stop = vi.fn(() => answer('stopped'))
    stubs.startNodeLtcTest = () => new Promise(() => {})
    stubs.stopNodeLtcTest = stop
    renderScreen([ltcNode(quiet)], session)
    const root = await section()
    await startEnabled(root)

    fireEvent.click(button(root, 'Start'))
    await within(root).findByRole('button', { name: 'Starting…' })
    fireEvent.click(button(root, 'Stop'))

    await waitFor(() => expect(stop).toHaveBeenCalledWith('media-garage'))
  })

  it('offers neither button without permission to command audio', async () => {
    const read = vi.fn(() => new Promise(() => {}))
    stubs.getNodeLtcTest = read
    renderScreen([ltcNode(quiet)], { session: signedIn([]) })
    const root = await section()

    expect(within(root).getByText('Not allowed')).toBeInTheDocument()
    expect(button(root, 'Start')).toBeDisabled()
    expect(button(root, 'Stop')).toBeDisabled()
    expect(read).not.toHaveBeenCalled()
  })

  it('marks an offline node’s report stale and keeps Stop', async () => {
    ready({ allowed: false, notAllowedReason: 'Node media-garage is not online. Check the node, then try again.', testRunning: null })
    renderScreen([{ ...ltcNode(sending(true)), controlPlane: { state: 'offline', reason: null } }], session)
    const root = await section()

    expect(await within(root).findByText(/is not online/)).toBeInTheDocument()
    expect(within(root).getByText('Last reported running. Timecode may be running.')).toBeInTheDocument()
    expect(button(root, 'Start')).toBeDisabled()
    expect(button(root, 'Stop')).toBeEnabled()
  })

  it('says the test ended when the node stops reporting one', async () => {
    ready()
    const view = renderScreen([ltcNode(sending(true))], session)
    const root = await section()
    view.rerender(screenTree([ltcNode(quiet)], session))

    expect(within(root).getByText('The timecode test has ended.')).toBeInTheDocument()
    expect(within(root).queryByText('01:00:05:12')).not.toBeInTheDocument()
  })

  it('never calls an unknown test not running, and marks an old report', async () => {
    ready({ testRunning: null })
    const unknown = [signal('node.audio.ltc.generator.state', 'stopped')]
    const view = renderScreen([ltcNode(unknown)], session)
    const root = await section()
    expect(await within(root).findByText('Whether a timecode test is running is not known. Stop ends one if it is.')).toBeInTheDocument()
    expect(within(root).getByText('stopped')).toBeInTheDocument()
    expect(within(root).queryByText('The timecode test has ended.')).not.toBeInTheDocument()

    view.rerender(screenTree([ltcNode(sending(true, '2026-08-30T21:00:00Z'))], session))
    expect(within(root).getByText('Last reported running. Timecode may be running.')).toBeInTheDocument()
  })

  it('shows the update sentence on the timecode node whose agent is too old', async () => {
    const reason = 'Node media-garage does not offer timecode tests. Check that its audio settings have reached it, and that its ShowMesh is up to date.'
    ready({ allowed: false, notAllowedReason: reason, testRunning: null })
    stubs.getAudioNode = () => Promise.resolve({ payload: { role: 'program+ltc' } })
    renderScreen([ltcNode([], false)], session)
    const root = await section()

    expect(await within(root).findByText(reason)).toBeInTheDocument()
    expect(button(root, 'Start')).toBeDisabled()
  })

  it('shows no section and no message on a node that does not send timecode', async () => {
    ready()
    const getAudioNode = vi.fn(() => Promise.resolve({ payload: { role: 'program' } }))
    const read = vi.fn(() => new Promise(() => {}))
    stubs.getAudioNode = getAudioNode
    stubs.getNodeLtcTest = read
    renderScreen([ltcNode([], false)], session)

    await waitFor(() => expect(getAudioNode).toHaveBeenCalled())
    await act(async () => {})

    expect(screen.queryByRole('heading', { name: 'Timecode test' })).not.toBeInTheDocument()
    expect(read).not.toHaveBeenCalled()
  })

  it('warns with the event’s sentence until a later stop is confirmed', async () => {
    ready()
    const event = (seq: number, category: string, summary: string) =>
      ({ seq: BigInt(seq), category, summary, occurredAt: '2026-08-30T21:00:00Z', resource: { kind: 'node', id: 'media-garage' } }) as unknown as Model['events'][number]
    const sentence = 'Node media-garage did not confirm the automatic stop of its timecode test.'
    const unconfirmed = event(1, 'audio.ltc_test.stop_unconfirmed', sentence)
    const stop = vi.fn(() => answer('stopped'))
    stubs.stopNodeLtcTest = stop
    const view = renderScreen([ltcNode(quiet)], { ...session, events: [unconfirmed] })

    expect(screen.getByText(/may still be playing a timecode test/)).toBeInTheDocument()
    expect(screen.getByText(`${sentence} Reported ${formatDateClock('2026-08-30T21:00:00Z')}.`)).toBeInTheDocument()

    view.rerender(screenTree([ltcNode(quiet)], { ...session, events: [event(2, 'audio.ltc_test.stopped', 'ok'), unconfirmed] }))
    expect(screen.queryByText(/may still be playing a timecode test/)).not.toBeInTheDocument()
  })

  it('drops a warning older than a start this page saw confirmed', async () => {
    ready()
    const old = {
      seq: BigInt(1),
      category: 'audio.ltc_test.stop_unconfirmed',
      summary: 's',
      occurredAt: '2026-08-30T21:00:00Z',
      resource: { kind: 'node', id: 'media-garage' },
    } as unknown as Model['events'][number]
    stubs.startNodeLtcTest = () => answer('started')
    renderScreen([ltcNode(quiet)], { ...session, events: [old] })
    const root = await section()
    await startEnabled(root)
    expect(screen.getByText(/may still be playing a timecode test/)).toBeInTheDocument()

    fireEvent.click(button(root, 'Start'))

    await waitFor(() => expect(screen.queryByText(/may still be playing a timecode test/)).not.toBeInTheDocument(), { timeout: 3000 })
  })

  it('shows a refused start in the coordinator’s own words', async () => {
    ready()
    const reason = 'A night session is open, so timecode tests are off. End the night session to run a test.'
    stubs.startNodeLtcTest = () => Promise.reject(new ApiError(reason, 409, 'x'))
    renderScreen([ltcNode(quiet)], session)
    const root = await section()
    await startEnabled(root)

    fireEvent.click(button(root, 'Start'))

    expect(await within(root).findByText(reason)).toBeInTheDocument()
  })
})
