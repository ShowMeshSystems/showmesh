import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, getNodeAudioTest, type Model, type Node, type NodeAudioTestResponse } from '../api'
import { describeApiError } from '../domain/session'

/** The show mode and a node's file report have no live frame, so the list is also reread this often. */
const REREAD_MS = 30_000

export type TestRead<T> =
  | { kind: 'loading' }
  | { kind: 'loaded'; test: T; stale: string | null }
  | { kind: 'unsupported' }
  | { kind: 'failed'; reason: string }

export type AudioTestRead = TestRead<NodeAudioTestResponse>

/** Changes whenever something the list or its allowed state depends on has moved. */
export function audioTestRereadKey(node: Node, model: Model): string {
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

export function useNodeAudioTest(nodeId: string, enabled: boolean, key: string): { state: AudioTestRead; reload: () => void } {
  return useNodeTestRead(getNodeAudioTest, nodeId, enabled, key)
}

/** Reads one node test's allowed state. `read` must be the same function on every render. */
export function useNodeTestRead<T>(
  read: (nodeId: string) => Promise<T>,
  nodeId: string,
  enabled: boolean,
  key: string,
): { state: TestRead<T>; reload: () => void } {
  // Held with its node id, so one node's answer is never shown on another's page.
  const [held, setHeld] = useState<{ nodeId: string; read: TestRead<T> }>({ nodeId, read: { kind: 'loading' } })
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
    read(nodeId)
      .then((test) => {
        if (request === latest.current) setHeld({ nodeId, read: { kind: 'loaded', test, stale: null } })
      })
      .catch((err: unknown) => {
        if (request !== latest.current) return
        // A coordinator without the route says so; any other 404 is about this node.
        if (err instanceof ApiError && err.status === 404 && err.message.startsWith('no route matches')) {
          setHeld({ nodeId, read: { kind: 'unsupported' } })
          return
        }
        const reason = describeApiError(err)
        setHeld((prev) => ({
          nodeId,
          read: prev.nodeId === nodeId && prev.read.kind === 'loaded' ? { ...prev.read, stale: reason } : { kind: 'failed', reason },
        }))
      })
  }, [read, nodeId, enabled, attempt, key])

  return { state: held.nodeId === nodeId ? held.read : { kind: 'loading' }, reload }
}
