import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type ConfigObjectSummary, type ConfigShowSurface, type Model, type Node, type SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'

const stubs = vi.hoisted(() => ({
  listConfigObjects: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShow: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowSurfaceRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putShowSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteShowSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
}))

const initialStubs = { ...stubs }
afterEach(() => {
  Object.assign(stubs, initialStubs)
})

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    listConfigObjects: (...args: never[]) => stubs.listConfigObjects(...args),
    listAssets: (...args: never[]) => stubs.listAssets(...args),
    getShow: (...args: never[]) => stubs.getShow(...args),
    getShowSurface: (...args: never[]) => stubs.getShowSurface(...args),
    getShowSurfaceRevisions: (...args: never[]) => stubs.getShowSurfaceRevisions(...args),
    putShowSurface: (...args: never[]) => stubs.putShowSurface(...args),
    deleteShowSurface: (...args: never[]) => stubs.deleteShowSurface(...args),
  }
})

const { ShowsWorkspace, ShowsTabPlaceholder } = await import('./ShowsWorkspace')
const { ShowsPresentation } = await import('./ShowsPresentation')

function surfaceSummary(overrides: Partial<ConfigObjectSummary> = {}): ConfigObjectSummary {
  return { id: 'garage', label: 'Garage door', show: 'winter-ridge-2026', currentRevision: 6, updatedAt: '2026-08-30T20:41:00Z', ...overrides }
}

function surfacePayload(overrides: Partial<ConfigShowSurface> = {}): ConfigShowSurface {
  return {
    show: 'winter-ridge-2026',
    name: 'Garage door',
    node: 'media-garage',
    channelRange: { startChannel: 15361, channelCount: 4096 },
    geometry: { width: 32, height: 32, pixelFormat: 'rgbw' },
    frameRate: 40,
    output: { transport: 'ndi', ndi: { sourceName: 'media-garage-ndi' } },
    ...overrides,
  } as ConfigShowSurface
}

function surfaceResponse(id = 'garage', revision = 6, payload = surfacePayload()) {
  return {
    serverTime: '2026-08-30T21:00:00Z',
    kind: 'show.surface' as const,
    id,
    revision,
    payload,
    updatedAt: '2026-08-30T20:41:00Z',
    createdByPrincipalId: 'p1',
    createdByPrincipalName: 'erbartos',
    source: 'api' as const,
  }
}

function showHead() {
  return Promise.resolve({
    serverTime: '2026-08-30T21:00:00Z',
    kind: 'show',
    id: 'winter-ridge-2026',
    revision: 47,
    payload: { name: 'Winter Ridge 2026', notes: '' },
    updatedAt: '2026-08-30T18:22:00Z',
    createdByPrincipalId: 'p1',
    createdByPrincipalName: 'erbartos',
    source: 'api',
  })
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

function assetsEmpty() {
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', assets: [] })
}

function withContents(kind: string, surfaces: ConfigObjectSummary[]) {
  if (kind === 'show.surface') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: surfaces })
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [] })
}

function node(overrides: Partial<Node> = {}): Node {
  return {
    nodeId: 'media-garage',
    label: 'media-garage',
    platform: null,
    agentVersion: null,
    bootId: null,
    startedAt: null,
    firstSeenAt: '2026-08-30T18:00:00Z',
    updatedAt: '2026-08-30T20:41:00Z',
    capabilities: [{ id: 'transport.ndi.send', version: 1 }],
    controlPlane: { state: 'online', reason: null },
    evidence: { heartbeat: { observedAt: '2026-08-30T20:41:00Z' }, hello: { observedAt: '2026-08-30T18:00:00Z' } },
    declaration: { state: 'declared' },
    render: [],
    audio: [],
    clock: [],
    fppConnect: [],
    ...overrides,
  } as unknown as Node
}

