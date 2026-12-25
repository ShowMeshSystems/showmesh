import { useEffect, useState } from 'react'
import { Link, NavLink, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
  AttentionRow,
  Button,
  ConnectionPill,
  Notice,
  Panes,
  RuledStrip,
  Section,
  SelectableRow,
  StatTile,
  StatusPair,
  Table,
  TableWrap,
  Tiles,
  type Connection,
} from '../kit'
import { useModelContext } from '../app/ModelContext'
import { SignalsTile } from './SignalsTile'
import { effectiveServerTimeIso, formatClock } from '../domain/time'
import {
  acknowledgeFPPInstanceUUIDChange,
  ApiError,
  clearMismatchedFPPPlaylistEntryObservations,
  deleteFPPPlaylistEntryObservation,
  getFallbackProgram,
  getFPPPlaylistEntryReconciliation,
  listFallbackPrograms,
  type FallbackProgramListEntry,
  type FallbackProgramResponse,
  type FPPInstance,
  type FPPPlaylistEntryReconciliationResponse,
  type Model,
} from '../api'
import { describeApiError, evaluateScope } from '../domain/session'
import { AudioTestStopWarning } from './AudioTestStopWarning'
import { attentionItems, fleetCounts, fppDetail, nodesDetail, resolumeDetail, type ParticipationState } from './dashboardModel'

/** The operator-facing sentence for each participation state but "absent", which says nothing. */
const PARTICIPATION_SENTENCE: Record<Exclude<ParticipationState, 'absent'>, string> = {
  participating: "Participating in tonight's show.",
  not_participating: "Not participating in tonight's show.",
  selection_unrecorded: '',
  unknown: 'Participation unknown.',
  not_configured: 'No active show.',
}
import { NodeDetail, NODE_DRAWER_TITLE_ID } from './NodeDetail'
import { MonitorVersions } from './SystemVersions'
import { CompanionAbsence, CompanionInspector } from './MonitorCompanion'
import { useCompanionClock } from './useCompanionClock'
import {
  activityRows,
  companionViews,
  facetCounts,
  fallbackProgramAcknowledgement,
  fallbackProgramMetadataRows,
  fleetRows,
  fleetSummary,
  fppInspector,
  monitorConnection,
  pluginNote,
  type FleetKind,
  type FleetRow,
} from './monitorModel'

const KINDS: readonly { value: FleetKind; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'node', label: 'Nodes' },
  { value: 'fpp', label: 'FPP' },
  { value: 'resolume', label: 'Resolume' },
  { value: 'companion', label: 'Companion' },
]

const CONNECTION_LABEL: Record<Connection, string> = {
  live: 'Coordinator live',
  degraded: 'Coordinator degraded',
  lost: 'Coordinator lost',
  unknown: 'Coordinator unknown',
}

export function MonitorFacets({ counts }: { counts: { fleet: number; signals: number; capabilities: number } }) {
  return (
    <nav className="sm-facets" aria-label="Monitor facets">
      <NavLink to="/monitor/fleet" className="sm-facets__tab">
        Fleet<span className="sm-facets__count">{counts.fleet}</span>
      </NavLink>
      <NavLink to="/monitor/signals" className="sm-facets__tab">
        Signals<span className="sm-facets__count">{counts.signals}</span>
      </NavLink>
      <NavLink to="/monitor/activity" className="sm-facets__tab">
        Activity
      </NavLink>
      <NavLink to="/monitor/capabilities" className="sm-facets__tab">
        Capabilities<span className="sm-facets__count">{counts.capabilities}</span>
      </NavLink>
      <NavLink to="/monitor/manifest" className="sm-facets__tab">
        Manifest
      </NavLink>
    </nav>
  )
}

/** The page head and facet tabs every Monitor facet shares. */
export function MonitorHead({ model }: { model: Model }) {
  const connection = monitorConnection(model)
  return (
    <>
      <div className="sm-page__head">
        <div>
          <h1 className="sm-page__title">Monitor</h1>
        </div>
        <ConnectionPill state={connection} label={CONNECTION_LABEL[connection]} />
      </div>

      <MonitorFacets counts={facetCounts(model)} />
    </>
  )
}

