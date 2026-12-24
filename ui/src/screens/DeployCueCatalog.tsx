import { useEffect, useState } from 'react'
import { listConfigObjects, type AudioNodeSummary, type ShowCueConfigResponse, type ShowSurfaceConfigResponse } from '../api'
import { useModelContext } from '../app/ModelContext'
import { Button, ButtonRow, ConfirmDialog, StatusPair } from '../kit'
import { describeApiError, evaluateScope } from '../domain/session'
import { useShowAudioNodes } from './audioNodesField'
import { useShowCatalogDeploy, type NodeDeployRow } from './cueCatalogDeploy'
import { fetchShowCues, fetchShowSurfaces } from './showsData'
import { activeShowId, installationDefaultAudioNode, showDeclaredNodes } from './showsModel'

export type AudioNodesState = { kind: 'loading' } | { kind: 'loaded'; nodes: AudioNodeSummary[] } | { kind: 'failed'; reason: string }

export function useAudioNodes(): AudioNodesState {
  const [state, setState] = useState<AudioNodesState>({ kind: 'loading' })
  useEffect(() => {
    let cancelled = false
    setState({ kind: 'loading' })
    listConfigObjects('audio.node')
      .then((response) => {
        if (!cancelled) setState({ kind: 'loaded', nodes: response.objects })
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

/** The show's cues and surfaces, which together with its audio nodes name the nodes to deploy to. */
export type DeployContents =
  | { kind: 'loading' }
  | { kind: 'loaded'; cues: readonly ShowCueConfigResponse[]; surfaces: readonly ShowSurfaceConfigResponse[] }
  | { kind: 'failed'; reason: string }

/** The deploy for one show: its node list, and why the button is disabled when it is. */
export function useCatalogDeployControl(showId: string, contents: DeployContents) {
  const model = useModelContext()
  const showAudioNodes = useShowAudioNodes(showId)
  const installationAudioNodes = useAudioNodes()
  const nodeIds =
    contents.kind === 'loaded' && showAudioNodes.kind === 'loaded' && installationAudioNodes.kind === 'loaded'
      ? showDeclaredNodes({
          surfaces: contents.surfaces,
          showAudioNodes: showAudioNodes.audioNodes,
          cues: contents.cues,
          defaultNodeId: installationDefaultAudioNode(installationAudioNodes.nodes),
        })
      : []
  const active = activeShowId(model)
  const deploy = useShowCatalogDeploy(showId, active, nodeIds)
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'cuecatalog:deploy')
  const reason = !gate.allowed
    ? gate.reason
    : active !== showId
      ? 'This show is not the active show. Activate it to deploy its cue catalog.'
      : showAudioNodes.kind === 'failed'
        ? showAudioNodes.reason
        : installationAudioNodes.kind === 'failed'
          ? installationAudioNodes.reason
          : contents.kind === 'failed'
            ? contents.reason
            : contents.kind === 'loading' || showAudioNodes.kind === 'loading' || installationAudioNodes.kind === 'loading'
              ? "Reading this show's nodes."
              : nodeIds.length === 0
                ? 'This show declares no nodes. Add a surface or audio node first.'
                : undefined
  return { showId, deploy, gate, reason }
}

/** Reads the cues and surfaces of one show only. */
function useDeployContents(showId: string): DeployContents {
  const [read, setRead] = useState<{ showId: string; contents: DeployContents } | null>(null)

  useEffect(() => {
    if (showId === '') return
    let cancelled = false
    setRead(null)
    Promise.all([
      listConfigObjects('show.cue', showId).then((response) => fetchShowCues(response.objects)),
      listConfigObjects('show.surface', showId).then((response) => fetchShowSurfaces(response.objects)),
    ])
      .then(([cues, surfaces]) => {
        if (!cancelled) setRead({ showId, contents: { kind: 'loaded', cues, surfaces } })
      })
      .catch((err: unknown) => {
        if (!cancelled) setRead({ showId, contents: { kind: 'failed', reason: describeApiError(err) } })
      })
    return () => {
      cancelled = true
    }
  }, [showId])

  return read !== null && read.showId === showId ? read.contents : { kind: 'loading' }
}

/** Why there is no active show to deploy, or undefined when there is one. */
function noActiveShowReason(model: ReturnType<typeof useModelContext>): string | undefined {
  if (activeShowId(model) !== null) return undefined
  if (model.currentRuns !== null) return 'No show is active. Activate a show to deploy its cue catalog.'
  return model.currentRunsFetchFailed ? 'The active show could not be read. Reload the page to try again.' : 'Reading the active show.'
}

/** The deploy for whichever show is active, for screens not tied to one show. */
export function useActiveShowDeploy() {
  const model = useModelContext()
  const active = activeShowId(model)
  const contents = useDeployContents(active ?? '')
  const control = useCatalogDeployControl(active ?? '', contents)
  // Permission first, then whether any show is active, then what the show itself is missing.
  const reason = control.gate.allowed ? (noActiveShowReason(model) ?? control.reason) : control.reason
  return { ...control, showId: active, reason }
}

type CatalogDeployControl = Omit<ReturnType<typeof useCatalogDeployControl>, 'showId'> & { showId: string | null }

/** Names the show the button deploys, and says why it is disabled. */
export function DeployNote({ control }: { control: CatalogDeployControl }) {
  return (
    <>
      {control.showId !== null && <p className="sm-small sm-muted">Deploys the cue catalog of {control.showId} to its nodes.</p>}
      {control.reason !== undefined && <p className="sm-small sm-muted">{control.reason}</p>}
    </>
  )
}

/** The whole control as one block: button, target, reason and outcome. */
export function ActiveShowDeploy() {
  const control = useActiveShowDeploy()
  return (
    <div className="sm-stack-3">
      <ButtonRow>
        <DeployCatalogButton control={control} />
      </ButtonRow>
      <DeployNote control={control} />
      <DeployOutcome control={control} />
    </div>
  )
}

export function DeployCatalogButton({ control }: { control: CatalogDeployControl }) {
  const { deploy, gate, reason } = control
  return (
    <>
      <Button disabled={reason !== undefined || deploy.deploying} title={reason} onClick={() => void deploy.deploy()}>
        {deploy.deploying ? 'Deploying…' : 'Deploy cue catalog'}
      </Button>
      {deploy.conflicts.length > 0 && (
        <Button variant="danger" disabled={!gate.allowed || deploy.deploying} title={gate.allowed ? undefined : gate.reason} onClick={deploy.deployAnyway}>
          Deploy anyway
        </Button>
      )}
    </>
  )
}

const DEPLOY_TONE = { confirmed: 'good', unconfirmed: 'warn', pending: 'pending', conflict: 'bad', refused: 'bad', failed: 'bad', skipped: 'warn', 'other-show': 'warn' } as const
const DEPLOY_LABEL: Record<NodeDeployRow['status'], string> = { confirmed: 'Confirmed', unconfirmed: 'Unconfirmed', pending: 'Still resolving', conflict: 'Refused', refused: 'Refused', failed: 'Failed', skipped: 'Not deployed', 'other-show': 'Sent another show' }

export function DeployOutcome({ control }: { control: CatalogDeployControl }) {
  const { deploy } = control
  return (
    <>
      {deploy.rows.length > 0 && (
        <div className="sm-outcome" role="status" aria-label="Cue catalog deploy outcome">
          {deploy.rows.map((row) => (
            <div key={row.nodeId} className="sm-stack-2">
              <StatusPair tone={DEPLOY_TONE[row.status]} label={`${row.nodeId} · ${DEPLOY_LABEL[row.status]}`} />
              <p className="sm-outcome__detail">{row.reason}</p>
              {row.overridden.length > 0 && <p className="sm-outcome__detail">Deployed with operator override: {row.overridden.join('; ')}</p>}
            </div>
          ))}
        </div>
      )}
      <ConfirmDialog
        open={deploy.confirmingOverride}
        title="Deploy anyway?"
        detail={
          <>
            <p className="sm-body">{deploy.conflicts.map((r) => `${r.nodeId}: ${r.reason}`).join(' ')}</p>
            <p className="sm-small sm-muted">Deploying records your acceptance of these conflicts.</p>
          </>
        }
        confirmLabel="Deploy anyway"
        onConfirm={deploy.confirmDeployAnyway}
        onCancel={() => deploy.setConfirmingOverride(false)}
      />
    </>
  )
}
