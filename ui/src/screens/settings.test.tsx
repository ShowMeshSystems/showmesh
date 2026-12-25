import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type Model, type SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { makeEvidence, makeFPPInstance, makeNode } from '../api/test-support/fixtures'
import { ModelContext } from '../app/ModelContext'
import { WeatherDelayProvider } from '../app/WeatherDelayContext'
import { normalizePairingCode, pairingSentence } from './fppPairingModel'

const stubs = vi.hoisted(() => ({
  getFPPEndpointsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putFPPEndpointsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteFPPEndpoint: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getFPPEndpointsConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getResolumeInstancesConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putResolumeInstancesConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteResolumeInstance: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getResolumeInstancesConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getFPPMQTTConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putFPPMQTTConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getFPPMQTTConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAssetsSettingsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putAssetsSettingsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAssetsSettingsConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listAssets: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getRenderSettingsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putRenderSettingsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getRenderSettingsConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getWeatherDelayConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putWeatherDelayConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getWeatherDelayConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getWeatherDelayState: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioSettingsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putAudioSettingsConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioSettingsConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowModeConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putShowModeConfig: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getShowModeConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  listConfigObjects: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioRoutingChoices: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putAudioNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getAudioNodeConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteAudioNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  previewAudioNodeDelete: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  previewNodeDelete: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNode: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNodeClock: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putNodeClock: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getNodeClockConfigRevisions: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getServiceDescriptor: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getCurrentNightSession: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getFPPPairing: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  postFPPPairing: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  getFPPBrightness: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putFPPBrightnessCeiling: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putFPPBrightnessExcludedRanges: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
}))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    getReleaseSettingsConfig: () => new Promise(() => {}),
    getFPPEndpointsConfig: (...args: never[]) => stubs.getFPPEndpointsConfig(...args),
    putFPPEndpointsConfig: (...args: never[]) => stubs.putFPPEndpointsConfig(...args),
    deleteFPPEndpoint: (...args: never[]) => stubs.deleteFPPEndpoint(...args),
    getFPPEndpointsConfigRevisions: (...args: never[]) => stubs.getFPPEndpointsConfigRevisions(...args),
    getResolumeInstancesConfig: (...args: never[]) => stubs.getResolumeInstancesConfig(...args),
    putResolumeInstancesConfig: (...args: never[]) => stubs.putResolumeInstancesConfig(...args),
    deleteResolumeInstance: (...args: never[]) => stubs.deleteResolumeInstance(...args),
    getResolumeInstancesConfigRevisions: (...args: never[]) => stubs.getResolumeInstancesConfigRevisions(...args),
    getFPPMQTTConfig: (...args: never[]) => stubs.getFPPMQTTConfig(...args),
    putFPPMQTTConfig: (...args: never[]) => stubs.putFPPMQTTConfig(...args),
    getFPPMQTTConfigRevisions: (...args: never[]) => stubs.getFPPMQTTConfigRevisions(...args),
    getAssetsSettingsConfig: (...args: never[]) => stubs.getAssetsSettingsConfig(...args),
    putAssetsSettingsConfig: (...args: never[]) => stubs.putAssetsSettingsConfig(...args),
    getAssetsSettingsConfigRevisions: (...args: never[]) => stubs.getAssetsSettingsConfigRevisions(...args),
    listAssets: (...args: never[]) => stubs.listAssets(...args),
    getRenderSettingsConfig: (...args: never[]) => stubs.getRenderSettingsConfig(...args),
    putRenderSettingsConfig: (...args: never[]) => stubs.putRenderSettingsConfig(...args),
    getRenderSettingsConfigRevisions: (...args: never[]) => stubs.getRenderSettingsConfigRevisions(...args),
    getWeatherDelayConfig: (...args: never[]) => stubs.getWeatherDelayConfig(...args),
    putWeatherDelayConfig: (...args: never[]) => stubs.putWeatherDelayConfig(...args),
    getWeatherDelayConfigRevisions: (...args: never[]) => stubs.getWeatherDelayConfigRevisions(...args),
    getWeatherDelayState: (...args: never[]) => stubs.getWeatherDelayState(...args),
    getAudioSettingsConfig: (...args: never[]) => stubs.getAudioSettingsConfig(...args),
    putAudioSettingsConfig: (...args: never[]) => stubs.putAudioSettingsConfig(...args),
    getAudioSettingsConfigRevisions: (...args: never[]) => stubs.getAudioSettingsConfigRevisions(...args),
    getShowModeConfig: (...args: never[]) => stubs.getShowModeConfig(...args),
    putShowModeConfig: (...args: never[]) => stubs.putShowModeConfig(...args),
    getShowModeConfigRevisions: (...args: never[]) => stubs.getShowModeConfigRevisions(...args),
    listConfigObjects: (...args: never[]) => stubs.listConfigObjects(...args),
    getAudioNode: (...args: never[]) => stubs.getAudioNode(...args),
    getAudioRoutingChoices: (...args: never[]) => stubs.getAudioRoutingChoices(...args),
    putAudioNode: (...args: never[]) => stubs.putAudioNode(...args),
    getAudioNodeConfigRevisions: (...args: never[]) => stubs.getAudioNodeConfigRevisions(...args),
    deleteAudioNode: (...args: never[]) => stubs.deleteAudioNode(...args),
    previewAudioNodeDelete: (...args: never[]) => stubs.previewAudioNodeDelete(...args),
    previewNodeDelete: (...args: never[]) => stubs.previewNodeDelete(...args),
    getNode: (...args: never[]) => stubs.getNode(...args),
    getNodeClock: (...args: never[]) => stubs.getNodeClock(...args),
    putNodeClock: (...args: never[]) => stubs.putNodeClock(...args),
    getNodeClockConfigRevisions: (...args: never[]) => stubs.getNodeClockConfigRevisions(...args),
    getServiceDescriptor: (...args: never[]) => stubs.getServiceDescriptor(...args),
    getCurrentNightSession: (...args: never[]) => stubs.getCurrentNightSession(...args),
    getFPPPairing: (...args: never[]) => stubs.getFPPPairing(...args),
    postFPPPairing: (...args: never[]) => stubs.postFPPPairing(...args),
    getFPPBrightness: (...args: never[]) => stubs.getFPPBrightness(...args),
    putFPPBrightnessCeiling: (...args: never[]) => stubs.putFPPBrightnessCeiling(...args),
    putFPPBrightnessExcludedRanges: (...args: never[]) => stubs.putFPPBrightnessExcludedRanges(...args),
  }
})

const { Settings } = await import('./Settings')
const { SettingsConnections } = await import('./SettingsConnections')
const { SettingsDelivery } = await import('./SettingsDelivery')
const { SettingsRecovery } = await import('./SettingsRecovery')
const { SettingsWeatherDelay } = await import('./SettingsWeatherDelay')
const { SettingsBrightness } = await import('./SettingsBrightness')
const { SettingsAudioDefaults } = await import('./SettingsAudioDefaults')
const { SettingsNodeRouting } = await import('./SettingsNodeRouting')
const { SettingsMode } = await import('./SettingsMode')
const { SettingsAppearance } = await import('./SettingsAppearance')

function signedIn(scopes: string[]): SessionResponse {
  return {
    serverTime: '2026-08-30T21:00:00Z',
    authenticated: true,
    principal: { id: 'p1', name: 'erbartos', kind: 'human', role: 'admin' },
    session: { id: 's1', deviceLabel: 'porch tablet', createdAt: '2026-08-30T21:00:00Z' },
    credentialForm: 'session',
    scopes,
    scopesState: 'current',
    bootstrapRequired: false,
  } as unknown as SessionResponse
}

function renderAt(path: string, model: Partial<Model> = {}) {
  return render(settingsTree(path, model))
}

function settingsTree(path: string, model: Partial<Model> = {}) {
  return (
    <ModelContext.Provider value={{ ...initialModel(), session: signedIn(['config:write']), ...model }}>
      <WeatherDelayProvider>
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            <Route path="/settings" element={<Settings />}>
              <Route path="connections" element={<SettingsConnections />} />
              <Route path="delivery" element={<SettingsDelivery />} />
              <Route path="recovery" element={<SettingsRecovery />} />
              <Route path="weather-delay" element={<SettingsWeatherDelay />} />
              <Route path="brightness" element={<SettingsBrightness />} />
              <Route path="audio-defaults" element={<SettingsAudioDefaults />} />
              <Route path="node-routing" element={<SettingsNodeRouting />} />
              <Route path="mode" element={<SettingsMode />} />
              <Route path="appearance" element={<SettingsAppearance />} />
            </Route>
            <Route path="/access" element={<div>access page</div>} />
          </Routes>
        </MemoryRouter>
      </WeatherDelayProvider>
    </ModelContext.Provider>
  )
}

function notConfigured(detail: string) {
  return Promise.reject(new ApiError(detail, 404, 'https://showmesh.dev/problems/resource-not-found'))
}

describe('Settings tab strip', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('lists the Settings tabs, with no Access link because Access is on the rail', async () => {
    stubs.getFPPEndpointsConfig = () => notConfigured('nothing has ever been configured')
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    renderAt('/settings/connections')

    const nav = screen.getByRole('navigation', { name: 'Settings tabs' })
    const tabs = within(nav).getAllByRole('link')
    expect(tabs).toHaveLength(16)
    expect(tabs.map((t) => t.textContent)).toEqual([
      'Connections',
      'MQTT brokers',
      'Content delivery',
      'Render recovery',
      'Weather delay',
      'Emergency stop',
      'Site settings',
      'Home Assistant',
      'Brightness',
      'Dashboard',
      'Appearance',
      'Audio defaults',
      'Node routing',
      'Node enrollment',
      'Mode',
      'Resolume',
    ])
    expect(within(nav).queryByRole('link', { name: /Access/ })).not.toBeInTheDocument()
  })

  it('turns high contrast on and off with its checkbox', () => {
    renderAt('/settings/appearance')
    const box = screen.getByRole('checkbox', { name: 'Enable high contrast' })
    expect(box).not.toBeChecked()
    fireEvent.click(box)
    expect(box).toBeChecked()
    fireEvent.click(box)
    expect(box).not.toBeChecked()
  })

  it("renders the mock's h2 label on Appearance, a tab with no coordinator read", () => {
    renderAt('/settings/appearance')
    expect(screen.getByRole('heading', { level: 2, name: 'Browser appearance' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /save/i })).not.toBeInTheDocument()
  })
})

const savedPlayers =
  (...ids: string[]) =>
  () =>
    Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'fpp.endpoints', revision: 1, payload: { endpoints: ids.map((id) => ({ id, url: `http://${id}.example` })) }, updatedAt: '2026-08-30T18:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'op', source: 'api' })

describe('Settings › Connections', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('marks the Test control inert, and renders passwordSet as a fact with no password value', async () => {
    stubs.getFPPEndpointsConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'fpp.endpoints',
        revision: 3,
        payload: { endpoints: [{ id: 'barn-player', url: '10.20.0.14' }] },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        restartRequired: false,
        restartRequiredReason: '',
      })
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'fpp.mqtt',
        revision: 1,
        payload: { brokerURL: 'mqtt://10.20.0.5:1883', username: '', topicPrefix: 'showmesh/fpp', hosts: {}, passwordSet: true },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        restartRequired: false,
        restartRequiredReason: '',
      })

    renderAt('/settings/connections')

    await waitFor(() => expect(screen.getByDisplayValue('barn-player')).toBeInTheDocument())
    const testButton = screen.getAllByRole('button', { name: 'Test' })[0]
    expect(testButton).toBeDisabled()
    expect(await screen.findByLabelText('A password is set. Set a new one')).toHaveValue('')
    expect(screen.queryByDisplayValue(/^\*+$/)).not.toBeInTheDocument()
  })

  it('loads and shows the mqtt username and host overrides', async () => {
    stubs.getFPPEndpointsConfig = savedPlayers('barn-player', 'shed-player')
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'fpp.mqtt',
        revision: 1,
        payload: {
          brokerURL: 'mqtt://10.20.0.5:1883',
          username: 'showmesh-collector',
          topicPrefix: 'showmesh/fpp',
          hosts: { 'barn-player': 'FPP-Barn' },
          passwordSet: true,
        },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        restartRequired: false,
        restartRequiredReason: '',
      })

    renderAt('/settings/connections')

    await waitFor(() => expect(screen.getByDisplayValue('showmesh-collector')).toBeInTheDocument())
    const hostsPanel = within(screen.getByTestId('mqtt-hosts'))
    expect(hostsPanel.getByDisplayValue('barn-player')).toBeInTheDocument()
    expect(hostsPanel.getByDisplayValue('FPP-Barn')).toBeInTheDocument()
  })

  it('sends username on save', async () => {
    stubs.getFPPEndpointsConfig = () => notConfigured('nothing has ever been configured')
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    const mqttResponse = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'fpp.mqtt',
        revision: 1,
        payload: { brokerURL: 'mqtt://10.20.0.5:1883', username: 'old-name', topicPrefix: 'showmesh/fpp', hosts: {}, passwordSet: false },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        restartRequired: false,
        restartRequiredReason: '',
      })
    stubs.getFPPMQTTConfig = mqttResponse
    const putFPPMQTTConfig = vi.fn(() => mqttResponse())
    stubs.putFPPMQTTConfig = putFPPMQTTConfig

    renderAt('/settings/connections')

    await waitFor(() => expect(screen.getByDisplayValue('old-name')).toBeInTheDocument())
    fireEvent.change(screen.getByDisplayValue('old-name'), { target: { value: 'new-name' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))

    await waitFor(() => expect(putFPPMQTTConfig).toHaveBeenCalledWith(expect.objectContaining({ username: 'new-name' }), 1))
  })

  it('adding a host entry sends it in hosts', async () => {
    stubs.getFPPEndpointsConfig = savedPlayers('barn-player', 'shed-player')
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    const mqttResponse = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'fpp.mqtt',
        revision: 1,
        payload: { brokerURL: 'mqtt://10.20.0.5:1883', username: '', topicPrefix: 'showmesh/fpp', hosts: {}, passwordSet: false },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        restartRequired: false,
        restartRequiredReason: '',
      })
    stubs.getFPPMQTTConfig = mqttResponse
    const putFPPMQTTConfig = vi.fn(() => mqttResponse())
    stubs.putFPPMQTTConfig = putFPPMQTTConfig

    renderAt('/settings/connections')

    await screen.findByDisplayValue('mqtt://10.20.0.5:1883')
    fireEvent.click(within(screen.getByTestId('mqtt-hosts')).getByRole('button', { name: 'Add a player to the feed' }))
    fireEvent.change(await screen.findByLabelText('Host id'), { target: { value: 'barn-player' } })
    fireEvent.change(screen.getByLabelText('Host name'), { target: { value: 'FPP-Barn' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))

    await waitFor(() => expect(putFPPMQTTConfig).toHaveBeenCalledWith(expect.objectContaining({ hosts: { 'barn-player': 'FPP-Barn' } }), 1))
  })

  it('saves a player row with a blank host name under its id', async () => {
    stubs.getFPPEndpointsConfig = savedPlayers('barn-player', 'shed-player')
    const mqttResponse = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'fpp.mqtt',
        revision: 1,
        payload: { brokerURL: 'mqtt://10.20.0.5:1883', username: '', topicPrefix: 'showmesh/fpp', hosts: {}, passwordSet: false },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        restartRequired: false,
        restartRequiredReason: '',
      })
    stubs.getFPPMQTTConfig = mqttResponse
    const putFPPMQTTConfig = vi.fn(() => mqttResponse())
    stubs.putFPPMQTTConfig = putFPPMQTTConfig

    renderAt('/settings/connections')

    await screen.findByDisplayValue('mqtt://10.20.0.5:1883')
    fireEvent.click(within(screen.getByTestId('mqtt-hosts')).getByRole('button', { name: 'Add a player to the feed' }))
    fireEvent.change(await screen.findByLabelText('Host id'), { target: { value: 'barn-player' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))

    await waitFor(() => expect(putFPPMQTTConfig).toHaveBeenCalledWith(expect.objectContaining({ hosts: { 'barn-player': 'barn-player' } }), 1))
  })

  it('creates the event feed with no host overrides', async () => {
    stubs.getFPPEndpointsConfig = () => notConfigured('nothing has ever been configured')
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    const putFPPMQTTConfig = vi.fn(() => Promise.resolve({ revision: 1, payload: { brokerURL: 'mqtt://10.20.0.5:1883', username: '', topicPrefix: '', hosts: {}, passwordSet: false } }))
    stubs.putFPPMQTTConfig = putFPPMQTTConfig

    renderAt('/settings/connections')

    const broker = await screen.findByLabelText('Broker')
    // An effect fills the form one commit after it appears and would erase an earlier edit.
    await act(async () => {})
    fireEvent.change(broker, { target: { value: 'mqtt://10.20.0.5:1883' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))

    await waitFor(() => expect(putFPPMQTTConfig).toHaveBeenCalledWith(expect.objectContaining({ brokerURL: 'mqtt://10.20.0.5:1883', hosts: {} }), 'none'))
  })

  it('labels the player, instance and host override inputs with visible text', async () => {
    stubs.getFPPEndpointsConfig = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'fpp.endpoints', revision: 1, payload: { endpoints: [{ id: 'barn-player', url: 'http://10.20.0.9' }] }, updatedAt: '2026-08-30T18:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', restartRequired: false, restartRequiredReason: '' })
    stubs.getResolumeInstancesConfig = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'resolume.instances', revision: 1, payload: { instances: [{ id: 'arena-main', url: 'http://10.20.0.7:8080' }] }, updatedAt: '2026-08-30T18:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', restartRequired: false, restartRequiredReason: '' })
    stubs.getFPPMQTTConfig = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'fpp.mqtt', revision: 1, payload: { brokerURL: 'mqtt://10.20.0.5:1883', username: '', topicPrefix: 'showmesh/fpp', hosts: { 'barn-player': 'FPP-Barn' }, passwordSet: false }, updatedAt: '2026-08-30T18:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', restartRequired: false, restartRequiredReason: '' })

    renderAt('/settings/connections')

    await waitFor(() => expect(screen.getByLabelText('Player id')).toHaveValue('barn-player'))
    expect(screen.getByLabelText('Player URL')).toHaveValue('http://10.20.0.9')
    expect(await screen.findByLabelText('Instance id')).toHaveValue('arena-main')
    expect(screen.getByLabelText('Instance URL')).toHaveValue('http://10.20.0.7:8080')
    expect(await screen.findByLabelText('Host id')).toHaveValue('barn-player')
    expect(screen.getByLabelText('Host name')).toHaveValue('FPP-Barn')
    expect(screen.getByText('Player id', { selector: '.sm-field__label' })).toBeVisible()
  })

  it('saves the Resolume control setting and keeps the OSC port', async () => {
    stubs.getFPPEndpointsConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getResolumeInstancesConfig = () =>
      Promise.resolve({ serverTime: '2026-10-20T06:00:00Z', kind: 'resolume.instances', revision: 1, payload: { instances: [{ id: 'arena-main', url: 'http://10.20.0.7:8080', oscPort: 7001, control: 'rest' }] }, updatedAt: '2026-10-20T06:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'admin', source: 'api', restartRequired: false, restartRequiredReason: '' })
    const putResolumeInstancesConfig = vi.fn(() => Promise.resolve({ revision: 2, payload: { instances: [{ id: 'arena-main', url: 'http://10.20.0.7:8080', oscPort: 7001, control: 'osc' }] } }))
    stubs.putResolumeInstancesConfig = putResolumeInstancesConfig

    renderAt('/settings/connections')

    const control = await screen.findByLabelText('Control')
    await waitFor(() => expect(control).toHaveValue('rest'))
    fireEvent.change(control, { target: { value: 'osc' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))

    await waitFor(() => expect(putResolumeInstancesConfig).toHaveBeenCalledWith({ instances: [{ id: 'arena-main', url: 'http://10.20.0.7:8080', oscPort: 7001, control: 'osc' }] }, 1))
  })

  it('removing a host entry sends the map without it', async () => {
    stubs.getFPPEndpointsConfig = savedPlayers('barn-player', 'shed-player')
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    const mqttResponse = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'fpp.mqtt',
        revision: 1,
        payload: {
          brokerURL: 'mqtt://10.20.0.5:1883',
          username: '',
          topicPrefix: 'showmesh/fpp',
          hosts: { 'barn-player': 'FPP-Barn', 'shed-player': 'FPP-Shed' },
          passwordSet: false,
        },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        restartRequired: false,
        restartRequiredReason: '',
      })
    stubs.getFPPMQTTConfig = mqttResponse
    const putFPPMQTTConfig = vi.fn(() => mqttResponse())
    stubs.putFPPMQTTConfig = putFPPMQTTConfig

    renderAt('/settings/connections')

    const hostsPanel = within(await screen.findByTestId('mqtt-hosts'))
    await waitFor(() => expect(hostsPanel.getByDisplayValue('barn-player')).toBeInTheDocument())
    const barnRow = hostsPanel.getByDisplayValue('barn-player').closest('.sm-inline-row')
    expect(barnRow).not.toBeNull()
    fireEvent.click(within(barnRow as HTMLElement).getByRole('button', { name: 'Remove' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))

    await waitFor(() => expect(putFPPMQTTConfig).toHaveBeenCalledWith(expect.objectContaining({ hosts: { 'shed-player': 'FPP-Shed' } }), 1))
  })
})

