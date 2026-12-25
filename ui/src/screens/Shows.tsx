import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { ApiError, getShowActive, getShowActiveRevisions, listConfigObjects, putShowActive } from '../api'
import { Button, ButtonRow, DefinitionStrip, Drawer, Field, FieldGrid, PageTitle, RevisionHistory, RuledStrip, Section, Select, SelectableRow, StatusPair, Table, TableWrap } from '../kit'
import { useModelContext } from '../app/ModelContext'
import { describeApiError, evaluateScope } from '../domain/session'
import { guardedSave, type SaveOutcome } from '../domain/save'
import { formatClock } from '../domain/time'
import type { ConfigObjectSummary, ShowActiveConfigResponse } from '../api'
import { StaleWriteStrip } from './StaleWrite'
import { DeployCatalogButton, DeployNote, DeployOutcome, useActiveShowDeploy } from './DeployCueCatalog'
import { fetchAllShowContents } from './showsData'
import { activeShowId, contentsCounts, contentsSummary, EMPTY_CONTENTS, showRows, type ShowContentsCounts } from './showsModel'

type ListState =
  | { kind: 'loading' }
  | { kind: 'loaded'; objects: ConfigObjectSummary[]; receivedAt: number }
  | { kind: 'failed'; reason: string; objects: ConfigObjectSummary[]; receivedAt: number | null }

function useShowList(): { state: ListState; refresh: () => void } {
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<ListState>({ kind: 'loading' })

  useEffect(() => {
    let cancelled = false
    listConfigObjects('show')
      .then((response) => {
        if (!cancelled) setState({ kind: 'loaded', objects: response.objects, receivedAt: Date.now() })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setState((prev) => ({
          kind: 'failed',
          reason: describeApiError(err),
          objects: prev.kind === 'loading' ? [] : prev.objects,
          receivedAt: prev.kind === 'loaded' ? prev.receivedAt : prev.kind === 'failed' ? prev.receivedAt : null,
        }))
      })
    return () => {
      cancelled = true
    }
  }, [attempt])

  return { state, refresh: () => setAttempt((n) => n + 1) }
}

/**
 * Each row's contents count, fetched after the list itself so one show's
 * failed count-fetch never blocks the others or the list beneath it.
 */
/** One read per kind for the whole list. A read per show would storm the coordinator. */
function useContentsCounts(ids: readonly string[]): Map<string, ShowContentsCounts | 'failed'> {
  const key = ids.join(',')
  const [counts, setCounts] = useState<Map<string, ShowContentsCounts | 'failed'>>(new Map())

  useEffect(() => {
    if (key === '') return
    let cancelled = false
    const wanted = key.split(',')
    fetchAllShowContents()
      .then((byShow) => {
        if (cancelled) return
        const next = new Map<string, ShowContentsCounts | 'failed'>()
        for (const id of wanted) next.set(id, contentsCounts(byShow.get(id) ?? EMPTY_CONTENTS))
        setCounts(next)
      })
      .catch(() => {
        if (cancelled) return
        setCounts(new Map(wanted.map((id) => [id, 'failed' as const])))
      })
    return () => {
      cancelled = true
    }
  }, [key])

  return counts
}

/** No `show.active` object has ever existed: the 404 the store documents, translated into the same shape every other read produces so `guardedSave` never special-cases it. */
function emptyShowActive(): ShowActiveConfigResponse {
  return {
    serverTime: '',
    kind: 'show.active',
    id: 'show.active',
    revision: 0,
    payload: { show: '' },
    updatedAt: '',
    createdByPrincipalId: null,
    createdByPrincipalName: null,
    source: 'api',
  }
}

function readShowActiveOrEmpty(): Promise<ShowActiveConfigResponse> {
  return getShowActive().catch((err: unknown) => {
    if (err instanceof ApiError && err.status === 404) return emptyShowActive()
    throw err
  })
}

type ShowActiveLoadState =
  | { kind: 'loading' }
  | { kind: 'loaded'; response: ShowActiveConfigResponse }
  | { kind: 'failed'; reason: string }

/**
 * `/config/show.active` (ADR-027 decision 3): which show can affect the
 * running system, and the control to point it at a different one. `show` is
 * required with `minLength: 1` in the contract, unlike the sibling
 * `night.session.active` pointer, so this never offers a clear control.
 */
