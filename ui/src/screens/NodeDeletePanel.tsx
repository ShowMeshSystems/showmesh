import { useRef, useState } from 'react'
import type { NodeDeleteObject, NodeDeletePreview } from '../api'
import { describeApiError, type ScopeGateResult } from '../domain/session'
import { Button, ButtonRow, DeletePanel, Notice, RuledStrip, Table, TableWrap } from '../kit'

type PreviewState =
  | { kind: 'idle' }
  | { kind: 'loading' }
  | { kind: 'failed'; reason: string }
  | { kind: 'loaded'; preview: NodeDeletePreview }

const KIND_WORD: Record<string, string> = {
  node: 'Node',
  'audio.node': 'Audio settings',
  'node.clock': 'Clock settings',
  'show.surface': 'Surface',
  show: 'Show',
  'show.cue': 'Cue',
  'show.action': 'Action',
  'media.playlist': 'Media playlist',
  'night.session': 'Night session',
  'show.weatherdelay': 'Weather delay',
  'node-enrollment': 'Enrollment code',
}

const OUTCOME_WORD: Record<NodeDeleteObject['outcome'], string> = { deleted: 'Deleted', changed: 'Changed', kept: 'Kept' }

/** The node's own records, which do not count as something else naming it. */
const OWN_KINDS = new Set(['node', 'audio.node', 'node.clock'])

function groupByShow(preview: NodeDeletePreview): { show: string; title: string; objects: NodeDeleteObject[] }[] {
  const names = new Map<string, string>()
  for (const s of preview.showsWithoutAudioNode) names.set(s.id, s.name)
  for (const o of preview.objects) if (o.kind === 'show') names.set(o.id, o.name)
  const groups = new Map<string, NodeDeleteObject[]>()
  for (const object of preview.objects) {
    const group = groups.get(object.show)
    if (group === undefined) groups.set(object.show, [object])
    else group.push(object)
  }
  return [...groups]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([show, objects]) => ({ show, title: show === '' ? 'Not in a show' : `Show ${names.get(show) ?? show}`, objects }))
}

function itemLabel(object: NodeDeleteObject): string {
  const kind = KIND_WORD[object.kind] ?? object.kind
  return kind === object.name ? kind : `${kind}: ${object.name}`
}

function PreviewList({ preview, emptyFact, refusal }: { preview: NodeDeletePreview; emptyFact: string; refusal: string | null }) {
  const nothingElse = preview.objects.every((o) => o.id === preview.nodeId && OWN_KINDS.has(o.kind))
  return (
    <div className="sm-stack-3">
      <p className="sm-small">{preview.summary}</p>
      {preview.blockedReason !== '' && preview.blockedReason !== refusal && <Notice tone="warn" live="status" headline={preview.blockedReason} />}
      {preview.showsWithoutAudioNode.map((show) => (
        <Notice key={show.id} tone="warn" live="status" headline={`Show ${show.name}`} explanation={show.summary} />
      ))}
      {nothingElse && <RuledStrip absence="empty" label="None" fact={emptyFact} />}
      {groupByShow(preview).map((group) => (
        <div key={group.show} className="sm-stack-3">
          <h4 className="sm-subsection__title">
            {group.title} ({group.objects.length})
          </h4>
          <TableWrap label={`What deleting changes: ${group.title}`}>
            <Table minWidth={420}>
              <thead>
                <tr>
                  <th>Item</th>
                  <th>Result</th>
                  <th>What changes</th>
                </tr>
              </thead>
              <tbody>
                {group.objects.map((object) => (
                  <tr key={`${object.kind}/${object.id}`}>
                    <td>{itemLabel(object)}</td>
                    <td>{OUTCOME_WORD[object.outcome] ?? object.outcome}</td>
                    <td>
                      {[...object.loses, ...object.after].map((line, i) => (
                        <p key={i} className="sm-small">
                          {line}
                        </p>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </Table>
          </TableWrap>
        </div>
      ))}
    </div>
  )
}

/**
 * A type-to-confirm node delete that shows the coordinator's list of what it
 * changes. The list is read when the operator starts typing, and the delete
 * stays disabled until it has been read.
 */
export function NodeDeletePanel({
  nodeId,
  title,
  actionLabel,
  intro,
  emptyFact,
  gate,
  load,
  remove,
  onDeleted,
}: {
  nodeId: string
  title?: string
  actionLabel: string
  intro: string
  emptyFact: string
  gate: ScopeGateResult
  load: (nodeId: string) => Promise<NodeDeletePreview>
  remove: (nodeId: string, previewFingerprint: string) => Promise<void>
  onDeleted: () => void
}) {
  const [state, setState] = useState<PreviewState>({ kind: 'idle' })
  const [deleting, setDeleting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const latest = useRef(0)
  // A refusal empties the typed id, so the new list is read before it is confirmed.
  const [refusals, setRefusals] = useState(0)

  const read = () => {
    const request = ++latest.current
    setState({ kind: 'loading' })
    load(nodeId)
      .then((preview) => {
        if (request === latest.current) setState({ kind: 'loaded', preview })
      })
      .catch((err: unknown) => {
        if (request === latest.current) setState({ kind: 'failed', reason: describeApiError(err) })
      })
  }

  const confirm = () => {
    if (state.kind !== 'loaded') return
    setDeleting(true)
    setError(null)
    remove(nodeId, state.preview.fingerprint)
      .then(onDeleted)
      .catch((err: unknown) => {
        setError(describeApiError(err))
        setRefusals((n) => n + 1)
        read()
      })
      .finally(() => setDeleting(false))
  }

  return (
    <DeletePanel
      key={refusals}
      title={title}
      confirmNoun="the node's own id"
      confirmValue={nodeId}
      actionLabel={actionLabel}
      deleting={deleting}
      error={error}
      allowed={gate.allowed && state.kind === 'loaded'}
      disallowedReason={!gate.allowed ? gate.reason : state.kind === 'failed' ? state.reason : 'Reading what deleting changes.'}
      onTyping={() => {
        if (gate.allowed && state.kind === 'idle') read()
      }}
      onDelete={confirm}
    >
      <p className="sm-small sm-muted">{intro}</p>
      {!gate.allowed ? (
        <RuledStrip absence="failed" label="Not allowed" fact={gate.reason} />
      ) : state.kind === 'idle' ? (
        <p className="sm-small sm-muted">Start typing the id to see what deleting changes.</p>
      ) : state.kind === 'loading' ? (
        <RuledStrip absence="loading" label="Reading" fact="Reading what deleting changes." />
      ) : state.kind === 'failed' ? (
        <>
          <RuledStrip absence="failed" label="Read failed" fact={state.reason} />
          <ButtonRow>
            <Button onClick={read}>Retry</Button>
          </ButtonRow>
        </>
      ) : (
        <PreviewList preview={state.preview} emptyFact={emptyFact} refusal={error} />
      )}
    </DeletePanel>
  )
}
