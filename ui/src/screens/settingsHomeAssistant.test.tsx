import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { ModelContext } from '../app/ModelContext'

const stubs = vi.hoisted(() => ({
  getEventsMQTTConfig: vi.fn(),
  putEventsMQTTConfig: vi.fn(),
  listIntegrationBrokers: vi.fn(),
}))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return { ...actual, ...stubs }
})

const { SettingsHomeAssistant } = await import('./SettingsHomeAssistant')

const session = (scopes: string[]) =>
  ({ authenticated: true, principal: { id: 'p1', name: 'op', kind: 'human', role: 'admin' }, scopes, scopesState: 'current', bootstrapRequired: false }) as unknown as SessionResponse

function renderWith(scopes: string[]) {
  return render(
    <ModelContext.Provider value={{ ...initialModel(), session: session(scopes), sessionFetchFailed: false }}>
      <SettingsHomeAssistant />
    </ModelContext.Provider>,
  )
}

const blank = { serverTime: '', kind: 'events.mqtt', revision: 0, updatedAt: '', createdByPrincipalId: null, createdByPrincipalName: null, source: 'default', payload: { enabled: false, broker: '', topicPrefix: 'showmesh' } }

const brokerList = (...ids: string[]) => ({ brokers: ids.map((id, i) => ({ id, builtIn: i === 0 })), editsBlocked: '' })

describe('SettingsHomeAssistant', () => {
  beforeEach(() => {
    stubs.listIntegrationBrokers.mockResolvedValue(brokerList('showmesh', 'ha'))
  })

  afterEach(() => {
    cleanup()
    vi.clearAllMocks()
  })

  it('saves the broker and prefix and shows the topics for the prefix', async () => {
    stubs.getEventsMQTTConfig.mockResolvedValue(blank)
    stubs.putEventsMQTTConfig.mockImplementation((p: { enabled: boolean; broker: string; topicPrefix: string }) => Promise.resolve({ ...blank, revision: 1, payload: p }))
    renderWith(['config:write'])

    fireEvent.click(await screen.findByRole('checkbox', { name: 'Send events to the broker' }))
    await screen.findByRole('option', { name: 'ha' })
    expect(screen.getByRole('option', { name: 'showmesh, the built-in broker' })).toBeTruthy()
    fireEvent.change(screen.getByLabelText('Broker'), { target: { value: 'ha' } })
    fireEvent.change(screen.getByLabelText('Topic prefix'), { target: { value: 'barn' } })
    expect(screen.getByText('barn/events/#')).toBeTruthy()
    expect(screen.getByText('barn/night/state')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(stubs.putEventsMQTTConfig).toHaveBeenCalledWith({ enabled: true, broker: 'ha', topicPrefix: 'barn' }))
    expect(await screen.findByText('Saved as version 1.')).toBeTruthy()
  })

  it('will not save publishing with no broker', async () => {
    stubs.getEventsMQTTConfig.mockResolvedValue(blank)
    renderWith(['config:write'])

    fireEvent.click(await screen.findByRole('checkbox', { name: 'Send events to the broker' }))
    expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByText(/Publishing requires a broker/)).toBeTruthy()
  })

  it('shows the stored values and locks editing without write access', async () => {
    stubs.getEventsMQTTConfig.mockResolvedValue({ ...blank, revision: 2, payload: { enabled: true, broker: 'ha', topicPrefix: 'showmesh' } })
    renderWith([])

    expect(((await screen.findByLabelText('Broker')) as HTMLInputElement).value).toBe('ha')
    expect((screen.getByLabelText('Broker') as HTMLSelectElement).disabled).toBe(true)
    expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(true)
  })

  const saved = (broker: string) => ({ ...blank, revision: 1, payload: { enabled: true, broker, topicPrefix: 'showmesh' } })

  it('keeps a saved broker that no longer exists and saves it unchanged', async () => {
    stubs.getEventsMQTTConfig.mockResolvedValue(saved('lot-a'))
    stubs.putEventsMQTTConfig.mockResolvedValue(saved('lot-a'))
    renderWith(['config:write'])
    expect(await screen.findByText(/Broker lot-a no longer exists/)).toBeTruthy()
    expect((screen.getByLabelText('Broker') as HTMLSelectElement).value).toBe('lot-a')
    fireEvent.change(screen.getByLabelText('Topic prefix'), { target: { value: 'barn' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(stubs.putEventsMQTTConfig).toHaveBeenCalledWith({ enabled: true, broker: 'lot-a', topicPrefix: 'barn' }))
  })

  it('says the list cannot be read and takes a typed id', async () => {
    stubs.getEventsMQTTConfig.mockResolvedValue(blank)
    stubs.listIntegrationBrokers.mockRejectedValue(new Error('offline'))
    renderWith(['config:write'])
    expect(await screen.findByText(/The broker list could not be read/)).toBeTruthy()
    fireEvent.change(screen.getByLabelText('Broker'), { target: { value: 'ha' } })
    expect((screen.getByLabelText('Broker') as HTMLInputElement).value).toBe('ha')
  })

  it('says to add a broker when the list is empty', async () => {
    stubs.getEventsMQTTConfig.mockResolvedValue(blank)
    stubs.listIntegrationBrokers.mockResolvedValue(brokerList())
    renderWith(['config:write'])
    expect(await screen.findByText(/No MQTT broker is set up/)).toBeTruthy()
  })

  it('clears a missing broker when publishing is off and no other broker is set up', async () => {
    stubs.getEventsMQTTConfig.mockResolvedValue(saved('lot-a'))
    stubs.listIntegrationBrokers.mockResolvedValue(brokerList())
    stubs.putEventsMQTTConfig.mockResolvedValue({ ...blank, revision: 2 })
    renderWith(['config:write'])
    await screen.findByText(/Broker lot-a no longer exists/)
    fireEvent.click(screen.getByRole('checkbox', { name: 'Send events to the broker' }))
    fireEvent.change(screen.getByLabelText('Broker'), { target: { value: '' } })
    expect(screen.getByLabelText('Broker')).toHaveDisplayValue('No broker')
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(stubs.putEventsMQTTConfig).toHaveBeenCalledWith({ enabled: false, broker: '', topicPrefix: 'showmesh' }))
  })

  it('keeps what was typed when the broker list arrives late', async () => {
    stubs.getEventsMQTTConfig.mockResolvedValue(blank)
    let arrive!: (list: unknown) => void
    stubs.listIntegrationBrokers.mockReturnValue(new Promise((resolve) => (arrive = resolve)))
    renderWith(['config:write'])
    fireEvent.change(await screen.findByLabelText('Broker'), { target: { value: 'typed-broker' } })
    await act(async () => arrive(brokerList('showmesh', 'ha')))
    expect((screen.getByLabelText('Broker') as HTMLSelectElement).value).toBe('typed-broker')
  })
})
