import { useState, type ReactNode } from 'react'
import { Field, Input, RuledStrip, Select } from '../kit'

export type KnownValues = { kind: 'loading' } | { kind: 'loaded'; options: readonly { id: string; label: string }[] } | { kind: 'failed'; reason: string }

/** A value picked from what ShowMesh knows. A value outside the list stays selected and marked; an unreadable list falls back to typing. */
export function KnownValueField({
  label,
  help,
  known,
  value,
  onChange,
  prompt,
  none,
  noneDetail,
  unlisted = 'not found',
}: {
  label: string
  help?: ReactNode
  known: KnownValues
  value: string
  onChange: (value: string) => void
  /** The unchosen option, e.g. "Select a sequence…". */
  prompt: string
  /** What to do when the list is empty: the fact, then the action. */
  none: string
  /** Where to go to fill an empty list. */
  noneDetail?: ReactNode
  /** Why the current value is not offered. */
  unlisted?: string
}) {
  if (known.kind === 'failed') {
    return (
      <Field label={label} help={known.reason}>
        {(props) => <Input {...props} value={value} onChange={(event) => onChange(event.target.value)} />}
      </Field>
    )
  }
  if (known.kind === 'loaded' && known.options.length === 0 && value === '') {
    return (
      <div className="sm-field" role="group" aria-label={label}>
        <span className="sm-field__label">{label}</span>
        <RuledStrip absence="empty" label="None" fact={none} detail={noneDetail} />
      </div>
    )
  }
  const options = known.kind === 'loaded' ? known.options : []
  const listed = options.some((option) => option.id === value)
  return (
    <Field label={label} help={known.kind === 'loaded' && options.length === 0 ? none : help}>
      {(props) => (
        <Select {...props} value={value} disabled={known.kind === 'loading'} onChange={(event) => onChange(event.target.value)}>
          <option value="">{known.kind === 'loading' ? 'Reading…' : prompt}</option>
          {value !== '' && !listed && <option value={value}>{known.kind === 'loading' ? value : `${value}, ${unlisted}`}</option>}
          {options.map((option) => (
            <option key={option.id} value={option.id}>
              {option.label}
            </option>
          ))}
        </Select>
      )}
    </Field>
  )
}

const OTHER = '\u0000other'

/** A known value or a new one: "Other" opens a text field. Typing is the fallback when there is no list. */
export function KnownOrNewField({
  label,
  help,
  known,
  value,
  onChange,
  prompt,
  otherLabel,
  newLabel,
  unlisted,
}: {
  label: string
  help: string
  known: KnownValues
  value: string
  onChange: (value: string) => void
  prompt: string
  /** The option that opens the text field. */
  otherLabel: string
  /** The text field's label. */
  newLabel: string
  /** Shown when the typed or saved value is not in the list. */
  unlisted: string
}) {
  const [other, setOther] = useState(false)
  const options = known.kind === 'loaded' ? known.options : []
  if (known.kind === 'failed' || (known.kind === 'loaded' && options.length === 0)) {
    return (
      <Field label={label} help={known.kind === 'failed' ? known.reason : help}>
        {(props) => <Input {...props} className="sm-data" value={value} onChange={(event) => onChange(event.target.value)} />}
      </Field>
    )
  }
  const listed = options.some((option) => option.id === value)
  const typing = known.kind === 'loaded' && (other || (value !== '' && !listed))
  return (
    <>
      <Field label={label} help={help}>
        {(props) => (
          <Select
            {...props}
            className="sm-data"
            value={typing ? OTHER : value}
            disabled={known.kind === 'loading'}
            onChange={(event) => {
              const next = event.target.value
              setOther(next === OTHER)
              onChange(next === OTHER ? '' : next)
            }}
          >
            <option value="">{known.kind === 'loading' ? 'Reading…' : prompt}</option>
            {known.kind === 'loading' && value !== '' && <option value={value}>{value}</option>}
            {options.map((option) => (
              <option key={option.id} value={option.id}>
                {option.label}
              </option>
            ))}
            {known.kind === 'loaded' && <option value={OTHER}>{otherLabel}</option>}
          </Select>
        )}
      </Field>
      {typing && (
        <Field label={newLabel} help={value !== '' && !listed ? unlisted : undefined}>
          {(props) => (
            <Input
              {...props}
              className="sm-data"
              value={value}
              onChange={(event) => {
                setOther(true)
                onChange(event.target.value)
              }}
            />
          )}
        </Field>
      )}
    </>
  )
}