describe('Settings › Connections: deleting a connection', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  const barn = { id: 'barn', url: '10.20.0.14' }
  const shed = { id: 'shed', url: '10.20.0.15' }
  const arena = { id: 'arena', url: 'http://10.20.0.30:8080', control: 'rest' }
  const saved = (kind: string, revision: number, payload: unknown) => ({
    serverTime: '2026-08-30T21:00:00Z',
    kind,
    revision,
    payload,
    updatedAt: '2026-08-30T18:00:00Z',
    createdByPrincipalId: 'p1',
    createdByPrincipalName: 'admin',
    source: 'api',
    restartRequired: false,
    restartRequiredReason: '',
  })
  const rowOf = (id: string) => within(screen.getByDisplayValue(id).closest('.sm-inline-row') as HTMLElement)
  const confirmDelete = (id: string, button: string) => {
    fireEvent.click(rowOf(id).getByRole('button', { name: 'Remove' }))
    expect(screen.getByRole('button', { name: button })).toBeDisabled()
    fireEvent.change(screen.getByLabelText(`Type ${id} to confirm`), { target: { value: id } })
    fireEvent.click(screen.getByRole('button', { name: button }))
  }

  async function open() {
    stubs.getFPPEndpointsConfig = () => Promise.resolve(saved('fpp.endpoints', 3, { endpoints: [barn, shed] }))
    stubs.getResolumeInstancesConfig = () => Promise.resolve(saved('resolume.instances', 5, { instances: [arena] }))
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.putFPPEndpointsConfig = vi.fn(() => new Promise(() => {}))
    renderAt('/settings/connections')
    await screen.findByDisplayValue('shed')
    await screen.findByDisplayValue('arena')
  }

  it("shows the coordinator's refusal and keeps an unsaved edit on another row", async () => {
    const refusal = 'Not deleted: FPP barn is still used by show Halloween. Change or remove that, then try again.'
    stubs.deleteFPPEndpoint = () => Promise.reject(new ApiError(refusal, 409, 'https://showmesh.dev/problems/conflict'))
    await open()
    fireEvent.change(screen.getByDisplayValue('10.20.0.15'), { target: { value: '10.20.0.99' } })
    confirmDelete('barn', 'Delete player')
    expect(screen.getByText(/Emergency stop and weather delay no longer reach this player/)).toBeInTheDocument()

    expect(await screen.findByText(refusal)).toBeInTheDocument()
    expect(screen.getAllByLabelText('Player id')).toHaveLength(2)
    expect(screen.getByDisplayValue('10.20.0.99')).toBeInTheDocument()
    expect(stubs.putFPPEndpointsConfig).not.toHaveBeenCalled()
  })

  it('deletes one saved player by id and keeps edits made before and during the delete', async () => {
    let finish: (response: unknown) => void = () => {}
    const remove = vi.fn(() => new Promise((resolve) => { finish = resolve }))
    stubs.deleteFPPEndpoint = remove
    await open()
    fireEvent.change(screen.getByDisplayValue('shed'), { target: { value: 'shed-2' } })
    confirmDelete('barn', 'Delete player')
    expect(remove).toHaveBeenCalledWith('barn', 3)
    fireEvent.change(screen.getByDisplayValue('10.20.0.15'), { target: { value: '10.20.0.99' } })
    finish(saved('fpp.endpoints', 4, { endpoints: [shed] }))

    await waitFor(() => expect(screen.queryByDisplayValue('barn')).not.toBeInTheDocument())
    expect(screen.queryByLabelText('Type barn to confirm')).not.toBeInTheDocument()
    stubs.getFPPEndpointsConfig = () => Promise.resolve(saved('fpp.endpoints', 4, { endpoints: [shed] }))
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await waitFor(() => expect(stubs.putFPPEndpointsConfig).toHaveBeenCalledWith({ endpoints: [{ id: 'shed-2', url: '10.20.0.99' }] }, 4))
  })

  it('leaves nothing to save after a delete with no other edits', async () => {
    stubs.deleteFPPEndpoint = () => Promise.resolve(saved('fpp.endpoints', 4, { endpoints: [shed] }))
    await open()
    confirmDelete('barn', 'Delete player')
    await waitFor(() => expect(screen.queryByDisplayValue('barn')).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: 'Save connections' })).toBeDisabled()
  })

  it('drops an unsaved row without asking the coordinator', async () => {
    const remove = vi.fn(() => new Promise(() => {}))
    stubs.deleteFPPEndpoint = remove
    await open()
    fireEvent.click(screen.getByRole('button', { name: 'Add a player' }))
    fireEvent.change(screen.getAllByLabelText('Player id')[2] as HTMLElement, { target: { value: 'attic' } })
    fireEvent.click(rowOf('attic').getByRole('button', { name: 'Remove' }))
    expect(screen.queryByDisplayValue('attic')).not.toBeInTheDocument()
    expect(screen.getAllByLabelText('Player id')).toHaveLength(2)
    expect(remove).not.toHaveBeenCalled()
  })

  it('deletes the saved Resolume instance by its saved id', async () => {
    const remove = vi.fn(() => Promise.resolve(saved('resolume.instances', 6, { instances: [] })))
    stubs.deleteResolumeInstance = remove
    await open()
    confirmDelete('arena', 'Delete instance')
    expect(screen.getByText(/Emergency stop and weather delay no longer reach this instance/)).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByDisplayValue('arena')).not.toBeInTheDocument())
    expect(remove).toHaveBeenCalledWith('arena', 5)
  })
})

describe('normalizePairingCode', () => {
  it('accepts the code with or without the dash, in any case', () => {
    expect(normalizePairingCode('ab12cd34')).toBe('AB12-CD34')
    expect(normalizePairingCode('AB12-CD34')).toBe('AB12-CD34')
    expect(normalizePairingCode('ab12-cd34')).toBe('AB12-CD34')
    expect(normalizePairingCode('  ab12 cd34  ')).toBe('AB12-CD34')
  })

  it('drops anything past eight alphanumeric characters and never over-runs the dash', () => {
    expect(normalizePairingCode('ab')).toBe('AB')
    expect(normalizePairingCode('ab12cd34ef56')).toBe('AB12-CD34')
  })
})

describe('pairingSentence', () => {
  it('states none, waiting, and paired in plain English', () => {
    expect(pairingSentence({ serverTime: '2026-09-22T00:00:00Z', state: 'none', code: '', expiresAt: null, pairedAt: null, principalId: '' })).toBe(
      'Not paired with the plugin.',
    )
    expect(
      pairingSentence({ serverTime: '2026-09-22T00:00:00Z', state: 'waiting', code: 'AB12-CD34', expiresAt: '2026-09-22T00:10:00Z', pairedAt: null, principalId: '' }),
    ).toMatch(/^Waiting for the plugin: code AB12-CD34, expires \d{2}:\d{2}\.$/)
    expect(
      pairingSentence({ serverTime: '2026-09-22T00:00:00Z', state: 'paired', code: '', expiresAt: null, pairedAt: '2026-09-22T00:05:00Z', principalId: 'p2' }),
    ).toMatch(/^Paired at \d{2}:\d{2}\.$/)
  })
})

