import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { IntegrationBroker, IntegrationBrokersListResponse, Model, SessionResponse } from '../api'
import { initialModel } from '../api/domain'
import { PROBLEM_TYPE } from '../api/problem'
import { ModelContext } from '../app/ModelContext'

const stubs = vi.hoisted(() => ({
  listIntegrationBrokers: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  putIntegrationBroker: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
  deleteIntegrationBroker: (() => new Promise(() => {})) as (...args: never[]) => Promise<unknown>,
}))

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    ...actual,
    listIntegrationBrokers: (...args: never[]) => stubs.listIntegrationBrokers(...args),
    putIntegrationBroker: (...args: never[]) => stubs.putIntegrationBroker(...args),
    deleteIntegrationBroker: (...args: never[]) => stubs.deleteIntegrationBroker(...args),
  }
})

const { SettingsMQTTBrokers } = await import('./SettingsMQTTBrokers')

function broker(overrides: Partial<IntegrationBroker> = {}): IntegrationBroker {
  return {
    id: 'home-assistant', url: 'tcp://10.0.0.5:1883', username: 'showmesh', passwordSet: true, builtIn: false,
    topicPrefix: '', revision: 1, updatedAt: '2026-10-22T18:00:00Z', createdByPrincipalName: 'erbartos', source: 'api',
    ...overrides,
  }
}

const builtIn = broker({ id: 'built-in', url: 'tcp://mosquitto:1883', username: 'integration', builtIn: true, topicPrefix: 'showmesh-actions/', revision: 0, updatedAt: null, createdByPrincipalName: null, source: 'built-in' })

function listResponse(brokers: IntegrationBroker[], editsBlocked = '', notices: string[] = []): IntegrationBrokersListResponse {
  return { serverTime: '2026-10-22T18:00:00Z', brokers, editsBlocked, notices }
}

function renderScreen(scopes: string[] = ['config:write']) {
  const session = {
    serverTime: '2026-10-22T18:00:00Z', authenticated: true,
    principal: { id: 'p1', name: 'erbartos', kind: 'human', role: 'admin' },
    credentialForm: 'session', scopes, scopesState: 'current', bootstrapRequired: false,
  } as unknown as SessionResponse
  const model: Model = { ...initialModel(), session, serverTime: '2026-10-22T18:00:00Z', serverTimeReceivedAt: Date.now() }
  return render(
    <ModelContext.Provider value={model}>
      <MemoryRouter initialEntries={['/settings/mqtt-brokers']}>
        <Routes>
          <Route path="/settings/mqtt-brokers" element={<SettingsMQTTBrokers />} />
        </Routes>
      </MemoryRouter>
    </ModelContext.Provider>,
  )
}

