import { useEffect, useState } from 'react'
import { listIntegrationBrokers, type IntegrationBroker } from '../api'
import { describeApiError } from '../domain/session'
import { Field, Input, RuledStrip, Select } from '../kit'

export type BrokersState = { kind: 'loading' } | { kind: 'loaded'; brokers: IntegrationBroker[] } | { kind: 'failed'; reason: string }

export function useIntegrationBrokers(): BrokersState {
  const [state, setState] = useState<BrokersState>({ kind: 'loading' })
  useEffect(() => {
    let cancelled = false
    listIntegrationBrokers()
      .then((response) => {
        if (!cancelled) setState({ kind: 'loaded', brokers: response.brokers })
      })
      .catch((err: unknown) => {
        if (!cancelled) setState({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [])
  return state
}

/** A configured MQTT broker. A saved id outside the list stays selected; an unreadable list falls back to typing. */
export function BrokerField({
  value,
  brokers,
  onChange,
  help,
  disabled,
  allowNone = false,
}: {
  value: string
  brokers: BrokersState
  onChange: (broker: string) => void
  help?: string
  disabled?: boolean
  /** Always offer an empty choice, for a setting that may be saved without a broker. */
  allowNone?: boolean
}) {
  const withHelp = (fact: string) => (help === undefined ? fact : `${fact} ${help}`)
  if (brokers.kind !== 'loaded') {
    return (
      <Field label="Broker" help={withHelp(brokers.kind === 'failed' ? `The broker list could not be read: ${brokers.reason}` : 'Reading the broker list.')}>
        {(props) => <Input {...props} className="sm-data" value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)} />}
      </Field>
    )
  }
  const missing = value !== '' && !brokers.brokers.some((b) => b.id === value)
  return (
    <>
      <Field label="Broker" help={missing ? withHelp(`Broker ${value} no longer exists. Pick another one.`) : help}>
        {(props) => (
          <Select {...props} className="sm-data" value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
            {(allowNone || value === '') && <option value="">{allowNone ? 'No broker' : 'Pick a broker'}</option>}
            {missing && <option value={value}>{value}</option>}
            {brokers.brokers.map((b) => (
              <option key={b.id} value={b.id}>
                {b.builtIn ? `${b.id}, the built-in broker` : b.id}
              </option>
            ))}
          </Select>
        )}
      </Field>
      {brokers.brokers.length === 0 && <RuledStrip absence="empty" label="No MQTT brokers" fact="No MQTT broker is set up. Add one in Settings, MQTT brokers." />}
    </>
  )
}