describe('Settings › Connections › FPP instance detail', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function fppEndpointsResponse(ids: string[]) {
    return Promise.resolve({
      serverTime: '2026-09-22T00:00:00Z',
      kind: 'fpp.endpoints',
      revision: 1,
      payload: { endpoints: ids.map((id) => ({ id, url: `http://${id}.example.invalid` })) },
      updatedAt: '2026-09-22T00:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
      restartRequired: false,
      restartRequiredReason: '',
    })
  }

  function pairingNone() {
    return { serverTime: '2026-09-22T00:00:00Z', state: 'none' as const, code: '', expiresAt: null, pairedAt: null, principalId: '' }
  }

  function openDetail() {
    fireEvent.click(screen.getByRole('button', { name: 'Pairing and brightness' }))
  }

  const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

  it('shows the waiting and paired pairing sentences read from the coordinator', async () => {
    stubs.getFPPEndpointsConfig = () => fppEndpointsResponse(['barn-player'])
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPPairing = () =>
      Promise.resolve({ serverTime: '2026-09-22T00:00:00Z', state: 'waiting', code: 'AB12-CD34', expiresAt: '2026-09-22T00:10:00Z', pairedAt: null, principalId: '' })

    renderAt('/settings/connections')
    await waitFor(() => expect(screen.getByDisplayValue('barn-player')).toBeInTheDocument())
    openDetail()

    expect(await screen.findByText(/^Waiting for the plugin: code AB12-CD34, expires \d{2}:\d{2}\.$/)).toBeInTheDocument()
  })

  it('normalizes a typed pairing code before sending it', async () => {
    stubs.getFPPEndpointsConfig = () => fppEndpointsResponse(['barn-player'])
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPPairing = () => Promise.resolve(pairingNone())
    const postFPPPairing = vi.fn(() =>
      Promise.resolve({ serverTime: '2026-09-22T00:00:00Z', instanceId: 'barn-player', code: 'AB12-CD34', principalId: 'p2', state: 'waiting' as const, expiresAt: '2026-09-22T00:10:00Z' }),
    )
    stubs.postFPPPairing = postFPPPairing

    renderAt('/settings/connections', { session: signedIn(['config:write', 'principal:write']) })
    await waitFor(() => expect(screen.getByDisplayValue('barn-player')).toBeInTheDocument())
    openDetail()

    const codeInput = await screen.findByLabelText('Pairing code')
    fireEvent.change(codeInput, { target: { value: 'ab12cd34' } })
    fireEvent.click(screen.getByRole('button', { name: 'Pair' }))

    await waitFor(() => expect(postFPPPairing).toHaveBeenCalledWith('barn-player', 'AB12-CD34'))
  })

  it("renders the kit's absence treatment for a brightness signal this instance has never reported", async () => {
    stubs.getFPPEndpointsConfig = () => fppEndpointsResponse(['barn-player'])
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPPairing = () => Promise.resolve(pairingNone())

    renderAt('/settings/connections', { fpp: [makeFPPInstance('barn-player')] })
    await waitFor(() => expect(screen.getByDisplayValue('barn-player')).toBeInTheDocument())
    openDetail()

    await waitFor(() => expect(screen.getAllByText('Unobserved')).toHaveLength(6))
    expect(screen.getAllByText('This FPP instance has not reported this signal.')).toHaveLength(1)
  })

  it('shows an unreported brightness in the drawer as absences with the shared reason once, and no per-player slider', async () => {
    stubs.getFPPEndpointsConfig = () => fppEndpointsResponse(['barn-player'])
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPPairing = () => Promise.resolve(pairingNone())
    const reason = "This player does not report brightness because the ShowMesh plugin on it is not loaded or is too old. Install or reinstall it in FPP's Plugin Manager."
    const absent = (signal: string) => makeEvidence({ signal, value: null, state: 'unsupported', reason })

    renderAt('/settings/connections', {
      session: signedIn(['config:write', 'fpp:command']),
      fpp: [makeFPPInstance('barn-player', {
        observations: ['fpp.brightness.ceiling', 'fpp.brightness.transition_gain', 'fpp.brightness.effective_output', 'fpp.brightness.fade_active'].map(absent),
      })],
    })
    await waitFor(() => expect(screen.getByDisplayValue('barn-player')).toBeInTheDocument())
    openDetail()

    await waitFor(() => expect(screen.getAllByText('Unavailable')).toHaveLength(5))
    expect(screen.getAllByText(reason)).toHaveLength(1)
    const drawer = document.querySelector('[aria-labelledby="fpp-instance-detail-title"]') ?? document.body
    expect(drawer.querySelector('input[type="range"]')).toBeNull()
  })

  function brightnessDoc(overrides: Record<string, unknown> = {}) {
    return {
      serverTime: '2026-10-17T20:00:00Z',
      ceiling: { targetPercent: 60, fadeEndsAt: null, changedAt: '2026-10-17T20:00:00Z', changedBy: { kind: 'operator', id: 'p1', name: 'operator-1' } },
      players: [
        { instanceId: 'barn-player', state: 'following', ceiling: 60, ceilingTarget: 60, reportedAt: '2026-10-17T20:00:00Z' },
        { instanceId: 'yard-remote', state: 'catchingUp', reason: 'The player yard-remote is at 100% and is being set to 60%.', ceiling: 100, ceilingTarget: 100 },
        { instanceId: 'old-remote', state: 'pluginTooOld', reason: 'The player old-remote follows the display brightness, but a change made on it reaches no other player. Update its ShowMesh plugin.', ceiling: 60 },
        { instanceId: 'dark-remote', state: 'notReporting', reason: 'The brightness on the player dark-remote could not be read. Check that it is on and reachable.' },
      ],
      ...overrides,
    }
  }

  function brightnessTabWith(doc: unknown, scopes = ['config:write', 'fpp:command']) {
    stubs.getFPPEndpointsConfig = () => fppEndpointsResponse(['barn-player'])
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPPairing = () => Promise.resolve(pairingNone())
    stubs.getFPPBrightness = () => Promise.resolve(doc)
    renderAt('/settings/brightness', { session: signedIn(scopes) })
  }

  it('shows one display ceiling with every player reported ceiling and following state', async () => {
    brightnessTabWith(brightnessDoc())
    const slider = await screen.findByLabelText('Display ceiling')
    await waitFor(() => expect(slider).toHaveValue('60'))
    expect(slider).toBeEnabled()
    expect(screen.getByRole('heading', { name: 'Ceiling' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'FPP players' })).toBeInTheDocument()
    expect(screen.getByText(/60%, set by operator-1 at/)).toBeInTheDocument()
    for (const word of ['Following', 'Catching up', 'Plugin too old', 'Not reporting']) expect(screen.getByText(word)).toBeInTheDocument()
    expect(screen.getByText('The player yard-remote is at 100% and is being set to 60%.')).toBeInTheDocument()
    expect(screen.getByText('Not reported')).toBeInTheDocument()
  })

  it('says when no display ceiling has been set and still lets one be set', async () => {
    brightnessTabWith(brightnessDoc({ ceiling: null }))
    const slider = await screen.findByLabelText('Display ceiling')
    expect(slider).toBeEnabled()
    expect(screen.getAllByText('Not set').length).toBeGreaterThan(0)
    expect(screen.getByText(/Display brightness is not set/)).toBeInTheDocument()
  })

  it('disables the display ceiling with the reason when fpp:command is missing', async () => {
    brightnessTabWith(brightnessDoc(), ['config:write'])
    const slider = await screen.findByLabelText('Display ceiling')
    expect(slider).toBeDisabled()
    expect(slider.getAttribute('title')).toMatch(/fpp:command/)
  })

  it('debounces the display ceiling write, sends the fade, and keeps one write in flight at a time', async () => {
    let resolveFirst!: (value: unknown) => void
    const first = new Promise((resolve) => {
      resolveFirst = resolve
    })
    const putFPPBrightnessCeiling = vi.fn().mockReturnValueOnce(first).mockResolvedValue(brightnessDoc())
    stubs.putFPPBrightnessCeiling = putFPPBrightnessCeiling
    brightnessTabWith(brightnessDoc())

    const slider = await screen.findByLabelText('Display ceiling')
    fireEvent.change(screen.getByLabelText('Fade'), { target: { value: '30' } })
    fireEvent.change(slider, { target: { value: '55' } })
    await sleep(300)
    expect(putFPPBrightnessCeiling).toHaveBeenCalledTimes(1)
    expect(putFPPBrightnessCeiling).toHaveBeenCalledWith(55, 30)

    fireEvent.change(slider, { target: { value: '45' } })
    await sleep(300)
    expect(putFPPBrightnessCeiling).toHaveBeenCalledTimes(1)

    resolveFirst(brightnessDoc())
    await waitFor(() => expect(putFPPBrightnessCeiling).toHaveBeenCalledTimes(2))
    expect(putFPPBrightnessCeiling).toHaveBeenLastCalledWith(45, 30)
  })

  it("renders the coordinator's refusal as a failed strip", async () => {
    stubs.putFPPBrightnessCeiling = vi.fn(() => Promise.reject(new Error('The brightness 101% is outside 0 to 100. Send a value from 0 to 100.')))
    brightnessTabWith(brightnessDoc())
    const slider = await screen.findByLabelText('Display ceiling')
    fireEvent.change(slider, { target: { value: '55' } })
    await sleep(300)
    expect(await screen.findByText('Not saved')).toBeInTheDocument()
  })

  it('refuses a fade that is not whole seconds in range before writing', async () => {
    const putFPPBrightnessCeiling = vi.fn(() => Promise.resolve(brightnessDoc()))
    stubs.putFPPBrightnessCeiling = putFPPBrightnessCeiling
    brightnessTabWith(brightnessDoc())
    const slider = await screen.findByLabelText('Display ceiling')
    fireEvent.change(screen.getByLabelText('Fade'), { target: { value: '90000' } })
    expect(await screen.findByText('Enter whole seconds from 0 to 86400.')).toBeInTheDocument()
    expect(slider).toBeDisabled()
    expect(putFPPBrightnessCeiling).not.toHaveBeenCalled()
  })

  it('shows the player state from the display ceiling in the drawer, with a link to the Brightness tab', async () => {
    stubs.getFPPEndpointsConfig = () => fppEndpointsResponse(['barn-player'])
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPPairing = () => Promise.resolve(pairingNone())
    stubs.getFPPBrightness = () => Promise.resolve(brightnessDoc())
    renderAt('/settings/connections', { session: signedIn(['config:write', 'fpp:command']) })
    await waitFor(() => expect(screen.getByDisplayValue('barn-player')).toBeInTheDocument())
    openDetail()
    expect(await screen.findByText(/Display brightness: 60%/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Settings › Brightness' })).toHaveAttribute('href', '/settings/brightness')
  })

  it('keeps the display ceiling off the Connections tab', async () => {
    stubs.getFPPEndpointsConfig = () => fppEndpointsResponse(['barn-player'])
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPBrightness = () => Promise.resolve(brightnessDoc())
    renderAt('/settings/connections', { session: signedIn(['config:write', 'fpp:command']) })
    await waitFor(() => expect(screen.getByDisplayValue('barn-player')).toBeInTheDocument())
    expect(screen.queryByLabelText('Display ceiling')).toBeNull()
    expect(screen.queryByRole('heading', { name: 'Display brightness' })).toBeNull()
  })

  async function openExcludedRanges(observations: ReturnType<typeof makeEvidence>[], scopes = ['config:write', 'fpp:command']) {
    stubs.getFPPEndpointsConfig = () => fppEndpointsResponse(['barn-player'])
    stubs.getResolumeInstancesConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPPairing = () => Promise.resolve(pairingNone())
    renderAt('/settings/connections', { session: signedIn(scopes), fpp: [makeFPPInstance('barn-player', { observations })] })
    await waitFor(() => expect(screen.getByDisplayValue('barn-player')).toBeInTheDocument())
    openDetail()
    return screen.findByRole('textbox', { name: 'Channels excluded from brightness control' })
  }

  const excludedSaved = (excludedRanges?: { startChannel: number; channelCount: number }[]) => ({
    serverTime: '2026-09-22T00:00:00Z',
    command: { outcome: excludedRanges === undefined ? 'unconfirmed' : 'confirmed', outcomeReason: 'The player took 1-512 and has not reported it back yet. Check again shortly.' },
    ...(excludedRanges === undefined ? {} : { excludedRanges }),
  })

  it('shows the excluded channels the player reports, in the field and in the readout', async () => {
    const field = await openExcludedRanges([makeEvidence({ signal: 'fpp.brightness.excluded_ranges', value: '1-512, 1025-512' })])
    expect(field).toHaveValue('1-512, 1025-512')
    expect(screen.getByText('Excluded channels')).toBeInTheDocument()
    expect(screen.getByText('1-512, 1025-512')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save excluded channels' })).toBeDisabled()
  })

  it('states that no channels are excluded when the player reports an empty list', async () => {
    const reason = 'No channels are excluded. The ceiling changes every channel it is applied to.'
    const field = await openExcludedRanges([makeEvidence({ signal: 'fpp.brightness.excluded_ranges', value: null, state: 'not_applicable', reason })])
    expect(field).toHaveValue('')
    expect(screen.getByText(reason)).toBeInTheDocument()
  })

  it('saves the typed ranges and shows what the player read back', async () => {
    const put = vi.fn(() => Promise.resolve(excludedSaved([{ startChannel: 1, channelCount: 512 }, { startChannel: 1025, channelCount: 512 }])))
    stubs.putFPPBrightnessExcludedRanges = put
    const field = await openExcludedRanges([])
    fireEvent.change(field, { target: { value: '1-512,1025-512' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save excluded channels' }))

    await waitFor(() => expect(put).toHaveBeenCalledWith('barn-player', [{ startChannel: 1, channelCount: 512 }, { startChannel: 1025, channelCount: 512 }]))
    expect(await screen.findByText('Saved. The player now excludes 1-512, 1025-512.')).toBeInTheDocument()
  })

  it('clears the list when the field is emptied and saved', async () => {
    const put = vi.fn(() => Promise.resolve(excludedSaved([])))
    stubs.putFPPBrightnessExcludedRanges = put
    const field = await openExcludedRanges([makeEvidence({ signal: 'fpp.brightness.excluded_ranges', value: '1-512' })])
    fireEvent.change(field, { target: { value: '' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save excluded channels' }))

    await waitFor(() => expect(put).toHaveBeenCalledWith('barn-player', []))
    expect(await screen.findByText('Saved. The player now excludes no channels.')).toBeInTheDocument()
  })

  it('refuses text that is not start-count pairs without calling the coordinator', async () => {
    const put = vi.fn(() => Promise.resolve(excludedSaved([])))
    stubs.putFPPBrightnessExcludedRanges = put
    const field = await openExcludedRanges([])
    fireEvent.change(field, { target: { value: '1 to 512' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save excluded channels' }))

    expect(await screen.findByText('That is not a list of ranges. Enter start-count pairs, like 1-512, 1025-512.')).toBeInTheDocument()
    expect(field).toBeInvalid()
    expect(put).not.toHaveBeenCalled()
  })

  it("shows the coordinator's own sentence when a save is refused or not read back", async () => {
    stubs.putFPPBrightnessExcludedRanges = () => Promise.reject(new Error('Range 600-100 overlaps 1-1000. Use separate ranges, like 1-512, 1025-512.'))
    const field = await openExcludedRanges([])
    fireEvent.change(field, { target: { value: '1-1000, 600-100' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save excluded channels' }))
    expect(await screen.findByText('Not saved')).toBeInTheDocument()
    expect(field).toHaveValue('1-1000, 600-100')

    stubs.putFPPBrightnessExcludedRanges = () => Promise.resolve(excludedSaved())
    fireEvent.change(field, { target: { value: '1-512' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save excluded channels' }))
    expect(await screen.findByText('Not confirmed')).toBeInTheDocument()
    expect(screen.getByText('The player took 1-512 and has not reported it back yet. Check again shortly.')).toBeInTheDocument()
  })

  it('disables the excluded channels field and its Save without fpp:command', async () => {
    const field = await openExcludedRanges([], ['config:write'])
    expect(field).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Save excluded channels' })).toBeDisabled()
  })
})

describe('Settings › Content delivery', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('renders no byte total for store size and says the coordinator does not report it', async () => {
    stubs.getAssetsSettingsConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'assets.settings',
        revision: 2,
        payload: { contentBaseUrl: '', maxUploadBytes: 500000000, syncIntervalSeconds: 900, inventoryIntervalSeconds: 3600 },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
      })
    stubs.listAssets = () => Promise.resolve({ assets: [{ id: 'a1' }, { id: 'a2' }] })

    renderAt('/settings/delivery')

    await waitFor(() => expect(screen.getByText(/2 assets across all shows\./)).toBeInTheDocument())
    expect(screen.getByText(/does not report store size or capacity/)).toBeInTheDocument()
    expect(await screen.findByDisplayValue('500000000')).toBeInTheDocument()
    expect(screen.queryByText(/GB/)).not.toBeInTheDocument()
  })
})

describe('Settings › Content delivery on a fresh install', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('shows the form with defaults and no raw API text, and Save creates the settings', async () => {
    stubs.getAssetsSettingsConfig = () => notConfigured('Asset delivery settings have not been saved yet. Save them to create them.')
    stubs.listAssets = () => Promise.resolve({ assets: [] })
    stubs.getAssetsSettingsConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'assets.settings', revisions: [] })
    const put = vi.fn(() => Promise.resolve({ revision: 1, payload: { contentBaseUrl: 'http://10.0.0.5:8080', maxUploadBytes: 2147483648, syncIntervalSeconds: 300, inventoryIntervalSeconds: 120 }, updatedAt: '2026-08-30T21:00:00Z', createdByPrincipalName: 'erbartos' }))
    stubs.putAssetsSettingsConfig = put

    renderAt('/settings/delivery')

    expect(await screen.findByText('Default settings; save to apply them.')).toBeInTheDocument()
    expect(screen.queryByText(/PUT one to create/)).not.toBeInTheDocument()
    expect(screen.queryByText('Read failed')).not.toBeInTheDocument()
    expect(screen.getByDisplayValue('300')).toBeInTheDocument()
    expect(screen.getByDisplayValue('120')).toBeInTheDocument()

    const save = screen.getByRole('button', { name: 'Save delivery' })
    expect(save).toBeEnabled()
    fireEvent.change(screen.getByLabelText('Content base URL'), { target: { value: 'http://10.0.0.5:8080' } })
    fireEvent.click(save)

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put).toHaveBeenCalledWith({ contentBaseUrl: 'http://10.0.0.5:8080', maxUploadBytes: 2147483648, syncIntervalSeconds: 300, inventoryIntervalSeconds: 120 })
    expect(screen.queryByText('Save failed')).not.toBeInTheDocument()
  })

  it('keeps the failure view when the 404 means the settings could not be saved', async () => {
    stubs.getAssetsSettingsConfig = () =>
      Promise.reject(new ApiError('The data volume is unwritable. Fix it and restart.', 404, 'https://showmesh.dev/problems/assets-settings-not-stored'))
    stubs.listAssets = () => Promise.resolve({ assets: [] })

    renderAt('/settings/delivery')

    expect(await screen.findByText('The data volume is unwritable. Fix it and restart.')).toBeInTheDocument()
    expect(screen.getByText('Read failed')).toBeInTheDocument()
    expect(screen.queryByText(/Nothing is saved yet/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save delivery' })).toBeDisabled()
  })

  it('shows the coordinator one-line refusal for a malformed content base URL', async () => {
    stubs.getAssetsSettingsConfig = () => notConfigured('Asset delivery settings have not been saved yet. Save them to create them.')
    stubs.listAssets = () => Promise.resolve({ assets: [] })
    stubs.getAssetsSettingsConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'assets.settings', revisions: [] })
    stubs.putAssetsSettingsConfig = () =>
      Promise.reject(new ApiError('Content base URL must look like http://<coordinator address>:<port>.', 400, 'https://showmesh.dev/problems/invalid-parameter'))

    renderAt('/settings/delivery')

    await screen.findByText('Default settings; save to apply them.')
    fireEvent.change(screen.getByLabelText('Content base URL'), { target: { value: 'http:///10.0.0.5:8080' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save delivery' }))

    expect(await screen.findByText('Content base URL must look like http://<coordinator address>:<port>.')).toBeInTheDocument()
  })
})

describe('Settings › Render recovery', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('says nothing has been written rather than showing a bare zero for revision 0/source default', async () => {
    stubs.getRenderSettingsConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'render.settings',
        revision: 0,
        payload: { idleOutput: 'black', restartPolicy: { initialDelaySeconds: 2, maxDelaySeconds: 30, maxConsecutiveFastFailures: 5 } },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: null,
        createdByPrincipalName: null,
        source: 'default',
        idleOutputEffectiveNote: 'idleOutput takes effect on next apply',
      })

    renderAt('/settings/recovery')

    await waitFor(() => expect(screen.getByText(/Default settings; no configuration saved/)).toBeInTheDocument())
    expect(screen.queryByRole('heading', { name: 'Weather delay settings' })).not.toBeInTheDocument()
  })
})

describe('Settings › Render recovery idle output', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('selects an idle output with the radio cards', async () => {
    const loaded = {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'render.settings',
      revision: 1,
      payload: { idleOutput: 'black', restartPolicy: { initialDelaySeconds: 2, maxDelaySeconds: 30, maxConsecutiveFastFailures: 5 } },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'operator',
      source: 'api',
      idleOutputEffectiveNote: 'idleOutput takes effect on next apply',
    }
    const put = vi.fn<(body: unknown) => Promise<unknown>>(() =>
      Promise.resolve({ ...loaded, revision: 2, payload: { ...loaded.payload, idleOutput: 'hold' } }),
    )
    stubs.getRenderSettingsConfig = () => Promise.resolve(loaded)
    stubs.putRenderSettingsConfig = put as unknown as typeof stubs.putRenderSettingsConfig

    renderAt('/settings/recovery')

    const black = await screen.findByRole('radio', { name: /Black/ })
    const hold = screen.getByRole('radio', { name: /Hold the last frame/ })
    expect(black).toBeChecked()
    fireEvent.click(hold)
    expect(hold).toBeChecked()
    expect(black).not.toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: /Save recovery/ }))

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put).toHaveBeenCalledWith(expect.objectContaining({ idleOutput: 'hold' }))
  })
})

describe('Settings › Weather delay', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function weatherDelayConfig(payload: Record<string, unknown> = {}, revision = 1, source = 'api') {
    return {
      serverTime: '2026-09-19T21:00:00Z',
      kind: 'show.weatherdelay',
      revision,
      payload,
      updatedAt: '2026-09-19T18:00:00Z',
      createdByPrincipalId: revision === 0 ? null : 'p1',
      createdByPrincipalName: revision === 0 ? null : 'erbartos',
      source,
    }
  }

  it('says nothing has been written rather than showing a bare zero for revision 0/source default', async () => {
    stubs.getRenderSettingsConfig = () => new Promise(() => {})
    stubs.getWeatherDelayConfig = () => Promise.resolve(weatherDelayConfig({}, 0, 'default'))

    renderAt('/settings/weather-delay')

    await waitFor(() => expect(screen.getByText(/Default settings; no configuration saved/)).toBeInTheDocument())
    expect(screen.getByText('No power groups.')).toBeInTheDocument()
  })

  it('saves the alert repeat count and target nodes, every field optional', async () => {
    stubs.getRenderSettingsConfig = () => new Promise(() => {})
    stubs.getWeatherDelayConfig = () => Promise.resolve(weatherDelayConfig({}))
    stubs.listAssets = () => Promise.resolve({ serverTime: '2026-09-19T21:00:00Z', assets: [] })
    stubs.putWeatherDelayConfig = vi.fn((payload: unknown) =>
      Promise.resolve(weatherDelayConfig(payload as Record<string, unknown>, 2)),
    )

    renderAt('/settings/weather-delay', { nodes: [makeNode('stage-node', { label: 'Stage' })] })

    await screen.findByRole('heading', { name: 'Weather delay settings' })
    fireEvent.change(await screen.findByLabelText('Repeat count'), { target: { value: '6' } })
    fireEvent.click(screen.getByRole('checkbox', { name: /stage-node/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Save weather delay' }))

    await waitFor(() => expect(stubs.putWeatherDelayConfig).toHaveBeenCalledTimes(1))
    expect(stubs.putWeatherDelayConfig).toHaveBeenCalledWith({
      alert: { repeatCount: 6, nodeIds: ['stage-node'] },
      powerGroups: [],
      triggers: {},
    })
  })

  it('adds a power group and saves its id, heartbeat, and members', async () => {
    stubs.getRenderSettingsConfig = () => new Promise(() => {})
    stubs.getWeatherDelayConfig = () => Promise.resolve(weatherDelayConfig({}))
    stubs.listAssets = () => Promise.resolve({ serverTime: '2026-09-19T21:00:00Z', assets: [] })
    stubs.putWeatherDelayConfig = vi.fn((payload: unknown) =>
      Promise.resolve(weatherDelayConfig(payload as Record<string, unknown>, 2)),
    )

    renderAt('/settings/weather-delay')
    fireEvent.click(await screen.findByRole('button', { name: 'Add power group' }))
    fireEvent.change(screen.getByLabelText('Id'), { target: { value: 'lighting' } })
    fireEvent.change(screen.getByLabelText('Label'), { target: { value: 'Lighting' } })
    fireEvent.click(screen.getByRole('checkbox', { name: /publish this group.s dark heartbeat/i }))
    fireEvent.change(screen.getByLabelText('Heartbeat interval (seconds)'), { target: { value: '30' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save weather delay' }))

    await waitFor(() => expect(stubs.putWeatherDelayConfig).toHaveBeenCalledTimes(1))
    expect(stubs.putWeatherDelayConfig).toHaveBeenCalledWith({
      alert: {},
      powerGroups: [{ id: 'lighting', label: 'Lighting', heartbeat: { enabled: true, intervalSeconds: 30 } }],
      triggers: {},
    })
  })

  it('shows a saved alert asset by its id when the asset list does not include it, not as No alert asset', async () => {
    stubs.getRenderSettingsConfig = () => new Promise(() => {})
    stubs.getWeatherDelayConfig = () => Promise.resolve(weatherDelayConfig({ alert: { delayAssetId: 'asset-siren' } }))
    stubs.listAssets = () => Promise.reject(new ApiError('Assets could not be listed.', 503))

    renderAt('/settings/weather-delay')

    expect((await screen.findByLabelText<HTMLSelectElement>('Delay alert')).value).toBe('asset-siren')
    expect(screen.getByRole('option', { name: 'asset-siren', selected: true })).toBeInTheDocument()
  })

  it('saves the weather service poller fields, keeping a negative coordinate and treating empty as unset', async () => {
    stubs.getRenderSettingsConfig = () => new Promise(() => {})
    stubs.getWeatherDelayConfig = () => Promise.resolve(weatherDelayConfig({}))
    stubs.listAssets = () => Promise.resolve({ serverTime: '2026-09-19T21:00:00Z', assets: [] })
    stubs.putWeatherDelayConfig = vi.fn((payload: unknown) =>
      Promise.resolve(weatherDelayConfig(payload as Record<string, unknown>, 2)),
    )

    renderAt('/settings/weather-delay')
    fireEvent.click(await screen.findByRole('checkbox', { name: /enable the weather service poller/i }))
    fireEvent.change(screen.getByLabelText('Latitude'), { target: { value: '43.07' } })
    fireEvent.change(screen.getByLabelText('Longitude'), { target: { value: '-89.4' } })
    fireEvent.change(screen.getByLabelText('Contact'), { target: { value: 'ops@example.test' } })
    fireEvent.change(screen.getByLabelText('Event types'), { target: { value: 'Tornado Warning, ,Severe Thunderstorm Warning' } })
    fireEvent.change(screen.getByLabelText('Dismiss quiet minutes'), { target: { value: '0' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save weather delay' }))

    await waitFor(() => expect(stubs.putWeatherDelayConfig).toHaveBeenCalledTimes(1))
    expect(stubs.putWeatherDelayConfig).toHaveBeenCalledWith({
      alert: {},
      powerGroups: [],
      triggers: {
        dismissQuietMinutes: 0,
        nws: {
          enabled: true,
          latitude: 43.07,
          longitude: -89.4,
          contact: 'ops@example.test',
          eventTypes: ['Tornado Warning', 'Severe Thunderstorm Warning'],
        },
      },
    })
  })

  it('says a contact is needed before enabling the poller, and sends nothing', async () => {
    stubs.getRenderSettingsConfig = () => new Promise(() => {})
    stubs.getWeatherDelayConfig = () => Promise.resolve(weatherDelayConfig({}))
    stubs.listAssets = () => Promise.resolve({ serverTime: '2026-09-19T21:00:00Z', assets: [] })
    stubs.putWeatherDelayConfig = vi.fn(() => Promise.resolve(weatherDelayConfig({}, 2)))

    renderAt('/settings/weather-delay')
    fireEvent.click(await screen.findByRole('checkbox', { name: /enable the weather service poller/i }))
    fireEvent.click(screen.getByRole('button', { name: 'Save weather delay' }))

    expect(await screen.findByText('A contact is required to enable the weather service poller.')).toBeInTheDocument()
    expect(stubs.putWeatherDelayConfig).not.toHaveBeenCalled()
  })

  it('shows each trigger source’s health and the coordinator’s own lightning sentence verbatim', async () => {
    stubs.getRenderSettingsConfig = () => new Promise(() => {})
    stubs.getWeatherDelayConfig = () => Promise.resolve(weatherDelayConfig({ triggers: { nws: { enabled: true, contact: 'ops@example.test' } } }))
    stubs.listAssets = () => Promise.resolve({ serverTime: '2026-09-19T21:00:00Z', assets: [] })
    stubs.getWeatherDelayState = () =>
      Promise.resolve({
        serverTime: '2026-09-19T21:00:00Z',
        active: false,
        revision: 3,
        sources: [{ source: 'nws', enabled: true, lastError: 'The alerts API did not answer.' }],
        sourcesMessage: 'An official warning feed does not cover ordinary lightning on its own.',
      })

    renderAt('/settings/weather-delay')
    await screen.findByRole('heading', { name: 'Weather delay settings' })

    expect(await screen.findByText(/The alerts API did not answer\./)).toBeInTheDocument()
    expect(screen.getByText('An official warning feed does not cover ordinary lightning on its own.')).toBeInTheDocument()
  })

  it('refuses a save while a delay is active and shows the coordinator’s own message verbatim', async () => {
    stubs.getRenderSettingsConfig = () => new Promise(() => {})
    stubs.getWeatherDelayConfig = () => Promise.resolve(weatherDelayConfig({}))
    stubs.listAssets = () => Promise.resolve({ serverTime: '2026-09-19T21:00:00Z', assets: [] })
    stubs.putWeatherDelayConfig = () =>
      Promise.reject(new ApiError('A weather delay is active. Configuration cannot change until it is cleared.', 409))

    renderAt('/settings/weather-delay')
    await screen.findByRole('heading', { name: 'Weather delay settings' })
    fireEvent.change(await screen.findByLabelText('Repeat count'), { target: { value: '3' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save weather delay' }))

    expect(await screen.findByText('A weather delay is active. Configuration cannot change until it is cleared.')).toBeInTheDocument()
  })
})

describe('Settings › Audio defaults', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('renders the one-member fade curve as a stated fact, not a select', async () => {
    stubs.getAudioSettingsConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'audio.settings',
        revision: 1,
        payload: {
          driftIgnoreThresholdMs: 40,
          defaultFadeCurve: 'linear',
          defaultFadeDurationMs: 1500,
          defaultMaxBackgroundGainDb: -6,
          duckTargetGainDb: -18,
          ltcFrameRate: '30',
          ltcDefaultStartOffset: '00:00:00:00',
        },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
      })

    renderAt('/settings/audio-defaults')

    await waitFor(() => expect(screen.getByText('linear')).toBeInTheDocument())
    expect(screen.queryByRole('combobox', { name: /fade curve/i })).not.toBeInTheDocument()
  })

  function audioSettingsConfig(overrides: Partial<{ duckFadeDurationMs: number; duckRestoreFadeDurationMs: number }> = {}) {
    return {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'audio.settings',
      revision: 1,
      payload: {
        driftIgnoreThresholdMs: 40,
        defaultFadeCurve: 'linear',
        defaultFadeDurationMs: 1500,
        defaultMaxBackgroundGainDb: -6,
        duckTargetGainDb: -18,
        duckFadeDurationMs: overrides.duckFadeDurationMs ?? 250,
        duckRestoreFadeDurationMs: overrides.duckRestoreFadeDurationMs ?? 1200,
        ltcFrameRate: '30',
        ltcDefaultStartOffset: '00:00:00:00',
        scheduledStartDeliveryBoundMs: 2000,
        scheduledStartMarginMs: 1000,
        preparedStartDeliveryBoundMs: 250,
        preparedStartMarginMs: 500,
        multisyncFallbackWindowMs: 1500,
        multisyncStartLeadMs: 100,
      },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    }
  }

  it('renders duck fade and restore fade as labelled controls, validates them as positive integers, saves them, and discards back to the loaded value', async () => {
    stubs.getAudioSettingsConfig = () => Promise.resolve(audioSettingsConfig())
    const put = vi.fn(() => Promise.resolve(audioSettingsConfig({ duckFadeDurationMs: 400 })))
    stubs.putAudioSettingsConfig = put

    renderAt('/settings/audio-defaults')

    const duckFadeInput = (await screen.findByLabelText('Duck fade duration (ms)')) as HTMLInputElement
    const duckRestoreInput = screen.getByLabelText('Duck restore fade duration (ms)') as HTMLInputElement
    expect(duckFadeInput.value).toBe('250')
    expect(duckRestoreInput.value).toBe('1200')

    fireEvent.change(duckFadeInput, { target: { value: '0' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }))
    expect(await screen.findByText(/Duck fade duration must be a whole number of milliseconds, greater than zero\./)).toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()

    fireEvent.change(duckFadeInput, { target: { value: '400' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith(expect.objectContaining({ duckFadeDurationMs: 400, duckRestoreFadeDurationMs: 1200 })))
    await screen.findByRole('button', { name: 'Save defaults' })

    fireEvent.change(duckFadeInput, { target: { value: '999' } })
    expect(screen.getByRole('button', { name: 'Discard changes' })).not.toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Discard changes' }))
    expect(duckFadeInput.value).toBe('400')
  })

  it('shows the two prepared start terms, validates them, and saves them', async () => {
    stubs.getAudioSettingsConfig = () => Promise.resolve(audioSettingsConfig())
    const put = vi.fn(() => Promise.resolve(audioSettingsConfig()))
    stubs.putAudioSettingsConfig = put

    renderAt('/settings/audio-defaults')

    const bound = (await screen.findByLabelText('Prepared start delivery bound (ms)')) as HTMLInputElement
    const margin = screen.getByLabelText('Prepared start margin (ms)') as HTMLInputElement
    expect(bound.value).toBe('250')
    expect(margin.value).toBe('500')

    fireEvent.change(bound, { target: { value: '70000' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }))
    expect(await screen.findByText('Prepared start delivery bound must be a whole number of milliseconds between 0 and 60000.')).toBeInTheDocument()
    expect(put).not.toHaveBeenCalled()

    fireEvent.change(bound, { target: { value: '120' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }))
    await waitFor(() =>
      expect(put).toHaveBeenCalledWith(
        expect.objectContaining({ preparedStartDeliveryBoundMs: 120, preparedStartMarginMs: 500, scheduledStartDeliveryBoundMs: 2000 }),
      ),
    )
  })
})

describe('Settings › Node routing', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function nodeConfig(
    overrides: Partial<{
      programRoute: string
      programChannels: number[]
      ltcRoute: string
      ltcChannel: number
      role: 'program' | 'program+ltc' | 'zone'
      zone: string
      sinkBackend: 'alsasink' | 'pipewiresink'
      pipewireTargetNode: string
      outputLatency: {
        valueUs?: number
        method: 'unmeasured' | 'loopback' | 'acoustic' | 'declared'
        measuredAt?: string
        reference?: string
        confidence?: string
        configuration?: string
      }
    }> = {},
  ) {
    return {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'audio.node',
      id: 'audio-node-01',
      revision: 4,
      payload: {
        programRoute: overrides.programRoute ?? 'hw:CARD=USB,DEV=0',
        programChannels: overrides.programChannels ?? [1, 2],
        ...(overrides.ltcRoute !== undefined ? { ltcRoute: overrides.ltcRoute, ltcChannel: overrides.ltcChannel } : {}),
        ...(overrides.role !== undefined ? { role: overrides.role } : {}),
        ...(overrides.zone !== undefined ? { zone: overrides.zone } : {}),
        ...(overrides.sinkBackend !== undefined ? { sinkBackend: overrides.sinkBackend } : {}),
        ...(overrides.pipewireTargetNode !== undefined ? { pipewireTargetNode: overrides.pipewireTargetNode } : {}),
        outputLatency: overrides.outputLatency ?? { method: 'unmeasured' },
      },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    }
  }

  it('renders no empty select for a node with no advertised route', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig())
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })

    renderAt('/settings/node-routing', {
      nodes: [
        {
          nodeId: 'audio-node-01',
          label: null,
          platform: null,
          agentVersion: null,
          bootId: null,
          startedAt: null,
          firstSeenAt: '2026-08-30T00:00:00Z',
          updatedAt: '2026-08-30T00:00:00Z',
          capabilities: [],
          controlPlane: { state: 'online', reason: '' },
          evidence: { hello: { signal: 'node.hello', value: null, unit: null, state: 'current', reason: null, observedAt: null, collectedAt: null, source: 'mqtt', quality: 'direct', validForSeconds: null }, lastWill: { signal: '', value: null, unit: null, state: 'not_collected', reason: null, observedAt: null, collectedAt: null, source: '', quality: 'direct', validForSeconds: null }, heartbeat: { signal: '', value: null, unit: null, state: 'not_collected', reason: null, observedAt: null, collectedAt: null, source: '', quality: 'direct', validForSeconds: null } },
          declaration: {} as never,
          render: [],
          audio: [],
          clock: [],
          fppConnect: [],
        },
      ],
    } as unknown as Partial<Model>)

    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Route' })).toBeInTheDocument())
    expect(screen.queryByRole('combobox', { name: 'Route' })).not.toBeInTheDocument()
  })

  it('withholds save on a channel duplicate and a channel overlap, keeps LTC route mirroring program route so a mismatch cannot be typed, and marks the output-group picker while keeping the manual field live', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig({ ltcRoute: 'hw:CARD=USB,DEV=0', ltcChannel: 3 }))
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())

    const channelsInput = screen.getByLabelText('Program channels')
    fireEvent.change(channelsInput, { target: { value: '1, 1' } })
    expect(await screen.findByText(/appears more than once in program channels/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save routing' })).toBeDisabled()

    fireEvent.change(channelsInput, { target: { value: '1, 3' } })
    expect(await screen.findByText(/already carries program/)).toBeInTheDocument()

    fireEvent.change(channelsInput, { target: { value: '1, 2' } })
    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())

    // LTC follows the program route (audionode.go refuses them differing),
    // so the LTC section shows no route of its own to mistype.
    expect(screen.getAllByLabelText('Route')).toHaveLength(1)
    const routeText = screen.getByLabelText('Route') as HTMLInputElement
    fireEvent.change(routeText, { target: { value: 'hw:CARD=PCH,DEV=0' } })
    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    expect(screen.queryByText('hw:CARD=PCH,DEV=0', { selector: 'p' })).not.toBeInTheDocument()

    expect(screen.getByLabelText('Program channels')).not.toBeDisabled()
  })

  it('enables save after an LTC channel change on a node whose stored outputLatency method is empty', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    const loaded = nodeConfig({ ltcRoute: 'hw:CARD=USB,DEV=0', ltcChannel: 4 })
    loaded.payload.outputLatency = { method: '' as 'unmeasured' }
    stubs.getAudioNode = () => Promise.resolve(loaded)
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: Record<string, unknown> | null = null
    stubs.putAudioNode = (_id: string, payload: Record<string, unknown>) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig({ ltcRoute: 'hw:CARD=USB,DEV=0', ltcChannel: 3 }))
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    const ltcGroup = screen.getByRole('group', { name: 'Timecode channel' })
    const radios = within(ltcGroup).getAllByRole('radio') as HTMLInputElement[]
    expect(radios.map((r) => r.value)).toEqual(['1', '2', '3', '4', '5', '6', '7', '8'])
    expect(radios.filter((r) => r.disabled).map((r) => r.value)).toEqual(['1', '2'])
    expect(within(ltcGroup).getAllByText('Program audio uses this channel.')).toHaveLength(2)
    fireEvent.click(within(ltcGroup).getByRole('radio', { name: /Channel 3/ }))
    const save = screen.getByRole('button', { name: 'Save routing' })
    expect(save).not.toBeDisabled()
    fireEvent.click(save)

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ ltcChannel: 3 })
    expect(sentPayload).not.toHaveProperty('outputLatency')
  })

  it('loads role and zone from the payload', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig({ role: 'zone', zone: 'lobby' }))
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByRole('button', { name: 'Zone', pressed: true })).toBeInTheDocument())
    expect(screen.getByLabelText('Zone')).toHaveValue('lobby')
  })

  it('sends zone when saving with role zone', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig())
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: unknown = null
    stubs.putAudioNode = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig({ role: 'zone', zone: 'lobby' }))
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Zone' }))
    fireEvent.change(await screen.findByLabelText('Zone'), { target: { value: 'lobby' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ role: 'zone', zone: 'lobby' })
  })

  it('omits zone when saving with role program', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig({ role: 'program+ltc' }))
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: unknown = null
    stubs.putAudioNode = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig({ role: 'program' }))
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Program' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ role: 'program' })
    expect(sentPayload).not.toHaveProperty('zone')
  })

  it('loads sink backend and PipeWire target node from the payload, and lets an operator change them', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig({ sinkBackend: 'pipewiresink', pipewireTargetNode: 'alsa_output.usb-Focusrite' }))
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: unknown = null
    stubs.putAudioNode = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig({ sinkBackend: 'pipewiresink', pipewireTargetNode: 'alsa_output.usb-Scarlett' }))
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByRole('button', { name: 'PipeWire', pressed: true })).toBeInTheDocument())
    expect(screen.getByLabelText('Audio interface')).toHaveValue('alsa_output.usb-Focusrite')

    fireEvent.change(screen.getByLabelText('Audio interface'), { target: { value: 'alsa_output.usb-Scarlett' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ sinkBackend: 'pipewiresink', pipewireTargetNode: 'alsa_output.usb-Scarlett' })
  })

  it('preserves sink backend and PipeWire target node on a save that only changes the route', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig({ sinkBackend: 'pipewiresink', pipewireTargetNode: 'alsa_output.usb-Focusrite' }))
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: unknown = null
    stubs.putAudioNode = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig({ sinkBackend: 'pipewiresink', pipewireTargetNode: 'alsa_output.usb-Focusrite' }))
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    // An operator editing only the channel layout, never touching the
    // backend controls at all: this is the surface's own "audio node set"
    // defect, fixed by carrying the loaded payload's
    // sinkBackend/pipewireTargetNode forward rather than rebuilding the PUT
    // body from scratch.
    fireEvent.change(screen.getByLabelText('Program channels'), { target: { value: '1' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ sinkBackend: 'pipewiresink', pipewireTargetNode: 'alsa_output.usb-Focusrite' })
  })

  it('defaults a legacy node with no stored role to program+ltc on save', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig())
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: unknown = null
    stubs.putAudioNode = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig())
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    const channelsInput = screen.getByLabelText('Program channels')
    fireEvent.change(channelsInput, { target: { value: '2, 1' } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save routing' })).not.toBeDisabled())
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ role: 'program+ltc' })
    expect(sentPayload).not.toHaveProperty('zone')
  })

  it('loads a measured output latency from the payload', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () =>
      Promise.resolve(
        nodeConfig({
          outputLatency: {
            valueUs: 55997,
            method: 'loopback',
            measuredAt: '2026-09-11T02:00:00Z',
            reference: 'MOTU M4 loopback capture',
            confidence: 'high',
            configuration: 'PipeWire quantum 1024, 48000 Hz',
          },
        }),
      )
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByRole('button', { name: 'Loopback', pressed: true })).toBeInTheDocument())
    expect(screen.getByLabelText('Value (microseconds)')).toHaveValue('55997')
    expect(screen.getByLabelText('Configuration')).toHaveValue('PipeWire quantum 1024, 48000 Hz')
  })

  it('omits outputLatency when saving with method unmeasured', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig())
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: unknown = null
    stubs.putAudioNode = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig())
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    const channelsInput = screen.getByLabelText('Program channels')
    fireEvent.change(channelsInput, { target: { value: '2, 1' } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save routing' })).not.toBeDisabled())
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).not.toHaveProperty('outputLatency')
  })

  it('sends a fully provenanced measured output latency, and blocks save until every field is filled', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig())
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: unknown = null
    stubs.putAudioNode = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig())
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Loopback' }))
    // Every provenance field is required together: the button stays
    // disabled until the last one is filled.
    fireEvent.change(await screen.findByLabelText('Value (microseconds)'), { target: { value: '55997' } })
    expect(screen.getByRole('button', { name: 'Save routing' })).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Measured at'), { target: { value: '2026-09-11T02:00:00Z' } })
    fireEvent.change(screen.getByLabelText('Reference'), { target: { value: 'MOTU M4 loopback capture' } })
    fireEvent.change(screen.getByLabelText('Confidence'), { target: { value: 'high' } })
    expect(screen.getByRole('button', { name: 'Save routing' })).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Configuration'), { target: { value: 'PipeWire quantum 1024, 48000 Hz' } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save routing' })).not.toBeDisabled())

    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({
      outputLatency: {
        valueUs: 55997,
        method: 'loopback',
        measuredAt: '2026-09-11T02:00:00Z',
        reference: 'MOTU M4 loopback capture',
        confidence: 'high',
        configuration: 'PipeWire quantum 1024, 48000 Hz',
      },
    })
  })

  it('blocks save on an empty Value field rather than treating it as zero', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig())
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Loopback' }))
    fireEvent.change(await screen.findByLabelText('Measured at'), { target: { value: '2026-09-11T02:00:00Z' } })
    fireEvent.change(screen.getByLabelText('Reference'), { target: { value: 'MOTU M4 loopback capture' } })
    fireEvent.change(screen.getByLabelText('Confidence'), { target: { value: 'high' } })
    fireEvent.change(screen.getByLabelText('Configuration'), { target: { value: 'PipeWire quantum 1024, 48000 Hz' } })
    // Value (microseconds) was never typed into: it stays empty.
    expect(screen.getByRole('button', { name: 'Save routing' })).toBeDisabled()
  })

  it('carries a stored measured output latency forward across a save that changes an unrelated field', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () =>
      Promise.resolve(
        nodeConfig({
          outputLatency: {
            valueUs: 55997,
            method: 'loopback',
            measuredAt: '2026-09-11T02:00:00Z',
            reference: 'MOTU M4 loopback capture',
            confidence: 'high',
            configuration: 'PipeWire quantum 1024, 48000 Hz',
          },
        }),
      )
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    let sentPayload: unknown = null
    stubs.putAudioNode = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeConfig())
    }

    renderAt('/settings/node-routing', { nodes: [] })

    await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
    const channelsInput = screen.getByLabelText('Program channels')
    fireEvent.change(channelsInput, { target: { value: '2, 1' } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save routing' })).not.toBeDisabled())
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({
      outputLatency: {
        valueUs: 55997,
        method: 'loopback',
        measuredAt: '2026-09-11T02:00:00Z',
        reference: 'MOTU M4 loopback capture',
        confidence: 'high',
        configuration: 'PipeWire quantum 1024, 48000 Hz',
      },
    })
  })

  describe('deleting audio settings', () => {
    function twoNodes() {
      stubs.listConfigObjects = (kind: string) =>
        kind === 'audio.node'
          ? Promise.resolve({
              serverTime: '2026-08-30T21:00:00Z',
              kind: 'audio.node',
              objects: [
                { id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' },
                { id: 'audio-node-02', label: 'hw:CARD=USB,DEV=1', show: '', currentRevision: 1, updatedAt: '2026-08-30T18:00:00Z' },
              ],
            })
          : Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind, objects: [] })
      stubs.getAudioNode = () => Promise.resolve(nodeConfig())
      stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    }

    const preview = (nodeId: string, overrides: Record<string, unknown> = {}) => ({
      serverTime: '2026-08-30T21:00:00Z',
      nodeId,
      fingerprint: 'fp-1',
      summary: `Deleting the audio settings of ${nodeId} removes 1 item and changes 0 others.`,
      blockedReason: '',
      objects: [{ kind: 'audio.node', id: nodeId, name: nodeId, show: '', outcome: 'deleted', loses: ['The audio settings are deleted.'], after: [] }],
      showsWithoutAudioNode: [],
      ...overrides,
    })
    const typeId = async () => {
      fireEvent.change(screen.getByLabelText('Type audio-node-01 to confirm'), { target: { value: 'audio-node-01' } })
      await screen.findByText('The audio settings are deleted.')
    }

    beforeEach(() => {
      stubs.previewAudioNodeDelete = (nodeId: string) => Promise.resolve(preview(nodeId))
    })

    function oneNode() {
      stubs.listConfigObjects = () =>
        Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
      stubs.getAudioNode = () => Promise.resolve(nodeConfig())
      stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
    }

    it('is inert until the node id is typed exactly, then deletes and the node leaves the list', async () => {
      oneNode()
      renderAt('/settings/node-routing', { nodes: [] })

      await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
      const deleteButton = screen.getByRole('button', { name: 'Delete audio settings' })
      expect(deleteButton).toBeDisabled()

      const deleteSpy = vi.fn(() => Promise.resolve())
      stubs.deleteAudioNode = deleteSpy
      await typeId()
      expect(deleteButton).not.toBeDisabled()
      fireEvent.click(deleteButton)

      await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('audio-node-01', 'fp-1'))
      await waitFor(() => expect(screen.queryByRole('combobox', { name: 'Audio node' })).not.toBeInTheDocument())
      expect(screen.getByText('No node reports audio outputs, and none has audio routing saved.')).toBeInTheDocument()
    })

    it('renders the coordinator’s refusal verbatim and keeps the node open when the delete is refused', async () => {
      oneNode()
      stubs.deleteAudioNode = () => Promise.reject(new ApiError('audio-node-01 is targeted by a show action.', 409))
      const load = vi.fn((nodeId: string) => Promise.resolve(preview(nodeId)))
      stubs.previewAudioNodeDelete = load
      renderAt('/settings/node-routing', { nodes: [] })

      await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
      await typeId()
      fireEvent.click(screen.getByRole('button', { name: 'Delete audio settings' }))
      expect(await screen.findByText('audio-node-01 is targeted by a show action.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Save routing' })).toBeInTheDocument()
      expect(load).toHaveBeenCalledTimes(2)
    })

    it('reads the audio preview, never the node one, and shows the empty and no-audio lines', async () => {
      oneNode()
      const audio = vi.fn((nodeId: string) =>
        Promise.resolve(preview(nodeId, { showsWithoutAudioNode: [{ id: 'xmas', name: 'Christmas', summary: 'This show is left with no audio node set.' }] })),
      )
      const whole = vi.fn(() => new Promise(() => {}))
      stubs.previewAudioNodeDelete = audio
      stubs.previewNodeDelete = whole
      renderAt('/settings/node-routing', { nodes: [] })

      await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
      expect(audio).not.toHaveBeenCalled()
      await typeId()
      expect(audio).toHaveBeenCalledWith('audio-node-01')
      expect(whole).not.toHaveBeenCalled()
      expect(screen.getByText('Nothing else names this node for audio.')).toBeInTheDocument()
      expect(screen.getByText('This show is left with no audio node set.')).toBeInTheDocument()
    })

    it('stays disabled while the list is loading and after a failed read', async () => {
      oneNode()
      let fail: (err: unknown) => void = () => {}
      stubs.previewAudioNodeDelete = () => new Promise((_resolve, reject) => (fail = reject))
      renderAt('/settings/node-routing', { nodes: [] })

      await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type audio-node-01 to confirm'), { target: { value: 'audio-node-01' } })
      expect(screen.getByRole('button', { name: 'Delete audio settings' })).toBeDisabled()
      act(() => fail(new ApiError('The list could not be built.', 500)))
      expect(await screen.findByText('The list could not be built.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Delete audio settings' })).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    })

    it('reads the audio list again on Retry', async () => {
      oneNode()
      stubs.previewAudioNodeDelete = vi
        .fn()
        .mockRejectedValueOnce(new ApiError('The list could not be built.', 500))
        .mockImplementation((nodeId: string) => Promise.resolve(preview(nodeId)))
      renderAt('/settings/node-routing', { nodes: [] })

      await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type audio-node-01 to confirm'), { target: { value: 'audio-node-01' } })
      fireEvent.click(await screen.findByRole('button', { name: 'Retry' }))
      expect(await screen.findByText('The audio settings are deleted.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Delete audio settings' })).not.toBeDisabled()
    })

    it('drops the deleted settings from a node that still reports audio', async () => {
      oneNode()
      stubs.deleteAudioNode = () => Promise.resolve()
      renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01', { capabilities: [{ id: 'audio.output.local', version: 1, attributes: { routes: [] } }] })] })

      await waitFor(() => expect(screen.getByRole('button', { name: 'Delete audio settings' })).toBeInTheDocument())
      await typeId()
      stubs.getAudioNode = () => notConfigured('Nothing is saved for audio.node "audio-node-01" yet.')
      fireEvent.click(screen.getByRole('button', { name: 'Delete audio settings' }))
      expect(await screen.findByText(/Audio routing for audio-node-01 is not configured/)).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Delete audio settings' })).not.toBeInTheDocument()
    })

    it('is disabled without config:write, however it is typed', async () => {
      oneNode()
      renderAt('/settings/node-routing', { nodes: [], session: signedIn([]) } as unknown as Partial<Model>)

      await waitFor(() => expect(screen.getByText(/Routing check passed|Routing check failed/)).toBeInTheDocument())
      fireEvent.change(screen.getByLabelText('Type audio-node-01 to confirm'), { target: { value: 'audio-node-01' } })
      expect(screen.getByRole('button', { name: 'Delete audio settings' })).toBeDisabled()
    })

    it('switching to a different node clears the refusal and the typed confirm text', async () => {
      twoNodes()
      stubs.deleteAudioNode = () => Promise.reject(new ApiError('audio-node-01 is targeted by a show action.', 409))
      renderAt('/settings/node-routing', { nodes: [] })

      await waitFor(() => expect(screen.getByText(/Routing check passed/)).toBeInTheDocument())
      await typeId()
      fireEvent.click(screen.getByRole('button', { name: 'Delete audio settings' }))
      expect(await screen.findByText('audio-node-01 is targeted by a show action.')).toBeInTheDocument()

      fireEvent.change(screen.getByRole('combobox', { name: 'Audio node' }), { target: { value: 'audio-node-02' } })
      await waitFor(() => expect(screen.getByLabelText('Type audio-node-02 to confirm')).toBeInTheDocument())
      expect(screen.queryByText('audio-node-01 is targeted by a show action.')).not.toBeInTheDocument()
      expect(screen.getByLabelText('Type audio-node-02 to confirm')).toHaveValue('')
      expect(screen.getByRole('button', { name: 'Delete audio settings' })).toBeDisabled()
    })
  })
})