export function Monitor() {
  const model = useModelContext()
  const navigate = useNavigate()
  const nowIso = effectiveServerTimeIso(model.serverTime, model.serverTimeReceivedAt, Date.now())
  const [kind, setKind] = useState<FleetKind>('all')
  const [searchParams, setSearchParams] = useSearchParams()
  const resourceParam = searchParams.get('resource')
  const { nodeId: routeNodeId } = useParams<{ nodeId?: string }>()

  const audioGate = evaluateScope(model.session, model.sessionFetchFailed, 'audio:command')
  const counts = fleetCounts(model)
  const { nowMs, openedAtMs } = useCompanionClock()
  const rows = fleetRows(model, nowIso, nowMs, openedAtMs)
  const shown = kind === 'all' ? rows : rows.filter((row) => row.kind === kind)
  const items = attentionItems(model, nowIso)
  const clearMismatched = useClearMismatchedFpp(model)
  const activity = activityRows(model.events, 5)

  /** A node's drawer is the route `/monitor/fleet/node/:nodeId` (D-021/D-022);
   * FPP still opens from `?resource=`. */
  const selected = routeNodeId !== undefined ? `node:${routeNodeId}` : resourceParam
  const selectedFpp = model.fpp.find((instance) => `fpp:${instance.instanceId}` === selected)
  const selectedCompanion = companionViews(model, nowMs, openedAtMs).find((view) => view.key === selected)
  const select = (key: string) => {
    if (key.startsWith('node:')) {
      navigate(key === selected ? '/monitor/fleet' : `/monitor/fleet/node/${encodeURIComponent(key.slice('node:'.length))}`)
      return
    }
    const next = key === selected ? null : key
    setSearchParams(next === null ? {} : { resource: next })
  }
  const closeInspector = () => {
    if (routeNodeId !== undefined) {
      navigate('/monitor/fleet')
      return
    }
    setSearchParams({})
  }
  const inspectorLabelledBy = routeNodeId !== undefined
    ? NODE_DRAWER_TITLE_ID
    : selectedFpp !== undefined
      ? `inspect-fpp-${selectedFpp.instanceId}`
      : selectedCompanion !== undefined
        ? 'inspect-companion'
        : 'mo-inspector-empty'

  return (
    <div className="sm-monitor">
      <MonitorHead model={model} />

      <Panes
        inspectorOpen={selected !== null}
        onInspectorClose={closeInspector}
        inspectorLabelledBy={inspectorLabelledBy}
        inspectorWidth={routeNodeId !== undefined ? 'wide' : 'content'}
      >
        <div>
          <Tiles>
            <StatTile label="Nodes" value={`${counts.nodesOnline} / ${counts.nodesTotal}`} detail={nodesDetail(counts)} />
            <StatTile label="FPP" value={`${counts.fppHealthy} / ${counts.fppTotal}`} detail={fppDetail(model.fpp)} />
            <StatTile
              label="Resolume"
              value={`${counts.resolumeHealthy} / ${counts.resolumeTotal}`}
              detail={resolumeDetail(counts)}
            />
            <SignalsTile counts={counts.signals} />
          </Tiles>

          <Section id="mo-attention" title="Needs an operator" aside={clearMismatched.button}>
            {clearMismatched.outcome}
            {items.length === 0 ? (
              <RuledStrip
                absence="empty"
                label="Clear"
                fact="Nothing has asked for an operator."
                detail="That is not proof the show looks right."
              />
            ) : (
              items.map((item) => {
                const testNode = model.nodes.find((n) => n.nodeId === item.audioTestNodeId)
                if (testNode !== undefined) {
                  const stop = item.audioTestStopReason === undefined ? null : { reason: item.audioTestStopReason, since: null }
                  return <AudioTestStopWarning key={item.key} node={testNode} stop={stop} gate={audioGate} link />
                }
                const participationSentence =
                  item.participation === 'absent' ? null : PARTICIPATION_SENTENCE[item.participation]
                return (
                  <AttentionRow
                    key={item.key}
                    tone={item.tone}
                    state={item.state}
                    fact={
                      <>
                        <Link to={item.to}>{item.subject}</Link> {item.fact}
                      </>
                    }
                    detail={
                      !participationSentence ? (
                        item.detail
                      ) : (
                        <>
                          <span className="sm-small sm-muted">{participationSentence}</span> {item.detail}
                        </>
                      )
                    }
                  />
                )
              })
            )}
          </Section>

          <Section
            id="mo-fleet"
            title="Fleet"
            aside={
              <div className="sm-segmented" role="group" aria-label="Fleet kind">
                {KINDS.map((option) => (
                  <button
                    key={option.value}
                    type="button"
                    className="sm-segmented__item"
                    aria-pressed={option.value === kind}
                    onClick={() => setKind(option.value)}
                  >
                    {option.label}
                  </button>
                ))}
              </div>
            }
          >
            {shown.length === 0 ? (
              kind !== 'companion' && (
                <RuledStrip
                  absence="empty"
                  label="None"
                  fact={kind === 'all' ? 'No resource is configured or declared.' : `No ${kind} resource is configured or declared.`}
                />
              )
            ) : (
              <>
                <TableWrap label="Fleet resources, scrollable">
                  <Table minWidth={540}>
                    <thead>
                      <tr>
                        <th scope="col">Resource</th>
                        <th scope="col">Kind</th>
                        <th scope="col">Health</th>
                        <th scope="col">Last report</th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((row) => (
                        <FleetTableRow
                          key={row.key}
                          row={row}
                          selected={row.key === selected}
                          onSelect={() => select(row.key)}
                        />
                      ))}
                    </tbody>
                  </Table>
                </TableWrap>
                <p className="sm-section__footnote">{fleetSummary(rows)}</p>
              </>
            )}
            {(kind === 'all' || kind === 'companion') && <CompanionAbsence model={model} nowMs={nowMs} openedAtMs={openedAtMs} />}
          </Section>

          <Section
            id="mo-activity"
            title="Activity"
            aside={<Link to="/monitor/activity">Full history →</Link>}
          >
            {activity.length === 0 ? (
              <RuledStrip
                absence={model.snapshotReceivedAt === null ? 'loading' : 'empty'}
                label={model.snapshotReceivedAt === null ? 'Reading' : 'Empty'}
                fact={model.snapshotReceivedAt === null ? 'No event history has arrived yet.' : 'No event has been recorded.'}
              />
            ) : (
              <>
                <TableWrap label="Recent activity, scrollable">
                  <Table minWidth={520}>
                    <thead>
                      <tr>
                        <th scope="col">Time</th>
                        <th scope="col">What happened</th>
                        <th scope="col">Source</th>
                      </tr>
                    </thead>
                    <tbody>
                      {activity.map((row) => (
                        <tr key={row.key}>
                          <td className="sm-data">{row.time}</td>
                          <td>
                            {row.state !== null && <StatusPair tone={row.tone} label={row.state} />}
                            {row.summary}
                          </td>
                          <td>{row.source}</td>
                        </tr>
                      ))}
                    </tbody>
                  </Table>
                </TableWrap>
                {model.eventsGap && (
                  <p className="sm-section__footnote">
                    Older history was dropped, so this list has a gap.
                  </p>
                )}
              </>
            )}
          </Section>

          <MonitorVersions />
        </div>

        <aside>
          {routeNodeId !== undefined ? (
            <NodeDetail />
          ) : selectedFpp !== undefined ? (
            <FppInspector instance={selectedFpp} nowIso={nowIso} />
          ) : selectedCompanion !== undefined ? (
            <CompanionInspector view={selectedCompanion} />
          ) : (
            <div id="mo-inspector-empty">
              <h2 className="sm-inspector__title">Resource not found</h2>
              <RuledStrip
                absence="empty"
                label="Nothing selected"
                fact="Select a resource to see its full status."
                detail="FPP transport stays in Live Control. Resolume configuration has its own screen."
              />
            </div>
          )}
        </aside>
      </Panes>
    </div>
  )
}

