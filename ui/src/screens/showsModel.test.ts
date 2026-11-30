import { describe, expect, it } from 'vitest'
import type { Node } from '../api'
import {
  audioDerivedSafetyClass,
  channelSpans,
  cueActivationSummary,
  cueAssetMissing,
  cueRows,
  excludeNodesError,
  explicitListExcludeConflictError,
  formatBytes,
  fppDerivedSafetyClass,
  hashLabel,
  installationDefaultAudioNode,
  macroUsagesForAction,
  resolumeDerivedSafetyClass,
  resolveAudioNodes,
  resolvedNodesFact,
  surfaceRenderStatus,
  type CueActivationDraft,
  nodesWithoutAnnouncement,
  audioOnlyNodesWarning,
  showDeclaredNodes,
  readinessTone,
  readyLabel,
} from './showsModel'

describe('the safety-class derivation tables', () => {
  it('derives fpp: only stopPlaylist and stopPlaylistGracefully are stop', () => {
    expect(fppDerivedSafetyClass('stopPlaylist')).toBe('stop')
    expect(fppDerivedSafetyClass('stopPlaylistGracefully')).toBe('stop')
    expect(fppDerivedSafetyClass('startPlaylist')).toBe('none')
    expect(fppDerivedSafetyClass('pausePlaylist')).toBe('none')
    expect(fppDerivedSafetyClass('resumePlaylist')).toBe('none')
    expect(fppDerivedSafetyClass('nextPlaylistItem')).toBe('none')
    expect(fppDerivedSafetyClass('prevPlaylistItem')).toBe('none')
    expect(fppDerivedSafetyClass('setVolume')).toBe('none')
  })

  it('derives resolume: only blackout and clearLayer are blackout', () => {
    expect(resolumeDerivedSafetyClass('blackout')).toBe('blackout')
    expect(resolumeDerivedSafetyClass('clearLayer')).toBe('blackout')
    expect(resolumeDerivedSafetyClass('launchClip')).toBe('none')
    expect(resolumeDerivedSafetyClass('launchColumn')).toBe('none')
    expect(resolumeDerivedSafetyClass('selectDeck')).toBe('none')
    expect(resolumeDerivedSafetyClass('setLayerBypass')).toBe('none')
    expect(resolumeDerivedSafetyClass('setLayerMaster')).toBe('none')
  })

  it('derives audio: session.stop and session.clear are stop, output.mute is blackout, everything else is none', () => {
    expect(audioDerivedSafetyClass('audio.session.stop')).toBe('stop')
    expect(audioDerivedSafetyClass('audio.session.clear')).toBe('stop')
    expect(audioDerivedSafetyClass('audio.output.mute')).toBe('blackout')
    expect(audioDerivedSafetyClass('audio.gain.set')).toBe('none')
    expect(audioDerivedSafetyClass('audio.gain.fade')).toBe('none')
    expect(audioDerivedSafetyClass('audio.session.apply')).toBe('none')
    expect(audioDerivedSafetyClass('audio.session.prepare')).toBe('none')
    expect(audioDerivedSafetyClass('audio.session.start')).toBe('none')
    expect(audioDerivedSafetyClass('audio.session.pause')).toBe('none')
    expect(audioDerivedSafetyClass('audio.session.resume')).toBe('none')
    expect(audioDerivedSafetyClass('audio.session.seek')).toBe('none')
    expect(audioDerivedSafetyClass('audio.session.advance')).toBe('none')
    expect(audioDerivedSafetyClass('audio.output.unmute')).toBe('none')
  })
})

describe('macroUsagesForAction', () => {
  it('reports the macros and 1-based step numbers that reference an action', () => {
    const macros = [
      {
        payload: {
          label: 'Weather Hold',
          steps: [
            { id: 's1', action: 'other-action' } as never,
            { id: 's2', action: 'garage-speakers-mute' } as never,
            { id: 's3', action: 'other-action' } as never,
            { id: 's4', action: 'garage-speakers-mute' } as never,
          ],
        },
      },
      { payload: { label: 'Not Involved', steps: [{ id: 's1', action: 'other-action' } as never] } },
    ]
    expect(macroUsagesForAction(macros, 'garage-speakers-mute')).toEqual([{ label: 'Weather Hold', stepNumbers: [2, 4] }])
  })

  it('returns nothing for an action no macro references', () => {
    const macros = [{ payload: { label: 'Weather Hold', steps: [{ id: 's1', action: 'other-action' } as never] } }]
    expect(macroUsagesForAction(macros, 'unused-action')).toEqual([])
  })
})