function renderWorkspace(model: Partial<Model> = {}, path = '/shows/winter-ridge-2026/presentation') {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/shows/:id" element={<ShowsWorkspace />}>
            <Route path="presentation" element={<ShowsPresentation />} />
            <Route path="playlists" element={<ShowsTabPlaceholder tab="Playlists" />} />
          </Route>
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

describe('Shows · Presentation tab', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function setup(scopes: string[] = ['config:write'], surfaces: ConfigObjectSummary[] = [surfaceSummary()], nodes: Node[] = [node()]) {
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withContents(kind, surfaces)
    stubs.listAssets = assetsEmpty
    stubs.getShowSurface = (id: string) => Promise.resolve(surfaceResponse(id))
    return renderWorkspace({ session: signedIn(scopes), nodes })
  }

  it('renders the section heading and lists a configured surface', async () => {
    setup()
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Surfaces' })).toBeInTheDocument())
    const region = await screen.findByRole('region', { name: 'Surfaces, scrollable' })
    await waitFor(() => expect(within(region).getByText('Garage door')).toBeInTheDocument())
  })

  it('opens the surface named by a deep link directly in the editor', async () => {
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withContents(kind, [surfaceSummary()])
    stubs.listAssets = assetsEmpty
    stubs.getShowSurface = (id: string) => Promise.resolve(surfaceResponse(id))
    renderWorkspace({ session: signedIn(['config:write']), nodes: [node()] }, '/shows/winter-ridge-2026/presentation?surface=garage')

    expect(await screen.findByText('Editing Garage door')).toBeInTheDocument()
    const dialog = screen.getByRole('dialog')
    expect(dialog.parentElement).toBe(document.body)
  })

  it('opens the surface editor as a dialog and clears the selection on Escape', async () => {
    setup()
    fireEvent.click(await screen.findByRole('row', { name: 'Edit Garage door' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Editing Garage door')).toBeInTheDocument()

    fireEvent.keyDown(dialog, { key: 'Escape' })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('a show with no surface is a settled empty, distinct from loading and from a read failure', async () => {
    setup(['config:write'], [])
    expect(await screen.findByText('No surfaces yet.')).toBeInTheDocument()
  })

  it('a read failure is reported distinctly, with a retry', async () => {
    stubs.getShow = showHead
    stubs.listConfigObjects = () => Promise.reject(new ApiError('Coordinator unreachable.', 503, 'unavailable'))
    stubs.listAssets = assetsEmpty
    renderWorkspace({ session: signedIn(['config:write']) })
    expect(await screen.findByText('Coordinator unreachable.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })

  it('a surface no node has claimed reads distinctly from one that is failing', async () => {
    // media-garage exists but has never reported this specific surface id.
    setup(['config:write'], [surfaceSummary()], [node({ render: [] })])
    const region = await screen.findByRole('region', { name: 'Surfaces, scrollable' })
    await waitFor(() => expect(within(region).getByText('Not claimed')).toBeInTheDocument())
    expect(within(region).queryByText(/Stale/)).not.toBeInTheDocument()
  })

  it('a surface whose node reports it stale is distinguishable from an unclaimed one', async () => {
    setup(
      ['config:write'],
      [surfaceSummary()],
      [
        node({
          render: [
            {
              resource: { kind: 'surface', id: 'garage' },
              signal: 'surface.pipeline.state',
              value: 'running',
              unit: null,
              state: 'stale',
              reason: 'No report in 26 minutes.',
              observedAt: '2026-08-30T20:40:58Z',
              collectedAt: '2026-08-30T20:40:58Z',
              source: 'mqtt-inventory',
              quality: 'direct',
              validForSeconds: null,
            },
          ],
        }),
      ],
    )
    const region = await screen.findByRole('region', { name: 'Surfaces, scrollable' })
    await waitFor(() => expect(within(region).getByText(/Stale/)).toBeInTheDocument())
    expect(within(region).queryByText('Not claimed')).not.toBeInTheDocument()
  })

  it('a surface whose node currently confirms running reads good, with the observed frame rate', async () => {
    setup(
      ['config:write'],
      [surfaceSummary()],
      [
        node({
          render: [
            {
              resource: { kind: 'surface', id: 'garage' },
              signal: 'surface.pipeline.state',
              value: 'running',
              unit: null,
              state: 'current',
              reason: null,
              observedAt: '2026-08-30T20:59:50Z',
              collectedAt: '2026-08-30T20:59:50Z',
              source: 'mqtt-inventory',
              quality: 'direct',
              validForSeconds: 30,
            },
            {
              resource: { kind: 'surface', id: 'garage' },
              signal: 'surface.frames.rate',
              value: 40,
              unit: null,
              state: 'current',
              reason: null,
              observedAt: '2026-08-30T20:59:50Z',
              collectedAt: '2026-08-30T20:59:50Z',
              source: 'mqtt-inventory',
              quality: 'direct',
              validForSeconds: 30,
            },
          ],
        }),
      ],
    )
    const region = await screen.findByRole('region', { name: 'Surfaces, scrollable' })
    await waitFor(() => expect(within(region).getByText(/40 fps/)).toBeInTheDocument())
  })

  it('renders the compact active-revision summary for the surface, not a list heading', async () => {
    stubs.getShowSurfaceRevisions = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show.surface',
        revisions: [
          { revision: 6, createdAt: '2026-08-30T20:41:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: '', active: true },
        ],
      })
    setup()
    const row = await screen.findByRole('row', { name: 'Edit Garage door' })
    fireEvent.click(row)
    expect(await screen.findByText(/Active version/, { selector: 'p' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'History' })).not.toBeInTheDocument()
    expect(screen.queryByText('Active · 6')).not.toBeInTheDocument()
  })

  it('does not claim a read failure while the surface’s revisions fetch is still pending', async () => {
    stubs.getShowSurfaceRevisions = () => new Promise(() => {})
    setup()
    const row = await screen.findByRole('row', { name: 'Edit Garage door' })
    fireEvent.click(row)
    await screen.findByRole('button', { name: 'Save surface' })
    expect(screen.queryByText('History could not be read.')).not.toBeInTheDocument()
  })

  it('reports the read failure honestly when the surface’s revisions fetch is rejected', async () => {
    stubs.getShowSurfaceRevisions = () => Promise.reject(new Error('network down'))
    setup()
    const row = await screen.findByRole('row', { name: 'Edit Garage door' })
    fireEvent.click(row)
    expect(await screen.findByText('History could not be read.')).toBeInTheDocument()
  })

  it('save is disabled without config:write and is actually inert', async () => {
    setup([])
    const row = await screen.findByRole('row', { name: 'Edit Garage door' })
    fireEvent.click(row)
    const save = await screen.findByRole('button', { name: 'Save surface' })
    expect(save).toBeDisabled()
    const putSpy = vi.fn(() => new Promise(() => {}))
    stubs.putShowSurface = putSpy
    fireEvent.click(save)
    expect(putSpy).not.toHaveBeenCalled()
  })

  describe('deleting a surface', () => {
    it('is inert until the name is typed exactly, then deletes and closes the inspector', async () => {
      setup()
      const row = await screen.findByRole('row', { name: 'Edit Garage door' })
      fireEvent.click(row)
      const deleteButton = await screen.findByRole('button', { name: 'Delete surface' })
      expect(deleteButton).toBeDisabled()

      const deleteSpy = vi.fn(() => Promise.resolve())
      stubs.deleteShowSurface = deleteSpy
      fireEvent.change(screen.getByLabelText('Type Garage door to confirm'), { target: { value: 'Garage door' } })
      expect(deleteButton).not.toBeDisabled()
      fireEvent.click(deleteButton)

      await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('garage'))
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Save surface' })).not.toBeInTheDocument())
    })

    it('renders the coordinator’s refusal verbatim and keeps the surface open when the delete is refused', async () => {
      setup()
      stubs.deleteShowSurface = () => Promise.reject(new ApiError('garage is referenced by a live pipeline.', 409))
      const row = await screen.findByRole('row', { name: 'Edit Garage door' })
      fireEvent.click(row)
      fireEvent.change(screen.getByLabelText('Type Garage door to confirm'), { target: { value: 'Garage door' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete surface' }))
      expect(await screen.findByText('garage is referenced by a live pipeline.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Save surface' })).toBeInTheDocument()
    })

    it('is disabled without config:write, however it is typed', async () => {
      setup([])
      const row = await screen.findByRole('row', { name: 'Edit Garage door' })
      fireEvent.click(row)
      await screen.findByRole('button', { name: 'Save surface' })
      fireEvent.change(screen.getByLabelText('Type Garage door to confirm'), { target: { value: 'Garage door' } })
      expect(screen.getByRole('button', { name: 'Delete surface' })).toBeDisabled()
    })
  })

  it('a stale surface save is refused, writes nothing, and names the changed fields', async () => {
    let calls = 0
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withContents(kind, [surfaceSummary()])
    stubs.listAssets = assetsEmpty
    stubs.getShowSurface = (id: string) => {
      calls += 1
      return Promise.resolve(surfaceResponse(id, calls === 1 ? 6 : 7, surfacePayload(calls === 1 ? {} : { name: 'Renamed Elsewhere' })))
    }
    const putSpy = vi.fn(() => Promise.resolve(surfaceResponse('garage', 7, surfacePayload({ name: 'Renamed Elsewhere' }))))
    stubs.putShowSurface = putSpy
    renderWorkspace({ session: signedIn(['config:write']), nodes: [node()] })

    const row = await screen.findByRole('row', { name: 'Edit Garage door' })
    fireEvent.click(row)
    const save = await screen.findByRole('button', { name: 'Save surface' })
    fireEvent.click(save)
    expect(await screen.findByText(/Stale write/)).toBeInTheDocument()
    expect(screen.getByText(/Changed:/)).toHaveTextContent('name')
    expect(putSpy).not.toHaveBeenCalled()
  })

  it('refuses to create a surface whose id already names one, rather than writing over it', async () => {
    let wrote = false
    setup()
    stubs.putShowSurface = () => {
      wrote = true
      return new Promise(() => {})
    }
    fireEvent.click(await screen.findByRole('button', { name: 'New surface' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Side wall' } })
    fireEvent.change(screen.getByRole('combobox', { name: 'Node' }), { target: { value: node().nodeId } })
    fireEvent.change(screen.getByLabelText('NDI source name'), { target: { value: 'ShowMesh Side wall' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create surface' }))

    await waitFor(() => expect(screen.getByText(/already names another surface/)).toBeInTheDocument())
    expect(wrote).toBe(false)
  })

  it('a new surface needs a node and an NDI source name before it can be created', async () => {
    setup()
    fireEvent.click(await screen.findByRole('button', { name: 'New surface' }))
    const create = await screen.findByRole('button', { name: 'Create surface' })
    expect(create).toBeDisabled()
    expect(create).toHaveAttribute('title', 'A surface needs a name.')
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Side wall' } })
    expect(create).toHaveAttribute('title', 'A surface needs a node.')
  })
})
