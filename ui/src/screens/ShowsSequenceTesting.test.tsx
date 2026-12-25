import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'

const stubs = vi.hoisted(() => ({
  getSequenceTestConfig: vi.fn(),
  putSequenceTestConfig: vi.fn(),
  listConfigObjects: vi.fn(),
  listFPPSequences: vi.fn(),
}))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return { ...actual, ...stubs }
})

const { ApiError } = await import('../api')
const { ShowsSequenceTesting } = await import('./ShowsSequenceTesting')

const session = (scopes: string[]) =>
  ({ authenticated: true, principal: { id: 'p1', name: 'op', kind: 'human', role: 'admin' }, scopes, scopesState: 'current', bootstrapRequired: false }) as unknown as SessionResponse

const response = (entries: { sequenceFilename: string; cue: string }[], revision: number, running: boolean, notRunningReason?: string) => ({
  warnings: [] as string[],
  serverTime: '', kind: 'show.sequencetest', id: 'halloween', revision, updatedAt: '', createdByPrincipalId: null, createdByPrincipalName: null, source: 'api',
  payload: { show: 'halloween', entries }, running, notRunningReason,
})

const fppList = (files: string[], failedInstance?: string) => ({
  serverTime: '',
  sequences: files.map((filename) => ({ filename, instances: ['player-01'] })),
  instances: [{ id: 'player-01' }, ...(failedInstance !== undefined ? [{ id: failedInstance, error: 'This FPP did not answer with its sequence list. Check that it is on and reachable.' }] : [])],
})

function renderTab(scopes: string[]) {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), session: session(scopes), sessionFetchFailed: false }}>
      <MemoryRouter initialEntries={['/shows/halloween/sequence-testing']}>
        <Routes>
          <Route path="/shows/:id/sequence-testing" element={<ShowsSequenceTesting />} />
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

