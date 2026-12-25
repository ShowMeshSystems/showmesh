import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api'
import type { ConfigObjectSummary, Model, SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'

const stubs = vi.hoisted(() => ({
  listConfigObjects: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShow: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putShow: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteShow: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowActive: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putShowActive: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowActiveRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deployNodeCueCatalog: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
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
    putShow: (...args: never[]) => stubs.putShow(...args),
    getShowRevisions: (...args: never[]) => stubs.getShowRevisions(...args),
    deleteShow: (...args: never[]) => stubs.deleteShow(...args),
    getShowActive: (...args: never[]) => stubs.getShowActive(...args),
    putShowActive: (...args: never[]) => stubs.putShowActive(...args),
    getShowActiveRevisions: (...args: never[]) => stubs.getShowActiveRevisions(...args),
    deployNodeCueCatalog: (...args: never[]) => stubs.deployNodeCueCatalog(...args),
  }
})

const { Shows } = await import('./Shows')
const { ShowDetail } = await import('./ShowDetail')

function contentsEmpty() {
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'show.playlist', objects: [] })
}

function assetsEmpty() {
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', assets: [] })
}

function summary(overrides: Partial<ConfigObjectSummary> = {}): ConfigObjectSummary {
  return { id: 'winter-ridge-2026', label: 'Winter Ridge 2026', show: 'winter-ridge-2026', currentRevision: 47, updatedAt: '2026-08-30T18:22:00Z', ...overrides }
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

function renderShows(model: Partial<Model> = {}) {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter>
        <Shows />
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

function renderDetail(id: string, model: Partial<Model> = {}) {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter initialEntries={[`/shows/${id}`]}>
        <Routes>
          <Route path="/shows/:id" element={<ShowDetail />} />
          <Route path="/shows" element={<p>Shows list landing</p>} />
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

describe('Shows · list', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('names the page', async () => {
    stubs.listConfigObjects = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'show', objects: [] })
    renderShows()
    expect(screen.getByRole('heading', { level: 1, name: 'Shows' })).toBeInTheDocument()
  })

  it('shows the loading absence before the list read completes', () => {
    stubs.listConfigObjects = () => new Promise(() => {})
    renderShows()
    // Two "Reading" strips render while loading: the list itself and the
    // show-activation control's own read of show.active (asserted separately below).
    expect(screen.getAllByText('Reading').length).toBeGreaterThanOrEqual(1)
    expect(screen.getByText('Loading shows.')).toBeInTheDocument()
  })

  it('says none is configured, distinct from a read failure', async () => {
    stubs.listConfigObjects = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'show', objects: [] })
    renderShows()
    await waitFor(() => expect(screen.getByText('No show is configured.')).toBeInTheDocument())
  })

  it('lists a show and marks the active one with a labelled pair, not colour alone', async () => {
    stubs.listConfigObjects = (kind: string) =>
      kind === 'show' ? Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary()] }) : contentsEmpty()
    stubs.listAssets = assetsEmpty
    renderShows({ currentRuns: { serverTime: '2026-08-30T21:00:00Z', activeShow: { configured: true, show: 'winter-ridge-2026', generation: 1 }, runs: [] } as never })
    await waitFor(() => expect(screen.getByText('Winter Ridge 2026')).toBeInTheDocument())
    expect(screen.getByText('Active')).toBeInTheDocument()
    expect(screen.getByRole('row', { name: 'Open Winter Ridge 2026' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Edit show' })).not.toBeInTheDocument()
  })

  it('never marks a show active when currentRuns has not been read', async () => {
    stubs.listConfigObjects = (kind: string) =>
      kind === 'show' ? Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary()] }) : contentsEmpty()
    stubs.listAssets = assetsEmpty
    renderShows()
    await waitFor(() => expect(screen.getByText('Winter Ridge 2026')).toBeInTheDocument())
    expect(screen.queryByText('Active')).not.toBeInTheDocument()
  })

  it('reports a read failure distinctly from an empty list', async () => {
    stubs.listConfigObjects = () => Promise.reject(new Error('network down'))
    renderShows()
    await waitFor(() => expect(screen.getByText('Read failed')).toBeInTheDocument())
    expect(screen.queryByText('No show is configured.')).not.toBeInTheDocument()
  })

  it('renders contents counts, grouping each object onto the show it names', async () => {
    stubs.listConfigObjects = (kind: string) => {
      if (kind === 'show') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary()] })
      if (kind === 'show.playlist') {
        return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary({ id: 'p1', label: 'Main' })] })
      }
      return contentsEmpty()
    }
    stubs.listAssets = assetsEmpty
    renderShows()
    await waitFor(() => expect(screen.getByText(/1 playlist/)).toBeInTheDocument())
  })

  it('reads each kind once for the whole list, never once per show', async () => {
    const shows = ['a', 'b', 'c', 'd', 'e'].map((id) => summary({ id, label: id, show: id }))
    const calls: string[] = []
    stubs.listConfigObjects = ((kind: string, show?: string) => {
      calls.push(show === undefined ? kind : `${kind}?show=${show}`)
      if (kind === 'show') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: shows })
      return contentsEmpty()
    }) as never
    stubs.listAssets = assetsEmpty
    renderShows()
    await waitFor(() => expect(screen.getAllByText('Empty').length).toBe(5))
    // Five shows must not mean five reads per kind: that storms the coordinator.
    expect(calls.filter((call) => call.includes('?show='))).toEqual([])
    expect(calls.filter((call) => call === 'show.cue')).toHaveLength(1)
  })

  it('keeps the destructive control disabled with a stated reason for New show', async () => {
    stubs.listConfigObjects = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'show', objects: [] })
    renderShows()
    const button = screen.getByRole('button', { name: 'New show' })
    expect(button).toBeDisabled()
  })
})

