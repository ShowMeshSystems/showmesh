import { act, cleanup, render, renderHook, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Model } from '../api'
import { initialModel } from '../api/domain'
import { useCurrentNightSession } from './stopHold'
import { StopHoldShellBanner } from './StopHoldShellBanner'

const getCurrentNightSession = vi.hoisted(() => vi.fn((): Promise<{ session: unknown }> => new Promise(() => {})))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return { ...actual, getCurrentNightSession }
})

const BANNER = 'The show is stopped. Press Resume on Live Control to start the show playlist from its first song.'

function renderBanner(model: Partial<Model>, authenticated = true) {
  return render(<StopHoldShellBanner model={{ ...initialModel(), ...model }} authenticated={authenticated} />)
}

describe('StopHoldShellBanner', () => {
  afterEach(cleanup)
  const held = { state: 'live', stopHold: { reason: 'The show was stopped with Stop.', at: '2026-09-23T20:05:00Z', principal: 'bench' } } as never

  it('shows the exact alert while Stop holds the night', () => {
    renderBanner({ nightSession: held })
    expect(screen.getByRole('alert')).toHaveTextContent(BANNER)
    expect(screen.getByRole('region', { name: 'Show stopped' })).toHaveTextContent(/by bench/)
  })

  it('shows nothing when no hold stands', () => {
    renderBanner({ nightSession: { state: 'live' } as never })
    expect(screen.queryByText(BANNER)).not.toBeInTheDocument()
  })

  it('shows nothing to a signed-out device', () => {
    renderBanner({ nightSession: held }, false)
    expect(screen.queryByText(BANNER)).not.toBeInTheDocument()
  })

  it('drops a hold the stream cleared when the stream resets, and reads again', async () => {
    getCurrentNightSession.mockResolvedValueOnce({ session: held })
    const view = renderBanner({ nightSession: null })
    expect(await screen.findByRole('alert')).toHaveTextContent(BANNER)

    const cleared = { state: 'transition-to-show' } as never
    view.rerender(<StopHoldShellBanner model={{ ...initialModel(), nightSession: cleared }} authenticated />)
    expect(screen.queryByText(BANNER)).not.toBeInTheDocument()

    let answer: (value: { session: unknown }) => void = () => {}
    getCurrentNightSession.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))
    view.rerender(<StopHoldShellBanner model={{ ...initialModel(), nightSession: null }} authenticated />)
    expect(screen.queryByText(BANNER)).not.toBeInTheDocument()
    expect(getCurrentNightSession).toHaveBeenCalledTimes(2)

    await act(async () => answer({ session: cleared }))
    expect(screen.queryByText(BANNER)).not.toBeInTheDocument()
  })
})

describe('useCurrentNightSession before the stream reports a session', () => {
  afterEach(() => {
    cleanup()
    vi.useRealTimers()
  })

  const answer = (reason: string) => ({ session: { state: 'inactive', withheldCommands: [{ command: 'prepare-site', withheldReason: reason }] } })
  const live = { ...initialModel(), connection: { kind: 'live', connectedAt: 0 } as const }

  it('starts no second read while one is in flight', async () => {
    vi.useFakeTimers()
    getCurrentNightSession.mockReset()
    getCurrentNightSession.mockReturnValue(new Promise(() => {}))
    renderHook(() => useCurrentNightSession(initialModel()))
    await act(() => vi.advanceTimersByTimeAsync(15000))
    expect(getCurrentNightSession).toHaveBeenCalledTimes(1)
  })

  it('ignores a slow reply from before a reconnect', async () => {
    getCurrentNightSession.mockReset()
    let old: (value: { session: unknown }) => void = () => {}
    getCurrentNightSession.mockReturnValueOnce(new Promise((resolve) => (old = resolve))).mockResolvedValueOnce(answer('new'))
    const view = renderHook((model: Model) => useCurrentNightSession(model), { initialProps: initialModel() })
    view.rerender(live)
    await act(async () => {})
    await act(async () => old(answer('old')))
    expect(view.result.current?.withheldCommands?.[0]?.withheldReason).toBe('new')
  })

  it('stops reading once the stream reports a session, and on unmount', async () => {
    vi.useFakeTimers()
    getCurrentNightSession.mockReset()
    getCurrentNightSession.mockResolvedValue(answer('No.'))
    const view = renderHook((model: Model) => useCurrentNightSession(model), { initialProps: live as Model })
    await act(async () => {})
    view.rerender({ ...live, nightSession: { state: 'preparing' } as never })
    await act(() => vi.advanceTimersByTimeAsync(20000))
    expect(getCurrentNightSession).toHaveBeenCalledTimes(1)
    view.unmount()

    const second = renderHook(() => useCurrentNightSession(live))
    second.unmount()
    await act(() => vi.advanceTimersByTimeAsync(20000))
    expect(getCurrentNightSession).toHaveBeenCalledTimes(2)
  })

  it('reads again, and drops the reasons when a read fails', async () => {
    vi.useFakeTimers()
    const listed = { state: 'inactive', withheldCommands: [{ command: 'prepare-site', withheldReason: 'No.' }] }
    getCurrentNightSession.mockReset()
    getCurrentNightSession
      .mockResolvedValueOnce({ session: listed })
      .mockResolvedValueOnce({ session: { state: 'inactive', withheldCommands: [] } })
      .mockResolvedValueOnce({ session: listed })
      .mockRejectedValue(new Error('gone'))
    const view = renderHook(() => useCurrentNightSession(initialModel()))
    await act(async () => {})
    expect(view.result.current?.withheldCommands).toHaveLength(1)
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(view.result.current?.withheldCommands).toHaveLength(0)
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(view.result.current?.withheldCommands).toHaveLength(1)
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(view.result.current?.withheldCommands).toHaveLength(0)
  })
})
