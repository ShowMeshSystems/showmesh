import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api'
import { PROBLEM_TYPE } from '../api/problem'
import type { AudioSessionCommandResult, FPPCommandResult, Model, Node, ResolumeActionResult } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'
import { WeatherDelayProvider } from '../app/WeatherDelayContext'
import { LiveControl } from './LiveControl'
import { describeFPPOutcome, formatPosition, outputRows, transportState } from './liveControlModel'

const stubs = vi.hoisted(() => ({
  listConfigObjects: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowCue: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowAction: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listObservations: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioSettingsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  startFPPPlaylist: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  stopFPPPlaylistGracefully: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getResolumeComposition: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  blackoutResolume: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  prepareAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  alignedStartAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  startAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  pauseAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  resumeAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  advanceAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  applyAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  stopAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  clearAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  seekAudioSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  setAudioSessionGain: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  fadeAudioSessionGain: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  muteAudioSessionOutput: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  unmuteAudioSessionOutput: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listFPPPlaylistDefinitions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  emergencyStop: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  dispatchNightCommand: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNightSessionActiveConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNightSessionConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  emergencyStopPowerDown: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  armEmergencyStopHardStop: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  fireEmergencyStopHardStop: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  activateCue: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getWeatherDelayState: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  startWeatherDelay: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  cancelNightForWeather: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  resumeFromWeatherDelay: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
}))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    listConfigObjects: (...args: never[]) => stubs.listConfigObjects(...args),
    getShowCue: (...args: never[]) => stubs.getShowCue(...args),
    getShowAction: (...args: never[]) => stubs.getShowAction(...args),
    listAssets: (...args: never[]) => stubs.listAssets(...args),
    listObservations: (...args: never[]) => stubs.listObservations(...args),
    getAudioSettingsConfig: (...args: never[]) => stubs.getAudioSettingsConfig(...args),
    startFPPPlaylist: (...args: never[]) => stubs.startFPPPlaylist(...args),
    stopFPPPlaylistGracefully: (...args: never[]) => stubs.stopFPPPlaylistGracefully(...args),
    getResolumeComposition: (...args: never[]) => stubs.getResolumeComposition(...args),
    blackoutResolume: (...args: never[]) => stubs.blackoutResolume(...args),
    prepareAudioSession: (...args: never[]) => stubs.prepareAudioSession(...args),
    alignedStartAudioSession: (...args: never[]) => stubs.alignedStartAudioSession(...args),
    startAudioSession: (...args: never[]) => stubs.startAudioSession(...args),
    pauseAudioSession: (...args: never[]) => stubs.pauseAudioSession(...args),
    resumeAudioSession: (...args: never[]) => stubs.resumeAudioSession(...args),
    advanceAudioSession: (...args: never[]) => stubs.advanceAudioSession(...args),
    applyAudioSession: (...args: never[]) => stubs.applyAudioSession(...args),
    stopAudioSession: (...args: never[]) => stubs.stopAudioSession(...args),
    clearAudioSession: (...args: never[]) => stubs.clearAudioSession(...args),
    seekAudioSession: (...args: never[]) => stubs.seekAudioSession(...args),
    setAudioSessionGain: (...args: never[]) => stubs.setAudioSessionGain(...args),
    fadeAudioSessionGain: (...args: never[]) => stubs.fadeAudioSessionGain(...args),
    muteAudioSessionOutput: (...args: never[]) => stubs.muteAudioSessionOutput(...args),
    unmuteAudioSessionOutput: (...args: never[]) => stubs.unmuteAudioSessionOutput(...args),
    listFPPPlaylistDefinitions: (...args: never[]) => stubs.listFPPPlaylistDefinitions(...args),
    emergencyStop: (...args: never[]) => stubs.emergencyStop(...args),
    dispatchNightCommand: (...args: never[]) => stubs.dispatchNightCommand(...args),
    getNightSessionActiveConfig: (...args: never[]) => stubs.getNightSessionActiveConfig(...args),
    getNightSessionConfig: (...args: never[]) => stubs.getNightSessionConfig(...args),
    getCurrentNightSession: () => new Promise(() => {}),
    emergencyStopPowerDown: (...args: never[]) => stubs.emergencyStopPowerDown(...args),
    armEmergencyStopHardStop: (...args: never[]) => stubs.armEmergencyStopHardStop(...args),
    fireEmergencyStopHardStop: (...args: never[]) => stubs.fireEmergencyStopHardStop(...args),
    activateCue: (...args: never[]) => stubs.activateCue(...args),
    getWeatherDelayState: (...args: never[]) => stubs.getWeatherDelayState(...args),
    startWeatherDelay: (...args: never[]) => stubs.startWeatherDelay(...args),
    cancelNightForWeather: (...args: never[]) => stubs.cancelNightForWeather(...args),
    resumeFromWeatherDelay: (...args: never[]) => stubs.resumeFromWeatherDelay(...args),
  }
})

const observation = (signal: string, value: unknown, state = 'current', kind = 'surface', id = 'front') =>
  ({
    resource: { kind, id },
    signal,
    value,
    unit: null,
    state,
    reason: null,
    observedAt: '2026-08-28T21:06:58Z',
    collectedAt: '2026-08-28T21:06:58Z',
    source: 'agent',
    quality: 'reported',
  }) as unknown as Node['render'][number]

function node(nodeId: string, render: Node['render']): Node {
  return {
    nodeId,
    label: nodeId,
    capabilities: [{ id: 'transport.ndi.send', version: 1 }],
    controlPlane: { state: 'online', reason: null },
    evidence: { hello: observation('h', 1), lastWill: observation('l', 1), heartbeat: observation('b', 1) },
    declaration: {},
    render,
    audio: [],
    clock: [],
    fppConnect: [],
  } as unknown as Node
}

function renderScreen(model: Partial<Model>) {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), ...model }}>
      <MemoryRouter>
        <WeatherDelayProvider>
          <LiveControl />
        </WeatherDelayProvider>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

const cue = (id: string, sequence: string) => ({
  id,
  payload: {
    outputs: {
      audio: { asset: sequence, startOffsetMillis: 0 },
      announcement: { policy: 'duck', duckGainDb: -18, fadeMillis: 500 },
    },
  },
})

/** Two announcement cues: one whose audio sequence has a current asset, one whose does not. */
async function renderAnnouncements() {
  const cues = [cue('welcome', 'welcome-vo'), cue('closing', 'closing-vo')]
  stubs.listConfigObjects = () => Promise.resolve({ objects: cues.map((c) => ({ id: c.id })) })
  stubs.getShowCue = ((id: string) => Promise.resolve(cues.find((c) => c.id === id))) as never
  stubs.listAssets = () =>
    Promise.resolve({ assets: [{ sequence: 'welcome-vo', current: true }, { sequence: 'closing-vo', current: false }] })
  renderScreen({ currentRuns: { activeShow: { configured: true, show: 'winter-ridge-2026' } } as never })
  await screen.findByText('Cues with an announcement output · 2')
}