function ShowActivation({ objects }: { objects: ConfigObjectSummary[] }) {
  const model = useModelContext()
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<ShowActiveLoadState>({ kind: 'loading' })
  const [selected, setSelected] = useState('')
  const [open, setOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [stale, setStale] = useState<Extract<SaveOutcome<ShowActiveConfigResponse>, { kind: 'stale' }> | null>(null)

  // Counts saves made here, so the history below reloads after one.
  const [saves, setSaves] = useState(0)

  const liveShow = activeShowId(model)
  const catalogDeploy = useActiveShowDeploy()
  const loadedShow = state.kind === 'loaded' ? state.response.payload.show : null
  // The section names the active show from one read and the button acts on another, so both must agree.
  const disagreement =
    !catalogDeploy.gate.allowed || liveShow === null || loadedShow === liveShow
      ? undefined
      : state.kind === 'loading'
        ? 'Reading the active show.'
        : loadedShow === null
          ? 'The active show could not be read. Reload the page to try again.'
          : `The active show reads as ${loadedShow === '' ? 'none' : loadedShow} and as ${liveShow}. Reload the page if this does not clear.`
  const deployControl = disagreement === undefined ? catalogDeploy : { ...catalogDeploy, showId: null, reason: disagreement }

  // Closing without activating discards the choice, so a later open cannot activate in one click.
  const closeInspector = () => {
    setSelected(state.kind === 'loaded' ? state.response.payload.show : '')
    setStale(null)
    setSaveError(null)
    setOpen(false)
  }

  // An open drawer keeps the operator's choice, including one that arrives before the first read.
  const openRef = useRef(open)
  openRef.current = open

  useEffect(() => {
    let cancelled = false
    readShowActiveOrEmpty()
      .then((active) => {
        if (cancelled) return
        setState({ kind: 'loaded', response: active })
        setSelected((prev) => (openRef.current && prev !== '' ? prev : active.payload.show))
      })
      .catch((err: unknown) => {
        // A failed re-read keeps what was already read.
        if (!cancelled) setState((prev) => (prev.kind === 'loaded' ? prev : { kind: 'failed', reason: describeApiError(err) }))
      })
    return () => {
      cancelled = true
    }
  }, [attempt])

  // Re-reads after an activation made elsewhere. Not while the drawer is open: its save must still see the change.
  useEffect(() => {
    if (open || liveShow === null || state.kind !== 'loaded' || state.response.payload.show === liveShow) return
    setAttempt((n) => n + 1)
  }, [liveShow, state.kind, open])

  const activate = (show: string) => {
    if (state.kind !== 'loaded' || show === '') return
    setSaving(true)
    setSaveError(null)
    setStale(null)
    guardedSave({
      loaded: state.response,
      read: readShowActiveOrEmpty,
      write: () => putShowActive({ show }),
    })
      .then((outcome) => {
        if (outcome.kind === 'saved') {
          setState({ kind: 'loaded', response: outcome.response })
          setSelected(outcome.response.payload.show)
          setSaves((n) => n + 1)
          setOpen(false)
          return
        }
        if (outcome.kind === 'stale') {
          setStale(outcome)
          return
        }
        setSaveError(outcome.reason)
      })
      .catch((err: unknown) => setSaveError(describeApiError(err)))
      .finally(() => setSaving(false))
  }

  return (
    <Section
      id="sh-active"
      title="Show activation"
      aside={
        <ButtonRow>
          <DeployCatalogButton control={deployControl} />
          <Button onClick={() => setOpen(true)}>Activate a show</Button>
        </ButtonRow>
      }
    >
      <DeployNote control={deployControl} />
      <DeployOutcome control={deployControl} />
      {state.kind === 'loading' ? (
        <RuledStrip absence="loading" label="Reading" fact="Loading the active show." />
      ) : state.kind === 'failed' ? (
        <RuledStrip absence="failed" label="Read failed" fact={state.reason} />
      ) : (
        <>
          <DefinitionStrip
            items={[
              {
                term: 'Active show',
                value:
                  state.response.payload.show === '' ? (
                    <span className="sm-muted">none - nothing has ever been activated</span>
                  ) : (
                    <span className="sm-data">{state.response.payload.show}</span>
                  ),
              },
              {
                term: 'Version',
                value: state.response.revision === 0 ? 'never activated' : <span className="sm-data">{state.response.revision}</span>,
              },
              {
                term: 'Updated',
                value:
                  state.response.revision === 0
                    ? 'never'
                    : `${formatClock(state.response.updatedAt) ?? 'at an unrecorded time'} by ${state.response.createdByPrincipalName ?? 'an unknown user'}`,
              },
            ]}
          />
        </>
      )}
      <Drawer open={open} onClose={closeInspector} labelledBy="sh-activate-heading" width="content">
        <div className="sm-inspector">
          <h3 className="sm-inspector__title" id="sh-activate-heading">Activate a show</h3>
          <p className="sm-small sm-muted">Activating a show changes which show controls the running system.</p>
          {state.kind !== 'loaded' ? (
            <RuledStrip absence="unavailable" label="Not read" fact="The active show has not been read yet." />
          ) : objects.length === 0 ? (
            <RuledStrip absence="empty" label="Nothing to activate" fact="No show is configured yet." />
          ) : (
            <>
              <FieldGrid>
                <Field label="Show to activate">
                  {(props) => (
                    <Select {...props} value={selected} onChange={(e) => setSelected(e.target.value)}>
                      <option value="">Choose a show…</option>
                      {objects.map((object) => (
                        <option key={object.id} value={object.id}>
                          {object.label} ({object.id})
                        </option>
                      ))}
                    </Select>
                  )}
                </Field>
              </FieldGrid>
              <ButtonRow>
                <Button
                  variant="primary"
                  onClick={() => activate(selected)}
                  disabled={!gate.allowed || saving || selected === '' || selected === state.response.payload.show}
                  title={gate.allowed ? undefined : gate.reason}
                >
                  {saving ? 'Activating…' : 'Activate'}
                </Button>
              </ButtonRow>
            </>
          )}
          {stale !== null && (
            <StaleWriteStrip
              stale={stale}
              onReload={() => {
                setStale(null)
                setState({ kind: 'loading' })
                setSelected('')
                setAttempt((n) => n + 1)
              }}
            />
          )}
          {saveError !== null && <RuledStrip absence="failed" label="Save failed" fact={saveError} />}
        </div>
      </Drawer>
      <RevisionHistory fetch={getShowActiveRevisions} reloadKey={`${attempt}:${saves}`} />
    </Section>
  )
}

export function Shows() {
  const model = useModelContext()
  const navigate = useNavigate()
  const { state } = useShowList()
  const objects = state.kind === 'loading' ? [] : state.objects
  const rows = showRows(objects, model)
  const counts = useContentsCounts(rows.map((r) => r.id))
  const createGate = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')

  return (
    <div className="sm-shows">
      <PageTitle title="Shows" />

      <ShowActivation objects={objects} />

      <Section
        id="sh-list"
        title="All shows"
        aside={
          <Button onClick={() => navigate('/shows/new')} disabled={!createGate.allowed} title={createGate.allowed ? undefined : createGate.reason}>
            New show
          </Button>
        }
      >
        {state.kind === 'failed' && (
          <RuledStrip
            absence={state.receivedAt === null ? 'failed' : 'stale'}
            label={state.receivedAt === null ? 'Read failed' : 'Stale'}
            fact={state.reason}
            detail={
              state.receivedAt === null
                ? 'No show list read has ever succeeded on this device.'
                : `Showing the list last read at ${formatClock(new Date(state.receivedAt).toISOString()) ?? 'an unrecorded time'}.`
            }
          />
        )}

        {state.kind === 'loading' ? (
          <RuledStrip absence="loading" label="Reading" fact="Loading shows." />
        ) : rows.length === 0 && state.kind === 'loaded' ? (
          <RuledStrip absence="empty" label="None" fact="No show is configured." />
        ) : (
          <>
            <TableWrap label="Shows, scrollable">
              <Table minWidth={620}>
                <thead>
                  <tr>
                    <th scope="col">Show</th>
                    <th scope="col">Contents</th>
                    <th scope="col">Last saved</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((row) => {
                    const rowCounts = counts.get(row.id)
                    return (
                      <SelectableRow key={row.id} selected={row.active} onActivate={() => navigate(`/shows/${row.id}/playlists`)} ariaLabel={`Open ${row.label}`}>
                        <td>
                          <strong>{row.label}</strong>{' '}
                          {row.active && <StatusPair tone="good" label="Active" />}
                          <br />
                          <span className="sm-data sm-small sm-faint">
                            {row.id} · rev {row.revision}
                          </span>
                        </td>
                        <td>
                          {rowCounts === undefined ? (
                            <span className="sm-small sm-faint">reading&hellip;</span>
                          ) : rowCounts === 'failed' ? (
                            <span className="sm-small sm-faint">counts unavailable</span>
                          ) : (
                            <span className="sm-small sm-muted">{contentsSummary(rowCounts)}</span>
                          )}
                        </td>
                        <td className="sm-small sm-muted">{formatClock(row.updatedAt) ?? 'unrecorded'}</td>
                      </SelectableRow>
                    )
                  })}
                </tbody>
              </Table>
            </TableWrap>
          </>
        )}
      </Section>
    </div>
  )
}