describe('formatBytes', () => {
  it('reports a small count in bytes and larger ones in decimal units', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(999)).toBe('999 B')
    expect(formatBytes(1000)).toBe('1.0 kB')
    expect(formatBytes(30_100_000)).toBe('30.1 MB')
    expect(formatBytes(1_800_000_000)).toBe('1.8 GB')
  })
})

describe('hashLabel', () => {
  it('shortens a hash and strips a sha256 prefix', () => {
    expect(hashLabel('sha256:b1e7c0a7b6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a0b9c8d7e6f5a4b3c2d1e035')).toBe('b1e7…35')
    expect(hashLabel('abcd')).toBe('abcd')
  })
})

function asset(sequence: string, current = true) {
  return { sequence, current } as never
}

describe('cueAssetMissing', () => {
  it('is false for a cue with no audio output', () => {
    expect(cueAssetMissing({}, [asset('house-preshow-loop')])).toBe(false)
  })

  it('is false when the audio asset is among the current assets', () => {
    expect(cueAssetMissing({ audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } as never, [asset('house-preshow-loop')])).toBe(false)
  })

  it('is true when the audio asset is not among the current assets', () => {
    expect(cueAssetMissing({ audio: { asset: 'weather-delay', startOffsetMillis: 0 } } as never, [asset('house-preshow-loop')])).toBe(true)
  })

  it('is true when the only matching asset is superseded, not current', () => {
    expect(cueAssetMissing({ audio: { asset: 'weather-delay', startOffsetMillis: 0 } } as never, [asset('weather-delay', false)])).toBe(true)
  })
})

describe('cueRows asset-missing signal', () => {
  it('flags an announcement cue whose audio asset is not in the show’s current assets', () => {
    const cues = [
      {
        id: 'cue-1',
        revision: 1,
        updatedAt: '2026-08-30T18:22:00Z',
        payload: {
          name: 'Weather Delay Notice',
          outputs: { audio: { asset: 'weather-delay', startOffsetMillis: 0 }, announcement: { policy: 'duck', duckGainDb: -12, fadeMillis: 400 } },
        },
      } as never,
    ]
    const rows = cueRows(cues, [], [asset('house-preshow-loop')])
    expect(rows[0]?.assetMissing).toBe(true)
  })

  it('does not flag a cue whose audio asset is present', () => {
    const cues = [
      {
        id: 'cue-1',
        revision: 1,
        updatedAt: '2026-08-30T18:22:00Z',
        payload: { name: 'House Preshow Loop', outputs: { audio: { asset: 'house-preshow-loop', startOffsetMillis: 0 } } },
      } as never,
    ]
    const rows = cueRows(cues, [], [asset('house-preshow-loop')])
    expect(rows[0]?.assetMissing).toBe(false)
  })
})

