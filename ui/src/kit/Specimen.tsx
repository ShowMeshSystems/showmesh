import { useState } from 'react'
import {
  AttentionRow,
  BlankingPlate,
  Button,
  ButtonRow,
  ButtonRule,
  Callout,
  Choice,
  ChoiceGroup,
  ChoiceRow,
  ChromeBar,
  ChromeProgress,
  ChromeStop,
  ClockSkewStrip,
  FPPPluginReportsRefusedBanner,
  StickyBanners,
  StopHoldBanner,
  WeatherDelayBanner,
  WeatherDelayHeldBanner,
  WeatherDelayQuestionBanner,
  ConfirmDialog,
  WindowDialog,
  ConnectionPill,
  CopyButton,
  DefinitionStrip,
  RevisionDiff,
  DeletePanel,
  Drawer,
  Field,
  FieldGrid,
  Freshness,
  Input,
  LifecycleCommands,
  Notice,
  NotWired,
  NotWiredBanner,
  OneTimeSecret,
  PreviewGrid,
  PreviewTile,
  RadioCardList,
  ReorderButtons,
  ActionList,
  RailBadge,
  RuledStrip,
  AbsenceLabel,
  Section,
  Segmented,
  Select,
  Slider,
  StatTile,
  StatusPair,
  Table,
  TileCount,
  Tiles,
  TableWrap,
  Workbench,
} from './index'
import './styles/index.css'
import './styles/specimen.css'

type Theme = 'dark' | 'light' | 'contrast'
type Density = 'default' | 'compact'

const THEMES = [
  { value: 'dark' as const, label: 'Dark' },
  { value: 'light' as const, label: 'Light' },
  { value: 'contrast' as const, label: 'High contrast' },
]

const DENSITIES = [
  { value: 'default' as const, label: 'Default' },
  { value: 'compact' as const, label: 'Compact' },
]

const DEPTHS = [
  { token: '--sunken', use: 'Wells, inset tracks, code' },
  { token: '--bg', use: 'Page canvas' },
  { token: '--surface', use: 'Rail, top bar, forms, tables' },
  { token: '--raised', use: 'State blocks, elevated context' },
]

const ACCENT = [
  { token: '--accent-bg', use: 'Selected row, active tab wash' },
  { token: '--accent-border', use: 'Quiet edges, dividers in accent context' },
  { token: '--accent', use: 'Rest: primary action, links, current' },
  { token: '--accent-hover', use: 'Pointer over' },
  { token: '--accent-active', use: 'Pressed, and the focus ring base' },
]

const TONES = [
  { tone: 'good' as const, word: 'Healthy', token: '--good-fg / bg / border', use: 'Observed, current, within threshold' },
  { tone: 'warn' as const, word: 'Degraded', token: '--warn-fg / bg / border', use: 'Stale, restarting, superseded, conflicted' },
  { tone: 'bad' as const, word: 'Failed', token: '--bad-fg / bg / border', use: 'Observed failure with a stated reason' },
  { tone: 'unknown' as const, word: 'Unknown', token: '--unk-fg / bg / border', use: 'Unobserved, never collected, signed out' },
]

const TYPE_ROLES = [
  { cls: 'sm-display', sample: 'Run of Show', role: 'display', spec: '25 / 1.15 / 700 / −.02em · page titles only' },
  { cls: 'sm-heading', sample: 'Presentation path', role: 'heading', spec: '20 / 1.2 / 600 / −.015em · section h2' },
  { cls: 'sm-subhead', sample: 'Program output routing', role: 'subhead', spec: '15 / 1.3 / 600 · field-group h3' },
  { cls: 'sm-body', sample: 'FPP remains authoritative for its own schedule, playlist order, and playhead.', role: 'body', spec: '14 / 1.5 / 400 · prose, labels, controls' },
  { cls: 'sm-small sm-muted', sample: 'Helper text appears only when it changes the decision.', role: 'small', spec: '12.5 / 1.45 / 400 · helper, detail, captions' },
  { cls: 'sm-meta sm-faint', sample: 'Freshness · Version · Source', role: 'meta', spec: '11 / 1.35 / 600 mono / .09em caps · labels' },
  { cls: 'sm-data', sample: 'version 47 · 21:04:11.882 · a3f91c2', role: 'data', spec: '13 / 1.4 / 500 mono tabular · values, IDs' },
]

const STRIPS = [
  { absence: 'loading' as const, label: 'Loading', fact: 'Waiting for the first snapshot' },
  { absence: 'empty' as const, label: 'Empty', fact: 'No cues authored yet', detail: <>A cue binds a transition step to a playlist item. <a href="#specimen-states">Add the first cue</a></> },
  { absence: 'stale' as const, label: 'Stale · 4 m 12 s', fact: 'Pipeline state pre-dates the current stream gap', detail: <>Stale is unknown, never healthy. <a href="#specimen-states">Re-fetch snapshot</a></> },
  { absence: 'failed' as const, label: 'Failed · retry', fact: 'Discovery did not complete', detail: <>The agent on <span className="sm-data">node-04</span> did not answer in 5 s. <a href="#specimen-states">Run discovery again</a></> },
  { absence: 'unavailable' as const, label: 'Unavailable', fact: 'Source does not support this field', detail: 'FPP 7.x does not report per-output current. Nothing to retry.' },
  { absence: 'unobserved' as const, label: 'Unobserved', fact: <>No collector has ever returned <span className="sm-data">audio.route.owner</span></>, detail: 'Distinct from a failed read. Nothing to retry.' },
  { absence: 'signedOut' as const, label: 'Signed out', fact: 'Reads are open; writes are not', detail: <>You can see this show. <a href="#specimen-states">Sign in</a> to change it.</> },
  { absence: 'noPermission' as const, label: 'No permission', fact: <>Missing scope <span className="sm-data">config:write</span></>, detail: 'A refusal from a healthy coordinator, not a connection problem.' },
]

