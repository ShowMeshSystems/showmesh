import { useCallback, useEffect, useRef, useState } from 'react'
import {
  ApiError,
  getNodeAudioTest,
  listAssets,
  pauseNodeAudioTest,
  playNodeAudioTest,
  resumeNodeAudioTest,
  silenceAudioNode,
  stopNodeAudioTest,
  type Asset,
  type Model,
  type Node,
  type NodeAudioTestResponse,
} from '../api'
import { describeApiError, type ScopeGateResult } from '../domain/session'
import { formatDuration } from '../domain/time'
import { Button, ButtonRow, ButtonRule, DefinitionStrip, Field, Freshness, RuledStrip, Select } from '../kit'
import { lastAudioTestCommand, recordAudioTestCommand } from './audioTestCommandTime'
import { errorNote, outcomeNote, type CommandNote } from './audioTestOutcome'
import {
  audioTestFileLabel,
  engineReading,
  isOld,
  isTestOver,
  NODE_AUDIO_TEST_SESSION_ID,
  reportedAt,
  testReport,
  testSessionState,
} from './nodeAudioTestModel'
import { nodePlaybackStatus, type SessionPlaybackRow } from './nodePlaybackModel'
import { TestSection } from './TestSection'

/** The show mode and a node's file report have no live frame, so the list is also reread this often. */
const REREAD_MS = 30_000

type ReadState =
  | { kind: 'loading' }
  | { kind: 'loaded'; test: NodeAudioTestResponse; stale: string | null }
  | { kind: 'unsupported' }
  | { kind: 'failed'; reason: string }

type Verb = 'play' | 'pause' | 'resume' | 'stop' | 'silence'

/** Changes whenever something the list or its allowed state depends on has moved. */
function rereadKey(node: Node, model: Model): string {
  const sessions = node.audio
    .filter((e) => e.signal === 'audio_session.state' || e.signal === 'node.audio.engine.state')
    .map((e) => `${e.resource.id}=${String(e.value)}:${e.state}`)
    .join(',')
  const latestEvent = model.events.find((e) => e.resource.kind === 'node' && e.resource.id === node.nodeId)
  return [
    model.nightSession?.id,
    model.nightSession?.state,
    model.weatherDelayFrames,
    node.controlPlane.state,
    sessions,
    latestEvent === undefined ? '' : String(latestEvent.seq),
  ].join('|')
}

function useNodeAudioTest(nodeId: string, enabled: boolean, key: string): { state: ReadState; reload: () => void } {
  const [state, setState] = useState<ReadState>({ kind: 'loading' })
  const [attempt, setAttempt] = useState(0)
  const reload = useCallback(() => setAttempt((n) => n + 1), [])
  const latest = useRef(0)

  useEffect(() => {
    if (!enabled) return
    const reread = () => {
      if (!document.hidden) reload()
    }
    const id = setInterval(reread, REREAD_MS)
    document.addEventListener('visibilitychange', reread)
    return () => {
      clearInterval(id)
      document.removeEventListener('visibilitychange', reread)
    }
  }, [enabled, reload])

  useEffect(() => {
    if (!enabled) return
    const request = ++latest.current
    getNodeAudioTest(nodeId)
      .then((test) => {
        if (request === latest.current) setState({ kind: 'loaded', test, stale: null })
      })
      .catch((err: unknown) => {
        if (request !== latest.current) return
        // A coordinator without the route says so; any other 404 is about this node.
        if (err instanceof ApiError && err.status === 404 && err.message.startsWith('no route matches')) {
          setState({ kind: 'unsupported' })
          return
        }
        const reason = describeApiError(err)
        setState((prev) => (prev.kind === 'loaded' ? { ...prev, stale: reason } : { kind: 'failed', reason }))
      })
  }, [nodeId, enabled, attempt, key])

  return { state, reload }
}

/** Show and sequence names only help tell files apart. Read again only when the held files change. */
function useAssetNames(held: string): Asset[] {
  const [assets, setAssets] = useState<Asset[]>([])
  useEffect(() => {
    if (held === '') return
    let cancelled = false
    listAssets().then(
      (r) => {
        if (!cancelled) setAssets(r.assets)
      },
      () => {},
    )
    return () => {
      cancelled = true
    }
  }, [held])
  return assets
}

type Playback =
  | { kind: 'idle'; ageMs: number }
  | { kind: 'failed'; reason: string | null }
  | { kind: 'active'; state: 'playing' | 'paused' | 'other'; word: string; row: SessionPlaybackRow }
  | { kind: 'unknown' }
  | { kind: 'stale'; word: string | null }

