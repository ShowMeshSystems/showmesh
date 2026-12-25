import { useState } from 'react'
import { Link } from 'react-router-dom'
import { silenceAudioNode, stopNodeAudioTest, type Node } from '../api'
import type { ScopeGateResult } from '../domain/session'
import { formatDateClock } from '../domain/time'
import { AttentionRow, Button, ButtonRow, ButtonRule } from '../kit'
import { recordAudioTestCommand } from './audioTestCommandTime'
import { errorNote, outcomeNote, type CommandNote } from './audioTestOutcome'
import { SILENT_TEST_DETAIL, type UnconfirmedStop } from './nodeAudioTestModel'

/** The standing row for a node whose audio test may still be playing, with the two ways to quiet it. */
export function AudioTestStopWarning({
  node,
  stop = null,
  gate,
  link,
  onSettled,
}: {
  node: Node
  stop?: UnconfirmedStop | null
  gate: ScopeGateResult
  link: boolean
  onSettled?: () => void
}) {
  const [busy, setBusy] = useState<{ stop: boolean; silence: boolean }>({ stop: false, silence: false })
  const [message, setMessage] = useState<CommandNote | string | null>(null)
  const name = `Node ${node.label ?? node.nodeId}`

  const run = (which: 'stop' | 'silence', command: () => Promise<{ outcome: string; reason: string }>) => {
    setBusy((prev) => ({ ...prev, [which]: true }))
    setMessage(null)
    recordAudioTestCommand(node.nodeId)
    command()
      .then((result) => setMessage(outcomeNote(result) ?? (which === 'stop' ? 'The node says the test is stopped.' : 'The node says its audio is silenced.')))
      .catch((err: unknown) => setMessage(errorNote(err)))
      .finally(() => {
        recordAudioTestCommand(node.nodeId)
        setBusy((prev) => ({ ...prev, [which]: false }))
        onSettled?.()
      })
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
      detail={
        stop === null
          ? `${SILENT_TEST_DETAIL} Stop the test, or silence the node to stop all of its audio.`
          : `${stop.reason}${stop.since === null ? '' : ` First sent ${formatDateClock(stop.since)}.`}`
      }
      actions={
        <>
          <ButtonRow>
            <Button disabled={!gate.allowed || busy.stop} title={gate.allowed ? undefined : gate.reason} onClick={() => run('stop', () => stopNodeAudioTest(node.nodeId))}>
              {busy.stop ? 'Stopping…' : 'Stop'}
            </Button>
            <ButtonRule />
            <Button variant="danger" disabled={!gate.allowed || busy.silence} title={gate.allowed ? undefined : gate.reason} onClick={() => run('silence', () => silenceAudioNode(node.nodeId))}>
              {busy.silence ? 'Silencing…' : 'Silence'}
            </Button>
          </ButtonRow>
          {!gate.allowed && <p className="sm-small sm-muted">{gate.reason}</p>}
          {message !== null && (
            <p className="sm-small" role="status">
              {typeof message === 'string' ? message : `${message.label}: ${message.fact}`}
            </p>
          )}
        </>
      }
    />
  )
}