describe('Settings › Node routing › choices from the node', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    stubs.getAudioRoutingChoices = () => new Promise(() => {})
  })

  const M4 = 'alsa_output.usb-MOTU_M4-00.pro-output-0'

  function stored(payload: Record<string, unknown>) {
    return {
      serverTime: '2026-09-28T21:00:00Z',
      kind: 'audio.node',
      id: 'audio-node-01',
      revision: 4,
      payload: { outputLatency: { method: 'unmeasured' }, ...payload },
      updatedAt: '2026-09-28T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'admin',
      source: 'api',
    }
  }

  const m4Route = {
    route: M4,
    interface: M4,
    source: 'pipewire',
    channels: 4,
    channelBasis: 'inventory',
    ltcCapable: true,
    programGroups: [
      { channels: [1, 2], ltcChannels: [3, 4], conflicts: [{ channel: 1, reason: 'Channel 1 carries program audio.' }, { channel: 2, reason: 'Channel 2 carries program audio.' }] },
      { channels: [3, 4], ltcChannels: [1, 2], conflicts: [{ channel: 3, reason: 'Channel 3 carries program audio.' }, { channel: 4, reason: 'Channel 4 carries program audio.' }] },
    ],
  }

  function choices(overrides: Record<string, unknown> = {}) {
    return {
      serverTime: '2026-09-28T21:00:00Z',
      nodeId: 'audio-node-01',
      discovery: 'available',
      manualEntry: { allowed: true },
      ltc: { available: true },
      routes: [m4Route],
      ...overrides,
    }
  }

  function reportingNode(routes: string[]) {
    const none = { signal: '', value: null, unit: null, state: 'not_collected', reason: null, observedAt: null, collectedAt: null, source: '', quality: 'direct', validForSeconds: null }
    return {
      nodeId: 'audio-node-01', label: null, platform: null, agentVersion: null, bootId: null, startedAt: null,
      firstSeenAt: '2026-09-28T00:00:00Z', updatedAt: '2026-09-28T00:00:00Z',
      capabilities: [{ id: 'audio.output.local', attributes: { routes } }],
      controlPlane: { state: 'online', reason: '' },
      evidence: { hello: { ...none, signal: 'node.hello', state: 'current', source: 'mqtt' }, lastWill: none, heartbeat: none },
      declaration: {} as never, render: [], audio: [], clock: [], fppConnect: [],
    }
  }

  function setUp(payload: Record<string, unknown>, choiceBody: unknown) {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-09-28T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: M4, show: '', currentRevision: 4, updatedAt: '2026-09-28T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(stored(payload))
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-28T21:00:00Z', kind: 'audio.node', revisions: [] })
    stubs.getAudioRoutingChoices = () => (choiceBody instanceof Error ? Promise.reject(choiceBody) : Promise.resolve(choiceBody))
  }

  it('names an output by its short name and keeps the full device string as the title', async () => {
    setUp({ programRoute: M4, programChannels: [1, 2] }, choices({ routes: [{ ...m4Route, shortName: 'M4' }] }))
    renderAt('/settings/node-routing', { nodes: [] })
    const option = await screen.findByRole('option', { name: 'M4, 4 channels' })
    expect(option).toHaveAttribute('title', M4)
    expect(option).toHaveValue(M4)
  })

  it('names an output by its full device string when the node reports no short name', async () => {
    setUp({ programRoute: M4, programChannels: [1, 2] }, choices())
    renderAt('/settings/node-routing', { nodes: [] })
    expect(await screen.findByRole('option', { name: `${M4}, 4 channels` })).toBeInTheDocument()
  })

  it('offers program groups and only the LTC channels the chosen group leaves free, then saves the choice', async () => {
    setUp(
      { programRoute: M4, ltcRoute: M4, programChannels: [1, 2], ltcChannel: 3 },
      choices({ current: { programRoute: M4, programChannels: [1, 2], ltcChannel: 3, offered: true } }),
    )
    let sent: Record<string, unknown> | null = null
    stubs.putAudioNode = (_id: string, payload: Record<string, unknown>) => {
      sent = payload
      return Promise.resolve(stored(payload))
    }
    renderAt('/settings/node-routing', { nodes: [] })

    const first = await screen.findByRole('radio', { name: /Channels 1 and 2/ })
    expect(first).toBeChecked()
    expect(screen.queryByRole('textbox', { name: 'Program channels' })).not.toBeInTheDocument()
    const ltcRadios = () => within(screen.getByRole('group', { name: 'Timecode channel' })).getAllByRole('radio') as HTMLInputElement[]
    expect(ltcRadios().map((r) => r.value)).toEqual(['1', '2', '3', '4'])
    expect(ltcRadios().filter((r) => r.disabled).map((r) => r.value)).toEqual(['1', '2'])
    expect(ltcRadios().find((r) => r.checked)?.value).toBe('3')

    fireEvent.click(screen.getByRole('radio', { name: /Channels 3 and 4/ }))
    expect(ltcRadios().filter((r) => r.disabled).map((r) => r.value)).toEqual(['3', '4'])
    expect(ltcRadios().some((r) => r.checked)).toBe(false)
    const save = screen.getByRole('button', { name: 'Save routing' })
    expect(save).toBeDisabled()
    expect(save).toHaveAttribute('title', 'Choose a timecode channel from the ones offered.')

    fireEvent.click(ltcRadios()[0]!)
    expect(save).not.toBeDisabled()
    fireEvent.click(save)
    await waitFor(() => expect(sent).not.toBeNull())
    expect(sent).toMatchObject({ programRoute: M4, programChannels: [3, 4], ltcRoute: M4, ltcChannel: 1 })
  })

  it('supports a program-only node and says why timecode is not offered', async () => {
    const pch = {
      route: 'hw:CARD=PCH,DEV=0', interface: 'hw:CARD=PCH', source: 'alsa', channels: 2, channelBasis: 'atLeast', ltcCapable: false,
      ltcReason: 'This output has no spare channel for timecode. Choose program only, or pick an output with three or more channels.',
      programGroups: [{ channels: [1, 2], ltcChannels: [], conflicts: [] }],
    }
    setUp(
      { programRoute: 'hw:CARD=PCH,DEV=0', programChannels: [1, 2], role: 'program' },
      choices({ routes: [pch], ltc: { available: false, reason: 'No output on this node has a spare channel for timecode. Choose program only.' } }),
    )
    let sent: Record<string, unknown> | null = null
    stubs.putAudioNode = (_id: string, payload: Record<string, unknown>) => {
      sent = payload
      return Promise.resolve(stored(payload))
    }
    renderAt('/settings/node-routing', { nodes: [] })

    await screen.findByRole('radio', { name: /Channels 1 and 2/ })
    expect(screen.getByRole('option', { name: 'hw:CARD=PCH,DEV=0, at least 2 channels' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'On' })).toBeDisabled()
    expect(screen.getByText('No output on this node has a spare channel for timecode. Choose program only.')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Program' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    await waitFor(() => expect(sent).not.toBeNull())
    expect(sent).toMatchObject({ programRoute: 'hw:CARD=PCH,DEV=0', programChannels: [1, 2] })
    expect(sent).not.toHaveProperty('ltcChannel')
  })

  it('plays a chosen PipeWire output through PipeWire aimed at that output', async () => {
    const PCH = 'hw:CARD=PCH,DEV=0'
    const pch = { route: PCH, interface: 'hw:CARD=PCH', source: 'alsa', channels: 2, channelBasis: 'atLeast', ltcCapable: false, programGroups: [{ channels: [1, 2], ltcChannels: [], conflicts: [] }] }
    setUp(
      { programRoute: PCH, programChannels: [1, 2], role: 'program' },
      choices({ routes: [pch, m4Route], current: { programRoute: PCH, programChannels: [1, 2], offered: true } }),
    )
    const sent: Record<string, unknown>[] = []
    stubs.putAudioNode = (_id: string, payload: Record<string, unknown>) => {
      sent.push(payload)
      return Promise.resolve(stored(payload))
    }
    renderAt('/settings/node-routing', { nodes: [] })

    const output = await screen.findByRole('combobox', { name: 'Output' })
    fireEvent.change(output, { target: { value: M4 } })
    fireEvent.click(screen.getByRole('radio', { name: /Channels 1 and 2/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    await waitFor(() => expect(sent).toHaveLength(1))
    expect(sent[0]).toMatchObject({ programRoute: M4, sinkBackend: 'pipewiresink', pipewireTargetNode: M4 })
  })

  it('plays a chosen ALSA output through ALSA and drops a PipeWire target', async () => {
    const PCH = 'hw:CARD=PCH,DEV=0'
    const pch = { route: PCH, interface: 'hw:CARD=PCH', source: 'alsa', channels: 2, channelBasis: 'atLeast', ltcCapable: false, programGroups: [{ channels: [1, 2], ltcChannels: [], conflicts: [] }] }
    setUp(
      { programRoute: M4, programChannels: [1, 2], role: 'program', sinkBackend: 'pipewiresink', pipewireTargetNode: M4 },
      choices({ routes: [pch, m4Route], current: { programRoute: M4, programChannels: [1, 2], offered: true } }),
    )
    let sent: Record<string, unknown> | null = null
    stubs.putAudioNode = (_id: string, payload: Record<string, unknown>) => {
      sent = payload
      return Promise.resolve(stored(payload))
    }
    renderAt('/settings/node-routing', { nodes: [] })

    fireEvent.change(await screen.findByRole('combobox', { name: 'Output' }), { target: { value: PCH } })
    fireEvent.click(screen.getByRole('radio', { name: /Channels 1 and 2/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    await waitFor(() => expect(sent).not.toBeNull())
    expect(sent).toMatchObject({ programRoute: PCH, sinkBackend: 'alsasink' })
    expect(sent).not.toHaveProperty('pipewireTargetNode')
  })

  it('picks the PipeWire target node from the outputs the node reports, keeping a saved one it no longer reports', async () => {
    const OLD = 'alsa_output.usb-Old-00.pro-output-0'
    setUp(
      { programRoute: M4, programChannels: [1, 2], role: 'program', sinkBackend: 'pipewiresink', pipewireTargetNode: OLD },
      choices({ routes: [{ ...m4Route, shortName: 'M4' }], current: { programRoute: M4, programChannels: [1, 2], offered: true } }),
    )
    let sent: Record<string, unknown> | null = null
    stubs.putAudioNode = (_id: string, payload: Record<string, unknown>) => {
      sent = payload
      return Promise.resolve(stored(payload))
    }
    renderAt('/settings/node-routing', { nodes: [] })

    const target = (await screen.findByRole('combobox', { name: 'Audio interface' })) as HTMLSelectElement
    expect(target.value).toBe(OLD)
    expect(Array.from(target.options).map((o) => o.textContent)).toEqual(["PipeWire's default output", `${OLD}, no longer reported by this node`, 'M4'])

    fireEvent.change(target, { target: { value: M4 } })
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    await waitFor(() => expect(sent).not.toBeNull())
    expect(sent).toMatchObject({ sinkBackend: 'pipewiresink', pipewireTargetNode: M4 })
  })

  it('sets up the first routing for a node that reports audio outputs but has none saved', async () => {
    stubs.listConfigObjects = (kind: string) => Promise.resolve({ serverTime: '2026-09-28T21:00:00Z', kind, objects: [] })
    let sent: Record<string, unknown> | null = null
    stubs.getAudioNode = () => (sent === null ? notConfigured('Nothing is saved for audio.node "audio-node-01" yet. Save one to create it.') : Promise.resolve(stored(sent)))
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-28T21:00:00Z', kind: 'audio.node', revisions: [] })
    stubs.getAudioRoutingChoices = () => Promise.resolve(choices({ routes: [{ ...m4Route, shortName: 'M4' }] }))
    stubs.putAudioNode = (_id: string, payload: Record<string, unknown>) => {
      sent = payload
      return Promise.resolve(stored(payload))
    }
    renderAt('/settings/node-routing', { nodes: [reportingNode([M4])] } as unknown as Partial<Model>)

    expect(await screen.findByRole('option', { name: 'audio-node-01, not set up' })).toBeInTheDocument()
    expect(await screen.findByText(/Audio routing for audio-node-01 is not configured/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Delete audio settings' })).not.toBeInTheDocument()

    fireEvent.change(await screen.findByRole('combobox', { name: 'Output' }), { target: { value: M4 } })
    fireEvent.click(screen.getByRole('radio', { name: /Channels 1 and 2/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Program' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    await waitFor(() => expect(sent).not.toBeNull())
    expect(sent).toMatchObject({ programRoute: M4, programChannels: [1, 2], role: 'program', sinkBackend: 'pipewiresink', pipewireTargetNode: M4 })
    expect(await screen.findByRole('option', { name: /^audio-node-01, / })).toBeInTheDocument()
  })

  it('explains stale discovery and keeps the manual fields, with no choices offered', async () => {
    setUp(
      { programRoute: M4, programChannels: [1, 2] },
      choices({ discovery: 'stale', reason: 'This node is offline, so its outputs may have changed. Bring the node online to choose from its outputs.', routes: [], ltc: { available: false } }),
    )
    renderAt('/settings/node-routing', { nodes: [] })

    expect(await screen.findByText(/This node is offline, so its outputs may have changed/)).toBeInTheDocument()
    expect(screen.queryByRole('radio')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'From the node' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Program channels')).toHaveValue('1, 2')
    expect(screen.getByRole('button', { name: 'Check again' })).toBeInTheDocument()
  })

  it('opens a saved placement the node does not offer in manual entry, unchanged, and can switch to the choices', async () => {
    setUp(
      { programRoute: M4, programChannels: [2, 3] },
      choices({ current: { programRoute: M4, programChannels: [2, 3], offered: false, reason: 'The saved channels are not among this output\'s choices and stay in use as saved. Pick a choice, or keep them through manual entry.' } }),
    )
    renderAt('/settings/node-routing', { nodes: [] })

    expect(await screen.findByText(/stay in use as saved/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Manual entry', pressed: true })).toBeInTheDocument()
    expect(screen.getByLabelText('Program channels')).toHaveValue('2, 3')
    expect(screen.getByRole('button', { name: 'Save routing' })).toBeDisabled()

    fireEvent.click(screen.getByRole('button', { name: 'From the node' }))
    expect(await screen.findByRole('radio', { name: /Channels 1 and 2/ })).not.toBeChecked()
    expect(screen.getByRole('button', { name: 'Save routing' })).toHaveAttribute('title', 'Choose the program channels.')
  })

  it('falls back to manual entry when the choices cannot be read', async () => {
    setUp({ programRoute: M4, programChannels: [1, 2] }, new ApiError('The coordinator could not answer.', 500, 'https://showmesh.dev/problems/internal'))
    renderAt('/settings/node-routing', { nodes: [] })

    expect(await screen.findByText(/Enter channels manually below/)).toBeInTheDocument()
    expect(screen.getByLabelText('Program channels')).toHaveValue('1, 2')
  })

  it('suggests manual entry after a failed read only when the session can save', async () => {
    setUp({ programRoute: M4, programChannels: [1, 2] }, new ApiError('You do not have permission to read this.', 403, 'https://showmesh.dev/problems/forbidden'))
    renderAt('/settings/node-routing', { nodes: [] })
    expect(await screen.findByText('You do not have permission to read this.')).toBeInTheDocument()
    expect(screen.queryByText(/Enter channels manually/)).not.toBeInTheDocument()

    cleanup()
    setUp({ programRoute: M4, programChannels: [1, 2] }, new ApiError('The coordinator could not answer.', 500, 'https://showmesh.dev/problems/internal'))
    renderAt('/settings/node-routing', { nodes: [], session: signedIn(['observation:read']) })
    expect(await screen.findByText(/The coordinator could not answer/)).toBeInTheDocument()
    expect(screen.queryByText(/Enter channels manually/)).not.toBeInTheDocument()
  })

  it('keeps a saved output the node no longer reports selected in manual entry, and a save of other fields keeps it', async () => {
    const OLD = 'hw:CARD=USB,DEV=0'
    setUp(
      { programRoute: OLD, programChannels: [1, 2] },
      choices({ current: { programRoute: OLD, programChannels: [1, 2], offered: false, reason: `This node no longer reports ${OLD}. The saved channels stay in use as saved.` } }),
    )
    let sent: Record<string, unknown> | null = null
    stubs.putAudioNode = (_id: string, payload: Record<string, unknown>) => {
      sent = payload
      return Promise.resolve(stored(payload))
    }
    renderAt('/settings/node-routing', { nodes: [reportingNode([M4])] } as unknown as Partial<Model>)

    expect(await screen.findByText(/no longer reports/)).toBeInTheDocument()
    const route = screen.getByRole('combobox', { name: 'Route' }) as HTMLSelectElement
    expect(route.value).toBe(OLD)
    expect(screen.getByRole('option', { name: `${OLD}, no longer reported by this node` })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Program' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    await waitFor(() => expect(sent).not.toBeNull())
    expect(sent).toMatchObject({ programRoute: OLD, programChannels: [1, 2], role: 'program' })
  })

  it('says once, in the body and on Save, to turn LTC off or pick another pair when a pair leaves no timecode channel', async () => {
    const six = {
      ...m4Route,
      programGroups: [
        { channels: [1, 2], ltcChannels: [], conflicts: [] },
        { channels: [3, 4], ltcChannels: [1], conflicts: [] },
      ],
    }
    setUp({ programRoute: M4, ltcRoute: M4, programChannels: [3, 4], ltcChannel: 1 }, choices({ routes: [six], current: { programRoute: M4, programChannels: [3, 4], ltcChannel: 1, offered: true } }))
    renderAt('/settings/node-routing', { nodes: [] })

    fireEvent.click(await screen.findByRole('radio', { name: /Channels 1 and 2/ }))
    const message = 'No channel available for LTC. Turn LTC off or pick other program channels.'
    expect(screen.getAllByText(message)).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Save routing' })).toHaveAttribute('title', message)
  })

  it('disables manual entry and shows the reason when the server does not accept it', async () => {
    const refusal = 'This node reports no usable audio outputs, so no channels can be saved for it yet.'
    setUp(
      { programRoute: M4, programChannels: [1, 2] },
      choices({ discovery: 'absent', reason: 'This node reports no usable audio outputs. Connect the audio interface, then restart ShowMesh on the node.', routes: [], ltc: { available: false }, manualEntry: { allowed: false, reason: refusal } }),
    )
    renderAt('/settings/node-routing', { nodes: [] })

    expect(await screen.findByText(refusal)).toBeInTheDocument()
    expect(screen.queryByText(/Enter channels manually/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Manual entry' })).not.toBeInTheDocument()
    expect(screen.getByLabelText('Program channels')).toBeDisabled()
    expect(screen.getByLabelText('Program channels')).toHaveValue('1, 2')
    fireEvent.click(screen.getByRole('button', { name: 'Program' }))
    expect(screen.getByRole('button', { name: 'Save routing' })).toHaveAttribute('title', refusal)
  })

  it('shows a save failure and withholds save without config:write', async () => {
    setUp(
      { programRoute: M4, ltcRoute: M4, programChannels: [1, 2], ltcChannel: 3 },
      choices({ current: { programRoute: M4, programChannels: [1, 2], ltcChannel: 3, offered: true } }),
    )
    stubs.putAudioNode = () => Promise.reject(new ApiError('Channel 5 does not exist on this output, which has 4 channels. Choose a channel from 1 to 4.', 400, 'https://showmesh.dev/problems/invalid-parameter'))
    renderAt('/settings/node-routing', { nodes: [] })

    fireEvent.click(await screen.findByRole('radio', { name: /Channels 3 and 4/ }))
    fireEvent.click(within(screen.getByRole('group', { name: 'Timecode channel' })).getByRole('radio', { name: /^Channel 2/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    expect(await screen.findByText(/Channel 5 does not exist/)).toBeInTheDocument()

    stubs.putAudioNode = () => Promise.reject(new ApiError('Node audio-node-02 already sends timecode. Choose program only here, or change audio-node-02 first.', 422, 'https://showmesh.dev/problems/unprocessable'))
    fireEvent.click(screen.getByRole('button', { name: 'Save routing' }))
    expect(await screen.findByText(/audio-node-02 already sends timecode/)).toBeInTheDocument()

    cleanup()
    renderAt('/settings/node-routing', { nodes: [], session: signedIn(['observation:read']) })
    fireEvent.click(await screen.findByRole('radio', { name: /Channels 3 and 4/ }))
    expect(screen.getByRole('button', { name: 'Save routing' })).toBeDisabled()
  })
})

describe('Settings › Node routing › PTP clock', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function nodeConfig() {
    return {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'audio.node',
      id: 'audio-node-01',
      revision: 4,
      payload: {
        programRoute: 'hw:CARD=USB,DEV=0',
        programChannels: [1, 2],
        outputLatency: { method: 'unmeasured' },
      },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    }
  }

  function nodeClockConfig(
    overrides: Partial<{
      provider: 'managed' | 'external' | 'fpp'
      interface: string
      domain: number
      clientOnly: boolean
      holdoverLimitSeconds: number
      priority1: number
      hardwareTimestamping: boolean
      externalUdsAddress: string
      fppBaseUrl: string
      phcDevice: string
      revision: number
    }> = {},
  ) {
    const payload: Record<string, unknown> = {
      provider: overrides.provider ?? 'managed',
      interface: overrides.interface ?? 'eth0',
      domain: overrides.domain ?? 0,
    }
    if (overrides.clientOnly !== undefined) payload.clientOnly = overrides.clientOnly
    if (overrides.holdoverLimitSeconds !== undefined) payload.holdoverLimitSeconds = overrides.holdoverLimitSeconds
    if (overrides.priority1 !== undefined) payload.priority1 = overrides.priority1
    if (overrides.hardwareTimestamping !== undefined) payload.hardwareTimestamping = overrides.hardwareTimestamping
    if (overrides.externalUdsAddress !== undefined) payload.externalUdsAddress = overrides.externalUdsAddress
    if (overrides.fppBaseUrl !== undefined) payload.fppBaseUrl = overrides.fppBaseUrl
    if (overrides.phcDevice !== undefined) payload.phcDevice = overrides.phcDevice
    return {
      serverTime: '2026-09-12T21:00:00Z',
      kind: 'node.clock',
      id: 'audio-node-01',
      revision: overrides.revision ?? 1,
      payload,
      updatedAt: '2026-09-12T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    }
  }

  function setUpNodeRouting() {
    stubs.listConfigObjects = (kind: string) =>
      kind === 'node.clock'
        ? Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', objects: [] })
        : Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () => Promise.resolve(nodeConfig())
    stubs.getAudioNodeConfigRevisions = () => Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', revisions: [] })
  }

  function commitNewClockNodeId(id: string) {
    fireEvent.change(screen.getByLabelText('Set up a node'), { target: { value: id } })
  }

  it('renders provider-specific fields for managed and hides external/fpp fields', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig({ provider: 'managed', hardwareTimestamping: true, priority1: 128 }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('Priority1 · optional')).toBeInTheDocument())
    expect(screen.getByLabelText('Priority1 · optional')).toHaveValue('128')
    expect(screen.getByLabelText('Hardware timestamping')).toBeChecked()
    expect(screen.queryByLabelText('FPP base URL')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('PTP service socket · optional')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('PHC device · optional')).not.toBeInTheDocument()
  })

  it('shows the PHC device control for the external provider only', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig({ provider: 'managed' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('Priority1 · optional')).toBeInTheDocument())
    expect(screen.queryByLabelText('PHC device · optional')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Read from FPP' }))
    expect(screen.queryByLabelText('PHC device · optional')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: "Node PTP service" }))
    expect(screen.getByLabelText('PHC device · optional')).toBeInTheDocument()
  })

  it('switching provider hides fields for the inapplicable provider and shows the new one', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig({ provider: 'managed' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('Priority1 · optional')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Read from FPP' }))
    expect(screen.queryByLabelText('Priority1 · optional')).not.toBeInTheDocument()
    expect(screen.getByLabelText('FPP base URL')).toBeInTheDocument()
  })

  it('sets up clock settings only for a node the coordinator knows that has none yet', async () => {
    stubs.listConfigObjects = (kind: string) =>
      kind === 'node.clock'
        ? Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', objects: [{ id: 'ptp-node-01', label: 'managed', show: '', currentRevision: 1, updatedAt: '2026-09-12T18:00:00Z' }] })
        : Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [] })
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig())
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [makeNode('ptp-node-01'), makeNode('render-node-02')] })

    const setUp = (await screen.findByLabelText('Set up a node')) as HTMLSelectElement
    await waitFor(() => expect(Array.from(setUp.options).map((o) => o.value)).toEqual(['', 'render-node-02']))
    expect(screen.queryByRole('textbox', { name: /node id/i })).not.toBeInTheDocument()
  })

  it('lists and selects an existing node.clock object through listConfigObjects', async () => {
    stubs.listConfigObjects = (kind: string) =>
      kind === 'node.clock'
        ? Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', objects: [{ id: 'ptp-node-01', label: 'managed', show: '', currentRevision: 1, updatedAt: '2026-09-12T18:00:00Z' }] })
        : Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [] })
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig({ interface: 'eth7' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [] })

    const select = await screen.findByLabelText('Existing node')
    fireEvent.change(select, { target: { value: 'ptp-node-01' } })

    await waitFor(() => expect(screen.getByLabelText('Network interface')).toHaveValue('eth7'))
  })

  it('shows a create flow when no node.clock object exists, then saves the full payload', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => notConfigured('no node.clock object has ever been configured for audio-node-01')
    let sentPayload: unknown = null
    stubs.putNodeClock = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeClockConfig({ interface: 'eth1', domain: 3 }))
    }

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByText(/has no clock settings/)).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Network interface'), { target: { value: 'eth1' } })
    fireEvent.change(screen.getByLabelText('PTP domain number'), { target: { value: '3' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create clock config' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ provider: 'managed', interface: 'eth1', domain: 3 })
  })

  it('surfaces a lost create race rather than silently discarding typed values', async () => {
    setUpNodeRouting()
    let reads = 0
    stubs.getNodeClock = () => {
      reads += 1
      return reads === 1 ? notConfigured('no node.clock object has ever been configured for audio-node-01') : Promise.resolve(nodeClockConfig())
    }
    stubs.putNodeClock = () => Promise.reject(new Error('should not be called: the id was already taken'))

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByText(/has no clock settings/)).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Network interface'), { target: { value: 'eth1' } })
    fireEvent.change(screen.getByLabelText('PTP domain number'), { target: { value: '3' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create clock config' }))

    expect(await screen.findByText('Already exists')).toBeInTheDocument()
    expect(screen.getByLabelText('Network interface')).toHaveValue('eth1')
  })

  it('sends the full replacement payload on save', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig({ provider: 'external', externalUdsAddress: '/var/run/ptp/ptp4lro' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })
    let sentPayload: unknown = null
    stubs.putNodeClock = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeClockConfig({ provider: 'external', interface: 'eth2' }))
    }

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('PTP service socket · optional')).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Network interface'), { target: { value: 'eth2' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save clock config' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ provider: 'external', interface: 'eth2', externalUdsAddress: '/var/run/ptp/ptp4lro' })
  })

  it('round-trips a stored phcDevice the operator did not touch on an unrelated save', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () =>
      Promise.resolve(nodeClockConfig({ provider: 'external', externalUdsAddress: '/var/run/ptp/ptp4lro', phcDevice: '/dev/ptp0' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })
    let sentPayload: unknown = null
    stubs.putNodeClock = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeClockConfig({ provider: 'external', interface: 'eth2', phcDevice: '/dev/ptp0' }))
    }

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('PHC device · optional')).toHaveValue('/dev/ptp0'))
    fireEvent.change(screen.getByLabelText('Network interface'), { target: { value: 'eth2' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save clock config' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ provider: 'external', interface: 'eth2', phcDevice: '/dev/ptp0' })
  })

  it('saves an operator-entered phcDevice for the external provider', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig({ provider: 'external' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })
    let sentPayload: unknown = null
    stubs.putNodeClock = (_id: string, payload: unknown) => {
      sentPayload = payload
      return Promise.resolve(nodeClockConfig({ provider: 'external', phcDevice: '/dev/ptp0' }))
    }

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('PHC device · optional')).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('PHC device · optional'), { target: { value: '/dev/ptp0' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save clock config' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ provider: 'external', phcDevice: '/dev/ptp0' })
  })

  it('refuses an invalid phcDevice for the external provider, naming PHC device rather than a generic failure', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig({ provider: 'external' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })
    stubs.putNodeClock = () => Promise.reject(new Error('should not be called: invalid phcDevice must be refused client-side'))

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('PHC device · optional')).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('PHC device · optional'), { target: { value: 'eno2' } })

    expect(screen.getByText(/Clock check failed/)).toBeInTheDocument()
    expect(screen.getByText(/PHC device must match/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save clock config' })).toBeDisabled()
  })

  it('refuses a device path typed into Interface', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig({ provider: 'external' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })
    stubs.putNodeClock = () => Promise.reject(new Error('should not be called: a device path in Interface must be refused client-side'))

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('Network interface')).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Network interface'), { target: { value: '/dev/ptp0' } })

    expect(screen.getByText(/Clock check failed/)).toBeInTheDocument()
    expect(screen.getByText('Network interface takes a name such as eno2, not a device path.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save clock config' })).toBeDisabled()
  })

  it('drops phcDevice when switching an external node to managed', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () =>
      Promise.resolve(nodeClockConfig({ provider: 'external', externalUdsAddress: '/var/run/ptp/ptp4lro', phcDevice: '/dev/ptp0' }))
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })
    let sentPayload: Record<string, unknown> | null = null
    stubs.putNodeClock = (_id: string, payload: unknown) => {
      sentPayload = payload as Record<string, unknown>
      return Promise.resolve(nodeClockConfig({ provider: 'managed' }))
    }

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByLabelText('PTP service socket · optional')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'ShowMesh-managed PTP' }))
    await waitFor(() => expect(screen.getByLabelText('Priority1 · optional')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Save clock config' }))

    await waitFor(() => expect(sentPayload).not.toBeNull())
    expect(sentPayload).toMatchObject({ provider: 'managed' })
    expect(sentPayload && 'phcDevice' in sentPayload).toBe(false)
  })

  it('refuses save when holdover limit or priority1 fails the server rule, even though provider/interface/domain are valid', async () => {
    setUpNodeRouting()
    stubs.getNodeClock = () => Promise.resolve(nodeClockConfig())
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByRole('button', { name: 'Save clock config' })).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Holdover limit (seconds)'), { target: { value: 'abc' } })
    expect(screen.getByText(/Clock check failed/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save clock config' })).toBeDisabled()

    fireEvent.change(screen.getByLabelText('Holdover limit (seconds)'), { target: { value: '0' } })
    expect(screen.getByText(/Clock check failed/)).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Holdover limit (seconds)'), { target: { value: '60' } })
    fireEvent.change(screen.getByLabelText('Priority1 · optional'), { target: { value: '300' } })
    expect(screen.getByText(/Clock check failed/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save clock config' })).toBeDisabled()
  })

  it('refuses a stale save and writes nothing', async () => {
    setUpNodeRouting()
    const loaded = nodeClockConfig({ revision: 1 })
    const current = nodeClockConfig({ revision: 2, interface: 'eth9' })
    let reads = 0
    stubs.getNodeClock = () => {
      reads += 1
      return Promise.resolve(reads === 1 ? loaded : current)
    }
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-09-12T21:00:00Z', kind: 'node.clock', revisions: [] })
    let putCalled = false
    stubs.putNodeClock = () => {
      putCalled = true
      return Promise.resolve(current)
    }

    renderAt('/settings/node-routing', { nodes: [makeNode('audio-node-01')] })
    await screen.findByRole('option', { name: 'audio-node-01' })
    commitNewClockNodeId('audio-node-01')

    await waitFor(() => expect(screen.getByRole('button', { name: 'Save clock config' })).toBeInTheDocument())
    fireEvent.change(screen.getByLabelText('Network interface'), { target: { value: 'eth5' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save clock config' }))

    expect(await screen.findByText('Stale write')).toBeInTheDocument()
    expect(putCalled).toBe(false)
  })
})

describe('Settings › Mode', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('shows the in-progress warning only when the session reports a live cycle, and disables Apply when the mode is already active', async () => {
    stubs.getShowModeConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show.mode',
        revision: 2,
        payload: { mode: 'show' },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        resolumeWebSocketEffect: 'closed in show mode',
        cueActivationPin: { pinned: false, effect: 'A show.cue edit saved now applies immediately.' },
      })

    renderAt('/settings/mode', { nightSession: { state: 'live', cycle: 3 } as unknown as Model['nightSession'] })

    await waitFor(() => expect(screen.getByText('Cycle 3 is live.')).toBeInTheDocument())
    expect(screen.getByRole('button', { name: /Apply mode/ })).toBeDisabled()
  })

  it('keeps revision history in the save row, and shows none while the read has failed', async () => {
    const revisions = vi.fn(() =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show.mode',
        revisions: [{ revision: 2, active: true, createdAt: '2026-08-30T18:00:00Z', createdByPrincipalName: 'operator', note: '' }],
      }),
    )
    stubs.getShowModeConfigRevisions = revisions
    stubs.getShowModeConfig = () => Promise.reject(new ApiError('The coordinator is unreachable.', 500, 'https://showmesh.dev/problems/internal'))

    renderAt('/settings/mode')

    await waitFor(() => expect(screen.getByText('The coordinator is unreachable.')).toBeInTheDocument())
    expect(screen.queryByRole('button', { name: /Apply mode/ })).not.toBeInTheDocument()
    expect(revisions).not.toHaveBeenCalled()
    expect(screen.queryByText(/Active version/)).not.toBeInTheDocument()
    cleanup()

    stubs.getShowModeConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show.mode',
        revision: 2,
        payload: { mode: 'show' },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'operator',
        source: 'api',
        resolumeWebSocketEffect: 'closed in show mode',
        cueActivationPin: { pinned: false, effect: 'A show.cue edit saved now applies immediately.' },
      })
    renderAt('/settings/mode')

    const apply = await screen.findByRole('button', { name: /Apply mode/ })
    await waitFor(() => expect(within(apply.parentElement as HTMLElement).getByText(/Active version/)).toBeInTheDocument())
  })

  it('selects a mode with the radio cards and applies the chosen one', async () => {
    const loaded = {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'show.mode',
      revision: 2,
      payload: { mode: 'show' },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'operator',
      source: 'api',
      resolumeWebSocketEffect: 'closed in show mode',
      cueActivationPin: { pinned: false, effect: 'A show.cue edit saved now applies immediately.' },
    }
    const put = vi.fn<(body: unknown) => Promise<unknown>>(() => Promise.resolve({ ...loaded, revision: 3, payload: { mode: 'program' } }))
    stubs.getShowModeConfig = () => Promise.resolve(loaded)
    stubs.putShowModeConfig = put as unknown as typeof stubs.putShowModeConfig

    renderAt('/settings/mode', { nightSession: null })

    const show = await screen.findByRole('radio', { name: /Show mode/ })
    const program = screen.getByRole('radio', { name: /Program mode/ })
    expect(show).toBeChecked()
    expect(program).not.toBeChecked()
    fireEvent.click(program)
    expect(program).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: /Apply mode/ }))

    await waitFor(() => expect(put).toHaveBeenCalledTimes(1))
    expect(put).toHaveBeenCalledWith({ mode: 'program' })
  })

  it('seeds the night session itself, because the model only ever gets one from a stream frame', async () => {
    stubs.getShowModeConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show.mode',
        revision: 6,
        payload: { mode: 'show' },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'operator',
        source: 'api',
        resolumeWebSocketEffect: 'The Resolume WebSocket stays connected in show mode.',
        cueActivationPin: { pinned: false, effect: 'A show.cue edit saved now applies immediately.' },
      })
    stubs.getCurrentNightSession = () => Promise.resolve({ session: { state: 'live', cycle: 3 } })

    renderAt('/settings/mode', { nightSession: null })

    await waitFor(() => expect(screen.getByText('Cycle 3 is live.')).toBeInTheDocument())
  })

  it('renders no in-progress warning when the session reports no live cycle', async () => {
    stubs.getCurrentNightSession = () => new Promise(() => {})
    stubs.getShowModeConfig = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'show.mode',
        revision: 2,
        payload: { mode: 'program' },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
        resolumeWebSocketEffect: 'held open in program mode',
        cueActivationPin: { pinned: false, effect: 'A show.cue edit saved now applies immediately.' },
      })

    renderAt('/settings/mode', { nightSession: null })

    await waitFor(() => expect(screen.getByRole('radio', { name: /Program mode/ })).toBeInTheDocument())
    expect(screen.queryByText(/is live\./)).not.toBeInTheDocument()
  })

  it('refuses a stale save and writes nothing', async () => {
    let putCalled = false
    const loaded = {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'show.mode',
      revision: 2,
      payload: { mode: 'show' },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
      resolumeWebSocketEffect: 'closed in show mode',
      cueActivationPin: { pinned: false, effect: 'A show.cue edit saved now applies immediately.' },
    }
    const current = { ...loaded, revision: 3, createdByPrincipalName: 'someone-else', updatedAt: '2026-08-30T19:00:00Z' }
    let reads = 0
    stubs.getShowModeConfig = () => {
      reads += 1
      return Promise.resolve(reads === 1 ? loaded : current)
    }
    stubs.putShowModeConfig = () => {
      putCalled = true
      return Promise.resolve(current)
    }

    renderAt('/settings/mode', { nightSession: null })

    const programOption = await screen.findByRole('radio', { name: /Program mode/ })
    fireEvent.click(programOption)
    fireEvent.click(screen.getByRole('button', { name: /Apply mode/ }))

    expect(await screen.findByText('Stale write')).toBeInTheDocument()
    expect(putCalled).toBe(false)
  })

})