describe('Live Control', () => {
  afterEach(() => {
    cleanup()
    stubs.listConfigObjects = () => new Promise(() => {})
    stubs.getShowCue = () => new Promise(() => {})
    stubs.getShowAction = () => new Promise(() => {})
    stubs.listAssets = () => new Promise(() => {})
    stubs.listObservations = () => new Promise(() => {})
    stubs.getAudioSettingsConfig = () => new Promise(() => {})
    stubs.startFPPPlaylist = () => new Promise(() => {})
    stubs.stopFPPPlaylistGracefully = () => new Promise(() => {})
    stubs.getResolumeComposition = () => new Promise(() => {})
    stubs.blackoutResolume = () => new Promise(() => {})
    stubs.prepareAudioSession = () => new Promise(() => {})
    stubs.alignedStartAudioSession = () => new Promise(() => {})
    stubs.startAudioSession = () => new Promise(() => {})
    stubs.pauseAudioSession = () => new Promise(() => {})
    stubs.resumeAudioSession = () => new Promise(() => {})
    stubs.advanceAudioSession = () => new Promise(() => {})
    stubs.stopAudioSession = () => new Promise(() => {})
    stubs.clearAudioSession = () => new Promise(() => {})
    stubs.seekAudioSession = () => new Promise(() => {})
    stubs.setAudioSessionGain = () => new Promise(() => {})
    stubs.fadeAudioSessionGain = () => new Promise(() => {})
    stubs.muteAudioSessionOutput = () => new Promise(() => {})
    stubs.unmuteAudioSessionOutput = () => new Promise(() => {})
    stubs.listFPPPlaylistDefinitions = () => new Promise(() => {})
    stubs.emergencyStop = () => new Promise(() => {})
    stubs.emergencyStopPowerDown = () => new Promise(() => {})
    stubs.armEmergencyStopHardStop = () => new Promise(() => {})
    stubs.fireEmergencyStopHardStop = () => new Promise(() => {})
    stubs.activateCue = () => new Promise(() => {})
    stubs.getWeatherDelayState = () => new Promise(() => {})
    stubs.startWeatherDelay = () => new Promise(() => {})
    stubs.cancelNightForWeather = () => new Promise(() => {})
    stubs.resumeFromWeatherDelay = () => new Promise(() => {})
  })

  const fppInstance = (playerState = 'stopped') =>
    ({
      instanceId: 'main-player',
      health: 'healthy',
      observations: [observation('fpp.status.player_state', playerState, 'current', 'fpp', 'main-player')],
      instanceUuidChange: null,
    }) as never

  const commandAllowedSession = {
    serverTime: '2026-08-28T21:07:00Z',
    authenticated: true,
    principal: { id: 'p', name: 'op', role: 'operator', disabled: false },
    session: null,
    credentialForm: 'session',
    scopes: ['fpp:command'],
    scopesState: 'current',
    bootstrapRequired: false,
  } as never

  const audioAllowedSession = {
    serverTime: '2026-08-28T21:07:00Z',
    authenticated: true,
    principal: { id: 'p', name: 'op', role: 'operator', disabled: false },
    session: null,
    credentialForm: 'session',
    scopes: ['audio:command'],
    scopesState: 'current',
    bootstrapRequired: false,
  } as never

  const emergencyAllowedSession = {
    serverTime: '2026-08-28T21:07:00Z',
    authenticated: true,
    principal: { id: 'p', name: 'op', role: 'operator', disabled: false },
    session: null,
    credentialForm: 'session',
    scopes: ['show:emergencystop:invoke'],
    scopesState: 'current',
    bootstrapRequired: false,
  } as never

  const weatherDelayAllowedSession = {
    serverTime: '2026-08-28T21:07:00Z',
    authenticated: true,
    principal: { id: 'p', name: 'op', role: 'operator', disabled: false },
    session: null,
    credentialForm: 'session',
    scopes: ['show:weatherdelay:invoke'],
    scopesState: 'current',
    bootstrapRequired: false,
  } as never

  function audioCommandResult(overrides: Partial<AudioSessionCommandResult> = {}): AudioSessionCommandResult {
    return {
      commandId: 'cmd-1',
      idempotencyKey: 'key-1',
      action: 'audio.session.start',
      nodeId: 'audio-node-01',
      sessionId: 'bg-holiday-01',
      replay: false,
      outcome: 'started',
      reason: '',
      dispatchedAt: '2026-08-28T21:05:42Z',
      resolvedAt: '2026-08-28T21:05:44Z',
      attributionDegraded: false,
      ...overrides,
    } as AudioSessionCommandResult
  }

  /**
   * One declared audio.node, no observed sessions, and a typed session id,
   * with the drawer opened and its session opened: the minimal ready state
   * every dispatch test builds on. Returns the drawer, where the target,
   * transport, seek, gain, mute and clear controls all now live.
   */
  async function renderAudioSessionsReady(opts: { fps?: number; nodes?: { id: string; label: string }[] } = {}) {
    stubs.listConfigObjects = ((kind: string) => {
      if (kind === 'audio.node') return Promise.resolve({ objects: opts.nodes ?? [{ id: 'audio-node-01', label: 'Front porch node' }] })
      return Promise.resolve({ objects: [] })
    }) as never
    stubs.listObservations = () => Promise.resolve({ observations: [] })
    stubs.getAudioSettingsConfig =
      opts.fps === undefined
        ? () => Promise.reject(new Error('unavailable'))
        : () => Promise.resolve({ payload: { ltcFrameRate: opts.fps } } as never)
    renderScreen({ session: audioAllowedSession })
    fireEvent.click(await screen.findByRole('button', { name: /Audio sessions/ }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Session id'), { target: { value: 'bg-holiday-01' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Open' }))
    return dialog
  }

  it('stacks the controls on the left and pins emergency stop and output evidence in the side column', () => {
    renderScreen({})
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual([
      'Transport',
      'Night lifecycle',
      'Announcements',
      'Macros',
      'Actions',
      'Emergency stop',
      'Output status',
    ])
  })

  it('dispatches blackout and reports its evidence outcome', async () => {
    stubs.getResolumeComposition = () => Promise.reject(new ApiError('not found', 404))
    stubs.blackoutResolume = vi.fn(() => Promise.resolve({ outcome: 'confirmed', outcomeReason: 'Arena reported blackout.', replay: false, attributionDegraded: false } as ResolumeActionResult))
    renderScreen({ session: {
      serverTime: '2026-08-28T21:07:00Z', authenticated: true,
      principal: { id: 'p', name: 'op', role: 'operator', disabled: false }, session: null,
      credentialForm: 'session', scopes: ['resolume:action'], scopesState: 'current', bootstrapRequired: false,
    } as never })
    fireEvent.click(screen.getByRole('button', { name: 'Resolume blackout' }))
    expect(await screen.findByText('Confirmed')).toBeInTheDocument()
    expect(stubs.blackoutResolume).toHaveBeenCalledTimes(1)
  })


  const nightCommandSession = {
    serverTime: '2026-09-23T20:07:00Z',
    authenticated: true,
    principal: { id: 'p', name: 'op', role: 'operator', disabled: false },
    session: null,
    credentialForm: 'session',
    scopes: ['night:command', 'show:emergencystop:invoke'],
    scopesState: 'current',
    bootstrapRequired: false,
  } as never

  const live = { kind: 'live', connectedAt: 0 } as const
  const reason = 'Coordinator words for this refusal.'
  const listed = (...commands: string[]) =>
    ({ state: 'live', withheldCommands: commands.map((command) => ({ command, withheldReason: reason })) }) as never
  const tree = (model: Partial<Model>) => (
    <ModelContext.Provider value={{ ...initialModel(), connection: live, session: nightCommandSession, ...model }}>
      <MemoryRouter>
        <WeatherDelayProvider>
          <LiveControl />
        </WeatherDelayProvider>
      </MemoryRouter>
    </ModelContext.Provider>
  )
  const lifecycle = (name: string) => within(screen.getByRole('region', { name: 'Night lifecycle' })).getByRole('button', { name })
  const resumeButton = () => within(screen.getByRole('region', { name: 'Emergency stop' })).getByRole('button', { name: 'Resume' })

  it('disables a listed command, Resume beside the stop buttons included, and shows the reason', () => {
    render(tree({ nightSession: listed('start-preshow', 'resume-show') }))
    expect(lifecycle('Start preshow')).toBeDisabled()
    expect(resumeButton()).toBeDisabled()
    expect(screen.getByText(reason)).toBeInTheDocument()
    expect(screen.getByText(`Resume: ${reason}`)).toBeInTheDocument()
    expect(lifecycle('Run readiness')).toBeEnabled()
  })

  it('leaves every night command enabled when the coordinator sends no list', () => {
    render(tree({ nightSession: { state: 'live' } as never }))
    expect(lifecycle('Start preshow')).toBeEnabled()
    expect(resumeButton()).toBeEnabled()
  })

  it('shows the missing permission and not the coordinator reason', () => {
    render(tree({ nightSession: listed('start-preshow', 'resume-show'), session: { ...(nightCommandSession as object), scopes: [] } as never }))
    expect(lifecycle('Start preshow')).toBeDisabled()
    expect(lifecycle('Start preshow').getAttribute('title')).toContain('night:command')
    expect(screen.queryByText(reason)).not.toBeInTheDocument()
  })

  it('enables the command again when the stream drops the reason', () => {
    const view = render(tree({ nightSession: listed('start-preshow') }))
    expect(lifecycle('Start preshow')).toBeDisabled()
    view.rerender(tree({ nightSession: listed() }))
    expect(lifecycle('Start preshow')).toBeEnabled()
    expect(screen.queryByText(reason)).not.toBeInTheDocument()
  })

  it('enables listed commands while the connection is lost', () => {
    const lost = { kind: 'reconnecting', attempt: 1, nextAttemptAt: 0, lastError: 'gone' } as const
    render(tree({ nightSession: listed('start-preshow', 'resume-show'), connection: lost }))
    expect(lifecycle('Start preshow')).toBeEnabled()
    expect(resumeButton()).toBeEnabled()
  })

  it('never disables the commands that end a night', () => {
    render(tree({ nightSession: listed('fade-out-night', 'power-down-presentation', 'end-session') }))
    for (const name of ['Fade out night', 'Power down presentation', 'End session']) expect(lifecycle(name)).toBeEnabled()
  })

  it('sends resume-show from Live Control while Stop holds the night', async () => {
    const sent: string[] = []
    stubs.dispatchNightCommand = (...args: never[]) => {
      sent.push((args as unknown[])[0] as string)
      return Promise.resolve({})
    }
    renderScreen({
      session: nightCommandSession,
      nightSession: { state: 'live', stopHold: { reason: 'The show was stopped with Stop.', at: '2026-09-23T20:05:00Z' } } as never,
    })
    const resume = within(screen.getByRole('region', { name: 'Emergency stop' })).getByRole('button', { name: 'Resume' })
    expect(resume).toBeEnabled()
    fireEvent.click(resume)
    const confirm = screen.getByRole('dialog', { name: 'Start the show playlist from its first song now?' })
    expect(sent).toEqual([])
    fireEvent.click(within(confirm).getByRole('button', { name: 'Resume' }))
    await waitFor(() => expect(sent).toEqual(['resume-show']))
  })

  it('gates every emergency-stop control on show:emergencystop:invoke, disabled with the real reason, never hidden', () => {
    renderScreen({
      session: {
        serverTime: '2026-08-28T21:07:00Z',
        authenticated: true,
        principal: { id: 'p', name: 'op', role: 'viewer', disabled: false },
        session: null,
        credentialForm: 'session',
        scopes: [],
        scopesState: 'current',
        bootstrapRequired: false,
      } as never,
    })
    const region = screen.getByRole('region', { name: 'Emergency stop' })
    const stop = within(region).getByRole('button', { name: 'Stop' })
    const stopPowerDown = within(region).getByRole('button', { name: 'Stop and power down' })
    const arm = within(region).getByRole('button', { name: 'Arm hard stop' })
    const fire = within(region).getByRole('button', { name: 'Fire hard stop' })
    for (const button of [stop, stopPowerDown, arm, fire]) {
      expect(button).toBeDisabled()
      expect(button).toHaveAttribute('title', expect.stringMatching(/operator|sign in|permission/i))
    }
  })

  it('confirms level 1 stop, dispatches it, and reports per-instance and follow-up outcomes honestly', async () => {
    const nativeConfirm = vi.spyOn(window, 'confirm')
    stubs.emergencyStop = vi.fn(() =>
      Promise.resolve({
        level: 'stop',
        idempotencyKey: 'k1',
        stopOutcomes: [
          { instanceId: 'main-player', targetKind: 'fpp', outcome: 'confirmed', outcomeReason: 'Stopped.', dispatchedAt: null, replay: false },
          { instanceId: 'lobby-player', targetKind: 'fpp', outcome: 'failed', outcomeReason: 'Unreachable.', dispatchedAt: null, replay: false },
        ],
        noInstancesConfigured: false,
        followUps: [{ actionId: 'act-1', label: 'Notify staff', outcome: 'confirmed', outcomeReason: 'Ran.' }],
      }),
    )
    renderScreen({ session: emergencyAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    expect(stubs.emergencyStop).not.toHaveBeenCalled()
    fireEvent.click(within(screen.getByRole('dialog', { name: 'Stop every configured FPP instance now?' })).getByRole('button', { name: 'Stop' }))
    expect(nativeConfirm).not.toHaveBeenCalled()
    expect(await screen.findByText('main-player')).toBeInTheDocument()
    expect(screen.getByText('lobby-player')).toBeInTheDocument()
    expect(screen.getAllByText('confirmed')).toHaveLength(2)
    expect(screen.getByText('failed')).toBeInTheDocument()
    expect(screen.getByText('Unreachable.')).toBeInTheDocument()
    expect(screen.getByText('Notify staff')).toBeInTheDocument()
    expect(stubs.emergencyStop).toHaveBeenCalledTimes(1)
  })

  it('groups stopOutcomes by target kind so an operator reads what stopped, refused, or was never reached per kind', async () => {
    stubs.emergencyStop = vi.fn(() =>
      Promise.resolve({
        level: 'stop',
        idempotencyKey: 'k1',
        stopOutcomes: [
          { instanceId: 'main-player', targetKind: 'fpp', outcome: 'confirmed', outcomeReason: 'Stopped.', dispatchedAt: null, replay: false },
          { instanceId: 'stage-node', targetKind: 'node', outcome: 'confirmed', outcomeReason: 'Silenced.', dispatchedAt: null, replay: false },
          { instanceId: 'arena-1', targetKind: 'resolume', outcome: 'failed', outcomeReason: 'Transport error.', dispatchedAt: null, replay: false },
        ],
        noInstancesConfigured: false,
        followUps: [],
      }),
    )
    renderScreen({ session: emergencyAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    fireEvent.click(within(screen.getByRole('dialog', { name: 'Stop every configured FPP instance now?' })).getByRole('button', { name: 'Stop' }))
    expect(await screen.findByText('main-player')).toBeInTheDocument()

    expect(screen.getByRole('region', { name: 'Emergency stop, per FPP target' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Emergency stop, per audio node target' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Emergency stop, per Resolume target' })).toBeInTheDocument()
    expect(screen.getByText('stage-node')).toBeInTheDocument()
    expect(screen.getByText('arena-1')).toBeInTheDocument()
    expect(screen.getByText('Transport error.')).toBeInTheDocument()
  })

  it('sends nothing when level 1 stop’s confirmation is cancelled', () => {
    stubs.emergencyStop = vi.fn(() => new Promise(() => {}))
    renderScreen({ session: emergencyAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    fireEvent.click(within(screen.getByRole('dialog', { name: 'Stop every configured FPP instance now?' })).getByRole('button', { name: 'Cancel' }))
    expect(stubs.emergencyStop).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog', { name: 'Stop every configured FPP instance now?' })).not.toBeInTheDocument()
  })

  it('asks in the app before level 2 stop and posts only on confirm', () => {
    const nativeConfirm = vi.spyOn(window, 'confirm')
    stubs.emergencyStopPowerDown = vi.fn(() => new Promise(() => {}))
    renderScreen({ session: emergencyAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Stop and power down' }))
    let dialog = within(screen.getByRole('dialog', { name: 'Stop and power down now?' }))
    expect(stubs.emergencyStopPowerDown).not.toHaveBeenCalled()
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }))
    expect(stubs.emergencyStopPowerDown).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Stop and power down' }))
    dialog = within(screen.getByRole('dialog', { name: 'Stop and power down now?' }))
    fireEvent.click(dialog.getByRole('button', { name: 'Stop and power down' }))
    expect(stubs.emergencyStopPowerDown).toHaveBeenCalledTimes(1)
    expect(nativeConfirm).not.toHaveBeenCalled()
  })

  it('arms then fires the hard-stop gate with the minted token, with Fire disabled until armed', async () => {
    stubs.armEmergencyStopHardStop = vi.fn(() =>
      Promise.resolve({ serverTime: '2026-08-28T21:07:00Z', armToken: 'token-1', expiresAt: new Date(Date.now() + 10_000).toISOString() }),
    )
    stubs.fireEmergencyStopHardStop = vi.fn((armToken: string) =>
      Promise.resolve({
        level: 'hard-stop',
        idempotencyKey: 'k2',
        stopOutcomes: [{ instanceId: 'main-player', targetKind: 'fpp', outcome: 'confirmed', outcomeReason: `Stopped (${armToken}).`, dispatchedAt: null, replay: false }],
        noInstancesConfigured: false,
        nightSession: { present: false },
        followUps: [],
      }),
    )
    renderScreen({ session: emergencyAllowedSession })
    const fire = screen.getByRole('button', { name: 'Fire hard stop' })
    expect(fire).toBeDisabled()

    fireEvent.click(screen.getByRole('button', { name: 'Arm hard stop' }))
    await screen.findByText(/Armed\. Fire within/)
    expect(fire).not.toBeDisabled()

    fireEvent.click(fire)
    expect(await screen.findByText('No night session was active.')).toBeInTheDocument()
    expect(stubs.fireEmergencyStopHardStop).toHaveBeenCalledExactlyOnceWith('token-1')
  })

  it('reports a refused fire attempt honestly instead of retrying it', async () => {
    stubs.armEmergencyStopHardStop = vi.fn(() =>
      Promise.resolve({ serverTime: '2026-08-28T21:07:00Z', armToken: 'token-1', expiresAt: new Date(Date.now() + 10_000).toISOString() }),
    )
    stubs.fireEmergencyStopHardStop = vi.fn(() => Promise.reject(new ApiError('this arm token is unknown, expired, or already consumed', 409)))
    renderScreen({ session: emergencyAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Arm hard stop' }))
    await screen.findByText(/Armed\. Fire within/)
    fireEvent.click(screen.getByRole('button', { name: 'Fire hard stop' }))
    expect(await screen.findByText(/Hard stop was refused/)).toBeInTheDocument()
    expect(stubs.fireEmergencyStopHardStop).toHaveBeenCalledTimes(1)
    expect(stubs.armEmergencyStopHardStop).toHaveBeenCalledTimes(1)
  })

  it('renders an already-expired arm response as expired and leaves Fire disabled', async () => {
    stubs.armEmergencyStopHardStop = vi.fn(() =>
      Promise.resolve({ serverTime: '2026-08-28T21:07:00Z', armToken: 'token-1', expiresAt: '2026-08-28T21:06:00Z' }),
    )
    renderScreen({ serverTime: '2026-08-28T21:07:00Z', session: emergencyAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Arm hard stop' }))
    expect(await screen.findByText(/The arm token expired\. Arm again, then fire promptly\./)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Fire hard stop' })).toBeDisabled()
  })

  it('says why Stop and power down ran no power off actions', async () => {
    const reason = 'The power down already finished, so no power off actions ran. Turn power off by hand if it is back on.'
    stubs.emergencyStopPowerDown = vi.fn(() =>
      Promise.resolve({
        level: 'stop-power-down',
        idempotencyKey: 'k4',
        stopOutcomes: [],
        noInstancesConfigured: true,
        nightSession: { present: true, sessionId: 'sess-1', outcome: 'idempotent_no_op', reason },
        followUps: [],
        shutdownSequences: [],
      }),
    )
    renderScreen({ session: emergencyAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Stop and power down' }))
    const dialog = within(await screen.findByRole('dialog'))
    fireEvent.click(dialog.getByRole('button', { name: 'Stop and power down' }))
    expect(await screen.findByText(reason)).toBeInTheDocument()
  })

  it('lets a live arm token be replaced by re-arming, and fires with the newest token', async () => {
    let armCount = 0
    stubs.armEmergencyStopHardStop = vi.fn(() => {
      armCount += 1
      return Promise.resolve({
        serverTime: '2026-08-28T21:07:00Z',
        armToken: `token-${armCount}`,
        expiresAt: new Date(Date.now() + 10_000).toISOString(),
      })
    })
    stubs.fireEmergencyStopHardStop = vi.fn((armToken: string) =>
      Promise.resolve({
        level: 'hard-stop',
        idempotencyKey: 'k3',
        stopOutcomes: [{ instanceId: 'main-player', targetKind: 'fpp', outcome: 'confirmed', outcomeReason: `Stopped (${armToken}).`, dispatchedAt: null, replay: false }],
        noInstancesConfigured: false,
        nightSession: { present: false },
        followUps: [],
      }),
    )
    renderScreen({ session: emergencyAllowedSession })
    const arm = screen.getByRole('button', { name: 'Arm hard stop' })

    fireEvent.click(arm)
    await screen.findByText(/Armed\. Fire within/)
    expect(arm).not.toBeDisabled()

    fireEvent.click(arm)
    await waitFor(() => expect(stubs.armEmergencyStopHardStop).toHaveBeenCalledTimes(2))

    fireEvent.click(screen.getByRole('button', { name: 'Fire hard stop' }))
    expect(await screen.findByText('No night session was active.')).toBeInTheDocument()
    expect(stubs.fireEmergencyStopHardStop).toHaveBeenCalledExactlyOnceWith('token-2')
  })

  it('gates Weather delay and Cancel night on show:weatherdelay:invoke, disabled with the real reason, never hidden', () => {
    renderScreen({
      session: {
        serverTime: '2026-08-28T21:07:00Z',
        authenticated: true,
        principal: { id: 'p', name: 'op', role: 'viewer', disabled: false },
        session: null,
        credentialForm: 'session',
        scopes: [],
        scopesState: 'current',
        bootstrapRequired: false,
      } as never,
    })
    const region = screen.getByRole('region', { name: 'Emergency stop' })
    const weatherDelay = within(region).getByRole('button', { name: 'Weather delay' })
    const cancelNight = within(region).getByRole('button', { name: 'Cancel night' })
    for (const button of [weatherDelay, cancelNight]) {
      expect(button).toBeDisabled()
      expect(button).toHaveAttribute('title', expect.stringMatching(/operator|sign in|permission/i))
    }
  })

  it('presses Weather delay with no confirmation, and groups the dispatch outcome by target kind including a node reached by only one delivery path', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm')
    stubs.startWeatherDelay = vi.fn(() =>
      Promise.resolve({
        kind: 'delay',
        idempotencyKey: 'wd-1',
        active: true,
        startedAt: '2026-08-28T21:07:00Z',
        startedBy: 'op',
        revision: 1,
        targets: [
          { instanceId: 'main-player', targetKind: 'fpp', outcome: 'confirmed', outcomeReason: 'Stopped.' },
          { instanceId: 'stage-node', targetKind: 'node', outcome: 'confirmed', outcomeReason: 'Silenced.' },
          { instanceId: 'stage-node', targetKind: 'node-command', outcome: 'unconfirmed', outcomeReason: 'MQTT delivered; HTTP unreachable.', deliveredVia: 'mqtt' },
        ],
      }),
    )
    renderScreen({ session: weatherDelayAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Weather delay' }))
    expect(confirmSpy).not.toHaveBeenCalled()
    expect(await screen.findByText('main-player')).toBeInTheDocument()
    expect(screen.getAllByText('stage-node')).toHaveLength(2)
    expect(screen.getByText('Delivered via mqtt.')).toBeInTheDocument()
    expect(stubs.startWeatherDelay).toHaveBeenCalledTimes(1)
  })

  it('renders the coordinator’s own notSaved sentence verbatim when a start could not be persisted', async () => {
    stubs.startWeatherDelay = vi.fn(() =>
      Promise.resolve({
        kind: 'delay',
        idempotencyKey: 'wd-2',
        active: true,
        revision: 1,
        targets: [],
        notSaved: true,
        notSavedMessage: 'The delay is active on this coordinator but could not be saved, so a restart will lose it.',
      }),
    )
    renderScreen({ session: weatherDelayAllowedSession })
    fireEvent.click(screen.getByRole('button', { name: 'Weather delay' }))
    expect(await screen.findByText('The delay is active on this coordinator but could not be saved, so a restart will lose it.')).toBeInTheDocument()
  })

  it('presses Cancel night with no confirmation, renders the coordinator’s own refusal verbatim, and never stamps it Not wired', async () => {
    stubs.cancelNightForWeather = vi.fn(() => Promise.reject(new ApiError('Cancel night is not available on this coordinator yet.', 501)))
    renderScreen({ session: weatherDelayAllowedSession })
    const button = screen.getByRole('button', { name: 'Cancel night' })
    fireEvent.click(button)
    expect(await screen.findByText(/Cancel night is not available on this coordinator yet\./)).toBeInTheDocument()
    expect(stubs.cancelNightForWeather).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Not wired')).not.toBeInTheDocument()
    expect(button).not.toBeDisabled()
  })

  it('renders per-node alert readiness from GET /weather-delay, and nothing when the API reports none', async () => {
    stubs.getWeatherDelayState = vi.fn(() =>
      Promise.resolve({
        serverTime: '2026-08-28T21:07:00Z',
        active: false,
        revision: 0,
        assets: [
          { nodeId: 'stage-node', delayAsset: { assetId: 'a1', present: true, filename: 'storm.wav' }, cancelNightAsset: { assetId: 'a2', present: false } },
        ],
      }),
    )
    renderScreen({ session: weatherDelayAllowedSession })
    expect(await screen.findByRole('region', { name: 'Weather delay, alert readiness per node' })).toBeInTheDocument()
    expect(screen.getByText('storm.wav')).toBeInTheDocument()
    expect(screen.getByText('Missing on node')).toBeInTheDocument()
  })

  it('wires an uploaded announcement’s Fire button to POST /cues/{id}/activate, reporting accepted then each node’s own outcome', async () => {
    stubs.activateCue = vi.fn((cueId: string) =>
      Promise.resolve({
        serverTime: '2026-08-10T21:14:22Z',
        cueId,
        nodes: [{ nodeId: 'audio-01', dispatched: true, confirmed: true, outcome: 'confirmed' }],
        aligned: true,
      }),
    )
    await renderAnnouncements()
    const fire = screen.getAllByRole('button', { name: 'Fire' })
    expect(fire).toHaveLength(2)
    expect(fire[0]).toBeEnabled() // welcome: uploaded
    expect(fire[1]).toBeDisabled() // closing: not uploaded

    fireEvent.click(fire[0]!)
    expect(stubs.activateCue).toHaveBeenCalledExactlyOnceWith('welcome')
    expect(await screen.findByText('Accepted')).toBeInTheDocument()
    expect(screen.getByText(/audio-01: confirmed/)).toBeInTheDocument()
  })

  it('reports each show action the Fire fired, with its own outcome and reason', async () => {
    stubs.activateCue = vi.fn((cueId: string) =>
      Promise.resolve({
        serverTime: '2026-08-10T21:14:22Z',
        cueId,
        nodes: [{ nodeId: 'audio-01', dispatched: true, confirmed: true, outcome: 'confirmed' }],
        actions: [
          { actionId: 'song-one-column', label: 'Song one column', outcome: 'refused', outcomeReason: 'No composition is loaded.' },
          { actionId: 'blackout-now', label: 'Blackout', outcome: 'confirmed' },
        ],
        aligned: true,
      }),
    )
    await renderAnnouncements()
    fireEvent.click(screen.getAllByRole('button', { name: 'Fire' })[0]!)
    expect(await screen.findByText('Song one column: refused')).toBeInTheDocument()
    expect(screen.getByText(/No composition is loaded\./)).toBeInTheDocument()
    expect(screen.getByText('Blackout: confirmed')).toBeInTheDocument()
    expect(screen.getByText(/audio-01: confirmed/)).toBeInTheDocument()
  })

  it('shows a multi-node Fire as aligned to the shared instant it reports', async () => {
    stubs.activateCue = vi.fn(() =>
      Promise.resolve({
        serverTime: '2026-08-10T21:14:22Z',
        cueId: 'welcome',
        nodes: [
          { nodeId: 'audio-01', dispatched: true, confirmed: true, outcome: 'confirmed' },
          { nodeId: 'audio-02', dispatched: true, confirmed: true, outcome: 'confirmed' },
        ],
        aligned: true,
        scheduledAtNs: 1_700_000_000_000,
      }),
    )
    await renderAnnouncements()
    fireEvent.click(screen.getAllByRole('button', { name: 'Fire' })[0]!)
    expect(await screen.findByText('Aligned')).toBeInTheDocument()
    expect(screen.getByText(/same shared time/)).toBeInTheDocument()
  })

  it('shows a multi-node Fire as unaligned with the concrete reason, never a synchronized success it did not reach', async () => {
    stubs.activateCue = vi.fn(() =>
      Promise.resolve({
        serverTime: '2026-08-10T21:14:22Z',
        cueId: 'welcome',
        nodes: [
          { nodeId: 'audio-01', dispatched: true, confirmed: true, outcome: 'confirmed' },
          { nodeId: 'audio-02', dispatched: true, confirmed: true, outcome: 'confirmed' },
        ],
        aligned: false,
        unalignedReason: 'started on arrival, NOT aligned to a shared instant: no target holds the shared media clock',
      }),
    )
    await renderAnnouncements()
    fireEvent.click(screen.getAllByRole('button', { name: 'Fire' })[0]!)
    expect(await screen.findByText('Unaligned')).toBeInTheDocument()
    expect(screen.getByText(/no target holds the shared media clock/)).toBeInTheDocument()
  })

  it('reports a refusal with its reason when POST /cues/{id}/activate fails, never a claimed success', async () => {
    stubs.activateCue = () => Promise.reject(new Error('no active show is configured'))
    await renderAnnouncements()
    fireEvent.click(screen.getAllByRole('button', { name: 'Fire' })[0]!)
    expect(await screen.findByText('Refused')).toBeInTheDocument()
    expect(screen.getByText('no active show is configured')).toBeInTheDocument()
  })

  it('disables an announcement whose audio asset has not been uploaded, with that reason', async () => {
    await renderAnnouncements()
    expect(screen.getByText(/Its audio asset has not been uploaded/)).toBeInTheDocument()
  })

  it('disables a command with its reason when the principal lacks the scope', () => {
    renderScreen({
      fpp: [
        {
          instanceId: 'main-player',
          health: 'healthy',
          observations: [observation('fpp.status.player_state', 'playing', 'current', 'fpp', 'main-player')],
          instanceUuidChange: null,
        } as never,
      ],
      session: {
        serverTime: '2026-08-28T21:07:00Z',
        authenticated: true,
        principal: { id: 'p', name: 'op', role: 'viewer', disabled: false },
        session: null,
        credentialForm: 'session',
        scopes: [],
        scopesState: 'current',
        bootstrapRequired: false,
      } as never,
    })
    const pause = screen.getByRole('button', { name: /Pause/ })
    expect(pause).toBeDisabled()
    expect(pause).toHaveAttribute('title', expect.stringContaining('fpp:command'))
  })

  it('groups the lifecycle commands into Prepare, Start, End the night', () => {
    renderScreen({})
    const region = screen.getByRole('region', { name: 'Night lifecycle' })
    expect(within(region).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['Prepare', 'Start', 'End the night'])
  })

  it('opens a confirm dialog carrying the skip-lead option when Start night is pressed', () => {
    renderScreen({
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
    const region = screen.getByRole('region', { name: 'Night lifecycle' })
    fireEvent.click(within(region).getByRole('button', { name: 'Start night' }))
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByLabelText(/Skip the enter-show lead/)).toBeInTheDocument()
  })

  it('opens the same Prepare site dialog as Show Night and sends the stop choice with a key', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: never[]) => {
      calls.push(args as unknown[])
      return new Promise(() => {})
    }
    renderScreen({ session: nightCommandSession })
    const region = screen.getByRole('region', { name: 'Night lifecycle' })
    fireEvent.click(within(region).getByRole('button', { name: 'Prepare site' }))
    expect(calls).toHaveLength(0)
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByRole('checkbox', { name: /Stop playback on/ })).toBeChecked()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Prepare site' }))
    expect(calls[0]?.[0]).toBe('prepare-site')
    expect(calls[0]?.[1]).toEqual(expect.any(String))
    expect(calls[0]?.[4]).toBe(true)
  })

  it('opens a Power down dialog before sending, and sends force only when Force is checked', () => {
    const calls: unknown[][] = []
    stubs.dispatchNightCommand = (...args: never[]) => {
      calls.push(args as unknown[])
      return new Promise(() => {})
    }
    renderScreen({ session: nightCommandSession })
    const region = screen.getByRole('region', { name: 'Night lifecycle' })
    fireEvent.click(within(region).getByRole('button', { name: 'Power down presentation' }))
    expect(calls).toHaveLength(0)
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }))
    expect(calls).toHaveLength(0)

    fireEvent.click(within(region).getByRole('button', { name: 'Power down presentation' }))
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByRole('checkbox', { name: 'Force' })).not.toBeChecked()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Power down' }))
    expect(calls[0]?.[0]).toBe('power-down-presentation')
    expect(calls[0]?.[5]).toBe(false)

    fireEvent.click(within(region).getByRole('button', { name: 'Power down presentation' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('checkbox', { name: 'Force' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Power down' }))
    expect(calls[1]?.[5]).toBe(true)
  })

  describe('night command outcome', () => {
    type Answer = { resolve: (value: unknown) => void; reject: (err: unknown) => void }

    function renderDeferred(model: Partial<Model> = {}) {
      const answers: Answer[] = []
      stubs.dispatchNightCommand = () =>
        new Promise((resolve, reject) => {
          answers.push({ resolve, reject })
        })
      renderScreen({ session: nightCommandSession, ...model })
      const region = screen.getByRole('region', { name: 'Night lifecycle' })
      const press = (name: string) => fireEvent.click(within(region).getByRole('button', { name }))
      return { answers, region, press }
    }

    const answer = (command: string, readiness?: Record<string, unknown>, outcome = 'applied') => ({
      command: { command, outcome },
      session: readiness === undefined ? {} : { readiness },
    })

    const tone = (label: string) => screen.getByText(label).closest('[class*="sm-status"]')?.outerHTML

    it('shows Sent as soon as Run readiness is pressed, not an accepted or amber outcome', () => {
      const { region, press } = renderDeferred()
      press('Run readiness')
      expect(within(region).getByText('Readiness is running. The result shows here when every check finishes.')).toBeInTheDocument()
      expect(tone('Sent')).toContain('sm-status--pending')
      expect(within(region).queryByText('Accepted')).not.toBeInTheDocument()
    })

    const finished = 'Readiness finished. Open Show Night to see each check under Status.'

    it.each([
      ['ready', 'Passed', 'good'],
      ['ready_with_warnings', 'Passed with a warning', 'warn'],
      ['not_ready', 'Did not pass', 'bad'],
      ['unknown', 'Could not be determined', 'unknown'],
    ])('replaces Sent with the %s verdict', async (outcome, outcomeLabel, expected) => {
      const { answers, region, press } = renderDeferred()
      press('Run readiness')
      answers[0]?.resolve(answer('run-readiness', { state: 'recorded', reason: '', outcome, outcomeLabel }))
      expect(await within(region).findByText(outcomeLabel)).toBeInTheDocument()
      expect(tone(outcomeLabel)).toContain('sm-status--' + expected)
      expect(within(region).getByText(finished)).toBeInTheDocument()
      expect(within(region).queryByText('Sent')).not.toBeInTheDocument()
    })

    it('takes the verdict from this command, not from the readiness already on the session', async () => {
      const { answers, region, press } = renderDeferred({
        nightSession: { state: 'preparing', readiness: { state: 'recorded', reason: '', outcome: 'ready', outcomeLabel: 'Passed' } } as never,
      })
      press('Run readiness')
      answers[0]?.resolve(answer('run-readiness', { state: 'recorded', reason: '', outcome: 'not_ready', outcomeLabel: 'Did not pass' }))
      expect(await within(region).findByText('Did not pass')).toBeInTheDocument()
      expect(tone('Did not pass')).toContain('sm-status--bad')
      expect(within(region).queryByText('Passed')).not.toBeInTheDocument()
    })

    it('keeps the Accepted text when run-readiness was not applied', async () => {
      const { answers, region, press } = renderDeferred()
      press('Run readiness')
      answers[0]?.resolve(answer('run-readiness', undefined, 'idempotent_no_op'))
      expect(await within(region).findByText('Accepted')).toBeInTheDocument()
      expect(within(region).queryByText('Sent')).not.toBeInTheDocument()
    })

    it('states the reported reason when no readiness result was recorded', async () => {
      const { answers, region, press } = renderDeferred()
      press('Run readiness')
      answers[0]?.resolve(answer('run-readiness', { state: 'not_recorded', reason: 'No result was saved. Run readiness again.' }))
      expect(await within(region).findByText('Could not be determined')).toBeInTheDocument()
      expect(tone('Could not be determined')).toContain('sm-status--unknown')
      expect(within(region).getByText('No result was saved. Run readiness again.')).toBeInTheDocument()
      expect(within(region).queryByText('Sent')).not.toBeInTheDocument()
    })

    it('replaces Sent with the refusal', async () => {
      const { answers, region, press } = renderDeferred()
      press('Run readiness')
      answers[0]?.reject(new ApiError('Prepare the site first.', 409))
      expect(await within(region).findByText('Refused')).toBeInTheDocument()
      expect(within(region).getByText(/run-readiness: .*Prepare the site first\./)).toBeInTheDocument()
      expect(within(region).queryByText('Sent')).not.toBeInTheDocument()
    })

    it.each(['resolves', 'rejects'])('keeps the second outcome when the first command %s late', async (how) => {
      const { answers, region, press } = renderDeferred()
      press('Run readiness')
      press('End session')
      expect(within(region).getByText(/End session was sent/)).toBeInTheDocument()
      expect(within(region).queryByText(/Readiness is running/)).not.toBeInTheDocument()
      answers[1]?.resolve(answer('end-session'))
      expect(await within(region).findByText('Accepted')).toBeInTheDocument()
      if (how === 'resolves') {
        answers[0]?.resolve(answer('run-readiness', { state: 'recorded', reason: '', outcome: 'ready', outcomeLabel: 'Passed' }))
      } else {
        answers[0]?.reject(new ApiError('Prepare the site first.', 409))
      }
      await new Promise((resolve) => setTimeout(resolve, 0))
      expect(within(region).getByText('Accepted')).toBeInTheDocument()
      expect(within(region).queryByText('Passed')).not.toBeInTheDocument()
      expect(within(region).queryByText('Refused')).not.toBeInTheDocument()
    })
  })

  it('says an unconfirmed command was not confirmed', () => {
    const result = {
      outcome: 'unconfirmed',
      outcomeReason: 'No observation has moved since dispatch.',
      dispatchedAt: '2026-08-28T21:05:42Z',
      resolvedAt: null,
    } as unknown as FPPCommandResult
    const outcome = describeFPPOutcome(result, 'Next item')
    expect(outcome.tone).toBe('warn')
    expect(outcome.label).toBe('Not confirmed')
    expect(outcome.detail).toContain('Not confirmed yet')
  })

  it('confirms only from evidence that post-dates the command', () => {
    const result = {
      outcome: 'confirmed',
      outcomeReason: 'Observed playhead moved.',
      dispatchedAt: '2026-08-28T21:05:42Z',
      resolvedAt: '2026-08-28T21:05:44Z',
    } as unknown as FPPCommandResult
    expect(describeFPPOutcome(result, 'Next item').detail).toMatch(/, confirmed /)
  })

  it('gives a row only to observations that name a surface', () => {
    const rows = outputRows(
      {
        ...initialModel(),
        nodes: [
          node('barn', [
            observation('surface.pipeline.state', 'running'),
            observation('surface.frames.rate', 40),
            observation('node.heartbeat', true, 'current', 'node', 'barn'),
          ]),
        ],
      },
      '2026-08-28T21:07:00Z',
    )
    expect(rows).toHaveLength(1)
    expect(rows[0]?.name).toBe('front')
    expect(rows[0]?.doing).toBe('Running at 40 fps, output not reported')
  })

  it('shows a freshly reported failed surface as bad, and only a fresh reading takes that tone', () => {
    const rowFor = (state: 'current' | 'stale') =>
      outputRows({ ...initialModel(), nodes: [node('barn', [observation('surface.pipeline.state', 'failed', state)])] }, '2026-08-28T21:07:00Z')[0]
    expect(rowFor('current')?.tone).toBe('bad')
    expect(rowFor('stale')?.tone).toBe('warn')
  })

  it('shows a held-black surface as black, not as playing its held sequence', () => {
    const held = [
      observation('surface.pipeline.state', 'running'),
      observation('surface.frames.rate', 39.999),
      observation('surface.output.mode', 'blackout'),
      observation('surface.content.fseq_filename', 'kpop 2026 MH Test.fseq'),
    ]
    renderScreen({ nodes: [node('barn', held)] })
    const row = screen.getByRole('row', { name: /front/ })
    expect(within(row).getByText(/Held black/)).toBeInTheDocument()
    expect(within(row).queryByText('kpop 2026 MH Test.fseq')).not.toBeInTheDocument()
  })

  it('names the sequence and frame rate while a cue is drawing', () => {
    const drawing = [
      observation('surface.pipeline.state', 'running'),
      observation('surface.frames.rate', 39.999),
      observation('surface.output.mode', 'content'),
      observation('surface.content.fseq_filename', 'kpop 2026 MH Test.fseq'),
    ]
    renderScreen({ nodes: [node('barn', drawing)] })
    const row = screen.getByRole('row', { name: /front/ })
    expect(within(row).getByText(/Drawing at 40 fps/)).toBeInTheDocument()
    expect(within(row).getByText('kpop 2026 MH Test.fseq')).toBeInTheDocument()
  })

  it('reads the transport from the FPP instance’s own signals', () => {
    const state = transportState({
      observations: [
        observation('fpp.playlist.name', 'WinterRidge_Main', 'current', 'fpp', 'main'),
        observation('fpp.status.player_state', 'playing', 'current', 'fpp', 'main'),
        observation('fpp.position.elapsed.seconds', 102, 'current', 'fpp', 'main'),
      ],
    } as never)
    expect(state.playlist).toBe('WinterRidge_Main')
    expect(state.playerState).toBe('playing')
    expect(formatPosition(state.elapsedSeconds)).toBe('1:42')
  })

  it('dispatches startFPPPlaylist with the typed name, repeat, and ifBusy refuse', async () => {
    let received: unknown[] = []
    stubs.startFPPPlaylist = (...args: unknown[]) => {
      received = args
      return Promise.resolve({
        outcome: 'confirmed',
        outcomeReason: 'Observed playhead moved.',
        dispatchedAt: '2026-08-28T21:05:42Z',
        resolvedAt: '2026-08-28T21:05:44Z',
      } as unknown as FPPCommandResult)
    }
    renderScreen({ fpp: [fppInstance()], session: commandAllowedSession })

    fireEvent.change(screen.getByLabelText('Playlist name'), { target: { value: 'Standard Show' } })
    fireEvent.click(screen.getByLabelText('Repeat'))
    fireEvent.click(screen.getByRole('button', { name: 'Start playlist' }))

    expect(received).toEqual(['main-player', 'Standard Show', true, 'refuse'])
    expect(await screen.findByText(/, confirmed /)).toBeInTheDocument()
  })

  it('offers FPP’s own imported playlist names as a dropdown, preselecting the one reported as playing', async () => {
    stubs.listFPPPlaylistDefinitions = () =>
      Promise.resolve({
        definitions: [
          { instanceUuid: 'uuid-1', playlistName: 'Standard Show', playlistHash: 'h1', capturedAt: '', receivedAt: '', entryCount: 1, referenced: true },
          { instanceUuid: 'uuid-1', playlistName: 'Holiday Show', playlistHash: 'h2', capturedAt: '', receivedAt: '', entryCount: 1, referenced: true },
          { instanceUuid: 'uuid-other', playlistName: 'Other instance only', playlistHash: 'h3', capturedAt: '', receivedAt: '', entryCount: 1, referenced: true },
        ],
      })
    renderScreen({
      fpp: [
        {
          instanceId: 'main-player',
          instanceUuid: 'uuid-1',
          health: 'healthy',
          observations: [
            observation('fpp.status.player_state', 'playing', 'current', 'fpp', 'main-player'),
            observation('fpp.playlist.name', 'Holiday Show', 'current', 'fpp', 'main-player'),
          ],
          instanceUuidChange: null,
        } as never,
      ],
      session: commandAllowedSession,
    })

    const select = await screen.findByLabelText('Playlist')
    expect(screen.queryByLabelText('Playlist name')).not.toBeInTheDocument()
    const optionLabels = Array.from(select.querySelectorAll('option')).map((o) => o.textContent)
    expect(optionLabels).toEqual(['Choose a playlist', 'Holiday Show', 'Standard Show'])
    expect(select).toHaveValue('Holiday Show')
  })

  it('adds the reported-but-unimported playlist as its own option, so the select never shows blank while the state is non-empty', async () => {
    stubs.listFPPPlaylistDefinitions = () =>
      Promise.resolve({
        definitions: [
          { instanceUuid: 'uuid-1', playlistName: 'Standard Show', playlistHash: 'h1', capturedAt: '', receivedAt: '', entryCount: 1, referenced: true },
        ],
      })
    renderScreen({
      fpp: [
        {
          instanceId: 'main-player',
          instanceUuid: 'uuid-1',
          health: 'healthy',
          observations: [
            observation('fpp.status.player_state', 'playing', 'current', 'fpp', 'main-player'),
            observation('fpp.playlist.name', 'Mystery Show', 'current', 'fpp', 'main-player'),
          ],
          instanceUuidChange: null,
        } as never,
      ],
      session: commandAllowedSession,
    })

    const select = await screen.findByLabelText('Playlist')
    const optionLabels = Array.from(select.querySelectorAll('option')).map((o) => o.textContent)
    expect(optionLabels).toEqual(['Choose a playlist', 'Mystery Show (reported by FPP)', 'Standard Show'])
    expect(select).toHaveValue('Mystery Show')
    expect(screen.getByRole('button', { name: 'Start playlist' })).not.toBeDisabled()
  })

  it('falls back to a typed playlist name when the coordinator has reported none for this instance', () => {
    stubs.listFPPPlaylistDefinitions = () => Promise.resolve({ definitions: [] })
    renderScreen({ fpp: [fppInstance()], session: commandAllowedSession })
    expect(screen.getByLabelText('Playlist name')).toBeInTheDocument()
    expect(screen.getByText(/Type the exact playlist name/)).toBeInTheDocument()
  })

  it('renders a start-playlist busy conflict distinguishably from a generic Refused outcome, and its own CTA resends ifBusy: replace', async () => {
    const calls: unknown[][] = []
    stubs.startFPPPlaylist = (...args: unknown[]) => {
      calls.push(args)
      if (args[3] === 'refuse') {
        return Promise.reject(
          new ApiError('instance "main-player" is currently playing "Other Show"', 409, PROBLEM_TYPE.fppStartPlaylistBusy),
        )
      }
      return Promise.resolve({
        outcome: 'confirmed',
        outcomeReason: 'Observed playhead moved.',
        dispatchedAt: '2026-08-28T21:05:42Z',
        resolvedAt: '2026-08-28T21:05:44Z',
      } as unknown as FPPCommandResult)
    }
    renderScreen({ fpp: [fppInstance()], session: commandAllowedSession })

    fireEvent.change(screen.getByLabelText('Playlist name'), { target: { value: 'Standard Show' } })
    fireEvent.click(screen.getByRole('button', { name: 'Start playlist' }))

    const busyAlert = await screen.findByRole('alert')
    expect(busyAlert).toHaveTextContent('Busy')
    expect(busyAlert).toHaveTextContent('currently playing "Other Show"')
    // A generic Refused outcome never renders inside role="alert" here (Outcome has no role), so this is distinguishable.
    expect(screen.queryByText('Refused')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Start anyway (replace what is currently playing)' }))
    expect(calls).toHaveLength(2)
    expect(calls[1]).toEqual(['main-player', 'Standard Show', false, 'replace'])
    expect(await screen.findByText(/, confirmed /)).toBeInTheDocument()
  })

  it('falls back to the generic Refused outcome for a non-conflict start-playlist failure', async () => {
    stubs.startFPPPlaylist = () => Promise.reject(new Error('no route to host'))
    renderScreen({ fpp: [fppInstance()], session: commandAllowedSession })

    fireEvent.change(screen.getByLabelText('Playlist name'), { target: { value: 'Standard Show' } })
    fireEvent.click(screen.getByRole('button', { name: 'Start playlist' }))

    expect(await screen.findByText('Refused')).toBeInTheDocument()
    expect(screen.getByText(/no route to host/)).toBeInTheDocument()
  })

  it('sends afterLoop: false for "Stop after this item"', async () => {
    let received: unknown[] = []
    stubs.stopFPPPlaylistGracefully = (...args: unknown[]) => {
      received = args
      return Promise.resolve({
        outcome: 'confirmed',
        outcomeReason: 'Observed player state moved.',
        dispatchedAt: '2026-08-28T21:05:42Z',
        resolvedAt: '2026-08-28T21:05:44Z',
      } as unknown as FPPCommandResult)
    }
    renderScreen({ fpp: [fppInstance('playing')], session: commandAllowedSession })

    fireEvent.click(screen.getByRole('button', { name: 'Stop after this item' }))

    expect(received).toEqual(['main-player', false])
    expect(await screen.findByText(/, confirmed /)).toBeInTheDocument()
  })

  it('sends afterLoop: true for "Stop after this loop"', async () => {
    let received: unknown[] = []
    stubs.stopFPPPlaylistGracefully = (...args: unknown[]) => {
      received = args
      return Promise.resolve({
        outcome: 'confirmed',
        outcomeReason: 'Observed player state moved.',
        dispatchedAt: '2026-08-28T21:05:42Z',
        resolvedAt: '2026-08-28T21:05:44Z',
      } as unknown as FPPCommandResult)
    }
    renderScreen({ fpp: [fppInstance('playing')], session: commandAllowedSession })

    fireEvent.click(screen.getByRole('button', { name: 'Stop after this loop' }))

    expect(received).toEqual(['main-player', true])
    expect(await screen.findByText(/, confirmed /)).toBeInTheDocument()
  })

  it('keeps the graceful-stop buttons in the transport button row, undescribed, matching the mock', () => {
    renderScreen({ fpp: [fppInstance('playing')], session: commandAllowedSession })

    const item = screen.getByRole('button', { name: 'Stop after this item' })
    const loop = screen.getByRole('button', { name: 'Stop after this loop' })
    const now = screen.getByRole('button', { name: /Stop now/ })
    // Same row as every other transport button, in mock order: no wrapper div, no description paragraph.
    expect(item.parentElement).toBe(loop.parentElement)
    expect(item.parentElement).toBe(now.parentElement)
    expect(item.parentElement).toHaveClass('sm-btn-row')
    expect(screen.queryByText('FPP finishes the current item, then stops the playlist.')).not.toBeInTheDocument()
    expect(screen.queryByText('FPP finishes the current loop through the playlist, then stops.')).not.toBeInTheDocument()
  })

  it('shows that current-run state has not loaded yet, before the first response', () => {
    renderScreen({ fpp: [fppInstance('playing')], session: commandAllowedSession })
    const fact = screen.getByText('Reading current-run state for program audio.')
    expect(fact.closest('.sm-strip')?.querySelector('.sm-strip__label')).toHaveTextContent('Reading')
  })

  it('shows current-run state as unavailable, not silently dropped, when the coordinator does not serve it', () => {
    renderScreen({
      fpp: [fppInstance('playing')],
      session: commandAllowedSession,
      currentRuns: null,
      currentRunsFetchFailed: true,
    })
    expect(screen.getByText('Now playing not reported')).toBeInTheDocument()
    expect(
      screen.getByText(/does not report what program audio is playing/),
    ).toBeInTheDocument()
  })

  it('shows no current-run absence notice once current-run state has loaded', () => {
    renderScreen({
      fpp: [fppInstance('playing')],
      session: commandAllowedSession,
      currentRuns: { serverTime: '2026-08-28T21:07:00Z', activeShow: { configured: false }, runs: [] } as never,
    })
    expect(screen.queryByText('Now playing not reported')).not.toBeInTheDocument()
    expect(screen.queryByText('Reading current-run state for program audio.')).not.toBeInTheDocument()
  })

  it('dispatches each audio session transport and mute verb with the node, session id, and derived revision', async () => {
    stubs.prepareAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.prepare' })))
    stubs.startAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.start' })))
    stubs.pauseAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.pause' })))
    stubs.resumeAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.resume' })))
    stubs.advanceAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.advance' })))
    stubs.stopAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.stop', outcome: 'stopped' })))
    stubs.muteAudioSessionOutput = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.output.mute' })))
    stubs.unmuteAudioSessionOutput = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.output.unmute' })))

    const region = await renderAudioSessionsReady()

    fireEvent.click(within(region).getByRole('button', { name: 'Prepare' }))
    fireEvent.click(within(region).getByRole('button', { name: 'Start' }))
    fireEvent.click(within(region).getByRole('button', { name: 'Pause' }))
    fireEvent.click(within(region).getByRole('button', { name: 'Resume' }))
    fireEvent.click(within(region).getByRole('button', { name: 'Advance' }))
    fireEvent.click(within(region).getByRole('button', { name: 'Stop' }))
    fireEvent.click(within(region).getByRole('button', { name: 'Mute' }))
    fireEvent.click(within(region).getByRole('button', { name: 'Unmute' }))

    expect(stubs.prepareAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n)
    // The fourth argument is the optional scheduled start instant; undefined
    // is the empty box, which means start on arrival exactly as before.
    expect(stubs.startAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n, undefined)
    expect(stubs.pauseAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n)
    expect(stubs.resumeAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n)
    expect(stubs.advanceAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n)
    expect(stubs.stopAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n)
    expect(stubs.muteAudioSessionOutput).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n)
    expect(stubs.unmuteAudioSessionOutput).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n)
    expect(await within(region).findByText('Started')).toBeInTheDocument()
  })

  it('dispatches with the exact bigint revision derived from an observed value above Number.MAX_SAFE_INTEGER', async () => {
    stubs.listConfigObjects = ((kind: string) => {
      if (kind === 'audio.node') return Promise.resolve({ objects: [{ id: 'audio-node-01', label: 'Front porch node' }] })
      return Promise.resolve({ objects: [] })
    }) as never
    stubs.listObservations = () =>
      Promise.resolve({
        observations: [observation('audio_session.desired_revision', '1788358834726046721', 'current', 'audio_session', 'bg-holiday-01')],
      })
    stubs.pauseAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.pause' })))
    renderScreen({ session: audioAllowedSession })

    fireEvent.click(await screen.findByRole('button', { name: /Audio sessions/ }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Session id'), { target: { value: 'bg-holiday-01' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Open' }))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Pause' }))

    expect(stubs.pauseAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1788358834726046722n)
  })

  it('shows an error and disables dispatch for a revision override that does not parse', async () => {
    const region = await renderAudioSessionsReady()

    fireEvent.click(within(region).getByRole('button', { name: 'Set version' }))
    fireEvent.change(within(region).getByLabelText('Version override'), { target: { value: 'not-a-number' } })

    expect(within(region).getByText(/Not a valid version/)).toBeInTheDocument()
    expect(within(region).getByRole('button', { name: 'Pause' })).toBeDisabled()
  })

  it('rejects a negative revision override, disabling dispatch with the same error', async () => {
    const region = await renderAudioSessionsReady()

    fireEvent.click(within(region).getByRole('button', { name: 'Set version' }))
    fireEvent.change(within(region).getByLabelText('Version override'), { target: { value: '-5' } })

    expect(within(region).getByText(/Not a valid version/)).toBeInTheDocument()
    expect(within(region).getByRole('button', { name: 'Pause' })).toBeDisabled()
  })

  it('sends seek in milliseconds parsed from the typed timecode at the read LTC frame rate', async () => {
    stubs.seekAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.seek', outcome: 'position' })))
    const region = await renderAudioSessionsReady({ fps: 30 })
    await within(region).findByText(/hh:mm:ss\.ff at 30 fps/)

    fireEvent.change(within(region).getByLabelText('Position'), { target: { value: '00:01:30' } })
    fireEvent.click(within(region).getByRole('button', { name: 'Seek' }))

    expect(stubs.seekAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n, 90000)
  })

  const alignNodes = [
    { id: 'audio-node-01', label: 'Porch' },
    { id: 'audio-node-02', label: 'Porch' },
    { id: 'audio-node-03', label: 'audio-node-03' },
  ]
  const alignOptions = (region: HTMLElement) =>
    within(within(region).getByRole('group', { name: 'Align with' })).getAllByRole('checkbox').map((box) => box.closest('label')?.textContent)

  it('offers every audio node but the controlled one to align with, and sends the ticked ones after it', async () => {
    stubs.alignedStartAudioSession = vi.fn(() => new Promise(() => {}))
    const region = await renderAudioSessionsReady({ nodes: alignNodes })

    expect(alignOptions(region)).toEqual(['audio-node-02 · Porch', 'audio-node-03'])
    const start = within(region).getByRole('button', { name: 'Aligned start' })
    expect(start).toBeDisabled()
    expect(start).toHaveAttribute('title', 'Choose at least one more node to align with.')

    fireEvent.click(within(region).getByRole('checkbox', { name: 'audio-node-02 · Porch' }))
    fireEvent.click(within(region).getByRole('checkbox', { name: 'audio-node-03' }))
    fireEvent.click(start)
    expect(stubs.alignedStartAudioSession).toHaveBeenCalledWith('bg-holiday-01', 1n, ['audio-node-01', 'audio-node-02', 'audio-node-03'])
  })

  it('drops a ticked node from the group once it becomes the controlled node', async () => {
    const region = await renderAudioSessionsReady({ nodes: alignNodes })
    fireEvent.click(within(region).getByRole('checkbox', { name: 'audio-node-02 · Porch' }))
    fireEvent.change(within(region).getByLabelText('Node'), { target: { value: 'audio-node-02' } })

    expect(alignOptions(region)).toEqual(['audio-node-01 · Porch', 'audio-node-03'])
    expect(within(region).getByRole('button', { name: 'Aligned start' })).toBeDisabled()
  })

  it('says no other audio node is declared when there is nothing to align with', async () => {
    const region = await renderAudioSessionsReady()
    expect(within(region).getByText('No other audio node is declared to align with. Add one in Settings › Node routing.')).toBeInTheDocument()
    expect(within(region).getByRole('button', { name: 'Aligned start' })).toBeDisabled()
  })

  it('keeps the audio sessions drawer closed, with the reason, when the audio nodes cannot be read', async () => {
    stubs.listConfigObjects = ((kind: string) =>
      kind === 'audio.node' ? Promise.reject(new Error('no route to host')) : Promise.resolve({ objects: [] })) as never
    renderScreen({ session: audioAllowedSession })
    const button = await screen.findByRole('button', { name: /Audio sessions/ })
    await waitFor(() => expect(button.getAttribute('title')).toContain('no route to host'))
    expect(button).toBeDisabled()
  })

  it('sends gain set in decibels', async () => {
    stubs.setAudioSessionGain = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.gain.set' })))
    const region = await renderAudioSessionsReady()

    fireEvent.change(within(region).getByLabelText('Gain'), { target: { value: '-6' } })
    fireEvent.click(within(region).getByRole('button', { name: 'Set' }))

    expect(stubs.setAudioSessionGain).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n, -6)
  })

  it('sends gain fade with the target dB and an optional duration in milliseconds', async () => {
    stubs.fadeAudioSessionGain = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.gain.fade' })))
    const region = await renderAudioSessionsReady()

    fireEvent.change(within(region).getByLabelText('Fade to'), { target: { value: '-12' } })
    fireEvent.change(within(region).getByLabelText('Duration (ms)'), { target: { value: '2000' } })
    fireEvent.click(within(region).getByRole('button', { name: 'Fade' }))

    expect(stubs.fadeAudioSessionGain).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n, -12, 2000)
  })

  it('leaves the fade duration off the call when the operator leaves it empty', async () => {
    stubs.fadeAudioSessionGain = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.gain.fade' })))
    const region = await renderAudioSessionsReady()

    fireEvent.change(within(region).getByLabelText('Fade to'), { target: { value: '-12' } })
    fireEvent.click(within(region).getByRole('button', { name: 'Fade' }))

    expect(stubs.fadeAudioSessionGain).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n, -12, undefined)
  })

  it('keeps Clear disabled until the session id is typed to confirm, then sends it', async () => {
    stubs.clearAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.clear', outcome: 'stopped' })))
    const region = await renderAudioSessionsReady()

    const clearButton = within(region).getByRole('button', { name: 'Clear' })
    expect(clearButton).toBeDisabled()

    fireEvent.change(within(region).getByLabelText('Type bg-holiday-01 to confirm'), { target: { value: 'bg-holiday-01' } })
    expect(clearButton).not.toBeDisabled()

    fireEvent.click(clearButton)
    expect(stubs.clearAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n)
  })

  /** Types the exact session id into Apply's own typed-confirmation field, the same gate Clear uses. */
  function armApply(region: HTMLElement, sessionId = 'bg-holiday-01') {
    fireEvent.change(within(region).getByLabelText(`Type ${sessionId} to confirm applying`), { target: { value: sessionId } })
  }

  it('keeps Apply disabled until the session id is typed to confirm, matching Clear', async () => {
    const region = await renderAudioSessionsReady()

    const applyButton = within(region).getByRole('button', { name: 'Apply' })
    expect(applyButton).toBeDisabled()

    armApply(region)
    expect(applyButton).not.toBeDisabled()
  })

  it('parses the Apply payload as JSON and sends it with the node, session id, and derived revision', async () => {
    stubs.applyAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.apply', outcome: 'completed' })))
    const region = await renderAudioSessionsReady()

    fireEvent.change(within(region).getByLabelText('Params (JSON)'), { target: { value: '{"sourceRole": "primary"}' } })
    armApply(region)
    fireEvent.click(within(region).getByRole('button', { name: 'Apply' }))

    expect(stubs.applyAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n, { sourceRole: 'primary' })
    expect(await within(region).findByText('Completed')).toBeInTheDocument()
  })

  it('sends Apply with params omitted, not an empty object, when the payload is left empty', async () => {
    stubs.applyAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.apply', outcome: 'completed' })))
    const region = await renderAudioSessionsReady()

    armApply(region)
    fireEvent.click(within(region).getByRole('button', { name: 'Apply' }))

    expect(stubs.applyAudioSession).toHaveBeenCalledWith('audio-node-01', 'bg-holiday-01', 1n, undefined)
  })

  it('reports malformed JSON locally, says nothing was sent, and never dispatches Apply', async () => {
    stubs.applyAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.apply' })))
    const region = await renderAudioSessionsReady()

    fireEvent.change(within(region).getByLabelText('Params (JSON)'), { target: { value: '{not json' } })
    armApply(region)
    fireEvent.click(within(region).getByRole('button', { name: 'Apply' }))

    expect(await within(region).findByText('Invalid JSON')).toBeInTheDocument()
    expect(within(region).getByText(/Not sent\. The text is not valid JSON/)).toBeInTheDocument()
    expect(stubs.applyAudioSession).not.toHaveBeenCalled()
  })

  it('reports a non-object JSON payload with the same local-failure shape as a parse error, for a string, a number and an array', async () => {
    stubs.applyAudioSession = vi.fn(() => Promise.resolve(audioCommandResult({ action: 'audio.session.apply' })))
    const region = await renderAudioSessionsReady()
    armApply(region)

    for (const payload of ['"just a string"', '42', '[1, 2, 3]']) {
      fireEvent.change(within(region).getByLabelText('Params (JSON)'), { target: { value: payload } })
      fireEvent.click(within(region).getByRole('button', { name: 'Apply' }))
      expect(await within(region).findByText('Invalid JSON')).toBeInTheDocument()
      expect(within(region).getByText(/Not sent\. The payload must be a JSON object/)).toBeInTheDocument()
    }
    expect(stubs.applyAudioSession).not.toHaveBeenCalled()
  })

  it('reports Apply as Refused, distinct from Invalid JSON, when the coordinator declines a syntactically valid payload', async () => {
    stubs.applyAudioSession = vi.fn(() => Promise.reject(new ApiError('revision is stale', 409, PROBLEM_TYPE.conflict)))
    const region = await renderAudioSessionsReady()

    fireEvent.change(within(region).getByLabelText('Params (JSON)'), { target: { value: '{"sourceRole": "primary"}' } })
    armApply(region)
    fireEvent.click(within(region).getByRole('button', { name: 'Apply' }))

    expect(await within(region).findByText('Refused')).toBeInTheDocument()
    expect(within(region).queryByText('Invalid JSON')).not.toBeInTheDocument()
  })

  it('disables every audio session control with the audio:command reason when the scope is missing', async () => {
    stubs.listConfigObjects = ((kind: string) => {
      if (kind === 'audio.node') return Promise.resolve({ objects: [{ id: 'audio-node-01', label: 'Front porch node' }] })
      return Promise.resolve({ objects: [] })
    }) as never
    stubs.listObservations = () => Promise.resolve({ observations: [] })
    renderScreen({
      session: {
        serverTime: '2026-08-28T21:07:00Z',
        authenticated: true,
        principal: { id: 'p', name: 'op', role: 'viewer', disabled: false },
        session: null,
        credentialForm: 'session',
        scopes: [],
        scopesState: 'current',
        bootstrapRequired: false,
      } as never,
    })

    fireEvent.click(await screen.findByRole('button', { name: /Audio sessions/ }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Session id'), { target: { value: 'bg-holiday-01' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Open' }))
    const prepare = within(dialog).getByRole('button', { name: 'Prepare' })
    expect(prepare).toBeDisabled()
    expect(prepare).toHaveAttribute('title', expect.stringContaining('audio:command'))
  })

  it('disables the audio sessions button when no audio node is declared', async () => {
    stubs.listConfigObjects = ((kind: string) => {
      if (kind === 'audio.node') return Promise.resolve({ objects: [] })
      return Promise.resolve({ objects: [] })
    }) as never
    renderScreen({ session: audioAllowedSession })

    const button = await screen.findByRole('button', { name: /Audio sessions/ })
    await waitFor(() => expect(button).toBeDisabled())
    expect(button.getAttribute('title')).toContain('No audio node is declared')
  })

  it('collapses the target, known sessions and transport into one drawer behind one button, with a one-line summary on the section itself', async () => {
    stubs.listConfigObjects = ((kind: string) => {
      if (kind === 'audio.node') return Promise.resolve({ objects: [{ id: 'audio-node-01', label: 'Front porch node' }] })
      return Promise.resolve({ objects: [] })
    }) as never
    stubs.listObservations = () =>
      Promise.resolve({ observations: [observation('audio_session.state', 'started', 'current', 'audio_session', 'bg-holiday-01')] })
    renderScreen({ session: audioAllowedSession })

    const button = await screen.findByRole('button', { name: /Audio sessions/ })
    await waitFor(() => expect(button.getAttribute('title')).toContain('1 known session.'))
    expect(screen.queryByText(/Loading media into a session/)).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Session id')).not.toBeInTheDocument()

    fireEvent.click(button)
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('Node')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Known sessions')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Session id')).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: 'Prepare' })).not.toBeInTheDocument()

    fireEvent.change(within(dialog).getByLabelText('Session id'), { target: { value: 'bg-holiday-01' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Open' }))
    expect(within(dialog).getByRole('button', { name: 'Prepare' })).toBeInTheDocument()
    // The trigger's summary states a count only; it never grows an "open" clause, reachable or not.
    expect(button.getAttribute('title')).toContain('1 known session.')
  })

  it('reports a known session as playing, and another as stale, before the operator has picked or typed any session id', async () => {
    stubs.listConfigObjects = ((kind: string) => {
      if (kind === 'audio.node') return Promise.resolve({ objects: [{ id: 'audio-node-01', label: 'Front porch node' }] })
      return Promise.resolve({ objects: [] })
    }) as never
    stubs.listObservations = () =>
      Promise.resolve({
        observations: [
          observation('audio_session.state', 'playing', 'current', 'audio_session', 'bg-holiday-01'),
          observation('audio_session.state', 'playing', 'stale', 'audio_session', 'night-bg'),
        ],
      })
    renderScreen({ session: audioAllowedSession })

    fireEvent.click(await screen.findByRole('button', { name: /Audio sessions/ }))
    const dialog = await screen.findByRole('dialog')

    // No session id has been picked or typed yet.
    expect(within(dialog).getByLabelText('Session id')).toHaveValue('')
    expect(within(dialog).queryByRole('button', { name: 'Prepare' })).not.toBeInTheDocument()

    expect(await within(dialog).findByText('bg-holiday-01')).toBeInTheDocument()
    expect(within(dialog).getByText('playing')).toBeInTheDocument()
    expect(within(dialog).getByText('night-bg')).toBeInTheDocument()
    expect(within(dialog).getByText(/playing \(stale/)).toBeInTheDocument()
  })

  it('does not render a stale position as the live playhead', async () => {
    stubs.listConfigObjects = ((kind: string) => {
      if (kind === 'audio.node') return Promise.resolve({ objects: [{ id: 'audio-node-01', label: 'Front porch node' }] })
      return Promise.resolve({ objects: [] })
    }) as never
    stubs.listObservations = () =>
      Promise.resolve({
        observations: [
          observation('audio_session.state', 'playing', 'current', 'audio_session', 'bg-holiday-01'),
          observation('audio_session.position_ms', 90000, 'stale', 'audio_session', 'bg-holiday-01'),
        ],
      })
    renderScreen({ session: audioAllowedSession })

    fireEvent.click(await screen.findByRole('button', { name: /Audio sessions/ }))
    const dialog = await screen.findByRole('dialog')

    expect(await within(dialog).findByText('bg-holiday-01')).toBeInTheDocument()
    expect(within(dialog).getByText('Not reported')).toBeInTheDocument()
    expect(within(dialog).queryByText('1:30')).not.toBeInTheDocument()
  })
})
