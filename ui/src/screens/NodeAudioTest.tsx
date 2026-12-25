import { useCallback, useEffect, useRef, useState } from 'react'
import {
  ApiError,
  getNodeAudioTest,
  listAssets,
  pauseNodeAudioTest,
  playNodeAudioTest,
  resumeNodeAudioTest,
  stopNodeAudioTest,
  type Asset,
  type AudioSessionCommandResult,
  type Model,
  type Node,
  type NodeAudioTestResponse,
} from '../api'
import { describeApiError, type ScopeGateResult } from '../domain/session'
import { formatDuration } from '../domain/time'
import { Button, ButtonRow, DefinitionStrip, Field, Freshness, RuledStrip, Select } from '../kit'
import { audioTestFileLabel, NODE_AUDIO_TEST_SESSION_ID } from './nodeAudioTestModel'
import { nodePlaybackStatus, type SessionPlaybackRow } from './nodePlaybackModel'
import { TestSection } from './TestSection'

/** The show mode and a node's file report have no live frame, so the list is also reread this often. */
const REREAD_MS = 30_000

type ReadState =
  | { kind: 'loading' }
  | { kind: 'loaded'; test: NodeAudioTestResponse; assets: Asset[]; stale: string | null }
  | { kind: 'unsupported' }
  | { kind: 'failed'; reason: string }

type Verb = 'play' | 'pause' | 'resume' | 'stop'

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
    const id = setInterval(reload, REREAD_MS)
    return () => clearInterval(id)
  }, [enabled, reload])

  useEffect(() => {
    if (!enabled) return
    const request = ++latest.current
    Promise.all([
      getNodeAudioTest(nodeId),
      // Show and sequence names only help tell files apart, so their absence hides nothing else.
      listAssets().then((r) => r.assets, () => [] as Asset[]),
    ])
      .then(([test, assets]) => {
        if (request === latest.current) setState({ kind: 'loaded', test, assets, stale: null })
      })
      .catch((err: unknown) => {
        if (request !== latest.current) return
        if (err instanceof ApiError && err.status === 404) {
          setState({ kind: 'unsupported' })
          return
        }
        const reason = describeApiError(err)
        setState((prev) => (prev.kind === 'loaded' ? { ...prev, stale: reason } : { kind: 'failed', reason }))
      })
  }, [nodeId, enabled, attempt, key])

  return { state, reload }
}

type Playback =
  | { kind: 'idle' }
  | { kind: 'failed'; reason: string | null }
  | { kind: 'active'; state: 'playing' | 'paused' | 'other'; word: string; row: SessionPlaybackRow }
  | { kind: 'unreadable'; row: SessionPlaybackRow }

function testPlayback(node: Node, nowMs: number): Playback {
  const status = nodePlaybackStatus(node, nowMs)
  const row = [...status.sessions, ...status.unusedSessions].find((r) => r.sessionId === NODE_AUDIO_TEST_SESSION_ID)
  if (row === undefined) return { kind: 'idle' }
  if (row.state.kind === 'absent') return { kind: 'unreadable', row }
  const word = row.state.value
  if (word === 'stopped' || word === 'completed' || word === 'ready') return { kind: 'idle' }
  if (word === 'failed') {
    const reason = node.audio.find((e) => e.resource.id === NODE_AUDIO_TEST_SESSION_ID && e.signal === 'audio_session.state.reason')
    return { kind: 'failed', reason: reason?.state === 'current' && reason.value !== null ? String(reason.value) : null }
  }
  return { kind: 'active', state: word === 'playing' || word === 'paused' ? word : 'other', word, row }
}

/** What the node itself reports for its test, never what was pressed here. */
function PlaybackReading({ playback }: { playback: Playback }) {
  if (playback.kind === 'idle') return <RuledStrip absence="empty" label="Idle" fact="No audio test is playing on this node." />
  if (playback.kind === 'failed') {
    return <RuledStrip absence="failed" label="Failed" fact={playback.reason ?? 'The last audio test failed. Play the file again.'} />
  }
  if (playback.kind === 'unreadable') {
    const { state } = playback.row
    return state.kind === 'absent' ? <RuledStrip absence={state.absence} label={state.label} fact={state.fact} /> : null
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
  const [refusal, setRefusal] = useState<string | null>(null)

  const test = state.kind === 'loaded' ? state.test : null
  const files = test?.files ?? []
  const assets = state.kind === 'loaded' ? state.assets : []
  const selected = files.some((f) => f.contentHash === chosen) ? chosen : (files[0]?.contentHash ?? '')
  const playback = testPlayback(node, nowMs)

  const run = (verb: Verb, command: () => Promise<AudioSessionCommandResult>) => {
    // Keep the file this command named chosen, even if the list is reread and reordered.
    setChosen(selected)
    setRunning((prev) => new Set(prev).add(verb))
    setRefusal(null)
    command()
      .then((result) => {
        if (result.outcome === 'refused' || result.outcome === 'failed' || result.outcome === 'unconfirmable') setRefusal(result.reason)
      })
      .catch((err: unknown) => setRefusal(describeApiError(err)))
      .finally(() => {
        setRunning((prev) => {
          const next = new Set(prev)
          next.delete(verb)
          return next
        })
        reload()
      })
  }

  const starting = running.has('play') || running.has('resume')
  const blocked = !gate.allowed ? gate.reason : test === null ? 'The file list has not been read yet.' : test.allowed ? null : test.notAllowedReason
  const paused = playback.kind === 'active' && playback.state === 'paused'
  const pauseBlocked = !gate.allowed ? gate.reason : playback.kind === 'idle' || playback.kind === 'failed' ? 'No audio test is playing.' : null
  const unsupported = state.kind === 'unsupported'

  return (
    <TestSection id="nd-audio-test" title="Audio test" detail="Sound comes from the node’s normal program output." gate={gate}>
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
          {refusal !== null && <RuledStrip absence="failed" label="Not done" fact={refusal} />}
          <PlaybackReading playback={playback} />
          <ButtonRow>
            <Button
              variant="primary"
              disabled={blocked !== null || selected === '' || starting || running.has('pause')}
              title={blocked ?? undefined}
              onClick={() => run('play', () => playNodeAudioTest(node.nodeId, selected))}
            >
              {running.has('play') ? 'Starting…' : 'Play'}
            </Button>
            {paused ? (
              <Button disabled={blocked !== null || starting} title={blocked ?? undefined} onClick={() => run('resume', () => resumeNodeAudioTest(node.nodeId))}>
                {running.has('resume') ? 'Resuming…' : 'Resume'}
              </Button>
            ) : (
              <Button disabled={pauseBlocked !== null || running.has('pause')} title={pauseBlocked ?? undefined} onClick={() => run('pause', () => pauseNodeAudioTest(node.nodeId))}>
                {running.has('pause') ? 'Pausing…' : 'Pause'}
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
          </ButtonRow>
        </>
      )}
    </TestSection>
  )
}
