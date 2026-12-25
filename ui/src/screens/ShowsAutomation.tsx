import { useEffect, useState } from 'react'
import { useParams } from 'react-router-dom'
import {
  ApiError,
  deleteShowAction,
  deleteShowMacro,
  getMacroRun,
  getActionBinding,
  getShowAction,
  getShowActionRevisions,
  getShowMacro,
  getShowMacroRevisions,
  getResolumeComposition,
  invokeAction,
  listAssets,
  listConfigObjects,
  listFPPPlaylistDefinitions,
  listMacroRuns,
  listObservations,
  listResolumeActions,
  putShowAction,
  putShowMacro,
  readActionTargetExcludeNodes,
  submitMacroRun,
  type ActionBinding,
  type ActionInvocationResult,
  type Asset,
  type AudioNodeSummary,
  type FPPPlaylistDefinitionMetadata,
  type ObservationEntry,
  type ConfigShowAction,
  type ConfigShowActionMQTTExpect,
  type ConfigShowActionTarget,
  type ConfigShowMacro,
  type ConfigShowMacroLocalFallback,
  type ConfigShowMacroStep,
  type MacroRun,
  type MacroRunSummary,
  type ResolumeAction,
  type ResolumeCompositionResponse,
  type ShowActionConfigResponse,
  type ShowMacroConfigResponse,
} from '../api'
import { AttentionRow, BlankingPlate, Button, ButtonRow, Choice, DeletePanel, Field, Input, Panes, ReorderButtons, RevisionHistory, RuledStrip, Section, Segmented, Select, SelectableRow, StatusPair, Table, TableWrap, Textarea } from '../kit'
import type { Tone } from '../kit'
import { useModelContext } from '../app/ModelContext'
import { describeApiError, evaluateAnyScope, evaluateScope } from '../domain/session'
import { guardedCreate, guardedSave, type SaveOutcome } from '../domain/save'
import { formatClock } from '../domain/time'
import { randomUUIDv4 } from '../api/uuid'
import { StaleWriteStrip } from './StaleWrite'
import { fetchActionBindings, fetchShowActions, fetchShowContents, fetchShowMacros } from './showsData'
import { clipOptions, columnOptions, deckOptions, layerOptions, selectedClip } from './resolumeRefOptions'
import { AudioNodesResolutionField, useShowAudioNodes, type ShowAudioNodesState } from './audioNodesField'
import {
  actionIntegrationLabel,
  actionTargetSummary,
  audioDerivedSafetyClass,
  bindingLabel,
  bindingsByAction,
  bindingTone,
  excludeNodesError,
  explicitListExcludeConflictError,
  fppDerivedSafetyClass,
  lastRunForMacro,
  macroBindingSummary,
  macroUsagesForAction,
  macrosUsingAction,
  resolumeDerivedSafetyClass,
  slugify,
  type SafetyClass,
} from './showsModel'
import { BrokerField, useIntegrationBrokers } from './brokerField'
import { KnownOrNewField, KnownValueField, type KnownValues } from './knownValueField'
import { audioSessionOptions, fppPlaylistNames } from './liveControlModel'

type ListState =
  | { kind: 'loading' }
  | { kind: 'loaded'; macros: ShowMacroConfigResponse[]; actions: ShowActionConfigResponse[]; bindings: ActionBinding[]; bindingsCheckedAt: string }
  | { kind: 'failed'; reason: string }