describe('RevisionHistory, shared across editors', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  function assetsSettingsConfig() {
    return {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'assets.settings',
      revision: 2,
      payload: { contentBaseUrl: '', maxUploadBytes: 500000000, syncIntervalSeconds: 900, inventoryIntervalSeconds: 3600 },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    }
  }

  function audioSettingsConfig() {
    return {
      serverTime: '2026-08-30T21:00:00Z',
      kind: 'audio.settings',
      revision: 1,
      payload: {
        driftIgnoreThresholdMs: 40,
        defaultFadeCurve: 'linear',
        defaultFadeDurationMs: 1500,
        defaultMaxBackgroundGainDb: -6,
        duckTargetGainDb: -18,
        duckFadeDurationMs: 250,
        duckRestoreFadeDurationMs: 1200,
        ltcFrameRate: '30',
        ltcDefaultStartOffset: '00:00:00:00',
        scheduledStartDeliveryBoundMs: 2000,
        scheduledStartMarginMs: 1000,
        multisyncFallbackWindowMs: 1500,
        multisyncStartLeadMs: 100,
      },
      updatedAt: '2026-08-30T18:00:00Z',
      createdByPrincipalId: 'p1',
      createdByPrincipalName: 'erbartos',
      source: 'api',
    }
  }

  it('renders the compact active-revision summary, not a list heading, on Content delivery', async () => {
    stubs.getAssetsSettingsConfig = () => Promise.resolve(assetsSettingsConfig())
    stubs.listAssets = () => Promise.resolve({ assets: [] })
    stubs.getAssetsSettingsConfigRevisions = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'assets.settings',
        revisions: [
          { revision: 2, createdAt: '2026-08-30T18:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: 'raised max upload size', active: true },
          { revision: 1, createdAt: '2026-08-20T14:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: '', active: false },
        ],
      })

    renderAt('/settings/delivery')

    const summary = await screen.findByText(/Active version/, { selector: 'p' })
    expect(summary).toBeInTheDocument()
    expect(within(summary).getByText('2')).toBeInTheDocument()
    expect(within(summary).getByText(/erbartos/)).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'History' })).not.toBeInTheDocument()
    expect(screen.queryByText('Active · 2')).not.toBeInTheDocument()
    expect(screen.queryByText(/raised max upload size/)).not.toBeInTheDocument()
  })

  it('renders an empty history as a settled fact, not a read failure, on Audio defaults', async () => {
    stubs.getAudioSettingsConfig = () => Promise.resolve(audioSettingsConfig())
    stubs.getAudioSettingsConfigRevisions = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.settings', revisions: [] })

    renderAt('/settings/audio-defaults')

    await waitFor(() => expect(screen.getByText('linear')).toBeInTheDocument())
    expect(await screen.findByText('No earlier versions.')).toBeInTheDocument()
    expect(screen.queryByText('History could not be read.')).not.toBeInTheDocument()
  })

  it('names which node substituted which audio field on Audio defaults', async () => {
    stubs.getAudioSettingsConfig = () => Promise.resolve(audioSettingsConfig())
    stubs.getAudioSettingsConfigRevisions = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.settings', revisions: [] })
    const nodes = [
      {
        nodeId: 'media-garage',
        label: 'Garage audio',
        audio: [
          { resource: { kind: 'node', id: 'media-garage' }, signal: 'node.audio.settings.state', value: 'substituted', unit: null, state: 'current', reason: null, observedAt: '2026-08-30T20:41:00Z', collectedAt: '2026-08-30T20:41:00Z', source: 'node-audio:media-garage', quality: 'reported' },
          { resource: { kind: 'node', id: 'media-garage' }, signal: 'node.audio.settings.substituted_fields', value: 'DuckFadeDurationMs', unit: null, state: 'current', reason: null, observedAt: '2026-08-30T20:41:00Z', collectedAt: '2026-08-30T20:41:00Z', source: 'node-audio:media-garage', quality: 'reported' },
          { resource: { kind: 'node', id: 'media-garage' }, signal: 'node.audio.settings.reason', value: 'DuckFadeDurationMs 0 is not positive', unit: null, state: 'current', reason: null, observedAt: '2026-08-30T20:41:00Z', collectedAt: '2026-08-30T20:41:00Z', source: 'node-audio:media-garage', quality: 'reported' },
        ],
      },
      { nodeId: 'media-porch', label: 'Porch audio', audio: [] },
    ] as unknown as Model['nodes']

    renderAt('/settings/audio-defaults', { nodes })

    expect(await screen.findByText(/Garage audio could not apply Duck fade duration/)).toBeInTheDocument()
    expect(screen.queryByText(/Porch audio could not apply/)).not.toBeInTheDocument()
  })

  it('does not claim a read failure while the revisions fetch is still pending, on Content delivery', async () => {
    stubs.getAssetsSettingsConfig = () => Promise.resolve(assetsSettingsConfig())
    stubs.listAssets = () => Promise.resolve({ assets: [] })
    stubs.getAssetsSettingsConfigRevisions = () => new Promise(() => {})

    renderAt('/settings/delivery')

    await waitFor(() => expect(screen.getByDisplayValue('900')).toBeInTheDocument())
    expect(screen.queryByText('History could not be read.')).not.toBeInTheDocument()
  })

  it('leaves the editor around it intact and reports the failure honestly when the revisions read is rejected, on Content delivery', async () => {
    stubs.getAssetsSettingsConfig = () => Promise.resolve(assetsSettingsConfig())
    stubs.listAssets = () => Promise.resolve({ assets: [] })
    stubs.getAssetsSettingsConfigRevisions = () => Promise.reject(new Error('network error'))

    renderAt('/settings/delivery')

    await waitFor(() => expect(screen.getByDisplayValue('900')).toBeInTheDocument())
    expect(await screen.findByText('History could not be read.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save delivery' })).toBeInTheDocument()
  })

  it('is the same element on two different screens', async () => {
    stubs.getAssetsSettingsConfig = () => Promise.resolve(assetsSettingsConfig())
    stubs.listAssets = () => Promise.resolve({ assets: [] })
    stubs.getAssetsSettingsConfigRevisions = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'assets.settings',
        revisions: [{ revision: 2, createdAt: '2026-08-30T18:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: '', active: true }],
      })

    const delivery = renderAt('/settings/delivery')
    expect(await screen.findByText(/Active version/, { selector: 'p' })).toBeInTheDocument()
    delivery.unmount()
    cleanup()

    stubs.getAudioSettingsConfig = () => Promise.resolve(audioSettingsConfig())
    stubs.getAudioSettingsConfigRevisions = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'audio.settings',
        revisions: [{ revision: 1, createdAt: '2026-08-20T14:00:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: '', active: true }],
      })

    renderAt('/settings/audio-defaults')
    expect(await screen.findByText(/Active version/, { selector: 'p' })).toBeInTheDocument()
  })

  it('keeps the revision summary in the Node routing save row', async () => {
    stubs.listConfigObjects = () =>
      Promise.resolve({ serverTime: '2026-08-30T21:00:00Z', kind: 'audio.node', objects: [{ id: 'audio-node-01', label: 'hw:CARD=USB,DEV=0', show: '', currentRevision: 4, updatedAt: '2026-08-30T18:00:00Z' }] })
    stubs.getAudioNode = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'audio.node',
        id: 'audio-node-01',
        revision: 4,
        payload: { programRoute: 'hw:CARD=USB,DEV=0', programChannels: [1, 2] },
        updatedAt: '2026-08-30T18:00:00Z',
        createdByPrincipalId: 'p1',
        createdByPrincipalName: 'erbartos',
        source: 'api',
      })
    stubs.getAudioNodeConfigRevisions = () =>
      Promise.resolve({
        serverTime: '2026-08-30T21:00:00Z',
        kind: 'audio.node',
        revisions: [
          { revision: 4, createdAt: '2026-08-22T19:04:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: 'LTC moved to channel 3', active: true },
          { revision: 3, createdAt: '2026-08-18T14:51:00Z', createdByPrincipalId: 'p1', createdByPrincipalName: 'erbartos', source: 'api', note: '', active: false },
        ],
      })

    renderAt('/settings/node-routing', { nodes: [] })

    const save = await screen.findByRole('button', { name: /Save routing/ })
    await waitFor(() => expect(within(save.parentElement as HTMLElement).getByText(/Active version/)).toBeInTheDocument())
    expect(screen.queryByRole('heading', { level: 2, name: 'History' })).not.toBeInTheDocument()
  })
})


