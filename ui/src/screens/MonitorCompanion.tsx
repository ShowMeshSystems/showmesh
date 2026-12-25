import { Link } from 'react-router-dom'
import type { Model } from '../api'
import { Notice, RuledStrip, StatusPair } from '../kit'
import { companionRead, companionRows, type CompanionView } from './monitorModel'

/** Says why there is no current companion list: still reading, read failed, or none has reported. */
export function CompanionAbsence({ model, nowMs, openedAtMs }: { model: Model; nowMs: number; openedAtMs: number }) {
  const read = companionRead(model, nowMs, openedAtMs)
  if (read.kind === 'failed') return <RuledStrip absence="failed" label="Read failed" fact={`Companion status could not be read. ${read.reason}`} />
  if (read.kind === 'reading' || model.companionStatus === null) return <RuledStrip absence="loading" label="Reading" fact="Reading companion status." />
  if (model.companionStatus.companions.length > 0) return null
  return (
    <RuledStrip
      absence="empty"
      label="No companion"
      fact="No companion has reported. A companion is optional."
      detail={
        <>
          To set one up, create a companion account in <Link to="/access">Access</Link> and give its token to ShowMesh Companion on the
          Resolume computer.
        </>
      }
    />
  )
}

export function CompanionInspector({ view }: { view: CompanionView }) {
  const { companion } = view
  return (
    <div className="sm-inspector">
      <p className="sm-eyebrow">Companion</p>
      <h2 className="sm-inspector__title" id="inspect-companion">
        {companion.name}
      </h2>
      <p className="sm-inspector__state">
        <StatusPair tone={view.tone} label={view.health} />
      </p>
      <p className="sm-small sm-muted">{view.message}</p>
      {view.rate.warn && <Notice tone="warn" live="status" headline="Timecode rate differs from the show" explanation={view.rate.message} />}
      {view.state === 'reporting' && companion.nameConflict !== null && <Notice tone="warn" live="status" headline={companion.nameConflict} />}
      {view.state !== 'reporting' && view.facts !== null && (
        <p className="sm-small">The values below are old. They are not what is true now.</p>
      )}
      <section className="sm-inspector__group" aria-label="Companion report">
        {companionRows(view).map((row) => (
          <div key={row.key} className="sm-inspector__row">
            <span className="sm-inspector__label sm-data">{row.label}</span>
            <div>
              <p className="sm-inspector__value sm-data">{row.value}</p>
              {row.state !== null && (
                <p className="sm-inspector__state">
                  <StatusPair tone={row.tone} label={row.state} />
                </p>
              )}
              {row.detail !== null && <p className="sm-inspector__detail">{row.detail}</p>}
            </div>
          </div>
        ))}
        {view.facts === null && <p className="sm-small sm-muted">No values from this companion are held.</p>}
      </section>
      {!view.rate.warn && <p className="sm-small sm-faint">{view.rate.message}</p>}
    </div>
  )
}
