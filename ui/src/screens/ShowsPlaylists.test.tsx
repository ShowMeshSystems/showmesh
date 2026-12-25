import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, PROBLEM_TYPE, type ConfigObjectSummary, type ConfigShowPlaylist, type Model, type SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { makeFPPInstance } from '../api/test-support/fixtures'
import { ModelContext } from '../app/ModelContext'
import { formatClock } from '../domain/time'

const stubs = vi.hoisted(() => ({
  listConfigObjects: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShow: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowPlaylist: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowPlaylistRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putShowPlaylist: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteShowPlaylist: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getFPPPlaylistDefinitionEntries: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listFPPPlaylistDefinitions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getFPPPlaylistReadiness: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowPlaylistDefinitionMovePreview: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getMediaPlaylist: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  republishFPPPlaylistDefinitions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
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
    getShowPlaylist: (...args: never[]) => stubs.getShowPlaylist(...args),
    getShowPlaylistRevisions: (...args: never[]) => stubs.getShowPlaylistRevisions(...args),
    putShowPlaylist: (...args: never[]) => stubs.putShowPlaylist(...args),
    deleteShowPlaylist: (...args: never[]) => stubs.deleteShowPlaylist(...args),
    getFPPPlaylistDefinitionEntries: (...args: never[]) => stubs.getFPPPlaylistDefinitionEntries(...args),
    listFPPPlaylistDefinitions: (...args: never[]) => stubs.listFPPPlaylistDefinitions(...args),
    getFPPPlaylistReadiness: (...args: never[]) => stubs.getFPPPlaylistReadiness(...args),
    getShowPlaylistDefinitionMovePreview: (...args: never[]) => stubs.getShowPlaylistDefinitionMovePreview(...args),
    getMediaPlaylist: (...args: never[]) => stubs.getMediaPlaylist(...args),
    republishFPPPlaylistDefinitions: (...args: never[]) => stubs.republishFPPPlaylistDefinitions(...args),
  }
})

const { ShowsWorkspace, ShowsTabPlaceholder } = await import('./ShowsWorkspace')
const { ShowsPlaylists } = await import('./ShowsPlaylists')

function summary(overrides: Partial<ConfigObjectSummary> = {}): ConfigObjectSummary {
  return { id: 'p1', label: 'Main Show', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z', ...overrides }
}

function cueSummary(overrides: Partial<ConfigObjectSummary> = {}): ConfigObjectSummary {
  return { id: 'cue-1', label: 'Winter Bed Track 1', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z', ...overrides }
}

function cueSummary2(overrides: Partial<ConfigObjectSummary> = {}): ConfigObjectSummary {
  return { id: 'cue-2', label: 'Winter Bed Track 2', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z', ...overrides }
}

function contentsEmpty() {
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'show.playlist', objects: [] })
}

function assetsEmpty() {
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', assets: [] })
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

function fppPlaylist(overrides: Partial<ConfigShowPlaylist> = {}): ConfigShowPlaylist {
  return {
    show: 'winter-ridge-2026',
    name: 'Main Show',
    runner: 'fpp',
    fpp: { instanceUuid: 'uuid-1', playlistName: 'WinterRidge_Main', playlistHash: 'a'.repeat(64) },
    entries: [{ id: 'e1', cue: 'cue-1', fpp: { section: 'mainPlaylist', position: 0 } }],
    ...overrides,
  } as ConfigShowPlaylist
}

function audioPlaylist(overrides: Partial<ConfigShowPlaylist> = {}): ConfigShowPlaylist {
  return {
    show: 'winter-ridge-2026',
    name: 'Background Music',
    runner: 'showmesh-audio',
    showmeshAudio: { repeat: 'none' },
    entries: [
      { id: 'e1', cue: 'cue-1' },
      { id: 'e2', cue: 'cue-2' },
    ],
    ...overrides,
  } as ConfigShowPlaylist
}

function playlistResponse(payload: ConfigShowPlaylist, id = 'p1', revision = 1) {
  return {
    serverTime: '2026-08-30T21:00:00Z',
    kind: 'show.playlist' as const,
    id,
    revision,
    payload,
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

function withCues(kind: string, cues: ConfigObjectSummary[]) {
  if (kind === 'show.cue') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: cues })
  return contentsEmpty()
}

function renderWorkspace(model: Partial<Model> = {}, path = '/shows/winter-ridge-2026/playlists') {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/shows/:id" element={<ShowsWorkspace />}>
            <Route path="playlists" element={<ShowsPlaylists />} />
            <Route path="cues" element={<ShowsTabPlaceholder tab="Cues" />} />
          </Route>
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

function withPlaylistList(kind: string, cues: ConfigObjectSummary[]) {
  if (kind === 'show.playlist') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary()] })
  return withCues(kind, cues)
}

/** The list is the whole page; a row must be clicked to open the playlist's editor in the inspector drawer. */
async function openPlaylistRow(label: string) {
  const row = await screen.findByRole('row', { name: `Edit ${label}` })
  fireEvent.click(row)
}