/** One click clears every FPP whose playlist reports are refused. Hidden when none is. */
function useClearMismatchedFpp(model: Model) {
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'fpp:command')
  const [clearing, setClearing] = useState(false)
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string } | null>(null)
  const mismatched = model.fpp.filter((instance) => instance.playlistObservationRefused !== null)
  const clear = () => {
    setClearing(true)
    setOutcome(null)
    clearMismatchedFPPPlaylistEntryObservations()
      .then((resp) => {
        const n = resp.clearedInstanceUuids.length
        setOutcome({ ok: true, text: n === 0 ? 'No FPP had mismatched observations.' : `Cleared observations for ${n} FPP${n === 1 ? '' : 's'}.` })
      })
      .catch((err: unknown) => setOutcome({ ok: false, text: describeApiError(err) }))
      .finally(() => setClearing(false))
  }
  const button =
    mismatched.length === 0 ? undefined : (
      <Button disabled={!gate.allowed || clearing} title={gate.allowed ? `Clears ${mismatched.map((i) => i.instanceId).join(', ')}.` : gate.reason} onClick={clear}>
        {clearing ? 'Clearing…' : 'Clear mismatched FPP observations'}
      </Button>
    )
  const outcomeNode =
    outcome === null ? null : outcome.ok ? (
      <p className="sm-small sm-muted" role="status">{outcome.text}</p>
    ) : (
      <RuledStrip absence="failed" label="Clear refused" fact={outcome.text} />
    )
  return { button, outcome: outcomeNode }
}

