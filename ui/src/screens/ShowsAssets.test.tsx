import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type Asset, type Model, type NodeAssetManifest, type SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'

const stubs = vi.hoisted(() => ({
  listAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listConfigObjects: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShow: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  uploadAsset: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAssetContent: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  resyncNodeAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteAsset: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAssetManifest: (() => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', nodes: [] })) as (...args: never[]) => Promise<unknown>,
}))

const initialStubs = { ...stubs }
afterEach(() => {
  Object.assign(stubs, initialStubs)
})

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    listAssets: (...args: never[]) => stubs.listAssets(...args),
    listConfigObjects: (...args: never[]) => stubs.listConfigObjects(...args),
    getShow: (...args: never[]) => stubs.getShow(...args),
    uploadAsset: (...args: never[]) => stubs.uploadAsset(...args),
    getAssetContent: (...args: never[]) => stubs.getAssetContent(...args),
    resyncNodeAssets: (...args: never[]) => stubs.resyncNodeAssets(...args),
    deleteAsset: (...args: never[]) => stubs.deleteAsset(...args),
    getAssetManifest: (...args: never[]) => stubs.getAssetManifest(...args),
  }
})

const { ShowsWorkspace, ShowsTabPlaceholder } = await import('./ShowsWorkspace')
const { ShowsAssets } = await import('./ShowsAssets')
const { AssetsSurface } = await import('./AssetsSurface')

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

function asset(overrides: Partial<Asset> = {}): Asset {
  return {
    id: 'asset-1',
    show: 'winter-ridge-2026',
    sequence: 'carol-of-the-bells',
    targetKind: 'node',
    target: 'media-front',
    mediaType: 'fseq',
    contentHash: 'sha256:' + '9c41'.padEnd(64, 'a') + 'f',
    runtimeFilename: 'carol-of-the-bells.fseq',
    sizeBytes: 41200000,
    createdAt: '2026-08-24T09:18:00Z',
    createdByPrincipalId: 'p1',
    createdByPrincipalName: 'erbartos',
    supersededAt: null,
    current: true,
    ...overrides,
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

function assetsResponse(assets: Asset[]) {
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', assets })
}

function manifestResponse(nodes: NodeAssetManifest[]) {
  return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', nodes })
}

async function sha256HexFor(text: string): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text))
  const hex = Array.from(new Uint8Array(digest))
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('')
  return `sha256:${hex}`
}