function useAutomation(showId: string): { state: ListState; reload: () => void; upsertMacro: (r: ShowMacroConfigResponse) => void; recheckBindings: () => void } {
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<ListState>({ kind: 'loading' })

  useEffect(() => {
    let cancelled = false
    setState({ kind: 'loading' })
    fetchShowContents(showId)
      .then(async (contents) => {
        const [macros, actions, bindings] = await Promise.all([
          fetchShowMacros(contents.macros),
          fetchShowActions(contents.actions),
          fetchActionBindings(showId),
        ])
        if (!cancelled) setState({ kind: 'loaded', macros, actions, bindings, bindingsCheckedAt: new Date().toISOString() })
      })
      .catch((err: unknown) => {
        if (!cancelled) setState({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [showId, attempt])

  const upsertMacro = (response: ShowMacroConfigResponse) => {
    setState((prev) => {
      if (prev.kind !== 'loaded') return prev
      const known = prev.macros.some((m) => m.id === response.id)
      return { ...prev, macros: known ? prev.macros.map((m) => (m.id === response.id ? response : m)) : [...prev.macros, response] }
    })
  }

  const recheckBindings = () => {
    fetchActionBindings(showId).then((bindings) => {
      setState((prev) => (prev.kind === 'loaded' ? { ...prev, bindings, bindingsCheckedAt: new Date().toISOString() } : prev))
    })
  }

  return { state, reload: () => setAttempt((n) => n + 1), upsertMacro, recheckBindings }
}

type Aside =
  | { kind: 'none' }
  | { kind: 'step'; macroId: string; stepIndex: number }
  | { kind: 'run'; runId: string }
  | { kind: 'action-draft' }
  | { kind: 'action-edit'; actionId: string }
  | { kind: 'macro-draft' }

/** A macro's steps as locally edited, not yet saved. Add, remove and reorder mutate this; the aside's own step fields and Save read it. */
type MacroDraft = {
  macroId: string
  steps: ConfigShowMacroStep[]
}

function freshMacroStep(): ConfigShowMacroStep {
  return { id: randomUUIDv4(), action: '', onFailure: 'continue', onUnconfirmed: 'continue', localFallback: { class: 'none', reason: '' } }
}

const KIND_FILTERS: readonly { value: 'all' | ConfigShowActionTarget['integration']; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'fpp', label: 'FPP' },
  { value: 'mqtt', label: 'MQTT' },
  { value: 'resolume', label: 'Resolume' },
  { value: 'audio', label: 'Audio' },
]

export function ShowsAutomation() {
  const { id: showId = '' } = useParams<{ id: string }>()
  const model = useModelContext()
  const { state, reload, upsertMacro, recheckBindings } = useAutomation(showId)
  const [aside, setAside] = useState<Aside>({ kind: 'none' })
  const [filterText, setFilterText] = useState('')
  const [filterKind, setFilterKind] = useState<'all' | ConfigShowActionTarget['integration']>('all')
  const [macroDrafts, setMacroDrafts] = useState<Record<string, MacroDraft>>({})

  const draftFor = (macro: ShowMacroConfigResponse): MacroDraft => macroDrafts[macro.id] ?? { macroId: macro.id, steps: macro.payload.steps.slice() }

  const withDraftSteps = (macro: ShowMacroConfigResponse, steps: ConfigShowMacroStep[]) => {
    setMacroDrafts((prev) => ({ ...prev, [macro.id]: { macroId: macro.id, steps } }))
  }

  const addStep = (macro: ShowMacroConfigResponse) => {
    const base = draftFor(macro)
    if (base.steps.length >= 32) return
    const steps = [...base.steps, freshMacroStep()]
    withDraftSteps(macro, steps)
    setAside({ kind: 'step', macroId: macro.id, stepIndex: steps.length - 1 })
  }

  const removeStep = (macro: ShowMacroConfigResponse, index: number) => {
    const base = draftFor(macro)
    if (base.steps.length <= 1) return
    const steps = base.steps.filter((_, i) => i !== index)
    withDraftSteps(macro, steps)
    setAside((prev) => {
      if (prev.kind !== 'step' || prev.macroId !== macro.id) return prev
      if (prev.stepIndex === index) return { kind: 'none' }
      if (prev.stepIndex > index) return { ...prev, stepIndex: prev.stepIndex - 1 }
      return prev
    })
  }

  const moveStepTo = (macro: ShowMacroConfigResponse, from: number, to: number) => {
    const base = draftFor(macro)
    if (to < 0 || to >= base.steps.length || to === from) return
    const steps = base.steps.slice()
    const moved = steps[from]
    if (moved === undefined) return
    steps.splice(from, 1)
    steps.splice(to, 0, moved)
    withDraftSteps(macro, steps)
    setAside((prev) => {
      if (prev.kind !== 'step' || prev.macroId !== macro.id) return prev
      if (prev.stepIndex === from) return { ...prev, stepIndex: to }
      if (from < to && prev.stepIndex > from && prev.stepIndex <= to) return { ...prev, stepIndex: prev.stepIndex - 1 }
      if (from > to && prev.stepIndex >= to && prev.stepIndex < from) return { ...prev, stepIndex: prev.stepIndex + 1 }
      return prev
    })
  }

  const moveStep = (macro: ShowMacroConfigResponse, index: number, direction: -1 | 1) => moveStepTo(macro, index, index + direction)

  const clearMacroDraft = (macroId: string) => {
    setMacroDrafts((prev) => {
      if (!(macroId in prev)) return prev
      const next = { ...prev }
      delete next[macroId]
      return next
    })
  }

  if (state.kind === 'loading') {
    return (
      <Section id="au-list" title="Macros and actions">
        <RuledStrip absence="loading" label="Reading" fact="Loading macros and actions." />
      </Section>
    )
  }

  if (state.kind === 'failed') {
    return (
      <Section id="au-list" title="Macros and actions">
        <RuledStrip
          absence="failed"
          label="Read failed"
          fact={state.reason}
          detail={
            <button type="button" className="sm-linkbutton" onClick={reload}>
              Try again
            </button>
          }
        />
      </Section>
    )
  }

  const { macros, actions, bindings, bindingsCheckedAt } = state
  const bindingMap = bindingsByAction(bindings)
  const canAuthor = evaluateScope(model.session, model.sessionFetchFailed, 'config:write')
  const canRun = evaluateScope(model.session, model.sessionFetchFailed, 'show:macro:run')
  const canInvoke = evaluateScope(model.session, model.sessionFetchFailed, 'show:action:invoke')
  const viewOnly = !canAuthor.allowed && evaluateAnyScope(model.session, model.sessionFetchFailed, ['show:macro:run', 'config:write']).allowed

  const matchesText = (label: string, id: string) =>
    filterText === '' || label.toLowerCase().includes(filterText.toLowerCase()) || id.toLowerCase().includes(filterText.toLowerCase())

  const visibleMacros = macros.filter((macro) => {
    if (!matchesText(macro.payload.label, macro.id)) return false
    if (filterKind === 'all') return true
    return macro.payload.steps.some((step) => actions.find((a) => a.id === step.action)?.payload.target.integration === filterKind)
  })

  const visibleActions = actions.filter((action) => {
    if (!matchesText(action.payload.label, action.id)) return false
    if (filterKind === 'all') return true
    return action.payload.target.integration === filterKind
  })

  const inMacro = visibleActions.filter((a) => macrosUsingAction(macros, a.id).length > 0)
  const notInMacro = visibleActions.filter((a) => macrosUsingAction(macros, a.id).length === 0)

  const broken = actions
    .map((a) => ({ action: a, binding: bindingMap.get(a.id) }))
    .filter(({ binding }) => binding !== undefined && binding.state !== 'ok')

  const stepAside = aside.kind === 'step' ? macros.find((m) => m.id === aside.macroId) ?? null : null
  const closeInspector = () => {
    if (aside.kind === 'step') clearMacroDraft(aside.macroId)
    setAside({ kind: 'none' })
  }
  const inspectorLabelledBy: Record<Aside['kind'], string> = {
    none: '',
    step: 'au-step-editor-heading',
    run: 'au-run-viewer-heading',
    'action-draft': 'au-action-draft-heading',
    'action-edit': 'au-action-edit-heading',
    'macro-draft': 'au-macro-draft-heading',
  }
  const inspectorWidth = aside.kind === 'step' || aside.kind === 'action-draft' || aside.kind === 'action-edit' ? 'wide' : 'content'

  return (
    <Panes
      inspectorOpen={aside.kind !== 'none'}
      onInspectorClose={closeInspector}
      inspectorLabelledBy={inspectorLabelledBy[aside.kind]}
      inspectorWidth={inspectorWidth}
    >
      <div>
        <Section
          id="au-list"
          title="Macros and actions"
          aside={
            <div className="sm-inline-row">
              <Button disabled={!canAuthor.allowed} title={canAuthor.allowed ? undefined : canAuthor.reason} onClick={() => setAside({ kind: 'action-draft' })}>
                New action
              </Button>
              <Button
                variant="primary"
                disabled={!canAuthor.allowed}
                title={canAuthor.allowed ? undefined : canAuthor.reason}
                onClick={() => setAside({ kind: 'macro-draft' })}
              >
                New macro
              </Button>
            </div>
          }
        >
          <p className="sm-small sm-muted">
            An operator fires a macro. Its actions run as steps, in order.
          </p>
          <div className="sm-inline-row sm-stack-3">
            <Input aria-label="Filter macros and actions" placeholder="Filter macros and actions…" value={filterText} onChange={(e) => setFilterText(e.target.value)} />
            <Segmented label="Filter by integration" value={filterKind} options={KIND_FILTERS} onChange={setFilterKind} />
            <Button onClick={recheckBindings}>Check bindings</Button>
          </div>
          <p className="sm-small sm-faint sm-stack-2">Bindings checked {formatClock(bindingsCheckedAt) ?? 'just now'}, by this browser.</p>

          {viewOnly && (
            <div className="sm-attn sm-stack-4">
              <span className="sm-strip__label">Run only</span>
              <div>
                <p className="sm-attn__fact">
                  You hold <span className="sm-data">show:macro:run</span>, not <span className="sm-data">config:write</span>.
                </p>
                <p className="sm-attn__detail">You can fire these and read every run; authoring is closed to you.</p>
              </div>
            </div>
          )}
        </Section>

        <Section id="au-attn" title="Needs you" aside={broken.length > 0 ? <span className="sm-small sm-muted">{broken.length} items</span> : undefined}>
          {broken.length === 0 ? (
            <BlankingPlate headingLevel={3}
              absence="empty"
              stamp="Clear"
              eyebrow="Bindings · empty"
              title="Nothing needs you"
              detail="Every action's binding checked ok, or none has been checked yet."
            />
          ) : (
            broken.map(({ action, binding }) => (
              <AttentionRow
                key={action.id}
                tone={bindingTone(binding?.state)}
                state={binding?.state === 'broken' ? 'Binding broken' : 'Binding unknown'}
                fact={
                  <>
                    <strong>{action.payload.label}</strong> {binding?.reason}
                  </>
                }
                detail={macrosUsingAction(macros, action.id).length > 0 ? `Used by ${macrosUsingAction(macros, action.id).join(', ')}.` : 'Not used by any macro in this show.'}
              />
            ))
          )}
        </Section>

        <Section id="au-macros" title="Macros" aside={<span className="sm-small sm-muted">{visibleMacros.length}</span>}>
          <p className="sm-small sm-muted">Select a step to edit it. Editing an action changes every macro that uses it.</p>
          {visibleMacros.length === 0 ? (
            <RuledStrip absence="empty" label="None" fact="No matching macros." />
          ) : (
            visibleMacros.map((macro) => {
              const draft = macroDrafts[macro.id]
              const steps = draft?.steps ?? macro.payload.steps
              const summary = macroBindingSummary(steps, bindingMap)
              const lastRun = lastRunForMacro(model.macroRuns, macro.id)
              const cardTone: Tone = summary.broken > 0 ? 'bad' : summary.unknown > 0 ? 'unknown' : 'good'
              return (
                <MacroCard
                  key={macro.id}
                  macro={macro}
                  steps={steps}
                  unsaved={draft !== undefined}
                  actions={actions}
                  bindings={bindingMap}
                  summary={summary}
                  cardTone={cardTone}
                  lastRun={lastRun}
                  canRun={canRun}
                  canAuthor={canAuthor}
                  selectedStep={aside.kind === 'step' && aside.macroId === macro.id ? aside.stepIndex : null}
                  onSelectStep={(stepIndex) => setAside({ kind: 'step', macroId: macro.id, stepIndex })}
                  onOpenRun={() => (lastRun !== null ? setAside({ kind: 'run', runId: lastRun.id }) : undefined)}
                  onAddStep={() => addStep(macro)}
                  onRemoveStep={(index) => removeStep(macro, index)}
                  onMoveStep={(index, direction) => moveStep(macro, index, direction)}
                  onReorderStep={(from, to) => moveStepTo(macro, from, to)}
                />
              )
            })
          )}
        </Section>

        <MacroHistory showId={showId} onOpenRun={(runId) => setAside({ kind: 'run', runId })} />

        <Section id="au-actions" title="Actions" aside={<span className="sm-small sm-muted">{visibleActions.length}</span>}>
          <h3 className="sm-subsection__title">
            In a macro <span className="sm-small sm-muted">· {inMacro.length}</span>
          </h3>
          <ActionTable actions={inMacro} macros={macros} bindings={bindingMap} canInvoke={canInvoke} usedByColumn onOpenAction={(id) => setAside({ kind: 'action-edit', actionId: id })} />
          <h3 className="sm-subsection__title sm-stack-4">
            Not in a macro <span className="sm-small sm-muted">· {notInMacro.length}</span>
          </h3>
          <p className="sm-small sm-muted">Fired only by a direct invoke or a cue that names it.</p>
          <ActionTable actions={notInMacro} macros={macros} bindings={bindingMap} canInvoke={canInvoke} usedByColumn={false} onOpenAction={(id) => setAside({ kind: 'action-edit', actionId: id })} />
        </Section>
      </div>

      <aside>
        {stepAside !== null && aside.kind === 'step' && (
          <StepEditor
            key={`${stepAside.id}:${aside.stepIndex}:${stepAside.revision}`}
            macro={stepAside}
            steps={draftFor(stepAside).steps}
            stepIndex={aside.stepIndex}
            actions={actions}
            bindings={bindingMap}
            canAuthor={canAuthor}
            onSaved={(response) => {
              upsertMacro(response)
              clearMacroDraft(stepAside.id)
              setAside({ kind: 'none' })
            }}
            onDeleted={() => {
              clearMacroDraft(stepAside.id)
              setAside({ kind: 'none' })
              reload()
            }}
            onCancel={() => {
              clearMacroDraft(stepAside.id)
              setAside({ kind: 'none' })
            }}
          />
        )}
        {aside.kind === 'run' && <RunViewer runId={aside.runId} onClose={() => setAside({ kind: 'none' })} />}
        {aside.kind === 'action-draft' && (
          <ActionDraft
            showId={showId}
            sessionActions={audioSessionActions(actions)}
            model={model}
            canAuthor={canAuthor}
            onCreated={() => {
              reload()
              setAside({ kind: 'none' })
            }}
            onCancel={() => setAside({ kind: 'none' })}
          />
        )}
        {aside.kind === 'action-edit' &&
          (() => {
            const editing = actions.find((a) => a.id === aside.actionId)
            if (editing === undefined) return null
            return (
              <ActionEditor
                key={`${editing.id}:${editing.revision}`}
                action={editing}
                sessionActions={audioSessionActions(actions)}
                model={model}
                canAuthor={canAuthor}
                binding={bindingMap.get(editing.id)}
                macroUsages={macroUsagesForAction(macros, editing.id)}
                onSaved={() => {
                  reload()
                  setAside({ kind: 'none' })
                }}
                onDeleted={() => {
                  reload()
                  setAside({ kind: 'none' })
                }}
                onCancel={() => setAside({ kind: 'none' })}
                onReloadAfterStale={() => {
                  reload()
                  setAside({ kind: 'none' })
                }}
              />
            )
          })()}
        {aside.kind === 'macro-draft' && (
          <MacroDraft
            showId={showId}
            actions={actions}
            model={model}
            canAuthor={canAuthor}
            onCreated={(response) => {
              upsertMacro(response)
              setAside({ kind: 'step', macroId: response.id, stepIndex: 0 })
            }}
            onCancel={() => setAside({ kind: 'none' })}
          />
        )}
      </aside>
    </Panes>
  )
}

function MacroHistory({ showId, onOpenRun }: { showId: string; onOpenRun: (runId: string) => void }) {
  const [state, setState] = useState<{ kind: 'loading' } | { kind: 'loaded'; runs: MacroRunSummary[] } | { kind: 'failed'; reason: string }>({ kind: 'loading' })
  useEffect(() => { let cancelled = false; listMacroRuns({ limit: 20 }).then((response) => { if (!cancelled) setState({ kind: 'loaded', runs: response.runs.filter((run) => run.show === showId) }) }).catch((err: unknown) => { if (!cancelled) setState({ kind: 'failed', reason: describeApiError(err) }) }); return () => { cancelled = true } }, [showId])
  return <Section id="au-history" title="Recent macro runs" aside={<span className="sm-small sm-muted">Coordinator history</span>}>{state.kind === 'loading' ? <RuledStrip absence="loading" label="Reading" fact="Reading recent macro runs." /> : state.kind === 'failed' ? <RuledStrip absence="failed" label="Read failed" fact={state.reason} /> : state.runs.length === 0 ? <RuledStrip absence="empty" label="None" fact="No macro runs are retained for this show." /> : <TableWrap label="Recent macro runs, scrollable"><Table minWidth={596}><thead><tr><th>Macro</th><th>Started</th><th>State</th></tr></thead><tbody>{state.runs.map((run) => <SelectableRow key={run.id} onActivate={() => onOpenRun(run.id)} ariaLabel={`View run for ${run.macroObjectId}`}><td className="sm-data"><strong>{run.macroObjectId}</strong></td><td>{formatClock(run.createdAt) ?? 'unrecorded'}</td><td><StatusPair tone={run.state === 'running' ? 'pending' : run.completed === true ? 'good' : 'unknown'} label={run.state === 'running' ? 'Running' : run.completed === true ? 'Completed' : 'Not completed'} /></td></SelectableRow>)}</tbody></Table></TableWrap>}</Section>
}

function MacroCard({
  macro,
  steps,
  unsaved,
  actions,
  bindings,
  summary,
  cardTone,
  lastRun,
  canRun,
  canAuthor,
  selectedStep,
  onSelectStep,
  onOpenRun,
  onAddStep,
  onRemoveStep,
  onMoveStep,
  onReorderStep,
}: {
  macro: ShowMacroConfigResponse
  steps: readonly ConfigShowMacroStep[]
  unsaved: boolean
  actions: readonly ShowActionConfigResponse[]
  bindings: ReadonlyMap<string, ActionBinding>
  summary: { ok: number; broken: number; unknown: number; total: number }
  cardTone: Tone
  lastRun: ReturnType<typeof lastRunForMacro>
  canRun: { allowed: boolean; reason?: string }
  canAuthor: { allowed: boolean; reason?: string }
  selectedStep: number | null
  onSelectStep: (index: number) => void
  onOpenRun: () => void
  onAddStep: () => void
  onRemoveStep: (index: number) => void
  onMoveStep: (index: number, direction: -1 | 1) => void
  onReorderStep: (from: number, to: number) => void
}) {
  const [runOutcome, setRunOutcome] = useState<{ tone: Tone; detail: string } | null>(null)
  const [running, setRunning] = useState(false)
  const [dragIndex, setDragIndex] = useState<number | null>(null)

  const run = () => {
    setRunning(true)
    setRunOutcome(null)
    submitMacroRun(macro.id)
      .then((resp) => setRunOutcome({ tone: 'good', detail: resp.replay ? 'Replayed an in-flight submission with the same key.' : 'Accepted. Steps report their own outcomes.' }))
      .catch((err: unknown) => setRunOutcome({ tone: 'bad', detail: describeApiError(err) }))
      .finally(() => setRunning(false))
  }

  return (
    <div className="sm-panel sm-stack-4">
      <div className="sm-section__head">
        <div>
          <h3 className="sm-subsection__title">{macro.payload.label}</h3>
          <p className="sm-data sm-small sm-faint">
            {macro.id} · revision {macro.revision} · {steps.length} {steps.length === 1 ? 'step' : 'steps'}
          </p>
        </div>
        <div className="sm-inline-row">
          <StatusPair
            tone={cardTone}
            label={summary.broken > 0 ? `Step binding broken` : summary.unknown > 0 ? 'Bindings not fully checked' : `${summary.ok} of ${summary.total} bindings ok`}
          />
          <Button size="gloved" onClick={run} disabled={running || !canRun.allowed} title={canRun.allowed ? undefined : canRun.reason}>
            {running ? 'Running…' : 'Run'}
          </Button>
        </div>
      </div>
      {macro.payload.description !== '' && <p className="sm-small sm-muted">{macro.payload.description}</p>}

      <ol className="sm-plain-list sm-data">
        {steps.map((step, index) => {
          const action = actions.find((a) => a.id === step.action)
          const binding = bindings.get(step.action)
          const moveUpReason = index === 0 ? 'Already first.' : undefined
          const moveDownReason = index === steps.length - 1 ? 'Already last.' : undefined
          const removeReason = steps.length <= 1 ? 'A macro needs at least one step.' : undefined
          return (
            <li
              key={step.id}
              aria-current={selectedStep === index ? 'true' : undefined}
              className={`sm-step-row${selectedStep === index ? ' sm-table__row--current' : ''}`}
              draggable
              onDragStart={() => setDragIndex(index)}
              onDragOver={(e) => e.preventDefault()}
              onDrop={() => {
                if (dragIndex !== null) onReorderStep(dragIndex, index)
                setDragIndex(null)
              }}
              onDragEnd={() => setDragIndex(null)}
              onClick={(e) => {
                if ((e.target as Element).closest('button, .sm-handle')) return
                onSelectStep(index)
              }}
            >
              <span className="sm-handle" aria-hidden="true">
                ⠿
              </span>
              <div className="sm-step-row__meta">
                <button type="button" className="sm-linkbutton" onClick={() => onSelectStep(index)} aria-pressed={selectedStep === index}>
                  {index + 1}. {step.action === '' ? 'New step' : (action?.payload.label ?? step.action)}
                </button>
                <span className="sm-small sm-faint">{step.id}</span>
                {selectedStep === index && <span className="sm-viewing">Editing</span>}
                {action !== undefined && <span className="sm-chip">{actionIntegrationLabel(action.payload.target.integration)}</span>}
                <StatusPair tone={bindingTone(binding?.state)} label={bindingLabel(binding?.state)} />
                {step.onFailure === 'abort' && <span className="sm-small sm-muted">Aborts the rest if it fails.</span>}
              </div>
              <ReorderButtons
                itemLabel={`step ${index + 1}`}
                onMoveUp={() => onMoveStep(index, -1)}
                onMoveDown={() => onMoveStep(index, 1)}
                onRemove={() => onRemoveStep(index)}
                moveUpReason={!canAuthor.allowed ? canAuthor.reason : moveUpReason}
                moveDownReason={!canAuthor.allowed ? canAuthor.reason : moveDownReason}
                removeReason={!canAuthor.allowed ? canAuthor.reason : removeReason}
              />
            </li>
          )
        })}
      </ol>
      <p className="sm-section__footnote">Drag to reorder.</p>
      <ButtonRow>
        <Button
          onClick={onAddStep}
          disabled={!canAuthor.allowed || steps.length >= 32}
          title={!canAuthor.allowed ? canAuthor.reason : steps.length >= 32 ? 'A macro holds at most 32 steps.' : undefined}
        >
          Add step
        </Button>
      </ButtonRow>
      {unsaved && <p className="sm-small sm-muted">Unsaved macro changes.</p>}

      <p className="sm-section__footnote">
        {lastRun === null ? (
          'Never run.'
        ) : (
          <>
            Last run <span className="sm-data">{formatClock(lastRun.createdAt) ?? 'at an unrecorded time'}</span> by {lastRun.issuerPrincipalName}{' '}
            <span className="sm-data sm-small">{lastRun.trigger}</span> ·{' '}
            {lastRun.state === 'running' ? (
              <StatusPair tone="pending" label="Running" />
            ) : (
              <>
                <StatusPair tone={lastRun.completed === true ? 'good' : 'unknown'} label={lastRun.completed === true ? 'Completed' : 'Not completed'} />{' '}
                <StatusPair tone={lastRun.confirmed === true ? 'good' : 'warn'} label={lastRun.confirmed === true ? 'Confirmed' : 'Not confirmed'} />
              </>
            )}{' '}
            <button type="button" className="sm-linkbutton" onClick={onOpenRun}>
              Run detail
            </button>
          </>
        )}
      </p>
      {runOutcome !== null && <RuledStrip absence={runOutcome.tone === 'good' ? 'empty' : 'failed'} label={runOutcome.tone === 'good' ? 'Accepted' : 'Refused'} fact={runOutcome.detail} />}
    </div>
  )
}

function ActionTable({
  actions,
  macros,
  bindings,
  canInvoke,
  usedByColumn,
  onOpenAction,
}: {
  actions: readonly ShowActionConfigResponse[]
  macros: readonly ShowMacroConfigResponse[]
  bindings: ReadonlyMap<string, ActionBinding>
  canInvoke: { allowed: boolean; reason?: string }
  usedByColumn: boolean
  onOpenAction: (actionId: string) => void
}) {
  return (
    <TableWrap label={usedByColumn ? 'Actions used by a macro, scrollable' : 'Actions not used by any macro, scrollable'}>
      <Table minWidth={596}>
        <thead>
          <tr>
            <th scope="col">Action</th>
            <th scope="col">Kind</th>
            {usedByColumn ? <th scope="col">Used by</th> : <th scope="col">Invoke</th>}
            <th scope="col">Binding</th>
          </tr>
        </thead>
        <tbody>
          {actions.length === 0 ? (
            <tr>
              <td colSpan={4}>
                <RuledStrip absence="empty" label="None" fact="No matching actions." />
              </td>
            </tr>
          ) : (
            actions.map((action) => {
              const binding = bindings.get(action.id)
              return (
                <SelectableRow key={action.id} onActivate={() => onOpenAction(action.id)} ariaLabel={`Edit ${action.payload.label}`}>
                  <td>
                    <strong>{action.payload.label}</strong>
                    <br />
                    <span className="sm-data sm-small sm-faint">
                      {actionTargetSummary(action.payload.target)} · {action.id}
                    </span>
                  </td>
                  <td>
                    <span className="sm-chip">{actionIntegrationLabel(action.payload.target.integration)}</span>
                  </td>
                  {usedByColumn ? (
                    <td className="sm-small sm-muted">{macrosUsingAction(macros, action.id).join(', ')}</td>
                  ) : (
                    <td>
                      <InvokeButton actionId={action.id} binding={binding} canInvoke={canInvoke} />
                    </td>
                  )}
                  <td className="sm-table__wrap"><BindingRecheck actionId={action.id} binding={binding} /></td>
                </SelectableRow>
              )
            })
          )}
        </tbody>
      </Table>
    </TableWrap>
  )
}

function BindingRecheck({ actionId, binding }: { actionId: string; binding: ActionBinding | undefined }) {
  const [fresh, setFresh] = useState<ActionBinding | null>(null)
  const [error, setError] = useState<string | null>(null)
  const current = fresh ?? binding
  return <><StatusPair tone={bindingTone(current?.state)} label={bindingLabel(current?.state)} />{current !== undefined && current.state !== 'ok' && <><br /><span className="sm-small sm-faint">{current.reason}</span></>}<br /><button type="button" className="sm-linkbutton" onClick={() => { setError(null); getActionBinding(actionId).then(setFresh).catch((err: unknown) => setError(describeApiError(err))) }}>Recheck this action</button>{error !== null && <span className="sm-small sm-faint"> {error}</span>}</>
}

function InvokeButton({ actionId, binding, canInvoke }: { actionId: string; binding: ActionBinding | undefined; canInvoke: { allowed: boolean; reason?: string } }) {
  const [state, setState] = useState<{ tone: Tone; detail: string } | null>(null)
  const [invoking, setInvoking] = useState(false)

  let reason: string | undefined
  if (!canInvoke.allowed) reason = canInvoke.reason
  else if (binding?.state === 'broken') reason = `Binding broken: ${binding.reason}`
  else if (binding?.state === 'unknown') reason = binding.reason

  const invoke = () => {
    setInvoking(true)
    setState(null)
    invokeAction(actionId)
      .then((result: ActionInvocationResult) => setState({ tone: outcomeTone(result.outcome), detail: result.outcomeReason }))
      .catch((err: unknown) => setState({ tone: 'bad', detail: describeApiError(err) }))
      .finally(() => setInvoking(false))
  }

  return (
    <>
      <Button size="compact" onClick={invoke} disabled={invoking || reason !== undefined} title={reason}>
        {invoking ? 'Invoking…' : 'Invoke'}
      </Button>
      {state !== null && (
        <>
          <br />
          <StatusPair tone={state.tone} label={state.detail} />
        </>
      )}
    </>
  )
}

function outcomeTone(outcome: ActionInvocationResult['outcome']): Tone {
  if (outcome === 'confirmed') return 'good'
  if (outcome === 'unconfirmed' || outcome === 'unconfirmable') return 'warn'
  if (outcome === 'refused' || outcome === 'failed') return 'bad'
  return 'pending'
}

function stepOutcomeTone(outcome: MacroRun['steps'][number]['outcome'], state: MacroRun['steps'][number]['state']): Tone {
  if (outcome === 'confirmed') return 'good'
  if (outcome === 'unconfirmed' || outcome === 'unconfirmable') return 'warn'
  if (outcome === 'failed') return 'bad'
  if (state === 'skipped') return 'unknown'
  return 'pending'
}

const FALLBACK_OPTIONS: readonly { value: ConfigShowMacroLocalFallback['class']; label: string }[] = [
  { value: 'none', label: 'None' },
  { value: 'coordinator-required', label: 'Coordinator required' },
  { value: 'silence', label: 'Silence' },
]

/**
 * Validates the whole draft step set, not only the one being edited: a step
 * added or reordered elsewhere in the list must not be silently sent
 * incomplete. The currently edited step keeps its own specific messages so
 * an operator working on it sees exactly what is missing there; any other
 * step reports its 1-based position.
 */
function macroSaveBlockReason(
  steps: readonly ConfigShowMacroStep[],
  stepIndex: number,
  current: { actionId: string; stepId: string; fallbackReason: string },
): string | null {
  for (let i = 0; i < steps.length; i += 1) {
    if (i === stepIndex) {
      if (current.actionId.trim() === '') return 'A step needs an action.'
      if (current.stepId.trim() === '') return 'A step needs an id.'
      if (steps.some((s, j) => j !== stepIndex && s.id === current.stepId.trim())) return `The id "${current.stepId}" already names another step in this macro.`
      if (current.fallbackReason.trim() === '') return 'Say what happens while the coordinator is unreachable.'
      continue
    }
    const s = steps[i]
    if (s === undefined) continue
    if (s.action.trim() === '') return `Step ${i + 1} has no action.`
    if (s.id.trim() === '') return `Step ${i + 1} has no id.`
    if (s.localFallback.reason.trim() === '') return `Step ${i + 1} has no fallback reason.`
  }
  return null
}

function StepEditor({
  macro,
  steps,
  stepIndex,
  actions,
  bindings,
  canAuthor,
  onSaved,
  onDeleted,
  onCancel,
}: {
  macro: ShowMacroConfigResponse
  steps: readonly ConfigShowMacroStep[]
  stepIndex: number
  actions: readonly ShowActionConfigResponse[]
  bindings: ReadonlyMap<string, ActionBinding>
  canAuthor: { allowed: boolean; reason?: string }
  onSaved: (response: ShowMacroConfigResponse) => void
  onDeleted: () => void
  onCancel: () => void
}) {
  const step = steps[stepIndex]
  const [label, setLabel] = useState(macro.payload.label)
  const [description, setDescription] = useState(macro.payload.description)
  const [actionId, setActionId] = useState(step?.action ?? '')
  const [stepId, setStepId] = useState(step?.id ?? '')
  const [onFailure, setOnFailure] = useState<'abort' | 'continue'>(step?.onFailure ?? 'continue')
  const [onUnconfirmed, setOnUnconfirmed] = useState<'abort' | 'continue'>(step?.onUnconfirmed ?? 'continue')
  const [fallbackClass, setFallbackClass] = useState<ConfigShowMacroLocalFallback['class']>(step?.localFallback.class ?? 'none')
  const [fallbackReason, setFallbackReason] = useState(step?.localFallback.reason ?? '')
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [stale, setStale] = useState<Extract<SaveOutcome<ShowMacroConfigResponse>, { kind: 'stale' }> | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [deleteError, setDeleteError] = useState<string | null>(null)

  const remove = () => {
    setDeleting(true)
    setDeleteError(null)
    deleteShowMacro(macro.id)
      .then(onDeleted)
      .catch((err: unknown) => setDeleteError(describeApiError(err)))
      .finally(() => setDeleting(false))
  }

  if (step === undefined) return null

  const binding = bindings.get(step.action)
  const action = actions.find((a) => a.id === actionId)

  let blockReason: string | null = label.trim() === '' ? 'A macro needs a label.' : null
  blockReason ??= macroSaveBlockReason(steps, stepIndex, { actionId, stepId, fallbackReason })

  const save = () => {
    if (blockReason !== null) return
    const nextSteps = steps.map((s, i) =>
      i === stepIndex
        ? { id: stepId.trim(), action: actionId, onFailure, onUnconfirmed, localFallback: { class: fallbackClass, reason: fallbackReason.trim() } }
        : s,
    )
    const payload: ConfigShowMacro = { show: macro.payload.show, label: label.trim(), description, steps: nextSteps }
    setSaving(true)
    setSaveError(null)
    setStale(null)
    guardedSave({
      loaded: macro,
      read: () => getShowMacro(macro.id),
      write: () => putShowMacro(macro.id, payload),
    })
      .then((outcome) => {
        if (outcome.kind === 'saved') {
          onSaved(outcome.response)
          return
        }
        if (outcome.kind === 'stale') {
          setStale(outcome)
          return
        }
        setSaveError(outcome.reason)
      })
      .catch((err: unknown) => setSaveError(describeApiError(err)))
      .finally(() => setSaving(false))
  }

  return (
    <div className="sm-inspector">
      <p className="sm-eyebrow sm-eyebrow--accent" id="au-step-editor-heading">
        Editing · {macro.payload.label} step {stepIndex + 1} of {steps.length}
      </p>

      {binding !== undefined && binding.state !== 'ok' && (
        <div className="sm-attn">
          <StatusPair tone={bindingTone(binding.state)} label={bindingLabel(binding.state)} />
          <div>
            <p className="sm-attn__fact">{binding.reason}</p>
          </div>
        </div>
      )}

      <div className="sm-inspector__group">
        <h3 className="sm-subsection__title">Macro</h3>
        <Field label="Label">{(props) => <Input {...props} value={label} onChange={(e) => setLabel(e.target.value)} />}</Field>
        <Field label="Description" help="Optional description shown above the steps.">
          {(props) => <Textarea {...props} rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />}
        </Field>
      </div>

      <div className="sm-inspector__group">
        <Field label="Action" help="Select an action from this show.">
          {(props) => (
            <Select {...props} value={actionId} onChange={(e) => setActionId(e.target.value)}>
              {actionId === '' && <option value="">Select an action</option>}
              {actions.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.payload.label} · {a.payload.target.integration}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label="Step id" help="Must be unique within this macro.">
          {(props) => <Input {...props} className="sm-data" value={stepId} onChange={(e) => setStepId(e.target.value)} />}
        </Field>
      </div>

      <div className="sm-inspector__group">
        <h3 className="sm-subsection__title">If this step fails</h3>
        <Segmented
          label="If this step fails"
          value={onFailure}
          onChange={setOnFailure}
          options={[
            { value: 'abort', label: 'Abort the rest' },
            { value: 'continue', label: 'Continue' },
          ]}
        />
      </div>

      <div className="sm-inspector__group">
        <h3 className="sm-subsection__title">If it cannot be confirmed</h3>
        <Segmented
          label="If it cannot be confirmed"
          value={onUnconfirmed}
          onChange={setOnUnconfirmed}
          options={[
            { value: 'abort', label: 'Abort the rest' },
            { value: 'continue', label: 'Continue' },
          ]}
        />
        <p className="sm-small sm-faint">Unconfirmed means no result was reported.</p>
      </div>

      <div className="sm-inspector__group">
        <Field label="If the coordinator refuses or is unreachable">
          {(props) => (
            <Select {...props} value={fallbackClass} onChange={(e) => setFallbackClass(e.target.value as ConfigShowMacroLocalFallback['class'])}>
              {FALLBACK_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label="Reason" help="What an operator reads while the coordinator is unreachable.">
          {(props) => <Input {...props} value={fallbackReason} onChange={(e) => setFallbackReason(e.target.value)} />}
        </Field>
        <p className="sm-small sm-faint">
          A <span className="sm-data">reduced</span> fallback is not available.
        </p>
      </div>

      <div className="sm-inspector__actions">
        <span className="sm-small sm-muted">{action !== undefined ? `${actionIntegrationLabel(action.payload.target.integration)} action` : 'Creates a new step version'}</span>
        <div className="sm-btn-row">
          <Button variant="quiet" onClick={onCancel} disabled={saving}>
            Cancel
          </Button>
          <Button
            variant="primary"
            onClick={save}
            disabled={saving || !canAuthor.allowed || blockReason !== null}
            title={!canAuthor.allowed ? canAuthor.reason : (blockReason ?? undefined)}
          >
            {saving ? 'Saving…' : 'Save macro'}
          </Button>
        </div>
      </div>
      {stale !== null && (
        <StaleWriteStrip
          stale={stale}
          onReload={() => {
            setStale(null)
            getShowMacro(macro.id).then(onSaved).catch((err: unknown) => setSaveError(describeApiError(err)))
          }}
        />
      )}
      {saveError !== null && <RuledStrip absence="failed" label="Save failed" fact={saveError} />}
      <RevisionHistory fetch={() => getShowMacroRevisions(macro.id)} reloadKey={`${macro.id}:${macro.revision}`} />

      <DeletePanel
        title="Delete this macro"
        confirmNoun="the macro's own label"
        confirmValue={macro.payload.label}
        actionLabel="Delete macro"
        deleting={deleting}
        error={deleteError}
        allowed={canAuthor.allowed}
        disallowedReason={canAuthor.allowed ? undefined : canAuthor.reason}
        onDelete={remove}
      >
        <p className="sm-small sm-muted">Deletes the macro only. Its actions stay.</p>
      </DeletePanel>
    </div>
  )
}

// ---------------------------------------------------------------------
// The creation pattern (D-011 B / D-017 B): new action, editing an
// action, and new macro. Object Creation.dc.html sections 3, 4 and 5.
// ---------------------------------------------------------------------

const ACTION_INTEGRATION_OPTIONS: readonly { value: ConfigShowActionTarget['integration']; label: string }[] = [
  { value: 'fpp', label: 'FPP' },
  { value: 'mqtt', label: 'MQTT' },
  { value: 'resolume', label: 'Resolume' },
  { value: 'audio', label: 'Audio' },
]

const SAFETY_CLASS_OPTIONS: readonly { value: SafetyClass; label: string }[] = [
  { value: 'none', label: 'None' },
  { value: 'blackout', label: 'Blackout' },
  { value: 'stop', label: 'Stop' },
  { value: 'powerOff', label: 'Power off' },
]

/** The eight wire actions fppcommand_primitives.go's registry accepts, in that file's own order. */
const FPP_PRIMITIVE_OPTIONS = [
  'stopPlaylist',
  'startPlaylist',
  'stopPlaylistGracefully',
  'pausePlaylist',
  'resumePlaylist',
  'nextPlaylistItem',
  'prevPlaylistItem',
  'setVolume',
] as const

type FppParamDef = {
  name: string
  kind: 'string' | 'bool' | 'int' | 'enum'
  required: boolean
  label: string
  help?: string
  min?: number
  max?: number
  options?: readonly string[]
  default: string
}

/** Only the three primitives fppcommand_primitives.go declares Params for. The other five take none. */
const FPP_PRIMITIVE_PARAMS: Record<string, FppParamDef[]> = {
  startPlaylist: [
    { name: 'playlist', kind: 'string', required: true, label: 'Playlist name', default: '' },
    { name: 'repeat', kind: 'bool', required: false, label: 'Repeat', default: 'false' },
    { name: 'ifBusy', kind: 'enum', required: false, label: 'If already busy', options: ['refuse', 'replace'], default: 'refuse' },
  ],
  stopPlaylistGracefully: [{ name: 'afterLoop', kind: 'bool', required: false, label: 'Wait for the current loop to finish', default: 'false' }],
  setVolume: [{ name: 'volume', kind: 'int', required: true, label: 'Volume', min: 0, max: 100, default: '' }],
}

function defaultFppParamValues(primitive: string): Record<string, string> {
  return Object.fromEntries((FPP_PRIMITIVE_PARAMS[primitive] ?? []).map((def) => [def.name, def.default]))
}

/** The thirteen operation names showActionAudioActions declares (internal/coordinator/config/showaction.go). */
const AUDIO_ACTION_OPTIONS = [
  'audio.session.apply',
  'audio.session.prepare',
  'audio.session.start',
  'audio.session.pause',
  'audio.session.resume',
  'audio.session.seek',
  'audio.session.advance',
  'audio.session.stop',
  'audio.session.clear',
  'audio.gain.set',
  'audio.gain.fade',
  'audio.output.mute',
  'audio.output.unmute',
] as const

type FppTargetValue = { instanceId: string; primitive: string; params: Record<string, string> }
type MqttTargetValue = {
  broker: string
  topic: string
  payload: string
  qos: '0' | '1' | '2'
  retain: boolean
  expectKind: ConfigShowActionMQTTExpect['kind']
  expectTopic: string
  expectDeadline: string
  expectValue: string
}
type ResolumeTargetValue = { action: string; ref: Record<string, string> }
type AudioTargetValue = {
  audioNodeIds: string[]
  excludeNodes: string[]
  audioSessionId: string
  audioAction: string
  gainDb: string
  audioNodeIdWasArray: boolean
  params: Record<string, unknown>
}

function emptyFppValue(): FppTargetValue {
  return { instanceId: '', primitive: '', params: {} }
}
function emptyMqttValue(): MqttTargetValue {
  return { broker: '', topic: '', payload: '', qos: '0', retain: false, expectKind: 'none', expectTopic: '', expectDeadline: '', expectValue: '' }
}
function emptyResolumeValue(): ResolumeTargetValue {
  return { action: '', ref: {} }
}
function emptyAudioValue(): AudioTargetValue {
  return { audioNodeIds: [], excludeNodes: [], audioSessionId: '', audioAction: '', gainDb: '', audioNodeIdWasArray: false, params: {} }
}

function fppValueFromTarget(target: ConfigShowActionTarget): FppTargetValue {
  const primitive = target.primitive ?? ''
  const params: Record<string, string> = {}
  for (const def of FPP_PRIMITIVE_PARAMS[primitive] ?? []) {
    const raw = target.params?.[def.name]
    params[def.name] = raw === undefined ? def.default : def.kind === 'bool' ? String(Boolean(raw)) : String(raw)
  }
  return { instanceId: target.instanceId ?? '', primitive, params }
}

function mqttValueFromTarget(target: ConfigShowActionTarget): MqttTargetValue {
  const expect = target.expect
  return {
    broker: target.broker ?? '',
    topic: target.publish?.topic ?? '',
    payload: target.publish?.payload ?? '',
    qos: String(target.publish?.qos ?? 0) as MqttTargetValue['qos'],
    retain: target.publish?.retain ?? false,
    expectKind: expect?.kind ?? 'none',
    expectTopic: expect?.topic ?? '',
    expectDeadline: expect?.deadlineSeconds !== undefined ? String(expect.deadlineSeconds) : '',
    expectValue: expect?.value ?? '',
  }
}

function resolumeValueFromTarget(target: ConfigShowActionTarget): ResolumeTargetValue {
  const ref: Record<string, string> = {}
  for (const [key, value] of Object.entries(target.ref ?? {})) ref[key] = String(value)
  return { action: target.action ?? '', ref }
}

function audioValueFromTarget(target: ConfigShowActionTarget): AudioTargetValue {
  const audioAction = target.audioAction ?? ''
  const params = target.params ?? {}
  const gainKey = audioAction === 'audio.gain.set' ? 'gainDb' : audioAction === 'audio.gain.fade' ? 'targetGainDb' : null
  const gain = gainKey === null ? undefined : params[gainKey]
  const ids = target.audioNodeId
  return {
    audioNodeIds: Array.isArray(ids) ? ids : ids === undefined || ids === '' ? [] : [ids],
    excludeNodes: readActionTargetExcludeNodes(target),
    audioSessionId: target.audioSessionId ?? '',
    audioAction,
    gainDb: gain === undefined ? '' : String(gain),
    audioNodeIdWasArray: Array.isArray(ids),
    params,
  }
}

type TargetBuild = { target: ConfigShowActionTarget; blockReason: string | null }

function buildFppTarget(value: FppTargetValue): TargetBuild {
  if (value.instanceId === '') return { target: { integration: 'fpp', instanceId: '', primitive: value.primitive }, blockReason: 'An FPP instance is required.' }
  if (value.primitive === '') return { target: { integration: 'fpp', instanceId: value.instanceId, primitive: '' }, blockReason: 'An FPP primitive is required.' }
  const defs = FPP_PRIMITIVE_PARAMS[value.primitive] ?? []
  const params: Record<string, unknown> = {}
  let blockReason: string | null = null
  for (const def of defs) {
    const raw = (value.params[def.name] ?? '').trim()
    if (def.kind === 'bool') {
      params[def.name] = raw === 'true'
      continue
    }
    if (raw === '') {
      if (def.required) blockReason ??= `${def.label} is required.`
      continue
    }
    if (def.kind === 'int') {
      const n = Number(raw)
      if (!Number.isInteger(n)) blockReason ??= `${def.label} must be a whole number.`
      else if (def.min !== undefined && (n < def.min || (def.max !== undefined && n > def.max))) blockReason ??= `${def.label} must be ${def.min} to ${def.max}.`
      else params[def.name] = n
      continue
    }
    params[def.name] = raw
  }
  const target: ConfigShowActionTarget = { integration: 'fpp', instanceId: value.instanceId, primitive: value.primitive, ...(Object.keys(params).length > 0 ? { params } : {}) }
  return { target, blockReason }
}

function buildMqttTarget(value: MqttTargetValue): TargetBuild {
  let blockReason: string | null = null
  if (value.broker.trim() === '') blockReason ??= 'A broker is required.'
  if (value.topic.trim() === '') blockReason ??= 'A publish topic is required.'
  let expect: ConfigShowActionMQTTExpect
  if (value.expectKind === 'none') {
    expect = { kind: 'none' }
  } else {
    if (value.expectTopic.trim() === '') blockReason ??= 'Confirmation needs a topic.'
    const deadline = Number(value.expectDeadline)
    const deadlineOk = value.expectDeadline.trim() !== '' && Number.isInteger(deadline) && deadline >= 1 && deadline <= 120
    if (!deadlineOk) blockReason ??= 'Deadline must be a whole number of seconds, 1 to 120.'
    if (value.expectKind === 'match') {
      expect = { kind: 'match', topic: value.expectTopic.trim(), deadlineSeconds: deadlineOk ? deadline : 0, value: value.expectValue }
    } else if (value.expectKind === 'number') {
      expect = {
        kind: 'number',
        topic: value.expectTopic.trim(),
        deadlineSeconds: deadlineOk ? deadline : 0,
        ...(value.expectValue.trim() !== '' ? { value: value.expectValue.trim() } : {}),
      }
    } else {
      expect = { kind: value.expectKind, topic: value.expectTopic.trim(), deadlineSeconds: deadlineOk ? deadline : 0 }
    }
  }
  const target: ConfigShowActionTarget = {
    integration: 'mqtt',
    broker: value.broker.trim(),
    publish: { topic: value.topic.trim(), payload: value.payload, qos: Number(value.qos) as 0 | 1 | 2, retain: value.retain },
    expect,
  }
  return { target, blockReason }
}

type ResolumeActionsState = { kind: 'loading' } | { kind: 'loaded'; actions: ResolumeAction[] } | { kind: 'failed'; reason: string }
type AudioNodesState = { kind: 'loading' } | { kind: 'loaded'; nodes: AudioNodeSummary[] } | { kind: 'failed'; reason: string }
type AudioAssetsState = { kind: 'loading' } | { kind: 'loaded'; assets: Asset[] } | { kind: 'failed'; reason: string }

type StoredAudioMedia = { assetId: string; contentHash: string; filename: string; sizeBytes: number }

function storedAudioMedia(params: Record<string, unknown>): StoredAudioMedia | null {
  const raw = params.media
  if (typeof raw !== 'object' || raw === null) return null
  const { assetId, contentHash, filename, sizeBytes } = raw as Record<string, unknown>
  if (typeof assetId !== 'string' || typeof contentHash !== 'string' || typeof filename !== 'string' || typeof sizeBytes !== 'number') return null
  return { assetId, contentHash, filename, sizeBytes }
}

function buildResolumeTarget(value: ResolumeTargetValue, actionsState: ResolumeActionsState): TargetBuild {
  const base: ConfigShowActionTarget = { integration: 'resolume', action: value.action, ref: {} }
  if (actionsState.kind === 'loading') return { target: base, blockReason: 'Reading the Resolume action vocabulary.' }
  if (actionsState.kind === 'failed') return { target: base, blockReason: `Could not read the Resolume action vocabulary: ${actionsState.reason}` }
  if (value.action === '') return { target: base, blockReason: 'A Resolume action is required.' }
  const def = actionsState.actions.find((a) => a.name === value.action)
  if (def === undefined) return { target: base, blockReason: 'Unrecognized Resolume action.' }
  const ref: Record<string, unknown> = {}
  let blockReason: string | null = null
  for (const param of def.params) {
    const raw = (value.ref[param.name] ?? '').trim()
    if (param.kind === 'bool') {
      ref[param.name] = raw === 'true'
      continue
    }
    if (raw === '') {
      if (param.required) blockReason ??= `${param.name} is required.`
      continue
    }
    if (param.kind === 'number') {
      const n = Number(raw)
      if (!Number.isFinite(n)) blockReason ??= `${param.name} must be a number.`
      else ref[param.name] = n
      continue
    }
    ref[param.name] = raw
  }
  if (value.action === 'launchClip' && ref.persistent !== true && ref.deck === undefined) blockReason ??= 'A deck is required unless the clip is persistent.'
  return { target: { integration: 'resolume', action: value.action, ref }, blockReason }
}

function buildAudioTarget(value: AudioTargetValue, showAudioNodes: readonly string[]): TargetBuild {
  let blockReason: string | null = null
  blockReason ??= explicitListExcludeConflictError(value.audioNodeIds, value.excludeNodes)
  if (blockReason === null && value.audioNodeIds.length === 0) blockReason = excludeNodesError(showAudioNodes, value.excludeNodes)
  if (value.audioSessionId.trim() === '') blockReason ??= 'A session id is required.'
  if (value.audioAction === '') blockReason ??= 'An audio operation is required.'
  const params: Record<string, unknown> = { ...value.params }
  if (value.audioAction === 'audio.gain.set' || value.audioAction === 'audio.gain.fade') {
    const key = value.audioAction === 'audio.gain.set' ? 'gainDb' : 'targetGainDb'
    const raw = value.gainDb.trim()
    if (raw === '') {
      blockReason ??= 'A decibel value is required.'
    } else {
      const n = Number(raw)
      if (!Number.isFinite(n)) blockReason ??= 'Gain must be a number, in decibels.'
      else if (n > 12) blockReason ??= 'Gain must not exceed 12 dB.'
      else params[key] = n
    }
  }
  const target: ConfigShowActionTarget = {
    integration: 'audio',
    ...(value.audioNodeIds.length > 0
      ? { audioNodeId: value.audioNodeIds.length === 1 && !value.audioNodeIdWasArray ? (value.audioNodeIds[0] ?? '') : value.audioNodeIds }
      : value.excludeNodes.length > 0
        ? { excludeNodes: value.excludeNodes }
        : {}),
    audioSessionId: value.audioSessionId.trim(),
    audioAction: value.audioAction,
    ...(Object.keys(params).length > 0 ? { params } : {}),
  }
  return { target, blockReason }
}

function FppParamField({ def, value, onChange }: { def: FppParamDef; value: string; onChange: (value: string) => void }) {
  if (def.kind === 'bool') {
    return <Choice type="checkbox" label={def.label} checked={value === 'true'} onChange={(e) => onChange(e.target.checked ? 'true' : 'false')} />
  }
  if (def.kind === 'enum') {
    return (
      <Field label={def.label}>
        {(props) => (
          <Select {...props} value={value} onChange={(e) => onChange(e.target.value)}>
            {(def.options ?? []).map((o) => (
              <option key={o} value={o}>
                {o}
              </option>
            ))}
          </Select>
        )}
      </Field>
    )
  }
  return (
    <Field label={def.label} help={def.help}>
      {(props) => (
        <Input {...props} className="sm-data" type={def.kind === 'int' ? 'number' : 'text'} min={def.min} max={def.max} value={value} onChange={(e) => onChange(e.target.value)} />
      )}
    </Field>
  )
}

type FppInstanceRef = { instanceId: string; instanceUuid?: string | null }

/** The playlists imported from the chosen player, or the reason its name has to be typed. */
function PlaylistField({ instanceId, instance, value, onChange }: { instanceId: string; instance: FppInstanceRef | undefined; value: string; onChange: (value: string) => void }) {
  const [state, setState] = useState<{ kind: 'loading' } | { kind: 'loaded'; definitions: FPPPlaylistDefinitionMetadata[] } | { kind: 'failed'; reason: string }>({ kind: 'loading' })
  useEffect(() => {
    let cancelled = false
    listFPPPlaylistDefinitions()
      .then((response) => {
        if (!cancelled) setState({ kind: 'loaded', definitions: response.definitions })
      })
      .catch((err: unknown) => {
        if (!cancelled) setState({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [])
  let known: KnownValues
  if (instanceId === '') known = { kind: 'failed', reason: 'Select an instance to list its playlists.' }
  else if (state.kind === 'loading') known = state
  else if (state.kind === 'failed') known = { kind: 'failed', reason: `The playlist list could not be read: ${state.reason} Type the name.` }
  else {
    const names = instance?.instanceUuid == null ? [] : fppPlaylistNames(state.definitions, instance.instanceUuid)
    known = names.length === 0 ? { kind: 'failed', reason: 'No playlists are known for this player. Type the name.' } : { kind: 'loaded', options: names.map((name) => ({ id: name, label: name })) }
  }
  return <KnownValueField label="Playlist name" known={known} value={value} onChange={onChange} prompt="Select a playlist…" none="" />
}

function FppTarget({ value, onChange, fppInstances }: { value: FppTargetValue; onChange: (value: FppTargetValue) => void; fppInstances: readonly FppInstanceRef[] }) {
  const defs = FPP_PRIMITIVE_PARAMS[value.primitive] ?? []
  return (
    <div className="sm-inspector__group">
      <p className="sm-eyebrow sm-flat">fpp target</p>
      {fppInstances.length === 0 ? (
        <RuledStrip absence="empty" label="None" fact="No FPP instance is configured." />
      ) : (
        <Field label="Instance">
          {(props) => (
            <Select {...props} value={value.instanceId} onChange={(e) => onChange({ ...value, instanceId: e.target.value })}>
              <option value="">Select an instance</option>
              {fppInstances.map((instance) => (
                <option key={instance.instanceId} value={instance.instanceId}>
                  {instance.instanceId}
                </option>
              ))}
            </Select>
          )}
        </Field>
      )}
      <Field label="Primitive">
        {(props) => (
          <Select
            {...props}
            value={value.primitive}
            onChange={(e) => onChange({ instanceId: value.instanceId, primitive: e.target.value, params: defaultFppParamValues(e.target.value) })}
          >
            <option value="">Select a primitive</option>
            {FPP_PRIMITIVE_OPTIONS.map((p) => (
              <option key={p} value={p}>
                {p}
              </option>
            ))}
          </Select>
        )}
      </Field>
      {defs.map((def) => {
        const current = value.params[def.name] ?? def.default
        const set = (v: string) => onChange({ ...value, params: { ...value.params, [def.name]: v } })
        return def.name === 'playlist' ? (
          <PlaylistField key={def.name} instanceId={value.instanceId} instance={fppInstances.find((i) => i.instanceId === value.instanceId)} value={current} onChange={set} />
        ) : (
          <FppParamField key={def.name} def={def} value={current} onChange={set} />
        )
      })}
      {defs.length === 0 && value.primitive !== '' && <p className="sm-small sm-faint">This primitive takes no parameters.</p>}
    </div>
  )
}

const MQTT_CONFIRMATION_HELP: Record<ConfigShowActionMQTTExpect['kind'], string> = {
  none: 'The message is sent without waiting for a reply, so the result cannot be confirmed.',
  boolean: 'Waits for a reply of true or false on the confirmation topic. True confirms, false fails, and any other reply fails.',
  number: 'Waits for a number on the confirmation topic. Any number confirms unless a match value is set.',
  text: 'Waits for any text reply on the confirmation topic. Any reply confirms, and the result shows what it said.',
  match: 'Waits for a reply on the confirmation topic that equals the match value exactly. Anything else fails.',
}

function MqttTarget({ value, onChange }: { value: MqttTargetValue; onChange: (value: MqttTargetValue) => void }) {
  const brokers = useIntegrationBrokers()
  const selected = brokers.kind === 'loaded' ? brokers.brokers.find((b) => b.id === value.broker) : undefined
  const prefix = selected?.topicPrefix ?? ''
  const topicHelp = prefix === '' ? undefined : `Must start with ${prefix} on this broker.`
  return (
    <div className="sm-inspector__group">
      <p className="sm-eyebrow sm-flat">mqtt target</p>
      <BrokerField value={value.broker} brokers={brokers} onChange={(broker) => onChange({ ...value, broker })} />
      <Field label="Topic" help={topicHelp}>
        {(props) => <Input {...props} className="sm-data" value={value.topic} placeholder={prefix === '' ? undefined : prefix} onChange={(e) => onChange({ ...value, topic: e.target.value })} />}
      </Field>
      <Field label="Payload" help="Passed through undecoded.">
        {(props) => <Textarea {...props} className="sm-data" rows={2} value={value.payload} onChange={(e) => onChange({ ...value, payload: e.target.value })} />}
      </Field>
      <div className="sm-inspector__group">
        <Field label="QoS">
          {(props) => (
            <Select {...props} value={value.qos} onChange={(e) => onChange({ ...value, qos: e.target.value as MqttTargetValue['qos'] })}>
              <option value="0">0</option>
              <option value="1">1</option>
              <option value="2">2</option>
            </Select>
          )}
        </Field>
        <Choice type="checkbox" label="Retain" checked={value.retain} onChange={(e) => onChange({ ...value, retain: e.target.checked })} />
      </div>
      <Field label="Confirmation" help={MQTT_CONFIRMATION_HELP[value.expectKind]}>
        {(props) => (
          <Select {...props} value={value.expectKind} onChange={(e) => onChange({ ...value, expectKind: e.target.value as ConfigShowActionMQTTExpect['kind'] })}>
            <option value="none">none</option>
            <option value="boolean">boolean</option>
            <option value="number">number</option>
            <option value="text">text</option>
            <option value="match">match</option>
          </Select>
        )}
      </Field>
      {value.expectKind !== 'none' && (
        <>
          <Field label="Confirmation topic" help={topicHelp}>
            {(props) => <Input {...props} className="sm-data" value={value.expectTopic} placeholder={prefix === '' ? undefined : prefix} onChange={(e) => onChange({ ...value, expectTopic: e.target.value })} />}
          </Field>
          <Field label="Deadline" help="1 to 120 seconds; only new, non-retained replies received before the deadline count.">
            {(props) => <Input {...props} type="number" min={1} max={120} value={value.expectDeadline} onChange={(e) => onChange({ ...value, expectDeadline: e.target.value })} />}
          </Field>
        </>
      )}
      {(value.expectKind === 'number' || value.expectKind === 'match') && (
        <Field
          label="Match value"
          help={
            value.expectKind === 'match'
              ? 'Exact text match, including case and spaces; leave blank to match an empty reply.'
              : 'Leave blank to accept any number, or enter the required numeric value.'
          }
        >
          {(props) => <Input {...props} className="sm-data" value={value.expectValue} onChange={(e) => onChange({ ...value, expectValue: e.target.value })} />}
        </Field>
      )}
    </div>
  )
}

function ResolumeTarget({
  value,
  onChange,
  actionsState,
}: {
  value: ResolumeTargetValue
  onChange: (value: ResolumeTargetValue) => void
  actionsState: ResolumeActionsState
}) {
  const composition = useStoredComposition()
  if (actionsState.kind === 'loading') {
    return (
      <div className="sm-inspector__group">
        <p className="sm-eyebrow sm-flat">resolume target</p>
        <RuledStrip absence="loading" label="Reading" fact="Loading supported Resolume actions." />
      </div>
    )
  }
  if (actionsState.kind === 'failed') {
    return (
      <div className="sm-inspector__group">
        <p className="sm-eyebrow sm-flat">resolume target</p>
        <RuledStrip absence="failed" label="Read failed" fact={actionsState.reason} detail="Saving is unavailable until the action list loads." />
      </div>
    )
  }
  const selected = actionsState.actions.find((a) => a.name === value.action) ?? null
  const comp = composition.kind === 'loaded' ? composition.value : null
  const persistent = value.ref.persistent === 'true'
  const setRef = (patch: Record<string, string>) => onChange({ ...value, ref: { ...value.ref, ...patch } })
  return (
    <div className="sm-inspector__group">
      <p className="sm-eyebrow sm-flat">resolume target</p>
      <Field label="Action">
        {(props) => (
          <Select {...props} value={value.action} onChange={(e) => onChange({ action: e.target.value, ref: {} })}>
            <option value="">Select an action</option>
            {actionsState.actions.map((a) => (
              <option key={a.name} value={a.name}>
                {a.name}
              </option>
            ))}
          </Select>
        )}
      </Field>
      {selected !== null && selected.params.some((p) => p.kind === 'string') && composition.kind === 'loading' && (
        <RuledStrip absence="loading" label="Reading" fact="Reading the stored Resolume composition." />
      )}
      {selected !== null && selected.params.some((p) => p.kind === 'string') && composition.kind === 'none' && (
        <RuledStrip absence="unavailable" label="No composition" fact="No Resolume composition is stored, so names are typed by hand." detail="Upload one in Settings › Resolume to pick from lists." />
      )}
      {selected !== null && selected.params.some((p) => p.kind === 'string') && composition.kind === 'failed' && (
        <RuledStrip absence="failed" label="Read failed" fact={composition.reason} detail="Names are typed by hand until the composition loads." />
      )}
      {selected !== null &&
        (selected.params.length === 0 ? (
          <p className="sm-small sm-faint">This action requires no target reference.</p>
        ) : (
          [...selected.params].sort((a, b) => refParamOrder(a.name) - refParamOrder(b.name)).map((param) => {
            if (param.kind === 'bool') {
              return (
                <Choice
                  key={param.name}
                  type="checkbox"
                  label={param.name}
                  checked={(value.ref[param.name] ?? '') === 'true'}
                  onChange={(e) => {
                    const checked = e.target.checked ? 'true' : 'false'
                    if (param.name === 'persistent') setRef({ persistent: checked, deck: '', clip: '', layer: '' })
                    else setRef({ [param.name]: checked })
                  }}
                />
              )
            }
            if (param.name === 'deck' && persistent) return null
            const help = resolumeParamHelp(selected.name, param.name, param.required)
            const current = value.ref[param.name] ?? ''
            if (comp !== null && param.kind === 'string' && param.name === 'clip') {
              const options = clipOptions(comp, value.ref.deck ?? '', persistent)
              const chosen = selectedClip(options, current, value.ref.layer ?? '')
              const needsDeck = !persistent && (value.ref.deck ?? '') === ''
              return (
                <Field key={param.name} label={param.name} help={help}>
                  {(props) => (
                    <Select
                      {...props}
                      value={chosen?.key ?? (current === '' ? '' : STALE_REF)}
                      disabled={needsDeck}
                      onChange={(e) => {
                        const option = options.find((o) => o.key === e.target.value)
                        setRef(option === undefined ? { clip: '', layer: '' } : { clip: option.clip, layer: option.layer })
                      }}
                    >
                      <option value="">{needsDeck ? 'Select a deck first' : 'Select a clip'}</option>
                      {chosen === undefined && current !== '' && <option value={STALE_REF}>{`${current} · not in the stored composition`}</option>}
                      {options.map((o) => (
                        <option key={o.key} value={o.key} disabled={o.disabled}>
                          {o.label}
                        </option>
                      ))}
                    </Select>
                  )}
                </Field>
              )
            }
            const options =
              comp === null || param.kind !== 'string'
                ? null
                : param.name === 'deck'
                  ? deckOptions(comp)
                  : param.name === 'layer'
                    ? layerOptions(comp)
                    : param.name === 'column'
                      ? columnOptions(comp, value.ref.deck ?? '')
                      : null
            if (options !== null) {
              const known = options.some((o) => o.value === current)
              const needsDeck = param.name === 'column' && (value.ref.deck ?? '') === ''
              return (
                <Field key={param.name} label={param.name} help={help}>
                  {(props) => (
                    <Select
                      {...props}
                      value={current}
                      disabled={needsDeck}
                      onChange={(e) => setRef(param.name === 'deck' ? { deck: e.target.value, clip: '', column: '' } : { [param.name]: e.target.value })}
                    >
                      <option value="">{needsDeck ? 'Select a deck first' : param.required || param.name !== 'layer' ? `Select a ${param.name}` : 'None'}</option>
                      {!known && current !== '' && <option value={current}>{`${current} · not in the stored composition`}</option>}
                      {options.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </Select>
                  )}
                </Field>
              )
            }
            return (
              <Field key={param.name} label={param.name} help={help}>
                {(props) => (
                  <Input
                    {...props}
                    className="sm-data"
                    type={param.kind === 'number' ? 'number' : 'text'}
                    value={current}
                    onChange={(e) => setRef({ [param.name]: e.target.value })}
                  />
                )}
              </Field>
            )
          })
        ))}
    </div>
  )
}

const STALE_REF = '\u0000stale'

type StoredComposition = { kind: 'loading' } | { kind: 'none' } | { kind: 'failed'; reason: string } | { kind: 'loaded'; value: ResolumeCompositionResponse }

function useStoredComposition(): StoredComposition {
  const [state, setState] = useState<StoredComposition>({ kind: 'loading' })
  useEffect(() => {
    let cancelled = false
    getResolumeComposition()
      .then((value) => !cancelled && setState({ kind: 'loaded', value }))
      .catch((err: unknown) => !cancelled && setState(err instanceof ApiError && err.status === 404 ? { kind: 'none' } : { kind: 'failed', reason: describeApiError(err) }))
    return () => {
      cancelled = true
    }
  }, [])
  return state
}

// A deck comes before the clip or column it narrows.
function refParamOrder(name: string): number {
  return name === 'deck' ? 0 : 1
}

function resolumeParamHelp(action: string, param: string, required: boolean): string | undefined {
  if (action === 'launchClip' && param === 'deck') return 'Required unless the clip is persistent.'
  if (action === 'launchClip' && param === 'layer') return 'Optional. Only needed when two clips in the deck share a name, and picking a clip fills it.'
  return required ? undefined : 'Optional.'
}

type AudioSessionAction = { id: string; label: string; audioSessionId: string }

function audioSessionActions(actions: readonly ShowActionConfigResponse[]): AudioSessionAction[] {
  return actions.flatMap((a) => {
    const { integration, audioSessionId } = a.payload.target
    return integration === 'audio' && audioSessionId !== undefined ? [{ id: a.id, label: a.payload.label, audioSessionId }] : []
  })
}

/** Sessions nodes report plus sessions this show's actions name. A new id is still accepted. */
function SessionField({ value, onChange, actions }: { value: string; onChange: (value: string) => void; actions: readonly AudioSessionAction[] }) {
  const [state, setState] = useState<{ kind: 'loading' } | { kind: 'loaded'; observations: ObservationEntry[] } | { kind: 'failed'; reason: string }>({ kind: 'loading' })
  useEffect(() => {
    let cancelled = false
    listObservations('audio_session')
      .then((response) => {
        if (!cancelled) setState({ kind: 'loaded', observations: response.observations })
      })
      .catch((err: unknown) => {
        if (!cancelled) setState({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [])
  const known: KnownValues =
    state.kind === 'loading'
      ? state
      : state.kind === 'failed'
        ? { kind: 'failed', reason: `The session list could not be read: ${state.reason} Type the id.` }
        : {
            kind: 'loaded',
            // The API refuses the audio test's reserved session in an action.
            options: audioSessionOptions(state.observations, actions).filter((o) => o.sessionId !== 'node-test').map((o) => ({
              id: o.sessionId,
              label: `${o.sessionId}, ${o.origin === 'observed' ? 'reported by a node' : o.origin}`,
            })),
          }
  return (
    <KnownOrNewField
      label="Session"
      help="The audio session id this operation targets."
      known={known}
      value={value}
      onChange={onChange}
      prompt="Select a session…"
      otherLabel="Other, type an id"
      newLabel="New session id"
      unlisted="No known session has this id."
    />
  )
}

function AudioTarget({
  value,
  onChange,
  nodesState,
  assetsState,
  showAudioNodesState,
  sessionActions,
}: {
  sessionActions: readonly AudioSessionAction[]
  value: AudioTargetValue
  onChange: (value: AudioTargetValue) => void
  nodesState: AudioNodesState
  assetsState: AudioAssetsState
  showAudioNodesState: ShowAudioNodesState
}) {
  const storedMedia = storedAudioMedia(value.params)
  const audioAssets = assetsState.kind === 'loaded' ? assetsState.assets.filter((asset) => asset.mediaType === 'audio' && asset.current) : []
  const storedMediaKnown = storedMedia !== null && audioAssets.some((asset) => asset.id === storedMedia.assetId)
  const showAudioNodes = showAudioNodesState.kind === 'loaded' ? showAudioNodesState.audioNodes : []
  return (
    <div className="sm-inspector__group">
      <p className="sm-eyebrow sm-flat">audio target</p>
      <AudioNodesResolutionField
        label="Audio nodes"
        ownLabel="this action"
        explicitValue={value.audioNodeIds}
        onExplicitChange={(audioNodeIds) => onChange({ ...value, audioNodeIds })}
        excludeValue={value.excludeNodes}
        onExcludeChange={(excludeNodes) => onChange({ ...value, excludeNodes })}
        excludeError={value.audioNodeIds.length === 0 ? (excludeNodesError(showAudioNodes, value.excludeNodes) ?? undefined) : undefined}
        showAudioNodesState={showAudioNodesState}
        nodesState={nodesState}
      />
      <p className="sm-small sm-faint">Announcements and the resting bed play on every node. Others use the first.</p>
      <SessionField value={value.audioSessionId} onChange={(audioSessionId) => onChange({ ...value, audioSessionId })} actions={sessionActions} />
      <Field label="Operation">
        {(props) => (
          <Select {...props} value={value.audioAction} onChange={(e) => onChange({ ...value, audioAction: e.target.value })}>
            <option value="">Select an operation</option>
            {AUDIO_ACTION_OPTIONS.map((a) => (
              <option key={a} value={a}>
                {a}
              </option>
            ))}
          </Select>
        )}
      </Field>
      {value.audioAction === 'audio.session.apply' && (
        <>
          {assetsState.kind === 'loading' && <RuledStrip absence="loading" label="Reading" fact="Loading audio assets." />}
          {assetsState.kind === 'failed' && <RuledStrip absence="failed" label="Read failed" fact={assetsState.reason} />}
          {assetsState.kind === 'loaded' && (
            <Field label="Media" help="The audio file to play. It plays as an announcement.">
              {(props) => (
                <Select
                  {...props}
                  value={storedMedia?.assetId ?? ''}
                  onChange={(e) => {
                    const asset = audioAssets.find((a) => a.id === e.target.value)
                    if (asset === undefined) return
                    const sourceRole = typeof value.params.sourceRole === 'string' ? value.params.sourceRole : 'announcement'
                    onChange({
                      ...value,
                      params: {
                        ...value.params,
                        media: { assetId: asset.id, contentHash: asset.contentHash, filename: asset.runtimeFilename, sizeBytes: asset.sizeBytes },
                        sourceRole,
                      },
                    })
                  }}
                >
                  <option value="">Select an audio asset</option>
                  {audioAssets.map((asset) => (
                    <option key={asset.id} value={asset.id}>
                      {asset.runtimeFilename}
                    </option>
                  ))}
                  {storedMedia !== null && !storedMediaKnown && <option value={storedMedia.assetId}>{storedMedia.filename}</option>}
                </Select>
              )}
            </Field>
          )}
          {storedMedia !== null && !storedMediaKnown && (
            <p className="sm-small sm-faint">{storedMedia.filename} is not in this show's assets. It stays set until changed.</p>
          )}
        </>
      )}
      {(value.audioAction === 'audio.gain.set' || value.audioAction === 'audio.gain.fade') && (
        <Field
          label={value.audioAction === 'audio.gain.set' ? 'Gain' : 'Target gain'}
          help="0 dB is unity gain; -60 dB is silence; maximum +12 dB."
        >
          {(props) => (
            <div className="sm-inline-row">
              <Input {...props} className="sm-data" type="number" max={12} value={value.gainDb} onChange={(e) => onChange({ ...value, gainDb: e.target.value })} />
              <span className="sm-data sm-small sm-muted">dB</span>
            </div>
          )}
        </Field>
      )}
      <p className="sm-small sm-faint">The node's reply confirms an audio action.</p>
    </div>
  )
}

/** The chosen operation that decided a derived safety class, so the note beside the disabled Segmented names it. */
function decidingOperation(integration: ConfigShowActionTarget['integration'] | '', fpp: FppTargetValue, resolume: ResolumeTargetValue, audio: AudioTargetValue): string {
  if (integration === 'fpp') return fpp.primitive
  if (integration === 'resolume') return resolume.action
  if (integration === 'audio') return audio.audioAction
  return ''
}

function SafetyClassBlock({
  integration,
  derivedClass,
  decidedBy,
  mqttValue,
  onMqttChange,
}: {
  integration: ConfigShowActionTarget['integration'] | ''
  derivedClass: SafetyClass | null
  decidedBy: string
  mqttValue: SafetyClass | ''
  onMqttChange: (value: SafetyClass | '') => void
}) {
  return (
    <div className="sm-inspector__group">
      <h3 className="sm-subsection__title">Safety class</h3>
      {integration === 'mqtt' ? (
        <>
          <Segmented<SafetyClass | ''> label="Safety class" value={mqttValue} options={SAFETY_CLASS_OPTIONS} onChange={onMqttChange} />
          <p className="sm-small sm-muted">
            Determines who may run this action.
          </p>
        </>
      ) : derivedClass !== null ? (
        <>
          <Segmented<SafetyClass> label="Safety class" value={derivedClass} options={SAFETY_CLASS_OPTIONS} onChange={() => {}} disabled />
          <p className="sm-small sm-muted">
            Set by <span className="sm-data">{decidedBy}</span>. It cannot be changed here.
          </p>
        </>
      ) : (
        <p className="sm-small sm-faint">Choose the target above first; the safety class follows from it.</p>
      )}
    </div>
  )
}

type IdempotencyChoice = 'undeclared' | 'yes' | 'no'

function idempotencyChoice(value: boolean | null): IdempotencyChoice {
  return value === null ? 'undeclared' : value ? 'yes' : 'no'
}

function idempotencyValue(value: IdempotencyChoice): boolean | null {
  return value === 'undeclared' ? null : value === 'yes'
}

function IdempotencyBlock({ value, onChange }: { value: IdempotencyChoice; onChange: (value: IdempotencyChoice) => void }) {
  return (
    <div className="sm-inspector__group">
      <h3 className="sm-subsection__title">Repeat safety</h3>
      <Segmented<IdempotencyChoice>
        label="Is repeating this action safe?"
        value={value}
        options={[
          { value: 'undeclared', label: 'Not declared' },
          { value: 'yes', label: 'Safe to repeat' },
          { value: 'no', label: 'Not safe to repeat' },
        ]}
        onChange={onChange}
      />
      <p className="sm-small sm-muted">Declare this only after checking what the action does.</p>
    </div>
  )
}

function ActionDraft({
  sessionActions,
  showId,
  model,
  canAuthor,
  onCreated,
  onCancel,
}: {
  showId: string
  sessionActions: readonly AudioSessionAction[]
  model: ReturnType<typeof useModelContext>
  canAuthor: { allowed: boolean; reason?: string }
  onCreated: (response: ShowActionConfigResponse) => void
  onCancel: () => void
}) {
  const [label, setLabel] = useState('')
  const [id, setId] = useState('')
  const [idTouched, setIdTouched] = useState(false)
  const [integration, setIntegration] = useState<ConfigShowActionTarget['integration'] | ''>('')
  const [fppValue, setFppValue] = useState<FppTargetValue>(emptyFppValue())
  const [mqttValue, setMqttValue] = useState<MqttTargetValue>(emptyMqttValue())
  const [resolumeValue, setResolumeValue] = useState<ResolumeTargetValue>(emptyResolumeValue())
  const [audioValue, setAudioValue] = useState<AudioTargetValue>(emptyAudioValue())
  const [mqttSafetyClass, setMqttSafetyClass] = useState<SafetyClass | ''>('')
  const [idempotent, setIdempotent] = useState<IdempotencyChoice>('undeclared')
  const [resolumeActions, setResolumeActions] = useState<ResolumeActionsState>({ kind: 'loading' })
  const [audioNodes, setAudioNodes] = useState<AudioNodesState>({ kind: 'loading' })
  const [audioAssets, setAudioAssets] = useState<AudioAssetsState>({ kind: 'loading' })
  const showAudioNodesState = useShowAudioNodes(showId)
  const [creating, setCreating] = useState(false)
  const [taken, setTaken] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)

  useEffect(() => {
    if (integration !== 'resolume') return
    let cancelled = false
    setResolumeActions({ kind: 'loading' })
    listResolumeActions()
      .then((response) => {
        if (!cancelled) setResolumeActions({ kind: 'loaded', actions: response.actions })
      })
      .catch((err: unknown) => {
        if (!cancelled) setResolumeActions({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [integration])

  useEffect(() => {
    if (integration !== 'audio') return
    let cancelled = false
    setAudioNodes({ kind: 'loading' })
    listConfigObjects('audio.node')
      .then((response) => {
        if (!cancelled) setAudioNodes({ kind: 'loaded', nodes: response.objects })
      })
      .catch((err: unknown) => {
        if (!cancelled) setAudioNodes({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [integration])

  useEffect(() => {
    if (integration !== 'audio') return
    let cancelled = false
    setAudioAssets({ kind: 'loading' })
    listAssets({ show: showId })
      .then((response) => {
        if (!cancelled) setAudioAssets({ kind: 'loaded', assets: response.assets })
      })
      .catch((err: unknown) => {
        if (!cancelled) setAudioAssets({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [integration, showId])

  const onLabelChange = (value: string) => {
    setLabel(value)
    if (!idTouched) setId(slugify(value))
  }
  const onIdChange = (value: string) => {
    setId(value)
    setIdTouched(true)
  }

  let target: ConfigShowActionTarget | null = null
  let targetBlockReason: string | null = null
  let derivedClass: SafetyClass | null = null

  if (integration === 'fpp') {
    const built = buildFppTarget(fppValue)
    target = built.target
    targetBlockReason = built.blockReason
    if (fppValue.primitive !== '') derivedClass = fppDerivedSafetyClass(fppValue.primitive)
  } else if (integration === 'mqtt') {
    const built = buildMqttTarget(mqttValue)
    target = built.target
    targetBlockReason = built.blockReason
  } else if (integration === 'resolume') {
    const built = buildResolumeTarget(resolumeValue, resolumeActions)
    target = built.target
    targetBlockReason = built.blockReason
    if (resolumeValue.action !== '') derivedClass = resolumeDerivedSafetyClass(resolumeValue.action)
  } else if (integration === 'audio') {
    const built = buildAudioTarget(audioValue, showAudioNodesState.kind === 'loaded' ? showAudioNodesState.audioNodes : [])
    target = built.target
    targetBlockReason = built.blockReason
    if (audioValue.audioAction !== '') derivedClass = audioDerivedSafetyClass(audioValue.audioAction)
  }

  const safetyClass: SafetyClass | null = integration === 'mqtt' ? (mqttSafetyClass === '' ? null : mqttSafetyClass) : derivedClass

  let blockReason: string | null = null
  if (label.trim() === '') blockReason = 'A label is required.'
  else if (id.trim() === '') blockReason = 'An id is required.'
  else if (integration === '') blockReason = 'An integration is required.'
  else if (targetBlockReason !== null) blockReason = targetBlockReason
  else if (safetyClass === null) blockReason = 'Safety class required'

  const create = () => {
    if (blockReason !== null || target === null || integration === '') return
    const payload: ConfigShowAction = { show: showId, label: label.trim(), description: '', safetyClass: safetyClass as SafetyClass, target, idempotent: idempotencyValue(idempotent) }
    setCreating(true)
    setTaken(false)
    setCreateError(null)
    guardedCreate({
      read: () => getShowAction(id),
      write: () => putShowAction(id, payload),
    })
      .then((outcome) => {
        if (outcome.kind === 'taken') {
          setTaken(true)
          return
        }
        if (outcome.kind === 'unreadable') {
          setCreateError(outcome.reason)
          return
        }
        onCreated(outcome.response)
      })
      .catch((err: unknown) => setCreateError(describeApiError(err)))
      .finally(() => setCreating(false))
  }

  return (
    <div className="sm-inspector">
      <p className="sm-eyebrow sm-eyebrow--accent" id="au-action-draft-heading">Draft · new action</p>

      <div className="sm-inspector__group">
        <Field label="Label">
          {(props) => <Input {...props} value={label} onChange={(e) => onLabelChange(e.target.value)} />}
        </Field>
        <Field label="Id">{(props) => <Input {...props} className="sm-data" value={id} onChange={(e) => onIdChange(e.target.value)} />}</Field>
      </div>

      <div className="sm-inspector__group">
        <h3 className="sm-subsection__title">Integration</h3>
        <Segmented<ConfigShowActionTarget['integration'] | ''>
          label="Integration"
          value={integration}
          options={ACTION_INTEGRATION_OPTIONS}
          onChange={(value) => {
            setIntegration(value)
            setMqttSafetyClass('')
          }}
        />
        <p className="sm-small sm-faint">
          The integration cannot be changed after creation.
        </p>
      </div>

      {integration === 'fpp' && <FppTarget value={fppValue} onChange={setFppValue} fppInstances={model.fpp} />}
      {integration === 'mqtt' && <MqttTarget value={mqttValue} onChange={setMqttValue} />}
      {integration === 'resolume' && <ResolumeTarget value={resolumeValue} onChange={setResolumeValue} actionsState={resolumeActions} />}
      {integration === 'audio' && <AudioTarget value={audioValue} onChange={setAudioValue} nodesState={audioNodes} assetsState={audioAssets} showAudioNodesState={showAudioNodesState} sessionActions={sessionActions} />}

      {integration !== '' && (
        <SafetyClassBlock
          integration={integration}
          derivedClass={derivedClass}
          decidedBy={decidingOperation(integration, fppValue, resolumeValue, audioValue)}
          mqttValue={mqttSafetyClass}
          onMqttChange={setMqttSafetyClass}
        />
      )}
      <IdempotencyBlock value={idempotent} onChange={setIdempotent} />

      {taken && (
        <RuledStrip
          absence="failed"
          label="Id taken"
          fact={<span className="sm-data">{id}</span>}
          detail="Already names an action in this show."
        />
      )}
      {createError !== null && <RuledStrip absence="failed" label="Save failed" fact={createError} />}

      <div className="sm-inspector__actions">
        <span className="sm-small sm-muted">
          {blockReason ?? (
            <>
              Creates <span className="sm-data">{id}</span>
            </>
          )}
        </span>
        <div className="sm-btn-row">
          <Button variant="quiet" onClick={onCancel} disabled={creating}>
            Discard
          </Button>
          <Button variant="primary" onClick={create} disabled={creating || blockReason !== null || !canAuthor.allowed} title={!canAuthor.allowed ? canAuthor.reason : (blockReason ?? undefined)}>
            {creating ? 'Creating…' : 'Create action'}
          </Button>
        </div>
      </div>
    </div>
  )
}

function ActionEditor({
  sessionActions,
  action,
  model,
  canAuthor,
  binding,
  macroUsages,
  onSaved,
  onDeleted,
  onCancel,
  onReloadAfterStale,
}: {
  action: ShowActionConfigResponse
  sessionActions: readonly AudioSessionAction[]
  model: ReturnType<typeof useModelContext>
  canAuthor: { allowed: boolean; reason?: string }
  binding: ActionBinding | undefined
  macroUsages: readonly { label: string; stepNumbers: number[] }[]
  onSaved: (response: ShowActionConfigResponse) => void
  onDeleted: () => void
  onCancel: () => void
  onReloadAfterStale: () => void
}) {
  const integration = action.payload.target.integration
  const [label, setLabel] = useState(action.payload.label)
  const [fppValue, setFppValue] = useState<FppTargetValue>(() => (integration === 'fpp' ? fppValueFromTarget(action.payload.target) : emptyFppValue()))
  const [mqttValue, setMqttValue] = useState<MqttTargetValue>(() => (integration === 'mqtt' ? mqttValueFromTarget(action.payload.target) : emptyMqttValue()))
  const [resolumeValue, setResolumeValue] = useState<ResolumeTargetValue>(() => (integration === 'resolume' ? resolumeValueFromTarget(action.payload.target) : emptyResolumeValue()))
  const [audioValue, setAudioValue] = useState<AudioTargetValue>(() => (integration === 'audio' ? audioValueFromTarget(action.payload.target) : emptyAudioValue()))
  const [mqttSafetyClass, setMqttSafetyClass] = useState<SafetyClass | ''>(integration === 'mqtt' ? action.payload.safetyClass : '')
  const [idempotent, setIdempotent] = useState<IdempotencyChoice>(() => idempotencyChoice(action.payload.idempotent))
  const [resolumeActions, setResolumeActions] = useState<ResolumeActionsState>({ kind: 'loading' })
  const [audioNodes, setAudioNodes] = useState<AudioNodesState>({ kind: 'loading' })
  const [audioAssets, setAudioAssets] = useState<AudioAssetsState>({ kind: 'loading' })
  const showAudioNodesState = useShowAudioNodes(action.payload.show)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const [stale, setStale] = useState<Extract<SaveOutcome<ShowActionConfigResponse>, { kind: 'stale' }> | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [deleteError, setDeleteError] = useState<string | null>(null)

  const remove = () => {
    setDeleting(true)
    setDeleteError(null)
    deleteShowAction(action.id)
      .then(onDeleted)
      .catch((err: unknown) => setDeleteError(describeApiError(err)))
      .finally(() => setDeleting(false))
  }

  useEffect(() => {
    if (integration !== 'resolume') return
    let cancelled = false
    setResolumeActions({ kind: 'loading' })
    listResolumeActions()
      .then((response) => {
        if (!cancelled) setResolumeActions({ kind: 'loaded', actions: response.actions })
      })
      .catch((err: unknown) => {
        if (!cancelled) setResolumeActions({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [integration])

  useEffect(() => {
    if (integration !== 'audio') return
    let cancelled = false
    setAudioNodes({ kind: 'loading' })
    listConfigObjects('audio.node')
      .then((response) => {
        if (!cancelled) setAudioNodes({ kind: 'loaded', nodes: response.objects })
      })
      .catch((err: unknown) => {
        if (!cancelled) setAudioNodes({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [integration])

  useEffect(() => {
    if (integration !== 'audio') return
    let cancelled = false
    setAudioAssets({ kind: 'loading' })
    listAssets({ show: action.payload.show })
      .then((response) => {
        if (!cancelled) setAudioAssets({ kind: 'loaded', assets: response.assets })
      })
      .catch((err: unknown) => {
        if (!cancelled) setAudioAssets({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [integration, action.payload.show])

  let target: ConfigShowActionTarget | null = null
  let targetBlockReason: string | null = null
  let derivedClass: SafetyClass | null = null

  if (integration === 'fpp') {
    const built = buildFppTarget(fppValue)
    target = built.target
    targetBlockReason = built.blockReason
    if (fppValue.primitive !== '') derivedClass = fppDerivedSafetyClass(fppValue.primitive)
  } else if (integration === 'mqtt') {
    const built = buildMqttTarget(mqttValue)
    target = built.target
    targetBlockReason = built.blockReason
  } else if (integration === 'resolume') {
    const built = buildResolumeTarget(resolumeValue, resolumeActions)
    target = built.target
    targetBlockReason = built.blockReason
    if (resolumeValue.action !== '') derivedClass = resolumeDerivedSafetyClass(resolumeValue.action)
  } else {
    const built = buildAudioTarget(audioValue, showAudioNodesState.kind === 'loaded' ? showAudioNodesState.audioNodes : [])
    target = built.target
    targetBlockReason = built.blockReason
    if (audioValue.audioAction !== '') derivedClass = audioDerivedSafetyClass(audioValue.audioAction)
  }

  const safetyClass: SafetyClass | null = integration === 'mqtt' ? (mqttSafetyClass === '' ? null : mqttSafetyClass) : derivedClass

  let blockReason: string | null = null
  if (label.trim() === '') blockReason = 'A label is required.'
  else if (targetBlockReason !== null) blockReason = targetBlockReason
  else if (safetyClass === null) blockReason = 'Safety class required'

  const save = () => {
    if (blockReason !== null || target === null) return
    const payload: ConfigShowAction = { show: action.payload.show, label: label.trim(), description: action.payload.description, safetyClass: safetyClass as SafetyClass, target, idempotent: idempotencyValue(idempotent) }
    setSaving(true)
    setSaveError(null)
    setStale(null)
    guardedSave({
      loaded: action,
      read: () => getShowAction(action.id),
      write: () => putShowAction(action.id, payload),
    })
      .then((outcome) => {
        if (outcome.kind === 'saved') {
          onSaved(outcome.response)
          return
        }
        if (outcome.kind === 'stale') {
          setStale(outcome)
          return
        }
        setSaveError(outcome.reason)
      })
      .catch((err: unknown) => setSaveError(describeApiError(err)))
      .finally(() => setSaving(false))
  }

  return (
    <div className="sm-inspector">
      <p className="sm-eyebrow sm-eyebrow--accent" id="au-action-edit-heading">Editing · {action.payload.label}</p>

      {binding !== undefined && binding.state !== 'ok' && (
        <div className="sm-attn">
          <StatusPair tone={bindingTone(binding.state)} label={binding.state === 'broken' ? 'Binding broken' : 'Binding unknown'} />
          <div>
            <p className="sm-attn__fact">{binding.reason}</p>
            <p className="sm-attn__detail">Editing is available; invoking is disabled until the binding is resolved.</p>
          </div>
        </div>
      )}

      <div className="sm-inspector__group">
        <Field label="Label">{(props) => <Input {...props} value={label} onChange={(e) => setLabel(e.target.value)} />}</Field>
        <div className="sm-grid sm-grid--auto">
          <div className="sm-field">
            <span className="sm-field__label">Id</span>
            <p className="sm-data">{action.id}</p>
          </div>
          <div className="sm-field">
            <span className="sm-field__label">Integration</span>
            <p className="sm-data">{integration}</p>
          </div>
        </div>
        <p className="sm-small sm-faint">The ID and integration cannot be changed; create a new action to change either.</p>
      </div>

      {integration === 'fpp' && <FppTarget value={fppValue} onChange={setFppValue} fppInstances={model.fpp} />}
      {integration === 'mqtt' && <MqttTarget value={mqttValue} onChange={setMqttValue} />}
      {integration === 'resolume' && <ResolumeTarget value={resolumeValue} onChange={setResolumeValue} actionsState={resolumeActions} />}
      {integration === 'audio' && <AudioTarget value={audioValue} onChange={setAudioValue} nodesState={audioNodes} assetsState={audioAssets} showAudioNodesState={showAudioNodesState} sessionActions={sessionActions} />}

      <SafetyClassBlock
        integration={integration}
        derivedClass={derivedClass}
        decidedBy={decidingOperation(integration, fppValue, resolumeValue, audioValue)}
        mqttValue={mqttSafetyClass}
        onMqttChange={setMqttSafetyClass}
      />
      <IdempotencyBlock value={idempotent} onChange={setIdempotent} />

      {macroUsages.length === 0 ? (
        <p className="sm-small sm-muted">Not used by any macro in this show.</p>
      ) : (
        <div className="sm-attn">
          <div>
            <p className="sm-attn__fact">
              Used by{' '}
              {macroUsages.map((usage, index) => (
                <span key={usage.label}>
                  {index > 0 && '; '}
                  <strong>{usage.label}</strong> step{usage.stepNumbers.length > 1 ? 's' : ''} <span className="sm-data">{usage.stepNumbers.join(', ')}</span>
                </span>
              ))}
              .
            </p>
            <p className="sm-attn__detail">Saving changes what that macro does tonight.</p>
          </div>
        </div>
      )}

      <div className="sm-inspector__actions">
        <span className="sm-small sm-muted">
          {blockReason ?? (
            <>
              Creates version <span className="sm-data">{action.revision + 1}</span>
            </>
          )}
        </span>
        <div className="sm-btn-row">
          <Button variant="quiet" onClick={onCancel} disabled={saving}>
            Discard
          </Button>
          <Button variant="primary" onClick={save} disabled={saving || blockReason !== null || !canAuthor.allowed} title={!canAuthor.allowed ? canAuthor.reason : (blockReason ?? undefined)}>
            {saving ? 'Saving…' : 'Save action'}
          </Button>
        </div>
      </div>
      {stale !== null && <StaleWriteStrip stale={stale} onReload={onReloadAfterStale} />}
      {saveError !== null && <RuledStrip absence="failed" label="Save failed" fact={saveError} />}
      <RevisionHistory fetch={() => getShowActionRevisions(action.id)} reloadKey={`${action.id}:${action.revision}`} />

      <DeletePanel
        title="Delete this action"
        confirmNoun="the action's own label"
        confirmValue={action.payload.label}
        actionLabel="Delete action"
        deleting={deleting}
        error={deleteError}
        allowed={canAuthor.allowed}
        disallowedReason={canAuthor.allowed ? undefined : canAuthor.reason}
        onDelete={remove}
      >
        {macroUsages.length > 0 ? (
          <p className="sm-small sm-muted">Macro steps using this action will reference a deleted action.</p>
        ) : (
          <p className="sm-small sm-muted">Not used by any macro in this show.</p>
        )}
      </DeletePanel>
    </div>
  )
}

function MacroDraft({
  showId,
  actions,
  model,
  canAuthor,
  onCreated,
  onCancel,
}: {
  showId: string
  actions: readonly ShowActionConfigResponse[]
  model: ReturnType<typeof useModelContext>
  canAuthor: { allowed: boolean; reason?: string }
  onCreated: (response: ShowMacroConfigResponse) => void
  onCancel: () => void
}) {
  const [label, setLabel] = useState('')
  const [id, setId] = useState('')
  const [idTouched, setIdTouched] = useState(false)
  const [description, setDescription] = useState('')
  const [localActions, setLocalActions] = useState<ShowActionConfigResponse[]>([])
  const [creatingAction, setCreatingAction] = useState(false)
  const [actionId, setActionId] = useState('')
  const [stepId, setStepId] = useState('')
  const [fallbackClass, setFallbackClass] = useState<ConfigShowMacroLocalFallback['class']>('none')
  const [fallbackReason, setFallbackReason] = useState('')
  const [creating, setCreating] = useState(false)
  const [taken, setTaken] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)

  if (creatingAction) {
    return (
      <ActionDraft
        showId={showId}
        sessionActions={audioSessionActions([...actions, ...localActions])}
        model={model}
        canAuthor={canAuthor}
        onCreated={(response) => {
          setLocalActions((prev) => [...prev, response])
          setActionId(response.id)
          setCreatingAction(false)
        }}
        onCancel={() => setCreatingAction(false)}
      />
    )
  }

  const availableActions = (() => {
    const byId = new Map(actions.map((a) => [a.id, a]))
    for (const a of localActions) byId.set(a.id, a)
    return Array.from(byId.values())
  })()

  const onLabelChange = (value: string) => {
    setLabel(value)
    if (!idTouched) setId(slugify(value))
  }
  const onIdChange = (value: string) => {
    setId(value)
    setIdTouched(true)
  }

  let blockReason: string | null = null
  if (label.trim() === '') blockReason = 'A label is required.'
  else if (id.trim() === '') blockReason = 'An id is required.'
  else if (actionId === '') blockReason = 'A first step needs an action.'
  else if (stepId.trim() === '') blockReason = 'A first step needs an id.'
  else if (fallbackReason.trim() === '') blockReason = 'Fallback reason required'

  const create = () => {
    if (blockReason !== null) return
    const payload: ConfigShowMacro = {
      show: showId,
      label: label.trim(),
      description,
      steps: [{ id: stepId.trim(), action: actionId, onFailure: 'continue', onUnconfirmed: 'continue', localFallback: { class: fallbackClass, reason: fallbackReason.trim() } }],
    }
    setCreating(true)
    setTaken(false)
    setCreateError(null)
    guardedCreate({
      read: () => getShowMacro(id),
      write: () => putShowMacro(id, payload),
    })
      .then((outcome) => {
        if (outcome.kind === 'taken') {
          setTaken(true)
          return
        }
        if (outcome.kind === 'unreadable') {
          setCreateError(outcome.reason)
          return
        }
        onCreated(outcome.response)
      })
      .catch((err: unknown) => setCreateError(describeApiError(err)))
      .finally(() => setCreating(false))
  }

  return (
    <div className="sm-inspector">
      <p className="sm-eyebrow sm-eyebrow--accent" id="au-macro-draft-heading">Draft · new macro</p>

      <div className="sm-inspector__group">
        <Field label="Label">{(props) => <Input {...props} value={label} onChange={(e) => onLabelChange(e.target.value)} />}</Field>
        <Field label="Id" help="Fixed once created.">
          {(props) => <Input {...props} className="sm-data" value={id} onChange={(e) => onIdChange(e.target.value)} />}
        </Field>
        <Field label="Description · optional" help="One line, read above the step list.">
          {(props) => <Input {...props} value={description} onChange={(e) => setDescription(e.target.value)} />}
        </Field>
      </div>

      <div className="sm-inspector__group">
        <p className="sm-eyebrow sm-flat">Step 1</p>
        <Field
          label="Action"
          help={
            <>
              This show only.{' '}
              <button type="button" className="sm-linkbutton" onClick={() => setCreatingAction(true)}>
                New action
              </button>{' '}
              keeps this draft.
            </>
          }
        >
          {(props) => (
            <Select {...props} value={actionId} onChange={(e) => setActionId(e.target.value)}>
              <option value="">Select an action</option>
              {availableActions.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.payload.label} · {a.payload.target.integration}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label="Step id" help="Must be unique within this macro.">
          {(props) => <Input {...props} className="sm-data" value={stepId} onChange={(e) => setStepId(e.target.value)} />}
        </Field>
        <Field label="Fallback class">
          {(props) => (
            <Select {...props} value={fallbackClass} onChange={(e) => setFallbackClass(e.target.value as ConfigShowMacroLocalFallback['class'])}>
              {FALLBACK_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label="Fallback reason" help="Required. What an operator reads while the coordinator is unreachable.">
          {(props) => <Input {...props} value={fallbackReason} onChange={(e) => setFallbackReason(e.target.value)} />}
        </Field>
        <p className="sm-small sm-muted">
          On-failure and on-unconfirmed start at <span className="sm-data">continue</span>. Change them in the step editor.
        </p>
      </div>

      <p className="sm-small sm-muted">
        Creates the macro with 1 step and opens it in the step editor. Up to <span className="sm-data">32</span> steps.
      </p>

      {taken && <RuledStrip absence="failed" label="Id taken" fact={<span className="sm-data">{id}</span>} detail="Already names a macro in this show." />}
      {createError !== null && <RuledStrip absence="failed" label="Save failed" fact={createError} />}

      <div className="sm-inspector__actions">
        <span className="sm-small sm-muted">
          {blockReason ?? (
            <>
              Creates <span className="sm-data">{id}</span>
            </>
          )}
        </span>
        <div className="sm-btn-row">
          <Button variant="quiet" onClick={onCancel} disabled={creating}>
            Discard
          </Button>
          <Button variant="primary" onClick={create} disabled={creating || blockReason !== null || !canAuthor.allowed} title={!canAuthor.allowed ? canAuthor.reason : (blockReason ?? undefined)}>
            {creating ? 'Creating…' : 'Create macro'}
          </Button>
        </div>
      </div>
    </div>
  )
}

function RunViewer({ runId, onClose }: { runId: string; onClose: () => void }) {
  const [state, setState] = useState<{ kind: 'loading' } | { kind: 'loaded'; run: MacroRun } | { kind: 'failed'; reason: string }>({ kind: 'loading' })

  useEffect(() => {
    let cancelled = false
    setState({ kind: 'loading' })
    getMacroRun(runId)
      .then((response) => {
        if (!cancelled) setState({ kind: 'loaded', run: response.run })
      })
      .catch((err: unknown) => {
        if (!cancelled) setState({ kind: 'failed', reason: describeApiError(err) })
      })
    return () => {
      cancelled = true
    }
  }, [runId])

  if (state.kind === 'loading') {
    return (
      <div className="sm-inspector">
        <RuledStrip absence="loading" label="Reading" fact="Loading run details." />
      </div>
    )
  }
  if (state.kind === 'failed') {
    return (
      <div className="sm-inspector">
        <RuledStrip absence="failed" label="Read failed" fact={state.reason} />
      </div>
    )
  }

  const { run } = state

  return (
    <div className="sm-inspector">
      <p className="sm-eyebrow sm-eyebrow--accent" id="au-run-viewer-heading">Run detail</p>
      <p className="sm-small sm-muted">
        Started <span className="sm-data">{formatClock(run.createdAt) ?? 'an unrecorded time'}</span>
        {run.finishedAt !== null && (
          <>
            , finished <span className="sm-data">{formatClock(run.finishedAt)}</span>
          </>
        )}{' '}
        · version <span className="sm-data">{run.macroRevision}</span> · by {run.issuerPrincipalName} <span className="sm-data">{run.trigger}</span>
      </p>

      <div className="sm-inspector__group">
        <p className="sm-small">
          <StatusPair tone={run.state === 'running' ? 'pending' : run.completed === true ? 'good' : 'unknown'} label={run.state === 'running' ? 'Running' : run.completed === true ? 'Completed' : 'Not completed'} />
        </p>
        <p className="sm-small">
          <StatusPair tone={run.confirmed === true ? 'good' : run.state === 'running' ? 'pending' : 'warn'} label={run.confirmed === true ? 'Confirmed' : run.state === 'running' ? 'Pending' : 'Not confirmed'} />
        </p>
        {run.reason !== '' && <p className="sm-small sm-muted">{run.reason}</p>}
      </div>

      <ol className="sm-plain-list">
        {run.steps.map((step) => (
          <li key={step.stepId}>
            <span className="sm-data">{step.stepIndex + 1}</span> <span className="sm-data">{step.stepId}</span>{' '}
            <StatusPair tone={stepOutcomeTone(step.outcome, step.state)} label={step.outcome ?? step.state} />
            <br />
            <span className="sm-small sm-muted">
              {step.dispatchedAt === null ? 'Not dispatched.' : `Dispatched ${formatClock(step.dispatchedAt) ?? ''}`}
              {step.resolvedAt !== null && ` · resolved ${formatClock(step.resolvedAt) ?? ''}`}
            </span>
            <br />
            <span className="sm-small sm-muted">{step.outcomeReason}</span>
          </li>
        ))}
      </ol>
      {run.attributionDegraded && (
        <p className="sm-small">
          <StatusPair tone="warn" label="Attribution degraded" /> This run may be missing from the audit log. The step outcomes above are correct.
        </p>
      )}

      <div className="sm-inspector__actions">
        <Button variant="quiet" onClick={onClose}>
          Close
        </Button>
      </div>
    </div>
  )
}