function FleetTableRow({ row, selected, onSelect }: { row: FleetRow; selected: boolean; onSelect: () => void }) {
  const navigate = useNavigate()
  if (row.kind === 'resolume') {
    return (
      <SelectableRow onActivate={() => navigate(row.to)} ariaLabel={`Open ${row.name}`}>
        <td><strong>{row.name}</strong><br /><span className="sm-small sm-faint">{row.detail}</span></td>
        <td>{row.kindLabel}</td>
        <td><StatusPair tone={row.tone} label={row.health} />{row.healthNote !== null && row.healthNote !== '' && <><br /><span className="sm-small sm-faint">{row.healthNote}</span></>}</td>
        <td className="sm-data">{row.lastReport}</td>
      </SelectableRow>
    )
  }
  return (
    <SelectableRow selected={selected} onActivate={onSelect} ariaLabel={`View ${row.name}`}>
      <td>
        <strong>{row.name}</strong>
        {selected && <span className="sm-viewing">Viewing</span>}
        <br />
        <span className="sm-small sm-faint">{row.detail}</span>
      </td>
      <td>{row.kindLabel}</td>
      <td>
        <StatusPair tone={row.tone} label={row.health} />
        {row.healthNote !== null && row.healthNote !== '' && (
          <>
            <br />
            <span className="sm-small sm-faint">{row.healthNote}</span>
          </>
        )}
      </td>
      <td className="sm-data">{row.lastReport}</td>
    </SelectableRow>
  )
}