describe('SettingsMQTTBrokers', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('shows the built-in broker read-only, with its topic rule', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn, broker()]))
    renderScreen()
    expect(await screen.findByText('Built-in broker')).toBeTruthy()
    expect(screen.getByText('Topics must start with showmesh-actions/')).toBeTruthy()
    expect(screen.getByText('tcp://mosquitto:1883')).toBeTruthy()
    expect(screen.getAllByRole('button', { name: 'Remove' })).toHaveLength(1)
  })

  it('adds a broker and sends only the fields it has', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn]))
    const put = vi.fn(() => Promise.resolve({ broker: broker({ id: 'ha', url: 'tcp://10.0.0.9:1883', username: '' }) }))
    stubs.putIntegrationBroker = put
    renderScreen()
    fireEvent.click(await screen.findByRole('button', { name: 'Add a broker' }))
    fireEvent.change(screen.getByLabelText('Id'), { target: { value: 'ha' } })
    fireEvent.change(screen.getByLabelText('Address'), { target: { value: 'tcp://10.0.0.9:1883' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'secret' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add broker' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith('ha', { url: 'tcp://10.0.0.9:1883', username: '', password: 'secret' }, 'none'))
  })

  it('refuses the built-in id and an address with a login before sending', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn]))
    renderScreen()
    fireEvent.click(await screen.findByRole('button', { name: 'Add a broker' }))
    fireEvent.change(screen.getByLabelText('Id'), { target: { value: 'built-in' } })
    fireEvent.change(screen.getByLabelText('Address'), { target: { value: 'tcp://10.0.0.9:1883' } })
    expect((screen.getByRole('button', { name: 'Add broker' }) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.change(screen.getByLabelText('Id'), { target: { value: 'ha' } })
    fireEvent.change(screen.getByLabelText('Address'), { target: { value: 'tcp://u:p@10.0.0.9:1883' } })
    expect((screen.getByRole('button', { name: 'Add broker' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('changing the username keeps the saved password', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn, broker()]))
    const put = vi.fn(() => Promise.resolve({ broker: broker({ username: 'other', revision: 2 }) }))
    stubs.putIntegrationBroker = put
    renderScreen()
    fireEvent.change(await screen.findByLabelText('Username'), { target: { value: 'other' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenCalledWith('home-assistant', { username: 'other' }, 1))
  })

  it('says why editing is off while the coordinator variable is set', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn, broker()], 'Brokers are set by SHOWMESH_INTEGRATION_BROKERS on the coordinator. Remove it and restart the coordinator to edit them here.'))
    renderScreen()
    expect(await screen.findByText(/SHOWMESH_INTEGRATION_BROKERS/)).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Add a broker' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('shows each coordinator notice as written and keeps editing on', async () => {
    const notices = ['The built-in broker is not available. Enroll the node again.', 'The variable names built-in. Remove it.']
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([], '', notices))
    renderScreen()
    for (const notice of notices) expect(await screen.findByText(notice)).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Add a broker' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.getByText(/No broker is available to MQTT actions/)).toBeTruthy()
    expect(screen.queryByText(/Only the built-in broker is set/)).toBeNull()
  })

  it('shows the server refusal when a broker in use is removed', async () => {
    const { ApiError } = await import('../api')
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn, broker()]))
    stubs.deleteIntegrationBroker = () => Promise.reject(new ApiError('Not deleted: actions projectors-on still use this broker. Move them to another broker first.', 409, PROBLEM_TYPE.conflict))
    renderScreen()
    fireEvent.click(await screen.findByRole('button', { name: 'Remove' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Remove broker' }))
    expect(await screen.findByText(/projectors-on still use this broker/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Load current version' })).toBeNull()
  })

  it('offers no reload when the coordinator variable refuses a save', async () => {
    const { ApiError } = await import('../api')
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn, broker()]))
    stubs.putIntegrationBroker = () => Promise.reject(new ApiError('Brokers are set by SHOWMESH_INTEGRATION_BROKERS on the coordinator.', 409, PROBLEM_TYPE.conflict))
    renderScreen()
    fireEvent.change(await screen.findByLabelText('Username'), { target: { value: 'other' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText(/SHOWMESH_INTEGRATION_BROKERS/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Load current version' })).toBeNull()
  })

  const projectors = broker({ id: 'projectors', url: 'tcp://10.0.0.6:1883', revision: 4 })

  function card(name: string) {
    return within(screen.getByRole('heading', { name }).parentElement as HTMLElement)
  }

  function type(name: string, label: string, value: string) {
    fireEvent.change(card(name).getByLabelText(label), { target: { value } })
  }

  function valueOf(name: string, label: string) {
    return (card(name).getByLabelText(label) as HTMLInputElement).value
  }

  async function editThree() {
    renderScreen()
    await screen.findByRole('heading', { name: 'projectors' })
    fireEvent.click(screen.getByRole('button', { name: 'Add a broker' }))
    type('New broker', 'Id', 'lights')
    type('New broker', 'Password', 'new-secret')
    type('home-assistant', 'Username', 'first-edit')
    type('projectors', 'Username', 'second-edit')
    type('projectors', 'New password', 'typed-secret')
  }

  function expectOthersKept() {
    expect(valueOf('projectors', 'Username')).toBe('second-edit')
    expect(valueOf('projectors', 'New password')).toBe('typed-secret')
    expect(valueOf('New broker', 'Id')).toBe('lights')
    expect(valueOf('New broker', 'Password')).toBe('new-secret')
  }

  it('saving one broker keeps the edits on the others, and the next save sends the new revision', async () => {
    const list = vi.fn(() => Promise.resolve(listResponse([builtIn, broker(), projectors])))
    stubs.listIntegrationBrokers = list
    const put = vi.fn(() => Promise.resolve({ broker: broker({ username: 'first-edit', revision: 2 }) }))
    stubs.putIntegrationBroker = put
    await editThree()
    type('home-assistant', 'New password', 'gone-after-save')
    fireEvent.click(card('home-assistant').getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(card('home-assistant').queryByText('Unsaved')).toBeNull())
    expect(valueOf('home-assistant', 'Username')).toBe('first-edit')
    expect(valueOf('home-assistant', 'New password')).toBe('')
    expectOthersKept()
    expect(list).toHaveBeenCalledTimes(1)

    type('home-assistant', 'Username', 'again')
    fireEvent.click(card('home-assistant').getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenLastCalledWith('home-assistant', { username: 'again' }, 2))
  })

  it('removing a broker keeps the edits on the others', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn, broker(), projectors]))
    stubs.deleteIntegrationBroker = () => Promise.resolve(undefined)
    await editThree()
    fireEvent.click(card('home-assistant').getByRole('button', { name: 'Remove' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Remove broker' }))
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'home-assistant' })).toBeNull())
    expectOthersKept()
  })

  it('adding a broker keeps the edits on the others', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn, broker(), projectors]))
    stubs.putIntegrationBroker = () => Promise.resolve({ broker: broker({ id: 'lights', url: 'tcp://10.0.0.9:1883' }) })
    await editThree()
    type('New broker', 'Address', 'tcp://10.0.0.9:1883')
    fireEvent.click(screen.getByRole('button', { name: 'Add broker' }))
    expect(await screen.findByRole('heading', { name: 'lights' })).toBeTruthy()
    expect(screen.queryByRole('heading', { name: 'New broker' })).toBeNull()
    expect(valueOf('home-assistant', 'Username')).toBe('first-edit')
    expect(valueOf('projectors', 'New password')).toBe('typed-secret')
  })

  it('a conflict keeps the edits until the operator loads the current version of that card', async () => {
    const { ApiError } = await import('../api')
    let brokers = [builtIn, broker(), projectors]
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse(brokers))
    const put = vi.fn(() => Promise.reject(new ApiError('A newer version was saved first. Read the current settings again and retry.', 409, PROBLEM_TYPE.configRevisionPreconditionFailed)))
    stubs.putIntegrationBroker = put
    await editThree()
    fireEvent.click(card('home-assistant').getByRole('button', { name: 'Save' }))
    expect(await card('home-assistant').findByText(/A newer version was saved first/)).toBeTruthy()
    expect(valueOf('home-assistant', 'Username')).toBe('first-edit')
    expectOthersKept()

    brokers = [builtIn, broker({ username: 'theirs', revision: 7 }), broker({ ...projectors, username: 'their-projectors', revision: 9 })]
    fireEvent.click(card('home-assistant').getByRole('button', { name: 'Load current version' }))
    await waitFor(() => expect(valueOf('home-assistant', 'Username')).toBe('theirs'))
    expect(screen.queryByText(/A newer version was saved first/)).toBeNull()
    expectOthersKept()

    type('home-assistant', 'Username', 'mine')
    fireEvent.click(card('home-assistant').getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenLastCalledWith('home-assistant', { username: 'mine' }, 7))
    await card('home-assistant').findByText(/A newer version was saved first/)
    fireEvent.click(card('projectors').getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(put).toHaveBeenLastCalledWith('projectors', { username: 'second-edit', password: 'typed-secret' }, 4))
  })

  it('adding an id someone else took keeps the new card and can show theirs', async () => {
    const { ApiError } = await import('../api')
    let brokers = [builtIn]
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse(brokers))
    stubs.putIntegrationBroker = () => Promise.reject(new ApiError('These settings already exist. Read the current settings and save again to change them.', 409, PROBLEM_TYPE.configRevisionPreconditionFailed))
    renderScreen()
    fireEvent.click(await screen.findByRole('button', { name: 'Add a broker' }))
    type('New broker', 'Id', 'lights')
    type('New broker', 'Address', 'tcp://10.0.0.9:1883')
    fireEvent.click(screen.getByRole('button', { name: 'Add broker' }))
    expect(await card('New broker').findByText(/These settings already exist/)).toBeTruthy()

    brokers = [builtIn, broker({ id: 'lights', url: 'tcp://10.0.0.7:1883' })]
    fireEvent.click(screen.getByRole('button', { name: 'Load current version' }))
    expect(await screen.findByRole('heading', { name: 'lights' })).toBeTruthy()
    expect(valueOf('lights', 'Address')).toBe('tcp://10.0.0.7:1883')
    expect(valueOf('New broker', 'Address')).toBe('tcp://10.0.0.9:1883')
  })

  const stale = async () => {
    const { ApiError } = await import('../api')
    return Promise.reject(new ApiError('A newer version was saved first.', 409, PROBLEM_TYPE.configRevisionPreconditionFailed))
  }

  it('loads the id that conflicted, even after the Id field changes', async () => {
    let brokers = [builtIn, projectors]
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse(brokers))
    stubs.putIntegrationBroker = stale
    renderScreen()
    fireEvent.click(await screen.findByRole('button', { name: 'Add a broker' }))
    type('projectors', 'Username', 'unsaved')
    type('New broker', 'Id', 'lights')
    type('New broker', 'Address', 'tcp://10.0.0.9:1883')
    fireEvent.click(screen.getByRole('button', { name: 'Add broker' }))
    await screen.findByRole('button', { name: 'Load current version' })
    type('New broker', 'Id', 'projectors')

    brokers = [builtIn, broker({ id: 'lights' }), projectors]
    fireEvent.click(screen.getByRole('button', { name: 'Load current version' }))
    expect(await screen.findByRole('heading', { name: 'lights' })).toBeTruthy()
    expect(valueOf('projectors', 'Username')).toBe('unsaved')
  })

  it('locks only the saving card until the save returns', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn, broker(), projectors]))
    let finish: (value: unknown) => void = () => {}
    stubs.putIntegrationBroker = () => new Promise((resolve) => (finish = resolve))
    renderScreen()
    await screen.findByRole('heading', { name: 'projectors' })
    type('home-assistant', 'Username', 'first-edit')
    fireEvent.click(card('home-assistant').getByRole('button', { name: 'Save' }))
    const field = (name: string, label: string) => card(name).getByLabelText(label) as HTMLInputElement
    for (const label of ['Address', 'Username', 'New password']) expect(field('home-assistant', label).disabled).toBe(true)
    expect(field('projectors', 'Username').disabled).toBe(false)
    finish({ broker: broker({ username: 'first-edit', revision: 2 }) })
    await waitFor(() => expect(field('home-assistant', 'Username').disabled).toBe(false))
  })

  it('locks the new card while it is being added', async () => {
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse([builtIn]))
    stubs.putIntegrationBroker = () => new Promise(() => {})
    renderScreen()
    fireEvent.click(await screen.findByRole('button', { name: 'Add a broker' }))
    type('New broker', 'Id', 'lights')
    type('New broker', 'Address', 'tcp://10.0.0.9:1883')
    fireEvent.click(screen.getByRole('button', { name: 'Add broker' }))
    expect((screen.getByLabelText('Address') as HTMLInputElement).disabled).toBe(true)
    expect((screen.getByRole('button', { name: 'Cancel' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('says a broker was removed when loading it finds nothing', async () => {
    let brokers = [builtIn, broker()]
    stubs.listIntegrationBrokers = () => Promise.resolve(listResponse(brokers))
    stubs.putIntegrationBroker = stale
    renderScreen()
    fireEvent.change(await screen.findByLabelText('Username'), { target: { value: 'other' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await screen.findByRole('button', { name: 'Load current version' })
    brokers = [builtIn]
    fireEvent.click(screen.getByRole('button', { name: 'Load current version' }))
    expect(await screen.findByText('The home-assistant broker was removed. You can add it again.')).toBeTruthy()
    expect(screen.queryByRole('heading', { name: 'home-assistant' })).toBeNull()
  })
})