const ROWS = [
  { node: 'Barn roof', signal: 'surface.pipeline.state', tone: 'good' as const, word: 'Playing', fresh: 'Current', stale: false, at: '21:04:11' },
  { node: 'Driveway arch', signal: 'surface.pipeline.state', tone: 'warn' as const, word: 'Restarting', fresh: 'Stale · 4 m 12 s', stale: true, at: '20:59:59' },
  { node: 'Front hedge', signal: 'audio.route.owner', tone: 'unknown' as const, word: 'Unobserved', fresh: 'Never collected', stale: false, at: 'not collected' },
  { node: 'Pump house', signal: 'node.controlplane.state', tone: 'bad' as const, word: 'Offline', fresh: 'Last will received', stale: false, at: '20:41:07' },
]

const RAIL_STEP_STATES = [
  { status: 'done', glyph: '✓ ', label: 'Cycle 1', detail: 'Complete' },
  { status: 'stopped', glyph: '⚠ ', label: 'Cycle 2', detail: 'Stopped: the operator ended it early' },
  { status: 'error', glyph: '✕ ', label: 'Cycle 3', detail: 'Error: the player restarted mid-show' },
  { status: 'unknown', glyph: '? ', label: 'Cycle 4', detail: 'Not confirmed: the coordinator could not determine how this cycle ended' },
]

const RAIL_STATES = [
  { cls: 'sm-spec-rail__row sm-spec-rail__row--current', name: 'Current', note: 'accent edge + wash + weight' },
  { cls: 'sm-spec-rail__row sm-spec-rail__row--hover', name: 'Hover', note: 'raised + neutral edge' },
  { cls: 'sm-spec-rail__row sm-spec-rail__row--focus', name: 'Focus', note: 'inset focus ring' },
  { cls: 'sm-spec-rail__row sm-spec-rail__row--off', name: 'Unavailable', note: 'no scope for this destination' },
]

function SpecSection({ number, title, detail, id, children }: { number: string; title: string; detail?: string; id: string; children: React.ReactNode }) {
  return (
    <section className="sm-spec-section" aria-labelledby={id}>
      <p className="sm-eyebrow">{number}</p>
      <h2 className="sm-section__title" id={id}>{title}</h2>
      {detail !== undefined && <p className="sm-section__detail">{detail}</p>}
      {children}
    </section>
  )
}

/**
 * The element kit, rendered whole. This page is the acceptance gate for the
 * visual language and the reference for adding an element the screen mocks
 * did not cover: compose from what is here, or it does not ship.
 */