function FppInspector({ instance, nowIso }: { instance: FPPInstance; nowIso: string | null }) {
  const model = useModelContext()
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')
  const recoveryGate = evaluateScope(model.session, model.sessionFetchFailed, 'fpp:command')
  const inspector = fppInspector(instance, nowIso)
  const [acknowledging, setAcknowledging] = useState(false)
  const [ackError, setAckError] = useState<string | null>(null)
  const [clearingObservation, setClearingObservation] = useState(false)
  const [clearError, setClearError] = useState<string | null>(null)
  // Tied to the instanceUuid each was fetched for, so another instance's
  // verdict or error never renders under a newly selected one.
  const [reconciliation, setReconciliation] = useState<{ instanceUuid: string; response: FPPPlaylistEntryReconciliationResponse } | null>(null)
  const [reconciliationError, setReconciliationError] = useState<{ instanceUuid: string; message: string; notFound: boolean } | null>(null)
  // Keyed on the numeric sequence, not the observation object: it is a
  // new identity every snapshot.
  const latestObservationSequence =
    model.fppPlaylistEntryObservations.find((o) => o.instanceUuid === instance.instanceUuid)?.sequence ?? null
  useEffect(() => {
    if (instance.instanceUuid === null) {
      setReconciliation(null)
      setReconciliationError(null)
      return
    }
    const instanceUuid = instance.instanceUuid
    let cancelled = false
    setReconciliationError(null)
    getFPPPlaylistEntryReconciliation(instanceUuid)
      .then((response) => {
        if (!cancelled) setReconciliation({ instanceUuid, response })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        // A failed refetch must not leave the previous success showing
        // beside the failure strip.
        setReconciliation(null)
        setReconciliationError({ instanceUuid, message: describeApiError(err), notFound: err instanceof ApiError && err.status === 404 })
      })
    return () => { cancelled = true }
  }, [instance.instanceUuid, latestObservationSequence])
  const currentReconciliation = reconciliation?.instanceUuid === instance.instanceUuid ? reconciliation.response : null
  const currentReconciliationError = reconciliationError?.instanceUuid === instance.instanceUuid ? reconciliationError : null
  const plugin = pluginNote(instance, nowIso)
  const acknowledge = () => {
    setAcknowledging(true)
    setAckError(null)
    acknowledgeFPPInstanceUUIDChange(instance.instanceId)
      .catch((err: unknown) => setAckError(describeApiError(err)))
      .finally(() => setAcknowledging(false))
  }
  const clearObservation = () => {
    if (instance.instanceUuid === null) return
    setClearingObservation(true); setClearError(null)
    deleteFPPPlaylistEntryObservation(instance.instanceUuid).catch((err: unknown) => setClearError(describeApiError(err))).finally(() => setClearingObservation(false))
  }
  return (
    <div className="sm-inspector">
      <p className="sm-eyebrow">FPP</p>
      <h2 className="sm-inspector__title" id={`inspect-fpp-${instance.instanceId}`}>{inspector.title}</h2>
      <p className="sm-small sm-muted">{inspector.subtitle}</p>
      {inspector.groups.map((group) => (
        <section key={group.name} aria-labelledby={`inspect-fpp-${group.name}`} className="sm-inspector__group">
          <h3 id={`inspect-fpp-${group.name}`} className="sm-subsection__title">
            {group.name}
          </h3>
          {group.absent !== null ? (
            <RuledStrip absence="unobserved" label="Never reported" fact="Nothing to observe" detail={group.absent} />
          ) : (
            group.rows.map((row) => (
              <div key={row.key} className="sm-inspector__row">
                <span className="sm-inspector__label sm-data">{row.label}</span>
                <div>
                  <p className="sm-inspector__value sm-data">{row.value}</p>
                  {row.state !== null && <p className="sm-inspector__state"><StatusPair tone={row.tone} label={row.state} /></p>}
                  {row.detail !== null && <p className="sm-inspector__detail">{row.detail}</p>}
                </div>
              </div>
            ))
          )}
        </section>
      ))}
      <FallbackProgramGroup instance={instance} />
      {instance.playlistObservationRefused !== null && (
        <Notice
          tone="bad"
          live="status"
          headline="Playlist reports are being refused"
          explanation={
            <>
              {instance.playlistObservationRefused.reason}{' '}
              <span className="sm-small sm-faint">{`Last refused ${formatClock(instance.playlistObservationRefused.refusedAt) ?? 'at an unrecorded time'}.`}</span>
            </>
          }
        />
      )}
      <div className="sm-inspector__actions">
        <Link to="/control">Open Live Control</Link>
        <Link to="/monitor/signals">All signals</Link>
        {instance.instanceUuidChange !== null && (
          <Button disabled={!gate.allowed || acknowledging} title={gate.allowed ? undefined : gate.reason} onClick={acknowledge}>
            {acknowledging ? 'Acknowledging…' : 'Acknowledge replacement'}
          </Button>
        )}
        <Button disabled={!recoveryGate.allowed || clearingObservation || instance.instanceUuid === null} title={!recoveryGate.allowed ? recoveryGate.reason : instance.instanceUuid === null ? 'FPP has not reported an instance UUID.' : 'Clears the stored playlist position for this FPP only.'} onClick={clearObservation}>
          {clearingObservation ? 'Clearing observation…' : 'Clear playlist observation'}
        </Button>
      </div>
      {ackError !== null && <RuledStrip absence="failed" label="Acknowledgement refused" fact={ackError} />}
      {clearError !== null && <RuledStrip absence="failed" label="Observation reset refused" fact={clearError} />}
      {currentReconciliation !== null && (
        <div className="sm-outcome">
          <StatusPair tone={currentReconciliation.outcome === 'resolved' ? 'good' : 'warn'} label={currentReconciliation.outcome.replaceAll('-', ' ')} />
          <p className="sm-outcome__detail">{currentReconciliation.reason}</p>
          <p className="sm-small sm-faint">{`Checked ${formatClock(currentReconciliation.serverTime) ?? 'at an unrecorded time'}`}</p>
        </div>
      )}
      {plugin.problem && <RuledStrip absence="failed" label="Plugin not reporting" fact={plugin.text} />}
      {!plugin.problem && currentReconciliationError?.notFound === true && (
        <p className="sm-small sm-faint">{`${instance.instanceId} is idle. ${plugin.text.replace('reported', 'reported its playlists')}`}</p>
      )}
      {!plugin.problem && currentReconciliationError?.notFound === false && <RuledStrip absence="failed" label="Reconciliation unavailable" fact={currentReconciliationError.message} />}
    </div>
  )
}

type FallbackProgramListState =
  | { kind: 'loading' }
  | { kind: 'unavailable' }
  | { kind: 'failed'; message: string }
  | { kind: 'ready'; entry: FallbackProgramListEntry | null }

type FallbackProgramDetailState =
  | { kind: 'loading' }
  | { kind: 'noPermission' }
  | { kind: 'failed'; message: string }
  | { kind: 'ready'; detail: FallbackProgramResponse }

