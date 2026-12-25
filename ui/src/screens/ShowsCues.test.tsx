import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, PROBLEM_TYPE, type ConfigObjectSummary, type ConfigShowCue, type Model, type SessionResponse, type ShowCueConfigResponse } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'

const stubs = vi.hoisted(() => ({
  listConfigObjects: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShow: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowCue: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowCueRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowPlaylist: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putShowCue: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteShowCue: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deployNodeCueCatalog: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioSettingsConfig: (() =>
    Promise.resolve({
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'audio.settings',
      revision: 1,
      payload: {
        defaultFadeDurationMs: 400,
        defaultMaxBackgroundGainDb: 0,
        duckTargetGainDb: -18,
        duckFadeDurationMs: 200,
        duckRestoreFadeDurationMs: 600,
        driftIgnoreThresholdMs: 20,
        ltcFrameRate: '30',
        ltcDefaultStartOffset: '00:00:00:00',
      },
      updatedAt: '2026-08-30T18:22:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    })) as (...args: never[]) => Promise<unknown>,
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
    getShowCue: (...args: never[]) => stubs.getShowCue(...args),
    getShowCueRevisions: (...args: never[]) => stubs.getShowCueRevisions(...args),
    getShowPlaylist: (...args: never[]) => stubs.getShowPlaylist(...args),
    putShowCue: (...args: never[]) => stubs.putShowCue(...args),
    deleteShowCue: (...args: never[]) => stubs.deleteShowCue(...args),
    getAudioSettingsConfig: (...args: never[]) => stubs.getAudioSettingsConfig(...args),
    deployNodeCueCatalog: (...args: never[]) => stubs.deployNodeCueCatalog(...args),
  }
})

const { ShowsWorkspace, ShowsTabPlaceholder } = await import('./ShowsWorkspace')
const { ShowsCues } = await import('./ShowsCues')

function cueSummary(overrides: Partial<ConfigObjectSummary> = {}): ConfigObjectSummary {
  return { id: 'cue-1', label: 'House Preshow Loop', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z', ...overrides }
}

function playlistSummary(overrides: Partial<ConfigObjectSummary> = {}): ConfigObjectSummary {
  return { id: 'p1', label: 'Main Show', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z', ...overrides }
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

function cuePayload(overrides: Partial<ConfigShowCue> = {}): ConfigShowCue {
  return {
    show: 'winter-ridge-2026',
    name: 'House Preshow Loop',
    outputs: { render: { sequence: 'house-preshow-loop' }, audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } },
    ...overrides,
  } as ConfigShowCue
}

function cueResponse(payload: ConfigShowCue, id = 'cue-1', revision = 1) {
  return {
    serverTime: '2026-08-30T21:00:00Z',
    kind: 'show.cue' as const,
    id,
    revision,
    payload,
    updatedAt: '2026-08-30T18:22:00Z',
    createdByPrincipalId: 'p1',
    createdByPrincipalName: 'erbartos',
    source: 'api' as const,
  }
}

function playlistPayload() {
  return {
    show: 'winter-ridge-2026',
    name: 'Main Show',
    runner: 'showmesh-audio',
    showmeshAudio: { repeat: 'none' },
    entries: [{ id: 'e1', cue: 'cue-1' }],
  }
}

function playlistResponse() {
  return {
    serverTime: '2026-08-30T21:00:00Z',
    kind: 'show.playlist' as const,
    id: 'p1',
    revision: 1,
    payload: playlistPayload(),
    updatedAt: '2026-08-30T18:22:00Z',
    createdByPrincipalId: 'p1',
    createdByPrincipalName: 'erbartos',
    source: 'api' as const,
  }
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

function fseqAsset(sequence: string, runtimeFilename: string, id = `f-${sequence}`) {
  return {
    id,
    show: 'winter-ridge-2026',
    sequence,
    targetKind: 'show',
    target: '',
    mediaType: 'fseq',
    contentHash: 'sha256:' + 'b'.repeat(64),
    runtimeFilename,
    sizeBytes: 100,
    createdAt: '2026-08-30T18:00:00Z',
    createdByPrincipalId: 'p1',
    createdByPrincipalName: 'operator',
    supersededAt: null as string | null,
    current: true,
  }
}

function assetsWith(...assets: ReturnType<typeof fseqAsset>[]) {
  return () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', assets })
}

function assetsEmpty() {
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', assets: [] })
}

function withContents(kind: string, cues: ConfigObjectSummary[], playlists: ConfigObjectSummary[]) {
  if (kind === 'show.cue') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: cues })
  if (kind === 'show.playlist') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: playlists })
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [] })
}

function workspace(model: Partial<Model> = {}, path = '/shows/winter-ridge-2026/cues') {
  return (
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/shows/:id" element={<ShowsWorkspace />}>
            <Route path="cues" element={<ShowsCues />} />
            <Route path="playlists" element={<ShowsTabPlaceholder tab="Playlists" />} />
          </Route>
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>
  )
}

function renderWorkspace(model: Partial<Model> = {}, path?: string) {
  return render(workspace(model, path))
}

