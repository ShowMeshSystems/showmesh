import { useEffect, useState } from 'react'
import { ApiError, PROBLEM_TYPE, deleteIntegrationBroker, listIntegrationBrokers, putIntegrationBroker, type IntegrationBroker } from '../api'
import { Button, ButtonRow, Choice, ConfirmDialog, DefinitionStrip, Field, FieldGrid, Input, RuledStrip, Section, StatusPair } from '../kit'
import { useModelContext } from '../app/ModelContext'
import { describeApiError, evaluateScope } from '../domain/session'
import { brokerDraftDirty, brokerDraftError, brokerRequest, draftFrom, emptyDraft, replaceBroker, topicRule, type BrokerCards, type BrokerDraft } from './mqttBrokersModel'

type LoadState =
  | { kind: 'loading' }
  | ({ kind: 'loaded'; editsBlocked: string; notices: string[] } & BrokerCards)
  | { kind: 'failed'; reason: string }

/** `card` is the broker id, or null for the new broker card. `id` is the broker the request named. */
type CardError = { card: string | null; id: string; reason: string; conflict: boolean }

/** Settings › MQTT brokers: where an MQTT action can publish. */
export function SettingsMQTTBrokers() {
  const model = useModelContext()
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')
  const [load, setLoad] = useState<LoadState>({ kind: 'loading' })
  const [adding, setAdding] = useState<BrokerDraft | null>(null)
  const [busy, setBusy] = useState<{ id: string; saving: boolean } | null>(null)
  const [error, setError] = useState<CardError | null>(null)
  const [removing, setRemoving] = useState<IntegrationBroker | null>(null)
  const [gone, setGone] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false
    listIntegrationBrokers()
      .then((response) => {
        if (cancelled) return
        const drafts = response.brokers.filter((b) => !b.builtIn).map(draftFrom)
        setLoad({ kind: 'loaded', editsBlocked: response.editsBlocked, notices: response.notices, brokers: response.brokers, drafts })
      })
      .catch((err: unknown) => {
        if (!cancelled) setLoad({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [])

  const blocked = load.kind === 'loaded' && load.editsBlocked !== ''
  const canEdit = gate.allowed && !blocked
  const editTitle = !gate.allowed ? gate.reason : blocked && load.kind === 'loaded' ? load.editsBlocked : undefined
  const taken = load.kind === 'loaded' ? load.brokers.map((b) => b.id) : []
  const drafts = load.kind === 'loaded' ? load.drafts : []

  const replace = (id: string, current: IntegrationBroker | null) => {
    setLoad((prev) => (prev.kind === 'loaded' ? { ...prev, ...replaceBroker(prev, id, current) } : prev))
  }

  const fail = (card: string | null, id: string, err: unknown) => {
    const conflict = err instanceof ApiError && err.problemType === PROBLEM_TYPE.configRevisionPreconditionFailed
    setError({ card, id, reason: describeApiError(err), conflict })
  }

  const save = (draft: BrokerDraft) => {
    const id = draft.id.trim()
    const card = draft.loaded === null ? null : id
    setBusy({ id, saving: true })
    setError(null)
    setGone(null)
    putIntegrationBroker(id, brokerRequest(draft), draft.loaded?.revision ?? 'none')
      .then((response) => {
        replace(id, response.broker)
        if (card === null) setAdding(null)
      })
      .catch((err: unknown) => fail(card, id, err))
      .finally(() => setBusy(null))
  }

  const loadCurrent = (card: string | null, id: string) => {
    setBusy({ id, saving: false })
    setGone(null)
    listIntegrationBrokers()
      .then((response) => {
        const current = response.brokers.find((b) => b.id === id) ?? null
        replace(id, current)
        setError(null)
        if (current === null) setGone(id)
      })
      .catch((err: unknown) => setError({ card, id, reason: describeApiError(err), conflict: true }))
      .finally(() => setBusy(null))
  }

  const remove = (broker: IntegrationBroker) => {
    setBusy({ id: broker.id, saving: false })
    setError(null)
    setGone(null)
    deleteIntegrationBroker(broker.id)
      .then(() => replace(broker.id, null))
      .catch((err: unknown) => fail(broker.id, broker.id, err))
      .finally(() => {
        setBusy(null)
        setRemoving(null)
      })
  }

  const patch = (id: string, change: Partial<BrokerDraft>) => {
    setLoad((prev) => (prev.kind === 'loaded' ? { ...prev, drafts: prev.drafts.map((d) => (d.id === id ? { ...d, ...change } : d)) } : prev))
  }

  const addingNow = adding !== null && busy?.saving === true && busy.id === adding.id.trim()

  const errorStrip = (card: string | null) =>
    error !== null &&
    error.card === card && (
      <>
        <RuledStrip absence="failed" label="Not saved" fact={error.reason} />
        {error.conflict && (
          <ButtonRow>
            <Button disabled={busy !== null} onClick={() => loadCurrent(card, error.id)}>
              Load current version
            </Button>
            <span className="sm-small sm-muted">{card === null ? 'This new broker entry is kept.' : 'Loading it replaces your edits to this broker.'}</span>
          </ButtonRow>
        )}
      </>
    )

  return (
    <>
      <p className="sm-small sm-muted">Settings <span className="sm-faint">/</span> MQTT brokers</p>
      <h2 className="sm-section__title">MQTT action brokers</h2>

      {load.kind === 'loading' ? (
        <RuledStrip absence="loading" label="Reading" fact="Loading the MQTT brokers." />
      ) : load.kind === 'failed' ? (
        <RuledStrip absence="failed" label="Read failed" fact={load.reason} />
      ) : (
        <>
          {blocked && <RuledStrip absence="stale" label="Set on the coordinator" fact={load.editsBlocked} />}
          {load.notices.map((notice) => (
            <RuledStrip key={notice} absence="failed" label="Needs attention" fact={notice} />
          ))}

          {load.brokers.filter((b) => b.builtIn).map((b) => (
            <Section key={b.id} id="st-mqtt-builtin" title="Built-in broker" detail="ShowMesh credentials permit access only to the topics below.">
              <DefinitionStrip
                items={[
                  { term: 'Id', value: b.id },
                  { term: 'Address', value: b.url },
                  { term: 'Topics', value: topicRule(b) },
                ]}
              />
            </Section>
          ))}

          <Section id="st-mqtt-brokers" title="Other brokers" detail="A password is stored and never shown again.">
            {gone !== null && <RuledStrip absence="empty" label="Removed" fact={`The ${gone} broker was removed. You can add it again.`} />}
            {drafts.length === 0 && adding === null ? (
              <RuledStrip absence="empty" label="No other brokers" fact={load.brokers.some((b) => b.builtIn) ? 'Only the built-in broker is set. Add another broker to publish somewhere else.' : 'No broker is available to MQTT actions. Add a broker to publish to.'} />
            ) : (
              <div className="sm-stack-4">
                {drafts.map((draft) => {
                  const problem = brokerDraftError(draft, [])
                  const dirty = brokerDraftDirty(draft)
                  return (
                    <div key={draft.id} className="sm-panel sm-stack-4">
                      <h3 className="sm-subsection__title">{draft.id}</h3>
                      <BrokerFields draft={draft} disabled={!canEdit || busy?.id === draft.id} onChange={(change) => patch(draft.id, change)} />
                      <ButtonRow>
                        <Button
                          variant="primary"
                          disabled={!canEdit || !dirty || problem !== null || busy !== null}
                          title={editTitle ?? problem ?? undefined}
                          onClick={() => save(draft)}
                        >
                          {busy?.saving === true && busy.id === draft.id ? 'Saving…' : 'Save'}
                        </Button>
                        <Button variant="quiet" disabled={!canEdit || busy !== null} title={editTitle} onClick={() => draft.loaded !== null && setRemoving(draft.loaded)}>
                          Remove
                        </Button>
                        {dirty && <StatusPair tone="warn" label="Unsaved" />}
                        {problem !== null && dirty && <span className="sm-small sm-muted">{problem}</span>}
                      </ButtonRow>
                      {errorStrip(draft.id)}
                    </div>
                  )
                })}
                {adding !== null && (
                  <div className="sm-panel sm-stack-4">
                    <h3 className="sm-subsection__title">New broker</h3>
                    <BrokerFields draft={adding} disabled={!canEdit || addingNow} onChange={(change) => setAdding({ ...adding, ...change })} />
                    <ButtonRow>
                      <Button
                        variant="primary"
                        disabled={!canEdit || brokerDraftError(adding, taken) !== null || busy !== null}
                        title={editTitle ?? brokerDraftError(adding, taken) ?? undefined}
                        onClick={() => save(adding)}
                      >
                        {addingNow ? 'Adding…' : 'Add broker'}
                      </Button>
                      <Button
                        variant="quiet"
                        disabled={addingNow}
                        onClick={() => {
                          setAdding(null)
                          if (error?.card === null) setError(null)
                        }}
                      >
                        Cancel
                      </Button>
                      {adding.id !== '' && brokerDraftError(adding, taken) !== null && <span className="sm-small sm-muted">{brokerDraftError(adding, taken)}</span>}
                    </ButtonRow>
                    {errorStrip(null)}
                  </div>
                )}
              </div>
            )}
            {adding === null && (
              <Button disabled={!canEdit} title={editTitle} onClick={() => setAdding(emptyDraft())}>
                Add a broker
              </Button>
            )}
          </Section>
        </>
      )}

      <ConfirmDialog
        open={removing !== null}
        title={removing === null ? '' : `Remove the ${removing.id} broker?`}
        detail="Actions and Home Assistant event settings that use it must move to another broker first. Its saved password is deleted."
        confirmLabel="Remove broker"
        busy={busy !== null}
        onConfirm={() => removing !== null && remove(removing)}
        onCancel={() => setRemoving(null)}
      />
    </>
  )
}

function BrokerFields({ draft, disabled, onChange }: { draft: BrokerDraft; disabled: boolean; onChange: (change: Partial<BrokerDraft>) => void }) {
  const isNew = draft.loaded === null
  const passwordHelp = isNew ? undefined : draft.loaded?.passwordSet ? 'A password is saved. Leave this empty to keep it.' : 'No password is saved.'
  return (
    <>
      <FieldGrid>
        {isNew && (
          <Field label="Id" help="Actions reference this permanent broker ID.">
            {(props) => <Input {...props} value={draft.id} disabled={disabled} onChange={(e) => onChange({ id: e.target.value })} className="sm-input--id" />}
          </Field>
        )}
        <Field label="Address" help="For example tcp://10.0.0.5:1883.">
          {(props) => <Input {...props} value={draft.url} disabled={disabled} onChange={(e) => onChange({ url: e.target.value })} className="sm-input--address" />}
        </Field>
        <Field label="Username">
          {(props) => <Input {...props} value={draft.username} disabled={disabled} autoComplete="off" onChange={(e) => onChange({ username: e.target.value })} />}
        </Field>
        <Field label={isNew ? 'Password' : 'New password'} help={passwordHelp}>
          {(props) => (
            <Input
              {...props}
              type="password"
              value={draft.password}
              disabled={disabled || draft.clearPassword}
              autoComplete="new-password"
              onChange={(e) => onChange({ password: e.target.value })}
            />
          )}
        </Field>
      </FieldGrid>
      {!isNew && draft.loaded?.passwordSet === true && (
        <Choice type="checkbox" checked={draft.clearPassword} disabled={disabled} onChange={(e) => onChange({ clearPassword: e.target.checked, password: '' })} label="Delete the saved password" />
      )}
    </>
  )
}