/** `sinceMs` is when the last command from this tab settled, or null while one that can start sound is running. */
function testPlayback(node: Node, nowMs: number, sinceMs: number | null): Playback {
  const status = nodePlaybackStatus(node, nowMs)
  const row = [...status.sessions, ...status.unusedSessions].find((r) => r.sessionId === NODE_AUDIO_TEST_SESSION_ID)
  const entry = testSessionState(node)
  const word = entry === undefined || entry.value === null ? null : String(entry.value)
  // A reading that has gone old, or an offline node, says nothing about now.
  if (entry !== undefined && (node.controlPlane.state !== 'online' || isOld(entry, nowMs))) return { kind: 'stale', word }
  const since = sinceMs ?? Number.POSITIVE_INFINITY
  if (entry !== undefined && word !== null && !isTestOver(word)) {
    // A reading no newer than the last command describes the test as it was before it.
    if (row === undefined || reportedAt(entry) <= since) return { kind: 'unknown' }
    return { kind: 'active', state: word === 'playing' || word === 'paused' ? word : 'other', word, row }
  }
  const report = testReport(node, since, nowMs)
  if (report === 'old') return { kind: 'stale', word }
  if (report !== 'over') return { kind: 'unknown' }
  if (word !== 'failed') {
    const seen = entry ?? engineReading(node)
    return { kind: 'idle', ageMs: seen === undefined ? 0 : Math.max(0, nowMs - reportedAt(seen)) }
  }
  const reason = node.audio.find((e) => e.resource.id === NODE_AUDIO_TEST_SESSION_ID && e.signal === 'audio_session.state.reason')
  return { kind: 'failed', reason: reason?.state === 'current' && reason.value !== null ? String(reason.value) : null }
}

/** What the node itself reports for its test, never what was pressed here. */
function PlaybackReading({ playback }: { playback: Playback }) {
  if (playback.kind === 'idle') {
    return <RuledStrip absence="empty" label="Idle" fact={`The node reported no audio test ${formatDuration(playback.ageMs)} ago.`} />
  }
  if (playback.kind === 'failed') {
    return <RuledStrip absence="failed" label="Failed" fact={playback.reason ?? 'The last audio test failed. Play the file again.'} />
  }
  if (playback.kind === 'unknown') {
    return <RuledStrip absence="unobserved" label="Not known yet" fact="The node has not reported since the last change. A test may be playing." />
  }
  if (playback.kind === 'stale') {
    const last = playback.word === null ? 'The node’s audio report is old.' : `Last reported ${playback.word}.`
    return <RuledStrip absence="stale" label="Stale" fact={`${last} A test may be playing.`} />
  }
  const { position } = playback.row
  const old = position.kind === 'absent' && position.absence === 'stale'
  return (
    <>
      <DefinitionStrip
        items={[
          { term: 'State', value: <span className="sm-data">{old ? `Last reported ${playback.word}` : playback.word}</span> },
          {
            term: 'Position',
            value:
              position.kind === 'value' ? (
                <span className="sm-data">
                  {position.value.text} <Freshness text={`${formatDuration(position.value.ageMs)} old`} />
                </span>
              ) : (
                <RuledStrip absence={position.absence} label={position.label} fact={position.fact} />
              ),
          },
        ]}
      />
      <p className="sm-small sm-muted">The node does not report which file this is.</p>
    </>
  )
}

