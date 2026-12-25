import { useEffect, useState } from 'react'
import { useParams } from 'react-router-dom'
import { ApiError, getSequenceTestConfig, listConfigObjects, listFPPSequences, putSequenceTestConfig, type ConfigSequenceTestEntry, type FPPSequenceListResponse, type SequenceTestConfigResponse } from '../api'
import { Button, Callout, Notice, RuledStrip, Section, Select, Table, TableWrap } from '../kit'
import { useModelContext } from '../app/ModelContext'
import { staleOutcome } from '../domain/save'
import { describeApiError, evaluateScope } from '../domain/session'
import { StaleWriteStrip, type StaleWrite } from './StaleWrite'

type CueOption = { id: string; label: string }

/** Show workspace > Sequence testing: FPP sequence files that run one of this show's cues outside a night. */
export function ShowsSequenceTesting() {
  const { id = '' } = useParams<{ id: string }>()
  const model = useModelContext()
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')
  const [loaded, setLoaded] = useState<SequenceTestConfigResponse | null>(null)
  const [draft, setDraft] = useState<ConfigSequenceTestEntry[]>([])
  const [cues, setCues] = useState<CueOption[]>([])
  const [readError, setReadError] = useState<string | null>(null)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [conflict, setConflict] = useState<{ stale: StaleWrite; current: SequenceTestConfigResponse } | null>(null)
  const [fpp, setFpp] = useState<FPPSequenceListResponse | null>(null)
  const [fppFailed, setFppFailed] = useState(false)

  useEffect(() => {
    let cancelled = false
    Promise.all([getSequenceTestConfig(id), listConfigObjects('show.cue', id)])
      .then(([cfg, cueList]) => {
        if (cancelled) return
        setLoaded(cfg)
        setDraft(cfg.payload.entries)
        setCues(cueList.objects.filter((c) => c.show === id).map((c) => ({ id: c.id, label: c.label || c.id })))
      })
      .catch((err: unknown) => {
        if (!cancelled) setReadError(describeApiError(err))
      })
    listFPPSequences()
      .then((list) => {
        if (!cancelled) setFpp(list)
      })
      .catch(() => {
        if (!cancelled) setFppFailed(true)
      })
    return () => {
      cancelled = true
    }
  }, [id])

  if (loaded === null) {
    return readError !== null ? (
      <RuledStrip absence="failed" label="Read failed" fact={readError} />
    ) : (
      <RuledStrip absence="loading" label="Reading" fact="Loading test sequences." />
    )
  }

  const editReason = gate.allowed ? undefined : gate.reason
  const dirty = JSON.stringify(loaded.payload.entries) !== JSON.stringify(draft)
  const blank = draft.some((e) => e.sequenceFilename.trim() === '' || e.cue === '')
  const fppFiles = fpp?.sequences.map((f) => f.filename) ?? []
  const pickable = fppFiles.filter((name) => !/[/\\]/.test(name))
  const hidden = fppFiles.length - pickable.length
  const notOnFPP = (name: string) => fpp !== null && name !== '' && !fppFiles.includes(name)
  const unreachable = fpp?.instances.filter((inst) => inst.error !== undefined && inst.error !== '') ?? []
  const setRow = (i: number, patch: Partial<ConfigSequenceTestEntry>) => setDraft((d) => d.map((e, j) => (j === i ? { ...e, ...patch } : e)))

  const show = (cfg: SequenceTestConfigResponse) => {
    setLoaded(cfg)
    setDraft(cfg.payload.entries)
    setConflict(null)
    setSaveError(null)
  }

  const save = () => {
    setSaving(true)
    setSaveError(null)
    setConflict(null)
    putSequenceTestConfig(id, { show: id, entries: draft }, loaded.revision === 0 ? 'none' : loaded.revision)
      .then(show)
      .catch(async (err: unknown) => {
        if (!(err instanceof ApiError && err.status === 409)) return setSaveError(describeApiError(err))
        try {
          const current = await getSequenceTestConfig(id)
          setConflict({ stale: staleOutcome(loaded.revision === 0 ? null : loaded, current), current })
        } catch {
          setSaveError(describeApiError(err))
        }
      })
      .finally(() => setSaving(false))
  }

  return (
    <Section
      id="sm-sequence-testing"
      title="Sequence testing"
      detail="Playing a listed FPP sequence runs its cue, including audio, projection, LTC and actions; test triggers are disabled during a night session."
    >
      {!loaded.running && loaded.notRunningReason !== undefined && <Callout>{loaded.notRunningReason}</Callout>}
      {loaded.warnings.map((warning) => (
        <Notice key={warning} tone="warn" live="status" headline={warning} />
      ))}
      {fppFailed && <RuledStrip absence="failed" label="FPP files" fact="The FPP file list could not be loaded. Reload the page to try again." />}
      {unreachable.map((inst) => (
        <RuledStrip key={inst.id} absence="failed" label={`FPP ${inst.id}`} fact={inst.error ?? ''} />
      ))}
      {draft.length === 0 ? (
        <p className="sm-small sm-muted">No test sequences yet. Add one to run a cue from FPP without putting it in a playlist.</p>
      ) : (
        <TableWrap label="Test sequences">
          <Table>
            <thead>
              <tr>
                <th>FPP sequence file</th>
                <th>Cue</th>
                <th>
                  <span className="sm-sr-only">Remove</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {draft.map((entry, i) => (
                <tr key={i}>
                  <td>
                    <Select
                      aria-label={`Sequence file, row ${i + 1}`}
                      value={entry.sequenceFilename}
                      disabled={editReason !== undefined}
                      onChange={(e) => setRow(i, { sequenceFilename: e.target.value })}
                    >
                      <option value="">Pick a sequence file</option>
                      {entry.sequenceFilename !== '' && !fppFiles.includes(entry.sequenceFilename) && (
                        <option value={entry.sequenceFilename}>{notOnFPP(entry.sequenceFilename) ? `${entry.sequenceFilename} (not found on FPP)` : entry.sequenceFilename}</option>
                      )}
                      {pickable.map((name) => (
                        <option key={name} value={name}>
                          {name}
                        </option>
                      ))}
                    </Select>
                    {notOnFPP(entry.sequenceFilename) && <span className="sm-small sm-muted">Not found on FPP.</span>}
                  </td>
                  <td>
                    <Select aria-label={`Cue, row ${i + 1}`} value={entry.cue} disabled={editReason !== undefined} onChange={(e) => setRow(i, { cue: e.target.value })}>
                      <option value="">Pick a cue</option>
                      {cues.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.label}
                        </option>
                      ))}
                    </Select>
                  </td>
                  <td>
                    <Button variant="quiet" disabled={editReason !== undefined} onClick={() => setDraft((d) => d.filter((_, j) => j !== i))}>
                      Remove
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        </TableWrap>
      )}
      {hidden > 0 && (
        <p className="sm-small sm-muted">
          {hidden === 1 ? '1 sequence file in an FPP subfolder is' : `${hidden} sequence files in FPP subfolders are`} not listed. Move a file out of its subfolder on FPP to test it.
        </p>
      )}
      {blank && <RuledStrip absence="empty" label="Incomplete" fact="Pick a sequence file and a cue for every row, or remove the row." />}
      {conflict !== null && <StaleWriteStrip stale={conflict.stale} onReload={() => show(conflict.current)} />}
      {saveError !== null && <RuledStrip absence="failed" label="Not saved" fact={saveError} />}
      <div className="sm-btn-row">
        <Button disabled={editReason !== undefined || cues.length === 0} title={cues.length === 0 ? 'This show has no cues yet.' : editReason} onClick={() => setDraft((d) => [...d, { sequenceFilename: '', cue: '' }])}>
          Add test sequence
        </Button>
        <span className="sm-small sm-muted">{loaded.revision === 0 ? 'Not saved yet.' : `Version ${loaded.revision}.`}</span>
        <Button variant="quiet" disabled={!dirty || saving} onClick={() => (conflict !== null ? show(conflict.current) : setDraft(loaded.payload.entries))}>
          Discard changes
        </Button>
        <Button variant="primary" disabled={editReason !== undefined || !dirty || blank || saving} title={editReason} onClick={save}>
          {saving ? 'Saving…' : 'Save'}
        </Button>
      </div>
    </Section>
  )
}