describe('Shows · Playlists tab editing', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  describe('ShowMesh-audio playlist', () => {
    function setup(scopes: string[] = ['config:write']) {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) => withPlaylistList(kind, [cueSummary(), cueSummary2()])
      stubs.listAssets = assetsEmpty
      stubs.getShowPlaylist = (id: string) => Promise.resolve(playlistResponse(audioPlaylist(), id))
      return renderWorkspace({ session: signedIn(scopes) })
    }

    it('save and discard are disabled without config:write and are actually inert', async () => {
      setup([])
      await openPlaylistRow('Background Music')
      const table = await screen.findByRole('region', { name: 'Playlist entries, scrollable' })
      await waitFor(() => expect(within(table).getByText('Winter Bed Track 1')).toBeInTheDocument())
      const save = screen.getByRole('button', { name: 'Save playlist' })
      const discard = screen.getByRole('button', { name: 'Discard changes' })
      expect(save).toBeDisabled()
      expect(discard).toBeDisabled()
      const putSpy = vi.fn(() => new Promise(() => {}))
      stubs.putShowPlaylist = putSpy
      fireEvent.click(save)
      fireEvent.click(discard)
      expect(putSpy).not.toHaveBeenCalled()
    })

    it('adding, removing and reordering an entry each produce the payload expected, and repeat round-trips', async () => {
      setup()
      await openPlaylistRow('Background Music')
      const table = await screen.findByRole('region', { name: 'Playlist entries, scrollable' })
      await waitFor(() => expect(within(table).getByText('Winter Bed Track 1')).toBeInTheDocument())

      fireEvent.click(screen.getByRole('button', { name: 'All' }))

      const addSelect = screen.getByRole('combobox', { name: 'Cue to add' })
      fireEvent.change(addSelect, { target: { value: 'cue-1' } })
      fireEvent.click(screen.getByRole('button', { name: 'Add cue' }))

      const moveDownButtons = within(table).getAllByRole('button', { name: /^Move .+ down$/ })
      fireEvent.click(moveDownButtons[0] as HTMLElement)

      const removeButtons = within(table).getAllByRole('button', { name: /^Remove / })
      fireEvent.click(removeButtons[removeButtons.length - 1] as HTMLElement)

      let sent: unknown = null
      stubs.putShowPlaylist = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(playlistResponse(payload as ConfigShowPlaylist, 'p1', 2))
      }

      fireEvent.click(screen.getByRole('button', { name: 'Save playlist' }))

      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowPlaylist
      expect(payload.showmeshAudio).toEqual({ repeat: 'all' })
      // Started [e1(cue-1), e2(cue-2)]; added a third entry bound to
      // cue-1 -> [e1, e2, new]; moved row 0 later -> [e2, e1, new]; removed
      // the last row (the freshly-added one) -> [e2, e1].
      expect(payload.entries.map((e) => e.cue)).toEqual(['cue-2', 'cue-1'])
    })

    it('reports a write refusal and keeps the operator’s edits on screen rather than discarding them', async () => {
      setup()
      await openPlaylistRow('Background Music')
      const table = await screen.findByRole('region', { name: 'Playlist entries, scrollable' })
      await waitFor(() => expect(within(table).getByText('Winter Bed Track 1')).toBeInTheDocument())

      fireEvent.click(screen.getByRole('button', { name: 'All' }))
      stubs.putShowPlaylist = () => Promise.reject(new ApiError('This revision has already moved; read it again before saving.', 409, 'conflict'))

      fireEvent.click(screen.getByRole('button', { name: 'Save playlist' }))
      await waitFor(() => expect(screen.getByText('This revision has already moved; read it again before saving.')).toBeInTheDocument())

      // The edit (Repeat: All) is still selected, not reverted by the failure.
      expect(screen.getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'true')
      expect(screen.getByRole('button', { name: 'Save playlist' })).not.toBeDisabled()
    })

    it('is inert until the name is typed exactly, then deletes and closes the inspector', async () => {
      setup()
      await openPlaylistRow('Background Music')
      await screen.findByRole('button', { name: 'Save playlist' })
      const deleteButton = screen.getByRole('button', { name: 'Delete playlist' })
      expect(deleteButton).toBeDisabled()

      const deleteSpy = vi.fn(() => Promise.resolve())
      stubs.deleteShowPlaylist = deleteSpy
      fireEvent.change(screen.getByLabelText('Type Background Music to confirm'), { target: { value: 'Background Music' } })
      expect(deleteButton).not.toBeDisabled()
      fireEvent.click(deleteButton)

      await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('p1'))
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Save playlist' })).not.toBeInTheDocument())
    })

    it('renders the coordinator’s refusal verbatim and keeps the playlist open when the delete is refused', async () => {
      setup()
      await openPlaylistRow('Background Music')
      await screen.findByRole('button', { name: 'Save playlist' })
      stubs.deleteShowPlaylist = () => Promise.reject(new ApiError('p1 is referenced by a night session.', 409))
      fireEvent.change(screen.getByLabelText('Type Background Music to confirm'), { target: { value: 'Background Music' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete playlist' }))
      expect(await screen.findByText('p1 is referenced by a night session.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Save playlist' })).toBeInTheDocument()
    })
  })

  describe('FPP playlist', () => {
    function setup({
      scopes = ['config:write'],
      storedMismatchPolicy,
    }: { scopes?: string[]; storedMismatchPolicy?: 'hold' | 'blackAndSilence' } = {}) {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) => withPlaylistList(kind, [cueSummary(), cueSummary2()])
      stubs.listAssets = assetsEmpty
      stubs.getShowPlaylist = (id: string) =>
        Promise.resolve(
          playlistResponse(
            storedMismatchPolicy === undefined ? fppPlaylist() : fppPlaylist({ mismatchPolicy: storedMismatchPolicy }),
            id,
          ),
        )
      stubs.getFPPPlaylistDefinitionEntries = () =>
        Promise.resolve({
          serverTime: '2026-08-30T21:00:00Z',
          instanceUuid: 'uuid-1',
          playlistHash: 'a'.repeat(64),
          entries: [
            { section: 'mainPlaylist', position: 0, type: 'sequence', sequenceName: 'wizards-in-winter.fseq', mediaName: '' },
            { section: 'mainPlaylist', position: 1, type: 'sequence', sequenceName: 'carol-of-the-bells.fseq', mediaName: '' },
          ],
        })
      stubs.listFPPPlaylistDefinitions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', definitions: [] })
      return renderWorkspace({ session: signedIn(scopes) })
    }

    it('each editable field round-trips into the payload sent to putShowPlaylist, including binding an entry to a cue', async () => {
      setup({ storedMismatchPolicy: 'blackAndSilence' })
      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())

      const selects = screen.getAllByRole('combobox', { name: /Bound cue for/ })
      fireEvent.change(selects[1] as HTMLElement, { target: { value: 'cue-2' } })

      let sent: unknown = null
      stubs.putShowPlaylist = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(playlistResponse(payload as ConfigShowPlaylist, 'p1', 2))
      }
      fireEvent.click(screen.getByRole('button', { name: 'Save playlist' }))

      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowPlaylist
      // The stored policy is written back unchanged, whatever it is.
      expect(payload.mismatchPolicy).toBe('blackAndSilence')
      expect(payload.entries).toEqual(
        expect.arrayContaining([
          expect.objectContaining({ cue: 'cue-1', fpp: { section: 'mainPlaylist', position: 0 } }),
          expect.objectContaining({ cue: 'cue-2', fpp: { section: 'mainPlaylist', position: 1 } }),
        ]),
      )
      expect(payload.entries).toHaveLength(2)
    })

    it('round-trips stored expectedSequenceFilename/expectedMediaFilename for an unchanged entry', async () => {
      setup({
        storedMismatchPolicy: 'blackAndSilence',
      })
      stubs.getShowPlaylist = (id: string) =>
        Promise.resolve(
          playlistResponse(
            fppPlaylist({
              mismatchPolicy: 'blackAndSilence',
              entries: [
                {
                  id: 'e1',
                  cue: 'cue-1',
                  fpp: {
                    section: 'mainPlaylist',
                    position: 0,
                    expectedSequenceFilename: 'wizards-in-winter.fseq',
                    expectedMediaFilename: 'wizards-in-winter.mp4',
                  },
                },
              ],
            }),
            id,
          ),
        )
      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())

      // Make an unrelated edit so Save is enabled, without touching entry e1.
      const selects = screen.getAllByRole('combobox', { name: /Bound cue for/ })
      fireEvent.change(selects[1] as HTMLElement, { target: { value: 'cue-2' } })

      let sent: unknown = null
      stubs.putShowPlaylist = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(playlistResponse(payload as ConfigShowPlaylist, 'p1', 2))
      }
      fireEvent.click(screen.getByRole('button', { name: 'Save playlist' }))

      await waitFor(() => expect(sent).not.toBeNull())
      const payload = sent as ConfigShowPlaylist
      expect(payload.entries).toEqual(
        expect.arrayContaining([
          expect.objectContaining({
            cue: 'cue-1',
            fpp: expect.objectContaining({
              section: 'mainPlaylist',
              position: 0,
              expectedSequenceFilename: 'wizards-in-winter.fseq',
              expectedMediaFilename: 'wizards-in-winter.mp4',
            }),
          }),
        ]),
      )
    })

    it('never invents a mismatch policy the playlist does not store', async () => {
      setup()
      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())
      // Save needs a real edit before it is enabled, so make an unrelated one.
      const selects = screen.getAllByRole('combobox', { name: /Bound cue for/ })
      fireEvent.change(selects[1] as HTMLElement, { target: { value: 'cue-2' } })
      let sent: unknown = null
      stubs.putShowPlaylist = (_id: string, payload: unknown) => {
        sent = payload
        return Promise.resolve(playlistResponse(payload as ConfigShowPlaylist, 'p1', 2))
      }
      fireEvent.click(screen.getByRole('button', { name: 'Save playlist' }))
      await waitFor(() => expect(sent).not.toBeNull())
      expect((sent as ConfigShowPlaylist).mismatchPolicy).toBeUndefined()
    })

    it('draws the mismatch control inert, as the mock says it is not per playlist', async () => {
      setup({ storedMismatchPolicy: 'blackAndSilence' })
      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Black & silence' })).toBeDisabled()
      expect(screen.getByText(/Editing this policy is unavailable/)).toBeInTheDocument()
    })

    it('save and discard are disabled without config:write and are actually inert', async () => {
      setup({ scopes: [] })
      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Save playlist' })).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Discard changes' })).toBeDisabled()
    })

    it('is inert until the name is typed exactly, then deletes and closes the inspector', async () => {
      setup()
      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())
      const deleteButton = screen.getByRole('button', { name: 'Delete playlist' })
      expect(deleteButton).toBeDisabled()

      const deleteSpy = vi.fn(() => Promise.resolve())
      stubs.deleteShowPlaylist = deleteSpy
      fireEvent.change(screen.getByLabelText('Type Main Show to confirm'), { target: { value: 'Main Show' } })
      expect(deleteButton).not.toBeDisabled()
      fireEvent.click(deleteButton)

      await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('p1'))
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Save playlist' })).not.toBeInTheDocument())
    })

    it('is disabled without config:write, however it is typed', async () => {
      setup({ scopes: [] })
      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type Main Show to confirm'), { target: { value: 'Main Show' } })
      expect(screen.getByRole('button', { name: 'Delete playlist' })).toBeDisabled()
    })

    it('switching to a different playlist clears the refusal and the typed confirm text', async () => {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) =>
        kind === 'show.playlist'
          ? Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary(), summary({ id: 'p2', label: 'Second Show' })] })
          : withCues(kind, [cueSummary(), cueSummary2()])
      stubs.listAssets = assetsEmpty
      stubs.getShowPlaylist = (id: string) =>
        Promise.resolve(playlistResponse(fppPlaylist(id === 'p2' ? { name: 'Second Show' } : {}), id))
      stubs.getFPPPlaylistDefinitionEntries = () =>
        Promise.resolve({
          serverTime: '2026-08-30T21:00:00Z',
          instanceUuid: 'uuid-1',
          playlistHash: 'a'.repeat(64),
          entries: [{ section: 'mainPlaylist', position: 0, type: 'sequence', sequenceName: 'wizards-in-winter.fseq', mediaName: '' }],
        })
      stubs.listFPPPlaylistDefinitions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', definitions: [] })
      stubs.deleteShowPlaylist = () => Promise.reject(new ApiError('main-show is referenced by a night session.', 409))
      renderWorkspace({ session: signedIn(['config:write']) })

      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type Main Show to confirm'), { target: { value: 'Main Show' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete playlist' }))
      expect(await screen.findByText('main-show is referenced by a night session.')).toBeInTheDocument()

      await openPlaylistRow('Second Show')
      await waitFor(() => expect(screen.getByLabelText('Type Second Show to confirm')).toBeInTheDocument())
      expect(screen.queryByText('main-show is referenced by a night session.')).not.toBeInTheDocument()
      expect(screen.getByLabelText('Type Second Show to confirm')).toHaveValue('')
      expect(screen.getByRole('button', { name: 'Delete playlist' })).toBeDisabled()
    })

    it('rebinding the FPP source playlist renders inert, stating why', async () => {
      setup()
      await openPlaylistRow('Main Show')
      await waitFor(() => expect(screen.getByText('wizards-in-winter.fseq')).toBeInTheDocument())
      expect(screen.getByRole('combobox', { name: 'Instance' })).toBeDisabled()
      expect(screen.getByRole('combobox', { name: 'FPP playlist' })).toBeDisabled()
    })
  })

  describe('Update from FPP', () => {
    const host = makeFPPInstance('fpp-main', { instanceUuid: 'uuid-1' })

    function definition(receivedAt: string) {
      return {
        instanceUuid: 'uuid-1',
        playlistName: 'WinterRidge_Main',
        playlistHash: 'a'.repeat(64),
        capturedAt: receivedAt,
        receivedAt,
        entryCount: 1,
        referenced: true,
        referencedByPlaylists: [],
      }
    }

    const noNewer = {
      serverTime: '2026-08-30T21:00:00Z',
      playlistId: 'p1',
      revision: 1,
      newerAvailable: false,
      canConfirm: false,
      summary: 'This playlist already follows the newest copy of FPP\'s playlist. There is nothing to move.',
      current: { hash: 'a'.repeat(64), receivedAt: '2026-08-30T20:00:00Z', entryCount: 1 },
      newest: null,
      entries: [],
      newEntries: [],
      proposed: null,
    }
    const newer = {
      ...noNewer,
      newerAvailable: true,
      canConfirm: true,
      summary: 'FPP’s playlist changed. Review the changes to keep your cues on the right sequences.',
      newest: { hash: 'b'.repeat(64), receivedAt: '2026-08-30T21:05:00Z', entryCount: 1 },
      proposed: fppPlaylist({ fpp: { instanceUuid: 'uuid-1', playlistName: 'WinterRidge_Main', playlistHash: 'b'.repeat(64) } }),
    }

    async function openReady({ scopes = ['config:write', 'fpp:command'], fpp = [host], preview = noNewer }: { scopes?: string[]; fpp?: typeof host[]; preview?: unknown } = {}) {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) => withPlaylistList(kind, [cueSummary()])
      stubs.listAssets = assetsEmpty
      stubs.getShowPlaylist = (id: string) => Promise.resolve(playlistResponse(fppPlaylist(), id))
      stubs.getShowPlaylistDefinitionMovePreview = () => Promise.resolve(preview)
      stubs.getFPPPlaylistDefinitionEntries = () =>
        Promise.resolve({
          serverTime: '2026-08-30T21:00:00Z',
          instanceUuid: 'uuid-1',
          playlistHash: 'a'.repeat(64),
          entries: [{ section: 'mainPlaylist', position: 0, type: 'sequence', sequenceName: 'wizards-in-winter.fseq', mediaName: '' }],
        })
      renderWorkspace({ session: signedIn(scopes), fpp })
      await openPlaylistRow('Main Show')
      await screen.findByText('wizards-in-winter.fseq')
    }

    function definitionsOverTime(reads: string[][]) {
      let call = 0
      stubs.listFPPPlaylistDefinitions = () => {
        const times = reads[Math.min(call++, reads.length - 1)] as string[]
        return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', definitions: times.map(definition) })
      }
    }

    /** The preview answers "nothing newer" until a copy lands, then "newer", as the coordinator does. */
    function previewAfterLanding() {
      let landed = false
      stubs.listFPPPlaylistDefinitions = ((inner) => () => inner().then((r) => {
        landed = r.definitions.length > 1
        return r
      }))(stubs.listFPPPlaylistDefinitions as () => Promise<{ serverTime: string; definitions: ReturnType<typeof definition>[] }>)
      stubs.getShowPlaylistDefinitionMovePreview = () => Promise.resolve(landed ? newer : noNewer)
    }

    function republishBody(overrides: Record<string, unknown> = {}) {
      return {
        serverTime: '2026-08-30T21:00:00Z',
        republish: { instanceId: 'fpp-main', requestId: 'req-1', applied: true, definitionsCleared: 3, definitionsHeld: 0, definitionsRefusedTerminally: 0, sweepPending: true, ...overrides },
      }
    }

    const update = () => fireEvent.click(screen.getByRole('button', { name: 'Update from FPP' }))
    const review = () => screen.findByRole('region', { name: 'Changes in FPP\'s playlist' })

    afterEach(() => {
      vi.useRealTimers()
    })

    it('opens the review at once when the coordinator already holds a newer copy, without asking FPP', async () => {
      await openReady({ preview: newer })
      const republish = vi.fn(() => Promise.resolve(republishBody()))
      stubs.republishFPPPlaylistDefinitions = republish

      update()

      expect(await review()).toBeInTheDocument()
      expect(republish).not.toHaveBeenCalled()
      expect(screen.queryByText('Sent')).not.toBeInTheDocument()
    })

    it('asks the host the playlist is bound to, shows sent, and opens the review when a newer copy lands', async () => {
      await openReady()
      definitionsOverTime([['2026-08-30T20:00:00Z'], ['2026-08-30T20:00:00Z'], ['2026-08-30T20:00:00Z', '2026-08-30T21:05:00Z']])
      previewAfterLanding()
      const republish = vi.fn<(instanceId: string, requestId?: string) => Promise<unknown>>(() => Promise.resolve(republishBody()))
      stubs.republishFPPPlaylistDefinitions = republish
      vi.useFakeTimers({ shouldAdvanceTime: true })

      update()

      await waitFor(() => expect(republish).toHaveBeenNthCalledWith(1, 'fpp-main'))
      expect(await screen.findByText('Sent')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(3_000)
      await vi.advanceTimersByTimeAsync(3_000)
      expect(await review()).toBeInTheDocument()
      expect(screen.queryByText('Sent')).not.toBeInTheDocument()
      expect(screen.getByText("FPP's playlist changed", { selector: '.sm-status' })).toBeInTheDocument()
    })

    it('reads unconfirmed, saying the host gave no usable answer, when the request is refused because the plugin gave no usable result', async () => {
      await openReady()
      definitionsOverTime([[]])
      stubs.republishFPPPlaylistDefinitions = () => Promise.reject(new ApiError('the host timed out', 502))

      update()

      expect(await screen.findByText('Unconfirmed')).toBeInTheDocument()
      expect(screen.getByText(/The FPP host did not answer/)).toBeInTheDocument()
      expect(screen.queryByText('Sent')).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Update from FPP' })).not.toBeDisabled()
    })

    it('reads unconfirmed after 30 seconds when no newer copy arrives', async () => {
      await openReady()
      definitionsOverTime([['2026-08-30T20:00:00Z']])
      stubs.republishFPPPlaylistDefinitions = () => Promise.resolve(republishBody())
      vi.useFakeTimers({ shouldAdvanceTime: true })

      update()
      expect(await screen.findByText('Sent')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(29_000)
      expect(screen.getByText('Sent')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(4_000)

      expect(await screen.findByText('Unconfirmed')).toBeInTheDocument()
      expect(screen.getByText(/in 30 seconds/)).toBeInTheDocument()
    })

    it('resends the same request id while polling', async () => {
      await openReady()
      definitionsOverTime([['2026-08-30T20:00:00Z'], ['2026-08-30T20:00:00Z'], ['2026-08-30T20:00:00Z', '2026-08-30T21:05:00Z']])
      previewAfterLanding()
      const republish = vi.fn<(instanceId: string, requestId?: string) => Promise<unknown>>(() => Promise.resolve(republishBody()))
      stubs.republishFPPPlaylistDefinitions = republish
      vi.useFakeTimers({ shouldAdvanceTime: true })

      update()
      expect(await screen.findByText('Sent')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(3_000)

      expect(republish).toHaveBeenNthCalledWith(2, 'fpp-main', 'req-1')
      expect(await review()).toBeInTheDocument()
    })

    it("says FPP's playlist is unchanged, with the time of its copy, when the sweep ends with no newer copy", async () => {
      await openReady()
      definitionsOverTime([['2026-08-30T20:00:00Z']])
      let calls = 0
      stubs.republishFPPPlaylistDefinitions = () => Promise.resolve(republishBody({ applied: calls++ === 0, sweepPending: calls === 1 }))
      vi.useFakeTimers({ shouldAdvanceTime: true })

      update()
      expect(await screen.findByText('Sent')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(3_000)

      expect(await screen.findByText('Unchanged')).toBeInTheDocument()
      expect(screen.getByText(/playlist is unchanged since/)).toBeInTheDocument()
      expect(screen.queryByText('Unconfirmed')).not.toBeInTheDocument()
      expect(screen.queryByRole('region', { name: 'Changes in FPP\'s playlist' })).not.toBeInTheDocument()
    })

    it('dates "unchanged since" from the copy held before the resend, not from the resend itself', async () => {
      await openReady()
      definitionsOverTime([['2026-08-30T12:00:00Z'], ['2026-08-30T23:30:00Z']])
      stubs.republishFPPPlaylistDefinitions = () => Promise.resolve(republishBody())
      vi.useFakeTimers({ shouldAdvanceTime: true })

      update()
      expect(await screen.findByText('Sent')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(3_000)

      const line = await screen.findByText(/playlist is unchanged since/)
      expect(line).toHaveTextContent(formatClock('2026-08-30T12:00:00Z')!)
      expect(line).not.toHaveTextContent(formatClock('2026-08-30T23:30:00Z')!)
    })

    it('says some playlists were not resent, and that restarting the plugin clears it, when the sweep ends with refused playlists', async () => {
      await openReady()
      definitionsOverTime([['2026-08-30T20:00:00Z']])
      let calls = 0
      stubs.republishFPPPlaylistDefinitions = () => Promise.resolve(republishBody({ definitionsRefusedTerminally: 2, sweepPending: calls++ === 0 }))
      vi.useFakeTimers({ shouldAdvanceTime: true })

      update()
      expect(await screen.findByText('Sent')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(3_000)

      expect(await screen.findByText(/did not resend some playlists/)).toBeInTheDocument()
      expect(screen.getByText(/Restart its ShowMesh plugin/)).toBeInTheDocument()
    })

    it('stops polling when the tab unmounts mid-wait', async () => {
      await openReady()
      definitionsOverTime([['2026-08-30T20:00:00Z']])
      const republish = vi.fn<(instanceId: string, requestId?: string) => Promise<unknown>>(() => Promise.resolve(republishBody()))
      stubs.republishFPPPlaylistDefinitions = republish
      vi.useFakeTimers({ shouldAdvanceTime: true })

      update()
      expect(await screen.findByText('Sent')).toBeInTheDocument()
      cleanup()
      await vi.advanceTimersByTimeAsync(10_000)

      expect(republish).toHaveBeenCalledTimes(1)
    })

    it('names the missing fpp:command scope only when a resend is actually needed', async () => {
      await openReady({ scopes: ['config:write'] })
      const republish = vi.fn(() => Promise.resolve(republishBody()))
      stubs.republishFPPPlaylistDefinitions = republish
      expect(screen.getByRole('button', { name: 'Update from FPP' })).not.toBeDisabled()

      update()

      expect(await screen.findByText('Unconfirmed')).toBeInTheDocument()
      expect(screen.getByText(/fpp:command/)).toBeInTheDocument()
      expect(republish).not.toHaveBeenCalled()
    })

    it('says the bound host is not connected when a resend is needed and the host is absent', async () => {
      await openReady({ fpp: [] })
      update()
      expect(await screen.findByText('Unconfirmed')).toBeInTheDocument()
      expect(screen.getByText(/not connected to the coordinator/)).toBeInTheDocument()
    })
  })

  describe('New playlist draft, the gate case', () => {
    function withEmptyPlaylists(kind: string, cues: ConfigObjectSummary[]) {
      if (kind === 'show.playlist') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [] })
      return withCues(kind, cues)
    }

    function setupDraft(scopes: string[] = ['config:write'], model: Partial<Model> = {}) {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) => withEmptyPlaylists(kind, [cueSummary(), cueSummary2()])
      stubs.listAssets = assetsEmpty
      return renderWorkspace({ session: signedIn(scopes), ...model })
    }

    it('renders nothing below the type gate until it is answered, and the footer says Type required', async () => {
      setupDraft()
      await waitFor(() => expect(screen.getByText('No playlists yet.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'New playlist' }))
      expect(screen.getByRole('heading', { name: 'New playlist' })).toBeInTheDocument()
      expect(screen.queryByLabelText('Name')).not.toBeInTheDocument()
      expect(screen.getByText('Type required')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Create playlist' })).toBeDisabled()
    })

    it('renders nothing below the runner gate until it is answered, once Show playlist is picked, and the footer says Runner required', async () => {
      setupDraft()
      await waitFor(() => expect(screen.getByText('No playlists yet.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'New playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'Show playlist' }))
      expect(screen.queryByLabelText('Name')).not.toBeInTheDocument()
      expect(screen.getByText('Runner required')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Create playlist' })).toBeDisabled()
    })

    it('picking showmesh-audio swaps the mismatch field for repeat', async () => {
      setupDraft()
      await waitFor(() => expect(screen.getByText('No playlists yet.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'New playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'Show playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'ShowMesh audio' }))
      expect(screen.getByLabelText('Name')).toBeInTheDocument()
      expect(screen.getByRole('group', { name: 'Repeat' })).toBeInTheDocument()
      expect(screen.queryByRole('group', { name: /If the FPP playlist does not match/ })).not.toBeInTheDocument()
      expect(screen.getByRole('heading', { name: 'First entry' })).toBeInTheDocument()
    })

    it('creates an FPP playlist with no entries and no bound-cue control', async () => {
      stubs.listFPPPlaylistDefinitions = () =>
        Promise.resolve({
          serverTime: '2026-08-30T21:00:00Z',
          definitions: [{ instanceUuid: 'uuid-1', playlistName: 'WinterRidge_Main', playlistHash: 'a'.repeat(64), capturedAt: '2026-08-30T18:00:00Z', receivedAt: '2026-08-30T18:00:00Z' }],
        })
      stubs.getShowPlaylist = () => Promise.reject(new ApiError('Not found.', 404))
      const putSpy = vi.fn((_id: string, payload: ConfigShowPlaylist) => Promise.resolve(playlistResponse(payload, 'winter-main')))
      stubs.putShowPlaylist = putSpy
      setupDraft(['config:write'], { fpp: [makeFPPInstance('barn-player', { instanceUuid: 'uuid-1' })] })
      await waitFor(() => expect(screen.getByText('No playlists yet.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'New playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'Show playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'FPP' }))
      fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Winter Main' } })
      expect(screen.queryByText('Bound cue')).not.toBeInTheDocument()
      expect(screen.queryByRole('combobox', { name: /Bound cue/ })).not.toBeInTheDocument()
      fireEvent.change(await screen.findByRole('combobox', { name: 'Instance' }), { target: { value: 'uuid-1' } })
      fireEvent.change(await screen.findByRole('combobox', { name: 'FPP playlist' }), { target: { value: 'a'.repeat(64) } })
      fireEvent.click(screen.getByRole('button', { name: 'Create playlist' }))
      await waitFor(() => expect(putSpy).toHaveBeenCalled())
      expect(putSpy.mock.calls[0]?.[1]).toMatchObject({ runner: 'fpp', entries: [] })
    })

    it('offers the copy received last, even when an older copy has a later capture time', async () => {
      const copy = (hash: string, capturedAt: string, receivedAt: string) => ({
        instanceUuid: 'uuid-1', playlistName: 'WinterRidge_Main', playlistHash: hash.repeat(64), capturedAt, receivedAt,
      })
      stubs.listFPPPlaylistDefinitions = () =>
        Promise.resolve({
          serverTime: '2026-08-30T21:00:00Z',
          definitions: [copy('a', '2026-08-30T20:00:00Z', '2026-08-30T18:00:00Z'), copy('b', '2026-08-30T17:00:00Z', '2026-08-30T19:00:00Z')],
        })
      setupDraft(['config:write'], { fpp: [makeFPPInstance('barn-player', { instanceUuid: 'uuid-1' })] })
      await waitFor(() => expect(screen.getByText('No playlists yet.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'New playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'Show playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'FPP' }))
      fireEvent.change(await screen.findByRole('combobox', { name: 'Instance' }), { target: { value: 'uuid-1' } })

      const picker = await screen.findByRole('combobox', { name: 'FPP playlist' })
      await waitFor(() => expect(within(picker).getAllByRole('option').map((o) => (o as HTMLOptionElement).value)).toContain('b'.repeat(64)))
      expect(within(picker).getAllByRole('option').map((o) => (o as HTMLOptionElement).value)).not.toContain('a'.repeat(64))
    })

    it('does not create with a taken id and offers to open the existing playlist', async () => {
      setupDraft()
      await waitFor(() => expect(screen.getByText('No playlists yet.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'New playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'Show playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'ShowMesh audio' }))
      fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'Background Music' } })
      fireEvent.change(screen.getByRole('combobox', { name: 'Cue' }), { target: { value: 'cue-1' } })
      stubs.getShowPlaylist = () => Promise.resolve(playlistResponse(audioPlaylist(), 'background-music'))
      const putSpy = vi.fn(() => Promise.resolve(playlistResponse(audioPlaylist())))
      stubs.putShowPlaylist = putSpy
      fireEvent.click(screen.getByRole('button', { name: 'Create playlist' }))
      await waitFor(() => expect(screen.getByText('Id taken')).toBeInTheDocument())
      expect(putSpy).not.toHaveBeenCalled()
    })

    it('keeps New playlist disabled with a stated reason without config:write', async () => {
      setupDraft([])
      await waitFor(() => expect(screen.getByText('No playlists yet.')).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'New playlist' })).toBeDisabled()
    })

    it('picking Media playlist reveals the media playlist creation form, id field and first item included', async () => {
      setupDraft()
      await waitFor(() => expect(screen.getByText('No playlists yet.')).toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: 'New playlist' }))
      fireEvent.click(screen.getByRole('button', { name: 'Media playlist' }))
      expect(screen.getByRole('heading', { name: 'New media playlist' })).toBeInTheDocument()
      expect(screen.getByLabelText('Id')).toBeInTheDocument()
      expect(screen.getByRole('combobox', { name: /Audio asset for item 1/ })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Create media playlist' })).toBeDisabled()
    })
  })

  describe('the combined table', () => {
    it('warns on an FPP playlist with no cues bound and not on one with a cue bound', async () => {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) => {
        if (kind === 'show.playlist')
          return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary(), summary({ id: 'p2', label: 'Bound Show' })] })
        return withCues(kind, [])
      }
      stubs.listAssets = assetsEmpty
      stubs.getShowPlaylist = (id: string) =>
        Promise.resolve(playlistResponse(id === 'p1' ? fppPlaylist({ entries: [] }) : fppPlaylist({ name: 'Bound Show' }), id))
      renderWorkspace({ session: signedIn(['config:write']) })
      const empty = await screen.findByRole('row', { name: 'Edit Main Show' })
      expect(within(empty).getByText('Runs no cues until songs are bound.')).toBeInTheDocument()
      const bound = await screen.findByRole('row', { name: 'Edit Bound Show' })
      expect(within(bound).queryByText(/Runs no cues/)).not.toBeInTheDocument()
    })

    it('reads Show playlist / Media playlist in the Type column, and Runner faint "Not applicable" on the media row', async () => {
      stubs.getShow = showHead
      stubs.listConfigObjects = (kind: string) => {
        if (kind === 'show.playlist') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [summary()] })
        if (kind === 'media.playlist') return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [{ id: 'mp1', label: 'Resting bed', show: 'winter-ridge-2026', currentRevision: 1, updatedAt: '2026-08-30T18:22:00Z' }] })
        return withCues(kind, [])
      }
      stubs.listAssets = assetsEmpty
      stubs.getShowPlaylist = (id: string) => Promise.resolve(playlistResponse(fppPlaylist(), id))
      stubs.getMediaPlaylist = (id: string) =>
        Promise.resolve({
          serverTime: '2026-08-30T21:00:00Z', kind: 'media.playlist' as const, id, revision: 1,
          payload: {
            label: 'Resting bed', show: 'winter-ridge-2026',
            items: [{ kind: 'asset' as const, show: 'winter-ridge-2026', sequence: 'winter-loop', target: 'node-1' }],
            repeat: 'none' as const, resume: 'resume' as const, itemTransition: 'sequential' as const, maxGainDb: -6,
          },
          updatedAt: '2026-08-30T18:22:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api' as const,
        })

      renderWorkspace({ session: signedIn(['config:write']) })
      const showRow = await screen.findByRole('row', { name: 'Edit Main Show' })
      expect(within(showRow).getByText('Show playlist')).toBeInTheDocument()
      expect(within(showRow).getByText('FPP runner')).toBeInTheDocument()

      const mediaRow = await screen.findByRole('row', { name: 'Edit Resting bed' })
      expect(within(mediaRow).getByText('Media playlist')).toBeInTheDocument()
      expect(within(mediaRow).getByText('Not applicable')).toBeInTheDocument()
    })
  })
})

describe('Shows · Playlists tab · moving to FPP’s newest playlist', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  const movedPayload = fppPlaylist({
    fpp: { instanceUuid: 'uuid-1', playlistName: 'WinterRidge_Main', playlistHash: 'b'.repeat(64) },
    entries: [{ id: 'e1', cue: 'cue-1', fpp: { section: 'mainPlaylist', position: 1, expectedSequenceFilename: 'wizards-in-winter.fseq' } }],
  })

  function preview(overrides: Record<string, unknown> = {}) {
    return {
      serverTime: '2026-08-30T21:00:00Z',
      playlistId: 'p1',
      revision: 1,
      newerAvailable: true,
      canConfirm: true,
      summary: 'FPP’s playlist changed. Review the changes to keep your cues on the right sequences.',
      current: { hash: 'a'.repeat(64), receivedAt: '2026-08-30T19:00:00Z', entryCount: 1 },
      newest: { hash: 'b'.repeat(64), receivedAt: '2026-08-30T20:20:00Z', entryCount: 2 },
      entries: [
        {
          entryId: 'e1',
          cue: 'cue-1',
          filename: 'wizards-in-winter.fseq',
          outcome: 'moved',
          matchedBy: 'filename',
          from: { section: 'mainPlaylist', position: 0 },
          to: { section: 'mainPlaylist', position: 1 },
          duplicateFilename: false,
          previousSequence: '',
          newSequence: '',
          needsCheck: false,
          summary: 'Moved from position 0 to position 1.',
        },
        {
          entryId: 'e2',
          cue: 'cue-2',
          filename: '',
          outcome: 'dropped',
          matchedBy: 'position',
          from: { section: 'mainPlaylist', position: 7 },
          to: null,
          duplicateFilename: false,
          previousSequence: '',
          newSequence: '',
          needsCheck: false,
          summary: 'FPP’s playlist has no entry at position 7 any more. This cue will be removed from this playlist.',
        },
      ],
      newEntries: [
        { section: 'mainPlaylist', position: 0, name: 'new-opener.fseq', duplicateFilename: false, summary: 'New at position 0 in FPP’s playlist. It has no cue yet; give it one after you confirm.' },
      ],
      proposed: movedPayload,
      ...overrides,
    }
  }

  async function openEditor(scopes = ['config:write'], answer: unknown = preview()) {
    stubs.getShow = showHead
    stubs.listConfigObjects = (kind: string) => withPlaylistList(kind, [cueSummary(), cueSummary2()])
    stubs.listAssets = assetsEmpty
    stubs.getShowPlaylist = (id: string) => Promise.resolve(playlistResponse(fppPlaylist(), id))
    stubs.getFPPPlaylistDefinitionEntries = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        instanceUuid: 'uuid-1',
        playlistHash: 'a'.repeat(64),
        entries: [{ section: 'mainPlaylist', position: 0, type: 'sequence', sequenceName: 'wizards-in-winter.fseq', mediaName: '' }],
      })
    stubs.listFPPPlaylistDefinitions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', definitions: [] })
    const previewRead = vi.fn(() => Promise.resolve(answer))
    stubs.getShowPlaylistDefinitionMovePreview = previewRead
    renderWorkspace({ session: signedIn(scopes) })
    await openPlaylistRow('Main Show')
    await screen.findByText('wizards-in-winter.fseq')
    return previewRead
  }

  it('says FPP\'s playlist changed only when the coordinator reports a newer copy, and always offers Update from FPP', async () => {
    await openEditor()
    expect(await screen.findByText("FPP's playlist changed", { selector: '.sm-status' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Update from FPP' })).toBeInTheDocument()
    expect(screen.queryByText('Hash changed')).not.toBeInTheDocument()
    cleanup()

    const previewRead = await openEditor(['config:write'], preview({ newerAvailable: false, canConfirm: false, newest: null, entries: [], newEntries: [], proposed: null }))
    await screen.findByRole('button', { name: 'Save playlist' })
    await waitFor(() => expect(previewRead).toHaveBeenCalled())
    await act(() => previewRead.mock.results[0]!.value)
    expect(screen.queryByText("FPP's playlist changed", { selector: '.sm-status' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Update from FPP' })).toBeInTheDocument()
  })

  it('shows every saved cue and the new entries without writing anything', async () => {
    const put = vi.fn(() => Promise.resolve(null))
    stubs.putShowPlaylist = put
    await openEditor()
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    const review = await screen.findByRole('region', { name: 'Changes in FPP\'s playlist' })
    expect(within(review).getByText('Moved from position 0 to position 1.')).toBeInTheDocument()
    expect(within(review).getByText('Moved')).toBeInTheDocument()
    expect(within(review).getByText('Removed')).toBeInTheDocument()
    expect(within(review).getByText('No sequence name saved')).toBeInTheDocument()
    expect(within(review).getByText('new-opener.fseq')).toBeInTheDocument()
    expect(within(review).getByText('No cue')).toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()
  })

  it('confirm sends the proposed payload with the previewed revision, then shows the saved playlist', async () => {
    const put = vi.fn<(id: string, payload: unknown, revision?: number) => Promise<unknown>>((id, payload) => Promise.resolve(playlistResponse(payload as ConfigShowPlaylist, id, 2)))
    stubs.putShowPlaylist = put
    await openEditor(['config:write'], preview({ revision: 1 }))
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    stubs.getFPPPlaylistDefinitionEntries = (_uuid: string, hash: string) =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        instanceUuid: 'uuid-1',
        playlistHash: hash,
        entries: [
          { section: 'mainPlaylist', position: 0, type: 'sequence', sequenceName: 'new-opener.fseq', mediaName: '' },
          { section: 'mainPlaylist', position: 1, type: 'sequence', sequenceName: 'wizards-in-winter.fseq', mediaName: '' },
        ],
      } as never)
    fireEvent.click(await screen.findByRole('button', { name: 'Move to FPP’s newest playlist' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith('p1', movedPayload, 1))
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Changes in FPP\'s playlist' })).not.toBeInTheDocument())
    expect(await screen.findByText('new-opener.fseq')).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Bound cue for mainPlaylist · 0' })).toHaveValue('')
    expect(screen.getByRole('combobox', { name: 'Bound cue for mainPlaylist · 1' })).toHaveValue('cue-1')
  })

  it('cancel closes the review and writes nothing', async () => {
    const put = vi.fn(() => Promise.resolve(null))
    stubs.putShowPlaylist = put
    await openEditor()
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    await screen.findByRole('region', { name: 'Changes in FPP\'s playlist' })
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('region', { name: 'Changes in FPP\'s playlist' })).not.toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()
  })

  it('reports a playlist that changed after the review as not saved, and offers only a new review', async () => {
    stubs.putShowPlaylist = () =>
      Promise.reject(new ApiError('If-Match "1" is no longer current', 409, PROBLEM_TYPE.configRevisionPreconditionFailed))
    await openEditor()
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Move to FPP’s newest playlist' }))
    expect(await screen.findByText(/changed during the review/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Move to FPP’s newest playlist' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Review again' })).toBeInTheDocument()
  })

  it('shows a refusal that is not a stale write as the coordinator worded it, and keeps the confirm', async () => {
    stubs.putShowPlaylist = () => Promise.reject(new ApiError('A cue this playlist uses no longer exists.', 400, 'x'))
    await openEditor()
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Move to FPP’s newest playlist' }))
    expect(await screen.findByText('A cue this playlist uses no longer exists.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Move to FPP’s newest playlist' })).toBeInTheDocument()
  })

  it('shows a position match that may now sit on another sequence as Check, not Kept', async () => {
    const flagged = preview()
    ;(flagged.entries as Array<Record<string, unknown>>)[0] = {
      entryId: 'e1',
      cue: 'cue-1',
      filename: '',
      outcome: 'kept',
      matchedBy: 'position',
      from: { section: 'mainPlaylist', position: 0 },
      to: { section: 'mainPlaylist', position: 0 },
      duplicateFilename: false,
      previousSequence: 'wizards-in-winter.fseq',
      newSequence: 'new-opener.fseq',
      needsCheck: true,
      summary: 'No sequence name was saved for this cue, so it stays at position 0, which held wizards-in-winter.fseq and now holds new-opener.fseq. If that is wrong, cancel and assign this cue again after moving.',
    }
    await openEditor(['config:write'], flagged)
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    const review = await screen.findByRole('region', { name: 'Changes in FPP\'s playlist' })
    expect(within(review).getByText('Check')).toBeInTheDocument()
    expect(within(review).queryByText('Kept')).not.toBeInTheDocument()
    expect(within(review).getByText(/held wizards-in-winter.fseq and now holds new-opener.fseq/)).toBeInTheDocument()
  })

  it('shows an entry that follows the sequence its position held as moved, with that sequence, not as Check', async () => {
    const followed = preview()
    ;(followed.entries as Array<Record<string, unknown>>)[0] = {
      entryId: 'e1',
      cue: 'cue-1',
      filename: '',
      outcome: 'moved',
      matchedBy: 'previousSequence',
      from: { section: 'mainPlaylist', position: 0 },
      to: { section: 'mainPlaylist', position: 1 },
      duplicateFilename: false,
      previousSequence: 'wizards-in-winter.fseq',
      newSequence: 'wizards-in-winter.fseq',
      needsCheck: false,
      summary: 'No sequence name was saved for this cue, so it follows the sequence its position held, wizards-in-winter.fseq. Moved from position 0 to position 1.',
    }
    await openEditor(['config:write'], followed)
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    const review = await screen.findByRole('region', { name: 'Changes in FPP\'s playlist' })
    expect(within(review).getByText('Moved')).toBeInTheDocument()
    expect(within(review).queryByText('Check')).not.toBeInTheDocument()
    expect(within(review).getByText('wizards-in-winter.fseq')).toBeInTheDocument()
    expect(within(review).getByText(/it follows the sequence its position held, wizards-in-winter.fseq/)).toBeInTheDocument()
  })

  it('labels a refusal to preview as such, not as a failed read', async () => {
    stubs.getFPPPlaylistDefinitionEntries = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', instanceUuid: 'uuid-1', playlistHash: 'a'.repeat(64), entries: [] })
    await openEditor()
    cleanup()
    stubs.getShowPlaylistDefinitionMovePreview = () => Promise.reject(new ApiError('ShowMesh holds no copy of this FPP playlist.', 409, 'conflict'))
    renderWorkspace({ session: signedIn(['config:write']) })
    await openPlaylistRow('Main Show')
    expect(await screen.findByText('Cannot review')).toBeInTheDocument()
    expect(screen.getByText('ShowMesh holds no copy of this FPP playlist.')).toBeInTheDocument()
  })

  it('does not offer the confirm when every saved cue would be removed', async () => {
    await openEditor(['config:write'], preview({ canConfirm: false, proposed: null, summary: 'None of this playlist’s sequences are in FPP’s playlist any more, so no cue can be kept. Add them back in FPP, or make a new playlist.' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    const review = await screen.findByRole('region', { name: 'Changes in FPP\'s playlist' })
    expect(within(review).getByText(/no cue can be kept/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Move to FPP’s newest playlist' })).toBeDisabled()
  })

  it('is not usable while the editor has unsaved cue changes, and says why', async () => {
    await openEditor()
    const review = await screen.findByRole('button', { name: 'Update from FPP' })
    expect(review).not.toBeDisabled()
    fireEvent.change(screen.getByRole('combobox', { name: 'Bound cue for mainPlaylist · 0' }), { target: { value: '' } })
    expect(screen.getByRole('button', { name: 'Update from FPP' })).toBeDisabled()
    expect(screen.getByText(/Save or discard your cue changes/)).toBeInTheDocument()
  })

  it('blocks the confirm too when cue edits are made while the review is open, and says why', async () => {
    await openEditor()
    fireEvent.click(await screen.findByRole('button', { name: 'Update from FPP' }))
    const confirm = await screen.findByRole('button', { name: 'Move to FPP’s newest playlist' })
    expect(confirm).not.toBeDisabled()
    fireEvent.change(screen.getByRole('combobox', { name: 'Bound cue for mainPlaylist · 0' }), { target: { value: '' } })
    expect(screen.getByRole('button', { name: 'Move to FPP’s newest playlist' })).toBeDisabled()
    expect(screen.getAllByText(/Save or discard your cue changes/).length).toBeGreaterThan(0)
  })

  it('is disabled with the missing scope named when the principal cannot write config', async () => {
    await openEditor([])
    const review = await screen.findByRole('button', { name: 'Update from FPP' })
    expect(review).toBeDisabled()
    expect(review).toHaveAttribute('title', expect.stringContaining('config:write'))
    expect(screen.getAllByText(/config:write/).length).toBeGreaterThan(0)
  })
})