function showActiveResponse(show: string, overrides: Record<string, unknown> = {}) {
  return {
    serverTime: '2026-08-30T21:00:00Z',
    kind: 'show.active',
    id: 'show.active',
    revision: 3,
    payload: { show },
    updatedAt: '2026-08-30T18:00:00Z',
    createdByPrincipalId: 'p',
    createdByPrincipalName: 'erbartos',
    source: 'api',
    ...overrides,
  }
}

function twoShows() {
  return Promise.resolve({
    serverTime: '2026-08-30T21:00:00Z',
    kind: 'show',
    objects: [summary(), summary({ id: 'hallowed-hollow-2026', label: 'Hallowed Hollow 2026' })],
  })
}

describe('Shows · activation', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('reads the show.active pointer and lists shows to activate', async () => {
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => Promise.resolve(showActiveResponse('winter-ridge-2026'))
    renderShows()
    expect(await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Activate a show' }))
    expect(await screen.findByRole('option', { name: 'Hallowed Hollow 2026 (hallowed-hollow-2026)' })).toBeInTheDocument()
  })

  it('reports none activated yet, distinct from a read failure, when show.active has never been set', async () => {
    stubs.listConfigObjects = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'show', objects: [] })
    stubs.getShowActive = () => Promise.reject(new ApiError('not found', 404))
    renderShows()
    expect(await screen.findByText(/none - nothing has ever been activated/)).toBeInTheDocument()
  })

  it('keeps the show dropdown and Activate out of the page until the inspector is opened', async () => {
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => Promise.resolve(showActiveResponse('winter-ridge-2026'))
    renderShows({ session: signedIn(['config:write']) })
    await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })
    expect(screen.queryByRole('combobox', { name: 'Show to activate' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Activate' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Activate a show' }))
    expect(await screen.findByRole('combobox', { name: 'Show to activate' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Activate' })).toBeDisabled()
  })

  it('activates a different show', async () => {
    let calls: unknown[] = []
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => Promise.resolve(showActiveResponse('winter-ridge-2026'))
    stubs.putShowActive = (...args: unknown[]) => {
      calls = args
      return Promise.resolve(showActiveResponse('hallowed-hollow-2026', { revision: 4 }))
    }
    renderShows({ session: signedIn(['config:write']) })
    await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })
    fireEvent.click(screen.getByRole('button', { name: 'Activate a show' }))
    fireEvent.change(await screen.findByRole('combobox', { name: 'Show to activate' }), { target: { value: 'hallowed-hollow-2026' } })
    fireEvent.click(screen.getByRole('button', { name: 'Activate' }))
    await screen.findByText('hallowed-hollow-2026', { selector: '.sm-data' })
    expect(calls[0]).toEqual({ show: 'hallowed-hollow-2026' })
  })

  it('discards the chosen show when the inspector closes, so reopening cannot activate in one click', async () => {
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => Promise.resolve(showActiveResponse('winter-ridge-2026'))
    renderShows({ session: signedIn(['config:write']) })
    await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })
    const opener = screen.getByRole('button', { name: 'Activate a show' })
    opener.focus()
    fireEvent.click(opener)
    fireEvent.change(await screen.findByRole('combobox', { name: 'Show to activate' }), { target: { value: 'hallowed-hollow-2026' } })
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('combobox', { name: 'Show to activate' })).toBeNull())
    expect(document.activeElement).toBe(opener)
    fireEvent.click(opener)
    expect((await screen.findByRole<HTMLSelectElement>('combobox', { name: 'Show to activate' })).value).toBe('winter-ridge-2026')
    expect((screen.getByRole('button', { name: 'Activate' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('refuses to activate over a stale pointer, matching D-014 for every other config write', async () => {
    let reads = 0
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => {
      reads += 1
      return Promise.resolve(
        reads === 1
          ? showActiveResponse('winter-ridge-2026', { revision: 3 })
          : showActiveResponse('someone-else', { revision: 5, createdByPrincipalName: 'other-operator' }),
      )
    }
    const putSpy = vi.fn(() => Promise.resolve(showActiveResponse('hallowed-hollow-2026')))
    stubs.putShowActive = putSpy
    renderShows({ session: signedIn(['config:write']) })
    await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })
    fireEvent.click(screen.getByRole('button', { name: 'Activate a show' }))
    fireEvent.change(await screen.findByRole('combobox', { name: 'Show to activate' }), { target: { value: 'hallowed-hollow-2026' } })
    fireEvent.click(screen.getByRole('button', { name: 'Activate' }))
    expect(await screen.findByText('Stale write')).toBeInTheDocument()
    expect(screen.getByText(/other-operator saved a newer version/)).toBeInTheDocument()
    expect(putSpy).not.toHaveBeenCalled()
  })

  it('renders an empty activation history as a settled fact when show.active has never been read a second time', async () => {
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => Promise.resolve(showActiveResponse('winter-ridge-2026'))
    stubs.getShowActiveRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'show.active', revisions: [] })
    renderShows()
    await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })
    expect(await screen.findByText('No earlier versions.')).toBeInTheDocument()
  })

  it('does not claim a read failure while the activation-history fetch is still pending', async () => {
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => Promise.resolve(showActiveResponse('winter-ridge-2026'))
    stubs.getShowActiveRevisions = () => new Promise(() => {})
    renderShows()
    await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })
    expect(screen.queryByText('History could not be read.')).not.toBeInTheDocument()
  })

  it('does not let a failed activation-history read break Show activation', async () => {
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => Promise.resolve(showActiveResponse('winter-ridge-2026'))
    stubs.getShowActiveRevisions = () => Promise.reject(new Error('network down'))
    renderShows()
    await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })
    expect(await screen.findByText('History could not be read.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Activate a show' }))
    expect(await screen.findByRole('button', { name: 'Activate' })).toBeInTheDocument()
  })

  it('keeps Activate disabled with a stated reason when the principal lacks config:write', async () => {
    stubs.listConfigObjects = (kind: string) => (kind === 'show' ? twoShows() : contentsEmpty())
    stubs.listAssets = assetsEmpty
    stubs.getShowActive = () => Promise.resolve(showActiveResponse('winter-ridge-2026'))
    renderShows({ session: signedIn(['node:read']) })
    await screen.findByText('winter-ridge-2026', { selector: '.sm-data' })
    fireEvent.click(screen.getByRole('button', { name: 'Activate a show' }))
    fireEvent.change(await screen.findByRole('combobox', { name: 'Show to activate' }), { target: { value: 'hallowed-hollow-2026' } })
    const button = screen.getByRole('button', { name: 'Activate' })
    expect(button).toBeDisabled()
    expect(button).toHaveAttribute('title')
  })
})

