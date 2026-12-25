import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, PROBLEM_TYPE, type FPPInstance, type Model, type NightSessionState } from '../api'
import { initialModel } from '../api/domain'
import { NO_AUDIO_PLAN, makeCurrentRuns, makeNode, makeResolumeInstance } from '../api/test-support/fixtures'
import { ModelContext } from '../app/ModelContext'
import { ShowNight } from './ShowNight'
import { ShowsNightSession } from './ShowsNightSession'
import { cycleRail, evidenceReadouts, nextTransition, nightRail, runOfShow } from './showNightModel'

const stubs = vi.hoisted(() => ({
  dispatchNightCommand: (() => Promise.resolve({})) as (...args: never[]) => Promise<unknown>,
  getNightSessionActiveConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putNightSessionActiveConfig: (() => Promise.resolve({})) as (...args: never[]) => Promise<unknown>,
  getNightSessionActiveConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listConfigObjects: (() => Promise.resolve({ serverTime: '', kind: 'night.session', objects: [] })) as (
    ...args: never[]
  ) => Promise<unknown>,
  getNightSessionConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putNightSessionConfig: (() => Promise.resolve({})) as (...args: never[]) => Promise<unknown>,
  deleteNightSessionConfig: (() => Promise.resolve(undefined)) as (...args: never[]) => Promise<unknown>,
  listAssets: (() => Promise.resolve({ serverTime: '', assets: [] })) as (...args: never[]) => Promise<unknown>,
  listFPPPlaylistDefinitions: (() => Promise.resolve({ serverTime: '', definitions: [] })) as (...args: never[]) => Promise<unknown>,
  getShowAction: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowSurface: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getResolumeInstancesConfig: (() => Promise.resolve({ payload: { instances: [] } })) as (...args: never[]) => Promise<unknown>,
  getShow: (() =>
    Promise.resolve({
      serverTime: '',
      kind: 'show',
      id: 'winter-ridge-2026',
      revision: 1,
      payload: { name: 'Winter Ridge 2026', notes: '' },
      updatedAt: '',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    })) as (...args: never[]) => Promise<unknown>,
}))

function commandResponse(command: string, outcome: 'applied' | 'idempotent_no_op' = 'applied', attributionDegraded = false) {
  return { serverTime: '2026-08-28T21:07:00Z', command: { command, outcome, attributionDegraded }, session: {} }
}

function activeConfigResponse(session: string, overrides: Record<string, unknown> = {}) {
  return {
    serverTime: '2026-08-28T21:07:00Z',
    kind: 'night.session.active',
    id: 'night.session.active',
    revision: 3,
    payload: { session },
    updatedAt: '2026-08-28T16:00:00Z',
    createdByPrincipalId: 'p',
    createdByPrincipalName: 'erbartos',
    source: 'api',
    ...overrides,
  }
}

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    getCurrentNightSession: () => new Promise(() => {}),
    getSitePowerConfig: () => Promise.resolve({ serverTime: '', kind: 'show.sitepower', revision: 1, updatedAt: '', createdByPrincipalId: null, createdByPrincipalName: null, source: 'api', payload: { shutdownSequences: [{ id: 'fm', label: 'FM transmitter', steps: [{ delayMs: 1 }] }, { id: 'projectors', label: 'Projectors', steps: [{ delayMs: 1 }] }], powerOnActions: [] } }),
    dispatchNightCommand: (...args: never[]) => stubs.dispatchNightCommand(...args),
    getNightSessionActiveConfig: (...args: never[]) => stubs.getNightSessionActiveConfig(...args),
    putNightSessionActiveConfig: (...args: never[]) => stubs.putNightSessionActiveConfig(...args),
    getNightSessionActiveConfigRevisions: (...args: never[]) => stubs.getNightSessionActiveConfigRevisions(...args),
    listConfigObjects: (...args: never[]) => stubs.listConfigObjects(...args),
    getNightSessionConfig: (...args: never[]) => stubs.getNightSessionConfig(...args),
    putNightSessionConfig: (...args: never[]) => stubs.putNightSessionConfig(...args),
    deleteNightSessionConfig: (...args: never[]) => stubs.deleteNightSessionConfig(...args),
    listAssets: (...args: never[]) => stubs.listAssets(...args),
    listFPPPlaylistDefinitions: (...args: never[]) => stubs.listFPPPlaylistDefinitions(...args),
    getShowAction: (...args: never[]) => stubs.getShowAction(...args),
    getShowSurface: (...args: never[]) => stubs.getShowSurface(...args),
    getResolumeInstancesConfig: (...args: never[]) => stubs.getResolumeInstancesConfig(...args),
    getShow: (...args: never[]) => stubs.getShow(...args),
  }
})

function session(overrides: Partial<NightSessionState> = {}): NightSessionState {
  return {
    id: 'winter-ridge-night',
    configObjectId: 'night.session/winter-ridge',
    configRevision: 4,
    state: 'live',
    stateLabel: 'Show running',
    stateEnteredAt: '2026-08-28T21:02:22Z',
    cycle: 3,
    finalShowRequested: false,
    finalShowRequestedAt: null,
    admissionClosed: false,
    admissionClosedAt: null,
    shutdownIntent: '',
    armedShowId: 'winter-ridge-2026',
    showCommitted: true,
    readiness: { state: 'recorded', reason: '', outcome: 'ready', completedAt: '2026-08-28T16:28:00Z', sameEpoch: false, fresh: false, checks: [] },
    powerPhase: { state: 'recorded', reason: 'Garage projector never reported on.' },
    transition: { state: 'recorded', reason: 'Enter-show transition completed.' },
    boundary: { state: 'none', expectedAt: null, reason: 'no boundary is armed for the current state' },
    cues: { state: 'recorded', reason: '', cues: [] },
    backgroundAudio: { plan: NO_AUDIO_PLAN, state: 'recorded', reason: 'Ducked to -18 dB.', steps: [], nodesNotPlaying: [] },
    degraded: false,
    attributionDegraded: false,
    authorization: { state: 'recorded', reason: '', principalName: 'erbartos', command: 'start-night', recordedAt: '2026-08-28T21:02:14Z' },
    updatedAt: '2026-08-28T21:07:00Z',
    ...overrides,
  } as unknown as NightSessionState
}

const cue = (over: Record<string, unknown>) =>
  ({ name: 'Step', phase: 'enterResting', role: 'Resolume', action: 'blackout', actionRevision: 8, state: 'not_dispatched', dispatchedAt: null, resolvedAt: null, ...over }) as never

