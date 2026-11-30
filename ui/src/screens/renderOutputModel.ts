import type { Tone } from '../kit'

/** One render observation as the output wording reads it. */
export type OutputObservation = { signal: string; value?: unknown }

export type SurfaceOutput = {
  /** How a current reading of this output looks; a reading that is not current takes its own tone. */
  tone: Tone
  /** What the surface is putting out, fact first. */
  label: string
  detail: string | null
  /** The sequence the surface is drawing right now; null unless the output mode is content. */
  playing: string | null
}

const IDLE_LABEL: Record<string, string> = {
  black: 'Idle, showing black',
  hold: 'Idle, holding the last frame',
  diagnostic: 'Idle, showing the test pattern',
}

const FAILURE_LABEL: Record<string, string> = {
  alert: 'Cannot draw, showing the alert pattern',
  black: 'Cannot draw, showing black',
}

function read(observations: readonly OutputObservation[], signal: string): unknown {
  return observations.find((entry) => entry.signal === signal)?.value ?? null
}

function text(value: unknown): string | null {
  return typeof value === 'string' && value !== '' ? value : null
}

const PIPELINE_TONE: Record<string, Tone> = {
  starting: 'pending',
  restarting: 'warn',
  superseded: 'warn',
  failed: 'bad',
  stopped: 'bad',
  unsupported: 'bad',
}

/** What a surface is really putting out, from its own pipeline state and output mode. */
export function describeSurfaceOutput(observations: readonly OutputObservation[]): SurfaceOutput {
  const pipeline = read(observations, 'surface.pipeline.state')
  const mode = text(read(observations, 'surface.output.mode'))
  const rate = read(observations, 'surface.frames.rate')
  const fps = typeof rate === 'number' ? ` at ${Number(rate.toFixed(2))} fps` : ''
  if (pipeline === null) return { tone: 'unknown', label: 'Unknown', detail: null, playing: null }
  if (pipeline !== 'running') {
    return { tone: PIPELINE_TONE[String(pipeline)] ?? 'unknown', label: String(pipeline), detail: text(read(observations, 'surface.pipeline.reason')), playing: null }
  }
  switch (mode) {
    case 'content': {
      const playing = text(read(observations, 'surface.content.fseq_filename')) ?? text(read(observations, 'surface.content.cue_id'))
      return { tone: 'good', label: `Drawing${fps}`, detail: null, playing }
    }
    case 'blackout':
      return { tone: 'good', label: 'Held black', detail: 'Returns with the next cue.', playing: null }
    case 'idle':
      return { tone: 'good', label: IDLE_LABEL[text(read(observations, 'surface.output.idle_mode')) ?? ''] ?? 'Idle', detail: null, playing: null }
    case 'stale':
      return { tone: 'warn', label: 'Drawing the wrong sequence', detail: null, playing: null }
    case 'failure':
      return { tone: 'bad', label: FAILURE_LABEL[text(read(observations, 'surface.output.failure')) ?? ''] ?? 'Cannot draw', detail: null, playing: null }
    default:
      return { tone: 'good', label: `Running${fps}, output not reported`, detail: null, playing: null }
  }
}