/**
 * Read-only fallback-program readiness evidence for one FPP host.
 * No acknowledge control — the installed FPP plugin reports that itself
 * (ADR-048), and a human typing what only the plugin can honestly know
 * would let a wrong acknowledgement read as show-ready before a show.
 */
function FallbackProgramGroup({ instance }: { instance: FPPInstance }) {
  const [list, setList] = useState<FallbackProgramListState>({ kind: 'loading' })
  const [detail, setDetail] = useState<FallbackProgramDetailState>({ kind: 'loading' })

  useEffect(() => {
    if (instance.instanceUuid === null) return
    let cancelled = false
    setList({ kind: 'loading' })
    listFallbackPrograms()
      .then((response) => {
        if (cancelled) return
        const entry = response.programs.find((program) => program.fppInstanceUuid === instance.instanceUuid) ?? null
        setList({ kind: 'ready', entry })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        if (err instanceof ApiError && err.status === 404) {
          setList({ kind: 'unavailable' })
          return
        }
        setList({ kind: 'failed', message: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [instance.instanceUuid])

  useEffect(() => {
    if (instance.instanceUuid === null) return
    let cancelled = false
    setDetail({ kind: 'loading' })
    getFallbackProgram(instance.instanceUuid)
      .then((response) => {
        if (!cancelled) setDetail({ kind: 'ready', detail: response })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        if (err instanceof ApiError && err.status === 403) {
          setDetail({ kind: 'noPermission' })
          return
        }
        setDetail({ kind: 'failed', message: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [instance.instanceUuid])

  return (
    <section aria-labelledby="inspect-fpp-fallback" className="sm-inspector__group">
      <h3 id="inspect-fpp-fallback" className="sm-subsection__title">
        Fallback program
      </h3>
      {instance.instanceUuid === null ? (
        <RuledStrip
          absence="empty"
          label="None"
          fact="No FPP UUID"
          detail="This FPP has not reported its UUID, so it cannot take a fallback program."
        />
      ) : list.kind === 'loading' ? (
        <RuledStrip absence="loading" label="Reading" fact="Reading the fallback program on this FPP." />
      ) : list.kind === 'unavailable' ? (
        <RuledStrip
          absence="unavailable"
          label="Unavailable"
          fact="This coordinator does not support fallback programs."
          detail="Update the coordinator to see the program on this FPP."
        />
      ) : list.kind === 'failed' ? (
        <RuledStrip absence="failed" label="Read failed" fact={list.message} />
      ) : list.entry === null ? (
        <RuledStrip absence="empty" label="Empty" fact="No fallback program exists for this FPP." />
      ) : (
        <>
          {fallbackProgramMetadataRows(list.entry).map((row) => (
            <div key={row.key} className="sm-inspector__row">
              <span className="sm-inspector__label sm-data">{row.label}</span>
              <p className="sm-inspector__value sm-data">{row.value}</p>
            </div>
          ))}
          {detail.kind === 'loading' ? (
            <RuledStrip absence="loading" label="Reading" fact="Reading the acknowledgement from this FPP." />
          ) : detail.kind === 'noPermission' ? (
            <RuledStrip
              absence="noPermission"
              label="No permission"
              fact="This device may not read fallback programs."
              detail="Sign in with an admin or scheduler role."
            />
          ) : detail.kind === 'failed' ? (
            <RuledStrip absence="failed" label="Read failed" fact={detail.message} />
          ) : (
            (() => {
              const ack = fallbackProgramAcknowledgement(detail.detail)
              return (
                <>
                  <div className="sm-inspector__row">
                    <span className="sm-inspector__label sm-data">FPP holds</span>
                    <div>
                      <p className="sm-inspector__state">
                        <StatusPair tone={ack.tone} label={ack.label} />
                      </p>
                      {ack.acknowledgedPackage !== null && <p className="sm-inspector__detail">Package {ack.acknowledgedPackage}</p>}
                      {ack.acknowledgedAt !== null && <p className="sm-inspector__detail">Acknowledged {ack.acknowledgedAt}</p>}
                    </div>
                  </div>
                  <div className="sm-inspector__row">
                    <span className="sm-inspector__label sm-data">Signature</span>
                    <p className="sm-inspector__value sm-data">{ack.signaturePresent ? 'Present' : 'Absent'}</p>
                  </div>
                </>
              )
            })()
          )}
        </>
      )}
    </section>
  )
}