describe('cueActivationSummary', () => {
  const empty: CueActivationDraft = { render: null, audio: null, ltc: null, announcement: null, ltcFps: null }

  it('asks for an output when nothing is picked yet', () => {
    expect(cueActivationSummary(empty)).toBe('Pick at least one output to see what this cue will do.')
  })

  it('narrates a single audio-plus-announcement cue matching the mock', () => {
    const draft: CueActivationDraft = {
      render: null,
      audio: { asset: 'thank-you.wav', startOffsetMillis: 0, targets: [] },
      ltc: null,
      announcement: { policy: 'duck', duckGainDb: -18, fadeMillis: 400, targets: [] },
      ltcFps: null,
    }
    expect(cueActivationSummary(draft)).toBe(
      'On activation this cue will play thank-you.wav, duck the background bed to -18 dB over 400 ms, and leave FPP untouched.',
    )
  })

  it('states a positive start offset as timecode and a target node as facts', () => {
    const draft: CueActivationDraft = {
      render: null,
      audio: { asset: 'carol-bells.wav', startOffsetMillis: 250, targets: ['node-a'] },
      ltc: null,
      announcement: null,
      ltcFps: 30,
    }
    expect(cueActivationSummary(draft)).toBe('On activation this cue will play carol-bells.wav at 00:00:00.08 on node-a and leave FPP untouched.')
  })

  it('joins several target nodes as a fact', () => {
    const draft: CueActivationDraft = {
      render: null,
      audio: { asset: 'carol-bells.wav', startOffsetMillis: 0, targets: ['node-a', 'node-b'] },
      ltc: null,
      announcement: null,
      ltcFps: null,
    }
    expect(cueActivationSummary(draft)).toBe('On activation this cue will play carol-bells.wav on node-a, node-b and leave FPP untouched.')
  })

  it('narrates render, audio, and ltc together without the "leave FPP untouched" fact', () => {
    const draft: CueActivationDraft = {
      render: { sequence: 'wizards-winter' },
      audio: { asset: 'wizards-winter.wav', startOffsetMillis: 0, targets: [] },
      ltc: { startOffsetMillis: 0, target: '' },
      announcement: null,
      ltcFps: null,
    }
    expect(cueActivationSummary(draft)).toBe(
      'On activation this cue will render sequence wizards-winter, play wizards-winter.wav, and emit LTC from 00:00:00.',
    )
  })

  it('states an unnamed sequence and an unselected asset literally, never inventing a value', () => {
    const draft: CueActivationDraft = {
      render: { sequence: '' },
      audio: { asset: '', startOffsetMillis: 0, targets: [] },
      ltc: null,
      announcement: null,
      ltcFps: null,
    }
    expect(cueActivationSummary(draft)).toBe('On activation this cue will render an unnamed sequence and play an unselected asset.')
  })
})

describe('ADR-049 decision 10: the show names its audio nodes once', () => {
  it('resolves the installation default to the one node reporting an ltcChannel, among several nodes', () => {
    const nodes = [
      { id: 'node-a', label: 'a', programChannels: [1], currentRevision: 1, updatedAt: '' },
      { id: 'node-b', label: 'b', programChannels: [1], ltcChannel: 2, currentRevision: 1, updatedAt: '' },
    ]
    expect(installationDefaultAudioNode(nodes)).toBe('node-b')
  })

  it('resolves the installation default to the sole node when none holds the program+ltc role', () => {
    const nodes = [{ id: 'node-a', label: 'a', programChannels: [1], currentRevision: 1, updatedAt: '' }]
    expect(installationDefaultAudioNode(nodes)).toBe('node-a')
  })

  it('resolves no default when more than one node exists and none reports an ltcChannel', () => {
    const nodes = [
      { id: 'node-a', label: 'a', programChannels: [1], currentRevision: 1, updatedAt: '' },
      { id: 'node-b', label: 'b', programChannels: [1], currentRevision: 1, updatedAt: '' },
    ]
    expect(installationDefaultAudioNode(nodes)).toBeNull()
  })

  it('resolves to the explicit list first, when present and non-empty', () => {
    expect(resolveAudioNodes({ explicitList: ['x'], showAudioNodes: ['a', 'b'], excludeNodes: ['a'], defaultNodeId: 'a' })).toEqual({
      nodes: ['x'],
      from: 'explicit',
    })
  })

  it('resolves to the show list minus excludeNodes, when the explicit list is empty', () => {
    expect(resolveAudioNodes({ explicitList: [], showAudioNodes: ['a', 'b'], excludeNodes: ['b'], defaultNodeId: null })).toEqual({
      nodes: ['a'],
      from: 'show',
    })
  })

  it('resolves to the installation default when the show has no audio nodes', () => {
    expect(resolveAudioNodes({ explicitList: [], showAudioNodes: [], excludeNodes: [], defaultNodeId: 'a' })).toEqual({
      nodes: ['a'],
      from: 'default',
    })
    expect(resolveAudioNodes({ explicitList: [], showAudioNodes: [], excludeNodes: [], defaultNodeId: null })).toEqual({
      nodes: [],
      from: 'default',
    })
  })

  it('states the resolved nodes and where they came from', () => {
    expect(resolvedNodesFact({ nodes: ['node-01', 'pi-audio-01'], from: 'show' }, 'this cue')).toBe('Plays on node-01, pi-audio-01 (from the show).')
    expect(resolvedNodesFact({ nodes: ['node-01'], from: 'explicit' }, 'this cue')).toBe("Plays on node-01 (this cue's own list).")
    expect(resolvedNodesFact({ nodes: [], from: 'default' }, 'this bed')).toBe('Plays on no node (installation default).')
  })

  it('refuses an excluded id not in the show’s own list', () => {
    expect(excludeNodesError(['a', 'b'], ['x'])).toBe("x is not in the show's audio nodes.")
  })

  it('refuses excluding every node in the show’s own list', () => {
    expect(excludeNodesError(['a', 'b'], ['a', 'b'])).toBe('Excluding every node in the show list leaves nothing to play on.')
  })

  it('allows a partial exclude of the show’s own list', () => {
    expect(excludeNodesError(['a', 'b'], ['a'])).toBeNull()
  })

  it('refuses excludeNodes alongside an explicit list on the same object', () => {
    expect(explicitListExcludeConflictError(['a'], ['b'])).toMatch(/Exclude has no effect/)
    expect(explicitListExcludeConflictError(['a'], [])).toBeNull()
    expect(explicitListExcludeConflictError([], ['b'])).toBeNull()
  })
})