function renderScreen(model: Partial<Model>) {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter>
        <ShowNight />
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

/** The definition-authoring inspector: Codex moved it into the Shows workspace's Night session tab. */
function renderDefinitions(model: Partial<Model>, showId = 'winter-ridge') {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter initialEntries={[`/shows/${showId}/night-session`]}>
        <Routes>
          <Route path="/shows/:id/night-session" element={<ShowsNightSession />} />
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

describe('Show Night', () => {
  afterEach(() => {
    cleanup()
    stubs.getNightSessionActiveConfig = () => new Promise(() => {})
    stubs.putNightSessionActiveConfig = () => Promise.resolve({})
    stubs.listConfigObjects = () => Promise.resolve({ serverTime: '', kind: 'night.session', objects: [] })
    stubs.getNightSessionConfig = () => new Promise(() => {})
    stubs.putNightSessionConfig = () => Promise.resolve({})
    stubs.deleteNightSessionConfig = () => Promise.resolve(undefined)
    stubs.getShow = () =>
      Promise.resolve({
        serverTime: '',
        kind: 'show',
        id: 'winter-ridge-2026',
        revision: 1,
        payload: { name: 'Winter Ridge 2026', notes: '' },
        updatedAt: '',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
      })
  })

  it('says the session has not reported rather than showing a cycle it does not know', () => {
    renderScreen({ nightSession: null })
    expect(screen.getByText('The night session has not reported yet')).toBeInTheDocument()
    expect(screen.queryByText(/Cycle \d of the night/)).not.toBeInTheDocument()
  })

  it('keeps activation on Show Night but moves definition authoring to the Show workspace', () => {
    renderScreen({ nightSession: session() })
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual([
      'Lifecycle commands',
      'Status',
      'Outputs',
      'Run of Show',
      'Background Audio Record',
    ])
    expect(screen.getByRole('button', { name: 'Activate definition' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Night session definitions' })).not.toBeInTheDocument()
  })

  it('offers Run readiness only from the lifecycle cell and the Evidence link, not a page-header button', () => {
    renderScreen({ nightSession: session(), session: allowedSession })
    expect(screen.getAllByRole('button', { name: 'Run readiness' })).toHaveLength(1)
    const pageHead = screen.getByRole('link', { name: 'Edit definition' }).closest('.sm-page__head') as HTMLElement
    expect(within(pageHead).queryByRole('button', { name: 'Run readiness' })).not.toBeInTheDocument()
  })

  it('titles the page with the cycle the session reports', () => {
    renderScreen({ nightSession: session({ cycle: 3 }) })
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Cycle 3 of the night')
  })

  it('says which held FPP player the night is waiting on, in the coordinator\'s own words', () => {
    const message = 'This player is running the show from its fallback program. The coordinator starts no Cues for it until the playlist ends.'
    renderScreen({
      nightSession: session({
        state: 'live',
        fallbackHold: { fppInstanceId: 'fpp-main', fppInstanceUuid: 'u-1', reason: 'running-from-fallback', message },
      }),
    })
    const notice = screen.getByRole('status')
    expect(notice).toHaveTextContent('The night is waiting because FPP fpp-main is held.')
    expect(notice).toHaveTextContent(message)
  })

  it('shows no hold notice when no player is held', () => {
    renderScreen({ nightSession: session({ state: 'live' }) })
    expect(screen.queryByText(/The night is not advancing/)).toBeNull()
  })

  it('gives an armed step a settled state, not the never-collected one', () => {
    const steps = runOfShow(session({ cues: { state: 'recorded', reason: '', cues: [cue({})] } } as never))
    expect(steps[0]?.state).toBe('Waiting')
    expect(steps[0]?.tone).toBe('pending')
    expect(steps[0]?.tone).not.toBe('unknown')
  })

  it('treats unconfirmable as unavailable, not as a failure', () => {
    const steps = runOfShow(
      session({ cues: { state: 'recorded', reason: '', cues: [cue({ state: 'resolved', outcome: 'unconfirmable' })] } } as never),
    )
    expect(steps[0]?.tone).toBe('pending')
  })

  it('marks a refused step as a failure with its reason', () => {
    const steps = runOfShow(
      session({
        cues: { state: 'recorded', reason: '', cues: [cue({ state: 'resolved', outcome: 'refused', reason: 'no route to host' })] },
      } as never),
    )
    expect(steps[0]?.tone).toBe('bad')
    expect(steps[0]?.resolved).toBe('no route to host')
  })

  it('never reads "recorded" as a health verdict', () => {
    const readouts = evidenceReadouts(session(), '2026-08-28T21:07:00Z')
    const power = readouts.find((entry) => entry.key === 'power')
    expect(power?.label).toBe('Power phase')
    expect(power?.tone).not.toBe('good')
  })

  it('says an earlier-epoch readiness is gated, with both reasons', () => {
    const readouts = evidenceReadouts(session(), '2026-08-28T21:07:00Z')
    const readiness = readouts.find((entry) => entry.key === 'readiness')
    expect(readiness?.tone).toBe('warn')
    expect(readiness?.facts.join(' ')).toContain('before the last prepare')
    expect(readiness?.facts.join(' ')).toContain('no longer fresh')
  })

  it('renders a real word for ready_with_warnings, never the literal string "undefined"', () => {
    const readouts = evidenceReadouts(
      session({ readiness: { state: 'recorded', reason: '', outcome: 'ready_with_warnings', outcomeLabel: 'Passed with a warning', completedAt: '2026-08-28T16:28:00Z', sameEpoch: true, fresh: true, checks: [] } }),
      '2026-08-28T21:07:00Z',
    )
    const readiness = readouts.find((entry) => entry.key === 'readiness')
    expect(readiness?.facts.join(' ')).not.toContain('undefined')
    expect(readiness?.facts.join(' ')).toMatch(/warning/i)
  })

  it('says a degraded attribution never clears', () => {
    const readouts = evidenceReadouts(session({ attributionDegraded: true }), '2026-08-28T21:07:00Z')
    const attribution = readouts.find((entry) => entry.key === 'attribution')
    expect(attribution?.tone).toBe('bad')
    expect(attribution?.facts.join(' ')).toContain('no user recorded')
  })

  it('makes the boundary unknown when the observed position is stale', () => {
    const instance = {
      instanceId: 'main',
      observations: [{ signal: 'fpp.position.remaining.seconds', value: 111, state: 'stale', resource: { kind: 'fpp', id: 'main' } }],
    } as unknown as FPPInstance
    const next = nextTransition({ ...initialModel(), fpp: [instance] })
    expect(next.known).toBe(false)
    if (!next.known) expect(next.reason).toContain('Next transition time unknown')
  })

  it('reads the countdown from fpp.position.remaining.seconds directly, not derived from seconds_played', () => {
    // Real capture (fppd_status_playing.json): seconds_elapsed 8, seconds_played 8,
    // seconds_remaining 111. total - elapsed with seconds_played would always read 0.
    const instance = {
      instanceId: 'main',
      observations: [{ signal: 'fpp.position.remaining.seconds', value: 111, state: 'current', resource: { kind: 'fpp', id: 'main' } }],
    } as unknown as FPPInstance
    const next = nextTransition({ ...initialModel(), fpp: [instance] })
    expect(next.known).toBe(true)
    if (next.known) expect(next.remainingSeconds).toBe(111)
  })

  const knownPositionInstance = {
    instanceId: 'main',
    observations: [{ signal: 'fpp.position.remaining.seconds', value: 111, state: 'current', resource: { kind: 'fpp', id: 'main' } }],
  } as unknown as FPPInstance

  it('shows only the countdown for an armed boundary, not a second headline or its derivation', () => {
    renderScreen({
      nightSession: session({
        boundary: { state: 'armed', expectedAt: '2026-08-28T21:10:00Z', reason: 'derived from millisecond-precision position' },
        cues: { state: 'recorded', reason: '', cues: [] },
      }),
      fpp: [knownPositionInstance],
    })
    const boundary = document.querySelector('.sm-nownext__boundary') as HTMLElement
    expect(within(boundary).queryByText(/^Next transition armed for /)).not.toBeInTheDocument()
    expect(within(boundary).queryByText('derived from millisecond-precision position')).not.toBeInTheDocument()
    expect(screen.queryByText('No Transition Step is armed')).not.toBeInTheDocument()
  })

  it('shows nothing about the boundary when live playback carries no boundary at all', () => {
    renderScreen({
      nightSession: session({
        state: 'live',
        boundary: { state: 'none', expectedAt: null, reason: 'no boundary is armed for the current state' },
        cues: { state: 'recorded', reason: '', cues: [] },
      }),
      fpp: [knownPositionInstance],
    })
    expect(screen.queryByText('No transition for this purpose')).not.toBeInTheDocument()
    expect(screen.queryByText(/^Next transition armed/)).not.toBeInTheDocument()
  })

  it('shows the per-cue armed count as its own line when cues exist', () => {
    renderScreen({
      nightSession: session({
        boundary: { state: 'armed', expectedAt: '2026-08-28T21:10:00Z', reason: 'derived from millisecond-precision position' },
        cues: { state: 'recorded', reason: '', cues: [cue({}), cue({ name: 'Second' })] },
      }),
      fpp: [knownPositionInstance],
    })
    const boundary = document.querySelector('.sm-nownext__boundary') as HTMLElement
    expect(within(boundary).getByText('2 cues waiting this cycle')).toBeInTheDocument()
  })

  it('shows Unknown for a stale FPP position without repeating the armed boundary beneath it', () => {
    const staleInstance = {
      instanceId: 'main',
      observations: [{ signal: 'fpp.position.remaining.seconds', value: 111, state: 'stale', resource: { kind: 'fpp', id: 'main' } }],
    } as unknown as FPPInstance
    renderScreen({
      nightSession: session({
        boundary: { state: 'armed', expectedAt: '2026-08-28T21:10:00Z', reason: 'derived from millisecond-precision position' },
        cues: { state: 'recorded', reason: '', cues: [] },
      }),
      fpp: [staleInstance],
    })
    expect(screen.getByText('Unknown')).toBeInTheDocument()
    const boundary = document.querySelector('.sm-nownext__boundary') as HTMLElement
    expect(within(boundary).queryByText(/^Next transition armed for /)).not.toBeInTheDocument()
  })

  it('renders each earlier cycle from its finished-cycle record, and the live one for the current cycle', () => {
    const rail = nightRail(
      session({
        cycle: 3,
        state: 'live',
        finishedCycles: [
          { cycle: 1, startedAt: '2026-08-28T18:00:00Z', endedAt: '2026-08-28T19:00:00Z', outcome: 'completed' },
          { cycle: 2, startedAt: '2026-08-28T19:10:00Z', endedAt: '2026-08-28T19:40:00Z', outcome: 'stopped', reason: 'Operator ended the cycle.' },
        ],
      }),
    )
    const cycleSteps = rail.filter((step) => step.key.startsWith('cycle-'))
    expect(cycleSteps.map((step) => step.key)).toEqual(['cycle-1', 'cycle-2', 'cycle-3'])
    expect(cycleSteps[0]?.status).toBe('done')
    expect(cycleSteps[0]?.detail).toBe('Complete')
    expect(cycleSteps[1]?.status).toBe('stopped')
    expect(cycleSteps[1]?.detail).toBe('Stopped')
    expect(cycleSteps[1]?.title).toBe('Check the coordinator log for cycle 2.')
    expect(cycleSteps[2]?.status).toBe('now')
    expect(cycleSteps[2]?.detail).toBe('Show running')
  })

  it('renders every finished-cycle outcome, including an earlier cycle with no record at all', () => {
    const rail = nightRail(
      session({
        cycle: 5,
        state: 'live',
        finishedCycles: [
          { cycle: 1, startedAt: '2026-08-28T18:00:00Z', endedAt: '2026-08-28T19:00:00Z', outcome: 'completed' },
          { cycle: 2, startedAt: '2026-08-28T19:10:00Z', endedAt: '2026-08-28T19:40:00Z', outcome: 'stopped', reason: 'Operator ended the cycle.' },
          {
            cycle: 3,
            startedAt: '2026-08-28T19:50:00Z',
            endedAt: '2026-08-28T20:20:00Z',
            outcome: 'interrupted',
            reason: 'The player restarted mid-show and the night returned to resting.',
          },
          { cycle: 4, startedAt: '2026-08-28T20:30:00Z', endedAt: '2026-08-28T21:00:00Z', outcome: 'unknown', reason: 'The coordinator could not determine how this cycle ended.' },
          // cycle 5 has no finished-cycle record: it is the session's currently open cycle.
        ],
      }),
    )
    const cycleSteps = rail.filter((step) => step.key.startsWith('cycle-'))
    expect(cycleSteps[0]).toMatchObject({ status: 'done', detail: 'Complete' })
    expect(cycleSteps[1]).toMatchObject({ status: 'stopped', detail: 'Stopped' })
    expect(cycleSteps[2]).toMatchObject({ status: 'error', detail: 'Interrupted' })
    expect(cycleSteps[3]).toMatchObject({ status: 'unknown', detail: 'Unconfirmed', title: 'Check the coordinator log for cycle 4.' })
    expect(cycleSteps[4]).toMatchObject({ status: 'now' })
  })

  it('reads an earlier cycle absent from finishedCycles as not recorded, never as not wired', () => {
    const rail = nightRail(session({ cycle: 3, state: 'live', finishedCycles: [] }))
    const cycleSteps = rail.filter((step) => step.key.startsWith('cycle-'))
    expect(cycleSteps[0]).toMatchObject({ status: 'unknown', detail: 'Not recorded' })
    expect(cycleSteps[1]).toMatchObject({ status: 'unknown', detail: 'Not recorded' })
    expect(rail.some((step) => step.status === 'notWired')).toBe(false)
  })

  it('renders the complete timeline without adding a banner that is absent from the approved layout', () => {
    renderScreen({
      nightSession: session({
        cycle: 3,
        state: 'live',
        finishedCycles: [
          { cycle: 1, startedAt: '2026-08-28T18:00:00Z', endedAt: '2026-08-28T19:00:00Z', outcome: 'completed' },
        ],
      }),
    })
    expect(screen.queryByText('The night timeline does nothing yet.')).not.toBeInTheDocument()
    expect(screen.getByText('Preshow')).toBeInTheDocument()
    expect(screen.getByText('Cycle 1')).toBeInTheDocument()
    expect(screen.getByText('Complete')).toBeInTheDocument()
  })

  const allowedSessionBase = {
    serverTime: '2026-08-28T21:07:00Z',
    authenticated: true,
    principal: { id: 'p', name: 'op', role: 'operator', disabled: false },
    session: null,
    credentialForm: 'session',
    scopes: ['night:command'],
    scopesState: 'current',
    bootstrapRequired: false,
  }
  const allowedSession = allowedSessionBase as never
  const configWriteSession = { ...allowedSessionBase, scopes: ['config:write'] } as never

  it('shows a Refused chip, never an Accepted one, when a night command is refused', async () => {
    stubs.dispatchNightCommand = () => Promise.reject(new Error('no route to host'))
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'End session' }))
    expect(await screen.findByText('End session refused')).toBeInTheDocument()
    expect(screen.queryByText('Accepted')).not.toBeInTheDocument()
    expect(screen.getByText('no route to host')).toBeInTheDocument()
  })

  it('shows an Accepted chip, never a Refused one, when a night command is accepted', async () => {
    stubs.dispatchNightCommand = () => Promise.resolve(commandResponse('end-session', 'applied'))
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'End session' }))
    expect(await screen.findByText('Accepted')).toBeInTheDocument()
    expect(screen.queryByText(/refused/)).not.toBeInTheDocument()
  })

  it('shows Sent while a night command is on its way, before the coordinator answers', () => {
    stubs.dispatchNightCommand = () => new Promise(() => {})
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Run readiness' }))
    expect(screen.getByText('Sent')).toBeInTheDocument()
    expect(screen.getByText(/Readiness is running/)).toBeInTheDocument()
    expect(screen.queryByText('Accepted')).not.toBeInTheDocument()
  })

  it('replaces Sent with the readiness verdict once run-readiness finishes', async () => {
    let finish: (value: unknown) => void = () => {}
    stubs.dispatchNightCommand = () => new Promise((resolve) => { finish = resolve })
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Run readiness' }))
    expect(screen.getByText('Sent')).toBeInTheDocument()
    finish({
      ...commandResponse('run-readiness', 'applied'),
      session: session({ readiness: { state: 'recorded', reason: '', outcome: 'ready_with_warnings', outcomeLabel: 'Passed with a warning', completedAt: '2026-08-28T21:07:00Z', sameEpoch: true, fresh: true, checks: [] } }),
    })
    expect(await screen.findByText('Passed with a warning')).toBeInTheDocument()
    expect(screen.queryByText('Sent')).not.toBeInTheDocument()
    expect(screen.queryByText('Accepted')).not.toBeInTheDocument()
  })

  it('renders the three previously missing lifecycle commands, in the contract’s order', () => {
    renderScreen({ nightSession: session(), session: allowedSession })
    const names = ['Prepare site', 'Start preshow', 'Start night', 'Request final show', 'Fade out night', 'Power down presentation', 'End session']
    const buttons = screen.getAllByRole('button').filter((b) => names.includes(b.textContent ?? ''))
    expect(buttons.map((b) => b.textContent)).toEqual(names)
  })

  it('renders the lifecycle commands as one flat row in run order, with no group subheadings', () => {
    renderScreen({ nightSession: session(), session: allowedSession })
    const region = screen.getByRole('region', { name: 'Lifecycle commands' })
    expect(within(region).queryAllByRole('heading', { level: 3 })).toHaveLength(0)
    const order = ['Prepare site', 'Run readiness', 'Start preshow', 'Start night', 'Request final show', 'Fade out night', 'Power down presentation', 'End session']
    const buttons = within(region).getAllByRole('button').filter((b) => order.includes(b.textContent ?? ''))
    expect(buttons.map((b) => b.textContent)).toEqual(order)
  })

  it('cuts the per-command consequence lines in the dense lifecycle row', () => {
    renderScreen({ nightSession: session(), session: allowedSession })
    const region = screen.getByRole('region', { name: 'Lifecycle commands' })
    expect(within(region).queryByText(/Gets the site ready/)).not.toBeInTheDocument()
  })

  it('leaves a command enabled regardless of session.state: the contract publishes no valid-from-state table for any command', () => {
    renderScreen({ nightSession: session({ state: 'live' }), session: allowedSession })
    expect(screen.getByRole('button', { name: 'Start night' })).not.toBeDisabled()
  })

  it('reports idempotent_no_op distinguishably from applied', async () => {
    stubs.dispatchNightCommand = () => Promise.resolve(commandResponse('end-session', 'idempotent_no_op'))
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'End session' }))
    expect(await screen.findByText('No change')).toBeInTheDocument()
    expect(screen.queryByText('Accepted')).not.toBeInTheDocument()
    expect(screen.getByText(/changed nothing/)).toBeInTheDocument()
  })

  it('surfaces attributionDegraded on the reported outcome', async () => {
    stubs.dispatchNightCommand = () => Promise.resolve(commandResponse('end-session', 'applied', true))
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'End session' }))
    await screen.findByText('Accepted')
    expect(screen.getByText(/no user recorded/)).toBeInTheDocument()
  })

  it('sends skipEnterShowLead: true for start-night only when the late-start box is checked', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Start night' }))
    const dialog = screen.getByRole('dialog')
    fireEvent.click(within(dialog).getByLabelText(/Start the show now, without the lead-in/))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Start night' }))
    expect(calls[0]?.[3]).toBe(true)
  })

  it('sends no skipEnterShowLead field for start-night when the box is left unchecked', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Start night' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Start night' }))
    expect(calls[0]?.[3]).toBe(false)
  })

  it('never sends a skipEnterShowLead field for a command other than start-night', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'End session' }))
    expect(calls[0]?.[3]).toBeUndefined()
  })

  it('opens a confirm dialog for prepare-site with the stop-FPP choice checked, and sends the stop by default', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Prepare site' }))
    expect(calls).toHaveLength(0)
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByRole('checkbox', { name: /Stop playback on/ })).toBeChecked()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Prepare site' }))
    expect(calls[0]?.[0]).toBe('prepare-site')
    expect(calls[0]?.[4]).toBe(true)
  })

  it('sends prepare-site without the stop when the choice is unchecked, and sends nothing on cancel', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Prepare site' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }))
    expect(calls).toHaveLength(0)

    fireEvent.click(screen.getByRole('button', { name: 'Prepare site' }))
    const dialog = screen.getByRole('dialog')
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /Stop playback on/ }))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Prepare site' }))
    expect(calls[0]?.[4]).toBe(false)
  })

  it("names the night's own FPP players in the stop choice", async () => {
    stubs.getNightSessionActiveConfig = () => Promise.resolve(activeConfigResponse('winter-ridge'))
    stubs.getNightSessionConfig = () =>
      Promise.resolve({ payload: { resting: { fppInstanceId: 'main-player' }, showPlaylist: { fppInstanceId: 'barn-player' } } })
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Prepare site' }))
    expect(
      await within(screen.getByRole('dialog')).findByRole('checkbox', { name: /Stop playback on main-player and barn-player\./ }),
    ).toBeInTheDocument()
  })

  it('sends a fresh idempotency key on the press after a failed prepare-site', async () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return Promise.reject(new Error('request timed out'))
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    for (let press = 0; press < 2; press += 1) {
      fireEvent.click(screen.getByRole('button', { name: 'Prepare site' }))
      fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Prepare site' }))
      await screen.findByText('Prepare site refused')
    }
    expect(calls).toHaveLength(2)
    expect(calls[0]?.[1]).not.toBe(calls[1]?.[1])
  })

  it('never sends the stop choice for a command other than prepare-site', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'End session' }))
    expect(calls[0]?.[4]).toBeUndefined()
  })

  it('opens a confirm dialog for power down with Force unchecked, and sends no force by default', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Power down presentation' }))
    expect(calls).toHaveLength(0)
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByRole('checkbox', { name: 'Force' })).not.toBeChecked()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Power down' }))
    expect(calls[0]?.[0]).toBe('power-down-presentation')
    expect(calls[0]?.[5]).toBe(false)
  })

  it('sends force for power down only when Force is checked, sends nothing on cancel, and unchecks it for the next press', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Power down presentation' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }))
    expect(calls).toHaveLength(0)

    fireEvent.click(screen.getByRole('button', { name: 'Power down presentation' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('checkbox', { name: 'Force' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Power down' }))
    expect(calls[0]?.[5]).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: 'Power down presentation' }))
    expect(within(screen.getByRole('dialog')).getByRole('checkbox', { name: 'Force' })).not.toBeChecked()
  })

  it('never sends force for a command other than power down', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'End session' }))
    expect(calls[0]?.[5]).toBeUndefined()
  })

  it('reuses the same idempotencyKey across a double press of prepare-site', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls.push(args)
      return new Promise(() => {})
    }
    renderScreen({ nightSession: session({ id: '', state: 'inactive' }), session: allowedSession })
    for (let press = 0; press < 2; press += 1) {
      fireEvent.click(screen.getByRole('button', { name: 'Prepare site' }))
      fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Prepare site' }))
    }
    expect(calls).toHaveLength(2)
    expect(calls[0]?.[1]).toEqual(expect.any(String))
    expect(calls[0]?.[1]).toBe(calls[1]?.[1])
  })

  it('distinguishes night-not-ready from a plain refusal, and names the withheld reason verbatim', async () => {
    stubs.dispatchNightCommand = () =>
      Promise.reject(
        new ApiError('Withheld by interlock projector-cooldown: lamp above 40 °C.', 409, PROBLEM_TYPE.nightNotReady),
      )
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Power down presentation' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Power down' }))
    expect(await screen.findByText(/withheld$/)).toBeInTheDocument()
    expect(screen.getByText('Withheld by interlock projector-cooldown: lamp above 40 °C.')).toBeInTheDocument()
  })

  it('lists each blocking safety check on its own line, beside the one-line refusal', async () => {
    stubs.dispatchNightCommand = () =>
      Promise.reject(
        new ApiError('2 safety checks blocked Start night. Fix them, or retry with an override.', 409, PROBLEM_TYPE.nightNotReady, undefined, [
          { name: 'gate', reason: 'The gate is open.' },
          { name: 'cooldown', reason: 'The projector is still hot.' },
        ]),
      )
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Start night' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Start night' }))
    expect(await screen.findByText('Start night withheld')).toBeInTheDocument()
    expect(screen.getByText('2 safety checks blocked Start night. Fix them, or retry with an override.')).toBeInTheDocument()
    const blocked = screen.getByRole('list', { name: 'Safety checks that blocked this' })
    expect(within(blocked).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'gate · The gate is open.',
      'cooldown · The projector is still hot.',
    ])
  })

  it('shows what the coordinator said about an accepted command on its own line', async () => {
    stubs.dispatchNightCommand = () =>
      Promise.resolve({
        ...commandResponse('end-session', 'applied'),
        command: { command: 'end-session', outcome: 'applied', reason: 'Prepare site is done, and FPP was stopped.', attributionDegraded: false },
      } as never)
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'End session' }))
    expect(await screen.findByText('End session was accepted.')).toBeInTheDocument()
    expect(screen.getByText('Prepare site is done, and FPP was stopped.')).toBeInTheDocument()
  })

  it('distinguishes night-state-rejected from night-not-ready', async () => {
    stubs.dispatchNightCommand = () =>
      Promise.reject(new ApiError('start-night is not valid while live.', 409, PROBLEM_TYPE.nightStateRejected))
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Start night' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Start night' }))
    expect(await screen.findByText(/refused$/)).toBeInTheDocument()
    expect(screen.getByText('start-night is not valid while live.')).toBeInTheDocument()
    expect(screen.queryByText(/withheld$/)).not.toBeInTheDocument()
  })

  it('offers the end-session/prepare-site recovery recipe on night-ambiguous', async () => {
    stubs.dispatchNightCommand = () =>
      Promise.reject(new ApiError('This session is degraded.', 409, PROBLEM_TYPE.nightAmbiguous))
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Fade out night' }))
    expect(await screen.findByText(/refused$/)).toBeInTheDocument()
    expect(screen.getByText('This session is degraded.')).toBeInTheDocument()
    expect(screen.queryByText(/end-session|prepare-site/)).not.toBeInTheDocument()
  })

  it('reports the audit-unavailable 503 as not dispatched, not as a failure', async () => {
    stubs.dispatchNightCommand = () =>
      Promise.reject(
        new ApiError('The audit store could not be written.', 503, PROBLEM_TYPE.nightCommandRefusedAuditUnavailable),
      )
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Prepare site' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Prepare site' }))
    expect(await screen.findByText(/not sent$/)).toBeInTheDocument()
    expect(screen.getByText('The audit store could not be written.')).toBeInTheDocument()
    expect(screen.queryByText(/refused$/)).not.toBeInTheDocument()
  })

  it('offers an override retry only after night-not-ready, and only with night:override', async () => {
    stubs.dispatchNightCommand = () =>
      Promise.reject(new ApiError('Withheld by interlock projector-cooldown.', 409, PROBLEM_TYPE.nightNotReady, undefined, [{ name: 'projector-cooldown', reason: 'Hot.' }]))
    renderScreen({ nightSession: session(), session: allowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Power down presentation' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Power down' }))
    await screen.findByText(/withheld$/)
    expect(screen.queryByLabelText('Safety check')).not.toBeInTheDocument()
    expect(screen.getByText(/does not include "night:override"/)).toBeInTheDocument()
  })

  it('offers an override retry with night:override after night-not-ready, and rejects an empty reason', async () => {
    let calls = 0
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      calls += 1
      if (calls === 1) return Promise.reject(new ApiError('Withheld by interlock projector-cooldown.', 409, PROBLEM_TYPE.nightNotReady, undefined, [{ name: 'projector-cooldown', reason: 'Hot.' }]))
      return Promise.resolve(commandResponse(args[0] as string, 'applied'))
    }
    renderScreen({
      nightSession: session(),
      session: { ...allowedSessionBase, scopes: ['night:command', 'night:override'] } as never,
    })
    fireEvent.click(screen.getByRole('button', { name: 'Power down presentation' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Power down' }))
    await screen.findByText(/withheld$/)
    const ruleInput = screen.getByLabelText('Safety check')
    fireEvent.change(ruleInput, { target: { value: 'projector-cooldown' } })
    fireEvent.click(screen.getByRole('button', { name: 'Retry Power down presentation with override' }))
    expect(await screen.findByText('A reason is required to override a safety check.')).toBeInTheDocument()
    expect(calls).toBe(1)

    const reasonInput = screen.getByLabelText('Reason')
    fireEvent.change(reasonInput, { target: { value: 'Lamp confirmed cool by operator.' } })
    fireEvent.click(screen.getByRole('button', { name: 'Retry Power down presentation with override' }))
    expect(await screen.findByText('Accepted')).toBeInTheDocument()
    expect(calls).toBe(2)
  })

  const overrideSession = { ...allowedSessionBase, scopes: ['night:command', 'night:override'] } as never
  const startNight = () => {
    fireEvent.click(screen.getByRole('button', { name: 'Start night' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Start night' }))
  }

  /** Refuses with each list of blocking checks in turn, then accepts; returns the overrides each call carried. */
  async function renderBlocked(...refusals: string[][]) {
    const sent: unknown[] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      const names = refusals[sent.length]
      sent.push(args[2])
      if (names === undefined) return Promise.resolve(commandResponse(args[0] as string, 'applied'))
      return Promise.reject(new ApiError('Blocked.', 409, PROBLEM_TYPE.nightNotReady, undefined, names.map((name) => ({ name, reason: 'Not passed.' }))))
    }
    renderScreen({ nightSession: session(), session: { ...allowedSessionBase, scopes: ['night:command', 'night:override'] } as never })
    fireEvent.click(screen.getByRole('button', { name: 'Start night' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Start night' }))
    await screen.findByLabelText('Safety check')
    return sent
  }
  const retry = () => fireEvent.click(screen.getByRole('button', { name: 'Retry Start night with override' }))
  const giveReason = (value: string) => fireEvent.change(screen.getByLabelText('Reason'), { target: { value } })

  it('has the only blocking safety check already chosen, and sends its name unchanged', async () => {
    const sent = await renderBlocked(['gate'])
    expect(screen.getByLabelText('Safety check')).toHaveValue('gate')
    giveReason('Gate checked by hand.')
    retry()
    await screen.findByText('Accepted')
    expect(sent[1]).toEqual([{ rule: 'gate', reason: 'Gate checked by hand.' }])
  })

  it('asks which safety check to override when several blocked the command', async () => {
    const sent = await renderBlocked(['gate', 'cooldown'])
    const select = screen.getByLabelText<HTMLSelectElement>('Safety check')
    expect(Array.from(select.options).map((option) => option.textContent)).toEqual(['Select a safety check…', 'gate', 'cooldown'])
    expect(select).toHaveValue('')
    giveReason('Lamp is cool.')
    retry()
    expect(await screen.findByText('Choose the safety check to override.')).toBeInTheDocument()
    expect(sent).toHaveLength(1)
    fireEvent.change(select, { target: { value: 'cooldown' } })
    retry()
    await screen.findByText('Accepted')
    expect(sent[1]).toEqual([{ rule: 'cooldown', reason: 'Lamp is cool.' }])
  })

  it('does not carry a reason over to a different safety check after a second refusal', async () => {
    await renderBlocked(['gate'], ['cooldown'])
    giveReason('Gate checked by hand.')
    retry()
    await waitFor(() => expect(screen.getByLabelText('Safety check')).toHaveValue('cooldown'))
    expect(screen.getByLabelText('Reason')).toHaveValue('')
  })

  it('shows only the refusal, with no override form, when no safety check blocked the command', async () => {
    stubs.dispatchNightCommand = () => Promise.reject(new ApiError('Readiness has not run since the site was prepared. Run readiness.', 409, PROBLEM_TYPE.nightNotReady))
    renderScreen({ nightSession: session(), session: overrideSession })
    startNight()
    expect(await screen.findByText('Start night withheld')).toBeInTheDocument()
    expect(screen.getByText('Readiness has not run since the site was prepared. Run readiness.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Safety check')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Reason')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /with override/ })).not.toBeInTheDocument()
  })

  /** Two overridable checks that block `command`, answered as the coordinator does: a refusal names every check the request leaves uncovered. */
  function blockWithTwoChecks(command: string) {
    const sent: { command: string; overrides: { rule: string; reason: string }[] | undefined }[] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      const overrides = args[2] as { rule: string; reason: string }[] | undefined
      sent.push({ command: args[0] as string, overrides })
      const open = args[0] === command ? ['gate', 'cooldown'].filter((name) => !overrides?.some((o) => o.rule === name)) : []
      if (open.length === 0) return Promise.resolve(commandResponse(args[0] as string, 'applied'))
      return Promise.reject(new ApiError(`${open.length} blocked.`, 409, PROBLEM_TYPE.nightNotReady, undefined, open.map((name) => ({ name, reason: 'Not passed.' }))))
    }
    renderScreen({ nightSession: session(), session: overrideSession })
    return sent
  }
  const press = (label: string, confirm?: string) => {
    fireEvent.click(screen.getByRole('button', { name: label }))
    if (confirm !== undefined) fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: confirm }))
  }
  const overridden = () => within(screen.getByRole('list', { name: 'Safety checks you have overridden' })).getAllByRole('listitem').map((item) => item.textContent)
  const overrideGate = async (retryName: string) => {
    fireEvent.change(await screen.findByLabelText('Safety check'), { target: { value: 'gate' } })
    giveReason('Gate checked by hand.')
    fireEvent.click(screen.getByRole('button', { name: retryName }))
    await waitFor(() => expect(screen.getByLabelText('Safety check')).toHaveValue('cooldown'))
  }

  it.each([
    ['Start night', 'Start night', 'start-night'],
    ['Fade out night', undefined, 'fade-out-night'],
    ['Power down presentation', 'Power down', 'power-down-presentation'],
  ])('clears two safety checks that block %s by sending both overrides together', async (label, confirm, command) => {
    const sent = blockWithTwoChecks(command)
    press(label, confirm)
    const retryName = `Retry ${label} with override`
    await overrideGate(retryName)
    expect(overridden()).toEqual(['gate · Overridden: Gate checked by hand.'])
    expect(Array.from(screen.getByLabelText<HTMLSelectElement>('Safety check').options).map((o) => o.value)).toEqual(['', 'cooldown'])
    giveReason('Lamp is cool.')
    fireEvent.click(screen.getByRole('button', { name: retryName }))
    await screen.findByText('Accepted')
    expect(sent.map((call) => call.overrides)).toEqual([
      undefined,
      [{ rule: 'gate', reason: 'Gate checked by hand.' }],
      [{ rule: 'gate', reason: 'Gate checked by hand.' }, { rule: 'cooldown', reason: 'Lamp is cool.' }],
    ])
    expect(screen.queryByRole('list', { name: 'Safety checks you have overridden' })).not.toBeInTheDocument()

    press(label, confirm)
    await screen.findByLabelText('Safety check')
    expect(sent.at(-1)?.overrides).toBeUndefined()
    expect(screen.queryByRole('list', { name: 'Safety checks you have overridden' })).not.toBeInTheDocument()
  })

  it('keeps the overrides when the same command is pressed again, and drops them for another command', async () => {
    const sent = blockWithTwoChecks('start-night')
    startNight()
    await overrideGate('Retry Start night with override')
    startNight()
    await waitFor(() => expect(sent).toHaveLength(3))
    await screen.findByText('2 blocked.')
    expect(overridden()).toEqual(['gate · Overridden: Gate checked by hand.'])

    press('Fade out night')
    await screen.findByText('Accepted')
    startNight()
    await screen.findByText('2 blocked.')
    expect(screen.queryByRole('list', { name: 'Safety checks you have overridden' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Reason')).toHaveValue('')
  })

  it('offers a check again when its override did not clear it', async () => {
    await renderBlocked(['gate'], ['gate'])
    giveReason('Gate checked by hand.')
    retry()
    await waitFor(() => expect(screen.getByText('Blocked.')).toBeInTheDocument())
    expect(screen.getByLabelText('Safety check')).toHaveValue('gate')
    expect(screen.queryByRole('list', { name: 'Safety checks you have overridden' })).not.toBeInTheDocument()
  })

  it('retries with the kept overrides alone when they cover every check named', async () => {
    const sent = await renderBlocked(['gate', 'cooldown'], ['cooldown'], ['gate'])
    fireEvent.change(screen.getByLabelText('Safety check'), { target: { value: 'gate' } })
    giveReason('Gate checked by hand.')
    retry()
    await waitFor(() => expect(screen.getByLabelText('Safety check')).toHaveValue('cooldown'))
    startNight()
    await waitFor(() => expect(screen.queryByLabelText('Safety check')).not.toBeInTheDocument())
    retry()
    await screen.findByText('Accepted')
    expect(sent[3]).toEqual([{ rule: 'gate', reason: 'Gate checked by hand.' }])
  })

  it('keeps the full cycle skeleton visible before the repeating cycle begins', () => {
    const rail = cycleRail(session({ state: 'preshow' }), '2026-08-28T21:07:00Z')
    expect(rail).toHaveLength(5)
    expect(rail.map((step) => step.label)).toEqual(['Resting', 'To show', 'Live', 'To resting', 'Back to resting'])
    expect(rail.every((step) => step.status === 'ahead')).toBe(true)
  })

  it('does not invent cycle progress for another off-cycle state', () => {
    const rail = cycleRail(session({ state: 'fading-out' }), '2026-08-28T21:07:00Z')
    expect(rail).toHaveLength(5)
    expect(rail.slice(0, 4).every((step) => step.detail === 'not started')).toBe(true)
  })

  it('renders the four cycle phases and the return boundary for a state inside the cycle', () => {
    const rail = cycleRail(session({ state: 'live' }), '2026-08-28T21:07:00Z')
    expect(rail).toHaveLength(5)
    expect(rail.map((step) => step.label)).toEqual(['Resting', 'To show', 'Live', 'To resting', 'Back to resting'])
  })

  it('links Edit definition to the armed Show’s Night session tab', () => {
    renderScreen({ nightSession: session({ cycle: 1, armedShowId: 'halloween-2026' }) })
    expect(screen.getByRole('link', { name: 'Edit definition' })).toHaveAttribute('href', '/shows/halloween-2026/night-session')
  })

  it('keeps three structural cycle slots when the session is on cycle 1', () => {
    const rail = nightRail(session({ cycle: 1, state: 'live' }))
    const cycleSteps = rail.filter((step) => step.key.startsWith('cycle-'))
    expect(cycleSteps).toHaveLength(3)
    expect(cycleSteps[0]?.status).toBe('now')
    expect(rail.some((step) => step.status === 'notWired')).toBe(false)

    renderScreen({ nightSession: session({ cycle: 1, state: 'live' }) })
    expect(screen.queryByText('The night timeline does nothing yet.')).not.toBeInTheDocument()
    expect(screen.getByText('Cycle 3')).toBeInTheDocument()
    expect(screen.getAllByText('not started').length).toBeGreaterThan(0)
  })

  it('renders preshow and three cycle slots even when the coordinator reports cycle zero', () => {
    const rail = nightRail(session({ cycle: 0, state: 'inactive' }))
    expect(rail.slice(0, 4).map((step) => step.label)).toEqual(['Preshow', 'Cycle 1', 'Cycle 2', 'Cycle 3'])
    expect(rail.slice(0, 4).every((step) => step.detail === 'not started')).toBe(true)
  })

  it('renders every readiness check with its state and reason, including not_verifiable and not_configured', () => {
    renderScreen({
      nightSession: session({
        readiness: {
          state: 'recorded',
          reason: '',
          outcome: 'ready',
          completedAt: '2026-08-28T21:00:00Z',
          sameEpoch: true,
          fresh: true,
          checks: [
            { name: 'interlock:power-on:projector-cooldown', label: 'Safety check projector-cooldown for Power on', state: 'healthy', stateLabel: 'Passed', reasons: [], reason: '' },
            { name: 'interlock:power-on:garage-link', label: 'Safety check garage-link for Power on', state: 'failed', stateLabel: 'Failed', reasons: ['The garage link did not answer.', 'This blocks Power on.'], reason: 'The garage link did not answer. This blocks Power on.' },
            { name: 'audio-node:reachable', label: 'Audio node reachable', state: 'not_verifiable', stateLabel: 'Cannot be checked', reasons: ['No audio node is configured to verify.'], reason: 'No audio node is configured to verify.' },
            { name: 'resolume:composition', label: 'Resolume composition', state: 'not_configured', stateLabel: 'Not set up', reasons: [], reason: '' },
          ],
        },
      }),
    })
    expect(screen.getByText('Safety check projector-cooldown for Power on · Passed')).toBeInTheDocument()
    const failed = screen.getByRole('list', { name: 'Safety check garage-link for Power on · Failed' })
    expect(within(failed).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'The garage link did not answer.',
      'This blocks Power on.',
    ])
    expect(screen.getByText('Audio node reachable · Cannot be checked')).toBeInTheDocument()
    expect(screen.getByText('No audio node is configured to verify.')).toBeInTheDocument()
    expect(screen.getByText('Resolume composition · Not set up')).toBeInTheDocument()
    expect(screen.queryByText('No reason was recorded for this check.')).not.toBeInTheDocument()
    expect(screen.queryByText(/interlock:power-on/)).not.toBeInTheDocument()
  })

  it('offers the one matching night session on a failed show check and activates it', async () => {
    let calls: unknown[] = []
    stubs.putNightSessionActiveConfig = (...args: unknown[]) => {
      calls = args
      return Promise.resolve(activeConfigResponse('xmas-main-2026'))
    }
    const reason = 'Night session Halloween main loop plays Halloween 2026, not the selected show Christmas 2026. Choose one for Christmas 2026, then End session and Prepare site.'
    renderScreen({
      session: configWriteSession,
      nightSession: session({
        readiness: {
          state: 'recorded',
          reason: '',
          outcome: 'not_ready',
          completedAt: '2026-08-28T21:00:00Z',
          sameEpoch: true,
          fresh: true,
          checks: [
            {
              name: 'night-session-show',
              label: 'Night session for the selected show',
              state: 'failed',
              stateLabel: 'Failed',
              reasons: [reason],
              reason,
              nightSessionCandidate: { id: 'xmas-main-2026', label: 'Xmas main' },
            },
          ],
        },
      }),
    })
    expect(screen.getByText(reason)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Use Xmas main' }))
    expect(await screen.findByText(/Xmas main is now the active night session/)).toBeInTheDocument()
    expect(calls[0]).toEqual({ session: 'xmas-main-2026' })
    expect(screen.getByRole('button', { name: 'Use Xmas main' })).toBeDisabled()
  })

  it('offers no night session button when the failed show check names no single match', () => {
    const reason = 'Night session Halloween main loop plays Halloween 2026, not the selected show Christmas 2026. Choose one for Christmas 2026, then End session and Prepare site.'
    renderScreen({
      session: configWriteSession,
      nightSession: session({
        readiness: {
          state: 'recorded',
          reason: '',
          outcome: 'not_ready',
          completedAt: '2026-08-28T21:00:00Z',
          sameEpoch: true,
          fresh: true,
          checks: [{ name: 'night-session-show', label: 'Night session for the selected show', state: 'failed', stateLabel: 'Failed', reasons: [reason], reason }],
        },
      }),
    })
    expect(screen.getByText(reason)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Use / })).not.toBeInTheDocument()
  })

  it('says so honestly when readiness recorded no individual checks', () => {
    renderScreen({
      nightSession: session({
        readiness: {
          state: 'recorded',
          reason: '',
          outcome: 'ready',
          completedAt: '2026-08-28T21:00:00Z',
          sameEpoch: true,
          fresh: true,
          checks: [],
        },
      }),
    })
    expect(screen.getByText('No individual checks were recorded with this result.')).toBeInTheDocument()
  })

  it('offers "Run readiness again" inline next to a stale readiness verdict, reusing the same send path', async () => {
    stubs.dispatchNightCommand = () => new Promise(() => {})
    renderScreen({
      nightSession: session(),
      session: {
        serverTime: '2026-08-28T21:07:00Z',
        authenticated: true,
        principal: { id: 'p', name: 'op', role: 'operator', disabled: false },
        session: null,
        credentialForm: 'session',
        scopes: ['night:command'],
        scopesState: 'current',
        bootstrapRequired: false,
      } as never,
    })
    const inlineButtons = screen.getAllByRole('button', { name: 'Run readiness again' })
    expect(inlineButtons).toHaveLength(1)
    let dispatched: unknown[] = []
    stubs.dispatchNightCommand = (...args: unknown[]) => {
      dispatched = args
      return new Promise(() => {})
    }
    fireEvent.click(inlineButtons[0]!)
    expect(dispatched[0]).toBe('run-readiness')
  })

  it('does not offer "Run readiness again" when readiness is fresh, same-epoch, and ready', () => {
    renderScreen({
      nightSession: session({
        readiness: {
          state: 'recorded',
          reason: '',
          outcome: 'ready',
          completedAt: '2026-08-28T21:00:00Z',
          sameEpoch: true,
          fresh: true,
          checks: [],
        },
      }),
    })
    expect(screen.queryByRole('button', { name: 'Run readiness again' })).not.toBeInTheDocument()
  })

  it('names each speaker that is not playing the background music, with its reason, and clears when none are', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: {
          plan: NO_AUDIO_PLAN,
          state: 'recorded',
          reason: '',
          pinnedMaxGainDb: -18,
          nodesNotPlaying: [
            { nodeId: 'audio-02', reason: 'This speaker is no longer holding the background music this night started. The coordinator gives it the music again on its next check.' },
          ],
          steps: [],
        },
      }),
    })
    expect(screen.getByText('audio-02')).toBeInTheDocument()
    expect(screen.getByText('Not playing background audio')).toBeInTheDocument()
    expect(screen.getByText(/no longer holding the background music/)).toBeInTheDocument()
  })

  it('shows no absent-speaker strip while every configured speaker is playing the background music', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: { plan: NO_AUDIO_PLAN, state: 'recorded', reason: '', pinnedMaxGainDb: -18, nodesNotPlaying: [], steps: [] },
      }),
    })
    expect(screen.queryByText('Not playing background audio')).not.toBeInTheDocument()
  })

  it('renders background audio steps with their sequence, cue, kind, and state', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: {
          plan: NO_AUDIO_PLAN,
          state: 'recorded',
          reason: '',
          pinnedMaxGainDb: -18,
          nodesNotPlaying: [],
          steps: [
            {
              sequence: 'background',
              phase: 'enterShow',
              cueName: 'duck-bed',
              nodeId: 'audio-01',
              kind: 'gain',
              actionRevision: 4,
              state: 'resolved',
              outcome: 'confirmed',
              dispatchedAt: '2026-08-28T21:02:20Z',
              resolvedAt: '2026-08-28T21:02:21Z',
            },
            {
              sequence: 'announcement',
              phase: 'enterResting',
              cueName: 'welcome-back',
              nodeId: 'audio-01',
              kind: 'announcementStart',
              actionRevision: 1,
              state: 'resolved',
              outcome: 'refused',
              reason: 'No announcement asset configured.',
              dispatchedAt: '2026-08-28T21:02:25Z',
              resolvedAt: null,
            },
          ],
        },
      }),
    })
    expect(screen.getByText('Background')).toBeInTheDocument()
    expect(screen.getByText('duck-bed')).toBeInTheDocument()
    expect(screen.getByText('Gain')).toBeInTheDocument()
    expect(screen.getByText('Announcement')).toBeInTheDocument()
    expect(screen.getByText('welcome-back')).toBeInTheDocument()
    expect(screen.getByText('Announcement start')).toBeInTheDocument()
    expect(screen.getByText('No announcement asset configured.')).toBeInTheDocument()
    expect(screen.getAllByText('audio-01')).toHaveLength(2)
  })

  it('renders the node id per background audio step, including one addressed to a second node', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: {
          plan: NO_AUDIO_PLAN,
          state: 'recorded',
          reason: '',
          pinnedMaxGainDb: -18,
          nodesNotPlaying: [],
          steps: [
            {
              sequence: 'background',
              phase: 'enterShow',
              cueName: 'duck-bed',
              nodeId: 'audio-01',
              kind: 'gain',
              actionRevision: 4,
              state: 'resolved',
              outcome: 'confirmed',
              dispatchedAt: '2026-08-28T21:02:20Z',
              resolvedAt: '2026-08-28T21:02:21Z',
            },
            {
              sequence: 'background',
              phase: 'enterShow',
              cueName: 'duck-bed',
              nodeId: 'audio-zone-2',
              kind: 'gain',
              actionRevision: 4,
              state: 'resolved',
              outcome: 'confirmed',
              dispatchedAt: '2026-08-28T21:02:20Z',
              resolvedAt: '2026-08-28T21:02:21Z',
            },
          ],
        },
      }),
    })
    expect(screen.getByText('audio-01')).toBeInTheDocument()
    expect(screen.getByText('audio-zone-2')).toBeInTheDocument()
  })

  it('renders a step of kind announcementApply', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: {
          plan: NO_AUDIO_PLAN,
          state: 'recorded',
          reason: '',
          pinnedMaxGainDb: -18,
          nodesNotPlaying: [],
          steps: [
            {
              sequence: 'announcement',
              phase: 'enterShow',
              cueName: 'welcome',
              nodeId: 'audio-01',
              kind: 'announcementApply',
              actionRevision: 2,
              state: 'dispatched',
              dispatchedAt: '2026-08-28T21:02:20Z',
              resolvedAt: null,
            },
          ],
        },
      }),
    })
    expect(screen.getByText('Announcement apply')).toBeInTheDocument()
  })

  it('renders the pinned background-audio ceiling distinctly from the audio.settings config value', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: { plan: NO_AUDIO_PLAN, state: 'recorded', reason: '', pinnedMaxGainDb: -18, steps: [], nodesNotPlaying: [] },
      }),
    })
    expect(screen.getByText('Volume ceiling: -18 dB, fixed when the night started.')).toBeInTheDocument()
  })

  it('says so honestly when the pinned ceiling is null because nothing is configured', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: { plan: NO_AUDIO_PLAN, state: 'recorded', reason: 'No background audio is configured on the pinned revision.', pinnedMaxGainDb: null, steps: [], nodesNotPlaying: [] },
      }),
    })
    expect(screen.getByText('No background audio is configured on the pinned revision.')).toBeInTheDocument()
  })

  it('lists the planned background audio in order before the bed has started', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: {
          nodesNotPlaying: [],
          state: 'recorded',
          reason: '',
          steps: [],
          plan: {
            state: 'recorded',
            reason: '',
            configured: true,
            mediaPlaylist: 'porch-bed',
            repeat: 'playlist',
            resume: 'restart',
            itemTransition: 'crossfade',
            crossfadeMs: 2000,
            nodes: ['audio-01'],
            items: [
              { position: 1, itemId: 'porch-bed-0', show: 'halloween', sequence: 'creaks', target: 'audio-01' },
              { position: 2, itemId: 'porch-bed-1', show: 'halloween', sequence: 'wind', target: 'audio-01' },
            ],
          },
        },
      }),
    })
    const planned = screen.getByLabelText('Planned background audio items, scrollable')
    const rows = within(planned).getAllByRole('row').slice(1)
    expect(rows.map((row) => row.textContent)).toEqual(['1creaksaudio-01', '2windaudio-01'])
    const summary = screen.getByText(/Media playlist porch-bed\./)
    for (const label of ['Repeat', 'Resume', 'Transition']) expect(summary).toHaveTextContent(`${label}:`)
    expect(summary).toHaveTextContent('2000')
    expect(within(planned).getByRole('columnheader', { name: 'File on' })).toBeInTheDocument()
    expect(screen.getByText('Not started')).toBeInTheDocument()
    expect(screen.getByText(/Background audio has not started this cycle/)).toBeInTheDocument()
  })

  it('keeps the recorded steps beside the planned list once the bed has started', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: {
          nodesNotPlaying: [],
          state: 'recorded',
          reason: '',
          steps: [
            { sequence: 'background', phase: 'resting.background', cueName: 'bed', nodeId: 'audio-01', kind: 'start', actionRevision: 3, state: 'resolved', outcome: 'confirmed', dispatchedAt: '2026-08-28T21:00:00Z', resolvedAt: '2026-08-28T21:00:01Z' },
          ],
          plan: {
            state: 'recorded', reason: '', configured: true, mediaPlaylist: '', repeat: 'none', resume: 'resume', itemTransition: 'sequential', crossfadeMs: null, nodes: ['audio-01'],
            items: [{ position: 1, itemId: 'a', show: 'halloween', sequence: 'creaks', target: 'audio-01' }],
          },
        },
      }),
    })
    expect(screen.getByLabelText('Planned background audio items, scrollable')).toBeInTheDocument()
    expect(screen.getByLabelText('Background audio steps this cycle, scrollable')).toBeInTheDocument()
    expect(screen.queryByText('Not started')).not.toBeInTheDocument()
  })

  it('tells a night with no background audio apart from one that has not started it', () => {
    renderScreen({ nightSession: session({ backgroundAudio: { state: 'recorded', reason: '', steps: [], plan: NO_AUDIO_PLAN, nodesNotPlaying: [] } }) })
    expect(screen.getByText('Not configured')).toBeInTheDocument()
    expect(screen.queryByText('Not started')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Planned background audio items, scrollable')).not.toBeInTheDocument()
  })

  it('states why the plan is unavailable instead of showing an empty list', () => {
    renderScreen({
      nightSession: session({
        backgroundAudio: {
          nodesNotPlaying: [],
          state: 'recorded',
          reason: '',
          steps: [],
          plan: { ...NO_AUDIO_PLAN, state: 'unknown', reason: 'Media playlist "gone" is missing. Restore it or choose another in the night definition.', configured: true, mediaPlaylist: 'gone' },
        },
      }),
    })
    expect(screen.getByText(/Media playlist "gone" is missing/)).toBeInTheDocument()
    expect(screen.queryByText('Not configured')).not.toBeInTheDocument()
  })

  it('renders armedShowId, showCommitted, configRevision, admissionClosedAt, and updatedAt', () => {
    renderScreen({
      nightSession: session({
        configObjectId: 'night.session/winter-ridge',
        configRevision: 4,
        armedShowId: 'winter-ridge-2026',
        showCommitted: true,
        admissionClosed: true,
        admissionClosedAt: '2026-08-28T21:05:00Z',
        updatedAt: '2026-08-28T21:07:00Z',
      }),
    })
    expect(screen.getByText('night.session/winter-ridge, version 4.')).toBeInTheDocument()
    expect(screen.getByText('Show winter-ridge-2026 started this cycle.')).toBeInTheDocument()
    expect(screen.getByText(/^No more shows start tonight\. This was set at \d/)).toBeInTheDocument()
    expect(screen.getByText('Session last updated')).toBeInTheDocument()
  })

  it('reports no show armed honestly when armedShowId is empty', () => {
    renderScreen({ nightSession: session({ armedShowId: '', showCommitted: false }) })
    expect(screen.getByText('No show is ready to start.')).toBeInTheDocument()
  })

  it('reads the night session activation pointer and lists definitions to activate', async () => {
    stubs.getNightSessionActiveConfig = () => Promise.resolve(activeConfigResponse('winter-ridge-2026'))
    stubs.listConfigObjects = (kind: string) =>
      Promise.resolve({
        serverTime: '2026-08-28T21:07:00Z',
        kind,
        objects: kind !== 'night.session' ? [] : [
          { id: 'winter-ridge-2026', label: 'Winter Ridge 2026', show: '', currentRevision: 2, updatedAt: '2026-08-28T00:00:00Z' },
          { id: 'winter-ridge-backup', label: 'Winter Ridge Backup', show: '', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' },
        ],
      })
    renderScreen({ nightSession: session() })
    fireEvent.click(screen.getByRole('button', { name: 'Activate definition' }))
    expect(await screen.findByText('winter-ridge-2026')).toBeInTheDocument()
    expect(screen.getByRole('option', { name: 'Winter Ridge Backup (winter-ridge-backup)' })).toBeInTheDocument()
  })

  it('renders the compact active-revision summary for the activation pointer, not a list heading', async () => {
    stubs.getNightSessionActiveConfig = () => Promise.resolve(activeConfigResponse('winter-ridge-2026'))
    stubs.getNightSessionActiveConfigRevisions = () =>
      Promise.resolve({
        serverTime: '2026-08-28T21:07:00Z',
        kind: 'night.session.active',
        revisions: [
          { revision: 3, createdAt: '2026-08-28T16:00:00Z', createdByPrincipalId: 'p', createdByPrincipalName: 'erbartos', source: 'api', note: '', active: true },
        ],
      })
    renderScreen({ nightSession: session() })
    fireEvent.click(screen.getByRole('button', { name: 'Activate definition' }))
    expect(await screen.findByText(/Active version/)).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'History' })).not.toBeInTheDocument()
    expect(screen.queryByText('Active · 3')).not.toBeInTheDocument()
  })

  it('does not claim a read failure while the activation pointer’s revisions fetch is still pending', async () => {
    stubs.getNightSessionActiveConfig = () => Promise.resolve(activeConfigResponse('winter-ridge-2026'))
    stubs.getNightSessionActiveConfigRevisions = () => new Promise(() => {})
    renderScreen({ nightSession: session() })
    fireEvent.click(screen.getByRole('button', { name: 'Activate definition' }))
    await screen.findByText('winter-ridge-2026')
    expect(screen.queryByText('History could not be read.')).not.toBeInTheDocument()
  })

  it('reports the read failure honestly when the activation pointer’s revisions fetch is rejected', async () => {
    stubs.getNightSessionActiveConfig = () => Promise.resolve(activeConfigResponse('winter-ridge-2026'))
    stubs.getNightSessionActiveConfigRevisions = () => Promise.reject(new Error('network down'))
    renderScreen({ nightSession: session() })
    fireEvent.click(screen.getByRole('button', { name: 'Activate definition' }))
    expect(await screen.findByText('History could not be read.')).toBeInTheDocument()
  })

  it('activates a different night session definition', async () => {
    let calls: unknown[] = []
    stubs.getNightSessionActiveConfig = () => Promise.resolve(activeConfigResponse('winter-ridge-2026'))
    stubs.putNightSessionActiveConfig = (...args: unknown[]) => {
      calls = args
      return Promise.resolve(activeConfigResponse('winter-ridge-backup', { revision: 4 }))
    }
    stubs.listConfigObjects = (kind: string) =>
      Promise.resolve({
        serverTime: '2026-08-28T21:07:00Z',
        kind,
        objects: kind !== 'night.session' ? [] : [
          { id: 'winter-ridge-2026', label: 'Winter Ridge 2026', show: '', currentRevision: 2, updatedAt: '2026-08-28T00:00:00Z' },
          { id: 'winter-ridge-backup', label: 'Winter Ridge Backup', show: '', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' },
        ],
      })
    renderScreen({ nightSession: session(), session: configWriteSession })
    fireEvent.click(screen.getByRole('button', { name: 'Activate definition' }))
    await screen.findByText('winter-ridge-2026')
    fireEvent.change(screen.getByLabelText('Activate a definition'), { target: { value: 'winter-ridge-backup' } })
    fireEvent.click(screen.getByRole('button', { name: 'Activate' }))
    await screen.findByText('winter-ridge-backup')
    expect(calls[0]).toEqual({ session: 'winter-ridge-backup' })
  })

  it('refuses to activate over a stale pointer, matching D-014 for every other config write', async () => {
    let reads = 0
    stubs.getNightSessionActiveConfig = () => {
      reads += 1
      return Promise.resolve(
        reads === 1
          ? activeConfigResponse('winter-ridge-2026', { revision: 3 })
          : activeConfigResponse('someone-else', { revision: 5, createdByPrincipalName: 'other-operator' }),
      )
    }
    stubs.listConfigObjects = () =>
      Promise.resolve({
        serverTime: '2026-08-28T21:07:00Z',
        kind: 'night.session',
        objects: [{ id: 'winter-ridge-backup', label: 'Backup', show: '', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' }],
      })
    renderScreen({ nightSession: session(), session: configWriteSession })
    fireEvent.click(screen.getByRole('button', { name: 'Activate definition' }))
    await screen.findByText('winter-ridge-2026')
    fireEvent.change(screen.getByLabelText('Activate a definition'), { target: { value: 'winter-ridge-backup' } })
    fireEvent.click(screen.getByRole('button', { name: 'Activate' }))
    expect(await screen.findByText('Stale write')).toBeInTheDocument()
    expect(screen.getByText(/other-operator saved a newer version/)).toBeInTheDocument()
  })

  it('treats clearing the active pointer as a confirmed, deliberate sharp control', async () => {
    let calls: unknown[] = []
    stubs.getNightSessionActiveConfig = () => Promise.resolve(activeConfigResponse('winter-ridge-2026'))
    stubs.putNightSessionActiveConfig = (...args: unknown[]) => {
      calls = args
      return Promise.resolve(activeConfigResponse('', { revision: 4 }))
    }
    renderScreen({ nightSession: session(), session: configWriteSession })
    fireEvent.click(screen.getByRole('button', { name: 'Activate definition' }))
    await screen.findByText('winter-ridge-2026')
    const confirmInput = screen.getByLabelText('Type winter-ridge-2026 to confirm clearing the active definition')
    const clearButton = screen.getByRole('button', { name: 'Clear active definition' })
    expect(clearButton).toBeDisabled()
    fireEvent.change(confirmInput, { target: { value: 'winter-ridge-2026' } })
    expect(clearButton).not.toBeDisabled()
    fireEvent.click(clearButton)
    expect(await screen.findByText('None. No definition is active.')).toBeInTheDocument()
    expect(calls[0]).toEqual({ session: '' })
  })

  const fullDefinitionResponse = (label: string) => ({
    serverTime: '2026-08-28T21:07:00Z',
    kind: 'night.session',
    id: 'winter-ridge-2026',
    revision: 1,
    payload: {
      show: 'winter-ridge',
      label,
      showPlaylist: { fppInstanceId: 'fpp-1', playlist: 'show' },
      resting: {
        fppInstanceId: 'fpp-1', playlist: 'resting', endOfNightPlaylist: 'end-of-night', endOfNightRepeat: true,
        timelineAsset: { show: 'winter-ridge', sequence: 'seq', target: 'target' },
        backgroundAudio: {
          items: [{ itemId: 'bed-1', show: 'winter-ridge', sequence: 'bed-seq', target: 'audio-01' }],
          repeat: 'playlist', resume: 'restart', itemTransition: 'crossfade', crossfadeMs: 500, maxGainDb: -12,
          fadeOutMs: 2000, fadeInMs: 1500,
        },
      },
      enterShow: {
        blackoutHoldMs: 0,
        cues: [{ name: 'Announce', role: 'announcement', action: 'play-announcement', offsetMs: 0, barrier: true, onFailure: 'abort', fadeDurationMs: 500, announcementPolicy: 'duck' }],
      },
      enterResting: { blackoutAfterShowMs: 0, cues: [] },
      enterEndOfNight: { mode: 'resting', cues: [] },
      announcementDefaultPolicy: 'duck',
      lightsFadeOutMs: 20000,
      lightsFadeInMs: 8000,
      siteActions: { prepareSite: ['power-on'], powerDown: { skipSequences: ['fm'] }, endSession: ['power-off'] },
      interlocks: [
        { name: 'door-sensor', phase: 'prepare-site', posture: 'block', signal: 'door-check', freshnessSeconds: 30, failureText: 'Door not confirmed shut.', onUnavailable: 'block', overridePolicy: 'authorized-operator' },
      ],
    },
    updatedAt: '2026-08-28T16:00:00Z',
    createdByPrincipalId: 'p',
    createdByPrincipalName: 'erbartos',
    source: 'api',
  })

  function mockListConfigObjects(mediaPlaylists: { id: string; label: string }[] = [], audioNodes: { id: string; label?: string }[] = []) {
    stubs.listConfigObjects = ((kind: string) => {
      if (kind === 'show.action') return Promise.resolve({ serverTime: '', kind, objects: [] })
      if (kind === 'media.playlist') {
        return Promise.resolve({
          serverTime: '',
          kind,
          objects: mediaPlaylists.map((p) => ({ id: p.id, label: p.label, show: 'winter-ridge', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' })),
        })
      }
      if (kind === 'audio.node') {
        return Promise.resolve({
          serverTime: '',
          kind,
          objects: audioNodes.map((n) => ({ id: n.id, label: n.label ?? n.id, programChannels: [1], currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' })),
        })
      }
      return Promise.resolve({
        serverTime: '',
        kind: 'night.session',
        objects: [{ id: 'winter-ridge-2026', label: 'Winter Ridge', show: 'winter-ridge', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' }],
      })
    }) as typeof stubs.listConfigObjects
  }

  async function openWinterRidgeDefinition() {
    fireEvent.click(await screen.findByRole('row', { name: 'Edit Winter Ridge' }))
    return screen.findByLabelText('Label')
  }

  it('round-trips every definition field through a label-only save', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge Updated'))
    }
    renderDefinitions({ session: configWriteSession })
    const labelInput = await openWinterRidgeDefinition()
    expect(labelInput).toHaveValue('Winter Ridge')
    fireEvent.change(labelInput, { target: { value: 'Winter Ridge Updated' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge Updated')

    expect(captured.body).toEqual(fullDefinitionResponse('Winter Ridge Updated').payload)

    // Changing the role off announcement must drop the policy, which the coordinator refuses on any other role.
    fireEvent.change(screen.getByLabelText('Role'), { target: { value: 'lighting' } })
    fireEvent.change(screen.getByLabelText('Label'), { target: { value: 'Winter Ridge Relit' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge Relit')
    expect(captured.body?.enterShow).toMatchObject({
      cues: [{ name: 'Announce', role: 'lighting', action: 'play-announcement', offsetMs: 0, barrier: true, onFailure: 'abort', fadeDurationMs: 500 }],
    })
    expect((captured.body?.enterShow as { cues: Record<string, unknown>[] }).cues[0]).not.toHaveProperty('announcementPolicy')
  })

  it('sends the announcement default policy, end-of-night playlist, and end-of-night repeat as edited', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    stubs.listFPPPlaylistDefinitions = () =>
      Promise.resolve({
        serverTime: '',
        definitions: [{ instanceUuid: 'uuid-1', playlistName: 'holiday-cooldown', playlistHash: 'a'.repeat(64), capturedAt: '', receivedAt: '', entryCount: 1, referenced: false }],
      })
    renderDefinitions({ session: configWriteSession, fpp: [{ instanceId: 'fpp-1', instanceUuid: 'uuid-1' } as never] })
    await openWinterRidgeDefinition()
    fireEvent.change(screen.getByLabelText('Default announcement policy'), { target: { value: 'interrupt' } })
    fireEvent.change(screen.getByLabelText('End-of-night playlist'), { target: { value: 'holiday-cooldown' } })
    fireEvent.click(screen.getByLabelText('Repeat the end-of-night playlist'))
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    expect(captured.body?.announcementDefaultPolicy).toBe('interrupt')
    expect((captured.body?.resting as Record<string, unknown>).endOfNightPlaylist).toBe('holiday-cooldown')
    expect((captured.body?.resting as Record<string, unknown>).endOfNightRepeat).toBe(false)
  })

  it('sends the lights fades as edited, drops one that is cleared, and refuses one the fade cannot use', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(screen.getByLabelText('Lights fade-out (ms)')).toHaveValue(20000)
    expect(screen.getByLabelText('Lights fade-in (ms)')).toHaveValue(8000)

    fireEvent.change(screen.getByLabelText('Lights fade-out (ms)'), { target: { value: '999' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    expect(await screen.findByText(/Lights fade-out must be a whole number from 1000 to 86400000 ms/)).toBeInTheDocument()
    expect(captured.body).toBeNull()

    fireEvent.change(screen.getByLabelText('Lights fade-out (ms)'), { target: { value: '' } })
    fireEvent.change(screen.getByLabelText('Lights fade-in (ms)'), { target: { value: '12000' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    expect(captured.body).not.toHaveProperty('lightsFadeOutMs')
    expect(captured.body?.lightsFadeInMs).toBe(12000)
  })

  it('sends the cues after the last show as chosen, defaulting to the enter resting cues', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(screen.getByRole('radio', { name: /Run the enter resting cues/ })).toBeChecked()
    expect(screen.queryByText('Enter end of night')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('radio', { name: /Run end-of-night cues/ }))
    expect(screen.getByText('Enter end of night')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    expect(await screen.findByText(/Custom end-of-night cues need at least one cue/)).toBeInTheDocument()
    expect(captured.body).toBeNull()

    fireEvent.click(screen.getByRole('radio', { name: /Run no cues/ }))
    fireEvent.change(screen.getByLabelText('Blackout after the last show (ms)'), { target: { value: '3000' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    expect(captured.body?.enterEndOfNight).toEqual({ mode: 'none', cues: [], blackoutAfterShowMs: 3000 })
  })

  it('sends the background audio subsection with the edited item, repeat, and ceiling', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    fireEvent.change(screen.getByLabelText('Item id'), { target: { value: 'bed-2' } })
    fireEvent.change(screen.getByLabelText('Maximum gain (dB)'), { target: { value: '-6' } })
    fireEvent.change(screen.getByLabelText('Repeat'), { target: { value: 'item' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    const backgroundAudio = (captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>
    expect((backgroundAudio.items as Record<string, unknown>[])[0]).toMatchObject({ itemId: 'bed-2', target: 'audio-01' })
    expect(backgroundAudio.maxGainDb).toBe(-6)
    expect(backgroundAudio.repeat).toBe('item')
  })

  const audioAsset = (id: string, sequence: string, target: string) =>
    ({
      id,
      show: 'winter-ridge',
      sequence,
      targetKind: 'node',
      target,
      mediaType: 'audio',
      contentHash: `sha256:${'a'.repeat(64)}`,
      runtimeFilename: `${id}.mp3`,
      sizeBytes: 1,
      createdAt: '2026-08-28T00:00:00Z',
      createdByPrincipalId: null,
      createdByPrincipalName: null,
      supersededAt: null,
      current: true,
    }) as never

  it('shows the audio asset matching the item sequence and target selected by id', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () =>
      Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01'), audioAsset('asset-2', 'other-seq', 'audio-02')] })
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(await screen.findByLabelText('Audio asset')).toHaveValue('asset-1')
  })

  it('selecting a track saves its sequence with no node, so the bed nodes decide where it plays', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    stubs.listAssets = () =>
      Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01'), audioAsset('asset-2', 'other-seq', 'audio-02')] })
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    const select = await screen.findByLabelText('Audio asset')
    fireEvent.change(select, { target: { value: 'track:other-seq' } })
    expect(select).toHaveValue('track:other-seq')
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    const item = ((captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>).items as Record<string, unknown>[]
    expect(item[0]).toMatchObject({ sequence: 'other-seq', itemId: 'bed-1' })
    expect(item[0]).not.toHaveProperty('target')
  })

  it('offers a show-wide audio upload as a track, labelled by name only', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () =>
      Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01'), { ...(audioAsset('asset-3', 'every-day', '') as object), targetKind: 'show' } as never] })
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    const select = await screen.findByLabelText('Audio asset')
    expect(within(select).getByRole('option', { name: 'every-day' })).toBeInTheDocument()
    expect(within(select).getByRole('option', { name: 'bed-seq · audio-01 only' })).toBeInTheDocument()
  })

  it('selecting a real asset defaults a blank item id to the asset sequence', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    const blankItemIdResponse = fullDefinitionResponse('Winter Ridge')
    ;((blankItemIdResponse.payload.resting.backgroundAudio as Record<string, unknown>).items as Record<string, unknown>[])[0]!.itemId = ''
    stubs.getNightSessionConfig = () => Promise.resolve(blankItemIdResponse)
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(blankItemIdResponse)
    }
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    fireEvent.change(await screen.findByLabelText('Audio asset'), { target: { value: 'asset-1' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    const item = ((captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>).items as Record<string, unknown>[]
    expect(item[0]).toMatchObject({ itemId: 'bed-seq' })
  })

  it('selecting the placeholder clears the item to empty sequence and target', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    const putSpy = vi.fn(() => Promise.resolve(fullDefinitionResponse('Winter Ridge')))
    stubs.putNightSessionConfig = putSpy
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    const select = await screen.findByLabelText('Audio asset')
    expect(select).toHaveValue('asset-1')
    fireEvent.change(select, { target: { value: '' } })
    expect(select).toHaveValue('')
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    // itemId ('bed-1') survives the clear, so a now-blank sequence/target is what trips this
    // validation error rather than the unrelated "needs at least one item" check.
    expect(await screen.findByText('Background audio item 1 needs an item id and an audio track.')).toBeInTheDocument()
    expect(putSpy).not.toHaveBeenCalled()
  })

  it('clearing a blank-item-id item to the placeholder leaves the item id blank, not the stale sequence', async () => {
    mockListConfigObjects()
    const blankItemIdResponse = fullDefinitionResponse('Winter Ridge')
    ;((blankItemIdResponse.payload.resting.backgroundAudio as Record<string, unknown>).items as Record<string, unknown>[])[0]!.itemId = ''
    stubs.getNightSessionConfig = () => Promise.resolve(blankItemIdResponse)
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    const select = await screen.findByLabelText('Audio asset')
    expect(select).toHaveValue('asset-1')
    fireEvent.change(select, { target: { value: '' } })
    // Exercises the item-id line's own selectedAsset?.sequence ?? '' fallback (a placeholder select
    // with a blank item id), independent of the identical-looking fallback on the sequence field itself.
    expect(screen.getByLabelText('Item id')).toHaveValue('')
  })

  it('shows nothing selected but marks the field invalid when the stored sequence and target match no current asset', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'a-different-seq', 'audio-01')] })
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    const select = await screen.findByLabelText('Audio asset')
    expect(select).toHaveValue('')
    expect(select).toHaveAttribute('aria-invalid', 'true')
    expect(await screen.findByText(/This audio asset no longer exists/)).toBeInTheDocument()
  })

  it('refuses to save a background audio item whose stored asset no longer exists', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'a-different-seq', 'audio-01')] })
    const putSpy = vi.fn(() => Promise.resolve(fullDefinitionResponse('Winter Ridge')))
    stubs.putNightSessionConfig = putSpy
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    await screen.findByLabelText('Audio asset')
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    expect(await screen.findByText(/Background audio item 1 names a missing asset/)).toBeInTheDocument()
    expect(putSpy).not.toHaveBeenCalled()
  })

  it('explains on the resting sequence field, not the read-the-length-from field, that the file sets the resting cycle length', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    const helpText = /sets the resting period/
    const sequenceSelect = await screen.findByLabelText('Resting sequence')
    const describedBy = sequenceSelect.getAttribute('aria-describedby')
    expect(describedBy).toBeTruthy()
    expect(document.getElementById(describedBy!)).toHaveTextContent(helpText)
    // A second copy on Read the length from would still pass a plain text-presence assertion.
    expect(screen.getAllByText(helpText)).toHaveLength(1)
    const lengthFrom = screen.getByLabelText('Read the length from').getAttribute('aria-describedby')
    expect(document.getElementById(lengthFrom!)).toHaveTextContent('usually the FPP player')
  })

  it('explains the audio asset picker plays on the nodes chosen below', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(
      await screen.findByText(/Plays on the nodes chosen below/),
    ).toBeInTheDocument()
  })

  it('explains each cue phase\'s offset reference with a different sentence', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    // Enter resting starts with no cues in this fixture; add one so both phases render an Offset field.
    fireEvent.click(screen.getAllByRole('button', { name: 'Add step' })[1]!)
    const help = screen.getAllByText(/Negative is before\.$/)
    expect(help).toHaveLength(2)
    expect(help[0]).toHaveTextContent(/end of the resting sequence/)
    expect(help[1]).toHaveTextContent(/end of the show/)
  })

  it('sends the site actions with a site sequence turned back on and one turned off', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    const fm = await screen.findByRole('checkbox', { name: 'FM transmitter' })
    expect(fm).not.toBeChecked()
    fireEvent.click(fm)
    fireEvent.click(screen.getByRole('checkbox', { name: 'Projectors' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    expect(captured.body?.siteControl).toBeUndefined()
    expect(captured.body?.siteActions).toEqual({ prepareSite: ['power-on'], endSession: ['power-off'], powerDown: { skipSequences: ['projectors'] } })
  })

  it('sends interlocks with an edited entry', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    fireEvent.change(screen.getByLabelText('Failure text'), { target: { value: 'Door sensor unreachable.' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    expect(captured.body?.interlocks).toEqual([
      { name: 'door-sensor', phase: 'prepare-site', posture: 'block', signal: 'door-check', freshnessSeconds: 30, failureText: 'Door sensor unreachable.', onUnavailable: 'block', overridePolicy: 'authorized-operator' },
    ])
  })

  type SignalTarget = { integration: string; expect?: { kind: string; value?: string } }
  /** Opens Winter Ridge, whose block check is signalled by door-check, with these actions in the show. */
  async function openWithActions(actions: Record<string, SignalTarget>, show = 'winter-ridge') {
    mockListConfigObjects()
    const list = stubs.listConfigObjects as (...args: unknown[]) => Promise<unknown>
    stubs.listConfigObjects = ((kind: string, ...rest: unknown[]) =>
      kind === 'show.action' ? Promise.resolve({ serverTime: '', kind, objects: Object.keys(actions).map((id) => ({ id })) }) : list(kind, ...rest)) as typeof stubs.listConfigObjects
    stubs.getShowAction = ((id: string) => Promise.resolve({ id, payload: { show, label: 'Door', target: actions[id] } })) as never
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    const put = vi.fn<(...args: unknown[]) => Promise<unknown>>(() => Promise.resolve(fullDefinitionResponse('Winter Ridge')))
    stubs.putNightSessionConfig = put as never
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    return put
  }
  const signalOptions = () => Array.from(screen.getByLabelText<HTMLSelectElement>('Signal action').options).map((option) => option.textContent)
  const savedSignal = (put: ReturnType<typeof vi.fn>) => (put.mock.calls[0]?.[1] as { interlocks: { signal: string }[] }).interlocks[0]?.signal

  it('offers only the actions the coordinator accepts as a signal for the chosen mode', async () => {
    const put = await openWithActions({
      'door-check': { integration: 'mqtt', expect: { kind: 'boolean' } },
      'door-match': { integration: 'mqtt', expect: { kind: 'match', value: '' } },
      'door-number': { integration: 'mqtt', expect: { kind: 'number', value: '1' } },
      'any-number': { integration: 'mqtt', expect: { kind: 'number' } },
      'any-text': { integration: 'mqtt', expect: { kind: 'text' } },
      'no-reply': { integration: 'mqtt', expect: { kind: 'none' } },
      'fpp-stop': { integration: 'fpp' },
    })
    const blocking = ['Select an action…', 'Door · door-check', 'Door · door-match', 'Door · door-number']
    expect(signalOptions()).toEqual(blocking)
    expect(screen.getByLabelText('Signal action')).toHaveValue('door-check')
    fireEvent.change(screen.getByLabelText('Mode'), { target: { value: 'observe' } })
    expect(signalOptions()).toEqual([...blocking, 'Door · any-number', 'Door · any-text'])
    fireEvent.change(screen.getByLabelText('Signal action'), { target: { value: 'any-text' } })
    fireEvent.change(screen.getByLabelText('Mode'), { target: { value: 'block' } })
    expect(screen.getByRole('option', { name: 'any-text, its reply cannot fail' })).toBeInTheDocument()
    expect(screen.getByText('Block needs an action whose reply can fail: one that expects true or false, a match, or a number with a value.')).toBeInTheDocument()
    expect(screen.queryByText('An MQTT action that waits for a reply.')).not.toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Signal action'), { target: { value: 'door-match' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(savedSignal(put)).toBe('door-match')
  })

  it('does not offer an action that belongs to another show', async () => {
    await openWithActions({ other: { integration: 'mqtt', expect: { kind: 'boolean' } } }, 'other-show')
    expect(signalOptions()).toEqual(['Select an action…', 'door-check, not found'])
  })

  it('keeps a saved signal that no longer exists, marked, and saves it unchanged', async () => {
    const put = await openWithActions({ 'door-match': { integration: 'mqtt', expect: { kind: 'match', value: 'shut' } } })
    expect(signalOptions()).toEqual(['Select an action…', 'door-check, not found', 'Door · door-match'])
    expect(screen.getByLabelText('Signal action')).toHaveValue('door-check')
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(savedSignal(put)).toBe('door-check')
  })

  it('says which kind of action is needed when none can be a signal', async () => {
    await openWithActions({ 'any-text': { integration: 'mqtt', expect: { kind: 'text' } } })
    const needed = 'No MQTT action in this show can report a failure. Add one that expects true or false, a match, or a number with a value.'
    expect(screen.getByText(needed)).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Signal action'), { target: { value: '' } })
    expect(within(screen.getByRole('group', { name: 'Signal action' })).getByText(needed)).toBeInTheDocument()
  })

  it('takes a typed signal when the actions cannot be read', async () => {
    stubs.listConfigObjects = (() => Promise.reject(new Error('no route to host'))) as typeof stubs.listConfigObjects
    renderDefinitions({ session: configWriteSession })
    await screen.findByText(/no route to host/)
    fireEvent.click(screen.getByRole('button', { name: 'New definition' }))
    fireEvent.click(screen.getByRole('button', { name: 'Add safety check' }))
    expect(screen.getByText("The show's actions could not be read. Type the action id.")).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Signal action'), { target: { value: 'door-check' } })
    expect(screen.getByLabelText('Signal action')).toHaveValue('door-check')
  })

  it('blocks save when only one side of the background audio fade pair is set', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    const putSpy = vi.fn(() => Promise.resolve(fullDefinitionResponse('Winter Ridge')))
    stubs.putNightSessionConfig = putSpy
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    fireEvent.change(screen.getByLabelText('Fade-in (ms)'), { target: { value: '' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    expect(await screen.findByText(/Set background audio fade-out and fade-in together/)).toBeInTheDocument()
    expect(putSpy).not.toHaveBeenCalled()
  })

  // The media.playlist reference picker: a save-path contract already
  // established elsewhere (enabled -> inline, !enabled && mediaPlaylist !== '' ->
  // reference, !enabled && mediaPlaylist === '' -> none) is exercised through the
  // new UI control rather than by hand-building the draft.
  const noBackgroundAudioResponse = (label: string) => {
    const response = fullDefinitionResponse(label)
    delete (response.payload.resting as Record<string, unknown>).backgroundAudio
    return response
  }

  const referenceDefinitionResponse = (label: string, mediaPlaylist: string) => {
    const response = fullDefinitionResponse(label)
    ;(response.payload.resting as Record<string, unknown>).backgroundAudio = { mediaPlaylist }
    return response
  }

  /** ADR-049 decision 7: attaches resting.backgroundAudio.targets to either bed form's fixture, deep-cloned so callers never share mutable state. */
  const withTargets = <T,>(response: T, targets: string[]): T => {
    const clone = JSON.parse(JSON.stringify(response)) as T
    ;((clone as { payload: { resting: { backgroundAudio: Record<string, unknown> } } }).payload.resting.backgroundAudio).targets = targets
    return clone
  }

  it('picking a playlist from the reference control saves the reference form, not inline items', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects([{ id: 'bench-bed', label: 'Bench Bed' }])
    stubs.getNightSessionConfig = () => Promise.resolve(noBackgroundAudioResponse('Winter Ridge'))
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(referenceDefinitionResponse('Winter Ridge', 'bench-bed'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    fireEvent.click(await screen.findByRole('radio', { name: 'Media playlist' }))
    fireEvent.change(await screen.findByLabelText('Media playlist', { selector: 'select' }), { target: { value: 'bench-bed' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    expect((captured.body?.resting as Record<string, unknown>).backgroundAudio).toEqual({ mediaPlaylist: 'bench-bed' })
  })

  it('an inline session round-trips as inline and is not converted by opening the form', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects([{ id: 'bench-bed', label: 'Bench Bed' }])
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(screen.getByRole('radio', { name: 'Inline items' })).toBeChecked()
    expect(screen.queryByLabelText('Media playlist', { selector: 'select' })).not.toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Failure text'), { target: { value: 'unrelated edit' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    const backgroundAudio = (captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>
    expect(backgroundAudio).not.toHaveProperty('mediaPlaylist')
    expect((backgroundAudio.items as Record<string, unknown>[])[0]).toMatchObject({ itemId: 'bed-1', target: 'audio-01' })
  })

  it('choosing None sends neither mediaPlaylist nor items, never a malformed body', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects([{ id: 'bench-bed', label: 'Bench Bed' }])
    stubs.getNightSessionConfig = () => Promise.resolve(referenceDefinitionResponse('Winter Ridge', 'bench-bed'))
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(noBackgroundAudioResponse('Winter Ridge'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(await screen.findByRole('radio', { name: 'Media playlist' })).toBeChecked()
    expect(screen.getByLabelText('Media playlist', { selector: 'select' })).toHaveValue('bench-bed')
    fireEvent.click(screen.getByRole('radio', { name: 'None' }))
    expect(screen.queryByLabelText('Media playlist', { selector: 'select' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    expect(captured.body?.resting).not.toHaveProperty('backgroundAudio')
  })

  it('a session with no background audio loads to None and shows neither control set', async () => {
    mockListConfigObjects([{ id: 'bench-bed', label: 'Bench Bed' }])
    stubs.getNightSessionConfig = () => Promise.resolve(noBackgroundAudioResponse('Winter Ridge'))
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(await screen.findByRole('radio', { name: 'None' })).toBeChecked()
    expect(screen.queryByLabelText('Media playlist', { selector: 'select' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Maximum gain (dB)')).not.toBeInTheDocument()
  })

  it('a playlist session loads to Media playlist and hides the inline controls', async () => {
    mockListConfigObjects([{ id: 'bench-bed', label: 'Bench Bed' }])
    stubs.getNightSessionConfig = () => Promise.resolve(referenceDefinitionResponse('Winter Ridge', 'bench-bed'))
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(await screen.findByRole('radio', { name: 'Media playlist' })).toBeChecked()
    expect(screen.queryByLabelText('Maximum gain (dB)')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add audio item' })).not.toBeInTheDocument()
  })

  it('switching from inline to playlist and back keeps the inline items, and saves only the chosen form', async () => {
    const captured: { body: Record<string, unknown> | null } = { body: null }
    mockListConfigObjects([{ id: 'bench-bed', label: 'Bench Bed' }])
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      captured.body = args[1] as Record<string, unknown>
      return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    }
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    expect(screen.getByDisplayValue('bed-1')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('radio', { name: 'Media playlist' }))
    expect(screen.queryByDisplayValue('bed-1')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Maximum gain (dB)')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('radio', { name: 'Inline items' }))
    expect(screen.getByDisplayValue('bed-1')).toBeInTheDocument()
    expect(screen.queryByLabelText('Media playlist', { selector: 'select' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('radio', { name: 'Media playlist' }))
    fireEvent.change(screen.getByLabelText('Media playlist', { selector: 'select' }), { target: { value: 'bench-bed' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await screen.findByDisplayValue('Winter Ridge')
    expect((captured.body?.resting as Record<string, unknown>).backgroundAudio).toEqual({ mediaPlaylist: 'bench-bed' })
  })

  it('Media playlist with no playlist chosen refuses to save', async () => {
    mockListConfigObjects([{ id: 'bench-bed', label: 'Bench Bed' }])
    stubs.getNightSessionConfig = () => Promise.resolve(noBackgroundAudioResponse('Winter Ridge'))
    const put = vi.fn()
    stubs.putNightSessionConfig = put
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    fireEvent.click(await screen.findByRole('radio', { name: 'Media playlist' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    expect(await screen.findByText('Pick a media playlist for the background audio, or choose None.')).toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()
  })

  it('keeps a loaded session’s referenced playlist offered and selected even when the current list does not report it', async () => {
    // A bed for another show, or one deleted since this session last saved: the
    // fetch never reports it, but the session still names it, so the picker must
    // not silently render as if the session had no bed.
    mockListConfigObjects([{ id: 'other-bed', label: 'Other Bed' }])
    stubs.getNightSessionConfig = () => Promise.resolve(referenceDefinitionResponse('Winter Ridge', 'stale-bed'))
    renderDefinitions({ session: configWriteSession })
    await openWinterRidgeDefinition()
    const picker = await screen.findByLabelText('Media playlist', { selector: 'select' })
    expect(picker).toHaveValue('stale-bed')
    expect(within(picker).getByRole('option', { name: 'stale-bed' })).toBeInTheDocument()
  })

  // ADR-049 decision 7: the checked set comes only from the saved `targets`,
  // never from item targets or asset registration (audioAsset above always
  // targets 'audio-01', so checking 'audio-02' proves that).
  describe('background audio targets', () => {
    it('loads the saved targets checked, and leaves an unlisted node unchecked', async () => {
      mockListConfigObjects([], [{ id: 'audio-01' }, { id: 'audio-02' }, { id: 'audio-03' }])
      stubs.getNightSessionConfig = () => Promise.resolve(withTargets(fullDefinitionResponse('Winter Ridge'), ['audio-01', 'audio-02']))
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      const group = await screen.findByRole('group', { name: 'Play on these nodes' })
      expect(within(group).getByRole('checkbox', { name: 'audio-01' })).toBeChecked()
      expect(within(group).getByRole('checkbox', { name: 'audio-02' })).toBeChecked()
      expect(within(group).getByRole('checkbox', { name: 'audio-03' })).not.toBeChecked()
    })

    it('a bed with no targets shows the show’s nodes and writes excludeNodes on untick', async () => {
      const captured: { body: Record<string, unknown> | null } = { body: null }
      mockListConfigObjects([], [{ id: 'audio-01' }, { id: 'audio-02' }])
      stubs.getShow = () =>
        Promise.resolve({
          serverTime: '',
          kind: 'show',
          id: 'winter-ridge-2026',
          revision: 1,
          payload: { name: 'Winter Ridge 2026', notes: '', audioNodes: ['audio-01', 'audio-02'] },
          updatedAt: '',
          createdByPrincipalId: 'p1',
          createdByPrincipalName: 'erbartos',
          source: 'api',
        })
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      stubs.putNightSessionConfig = (...args: unknown[]) => {
        captured.body = args[1] as Record<string, unknown>
        return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      }
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      await screen.findByText('Plays on audio-01, audio-02 (from the show).')
      const excludeGroup = screen.getByRole('group', { name: 'Play on these nodes exclude' })
      const excludeTwo = within(excludeGroup).getByRole('checkbox', { name: 'audio-02' })
      expect(excludeTwo).not.toBeChecked()
      fireEvent.click(excludeTwo)
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      await screen.findByDisplayValue('Winter Ridge')
      const backgroundAudio = (captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>
      expect(backgroundAudio).not.toHaveProperty('targets')
      expect(backgroundAudio.excludeNodes).toEqual(['audio-02'])
    })

    it('the clear action on an explicit bed target list returns it to the show’s audio nodes', async () => {
      const captured: { body: Record<string, unknown> | null } = { body: null }
      mockListConfigObjects([], [{ id: 'audio-01' }, { id: 'audio-02' }])
      stubs.getNightSessionConfig = () => Promise.resolve(withTargets(fullDefinitionResponse('Winter Ridge'), ['audio-01']))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      stubs.putNightSessionConfig = (...args: unknown[]) => {
        captured.body = args[1] as Record<string, unknown>
        return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      }
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      expect(await screen.findByRole('group', { name: 'Play on these nodes' })).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: "Use the show's audio nodes" }))
      expect(screen.queryByRole('group', { name: 'Play on these nodes' })).not.toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      await screen.findByDisplayValue('Winter Ridge')
      const backgroundAudio = (captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>
      expect(backgroundAudio).not.toHaveProperty('targets')
      expect(backgroundAudio).not.toHaveProperty('excludeNodes')
    })

    it('toggling checkboxes builds the payload with exactly the checked ids', async () => {
      const captured: { body: Record<string, unknown> | null } = { body: null }
      mockListConfigObjects([], [{ id: 'audio-01' }, { id: 'audio-02' }])
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      stubs.putNightSessionConfig = (...args: unknown[]) => {
        captured.body = args[1] as Record<string, unknown>
        return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      }
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      await screen.findByText('Plays on no node (installation default).')
      fireEvent.click(screen.getByRole('button', { name: 'Set specific nodes for this background audio' }))
      const group = await screen.findByRole('group', { name: 'Play on these nodes' })
      fireEvent.click(within(group).getByRole('checkbox', { name: 'audio-01' }))
      fireEvent.click(within(group).getByRole('checkbox', { name: 'audio-02' }))
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      await screen.findByDisplayValue('Winter Ridge')
      const backgroundAudio = (captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>
      expect(backgroundAudio.targets).toEqual(['audio-01', 'audio-02'])
    })

    it('unchecking every target omits the targets key entirely, rather than sending an empty array', async () => {
      const captured: { body: Record<string, unknown> | null } = { body: null }
      mockListConfigObjects([], [{ id: 'audio-01' }, { id: 'audio-02' }])
      stubs.getNightSessionConfig = () => Promise.resolve(withTargets(fullDefinitionResponse('Winter Ridge'), ['audio-01', 'audio-02']))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      stubs.putNightSessionConfig = (...args: unknown[]) => {
        captured.body = args[1] as Record<string, unknown>
        return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      }
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      const group = await screen.findByRole('group', { name: 'Play on these nodes' })
      fireEvent.click(within(group).getByRole('checkbox', { name: 'audio-01' }))
      fireEvent.click(within(group).getByRole('checkbox', { name: 'audio-02' }))
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      await screen.findByDisplayValue('Winter Ridge')
      const backgroundAudio = (captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>
      expect(backgroundAudio).not.toHaveProperty('targets')
    })

    it('an older bed with no targets loads and saves the bed section unchanged', async () => {
      const captured: { body: Record<string, unknown> | null } = { body: null }
      mockListConfigObjects([], [{ id: 'audio-01' }])
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      stubs.putNightSessionConfig = (...args: unknown[]) => {
        captured.body = args[1] as Record<string, unknown>
        return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      }
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      fireEvent.change(screen.getByLabelText('Failure text'), { target: { value: 'unrelated edit' } })
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      await screen.findByDisplayValue('Winter Ridge')
      expect((captured.body?.resting as Record<string, unknown>).backgroundAudio).toEqual(
        fullDefinitionResponse('Winter Ridge').payload.resting.backgroundAudio,
      )
    })

    it('a saved target no longer configured is shown, checked, and marked unknown, and can be unchecked', async () => {
      const captured: { body: Record<string, unknown> | null } = { body: null }
      mockListConfigObjects([], [{ id: 'audio-01' }])
      stubs.getNightSessionConfig = () => Promise.resolve(withTargets(fullDefinitionResponse('Winter Ridge'), ['audio-01', 'retired-node']))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      stubs.putNightSessionConfig = (...args: unknown[]) => {
        captured.body = args[1] as Record<string, unknown>
        return Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      }
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      const group = await screen.findByRole('group', { name: 'Play on these nodes' })
      const unknown = within(group).getByRole('checkbox', { name: 'retired-node (not declared)' })
      expect(unknown).toBeChecked()
      fireEvent.click(unknown)
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      await screen.findByDisplayValue('Winter Ridge')
      const backgroundAudio = (captured.body?.resting as Record<string, unknown>).backgroundAudio as Record<string, unknown>
      expect(backgroundAudio.targets).toEqual(['audio-01'])
    })

    it('the reference (media.playlist) form also loads and saves targets', async () => {
      const captured: { body: Record<string, unknown> | null } = { body: null }
      mockListConfigObjects([{ id: 'bench-bed', label: 'Bench Bed' }], [{ id: 'audio-01' }, { id: 'audio-02' }])
      stubs.getNightSessionConfig = () => Promise.resolve(withTargets(referenceDefinitionResponse('Winter Ridge', 'bench-bed'), ['audio-01']))
      stubs.putNightSessionConfig = (...args: unknown[]) => {
        captured.body = args[1] as Record<string, unknown>
        return Promise.resolve(referenceDefinitionResponse('Winter Ridge', 'bench-bed'))
      }
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      const group = await screen.findByRole('group', { name: 'Play on these nodes' })
      expect(within(group).getByRole('checkbox', { name: 'audio-01' })).toBeChecked()
      fireEvent.click(within(group).getByRole('checkbox', { name: 'audio-02' }))
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      await screen.findByDisplayValue('Winter Ridge')
      expect((captured.body?.resting as Record<string, unknown>).backgroundAudio).toEqual({
        mediaPlaylist: 'bench-bed',
        targets: ['audio-01', 'audio-02'],
      })
    })

    it('shows a coordinator validation error on the targets field next to the checklist, not the generic strip', async () => {
      mockListConfigObjects([], [{ id: 'audio-01' }])
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      const detail = 'resting.backgroundAudio.targets[0] names an audio.node that is not configured.'
      stubs.putNightSessionConfig = () => Promise.reject(new ApiError(detail, 400, PROBLEM_TYPE.showConfigFieldUnknownReference))
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      expect(await screen.findByText(detail)).toBeInTheDocument()
      expect(screen.queryByText('Definition failed')).not.toBeInTheDocument()
    })

    it('shows the targets validation error while the node list is still loading', async () => {
      stubs.listConfigObjects = ((kind: string) => {
        if (kind === 'audio.node') return new Promise(() => {})
        if (kind === 'media.playlist') return Promise.resolve({ serverTime: '', kind, objects: [] })
        if (kind === 'show.action') return Promise.resolve({ serverTime: '', kind, objects: [] })
        return Promise.resolve({
          serverTime: '',
          kind: 'night.session',
          objects: [{ id: 'winter-ridge-2026', label: 'Winter Ridge', show: 'winter-ridge', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' }],
        })
      }) as typeof stubs.listConfigObjects
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      const detail = 'resting.backgroundAudio.targets[0] names an audio.node that is not configured.'
      stubs.putNightSessionConfig = () => Promise.reject(new ApiError(detail, 400, PROBLEM_TYPE.showConfigFieldUnknownReference))
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      expect(await screen.findByText(detail)).toBeInTheDocument()
      expect(screen.getByText("Fetching this deployment's declared audio nodes.")).toBeInTheDocument()
    })

    it('shows the targets validation error when the node list failed to load', async () => {
      stubs.listConfigObjects = ((kind: string) => {
        if (kind === 'audio.node') return Promise.reject(new Error('audio node service unreachable'))
        if (kind === 'media.playlist') return Promise.resolve({ serverTime: '', kind, objects: [] })
        if (kind === 'show.action') return Promise.resolve({ serverTime: '', kind, objects: [] })
        return Promise.resolve({
          serverTime: '',
          kind: 'night.session',
          objects: [{ id: 'winter-ridge-2026', label: 'Winter Ridge', show: 'winter-ridge', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' }],
        })
      }) as typeof stubs.listConfigObjects
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      const detail = 'resting.backgroundAudio.targets[0] names an audio.node that is not configured.'
      stubs.putNightSessionConfig = () => Promise.reject(new ApiError(detail, 400, PROBLEM_TYPE.showConfigFieldUnknownReference))
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      expect(await screen.findByText(detail)).toBeInTheDocument()
      expect(await screen.findByText('audio node service unreachable')).toBeInTheDocument()
    })

    it('shows the targets validation error when no audio node is declared', async () => {
      mockListConfigObjects([], [])
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      const detail = 'resting.backgroundAudio.targets[0] names an audio.node that is not configured.'
      stubs.putNightSessionConfig = () => Promise.reject(new ApiError(detail, 400, PROBLEM_TYPE.showConfigFieldUnknownReference))
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      expect(await screen.findByText(detail)).toBeInTheDocument()
      expect(screen.getByText('No audio node is declared.')).toBeInTheDocument()
    })

    it('clears the targets validation error when starting a new definition', async () => {
      mockListConfigObjects([], [{ id: 'audio-01' }])
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      const detail = 'resting.backgroundAudio.targets[0] names an audio.node that is not configured.'
      stubs.putNightSessionConfig = () => Promise.reject(new ApiError(detail, 400, PROBLEM_TYPE.showConfigFieldUnknownReference))
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
      expect(await screen.findByText(detail)).toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: 'New definition' }))
      fireEvent.click(await screen.findByRole('radio', { name: 'Inline items' }))
      expect(screen.queryByText(detail)).not.toBeInTheDocument()
    })
  })

  describe('deleting a definition', () => {
    it('is inert until the label is typed exactly, then deletes and closes the inspector', async () => {
      mockListConfigObjects()
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      const deleteButton = screen.getByRole('button', { name: 'Delete definition' })
      expect(deleteButton).toBeDisabled()

      const deleteSpy = vi.fn(() => Promise.resolve(undefined))
      stubs.deleteNightSessionConfig = deleteSpy
      fireEvent.change(screen.getByLabelText('Type Winter Ridge to confirm'), { target: { value: 'Winter Ridge' } })
      expect(deleteButton).not.toBeDisabled()
      fireEvent.click(deleteButton)

      await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('winter-ridge-2026'))
      await waitFor(() => expect(screen.queryByRole('button', { name: 'Save definition' })).not.toBeInTheDocument())
      expect(screen.queryByRole('row', { name: 'Edit Winter Ridge' })).not.toBeInTheDocument()
    })

    it('renders the coordinator’s refusal verbatim and keeps the definition open when the delete is refused', async () => {
      mockListConfigObjects()
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      stubs.deleteNightSessionConfig = () => Promise.reject(new ApiError('winter-ridge-2026 is currently named by night.session.active.', 409))
      renderDefinitions({ session: configWriteSession })
      await openWinterRidgeDefinition()
      fireEvent.change(screen.getByLabelText('Type Winter Ridge to confirm'), { target: { value: 'Winter Ridge' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete definition' }))
      expect(await screen.findByText('winter-ridge-2026 is currently named by night.session.active.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Save definition' })).toBeInTheDocument()
    })

    it('is disabled without config:write, however it is typed', async () => {
      mockListConfigObjects()
      stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      renderDefinitions({ session: { ...allowedSessionBase, scopes: [] } as never })
      await openWinterRidgeDefinition()
      fireEvent.change(screen.getByLabelText('Type Winter Ridge to confirm'), { target: { value: 'Winter Ridge' } })
      expect(screen.getByRole('button', { name: 'Delete definition' })).toBeDisabled()
    })

    it('switching to a different definition clears the refusal and the typed confirm text', async () => {
      stubs.listConfigObjects = ((kind: string) => {
        if (kind === 'show.action') return Promise.resolve({ serverTime: '', kind, objects: [] })
        if (kind === 'media.playlist') return Promise.resolve({ serverTime: '', kind, objects: [] })
        if (kind === 'audio.node') return Promise.resolve({ serverTime: '', kind, objects: [] })
        return Promise.resolve({
          serverTime: '',
          kind: 'night.session',
          objects: [
            { id: 'winter-ridge-2026', label: 'Winter Ridge', show: 'winter-ridge', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' },
            { id: 'spring-thaw-2026', label: 'Spring Thaw', show: 'winter-ridge', currentRevision: 1, updatedAt: '2026-08-28T00:00:00Z' },
          ],
        })
      }) as typeof stubs.listConfigObjects
      stubs.getNightSessionConfig = (id: string) =>
        Promise.resolve(id === 'spring-thaw-2026' ? { ...fullDefinitionResponse('Spring Thaw'), id: 'spring-thaw-2026' } : fullDefinitionResponse('Winter Ridge'))
      stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
      stubs.deleteNightSessionConfig = () => Promise.reject(new ApiError('winter-ridge-2026 is currently named by night.session.active.', 409))
      renderDefinitions({ session: configWriteSession })

      await openWinterRidgeDefinition()
      fireEvent.change(screen.getByLabelText('Type Winter Ridge to confirm'), { target: { value: 'Winter Ridge' } })
      fireEvent.click(screen.getByRole('button', { name: 'Delete definition' }))
      expect(await screen.findByText('winter-ridge-2026 is currently named by night.session.active.')).toBeInTheDocument()

      fireEvent.click(await screen.findByRole('row', { name: 'Edit Spring Thaw' }))
      await screen.findByDisplayValue('Spring Thaw')
      expect(screen.queryByText('winter-ridge-2026 is currently named by night.session.active.')).not.toBeInTheDocument()
      expect(screen.getByLabelText('Type Spring Thaw to confirm')).toHaveValue('')
      expect(screen.getByRole('button', { name: 'Delete definition' })).toBeDisabled()
    })
  })

  async function openNewDefinition() {
    fireEvent.click(screen.getByRole('button', { name: 'New definition' }))
    await screen.findByText('Draft · new definition')
    return { label: screen.getByLabelText('Label'), id: screen.getByLabelText('Definition id') }
  }

  it('fills a new definition id from the label until the id is edited', async () => {
    renderDefinitions({ session: configWriteSession })
    const { label, id } = await openNewDefinition()
    expect(screen.getByText('Made from the label. It cannot be changed after creation.')).toBeInTheDocument()

    fireEvent.change(label, { target: { value: 'Winter Ridge: Fri!' } })
    expect(id).toHaveValue('winter-ridge-fri')

    fireEvent.change(id, { target: { value: 'my-id' } })
    fireEvent.change(label, { target: { value: 'Something else' } })
    expect(id).toHaveValue('my-id')
  })

  it('fills the id again after Cancel, New definition, and opening a saved definition', async () => {
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    renderDefinitions({ session: configWriteSession })
    await screen.findByRole('row', { name: 'Edit Winter Ridge' })

    const resets = [
      () => fireEvent.click(screen.getByRole('button', { name: 'Cancel' })),
      () => {},
      async () => {
        await openWinterRidgeDefinition()
        await screen.findByDisplayValue('Winter Ridge')
      },
    ]
    for (const reset of resets) {
      const first = await openNewDefinition()
      fireEvent.change(first.id, { target: { value: 'typed-by-hand' } })
      await reset()
      const next = await openNewDefinition()
      fireEvent.change(next.label, { target: { value: 'Second Night' } })
      expect(next.id).toHaveValue('second-night')
    }
  })

  it('keeps a saved definition id when its label changes, and saves under that id', async () => {
    const sent: unknown[] = []
    mockListConfigObjects()
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Winter Ridge'))
    stubs.listAssets = () => Promise.resolve({ serverTime: '', assets: [audioAsset('asset-1', 'bed-seq', 'audio-01')] })
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      sent.push(args[0])
      return Promise.resolve(fullDefinitionResponse('Renamed'))
    }
    renderDefinitions({ session: configWriteSession })
    const label = await openWinterRidgeDefinition()
    const id = screen.getByLabelText('Definition id')
    const savedId = (id as HTMLInputElement).value
    expect(screen.getByText('This id cannot be changed.')).toBeInTheDocument()

    fireEvent.change(label, { target: { value: 'Renamed' } })
    expect(id).toHaveValue(savedId)
    fireEvent.click(screen.getByRole('button', { name: 'Save definition' }))
    await waitFor(() => expect(sent).toEqual([savedId]))
  })

  it('refuses a new definition whose id another show already uses', async () => {
    const put = vi.fn(() => Promise.resolve({}))
    stubs.putNightSessionConfig = put
    stubs.listConfigObjects = ((kind: string) =>
      Promise.resolve({
        serverTime: '',
        kind,
        objects: kind === 'night.session' ? [{ id: 'friday-night', label: 'Friday night', show: 'another-show', currentRevision: 1, updatedAt: '' }] : [],
      })) as never
    renderDefinitions({ session: configWriteSession })
    await screen.findByText('No definitions yet.')
    const { label } = await openNewDefinition()

    fireEvent.change(label, { target: { value: 'Friday night' } })
    expect(screen.getByText('This id is already used. Choose another id.')).toBeInTheDocument()
    const create = screen.getByRole('button', { name: 'Create definition' })
    expect(create).toBeDisabled()
    fireEvent.click(create)
    expect(put).not.toHaveBeenCalled()

    fireEvent.change(label, { target: { value: 'Saturday night' } })
    expect(screen.queryByText('This id is already used. Choose another id.')).not.toBeInTheDocument()
    expect(create).toBeEnabled()
  })

  it('says beside Create why it is disabled without an id', async () => {
    renderDefinitions({ session: configWriteSession })
    const { label } = await openNewDefinition()
    fireEvent.change(label, { target: { value: '!!!' } })
    expect(screen.getByRole('button', { name: 'Create definition' })).toBeDisabled()
    expect(screen.getByText('No definition id is set. Enter a label or an id.')).toBeInTheDocument()
  })

  it('shows a failed read and keeps it on screen with Create still offered', async () => {
    stubs.listConfigObjects = ((kind: string) =>
      kind === 'show.action'
        ? Promise.reject(new Error('The action list could not be read.'))
        : Promise.resolve({ serverTime: '', kind, objects: [] })) as never
    renderDefinitions({ session: configWriteSession })
    expect(await screen.findByText('The action list could not be read.')).toBeInTheDocument()
    const { label } = await openNewDefinition()
    fireEvent.change(label, { target: { value: 'Friday night' } })
    expect(screen.getByText('The action list could not be read.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Create definition' })).toBeEnabled()
  })

  async function fillNewDefinition() {
    stubs.listFPPPlaylistDefinitions = () =>
      Promise.resolve({ serverTime: '', definitions: [{ instanceUuid: 'uuid-1', playlistName: 'main' }] })
    stubs.listAssets = () =>
      Promise.resolve({ serverTime: '', assets: [{ id: 'a1', current: true, mediaType: 'fseq', targetKind: 'node', sequence: 'resting-seq', target: 'node-1' }] })
    renderDefinitions({ session: configWriteSession, fpp: [{ instanceId: 'fpp-1', instanceUuid: 'uuid-1' } as never] })
    await screen.findByText('No definitions yet.')
    const { label } = await openNewDefinition()
    fireEvent.change(label, { target: { value: 'Friday night' } })
    const [showFpp, restingFpp] = screen.getAllByLabelText('FPP')
    fireEvent.change(showFpp!, { target: { value: 'fpp-1' } })
    fireEvent.change(restingFpp!, { target: { value: 'fpp-1' } })
    fireEvent.change(screen.getByLabelText('Show playlist'), { target: { value: 'main' } })
    fireEvent.change(screen.getByLabelText('Resting playlist'), { target: { value: 'main' } })
    fireEvent.change(screen.getByLabelText('Resting sequence'), { target: { value: 'resting-seq' } })
    fireEvent.change(screen.getByLabelText('Read the length from'), { target: { value: 'node-1' } })
  }

  const notFound = () => Promise.reject(new ApiError('Not found.', 404, PROBLEM_TYPE.resourceNotFound))

  it('does not write over a definition created after the screen loaded', async () => {
    const put = vi.fn(() => Promise.resolve({}))
    stubs.putNightSessionConfig = put
    stubs.getNightSessionConfig = () => Promise.resolve(fullDefinitionResponse('Made elsewhere'))
    await fillNewDefinition()
    fireEvent.click(screen.getByRole('button', { name: 'Create definition' }))
    expect(await screen.findAllByText('This id is already used. Choose another id.')).not.toHaveLength(0)
    expect(screen.getByRole('button', { name: 'Create definition' })).toBeDisabled()
    expect(put).not.toHaveBeenCalled()
  })

  it('creates the definition when the id is free on the server', async () => {
    const sent: unknown[] = []
    stubs.putNightSessionConfig = (...args: unknown[]) => {
      sent.push(args[0])
      return Promise.resolve(fullDefinitionResponse('Friday night'))
    }
    stubs.getNightSessionConfig = notFound
    await fillNewDefinition()
    fireEvent.click(screen.getByRole('button', { name: 'Create definition' }))
    await waitFor(() => expect(sent).toEqual(['friday-night']))
  })

  it('writes nothing when the id cannot be checked', async () => {
    const put = vi.fn(() => Promise.resolve({}))
    stubs.putNightSessionConfig = put
    stubs.getNightSessionConfig = () => Promise.reject(new Error('no route to host'))
    await fillNewDefinition()
    fireEvent.click(screen.getByRole('button', { name: 'Create definition' }))
    expect(await screen.findByText('no route to host')).toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()
  })

  it('cuts a long derived id to 64 characters without a trailing hyphen', async () => {
    renderDefinitions({ session: configWriteSession })
    const { label, id } = await openNewDefinition()
    fireEvent.change(label, { target: { value: `${'a'.repeat(63)} bcdefg` } })
    expect(id).toHaveValue('a'.repeat(63))
    fireEvent.change(label, { target: { value: 'b'.repeat(70) } })
    expect(id).toHaveValue('b'.repeat(64))
  })
})

describe('ShowNight stop hold', () => {
  afterEach(cleanup)
  const nightCommandSession = {
    serverTime: '2026-09-23T20:07:00Z',
    authenticated: true,
    principal: { id: 'p', name: 'op', role: 'operator', disabled: false },
    session: null,
    credentialForm: 'session',
    scopes: ['night:command'],
    scopesState: 'current',
    bootstrapRequired: false,
  } as never
  const hold = { reason: 'The show was stopped with Stop.', at: '2026-09-23T20:05:00Z', principal: 'bench' }

  const live = { kind: 'live', connectedAt: 0 } as const
  const reason = 'Coordinator words for this refusal.'
  const listed = (...commands: string[]) =>
    session({ withheldCommands: commands.map((command) => ({ command, withheldReason: reason })) } as Partial<NightSessionState>)
  const tree = (model: Partial<Model>) => (
    <ModelContext.Provider value={{ ...initialModel(), connection: live, session: nightCommandSession, ...model }}>
      <MemoryRouter>
        <ShowNight />
      </MemoryRouter>
    </ModelContext.Provider>
  )
  const button = (name: string) => screen.getByRole('button', { name })

  it('disables a listed command, Resume included, and shows the reason as text', () => {
    render(tree({ nightSession: listed('start-preshow', 'resume-show') }))
    expect(button('Start preshow')).toBeDisabled()
    expect(button('Resume')).toBeDisabled()
    expect(screen.getAllByText(reason)).toHaveLength(2)
    expect(button('Run readiness')).toBeEnabled()
  })

  it('leaves every command enabled when the coordinator sends no list', () => {
    render(tree({ nightSession: session() }))
    expect(button('Start preshow')).toBeEnabled()
    expect(button('Resume')).toBeEnabled()
  })

  it('shows the missing permission and not the coordinator reason', () => {
    render(tree({ nightSession: listed('start-preshow', 'resume-show'), session: { ...(nightCommandSession as object), scopes: [] } as never }))
    expect(button('Start preshow')).toBeDisabled()
    expect(button('Start preshow').getAttribute('title')).toContain('night:command')
    expect(screen.queryByText(reason)).not.toBeInTheDocument()
  })

  it('enables the command again when the stream drops the reason', () => {
    const view = render(tree({ nightSession: listed('start-preshow') }))
    expect(button('Start preshow')).toBeDisabled()
    view.rerender(tree({ nightSession: listed() }))
    expect(button('Start preshow')).toBeEnabled()
    expect(screen.queryByText(reason)).not.toBeInTheDocument()
  })

  it('enables listed commands while the connection is lost', () => {
    const lost = { kind: 'reconnecting', attempt: 1, nextAttemptAt: 0, lastError: 'gone' } as const
    render(tree({ nightSession: listed('start-preshow', 'resume-show'), connection: lost }))
    expect(button('Start preshow')).toBeEnabled()
    expect(button('Resume')).toBeEnabled()
    expect(screen.queryByText(reason)).not.toBeInTheDocument()
  })

  it('disables nothing for a command name it does not know', () => {
    render(tree({ nightSession: listed('a-command-from-later') }))
    for (const name of ['Prepare site', 'Run readiness', 'Start preshow', 'Start night', 'Request final show', 'Resume']) {
      expect(button(name)).toBeEnabled()
    }
    expect(screen.queryByText(reason)).not.toBeInTheDocument()
  })

  it('disables the Run readiness link with the button', () => {
    render(tree({ nightSession: listed('run-readiness') }))
    expect(button('Run readiness')).toBeDisabled()
    expect(button('Run readiness again')).toBeDisabled()
    expect(button('Run readiness again')).toHaveAttribute('title', reason)
  })

  it('never disables the commands that end a night', () => {
    render(tree({ nightSession: listed('fade-out-night', 'power-down-presentation', 'end-session') }))
    for (const name of ['Fade out night', 'Power down presentation', 'End session']) expect(button(name)).toBeEnabled()
  })

  it('sends resume-show while held and shows the hold on the status line', async () => {
    const sent: string[] = []
    stubs.dispatchNightCommand = (...args: never[]) => {
      sent.push((args as unknown[])[0] as string)
      return Promise.resolve(commandResponse('resume-show'))
    }
    renderScreen({ nightSession: session({ stopHold: hold }), session: nightCommandSession })
    expect(screen.getByText('Stopped by bench')).toBeInTheDocument()
    expect(screen.getByText('Resume starts the show from its first song.')).toBeInTheDocument()
    const resume = screen.getByRole('button', { name: 'Resume' })
    expect(resume).toBeEnabled()
    fireEvent.click(resume)
    const confirm = screen.getByRole('dialog', { name: 'Start the show playlist from its first song now?' })
    expect(sent).toEqual([])
    fireEvent.click(within(confirm).getByRole('button', { name: 'Resume' }))
    await waitFor(() => expect(sent).toEqual(['resume-show']))
  })
})

describe('ShowNight cue catalog deploy', () => {
  afterEach(() => cleanup())

  it('offers the deploy under Lifecycle commands, naming the active show', async () => {
    renderScreen({
      nightSession: session(),
      currentRuns: { serverTime: '2026-08-28T21:07:00Z', activeShow: { configured: true, show: 'winter-ridge-2026', generation: 1 }, runs: [] } as never,
    })
    const section = screen.getByRole('heading', { name: 'Lifecycle commands' }).closest('section') as HTMLElement
    expect(within(section).getByRole('button', { name: 'Deploy cue catalog' })).toBeDisabled()
    expect(within(section).getByText('Deploys the cue catalog of winter-ridge-2026 to its nodes.')).toBeInTheDocument()
  })
})

describe('Show Night outputs', () => {
  const AT = '2026-08-28T21:07:00Z'
  const reported = (kind: string, id: string, signal: string, value: unknown) =>
    ({ resource: { kind, id }, signal, value, unit: null, state: 'current', reason: null, observedAt: AT, collectedAt: AT, source: 'test', quality: 'direct', validForSeconds: 45 }) as never
  const garage = (state: string, item: string) =>
    makeNode('garage', {
      label: 'Garage',
      audio: [
        reported('node', 'garage', 'node.audio.engine.state', 'usable'),
        reported('node', 'garage', 'node.audio.program.state', 'usable'),
        reported('audio_session', 's1', 'audio_session.state', state),
        reported('audio_session', 's1', 'audio_session.source_role', 'cue'),
        reported('audio_session', 's1', 'audio_session.playlist.item_id', item),
      ],
    })
  const live = (over: Partial<Model>): Model =>
    ({ ...initialModel(), connection: { kind: 'live', connectedAt: 0 }, nightSession: session(), serverTime: AT, serverTimeReceivedAt: Date.now(), currentRuns: makeCurrentRuns({ activeShow: { configured: true, show: 'winter' } as never }), ...over }) as Model
  const tree = (model: Model) => (
    <ModelContext.Provider value={model}>
      <MemoryRouter>
        <ShowNight />
      </MemoryRouter>
    </ModelContext.Provider>
  )
  const section = () => within(screen.getByRole('region', { name: 'Outputs, scrollable' }))
  const row = (text: string) => within(section().getByText(text).closest('tr') as HTMLElement)

  beforeEach(() => {
    stubs.listConfigObjects = (kind: string) =>
      Promise.resolve({
        serverTime: '',
        kind,
        objects:
          kind === 'audio.node'
            ? [{ id: 'garage', label: 'hw:0', programChannels: [1, 2], currentRevision: 1, updatedAt: '' }]
            : kind === 'show.surface'
              ? [{ id: 'wall', label: 'Wall', show: 'winter', currentRevision: 1, updatedAt: '' }]
              : [],
      })
    stubs.getShowSurface = () => Promise.resolve({ id: 'wall', payload: { name: 'House wall', node: 'projector 1' } })
    stubs.getResolumeInstancesConfig = () => Promise.resolve({ payload: { instances: [{ id: 'arena', url: '' }] } })
  })
  afterEach(() => {
    cleanup()
    vi.useRealTimers()
    stubs.listConfigObjects = () => Promise.resolve({ serverTime: '', kind: 'night.session', objects: [] })
    stubs.getShowSurface = () => new Promise(() => {})
    stubs.getResolumeInstancesConfig = () => Promise.resolve({ payload: { instances: [] } })
  })

  it('changes a row when the stream updates, without a reload', async () => {
    const view = render(tree(live({ nodes: [garage('playing', 'carol')] })))
    await section().findByText('House wall')
    expect(row('Program audio').getByText('Playing')).toBeInTheDocument()
    expect(row('Program audio').getByText('carol')).toBeInTheDocument()

    view.rerender(tree(live({ nodes: [garage('paused', 'carol')] })))
    expect(row('Program audio').getByText('Paused')).toBeInTheDocument()
    expect(row('Program audio').queryByText('Playing')).not.toBeInTheDocument()
  })

  it('keeps a configured output that never reported, and links each row to its detail screen', async () => {
    render(tree(live({ nodes: [garage('playing', 'carol')], resolume: [makeResolumeInstance('arena')] })))
    await section().findByText('House wall')
    expect(row('House wall').getByText('Not reporting')).toBeInTheDocument()
    expect(row('House wall').queryByText('Stopped')).not.toBeInTheDocument()
    expect(section().getByRole('link', { name: 'Garage' })).toHaveAttribute('href', '/monitor/fleet/node/garage')
    expect(section().getByRole('link', { name: 'projector 1' })).toHaveAttribute('href', '/monitor/fleet/node/projector%201')
    expect(section().getByRole('link', { name: 'arena' })).toHaveAttribute('href', '/settings/resolume/arena')
  })

  it('keeps an unchanged report while the stream is connected, and turns it old once the stream is lost', () => {
    vi.useFakeTimers()
    const model = live({ nodes: [garage('playing', 'carol')] })
    const view = render(tree(model))
    act(() => vi.advanceTimersByTime(600_000))
    expect(row('Program audio').getByText('Playing')).toBeInTheDocument()
    expect(row('Program audio').getByText('10 m ago')).toBeInTheDocument()

    view.rerender(tree({ ...model, connection: { kind: 'reconnecting', attempt: 1, nextAttemptAt: 0, lastError: '' } }))
    act(() => vi.advanceTimersByTime(30_000))
    expect(row('Program audio').getByText('Playing')).toBeInTheDocument()
    act(() => vi.advanceTimersByTime(30_000))
    expect(row('Program audio').getByText('Old report')).toBeInTheDocument()
    expect(row('Program audio').queryByText('Playing')).not.toBeInTheDocument()
  })

  it('says a list could not be read, still shows what reports, and reads it again on request', async () => {
    const works = stubs.listConfigObjects
    stubs.listConfigObjects = (kind: string) => (kind === 'audio.node' ? Promise.reject(new Error('refused')) : works(...([kind] as never[])))
    render(tree(live({ nodes: [garage('playing', 'carol')] })))
    expect(await screen.findByText(/The list of audio nodes could not be read/)).toBeInTheDocument()
    expect(row('Program audio').getByText('Playing')).toBeInTheDocument()
    stubs.listConfigObjects = works
    fireEvent.click(screen.getByRole('button', { name: 'Read the lists again' }))
    await waitFor(() => expect(screen.queryByText(/The list of audio nodes could not be read/)).not.toBeInTheDocument())
  })

  it('folds a long list but never a row that needs a look', async () => {
    const ids = Array.from({ length: 12 }, (_, index) => `n${index}`)
    stubs.listConfigObjects = (kind: string) =>
      Promise.resolve({ kind, objects: kind === 'audio.node' ? ids.map((id) => ({ id, label: '', programChannels: [], currentRevision: 1, updatedAt: '' })) : [] })
    stubs.getResolumeInstancesConfig = () => Promise.resolve({ payload: { instances: [] } })
    const nodes = ids.slice(0, 11).map((id) => makeNode(id, { audio: [reported('node', id, 'node.audio.engine.state', 'usable'), reported('node', id, 'node.audio.program.state', 'usable')] }))
    render(tree(live({ nodes })))
    const more = await screen.findByRole('button', { name: 'Show all 12 outputs' })
    expect(section().getByText('n11')).toBeInTheDocument()
    expect(section().getAllByText('Program audio')).toHaveLength(8)
    fireEvent.click(more)
    expect(section().getAllByText('Program audio')).toHaveLength(12)
  })
})
