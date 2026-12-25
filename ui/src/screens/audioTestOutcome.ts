import { ApiError } from '../api'
import { describeApiError } from '../domain/session'

export type CommandNote = { label: 'Not done' | 'Not confirmed'; fact: string }

const MAY_BE_PLAYING = 'The test may be playing.'

/** What to say about a command the node answered; null when it carried it out. */
export function outcomeNote(result: { outcome: string; reason: string }, mayBe: string = MAY_BE_PLAYING): CommandNote | null {
  if (result.outcome === 'refused' || result.outcome === 'failed') return { label: 'Not done', fact: result.reason }
  if (result.outcome === 'unconfirmable' || result.outcome === 'unconfirmed') {
    return { label: 'Not confirmed', fact: mayBe === '' ? result.reason : `${result.reason} ${mayBe}` }
  }
  return null
}

/** A 4xx is the coordinator refusing; a timeout, a lost connection or a server error leaves the command unanswered. */
export function errorNote(err: unknown, mayBe: string = MAY_BE_PLAYING): CommandNote {
  const status = err instanceof ApiError ? err.status : undefined
  // This 409 is a stop the coordinator sent and the node did not answer, so sound may still be on.
  const unanswered = status === 409 && describeApiError(err).includes('did not confirm that it stopped')
  // Its wording already gives the fact and then the action.
  if (unanswered) return { label: 'Not confirmed', fact: describeApiError(err) }
  if (status !== undefined && status >= 400 && status < 500) return { label: 'Not done', fact: describeApiError(err) }
  return { label: 'Not confirmed', fact: `${describeApiError(err)} ${mayBe}` }
}