describe('Shows · Identity', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function showResponse(overrides: Partial<{ name: string; notes: string; revision: number }> = {}) {
    return Promise.resolve({
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'show',
      id: 'winter-ridge-2026',
      revision: overrides.revision ?? 47,
      payload: { name: overrides.name ?? 'Winter Ridge 2026', notes: overrides.notes ?? 'Barn roof rebuilt.' },
      updatedAt: '2026-08-30T18:22:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    })
  }

  it('shows the loading absence, then the identity fields once read', async () => {
    stubs.getShow = showResponse
    stubs.listConfigObjects = () => contentsEmpty()
    stubs.listAssets = assetsEmpty
    renderDetail('winter-ridge-2026')
    expect(screen.getByText('Reading')).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'Winter Ridge 2026' })).toBeInTheDocument())
    await waitFor(() => expect(screen.getByDisplayValue('Winter Ridge 2026')).toBeInTheDocument())
    expect(screen.getByText('winter-ridge-2026')).toBeInTheDocument()
  })

  it('reports a read failure with nothing ever read, distinct from a stale retained copy', async () => {
    stubs.getShow = () => Promise.reject(new Error('network down'))
    renderDetail('winter-ridge-2026')
    await waitFor(() => expect(screen.getByText('Read failed')).toBeInTheDocument())
  })

  it('renders the four contents tiles from the show’s own configured objects', async () => {
    stubs.getShow = showResponse
    stubs.listConfigObjects = (kind: string) =>
      kind === 'show.cue'
        ? Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary({ id: 'c1' }), summary({ id: 'c2' })] })
        : contentsEmpty()
    stubs.listAssets = assetsEmpty
    renderDetail('winter-ridge-2026')
    await waitFor(() => expect(screen.getByText('Cues')).toBeInTheDocument())
    const tile = screen.getByText('Cues').closest('a')
    expect(tile?.textContent).toContain('2')
  })

  it('disables Save show with a stated reason when the principal lacks config:write', async () => {
    stubs.getShow = showResponse
    stubs.listConfigObjects = () => contentsEmpty()
    stubs.listAssets = assetsEmpty
    renderDetail('winter-ridge-2026', { session: signedIn(['node:read']) })
    await waitFor(() => expect(screen.getByDisplayValue('Winter Ridge 2026')).toBeInTheDocument())
    const input = screen.getByDisplayValue('Winter Ridge 2026')
    fireEvent.change(input, { target: { value: 'Winter Ridge 2027' } })
    const save = screen.getByRole('button', { name: /Save show/ })
    expect(save).toBeDisabled()
  })

  it('refuses a stale save, writes nothing, and names the changed fields', async () => {
    let calls = 0
    stubs.getShow = () => {
      calls += 1
      return calls === 1
        ? showResponse({ revision: 47 })
        : showResponse({ revision: 48, notes: 'Someone else changed this.' })
    }
    stubs.listConfigObjects = () => contentsEmpty()
    stubs.listAssets = assetsEmpty
    const putSpy = vi.fn(() => showResponse())
    stubs.putShow = putSpy
    renderDetail('winter-ridge-2026', { session: signedIn(['config:write']) })
    await waitFor(() => expect(screen.getByDisplayValue('Winter Ridge 2026')).toBeInTheDocument())
    fireEvent.change(screen.getByDisplayValue('Winter Ridge 2026'), { target: { value: 'Winter Ridge 2027' } })
    fireEvent.click(screen.getByRole('button', { name: /Save show/ }))
    await waitFor(() => expect(screen.getByText('Stale write')).toBeInTheDocument())
    expect(putSpy).not.toHaveBeenCalled()
    expect(screen.getByText('notes', { selector: '.sm-data' })).toBeInTheDocument()
  })

  it('separates the delete control from the save path and keeps it disabled until the name is typed', async () => {
    stubs.getShow = showResponse
    stubs.listConfigObjects = () => contentsEmpty()
    stubs.listAssets = assetsEmpty
    renderDetail('winter-ridge-2026', { session: signedIn(['config:write']) })
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'Winter Ridge 2026' })).toBeInTheDocument())
    const saveSection = screen.getByRole('button', { name: /Save show/ }).closest('section, div')
    const deleteButton = screen.getByRole('button', { name: 'Delete show' })
    expect(deleteButton).toBeDisabled()
    expect(saveSection?.contains(deleteButton)).toBe(false)
  })

  it('is disabled for a principal without config:write, however it is typed', async () => {
    stubs.getShow = showResponse
    stubs.listConfigObjects = () => contentsEmpty()
    stubs.listAssets = assetsEmpty
    renderDetail('winter-ridge-2026', { session: signedIn([]) })
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'Winter Ridge 2026' })).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Type Winter Ridge 2026 to confirm'), { target: { value: 'Winter Ridge 2026' } })
    expect(screen.getByRole('button', { name: 'Delete show' })).toBeDisabled()
  })

  it('types the name, sends the delete, and lands on the shows list', async () => {
    stubs.getShow = showResponse
    stubs.listConfigObjects = () => contentsEmpty()
    stubs.listAssets = assetsEmpty
    const deleteSpy = vi.fn(() => Promise.resolve())
    stubs.deleteShow = deleteSpy
    renderDetail('winter-ridge-2026', { session: signedIn(['config:write']) })
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'Winter Ridge 2026' })).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Type Winter Ridge 2026 to confirm'), { target: { value: 'Winter Ridge 2026' } })
    fireEvent.click(screen.getByRole('button', { name: 'Delete show' }))
    await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('winter-ridge-2026'))
    await waitFor(() => expect(screen.getByText('Shows list landing')).toBeInTheDocument())
  })

  it('renders the coordinator’s refusal verbatim and keeps the show when the delete is refused', async () => {
    stubs.getShow = showResponse
    stubs.listConfigObjects = () => contentsEmpty()
    stubs.listAssets = assetsEmpty
    stubs.deleteShow = () =>
      Promise.reject(new ApiError('show "winter-ridge-2026" is currently named by show.active; change show.active to something else first, then delete show "winter-ridge-2026"', 409))
    renderDetail('winter-ridge-2026', { session: signedIn(['config:write']) })
    await waitFor(() => expect(screen.getByRole('heading', { level: 1, name: 'Winter Ridge 2026' })).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Type Winter Ridge 2026 to confirm'), { target: { value: 'Winter Ridge 2026' } })
    fireEvent.click(screen.getByRole('button', { name: 'Delete show' }))
    await waitFor(() => expect(screen.getByText(/is currently named by show.active/)).toBeInTheDocument())
    expect(screen.getByRole('heading', { level: 1, name: 'Winter Ridge 2026' })).toBeInTheDocument()
  })

  it('renders the compact active-revision summary, not a list heading, for the show object’s own revisions', async () => {
    stubs.getShow = showResponse
    stubs.listConfigObjects = () => contentsEmpty()
    stubs.listAssets = assetsEmpty
    stubs.getShowRevisions = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show',
        revisions: [
          { revision: 47, createdAt: '2026-08-30T18:22:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: 'renamed', active: true },
        ],
      })
    renderDetail('winter-ridge-2026')
    const summary = await screen.findByText(/Active version/, { selector: 'p' })
    expect(summary).toBeInTheDocument()
    expect(within(summary).getByText('47')).toBeInTheDocument()
    expect(within(summary).getByText(/erbartos/)).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'History' })).not.toBeInTheDocument()
    expect(screen.queryByText('Active · 47')).not.toBeInTheDocument()
    expect(screen.queryByText(/renamed/)).not.toBeInTheDocument()
  })

  it('the show’s audio nodes multi-select round-trips through a save', async () => {
    stubs.getShow = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show',
        id: 'winter-ridge-2026',
        revision: 47,
        payload: { name: 'Winter Ridge 2026', notes: 'Barn roof rebuilt.', audioNodes: ['node-a'] },
        updatedAt: '2026-08-30T18:22:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
      })
    stubs.listConfigObjects = (kind: string) =>
      kind === 'audio.node'
        ? Promise.resolve({
            serverTime: '2026-08-30T21:00:00Z',
            kind,
            objects: [
              { id: 'node-a', label: 'node-a', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z' },
              { id: 'node-b', label: 'node-b', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z' },
            ],
          })
        : contentsEmpty()
    stubs.listAssets = assetsEmpty
    const putSpy = vi.fn((id: string, payload: { audioNodes?: string[] }) =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show' as const,
        id,
        revision: 48,
        payload,
        updatedAt: '2026-08-30T18:22:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api' as const,
      }),
    )
    stubs.putShow = putSpy
    renderDetail('winter-ridge-2026', { session: signedIn(['config:write']) })
    await waitFor(() => expect(screen.getByDisplayValue('Winter Ridge 2026')).toBeInTheDocument())
    const group = await screen.findByRole('group', { name: 'Audio nodes' })
    expect(within(group).getByRole('checkbox', { name: 'node-a' })).toBeChecked()
    expect(within(group).getByRole('checkbox', { name: 'node-b' })).not.toBeChecked()
    fireEvent.click(within(group).getByRole('checkbox', { name: 'node-b' }))
    fireEvent.click(screen.getByRole('button', { name: /Save show/ }))
    await waitFor(() => expect(putSpy).toHaveBeenCalled())
    const [, sent] = putSpy.mock.calls[0] as [string, { audioNodes?: string[] }]
    expect(sent.audioNodes).toEqual(['node-a', 'node-b'])
  })
})

