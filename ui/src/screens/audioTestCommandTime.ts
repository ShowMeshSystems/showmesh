/** When this browser tab last sent or finished an audio test command for a node, kept across remounts and reloads. */
const memory = new Map<string, number>()

const key = (nodeId: string) => `showmesh.audioTest.lastCommand.${nodeId}`

export function recordAudioTestCommand(nodeId: string): void {
  const at = Date.now()
  try {
    sessionStorage.setItem(key(nodeId), String(at))
    memory.delete(nodeId)
  } catch {
    // Storage will not take it, so the time lasts only as long as the page.
    memory.set(nodeId, at)
  }
}

export function lastAudioTestCommand(nodeId: string): number | null {
  const held = memory.get(nodeId)
  if (held !== undefined) return held
  try {
    const stored = sessionStorage.getItem(key(nodeId))
    return stored !== null && Number.isFinite(Number(stored)) ? Number(stored) : null
  } catch {
    return null
  }
}
