import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import {
  applyRenderSurface,
  clearRenderSurface,
  getAudioNode,
  getNodeLtcTest,
  declareNode,
  deleteNodeDeclaration,
  previewNodeDelete,
  getAudioAlignmentRun,
  getShowSurface,
  getNodeAssetManifest,
  listAssets,
  listAudioAlignmentRuns,
  listConfigObjects,
  listShowSurfacesForNode,
  probeRenderTransport,
  restartRenderPipeline,
  resyncNodeAssets,
  runDiscovery,
  startAudioAlignmentRun,
  stopAudioAlignmentRun,
  type AudioAlignmentRun,
  type AudioAlignmentRunSummary,
  type Asset,
  type Capability,
  type NodeAssetManifest,
  type RenderCommandResult,
  type ShowSurfaceConfigResponse,
} from '../api'
import {
  BlankingPlate,
  Button,
  ButtonRow,
  ConfirmDialog,
  DefinitionStrip,
  Freshness,
  Input,
  RuledStrip,
  Section,
  SelectableRow,
  StatusPair,
  Table,
  TableWrap,
  type Tone,
} from '../kit'
import { useModelContext } from '../app/ModelContext'
import { describeApiError, evaluateScope } from '../domain/session'
import { ageMs, effectiveServerTimeIso, formatClock, formatDateClock, formatDuration, parseIsoMs } from '../domain/time'
import { AudioTestStopWarning } from './AudioTestStopWarning'
import { NodeAudioTest } from './NodeAudioTest'
import { nodesSilentDuringTest, unconfirmedStop } from './nodeAudioTestModel'
import { NodeDeletePanel } from './NodeDeletePanel'
import { NodeLtcTest } from './NodeLtcTest'
import { ltcRereadKey, unconfirmedLtcStop } from './nodeLtcTestModel'
import { audioTestRereadKey, useNodeAudioTest, useNodeTestRead } from './useNodeAudioTest'
import { nodeSignalGroups, signalRows, signalSummary } from './monitorModel'
import { nodePlaybackStatus, type FreshReading, type SessionPlaybackRow } from './nodePlaybackModel'
import { nodeSyncStatus, type SignalFact } from './nodeSyncModel'
import { SurfaceEditor, type ShowChoice } from './SurfaceEditor'
import { KnownValueField, type KnownValues } from './knownValueField'
import { useCueCatalogDeploy } from './cueCatalogDeploy'
import { activeShowId, formatBytes, hashLabel, surfaceRenderStatus } from './showsModel'
import type { Model, Node } from '../api'

/** Whether this node is set to send timecode. Only a sign-in that can read node settings can tell from them. */
function useSetToSendTimecode(nodeId: string, enabled: boolean): boolean {
  const [held, setHeld] = useState<string | null>(null)
  useEffect(() => {
    if (!enabled) return
    let cancelled = false
    getAudioNode(nodeId).then(
      (r) => {
        if (!cancelled && r.payload.role === 'program+ltc') setHeld(nodeId)
      },
      () => {},
    )
    return () => {
      cancelled = true
    }
  }, [nodeId, enabled])
  return held === nodeId
}

/** Stable heading id for the drawer's `aria-labelledby`, present in both the found and not-found branches. */
export const NODE_DRAWER_TITLE_ID = 'nd-drawer-title'

const CONTROL_TONE: Record<Node['controlPlane']['state'], Tone> = { online: 'good', offline: 'bad', unknown: 'unknown' }
const CONTROL_WORD: Record<Node['controlPlane']['state'], string> = { online: 'Online', offline: 'Offline', unknown: 'Unknown' }

const MANIFEST_TONE: Record<NodeAssetManifest['state'], Tone> = { ready: 'good', not_ready: 'warn', unknown: 'unknown' }
const MANIFEST_LABEL: Record<NodeAssetManifest['state'], string> = { ready: 'Ready', not_ready: 'Not ready', unknown: 'Unknown' }

/** This node's surfaces and its asset manifest: on-demand reads, not part of the live model. */
type SurfacesState =
  | { kind: 'loading' }
  | { kind: 'loaded'; surfaces: ShowSurfaceConfigResponse[] }
  | { kind: 'failed'; reason: string; surfaces: ShowSurfaceConfigResponse[] }

function useNodeSurfaces(nodeId: string): { state: SurfacesState; reload: () => void } {
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<SurfacesState>({ kind: 'loading' })

  useEffect(() => {
    let cancelled = false
    setState((prev) => (prev.kind === 'loaded' ? prev : { kind: 'loading' }))
    listShowSurfacesForNode(nodeId)
      .then((response) => Promise.all(response.objects.map((object) => getShowSurface(object.id))))
      .then((surfaces) => {
        if (!cancelled) setState({ kind: 'loaded', surfaces })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setState((prev) => ({ kind: 'failed', reason: describeApiError(err), surfaces: prev.kind === 'loading' ? [] : prev.surfaces }))
      })
    return () => {
      cancelled = true
    }
  }, [nodeId, attempt])

  return { state, reload: () => setAttempt((n) => n + 1) }
}

type EditorLookups =
  | { kind: 'loading' }
  | { kind: 'loaded'; shows: ShowChoice[]; surfaceIds: string[] }
  | { kind: 'failed'; reason: string }

