import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, type SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'

const stubs = vi.hoisted(() => ({
  getFPPEndpointsConfig: vi.fn(),
  putFPPEndpointsConfig: vi.fn(),
  getResolumeInstancesConfig: vi.fn(),
  getFPPMQTTConfig: vi.fn(),
  putFPPMQTTConfig: vi.fn(),
  getFPPConnectSettingsConfig: vi.fn(),
  putFPPConnectSettingsConfig: vi.fn(),
}))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  const never = () => new Promise(() => {})
  return {
    ...actual,
    ...stubs,
    getReleaseSettingsConfig: never,
    getFPPEndpointsConfigRevisions: never,
    getResolumeInstancesConfigRevisions: never,
    getFPPMQTTConfigRevisions: never,
    getFPPConnectSettingsConfigRevisions: never,
  }
})

const { SettingsConnections } = await import('./SettingsConnections')

const session = {
  authenticated: true,
  principal: { id: 'p1', name: 'op', kind: 'human', role: 'admin' },
  scopes: ['config:write'],
  scopesState: 'current',
  bootstrapRequired: false,
} as unknown as SessionResponse

const envelope = <P,>(payload: P, revision: number) => ({
  serverTime: '2026-10-01T00:00:00Z',
  revision,
  payload,
  updatedAt: '2026-10-01T00:00:00Z',
  createdByPrincipalId: 'p1',
  createdByPrincipalName: 'op',
  source: 'api',
})

const notConfigured = () => Promise.reject(new ApiError('Nothing is saved yet.', 404))

/** A stored config the stubs read and replace, so a re-read returns what was last written. */
function store<P>(initial: P) {
  let current = envelope(initial, 1)
  return {
    read: () => Promise.resolve(current),
    write: (payload: P) => {
      current = envelope(payload, current.revision + 1)
      return Promise.resolve(current)
    },
    changeElsewhere: (payload: P) => {
      current = envelope(payload, current.revision + 1)
    },
  }
}

const mqttPayload = { brokerURL: 'mqtt://stored:1883', username: '', topicPrefix: 'showmesh/fpp', hosts: {} }
const fppConnectPayload = { enabled: true, maxFileBytes: 100, maxAssetDirBytes: 1000 }

function renderScreen() {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), session }}>
      <MemoryRouter>
        <SettingsConnections />
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

/** Runs `interact` in the same commit that first shows the element, before React runs that commit's effects. */
function atFirstSight(find: () => Element | null, interact: (element: Element) => void) {
  return new Promise<void>((resolve) => {
    const observer = new MutationObserver(() => {
      const element = find()
      if (element === null) return
      observer.disconnect()
      interact(element)
      resolve()
    })
    observer.observe(document.body, { childList: true, subtree: true })
  })
}

const button = (name: string) => () => screen.queryByRole('button', { name })
const click = (element: Element) => void fireEvent.click(element)

function heldWrite<P>(target: ReturnType<typeof store<P>>) {
  let release!: () => void
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  return { put: (payload: P) => gate.then(() => target.write(payload)), release: () => release() }
}

beforeEach(() => {
  stubs.getFPPEndpointsConfig.mockImplementation(notConfigured)
  stubs.getResolumeInstancesConfig.mockImplementation(notConfigured)
  stubs.getFPPMQTTConfig.mockImplementation(notConfigured)
  stubs.getFPPConnectSettingsConfig.mockImplementation(notConfigured)
})

afterEach(() => {
  cleanup()
  vi.resetAllMocks()
})

describe('Settings › Connections: an edit made the moment a field appears', () => {
  it.each([
    ['Add a player to the feed', 'Host id'],
    ['Add a player', 'Player id'],
    ['Add an instance', 'Instance id'],
  ])('keeps the row added with %s', async (name, field) => {
    const clicked = atFirstSight(button(name), click)
    renderScreen()
    await clicked
    await act(async () => {})
    expect(screen.getByLabelText(field)).toBeInTheDocument()
  })

  it('keeps an FPP Connect change', async () => {
    stubs.getFPPConnectSettingsConfig.mockImplementation(store(fppConnectPayload).read)
    const clicked = atFirstSight(() => screen.queryByRole('checkbox', { name: 'Enable xLights uploads' }), click)
    renderScreen()
    await clicked
    await act(async () => {})
    expect(screen.getByRole('checkbox', { name: 'Enable xLights uploads' })).not.toBeChecked()
  })
})

describe('Settings › Connections: a failed save', () => {
  it('keeps the typed value next to the refusal', async () => {
    stubs.getFPPMQTTConfig.mockImplementation(store(mqttPayload).read)
    stubs.putFPPMQTTConfig.mockRejectedValue(new ApiError('The broker address is not valid.', 400))
    renderScreen()
    fireEvent.change(await screen.findByDisplayValue('mqtt://stored:1883'), { target: { value: 'typed' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))

    expect(await screen.findByText('The broker address is not valid.')).toBeInTheDocument()
    await screen.findByRole('button', { name: 'Save connections' })
    await act(async () => {})
    expect(screen.getByLabelText('Broker')).toHaveValue('typed')
    expect(screen.getByRole('button', { name: 'Save connections' })).toBeEnabled()
  })

  it('shows the stored value again after Discard changes', async () => {
    const mqtt = store(mqttPayload)
    stubs.getFPPMQTTConfig.mockImplementation(mqtt.read)
    stubs.putFPPMQTTConfig.mockImplementation(() => {
      mqtt.changeElsewhere({ ...mqttPayload, brokerURL: 'mqtt://elsewhere:1883' })
      return Promise.reject(new ApiError('The broker address is not valid.', 400))
    })
    renderScreen()
    fireEvent.change(await screen.findByDisplayValue('mqtt://stored:1883'), { target: { value: 'typed' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await screen.findByText('The broker address is not valid.')

    fireEvent.click(await screen.findByRole('button', { name: 'Discard changes' }))
    expect(await screen.findByDisplayValue('mqtt://elsewhere:1883')).toBeInTheDocument()
  })

  it('keeps the typed value when someone else saved first, until Reload', async () => {
    const mqtt = store(mqttPayload)
    stubs.getFPPMQTTConfig.mockImplementation(mqtt.read)
    renderScreen()
    fireEvent.change(await screen.findByDisplayValue('mqtt://stored:1883'), { target: { value: 'typed' } })
    mqtt.changeElsewhere({ ...mqttPayload, brokerURL: 'mqtt://elsewhere:1883' })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))

    await screen.findByRole('button', { name: /reload/i })
    await act(async () => {})
    expect(screen.getByLabelText('Broker')).toHaveValue('typed')
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await screen.findByRole('button', { name: 'Save connections' })
    expect(stubs.putFPPMQTTConfig).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: /reload/i }))
    expect(await screen.findByDisplayValue('mqtt://elsewhere:1883')).toBeInTheDocument()
  })
})