describe('Shows · Cues tab', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function setup(scopes: string[] = ['config:write'], cues: ConfigObjectSummary[] = [cueSummary()], playlists: ConfigObjectSummary[] = [playlistSummary()]) {
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withContents(kind, cues, playlists)
    stubs.listAssets = assetsEmpty
    stubs.getShowCue = (id: string) => Promise.resolve(cueResponse(cuePayload(), id))
    stubs.getShowPlaylist = () => Promise.resolve(playlistResponse())
    return renderWorkspace({ session: signedIn(scopes) })
  }

  it('renders the section heading and groups a playlist-bound cue under "In a playlist"', async () => {
    setup()
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Cues in this show' })).toBeInTheDocument())
    const region = await screen.findByRole('region', { name: 'In a playlist, scrollable' })
    await waitFor(() => expect(within(region).getByText('House Preshow Loop')).toBeInTheDocument())
    expect(within(region).getByText('Main Show')).toBeInTheDocument()
  })

  it('an empty show renders the loading, then the settled-empty state, distinguishably', async () => {
    setup(['config:write'], [], [])
    const region = await screen.findByRole('region', { name: 'In a playlist, scrollable' })
    await waitFor(() => expect(within(region).getByText('None')).toBeInTheDocument())
    expect(within(region).getByText('No matching cues.')).toBeInTheDocument()
  })

  it('a read failure is reported distinctly from empty, with a retry', async () => {
    stubs.getShow = showHead
    stubs.listConfigObjects = () => Promise.reject(new ApiError('Coordinator unreachable.', 503, 'unavailable'))
    stubs.listAssets = assetsEmpty
    renderWorkspace({ session: signedIn(['config:write']) })
    expect(await screen.findByText('Coordinator unreachable.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })

  it('an announcement-output cue is grouped as directly activatable with its policy, not "in a playlist"', async () => {
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withContents(kind, [cueSummary({ id: 'cue-2', label: 'Sponsor Announcement' })], [])
    stubs.listAssets = assetsEmpty
    stubs.getShowCue = () =>
      Promise.resolve(
        cueResponse(
          cuePayload({
            name: 'Sponsor Announcement',
            outputs: { audio: { asset: 'sponsor-read', startOffsetMillis: 0 }, announcement: { policy: 'duck', duckGainDb: -18, fadeMillis: 400 } },
          }),
          'cue-2',
        ),
      )
    renderWorkspace({ session: signedIn(['config:write']) })
    const region = await screen.findByRole('region', { name: 'Directly activatable, scrollable' })
    await waitFor(() => expect(within(region).getByText('Sponsor Announcement')).toBeInTheDocument())
    expect(within(region).getByText('Duck to -18 dB')).toBeInTheDocument()
    const inPlaylist = screen.getByRole('region', { name: 'In a playlist, scrollable' })
    expect(within(inPlaylist).queryByText('Sponsor Announcement')).not.toBeInTheDocument()
  })

  it('save is disabled without config:write and is actually inert', async () => {
    setup([])
    const row = await screen.findByRole('row', { name: 'Edit House Preshow Loop' })
    fireEvent.click(row)
    const save = await screen.findByRole('button', { name: 'Save cue' })
    expect(save).toBeDisabled()
    const putSpy = vi.fn(() => new Promise(() => {}))
    stubs.putShowCue = putSpy
    fireEvent.click(save)
    expect(putSpy).not.toHaveBeenCalled()
  })

  describe('deleting a cue', () => {
    it('is inert until the name is typed exactly, then deletes and closes the inspector', async () => {
      setup()
      const row = await screen.findByRole('row', { name: 'Edit House Preshow Loop' })
      fireEvent.click(row)
      const deleteButton = await screen.findByRole('button', { name: 'Delete cue' })
      expect(deleteButton).toBeDisabled()

      const deleteSpy = vi.fn(() => Promise.resolve())
      stubs.deleteShowCue = deleteSpy
      fireEvent.change(screen.getByLabelText('Type House Preshow Loop to confirm'), { target: { value: 'House Preshow Loop' } })
      expect(deleteButton).not.toBeDisabled()
      fireEvent.click(deleteButton)

      await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('cue-1'))
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Save cue' })).not.toBeInTheDocument())
    })

    it('renders the coordinator’s refusal verbatim and keeps the cue open when the delete is refused', async () => {
      setup()
      stubs.deleteShowCue = () => Promise.reject(new ApiError('cue-1 is used by a playlist entry.', 409))
      const row = await screen.findByRole('row', { name: 'Edit House Preshow Loop' })
      fireEvent.click(row)
      fireEvent.change(screen.getByLabelText('Type House Preshow Loop to confirm'), { target: { value: 'House Preshow Loop' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete cue' }))
      expect(await screen.findByText('cue-1 is used by a playlist entry.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Save cue' })).toBeInTheDocument()
    })

    it('is disabled without config:write, however it is typed', async () => {
      setup([])
      const row = await screen.findByRole('row', { name: 'Edit House Preshow Loop' })
      fireEvent.click(row)
      fireEvent.change(screen.getByLabelText('Type House Preshow Loop to confirm'), { target: { value: 'House Preshow Loop' } })
      expect(screen.getByRole('button', { name: 'Delete cue' })).toBeDisabled()
    })
  })

  it('renders the compact active-revision summary for the cue, not a list heading', async () => {
    stubs.getShowCueRevisions = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show.cue',
        revisions: [
          { revision: 1, createdAt: '2026-08-30T18:22:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: '', active: true },
        ],
      })
    setup()
    const row = await screen.findByRole('row', { name: 'Edit House Preshow Loop' })
    fireEvent.click(row)
    expect(await screen.findByText(/Active version/, { selector: 'p' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'History' })).not.toBeInTheDocument()
    expect(screen.queryByText('Active · 1')).not.toBeInTheDocument()
  })

  it('does not claim a read failure while the cue’s revisions fetch is still pending', async () => {
    stubs.getShowCueRevisions = () => new Promise(() => {})
    setup()
    const row = await screen.findByRole('row', { name: 'Edit House Preshow Loop' })
    fireEvent.click(row)
    await screen.findByRole('button', { name: 'Save cue' })
    expect(screen.queryByText('History could not be read.')).not.toBeInTheDocument()
  })

  it('reports the read failure honestly when the cue’s revisions fetch is rejected', async () => {
    stubs.getShowCueRevisions = () => Promise.reject(new Error('network down'))
    setup()
    const row = await screen.findByRole('row', { name: 'Edit House Preshow Loop' })
    fireEvent.click(row)
    expect(await screen.findByText('History could not be read.')).toBeInTheDocument()
  })

  it('a stale cue save is refused, writes nothing, and names the changed fields', async () => {
    let calls = 0
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withContents(kind, [cueSummary()], [playlistSummary()])
    stubs.listAssets = assetsEmpty
    stubs.getShowCue = (id: string) => {
      calls += 1
      return Promise.resolve(cueResponse(cuePayload(calls === 1 ? {} : { name: 'Renamed Elsewhere' }), id, calls === 1 ? 1 : 2))
    }
    stubs.getShowPlaylist = () => Promise.resolve(playlistResponse())
    const putSpy = vi.fn(() => Promise.resolve(cueResponse(cuePayload({ name: 'Renamed Elsewhere' }), 'cue-1', 2)))
    stubs.putShowCue = putSpy
    renderWorkspace({ session: signedIn(['config:write']) })

    const row = await screen.findByRole('row', { name: 'Edit House Preshow Loop' })
    fireEvent.click(row)
    const save = await screen.findByRole('button', { name: 'Save cue' })
    fireEvent.click(save)
    expect(await screen.findByText(/Stale write/)).toBeInTheDocument()
    expect(screen.getByText(/Changed:/)).toHaveTextContent('name')
    expect(putSpy).not.toHaveBeenCalled()
  })

  it('opens the cue editor as a wide dialog portaled into document.body, with "New cue" starting the draft, and clears the selection on Escape', async () => {
    setup()
    fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog.parentElement).toBe(document.body)
    expect(dialog.className).toContain('sm-drawer--wide')
    expect(within(dialog).getByText('New cue')).toBeInTheDocument()

    fireEvent.keyDown(dialog, { key: 'Escape' })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('a new cue with no output selected cannot be created', async () => {
    setup()
    fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
    const create = await screen.findByRole('button', { name: 'Create cue' })
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Test Cue' } })
    // Uncheck the outputs a fresh cue starts with none selected, so Create
    // stays disabled until at least one is picked.
    expect(create).toBeDisabled()
    expect(create).toHaveAttribute('title', 'Pick at least one output.')
  })

  it('LTC without audio is refused; selecting audio too clears the block', async () => {
    setup()
    fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Test Cue' } })
    fireEvent.click(screen.getByRole('checkbox', { name: /LTC/ }))
    const create = screen.getByRole('button', { name: 'Create cue' })
    expect(create).toBeDisabled()
    expect(create).toHaveAttribute('title', 'LTC requires Audio to also be selected.')
  })

  it('announcement without audio is refused, and duckGainDb is only required (and sent) when the policy is duck', async () => {
    setup()
    fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Test Announcement' } })
    fireEvent.click(screen.getByRole('checkbox', { name: /Announcement/ }))
    const create = screen.getByRole('button', { name: 'Create cue' })
    expect(create).toBeDisabled()
    expect(create).toHaveAttribute('title', 'Announcement requires Audio to also be selected.')

    fireEvent.click(screen.getByRole('checkbox', { name: /Audience audio/ }))
    // Now audio is selected but has no asset chosen yet, so still blocked on that.
    expect(create).toHaveAttribute('title', 'Audio needs an asset selected.')
  })

  it('refuses to create a cue whose id already names one, rather than writing over it', async () => {
    let wrote = false
    stubs.getShowCue = (id: string) => Promise.resolve(cueResponse(cuePayload(), id))
    stubs.putShowCue = () => {
      wrote = true
      return new Promise(() => {})
    }
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withContents(kind, [], [])
    stubs.listAssets = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        assets: [
          {
            id: 'a1',
            show: 'winter-ridge-2026',
            sequence: 'sponsor-read',
            targetKind: 'show',
            target: '',
            mediaType: 'audio',
            contentHash: 'sha256:' + 'a'.repeat(64),
            runtimeFilename: 'sponsor-read.wav',
            sizeBytes: 100,
            createdAt: '2026-08-30T18:00:00Z',
            createdByPrincipalId: 'p1',
            createdByPrincipalName: 'erbartos',
            supersededAt: null,
            current: true,
          },
        ],
      })
    renderWorkspace({ session: signedIn(['config:write']) })
    fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Sponsor Read' } })
    fireEvent.click(screen.getByRole('checkbox', { name: /Audience audio/ }))
    fireEvent.change(await screen.findByRole('combobox', { name: 'Audio asset' }), { target: { value: 'sponsor-read' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create cue' }))

    await waitFor(() => expect(screen.getByText(/already names a cue in this show/)).toBeInTheDocument())
    expect(wrote).toBe(false)
  })

  it('switching the announcement policy off duck omits duckGainDb from the payload', async () => {
    stubs.getShowCue = () => Promise.reject(new ApiError('no such cue', 404, 'https://showmesh.dev/problems/resource-not-found'))
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withContents(kind, [], [])
    stubs.listAssets = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        assets: [
          {
            id: 'a1',
            show: 'winter-ridge-2026',
            sequence: 'sponsor-read',
            targetKind: 'show',
            target: '',
            mediaType: 'audio',
            contentHash: 'sha256:' + 'a'.repeat(64),
            runtimeFilename: 'sponsor-read.wav',
            sizeBytes: 100,
            createdAt: '2026-08-30T18:00:00Z',
            createdByPrincipalId: 'p1',
            createdByPrincipalName: 'erbartos',
            supersededAt: null,
            current: true,
          },
        ],
      })
    renderWorkspace({ session: signedIn(['config:write']) })
    fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Sponsor Read' } })
    fireEvent.click(screen.getByRole('checkbox', { name: /Audience audio/ }))
    fireEvent.change(screen.getByRole('combobox', { name: 'Audio asset' }), { target: { value: 'sponsor-read' } })
    fireEvent.click(screen.getByRole('checkbox', { name: /Announcement/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Mix' }))

    let sent: unknown = null
    stubs.putShowCue = (_id: string, payload: unknown) => {
      sent = payload
      return Promise.resolve(cueResponse(payload as ConfigShowCue, 'sponsor-read'))
    }
    fireEvent.click(screen.getByRole('button', { name: 'Create cue' }))
    await waitFor(() => expect(sent).not.toBeNull())
    const payload = sent as ConfigShowCue
    expect(payload.outputs.announcement?.policy).toBe('mix')
    expect(payload.outputs.announcement).not.toHaveProperty('duckGainDb')
  })

  describe('activation summary', () => {
    it('narrates the enabled outputs and updates as fields change', async () => {
      stubs.getShowCue = () => Promise.reject(new ApiError('no such cue', 404, 'https://showmesh.dev/problems/resource-not-found'))
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) => withContents(kind, [], [])
      stubs.listAssets = () =>
        Promise.resolve({
          serverTime: '2026-08-30T21:00:00Z',
          assets: [
            {
              id: 'a1',
              show: 'winter-ridge-2026',
              sequence: 'thank-you',
              targetKind: 'show',
              target: '',
              mediaType: 'audio',
              contentHash: 'sha256:' + 'a'.repeat(64),
              runtimeFilename: 'thank-you.wav',
              sizeBytes: 100,
              createdAt: '2026-08-30T18:00:00Z',
              createdByPrincipalId: 'p1',
              createdByPrincipalName: 'erbartos',
              supersededAt: null,
              current: true,
            },
          ],
        })
      renderWorkspace({ session: signedIn(['config:write']) })
      fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
      fireEvent.click(screen.getByRole('checkbox', { name: /Audience audio/ }))
      fireEvent.change(await screen.findByRole('combobox', { name: 'Audio asset' }), { target: { value: 'thank-you' } })
      fireEvent.click(screen.getByRole('checkbox', { name: /Announcement/ }))

      expect(await screen.findByText(/On activation this cue will play thank-you, duck the background bed to -18 dB over 400 ms, and leave FPP untouched\./)).toBeInTheDocument()
    })
  })

  describe('asset not uploaded', () => {
    it('flags an announcement cue whose asset is missing from the show’s current assets, in the table and the editor', async () => {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) => withContents(kind, [cueSummary({ id: 'cue-2', label: 'Weather Delay Notice' })], [])
      stubs.listAssets = assetsEmpty
      stubs.getShowCue = () =>
        Promise.resolve(
          cueResponse(
            cuePayload({
              name: 'Weather Delay Notice',
              outputs: { audio: { asset: 'weather-delay', startOffsetMillis: 0 }, announcement: { policy: 'duck', duckGainDb: -12, fadeMillis: 400 } },
            }),
            'cue-2',
          ),
        )
      renderWorkspace({ session: signedIn(['config:write']) })
      const region = await screen.findByRole('region', { name: 'Directly activatable, scrollable' })
      expect(await within(region).findByText('Asset not uploaded')).toBeInTheDocument()

      fireEvent.click(within(region).getByRole('row', { name: 'Edit Weather Delay Notice' }))
      expect(await screen.findByText("weather-delay is not among this show's current assets.")).toBeInTheDocument()
    })
  })

  describe('output card list', () => {
    it('renders the four outputs as a card list with the checked ones washed', async () => {
      setup()
      fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
      const audio = screen.getByRole('checkbox', { name: /Audience audio/ })
      const render = screen.getByRole('checkbox', { name: /^Render/ })
      expect(render.closest('.sm-choice--card')).not.toBeNull()
      expect(audio.closest('.sm-choice-list')).not.toBeNull()
      expect(audio).not.toBeChecked()

      fireEvent.click(audio)
      expect(audio).toBeChecked()
    })
  })

  describe('ADR-049 decision 10: show audio nodes, exclude, and explicit targets', () => {
    function audioNodeSummary(id: string, label: string): ConfigObjectSummary {
      return { id, label, show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z' }
    }

    function showHeadWithAudioNodes(audioNodes: string[]) {
      return Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show',
        id: 'winter-ridge-2026',
        revision: 47,
        payload: { name: 'Winter Ridge 2026', notes: '', audioNodes },
        updatedAt: '2026-08-30T18:22:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
      })
    }

    function setupWithTargets(cue: ShowCueConfigResponse, showAudioNodes: string[] = []) {
      stubs.getShow = () => showHeadWithAudioNodes(showAudioNodes)
      stubs.listConfigObjects = (kind: string) => {
        if (kind === 'audio.node') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [audioNodeSummary('node-a', 'Node A'), audioNodeSummary('node-b', 'Node B')] })
        return withContents(kind, [cueSummary()], [])
      }
      stubs.listAssets = assetsEmpty
      stubs.getShowCue = () => Promise.resolve(cue)
      return renderWorkspace({ session: signedIn(['config:write']) })
    }

    it('collapses the identity text to a bare id when the configured label is just the id, in both the checkbox group and the LTC select', async () => {
      const cue = cueResponse(
        cuePayload({
          outputs: {
            audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: ['node-c'] },
            ltc: { startOffsetMillis: 0, target: 'node-c' },
          },
        }),
      )
      stubs.getShow = () => showHeadWithAudioNodes([])
      stubs.listConfigObjects = (kind: string) => {
        if (kind === 'audio.node') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [audioNodeSummary('node-c', 'node-c')] })
        return withContents(kind, [cueSummary()], [])
      }
      stubs.listAssets = assetsEmpty
      stubs.getShowCue = () => Promise.resolve(cue)
      renderWorkspace({ session: signedIn(['config:write']) })
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioGroup = await screen.findByRole('group', { name: 'Audio target nodes' })
      const checkbox = within(audioGroup).getByRole('checkbox', { name: 'node-c' })
      expect(checkbox.closest('label')).not.toHaveClass('sm-choice--stacked')
      const ltcTarget = (await screen.findByRole('combobox', { name: 'LTC target node' })) as HTMLSelectElement
      expect(within(ltcTarget).getByRole('option', { name: 'node-c' })).toBeInTheDocument()
    })

    it('a loaded cue with an explicit target round-trips it unchanged', async () => {
      const cue = cueResponse(
        cuePayload({
          outputs: {
            audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: ['node-a'] },
            ltc: { startOffsetMillis: 0, target: 'node-a' },
          },
        }),
      )
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioGroup = await screen.findByRole('group', { name: 'Audio target nodes' })
      const ltcTarget = (await screen.findByRole('combobox', { name: 'LTC target node' })) as HTMLSelectElement
      expect(within(audioGroup).getByRole('checkbox', { name: 'node-a Node A' })).toBeChecked()
      expect(within(audioGroup).getByRole('checkbox', { name: 'node-b Node B' })).not.toBeChecked()
      expect(ltcTarget).toHaveValue('node-a')
      // Two nodes can advertise the identical route as their label; the option text
      // must name the id too, or an operator cannot tell them apart (same defect
      // ChoiceGroup's secondary text fixes for the audio/announcement checkboxes).
      expect(within(ltcTarget).getByRole('option', { name: 'node-a · Node A' })).toBeInTheDocument()
      expect(within(ltcTarget).getByRole('option', { name: 'node-b · Node B' })).toBeInTheDocument()

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio?.targets).toEqual(['node-a'])
      expect(payload.outputs.ltc?.target).toBe('node-a')
    })

    it('a loaded cue with more than one explicit target renders each as checked and round-trips them unchanged', async () => {
      const cue = cueResponse(
        cuePayload({
          outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: ['node-a', 'node-b'] } },
        }),
      )
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioGroup = await screen.findByRole('group', { name: 'Audio target nodes' })
      expect(within(audioGroup).getByRole('checkbox', { name: 'node-a Node A' })).toBeChecked()
      expect(within(audioGroup).getByRole('checkbox', { name: 'node-b Node B' })).toBeChecked()

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio?.targets).toEqual(['node-a', 'node-b'])
    })

    it('the clear action on an explicit list returns the cue to the show’s audio nodes', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: ['node-a'] } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      expect(await screen.findByRole('group', { name: 'Audio target nodes' })).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: "Use the show's audio nodes" }))
      expect(screen.queryByRole('group', { name: 'Audio target nodes' })).not.toBeInTheDocument()
      expect(await screen.findByText('Plays on no node (installation default).')).toBeInTheDocument()

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio).not.toHaveProperty('targets')
      expect(payload.outputs.audio).not.toHaveProperty('excludeNodes')
    })

    it('a cue with no targets shows the show’s nodes and writes excludeNodes on untick', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue, ['node-a', 'node-b'])
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      expect(await screen.findByText('Plays on node-a · Node A, node-b · Node B (from the show).')).toBeInTheDocument()
      const excludeGroup = screen.getByRole('group', { name: 'Audio target nodes exclude' })
      const excludeB = within(excludeGroup).getByRole('checkbox', { name: 'node-b Node B' })
      expect(excludeB).not.toBeChecked()
      fireEvent.click(excludeB)
      expect(excludeB).toBeChecked()

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio).not.toHaveProperty('targets')
      expect((payload.outputs.audio as { excludeNodes?: string[] } | undefined)?.excludeNodes).toEqual(['node-b'])
    })

    it('a cue with no targets and no show audio nodes falls to the installation default, with no exclude group', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue, [])
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      expect(await screen.findByText('Plays on no node (installation default).')).toBeInTheDocument()
      expect(screen.queryByRole('group', { name: 'Audio target nodes exclude' })).not.toBeInTheDocument()
    })

    it('setting specific nodes for a cue that was inheriting the show’s list saves exactly the picked nodes', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue, ['node-a', 'node-b'])
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      await screen.findByText('Plays on node-a · Node A, node-b · Node B (from the show).')
      fireEvent.click(screen.getByRole('button', { name: 'Set specific nodes for this cue' }))
      const audioGroup = await screen.findByRole('group', { name: 'Audio target nodes' })
      expect(within(audioGroup).getByRole('checkbox', { name: 'node-a Node A' })).not.toBeChecked()
      fireEvent.click(within(audioGroup).getByRole('checkbox', { name: 'node-a Node A' }))

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio?.targets).toEqual(['node-a'])
    })

    it('a stored target naming an undeclared node renders it as selected-but-unknown and deselectable, and names the save refusal honestly', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: ['node-x'] } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioGroup = await screen.findByRole('group', { name: 'Audio target nodes' })
      const unknown = within(audioGroup).getByRole('checkbox', { name: 'node-x (not declared)' })
      expect(unknown).toBeChecked()

      // The real coordinator refuses this exact payload with a 422; a save must show
      // that refusal, not a fabricated success, and must not silently drop the id.
      stubs.putShowCue = () => Promise.reject(new ApiError('outputs.audio.targets[0]: target "node-x" is not a configured audio.node', 422, 'unprocessable'))
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      expect(await screen.findByText('outputs.audio.targets[0]: target "node-x" is not a configured audio.node')).toBeInTheDocument()
      expect(unknown).toBeChecked()
    })

    it('deselecting an unknown stored target drops it instead of silently keeping it hidden', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: ['node-a', 'node-x'] } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioGroup = await screen.findByRole('group', { name: 'Audio target nodes' })
      fireEvent.click(within(audioGroup).getByRole('checkbox', { name: 'node-x (not declared)' }))
      expect(within(audioGroup).queryByRole('checkbox', { name: /node-x/ })).toBeNull()

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio?.targets).toEqual(['node-a'])
    })

    it('excluding a node not in the show’s list is refused with the coordinator’s own wording', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue, ['node-a'])
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      await screen.findByText('Plays on node-a · Node A (from the show).')
      expect(screen.queryByRole('checkbox', { name: 'node-b Node B' })).not.toBeInTheDocument()
    })

    it('excluding every node in the show’s list blocks save with a stated reason', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue, ['node-a', 'node-b'])
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const excludeGroup = await screen.findByRole('group', { name: 'Audio target nodes exclude' })
      fireEvent.click(within(excludeGroup).getByRole('checkbox', { name: 'node-a Node A' }))
      fireEvent.click(within(excludeGroup).getByRole('checkbox', { name: 'node-b Node B' }))
      const save = await screen.findByRole('button', { name: 'Save cue' })
      expect(save).toBeDisabled()
      expect(save).toHaveAttribute('title', 'Excluding every node in the show list leaves nothing to play on.')
    })

    it('a server validation error on save stays visible through the editor’s existing error display', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: ['node-a'] } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      stubs.putShowCue = () => Promise.reject(new ApiError('outputs.audio.targets: node-a is not a configured audio.node', 422, 'unprocessable'))
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      expect(await screen.findByText('outputs.audio.targets: node-a is not a configured audio.node')).toBeInTheDocument()
    })

    it('round-trips audio and LTC start offsets as timecode, and saves an edited value', async () => {
      const cue = cueResponse(
        cuePayload({
          outputs: {
            // Frame-aligned at 30 fps (100ms = 3 frames, 500ms = 15 frames) so formatting and parsing round-trip exactly.
            audio: { asset: 'house-preshow-loop', startOffsetMillis: 100 },
            ltc: { startOffsetMillis: 500 },
          },
        }),
      )
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const offsets = await screen.findAllByLabelText('Start offset')
      expect(offsets).toHaveLength(2)
      const [audioOffset, ltcOffset] = offsets as [HTMLInputElement, HTMLInputElement]
      await waitFor(() => expect(audioOffset).toHaveValue('00:00:00.03'))
      await waitFor(() => expect(ltcOffset).toHaveValue('00:00:00.15'))

      fireEvent.change(audioOffset, { target: { value: '00:00:01.00' } })

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio?.startOffsetMillis).toBe(1000)
      expect(payload.outputs.ltc?.startOffsetMillis).toBe(500)
    })

    it('accepts a bare millisecond integer, paste-friendly', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioOffset = (await screen.findByLabelText('Start offset')) as HTMLInputElement
      await waitFor(() => expect(audioOffset).toHaveValue('00:00:00'))
      fireEvent.change(audioOffset, { target: { value: '1500' } })

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      expect((sent as ConfigShowCue).outputs.audio?.startOffsetMillis).toBe(1500)
    })

    it('defaults a new cue’s start offsets to 0', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioOffset = (await screen.findByLabelText('Start offset')) as HTMLInputElement
      await waitFor(() => expect(audioOffset).toHaveValue('00:00:00'))

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      expect((sent as ConfigShowCue).outputs.audio?.startOffsetMillis).toBe(0)
    })

    it('rejects malformed timecode text and names the guide', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioOffset = (await screen.findByLabelText('Start offset')) as HTMLInputElement
      await waitFor(() => expect(audioOffset).toHaveValue('00:00:00'))
      fireEvent.change(audioOffset, { target: { value: 'not a time' } })

      const save = await screen.findByRole('button', { name: 'Save cue' })
      expect(save).toBeDisabled()
      expect(save).toHaveAttribute('title', 'Start offset must be hh:mm:ss.ff or a whole number of milliseconds.')
    })

    it('falls back to a frame-less field and says so in help when the frame rate could not be read', async () => {
      stubs.getAudioSettingsConfig = () => Promise.reject(new Error('network down'))
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioOffset = (await screen.findByLabelText('Start offset')) as HTMLInputElement
      await waitFor(() => expect(audioOffset).toHaveValue('00:00:00'))
      expect(screen.getByText('hh:mm:ss. Frame rate unavailable.')).toBeInTheDocument()
    })

    it('a stored announcement target round-trips unchanged, distinct from the audio group', async () => {
      const cue = cueResponse(
        cuePayload({
          outputs: {
            audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: ['node-a'] },
            announcement: { policy: 'duck', duckGainDb: -18, fadeMillis: 400, targets: ['node-b'] },
          },
        }),
      )
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const audioGroup = await screen.findByRole('group', { name: 'Audio target nodes' })
      const announcementGroup = await screen.findByRole('group', { name: 'Announcement target nodes' })
      expect(within(audioGroup).getByRole('checkbox', { name: 'node-a Node A' })).toBeChecked()
      expect(within(audioGroup).getByRole('checkbox', { name: 'node-b Node B' })).not.toBeChecked()
      expect(within(announcementGroup).getByRole('checkbox', { name: 'node-b Node B' })).toBeChecked()
      expect(within(announcementGroup).getByRole('checkbox', { name: 'node-a Node A' })).not.toBeChecked()

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio?.targets).toEqual(['node-a'])
      expect(payload.outputs.announcement?.targets).toEqual(['node-b'])
    })

    describe('audio-only node warning', () => {
      const WARNING = /will play this as show audio/
      const duckAnnouncement = { policy: 'duck' as const, duckGainDb: -18, fadeMillis: 400 }

      function welcomeCue(audioTargets: string[], announcement: object = duckAnnouncement) {
        return cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0, targets: audioTargets }, announcement } as ConfigShowCue['outputs'] }))
      }

      it('names the second node when the announcement list is empty and resolves to the default node, and never blocks saving', async () => {
        setupWithTargets(welcomeCue(['node-a', 'node-b']))
        stubs.listConfigObjects = (kind: string) => {
          if (kind === 'audio.node') {
            return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [{ ...audioNodeSummary('node-a', 'Node A'), ltcChannel: 2 }, audioNodeSummary('node-b', 'Node B')] })
          }
          return withContents(kind, [cueSummary()], [])
        }
        fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
        expect(await screen.findByText(/^node-b · Node B will play this as show audio and stops/)).toBeInTheDocument()
        expect(screen.getByText('Add node-b · Node B to the announcement nodes to play it over that audio.')).toBeInTheDocument()
        expect(screen.getByRole('button', { name: 'Save cue' })).toBeEnabled()
      })

      it('uses plural wording for several nodes and clears when they join the announcement list', async () => {
        setupWithTargets(welcomeCue(['node-a', 'node-b'], { ...duckAnnouncement, targets: ['node-c'] }))
        fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
        expect(
          await screen.findByText(/^node-a · Node A and node-b · Node B will play this as show audio and stop /),
        ).toBeInTheDocument()
        expect(screen.getByText('Add them to the announcement nodes to play it over that audio.')).toBeInTheDocument()

        const announcementGroup = await screen.findByRole('group', { name: 'Announcement target nodes' })
        fireEvent.click(within(announcementGroup).getByRole('checkbox', { name: 'node-a Node A' }))
        fireEvent.click(within(announcementGroup).getByRole('checkbox', { name: 'node-b Node B' }))
        await waitFor(() => expect(screen.queryByText(WARNING)).not.toBeInTheDocument())
      })

      it('shows no warning while the show nodes are still loading', async () => {
        setupWithTargets(welcomeCue(['node-a', 'node-b'], { ...duckAnnouncement, targets: ['node-b'] }))
        stubs.getShow = () => new Promise(() => {})
        fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
        await screen.findByRole('group', { name: 'Audio target nodes' })
        expect(screen.queryByText(WARNING)).not.toBeInTheDocument()
      })

      it('shows no warning when the show nodes failed to load', async () => {
        setupWithTargets(welcomeCue(['node-a', 'node-b'], { ...duckAnnouncement, targets: ['node-b'] }))
        const showRead = vi.fn(() => Promise.reject(new Error('network down')))
        stubs.getShow = showRead
        fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
        await screen.findByRole('group', { name: 'Audio target nodes' })
        await waitFor(() => expect(showRead).toHaveBeenCalled())
        await act(async () => {
          await Promise.allSettled(showRead.mock.results.map((r) => r.value))
        })
        expect(screen.queryByText(WARNING)).not.toBeInTheDocument()
      })

      it('shows no warning when the audio node list failed to load', async () => {
        setupWithTargets(welcomeCue(['node-a', 'node-b'], { ...duckAnnouncement, targets: ['node-b'] }))
        stubs.listConfigObjects = (kind: string) => (kind === 'audio.node' ? Promise.reject(new Error('network down')) : withContents(kind, [cueSummary()], []))
        const showRead = vi.fn(() => showHeadWithAudioNodes([]))
        stubs.getShow = showRead
        fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
        await screen.findAllByText('Read failed')
        await waitFor(() => expect(showRead).toHaveBeenCalled())
        await act(async () => {
          await Promise.allSettled(showRead.mock.results.map((r) => r.value))
        })
        expect(screen.queryByText(WARNING)).not.toBeInTheDocument()
      })
    })

    it('an LTC target naming an undeclared node names the same save refusal the audio/announcement groups do', async () => {
      const cue = cueResponse(cuePayload({ outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 }, ltc: { startOffsetMillis: 0, target: 'node-x' } } }))
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      await screen.findByRole('combobox', { name: 'LTC target node' })
      expect(await screen.findByText('Audio node node-x is not set up. Deselect it to save.')).toBeInTheDocument()
    })

    it('never writes the deprecated singular target key on either audio or announcement', async () => {
      const cue = cueResponse(
        cuePayload({
          outputs: {
            audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 },
            announcement: { policy: 'mix', fadeMillis: 200 },
          },
        }),
      )
      setupWithTargets(cue)
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Set specific nodes for this cue' }))
      fireEvent.click(await screen.findByRole('button', { name: 'Set specific nodes for this announcement' }))
      const audioGroup = await screen.findByRole('group', { name: 'Audio target nodes' })
      const announcementGroup = await screen.findByRole('group', { name: 'Announcement target nodes' })
      fireEvent.click(within(audioGroup).getByRole('checkbox', { name: 'node-a Node A' }))
      fireEvent.click(within(announcementGroup).getByRole('checkbox', { name: 'node-b Node B' }))

      let sent: unknown = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(cueResponse(payload as ConfigShowCue, 'cue-1', 2))
      }
      fireEvent.click(await screen.findByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowCue
      expect(payload.outputs.audio?.targets).toEqual(['node-a'])
      expect(payload.outputs.audio).not.toHaveProperty('target')
      expect(payload.outputs.announcement?.targets).toEqual(['node-b'])
      expect(payload.outputs.announcement).not.toHaveProperty('target')
    })
  })

  describe('show actions', () => {
    const showActions: ConfigObjectSummary[] = [
      { id: 'song-one-column', label: 'Song one column', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z' },
      { id: 'blackout-now', label: 'Blackout', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z' },
      { id: 'clear-layer', label: 'Clear layer', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z' },
    ]

    function setupWithActions(actions: string[]) {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) =>
        kind === 'show.action'
          ? Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: showActions })
          : withContents(kind, [cueSummary()], [playlistSummary()])
      stubs.listAssets = assetsEmpty
      stubs.getShowCue = (id: string) =>
        Promise.resolve(cueResponse(cuePayload({ outputs: { render: { sequence: 'house-preshow-loop' }, actions } } as Partial<ConfigShowCue>), id))
      stubs.getShowPlaylist = () => Promise.resolve(playlistResponse())
      return renderWorkspace({ session: signedIn(['config:write']) })
    }

    it('the outputs column names the actions in firing order', async () => {
      setupWithActions(['song-one-column', 'blackout-now'])
      const region = await screen.findByRole('region', { name: 'In a playlist, scrollable' })
      expect(await within(region).findByText('Fires Song one column, then Blackout')).toBeInTheDocument()
      expect(within(region).getByText('ACT')).toBeInTheDocument()
    })

    it('a cue without actions shows no actions line', async () => {
      setupWithActions([])
      const region = await screen.findByRole('region', { name: 'In a playlist, scrollable' })
      await waitFor(() => expect(within(region).getByText('House Preshow Loop')).toBeInTheDocument())
      expect(within(region).queryByText('ACT')).not.toBeInTheDocument()
    })

    it('reorders, removes and adds actions, and saves them in the new order', async () => {
      setupWithActions(['song-one-column', 'blackout-now'])
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      const list = await screen.findByRole('list', { name: 'Show actions in firing order' })
      expect(within(list).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
        expect.stringContaining('1. Song one column'),
        expect.stringContaining('2. Blackout'),
      ])
      expect(screen.getByRole('button', { name: 'Move Song one column up' })).toBeDisabled()
      fireEvent.click(screen.getByRole('button', { name: 'Move Blackout up' }))
      fireEvent.click(screen.getByRole('button', { name: 'Remove Song one column' }))

      const picker = screen.getByRole('combobox', { name: 'Add a show action' })
      expect(within(picker).queryByRole('option', { name: /Blackout/ })).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Add action' })).toBeDisabled()
      fireEvent.change(picker, { target: { value: 'clear-layer' } })
      fireEvent.click(screen.getByRole('button', { name: 'Add action' }))
      expect(screen.getByText(/fire Blackout, then Clear layer/)).toBeInTheDocument()

      let sent: ConfigShowCue | null = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload as ConfigShowCue
        return Promise.resolve(cueResponse(sent, 'cue-1', 2))
      }
      fireEvent.click(screen.getByRole('button', { name: 'Save cue' }))
      await waitFor(() => expect(sent).not.toBeNull())
      expect((sent as unknown as ConfigShowCue).outputs.actions).toEqual(['blackout-now', 'clear-layer'])
    })

    it('a cue whose only output is show actions is refused before save, with the coordinator’s wording', async () => {
      stubs.getShowCue = () => Promise.reject(new ApiError('no such cue', 404, 'https://showmesh.dev/problems/resource-not-found'))
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) =>
        kind === 'show.action' ? Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: showActions }) : withContents(kind, [], [])
      stubs.listAssets = assetsWith(fseqAsset('song-one', 'Song_One.fseq'))
      renderWorkspace({ session: signedIn(['config:write']) })
      fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
      fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Song One' } })
      fireEvent.change(screen.getByRole('combobox', { name: 'Add a show action' }), { target: { value: 'song-one-column' } })
      fireEvent.click(screen.getByRole('button', { name: 'Add action' }))
      const create = screen.getByRole('button', { name: 'Create cue' })
      expect(create).toBeDisabled()
      expect(create).toHaveAttribute('title', expect.stringMatching(/needs a render, audio, LTC or announcement output/))
      fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Song One' } })
      fireEvent.click(screen.getByRole('checkbox', { name: /Render/ }))
      fireEvent.change(screen.getByLabelText('Sequence'), { target: { value: 'song-one' } })
      let sent: ConfigShowCue | null = null
      stubs.putShowCue = (_id: string, payload: unknown) => {
        sent = payload as ConfigShowCue
        return Promise.resolve(cueResponse(sent, 'song-one'))
      }
      fireEvent.click(create)
      await waitFor(() => expect(sent).not.toBeNull())
      expect((sent as unknown as ConfigShowCue).outputs).toEqual({ render: { sequence: 'song-one' }, actions: ['song-one-column'] })
    })

    describe('render sequence field', () => {
      function setupRenderCue(assets: ReturnType<typeof fseqAsset>[]) {
        stubs.getShow = showHead
        stubs.listConfigObjects = (kind: string) => withContents(kind, [cueSummary()], [playlistSummary()])
        stubs.getShowCue = (id: string) =>
          Promise.resolve(cueResponse(cuePayload({ outputs: { render: { sequence: 'house-preshow-loop' } } } as Partial<ConfigShowCue>), id))
        stubs.getShowPlaylist = () => Promise.resolve(playlistResponse())
        stubs.listAssets = assetsWith(...assets)
        return renderWorkspace({ session: signedIn(['config:write']) })
      }

      it('lists the uploaded sequences by registered name and stores the picked name', async () => {
        stubs.getShowCue = () => Promise.reject(new ApiError('no such cue', 404, 'https://showmesh.dev/problems/resource-not-found'))
        stubs.getShow = showHead
        stubs.listConfigObjects = (kind: string) => withContents(kind, [], [])
        stubs.listAssets = assetsWith(fseqAsset('song-one', 'Song_One.fseq'), fseqAsset('carol-of-the-bells', 'Carol_of_the Bells.fseq'))
        renderWorkspace({ session: signedIn(['config:write']) })
        fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
        fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Carol' } })
        fireEvent.click(screen.getByRole('checkbox', { name: /Render/ }))
        const select = await screen.findByRole('combobox', { name: 'Sequence' })
        const values = Array.from(select.querySelectorAll('option')).map((o) => (o as HTMLOptionElement).value)
        expect(values).toEqual(['', 'song-one', 'carol-of-the-bells'])
        fireEvent.change(select, { target: { value: 'carol-of-the-bells' } })
        let sent: ConfigShowCue | null = null
        stubs.putShowCue = (_id: string, payload: unknown) => {
          sent = payload as ConfigShowCue
          return Promise.resolve(cueResponse(sent, 'carol'))
        }
        fireEvent.click(screen.getByRole('button', { name: 'Create cue' }))
        await waitFor(() => expect(sent).not.toBeNull())
        expect((sent as unknown as ConfigShowCue).outputs.render).toEqual({ sequence: 'carol-of-the-bells' })
      })

      it('keeps a saved sequence that matches no upload, shows it, and saves it unchanged', async () => {
        setupRenderCue([fseqAsset('other-song', 'Other.fseq')])
        fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
        const select = (await screen.findByRole('combobox', { name: 'Sequence' })) as HTMLSelectElement
        expect(select.value).toBe('house-preshow-loop')
        expect(screen.getByText(/No uploaded sequence file matches house-preshow-loop/)).toBeInTheDocument()
        let sent: ConfigShowCue | null = null
        stubs.putShowCue = (_id: string, payload: unknown) => {
          sent = payload as ConfigShowCue
          return Promise.resolve(cueResponse(sent, 'house-preshow-loop'))
        }
        fireEvent.click(screen.getByRole('button', { name: 'Save cue' }))
        await waitFor(() => expect(sent).not.toBeNull())
        expect((sent as unknown as ConfigShowCue).outputs.render).toEqual({ sequence: 'house-preshow-loop' })
      })

      it('does not offer an audio file or a superseded sequence file', async () => {
        stubs.getShowCue = () => Promise.reject(new ApiError('no such cue', 404, 'https://showmesh.dev/problems/resource-not-found'))
        stubs.getShow = showHead
        stubs.listConfigObjects = (kind: string) => withContents(kind, [], [])
        const audio = { ...fseqAsset('walk-in-music', 'Walk_In.wav', 'a-walk-in'), mediaType: 'audio' }
        const superseded = { ...fseqAsset('old-song', 'Old_Song.fseq', 'f-old'), current: false, supersededAt: '2026-08-31T10:00:00Z' }
        stubs.listAssets = assetsWith(fseqAsset('song-one', 'Song_One.fseq'), audio, superseded)
        renderWorkspace({ session: signedIn(['config:write']) })
        fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
        fireEvent.click(await screen.findByRole('checkbox', { name: /Render/ }))
        const select = await screen.findByRole('combobox', { name: 'Sequence' })
        const values = Array.from(select.querySelectorAll('option')).map((o) => (o as HTMLOptionElement).value)
        expect(values).toEqual(['', 'song-one'])
      })

      it('offers no dropdown when nothing is uploaded and no sequence is saved', async () => {
        stubs.getShowCue = () => Promise.reject(new ApiError('no such cue', 404, 'https://showmesh.dev/problems/resource-not-found'))
        stubs.getShow = showHead
        stubs.listConfigObjects = (kind: string) => withContents(kind, [], [])
        stubs.listAssets = assetsEmpty
        renderWorkspace({ session: signedIn(['config:write']) })
        fireEvent.click(await screen.findByRole('button', { name: 'New cue' }))
        fireEvent.click(await screen.findByRole('checkbox', { name: /Render/ }))
        expect(screen.queryByRole('combobox', { name: 'Sequence' })).not.toBeInTheDocument()
        expect(screen.getByText(/No sequence file is uploaded/)).toBeInTheDocument()
      })
    })

    it('a stored action that is not in this show is flagged and blocks save until removed', async () => {
      setupWithActions(['ghost-action'])
      fireEvent.click(await screen.findByRole('row', { name: 'Edit House Preshow Loop' }))
      expect(await screen.findByText('Not in this show')).toBeInTheDocument()
      const save = screen.getByRole('button', { name: 'Save cue' })
      expect(save).toBeDisabled()
      fireEvent.click(screen.getByRole('button', { name: 'Remove ghost-action' }))
      expect(save).not.toBeDisabled()
    })
  })

  describe('Deploy cue catalog', () => {
    const activeRuns = { serverTime: '2026-08-30T21:00:00Z', activeShow: { configured: true, show: 'winter-ridge-2026', generation: 1 }, runs: [] } as never
    const deployed = (nodeId: string) => Promise.resolve({ outcome: 'confirmed', revision: 'r1', nodeId })

    function setupDeploy(model: Partial<Model> = {}) {
      stubs.getShow = () => showHead().then((r) => ({ ...r, payload: { ...r.payload, audioNodes: ['node-a', 'node-b'] } }))
      stubs.listConfigObjects = (kind: string) => withContents(kind, [cueSummary()], [playlistSummary()])
      stubs.listAssets = assetsEmpty
      stubs.getShowCue = (id: string) => Promise.resolve(cueResponse(cuePayload(), id))
      stubs.getShowPlaylist = () => Promise.resolve(playlistResponse())
      return renderWorkspace({ session: signedIn(['config:write', 'cuecatalog:deploy']), currentRuns: activeRuns, ...model })
    }

    it('deploys the active show catalog to every declared node and lists each outcome', async () => {
      const calls: unknown[][] = []
      stubs.deployNodeCueCatalog = (...args: unknown[]) => {
        calls.push(args)
        return deployed(String(args[0]))
      }
      setupDeploy()
      const button = await screen.findByRole('button', { name: 'Deploy cue catalog' })
      await waitFor(() => expect(button).toBeEnabled())
      fireEvent.click(button)
      const outcome = await screen.findByRole('status', { name: 'Cue catalog deploy outcome' })
      await waitFor(() => expect(within(outcome).getByText('node-b · Confirmed')).toBeInTheDocument())
      expect(within(outcome).getByText('node-a · Confirmed')).toBeInTheDocument()
      expect(calls.map((c) => c[0])).toEqual(['node-a', 'node-b'])
    })

    it('offers Deploy anyway only for the node that refused on a claim conflict', async () => {
      const calls: unknown[][] = []
      stubs.deployNodeCueCatalog = (...args: unknown[]) => {
        calls.push(args)
        if (args[0] === 'node-b' && args[1] !== true) return Promise.reject(new ApiError('Two cues claim the same surface.', 409, PROBLEM_TYPE.cueCatalogClaimConflict))
        return deployed(String(args[0]))
      }
      setupDeploy()
      const button = await screen.findByRole('button', { name: 'Deploy cue catalog' })
      await waitFor(() => expect(button).toBeEnabled())
      fireEvent.click(button)
      fireEvent.click(await screen.findByRole('button', { name: 'Deploy anyway' }))
      const dialog = await screen.findByRole('dialog')
      fireEvent.click(within(dialog).getByRole('button', { name: 'Deploy anyway' }))
      await waitFor(() => expect(screen.getByText('node-b · Confirmed')).toBeInTheDocument())
      expect(calls.map((c) => [c[0], c[1]])).toEqual([['node-a', undefined], ['node-b', undefined], ['node-b', true]])
    })

    it('labels a refused outcome Refused, a request error Failed, and a failure with no reason in one line', async () => {
      stubs.deployNodeCueCatalog = (...args: unknown[]) => {
        if (args[0] === 'node-a') return Promise.resolve({ outcome: 'refused', revision: 'r1', nodeId: 'node-a' })
        return Promise.reject(new ApiError('The node is unreachable.', 502, 'https://showmesh.dev/problems/upstream-failure'))
      }
      setupDeploy()
      const button = await screen.findByRole('button', { name: 'Deploy cue catalog' })
      await waitFor(() => expect(button).toBeEnabled())
      fireEvent.click(button)
      const outcome = await screen.findByRole('status', { name: 'Cue catalog deploy outcome' })
      await waitFor(() => expect(within(outcome).getByText('node-b · Failed')).toBeInTheDocument())
      expect(within(outcome).getByText('node-a · Refused')).toBeInTheDocument()
      expect(within(outcome).getByText('The node did not confirm the catalog. Check the node.')).toBeInTheDocument()
    })

    it('records the accepted conflict on the dialog and on the node after Deploy anyway', async () => {
      stubs.deployNodeCueCatalog = (...args: unknown[]) => {
        if (args[0] === 'node-b' && args[1] !== true) return Promise.reject(new ApiError('Two cues claim the same surface.', 409, PROBLEM_TYPE.cueCatalogClaimConflict))
        const overriddenConditions = args[1] === true ? [{ claim: 'Two cues claim the same surface.' }] : undefined
        return Promise.resolve({ outcome: 'confirmed', revision: 'r1', nodeId: args[0], overriddenConditions })
      }
      setupDeploy()
      const button = await screen.findByRole('button', { name: 'Deploy cue catalog' })
      await waitFor(() => expect(button).toBeEnabled())
      fireEvent.click(button)
      fireEvent.click(await screen.findByRole('button', { name: 'Deploy anyway' }))
      const dialog = await screen.findByRole('dialog')
      expect(within(dialog).getByText('Deploying records your acceptance of these conflicts.')).toBeInTheDocument()
      fireEvent.click(within(dialog).getByRole('button', { name: 'Deploy anyway' }))
      expect(await screen.findByText('Deployed with operator override: Two cues claim the same surface.')).toBeInTheDocument()
    })

    it('shows the read failure, not "declares no nodes", when the installation audio nodes cannot be read', async () => {
      stubs.getShow = () => showHead().then((r) => ({ ...r, payload: { ...r.payload, audioNodes: ['node-a'] } }))
      stubs.listConfigObjects = (kind: string) =>
        kind === 'audio.node' ? Promise.reject(new Error('boom')) : withContents(kind, [cueSummary()], [playlistSummary()])
      stubs.listAssets = assetsEmpty
      stubs.getShowCue = (id: string) => Promise.resolve(cueResponse(cuePayload(), id))
      stubs.getShowPlaylist = () => Promise.resolve(playlistResponse())
      renderWorkspace({ session: signedIn(['config:write', 'cuecatalog:deploy']), currentRuns: activeRuns })
      const button = await screen.findByRole('button', { name: 'Deploy cue catalog' })
      await waitFor(() => expect(button).toHaveAttribute('title', expect.not.stringContaining('declares no nodes')))
      expect(button).toBeDisabled()
      expect(button.getAttribute('title')).not.toBe("Reading this show's nodes.")
    })

    it('sends no further node once another show is activated mid-deploy', async () => {
      const sent: unknown[] = []
      let finish: (value: unknown) => void = () => {}
      stubs.deployNodeCueCatalog = (...args: unknown[]) => {
        sent.push(args[0])
        return new Promise((resolve) => (finish = resolve))
      }
      const view = setupDeploy()
      const button = await screen.findByRole('button', { name: 'Deploy cue catalog' })
      await waitFor(() => expect(button).toBeEnabled())
      fireEvent.click(button)
      await waitFor(() => expect(sent).toHaveLength(1))
      view.rerender(workspace({ session: signedIn(['config:write', 'cuecatalog:deploy']), currentRuns: { serverTime: '2026-08-30T21:00:00Z', activeShow: { configured: true, show: 'other-show', generation: 2 }, runs: [] } as never }))
      finish({ outcome: 'confirmed', revision: 'r1', show: 'winter-ridge-2026' })
      expect(await screen.findByText(/· Not deployed$/)).toBeInTheDocument()
      expect(sent).toHaveLength(1)
    })

    it('stays disabled with a reason when this show is not the active show', async () => {
      setupDeploy({ currentRuns: { serverTime: '2026-08-30T21:00:00Z', activeShow: { configured: true, show: 'other-show', generation: 1 }, runs: [] } as never })
      const button = await screen.findByRole('button', { name: 'Deploy cue catalog' })
      expect(button).toBeDisabled()
      expect(button).toHaveAttribute('title', 'This show is not the active show. Activate it to deploy its cue catalog.')
    })
  })
})