/** The show list and every stored surface id: ids are global, so a clash can come from any show or node. */
function useEditorLookups(attempt: number): EditorLookups {
  const [state, setState] = useState<EditorLookups>({ kind: 'loading' })
  useEffect(() => {
    let cancelled = false
    setState({ kind: 'loading' })
    Promise.all([listConfigObjects('show'), listConfigObjects('show.surface')])
      .then(([shows, surfaces]) => {
        if (cancelled) return
        setState({ kind: 'loaded', shows: shows.objects.map((o) => ({ id: o.id, label: o.label })), surfaceIds: surfaces.objects.map((o) => o.id) })
      })
      .catch((err: unknown) => {
        if (!cancelled) setState({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [attempt])
  return state
}

/** The active show when it exists, else the only show, else none. */
function defaultShowId(choices: readonly ShowChoice[], active: string | null): string {
  if (active !== null && choices.some((c) => c.id === active)) return active
  return choices.length === 1 && choices[0] !== undefined ? choices[0].id : ''
}

type ManifestState =
  | { kind: 'loading' }
  | { kind: 'loaded'; manifest: NodeAssetManifest; receivedAt: number }
  | { kind: 'failed'; reason: string; manifest: NodeAssetManifest | null; receivedAt: number | null }

function useNodeAssetManifest(nodeId: string): { state: ManifestState; reload: () => void } {
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<ManifestState>({ kind: 'loading' })

  useEffect(() => {
    let cancelled = false
    setState((prev) => (prev.kind === 'loaded' ? prev : { kind: 'loading' }))
    getNodeAssetManifest(nodeId)
      .then((response) => {
        if (!cancelled) setState({ kind: 'loaded', manifest: response.manifest, receivedAt: Date.now() })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        setState((prev) => ({
          kind: 'failed',
          reason: describeApiError(err),
          manifest: prev.kind === 'loading' ? null : prev.manifest,
          receivedAt: prev.kind === 'loaded' ? prev.receivedAt : prev.kind === 'failed' ? prev.receivedAt : null,
        }))
      })
    return () => {
      cancelled = true
    }
  }, [nodeId, attempt])

  return { state, reload: () => setAttempt((n) => n + 1) }
}

type ShowAssetsState = { kind: 'loading' } | { kind: 'loaded'; assets: Asset[] } | { kind: 'failed' }

type ShowAssets = { state: ShowAssetsState; reading: boolean; reload: () => void }

/** A reload keeps the last list on screen until the new one arrives. */
function useShowAssets(showId: string | null): ShowAssets {
  const [attempt, setAttempt] = useState(0)
  const [read, setRead] = useState<{ showId: string; attempt: number; state: ShowAssetsState } | null>(null)
  useEffect(() => {
    if (showId === null) return
    let cancelled = false
    listAssets({ show: showId })
      .then((response) => {
        if (!cancelled) setRead({ showId, attempt, state: { kind: 'loaded', assets: response.assets } })
      })
      .catch(() => {
        if (!cancelled) setRead({ showId, attempt, state: { kind: 'failed' } })
      })
    return () => {
      cancelled = true
    }
  }, [showId, attempt])
  const current = read !== null && read.showId === showId ? read : null
  return {
    state: current?.state ?? { kind: 'loading' },
    reading: showId !== null && current?.attempt !== attempt,
    reload: () => setAttempt((n) => n + 1),
  }
}

/** Sequences with exactly one current FSEQ file for this node, which is what the coordinator needs to apply one. */
function playableSequences(assets: readonly Asset[], nodeId: string): string[] {
  const counts = new Map<string, number>()
  for (const asset of assets) {
    if (!asset.current || asset.mediaType !== 'fseq') continue
    if (asset.targetKind === 'node' && asset.target !== nodeId) continue
    counts.set(asset.sequence, (counts.get(asset.sequence) ?? 0) + 1)
  }
  return [...counts].filter(([, count]) => count === 1).map(([sequence]) => sequence).sort()
}

/** The sequences one surface can play now, or the reason there are none. */
function surfaceSequences(model: Model, surface: ShowSurfaceConfigResponse, assetsState: ShowAssetsState): { known: KnownValues; none: string } {
  if (model.currentRuns === null) {
    return {
      known: model.currentRunsFetchFailed ? { kind: 'failed', reason: 'The active show could not be read. Type the sequence id.' } : { kind: 'loading' },
      none: '',
    }
  }
  const active = activeShowId(model)
  if (active === null) return { known: { kind: 'loaded', options: [] }, none: 'No show is active. Activate a show first.' }
  if (surface.payload.show !== active) {
    return { known: { kind: 'loaded', options: [] }, none: `This surface belongs to show ${surface.payload.show}, which is not active. Activate that show first.` }
  }
  if (assetsState.kind === 'loading') return { known: { kind: 'loading' }, none: '' }
  if (assetsState.kind === 'failed') {
    return { known: { kind: 'failed', reason: "The show's sequences could not be read. Type the sequence id." }, none: '' }
  }
  return {
    known: { kind: 'loaded', options: playableSequences(assetsState.assets, surface.payload.node).map((id) => ({ id, label: id })) },
    none: 'No sequence has exactly one FSEQ file for this node. Upload the FSEQ, or remove the extras.',
  }
}

function advertisedText(capability: Capability): string {
  const attrs = capability.attributes
  if (attrs === undefined || Object.keys(attrs).length === 0) return 'no attributes reported'
  return Object.entries(attrs)
    .map(([key, value]) => `${key}: ${typeof value === 'string' ? value : JSON.stringify(value)}`)
    .join(' · ')
}

/** A count with no accompanying list of names, derived only from the shapes actually reported. */
function reportsCountNotNames(capability: Capability): boolean {
  const attrs = capability.attributes
  if (attrs === undefined) return false
  const values = Object.values(attrs)
  return values.some((value) => typeof value === 'number') && !values.some((value) => Array.isArray(value))
}

/** Short names of the held routes the node reports as gone, in the order it reports them. */
function missingRouteNames(node: Node): string[] {
  const raw = node.capabilities.find((c) => c.id === 'audio.output.local')?.attributes?.missingRoutes
  if (!Array.isArray(raw)) return []
  const names = new Set<string>()
  for (const item of raw) {
    const route = (item as { route?: unknown } | null)?.route
    if (typeof route === 'string' && route !== '') {
      names.add(route.replace(/^(plug)?(hw|dmix|dsnoop):(CARD=)?/, '').split(',')[0] ?? route)
    }
  }
  return [...names]
}

function surfaceDisplay(surface: ShowSurfaceConfigResponse): string {
  const output = surface.payload.output
  if (output.transport === 'hdmi') return output.hdmi?.display ?? ''
  return output.ndi?.sourceName ?? ''
}

function ManifestEmptyRow({ manifest, fact }: { manifest: NodeAssetManifest; fact: string }) {
  if (manifest.state === 'unknown') {
    return (
      <RuledStrip
        absence="unobserved"
        label="No verdict"
        fact="This node has not reported its assets yet."
        detail={manifest.reason ?? 'Nothing has been checked yet.'}
      />
    )
  }
  return <RuledStrip absence="empty" label="None" fact={fact} />
}

const RESYNC_REQUEST_TONE: Record<NonNullable<NodeAssetManifest['resyncRequest']>['state'], Tone> = {
  pending: 'pending',
  dispatched: 'pending',
  resolved: 'good',
  failed: 'bad',
}
const RESYNC_REQUEST_LABEL: Record<NonNullable<NodeAssetManifest['resyncRequest']>['state'], string> = {
  pending: 'Waiting for the node',
  dispatched: 'Waiting for the node',
  resolved: 'Confirmed',
  failed: 'Failed',
}

/**
 * The real state of this node's most recent "Re-sync all" request,
 * replacing a fixed post-press note with what the node's own asset data
 * now says: still waiting, confirmed (with the reason the coordinator
 * recorded once a fresh report answered it), or failed (with the reason
 * a publish failure or the 30-second reconciliation timeout recorded).
 * Absent entirely when this node has never had a re-sync request.
 */
function ResyncRequestStatusNote({ request }: { request: NodeAssetManifest['resyncRequest'] }) {
  if (request === undefined) return null
  const detail =
    request.state === 'resolved' || request.state === 'failed'
      ? (request.outcomeReason ?? '')
      : `Asked at ${formatClock(request.issuedAt) ?? 'an unrecorded time'}.`
  return (
    <p className="sm-section__footnote">
      <StatusPair tone={RESYNC_REQUEST_TONE[request.state]} label={RESYNC_REQUEST_LABEL[request.state]} /> {detail}
    </p>
  )
}

type RenderOutcome = { tone: Tone; label: string; detail: string }

function renderOutcome(result: RenderCommandResult): RenderOutcome {
  if (result.outcome === 'confirmed') return { tone: 'good', label: 'Confirmed', detail: result.outcomeReason }
  if (result.outcome === 'unconfirmed') return { tone: result.pipelineFailed ? 'bad' : 'warn', label: result.pipelineFailed ? 'Pipeline failed' : 'Not confirmed', detail: result.outcomeReason }
  return { tone: 'pending', label: 'Still resolving', detail: result.outcomeReason }
}

/** Add, edit or remove a surface of this node, in the same editor the Shows screen uses. */
function NodeSurfaceEditor({
  nodeId,
  surface,
  onChanged,
  onSaved,
  onClose,
}: {
  nodeId: string
  surface: ShowSurfaceConfigResponse | null
  onChanged: () => void
  onSaved: (surfaceId: string) => void
  onClose: () => void
}) {
  const model = useModelContext()
  const [current, setCurrent] = useState(surface)
  const [attempt, setAttempt] = useState(0)
  const lookups = useEditorLookups(attempt)
  const close = (
    <div className="sm-btn-row">
      <Button variant="quiet" onClick={onClose}>
        Close
      </Button>
    </div>
  )
  if (lookups.kind === 'loading') {
    return (
      <>
        <RuledStrip absence="loading" label="Reading" fact="Loading shows and surfaces." />
        {close}
      </>
    )
  }
  if (lookups.kind === 'failed') {
    return (
      <>
        <RuledStrip
          absence="failed"
          label="Read failed"
          fact={lookups.reason}
          detail={
            <button type="button" className="sm-linkbutton" onClick={() => setAttempt((n) => n + 1)}>
              Try again
            </button>
          }
        />
        {close}
      </>
    )
  }
  return (
    <>
      {close}
      <SurfaceEditor
        key={`${current?.id ?? 'new'}:${current?.revision ?? 0}`}
        showId={current?.payload.show ?? defaultShowId(lookups.shows, activeShowId(model))}
        showChoices={lookups.shows}
        fixedNode={nodeId}
        surface={current}
        existingIds={lookups.surfaceIds}
        model={model}
        onSaved={(response) => {
          setCurrent(response)
          onSaved(response.id)
          onChanged()
        }}
        onDeleted={() => {
          onChanged()
          onClose()
        }}
        onCancel={onClose}
      />
    </>
  )
}

/** A node holding no assignment for a surface is repaired by the show's cue catalog deploy; no sequence is named. */
function MissingAssignmentRepair({ nodeId, gate }: { nodeId: string; gate: ReturnType<typeof evaluateScope> }) {
  const { catalog, error, conflictDetail, result, deploying, confirmingOverride, setConfirmingOverride, deploy, deployAnyway, confirmDeployAnyway } = useCueCatalogDeploy(nodeId)
  const configured = catalog?.configured === true
  const blocked = !gate.allowed || deploying || !configured
  const title = !gate.allowed ? gate.reason : catalog !== null && !catalog.configured ? 'No active-show cue catalog is configured.' : undefined
  return (
    <div className="sm-stack-2">
      <p className="sm-small">This node is not rendering this surface. Redeploy the cue catalog.</p>
      <ButtonRow>
        <Button variant="primary" disabled={blocked} title={title} onClick={() => deploy()}>
          {deploying ? 'Redeploying…' : 'Redeploy cue catalog'}
        </Button>
        {conflictDetail !== null && (
          <Button variant="danger" disabled={!gate.allowed || deploying} title={gate.allowed ? undefined : gate.reason} onClick={deployAnyway}>
            Deploy anyway
          </Button>
        )}
      </ButtonRow>
      {conflictDetail !== null && <p className="sm-outcome__detail">Refused: {conflictDetail}</p>}
      {error !== null && <p className="sm-outcome__detail">{error}</p>}
      {result !== null && (
        <div className="sm-outcome" role="status">
          <StatusPair tone={result.outcome === 'confirmed' ? 'good' : result.outcome === 'unconfirmed' ? 'warn' : result.outcome === '' ? 'pending' : 'bad'} label={result.outcome === '' ? 'Still resolving' : result.outcome.charAt(0).toUpperCase() + result.outcome.slice(1)} />
          <p className="sm-outcome__detail">{result.reason ?? 'The cue catalog was sent to this node.'}</p>
        </div>
      )}
      <ConfirmDialog open={confirmingOverride} title="Deploy anyway?" detail={<p className="sm-body">{conflictDetail}</p>} confirmLabel="Deploy anyway" onConfirm={confirmDeployAnyway} onCancel={() => setConfirmingOverride(false)} />
    </div>
  )
}

/** A surface's four real render commands stay beside the assignment they address. */
function RenderSurfaceControls({ nodeId, surface, showAssets, gate }: { nodeId: string; surface: ShowSurfaceConfigResponse; showAssets: ShowAssets; gate: ReturnType<typeof evaluateScope> }) {
  const surfaceId = surface.id
  const model = useModelContext()
  const { known, none } = surfaceSequences(model, surface, showAssets.state)
  const [sequenceId, setSequenceId] = useState('')
  const [running, setRunning] = useState<string | null>(null)
  const [outcome, setOutcome] = useState<RenderOutcome | null>(null)

  const run = (label: string, command: () => Promise<RenderCommandResult>) => {
    setRunning(label)
    setOutcome(null)
    command()
      .then((result) => setOutcome(renderOutcome(result)))
      .catch((err: unknown) => setOutcome({ tone: 'bad', label: 'Refused', detail: `${label}: ${describeApiError(err)}` }))
      .finally(() => setRunning(null))
  }

  return (
    <div className="sm-stack-2">
      <KnownValueField label="Sequence id" known={known} value={sequenceId} onChange={setSequenceId} prompt="Select a sequence…" none={none} />
      {surface.payload.show === activeShowId(model) && (
        <ButtonRow>
          <Button size="compact" variant="quiet" disabled={showAssets.reading} title={showAssets.reading ? 'Reading the sequences.' : undefined} onClick={showAssets.reload}>
            {showAssets.reading ? 'Reading…' : 'Reload sequences'}
          </Button>
        </ButtonRow>
      )}
      <ButtonRow>
        <Button
          variant="primary"
          disabled={!gate.allowed || running !== null || sequenceId.trim() === ''}
          title={!gate.allowed ? gate.reason : sequenceId.trim() === '' ? 'Choose the sequence to apply.' : undefined}
          onClick={() => run('Apply', () => applyRenderSurface(nodeId, surfaceId, sequenceId.trim()))}
        >
          {running === 'Apply' ? 'Applying…' : 'Apply'}
        </Button>
        <Button variant="danger" disabled={!gate.allowed || running !== null} title={gate.allowed ? undefined : gate.reason} onClick={() => run('Clear', () => clearRenderSurface(nodeId, surfaceId))}>
          {running === 'Clear' ? 'Clearing…' : 'Clear'}
        </Button>
        <Button disabled={!gate.allowed || running !== null} title={gate.allowed ? undefined : gate.reason} onClick={() => run('Restart pipeline', () => restartRenderPipeline(nodeId, surfaceId))}>
          {running === 'Restart pipeline' ? 'Restarting…' : 'Restart pipeline'}
        </Button>
        <Button disabled={!gate.allowed || running !== null} title={gate.allowed ? undefined : gate.reason} onClick={() => run('Probe transport', () => probeRenderTransport(nodeId, surfaceId))}>
          {running === 'Probe transport' ? 'Probing…' : 'Probe transport'}
        </Button>
      </ButtonRow>
      {outcome !== null && (
        <div className="sm-outcome" role="status">
          <StatusPair tone={outcome.tone} label={outcome.label} />
          <p className="sm-outcome__detail">{outcome.detail}</p>
        </div>
      )}
    </div>
  )
}

function CueCatalogControls({ nodeId, gate }: { nodeId: string; gate: ReturnType<typeof evaluateScope> }) {
  const { catalog, error, conflictDetail, result, deploying, confirmingOverride, setConfirmingOverride, deploy, deployAnyway, confirmDeployAnyway } = useCueCatalogDeploy(nodeId)
  const label = result === null || result.outcome === '' ? 'Still resolving' : result.outcome.charAt(0).toUpperCase() + result.outcome.slice(1)
  return <div className="sm-stack-3"><h3 className="sm-subsection__title">Cue catalog</h3>{catalog === null ? <RuledStrip absence={error === null ? 'loading' : 'failed'} label={error === null ? 'Reading' : 'Read failed'} fact={error ?? 'Reading this node’s resolved cue catalog.'} /> : <><p className="sm-small sm-muted">{catalog.configured ? `${catalog.entries.length} entries · ${catalog.acknowledgedStatus.replace('catalog-', '').replace('-', ' ')}` : 'No active-show cue catalog is configured.'}</p><ButtonRow><Button disabled={!gate.allowed || deploying || !catalog.configured} title={gate.allowed ? undefined : gate.reason} onClick={() => deploy()}>{deploying ? 'Deploying…' : 'Deploy cue catalog'}</Button>{conflictDetail !== null && <Button variant="danger" disabled={!gate.allowed || deploying} title={gate.allowed ? undefined : gate.reason} onClick={deployAnyway}>Deploy anyway</Button>}</ButtonRow></>}{conflictDetail !== null && <p className="sm-outcome__detail">Refused: {conflictDetail}</p>}{result !== null && <div className="sm-outcome"><StatusPair tone={result.outcome === 'confirmed' ? 'good' : result.outcome === 'unconfirmed' ? 'warn' : result.outcome === '' ? 'pending' : 'bad'} label={label} /><p className="sm-outcome__detail">{result.reason ?? `Catalog version ${result.revision} was dispatched.`}</p>{result.overriddenConditions !== undefined && result.overriddenConditions.length > 0 && <p className="sm-outcome__detail">Deployed with operator override: {result.overriddenConditions.map((c) => c.claim).join('; ')}</p>}</div>}<ConfirmDialog open={confirmingOverride} title="Deploy anyway?" detail={<><p className="sm-body">{conflictDetail}</p><p className="sm-small sm-muted">This records you as having accepted the conflict for the deployed version.</p></>} confirmLabel="Deploy anyway" onConfirm={confirmDeployAnyway} onCancel={() => setConfirmingOverride(false)} /></div>
}

function FactLine({ fact, className }: { fact: SignalFact<string>; className: string }) {
  if (fact.kind === 'absent') return <RuledStrip absence={fact.absence} label={fact.label} fact={fact.fact} />
  return <p className={className}>{fact.value}</p>
}

/** ADR-052 decision 6: the local clock, the sync line, and the PTP steer, for a node that already carries the audio capability. */
function SyncStatusSection({ node }: { node: Node }) {
  const status = nodeSyncStatus(node)
  return (
    <Section id="nd-sync" title="Clock and sync">
      <DefinitionStrip
        items={[
          {
            term: 'Local clock',
            value:
              status.localClock.kind === 'value' ? (
                <span className="sm-data">
                  {status.localClock.value.name}
                  {status.localClock.value.setByOperator ? ' (set by the operator)' : ''}
                </span>
              ) : (
                <RuledStrip absence={status.localClock.absence} label={status.localClock.label} fact={status.localClock.fact} />
              ),
          },
        ]}
      />
      <FactLine fact={status.syncLine} className="sm-data" />
      <FactLine fact={status.steer} className="sm-small sm-muted" />
    </Section>
  )
}

/** A fresh reading's value plus its own age, shown with the kit's usual age treatment; an absent reading falls back to a RuledStrip. */
function PositionCell({ fact }: { fact: SignalFact<FreshReading> }) {
  if (fact.kind === 'absent') return <RuledStrip absence={fact.absence} label={fact.label} fact={fact.fact} />
  return (
    <span className="sm-data">
      {fact.value.text} <Freshness text={`${formatDuration(fact.value.ageMs)} old`} />
    </span>
  )
}

function SessionsTable({ rows, label }: { rows: readonly SessionPlaybackRow[]; label: string }) {
  return (
    <TableWrap label={label}>
      <Table minWidth={620}>
        <thead>
          <tr>
            <th scope="col">Session</th>
            <th scope="col">Playing</th>
            <th scope="col">State</th>
            <th scope="col">Position</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.sessionId}>
              <td>
                <strong>{row.sessionId}</strong>
                <br />
                <FactLine fact={row.sourceRole} className="sm-small sm-muted" />
              </td>
              <td>
                <FactLine fact={row.item} className="sm-data" />
              </td>
              <td>
                <FactLine fact={row.state} className="sm-data" />
              </td>
              <td>
                <PositionCell fact={row.position} />
              </td>
            </tr>
          ))}
        </tbody>
      </Table>
    </TableWrap>
  )
}

/** What each audio session this node reports is playing and where it is, advancing between reports (BUILD-PLAN). */
function PlaybackSection({ node, nowMs }: { node: Node; nowMs: number }) {
  const status = nodePlaybackStatus(node, nowMs)
  return (
    <Section id="nd-playback" title="Now playing">
      {status.sessions.length === 0 ? (
        <RuledStrip absence="empty" label="None" fact="No audio session is running on this node." />
      ) : (
        <SessionsTable rows={status.sessions} label="Audio sessions on this node, scrollable" />
      )}
      {status.unusedSessions.length > 0 && (
        <>
          <p className="sm-small sm-muted">
            Stopped session{status.unusedSessions.length === 1 ? '' : 's'} no cue uses: {status.unusedSessions.length}.
          </p>
          <SessionsTable rows={status.unusedSessions} label="Unused audio sessions on this node, scrollable" />
        </>
      )}
      <div className="sm-small sm-muted">
        <span>LTC timecode: </span>
        <PositionCell fact={status.ltcTimecode} />
      </div>
    </Section>
  )
}

type RunsState = { kind: 'loading' } | { kind: 'loaded'; runs: AudioAlignmentRun[] } | { kind: 'failed'; reason: string }
type RunDetailState = { kind: 'loading' } | { kind: 'loaded'; summary: AudioAlignmentRunSummary } | { kind: 'failed'; reason: string }

/**
 * The node's own alignmentSampledAt/alignmentOffsetMs while a run is
 * active; never a series plot, only a count and the two summary numbers.
 * Only rendered for a node that has advertised an audio.* capability: a
 * projector-only node can never receive a sample.
 */
function DriftRecordingSection({ nodeId, hasAudioCapability, gate }: { nodeId: string; hasAudioCapability: boolean; gate: ReturnType<typeof evaluateScope> }) {
  const [attempt, setAttempt] = useState(0)
  const [runsState, setRunsState] = useState<RunsState>({ kind: 'loading' })
  const [details, setDetails] = useState<Record<string, RunDetailState>>({})
  const [starting, setStarting] = useState(false)
  const [startError, setStartError] = useState<string | null>(null)
  const [stoppingId, setStoppingId] = useState<string | null>(null)
  const [stopError, setStopError] = useState<string | null>(null)

  useEffect(() => {
    if (!hasAudioCapability) return
    let cancelled = false
    setRunsState({ kind: 'loading' })
    listAudioAlignmentRuns(nodeId)
      .then((response) => {
        if (cancelled) return
        setRunsState({ kind: 'loaded', runs: response.runs })
        setDetails({})
        for (const run of response.runs) {
          setDetails((prev) => ({ ...prev, [run.id]: { kind: 'loading' } }))
          // summary always covers the run's full series regardless of
          // limit (api/openapi.yaml), so limit 1 avoids paying for up to
          // 5000 discarded samples per run on every page load.
          getAudioAlignmentRun(nodeId, run.id, 1)
            .then((detail) => {
              if (cancelled) return
              setDetails((prev) => ({ ...prev, [run.id]: { kind: 'loaded', summary: detail.summary } }))
            })
            .catch((err: unknown) => {
              if (cancelled) return
              setDetails((prev) => ({ ...prev, [run.id]: { kind: 'failed', reason: describeApiError(err) } }))
            })
        }
      })
      .catch((err: unknown) => {
        if (!cancelled) setRunsState({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [nodeId, attempt, hasAudioCapability])

  if (!hasAudioCapability) {
    return (
      <Section id="nd-drift" title="Drift recording">
        <RuledStrip
          absence="unobserved"
          label="No audio output"
          fact="This node has no audio output, so it cannot record drift."
        />
      </Section>
    )
  }

  const runs = runsState.kind === 'loaded' ? runsState.runs : []
  const activeRun = runs.find((run) => run.stoppedAt === null) ?? null
  const pastRuns = runs.filter((run) => run.stoppedAt !== null)

  const start = () => {
    setStarting(true)
    setStartError(null)
    startAudioAlignmentRun(nodeId)
      .then(() => setAttempt((n) => n + 1))
      .catch((err: unknown) => setStartError(describeApiError(err)))
      .finally(() => setStarting(false))
  }

  const stop = (runId: string) => {
    setStoppingId(runId)
    setStopError(null)
    stopAudioAlignmentRun(nodeId, runId)
      .then(() => setAttempt((n) => n + 1))
      .catch((err: unknown) => {
        setStopError(describeApiError(err))
        // The run may have already been stopped by someone else; refetch
        // rather than leave a stale active run showing on this device.
        setAttempt((n) => n + 1)
      })
      .finally(() => setStoppingId(null))
  }

  return (
    <Section id="nd-drift" title="Drift recording">
      {runsState.kind === 'loading' && (
        <RuledStrip absence="loading" label="Reading" fact="Loading drift recordings." />
      )}
      {runsState.kind === 'failed' && <RuledStrip absence="failed" label="Read failed" fact={runsState.reason} />}
      {runsState.kind === 'loaded' && (
        <>
          <div className="sm-stack-3">
            {activeRun !== null ? (
              <div className="sm-outcome">
                <StatusPair tone="pending" label="Recording" />
                <p className="sm-outcome__detail">
                  Started {formatDateClock(activeRun.startedAt) ?? 'at an unrecorded time'} by {activeRun.startedBy}.
                </p>
                <DriftSummaryBlock detail={details[activeRun.id]} />
                <Button
                  variant="danger"
                  disabled={!gate.allowed || stoppingId === activeRun.id}
                  title={gate.allowed ? undefined : gate.reason}
                  onClick={() => stop(activeRun.id)}
                >
                  {stoppingId === activeRun.id ? 'Stopping…' : 'Stop'}
                </Button>
              </div>
            ) : (
              <Button disabled={!gate.allowed || starting} title={gate.allowed ? undefined : gate.reason} onClick={start}>
                {starting ? 'Starting…' : 'Start drift recording'}
              </Button>
            )}
          </div>
          {startError !== null && <RuledStrip absence="failed" label="Start failed" fact={startError} />}
          {stopError !== null && <RuledStrip absence="failed" label="Stop failed" fact={stopError} />}

          <h3 className="sm-subsection__title">Past runs</h3>
          {pastRuns.length === 0 ? (
            <RuledStrip absence="empty" label="None" fact="No completed drift recording exists for this node." />
          ) : (
            pastRuns.map((run) => <DriftRunRow key={run.id} run={run} detail={details[run.id]} />)
          )}
        </>
      )}
    </Section>
  )
}

function DriftSummaryBlock({ detail }: { detail: RunDetailState | undefined }) {
  if (detail === undefined || detail.kind === 'loading') {
    return <RuledStrip absence="loading" label="Reading" fact="Reading this run's summary." />
  }
  if (detail.kind === 'failed') {
    return <RuledStrip absence="failed" label="Read failed" fact={detail.reason} />
  }
  return <DriftRunSummary summary={detail.summary} />
}

function DriftRunRow({ run, detail }: { run: AudioAlignmentRun; detail: RunDetailState | undefined }) {
  return (
    <div className="sm-stack-3">
      <p className="sm-small sm-muted">
        {formatDateClock(run.startedAt) ?? 'unrecorded time'} to {run.stoppedAt !== null ? (formatDateClock(run.stoppedAt) ?? 'unrecorded time') : 'active'}
        {' · started by '}
        {run.startedBy}
        {run.stoppedBy !== null && <>, stopped by {run.stoppedBy}</>}
      </p>
      <DriftSummaryBlock detail={detail} />
    </div>
  )
}

/** No number here is invented: a null summary field is stated as unavailable, never rendered as zero. */
function DriftRunSummary({ summary }: { summary: AudioAlignmentRunSummary }) {
  return (
    <p className="sm-small sm-muted">
      {summary.sampleCount} sample{summary.sampleCount === 1 ? '' : 's'}
      {summary.maxExcursionOffsetMs !== null && (
        <>
          {', max excursion '}
          {summary.maxExcursionOffsetMs} ms
          {summary.maxExcursionSampledAt !== null && ` at ${formatDateClock(summary.maxExcursionSampledAt) ?? 'an unrecorded time'}`}
        </>
      )}
      {summary.driftRateMsPerHour !== null ? (
        <>, drift {summary.driftRateMsPerHour} ms/hour</>
      ) : (
        <>, drift rate unavailable{summary.driftRateUnavailableReason !== undefined ? `: ${summary.driftRateUnavailableReason}` : ''}</>
      )}
    </p>
  )
}

export function NodeDetail() {
  const { nodeId = '' } = useParams<{ nodeId: string }>()
  const model = useModelContext()
  const navigate = useNavigate()
  const [, setPlaybackTick] = useState(0)
  useEffect(() => {
    const id = setInterval(() => setPlaybackTick((tick) => tick + 1), 1000)
    return () => clearInterval(id)
  }, [])
  const nowIso = effectiveServerTimeIso(model.serverTime, model.serverTimeReceivedAt, Date.now())
  const nowMs = parseIsoMs(nowIso) ?? Date.now()
  const node = model.nodes.find((candidate) => candidate.nodeId === nodeId)

  const { state: surfacesState, reload: reloadSurfaces } = useNodeSurfaces(nodeId)
  const [editing, setEditing] = useState<string | null>(null)
  const [editorKey, setEditorKey] = useState(0)
  const openEditor = (id: string) => {
    setEditing(id)
    setEditorKey((n) => n + 1)
  }
  const { state: manifestState, reload: reloadManifest } = useNodeAssetManifest(nodeId)
  const showAssets = useShowAssets(activeShowId(model))

  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')
  const renderGate = evaluateScope(model.session, model.sessionFetchFailed, 'render:command')
  const assetWriteGate = evaluateScope(model.session, model.sessionFetchFailed, 'asset:write')
  const audioGate = evaluateScope(model.session, model.sessionFetchFailed, 'audio:command')

  const [labelValue, setLabelValue] = useState(node?.label ?? '')
  const [savingLabel, setSavingLabel] = useState(false)
  const [labelError, setLabelError] = useState<string | null>(null)
  const [declaring, setDeclaring] = useState(false)
  const [declareError, setDeclareError] = useState<string | null>(null)

  useEffect(() => {
    setLabelValue(node?.label ?? '')
    setLabelError(null)
  }, [node?.nodeId, node?.label])

  const [runningDiscovery, setRunningDiscovery] = useState(false)
  const [discoveryError, setDiscoveryError] = useState<string | null>(null)
  const [discoveryNote, setDiscoveryNote] = useState<string | null>(null)

  const [resyncing, setResyncing] = useState(false)
  const [resyncError, setResyncError] = useState<string | null>(null)

  const audioTest = useNodeAudioTest(
    nodeId,
    audioGate.allowed && (node?.capabilities.some((c) => c.id.startsWith('audio.')) ?? false),
    node === undefined ? '' : audioTestRereadKey(node, model),
  )

  const setToSendTimecode = useSetToSendTimecode(nodeId, gate.allowed && (node?.capabilities.some((c) => c.id.startsWith('audio.')) ?? false))
  const sendsTimecode =
    node !== undefined &&
    (setToSendTimecode ||
      node.capabilities.some((c) => c.id === 'audio.ltc.test') ||
      node.audio.some((e) => e.signal === 'node.audio.ltc.test.running' && e.value === true))
  const ltcTest = useNodeTestRead(getNodeLtcTest, nodeId, audioGate.allowed && sendsTimecode, node === undefined ? '' : ltcRereadKey(node, model))

  if (node === undefined) {
    return (
      <>
        <h2 id={NODE_DRAWER_TITLE_ID} className="sm-sr-only">
          Node {nodeId}
        </h2>
        <BlankingPlate
          absence="empty"
          stamp="Not found"
          eyebrow={`${nodeId} · not found`}
          title="This coordinator has no record of this node"
          detail="It may never have reported, or it was removed."
          actions={
            <Link className="sm-btn sm-btn--primary" to="/monitor/fleet">
              Back to Fleet
            </Link>
          }
        />
      </>
    )
  }

  const heard = node.evidence.heartbeat.observedAt ?? node.evidence.hello.observedAt
  const age = ageMs(heard, nowIso)
  const controlLabel = age === null ? CONTROL_WORD[node.controlPlane.state] : `${CONTROL_WORD[node.controlPlane.state]} ${formatDuration(age)}`

  const notReporting = node.controlPlane.state !== 'online'
  const lastWill = node.evidence.lastWill
  // The signal's value is the node's own online flag from its last-will topic,
  // so a departure is a collected record whose value is false, not any record.
  const lastWillCollected = lastWill.state !== 'not_collected'
  const lastWillSaysGone = lastWillCollected && lastWill.value === false

  const nodeSignalRows = signalRows(model, nowIso).filter((row) => row.resourceTo === `/monitor/fleet/node/${node.nodeId}`)
  const signalsLine = signalSummary(nodeSignalRows)

  const hasAudioCapability = node.capabilities.some((capability) => capability.id.startsWith('audio.'))
  const countNotNamesCapability = node.capabilities.find(reportsCountNotNames)
  const missingRoutes = missingRouteNames(node)
  const testStop = unconfirmedStop(audioTest.state.kind === 'loaded' ? audioTest.state.test : null)
  const testMayBePlaying = testStop !== null || nodesSilentDuringTest(model, nowIso).some((n) => n.nodeId === node.nodeId)

  const ltcStop = unconfirmedLtcStop(model, node.nodeId)

  const saveLabel = () => {
    setSavingLabel(true)
    setLabelError(null)
    declareNode(node.nodeId, labelValue, node.declaration.notes ?? '')
      .then(() => setSavingLabel(false))
      .catch((err: unknown) => {
        setLabelError(describeApiError(err))
        setSavingLabel(false)
      })
  }

  const declareClick = () => {
    setDeclaring(true)
    setDeclareError(null)
    declareNode(node.nodeId, labelValue, node.declaration.notes ?? '')
      .then(() => setDeclaring(false))
      .catch((err: unknown) => {
        setDeclareError(describeApiError(err))
        setDeclaring(false)
      })
  }

  const runDiscoveryClick = () => {
    setRunningDiscovery(true)
    setDiscoveryError(null)
    setDiscoveryNote(null)
    runDiscovery()
      .then((response) => {
        setRunningDiscovery(false)
        setDiscoveryNote(`Requested discovery run ${response.run.id}.`)
      })
      .catch((err: unknown) => {
        setRunningDiscovery(false)
        setDiscoveryError(describeApiError(err))
      })
  }

  const resync = () => {
    setResyncing(true)
    setResyncError(null)
    resyncNodeAssets(node.nodeId)
      .then(() => reloadManifest())
      .catch((err: unknown) => setResyncError(describeApiError(err)))
      .finally(() => setResyncing(false))
  }

  const manifestData = manifestState.kind === 'loading' ? null : manifestState.manifest
  const surfaces = surfacesState.kind === 'loading' ? [] : surfacesState.surfaces
  const editingSurface = editing === null || editing === 'new' ? null : (surfaces.find((s) => s.id === editing) ?? null)
  return (
    <div className="sm-node-drawer">
      <p className="sm-eyebrow">Node</p>
      <div className="sm-page__head">
        <div>
          <div className="sm-inline-row">
            <h2 id={NODE_DRAWER_TITLE_ID} className="sm-inspector__title">
              {node.label ?? node.nodeId}
            </h2>
            <StatusPair tone={CONTROL_TONE[node.controlPlane.state]} label={controlLabel} />
          </div>
        </div>
        <ButtonRow>
          <Button onClick={runDiscoveryClick} disabled={runningDiscovery || !gate.allowed} title={gate.allowed ? undefined : gate.reason}>
            {runningDiscovery ? 'Running…' : 'Run discovery'}
          </Button>
        </ButtonRow>
      </div>
      {discoveryError !== null && <RuledStrip absence="failed" label="Refused" fact={discoveryError} />}
      {discoveryNote !== null && <p className="sm-small sm-muted">{discoveryNote}</p>}

      {notReporting && (
        <RuledStrip
          absence="failed"
          label="Not reporting"
          fact={
            lastWillSaysGone
              ? `Last will received at ${formatClock(lastWill.observedAt) ?? 'an unrecorded time'}. The agent stopped.`
              : lastWillCollected
                ? 'This node is not reporting. The cause is unknown.'
                : 'This node is not reporting. The agent stopped or the network dropped.'
          }
          detail="Everything below is its last known state."
        />
      )}

      {testMayBePlaying && (
        <AudioTestStopWarning key={`stop-${node.nodeId}`} node={node} stop={testStop} gate={audioGate} link={false} onSettled={audioTest.reload} />
      )}

      {ltcStop !== null && (
        <AudioTestStopWarning
          key={`ltc-stop-${node.nodeId}`}
          test="timecode"
          node={node}
          stop={{ reason: ltcStop, since: null }}
          gate={audioGate}
          link={false}
          onSettled={ltcTest.reload}
        />
      )}

      <Section id="nd-ident" title="Identity">
        <DefinitionStrip
          items={[
            { term: 'Node id', value: <span className="sm-data">{node.nodeId}</span> },
            {
              term: 'Label',
              value: (
                <div className="sm-inline-row">
                  <Input
                    aria-label="Label"
                    value={labelValue}
                    onChange={(e) => setLabelValue(e.target.value)}
                    style={{ maxWidth: 320 }}
                  />
                  <Button
                    onClick={saveLabel}
                    disabled={savingLabel || labelValue === (node.label ?? '') || !gate.allowed}
                    title={gate.allowed ? undefined : gate.reason}
                  >
                    {savingLabel ? 'Saving…' : 'Save label'}
                  </Button>
                </div>
              ),
              detail: labelError !== null ? <span className="sm-field__error">{labelError}</span> : undefined,
            },
            {
              term: 'Declared',
              value: node.declaration.declared ? (
                `${formatDateClock(node.declaration.declaredAt) ?? 'an unrecorded time'} by ${node.declaration.declaredByPrincipalName ?? 'an unknown user'}`
              ) : (
                <div className="sm-inline-row">
                  <span>Not declared</span>
                  <Button onClick={declareClick} disabled={declaring || !gate.allowed} title={gate.allowed ? undefined : gate.reason}>
                    {declaring ? 'Declaring…' : 'Declare node'}
                  </Button>
                </div>
              ),
              detail: declareError !== null ? <span className="sm-field__error">{declareError}</span> : undefined,
            },
            {
              term: 'Agent build',
              value: <span className="sm-data">{node.agentVersion ?? 'not reported'}</span>,
              detail: 'As of its last report, not now.',
            },
            {
              term: 'Signals',
              value: (
                <>
                  <Link to="/monitor/signals">{nodeSignalRows.length} signals</Link>
                </>
              ),
              detail: signalsLine,
            },
          ]}
        />
      </Section>

      <Section
        id="nd-signals"
        title="Signals"
        aside={<Link to="/monitor/signals">{nodeSignalRows.length} signals</Link>}
      >
        {nodeSignalGroups(node).map((group) => (
          <section key={group.name} aria-labelledby={`nd-signals-${group.name}`} className="sm-inspector__group">
            <h3 id={`nd-signals-${group.name}`} className="sm-subsection__title">
              {group.name}
            </h3>
            {group.absent !== null ? (
              <RuledStrip absence="unobserved" label="Never advertised" fact="Nothing to observe" detail={group.absent} />
            ) : (
              group.rows.map((row) => (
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
              ))
            )}
          </section>
        ))}
      </Section>

      {hasAudioCapability && <PlaybackSection node={node} nowMs={nowMs} />}

      {hasAudioCapability && <NodeAudioTest key={`test-${node.nodeId}`} node={node} nowMs={nowMs} gate={audioGate} read={audioTest.state} reload={audioTest.reload} />}

      {sendsTimecode && (
        <NodeLtcTest key={`ltc-${node.nodeId}`} node={node} nowMs={nowMs} gate={audioGate} settingsAllowed={gate.allowed} read={ltcTest.state} reload={ltcTest.reload} />
      )}

      {hasAudioCapability && <SyncStatusSection node={node} />}

      <DriftRecordingSection nodeId={node.nodeId} hasAudioCapability={hasAudioCapability} gate={audioGate} />

      <Section
        id="nd-caps"
        title="Capabilities"
        aside={<span className="sm-small sm-muted">What the node says it can do · not what we assume</span>}
      >
        {node.capabilities.length === 0 ? (
          <RuledStrip absence="empty" label="None" fact="This node advertises no capability." />
        ) : (
          <TableWrap label="Capabilities, scrollable">
            <Table minWidth={520}>
              <thead>
                <tr>
                  <th scope="col">Capability</th>
                  <th scope="col">Ver</th>
                  <th scope="col">Advertised</th>
                </tr>
              </thead>
              <tbody>
                {node.capabilities.map((capability) => (
                  <tr key={capability.id}>
                    <td className="sm-data">{capability.id}</td>
                    <td className="sm-data sm-small sm-muted">v{capability.version}</td>
                    <td className="sm-small sm-muted">{advertisedText(capability)}</td>
                  </tr>
                ))}
              </tbody>
            </Table>
          </TableWrap>
        )}
        {(!hasAudioCapability || countNotNamesCapability !== undefined) && (
          <p className="sm-section__footnote">
            {!hasAudioCapability && (
              <>
                This node has no audio output.{' '}
              </>
            )}
            {countNotNamesCapability !== undefined && (
              <>
                <span className="sm-data">{countNotNamesCapability.id}</span> reports a count but no names. Type the output name.
              </>
            )}
          </p>
        )}
        {missingRoutes.map((name) => (
          <p key={name} className="sm-section__footnote">
            Route {name}: the device is not connected. Reconnect it or pick another route in Node routing.
          </p>
        ))}
        <CueCatalogControls nodeId={node.nodeId} gate={gate} />
      </Section>

      <Section
        id="nd-surf"
        title="Surfaces on this node"
        aside={
          <Button
            variant="primary"
            onClick={() => openEditor('new')}
            disabled={!gate.allowed}
            title={gate.allowed ? undefined : gate.reason}
          >
            Add surface
          </Button>
        }
        detail="Surfaces assigned to this node, grouped by show."
      >
        {surfacesState.kind === 'loading' ? (
          <RuledStrip absence="loading" label="Reading" fact="Loading assigned surfaces." />
        ) : surfacesState.kind === 'failed' && surfacesState.surfaces.length === 0 ? (
          <RuledStrip
            absence="failed"
            label="Read failed"
            fact={surfacesState.reason}
            detail={
              <button type="button" className="sm-linkbutton" onClick={reloadSurfaces}>
                Try again
              </button>
            }
          />
        ) : (
          <>
            {surfacesState.kind === 'failed' && (
              <RuledStrip absence="stale" label="Stale" fact={surfacesState.reason} detail="Showing the surfaces last read." />
            )}
            {surfaces.length === 0 ? (
              <RuledStrip absence="empty" label="None" fact="No surface is assigned to this node." />
            ) : (
              <TableWrap label="Surfaces on this node, scrollable">
                <Table minWidth={540}>
                  <thead>
                    <tr>
                      <th scope="col">Surface</th>
                      <th scope="col">Show</th>
                      <th scope="col">Rendering</th>
                    </tr>
                  </thead>
                  <tbody>
                    {surfaces.map((surface) => {
                      const status = surfaceRenderStatus(model.nodes, surface.payload.node, surface.id, nowIso)
                      const display = surfaceDisplay(surface)
                      const end = surface.payload.channelRange.startChannel + surface.payload.channelRange.channelCount - 1
                      return (
                        <SelectableRow key={surface.id} selected={editing === surface.id} onActivate={() => openEditor(surface.id)} ariaLabel={`Edit ${surface.payload.name}`}>
                          <td>
                            <strong>{surface.payload.name}</strong>
                            <br />
                            <span className="sm-data sm-small sm-faint">
                              {surface.payload.geometry.width}×{surface.payload.geometry.height} {surface.payload.geometry.pixelFormat} ·{' '}
                              {display !== '' ? display : surface.payload.output.transport.toUpperCase()} · ch{' '}
                              {surface.payload.channelRange.startChannel.toLocaleString()}–{end.toLocaleString()}
                            </span>
                          </td>
                          <td className="sm-small sm-muted">
                            <Link to={`/shows/${encodeURIComponent(surface.payload.show)}/presentation?surface=${encodeURIComponent(surface.id)}`}>{surface.payload.show}</Link>
                          </td>
                          <td className="sm-table__wrap sm-node-surface-cell">
                            <StatusPair tone={status.tone} label={status.label} />
                            {status.tone === 'bad' && status.detail !== null && <p className="sm-small">{status.detail}</p>}
                            {status.needsRedeploy && (status.unclaimed || surface.payload.show === activeShowId(model)) && <MissingAssignmentRepair nodeId={node.nodeId} gate={gate} />}
                            <p className="sm-small sm-muted">Maintenance controls</p>
                            <RenderSurfaceControls nodeId={node.nodeId} surface={surface} showAssets={showAssets} gate={renderGate} />
                          </td>
                        </SelectableRow>
                      )
                    })}
                  </tbody>
                </Table>
              </TableWrap>
            )}
          </>
        )}
        {editing !== null && (
          <NodeSurfaceEditor
            key={editorKey}
            nodeId={node.nodeId}
            surface={editingSurface}
            onChanged={reloadSurfaces}
            onSaved={setEditing}
            onClose={() => setEditing(null)}
          />
        )}
      </Section>

      <Section id="nd-assets" title="Assets held locally">
        <p className="sm-small sm-muted">
          Missing, uncovered and unexpected assets only.
        </p>

        {manifestState.kind === 'loading' && (
          <RuledStrip absence="loading" label="Reading" fact="Loading the asset manifest." />
        )}
        {manifestState.kind === 'failed' && manifestState.manifest === null && (
          <RuledStrip
            absence="failed"
            label="Read failed"
            fact={manifestState.reason}
            detail={
              <>
The asset list has not been received.{' '}
                <button type="button" className="sm-linkbutton" onClick={reloadManifest}>
                  Try again
                </button>
              </>
            }
          />
        )}
        {manifestData !== null && (
          <>
            {manifestState.kind === 'failed' && (
              <RuledStrip
                absence="stale"
                label="Stale"
                fact={manifestState.reason}
                detail={`Showing the asset list last read at ${
                  manifestState.receivedAt === null ? 'an unrecorded time' : (formatClock(new Date(manifestState.receivedAt).toISOString()) ?? 'an unrecorded time')
                }.`}
              />
            )}
            <p className="sm-small sm-muted">
              <StatusPair tone={MANIFEST_TONE[manifestData.state]} label={MANIFEST_LABEL[manifestData.state]} />
              {manifestData.reason !== null && ` · ${manifestData.reason}`}
            </p>
            {manifestData.observedAt === null ? (
              <RuledStrip absence="unobserved" label="Never observed" fact="This node's asset manifest has never been read." />
            ) : (
              <p className="sm-small sm-muted">Observed {formatClock(manifestData.observedAt) ?? 'at an unrecorded time'}.</p>
            )}

            <h3 className="sm-subsection__title">Missing</h3>
            {manifestData.missing.length === 0 ? (
              <ManifestEmptyRow manifest={manifestData} fact="No required assets are missing." />
            ) : (
              <TableWrap label="Missing assets, scrollable">
                <Table minWidth={540}>
                  <thead>
                    <tr>
                      <th scope="col">Sequence</th>
                      <th scope="col">Filename</th>
                      <th scope="col">Hash</th>
                      <th scope="col">Size</th>
                      <th scope="col">State</th>
                    </tr>
                  </thead>
                  <tbody>
                    {manifestData.missing.map((asset) => (
                      <tr key={asset.assetId}>
                        <td className="sm-data">{asset.sequence}</td>
                        <td>{asset.filename}</td>
                        <td className="sm-data sm-small sm-muted">{hashLabel(asset.contentHash)}</td>
                        <td className="sm-data sm-small sm-muted" title={`${asset.sizeBytes} bytes`}>{formatBytes(asset.sizeBytes)}</td>
                        <td>
                          <StatusPair tone="bad" label="Not held" />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </Table>
              </TableWrap>
            )}

            <h3 className="sm-subsection__title">Gaps</h3>
            {manifestData.gaps.length === 0 ? (
              <ManifestEmptyRow manifest={manifestData} fact="No asset coverage gaps for this node." />
            ) : (
              <TableWrap label="Uncovered sequences, scrollable">
                <Table minWidth={520}>
                  <thead>
                    <tr>
                      <th scope="col">Sequence</th>
                      <th scope="col">Uncovered surfaces</th>
                    </tr>
                  </thead>
                  <tbody>
                    {manifestData.gaps.map((gap) => (
                      <tr key={gap.sequence}>
                        <td className="sm-data">{gap.sequence}</td>
                        <td className="sm-small sm-muted">{gap.surfaces.join(', ')}</td>
                      </tr>
                    ))}
                  </tbody>
                </Table>
              </TableWrap>
            )}

            <h3 className="sm-subsection__title">Extra</h3>
            {manifestData.extra.length === 0 ? (
              <ManifestEmptyRow manifest={manifestData} fact="No extra assets." />
            ) : (
              <TableWrap label="Extra assets, scrollable">
                <Table minWidth={540}>
                  <thead>
                    <tr>
                      <th scope="col">Filename</th>
                      <th scope="col">Hash</th>
                      <th scope="col">Size</th>
                      <th scope="col">Note</th>
                    </tr>
                  </thead>
                  <tbody>
                    {manifestData.extra.map((asset) => (
                      <tr key={asset.contentHash}>
                        <td>{asset.filename}</td>
                        <td className="sm-data sm-small sm-muted">{hashLabel(asset.contentHash)}</td>
                        <td className="sm-data sm-small sm-muted" title={`${asset.sizeBytes} bytes`}>{formatBytes(asset.sizeBytes)}</td>
                        <td className="sm-small sm-muted">Never an error and never a basis for deletion.</td>
                      </tr>
                    ))}
                  </tbody>
                </Table>
              </TableWrap>
            )}

            {node.controlPlane.state === 'offline' && (
              <p className="sm-section__footnote">Sync cannot run while the node is offline.</p>
            )}
            {resyncError !== null && <RuledStrip absence="failed" label="Refused" fact={resyncError} />}
            <ResyncRequestStatusNote request={manifestData.resyncRequest} />
            <ButtonRow>
              <Button
                disabled={!assetWriteGate.allowed || resyncing || node.controlPlane.state === 'offline'}
                title={
                  node.controlPlane.state === 'offline'
                    ? 'Sync cannot run while the node is offline.'
                    : assetWriteGate.allowed
                      ? undefined
                      : assetWriteGate.reason
                }
                onClick={resync}
              >
                {resyncing ? 'Re-syncing…' : 'Re-sync all'}
              </Button>
            </ButtonRow>
          </>
        )}
      </Section>

      <Section id="nd-danger" title="Delete this node">
        <NodeDeletePanel
          key={node.nodeId}
          nodeId={node.nodeId}
          actionLabel="Delete node"
          intro="Deletes this node. The list shows everything that changes. Files on its disk stay."
          emptyFact="Nothing else names this node."
          gate={gate}
          load={previewNodeDelete}
          remove={deleteNodeDeclaration}
          onDeleted={() => navigate('/monitor/fleet')}
        />
      </Section>
    </div>
  )
}