function renderWorkspace(model: Partial<Model> = {}, path = '/shows/winter-ridge-2026/assets') {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/shows/:id" element={<ShowsWorkspace />}>
            <Route path="assets" element={<ShowsAssets />} />
            <Route path="playlists" element={<ShowsTabPlaceholder tab="Playlists" />} />
          </Route>
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

describe('Shows · Assets tab', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function setup(scopes: string[], assets: Asset[], nodes: NodeAssetManifest[] = []) {
    stubs.getShow = showHead
    // The workspace shell reads every config kind for its tab counts. Leaving
    // this unstubbed let a real network call decide when the screen painted.
    stubs.listConfigObjects = (kind: string) =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [] })
    stubs.listAssets = () => assetsResponse(assets)
    stubs.getAssetManifest = () => manifestResponse(nodes)
    return renderWorkspace({ session: signedIn(scopes) })
  }

  it('renders the section heading and one row per current file', async () => {
    setup(['asset:write'], [asset()])
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Assets in this show' })).toBeInTheDocument())
    const region = await screen.findByRole('region', { name: "This show's current assets, one row per file, scrollable" })
    await waitFor(() => expect(within(region).getByText('carol-of-the-bells')).toBeInTheDocument())
    expect(within(region).getByText(/media-front/)).toBeInTheDocument()
  })

  it('a settled-empty show is distinguishable from loading and from a read failure', async () => {
    setup(['asset:write'], [])
    const region = await screen.findByRole('region', { name: "This show's current assets, one row per file, scrollable" })
    await waitFor(() => expect(within(region).getByText('None')).toBeInTheDocument())
    expect(within(region).getByText('No matching assets.')).toBeInTheDocument()
  })

  it('a read failure is reported distinctly, with a retry', async () => {
    stubs.getShow = showHead
    stubs.listAssets = () => Promise.reject(new ApiError('Coordinator unreachable.', 503, 'unavailable'))
    renderWorkspace({ session: signedIn(['asset:write']) })
    expect(await screen.findByText('Coordinator unreachable.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })

  it('selecting a current row shows its identity and marks a superseded sibling distinctly in history', async () => {
    const current = asset({ id: 'a-current', contentHash: 'sha256:' + '55'.repeat(32), createdAt: '2026-08-26T14:02:00Z' })
    const superseded = asset({ id: 'a-old', contentHash: 'sha256:' + 'aa'.repeat(32), current: false, supersededAt: '2026-08-26T14:02:00Z', createdAt: '2026-08-24T09:18:00Z' })
    setup(['asset:write'], [current, superseded])
    fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
    await waitFor(() => expect(screen.getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument())
    expect(screen.getByText('Current')).toBeInTheDocument()
    expect(screen.getByText('Superseded')).toBeInTheDocument()
  })

  it('opens the asset detail as a dialog portaled into document.body and clears the selection on Escape', async () => {
    setup(['asset:write'], [asset()])
    fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog.parentElement).toBe(document.body)
    expect(within(dialog).getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument()

    fireEvent.keyDown(dialog, { key: 'Escape' })
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('Re-sync to node calls the resync route for a node-targeted asset and states acceptance', async () => {
    setup(['asset:write'], [asset()])
    fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
    let calledWith: string | null = null
    stubs.resyncNodeAssets = (nodeId: string) => {
      calledWith = nodeId
      return Promise.resolve({ node: nodeId, acceptedAt: '2026-08-30T21:09:00Z' })
    }
    fireEvent.click(await screen.findByRole('button', { name: 'Re-sync to node' }))
    await waitFor(() => expect(screen.getByText(/Re-sync accepted/)).toBeInTheDocument())
    expect(calledWith).toBe('media-front')
  })

  it('Re-sync to node is disabled for a show-wide asset, which has no single node to resync', async () => {
    setup(['asset:write'], [asset({ targetKind: 'show', target: '' })])
    fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for Show-wide' }))
    const button = await screen.findByRole('button', { name: 'Re-sync to node' })
    expect(button).toBeDisabled()
  })

  it('the upload control is disabled without asset:write and is actually inert', async () => {
    setup([], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    const submit = (await screen.findAllByRole('button', { name: 'Upload' }))[1] as HTMLElement
    expect(submit).toBeDisabled()
    const uploadSpy = vi.fn(() => new Promise(() => {}))
    stubs.uploadAsset = uploadSpy
    fireEvent.click(submit)
    expect(uploadSpy).not.toHaveBeenCalled()
  })

  it('a node target is required with no default when targeting one node', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    const file = new File(['bytes'], 'rooftop-finale.fseq')
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), { target: { files: [file] } })
    fireEvent.click(screen.getByRole('button', { name: 'One node' }))
    const submit = screen.getAllByRole('button', { name: 'Upload' })[1] as HTMLElement
    expect(submit).toBeDisabled()
    expect(submit).toHaveAttribute('title', expect.stringMatching(/target/i))
  })

  it('picking an .fseq file infers mediaType fseq and submits it', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), {
      target: { files: [new File(['bytes'], 'rooftop-finale.fseq')] },
    })
    expect(await screen.findByLabelText('Media type')).toHaveValue('fseq')

    const uploadSpy = vi.fn((file: File, fields: Record<string, unknown>) => {
      void file
      void fields
      return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: asset({ sequence: 'rooftop-finale', targetKind: 'show', target: '' }), rolledBack: false })
    })
    stubs.uploadAsset = uploadSpy
    fireEvent.click(screen.getAllByRole('button', { name: 'Upload' })[1] as HTMLElement)
    await waitFor(() => expect(uploadSpy).toHaveBeenCalled())
    expect(uploadSpy.mock.calls[0]![1]).toMatchObject({ mediaType: 'fseq' })
  })

  it('picking an audio file infers mediaType audio and submits it', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), {
      target: { files: [new File(['bytes'], 'preshow-bed.mp3')] },
    })
    expect(await screen.findByLabelText('Media type')).toHaveValue('audio')

    const uploadSpy = vi.fn((file: File, fields: Record<string, unknown>) => {
      void file
      void fields
      return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: asset({ sequence: 'rooftop-finale', mediaType: 'audio', targetKind: 'show', target: '' }), rolledBack: false })
    })
    stubs.uploadAsset = uploadSpy
    fireEvent.click(screen.getAllByRole('button', { name: 'Upload' })[1] as HTMLElement)
    await waitFor(() => expect(uploadSpy).toHaveBeenCalled())
    expect(uploadSpy.mock.calls[0]![1]).toMatchObject({ mediaType: 'audio' })
  })

  it('picking a .flac file infers mediaType audio, matching what the coordinator decodes', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), {
      target: { files: [new File(['bytes'], 'preshow-bed.flac')] },
    })
    expect(await screen.findByLabelText('Media type')).toHaveValue('audio')
  })

  it('picking a media file infers mediaType media and submits it', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), {
      target: { files: [new File(['bytes'], 'logo.png')] },
    })
    expect(await screen.findByLabelText('Media type')).toHaveValue('media')

    const uploadSpy = vi.fn((file: File, fields: Record<string, unknown>) => {
      void file
      void fields
      return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: asset({ sequence: 'rooftop-finale', mediaType: 'media', targetKind: 'show', target: '' }), rolledBack: false })
    })
    stubs.uploadAsset = uploadSpy
    fireEvent.click(screen.getAllByRole('button', { name: 'Upload' })[1] as HTMLElement)
    await waitFor(() => expect(uploadSpy).toHaveBeenCalled())
    expect(uploadSpy.mock.calls[0]![1]).toMatchObject({ mediaType: 'media' })
  })

  it('an unrecognized extension is refused in the form, names what is accepted, and submits nothing', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), {
      target: { files: [new File(['bytes'], 'notes.txt')] },
    })
    expect(await screen.findByText(/is not an accepted file type/)).toBeInTheDocument()
    expect(screen.getByText(/FSEQ, WAV, MP3, FLAC, OGG, MP4, or PNG/)).toBeInTheDocument()

    const uploadSpy = vi.fn(() => new Promise(() => {}))
    stubs.uploadAsset = uploadSpy
    const submit = screen.getAllByRole('button', { name: 'Upload' })[1] as HTMLElement
    expect(submit).toBeDisabled()
    fireEvent.click(submit)
    expect(uploadSpy).not.toHaveBeenCalled()
  })

  it('the operator can override the inferred type as a deliberate act', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), {
      target: { files: [new File(['bytes'], 'rooftop-finale.fseq')] },
    })
    const mediaTypeSelect = await screen.findByLabelText('Media type')
    expect(mediaTypeSelect).toHaveValue('fseq')
    fireEvent.change(mediaTypeSelect, { target: { value: 'media' } })

    const uploadSpy = vi.fn((file: File, fields: Record<string, unknown>) => {
      void file
      void fields
      return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: asset({ sequence: 'rooftop-finale', mediaType: 'media', targetKind: 'show', target: '' }), rolledBack: false })
    })
    stubs.uploadAsset = uploadSpy
    fireEvent.click(screen.getAllByRole('button', { name: 'Upload' })[1] as HTMLElement)
    await waitFor(() => expect(uploadSpy).toHaveBeenCalled())
    expect(uploadSpy.mock.calls[0]![1]).toMatchObject({ mediaType: 'media' })
  })

  it('an upload reports rolledBack honestly rather than a plain success', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    const file = new File(['bytes'], 'rooftop-finale.fseq')
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), { target: { files: [file] } })

    const rolledBackAsset = asset({ id: 'a-rollback', sequence: 'rooftop-finale', targetKind: 'show', target: '' })
    stubs.uploadAsset = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: rolledBackAsset, rolledBack: true })

    const submit = screen.getAllByRole('button', { name: 'Upload' })[1] as HTMLElement
    fireEvent.click(submit)
    expect(await screen.findByText('Rolled back')).toBeInTheDocument()
    expect(
      screen.getByText(/current again/),
    ).toBeInTheDocument()
  })

  it('confirming Make current on a superseded row posts its fetched bytes and renders the rollback outcome', async () => {
    const current = asset({ id: 'a-current', contentHash: 'sha256:' + '55'.repeat(32), createdAt: '2026-08-26T14:02:00Z' })
    const superseded = asset({
      id: 'a-old',
      contentHash: 'sha256:' + 'aa'.repeat(32),
      current: false,
      supersededAt: '2026-08-26T14:02:00Z',
      createdAt: '2026-08-24T09:18:00Z',
    })
    setup(['asset:write'], [current, superseded])
    fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
    await waitFor(() => expect(screen.getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument())

    fireEvent.click(screen.getByRole('button', { name: 'Make current' }))
    fireEvent.change(screen.getByLabelText(`Type ${superseded.sequence} to confirm the rollback`), {
      target: { value: superseded.sequence },
    })

    const getContentSpy = vi.fn(() => Promise.resolve(new Blob(['old-bytes'])))
    stubs.getAssetContent = getContentSpy
    const restored = asset({ id: 'a-old', current: true, contentHash: superseded.contentHash })
    const uploadSpy = vi.fn((file: File, fields: Record<string, unknown>) => {
      void file
      void fields
      return Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: restored, rolledBack: true })
    })
    stubs.uploadAsset = uploadSpy

    fireEvent.click(screen.getByRole('button', { name: 'Confirm rollback' }))

    expect(await screen.findByText('Rolled back')).toBeInTheDocument()
    expect(getContentSpy).toHaveBeenCalledWith('a-old')
    expect(uploadSpy).toHaveBeenCalledTimes(1)
    const [file, fields] = uploadSpy.mock.calls[0]!
    expect(file).toBeInstanceOf(File)
    expect(file.name).toBe(superseded.runtimeFilename)
    expect(fields).toEqual({
      show: superseded.show,
      sequence: superseded.sequence,
      mediaType: superseded.mediaType,
      targetKind: superseded.targetKind,
      target: superseded.target,
    })
  })

  it('per-entry history annotations reflect hash equality across the group, not a persisted flag', async () => {
    const current = asset({ id: 'a-current', contentHash: 'sha256:' + '55'.repeat(32), createdAt: '2026-08-26T14:02:00Z', current: true, supersededAt: null })
    const mid = asset({
      id: 'a-mid',
      contentHash: 'sha256:' + 'bb'.repeat(32),
      current: false,
      createdAt: '2026-08-24T09:18:00Z',
      supersededAt: '2026-08-26T14:02:00Z',
    })
    const original = asset({
      id: 'a-orig',
      contentHash: current.contentHash,
      current: false,
      createdAt: '2026-08-11T20:41:00Z',
      supersededAt: '2026-08-24T09:18:00Z',
    })
    setup(['asset:write'], [current, mid, original])
    fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
    await waitFor(() => expect(screen.getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument())

    expect(screen.getByText(/Rolled back to bytes current before/)).toBeInTheDocument()
    expect(screen.getByText('Same bytes as current')).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Make current' })).toHaveLength(1)
  })

  it('a file matching a superseded identity warns before submit and relabels the control to Roll back', async () => {
    const matchHash = await sha256HexFor('rollback-bytes')
    const superseded = asset({
      id: 'a-old',
      current: false,
      targetKind: 'show',
      target: '',
      contentHash: matchHash,
      createdAt: '2026-08-11T20:41:00Z',
      supersededAt: '2026-08-24T09:18:00Z',
    })
    setup(['asset:write'], [superseded])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: superseded.sequence } })
    const file = new File(['rollback-bytes'], 'carol-of-the-bells.fseq')
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), { target: { files: [file] } })

    expect(await screen.findByText('This will be a rollback')).toBeInTheDocument()
    const submit = (await screen.findAllByRole('button', { name: 'Roll back' }))[0] as HTMLElement
    expect(submit).toBeInTheDocument()
  })

  it('a night-bed copy on a node with no own row names the source node and the bed, not just "expected"', async () => {
    const a = asset({ id: 'a-node01', target: 'showmesh-node-01' })
    setup(['asset:write'], [a], [
      {
        node: 'pi-audio-01',
        state: 'ready',
        reason: null,
        missing: [],
        gaps: [],
        extra: [],
        observedAt: '2026-08-30T20:55:00Z',
        verdicts: [
          {
            assetId: a.id,
            sequence: a.sequence,
            filename: a.runtimeFilename,
            contentHash: a.contentHash,
            sizeBytes: a.sizeBytes,
            state: 'held',
            source: { kind: 'bed_copy', registeredTarget: 'showmesh-node-01', referencedBy: ['halloween-2026'] },
          },
        ],
      },
    ])
    fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for showmesh-node-01' }))
    await waitFor(() => expect(screen.getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument())

    expect(await screen.findByText('pi-audio-01')).toBeInTheDocument()
    expect(screen.getByText('Copied from showmesh-node-01 because night bed halloween-2026 plays on this node.')).toBeInTheDocument()
    // The node this asset row was itself uploaded for still shows, Unknown, since this fixture gave it no manifest entry of its own.
    expect(screen.getAllByText('showmesh-node-01').length).toBeGreaterThan(0)
    expect(screen.getByText('Uploaded for this node.')).toBeInTheDocument()
  })

  function holdNextList(assets: Asset[]) {
    const held = { requested: false, release: () => {} }
    stubs.listAssets = () =>
      new Promise((resolve) => {
        held.requested = true
        held.release = () => resolve({ serverTime: '2026-08-30T21:01:00Z', assets })
      })
    return held
  }

  async function releaseList(held: ReturnType<typeof holdNextList>) {
    await waitFor(() => expect(held.requested).toBe(true))
    await act(async () => held.release())
  }

  it('the success message names the stored file and stays through the list reload', async () => {
    setup(['asset:write'], [])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: 'rooftop-finale' } })
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), {
      target: { files: [new File(['bytes'], 'rooftop-finale.fseq')] },
    })
    const stored = asset({ sequence: 'rooftop-finale', targetKind: 'show', target: '', runtimeFilename: 'rooftop-finale.fseq' })
    stubs.uploadAsset = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: stored, rolledBack: false })
    const reload = holdNextList([stored])
    fireEvent.click(screen.getAllByRole('button', { name: 'Upload' })[1] as HTMLElement)

    const check = () => {
      const dialog = screen.getByRole('dialog')
      const verdict = within(dialog).getByText('Uploaded').closest('.sm-verdict')
      expect(verdict).toHaveTextContent('rooftop-finale.fseq is stored.')
      expect(verdict).not.toHaveTextContent('winter-ridge-2026')
      expect(within(dialog).queryByText('Choose a show.')).not.toBeInTheDocument()
      expect(screen.queryByText('Loading show assets.')).not.toBeInTheDocument()
    }
    await screen.findByText('Uploaded')
    check()
    await releaseList(reload)
    check()
    expect(screen.getByRole('row', { name: 'View rooftop-finale for Show-wide' })).toBeInTheDocument()
  })

  it('the rollback message stays through the list reload', async () => {
    const current = asset({ id: 'a-current', contentHash: 'sha256:' + '55'.repeat(32) })
    const superseded = asset({ id: 'a-old', contentHash: 'sha256:' + 'aa'.repeat(32), current: false, supersededAt: '2026-08-26T14:02:00Z' })
    setup(['asset:write'], [current, superseded])
    fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Make current' }))
    fireEvent.change(screen.getByLabelText(`Type ${superseded.sequence} to confirm the rollback`), {
      target: { value: superseded.sequence },
    })
    // The store restores the existing row under its own id and supersedes the current one.
    const restored = { ...superseded, current: true, supersededAt: null }
    stubs.getAssetContent = () => Promise.resolve(new Blob(['old-bytes']))
    stubs.uploadAsset = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: restored, rolledBack: true })
    const reload = holdNextList([restored, { ...current, current: false, supersededAt: '2026-08-30T21:00:00Z' }])
    fireEvent.click(screen.getByRole('button', { name: 'Confirm rollback' }))

    expect(await screen.findByText('This version is current again.')).toBeInTheDocument()
    await releaseList(reload)
    expect(screen.getByText('This version is current again.')).toBeInTheDocument()
    expect(screen.getByText('Current')).toBeInTheDocument()
  })

  it('a rollback from the upload form keeps its message through the list reload', async () => {
    const superseded = asset({
      id: 'a-old',
      current: false,
      targetKind: 'show',
      target: '',
      contentHash: await sha256HexFor('rollback-bytes'),
      supersededAt: '2026-08-24T09:18:00Z',
    })
    const current = asset({ id: 'a-current', targetKind: 'show', target: '' })
    setup(['asset:write'], [current, superseded])
    fireEvent.click(await screen.findByRole('button', { name: 'Upload' }))
    fireEvent.change(await screen.findByLabelText('Logical sequence'), { target: { value: superseded.sequence } })
    fireEvent.change(screen.getByLabelText(/Choose a file/i, { selector: 'input' }), {
      target: { files: [new File(['rollback-bytes'], 'carol-of-the-bells.fseq')] },
    })
    expect(await screen.findByText('This will be a rollback')).toBeInTheDocument()

    const restored = { ...superseded, current: true, supersededAt: null }
    stubs.uploadAsset = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', asset: restored, rolledBack: true })
    const reload = holdNextList([restored, { ...current, current: false, supersededAt: '2026-08-30T21:00:00Z' }])
    fireEvent.click(screen.getByRole('button', { name: 'Roll back' }))

    const check = () => {
      const dialog = screen.getByRole('dialog')
      expect(within(dialog).getByText('Rolled back').closest('.sm-verdict')).toHaveTextContent(
        'carol-of-the-bells.fseq matched an older version, which is current again.',
      )
      expect(within(dialog).queryByText('This will be a rollback')).not.toBeInTheDocument()
      expect(within(dialog).getByRole('button', { name: 'Upload' })).toBeDisabled()
    }
    await screen.findByText('Rolled back')
    check()
    await releaseList(reload)
    check()
  })

  it('a change of show loads again and never shows the previous show assets', async () => {
    setup(['asset:write'], [asset()])
    cleanup()
    const view = (showId: string) => (
      <ModelContext.Provider value={{ ...initialModel(), session: signedIn(['asset:write']) }}>
        <AssetsSurface scope={{ kind: 'show', showId }} />
      </ModelContext.Provider>
    )
    const { rerender } = render(view('winter-ridge-2026'))
    await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' })

    const next = holdNextList([])
    rerender(view('hallowed-hollow-2026'))
    expect(screen.getByText('Loading show assets.')).toBeInTheDocument()
    expect(screen.queryByText('carol-of-the-bells')).not.toBeInTheDocument()
    await releaseList(next)
    expect(screen.getByText('No matching assets.')).toBeInTheDocument()
  })

  describe('deleting an asset', () => {
    it('is inert until the sequence is typed exactly, then deletes and closes the inspector', async () => {
      setup(['asset:write'], [asset()])
      fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
      await waitFor(() => expect(screen.getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument())
      const deleteButton = screen.getByRole('button', { name: 'Delete asset' })
      expect(deleteButton).toBeDisabled()

      const deleteSpy = vi.fn(() => Promise.resolve())
      stubs.deleteAsset = deleteSpy
      fireEvent.change(screen.getByLabelText('Type carol-of-the-bells to confirm'), { target: { value: 'carol-of-the-bells' } })
      expect(deleteButton).not.toBeDisabled()
      fireEvent.click(deleteButton)

      await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('asset-1'))
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    })

    it('does not list the deleted row when the following reload fails', async () => {
      setup(['asset:write'], [asset()])
      fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
      stubs.deleteAsset = () => Promise.resolve()
      stubs.listAssets = () => Promise.reject(new ApiError('Coordinator unreachable.', 503, 'unavailable'))
      fireEvent.change(await screen.findByLabelText('Type carol-of-the-bells to confirm'), { target: { value: 'carol-of-the-bells' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete asset' }))

      expect(await screen.findByText('List not updated')).toBeInTheDocument()
      expect(screen.queryByRole('row', { name: 'View carol-of-the-bells for media-front' })).not.toBeInTheDocument()
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })

    it('renders the coordinator’s refusal verbatim and keeps the asset listed when the delete is refused', async () => {
      setup(['asset:write'], [asset()])
      stubs.deleteAsset = () => Promise.reject(new ApiError('asset "carol-of-the-bells" is named by the active weather delay alert.', 409))
      fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
      await waitFor(() => expect(screen.getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type carol-of-the-bells to confirm'), { target: { value: 'carol-of-the-bells' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete asset' }))
      expect(await screen.findByText('asset "carol-of-the-bells" is named by the active weather delay alert.')).toBeInTheDocument()
      expect(screen.getByRole('row', { name: 'View carol-of-the-bells for media-front' })).toBeInTheDocument()
    })

    it('is disabled without asset:write, however it is typed', async () => {
      setup([], [asset()])
      fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
      await waitFor(() => expect(screen.getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type carol-of-the-bells to confirm'), { target: { value: 'carol-of-the-bells' } })
      expect(screen.getByRole('button', { name: 'Delete asset' })).toBeDisabled()
    })

    it('switching to a different asset clears the refusal and the typed confirm text', async () => {
      const first = asset()
      const second = asset({ id: 'asset-2', sequence: 'jingle-bell-rock', target: 'media-back' })
      setup(['asset:write'], [first, second])
      stubs.deleteAsset = () => Promise.reject(new ApiError('asset "carol-of-the-bells" is named by the active weather delay alert.', 409))

      fireEvent.click(await screen.findByRole('row', { name: 'View carol-of-the-bells for media-front' }))
      await waitFor(() => expect(screen.getByRole('heading', { name: 'carol-of-the-bells' })).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type carol-of-the-bells to confirm'), { target: { value: 'carol-of-the-bells' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete asset' }))
      expect(await screen.findByText('asset "carol-of-the-bells" is named by the active weather delay alert.')).toBeInTheDocument()

      fireEvent.click(screen.getByRole('row', { name: 'View jingle-bell-rock for media-back' }))
      await waitFor(() => expect(screen.getByRole('heading', { name: 'jingle-bell-rock' })).toBeInTheDocument())
      expect(screen.queryByText('asset "carol-of-the-bells" is named by the active weather delay alert.')).not.toBeInTheDocument()
      expect(screen.getByLabelText('Type jingle-bell-rock to confirm')).toHaveValue('')
      expect(screen.getByRole('button', { name: 'Delete asset' })).toBeDisabled()
    })
  })
})