describe('surfaceRenderStatus', () => {
  function nodeWithRenderEntries(entries: readonly unknown[]): Node {
    return { nodeId: 'render-01', label: 'Render node', render: entries } as unknown as Node
  }

  it('shows "Held black" for a running pipeline whose output mode is blackout, never "unclaimed"', () => {
    const node = nodeWithRenderEntries([
      { resource: { kind: 'surface', id: 'surface-1' }, signal: 'surface.pipeline.state', state: 'current', value: 'running', observedAt: '2026-09-21T00:00:00Z' },
      { resource: { kind: 'surface', id: 'surface-1' }, signal: 'surface.output.mode', state: 'current', value: 'blackout', observedAt: '2026-09-21T00:00:00Z' },
    ])
    const status = surfaceRenderStatus([node], 'render-01', 'surface-1', '2026-09-21T00:00:01Z')
    expect(status.label).toBe('Held black')
    expect(status.detail).toBe('Returns with the next cue.')
    expect(status.unclaimed).toBe(false)
  })

  it('still shows the ordinary running label when the output mode is content, not blackout', () => {
    const node = nodeWithRenderEntries([
      { resource: { kind: 'surface', id: 'surface-1' }, signal: 'surface.pipeline.state', state: 'current', value: 'running', observedAt: '2026-09-21T00:00:00Z' },
      { resource: { kind: 'surface', id: 'surface-1' }, signal: 'surface.output.mode', state: 'current', value: 'content', observedAt: '2026-09-21T00:00:00Z' },
    ])
    const status = surfaceRenderStatus([node], 'render-01', 'surface-1', '2026-09-21T00:00:01Z')
    expect(status.label).toBe('Drawing')
    expect(status.unclaimed).toBe(false)
  })

  it.each(['failed', 'stopped'])('shows a freshly reported %s surface as bad, with its reason and the redeploy', (value) => {
    const node = nodeWithRenderEntries([
      { resource: { kind: 'surface', id: 'surface-1' }, signal: 'surface.pipeline.state', state: 'current', value, observedAt: '2026-09-21T00:00:00Z' },
      { resource: { kind: 'surface', id: 'surface-1' }, signal: 'surface.pipeline.reason', state: 'current', value: 'It was cleared.', observedAt: '2026-09-21T00:00:00Z' },
    ])
    expect(surfaceRenderStatus([node], 'render-01', 'surface-1', '2026-09-21T00:00:01Z')).toMatchObject({ tone: 'bad', label: value, detail: 'It was cleared.', needsRedeploy: true, unclaimed: false })
  })
})

