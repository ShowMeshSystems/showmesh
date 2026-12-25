import { useCallback, useEffect, useState } from 'react'
import { dispatchNightCommand, getCurrentNightSession, type Model, type NightSessionState } from '../api'
import { describeApiError, evaluateScope } from '../domain/session'
import { formatClock } from '../domain/time'

export const STOP_HOLD_BANNER_TEXT = 'The show is stopped. Press Resume on Live Control to start the show playlist from its first song.'
export const RESUME_HINT = 'Starts the show playlist from its first song.'
export const RESUME_CONFIRM_TITLE = 'Start the show playlist from its first song now?'

type StopHold = NonNullable<NightSessionState['stopHold']>

const REREAD_MS = 5000

/**
 * The reasons the coordinator gives for commands it would refuse now, by command name.
 * Empty unless the stream is live, so a lost connection never leaves a command disabled.
 */
export function withheldReasons(model: Model, session: NightSessionState | null): ReadonlyMap<string, string> {
  if (model.connection.kind !== 'live') return new Map()
  return new Map((session?.withheldCommands ?? []).map((entry) => [entry.command, entry.withheldReason]))
}

/**
 * The current night session: the live stream's copy once it has reported, a read until then.
 * A stream reset discards the earlier read and reads again, so a cleared hold never comes back.
 */
export function useCurrentNightSession(model: Model): NightSessionState | null {
  const streamed = model.nightSession
  const [seeded, setSeeded] = useState<NightSessionState | null>(null)
  const [reported, setReported] = useState(false)
  const [readGeneration, setReadGeneration] = useState(0)
  if (streamed !== null && !reported) setReported(true)
  if (streamed === null && reported) {
    setReported(false)
    setSeeded(null)
    setReadGeneration((g) => g + 1)
  }
  const live = model.connection.kind === 'live'
  const unstreamed = streamed === null
  // The stream sends nothing before the first session exists, or after a reconnect until the session
  // changes, so the read repeats. One read at a time, so an older reply never replaces a newer one.
  useEffect(() => {
    if (!unstreamed) return
    let cancelled = false
    let reading = false
    const read = () => {
      if (reading) return
      reading = true
      getCurrentNightSession()
        .then((response) => {
          if (!cancelled) setSeeded(response.session)
        })
        .catch(() => {
          // A failed read keeps the hold but drops reasons that may no longer be true.
          if (!cancelled) setSeeded((previous) => (previous === null ? null : { ...previous, withheldCommands: [] }))
        })
        .finally(() => {
          reading = false
        })
    }
    read()
    const timer = window.setInterval(read, REREAD_MS)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [readGeneration, live, unstreamed])
  return streamed ?? seeded
}

export function stopHoldDetail(hold: StopHold): string {
  const at = formatClock(hold.at) ?? 'an unreported time'
  return hold.principal === undefined || hold.principal === '' ? `Stopped at ${at}` : `Stopped at ${at} by ${hold.principal}`
}

export type ResumeShowControl = {
  held: boolean
  /** The coordinator's reason for refusing Resume, to show beside the button. */
  withheldReason: string | undefined
  disabled: boolean
  busy: boolean
  title: string
  /** Opens the confirm; nothing is sent until onConfirm. */
  onClick: () => void
  confirmOpen: boolean
  onConfirm: () => void
  onCancel: () => void
  error: string | null
}

/** Resume needs night:command and is disabled when the coordinator says it would refuse it. */
export function useResumeShow(model: Model, session: NightSessionState | null): ResumeShowControl {
  const gate = evaluateScope(model.session, model.sessionFetchFailed, 'night:command')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const held = session?.stopHold !== undefined
  const withheldReason = gate.allowed ? withheldReasons(model, session).get('resume-show') : undefined
  const onConfirm = useCallback(() => {
    setConfirmOpen(false)
    setBusy(true)
    setError(null)
    dispatchNightCommand('resume-show')
      .catch((err: unknown) => setError(describeApiError(err)))
      .finally(() => setBusy(false))
  }, [])
  return {
    held,
    withheldReason,
    disabled: !gate.allowed || withheldReason !== undefined || busy,
    busy,
    title: !gate.allowed ? gate.reason : (withheldReason ?? RESUME_HINT),
    onClick: useCallback(() => setConfirmOpen(true), []),
    confirmOpen,
    onConfirm,
    onCancel: useCallback(() => setConfirmOpen(false), []),
    error,
  }
}
