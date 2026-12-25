import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { ApiError, getResolumeInstancesConfig, listConfigObjects } from '../api'
import { useModelContext } from '../app/ModelContext'
import { describeApiError } from '../domain/session'
import { effectiveServerTimeIso } from '../domain/time'
import { AbsenceLabel, Button, ButtonRow, RuledStrip, Section, StatusPair, Table, TableWrap } from '../kit'
import { fetchShowSurfaces } from './showsData'
import { activeShowId } from './showsModel'
import {
  configurationNotes,
  foldOutputRows,
  nightOutputRows,
  outputStateCounts,
  type ConfiguredList,
  type ConfiguredOutputs,
  type ConfiguredSurface,
  type OutputStatus,
} from './showNightOutputsModel'

/** Reads one configured list again whenever `trigger` changes. A failed read keeps the last good list. */
function useConfiguredList<T>(read: () => Promise<readonly T[]>, trigger: string): ConfiguredList<T> {
  const [list, setList] = useState<ConfiguredList<T>>({ items: null, error: null })
  useEffect(() => {
    let cancelled = false
    read()
      .then((items) => {
        if (!cancelled) setList({ items, error: null })
      })
      .catch((err: unknown) => {
        if (!cancelled) setList((last) => ({ items: last.items, error: describeApiError(err) }))
      })
    return () => {
      cancelled = true
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [trigger])
  return list
}

type ShowSurfaces = { show: string; surfaces: ConfiguredSurface[] }

async function readShowSurfaces(show: string | null): Promise<ShowSurfaces[]> {
  if (show === null) return []
  const summaries = await listConfigObjects('show.surface', show)
  const surfaces = await fetchShowSurfaces(summaries.objects)
  return [{ show, surfaces: surfaces.map(({ id, payload }) => ({ id, name: payload.name, node: payload.node })) }]
}

/** An installation with no Resolume configured answers 404, which is an empty list and not a failed read. */
async function readResolumeInstances(): Promise<readonly { id: string }[]> {
  try {
    return (await getResolumeInstancesConfig()).payload.instances
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return []
    throw err
  }
}

function useConfiguredOutputs(attempt: number): ConfiguredOutputs {
  const model = useModelContext()
  const show = activeShowId(model)
  // A new snapshot follows every reconnect, when the configuration may have changed.
  const trigger = `${attempt}:${model.snapshotReceivedAt ?? ''}`
  const audioNodes = useConfiguredList(() => listConfigObjects('audio.node').then((response) => response.objects), trigger)
  const resolume = useConfiguredList(readResolumeInstances, trigger)
  const byShow = useConfiguredList(() => readShowSurfaces(show), `${trigger}:${show ?? ''}`)

  let surfaces: ConfiguredList<ConfiguredSurface>
  if (model.currentRuns === null) surfaces = { items: null, error: model.currentRunsFetchFailed ? 'The active show could not be read.' : null }
  else if (show === null) surfaces = { items: [], error: null }
  // A list read for another show says nothing about this one.
  else surfaces = { items: byShow.items?.find((read) => read.show === show)?.surfaces ?? null, error: byShow.error }
  return { audioNodes, surfaces, resolume }
}

function Status({ status }: { status: OutputStatus }) {
  if (status.kind === 'absent') return <AbsenceLabel absence={status.absence} label={status.label} />
  return <StatusPair tone={status.tone} label={status.label} {...(status.glyph === undefined ? {} : { glyph: status.glyph })} />
}

/** What every output reports it is doing now. Read only. */
export function ShowNightOutputs() {
  const model = useModelContext()
  const [attempt, setAttempt] = useState(0)
  const [showAll, setShowAll] = useState(false)
  // Times advance with no new frame, and reports turn old once the stream is lost.
  const [, setTick] = useState(0)
  useEffect(() => {
    const id = setInterval(() => setTick((tick) => tick + 1), 1000)
    return () => clearInterval(id)
  }, [])

  const configured = useConfiguredOutputs(attempt)
  const nowIso = effectiveServerTimeIso(model.serverTime, model.serverTimeReceivedAt, Date.now())
  const live = model.connection.kind === 'live'
  const lastLive = useRef<string | null>(null)
  useEffect(() => {
    if (live) lastLive.current = nowIso
  })
  const rows = nightOutputRows(model, configured, { nowIso, live, lastLiveIso: lastLive.current })
  const { shown, folded } = foldOutputRows(rows)
  const visible = showAll ? rows : shown
  const notes = configurationNotes(configured)
  const reading = [configured.audioNodes, configured.surfaces, configured.resolume].some((list) => list.items === null && list.error === null)

  return (
    <Section id="sn-outputs" title="Outputs" aside={rows.length > 0 && <span className="sm-small sm-muted">{outputStateCounts(rows)}</span>}>
      {notes.map((note) => (
        <RuledStrip key={note.key} absence="failed" label="Read failed" fact={note.fact} detail={note.reason} />
      ))}
      {notes.length > 0 && (
        <ButtonRow>
          <Button onClick={() => setAttempt((count) => count + 1)}>Read the lists again</Button>
        </ButtonRow>
      )}
      {reading && <RuledStrip absence="loading" label="Reading" fact="Reading which outputs are configured." />}
      {rows.length === 0 && !reading && notes.length === 0 && (
        <RuledStrip absence="empty" label="None" fact="No output is configured and none is reporting." />
      )}
      {rows.length > 0 && (
        <TableWrap label="Outputs, scrollable">
          <Table minWidth={340}>
            <thead>
              <tr>
                <th scope="col">Output</th>
                <th scope="col">Now</th>
                <th scope="col" className="sm-table__wrap">Last received</th>
              </tr>
            </thead>
            <tbody>
              {visible.map((row) => (
                <tr key={row.key}>
                  <td className="sm-table__wrap">
                    <div>
                      {row.name}
                      <br />
                      <Link className="sm-small" to={row.to}>
                        {row.where}
                      </Link>
                    </div>
                  </td>
                  <td className="sm-table__wrap">
                    <div>
                      <Status status={row.status} /> {row.playing !== null && <span className="sm-data">{row.playing}</span>}
                      {row.detail !== null && (
                        <>
                          <br />
                          <span className="sm-small sm-muted">{row.detail}</span>
                        </>
                      )}
                    </div>
                  </td>
                  <td className="sm-table__wrap sm-small sm-muted">{row.age}</td>
                </tr>
              ))}
            </tbody>
          </Table>
        </TableWrap>
      )}
      {folded.length > 0 && (
        <p className="sm-section__footnote">
          {!showAll && `Not shown: ${outputStateCounts(folded)}. `}
          <button type="button" className="sm-linkbutton" aria-expanded={showAll} onClick={() => setShowAll((open) => !open)}>
            {showAll ? 'Show fewer outputs' : `Show all ${rows.length} outputs`}
          </button>
        </p>
      )}
    </Section>
  )
}
