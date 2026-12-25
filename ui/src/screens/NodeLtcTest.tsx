import { useEffect, useState } from 'react'
import { getAudioSettingsConfig, startNodeLtcTest, stopNodeLtcTest, type Node, type NodeLtcTestCommandResult, type NodeLtcTestResponse } from '../api'
import { LTC_FRAME_RATES, type LtcFrameRate } from '../domain/ltc'
import type { ScopeGateResult } from '../domain/session'
import { formatDuration } from '../domain/time'
import { Button, ButtonRow, DefinitionStrip, Field, Freshness, Input, RuledStrip, Select } from '../kit'
import { lastAudioTestCommand, recordAudioTestCommand } from './audioTestCommandTime'
import { errorNote, outcomeNote, type CommandNote } from './audioTestOutcome'
import { ltcReading, startTimeProblem, type LtcReading } from './nodeLtcTestModel'
import { TestSection } from './TestSection'
import type { TestRead } from './useNodeAudioTest'

const MAY_BE_RUNNING = 'Timecode may be running.'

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
function Reading({ reading, nowMs, since, ended }: { reading: LtcReading; nowMs: number; since: number; ended: boolean }) {
  if (reading.old) {
    return <RuledStrip absence="stale" label="Stale" fact={`Last reported ${reading.word}. ${MAY_BE_RUNNING}`} />
  }
  if (reading.word === null || reading.at === null) {
    return <RuledStrip absence="unobserved" label="Not known" fact={`This node has not reported its timecode. ${MAY_BE_RUNNING}`} />
  }
  if (reading.at <= since) {
    return <RuledStrip absence="unobserved" label="Not known yet" fact={`The node has not reported since the last command. ${MAY_BE_RUNNING}`} />
  }
  const age = `${formatDuration(Math.max(0, nowMs - reading.at))} old`
  const running = reading.word === 'running'
  return (
    <>
      {reading.showHolds && <RuledStrip absence="unavailable" label="Show timecode" fact="A show session is sending timecode. Stop it from the show’s own controls." />}
      {ended && <RuledStrip absence="empty" label="Ended" fact="The timecode test has ended." />}
      {!reading.showHolds && reading.testRunning === null && (
        <RuledStrip absence="unobserved" label="Not known" fact="Whether a timecode test is running is not known. Stop ends one if it is." />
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
  // Stored in browser time; converted to the coordinator's clock here.
  const commandAt = lastAudioTestCommand(`timecode/${node.nodeId}`)
  const since = commandAt === null ? 0 : nowMs - (Date.now() - commandAt)
  const ended = seenTest && reading.testRunning === false && !running.has('start')

  const run = (verb: 'start' | 'stop', command: () => Promise<NodeLtcTestCommandResult>) => {
    const record = () => recordAudioTestCommand(`timecode/${node.nodeId}`)
    setRunning((prev) => new Set(prev).add(verb))
    setNote(null)
    if (verb === 'start') setSeenTest(false)
    record()
    command()
      .then((result) => {
        if (result.outcome === 'started') setSeenTest(true)
        // An unanswered start already says that timecode may be running.
        setNote(outcomeNote(result, verb === 'start' && result.resolvedAt === null ? '' : MAY_BE_RUNNING))
      })
      .catch((err: unknown) => setNote(errorNote(err, MAY_BE_RUNNING)))
      .finally(() => {
        record()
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
  const stopBlocked = !gate.allowed ? gate.reason : reading.showHolds ? 'A show session is sending timecode.' : null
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
              help={saved === null ? 'Leave empty to use the saved audio settings.' : 'A change applies at the next Start.'}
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
          <Reading reading={reading} nowMs={nowMs} since={running.has('start') ? Number.POSITIVE_INFINITY : since} ended={ended} />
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
              disabled={stopBlocked !== null || running.has('stop')}
              title={stopBlocked ?? undefined}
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
