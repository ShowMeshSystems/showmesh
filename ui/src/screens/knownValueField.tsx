import type { ReactNode } from 'react'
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
        <RuledStrip absence="empty" label="None" fact={none} />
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
