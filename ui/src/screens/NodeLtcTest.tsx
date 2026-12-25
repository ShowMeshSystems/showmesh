import { useEffect, useState } from 'react'
import { getAudioSettingsConfig, startNodeLtcTest, stopNodeLtcTest, type Node, type NodeLtcTestCommandResult, type NodeLtcTestResponse } from '../api'
import { LTC_FRAME_RATES, type LtcFrameRate } from '../domain/ltc'
import type { ScopeGateResult } from '../domain/session'
import { formatDuration } from '../domain/time'
import { Button, ButtonRow, DefinitionStrip, Field, Freshness, Input, RuledStrip, Select } from '../kit'
import { errorNote, MAY_BE_RUNNING, outcomeNote, type CommandNote } from './audioTestOutcome'
import { ltcReading, predatesLtcCommand, recordLtcCommand, recordLtcStart, startTimeProblem, type LtcReading } from './nodeLtcTestModel'
import { TestSection } from './TestSection'
import type { TestRead } from './useNodeAudioTest'

type Saved = { startTime: string; frameRate: LtcFrameRate }

/** The saved audio settings, or null when this sign-in cannot read them or the read failed. */
function useSavedTimecode(allowed: boolean): Saved | null {
  const [saved, setSaved] = useState<Saved | null>(null)
  useEffect(() => {
    if (!allowed) return
    let cancelled = false
    getAudioSettingsConfig().then(
      (r) => {
        if (!cancelled) setSaved({ startTime: r.payload.ltcDefaultStartOffset, frameRate: r.payload.ltcFrameRate })
      },
      () => {},
    )
    return () => {
      cancelled = true
    }
  }, [allowed])
  return saved
}

/** What the node reports about its timecode, never what was pressed here. */
function Reading({ reading, nowMs, outdated, ended }: { reading: LtcReading; nowMs: number; outdated: boolean; ended: boolean }) {
  if (reading.old) {
    return <RuledStrip absence="stale" label="Stale" fact={`Last reported ${reading.word}. ${MAY_BE_RUNNING}`} />
  }
  if (reading.word === null || reading.at === null) {
    return <RuledStrip absence="unobserved" label="Not known" fact={`This node has not reported its timecode. ${MAY_BE_RUNNING}`} />
  }
  if (outdated) {
    return <RuledStrip absence="unobserved" label="Not known yet" fact={`The node has not reported since the last command. ${MAY_BE_RUNNING}`} />
  }
  const age = `${formatDuration(Math.max(0, nowMs - reading.at))} old`
  const running = reading.word === 'running'
  return (
    <>
      {reading.showHolds && <RuledStrip absence="unavailable" label="Show timecode" fact="A show session is sending timecode. Stop here does not stop it." />}
      {ended && <RuledStrip absence="empty" label="Ended" fact="The timecode test has ended." />}
      {!reading.showHolds && reading.testRunning === null && (
        <RuledStrip absence="unobserved" label="Not known" fact="Whether a timecode test is running is not known. Stop ends one if it is." />
      )}
      {!reading.showHolds && reading.testRunning === false && running && (
        <RuledStrip absence="unobserved" label="Source not known" fact="This node is sending timecode and the source is not known. Press Stop to end a test." />
      )}
      <DefinitionStrip
        items={[
          {
            term: 'State',
            value: (
              <span className="sm-data">
                {reading.testRunning === true ? `test ${reading.word}` : reading.word} <Freshness text={age} />
              </span>
            ),
          },
          ...(running
            ? [
                { term: 'Time', value: <span className="sm-data">{reading.timecode ?? 'not reported'}</span> },
                { term: 'Frame rate', value: <span className="sm-data">{reading.frameRate === null ? 'not reported' : `${reading.frameRate} fps`}</span> },
              ]
            : []),
        ]}
      />
      {!running && reading.reason !== null && <p className="sm-small sm-muted">{reading.reason}</p>}
    </>
  )
}

