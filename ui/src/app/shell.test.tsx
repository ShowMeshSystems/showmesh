import { readdirSync, readFileSync, statSync } from 'node:fs'
import path from 'node:path'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, CSRFRejectedError, TooManyRequestsError } from '../api'
import type { Event, Model, SessionResponse } from '../api'
import { clearStoredToken, setStoredToken } from '../api/token'
import { initialModel } from '../api/domain'
import { makeCurrentRun, makeCurrentRuns, makeEvidence, makeFPPInstance } from '../api/test-support/fixtures'
import { ModelContext } from './ModelContext'
import { Layout } from './Layout'
import { BootstrapBand, SignedOutBand, useSignedOutBand } from './SessionBand'
import { NotFound } from '../screens/NotFound'

const loginMock = vi.fn()
const claimBootstrapMock = vi.fn()
const logoutMock = vi.fn()
const getShowModeConfigMock = vi.fn()
const putShowModeConfigMock = vi.fn()
const getCurrentNightSessionMock = vi.fn()
const listConfigObjectsMock = vi.fn()
const getShowActiveMock = vi.fn()
const putShowActiveMock = vi.fn()
const getServiceDescriptorMock = vi.fn()
const getWeatherDelayStateMock = vi.fn()
const resumeFromWeatherDelayMock = vi.fn()
const cancelNightForWeatherMock = vi.fn()
const answerWeatherDelayDecisionMock = vi.fn()
const emergencyStopMock = vi.fn()
const emergencyStopPowerDownMock = vi.fn()
const armEmergencyStopHardStopMock = vi.fn()
const fireEmergencyStopHardStopMock = vi.fn()

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    login: (...args: unknown[]) => loginMock(...args),
    claimBootstrap: (...args: unknown[]) => claimBootstrapMock(...args),
    logout: (...args: unknown[]) => logoutMock(...args),
    getShowModeConfig: (...args: unknown[]) => getShowModeConfigMock(...args),
    putShowModeConfig: (...args: unknown[]) => putShowModeConfigMock(...args),
    getCurrentNightSession: (...args: unknown[]) => getCurrentNightSessionMock(...args),
    listConfigObjects: (...args: unknown[]) => listConfigObjectsMock(...args),
    getShowActive: (...args: unknown[]) => getShowActiveMock(...args),
    putShowActive: (...args: unknown[]) => putShowActiveMock(...args),
    getServiceDescriptor: (...args: unknown[]) => getServiceDescriptorMock(...args),
    getWeatherDelayState: (...args: unknown[]) => getWeatherDelayStateMock(...args),
    resumeFromWeatherDelay: (...args: unknown[]) => resumeFromWeatherDelayMock(...args),
    cancelNightForWeather: (...args: unknown[]) => cancelNightForWeatherMock(...args),
    answerWeatherDelayDecision: (...args: unknown[]) => answerWeatherDelayDecisionMock(...args),
    emergencyStop: (...args: unknown[]) => emergencyStopMock(...args),
    emergencyStopPowerDown: (...args: unknown[]) => emergencyStopPowerDownMock(...args),
    armEmergencyStopHardStop: (...args: unknown[]) => armEmergencyStopHardStopMock(...args),
    fireEmergencyStopHardStop: (...args: unknown[]) => fireEmergencyStopHardStopMock(...args),
  }
})

function session(overrides: Partial<SessionResponse>): SessionResponse {
  return {
    serverTime: '2026-08-28T21:07:00Z',
    authenticated: false,
    principal: null,
    session: null,
    credentialForm: null,
    scopes: [],
    scopesState: 'not_applicable',
    bootstrapRequired: false,
    ...overrides,
  }
}

/** SignedOutBand and SignedOutPlate share one credential-form state; the hook needs a component to run in. */
function SignedOutBandHarness() {
  const state = useSignedOutBand()
  return <SignedOutBand state={state} />
}

/** Both the heading button and the submit button read "Sign in"; only the submit button actually submits. */
function signInSubmitButton(): HTMLButtonElement {
  const button = document.querySelector<HTMLButtonElement>('form button[type="submit"]')
  if (button === null) throw new Error('no submit button in the sign-in form')
  return button
}

function shellTree(model: Partial<Model>, route = '/') {
  return (
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter initialEntries={[route]}>
        <Routes>
          <Route path="/" element={<Layout />}>
            <Route path="*" element={<NotFound />} />
          </Route>
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>
  )
}

function renderShell(model: Partial<Model>, route = '/') {
  return render(shellTree(model, route))
}

function recordedEvent(seq: number, category: string): Event {
  return {
    seq,
    recordedAt: '2026-09-01T00:00:00Z',
    occurredAt: '2026-09-01T00:00:00Z',
    source: 'weather-delay',
    resource: { kind: 'coordinator', id: 'weather-delay' },
    category,
    severity: 'info',
    summary: category,
    details: {},
    correlationId: null,
  } as unknown as Event
}

const ACTIVE_DELAY = {
  serverTime: '2026-09-01T00:06:00Z',
  active: true,
  kind: 'delay',
  startedAt: '2026-09-01T00:00:00Z',
  startedBy: 'operator-a',
  revision: 4,
}

