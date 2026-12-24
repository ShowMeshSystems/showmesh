import { useEffect, useState } from 'react'
import { listConfigObjects, type AudioNodeSummary, type ShowCueConfigResponse, type ShowSurfaceConfigResponse } from '../api'
import { useModelContext } from '../app/ModelContext'
import { Button, ConfirmDialog, StatusPair } from '../kit'
import { describeApiError, evaluateScope } from '../domain/session'
import { useShowAudioNodes } from './audioNodesField'
import { useShowCatalogDeploy, type NodeDeployRow } from './cueCatalogDeploy'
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
  return { deploy, gate, reason }
}

type CatalogDeployControl = ReturnType<typeof useCatalogDeployControl>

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

const DEPLOY_TONE = { confirmed: 'good', unconfirmed: 'warn', pending: 'pending', conflict: 'bad', refused: 'bad', failed: 'bad', skipped: 'warn' } as const
const DEPLOY_LABEL: Record<NodeDeployRow['status'], string> = { confirmed: 'Confirmed', unconfirmed: 'Unconfirmed', pending: 'Still resolving', conflict: 'Refused', refused: 'Refused', failed: 'Failed', skipped: 'Not deployed' }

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
