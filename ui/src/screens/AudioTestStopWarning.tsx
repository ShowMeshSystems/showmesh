import { useState } from 'react'
import { Link } from 'react-router-dom'
import { silenceAudioNode, stopNodeAudioTest, stopNodeLtcTest, type Node } from '../api'
import type { ScopeGateResult } from '../domain/session'
import { formatDateClock } from '../domain/time'
import { AttentionRow, Button, ButtonRow, ButtonRule } from '../kit'
import { recordAudioTestCommand } from './audioTestCommandTime'
import { errorNote, MAY_BE_RUNNING, outcomeNote, type CommandNote } from './audioTestOutcome'
import { SILENT_TEST_DETAIL, type UnconfirmedStop } from './nodeAudioTestModel'

const KINDS = {
  audio: { state: 'Check audio', what: 'an audio test', stop: stopNodeAudioTest, mayBe: undefined, since: 'First sent' },
  timecode: { state: 'Check timecode', what: 'a timecode test', stop: stopNodeLtcTest, mayBe: MAY_BE_RUNNING, since: 'Reported' },
}

/** The standing row for a node whose test may still be running, with the two ways to quiet it. */
export function AudioTestStopWarning({
  node,
  stop = null,
  gate,
  link,
  onSettled,
  test = 'audio',
}: {
  node: Node
  stop?: UnconfirmedStop | null
  gate: ScopeGateResult
  link: boolean
  onSettled?: () => void
  test?: keyof typeof KINDS
}) {
  const [busy, setBusy] = useState<{ stop: boolean; silence: boolean }>({ stop: false, silence: false })
  const [message, setMessage] = useState<CommandNote | string | null>(null)
  const name = `Node ${node.label ?? node.nodeId}`
  const kind = KINDS[test]

  const run = (which: 'stop' | 'silence', command: () => Promise<{ outcome: string; reason: string }>) => {
    setBusy((prev) => ({ ...prev, [which]: true }))
    setMessage(null)
    // A timecode stop says nothing about the audio test's own reading.
    const record = () => {
      if (test === 'audio' || which === 'silence') recordAudioTestCommand(node.nodeId)
    }
    record()
    command()
      .then((result) => setMessage(outcomeNote(result, kind.mayBe) ?? (which === 'stop' ? 'The node says the test is stopped.' : 'The node says its audio is silenced.')))
      .catch((err: unknown) => setMessage(errorNote(err, kind.mayBe)))
      .finally(() => {
        record()
        setBusy((prev) => ({ ...prev, [which]: false }))
        onSettled?.()
      })
  }

  return (
    <AttentionRow
      tone="warn"
      state={kind.state}
      fact={
        <>
          {link ? <Link to={`/monitor/fleet/node/${node.nodeId}`}>{name}</Link> : name} may still be playing {kind.what}
        </>
      }
      detail={
        stop === null
          ? `${SILENT_TEST_DETAIL} Stop the test, or silence the node to stop all of its audio.`
          : `${stop.reason}${stop.since === null ? '' : ` ${kind.since} ${formatDateClock(stop.since)}.`}`
      }
      actions={
        <>
          <ButtonRow>
            <Button disabled={!gate.allowed || busy.stop} title={gate.allowed ? undefined : gate.reason} onClick={() => run('stop', () => kind.stop(node.nodeId))}>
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