describe('app shell', () => {
  beforeEach(() => {
    loginMock.mockReset().mockResolvedValue(undefined)
    claimBootstrapMock.mockReset().mockResolvedValue(undefined)
    logoutMock.mockReset().mockResolvedValue(undefined)
    getShowModeConfigMock.mockReset().mockReturnValue(new Promise(() => {}))
    putShowModeConfigMock.mockReset()
    getCurrentNightSessionMock.mockReset().mockResolvedValue({ serverTime: '2026-09-01T00:00:00Z', session: null })
    listConfigObjectsMock.mockReset()
    getShowActiveMock.mockReset().mockReturnValue(new Promise(() => {}))
    putShowActiveMock.mockReset()
    getServiceDescriptorMock.mockReset().mockReturnValue(new Promise(() => {}))
    getWeatherDelayStateMock.mockReset().mockResolvedValue({ serverTime: '2026-09-01T00:00:00Z', active: false, revision: 0 })
    resumeFromWeatherDelayMock.mockReset()
    cancelNightForWeatherMock.mockReset()
    answerWeatherDelayDecisionMock.mockReset()
    emergencyStopMock.mockReset()
    emergencyStopPowerDownMock.mockReset()
    armEmergencyStopHardStopMock.mockReset()
    fireEmergencyStopHardStopMock.mockReset()
    clearStoredToken()
  })
  afterEach(cleanup)

  function authenticatedSession(overrides: Partial<SessionResponse> = {}): SessionResponse {
    return session({
      authenticated: true,
      principal: { id: 'p1', name: 'operator-a', kind: 'human', role: 'admin' },
      scopes: ['config:write'],
      scopesState: 'current',
      ...overrides,
    })
  }

  function currentRuns(show: string | null) {
    return {
      serverTime: '2026-09-01T00:00:00Z',
      activeShow: { configured: show !== null, show, generation: show !== null ? 1 : null },
      runs: [],
    }
  }

  function showActiveConfig(show: string, revision = 3) {
    return {
      serverTime: '2026-09-01T00:00:00Z',
      kind: 'show.active',
      id: 'show.active',
      revision,
      payload: { show },
      updatedAt: '2026-08-31T00:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'operator-a',
      source: 'api',
    }
  }

  function showModeConfig(pin: { pinned: false } | { pinned: true; show: string; generation: number; pinnedAt: string }) {
    return {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'show.mode',
      revision: 2,
      payload: { mode: 'show' as const },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'operator-a',
      source: 'api',
      resolumeWebSocketEffect: 'closed in show mode',
      cueActivationPin: { effect: 'A show.cue edit saved now applies immediately.', ...pin },
    }
  }

  it('fills the chrome position bar from elapsed + remaining, not FPP\'s own seconds_played', () => {
    getShowModeConfigMock.mockReturnValue(new Promise(() => {}))
    // Real capture (fppd_status_playing.json): seconds_elapsed 8, seconds_played 8,
    // seconds_remaining 111. Dividing elapsed by seconds_played would peg this at 100%
    // on every playing poll; total must be elapsed + remaining, here 8/119.
    const instance = {
      instanceId: 'main',
      observations: [
        { signal: 'fpp.position.elapsed.seconds', value: 8, state: 'current', resource: { kind: 'fpp', id: 'main' } },
        { signal: 'fpp.position.remaining.seconds', value: 111, state: 'current', resource: { kind: 'fpp', id: 'main' } },
      ],
    } as never
    renderShell({ session: authenticatedSession(), fpp: [instance] })
    const bar = screen.getByRole('progressbar', { name: 'Position of the current item' })
    expect(bar.getAttribute('aria-valuenow')).toBe('7')
  })

  it('leaves the chrome position bar empty, never invented, when no FPP instance reports a position', () => {
    getShowModeConfigMock.mockReturnValue(new Promise(() => {}))
    renderShell({ session: authenticatedSession(), fpp: [] })
    expect(screen.queryByRole('progressbar', { name: 'Position of the current item' })).not.toBeInTheDocument()
  })

  it('shows the mode badge with no pin note when the cue activation pin is not pinned', async () => {
    getShowModeConfigMock.mockResolvedValue(showModeConfig({ pinned: false }))
    renderShell({ session: authenticatedSession() })
    const badge = await screen.findByRole('button', { name: /^show$/i })
    expect(badge.textContent).not.toContain('edit staged')
    expect(badge.title).toBe('closed in show mode. A show.cue edit saved now applies immediately.')
  })

  it('renders the mode badge when an older coordinator reports no cue activation pin', async () => {
    const withoutPin: Record<string, unknown> = { ...showModeConfig({ pinned: false }) }
    delete withoutPin['cueActivationPin']
    getShowModeConfigMock.mockResolvedValue(withoutPin as unknown as ReturnType<typeof showModeConfig>)
    renderShell({ session: authenticatedSession() })
    const badge = await screen.findByRole('button', { name: /^show$/i })
    expect(badge.textContent).not.toContain('edit staged')
    expect(badge.title).toBe('closed in show mode')
  })

  it('marks the mode badge staged and names the pin when the cue activation pin is pinned', async () => {
    getShowModeConfigMock.mockResolvedValue(
      showModeConfig({
        pinned: true,
        show: 'winter-2026',
        generation: 4,
        pinnedAt: '2026-08-30T19:00:00Z',
      }),
    )
    renderShell({ session: authenticatedSession() })
    const badge = await screen.findByRole('button', { name: /edit staged/i })
    expect(badge.title).toBe('closed in show mode. A show.cue edit saved now applies immediately.')
    expect(screen.getByText(/A show\.cue edit is staged and will not reach any node/)).toBeInTheDocument()
  })

  it('renders the Live Control Resolume sublink with the primary rail destinations', () => {
    renderShell({})
    const rail = screen.getByRole('navigation', { name: 'Primary' })
    const labels = [...rail.querySelectorAll('a')].map((link) => link.textContent)
    expect(labels).toEqual([
      'Dashboard',
      'Show Night',
      'Live Control',
      'Resolume',
      'Shows',
      'Assets',
      'Monitor',
      'Settings',
      'Access',
    ])
  })

  it('shows no rail badge before anything has been read', () => {
    renderShell({})
    const rail = screen.getByRole('navigation', { name: 'Primary' })
    expect(rail.querySelectorAll('.sm-rail__badge')).toHaveLength(0)
  })

  it('shows nothing in the rail footer while the coordinator build is unread', () => {
    renderShell({})
    const rail = screen.getByRole('navigation', { name: 'Primary' })
    expect(rail.querySelector('.sm-rail__footer')?.textContent).toBe('')
  })

  it('shows the coordinator version and a short commit in the rail footer, titled with the full commit', async () => {
    getServiceDescriptorMock.mockResolvedValue({
      serverTime: '2026-09-01T00:00:00Z',
      apiVersion: 1,
      supportedVersions: [1],
      coordinator: { version: '2026.09.0', commit: 'abc1234def5678', buildDate: '2026-09-01T00:00:00Z', goVersion: 'go1.23' },
    })
    renderShell({})
    expect(await screen.findByText('2026.09.0')).toBeInTheDocument()
    const commit = await screen.findByText('abc1234')
    expect(commit.title).toBe('abc1234def5678')
  })

  it('says the coordinator build was not reported when the descriptor read fails', async () => {
    getServiceDescriptorMock.mockRejectedValue(new Error('unreachable'))
    renderShell({})
    expect(await screen.findByText('Coordinator build not reported')).toBeInTheDocument()
  })

  it('renders signed out as a band with the rail still present', () => {
    renderShell({ session: session({ authenticated: false }) })
    expect(screen.getByText('Signed out on this device')).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: 'Primary' })).toBeInTheDocument()
  })

  it('lets bootstrap outrank signed out', () => {
    renderShell({ session: session({ authenticated: false, bootstrapRequired: true }) })
    expect(screen.getByText('No administrator exists on this coordinator')).toBeInTheDocument()
    expect(screen.queryByText('Signed out on this device')).not.toBeInTheDocument()
  })

  it('shows the connecting band, not a sign-in one, while the first session response is outstanding', () => {
    renderShell({ session: null })
    expect(screen.getByRole('heading', { name: 'Connecting to coordinator' })).toBeInTheDocument()
    expect(screen.queryByText('Signed out on this device')).not.toBeInTheDocument()
    expect(screen.queryByText('No administrator exists on this coordinator')).not.toBeInTheDocument()
  })

  it('says nothing is playing rather than inventing a title, once this device can read', () => {
    renderShell({ session: session({ authenticated: true }) })
    expect(screen.getByText('Nothing playing')).toBeInTheDocument()
  })

  it('never claims nothing is playing on a device that cannot read the show', () => {
    for (const state of [
      { model: { session: session({ authenticated: false }) }, now: 'Nothing is being read on this device', who: 'Signed out' },
      {
        model: { session: session({ authenticated: false, bootstrapRequired: true }) },
        now: 'Unclaimed coordinator, no administrator exists',
        who: 'No principal',
      },
      { model: { session: null }, now: 'Reading the coordinator', who: 'not signed in yet' },
    ]) {
      cleanup()
      renderShell(state.model)
      expect(screen.queryByText('Nothing playing')).not.toBeInTheDocument()
      expect(screen.getAllByText(state.now).length).toBeGreaterThan(0)
      expect(screen.getAllByText(state.who).length).toBeGreaterThan(0)
    }
  })

  describe('the chrome bar now-playing name', () => {
    it('shows the fpp sequence name from observations, not the itemId hash, when the runner is fpp', () => {
      renderShell({
        session: session({ authenticated: true }),
        fpp: [
          makeFPPInstance('fpp-main', {
            observations: [makeEvidence({ signal: 'fpp.sequence.name', value: 'Neverender 2026 MH Test.fseq' })],
          }),
        ],
        currentRuns: makeCurrentRuns({
          runs: [
            makeCurrentRun({
              runner: 'fpp',
              playback: {
                state: 'playing',
                reason: 'current item is playing',
                itemId: 'a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2',
                itemIndex: 2,
                positionMs: 1200,
                media: '',
                evidence: [],
              },
            }),
          ],
        }),
      })

      expect(screen.getByText('Neverender 2026 MH Test.fseq')).toBeInTheDocument()
      expect(screen.queryByText('a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2')).not.toBeInTheDocument()
    })

    it('falls back to the itemId hash for an fpp run when no name signal is observed', () => {
      renderShell({
        session: session({ authenticated: true }),
        fpp: [makeFPPInstance('fpp-main', { observations: [] })],
        currentRuns: makeCurrentRuns({
          runs: [
            makeCurrentRun({
              runner: 'fpp',
              playback: {
                state: 'playing',
                reason: 'current item is playing',
                itemId: 'a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2',
                itemIndex: 2,
                positionMs: 1200,
                media: '',
                evidence: [],
              },
            }),
          ],
        }),
      })

      const item = screen.getByText('a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2')
      expect(item).toBeInTheDocument()
      expect(item).toHaveClass('sm-truncate')
    })
  })

  it('maps an old address to its new home instead of redirecting', () => {
    renderShell({ session: session({ authenticated: true }) }, '/events')
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('No page at this address')
    expect(screen.getByRole('link', { name: 'Go to Monitor › Activity' })).toBeInTheDocument()
  })

  it('shows no clock skew strip when the skew has not been observed', () => {
    renderShell({ clockSkewMs: null })
    expect(screen.queryByText('Clock skew', { exact: false })).not.toBeInTheDocument()
  })

  it('shows no clock skew strip when the skew is under the threshold', () => {
    renderShell({ clockSkewMs: 4_999 })
    expect(screen.queryByText('Clock skew', { exact: false })).not.toBeInTheDocument()
  })

  it('shows the strip when the skew is exactly at the threshold', () => {
    renderShell({ clockSkewMs: 5_000 })
    expect(screen.getByRole('status')).toHaveTextContent('Clock skew')
  })

  it('names the coordinator as ahead when clockSkewMs is positive', () => {
    renderShell({ clockSkewMs: 90_000 })
    const strip = screen.getByRole('status')
    expect(strip).toHaveTextContent('Clock skew')
    expect(strip).toHaveTextContent('behind the coordinator')
  })

  it('names the browser as ahead when clockSkewMs is negative', () => {
    renderShell({ clockSkewMs: -90_000 })
    const strip = screen.getByRole('status')
    expect(strip).toHaveTextContent('Clock skew')
    expect(strip).toHaveTextContent('ahead of the coordinator')
  })

  it('requires the device-name field on the signed-out band and never calls login without it', () => {
    renderShell({ session: session({ authenticated: false }) })
    const deviceField = screen.getByLabelText(/This device.s name/)
    expect(deviceField).toBeRequired()

    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'operator-a' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'hunter2' } })
    fireEvent.click(signInSubmitButton())
    expect(loginMock).not.toHaveBeenCalled()

    fireEvent.change(deviceField, { target: { value: 'porch tablet' } })
    fireEvent.click(signInSubmitButton())
    expect(loginMock).toHaveBeenCalledExactlyOnceWith('operator-a', 'hunter2', 'porch tablet')
  })

  it('renders the cross-site refusal as a headline plus its explanation', async () => {
    loginMock.mockRejectedValue(new CSRFRejectedError('neither Sec-Fetch-Site nor a matching Origin'))
    renderShell({ session: session({ authenticated: false }) })
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'operator-a' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'hunter2' } })
    fireEvent.change(screen.getByLabelText(/This device.s name/), { target: { value: 'porch tablet' } })
    fireEvent.click(signInSubmitButton())

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(
      'Sign-in refused: the request failed the same-origin check.',
    )
    expect(alert).toHaveTextContent('Check the proxy Host and Origin headers, or use a machine token.')
  })

  it('renders the rate-limit refusal as a headline naming the wait plus its explanation', async () => {
    loginMock.mockRejectedValue(new TooManyRequestsError('too many attempts', 30))
    renderShell({ session: session({ authenticated: false }) })
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'operator-a' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'hunter2' } })
    fireEvent.change(screen.getByLabelText(/This device.s name/), { target: { value: 'porch tablet' } })
    fireEvent.click(signInSubmitButton())

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Wait 30s and try again.')
    expect(alert).toHaveTextContent('The network rate limit is temporary; your account is not locked.')
  })

  it('offers Clear stored token only when a token is stored on this device', () => {
    renderShell({ session: session({ authenticated: false }) })
    expect(screen.queryByRole('button', { name: 'Clear stored token' })).not.toBeInTheDocument()
    cleanup()

    setStoredToken('a-machine-token')
    renderShell({ session: session({ authenticated: false }) })
    expect(screen.getByRole('button', { name: 'Clear stored token' })).toBeInTheDocument()
  })

  it('gives the never-collected plate the dashed unobserved edge and the settled-empty plate a different one', () => {
    const { container: signedOutContainer } = renderShell({ session: session({ authenticated: false }) })
    expect(signedOutContainer.querySelector('.sm-plate--unobserved')).not.toBeNull()
    cleanup()

    const { container: bootstrapContainer } = renderShell({
      session: session({ authenticated: false, bootstrapRequired: true }),
    })
    expect(bootstrapContainer.querySelector('.sm-plate--unobserved')).toBeNull()
    expect(screen.getByText('Administrator setup required')).toBeInTheDocument()
  })

  it('gives the signed-out and bootstrap bands exactly one h1, matching the mock', () => {
    const { unmount: unmountSignedOut } = render(<SignedOutBandHarness />)
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1)
    expect(screen.getByRole('heading', { level: 1, name: 'Signed out on this device' })).toBeInTheDocument()
    unmountSignedOut()

    render(<BootstrapBand />)
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1)
    expect(screen.getByRole('heading', { level: 1, name: 'No administrator exists on this coordinator' })).toBeInTheDocument()
  })

  it('puts the unobserved plate in main, in the Outlet’s place, while signed out', () => {
    renderShell({ session: session({ authenticated: false }) })
    // Exactly one h1 in the whole document: the band's. The plate's own heading is an h2.
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1)
    expect(screen.getByRole('heading', { level: 1, name: 'Signed out on this device' })).toBeInTheDocument()
    const main = document.querySelector('main.sm-main')
    expect(main).not.toBeNull()
    expect(main?.querySelector('.sm-plate--unobserved')).not.toBeNull()
    expect(main).toHaveTextContent('Sign in to view system state')
  })

  it('puts the empty plate in main, in the Outlet’s place, during bootstrap', () => {
    renderShell({ session: session({ authenticated: false, bootstrapRequired: true }) })
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1)
    expect(screen.getByRole('heading', { level: 1, name: 'No administrator exists on this coordinator' })).toBeInTheDocument()
    const main = document.querySelector('main.sm-main')
    expect(main).not.toBeNull()
    expect(main).toHaveTextContent('Administrator setup required')
  })

  it('names both outstanding reads on the connecting band', () => {
    renderShell({ session: null })
    expect(screen.getByRole('heading', { name: 'Connecting to coordinator' })).toBeInTheDocument()
    expect(screen.getByText('Session')).toBeInTheDocument()
    expect(screen.getByText('Live updates')).toBeInTheDocument()
    expect(screen.getByText('Not connected.')).toBeInTheDocument()
  })

  it('offers Sign out only once signed in, never on a signed-out or bootstrap device', () => {
    renderShell({ session: session({ authenticated: true, principal: { id: 'p1', name: 'operator-a', kind: 'human', role: 'admin' } }) })
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
    cleanup()

    renderShell({ session: session({ authenticated: false }) })
    expect(screen.queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument()
    cleanup()

    renderShell({ session: session({ authenticated: false, bootstrapRequired: true }) })
    expect(screen.queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument()
  })

  it('does not call logout on the first click: it arms a confirm step first', () => {
    renderShell({ session: session({ authenticated: true, principal: { id: 'p1', name: 'operator-a', kind: 'human', role: 'admin' } }) })
    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }))
    expect(logoutMock).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Confirm sign out' })).toBeInTheDocument()
  })

  it('cancels the sign-out confirm without calling logout', () => {
    renderShell({ session: session({ authenticated: true, principal: { id: 'p1', name: 'operator-a', kind: 'human', role: 'admin' } }) })
    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(logoutMock).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
  })

  it('calls logout only on the confirm click, and lands on the signed-out band through the existing session state', async () => {
    logoutMock.mockImplementation(() => Promise.resolve())
    const { rerender } = renderShell({ session: session({ authenticated: true, principal: { id: 'p1', name: 'operator-a', kind: 'human', role: 'admin' } }) })
    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirm sign out' }))
    expect(logoutMock).toHaveBeenCalledExactlyOnceWith(undefined)

    // logout() leaves model.session signed out (ADR-024); the shell must
    // reflect that through the existing signed-out band, never a redirect.
    rerender(
      <ModelContext.Provider value={{ ...initialModel(), session: session({ authenticated: false }) }}>
        <MemoryRouter initialEntries={['/']}>
          <Routes>
            <Route path="/" element={<Layout />}>
              <Route path="*" element={<NotFound />} />
            </Route>
          </Routes>
        </MemoryRouter>
      </ModelContext.Provider>,
    )
    expect(await screen.findByText('Signed out on this device')).toBeInTheDocument()
  })

  describe('the bar at phone width', () => {
    /** jsdom has no matchMedia; this answers each `(max-width: Npx)` query as a viewport `width` px wide would. */
    function stubViewport(width: number) {
      vi.stubGlobal('matchMedia', (query: string) => {
        const max = /max-width:\s*(\d+)px/.exec(query)
        return {
          matches: max !== null && width <= Number(max[1]),
          media: query,
          addEventListener: () => {},
          removeEventListener: () => {},
        }
      })
    }
    afterEach(() => vi.unstubAllGlobals())

    function renderSignedIn(width: number) {
      stubViewport(width)
      getShowActiveMock.mockResolvedValue(showActiveConfig('main-show'))
      getShowModeConfigMock.mockResolvedValue(showModeConfig({ pinned: false }))
      renderShell({ session: authenticatedSession(), connection: { kind: 'live' } as Model['connection'] })
      return { bar: within(screen.getByRole('banner')), rail: within(screen.getByRole('navigation', { name: 'Primary' })) }
    }

    it('keeps the show picker, mode badge, name and Sign out on the bar above 720px', async () => {
      const { bar, rail } = renderSignedIn(721)
      expect(await bar.findByRole('button', { name: /Show\s*main-show/ })).toBeInTheDocument()
      expect(await bar.findByRole('button', { name: 'show' })).toBeInTheDocument()
      expect(bar.getByText('operator-a')).toBeInTheDocument()
      expect(bar.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
      expect(bar.getByText('Live')).toBeInTheDocument()
      expect(rail.queryByText('operator-a')).not.toBeInTheDocument()
      expect(rail.queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'More' })).not.toBeInTheDocument()
    })

    it('drops the show picker and mode badge at 720px and below, and never reads them', async () => {
      const { bar } = renderSignedIn(720)
      expect(bar.getByText('Live')).toBeInTheDocument()
      await act(async () => {})
      expect(screen.queryByRole('button', { name: /Show\s*main-show/ })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'show' })).not.toBeInTheDocument()
      expect(getShowActiveMock).not.toHaveBeenCalled()
      expect(getShowModeConfigMock).not.toHaveBeenCalled()
    })

    it('moves the name and Sign out into the rail drawer at 720px and below, with no overflow menu', () => {
      const { bar, rail } = renderSignedIn(390)
      expect(rail.getByText('operator-a')).toBeInTheDocument()
      expect(rail.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
      expect(bar.queryByText('operator-a')).not.toBeInTheDocument()
      expect(bar.queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument()
      expect(bar.getByText('Live')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'More' })).not.toBeInTheDocument()
    })

    it('runs the sign-out confirm step inside the rail drawer', () => {
      const { rail } = renderSignedIn(390)
      fireEvent.click(rail.getByRole('button', { name: 'Sign out' }))
      expect(logoutMock).not.toHaveBeenCalled()
      fireEvent.click(rail.getByRole('button', { name: 'Cancel' }))
      expect(logoutMock).not.toHaveBeenCalled()
      fireEvent.click(rail.getByRole('button', { name: 'Sign out' }))
      fireEvent.click(rail.getByRole('button', { name: 'Confirm sign out' }))
      expect(logoutMock).toHaveBeenCalledExactlyOnceWith(undefined)
    })
  })

  describe('the emergency stop on the bar', () => {
    const STOPPED = {
      noInstancesConfigured: false,
      stopOutcomes: [{ instanceId: 'main-player', targetKind: 'fpp', outcome: 'confirmed', outcomeReason: 'Stopped.', dispatchedAt: null, replay: false }],
      followUps: [],
    }
    afterEach(() => vi.unstubAllGlobals())

    function renderBar(scopes: string[] = ['show:emergencystop:invoke']) {
      renderShell({ session: authenticatedSession({ scopes }) })
      return within(screen.getByRole('banner'))
    }

    it('asks before the level 1 stop, posts once on confirm, and shows what the coordinator reported', async () => {
      emergencyStopMock.mockResolvedValue(STOPPED)
      const bar = renderBar()
      fireEvent.click(bar.getByRole('button', { name: 'Emergency stop' }))
      const confirm = screen.getByRole('dialog', { name: 'Stop every configured FPP instance now?' })
      expect(emergencyStopMock).not.toHaveBeenCalled()
      fireEvent.click(within(confirm).getByRole('button', { name: 'Stop' }))
      expect(emergencyStopMock).toHaveBeenCalledTimes(1)
      const popup = await screen.findByRole('dialog', { name: 'Emergency stop' })
      expect(await within(popup).findByText('main-player')).toBeInTheDocument()
      expect(within(popup).getByText('confirmed')).toBeInTheDocument()
    })

    it('posts nothing when the level 1 confirm is cancelled', () => {
      const bar = renderBar()
      fireEvent.click(bar.getByRole('button', { name: 'Emergency stop' }))
      fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }))
      expect(emergencyStopMock).not.toHaveBeenCalled()
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    })

    it('shows the arm and its expiry in the popup, and fires with the token the arm returned', async () => {
      armEmergencyStopHardStopMock.mockResolvedValue({ serverTime: '2026-08-28T21:07:00Z', armToken: 'token-1', expiresAt: new Date(Date.now() + 10_000).toISOString() })
      fireEmergencyStopHardStopMock.mockResolvedValue(STOPPED)
      const bar = renderBar()
      fireEvent.click(bar.getByRole('button', { name: 'More emergency stop levels' }))
      const popup = within(screen.getByRole('dialog', { name: 'Emergency stop' }))
      expect(popup.getByRole('button', { name: 'Fire hard stop' })).toBeDisabled()
      fireEvent.click(popup.getByRole('button', { name: 'Arm hard stop' }))
      expect(await popup.findByText(/Armed\. Fire within (10|9)s/)).toBeInTheDocument()
      expect(fireEmergencyStopHardStopMock).not.toHaveBeenCalled()
      fireEvent.click(popup.getByRole('button', { name: 'Fire hard stop' }))
      expect(fireEmergencyStopHardStopMock).toHaveBeenCalledExactlyOnceWith('token-1')
      expect(await popup.findByText('main-player')).toBeInTheDocument()
    })

    it('fires the hard stop while a stop is still pending, and shows the hard stop outcome', async () => {
      let settleStop: (value: typeof STOPPED) => void = () => {}
      emergencyStopMock.mockReturnValue(new Promise((resolve) => { settleStop = resolve }))
      armEmergencyStopHardStopMock.mockResolvedValue({ serverTime: '2026-08-28T21:07:00Z', armToken: 'token-2', expiresAt: new Date(Date.now() + 10_000).toISOString() })
      fireEmergencyStopHardStopMock.mockResolvedValue(STOPPED)
      const bar = renderBar()
      fireEvent.click(bar.getByRole('button', { name: 'Emergency stop' }))
      fireEvent.click(within(screen.getByRole('dialog', { name: 'Stop every configured FPP instance now?' })).getByRole('button', { name: 'Stop' }))
      const popup = within(await screen.findByRole('dialog', { name: 'Emergency stop' }))
      fireEvent.click(popup.getByRole('button', { name: 'Arm hard stop' }))
      await popup.findByText(/Armed\. Fire within/)
      fireEvent.click(popup.getByRole('button', { name: 'Fire hard stop' }))
      expect(fireEmergencyStopHardStopMock).toHaveBeenCalledExactlyOnceWith('token-2')
      expect(await popup.findByText('main-player')).toBeInTheDocument()
      await act(async () => settleStop({ ...STOPPED, noInstancesConfigured: true }))
      expect(popup.getByText('main-player')).toBeInTheDocument()
    })

    it('drops the arm on Cancel and on closing the popup, without firing', async () => {
      armEmergencyStopHardStopMock.mockResolvedValue({ serverTime: '2026-08-28T21:07:00Z', armToken: 'token-1', expiresAt: new Date(Date.now() + 10_000).toISOString() })
      const bar = renderBar()
      fireEvent.click(bar.getByRole('button', { name: 'More emergency stop levels' }))
      let popup = within(screen.getByRole('dialog', { name: 'Emergency stop' }))
      fireEvent.click(popup.getByRole('button', { name: 'Arm hard stop' }))
      await popup.findByText(/Armed\. Fire within/)
      fireEvent.click(popup.getByRole('button', { name: 'Cancel' }))
      expect(popup.queryByText(/Armed\. Fire within/)).not.toBeInTheDocument()
      expect(popup.getByRole('button', { name: 'Fire hard stop' })).toBeDisabled()

      fireEvent.click(popup.getByRole('button', { name: 'Arm hard stop' }))
      await popup.findByText(/Armed\. Fire within/)
      fireEvent.click(popup.getByRole('button', { name: 'Close' }))
      fireEvent.click(bar.getByRole('button', { name: 'More emergency stop levels' }))
      popup = within(screen.getByRole('dialog', { name: 'Emergency stop' }))
      expect(popup.queryByText(/Armed\. Fire within/)).not.toBeInTheDocument()
      expect(popup.getByRole('button', { name: 'Fire hard stop' })).toBeDisabled()
      expect(fireEmergencyStopHardStopMock).not.toHaveBeenCalled()
    })

    it('posts the level 2 stop from the popup', async () => {
      emergencyStopPowerDownMock.mockResolvedValue({ ...STOPPED, nightSession: { present: false } })
      const bar = renderBar()
      fireEvent.click(bar.getByRole('button', { name: 'More emergency stop levels' }))
      const popup = within(screen.getByRole('dialog', { name: 'Emergency stop' }))
      fireEvent.click(popup.getByRole('button', { name: 'Stop and power down' }))
      expect(emergencyStopPowerDownMock).not.toHaveBeenCalled()
      const confirm = within(screen.getByRole('dialog', { name: 'Stop and power down now?' }))
      fireEvent.click(confirm.getByRole('button', { name: 'Cancel' }))
      expect(emergencyStopPowerDownMock).not.toHaveBeenCalled()
      fireEvent.click(popup.getByRole('button', { name: 'Stop and power down' }))
      fireEvent.click(within(screen.getByRole('dialog', { name: 'Stop and power down now?' })).getByRole('button', { name: 'Stop and power down' }))
      expect(emergencyStopPowerDownMock).toHaveBeenCalledTimes(1)
      expect(await popup.findByText('No night session was active.')).toBeInTheDocument()
    })

    it.each([{ present: false }, { present: true, sessionId: 'night-1' }])('shows a failed night hold when the step reports %o', async (step) => {
      const error = 'Night session hold failed and another show may start. Run End session.'
      emergencyStopPowerDownMock.mockResolvedValue({ ...STOPPED, nightSession: { ...step, error } })
      const bar = renderBar()
      fireEvent.click(bar.getByRole('button', { name: 'More emergency stop levels' }))
      const popup = within(screen.getByRole('dialog', { name: 'Emergency stop' }))
      fireEvent.click(popup.getByRole('button', { name: 'Stop and power down' }))
      fireEvent.click(within(screen.getByRole('dialog', { name: 'Stop and power down now?' })).getByRole('button', { name: 'Stop and power down' }))
      const notice = (await popup.findByText(error)).closest('.sm-notice')
      expect(notice).toHaveClass('sm-notice--bad')
      expect(popup.queryByText(/No night session was active|Night session:/)).toBeNull()
    })

    it('shows the history a completed stop could not save', async () => {
      const reason = "The night's history does not show how this show ended. Check the disk space on the coordinator."
      emergencyStopPowerDownMock.mockResolvedValue({ ...STOPPED, nightSession: { present: true, outcome: 'applied', reason } })
      const bar = renderBar()
      fireEvent.click(bar.getByRole('button', { name: 'More emergency stop levels' }))
      const popup = within(screen.getByRole('dialog', { name: 'Emergency stop' }))
      fireEvent.click(popup.getByRole('button', { name: 'Stop and power down' }))
      fireEvent.click(within(screen.getByRole('dialog', { name: 'Stop and power down now?' })).getByRole('button', { name: 'Stop and power down' }))
      expect(await popup.findByText(reason)).toBeInTheDocument()
      expect(popup.getByText('Night session: applied.')).toBeInTheDocument()
    })

    it('says why it is unavailable, in the confirm and in the popup, without the scope', () => {
      const reason = /admin does not include "show:emergencystop:invoke"/
      const bar = renderBar(['config:write'])
      fireEvent.click(bar.getByRole('button', { name: 'Emergency stop' }))
      const confirm = within(screen.getByRole('dialog', { name: 'Stop every configured FPP instance now?' }))
      expect(confirm.getByText(reason)).toBeInTheDocument()
      expect(confirm.getByRole('button', { name: 'Stop' })).toBeDisabled()
      fireEvent.click(confirm.getByRole('button', { name: 'Cancel' }))

      fireEvent.click(bar.getByRole('button', { name: 'More emergency stop levels' }))
      const popup = within(screen.getByRole('dialog', { name: 'Emergency stop' }))
      expect(popup.getByText(reason)).toBeInTheDocument()
      for (const name of ['Stop and power down', 'Arm hard stop', 'Fire hard stop']) {
        expect(popup.getByRole('button', { name })).toBeDisabled()
      }
      expect(emergencyStopMock).not.toHaveBeenCalled()
    })

    it('marks both bar buttons disabled with the reason as their title without the scope, and still opens them', () => {
      const bar = renderBar(['config:write'])
      for (const name of ['Emergency stop', 'More emergency stop levels']) {
        const button = bar.getByRole('button', { name })
        expect(button).toHaveAttribute('aria-disabled', 'true')
        expect(button).toHaveAttribute('title', expect.stringMatching(/does not include "show:emergencystop:invoke"/))
      }
      fireEvent.click(bar.getByRole('button', { name: 'Emergency stop' }))
      expect(screen.getByRole('dialog', { name: 'Stop every configured FPP instance now?' })).toBeInTheDocument()
    })

    it('leaves both bar buttons enabled with the scope', () => {
      const bar = renderBar()
      for (const name of ['Emergency stop', 'More emergency stop levels']) {
        expect(bar.getByRole('button', { name })).not.toHaveAttribute('aria-disabled')
      }
    })

    it('keeps both buttons on the bar at phone width', () => {
      vi.stubGlobal('matchMedia', (query: string) => ({ matches: /max-width/.test(query), media: query, addEventListener: () => {}, removeEventListener: () => {} }))
      const bar = renderBar()
      expect(bar.getByRole('button', { name: 'Emergency stop' })).toBeInTheDocument()
      expect(bar.getByRole('button', { name: 'More emergency stop levels' })).toBeInTheDocument()
    })
  })

  it('lists the not-found table’s old addresses, grouped as the mock draws them', () => {
    renderShell({}, '/wherever')
    expect(screen.getByText('/nodes · /fpp · /resolume')).toBeInTheDocument()
    expect(screen.getByText('/events · /audit')).toBeInTheDocument()
    expect(screen.getByText('/actions · /macros')).toBeInTheDocument()
    expect(screen.getByText('/config/show/…/cues')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Shows › Automation' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Shows › Cues' })).toBeInTheDocument()
  })

  describe('the show pill and mode badge stay quiet while signed out', () => {
    it('reads nothing and shows no failure text while signed out, bootstrap-required, or still loading', () => {
      for (const blindSession of [session({ authenticated: false }), session({ authenticated: false, bootstrapRequired: true }), null]) {
        cleanup()
        renderShell({ session: blindSession })
        expect(getShowActiveMock).not.toHaveBeenCalled()
        expect(getShowModeConfigMock).not.toHaveBeenCalled()
        expect(screen.queryByText('Show not reported')).not.toBeInTheDocument()
        expect(screen.getAllByText('Show').length).toBeGreaterThan(0)
        expect(screen.getAllByText('Mode').length).toBeGreaterThan(0)
      }
    })

    it('issues the reads and renders the pill and badge only once the session authenticates', async () => {
      getShowActiveMock.mockResolvedValue(showActiveConfig('winter-2026'))
      getShowModeConfigMock.mockResolvedValue(showModeConfig({ pinned: false }))
      const { rerender } = renderShell({ session: session({ authenticated: false }) })
      expect(getShowActiveMock).not.toHaveBeenCalled()
      expect(getShowModeConfigMock).not.toHaveBeenCalled()

      rerender(
        <ModelContext.Provider value={{ ...initialModel(), session: authenticatedSession() }}>
          <MemoryRouter initialEntries={['/']}>
            <Routes>
              <Route path="/" element={<Layout />}>
                <Route path="*" element={<NotFound />} />
              </Route>
            </Routes>
          </MemoryRouter>
        </ModelContext.Provider>,
      )

      expect(await screen.findByRole('button', { name: /winter-2026/i })).toBeInTheDocument()
      expect(await screen.findByRole('button', { name: /^show$/i })).toBeInTheDocument()
      expect(getShowActiveMock).toHaveBeenCalledTimes(1)
      expect(getShowModeConfigMock).toHaveBeenCalledTimes(1)
    })
  })

  describe('D-020 the show pill popover', () => {
    it('opens even when current-runs is absent, using getShowActive as the source of truth', async () => {
      listConfigObjectsMock.mockResolvedValue({ objects: [] })
      getShowActiveMock.mockResolvedValue(showActiveConfig('winter-2026'))

      renderShell({ session: authenticatedSession(), currentRuns: null })

      const pill = await screen.findByRole('button', { name: /winter-2026/i })
      fireEvent.click(pill)
      expect(await screen.findByRole('dialog', { name: 'Choose show' })).toBeInTheDocument()
    })

    it('renders the unavailable label and opens nothing, stating the failure reason, only when getShowActive fails', async () => {
      getShowActiveMock.mockRejectedValue(new Error('coordinator unreachable'))

      renderShell({ session: authenticatedSession(), currentRuns: currentRuns('winter-2026') })

      expect(await screen.findByText('Show not reported')).toBeInTheDocument()
      expect(screen.getByText('coordinator unreachable')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /show/i })).not.toBeInTheDocument()
    })

    it('opens, lists shows with the current one marked, picks, applies, confirms, and sends the write', async () => {
      listConfigObjectsMock.mockResolvedValue({
        objects: [
          { id: 'winter-2026', label: 'Winter 2026', show: 'winter-2026', currentRevision: 1, updatedAt: '2026-08-01T00:00:00Z' },
          { id: 'halloween-2026', label: 'Halloween 2026', show: 'halloween-2026', currentRevision: 1, updatedAt: '2026-08-01T00:00:00Z' },
        ],
      })
      getShowActiveMock.mockResolvedValue(showActiveConfig('winter-2026'))
      putShowActiveMock.mockResolvedValue(showActiveConfig('halloween-2026', 4))
      const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)

      renderShell({ session: authenticatedSession(), currentRuns: currentRuns('winter-2026') })
      fireEvent.click(await screen.findByRole('button', { name: /winter-2026/i }))

      const dialog = await screen.findByRole('dialog', { name: 'Choose show' })
      const current = await screen.findByText('Winter 2026')
      expect(current.closest('button')).toHaveTextContent('Current')

      fireEvent.click(screen.getByText('Halloween 2026'))
      const apply = screen.getByRole('button', { name: /^apply$/i })
      await waitFor(() => expect(apply).not.toBeDisabled())
      fireEvent.click(apply)

      expect(confirmSpy).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('halloween-2026'))
      expect(confirmSpy.mock.calls[0]?.[0]).toContain('winter-2026')
      await waitFor(() => expect(putShowActiveMock).toHaveBeenCalledExactlyOnceWith({ show: 'halloween-2026' }))
      await waitFor(() => expect(dialog).not.toBeInTheDocument())
    })

    it('sends nothing when the confirm is cancelled', async () => {
      listConfigObjectsMock.mockResolvedValue({
        objects: [
          { id: 'winter-2026', label: 'Winter 2026', show: 'winter-2026', currentRevision: 1, updatedAt: '2026-08-01T00:00:00Z' },
          { id: 'halloween-2026', label: 'Halloween 2026', show: 'halloween-2026', currentRevision: 1, updatedAt: '2026-08-01T00:00:00Z' },
        ],
      })
      getShowActiveMock.mockResolvedValue(showActiveConfig('winter-2026'))
      const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)

      renderShell({ session: authenticatedSession(), currentRuns: currentRuns('winter-2026') })
      fireEvent.click(await screen.findByRole('button', { name: /winter-2026/i }))
      await screen.findByText('Halloween 2026')
      fireEvent.click(screen.getByText('Halloween 2026'))
      const apply = screen.getByRole('button', { name: /^apply$/i })
      await waitFor(() => expect(apply).not.toBeDisabled())
      fireEvent.click(apply)

      expect(confirmSpy).toHaveBeenCalledTimes(1)
      expect(putShowActiveMock).not.toHaveBeenCalled()
      expect(screen.getByRole('dialog', { name: 'Choose show' })).toBeInTheDocument()
    })

    it('closes on Escape', async () => {
      listConfigObjectsMock.mockResolvedValue({
        objects: [{ id: 'winter-2026', label: 'Winter 2026', show: 'winter-2026', currentRevision: 1, updatedAt: '2026-08-01T00:00:00Z' }],
      })
      getShowActiveMock.mockResolvedValue(showActiveConfig('winter-2026'))

      renderShell({ session: authenticatedSession(), currentRuns: currentRuns('winter-2026') })
      fireEvent.click(await screen.findByRole('button', { name: /winter-2026/i }))
      const dialog = await screen.findByRole('dialog', { name: 'Choose show' })
      fireEvent.keyDown(dialog, { key: 'Escape' })
      expect(screen.queryByRole('dialog', { name: 'Choose show' })).not.toBeInTheDocument()
    })

    it('renders the scope-denied reason and keeps Apply disabled when config:write is missing', async () => {
      listConfigObjectsMock.mockResolvedValue({
        objects: [
          { id: 'winter-2026', label: 'Winter 2026', show: 'winter-2026', currentRevision: 1, updatedAt: '2026-08-01T00:00:00Z' },
          { id: 'halloween-2026', label: 'Halloween 2026', show: 'halloween-2026', currentRevision: 1, updatedAt: '2026-08-01T00:00:00Z' },
        ],
      })
      getShowActiveMock.mockResolvedValue(showActiveConfig('winter-2026'))

      renderShell({ session: authenticatedSession({ scopes: [] }), currentRuns: currentRuns('winter-2026') })
      fireEvent.click(await screen.findByRole('button', { name: /winter-2026/i }))
      await screen.findByText('Halloween 2026')
      fireEvent.click(screen.getByText('Halloween 2026'))

      expect(screen.getByText(/does not include "config:write"/)).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /^apply$/i })).toBeDisabled()
    })
  })

  describe('D-020 the mode badge popover', () => {
    it('opens, picks the other mode, applies, confirms, and sends the write', async () => {
      getShowModeConfigMock.mockResolvedValue(showModeConfig({ pinned: false }))
      putShowModeConfigMock.mockResolvedValue({ ...showModeConfig({ pinned: false }), payload: { mode: 'program' }, revision: 3 })
      const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)

      renderShell({ session: authenticatedSession() })
      const badge = await screen.findByRole('button', { name: /^show$/i })
      fireEvent.click(badge)

      const dialog = await screen.findByRole('dialog', { name: 'Choose mode' })
      fireEvent.click(screen.getByText('Program mode'))
      fireEvent.click(screen.getByRole('button', { name: /^apply$/i }))

      expect(confirmSpy).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('Program mode'))
      await waitFor(() => expect(putShowModeConfigMock).toHaveBeenCalledExactlyOnceWith({ mode: 'program' }))
      await waitFor(() => expect(dialog).not.toBeInTheDocument())
    })

    it('names the leaving-show-mode warning in the confirm during a live cycle, and sends nothing when cancelled', async () => {
      getShowModeConfigMock.mockResolvedValue(showModeConfig({ pinned: false }))
      getCurrentNightSessionMock.mockResolvedValue({ serverTime: '2026-09-01T00:00:00Z', session: { state: 'live', cycle: 3 } })
      const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)

      renderShell({ session: authenticatedSession() })
      const badge = await screen.findByRole('button', { name: /^show$/i })
      fireEvent.click(badge)
      await screen.findByRole('dialog', { name: 'Choose mode' })
      fireEvent.click(screen.getByText('Program mode'))
      // Nothing on the page shows the night session was read; a cancelled confirm sends nothing, so Apply is pressed until it was.
      await waitFor(() => {
        fireEvent.click(screen.getByRole('button', { name: /^apply$/i }))
        expect(confirmSpy.mock.lastCall?.[0]).toContain('Switching to Program mode now is allowed, but it stops treating the audience as present.')
      })
      expect(putShowModeConfigMock).not.toHaveBeenCalled()
    })
  })

  describe('ADR-053 the weather delay banner', () => {
    it('stays off the page while no delay is active', async () => {
      renderShell({ session: authenticatedSession() })
      await waitFor(() => expect(getWeatherDelayStateMock).toHaveBeenCalled())
      expect(screen.queryByText('Weather delay')).not.toBeInTheDocument()
    })

    it('shows kind, elapsed time and who started it, and resumes on one press', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:06:00Z',
        active: true,
        kind: 'delay',
        startedAt: '2026-09-01T00:00:00Z',
        startedBy: 'operator-a',
        revision: 4,
      })
      resumeFromWeatherDelayMock.mockResolvedValue({
        kind: 'resume',
        idempotencyKey: 'k1',
        active: false,
        revision: 5,
        targets: [],
      })

      renderShell({ session: authenticatedSession({ scopes: ['config:write', 'show:weatherdelay:resume'] }) })
      await screen.findByText('Weather delay')
      expect(screen.getByText(/Started by operator-a/)).toBeInTheDocument()

      getWeatherDelayStateMock.mockResolvedValue({ serverTime: '2026-09-01T00:06:05Z', active: false, revision: 5 })
      fireEvent.click(screen.getByRole('button', { name: /^resume$/i }))
      await waitFor(() => expect(resumeFromWeatherDelayMock).toHaveBeenCalledTimes(1))
      await waitFor(() => expect(screen.queryByText('Weather delay')).not.toBeInTheDocument())
    })

    it('offers Clear cancellation, not Resume, while the night is cancelled for weather, and no Cancel night button', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:06:00Z',
        active: true,
        kind: 'cancelNight',
        startedAt: '2026-09-01T00:00:00Z',
        startedBy: 'operator-a',
        revision: 2,
      })

      renderShell({ session: authenticatedSession() })
      await screen.findByText('Night cancelled for weather')
      expect(screen.getByRole('button', { name: /^clear cancellation$/i })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /^cancel night$/i })).not.toBeInTheDocument()
    })

    it('leaves the banner up and shows the refused message on a resume 403', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:06:00Z',
        active: true,
        kind: 'delay',
        startedAt: '2026-09-01T00:00:00Z',
        startedBy: 'operator-a',
        revision: 4,
      })
      resumeFromWeatherDelayMock.mockRejectedValue(new ApiError('This principal cannot resume a weather delay.', 403))

      renderShell({ session: authenticatedSession({ scopes: ['config:write', 'show:weatherdelay:resume'] }) })
      await screen.findByText('Weather delay')
      fireEvent.click(screen.getByRole('button', { name: /^resume$/i }))

      await screen.findByText('This principal cannot resume a weather delay.')
      expect(screen.getByText('Weather delay')).toBeInTheDocument()
    })

    it('says the state is unknown when the read fails, rather than showing nothing', async () => {
      getWeatherDelayStateMock.mockRejectedValue(new ApiError('Coordinator unreachable.', 503))
      renderShell({ session: authenticatedSession() })
      await screen.findByText('Weather delay state unknown')
      expect(screen.getByText('Coordinator unreachable.')).toBeInTheDocument()
    })

    it.each([
      { scopes: ['show:weatherdelay:invoke'], fact: 'This account is not allowed to read the weather delay state, but Start and Cancel night still work.' },
      { scopes: ['show:macro:run'], fact: 'This account is not allowed to read the weather delay state.' },
    ])('says the account may not read the state when the read is refused, holding $scopes', async ({ scopes, fact }) => {
      getWeatherDelayStateMock.mockRejectedValue(new ApiError('Permission required: observation:read. Ask an administrator to grant access.', 403))
      renderShell({ session: authenticatedSession({ scopes }) })
      await screen.findByText('Weather delay state not shown')
      expect(screen.getByText(`${fact} Ask an administrator for an account that can read it.`)).toBeInTheDocument()
      expect(screen.queryByText('Weather delay state unknown')).not.toBeInTheDocument()
      expect(screen.queryByText(/Check the connection/)).not.toBeInTheDocument()
    })

    it('keeps an active banner up when a later read fails, and refreshes when the tab is seen again', async () => {
      getWeatherDelayStateMock.mockResolvedValue(ACTIVE_DELAY)
      renderShell({ session: authenticatedSession() })
      await screen.findByText('Weather delay')

      getWeatherDelayStateMock.mockRejectedValue(new ApiError('Coordinator unreachable.', 503))
      document.dispatchEvent(new window.Event('visibilitychange'))
      await screen.findByText(/Weather delay status may be outdated/)
      expect(screen.getByText('Weather delay')).toBeInTheDocument()
    })

    it('ignores a slow read that answers after a newer one', async () => {
      getWeatherDelayStateMock.mockResolvedValue(ACTIVE_DELAY)
      renderShell({ session: authenticatedSession() })
      await screen.findByText('Weather delay')

      let answerSlow: (value: unknown) => void = () => {}
      getWeatherDelayStateMock.mockReturnValueOnce(new Promise((resolve) => (answerSlow = resolve)))
      window.dispatchEvent(new window.Event('focus'))
      getWeatherDelayStateMock.mockResolvedValue({ serverTime: '2026-09-01T00:06:05Z', active: false, revision: 5 })
      window.dispatchEvent(new window.Event('focus'))
      await waitFor(() => expect(screen.queryByText('Weather delay')).not.toBeInTheDocument())

      answerSlow(ACTIVE_DELAY)
      await new Promise((resolve) => setTimeout(resolve, 0))
      expect(screen.queryByText('Weather delay')).not.toBeInTheDocument()
    })

    it('refreshes on a weatherDelay.changed event even when a newer event arrived with it', async () => {
      const base = { session: authenticatedSession(), events: [recordedEvent(1, 'control_plane')] }
      const view = renderShell(base)
      await waitFor(() => expect(getWeatherDelayStateMock).toHaveBeenCalled())
      const calls = getWeatherDelayStateMock.mock.calls.length

      getWeatherDelayStateMock.mockResolvedValue(ACTIVE_DELAY)
      view.rerender(shellTree({ ...base, events: [recordedEvent(3, 'control_plane'), recordedEvent(2, 'weatherDelay.changed'), ...base.events] }))
      await screen.findByText('Weather delay')
      expect(getWeatherDelayStateMock.mock.calls.length).toBeGreaterThan(calls)
    })

    it('refreshes on a first-class weatherDelay.changed stream frame', async () => {
      const base = { session: authenticatedSession() }
      const view = renderShell(base)
      await waitFor(() => expect(getWeatherDelayStateMock).toHaveBeenCalled())

      getWeatherDelayStateMock.mockResolvedValue(ACTIVE_DELAY)
      view.rerender(shellTree({ ...base, weatherDelayFrames: 1 }))
      await screen.findByText('Weather delay')
    })

    it('shows a confirmed-dark group and a not-dark group with its member reasons, verbatim', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        ...ACTIVE_DELAY,
        powerGroups: [
          { id: 'stage', label: 'Stage lighting', confirmedDark: true, since: '2026-09-01T00:01:50Z', members: [] },
          {
            id: 'projection',
            label: 'Projection',
            confirmedDark: false,
            members: [{ kind: 'resolume', id: 'proj-01', dark: false, reason: 'A layer is still producing output.' }],
          },
        ],
      })

      renderShell({ session: authenticatedSession(), serverTime: '2026-09-01T00:06:00Z', serverTimeReceivedAt: Date.now() })
      await screen.findByText('Weather delay')
      expect(screen.getByText('Stage lighting')).toBeInTheDocument()
      expect(screen.getByText('Confirmed dark for 4 m')).toBeInTheDocument()
      expect(screen.getByText('Projection')).toBeInTheDocument()
      expect(screen.getByText('Not dark')).toBeInTheDocument()
      expect(screen.getByText('A layer is still producing output.')).toBeInTheDocument()
    })

    it('stops showing a group as confirmed dark once a later read fails', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        ...ACTIVE_DELAY,
        powerGroups: [{ id: 'stage', label: 'Stage lighting', confirmedDark: true, since: '2026-09-01T00:01:50Z', members: [] }],
      })
      renderShell({ session: authenticatedSession() })
      await screen.findByText(/Confirmed dark/)

      getWeatherDelayStateMock.mockRejectedValue(new ApiError('Coordinator unreachable.', 503))
      document.dispatchEvent(new window.Event('visibilitychange'))
      await screen.findByText(/Weather delay status may be outdated/)
      expect(screen.getByText('Stage lighting')).toBeInTheDocument()
      expect(screen.queryByText(/Confirmed dark/)).not.toBeInTheDocument()
      expect(screen.getByText('Dark not confirmed, could not refresh')).toBeInTheDocument()
    })

    it('shows how long a group has been dark off the server clock, never a time in the future', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        ...ACTIVE_DELAY,
        powerGroups: [
          { id: 'stage', label: 'Stage lighting', confirmedDark: true, since: '2026-09-01T00:01:50Z', members: [] },
          { id: 'trees', label: 'Trees', confirmedDark: true, since: '2026-09-01T00:06:01Z', members: [] },
        ],
      })
      renderShell({ session: authenticatedSession(), serverTime: '2026-09-01T00:06:00Z', serverTimeReceivedAt: Date.now() })
      await screen.findByText('Confirmed dark for 4 m')
      expect(screen.getByText('Confirmed dark for 0.0 s')).toBeInTheDocument()
      expect(screen.queryByText(/future/)).not.toBeInTheDocument()
    })

    it('renders no power-group section when none are configured', async () => {
      getWeatherDelayStateMock.mockResolvedValue({ ...ACTIVE_DELAY, powerGroups: [] })
      renderShell({ session: authenticatedSession() })
      await screen.findByText('Weather delay')
      expect(screen.queryByText('Not dark')).not.toBeInTheDocument()
    })

    it('shows a distinct held-players banner, with the resume button, when no delay is active', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:06:00Z',
        active: false,
        revision: 6,
        heldPlayers: [{ instanceId: 'fpp-01', message: 'FPP fpp-01 is held dark from an earlier weather delay. Resume to open its gate.' }],
      })
      resumeFromWeatherDelayMock.mockResolvedValue({ kind: 'resume', idempotencyKey: 'k1', active: false, revision: 7, targets: [] })

      renderShell({ session: authenticatedSession({ scopes: ['show:weatherdelay:resume'] }) })
      await screen.findByText('Players held dark')
      expect(screen.getByText(/FPP fpp-01 is held dark from an earlier weather delay/)).toBeInTheDocument()
      expect(screen.queryByText('Weather delay')).not.toBeInTheDocument()

      fireEvent.click(screen.getByRole('button', { name: /^resume$/i }))
      await waitFor(() => expect(resumeFromWeatherDelayMock).toHaveBeenCalledTimes(1))
    })

    it('renders no banner when heldPlayers is empty and no delay is active', async () => {
      getWeatherDelayStateMock.mockResolvedValue({ serverTime: '2026-09-01T00:06:00Z', active: false, revision: 6, heldPlayers: [] })
      renderShell({ session: authenticatedSession() })
      await waitFor(() => expect(getWeatherDelayStateMock).toHaveBeenCalled())
      expect(screen.queryByText('Players held dark')).not.toBeInTheDocument()
      expect(screen.queryByText('Weather delay')).not.toBeInTheDocument()
    })
  })

  describe('ADR-053 decision 12 the pending trigger question', () => {
    const PENDING_DELAY_QUESTION = {
      id: 'q1',
      source: 'nws',
      reason: 'A severe thunderstorm warning is in effect.',
      question: 'delay' as const,
      defaultAction: 'delay' as const,
      askedAt: '2026-09-01T00:05:40Z',
      deadline: '2026-09-01T00:06:10Z',
    }

    function decideSession() {
      return authenticatedSession({ scopes: ['config:write', 'show:weatherdelay:decide'] })
    }

    it('shows the reason verbatim, what happens when it runs out, and a countdown that advances toward the deadline', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      const base = { session: authenticatedSession(), serverTime: '2026-09-01T00:05:48Z' }
      const view = renderShell(base)
      await screen.findByText('A severe thunderstorm warning is in effect.')
      expect(screen.getByText('A weather delay starts when the countdown expires.')).toBeInTheDocument()
      expect(screen.getByText('0:22 left')).toBeInTheDocument()

      view.rerender(shellTree({ ...base, serverTime: '2026-09-01T00:06:05Z' }))
      await screen.findByText('0:05 left')
    })

    it('advances the countdown on its own second by second, and clamps it at zero past the deadline', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      vi.useFakeTimers({ shouldAdvanceTime: true, now: new Date('2026-09-01T00:05:48Z') })
      try {
        renderShell({ session: authenticatedSession(), serverTime: '2026-09-01T00:05:48Z', serverTimeReceivedAt: Date.now() })
        await screen.findByText('0:22 left')

        await act(async () => {
          await vi.advanceTimersByTimeAsync(3_000)
        })
        expect(screen.getByText('0:19 left')).toBeInTheDocument()

        await act(async () => {
          await vi.advanceTimersByTimeAsync(60_000)
        })
        expect(screen.getByText('0:00 left')).toBeInTheDocument()
      } finally {
        vi.useRealTimers()
      }
    })

    it('does not offer Cancel night for a plain delay question while no delay is active', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      renderShell({ session: decideSession(), serverTime: '2026-09-01T00:05:48Z' })
      await screen.findByText('A severe thunderstorm warning is in effect.')
      expect(screen.getByRole('button', { name: /^start weather delay$/i })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /^cancel night$/i })).not.toBeInTheDocument()
    })

    it('refuses every answer without show:weatherdelay:decide, and leaves the banner Cancel night on invoke', async () => {
      getWeatherDelayStateMock.mockResolvedValue({ ...ACTIVE_DELAY, pendingDecision: PENDING_DELAY_QUESTION })
      renderShell({
        session: authenticatedSession({ scopes: ['config:write', 'show:weatherdelay:invoke'] }),
        serverTime: '2026-09-01T00:05:48Z',
      })
      await screen.findByText('A severe thunderstorm warning is in effect.')
      const start = screen.getByRole('button', { name: /^start weather delay$/i })
      expect(start).toBeDisabled()
      expect(start).toHaveAttribute('title', expect.stringContaining('show:weatherdelay:decide'))
      expect(screen.getByRole('button', { name: /^dismiss$/i })).toBeDisabled()
      const cancels = screen.getAllByRole('button', { name: /^cancel night$/i })
      expect(cancels.filter((button) => !(button as HTMLButtonElement).disabled)).toHaveLength(1)
    })

    it('sends exactly one matching answer for each of Start weather delay, Cancel night and Dismiss', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: { ...PENDING_DELAY_QUESTION, question: 'delayOrCancel' as const },
      })
      answerWeatherDelayDecisionMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:50Z',
        answer: 'delay',
        result: { kind: 'start', idempotencyKey: 'k1', active: true, revision: 2, targets: [] },
      })

      renderShell({ session: decideSession(), serverTime: '2026-09-01T00:05:48Z' })
      await screen.findByText('A severe thunderstorm warning is in effect.')

      fireEvent.click(screen.getByRole('button', { name: /^start weather delay$/i }))
      await waitFor(() => expect(answerWeatherDelayDecisionMock).toHaveBeenCalledTimes(1))
      expect(answerWeatherDelayDecisionMock).toHaveBeenCalledWith('q1', 'delay')

      await waitFor(() => expect(screen.getByRole('button', { name: /^cancel night$/i })).toBeEnabled())
      fireEvent.click(screen.getByRole('button', { name: /^cancel night$/i }))
      await waitFor(() => expect(answerWeatherDelayDecisionMock).toHaveBeenCalledTimes(2))
      expect(answerWeatherDelayDecisionMock).toHaveBeenNthCalledWith(2, 'q1', 'cancelNight')

      await waitFor(() => expect(screen.getByRole('button', { name: /^dismiss$/i })).toBeEnabled())
      fireEvent.click(screen.getByRole('button', { name: /^dismiss$/i }))
      await waitFor(() => expect(answerWeatherDelayDecisionMock).toHaveBeenCalledTimes(3))
      expect(answerWeatherDelayDecisionMock).toHaveBeenNthCalledWith(3, 'q1', 'dismiss')
    })

    it('offers Cancel night from a plain "delay" question once a delay is already active, without hiding Resume', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        ...ACTIVE_DELAY,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      renderShell({
        session: authenticatedSession({ scopes: ['config:write', 'show:weatherdelay:resume', 'show:weatherdelay:invoke'] }),
        serverTime: '2026-09-01T00:05:48Z',
      })
      await screen.findByText('Weather delay')
      await screen.findByText('A severe thunderstorm warning is in effect.')
      expect(screen.getByRole('button', { name: /^resume$/i })).toBeInTheDocument()
      expect(screen.getAllByRole('button', { name: /^cancel night$/i })).toHaveLength(2)
    })

    it('shows the coordinator refusal verbatim, and the message-only expired-question response verbatim', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      answerWeatherDelayDecisionMock.mockRejectedValueOnce(new ApiError('This principal cannot answer a weather trigger question.', 403))
      renderShell({ session: decideSession(), serverTime: '2026-09-01T00:05:48Z' })
      await screen.findByText('A severe thunderstorm warning is in effect.')

      fireEvent.click(screen.getByRole('button', { name: /^start weather delay$/i }))
      await screen.findByText('This principal cannot answer a weather trigger question.')

      answerWeatherDelayDecisionMock.mockResolvedValueOnce({
        serverTime: '2026-09-01T00:05:52Z',
        answer: 'delay',
        message: 'This question already expired. Nothing was changed.',
      })
      fireEvent.click(screen.getByRole('button', { name: /^start weather delay$/i }))
      await screen.findByText('This question already expired. Nothing was changed.')
    })

    it('keeps the question up with a note when a later read fails, rather than hiding it', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      renderShell({ session: authenticatedSession(), serverTime: '2026-09-01T00:05:48Z' })
      await screen.findByText('A severe thunderstorm warning is in effect.')

      getWeatherDelayStateMock.mockRejectedValue(new ApiError('Coordinator unreachable.', 503))
      document.dispatchEvent(new window.Event('visibilitychange'))
      await screen.findByText(/Weather decision may be outdated/)
      expect(screen.getByText('A severe thunderstorm warning is in effect.')).toBeInTheDocument()
    })

    it('stops offering answers, and can be cleared, once the coordinator no longer reports the question', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      answerWeatherDelayDecisionMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:52Z',
        answer: 'delay',
        message: 'This question already expired. Nothing was changed.',
      })
      getWeatherDelayStateMock.mockResolvedValueOnce({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      renderShell({ session: decideSession(), serverTime: '2026-09-01T00:05:48Z' })
      await screen.findByText('A severe thunderstorm warning is in effect.')

      getWeatherDelayStateMock.mockResolvedValue({ serverTime: '2026-09-01T00:05:52Z', active: false, revision: 2 })
      fireEvent.click(screen.getByRole('button', { name: /^start weather delay$/i }))
      await screen.findByText('This question already expired. Nothing was changed.')

      await waitFor(() => expect(screen.queryByRole('button', { name: /^start weather delay$/i })).not.toBeInTheDocument())
      fireEvent.click(screen.getByRole('button', { name: /^dismiss$/i }))
      await waitFor(() => expect(screen.queryByText('A severe thunderstorm warning is in effect.')).not.toBeInTheDocument())
      expect(answerWeatherDelayDecisionMock).toHaveBeenCalledTimes(1)
    })

    it('does not carry one question\u2019s refusal onto the next question', async () => {
      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:05:48Z',
        active: false,
        revision: 1,
        pendingDecision: PENDING_DELAY_QUESTION,
      })
      answerWeatherDelayDecisionMock.mockRejectedValue(new ApiError('This principal cannot answer a weather trigger question.', 403))
      renderShell({ session: decideSession(), serverTime: '2026-09-01T00:05:48Z' })
      await screen.findByText('A severe thunderstorm warning is in effect.')

      fireEvent.click(screen.getByRole('button', { name: /^start weather delay$/i }))
      await screen.findByText('This principal cannot answer a weather trigger question.')

      getWeatherDelayStateMock.mockResolvedValue({
        serverTime: '2026-09-01T00:07:00Z',
        active: false,
        revision: 3,
        pendingDecision: { ...PENDING_DELAY_QUESTION, id: 'q2', reason: 'Lightning was reported 6 miles away.' },
      })
      document.dispatchEvent(new window.Event('visibilitychange'))
      await screen.findByText('Lightning was reported 6 miles away.')
      expect(screen.queryByText('This principal cannot answer a weather trigger question.')).not.toBeInTheDocument()
    })

    it('says a pending question could not be verified when the very first read fails', async () => {
      getWeatherDelayStateMock.mockRejectedValue(new ApiError('Coordinator unreachable.', 503))
      renderShell({ session: authenticatedSession() })
      await screen.findByText('Weather delay state unknown')
      expect(screen.getByText(/whether a trigger question is pending/)).toBeInTheDocument()
    })
  })
})

