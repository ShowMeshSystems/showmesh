import { useEffect, useRef, useState } from 'react'
import {
  ApiError,
  deleteFPPEndpoint,
  deleteResolumeInstance,
  getFPPEndpointsConfig,
  getFPPEndpointsConfigRevisions,
  getFPPMQTTConfig,
  getFPPMQTTConfigRevisions,
  getFPPConnectSettingsConfig,
  getFPPConnectSettingsConfigRevisions,
  getFPPPairing,
  getResolumeInstancesConfig,
  getResolumeInstancesConfigRevisions,
  postFPPPairing,
  putFPPBrightnessExcludedRanges,
  putFPPEndpointsConfig,
  putFPPMQTTConfig,
  putFPPConnectSettingsConfig,
  putResolumeInstancesConfig,
  type ConfigFPPEndpoint,
  type ConfigResolumeInstance,
  type Evidence,
  type FPPBrightnessExcludedRangesResponse,
  type FPPPairingStateResponse,
} from '../api'
import { AbsenceLabel, Button, ButtonRow, Choice, DefinitionStrip, DeletePanel, Drawer, Field, Input, NotWired, NotWiredBanner, RevisionHistory, RuledStrip, Section, Select, StatusPair } from '../kit'
import { useModelContext } from '../app/ModelContext'
import { describeApiError, evaluateScope } from '../domain/session'
import { formatClock } from '../domain/time'
import { guardedCreate, guardedSave } from '../domain/save'
import { StaleWriteStrip, type StaleWrite } from './StaleWrite'
import { KnownValueField, type KnownValues } from './knownValueField'
import { DisplayBrightnessPlayerReadout } from './DisplayBrightness'
import { fppHealthFor, resolumeHealthFor, hostRowsToMap, hostsMapToRows, HEALTH_TONE, type MQTTHostRow } from './settingsModel'
import { SettingsReleaseCheck } from './SystemVersions'
import { brightnessReadout, CHANNEL_RANGES_FORM_ERROR, formatChannelRanges, normalizePairingCode, pairingSentence, parseChannelRanges, type SignalFact } from './fppPairingModel'

type Load<R> = { kind: 'loading' } | { kind: 'loaded'; response: R; removedIndex?: number | undefined } | { kind: 'notConfigured'; detail: string } | { kind: 'failed'; reason: string }

const LOADING = { kind: 'loading' } as const