describe('Settings › Connections: an edit made while a save is in flight', () => {
  it('stays in the form and is sent by the next save', async () => {
    const mqtt = store(mqttPayload)
    const held = heldWrite(mqtt)
    stubs.getFPPMQTTConfig.mockImplementation(mqtt.read)
    stubs.putFPPMQTTConfig.mockImplementationOnce(held.put).mockImplementation(mqtt.write)
    renderScreen()
    const broker = await screen.findByDisplayValue('mqtt://stored:1883')
    fireEvent.change(broker, { target: { value: 'mqtt://first:1883' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await waitFor(() => expect(stubs.putFPPMQTTConfig).toHaveBeenCalledTimes(1))

    fireEvent.change(screen.getByLabelText('Broker'), { target: { value: 'mqtt://second:1883' } })
    await act(async () => held.release())
    await screen.findByRole('button', { name: 'Save connections' })
    expect(await screen.findByLabelText('Broker')).toHaveValue('mqtt://second:1883')

    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await waitFor(() => expect(stubs.putFPPMQTTConfig).toHaveBeenLastCalledWith(expect.objectContaining({ brokerURL: 'mqtt://second:1883' })))
    expect(screen.queryByRole('button', { name: /reload/i })).not.toBeInTheDocument()
  })

  it('clears a saved password and keeps one typed while the save was in flight', async () => {
    const mqtt = store(mqttPayload)
    const held = heldWrite(mqtt)
    stubs.getFPPMQTTConfig.mockImplementation(mqtt.read)
    stubs.putFPPMQTTConfig.mockImplementationOnce(mqtt.write).mockImplementation(held.put)
    renderScreen()
    const password = () => screen.findByLabelText('No password is set. Set one')
    fireEvent.change(await password(), { target: { value: 'one' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await waitFor(async () => expect(await password()).toHaveValue(''))

    fireEvent.change(await password(), { target: { value: 'two' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await waitFor(() => expect(stubs.putFPPMQTTConfig).toHaveBeenCalledTimes(2))
    fireEvent.change(await password(), { target: { value: 'three' } })
    await act(async () => held.release())
    await screen.findByRole('button', { name: 'Save connections' })
    expect(await password()).toHaveValue('three')
  })

  it('stays when it is in a section saved after the one in flight', async () => {
    const fpp = store({ endpoints: [{ id: 'barn', url: 'http://barn' }] })
    const mqtt = store(mqttPayload)
    const held = heldWrite(fpp)
    stubs.getFPPEndpointsConfig.mockImplementation(fpp.read)
    stubs.putFPPEndpointsConfig.mockImplementation(held.put)
    stubs.getFPPMQTTConfig.mockImplementation(mqtt.read)
    stubs.putFPPMQTTConfig.mockImplementation(mqtt.write)
    renderScreen()
    fireEvent.change(await screen.findByLabelText('Player URL'), { target: { value: 'http://barn-2' } })
    fireEvent.change(await screen.findByDisplayValue('mqtt://stored:1883'), { target: { value: 'mqtt://first:1883' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save connections' }))
    await waitFor(() => expect(stubs.putFPPEndpointsConfig).toHaveBeenCalledTimes(1))

    fireEvent.change(screen.getByLabelText('Broker'), { target: { value: 'mqtt://second:1883' } })
    await act(async () => held.release())
    await waitFor(() => expect(stubs.putFPPMQTTConfig).toHaveBeenCalledTimes(1))
    await screen.findByRole('button', { name: 'Save connections' })
    expect(await screen.findByLabelText('Broker')).toHaveValue('mqtt://second:1883')
    expect(screen.getByRole('button', { name: 'Save connections' })).toBeEnabled()
  })

  it('stays in the FPP Connect form', async () => {
    const settings = store(fppConnectPayload)
    const held = heldWrite(settings)
    stubs.getFPPConnectSettingsConfig.mockImplementation(settings.read)
    stubs.putFPPConnectSettingsConfig.mockImplementation(held.put)
    renderScreen()
    fireEvent.change(await screen.findByDisplayValue('100'), { target: { value: '200' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save FPP Connect settings' }))
    fireEvent.change(screen.getByLabelText('Maximum file bytes'), { target: { value: '300' } })
    await act(async () => held.release())

    await screen.findByRole('button', { name: 'Save FPP Connect settings' })
    expect(await screen.findByLabelText('Maximum file bytes')).toHaveValue(300)
    expect(screen.getByRole('button', { name: 'Save FPP Connect settings' })).toBeEnabled()
  })
})