describe('channelSpans', () => {
  const surf = (id: string, node: string, startChannel: number, channelCount: number) => ({ id, label: id, node, startChannel, channelCount })

  it('flags a nested range even when another range sorts between the two', () => {
    const { overlapping } = channelSpans([surf('wide', 'a', 1, 1000), surf('gap', 'a', 20, 5), surf('inner', 'a', 30, 11)])
    expect([...overlapping].sort()).toEqual(['gap', 'inner', 'wide'])
  })

  it('does not flag the same range on two different nodes', () => {
    const { overlapping, spans } = channelSpans([surf('one', 'a', 1, 100), surf('two', 'b', 1, 100)])
    expect(overlapping.size).toBe(0)
    expect(spans).toHaveLength(2)
  })

  it('does not flag ranges that touch without sharing a channel', () => {
    const { overlapping } = channelSpans([surf('one', 'a', 1, 100), surf('two', 'a', 101, 100)])
    expect(overlapping.size).toBe(0)
  })
})

describe('nodesWithoutAnnouncement', () => {
  it('is empty when both lists are equal', () => {
    expect(nodesWithoutAnnouncement({ hasAnnouncement: true, audioNodes: ['a', 'b'], announcementNodes: ['b', 'a'] })).toEqual([])
  })
  it('names the audio nodes missing from the announcement list', () => {
    expect(nodesWithoutAnnouncement({ hasAnnouncement: true, audioNodes: ['a', 'b', 'c'], announcementNodes: ['a'] })).toEqual(['b', 'c'])
  })
  it('names the extra audio node when the announcement resolves to the default node alone', () => {
    expect(nodesWithoutAnnouncement({ hasAnnouncement: true, audioNodes: ['main', 'second'], announcementNodes: ['main'] })).toEqual(['second'])
  })
  it('is empty when the cue has no announcement', () => {
    expect(nodesWithoutAnnouncement({ hasAnnouncement: false, audioNodes: ['a', 'b'], announcementNodes: [] })).toEqual([])
  })
  it('is empty when there are no audio nodes', () => {
    expect(nodesWithoutAnnouncement({ hasAnnouncement: true, audioNodes: [], announcementNodes: ['a'] })).toEqual([])
  })
  it('ignores announcement nodes that are not audio nodes', () => {
    expect(nodesWithoutAnnouncement({ hasAnnouncement: true, audioNodes: ['a'], announcementNodes: ['a', 'z'] })).toEqual([])
  })
})

describe('audioOnlyNodesWarning', () => {
  it('names one node with singular verbs', () => {
    expect(audioOnlyNodesWarning(['node-b'])).toEqual({
      headline: 'node-b will play this as show audio and stops the audio already playing.',
      explanation: 'Add node-b to the announcement nodes to play it over that audio.',
    })
  })
  it('joins several nodes with and and says them', () => {
    expect(audioOnlyNodesWarning(['a', 'b', 'c'])).toEqual({
      headline: 'a, b and c will play this as show audio and stop the audio already playing.',
      explanation: 'Add them to the announcement nodes to play it over that audio.',
    })
  })
})

describe('showDeclaredNodes', () => {
  const cue = (outputs: Record<string, unknown>) => ({ payload: { outputs } }) as never
  const base = { surfaces: [], showAudioNodes: [] as string[], defaultNodeId: null as string | null }

  it('includes the installation default node for a cue that names no target and a show with no audio nodes', () => {
    expect(showDeclaredNodes({ ...base, defaultNodeId: 'node-a', cues: [cue({ audio: { asset: 'a.wav' } })] })).toEqual(['node-a'])
  })

  it('includes LTC targets and honours a cue exclusion from the show list', () => {
    const cues = [cue({ audio: { asset: 'a.wav', excludeNodes: ['node-b'] }, ltc: { target: 'node-c' } })]
    expect(showDeclaredNodes({ ...base, showAudioNodes: ['node-a', 'node-b'], cues })).toEqual(['node-a', 'node-b', 'node-c'])
  })

  it('names no node when nothing declares one and there is no default', () => {
    expect(showDeclaredNodes({ ...base, cues: [cue({ audio: { asset: 'a.wav' } })] })).toEqual([])
  })
})

describe('playlist readiness status', () => {
  it('counts warnings in the label and turns amber, so green means nothing to read', () => {
    expect([readyLabel(0), readinessTone(true, 0)]).toEqual(['Ready', 'good'])
    expect([readyLabel(1), readinessTone(true, 1)]).toEqual(['Ready, 1 warning', 'warn'])
    expect([readyLabel(4), readinessTone(true, 4)]).toEqual(['Ready, 4 warnings', 'warn'])
    expect(readinessTone(false, 2)).toBe('bad')
  })
})