describe('Settings › Node routing › PTP clock network interfaces and node answer', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  const PTP_NODE = 'audio-node-01'

  function ptpNode(attributes: Record<string, unknown> | null, clock: unknown[] = []) {
    return makeNode(PTP_NODE, {
      capabilities: attributes === null ? [] : [{ id: 'clock.ptp', version: 1, attributes } as never],
      clock: clock as never,
    })
  }

  function clockObs(signal: string, value: string, collectedAt: string) {
    return {
      resource: { kind: 'node', id: PTP_NODE }, signal, value, unit: null, state: 'current', reason: null,
      observedAt: collectedAt, collectedAt, source: 'node-clock', quality: 'direct', validForSeconds: 45,
    }
  }

  function clockConfig(payload: Record<string, unknown>, serverTime = '2026-10-17T06:00:00Z') {
    return {
      serverTime, kind: 'node.clock', id: PTP_NODE, revision: 1, payload,
      updatedAt: serverTime, createdByPrincipalId: 'p1', createdByPrincipalName: 'admin', source: 'api',
    }
  }

  function setUp(nodeClock: () => Promise<unknown>) {
    stubs.listConfigObjects = (kind: string) =>
      kind === 'node.clock'
        ? Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'node.clock', objects: [] })
        : Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'audio.node', objects: [] })
    stubs.getNodeClock = nodeClock
    stubs.getNodeClockConfigRevisions = () => Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'node.clock', revisions: [] })
    stubs.getNode = () => Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', node: ptpNode(null) })
  }

  async function openClock(nodes: ReturnType<typeof makeNode>[]) {
    renderAt('/settings/node-routing', { nodes })
    await screen.findByRole('option', { name: PTP_NODE })
    fireEvent.change(screen.getByLabelText('Set up a node'), { target: { value: PTP_NODE } })
  }

  const NICS = { interfaces: [{ name: 'eno1' }, { name: 'eno2', phcDevice: '/dev/ptp0' }], externalProvider: true }

  it('offers the network interfaces the node reports, marks the one with a PTP hardware clock, and keeps an unreported saved one', async () => {
    setUp(() => Promise.resolve(clockConfig({ provider: 'external', interface: 'alsa_output.usb-MOTU_M4', domain: 1 })))
    const node = ptpNode(NICS)
    stubs.getNode = () => Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', node })
    stubs.listConfigObjects = (kind: string) =>
      kind === 'node.clock'
        ? Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'node.clock', objects: [{ id: PTP_NODE, label: 'external', show: '', currentRevision: 1, updatedAt: '2026-10-17T06:00:00Z' }] })
        : Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'audio.node', objects: [] })
    renderAt('/settings/node-routing', { nodes: [node] })
    fireEvent.change(await screen.findByLabelText('Existing node'), { target: { value: PTP_NODE } })

    const select = (await screen.findByRole('combobox', { name: 'Network interface' })) as HTMLSelectElement
    expect(Array.from(select.options).map((o) => o.text)).toEqual([
      'alsa_output.usb-MOTU_M4, no longer reported by this node',
      'eno1',
      'eno2, PTP hardware clock',
    ])
  })

  it('falls back to a typed network interface with a hint when the node does not report its interfaces', async () => {
    setUp(() => notConfigured('none yet'))
    await openClock([ptpNode(null)])
    const input = await screen.findByRole('textbox', { name: 'Network interface' })
    expect(input).toBeInTheDocument()
    expect(screen.getByText('Network interfaces are not reported. Enter an interface name.')).toBeInTheDocument()
  })

  it("defaults a new node running its own PTP service to that service, blocks ShowMesh's own PTP with the reason, and fills the PHC device from the chosen interface", async () => {
    setUp(() => notConfigured('none yet'))
    let sent: Record<string, unknown> | null = null
    stubs.putNodeClock = (_id: string, payload: Record<string, unknown>) => {
      sent = payload
      return Promise.resolve(clockConfig(payload, '2026-10-17T06:05:00Z'))
    }
    await openClock([ptpNode(NICS)])

    await waitFor(() => expect(screen.getByRole('button', { name: "Node PTP service" })).toHaveAttribute('aria-pressed', 'true'))
    expect(screen.getByRole('button', { name: 'ShowMesh-managed PTP' })).toBeDisabled()
    expect(screen.getByText('This node already runs its own PTP service.')).toBeInTheDocument()
    expect(screen.queryByText('Managed')).not.toBeInTheDocument()
    expect(screen.queryByText('External')).not.toBeInTheDocument()

    fireEvent.change(screen.getByRole('combobox', { name: 'Network interface' }), { target: { value: 'eno2' } })
    expect(screen.getByLabelText('PHC device · optional')).toHaveValue('/dev/ptp0')
    fireEvent.change(screen.getByLabelText('PTP domain number'), { target: { value: '1' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create clock config' }))
    await waitFor(() => expect(sent).not.toBeNull())
    expect(sent).toMatchObject({ provider: 'external', interface: 'eno2', domain: 1, phcDevice: '/dev/ptp0' })
  })

  it("keeps a saved ShowMesh-started PTP selectable so it can be seen and changed", async () => {
    setUp(() => Promise.resolve(clockConfig({ provider: 'managed', interface: 'eno2', domain: 1 })))
    stubs.listConfigObjects = (kind: string) =>
      kind === 'node.clock'
        ? Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'node.clock', objects: [{ id: PTP_NODE, label: 'managed', show: '', currentRevision: 1, updatedAt: '2026-10-17T06:00:00Z' }] })
        : Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'audio.node', objects: [] })
    renderAt('/settings/node-routing', { nodes: [ptpNode(NICS)] })
    fireEvent.change(await screen.findByLabelText('Existing node'), { target: { value: PTP_NODE } })
    const managed = await screen.findByRole('button', { name: 'ShowMesh-managed PTP' })
    expect(managed).toHaveAttribute('aria-pressed', 'true')
    expect(managed).not.toBeDisabled()
  })

  it("shows the node's refusal verbatim, and after a save waits for a reading newer than the save", async () => {
    setUp(() => Promise.resolve(clockConfig({ provider: 'managed', interface: 'eno2', domain: 1 })))
    stubs.listConfigObjects = (kind: string) =>
      kind === 'node.clock'
        ? Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'node.clock', objects: [{ id: PTP_NODE, label: 'managed', show: '', currentRevision: 1, updatedAt: '2026-10-17T06:00:00Z' }] })
        : Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'audio.node', objects: [] })
    const refusal = "This node already runs its own PTP service, so ShowMesh cannot start another. Choose Node PTP service."
    const reads: string[] = []
    let phase: 'before' | 'old' | 'new' = 'before'
    stubs.getNode = () => {
      reads.push(phase)
      const at = phase === 'new' ? '2026-10-17T06:05:02Z' : '2026-10-17T05:59:00Z'
      const reading: [string, string] = phase === 'new' ? ['locked', ''] : ['failed', refusal]
      return Promise.resolve({ serverTime: at, node: ptpNode(NICS, [clockObs('node.clock.ptp.state', reading[0], at), clockObs('node.clock.ptp.reason', reading[1], at)]) })
    }
    stubs.putNodeClock = (_id: string, payload: Record<string, unknown>) => Promise.resolve(clockConfig(payload, '2026-10-17T06:05:00Z'))
    renderAt('/settings/node-routing', { nodes: [ptpNode(NICS)] })
    fireEvent.change(await screen.findByLabelText('Existing node'), { target: { value: PTP_NODE } })

    expect(await screen.findByText(`${PTP_NODE} refused these clock settings`)).toBeInTheDocument()
    expect(screen.getByText(refusal)).toBeInTheDocument()

    phase = 'old'
    fireEvent.click(screen.getByRole('button', { name: "Node PTP service" }))
    fireEvent.click(screen.getByRole('button', { name: 'Save clock config' }))
    expect(await screen.findByText(`Waiting for ${PTP_NODE} to report clock status after this save.`)).toBeInTheDocument()
    phase = 'new'
    expect(await screen.findByText(`${PTP_NODE} reports its clock locked`, {}, { timeout: 4000 })).toBeInTheDocument()
    expect(reads.filter((r) => r === 'old').length).toBeGreaterThan(0)
  })

  it('shows a coordinator refusal of the save inline', async () => {
    setUp(() => Promise.resolve(clockConfig({ provider: 'external', interface: 'eno2', domain: 1 })))
    stubs.listConfigObjects = (kind: string) =>
      kind === 'node.clock'
        ? Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'node.clock', objects: [{ id: PTP_NODE, label: 'external', show: '', currentRevision: 1, updatedAt: '2026-10-17T06:00:00Z' }] })
        : Promise.resolve({ serverTime: '2026-10-17T06:00:00Z', kind: 'audio.node', objects: [] })
    stubs.putNodeClock = () => Promise.reject(new ApiError('eno9 is not a network interface on this node. Pick one from the list.', 422, 'https://showmesh.dev/problems/unprocessable'))
    renderAt('/settings/node-routing', { nodes: [ptpNode({ interfaces: [{ name: 'eno2', phcDevice: '/dev/ptp0' }, { name: 'eno9' }] })] })
    fireEvent.change(await screen.findByLabelText('Existing node'), { target: { value: PTP_NODE } })
    fireEvent.change(await screen.findByRole('combobox', { name: 'Network interface' }), { target: { value: 'eno9' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save clock config' }))
    expect(await screen.findByText('eno9 is not a network interface on this node. Pick one from the list.')).toBeInTheDocument()
  })
})

