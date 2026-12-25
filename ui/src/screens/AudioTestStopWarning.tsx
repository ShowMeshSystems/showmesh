import { useState } from 'react'
import { Link } from 'react-router-dom'
import { silenceAudioNode, stopNodeAudioTest, type Node } from '../api'
import { describeApiError, type ScopeGateResult } from '../domain/session'
import { AttentionRow, Button, ButtonRow } from '../kit'

/** The standing row for a node that did not confirm its audio test stopped, with the two ways to quiet it. */
export function AudioTestStopWarning({ node, gate, link }: { node: Node; gate: ScopeGateResult; link: boolean }) {
  const [busy, setBusy] = useState<{ stop: boolean; silence: boolean }>({ stop: false, silence: false })
  const [message, setMessage] = useState<string | null>(null)
  const name = `Node ${node.label ?? node.nodeId}`

  const run = (which: 'stop' | 'silence', command: () => Promise<{ outcome: string; reason: string }>) => {
    setBusy((prev) => ({ ...prev, [which]: true }))
    setMessage(null)
    command()
      .then((result) => setMessage(result.reason !== '' ? result.reason : `The node answered: ${result.outcome}.`))
      .catch((err: unknown) => setMessage(describeApiError(err)))
      .finally(() => setBusy((prev) => ({ ...prev, [which]: false })))
  }

  return (
    <AttentionRow
      tone="warn"
      state="Check audio"
      fact={
        <>
          {link ? <Link to={`/monitor/fleet/node/${node.nodeId}`}>{name}</Link> : name} may still be playing an audio test
        </>
      }
      detail="It did not confirm that the test stopped. Stop the test, or silence the node to stop all of its audio."
      actions={
        <>
          <ButtonRow>
            <Button disabled={!gate.allowed || busy.stop} title={gate.allowed ? undefined : gate.reason} onClick={() => run('stop', () => stopNodeAudioTest(node.nodeId))}>
              {busy.stop ? 'Stopping…' : 'Stop'}
            </Button>
            <Button variant="danger" disabled={!gate.allowed || busy.silence} title={gate.allowed ? undefined : gate.reason} onClick={() => run('silence', () => silenceAudioNode(node.nodeId))}>
              {busy.silence ? 'Silencing…' : 'Silence'}
            </Button>
          </ButtonRow>
          {!gate.allowed && <p className="sm-small sm-muted">{gate.reason}</p>}
          {message !== null && (
            <p className="sm-small" role="status">
              {message}
            </p>
          )}
        </>
      }
    />
  )
}