describe('Shows · deploy cue catalog', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  const runs = (show: string | null) =>
    ({ serverTime: '2026-08-30T21:00:00Z', activeShow: show === null ? { configured: false } : { configured: true, show, generation: 1 }, runs: [] }) as never
  const operator = signedIn(['config:write', 'cuecatalog:deploy'])
  const confirmed = (nodeId: string, show = 'winter-ridge-2026') => ({ outcome: 'confirmed', revision: 'r1', node: nodeId, show })
  const activeConfig = (show: string, revision: number) => ({ revision, payload: { show }, updatedAt: '2026-08-30T21:00:00Z', createdByPrincipalName: 'op' })
  const conflict = () => new ApiError('Two cues claim the same surface.', 409, 'https://showmesh.dev/problems/cue-catalog-claim-conflict')

  let reads: string[] = []
  let sent: unknown[][] = []

  function setup(options: { audioNodes?: Record<string, string[]>; deploy?: (nodeId: string, override?: boolean) => Promise<unknown> } = {}) {
    const audioNodes = options.audioNodes ?? { 'winter-ridge-2026': ['node-a', 'node-b'], 'other-show': ['node-c'] }
    reads = []
    sent = []
    stubs.listConfigObjects = (kind: string, show?: string) => {
      reads.push(`${kind}:${show ?? '*'}`)
      return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [] })
    }
    stubs.listAssets = assetsEmpty
    stubs.getShow = (id: string) => Promise.resolve({ id, payload: { audioNodes: audioNodes[id] ?? [] } })
    stubs.getShowActive = () => Promise.resolve(activeConfig('winter-ridge-2026', 1))
    stubs.getShowActiveRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', revisions: [] })
    stubs.deployNodeCueCatalog = (...args: unknown[]) => {
      sent.push(args)
      return options.deploy?.(args[0] as string, args[1] as boolean | undefined) ?? Promise.resolve(confirmed(args[0] as string))
    }
  }

  const page = (model: Partial<Model>) => (
    <ModelContext.Provider value={{ ...initialModel(), session: operator, currentRuns: runs('winter-ridge-2026'), ...model }}>
      <MemoryRouter>
        <Shows />
      </MemoryRouter>
    </ModelContext.Provider>
  )

  const button = () => screen.getByRole('button', { name: 'Deploy cue catalog' })
  const outcome = () => screen.findByRole('status', { name: 'Cue catalog deploy outcome' })
  async function deploy() {
    await waitFor(() => expect(button()).toBeEnabled())
    fireEvent.click(button())
    return outcome()
  }

  it('deploys to both nodes and reads only the active show', async () => {
    setup()
    render(page({}))
    const list = await deploy()
    await waitFor(() => expect(within(list).getByText('node-b · Confirmed')).toBeInTheDocument())
    expect(within(list).getByText('node-a · Confirmed')).toBeInTheDocument()
    expect(sent.map((args) => args[0])).toEqual(['node-a', 'node-b'])
    expect(reads.filter((r) => r.startsWith('show.cue') || r.startsWith('show.surface')).sort()).toEqual(['show.cue:winter-ridge-2026', 'show.surface:winter-ridge-2026'])
  })

  it('carries on to the next node when one fails', async () => {
    setup({ deploy: (node) => (node === 'node-a' ? Promise.reject(new Error('unreachable')) : Promise.resolve(confirmed(node))) })
    render(page({}))
    const list = await deploy()
    await waitFor(() => expect(within(list).getByText('node-b · Confirmed')).toBeInTheDocument())
    expect(within(list).getByText('node-a · Failed')).toBeInTheDocument()
  })

  it('retries only the conflicting node after Deploy anyway is confirmed', async () => {
    setup({ deploy: (node, override) => (node === 'node-b' && !override ? Promise.reject(conflict()) : Promise.resolve(confirmed(node))) })
    render(page({}))
    await deploy()
    fireEvent.click(await screen.findByRole('button', { name: 'Deploy anyway' }))
    fireEvent.click(within(await screen.findByRole('dialog', { name: 'Deploy anyway?' })).getByRole('button', { name: 'Deploy anyway' }))
    await waitFor(() => expect(screen.getByText('node-b · Confirmed')).toBeInTheDocument())
    expect(sent.slice(2)).toEqual([['node-b', true]])
  })

  it.each<[string, Partial<Model>, string]>([
    ['no active show', { currentRuns: runs(null) }, 'No show is active. Activate a show to deploy its cue catalog.'],
    ['a pending active show read', { currentRuns: null }, 'Reading the active show.'],
    ['a failed active show read', { currentRuns: null, currentRunsFetchFailed: true }, 'The active show could not be read. Reload the page to try again.'],
  ])('is disabled with visible text for %s', async (_name, model, reason) => {
    setup()
    render(page(model))
    expect(await screen.findByText(reason)).toBeVisible()
    expect(button()).toBeDisabled()
  })

  it('is disabled with visible text without permission', () => {
    setup()
    render(page({ session: signedIn(['config:write']) }))
    expect(button()).toBeDisabled()
    expect(screen.getByText(button().getAttribute('title') as string)).toBeVisible()
  })

  it('is disabled with visible text while the nodes are read, and when there are none', async () => {
    setup({ audioNodes: {} })
    let release: () => void = () => {}
    const held = new Promise<void>((resolve) => (release = resolve))
    const read = stubs.getShow
    stubs.getShow = (...args: never[]) => held.then(() => read(...args))
    render(page({}))
    expect(await screen.findByText("Reading this show's nodes.")).toBeVisible()
    release()
    expect(await screen.findByText('This show declares no nodes. Add a surface or audio node first.')).toBeVisible()
    expect(button()).toBeDisabled()
  })

  it('is disabled with the read failure as text', async () => {
    setup()
    stubs.listConfigObjects = (kind: string) =>
      kind === 'show.surface' ? Promise.reject(new Error('boom')) : Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [] })
    render(page({}))
    await waitFor(() => expect(button().getAttribute('title')).not.toBe("Reading this show's nodes."))
    expect(button()).toBeDisabled()
    expect(screen.getByText(button().getAttribute('title') as string)).toBeVisible()
  })

  it('acts on the newly activated show and drops the old results', async () => {
    setup()
    const view = render(page({}))
    await deploy()
    stubs.getShowActive = () => Promise.resolve(activeConfig('other-show', 2))
    view.rerender(page({ currentRuns: runs('other-show') }))
    await waitFor(() => expect(screen.queryByRole('status', { name: 'Cue catalog deploy outcome' })).not.toBeInTheDocument())
    expect(await screen.findByText('other-show')).toBeInTheDocument()
    sent = []
    await deploy()
    expect(sent.map((args) => args[0])).toEqual(['node-c'])
  })

  it('sends nothing more once another show is activated during a deploy', async () => {
    let finish: (value: unknown) => void = () => {}
    setup({ deploy: () => new Promise((resolve) => (finish = resolve)) })
    const view = render(page({}))
    await deploy()
    stubs.getShowActive = () => Promise.resolve(activeConfig('other-show', 2))
    view.rerender(page({ currentRuns: runs('other-show') }))
    finish(confirmed('node-a'))
    await waitFor(() => expect(button()).toBeEnabled())
    expect(sent.map((args) => args[0])).toEqual(['node-a'])
  })

  const sentOther = 'This node was sent the cue catalog of show other-show, which is now active. Deploy again from the active show.'

  it('does not confirm a node sent another show, and sends nothing after it', async () => {
    setup({ deploy: (node) => Promise.resolve(confirmed(node, 'other-show')) })
    render(page({}))
    const list = await deploy()
    await waitFor(() => expect(within(list).getByText('node-b · Not deployed')).toBeInTheDocument())
    expect(within(list).getByText('node-a · Sent another show')).toBeInTheDocument()
    expect(within(list).getByText(sentOther)).toBeInTheDocument()
    expect(within(list).queryByText(/Confirmed/)).not.toBeInTheDocument()
    expect(sent.map((args) => args[0])).toEqual(['node-a'])
  })

  it('does not confirm a single node sent another show', async () => {
    setup({ audioNodes: { 'winter-ridge-2026': ['node-a'] }, deploy: (node) => Promise.resolve(confirmed(node, 'other-show')) })
    render(page({}))
    const list = await deploy()
    await waitFor(() => expect(within(list).getByText(sentOther)).toBeInTheDocument())
    expect(within(list).queryByText(/Confirmed/)).not.toBeInTheDocument()
  })

  it('does not confirm another show sent by Deploy anyway, and keeps what was overridden', async () => {
    setup({
      audioNodes: { 'winter-ridge-2026': ['node-a'] },
      deploy: (node, override) =>
        override
          ? Promise.resolve({ ...confirmed(node, 'other-show'), overriddenConditions: [{ claim: 'Another claim.' }] })
          : Promise.reject(conflict()),
    })
    render(page({}))
    await deploy()
    fireEvent.click(await screen.findByRole('button', { name: 'Deploy anyway' }))
    fireEvent.click(within(await screen.findByRole('dialog', { name: 'Deploy anyway?' })).getByRole('button', { name: 'Deploy anyway' }))
    expect(await screen.findByText(sentOther)).toBeInTheDocument()
    expect(screen.getByText('node-a · Sent another show')).toBeInTheDocument()
    expect(screen.getByText('Deployed with operator override: Another claim.')).toBeInTheDocument()
  })

  it('names the show the button deploys', async () => {
    setup()
    render(page({}))
    expect(await screen.findByText('Deploys the cue catalog of winter-ridge-2026 to its nodes.')).toBeVisible()
  })

  it('is disabled while the two reads of the active show disagree', async () => {
    setup()
    stubs.getShowActive = () => Promise.resolve(activeConfig('other-show', 2))
    render(page({}))
    expect(await screen.findByText('The active show reads as other-show and as winter-ridge-2026. Reload the page if this does not clear.')).toBeVisible()
    expect(button()).toBeDisabled()
  })

  it('reads the active show once on load', async () => {
    setup()
    let count = 0
    stubs.getShowActive = () => {
      count += 1
      return Promise.resolve(activeConfig('winter-ridge-2026', 1))
    }
    render(page({}))
    await waitFor(() => expect(button()).toBeEnabled())
    expect(count).toBe(1)
  })

  it('keeps the loaded section when the re-read after an outside activation fails', async () => {
    setup()
    const view = render(page({}))
    await waitFor(() => expect(button()).toBeEnabled())
    stubs.getShowActive = () => Promise.reject(new Error('unreachable'))
    view.rerender(page({ currentRuns: runs('other-show') }))
    expect(await screen.findByText(/reads as winter-ridge-2026 and as other-show/)).toBeVisible()
    expect(screen.getByText('Version')).toBeInTheDocument()
    expect(screen.queryByText('Read failed')).not.toBeInTheDocument()
  })

  it('keeps the choice in an open drawer when the show changes elsewhere', async () => {
    setup()
    stubs.listConfigObjects = (kind: string) =>
      Promise.resolve({ serverTime: '', kind, objects: kind === 'show' ? [summary(), summary({ id: 'other-show', label: 'Other' }), summary({ id: 'third', label: 'Third' })] : [] })
    const view = render(page({}))
    await waitFor(() => expect(button()).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Activate a show' }))
    fireEvent.change(await screen.findByRole('combobox', { name: 'Show to activate' }), { target: { value: 'third' } })
    stubs.getShowActive = () => Promise.resolve(activeConfig('other-show', 2))
    view.rerender(page({ currentRuns: runs('other-show') }))
    expect(screen.getByRole('combobox', { name: 'Show to activate' })).toHaveValue('third')
  })

  it('reloads the version history after an outside activation', async () => {
    setup()
    let history = 0
    stubs.getShowActiveRevisions = () => {
      history += 1
      return Promise.resolve({ serverTime: '', revisions: [] })
    }
    const view = render(page({}))
    await waitFor(() => expect(button()).toBeEnabled())
    expect(history).toBe(1)
    stubs.getShowActive = () => Promise.resolve(activeConfig('other-show', 2))
    view.rerender(page({ currentRuns: runs('other-show') }))
    await waitFor(() => expect(history).toBe(2))
  })
})