describe('Settings › Connections: Host id is a saved player', () => {
  afterEach(() => {
    cleanup()
    stubs.getFPPEndpointsConfig = () => new Promise(() => {})
    stubs.getFPPMQTTConfig = () => new Promise(() => {})
    stubs.putFPPMQTTConfig = () => new Promise(() => {})
    stubs.putFPPEndpointsConfig = () => new Promise(() => {})
  })

  const feed = (hosts: Record<string, string>) => () =>
    Promise.resolve({ serverTime: '', kind: 'fpp.mqtt', revision: 1, payload: { brokerURL: 'mqtt://broker.example:1883', username: '', topicPrefix: 'showmesh/fpp', hosts, passwordSet: false }, updatedAt: '', createdByPrincipalId: null, createdByPrincipalName: null, source: 'api' })
  const panel = async () => {
    await screen.findByDisplayValue('mqtt://broker.example:1883')
    return within(screen.getByTestId('mqtt-hosts'))
  }
  const addRow = (hosts: ReturnType<typeof within>) => fireEvent.click(hosts.getByRole('button', { name: 'Add a player to the feed' }))
  const options = (field: HTMLElement) => Array.from((field as HTMLSelectElement).options, (o) => o.textContent)

  it('offers saved players only, never one on another row, and saves the choice', async () => {
    stubs.getFPPEndpointsConfig = savedPlayers('barn-player', 'shed-player')
    stubs.getFPPMQTTConfig = feed({ 'barn-player': 'FPP-Barn' })
    const put = vi.fn(() => feed({})())
    stubs.putFPPMQTTConfig = put
    stubs.putFPPEndpointsConfig = savedPlayers('barn-player', 'shed-player', 'unsaved-player')
    renderAt('/settings/connections')
    const hosts = await panel()
    fireEvent.click(screen.getByRole('button', { name: 'Add a player' }))
    fireEvent.change(screen.getAllByLabelText('Player id').at(-1)!, { target: { value: 'unsaved-player' } })
    addRow(hosts)
    const added = hosts.getAllByLabelText('Host id')[1]!
    expect(options(added)).toEqual(['Select a player…', 'shed-player'])
    fireEvent.change(added, { target: { value: 'shed-player' } })
    expect(options(hosts.getAllByLabelText('Host id')[0]!)).toEqual(['Select a player…', 'barn-player'])
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith(expect.objectContaining({ hosts: { 'barn-player': 'FPP-Barn', 'shed-player': 'shed-player' } }), 1))
  })

  it('keeps a saved id that is not a player, marked, and saves it unchanged', async () => {
    stubs.getFPPEndpointsConfig = savedPlayers('shed-player')
    stubs.getFPPMQTTConfig = feed({ 'old-player': 'FPP-Old' })
    const put = vi.fn(() => feed({})())
    stubs.putFPPMQTTConfig = put
    renderAt('/settings/connections')
    const hosts = await panel()
    expect(hosts.getByLabelText('Host id')).toHaveDisplayValue('old-player, not found')
    fireEvent.change(screen.getByDisplayValue('mqtt://broker.example:1883'), { target: { value: 'mqtt://other.example:1883' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith(expect.objectContaining({ hosts: { 'old-player': 'FPP-Old' } }), 1))
  })

  it('says to add a player and links there when none is saved', async () => {
    stubs.getFPPEndpointsConfig = () => notConfigured('nothing has ever been configured')
    stubs.getFPPMQTTConfig = feed({})
    renderAt('/settings/connections')
    const hosts = await panel()
    addRow(hosts)
    expect(hosts.getByText('No FPP player is saved. Add and save one first.')).toBeInTheDocument()
    expect(hosts.getByRole('link', { name: 'Go to FPP players' })).toHaveAttribute('href', '#st-fpp')
  })

  it('takes a typed id when the player list cannot be read', async () => {
    stubs.getFPPEndpointsConfig = () => Promise.reject(new ApiError('The store is busy.', 500))
    stubs.getFPPMQTTConfig = feed({})
    renderAt('/settings/connections')
    const hosts = await panel()
    addRow(hosts)
    expect(await hosts.findByText(/The player list could not be read/)).toBeInTheDocument()
    fireEvent.change(hosts.getByLabelText('Host id'), { target: { value: 'barn-player' } })
    expect(hosts.getByLabelText('Host id')).toHaveValue('barn-player')
  })
})

describe('Settings › Audio defaults: LTC start offset', () => {
  afterEach(() => {
    cleanup()
    stubs.getAudioSettingsConfig = () => new Promise(() => {})
  })

  it('shows a wrong format at the field before any save', async () => {
    stubs.getAudioSettingsConfig = () =>
      Promise.resolve({ serverTime: '', kind: 'audio.settings', revision: 1, payload: { ltcFrameRate: '30', ltcDefaultStartOffset: '00:00:00:00' }, updatedAt: '', createdByPrincipalId: null, createdByPrincipalName: null, source: 'api' })
    renderAt('/settings/audio-defaults')
    const field = await screen.findByLabelText(/LTC default start offset/)
    expect(field).not.toHaveAttribute('aria-invalid')
    fireEvent.change(field, { target: { value: '1:00' } })
    expect(field).toHaveAttribute('aria-invalid', 'true')
    expect(field).toHaveAccessibleDescription(/must be HH:MM:SS:FF/)
  })
})