/** `replace` takes a write's response as the loaded value, so a save is never followed by a read that could return someone else's newer one. A delete also passes the index of the row it removed. */
function useConfigLoad<R>(fetcher: () => Promise<R>) {
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<{ attempt: number; saves: number; load: Load<R> }>({ attempt: 0, saves: 0, load: { kind: 'loading' } })
  useEffect(() => {
    let cancelled = false
    const settle = (load: Load<R>) => setState((current) => ({ ...current, attempt, load }))
    fetcher()
      .then((response) => {
        if (!cancelled) settle({ kind: 'loaded', response })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        if (err instanceof ApiError && err.status === 404) {
          settle({ kind: 'notConfigured', detail: describeApiError(err) })
          return
        }
        settle({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [attempt])
  return {
    load: state.attempt === attempt ? state.load : LOADING,
    version: attempt + state.saves,
    reload: () => setAttempt((n) => n + 1),
    replace: (response: R, removedIndex?: number) =>
      setState((current) => ({ ...current, saves: current.saves + 1, load: { kind: 'loaded', response, removedIndex } })),
  }
}

function FailedRead({ reason, onRetry }: { reason: string; onRetry: () => void }) {
  return (
    <>
      <RuledStrip absence="failed" label="Read failed" fact={reason} />
      <ButtonRow>
        <Button onClick={onRetry}>Try again</Button>
      </ButtonRow>
    </>
  )
}

/** Someone else created this section first. */
function TakenStrip({ fact, onReload }: { fact: string; onReload: () => void }) {
  return (
    <RuledStrip
      absence="failed"
      label="Save failed"
      fact={fact}
      detail={
        <button type="button" className="sm-linkbutton" onClick={onReload}>
          Reload and start again
        </button>
      }
    />
  )
}

/** Fills a form during the render that first sees a load, so no field is ever shown or editable before it is filled. */
function useFillFromLoad<R>(load: Load<R>, fill: () => void) {
  const [filled, setFilled] = useState(load)
  if (filled !== load) {
    setFilled(load)
    fill()
  }
}

/** A form's unsaved flag. `settle` clears it after a save only when nothing was edited since `mark`. */
function useDirty() {
  const [dirty, setDirty] = useState(false)
  const edits = useRef(0)
  return {
    dirty,
    edit: () => {
      edits.current += 1
      setDirty(true)
    },
    reset: () => setDirty(false),
    mark: () => edits.current,
    settle: (mark: number) => {
      if (edits.current === mark) setDirty(false)
    },
  }
}

/** An open or running delete of one saved connection, by its saved id. */
type Removal = { kind: 'fpp' | 'resolume'; id: string; deleting: boolean; error: string | null }

type RowOutcome = { savedAt: number } | { stale: StaleWrite } | { taken: string } | { error: string } | null

function patchRow<T>(rows: readonly T[], index: number, patch: Partial<T>): T[] {
  return rows.map((row, i) => (i === index ? { ...row, ...patch } : row))
}

export function SettingsConnections() {
  const model = useModelContext()
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')
  const [detailInstanceId, setDetailInstanceId] = useState<string | null>(null)

  const fppSection = useConfigLoad(getFPPEndpointsConfig)
  const resolumeSection = useConfigLoad(getResolumeInstancesConfig)
  const mqttSection = useConfigLoad(getFPPMQTTConfig)
  const fppLoad = fppSection.load
  const resolumeLoad = resolumeSection.load
  const mqttLoad = mqttSection.load

  const [endpoints, setEndpoints] = useState<ConfigFPPEndpoint[]>([])
  const endpointsForm = useDirty()
  const [instances, setInstances] = useState<ConfigResolumeInstance[]>([])
  const instancesForm = useDirty()
  const [brokerURL, setBrokerURL] = useState('')
  const [username, setUsername] = useState('')
  const [topicPrefix, setTopicPrefix] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [hosts, setHosts] = useState<MQTTHostRow[]>([])
  const mqttForm = useDirty()

  const [fppOutcome, setFppOutcome] = useState<RowOutcome>(null)
  const [resolumeOutcome, setResolumeOutcome] = useState<RowOutcome>(null)
  const [mqttOutcome, setMqttOutcome] = useState<RowOutcome>(null)
  const [saving, setSaving] = useState(false)
  const [removal, setRemoval] = useState<Removal | null>(null)

  // A load never replaces unsaved edits. A delete takes only its own row out of them.
  useFillFromLoad(fppLoad, () => {
    if (endpointsForm.dirty) {
      if (fppLoad.kind !== 'loaded' || fppLoad.removedIndex === undefined) return
      const rows = endpoints.filter((_, i) => i !== fppLoad.removedIndex)
      setEndpoints(rows)
      if (JSON.stringify(rows) === JSON.stringify(fppLoad.response.payload.endpoints)) endpointsForm.reset()
      return
    }
    if (fppLoad.kind === 'loaded') setEndpoints(fppLoad.response.payload.endpoints)
    else if (fppLoad.kind === 'notConfigured') setEndpoints([])
  })

  useFillFromLoad(resolumeLoad, () => {
    if (instancesForm.dirty) {
      if (resolumeLoad.kind !== 'loaded' || resolumeLoad.removedIndex === undefined) return
      const rows = instances.filter((_, i) => i !== resolumeLoad.removedIndex)
      setInstances(rows)
      if (JSON.stringify(rows) === JSON.stringify(resolumeLoad.response.payload.instances)) instancesForm.reset()
      return
    }
    if (resolumeLoad.kind === 'loaded') setInstances(resolumeLoad.response.payload.instances)
    else if (resolumeLoad.kind === 'notConfigured') setInstances([])
  })

  useFillFromLoad(mqttLoad, () => {
    if (mqttForm.dirty) return
    if (mqttLoad.kind === 'loaded') {
      setBrokerURL(mqttLoad.response.payload.brokerURL)
      setUsername(mqttLoad.response.payload.username)
      setTopicPrefix(mqttLoad.response.payload.topicPrefix)
      setHosts(hostsMapToRows(mqttLoad.response.payload.hosts))
      setNewPassword('')
    } else if (mqttLoad.kind === 'notConfigured') {
      setBrokerURL('')
      setUsername('')
      setTopicPrefix('')
      setHosts([])
      setNewPassword('')
    }
  })

  const savedPlayerIds = fppLoad.kind === 'loaded' ? fppLoad.response.payload.endpoints.map((endpoint) => endpoint.id) : []
  // A player already on another row is not offered again.
  const feedPlayers = (index: number): KnownValues => {
    if (fppLoad.kind === 'loading') return fppLoad
    if (fppLoad.kind === 'failed') return { kind: 'failed', reason: `The player list could not be read: ${fppLoad.reason} Type the id.` }
    const taken = new Set(hosts.filter((_, i) => i !== index).map((row) => row.id))
    return { kind: 'loaded', options: savedPlayerIds.filter((id) => !taken.has(id)).map((id) => ({ id, label: id })) }
  }

  const anyDirty = endpointsForm.dirty || instancesForm.dirty || mqttForm.dirty

  // Saved rows keep the saved list's order and new rows follow them, so a saved row's index is its index in the saved list.
  const removeConnection = async ({ kind, id }: Removal) => {
    setRemoval({ kind, id, deleting: true, error: null })
    try {
      if (kind === 'fpp' && fppLoad.kind === 'loaded') {
        const index = fppLoad.response.payload.endpoints.findIndex((row) => row.id === id)
        fppSection.replace(await deleteFPPEndpoint(id, fppLoad.response.revision), index)
        setFppOutcome(null)
      } else if (kind === 'resolume' && resolumeLoad.kind === 'loaded') {
        const index = resolumeLoad.response.payload.instances.findIndex((row) => row.id === id)
        resolumeSection.replace(await deleteResolumeInstance(id, resolumeLoad.response.revision), index)
        setResolumeOutcome(null)
      }
      setRemoval(null)
    } catch (err: unknown) {
      setRemoval({ kind, id, deleting: false, error: describeApiError(err) })
    }
  }
  const deleting = removal?.deleting === true
  const removalOpen = (kind: Removal['kind'], id: string | undefined) => removal !== null && removal.kind === kind && removal.id === id
  const toggleRemoval = (kind: Removal['kind'], id: string) => setRemoval(removalOpen(kind, id) ? null : { kind, id, deleting: false, error: null })

  const saveConnections = async () => {
    setSaving(true)
    setFppOutcome(null)
    setResolumeOutcome(null)
    setMqttOutcome(null)
    const fppMark = endpointsForm.mark()
    const resolumeMark = instancesForm.mark()
    const mqttMark = mqttForm.mark()
    try {
      if (endpointsForm.dirty) {
        const payload = { endpoints }
        try {
          if (fppLoad.kind === 'loaded') {
            const outcome = await guardedSave({
              loaded: fppLoad.response,
              read: getFPPEndpointsConfig,
              write: (revision) => putFPPEndpointsConfig(payload, revision),
            })
            if (outcome.kind === 'saved') {
              endpointsForm.settle(fppMark)
              setFppOutcome({ savedAt: Date.now() })
              fppSection.replace(outcome.response)
            } else if (outcome.kind === 'stale') {
              setFppOutcome({ stale: outcome })
            } else {
              setFppOutcome({ error: outcome.reason })
            }
          } else {
            const outcome = await guardedCreate({ read: getFPPEndpointsConfig, write: (none) => putFPPEndpointsConfig(payload, none) })
            if (outcome.kind === 'created') {
              endpointsForm.settle(fppMark)
              setFppOutcome({ savedAt: Date.now() })
              fppSection.replace(outcome.response)
            } else if (outcome.kind === 'taken') {
              setFppOutcome({ taken: 'Someone else configured FPP players while this was open. Reload and start again.' })
            } else {
              setFppOutcome({ error: outcome.reason })
            }
          }
        } catch (err: unknown) {
          setFppOutcome({ error: describeApiError(err) })
        }
      }

      if (instancesForm.dirty) {
        const payload = { instances }
        try {
          if (resolumeLoad.kind === 'loaded') {
            const outcome = await guardedSave({
              loaded: resolumeLoad.response,
              read: getResolumeInstancesConfig,
              write: (revision) => putResolumeInstancesConfig(payload, revision),
            })
            if (outcome.kind === 'saved') {
              instancesForm.settle(resolumeMark)
              setResolumeOutcome({ savedAt: Date.now() })
              resolumeSection.replace(outcome.response)
            } else if (outcome.kind === 'stale') {
              setResolumeOutcome({ stale: outcome })
            } else {
              setResolumeOutcome({ error: outcome.reason })
            }
          } else {
            const outcome = await guardedCreate({ read: getResolumeInstancesConfig, write: (none) => putResolumeInstancesConfig(payload, none) })
            if (outcome.kind === 'created') {
              instancesForm.settle(resolumeMark)
              setResolumeOutcome({ savedAt: Date.now() })
              resolumeSection.replace(outcome.response)
            } else if (outcome.kind === 'taken') {
              setResolumeOutcome({ taken: 'Someone else configured Resolume while this was open. Reload and start again.' })
            } else {
              setResolumeOutcome({ error: outcome.reason })
            }
          }
        } catch (err: unknown) {
          setResolumeOutcome({ error: describeApiError(err) })
        }
      }

      if (mqttForm.dirty) {
        const request = {
          brokerURL,
          username,
          topicPrefix,
          hosts: hostRowsToMap(hosts),
          ...(newPassword !== '' ? { password: newPassword } : {}),
        }
        try {
          if (mqttLoad.kind === 'loaded') {
            const outcome = await guardedSave({
              loaded: mqttLoad.response,
              read: getFPPMQTTConfig,
              write: (revision) => putFPPMQTTConfig(request, revision),
            })
            if (outcome.kind === 'saved') {
              mqttForm.settle(mqttMark)
              setNewPassword((current) => (current === newPassword ? '' : current))
              setMqttOutcome({ savedAt: Date.now() })
              mqttSection.replace(outcome.response)
            } else if (outcome.kind === 'stale') {
              setMqttOutcome({ stale: outcome })
            } else {
              setMqttOutcome({ error: outcome.reason })
            }
          } else {
            const outcome = await guardedCreate({ read: getFPPMQTTConfig, write: (none) => putFPPMQTTConfig(request, none) })
            if (outcome.kind === 'created') {
              mqttForm.settle(mqttMark)
              setNewPassword((current) => (current === newPassword ? '' : current))
              setMqttOutcome({ savedAt: Date.now() })
              mqttSection.replace(outcome.response)
            } else if (outcome.kind === 'taken') {
              setMqttOutcome({ taken: 'Someone else changed the event feed. Reload and start again.' })
            } else {
              setMqttOutcome({ error: outcome.reason })
            }
          }
        } catch (err: unknown) {
          setMqttOutcome({ error: describeApiError(err) })
        }
      }
    } finally {
      setSaving(false)
    }
  }

  const discard = () => {
    if (fppLoad.kind === 'loaded') setEndpoints(fppLoad.response.payload.endpoints)
    else setEndpoints([])
    if (resolumeLoad.kind === 'loaded') setInstances(resolumeLoad.response.payload.instances)
    else setInstances([])
    if (mqttLoad.kind === 'loaded') {
      setBrokerURL(mqttLoad.response.payload.brokerURL)
      setUsername(mqttLoad.response.payload.username)
      setTopicPrefix(mqttLoad.response.payload.topicPrefix)
      setHosts(hostsMapToRows(mqttLoad.response.payload.hosts))
    } else {
      setBrokerURL('')
      setUsername('')
      setTopicPrefix('')
      setHosts([])
    }
    setNewPassword('')
    endpointsForm.reset()
    instancesForm.reset()
    mqttForm.reset()
    // After a refused save the stored values may have moved, so read them again.
    if (fppOutcome !== null && !('savedAt' in fppOutcome)) fppSection.reload()
    if (resolumeOutcome !== null && !('savedAt' in resolumeOutcome)) resolumeSection.reload()
    if (mqttOutcome !== null && !('savedAt' in mqttOutcome)) mqttSection.reload()
    setFppOutcome(null)
    setResolumeOutcome(null)
    setMqttOutcome(null)
  }

  return (
    <>
      <p className="sm-small sm-muted">Settings <span className="sm-faint">/</span> Connections</p>
      <h2 className="sm-section__title">System connections</h2>

      <NotWiredBanner
        what="Test"
        missing="test endpoint for a configured connection"
        detail="Health comes from the coordinator's polling."
      />

      <Section id="st-fpp" title="FPP players">
        {fppLoad.kind === 'loading' ? (
          <RuledStrip absence="loading" label="Reading" fact="Loading the configured FPP players." />
        ) : fppLoad.kind === 'failed' ? (
          <FailedRead reason={fppLoad.reason} onRetry={fppSection.reload} />
        ) : (
          <>
            {fppLoad.kind === 'notConfigured' && (
              <RuledStrip absence="unavailable" label="Not configured" fact={fppLoad.detail} />
            )}
            <div className="sm-panel sm-stack-4">
              {endpoints.map((endpoint, index) => {
                const health = fppHealthFor(model.fpp, endpoint.id)
                const loadedRow = fppLoad.kind === 'loaded' ? fppLoad.response.payload.endpoints[index] : undefined
                const rowDirty = loadedRow === undefined || loadedRow.id !== endpoint.id || loadedRow.url !== endpoint.url
                return (
                  <div key={index} className="sm-panel">
                    <div className="sm-inline-row sm-inline-row--end">
                      <Field label="Player id" help="Lowercase letters, numbers and hyphens.">
                        {(props) => (
                          <Input {...props}
                            value={endpoint.id}
                            onChange={(e) => {
                              setEndpoints(patchRow(endpoints, index, { id: e.target.value }))
                              endpointsForm.edit()
                            }}
                            className="sm-input--id"
                          />
                        )}
                      </Field>
                      <Field label="Player URL">
                        {(props) => (
                          <Input {...props}
                            value={endpoint.url}
                            onChange={(e) => {
                              setEndpoints(patchRow(endpoints, index, { url: e.target.value }))
                              endpointsForm.edit()
                            }}
                            className="sm-input--address"
                          />
                        )}
                      </Field>
                      <NotWired>
                        <Button>Test</Button>
                      </NotWired>
                      <Button
                        variant="quiet"
                        onClick={() => setDetailInstanceId(endpoint.id)}
                        disabled={endpoint.id === ''}
                      >
                        Pairing and brightness
                      </Button>
                      <Button
                        variant="quiet"
                        disabled={saving || deleting}
                        onClick={() => {
                          if (loadedRow !== undefined) {
                            toggleRemoval('fpp', loadedRow.id)
                            return
                          }
                          setEndpoints(endpoints.filter((_, i) => i !== index))
                          endpointsForm.edit()
                        }}
                      >
                        {removalOpen('fpp', loadedRow?.id) ? 'Cancel' : 'Remove'}
                      </Button>
                      {rowDirty && <StatusPair tone="warn" label="Unsaved" />}
                    </div>
                    {health !== null ? (
                      <p className="sm-small sm-muted">
                        <StatusPair tone={HEALTH_TONE[health.health] ?? 'unknown'} label={health.health} />{' '}
                        {health.lastPollAt !== null ? `Last polled ${formatClock(health.lastPollAt)}` : 'Never polled'}
                        {health.lastPollError !== null && health.lastPollError !== '' && ` · ${health.lastPollError}`}
                      </p>
                    ) : (
                      <p className="sm-small sm-faint">No polling result reported.</p>
                    )}
                    {removal !== null && removalOpen('fpp', loadedRow?.id) && (
                      <DeletePanel
                        key={removal.id}
                        title="Delete this FPP player"
                        confirmValue={removal.id}
                        confirmNoun="the connection's saved id"
                        actionLabel="Delete player"
                        deleting={removal.deleting}
                        error={removal.error}
                        allowed={gate.allowed && !saving}
                        disallowedReason={gate.allowed ? 'Wait for the save to finish.' : gate.reason}
                        onDelete={() => void removeConnection(removal)}
                      >
                        <p className="sm-small sm-muted">Deletes the saved connection now. Emergency stop and weather delay no longer reach this player. Its stored history and pairing are kept, and unsaved changes to other rows stay.</p>
                      </DeletePanel>
                    )}
                  </div>
                )
              })}
            </div>
            <Button
              onClick={() => {
                setEndpoints([...endpoints, { id: '', url: '' }])
                endpointsForm.edit()
              }}
            >
              Add a player
            </Button>
          </>
        )}
        {fppOutcome !== null && 'stale' in fppOutcome && (
          <StaleWriteStrip stale={fppOutcome.stale} onReload={() => { setFppOutcome(null); endpointsForm.reset(); fppSection.reload() }} />
        )}
        {fppOutcome !== null && 'taken' in fppOutcome && (
          <TakenStrip fact={fppOutcome.taken} onReload={() => { setFppOutcome(null); endpointsForm.reset(); fppSection.reload() }} />
        )}
        {fppOutcome !== null && 'error' in fppOutcome && <RuledStrip absence="failed" label="Save failed" fact={fppOutcome.error} />}
      </Section>

      <Section id="st-res" title="Resolume">
        {resolumeLoad.kind === 'loading' ? (
          <RuledStrip absence="loading" label="Reading" fact="Loading the configured Resolume instances." />
        ) : resolumeLoad.kind === 'failed' ? (
          <FailedRead reason={resolumeLoad.reason} onRetry={resolumeSection.reload} />
        ) : (
          <>
            {resolumeLoad.kind === 'notConfigured' && (
              <RuledStrip absence="unavailable" label="Not configured" fact={resolumeLoad.detail} />
            )}
            <div className="sm-panel sm-stack-4">
              {instances.map((instance, index) => {
                const health = resolumeHealthFor(model.resolume, instance.id)
                const loadedRow = resolumeLoad.kind === 'loaded' ? resolumeLoad.response.payload.instances[index] : undefined
                const rowDirty = loadedRow === undefined || loadedRow.id !== instance.id || loadedRow.url !== instance.url || loadedRow.oscPort !== instance.oscPort || (loadedRow.control ?? 'rest') !== (instance.control ?? 'rest')
                return (
                  <div key={index} className="sm-panel">
                    <div className="sm-inline-row sm-inline-row--end">
                      <Field label="Instance id">
                        {(props) => (
                          <Input {...props}
                            value={instance.id}
                            onChange={(e) => {
                              setInstances(patchRow(instances, index, { id: e.target.value }))
                              instancesForm.edit()
                            }}
                            className="sm-input--id"
                          />
                        )}
                      </Field>
                      <Field label="Instance URL">
                        {(props) => (
                          <Input {...props}
                            value={instance.url}
                            onChange={(e) => {
                              setInstances(patchRow(instances, index, { url: e.target.value }))
                              instancesForm.edit()
                            }}
                            className="sm-input--address"
                          />
                        )}
                      </Field>
                      <Field label="OSC port" help="Arena's OSC input, used for layer fades. Empty means 7000.">
                        {(props) => (
                          <Input {...props}
                            type="number"
                            min={1}
                            max={65535}
                            placeholder="7000"
                            value={instance.oscPort ?? ''}
                            onChange={(e) => {
                              const next: ConfigResolumeInstance = { ...instance }
                              delete next.oscPort
                              if (e.target.value !== '') next.oscPort = Number(e.target.value)
                              setInstances(instances.map((row, i) => (i === index ? next : row)))
                              instancesForm.edit()
                            }}
                            className="sm-input--narrow"
                          />
                        )}
                      </Field>
                      <Field label="Control" help="OSC-only control does not confirm command results.">
                        {(props) => (
                          <Select {...props}
                            value={instance.control ?? 'rest'}
                            onChange={(e) => {
                              setInstances(patchRow(instances, index, { control: e.target.value === 'osc' ? 'osc' : 'rest' }))
                              instancesForm.edit()
                            }}
                          >
                            <option value="rest">REST and OSC</option>
                            <option value="osc">OSC only</option>
                          </Select>
                        )}
                      </Field>
                      <NotWired>
                        <Button>Test</Button>
                      </NotWired>
                      <Button
                        variant="quiet"
                        disabled={saving || deleting}
                        onClick={() => {
                          if (loadedRow !== undefined) {
                            toggleRemoval('resolume', loadedRow.id)
                            return
                          }
                          setInstances(instances.filter((_, i) => i !== index))
                          instancesForm.edit()
                        }}
                      >
                        {removalOpen('resolume', loadedRow?.id) ? 'Cancel' : 'Remove'}
                      </Button>
                      {rowDirty && <StatusPair tone="warn" label="Unsaved" />}
                    </div>
                    {rowDirty && loadedRow !== undefined && (
                      <p className="sm-small sm-muted">
                        Still polling the saved value <span className="sm-data">{loadedRow.url}</span> until you save.
                      </p>
                    )}
                    {health !== null && health.control === 'osc' ? (
                      <p className="sm-small sm-muted">
                        {health.observations.find((o) => o.signal === 'resolume.reachable')?.reason ?? health.health}
                      </p>
                    ) : health !== null ? (
                      <p className="sm-small sm-muted">
                        <StatusPair tone={HEALTH_TONE[health.health] ?? 'unknown'} label={health.health} />
                      </p>
                    ) : (
                      <p className="sm-small sm-faint">No polling result reported.</p>
                    )}
                    {removal !== null && removalOpen('resolume', loadedRow?.id) && (
                      <DeletePanel
                        key={removal.id}
                        title="Delete this Resolume instance"
                        confirmValue={removal.id}
                        confirmNoun="the connection's saved id"
                        actionLabel="Delete instance"
                        deleting={removal.deleting}
                        error={removal.error}
                        allowed={gate.allowed && !saving}
                        disallowedReason={gate.allowed ? 'Wait for the save to finish.' : gate.reason}
                        onDelete={() => void removeConnection(removal)}
                      >
                        <p className="sm-small sm-muted">Deletes the saved connection now. Emergency stop and weather delay no longer reach this instance. Its stored history is kept, and unsaved changes to other rows stay.</p>
                      </DeletePanel>
                    )}
                  </div>
                )
              })}
            </div>
            <Button
              onClick={() => {
                setInstances([...instances, { id: '', url: '' }])
                instancesForm.edit()
              }}
            >
              Add an instance
            </Button>
          </>
        )}
        {resolumeOutcome !== null && 'stale' in resolumeOutcome && (
          <StaleWriteStrip stale={resolumeOutcome.stale} onReload={() => { setResolumeOutcome(null); instancesForm.reset(); resolumeSection.reload() }} />
        )}
        {resolumeOutcome !== null && 'taken' in resolumeOutcome && (
          <TakenStrip fact={resolumeOutcome.taken} onReload={() => { setResolumeOutcome(null); instancesForm.reset(); resolumeSection.reload() }} />
        )}
        {resolumeOutcome !== null && 'error' in resolumeOutcome && (
          <RuledStrip absence="failed" label="Save failed" fact={resolumeOutcome.error} />
        )}
      </Section>

      <Section id="st-mqtt" title="Event feed">
        {mqttLoad.kind === 'loading' ? (
          <RuledStrip absence="loading" label="Reading" fact="Loading the event feed configuration." />
        ) : mqttLoad.kind === 'failed' ? (
          <FailedRead reason={mqttLoad.reason} onRetry={mqttSection.reload} />
        ) : (
          <>
            {mqttLoad.kind === 'notConfigured' && (
              <RuledStrip absence="unavailable" label="Not configured" fact={mqttLoad.detail} />
            )}
            <div className="sm-grid sm-form-column">
              <Field label="Broker">
                {(props) => (
                  <Input {...props}
                    value={brokerURL}
                    onChange={(e) => {
                      setBrokerURL(e.target.value)
                      mqttForm.edit()
                    }}
                  />
                )}
              </Field>
              <Field label="Username">
                {(props) => (
                  <Input {...props}
                    value={username}
                    onChange={(e) => {
                      setUsername(e.target.value)
                      mqttForm.edit()
                    }}
                  />
                )}
              </Field>
              <Field label="Topic prefix">
                {(props) => (
                  <Input {...props}
                    value={topicPrefix}
                    onChange={(e) => {
                      setTopicPrefix(e.target.value)
                      mqttForm.edit()
                    }}
                  />
                )}
              </Field>
              <Field label={mqttLoad.kind === 'loaded' && mqttLoad.response.payload.passwordSet ? 'A password is set. Set a new one' : 'No password is set. Set one'}>
                {(props) => (
                  <Input {...props}
                    type="password"
                    value={newPassword}
                    autoComplete="new-password"
                    onChange={(e) => {
                      setNewPassword(e.target.value)
                      mqttForm.edit()
                    }}
                  />
                )}
              </Field>
            </div>
            <div className="sm-stack-3" data-testid="mqtt-hosts">
              <p className="sm-field__label">Players on this feed</p>
              <p className="sm-small sm-muted">
                One row per player: its id and the host name FPP publishes under.
              </p>
              <div className="sm-panel sm-stack-4">
                {hosts.map((row, index) => (
                  <div key={index} className="sm-inline-row sm-inline-row--end">
                    <KnownValueField
                      label="Host id"
                      known={feedPlayers(index)}
                      value={row.id}
                      onChange={(id) => {
                        setHosts(patchRow(hosts, index, { id }))
                        mqttForm.edit()
                      }}
                      prompt="Select a player…"
                      none={savedPlayerIds.length === 0 ? 'No FPP player is saved. Add and save one first.' : 'Every saved player is on the feed. Add and save another player first.'}
                      noneDetail={<a href="#st-fpp">Go to FPP players</a>}
                    />
                    <Field label="Host name">
                      {(props) => (
                        <Input {...props}
                          value={row.hostName}
                          placeholder={row.id !== '' ? row.id : 'Same as the id'}
                          onChange={(e) => {
                            setHosts(patchRow(hosts, index, { hostName: e.target.value }))
                            mqttForm.edit()
                          }}
                          className="sm-input--id"
                        />
                      )}
                    </Field>
                    <Button
                      variant="quiet"
                      onClick={() => {
                        setHosts(hosts.filter((_, i) => i !== index))
                        mqttForm.edit()
                      }}
                    >
                      Remove
                    </Button>
                  </div>
                ))}
              </div>
              <Button
                onClick={() => {
                  setHosts([...hosts, { id: '', hostName: '' }])
                  mqttForm.edit()
                }}
              >
                Add a player to the feed
              </Button>
            </div>
          </>
        )}
        {mqttOutcome !== null && 'stale' in mqttOutcome && (
          <StaleWriteStrip stale={mqttOutcome.stale} onReload={() => { setMqttOutcome(null); mqttForm.reset(); mqttSection.reload() }} />
        )}
        {mqttOutcome !== null && 'taken' in mqttOutcome && (
          <TakenStrip fact={mqttOutcome.taken} onReload={() => { setMqttOutcome(null); mqttForm.reset(); mqttSection.reload() }} />
        )}
        {mqttOutcome !== null && 'error' in mqttOutcome && <RuledStrip absence="failed" label="Save failed" fact={mqttOutcome.error} />}
      </Section>

      <FPPConnectSettings />

      <ButtonRow>
        <Button
          variant="primary"
          onClick={saveConnections}
          disabled={!anyDirty || saving || deleting || !gate.allowed}
          title={gate.allowed ? undefined : gate.reason}
        >
          {saving ? 'Saving…' : 'Save connections'}
        </Button>
        <Button variant="quiet" onClick={discard} disabled={!anyDirty || saving || deleting}>
          Discard changes
        </Button>
        <div className="sm-push-end">
          <p className="sm-small sm-faint">FPP players</p>
          <RevisionHistory id="st-fpp-rev" fetch={getFPPEndpointsConfigRevisions} reloadKey={fppSection.version} />
          <p className="sm-small sm-faint">Resolume</p>
          <RevisionHistory id="st-res-rev" fetch={getResolumeInstancesConfigRevisions} reloadKey={resolumeSection.version} />
          <p className="sm-small sm-faint">Event feed</p>
          <RevisionHistory id="st-mqtt-rev" fetch={getFPPMQTTConfigRevisions} reloadKey={mqttSection.version} />
        </div>
      </ButtonRow>

      <SettingsReleaseCheck />

      <Drawer open={detailInstanceId !== null} onClose={() => setDetailInstanceId(null)} labelledBy="fpp-instance-detail-title" width="wide">
        {detailInstanceId !== null && <FPPInstanceDetail instanceId={detailInstanceId} />}
      </Drawer>
    </>
  )
}

/** The FPP endpoint detail (Settings > Connections > the FPP instance): pairing, and this player's brightness readout and excluded channels. */
function FPPInstanceDetail({ instanceId }: { instanceId: string }) {
  const model = useModelContext()
  const instance = fppHealthFor(model.fpp, instanceId)
  return (
    <div className="sm-stack-5">
      <h2 id="fpp-instance-detail-title" className="sm-heading">{instanceId}</h2>
      <PairingSection instanceId={instanceId} />
      <BrightnessSection instanceId={instanceId} observations={instance?.observations ?? []} />
    </div>
  )
}

function PairingSection({ instanceId }: { instanceId: string }) {
  const model = useModelContext()
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'principal:write')
  const [state, setState] = useState<FPPPairingStateResponse | null>(null)
  const [readError, setReadError] = useState<string | null>(null)
  const [code, setCode] = useState('')
  const [pairing, setPairing] = useState(false)
  const [pairError, setPairError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    const read = () => {
      getFPPPairing(instanceId)
        .then((response) => {
          if (!cancelled) setState(response)
        })
        .catch((err: unknown) => {
          if (!cancelled) setReadError(describeApiError(err))
        })
    }
    read()
    const interval = setInterval(() => {
      if (state?.state === 'waiting') read()
    }, 3000)
    return () => {
      cancelled = true
      clearInterval(interval)
    }
  }, [instanceId, state?.state])

  const startPairing = () => {
    setPairing(true)
    setPairError(null)
    postFPPPairing(instanceId, normalizePairingCode(code))
      .then((response) => {
        setState({ serverTime: response.serverTime, state: response.state, code: response.code, expiresAt: response.expiresAt, pairedAt: null, principalId: response.principalId })
        setCode('')
      })
      .catch((err: unknown) => setPairError(describeApiError(err)))
      .finally(() => setPairing(false))
  }

  return (
    <Section id="fpp-instance-pairing-title" title="Pairing">
      {readError !== null ? (
        <RuledStrip absence="failed" label="Read failed" fact={readError} />
      ) : state === null ? (
        <RuledStrip absence="loading" label="Reading" fact="Loading this instance's pairing state." />
      ) : (
        <p className="sm-body">{pairingSentence(state)}</p>
      )}
      <div className="sm-inline-row">
        <Input
          aria-label="Pairing code"
          placeholder="XXXX-XXXX"
          value={code}
          onChange={(e) => setCode(e.target.value)}
          className="sm-input--narrow"
        />
        <Button
          variant="primary"
          onClick={startPairing}
          disabled={pairing || code.trim() === '' || !gate.allowed}
          title={gate.allowed ? undefined : gate.reason}
        >
          {pairing ? 'Pairing…' : 'Pair'}
        </Button>
      </div>
      {pairError !== null && <RuledStrip absence="failed" label="Pairing failed" fact={pairError} />}
    </Section>
  )
}

function FactCell<T>({ fact, render }: { fact: SignalFact<T>; render: (value: T) => string }) {
  if (fact.kind === 'absent') return <AbsenceLabel absence={fact.absence} label={fact.label} />
  return <span className="sm-data">{render(fact.value)}</span>
}

/** One entry per distinct reason among the absent facts, so a shared reason is stated once. */
function absentFacts(facts: readonly SignalFact<unknown>[]) {
  const seen = new Map<string, Extract<SignalFact<unknown>, { kind: 'absent' }>>()
  for (const f of facts) if (f.kind === 'absent' && !seen.has(f.fact)) seen.set(f.fact, f)
  return [...seen.values()]
}

function BrightnessSection({ instanceId, observations }: { instanceId: string; observations: readonly Evidence[] }) {
  const model = useModelContext()
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'fpp:command')
  const readout = brightnessReadout(observations)
  const absentReasons = absentFacts([readout.ceiling, readout.transitionGain, readout.effectiveOutput, readout.fadeActive, readout.excludedRanges])

  return (
    <Section id="fpp-instance-brightness-title" title="Brightness">
      <DisplayBrightnessPlayerReadout instanceId={instanceId} />
      <DefinitionStrip
        items={[
          { term: 'Ceiling', value: <FactCell fact={readout.ceiling} render={(v) => `${v}%`} /> },
          { term: 'Transition gain', value: <FactCell fact={readout.transitionGain} render={(v) => `${v}%`} /> },
          { term: 'Effective output', value: <FactCell fact={readout.effectiveOutput} render={(v) => `${v}%`} /> },
          { term: 'Fade', value: <FactCell fact={readout.fadeActive} render={(v) => (v ? 'Fading' : 'Not fading')} /> },
          { term: 'Excluded channels', value: <FactCell fact={readout.excludedRanges} render={(v) => v} /> },
        ]}
      />
      <ExcludedRangesField instanceId={instanceId} reported={readout.excludedRanges} allowed={gate.allowed} deniedReason={gate.allowed ? undefined : gate.reason} />
      {absentReasons.map((reason) => (
        <RuledStrip key={reason.fact} absence={reason.absence} label={reason.label} fact={reason.fact} />
      ))}
    </Section>
  )
}

type ExcludedRangesOutcome = { kind: 'ok'; sentence: string } | { kind: 'unconfirmed' | 'failed'; reason: string }

function excludedRangesOutcome(response: FPPBrightnessExcludedRangesResponse): ExcludedRangesOutcome {
  if (response.excludedRanges === undefined) return { kind: 'unconfirmed', reason: response.command.outcomeReason }
  if (response.excludedRanges.length === 0) return { kind: 'ok', sentence: 'Saved. The player now excludes no channels.' }
  return { kind: 'ok', sentence: `Saved. The player now excludes ${formatChannelRanges(response.excludedRanges)}.` }
}

/** The channel ranges the ceiling leaves alone: a text field in the form the CLI takes, saved whole. */
function ExcludedRangesField({ instanceId, reported, allowed, deniedReason }: { instanceId: string; reported: SignalFact<string>; allowed: boolean; deniedReason: string | undefined }) {
  const reportedText = reported.kind === 'value' ? reported.value : ''
  const [draft, setDraft] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [formError, setFormError] = useState<string | undefined>(undefined)
  const [outcome, setOutcome] = useState<ExcludedRangesOutcome | null>(null)

  const save = () => {
    const ranges = parseChannelRanges(draft ?? reportedText)
    setOutcome(null)
    if (ranges === null) {
      setFormError(CHANNEL_RANGES_FORM_ERROR)
      return
    }
    setFormError(undefined)
    setSaving(true)
    putFPPBrightnessExcludedRanges(instanceId, ranges)
      .then((response) => {
        const next = excludedRangesOutcome(response)
        setOutcome(next)
        if (next.kind === 'ok') setDraft(null)
      })
      .catch((err: unknown) => setOutcome({ kind: 'failed', reason: describeApiError(err) }))
      .finally(() => setSaving(false))
  }

  return (
    <>
      <Field label="Channels excluded from brightness control" help="Enter start-count pairs separated by commas, such as 1-512, 1025-512." error={formError}>
        {(props) => (
          <Input
            {...props}
            type="text"
            value={draft ?? reportedText}
            onChange={(e) => { setDraft(e.target.value); setFormError(undefined) }}
            disabled={!allowed}
            title={deniedReason}
          />
        )}
      </Field>
      <ButtonRow>
        <Button variant="primary" disabled={!allowed || saving || draft === null} title={deniedReason} onClick={save}>{saving ? 'Saving…' : 'Save excluded channels'}</Button>
      </ButtonRow>
      {outcome !== null && (outcome.kind === 'ok' ? (
        <p className="sm-small sm-muted">{outcome.sentence}</p>
      ) : (
        <RuledStrip absence="failed" label={outcome.kind === 'unconfirmed' ? 'Not confirmed' : 'Not saved'} fact={outcome.reason} />
      ))}
    </>
  )
}

function FPPConnectSettings() {
  const model = useModelContext()
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')
  const section = useConfigLoad(getFPPConnectSettingsConfig)
  const load = section.load
  const [enabled, setEnabled] = useState(true)
  const [maxFileBytes, setMaxFileBytes] = useState('')
  const [maxAssetDirBytes, setMaxAssetDirBytes] = useState('')
  const form = useDirty()
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useFillFromLoad(load, () => {
    if (form.dirty || load.kind !== 'loaded') return
    setEnabled(load.response.payload.enabled)
    setMaxFileBytes(String(load.response.payload.maxFileBytes))
    setMaxAssetDirBytes(String(load.response.payload.maxAssetDirBytes))
  })

  const save = () => {
    const file = Number(maxFileBytes)
    const total = Number(maxAssetDirBytes)
    if (!Number.isSafeInteger(file) || file < 1 || !Number.isSafeInteger(total) || total < file) {
      setError('Use whole bytes. The total limit must be at least the per-file limit.')
      return
    }
    setSaving(true)
    setError(null)
    const mark = form.mark()
    putFPPConnectSettingsConfig({ enabled, maxFileBytes: file, maxAssetDirBytes: total })
      .then((response) => { form.settle(mark); section.replace(response) })
      .catch((err: unknown) => setError(describeApiError(err)))
      .finally(() => setSaving(false))
  }

  return (
    <Section id="st-fppconnect" title="FPP Connect">
      {load.kind === 'loading' ? <RuledStrip absence="loading" label="Reading" fact="Loading FPP Connect settings." /> : load.kind === 'failed' ? <FailedRead reason={load.reason} onRetry={section.reload} /> : (
        <>
          <Choice type="checkbox" checked={enabled} onChange={(e) => { setEnabled(e.target.checked); form.edit() }} label="Enable xLights uploads" />
          <div className="sm-grid sm-form-column sm-stack-3">
            <Field label="Maximum file bytes">
              {(props) => <Input {...props} type="number" min="1" value={maxFileBytes} onChange={(e) => { setMaxFileBytes(e.target.value); form.edit() }} />}
            </Field>
            <Field label="Maximum asset-directory bytes">
              {(props) => <Input {...props} type="number" min="1" value={maxAssetDirBytes} onChange={(e) => { setMaxAssetDirBytes(e.target.value); form.edit() }} />}
            </Field>
          </div>
          <ButtonRow>
            <Button variant="primary" disabled={!form.dirty || saving || !gate.allowed} title={gate.allowed ? undefined : gate.reason} onClick={save}>{saving ? 'Saving…' : 'Save FPP Connect settings'}</Button>
            <div className="sm-push-end">
              <RevisionHistory id="st-fppconnect-rev" fetch={getFPPConnectSettingsConfigRevisions} reloadKey={section.version} />
            </div>
          </ButtonRow>
        </>
      )}
      {error !== null && <RuledStrip absence="failed" label="Save failed" fact={error} />}
    </Section>
  )
}