export function Specimen() {
  const [theme, setTheme] = useState<Theme>('dark')
  const [density, setDensity] = useState<Density>('default')
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [windowOpen, setWindowOpen] = useState(false)
  const [confirmBusy, setConfirmBusy] = useState(false)
  const [choiceGroupValue, setChoiceGroupValue] = useState<string[]>(['node-a'])
  const [sliderValue, setSliderValue] = useState(72)
  const [radioCardValue, setRadioCardValue] = useState('1,2')

  return (
    <div className="sm sm-spec" data-theme={theme} data-density={density}>
      <header className="sm-spec-head">
        <div className="sm-spec-head__left">
          <span className="sm-brand" aria-hidden="true">SM</span>
          <span className="sm-subhead">ShowMesh Operator</span>
          <span className="sm-meta sm-faint">Element kit</span>
        </div>
        <div className="sm-spec-head__right">
          <Segmented label="Theme" value={theme} options={THEMES} onChange={setTheme} />
          <Segmented label="Density" value={density} options={DENSITIES} onChange={setDensity} />
        </div>
      </header>

      <div className="sm-spec-body">
        <section className="sm-spec-section sm-spec-section--lead" aria-labelledby="specimen-lead">
          <p className="sm-eyebrow sm-eyebrow--accent">Foundation</p>
          <h1 className="sm-page__title" id="specimen-lead">A restrained, technical system for show-time decisions</h1>
          <p className="sm-spec-lead">
            Dark is the show-time default, light is for daylight setup, and high contrast is an operator setting. Green, amber and red are for labelled status only.
          </p>
          <DefinitionStrip
            items={[
              { term: 'Typeface', value: 'Archivo', detail: 'Grotesque, tight apertures, holds at 11px' },
              { term: 'Metadata face', value: 'JetBrains Mono', detail: 'IDs, timestamps, evidence labels' },
              { term: 'Accent', value: <span className="sm-data sm-spec-accent-value">oklch(.845 .112 181)</span>, detail: 'Hue held from the current build' },
              { term: 'Rhythm', value: <span className="sm-data">4 px</span>, detail: '4 · 8 · 12 · 16 · 24 · 32 · 48' },
            ]}
          />
        </section>

        <SpecSection number="01 · Surfaces" id="specimen-surfaces" title="Four depths, and hairlines do the grouping" detail="Panels signal a meaningfully different context, state, or confirmation. An ordinary group of fields gets a heading and a divider, not a card.">
          <div className="sm-spec-swatches">
            {DEPTHS.map((depth) => (
              <div key={depth.token} className="sm-spec-swatch">
                <div className="sm-spec-swatch__chip" style={{ background: `var(${depth.token})` }} />
                <div>
                  <div className="sm-data">{depth.token}</div>
                  <div className="sm-small sm-muted">{depth.use}</div>
                </div>
              </div>
            ))}
            <div className="sm-spec-swatch">
              <div className="sm-spec-swatch__chip sm-spec-swatch__chip--rules" />
              <div>
                <div className="sm-data">--border / --border-strong</div>
                <div className="sm-small sm-muted">Hairline · control edge</div>
              </div>
            </div>
          </div>
        </SpecSection>

        <SpecSection number="02 · Accent ramp" id="specimen-accent" title="One accent, five stops, real interaction states" detail="Five named stops, not one flat accent with a brightness filter for hover. A filter reads as an accident under high contrast.">
          <div className="sm-spec-ramp">
            {ACCENT.map((stop) => (
              <div key={stop.token} className="sm-spec-ramp__cell">
                <div className="sm-spec-ramp__chip" style={{ background: `var(${stop.token})`, borderColor: stop.token === '--accent-bg' ? 'var(--accent-border)' : 'transparent' }} />
                <div className="sm-data sm-spec-ramp__name">{stop.token}</div>
                <div className="sm-small sm-muted">{stop.use}</div>
              </div>
            ))}
          </div>
        </SpecSection>

        <SpecSection number="03 · Evidence colour" id="specimen-status" title="Status is a labelled pair, never a colour alone" detail="Every status surface renders a glyph and a word as well as a fill. All four tones sit at matched lightness and chroma, so amber never reads louder than green.">
          <div className="sm-grid sm-grid--auto sm-spec-tones">
            {TONES.map((entry) => (
              <div key={entry.tone} className={`sm-evidence sm-evidence--${entry.tone}`}>
                <StatusPair tone={entry.tone} label={entry.word} size="lg" />
                <div className={`sm-data sm-spec-tone__token sm-spec-tone__token--${entry.tone}`}>{entry.token}</div>
                <div className="sm-small sm-muted sm-spec-tone__use">{entry.use}</div>
              </div>
            ))}
          </div>
          <Callout>
            A dashed edge belongs only to an unobserved state block, never a generic unknown status.
          </Callout>
        </SpecSection>

        <SpecSection number="04 · Type scale" id="specimen-type" title="Seven roles, and mono is an accent">
          <div className="sm-spec-type">
            {TYPE_ROLES.map((role) => (
              <div key={role.role} className="sm-spec-type__row">
                <div className={role.cls}>{role.sample}</div>
                <div>
                  <div className="sm-data">{role.role}</div>
                  <div className="sm-small sm-muted">{role.spec}</div>
                </div>
              </div>
            ))}
          </div>
        </SpecSection>

        <SpecSection number="05 · Controls" id="specimen-controls" title="One primary action, and secondary means secondary" detail="34px on a pointer, 48px minimum where the shell is touched with gloves. Destructive controls sit physically apart from the save path.">
          <ButtonRow>
            <Button variant="primary">Save changes</Button>
            <Button>Test connection</Button>
            <Button variant="quiet">Cancel</Button>
            <ButtonRule />
            <Button variant="danger">Revoke credential</Button>
            <Button disabled={true}>Apply · needs scope</Button>
          </ButtonRow>
          <div className="sm-spec-gloved">
            <Button variant="primary" size="gloved">Start night</Button>
            <Button size="gloved">Run readiness</Button>
            <span className="sm-small sm-muted">48px: transport, lifecycle commands, macro Run, sign-in and bootstrap fields.</span>
          </div>
          <FieldGrid>
            <Field label="FPP endpoint address" help="Reachable from the coordinator, not the browser.">
              {(props) => <Input defaultValue="10.20.0.14" {...props} />}
            </Field>
            <Field label="Program output group" help="Resolved from server inventory.">
              {(props) => (
                <Select defaultValue="left" {...props}>
                  <option value="left">House left · 2 ch free</option>
                  <option value="right">House right · 2 ch free</option>
                </Select>
              )}
            </Field>
            <Field label="Idle output" error="The coordinator rejected an empty value at version 47.">
              {(props) => <Input defaultValue="" {...props} />}
            </Field>
          </FieldGrid>
          <ChoiceRow>
            <Choice type="checkbox" defaultChecked={true} label="Emit LTC on this route" />
            <Choice type="radio" name="specimen-mode" defaultChecked={true} label="Show mode" />
            <Choice type="radio" name="specimen-mode" label="Program mode" />
          </ChoiceRow>
          <ChoiceGroup
            label="Audio target nodes"
            help={choiceGroupValue.length === 0 ? 'No nodes selected: plays on the program+ltc node.' : undefined}
            options={[
              { value: 'node-a', label: 'node-a', secondary: 'alsa_output.usb-Focusrite_Scarlett_2i2_USB-00.analog-stereo' },
              { value: 'node-b', label: 'node-b', secondary: 'alsa_output.usb-Focusrite_Scarlett_2i2_USB-00.analog-stereo' },
            ]}
            value={choiceGroupValue}
            onChange={setChoiceGroupValue}
          />
          <p className="sm-small sm-muted">
            Two nodes sharing one route. The long device string proves the choice wraps at phone width.
          </p>
          <Slider
            label="Brightness ceiling"
            value={sliderValue}
            min={0}
            max={100}
            valueLabel={`${sliderValue}%`}
            onChange={(e) => setSliderValue(Number(e.target.value))}
          />
          <Slider label="Brightness ceiling, no reading yet" value={0} min={0} max={100} unknown />
          <div className="sm-inline-row">
            <Input aria-label="Pairing code" placeholder="XXXX-XXXX" defaultValue="AB12-CD34" className="sm-input--narrow" />
            <Button variant="primary">Pair</Button>
          </div>
          <p className="sm-small sm-muted">
            <span className="sm-data">.sm-input--narrow</span>: a short, fixed-format value next to a button, such as a pairing code.
          </p>
          <div className="sm-inline-row">
            <Input aria-label="Player id" defaultValue="barn-player" className="sm-input--id" />
            <Input aria-label="Player address" defaultValue="http://barn-player.local" className="sm-input--address" />
          </div>
          <p className="sm-small sm-muted">
            <span className="sm-data">.sm-input--id</span> and <span className="sm-data">.sm-input--address</span>: an
            endpoint id and its address in one inline row, capped so the row keeps its buttons.
          </p>
          <div className="sm-inline-row sm-inline-row--end">
            <Field label="Player id">{(props) => <Input {...props} defaultValue="barn-player" />}</Field>
            <Button variant="quiet">Remove</Button>
          </div>
          <p className="sm-small sm-muted">
            <span className="sm-data">.sm-inline-row--end</span>: labelled fields with buttons in one row. The buttons
            sit level with the inputs, not the labels.
          </p>
          <div className="sm-inline-row sm-inline-row--end">
            <Field label="Host id" help="Lowercase letters, numbers and hyphens.">{(props) => <Input {...props} defaultValue="barn-player" className="sm-input--id" />}</Field>
            <Field label="Host name">{(props) => <Input {...props} defaultValue="Barn-Player" className="sm-input--id" />}</Field>
            <Button variant="quiet">Remove</Button>
          </div>
          <p className="sm-small sm-muted">
            The same row with help under one field: the inputs and buttons stay level.
          </p>
          <RadioCardList
            label="Program channels"
            help="Channel pairs this output reports."
            options={[
              { value: '1,2', title: 'Channels 1 and 2', desc: 'Timecode can use 3 or 4.' },
              { value: '3,4', title: 'Channels 3 and 4', desc: 'Timecode can use 1 or 2.' },
            ]}
            value={radioCardValue}
            onChange={setRadioCardValue}
          />
          <RadioCardList
            label="Timecode channel"
            help="A channel another choice already uses is shown greyed, with the reason."
            options={[
              { value: '1', title: 'Channel 1', desc: 'Program audio uses this channel.', disabled: true },
              { value: '2', title: 'Channel 2', desc: 'Program audio uses this channel.', disabled: true },
              { value: '3', title: 'Channel 3' },
              { value: '4', title: 'Channel 4' },
            ]}
            value="3"
            onChange={() => {}}
          />
          <Segmented
            label="Clock source"
            value="external"
            options={[
              { value: 'external', label: "This node's PTP service" },
              { value: 'managed', label: 'ShowMesh starts its own PTP', disabled: true, reason: 'This node already runs its own PTP service.' },
            ]}
            onChange={() => {}}
          />
          <p className="sm-small sm-muted">
            A segment that cannot be chosen goes inert on its own, and the screen states why beside the control.
          </p>
        </SpecSection>

        <SpecSection number="06 · State blocks" id="specimen-states" title="Absence should not look like a card containing data" detail="The ruled strip is the default. The blanking plate is for a whole region that cannot render.">
          <div className="sm-strips__title">
            <span className="sm-spec-mark">A</span>
            <span className="sm-subhead">Ruled strip, the default</span>
            <span className="sm-small sm-muted">In-place, in-row. No fill, no radius, no card.</span>
          </div>
          {STRIPS.map((strip) => (
            <RuledStrip key={strip.label} absence={strip.absence} label={strip.label} fact={strip.fact} detail={strip.detail} />
          ))}

          <div className="sm-strips__title">
            <span className="sm-spec-mark">A2</span>
            <span className="sm-subhead">Absence label, inside a narrow cell</span>
            <span className="sm-small sm-muted">The word alone. One ruled strip below the group says why.</span>
          </div>
          <DefinitionStrip
            items={[
              { term: 'Ceiling', value: <AbsenceLabel absence="unavailable" label="Unavailable" /> },
              { term: 'Effective output', value: <AbsenceLabel absence="unavailable" label="Unavailable" /> },
              { term: 'Fade', value: <AbsenceLabel absence="unobserved" label="Unobserved" /> },
            ]}
          />
          <RuledStrip absence="unavailable" label="Unavailable" fact="This player does not report brightness because the ShowMesh plugin on it is not loaded or is too old. Install or reinstall it in FPP's Plugin Manager." />

          <div className="sm-strips__title sm-spec-plate-title">
            <span className="sm-spec-mark">B</span>
            <span className="sm-subhead">Blanking plate, whole region</span>
            <span className="sm-small sm-muted">Hatch runs in the gutter only. Copy sits on clean surface.</span>
          </div>
          <div className="sm-spec-plates">
            <BlankingPlate
              absence="unobserved"
              stamp="No sig"
              eyebrow="Audio routing · unobserved"
              title="This node has never reported an audio inventory"
              detail="Agent did not answer in 5 s. Run discovery again."
              actions={<><Button>Run discovery</Button><Button variant="quiet">Enter a route manually</Button></>}
            />
            <BlankingPlate
              absence="noPermission"
              stamp="Perm"
              eyebrow="Access · insufficient permission"
              title={<>Your token is missing <span className="sm-data sm-spec-plate-scope">config:write</span></>}
              detail="The coordinator answered normally and refused. Principals and credentials stay hidden until a token with this scope is used."
              actions={<Button>Use a different token</Button>}
            />
          </div>
          <Callout>
            The dashed stamp and dashed underline mark absent evidence. They never borrow the shape of a settled
            state; generic unknown statuses retain a solid edge.
          </Callout>

          <div className="sm-strips__title sm-spec-plate-title">
            <span className="sm-spec-mark">C</span>
            <span className="sm-subhead">Not wired, a control with no endpoint</span>
            <span className="sm-small sm-muted">Drawn to its final shape, inert, and loud about it.</span>
          </div>
          <NotWiredBanner
            what="Firing an announcement"
            missing={<code className="sm-data">POST /cues/{'{id}'}/fire</code>}
            detail="This is not an absence of evidence. The screen is complete and the coordinator is not."
          />
          <ButtonRow>
            <NotWired>
              <Button variant="primary">Fire</Button>
            </NotWired>
            <NotWired>
              <Button>Fire and hold the bed</Button>
            </NotWired>
          </ButtonRow>
          <Tiles>
            <StatTile label="Enclosure temperature" value="" detail="No source reports this yet." notWired />
          </Tiles>
          <Callout>
            Amber, not red: nothing has failed. The tag rides on the control, and the control is forced disabled.
          </Callout>

          <div className="sm-strips__title sm-spec-plate-title">
            <span className="sm-spec-mark">D</span>
            <span className="sm-subhead">Notice, a refusal in two lines</span>
            <span className="sm-small sm-muted">Headline plus explanation, bordered so it reads as different from Callout.</span>
          </div>
          <Notice
            tone="bad"
            headline="This page and the coordinator disagree about which host you are on, so the sign-in was refused as a cross-site request."
            explanation="Usually a proxy in front of ShowMesh rewriting the Host header. Check that, or use a token instead."
          />
          <Notice
            tone="warn"
            headline={<>Too many attempts from this network right now. Wait <span className="sm-data">30s</span> and try again.</>}
            explanation="This is a rate limit on the network you are on, not a lockout on your account. Nothing is disabled."
          />

          <div className="sm-strips__title sm-spec-plate-title">
            <span className="sm-spec-mark">E</span>
            <span className="sm-subhead">Lifecycle rail step</span>
            <span className="sm-small sm-muted">Every status a finished cycle can render. A record with no evidence gets the dashed unknown edge, never the not-wired hatch.</span>
          </div>
          <div className="sm-rail-strip">
            <p className="sm-rail-strip__title">Rail</p>
            {RAIL_STEP_STATES.map((step) => (
              <div key={step.status} className={`sm-rail-strip__step sm-rail-strip__step--${step.status}`}>
                <p className="sm-rail-strip__label">
                  <span aria-hidden="true">{step.glyph}</span>
                  {step.label}
                </p>
                <p className="sm-rail-strip__detail">{step.detail}</p>
              </div>
            ))}
          </div>
          <Callout>
            Stopped and error keep a solid edge. Unknown, a cycle never reported, keeps the dashed edge.
          </Callout>
        </SpecSection>

        <SpecSection number="07 · Shell chrome" id="specimen-shell" title="Rail owns intent. The top bar owns the installation." detail="Mode, session, connection and principal belong in one persistent context bar, not stacked in a rail footer where nothing reads them.">
          <div className="sm-spec-shell">
            <ChromeBar
              showPicker={<button type="button" className="sm-showpicker"><span className="sm-meta sm-faint">Show</span>Winter Ridge 2026<span aria-hidden="true" className="sm-faint">▾</span></button>}
              mode={<span className="sm-mode-badge">Show mode</span>}
              nowPlaying={
                <>
                  <span className="sm-meta sm-faint">Now</span>
                  <span className="sm-truncate">Carol of the Bells</span>
                  <span className="sm-data sm-muted">1:42 / 2:48</span>
                  <span className="sm-small sm-faint sm-truncate">cycle 3 · next in 1:06</span>
                </>
              }
              connection={<ConnectionPill state="degraded" label="Reconnecting · 8 s" />}
              principal={<span className="sm-small sm-muted">erbartos</span>}
              emergency={<ChromeStop stopLabel="Emergency stop" onStop={() => {}} moreLabel="More emergency stop levels" onMore={() => {}} moreExpanded={false} />}
            />
            <ChromeProgress value={0.61} label="Position in the current item" />
            <ClockSkewStrip>This browser&rsquo;s clock is about 4 m 12 s behind the coordinator&rsquo;s. Ages shown here are off by that much.</ClockSkewStrip>
            <WeatherDelayBanner
              kindLabel="Weather delay"
              elapsedLabel="Started 6 m 12 s ago"
              startedByLabel="Started by operator"
              savedLabel="Saved"
              resume={{ label: 'Resume', onClick: () => {}, disabled: false, busy: false }}
              cancelNight={{ label: 'Cancel night', onClick: () => {}, disabled: false, busy: false }}
            />
            <WeatherDelayBanner
              unknown
              kindLabel="Weather delay state unknown"
              elapsedLabel="Could not read whether a weather delay is active. Check the connection before running the display."
            />
            <StickyBanners>
              <WeatherDelayBanner
                kindLabel="Weather delay"
                elapsedLabel="Started 6 m 12 s ago"
                startedByLabel="Started by operator"
                groups={[
                  { id: 'stage', label: 'Stage lighting', confirmedLabel: 'Confirmed dark for 4 m' },
                  { id: 'trees', label: 'Trees', unknownLabel: 'Dark not confirmed, could not refresh' },
                  {
                    id: 'projection',
                    label: 'Projection',
                    notDarkMembers: [{ label: 'Resolume proj-01', reason: 'A layer is still producing output.' }],
                  },
                ]}
                resume={{ label: 'Resume', onClick: () => {}, disabled: false, busy: false }}
                cancelNight={{ label: 'Cancel night', onClick: () => {}, disabled: false, busy: false }}
              />
            </StickyBanners>
            <StopHoldBanner
              message="The show is stopped. Press Resume on Live Control to start the show playlist from its first song."
              detail="Stopped at 20:41 by operator"
            />
            <WeatherDelayHeldBanner
              messages={['FPP fpp-01 is held dark from an earlier weather delay. Resume to open its gate.']}
              resume={{ label: 'Resume', onClick: () => {}, disabled: false, busy: false }}
            />
            <WeatherDelayQuestionBanner
              reason="A severe thunderstorm warning is in effect."
              countdownLabel="0:22 left"
              consequenceLabel="A weather delay starts when this runs out."
              askedLabel="Asked at 20:41"
              start={{ label: 'Start weather delay', onClick: () => {}, disabled: false, busy: false }}
              dismiss={{ label: 'Dismiss', onClick: () => {}, disabled: false, busy: false }}
            />
            <WeatherDelayQuestionBanner
              reason="Too little of the night would remain after this warning expires."
              countdownLabel="2:47 left"
              consequenceLabel="The night is cancelled when this runs out."
              askedLabel="Asked at 20:41"
              expiresLabel="Warning ends at 21:10"
              start={{ label: 'Start weather delay', onClick: () => {}, disabled: false, busy: false }}
              cancelNight={{ label: 'Cancel night', onClick: () => {}, disabled: false, busy: false }}
              dismiss={{ label: 'Dismiss', onClick: () => {}, disabled: false, busy: false }}
              error="This question already expired. Nothing was changed."
            />
            <WeatherDelayQuestionBanner
              reason="A severe thunderstorm warning is in effect."
              askedLabel="Asked at 20:41"
              dismiss={{ label: 'Dismiss', onClick: () => {}, disabled: false, busy: false }}
              error="This question already expired. Nothing was changed."
            />
            <FPPPluginReportsRefusedBanner instances={[{ instanceId: 'bench-fpp' }]} />
            <div className="sm-spec-shell__body">
              <nav className="sm-spec-rail" aria-label="Rail specimen">
                <p className="sm-rail__group">Operate</p>
                <span className="sm-rail__link sm-spec-rail__link" aria-current="page">Show Night<span className="sm-rail__badge sm-rail__badge--live">LIVE</span></span>
                <span className="sm-rail__link sm-spec-rail__link">Dashboard</span>
                <span className="sm-rail__link sm-spec-rail__link">Live Control<RailBadge tone="bad" count={1} /></span>
                <p className="sm-rail__group">Author</p>
                <span className="sm-rail__link sm-spec-rail__link">Shows</span>
                <span className="sm-rail__link sm-spec-rail__link">Assets</span>
                <p className="sm-rail__group">System</p>
                <span className="sm-rail__link sm-spec-rail__link">Monitor<RailBadge tone="warn" count={3} /></span>
                <span className="sm-rail__link sm-spec-rail__link">Settings</span>
                <div className="sm-rail__footer">
                  <div className="sm-rail__account">
                    <span className="sm-small sm-muted">operator</span>
                    <Button variant="quiet" size="compact">Sign out</Button>
                    <span className="sm-small sm-faint">Phone width only. Wider, the bar carries these.</span>
                  </div>
                </div>
              </nav>
              <div className="sm-spec-shell__pane">
                <p className="sm-meta sm-faint">Rail states</p>
                <div className="sm-spec-rail-states">
                  {RAIL_STATES.map((state) => (
                    <div key={state.name} className={state.cls}>
                      {state.name}
                      <span className="sm-small sm-faint">{state.note}</span>
                    </div>
                  ))}
                </div>
                <p className="sm-small sm-muted sm-spec-rail-note">
                  Seven destinations, not twenty-five. Counts on the rail are attention counts, never inventory
                  counts: a badge means an operator has something to do.
                </p>
              </div>
            </div>
          </div>
        </SpecSection>

        <SpecSection number="08 · Evidence table" id="specimen-table" title="Dense rows, tabular numbers, local overflow" detail="Wide tables scroll inside their own container; the page never gains horizontal scrolling. Freshness rides in the row, not in a banner above it.">
          <TableWrap label="Signal evidence specimen">
            <Table>
              <thead>
                <tr>
                  <th>Node</th>
                  <th>Signal</th>
                  <th>Value</th>
                  <th>Freshness</th>
                  <th className="sm-table__num">Observed</th>
                </tr>
              </thead>
              <tbody>
                {ROWS.map((row) => (
                  <tr key={row.node}>
                    <td>{row.node}</td>
                    <td className="sm-table__id">{row.signal}</td>
                    <td><StatusPair tone={row.tone} label={row.word} /></td>
                    <td><Freshness text={row.fresh} stale={row.stale} /></td>
                    <td className="sm-table__num">{row.at}</td>
                  </tr>
                ))}
              </tbody>
            </Table>
          </TableWrap>
        </SpecSection>

        <SpecSection number="09 · Copy rules" id="specimen-copy" title="Shorter, and only where it changes a decision">
          <div className="sm-grid sm-grid--wide sm-spec-copy">
            <div className="sm-panel sm-spec-copy__card sm-spec-copy__card--bad">
              <p className="sm-meta sm-spec-copy__tag--bad">Today</p>
              <p className="sm-body sm-muted">“Authoritative current playback is unavailable. The coordinator could not be read. This does not prove that no external process is running.”</p>
              <p className="sm-small sm-faint">Three sentences to say one thing, and the caveat outweighs the fact.</p>
            </div>
            <div className="sm-panel sm-spec-copy__card sm-spec-copy__card--good">
              <p className="sm-meta sm-spec-copy__tag--good">Proposed</p>
              <p className="sm-body">Current run <span className="sm-spec-copy__unknown">unknown</span>, coordinator unreadable.</p>
              <p className="sm-small sm-muted">A show may still be running.</p>
              <p className="sm-small sm-faint">Fact first, at value weight. The caveat drops to helper size and stays.</p>
            </div>
          </div>
          <ul className="sm-spec-rules">
            <li>Label the outcome of a choice, not the field. <span className="sm-muted">“Program output group”, not “Audio route selection mode”.</span></li>
            <li>Helper text earns its line or it is deleted. <span className="sm-muted">If it repeats the label, it goes.</span></li>
            <li>Never explain the architecture in a form. <span className="sm-muted">ADR reasoning belongs in docs, not beside an input.</span></li>
            <li>State the reason literally, then the action. <span className="sm-muted">“Agent did not answer in 5 s. Run discovery again.”</span></li>
          </ul>
          <p className="sm-small sm-muted">
            <code>sm-grid--wider</code> floors its columns at 520px, for a few large field groups. It collapses to one column like <code>sm-grid--auto</code>
            and <code>sm-grid--wide</code>.
          </p>
          <div className="sm-grid sm-grid--wider">
            <div className="sm-panel"><p className="sm-body">520px minimum column</p></div>
            <div className="sm-panel"><p className="sm-body">520px minimum column</p></div>
          </div>
        </SpecSection>

        <SpecSection number="10 · Drawer" id="specimen-drawer" title="The inspector floats, it does not crowd a column" detail="A right-side drawer over the page, under the chrome bar, sized to its content. The scrim is a click target.">
          <ButtonRow>
            <Button onClick={() => setDrawerOpen(true)}>Inspect node</Button>
          </ButtonRow>
          <Drawer open={drawerOpen} onClose={() => setDrawerOpen(false)} labelledBy="specimen-drawer-heading">
            <h2 className="sm-heading" id="specimen-drawer-heading">Barn roof</h2>
            <p className="sm-small sm-muted">node.controlplane.state · surface.pipeline.state</p>
            <FieldGrid>
              <Field label="Idle output" help="Reachable from the coordinator.">
                {(props) => <Input defaultValue="black" {...props} />}
              </Field>
              <Field label="Program output group">
                {(props) => (
                  <Select defaultValue="left" {...props}>
                    <option value="left">House left · 2 ch free</option>
                    <option value="right">House right · 2 ch free</option>
                  </Select>
                )}
              </Field>
            </FieldGrid>
            <ButtonRow>
              <Button variant="primary">Save changes</Button>
              <Button variant="quiet" onClick={() => setDrawerOpen(false)}>Cancel</Button>
            </ButtonRow>
          </Drawer>
        </SpecSection>

        <SpecSection number="11 · Confirm dialog" id="specimen-confirm" title="A real modal, for the rare choice that must not slip past" detail="Replaces window.confirm. It names the real risk, and the danger button never takes default focus.">
          <ButtonRow>
            <Button variant="danger" onClick={() => setConfirmOpen(true)}>Deploy anyway</Button>
          </ButtonRow>
          <ConfirmDialog
            open={confirmOpen}
            title="Deploy anyway?"
            detail={
              <>
                <p className="sm-body">Cues &ldquo;cue-a&rdquo; and &ldquo;cue-b&rdquo; both use the program audio output on media-garage.</p>
                <p className="sm-small sm-muted">This records you as having accepted the conflict for the deployed version.</p>
              </>
            }
            confirmLabel="Deploy anyway"
            busy={confirmBusy}
            onConfirm={() => {
              setConfirmBusy(true)
              window.setTimeout(() => {
                setConfirmBusy(false)
                setConfirmOpen(false)
              }, 800)
            }}
            onCancel={() => setConfirmOpen(false)}
          />
        </SpecSection>

        <SpecSection
          number="12 · Lifecycle commands"
          id="specimen-lifecycle"
          title="One element, two layouts"
          detail="An untitled group renders Show Night's flat grid. A titled group renders Live Control's subsection."
        >
          <p className="sm-small sm-muted">Untitled group (Show Night):</p>
          <LifecycleCommands
            groups={[
              {
                id: 'specimen-lc-flat',
                commands: [
                  { command: 'prepare-site', label: 'Prepare site', detail: 'Opens a new preparation.', onRun: () => {} },
                  {
                    command: 'start-preshow',
                    label: 'Start preshow',
                    detail: 'Enters preshow.',
                    withheldReason: 'Prepare site has not run since the last preshow. Run Prepare site first.',
                    onRun: () => {},
                  },
                  {
                    command: 'start-night',
                    label: 'Start night',
                    detail: 'Commits the armed show and starts the first cycle.',
                    onRun: () => {},
                    options: (
                      <Choice label="Skip the enter-show lead." checked={false} onChange={() => {}} />
                    ),
                  },
                  {
                    command: 'end-session',
                    label: 'End session',
                    detail: 'Abandons the session.',
                    disabled: true,
                    disabledReason: 'Requires night:command.',
                    onRun: () => {},
                  },
                ],
              },
            ]}
          />
          <p className="sm-small sm-muted" style={{ marginTop: '20px' }}>
            Dense, with a withheld reason shown as text:
          </p>
          <LifecycleCommands
            dense
            groups={[
              {
                id: 'specimen-lc-dense',
                commands: [
                  { command: 'run-readiness', label: 'Run readiness', detail: 'Runs all checks.', withheldReason: 'Run Prepare site first.', onRun: () => {} },
                  { command: 'end-session', label: 'End session', detail: 'Abandons the session.', onRun: () => {} },
                ],
              },
            ]}
          />
          <p className="sm-small sm-muted" style={{ marginTop: '20px' }}>
            Titled groups (Live Control):
          </p>
          <LifecycleCommands
            groups={[
              {
                id: 'specimen-lc-prepare',
                title: 'Prepare',
                commands: [
                  { command: 'prepare-site', label: 'Prepare site', detail: 'Opens a new preparation.', onRun: () => {} },
                  { command: 'run-readiness', label: 'Run readiness', detail: 'Re-runs every readiness check.', onRun: () => {} },
                ],
              },
              {
                id: 'specimen-lc-end',
                title: 'End the night',
                commands: [
                  { command: 'fade-out-night', label: 'Fade out night', detail: 'This show finishes, then the fade begins.', onRun: () => {} },
                  { command: 'end-session', label: 'End session', detail: 'Abandons the session.', onRun: () => {} },
                ],
              },
            ]}
          />
        </SpecSection>

        <SpecSection
          number="13 · Workbench"
          id="specimen-workbench"
          title="Controls left, the state they drive right"
          detail="Two columns for control-heavy pages: controls on the left, their status or log on the right. One column at the shell breakpoint."
        >
          <Workbench
            sideLabel="Specimen status"
            main={
              <>
                <Section id="specimen-wb-controls" title="Deck">
                  <ButtonRow>
                    <Button variant="primary">Front</Button>
                    <Button variant="secondary">Back</Button>
                  </ButtonRow>
                </Section>
                <Section id="specimen-wb-grid" title="Grid">
                  <p className="sm-small sm-muted">The driving controls occupy the wider column.</p>
                </Section>
              </>
            }
            side={
              <Section id="specimen-wb-status" title="What each dispatch did">
                <RuledStrip absence="empty" label="No dispatches yet" fact="Fire a control on the left and its outcome lands here." />
              </Section>
            }
          />
        </SpecSection>

        <SpecSection
          number="14 · Delete panel"
          id="specimen-delete"
          title="One type-to-confirm shape for every config object"
          detail="Deleting is danger-styled, apart from Save, and asks the operator to type the object's own name."
        >
          <DeletePanel
            title="Delete this cue"
            confirmValue="opening-blackout"
            confirmNoun="the cue's own name"
            actionLabel="Delete cue"
            deleting={false}
            error={null}
            allowed={true}
            onDelete={() => {}}
          >
            <p className="sm-small sm-muted">Deleting a cue removes only this object; nothing else in the reference graph names a cue id.</p>
          </DeletePanel>
          <DeletePanel
            title="Delete this user"
            confirmValue="old-laptop"
            confirmNoun="the user's name"
            actionLabel="Delete user"
            deleting={false}
            error={null}
            allowed={true}
            onDelete={() => {}}
            onCancel={() => {}}
          >
            <p className="sm-small sm-muted">A panel opened from a button carries its own Cancel beside the delete button.</p>
          </DeletePanel>
        </SpecSection>

        <SpecSection
          number="15 · One-time secret"
          id="specimen-secret"
          title="A value the coordinator will never hand back again"
          detail="Large, monospace, and copyable. Dismissing it is the only way back to the ordinary view; a later read of the same resource never carries the value again."
        >
          <OneTimeSecret
            headline="This code will not be shown again. Copy it now."
            value="Q7XR-9K2M"
            detail={
              <>
                <p>Expires at 21:22:00, in 15 minutes.</p>
                <p>
                  Run this on the node: <span className="sm-data">sudo showmesh-install --coordinator https://showmesh.local --code Q7XR-9K2M</span>
                </p>
                <CopyButton value="sudo showmesh-install --coordinator https://showmesh.local --code Q7XR-9K2M" label="Copy command" />
              </>
            }
            onDismiss={() => {}}
          />
        </SpecSection>

        <SpecSection
          number="16 · Stat tile"
          id="specimen-stat-tile"
          title="A counted fact, with the failure tone on the failed count alone"
          detail="The detail line may carry several counts. Only a failed count takes the failure tone; stale, unobserved, unavailable and N/A keep the muted colour."
        >
          <Tiles>
            <StatTile label="Resolume" value="1 / 1" detail="healthy" />
            <StatTile
              label="Signals current"
              value="137 / 300"
              detail={
                <>
                  83 stale · <TileCount tone="bad">2 failed</TileCount> · 4 unavailable · 2 N/A not counted
                </>
              }
            />
          </Tiles>
          <AttentionRow
            tone="warn"
            state="Check audio"
            fact="An attention row may carry controls"
            detail="They sit under the detail, for an item the operator can act on where it is listed."
            actions={
              <ButtonRow>
                <Button>Stop</Button>
                <Button variant="danger">Silence</Button>
              </ButtonRow>
            }
          />
        </SpecSection>
        <SpecSection
          number="17 · Preview tile"
          id="specimen-preview-tile"
          title="A live source: the picture, its name, and one state word"
          detail="The enlarge icon on Camera 3 opens the tile in a window, closed by the X, Escape or a click outside. The frame is always 16:9. The sentence under the caption is the coordinator's own, a tile with no picture says so, and a picture with no new frame for 10 seconds reads Stale."
        >
          <PreviewGrid>
            <PreviewTile label="Camera 1" state="live" message="" media={<span aria-hidden="true" />} frameAgeSeconds={1} />
            <PreviewTile label="Camera 2" state="live" message="" media={<span aria-hidden="true" />} frameAgeSeconds={14} />
            <PreviewTile label="Camera 3" state="connecting" message="" onEnlarge={() => setWindowOpen(true)} />
            <PreviewTile label="NDI source" state="not_found" message="This source is no longer announced on the network. Check that its sender is running." />
            <PreviewTile label="Camera 4" state="disabled" message="This camera is turned off. Turn it on to see it here." />
            <PreviewTile label="Camera 5" state="error" message="The gateway did not accept the camera addresses. Check each address and save again." />
            <PreviewTile
              label="Camera 6"
              state="idle"
              message=""
              handle={<span className="sm-preview__handle" aria-hidden="true">⠿</span>}
              actions={<ReorderButtons itemLabel="Camera 6" orientation="horizontal" leave="hide" onMoveUp={() => {}} onMoveDown={() => {}} onRemove={() => {}} />}
            />
          </PreviewGrid>
          <WindowDialog open={windowOpen} title="Camera 3" onClose={() => setWindowOpen(false)}>
            <PreviewTile label="Camera 3" state="connecting" message="" />
          </WindowDialog>
        </SpecSection>
        <SpecSection
          number="18 · Reorder buttons"
          id="specimen-reorder"
          title="The one reorderable-row pattern, as icon buttons"
          detail="Vertical for a list, horizontal for a grid read left to right. A grid that keeps its items offers hide in place of remove. A defined reason disables the button and states why."
        >
          <div className="sm-stack-4">
            <ReorderButtons itemLabel="step 2" onMoveUp={() => {}} onMoveDown={() => {}} onRemove={() => {}} />
            <ReorderButtons itemLabel="step 1" onMoveUp={() => {}} onMoveDown={() => {}} onRemove={() => {}} moveUpReason="Already first." />
            <ReorderButtons itemLabel="Camera 6" orientation="horizontal" leave="hide" onMoveUp={() => {}} onMoveDown={() => {}} onRemove={() => {}} moveDownReason="Already last." />
          </div>
        </SpecSection>
        <SpecSection
          number="18b · Action list"
          id="specimen-action-list"
          title="An ordered list of show actions"
          detail="Each row picks one show action. An id that no longer resolves stays visible and says so."
        >
          <ActionList
            label="Follow-up actions"
            value={['work-light-on', 'gone-action']}
            options={[{ id: 'work-light-on', label: 'Work light on' }, { id: 'thermal-standby', label: 'Thermal standby' }]}
            onChange={() => {}}
          />
        </SpecSection>
        <SpecSection
          number="19 · Version changes"
          id="specimen-revision-diff"
          title="A version says what changed from the one before it"
          detail="A flat list of changed field paths with before and after. Long values are cut at 80 characters. The first version says it has nothing before it."
        >
          <RevisionDiff
            revision={3}
            changes={[
              { path: 'label', kind: 'changed', before: 'Winter Ridge', after: 'Winter Ridge 2' },
              { path: 'steps[2].name', kind: 'added', before: null, after: 'Blackout' },
              { path: 'note', kind: 'removed', before: 'Old note', after: null },
            ]}
          />
          <RevisionDiff revision={1} changes={null} />
        </SpecSection>
      </div>
    </div>
  )
}