describe('ShowsSequenceTesting', () => {
  afterEach(() => {
    cleanup()
    vi.clearAllMocks()
  })

  it('shows on load that a saved row no longer passes', async () => {
    const warning = 'Cue other renders Thriller.fseq. Change or remove the row for Thriller.fseq on the Sequence testing page.'
    stubs.getSequenceTestConfig.mockResolvedValue({ ...response([{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }], 1, true), warnings: [warning] })
    stubs.listFPPSequences.mockResolvedValue(fppList(['Thriller.fseq']))
    stubs.listConfigObjects.mockResolvedValue({ objects: [] })
    renderTab(['config:write'])

    expect(await screen.findByText(warning)).toBeTruthy()
  })

  it('picks a sequence file from FPP for a cue of the show and saves the list', async () => {
    stubs.getSequenceTestConfig.mockResolvedValue(response([], 0, true))
    stubs.listFPPSequences.mockResolvedValue(fppList(['NewSong.fseq', 'Thriller.fseq']))
    stubs.listConfigObjects.mockResolvedValue({ objects: [{ id: 'thriller', label: 'Thriller', show: 'halloween', currentRevision: 1, updatedAt: '' }] })
    stubs.putSequenceTestConfig.mockResolvedValue(response([{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }], 1, true))
    renderTab(['config:write'])

    fireEvent.click(await screen.findByRole('button', { name: 'Add test sequence' }))
    await waitFor(() => expect(screen.getByRole('option', { name: 'NewSong.fseq' })).toBeTruthy())
    fireEvent.change(screen.getByLabelText('Sequence file, row 1'), { target: { value: 'Thriller.fseq' } })
    fireEvent.change(screen.getByLabelText('Cue, row 1'), { target: { value: 'thriller' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(stubs.putSequenceTestConfig).toHaveBeenCalledWith('halloween', { show: 'halloween', entries: [{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }] }, 'none'))
    expect(await screen.findByText('Version 1.')).toBeTruthy()
  })

  it('says the list only runs while the show is active and shows a refused save', async () => {
    stubs.getSequenceTestConfig.mockResolvedValue(response([{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }], 1, false, 'These test sequences only run while this show is the active show.'))
    stubs.listConfigObjects.mockResolvedValue({ objects: [{ id: 'thriller', label: 'Thriller', show: 'halloween', currentRevision: 1, updatedAt: '' }, { id: 'intro', label: 'Intro', show: 'halloween', currentRevision: 1, updatedAt: '' }] })
    stubs.listFPPSequences.mockResolvedValue(fppList(['Thriller.fseq']))
    stubs.putSequenceTestConfig.mockRejectedValue(new Error('Thriller.fseq already plays cue intro from a playlist of this show.'))
    renderTab(['config:write'])

    expect(await screen.findByText('These test sequences only run while this show is the active show.')).toBeTruthy()
    fireEvent.change(screen.getByLabelText('Cue, row 1'), { target: { value: 'intro' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Not saved')).toBeTruthy()
  })

  it('refuses edits without config:write', async () => {
    stubs.getSequenceTestConfig.mockResolvedValue(response([{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }], 1, true))
    stubs.listConfigObjects.mockResolvedValue({ objects: [] })
    stubs.listFPPSequences.mockResolvedValue(fppList(['Thriller.fseq']))
    renderTab([])

    expect(((await screen.findByLabelText('Sequence file, row 1')) as HTMLSelectElement).disabled).toBe(true)
    expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('keeps a saved row whose file FPP does not list and names an FPP that did not answer', async () => {
    stubs.getSequenceTestConfig.mockResolvedValue(response([{ sequenceFilename: 'Old.fseq', cue: 'thriller' }], 1, true))
    stubs.listConfigObjects.mockResolvedValue({ objects: [{ id: 'thriller', label: 'Thriller', show: 'halloween', currentRevision: 1, updatedAt: '' }] })
    stubs.listFPPSequences.mockResolvedValue(fppList(['Thriller.fseq'], 'player-02'))
    renderTab(['config:write'])

    expect(await screen.findByText('Not found on FPP.')).toBeTruthy()
    expect(((screen.getByLabelText('Sequence file, row 1')) as HTMLSelectElement).value).toBe('Old.fseq')
    expect(screen.getByRole('option', { name: 'Old.fseq (not found on FPP)' })).toBeTruthy()
    expect(screen.getByText('This FPP did not answer with its sequence list. Check that it is on and reachable.')).toBeTruthy()
  })

  it('says the FPP file list could not be loaded and keeps saved rows editable', async () => {
    stubs.getSequenceTestConfig.mockResolvedValue(response([{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }], 1, true))
    stubs.listConfigObjects.mockResolvedValue({ objects: [{ id: 'thriller', label: 'Thriller', show: 'halloween', currentRevision: 1, updatedAt: '' }] })
    stubs.listFPPSequences.mockRejectedValue(new Error('unreachable'))
    renderTab(['config:write'])

    expect(await screen.findByText('The FPP file list could not be loaded. Reload the page to try again.')).toBeTruthy()
    const file = screen.getByLabelText('Sequence file, row 1') as HTMLSelectElement
    expect(file.value).toBe('Thriller.fseq')
    expect(file.disabled).toBe(false)
    expect(screen.queryByText('Not found on FPP.')).toBeNull()
  })

  it('sends the loaded revision, keeps the rows on a conflict and reloads on request', async () => {
    const thriller = { sequenceFilename: 'Thriller.fseq', cue: 'thriller' }
    stubs.getSequenceTestConfig.mockResolvedValueOnce(response([thriller], 3, true))
    stubs.getSequenceTestConfig.mockResolvedValue(response([{ sequenceFilename: 'Intro.fseq', cue: 'thriller' }], 4, true))
    stubs.listConfigObjects.mockResolvedValue({ objects: [{ id: 'thriller', label: 'Thriller', show: 'halloween', currentRevision: 1, updatedAt: '' }] })
    stubs.listFPPSequences.mockResolvedValue(fppList(['Intro.fseq', 'NewSong.fseq', 'Thriller.fseq']))
    stubs.putSequenceTestConfig.mockRejectedValue(new ApiError('changed', 409))
    renderTab(['config:write'])

    const file = (await screen.findByLabelText('Sequence file, row 1')) as HTMLSelectElement
    await waitFor(() => expect(screen.getByRole('option', { name: 'NewSong.fseq' })).toBeTruthy())
    fireEvent.change(file, { target: { value: 'NewSong.fseq' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    expect(await screen.findByText('Stale write')).toBeTruthy()
    expect(stubs.putSequenceTestConfig).toHaveBeenCalledWith('halloween', { show: 'halloween', entries: [{ sequenceFilename: 'NewSong.fseq', cue: 'thriller' }] }, 3)
    expect(file.value).toBe('NewSong.fseq')
    fireEvent.click(screen.getByRole('button', { name: 'Reload and start again' }))
    await waitFor(() => expect((screen.getByLabelText('Sequence file, row 1') as HTMLSelectElement).value).toBe('Intro.fseq'))
    expect(screen.getByText('Version 4.')).toBeTruthy()

    stubs.putSequenceTestConfig.mockResolvedValue(response([{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }], 5, true))
    fireEvent.change(screen.getByLabelText('Sequence file, row 1'), { target: { value: 'Thriller.fseq' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Version 5.')).toBeTruthy()
    expect(stubs.putSequenceTestConfig).toHaveBeenLastCalledWith('halloween', { show: 'halloween', entries: [{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }] }, 4)
  })

  it('sends none on the first save and the new revision on the next', async () => {
    const saved = (cue: string, revision: number) => response([{ sequenceFilename: 'Thriller.fseq', cue }], revision, true)
    stubs.getSequenceTestConfig.mockResolvedValue(response([], 0, true))
    stubs.listConfigObjects.mockResolvedValue({ objects: ['thriller', 'intro'].map((id) => ({ id, label: id, show: 'halloween', currentRevision: 1, updatedAt: '' })) })
    stubs.listFPPSequences.mockResolvedValue(fppList(['Thriller.fseq']))
    stubs.putSequenceTestConfig.mockResolvedValueOnce(saved('thriller', 1)).mockResolvedValueOnce(saved('intro', 2))
    renderTab(['config:write'])

    fireEvent.click(await screen.findByRole('button', { name: 'Add test sequence' }))
    await waitFor(() => expect(screen.getByRole('option', { name: 'Thriller.fseq' })).toBeTruthy())
    fireEvent.change(screen.getByLabelText('Sequence file, row 1'), { target: { value: 'Thriller.fseq' } })
    fireEvent.change(screen.getByLabelText('Cue, row 1'), { target: { value: 'thriller' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Version 1.')).toBeTruthy()
    fireEvent.change(screen.getByLabelText('Cue, row 1'), { target: { value: 'intro' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Version 2.')).toBeTruthy()
    expect(stubs.putSequenceTestConfig.mock.calls.map((c) => c[2])).toEqual(['none', 1])
  })

  it('leaves subfolder files out of the picker and says so', async () => {
    stubs.getSequenceTestConfig.mockResolvedValue(response([{ sequenceFilename: 'Thriller.fseq', cue: 'thriller' }], 1, true))
    stubs.listConfigObjects.mockResolvedValue({ objects: [] })
    stubs.listFPPSequences.mockResolvedValue(fppList(['Thriller.fseq', 'sub/Deep.fseq']))
    renderTab(['config:write'])

    expect(await screen.findByText(/1 sequence file in an FPP subfolder is not listed/)).toBeTruthy()
    expect(screen.queryByRole('option', { name: 'sub/Deep.fseq' })).toBeNull()
  })
})