/** Plays one file the node holds, as a test. Leaving the page does not stop it. */
export function NodeAudioTest({ node, model, nowMs, gate }: { node: Node; model: Model; nowMs: number; gate: ScopeGateResult }) {
  const { state, reload } = useNodeAudioTest(node.nodeId, gate.allowed, rereadKey(node, model))
  const [chosen, setChosen] = useState('')
  const [running, setRunning] = useState<ReadonlySet<Verb>>(new Set())
  const [note, setNote] = useState<CommandNote | null>(null)

  const test = state.kind === 'loaded' ? state.test : null
  const files = test?.files ?? []
  const assets = useAssetNames(files.map((f) => f.contentHash).join(','))
  const held = files.some((f) => f.contentHash === chosen)
  // Only the operator picks a file: one that leaves the list leaves nothing chosen.
  useEffect(() => {
    if (test !== null && chosen !== '' && !held) setChosen('')
  }, [test, chosen, held])
  const selected = held ? chosen : ''

  const starting = running.has('play') || running.has('resume')
  const quieting = running.has('stop') || running.has('silence')
  // Stored in browser time; converted to the coordinator's clock here.
  const commandAt = lastAudioTestCommand(node.nodeId)
  const sinceMs = commandAt === null ? 0 : nowMs - (Date.now() - commandAt)
  const playback = testPlayback(node, nowMs, starting ? null : sinceMs)

  const run = (verb: Verb, command: () => Promise<{ outcome: string; reason: string }>) => {
    setRunning((prev) => new Set(prev).add(verb))
    setNote(null)
    recordAudioTestCommand(node.nodeId)
    command()
      .then((result) => setNote(outcomeNote(result)))
      .catch((err: unknown) => setNote(errorNote(err)))
      .finally(() => {
        recordAudioTestCommand(node.nodeId)
        setRunning((prev) => {
          const next = new Set(prev)
          next.delete(verb)
          return next
        })
        reload()
      })
  }

  const blocked = !gate.allowed ? gate.reason : test === null ? 'The file list has not been read yet.' : test.allowed ? null : test.notAllowedReason
  // Pause gives way to Resume only on a reading that shows the test paused now.
  const paused = playback.kind === 'active' && playback.state === 'paused'
  const unsupported = state.kind === 'unsupported'

  return (
    <TestSection id="nd-audio-test" title="Audio test" detail="Sound comes from the node’s normal program output, at full level." gate={gate}>
      {gate.allowed && state.kind === 'loading' && <RuledStrip absence="loading" label="Reading" fact="Loading this node’s audio files." />}
      {state.kind === 'failed' && <RuledStrip absence="failed" label="Read failed" fact={state.reason} />}
      {unsupported && (
        <RuledStrip absence="unavailable" label="Not supported" fact="This coordinator does not support the audio test. Update the coordinator to use it." />
      )}
      {state.kind === 'loaded' && state.stale !== null && <RuledStrip absence="stale" label="Stale" fact={state.stale} />}
      {test !== null && test.filesReason !== '' && <RuledStrip absence="stale" label="File list" fact={test.filesReason} />}
      {test !== null &&
        (files.length === 0 ? (
          <RuledStrip absence="empty" label="No files" fact="This node holds no audio files. Upload a file, or re-sync the node." />
        ) : (
          <Field label="File to play">
            {(props) => (
              <Select {...props} value={selected} onChange={(e) => setChosen(e.target.value)}>
                <option value="">Select a file…</option>
                {files.map((file) => (
                  <option key={`${file.contentHash}/${file.filename}`} value={file.contentHash}>
                    {audioTestFileLabel(file, files, assets)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        ))}
      {!unsupported && (
        <>
          {gate.allowed && test !== null && !test.allowed && <RuledStrip absence="unavailable" label="Not allowed" fact={test.notAllowedReason} />}
          {note !== null && <RuledStrip absence="failed" label={note.label} fact={note.fact} />}
          <PlaybackReading playback={playback} />
          <ButtonRow>
            <Button
              variant="primary"
              disabled={blocked !== null || selected === '' || starting || quieting || running.has('pause')}
              title={blocked ?? undefined}
              onClick={() => run('play', () => playNodeAudioTest(node.nodeId, selected))}
            >
              {running.has('play') ? 'Starting…' : 'Play'}
            </Button>
            {!paused && (
              <Button disabled={!gate.allowed || running.has('pause')} title={gate.allowed ? undefined : gate.reason} onClick={() => run('pause', () => pauseNodeAudioTest(node.nodeId))}>
                {running.has('pause') ? 'Pausing…' : 'Pause'}
              </Button>
            )}
            {(paused || running.has('resume')) && (
              <Button disabled={blocked !== null || starting || quieting} title={blocked ?? undefined} onClick={() => run('resume', () => resumeNodeAudioTest(node.nodeId))}>
                {running.has('resume') ? 'Resuming…' : 'Resume'}
              </Button>
            )}
            <Button
              variant="danger"
              disabled={!gate.allowed || running.has('stop')}
              title={gate.allowed ? undefined : gate.reason}
              onClick={() => run('stop', () => stopNodeAudioTest(node.nodeId))}
            >
              {running.has('stop') ? 'Stopping…' : 'Stop'}
            </Button>
            <ButtonRule />
            <Button
              variant="danger"
              disabled={!gate.allowed || running.has('silence')}
              title={gate.allowed ? 'Stops all audio on this node.' : gate.reason}
              onClick={() => run('silence', () => silenceAudioNode(node.nodeId))}
            >
              {running.has('silence') ? 'Silencing…' : 'Silence'}
            </Button>
          </ButtonRow>
        </>
      )}
    </TestSection>
  )
}
