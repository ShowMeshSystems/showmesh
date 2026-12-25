import { useEffect, useState } from 'react'
import { refreshCompanionStatus } from '../api'

/** A companion reports every 5 s and counts as silent after 15 s, so reads must come well inside that. */
const COMPANION_POLL_MS = 5000

/** Keeps the companion list and its ages current while Monitor is open. */
export function useCompanionClock(): { nowMs: number; openedAtMs: number } {
  const [openedAtMs] = useState(() => Date.now())
  const [, setTick] = useState(0)
  useEffect(() => {
    const tick = setInterval(() => setTick((value) => value + 1), 1000)
    // Read at once: what is held may date from the connect.
    refreshCompanionStatus()
    const poll = setInterval(refreshCompanionStatus, COMPANION_POLL_MS)
    // A hidden tab's timers are slowed, so read again as soon as it returns.
    const onVisible = () => {
      if (document.visibilityState === 'visible') refreshCompanionStatus()
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearInterval(tick)
      clearInterval(poll)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [])
  return { nowMs: Date.now(), openedAtMs }
}