/* The old design is gone only when it is unreachable and a test says so. */
function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const full = path.join(dir, name)
    if (statSync(full).isDirectory()) return name === 'generated' ? [] : sourceFiles(full)
    return /\.(tsx?|css)$/.test(name) ? [full] : []
  })
}

describe('the rail drawer below 1100px', () => {
  // jsdom applies no stylesheet, so these read the rules the drawer depends on.
  const css = readFileSync(path.resolve(__dirname, '../kit/styles/shell.css'), 'utf8')
  const drawerQuery = css.slice(css.lastIndexOf('@media (max-width: 1100px)'))
  const rule = (selector: string) => {
    const start = drawerQuery.indexOf(`${selector} {`)
    if (start === -1) throw new Error(`no ${selector} rule in the 1100px query`)
    return drawerQuery.slice(start, drawerQuery.indexOf('}', start))
  }

  it('takes a closed drawer out of the tab order, and puts an open one back', () => {
    expect(rule('.sm-rail')).toMatch(/visibility:\s*hidden/)
    expect(rule(".sm-rail[data-open='true']")).toMatch(/visibility:\s*visible/)
  })

  it('scrolls inside a viewport shorter than the drawer, so the footer stays reachable', () => {
    expect(rule('.sm-rail')).toMatch(/max-height:\s*calc\(100vh - var\(--chrome-h\) - 1px\)/)
    expect(rule('.sm-rail')).toMatch(/overflow-y:\s*auto/)
    expect(rule('.sm-rail > *')).toMatch(/flex-shrink:\s*0/)
  })
})

describe('the old design system', () => {
  const src = path.join(__dirname, '..')
  const files = sourceFiles(src)

  it('has no views, components or styles directory left', () => {
    const dirs = readdirSync(src).filter((name) => statSync(path.join(src, name)).isDirectory())
    expect(dirs).not.toContain('views')
    expect(dirs).not.toContain('components')
    expect(dirs).not.toContain('styles')
  })

  it('is imported by no file: every stylesheet import points into the kit', () => {
    const offenders = files.filter((file) => {
      const source = readFileSync(file, 'utf8')
      return [...source.matchAll(/(?:@import\s+|from\s+)['"]([^'"]+\.css)['"]/g)].some(
        (match) => !(match[1] ?? '').includes('kit/styles') && !(match[1] ?? '').startsWith('./'),
      )
    })
    expect(offenders).toEqual([])
  })
})