/** Sends timecode with no show. Leaving the page does not stop it. */
export function NodeLtcTest({
  node,
  nowMs,
  gate,
  settingsAllowed,
  read,
  reload,
}: {
  node: Node
  nowMs: number
  gate: ScopeGateResult
  settingsAllowed: boolean
  read: TestRead<NodeLtcTestResponse>
  reload: () => void
}) {
  const saved = useSavedTimecode(settingsAllowed)
  // Null until the operator types: the saved setting shows until then.
  const [typedStart, setTypedStart] = useState<string | null>(null)
  const [typedRate, setTypedRate] = useState<LtcFrameRate | '' | null>(null)
  const [running, setRunning] = useState<ReadonlySet<'start' | 'stop'>>(new Set())
  const [note, setNote] = useState<CommandNote | null>(null)
  const [answer, setAnswer] = useState<'started' | 'stopped' | null>(null)
  const [seenTest, setSeenTest] = useState(false)

  const startTime = typedStart ?? saved?.startTime ?? ''
  const rate = typedRate ?? saved?.frameRate ?? ''
  // With no saved value to show, an empty field asks for the saved one.
  const omitStart = startTime === '' && saved === null
  const problem = omitStart ? null : startTimeProblem(startTime, rate)

  const reading = ltcReading(node, nowMs)
  useEffect(() => {
    if (reading.testRunning === true) setSeenTest(true)
  }, [reading.testRunning])
  const outdated = running.has('start') || predatesLtcCommand(node.nodeId, reading, nowMs)
  // Timecode still running with no show claim may be the test, so it has not ended.
  const ended = seenTest && !outdated && reading.testRunning === false && (reading.showHolds || reading.word !== 'running')

  const run = (verb: 'start' | 'stop', command: () => Promise<NodeLtcTestCommandResult>) => {
    setRunning((prev) => new Set(prev).add(verb))
    setNote(null)
    setAnswer(null)
    if (verb === 'start') setSeenTest(false)
    const unanswered = () => recordLtcCommand(node.nodeId, { sentAt: Date.now() })
    unanswered()
    command()
      .then((result) => {
        if (result.resolvedAt === null) unanswered()
        else recordLtcCommand(node.nodeId, { resolvedAt: result.resolvedAt })
        if (result.outcome === 'started') {
          setSeenTest(true)
          recordLtcStart(node.nodeId, result.dispatchedAt)
        }
        if (result.outcome === 'started' || result.outcome === 'stopped') setAnswer(result.outcome)
        setNote(outcomeNote(result, MAY_BE_RUNNING))
      })
      .catch((err: unknown) => {
        unanswered()
        setNote(errorNote(err, MAY_BE_RUNNING))
      })
      .finally(() => {
        setRunning((prev) => {
          const next = new Set(prev)
          next.delete(verb)
          return next
        })
        reload()
      })
  }

  const test = read.kind === 'loaded' ? read.test : null
  const blocked = !gate.allowed ? gate.reason : test === null ? 'Whether a test may start has not been read yet.' : test.allowed ? null : test.notAllowedReason
  const unsupported = read.kind === 'unsupported'
  const limit = test === null ? null : `A test ends by itself ${Math.round(test.timeLimitSeconds / 60)} minutes after it starts.`

  return (
    <TestSection id="nd-ltc-test" title="Timecode test" detail="Sends timecode from this node with no show, to check the equipment that receives it." gate={gate}>
      {gate.allowed && read.kind === 'loading' && <RuledStrip absence="loading" label="Reading" fact="Loading this node’s timecode test." />}
      {read.kind === 'failed' && <RuledStrip absence="failed" label="Read failed" fact={read.reason} />}
      {unsupported && (
        <RuledStrip absence="unavailable" label="Not supported" fact="This coordinator does not support the timecode test. Update the coordinator to use it." />
      )}
      {read.kind === 'loaded' && read.stale !== null && <RuledStrip absence="stale" label="Stale" fact={read.stale} />}
      {!unsupported && (
        <>
          <div className="sm-grid sm-grid--auto">
            <Field
              label="Start time"
              help={`${saved === null ? 'Leave empty to use the saved audio settings. ' : ''}A change applies at the next Start.`}
              error={problem ?? undefined}
            >
              {(props) => <Input {...props} value={startTime} placeholder="HH:MM:SS:FF" onChange={(e) => setTypedStart(e.target.value)} />}
            </Field>
            <Field label="Frame rate">
              {(props) => (
                <Select {...props} value={rate} onChange={(e) => setTypedRate(e.target.value as LtcFrameRate | '')}>
                  {saved === null && <option value="">Saved setting</option>}
                  {LTC_FRAME_RATES.map((value) => (
                    <option key={value} value={value}>
                      {value}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
          </div>
          {gate.allowed && test !== null && !test.allowed && <RuledStrip absence="unavailable" label="Not allowed" fact={test.notAllowedReason} />}
          {note !== null && <RuledStrip absence="failed" label={note.label} fact={note.fact} />}
          {answer !== null && !(answer === 'started' && ended) && (
            <p className="sm-small" role="status">
              {answer === 'started' ? 'The node says the test has started.' : 'The node says the test is stopped.'}
            </p>
          )}
          <Reading reading={reading} nowMs={nowMs} outdated={outdated} ended={ended} />
          {limit !== null && <p className="sm-small sm-muted">{limit}</p>}
          <ButtonRow>
            <Button
              variant="primary"
              disabled={blocked !== null || problem !== null || running.size > 0}
              title={blocked ?? undefined}
              onClick={() =>
                run('start', () =>
                  startNodeLtcTest(node.nodeId, { ...(omitStart ? {} : { startTimecode: startTime }), ...(rate === '' ? {} : { frameRate: rate }) }),
                )
              }
            >
              {running.has('start') ? 'Starting…' : 'Start'}
            </Button>
            <Button
              variant="danger"
              disabled={!gate.allowed || running.has('stop')}
              title={gate.allowed ? undefined : gate.reason}
              onClick={() => run('stop', () => stopNodeLtcTest(node.nodeId))}
            >
              {running.has('stop') ? 'Stopping…' : 'Stop'}
            </Button>
          </ButtonRow>
        </>
      )}
    </TestSection>
  )
}
