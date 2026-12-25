# Build Log

[Documentation index](../README.md) · [Build plan](BUILD-PLAN.md) · [Architecture specification](../architecture/ARCHITECTURE.md)

## Format

This is an append-only chronological session log so a future session (or a different contributor) can resume work without reconstructing context from scratch. It is not a substitute for the ADRs, the research records, or BUILD-PLAN.md; it links to them rather than restating their content. Linear is the source of truth for actionable work, ownership, blockers, and current issue state. The build log remains the historical account of what each session observed and changed, and continues to be maintained through the first pre-release.

The **Current state** block at the top of this file is overwritten each session: it always describes the repository as of the most recent session, not a history of how it got there. History lives in the dated entries below it, appended in reverse chronological order (newest first). Dated entries are snapshots, not a live status board: an earlier entry may say `in progress` even when a later entry records completion. When a later entry explicitly supersedes that snapshot, reviewers and agents must not flag the old wording as a current contradiction; use the later entry and Current state. The same rule applies when a dated **CORRECTION** explicitly names and invalidates older text preserved below it: the correction is current, and the invalidated passage is history. A contradiction in Current state or the latest relevant entry that is not explicitly superseded is still a defect.

### Session entry template

```
## YYYY-MM-DD

**Goal:** what this session set out to do.

**Completed:** what was actually finished, with file paths.

**Decisions made:** any decision recorded, and where (ADR number, research record, or this log if it doesn't rise to either).

**Questions raised with the owner:** question and answer, if any came up.

**Deferred:** anything deliberately left for later, and why.

**Verification gates:** state of tests, CI, and any acceptance criteria from BUILD-PLAN.md touched this session. Only report gates actually run this session.
```

---
## Current state

> **`main` is at `8e2749b`** (2026-12-25). The newest dated entry below
> describes the session that took it there from `426302d`. The rest of this
> block still describes `main` as of `a20512d` (2026-09-09) and has not been
> brought forward. Every count and commit identifier in this block is read from
> `git log` on `main`; every gate statement is read from a pull request's own
> verification record or a GitHub run identifier, never from a builder's
> unsupported summary.
>
> **A release spine exists, and publication has still never been executed.**
> The tag-driven workflow in `.github/workflows/release.yml` now builds the
> arm64 node agent on a native `ubuntu-24.04-arm` runner rather than under
> QEMU (#379, `0133293`), reading the architecture back off the produced file
> at `:278-289` rather than trusting the build. The publish job at `:354`
> exists and is reachable, but `:311-312` makes a `workflow_dispatch` a proof
> run that stops before it, so only a real tag can exercise publication. **No
> release tag has been cut and nothing has been published.** The armv7 node
> agent package is still not produced: the 64-bit sentinel that broke the
> 32-bit cgo build is fixed (#374, `fc718f9`), but no armv7 leg runs in any
> workflow, as `release.yml:299-308` says in its own text.
>
> **Schema versions on `main` run to v33, and v34 onward is free.** v31
> rewrites every stored timestamp to a fixed nine-digit fraction so a string
> `ORDER BY` sorts chronologically (#370, `de331d4`); v32 adds
> `fpp_playlist_entry_observations.playlist_loop`, FPP's own pass counter
> (#385, `3552305`); v33 is a general-purpose credentials table that takes the
> fpp.mqtt broker password out of its data-directory file (#408, `a8352bf`,
> owner ruling 2026-09-08). v31 and v32 had shipped while
> [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md) still advertised both as
> free; #413 (`b52e939`) corrected the register and #414 (`764823d`) makes a
> stale register row fail the gate rather than sit wrong.
>
> **A show now selects which FPP and Resolume instances take part in it.**
> Participation is selected, never detected (owner ruling 2026-09-09). The
> show configuration carries both sets (#422, `7e9a890`), readiness and health
> follow the selection (#427, `72cb6cc`), the attention list and node list
> report per-node participation (#404 `487390a`, #426 `7430e83`, #416
> `76a719a`), and `showmeshctl` reports it (#432, `50a3873`). **The attention
> list does not yet sort FPP and Resolume rows by that selection:**
> `ui/src/screens/dashboardModel.ts:92,105,125` still hardcode absence for
> those two row kinds, so only node rows carry a real answer.
>
> **An operator can ask the plugin to republish its playlist definitions.**
> The wire shape was frozen first (#412, `a892712`), then the coordinator
> route, OpenAPI path and `showmeshctl` verb landed (#417, `a42e823`), with
> the plugin half in `showmesh-fpp-plugin` #28. The UI's re-import control
> stays deliberately disabled; its wiring is tracked separately. Both routes
> that ingest plugin data now ignore unknown members and report them rather
> than rejecting the whole body (#387 `ca6beb8`, #429 `9e0b7d6`).
>
> **ShowMesh can dim the display.** `SetTransitionGain` had no caller; it now
> has two, the night lighting cue path (#403, `7a6bd07`) and an operator route
> plus CLI verb (#410, `8c2b54e`). Night cue readiness downgraded that case
> from a block to a warning. Hardware acceptance has not been performed.
>
> **The 2026-09-08 rig session's audio defects are partly fixed, and the
> unfixed parts are named.** Prepare-ahead staging no longer collapses its
> nanosecond revision through float64 (#393, `44c9a0c`), which was a complete
> fix. A fade's completion is now judged against the synced buffer rather than
> volume's own position query (#402, `7990cd9`), and `gain.effective` reports
> what the engine did rather than what the session intended (#400, `6aae061`).
> Three things measured on the rig are **not** resolved on `main`: the show
> still starts about eleven seconds late, because `nightDispatchRetryBackoff`
> is still ten seconds (`nightloop.go:330`) and `:877` still declines a retry
> inside it, with #380 (`156d3a4`) adding two warning lines rather than a fix;
> `audio.session.resume` still carries no gain, so the bed still climbs from
> the fade-down's stored target, though the fade-up is no longer a tick behind;
> and the node's audio report cadence still cannot resolve a two second fade,
> because `anyFadeInProgress` is evaluated only inside the resting tick
> (`internal/agent/audioreport.go:249-260`). That last one means the two fade
> fixes above are verified by code reading, not by observation.
>
> **`dev/clock-sync` carries Track I and has never merged to `main`.** It is
> twenty commits ahead and five behind at `7ca63f7`, 134 files and about
> 12,100 added lines, and it holds the entire node clock provider: on `main`,
> `internal/agent/clock/` does not exist and `node.clock` appears zero times in
> `api/openapi.yaml`. `git merge-tree` reports no conflicts, but ten files were
> edited on both sides including `api/openapi.yaml` and two generated files,
> `ui/src/api/generated/schema.d.ts` and
> `internal/coordinator/api/testdata/golden/snapshot.json`. A textually clean
> merge of a generated schema and a golden snapshot is the classic silent
> break; regenerate both and run `make check` after merging rather than
> trusting the merge result.
>
> **The CI gate got stricter and more reliable, and one flake class remains.**
> The test job now aggregates every suite instead of stopping at the first
> failure (#371, `0379ccb`), the lint job no longer fetches its configuration
> schema over the network (#389, `8be3af0`), a module download reset is
> retried (#398, `8839f76`, recovery shown on run `34287332949`), the
> integration timeout sits above measured worst case (#381, `0231fec`), and a
> repeated or non-increasing migration version fails the gate (#430,
> `a4354a1`). Four separate test races were made event-driven (#383, #384,
> #397, #436). **Eleven pull requests across these two days merged after
> attributing a local gate failure to the same two tests**,
> `TestStartAfterLoadGapPlaysFromNamedPosition` and
> `TestLTCSeekRealignsAudioToNewPosition` in `internal/agent/audio/gstengine`,
> and re-running. That class is not fixed.

---

## 2026-12-24 to 2026-12-25 (backlog push after 0.6.2: stop ordering, restart pickup, account and broker work, operator screens; `main` `426302d` to `8e2749b`)

**Goal:** work through the open backlog on top of the 0.6.2 release commit, `426302d`.

**Completed:** 117 pull requests merged to `main`, grouped here by area. A number marks where the work landed, not that it has been accepted on hardware.

- **Emergency stop and stop ordering:** an FPP stop, a node Silence and a surface blackout are now sent before anything is written about them (#948, #975). Cue actions, cue audio and video, and resting video and audio stay held after a stop, a node refuses a start it received before a later stop, and a Stop pressed during Start night or a weather delay resume wins (#970, #971, #972, #973, #974). A stop no longer fails because show history could not be saved (#928), and it silences already queued and ducked sound (#936).
- **Weather delay:** a new `weather` role can start a delay or cancel the night but not resume (#932, #940). The delay alert beats a cue start that is still loading, and the mute holds when a muted playlist moves to its next item (#978, #981).
- **Night session and restart:** after a coordinator restart the night carries on from what FPP is playing, or says why it cannot (#941). A waiting power down stays parked until the operator asks for it again (#946, #949). The session names the commands that would be refused and why, and Show Night and Live Control disable them (#947, #950). Night commands keep their event and no longer save a stale session (#877, #903), and node disks are no longer written every minute (#872).
- **Sign-in and accounts:** an administrator can delete an account, which also cancels what it left pending (#886, #914). A token that can no longer sign in does not count as a way back in (#915), first setup is refused once an account exists (#977), and neither a failed last-used write nor a database failure is reported as a bad credential (#952, #976).
- **Node audio and timecode tests:** the API, `showmeshctl` and the node page can play, pause and stop one audio file on a node, and keep saying when it may still be playing (#910, #930, #937, #942). The same three can send and stop test timecode (#944, #951).
- **Audio engine:** fixes for a release that could hang (#891), silence after a busy start-up (#898), a level set after a fade or duck not being heard (#935), and an LTC warning on every cue of a program-only node (#874).
- **Readiness and sequence testing:** a cue used only for sequence testing no longer makes readiness fail, replaces a resting sequence or starts audio during a night (#870, #907, #938). Saves refuse conflicting files and later conflicts raise a warning (#894, #919). Readiness also warns about unreadable background tracks and shows the two FPP MultiSync warnings again (#908, #927).
- **Operator screens:** Show Night shows every output (#918), Monitor Activity records night events and lost or returned FPP and Resolume connections (#929, #943), and Monitor lists companion apps (#909, #925, #926). Forms offer known values instead of free text (#916, #931). The Shows page deploys the cue catalog (#878), players, Resolume instances and nodes can be deleted with their references handled (#900, #939, #945), and saves keep what was typed or saved by others (#869, #882, #896, #902). Smaller fixes and clearer messages: #873, #876, #881, #883, #890, #892, #911.
- **Brokers, FPP and Resolume:** broker changes, deletion and built-in login retry (#885, #913, #923, #924, #933), ordered FPP Connect pushes and node updates on surface or show deletion (#897, #904, #920), FPP playlist change reporting (#901), plugin version and missing-plugin messages (#884, #922), and Resolume group launch and clear over REST (#889).
- **Store and reliability:** a deleted config object can be created again (#875), 32-bit builds accept upload limits above 2 GiB (#871), an action keeps its sent time (#879), broker callbacks no longer race start-up and shutdown waits are bounded (#980, #982).
- **Tests and comments:** UI tests wait for the data they read (#899, #912, #917, #934), test-only fixes (#880, #887, #979, #983), stricter helper types and checks (#883, #895, #906), and comments rewritten to state the rule instead of its history (#953 to #969).
- **Dependencies, tooling and records:** Go 1.26.12 and `golang.org/x/net` 0.64.0 (#867), one UI dependency bump (#863), help text and spec examples (#868, #888), and register rows (#905, #921).

**Decisions made:**

- [ADR-024](../decisions/ADR-024-identity-authorization-and-audit.md): decision 11 amended so a stop is sent before its records are written (#948, #975); decision 4 gained the `weather` role and `show:weatherdelay:decide` (#932, #940).
- [ADR-054](../decisions/ADR-054-level-1-stop-holds-the-night.md): decision 1 amended so a stop waits at most 250 ms for the hold (#948), and decision 4 so a later stop wins over `resume-show`, `start-night` and a weather delay resume (#948, #971).
- [ADR-070](../decisions/ADR-070-companions-report-their-status.md) added as Proposed (#909). Notes added to ADR-053 (#932) and ADR-067 (#872, #894, #919).
- Store schema v51, `companion_status` (#909). [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md) also gained rows for the role and scope above, the timecode test capability, operations, audit actions and signal, the plugin version signal, the companion path, stream kind and audit action, `sequence-test-file-claimed`, event categories for night, connection and test events, and `principal.delete`. `audio.media.probe` moved to shipped.

**Questions raised with the owner:** the open questions and reversible decisions from this session are with the owner and unanswered at the time of writing.

**Deferred:**

- AES67 node receive and send: not started, needs hardware.
- Home Assistant event follow-ups, the FPP collector write rate and the `showmeshctl` wording pass.
- Four of the fourteen parts of the comment sweep, in the coordinator API package.

**Verification gates:**

- CI: `gh pr checks` was read for all 117. 111 show every check passing. #868, #870, #871, #874, #876 and #880 show only `vuln` failing; #867 carried the Go and `golang.org/x/net` update.
- FPP: CI's `test-integration-fpp` job, against its pinned FPP container, ran and passed on #867, #884, #948, #959, #968, #969 and #975. No pull request in the range records an FPP 9 or FPP 10 bench run outside CI.
- CI hit test-only data races, fixed in #979 and #983. Pull request bodies also record intermittent tests that no merge here claims to fix, including `TestLightsFade_FadeOutFinishesWhenRestingEnds` (#928) and `TestCueActivationOfOtherMediaDuringMultiSyncStartStillPreempts` (#872).
- Some pull requests record browser checks against local throwaway coordinators; several UI changes record none. Nothing ran on real hardware, a real Arena, the deployed fleet or a browser against a deployed coordinator.
- Nothing was tagged, released or deployed.

---

## 2026-10-21 (coordinator events published to a Home Assistant broker: ADR-068 build)

**Goal:** make refused night commands and the rest of the event history reach a site's Home Assistant, per [ADR-068](../decisions/ADR-068-coordinator-events-are-published-to-an-integration-broker.md).

**Completed:**

- Config kind `events.mqtt` (`enabled`, `broker`, `topicPrefix`) with GET, PUT and revisions in `api/openapi.yaml`, `internal/coordinator/config/eventsmqtt.go` and `internal/coordinator/api/eventsmqttconfig.go`. A broker that is not a declared integration broker is refused, as is a prefix with `+`, `#` or a stray `/`.
- Night events in `internal/coordinator/api/nightevents.go`: `night.command.refused`, `night.command.applied` and `night.readiness.completed`. Readiness is recorded in the same transaction as its result, including the automatic rerun inside Start night.
- Forwarder `internal/coordinator/api/eventsmqttforwarder.go`: follows the event history by sequence number from the latest row at startup, publishes each row on `<prefix>/events/<category>` at QoS 1 and the night state retained on `<prefix>/night/state`, through the integration broker registry only. A failed publish drops the rest of that batch, so a broker that is down costs one five-second wait per poll.
- `showmeshctl events-mqtt get|set|revisions` and a Settings tab, Home Assistant, built from the existing kit.

**Decisions made:** none beyond ADR-068. The state payload nests readiness as `readiness.outcome` and `readiness.completedAt`.

**Deferred:** nothing has run against a real Home Assistant or the rehearsal broker.

**Verification gates:** run this session: Go tests for `internal/coordinator/...` and `cmd/showmeshctl`, `go vet`, `golangci-lint`, the full UI test suite, UI lint, typecheck and build. A host-process coordinator against a throwaway local Mosquitto showed a refused command arriving on `<prefix>/events/night.command.refused`, the retained night state read by a late subscriber, and an unchanged 409 response with the broker stopped. A Chromium run against that coordinator saved and reloaded the new tab. `make check` runs in CI on the pull request.

---

## 2026-10-17 (one brightness ceiling for every FPP: ADR-062's coordinator, API, UI and CLI half)

**Goal:** make brightness one setting for the whole display, held by the coordinator and followed by every FPP in `fpp.endpoints`, per [ADR-062](../decisions/ADR-062-brightness-is-one-setting-for-every-fpp.md) and contract section 2.8.

**Completed:**

- Desired state: schema v50 `display_brightness_ceiling` (`internal/coordinator/store/displayceiling.go`), one row with target, fade end, change time and who set it.
- Reconciler: `internal/coordinator/displayceiling` applies section 2.8's per-poll rules (skew correction, adoption of a newer deliberate FPP change, latest wins, remaining fade seconds rounded up, one write per FPP per poll interval, 404 not following) from the `fppbrightness` collector's poll, which now also decodes `ceilingTarget`, `ceilingFadeEndMillis` and `ceilingChangedAtMillis`.
- API: `GET /fpp/brightness`, `PUT /fpp/brightness/ceiling` and `POST /fpp/brightness/transition-gain` (every FPP, per-FPP outcome); the two per-FPP brightness writes are removed. Night fades and a lighting cue's gain write every FPP, each with its own `requestId`, and a partial failure marks the cue failed.
- UI: one Display brightness slider in Settings, Connections with each FPP's reported ceiling and state; the FPP drawer shows a readout instead of a slider. `showmeshctl fpp brightness`, `fpp set-brightness-ceiling <percent>` and `fpp set-transition-gain <percent>`, no instance argument.

**Decisions made:** none beyond ADR-062. The desired ceiling is live state in a store table, on the weather delay state's precedent, not a configuration kind. `fpp set-transition-gain` exits 12 when any FPP did not take the gain.

**Deferred:** nothing has run on real FPP hardware.

**Verification gates:** narrow Go, CLI and UI tests and a containerized bench (two, then three FPP 10 players with the plugin from its `claude/global-brightness` branch) run this session; `make check` runs in CI on the pull request.

---

## 2026-09-22 to 2026-09-23 (overnight before the pre-release cut: cue actions, FPP reports-refused visibility in three repos, level 1 stop hold with resume-show and ADR-054; `main` `9e6adb8` to `d6c0bfa`)

**Goal:** land the three operator-facing gaps found in the 2026-09-22 day test before the pre-release is cut: a cue could not launch a Resolume column ahead of its timecode, a plugin reinstall that made the coordinator refuse every FPP report was invisible on every screen, and a level 1 emergency stop let the night loop relight the resting playlist a few seconds later.

**Completed:**

- Cue actions (#590, `99c83ab`): `show.cue` gains `outputs.actions`, an ordered list of same-show `show.action` ids. `internal/coordinator/api/cueactionfire.go` fires them in order on both the playlist loop and the hand-fire route, starts each once the previous one is sent (a new `internal/coordinator/sendsignal` hook on the broker, FPP and Resolume send points, free when nobody listens), waits at most 2 s before the node dispatch, keys each action by a node-independent activation key so a repeat tick never fires twice, records refused and failed actions as command rows, writes the final outcomes onto a `cue.activate` outcome audit entry that Monitor renders, and refuses queued actions after an emergency stop or during a weather delay, re-checked immediately before each send. An actions-only cue is refused at write. Cue editor picker, `showmeshctl cue` printing, `api/openapi.yaml`.
- FPP reports refused, coordinator and UI (#591, `44527a6`): the FPP instance view carries `playlistObservationRefused` derived from the schema v29 evidence-broken marker; the night readiness check `fpp-plugin-reports-refused` fails on any show bound to a refused instance naming each one; `ui/src/kit/FPPPluginReportsRefusedBanner.tsx` in the top bar links to the Monitor FPP inspector, whose clear button shows the reason; `showmeshctl fpp` prints it.
- FPP reports refused, plugin (showmesh-fpp-plugin #38 `c5153d1`, fpp-showmesh #12 `b4238dc`): the native adapter raises the `ShowMesh_ReportsRefused` FPP warning with the coordinator's problem detail (capped at 200 characters on a UTF-8 boundary) and the clear instruction, restores it from `observation-status.json` after an fppd restart whenever a reason stands, and removes it on the next accepted report; the plugin page renders the same as an `alert-danger` row.
- Level 1 stop hold (#599, `d6c0bfa`): ADR-054. A level 1 emergency stop sets `stopHold` on the active night session (schema v44, `night_sessions.stop_hold_*`) before the targets are stopped; while held the night loop's re-read guard and the enter-show and enter-resting cue paths start nothing, the cue activation loop refuses output-starting work, and `ui/src/kit/StopHoldBanner.tsx` says so. The new `resume-show` night command (audit `show.night.resume_show`) clears the hold and starts the show playlist from its first entry, refused in preshow where Start Night clears the hold instead; Resume buttons with a one-line confirm on Live Control and Show Night; `showmeshctl night resume-show`. Levels 2 and 3, hard stop, power-down, fade-out and end-session unchanged and drop the hold; a weather delay takes precedence and its resume clears the hold.
- Register: readiness condition `fpp-plugin-reports-refused`, FPP warning message `ShowMesh_ReportsRefused`, audit action `show.night.resume_show`, field `stopHold`, schema v44 shipped (#589, #592, #593, #595).

**Decisions made:** ADR-054 (owner ruling 2026-09-23: level 1 holds, Resume goes straight to the show cycle from entry one, never resting first). Orchestrator rulings recorded in the pull requests: a 2 s send-wait cap before the node dispatch; actions-only cues refused; Resume confirms.

**Questions raised with the owner:** which branch the plugin half targets (main, to ship in the pre-release); whether Resume returns to resting or the show cycle (the show cycle).

**Deferred:** FPP's own scheduler starting a scheduled playlist after a level 1 stop is outside the hold. The Live Control Stop confirm text does not mention the hold. A cue's action outcomes for an FPP-driven activation reach Monitor through the outcome audit, not the live activation record.

**Verification gates:** `make check` EXIT=0 under the laptop lock and 12 GitHub checks at every merged head (#591 needed one re-run of the Go test job after the known clock-poll timing flake; #590 and #591 were re-run after the register reservation briefly broke `TestSchemaVersionRegisterMatchesMigrations` on `main`, fixed by #595). Read-only review rounds by a separate agent: three on #590, two on #591, two on #38, one on #12, two on #599, every finding fixed or ruled. Playwright checks against disposable coordinators on #590, #591 and #599. Plugin bench on FPP 9 and FPP 10 proves build and load only. Not run: real hardware, the rehearsal system, the live show. Rig checks are SM-711, SM-712 and the SM-699 bench issue.

## 2026-09-19 (weather delay build: ADR-053 accepted and implemented end to end, coordinator enforcement, node hold and alert, cancel night, automatic triggers, an end-to-end integration test; `main` `1f56fdb`, register schema v41 through v43)

**Goal:** build [ADR-053](../decisions/ADR-053-weather-delay.md), the weather
delay safety feature: one operator action that makes an outdoor display dark,
keeps it dark, and plays a repeating alert delivered over more than one path.

**Completed:** seventeen pull requests merged to `main`.

- #547 (`2f8b6ae`) adds ADR-053 itself, indexes it in `docs/decisions/README.md`,
  and points `RESTING-MODE.md` section 8 at it in place of "a separate future
  safety design".
- #548 (`7471d49`) reserves the identifiers the build needs in
  `docs/build/IDENTIFIER-REGISTER.md` before any branch writes them: config
  kind `show.weatherdelay`, two identity scopes, two agent operations, four
  audit actions, two MQTT topics, schema v41, a change stream kind, and the
  `/api/v1/weather-delay` path prefix.
- #549 (`eaae72d`) adds the shared vocabulary with no running behavior yet: the
  `State` and signed start-request types, the MQTT topics, the
  `show.weatherdelay` config kind, the store table, the two scopes and audit
  actions, and a `GET /weather-delay` and config route; the three trigger
  routes always answer 501 for now.
- #550 (`1c90a25`) makes the node agent enforce the hold: while a delay is
  active it starts no cue activation, MultiSync-driven cue audio, render, or
  boot resume, and it can play an alert on command from MQTT, the retained
  state, or a signed direct HTTP request. A delay clears only on
  `weatherdelay.resume` or a retained "not active" message carrying a greater
  revision.
- #551 (`070cbac`) adds start, hold, and resume on the coordinator: a start
  persists and publishes the state, then stops FPP, blacks out Resolume, clears
  render surfaces, and starts the node alert over MQTT and signed HTTP in
  parallel; resume always takes effect and returns the night session to the
  start of its transition into the show. A failed state write no longer stops
  the stops.
- #552 (`8d15a45`) marks the first three branches' identifiers shipped in the
  register and reserves the audit action the enforcement branch needs.
- #553 (`279dbe0`) adds the Operator UI: Weather delay and Cancel night buttons
  beside emergency stop on Live Control, a non-dismissible banner on every
  screen while a delay or cancel is active, and a Settings form for the alert,
  power groups, and triggers.
- #554 (`4047695`) adds the coordinator enforcement loop (decision 4): every 5
  seconds it sends Stop Now to any FPP instance not observed idle and re-closes
  its brightness gate; it never opens a gate on its own, only resume does, and
  it reports per power group whether every tracked device is confirmed dark,
  with an MQTT heartbeat an external power controller can follow.
- #555 (`aeb8153`) marks the enforcement identifiers shipped and reserves the
  two audit actions the triggers branch needs.
- #556 (`8aed1e3`) adds power group dark confirmation and held-player reporting
  to the Operator UI banner, including a distinct banner for players held dark
  with no delay active.
- #557 (`06a7ab8`) adds cancel night: the same one-press mechanism as a delay,
  after which the coordinator waits for the cancel alert to end on
  every reachable node, then runs the normal graceful night power-down; a start
  can never downgrade a cancel. Also adds a pre-signed start with up to a
  400-day expiry and an optional ordered webhook, as schema v42.
- #558 (`e23c44d`) adds an end-to-end integration test against a real
  coordinator, a real node agent, a real Mosquitto broker using the committed
  ACL, and an HTTP stand-in for an FPP player, covering seven scenarios
  including cancel night. It found and fixed a real deployment defect:
  `deploy/mosquitto/generate-credentials.sh` never granted node agents read on
  `showmesh/events/weather_delay`, so no node could learn which alert to play.
- #559 (`e25eafa`) fixes two weather delay settings tests that looked up the
  repeat count field before the configuration had loaded, which failed
  intermittently under load.
- #560 (`962969e`) reserves schema v43 for the pending trigger decision and
  marks the cancel night identifiers shipped.
- #561 (`477661f`) adds automatic triggers: a lightning detector, a
  home-automation rule, or the built-in United States National Weather Service
  poller can start a weather delay, but the trigger always asks the operator
  first; only the operator's own answer, or an unanswered question at its
  deadline, starts a delay or cancels the night, and a stale question starts
  nothing.
- #563 (`db66dfa`) adds the question form of the Operator UI banner: a
  trigger's question can be answered from any screen, with a countdown to its
  deadline and a plain statement of what happens when it runs out.
- #562 (`1f56fdb`) fixes a defect the end-to-end test found: a cancel alert
  that replaced a loaded delay alert was nearly silent. Each alert kind now has
  its own audio session, every alert starts on a session that has never played,
  and the per-node start outcome reports whether the alert played.

**Decisions made:**

- ADR-053 itself (owner, 2026-09-19): weather delay as a system-wide, coordinator-persisted
  state with two operator actions, a coordinator enforcement loop, an FPP
  plugin output gate, and a start deliverable over more than one path.
- A failed state read or write never stops the stops: every dispatch target is
  still contacted even when the coordinator cannot read or persist the delay
  state (#551).
- The hold never delays fade-out or power-down: during a delay the night loop
  still fades out, powers down, and completes emergency stop's night steps,
  because only transitions that start output wait for resume (#551).
- The plugin weather gate carries a coordinator-issued revision: a peer's
  closed gate is adopted only at a greater revision, and a peer's open gate is
  never adopted (#550, #554).
- A node clears a delay only on the resume operation or a retained "not
  active" message carrying a greater revision than the one it holds (#550).
- A node reports its own inbound listener address in its hello, so the
  coordinator's direct signed HTTP start has somewhere to send to (#550).
- The coordinator never opens a plugin gate on its own; it reports held
  players instead and leaves opening it to resume alone (#554).
- A node with no cancel alert configured stops a delay alert that has become
  false rather than playing nothing forever (#557).
- A start never downgrades a cancelled night: the coordinator re-sends the
  cancel and the node keeps its cancel alert (#557).
- Webhook events are delivered in order, by one worker draining a bounded
  queue that drops the oldest event when full (#557).
- Operator sentences carry no clock times, because
  [ADR-038](../decisions/ADR-038-fpp-owns-schedule-authority.md) decision 1
  leaves the coordinator with no calendar or time zone; every time travels as
  its own RFC 3339 field instead, and the delay-or-cancel question is reachable
  only when an inbound trigger's own `suggestCancel` flag reaches it, never
  from the coordinator judging how much night remains (#561).

**Questions raised with the owner:** none of these were put to the owner during
the session; they are recorded here as OPEN and unresolved.

- Whether a node should fail open or closed when its persisted weather delay
  state, or the plugin's persisted gate, cannot be read at boot.
- Whether automation should get a start-only role or token, narrower than the
  scopes a full operator holds.
- Whether the coordinator should adopt a delay that only a node knows about,
  for the case where the node's own retained-state read raced a coordinator
  restart.
- Where the weather delay settings form's permanent home is in the Operator UI
  (it currently sits under Settings > Render recovery for lack of an emergency
  stop settings screen) and whether the shell banner should stay pinned while
  the page scrolls.
- What supplies the end of tonight's schedule so the cancel-or-delay question
  in decision 12 can be judged automatically instead of only ever answering
  because an inbound trigger suggested a cancel.

**Deferred:**

- The FPP plugin's own weather gate is built and reviewed in the separate
  `showmesh-fpp-plugin` repository but is not merged there; its CI could not
  start. Until a plugin build carrying the gate is installed on a real player,
  the coordinator reports each player as not holdable through the plugin route
  and relies on "Stop Now" from the enforcement loop alone.
- The audio manager's own defect where applying a new playlist over an
  already-loaded, already-advanced session skips most of that playlist's items
  is not fixed. It no longer affects weather delay, because #562 gives each
  alert kind its own session and clears it after every alert, but it may still
  affect other callers. #562 records it as a skipped failing unit test in
  `internal/agent/audio`.
- A broker already deployed from before #558 needs its Mosquitto ACL
  regenerated with `deploy/mosquitto/generate-credentials.sh`, or its node
  agents cannot read the weather delay topic.
- Nothing from this build has been deployed anywhere, and nothing has run
  against real hardware.

**Verification gates:** only what each pull request's own body records.

- #547, #548: documentation-only; no local gate run; register/link checks by
  hand.
- #552, #555, #560: `go test ./internal/repohygiene/`: passed; full gate not
  run (register-only changes).
- #549: `make check` under the repository's laptop gate lock: EXIT=0.
- #550: `go test -race -count=2 ./internal/agent/audio/ ./internal/agent/`:
  passed; `make lint`: 0 issues; full `make check` recorded against the
  previous commit, not rerun at the final commit.
- #551: `make check` under the laptop gate lock: passed; a narrow `-race` run
  scoped to weather delay, emergency stop, resume and hold in
  `internal/coordinator/api/`: passed.
- #553: `make check`: EXIT=0, 1128/1128 UI tests; a browser check against a
  disposable coordinator with a repository Playwright Chromium session at a
  390x844 mobile viewport, across `/control`, `/`, `/monitor/fleet`, and
  `/settings/recovery` in dark and contrast themes.
- #554: `make check`: EXIT=0; `-race` over
  `internal/coordinator/api/`, `internal/coordinator/api/v1/`, and
  `cmd/showmeshctl/`: ok.
- #556: `make check`: EXIT=0, 1134 UI tests; a headless-Chromium browser check
  against a disposable coordinator with API responses rewritten in the browser
  to synthesize four power groups and two held players.
- #557: `make check`: EXIT=0; `-race` over `internal/agent/`,
  `internal/coordinator/api/`, `internal/coordinator/`, and
  `cmd/showmeshctl/`: passed with no data race; the webhook tests also passed
  at `-race -count=20`.
- #558: `make check`: EXIT=0, 1134 UI tests; `make test-integration-weatherdelay`:
  passed, five consecutive runs, 7/7 scenarios each; all 12 GitHub checks
  passed, including the new `integration-weatherdelay` job (6m45s);
  `make pr-ready-check` reported PASS, merge state CLEAN.
- #559: `npx vitest run src/screens/settings.test.tsx`: 57 passed; full gate
  not run (one test file changed).
- #561: `make check`: EXIT=0; `-race` over
  `internal/coordinator/api/...`, `internal/coordinator/weathertrigger/...`,
  and `cmd/showmeshctl/...`: ok, no data race;
  `make test-integration-weatherdelay`: ok, all seven tests passed;
  `make pr-ready-check` was refused because required checks had not yet
  reported.
- #563: `make check`: EXIT=0 at `0e360fc`, 1147 UI tests; the builder's
  browser check against a disposable coordinator saw the question on three
  screens in all three themes, a dismiss clearing it, and an unanswered
  question giving way to the delay banner. GitHub checks on the final head
  were not observed before the record was written.
- #562: `make check`: EXIT=0 at `f37ba3f`; `-race` over `internal/agent/`,
  `internal/agent/audio/`, `internal/coordinator/api/`, and
  `cmd/showmeshctl/`: no data race; `make test-integration-weatherdelay`:
  three consecutive runs, eight scenarios each; the new scenario was shown to
  fail on the previous head. The final commit `62ba56c` only unskips one node
  test; it was run alone under `-race -count=5` and linted, and the full gate
  was not rerun on it.

No hardware, deployed-fleet, browser-against-a-deployed-environment, or
live-weather-service evidence exists for any part of this build. Every browser
check recorded above ran against a disposable, repository-local coordinator,
never rehearsal or a deployed coordinator.

Two findings from this session are worth recording for method, not just
outcome: the end-to-end integration test in #558, run against a real broker
with the generated ACL, found that no node could read the weather delay topic
at all, a defect that five earlier pull requests reviewed against fakes had
all missed; and #558's own mutation review found four of its assertions could
not fail no matter what was mutated, because another delivery path or another
part of the same test covered the mutated behavior regardless.



**Goal:** work the defects found in the 2026-09-08 rig session, land the owner
rulings made across both days, and harden the CI gate that had been reddening
unrelated pull requests.

**Completed:** sixty-eight pull requests merged to `main`, all squashes. The
Current state block above records what they produced and what they did not.
Five further pull requests merged to `dev/clock-sync` (#411, #415, #428, #431,
#435), which remains unmerged to `main`.

**Decisions made:**

* Participation is selected, not detected. A show names the FPP and Resolume
  instances that take part; nothing is inferred from connection or playlist
  membership. Recorded on the owning issue and implemented in #422 and #427.
* Unknown members on the two plugin ingest routes are ignored and reported,
  rather than rejecting the whole body. The owner permitted either tolerance or
  tolerance-plus-reporting; the reporting form shipped (#387, #429).
* The fpp.mqtt broker password moves out of its data-directory file into a
  general credentials table in SQLite, as schema v33 (#408).
* The coordinator asks the plugin to republish playlist definitions rather than
  reading them from FPP itself, preserving the contract's section 3.1 rule
  (#412, #417).
* Go support drops to a single version with the floor at 1.26 (#391).

**Questions raised with the owner:** the placement and icon of the phone-width
rail drawer opener, and whether the 720px chrome bar breakpoint is reused, both
left provisional in #425. Whether an unselected instance's attention items sort
last or hide behind a filter, left open by the participation ruling. Whether a
viewer role should hold a `config:read` scope or the limitation is recorded in
SECURITY.md as accepted. None were answered during the session.

**Deferred:**

* The eleven second late show start. #380 added two warning lines; the ten
  second dispatch retry backoff that produces the delay is unchanged, and the
  busy-refusal diagnosis remains a hypothesis that fits the arithmetic. A
  second rig cycle did not reproduce it, measuring a 1.007s gap.
* Carrying the intended gain on `audio.session.resume`. The fade-up was moved
  into the same advance as the resume, which removes the leading tick of
  silence but not the ramp from the stored target.
* Reporting a fade out of cadence, which is what would let any of the fade work
  above be verified from the coordinator rather than by reading the diff.
* The armv7 node agent package, and executing a release publication.
* Sorting FPP and Resolume attention rows by show participation.

**Verification gates:** `make check` was run per pull request against the pushed
commit in the ordinary case. Five pull requests (#371, #389, #394, #398, and
#379's local gate row) record the local gate as `Not run` with the reason that a
separate manager run owned it; that run is not linked from those pull requests.
Eleven pull requests (#386, #393, #396, #411, #416, #418, #422, #423, #426,
#429, #431) record a local gate failure attributed to
`TestStartAfterLoadGapPlaysFromNamedPosition` or
`TestLTCSeekRealignsAudioToNewPosition` in `internal/agent/audio/gstengine` and
merged on a re-run. The eight dependabot pull requests carry no verification
section and were gated by required CI only. #379 corrected its own verification
record during review, walking "proven end to end" back to "up to but not
including publication" after the proof branch was found to have the publish step
stripped out.

Hardware, browser and deployed-environment acceptance for this session's work
was not performed and is recorded as unverified.

**Correction, recorded 2026-09-09:** this entry and the Current state block above
were written on 2026-09-09, after the fact. The session itself recorded nothing:
#366 brought this file current to `6dfecdd` on the morning of 2026-09-08 and the
following sixty-seven pull requests merged with no build log entry, so the
Current state block described `main` as of 2026-09-05 for a full day. Everything
above was reconstructed from `git log`, pull request bodies and the code on
`main`, not from a contemporaneous record.

## 2026-09-05 (weekend build: prepare-ahead audio revisions, end-of-night fade, broker-reconnect inventory, draw-state sample time, gain ceiling on the wire, node asset re-sync, the `media.playlist` kind with routes, screen and night-session reference, hand-fired announcements; `main` `41152b5` to `6dfecdd`)

**Goal:** close the operator-facing defects the 2026-09-01 test session left open that are buildable without hardware, and land the `media.playlist` configuration kind end to end, from the store contract to the night-session picker.

**Completed:** twelve pull requests merged between 03:30 and 08:30 CDT, in merge order.

- #344 (`1c0f4d0`) added the `media.playlist` configuration kind: decode, validate and tombstone delete, sharing the background-audio rules with the night session through three helpers extracted into `nightsession.go` that take the caller's own field path, so night-session error strings are byte-identical to what they were. `kind: cue` is refused as reserved. No schema version was allocated, because the v30 tombstone path is kind-agnostic.
- #346 (`3b8c49a`) derived the prepare-ahead audio staging revisions from `act.EvidenceAt` and moved the staging step constants past `AudioSessionStepStop`, so the dispatch is stable across ticks of one activation.
- #347 (`b8cd221`) added an operator-invoked `POST /api/v1/nodes/{nodeId}/assets/resync` under `asset:write`, its `showmeshctl` verb, its OpenAPI entry, and wired the two previously inert controls on Node detail and Assets. Re-import from FPP was deliberately not built: the plugin contract forbids a coordinator-side fetch and the plugin has no publication code, so an endpoint would ship inert.
- #348 (`c23e1fb`) withheld end-of-night's background-audio clear until the configured fade settles, on both the synchronous path and the tick retry, bounded so a stuck node still ends the night.
- #345 (`a991376`) carried the background-audio gain ceiling onto the wire, gated on a node advertising the newly minted `audio.playback.ceiling` capability. Without that gate a coordinator carrying the field would have made every older agent refuse every background-audio apply.
- #349 (`fd33766`) gave a reconnecting coordinator one report interval before counting its own absence against a node's inventory staleness window, and added the minted `asset.inventory.request` operation so it can pull a fresh report rather than wait. A deployed agent built before this refuses the operation as unknown, harmlessly.
- #350 (`be6ee1c`) added the `media.playlist` routes mirroring `show.playlist`, the OpenAPI paths, the regenerated UI types and the full `showmeshctl media-playlist` verb set. The CLI verbs are in the same pull request because `TestEveryWritePathHasACLIVerb` refuses a write route with no verb.
- #351 (`1169836`) stamped the draw-state signal group from the frame writer's own sampling time instead of the last pipeline transition, so Monitor stops reading a live surface as a day stale.
- #353 (`7d659ea`) added the Media Playlists screen: list, detail, create, edit and delete.
- #352 (`012e021`) let an operator fire an announcement cue directly from Live Control under the minted `cue:activate` scope, with per-node accepted-then-evidence outcomes, and made a click that would dispatch to zero nodes refuse visibly with the two causes distinguished instead of reporting success.
- #354 (`5f4a31b`) let a night session name `{ mediaPlaylist: "<id>" }` instead of an inline block, modelled as a `oneOf` of the inline and reference forms, each refused without the other. The controller pin becomes ownerKind `media.playlist` with that object's id and revision, so editing the playlist re-pins the node without touching the session; readiness fails naming the playlist id when the reference is missing or tombstoned.
- #355 (`6dfecdd`) added the `media.playlist` picker to the night session's background audio.

**Decisions made:**

- Four identifiers were minted by the orchestrator and are recorded in [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md): the `media.playlist` configuration kind, the `audio.playback.ceiling` node capability, the `asset.inventory.request` agent operation and the `cue:activate` scope.
- `resting.backgroundAudio` is modelled as a `oneOf` of the inline form and a reference form carrying `mediaPlaylist` only, rather than a blanket loosening of the required fields, following the `FPPCommandRequest` precedent already in `api/openapi.yaml`.

**Questions raised with the owner:** five, all left open at stand-down and none resolved in this session. Where the Media Playlists screen belongs, since no mock exists and it shipped as a sibling tab beside show playlists. How an operator chooses between the inline background-audio form and a playlist reference, where the existing enabled flag currently does double duty. Whether deleting a referenced `media.playlist` while a night is running should stop the bed: today both paths return early when the reference will not resolve and the coordinator logs a warning, because the stop path derives its node list from the playlist's own items. Whether a coordinator-to-plugin republish command is wanted, which is what re-import from FPP would need. And the `node.multisync.*` signals reading two days old in Monitor, which was traced to the agent stamping them only on a bind attempt and was not filed.

**Deferred:**

- One store defect was filed rather than fixed: every timestamp-ordered list in the store can come back out of order, because RFC3339Nano trims trailing zeros and the `Z` suffix breaks lexical ordering. Twenty-one queries are affected. It is a product defect that presents as a flaky test, and it was surfaced by a gate red on a branch that changed no Go file.
- Gate reliability work was deferred by the owner's word, so none of the red runs below was filed.

**Verification gates:** every merge carried a local gate on its exact pushed head and a GitHub check rollup; the per-pull-request evidence is in the session's handoffs. No hardware, deployed-fleet, agent-runtime or live-show evidence was produced by any lane.

- Browser evidence exists for three of the twelve: #347's route against a disposable coordinator on isolated ports, and #353 and #355, each corroborated by reading the disposable bench coordinator's own SQLite store rather than from the builder's account. #355's saved night session's `payload_json` contained `"backgroundAudio": {"mediaPlaylist": "bench-bed"}`, the reference form. All three benches were confirmed torn down; the rehearsal stack was untouched.
- #351's own issue asks for a browser check during a cue transition. It was not performed and is on the owner's rig list.
- Four red runs stand on the record and none is retired by its later green. `TestCloseTearsDownThreeConcurrentPlayingBranches` on #344 CI run `33952991584` attempt 1 and again on #353's first local gate, dispositioned as the filed gstengine cross-test contamination in a package neither diff touched. The `ApiStore: dispose() actually stops the loop` UI store test on #345 CI run `33955677441` attempt 1 and on #349 CI run `33957250795` attempt 1, twice in one night, in a file neither diff touched. `TestRegistryAwaitResponseResolvesPublishAndSubscribeToOneBroker` on #350 CI run `33957624687` attempt 1, matching the filed two-second live-MQTT deadline signature exactly. And `TestLTCConfiguredDoesNotSlowProgramPlayback` on #354's local gate at `18e0b2a9`, measuring a 615 ms run-ahead against a 260 ms window, recorded under its own name rather than folded into the known LTC onset cluster.
- One CI rerun on #345 was started by a builder against instruction. It is recorded for attribution because it consumed that pull request's single authorized rerun.
- `pr-ready-check` is not satisfied for #350 or #354: in both cases it was run while CI was still in flight, refused, and was not re-run once CI settled. The orchestrator's own pre-merge check stood in its place. This is recorded as a gap, not as a pass.
- Two builder gates were judged unreportable rather than passed and were re-run by their manager: one void on CPU saturation, one that reported no CPU samples at all. Both re-runs agreed with the builder's own logs.

## 2026-09-03 to 2026-09-04 (pre-release build: release spine and release workflow, three-level emergency stop, per-node audio silence, wire deadlines on every dispatch route, tombstone delete for every configuration kind, unused-asset removal, README rewritten to the shipped contract, prebuilt FPP 10 plugin objects; `main` `1fbda2b` to `41152b5`)

**Goal:** put the repository in a state a first pre-release tag could be cut from, and close the operator-facing defects that would otherwise consume the 2026-09-09 to 13 test days.

**Completed:** thirty-three pull requests merged onto `main` across four lanes and three waves, `02e456b` through `41152b5`, plus four in the FPP plugin repository and one in the packaging repository. Grouped by what they change rather than by merge order.

- **Release spine.** #318 (`916ef71`) added `VERSION`, `CHANGELOG.md` and the cut procedure in [RELEASING.md](../RELEASING.md). #327 (`39e514a`) added the tag-driven workflow publishing coordinator and UI images, node agent packages and a GitHub pre-release entry. #329 (`8d8b8e5`) scrubbed the example addresses out of `deploy/.env.example` and documented `SHOWMESH_RELEASE_VERSION`. #323 (`08b6cd9`) rewrote the README status table against the shipped API contract.
- **Emergency stop and silence.** #334 (`d5a8a54`) made all three stop levels black projection and silence audio with per-kind outcomes; #315 (`646e759`) added the three-level control to the Operator UI. #326 (`8a20130`) added the agent-side `audio.node.silence`, an unconditional per-node emergency stop, and #332 (`1c2079d`) its coordinator route and `showmeshctl` subcommand at parity.
- **Commands that used to hang or lie.** #328 (`7df8899`) set wire deadlines on the render, cue catalog and cue activation dispatchers. #341 (`5840517`) extended the HTTP write deadline on every dispatch-and-await route, so an honest unconfirmed outcome can reach the client. #338 (`fd5ed4f`) made a node report engine restore status as a signal, distinguishing retrying from exhausted. #336 (`81bfdc4`) made `showmeshctl` send `If-Match` by default on every config PUT, and #335 (`13d7aeb`) added `showmeshctl audio session show` for CLI evidence parity.
- **Node and configuration hygiene.** #331 (`ed67488`) added a tombstone delete for every per-object configuration kind, minting schema v30. #337 (`9e32df8`) let an operator see and remove the assets a node holds that no cue uses, which needed two new routes, four response types, the `asset.remove` operation and the `node.asset.removed` signal. #339 (`14f12c7`) reported a dangling macro step or playlist entry before it runs. #320 (`22bc16b`) set `LimitNOFILE=65536` on the node agent systemd unit and #322 (`d76c0a5`) removed nginx's implicit upload body limit and fixed the upload error ordering.
- **FPP and Resolume.** #325 (`5f6e5c7`) added an operator-facing notice for a mismatched FPP reconciliation and #330 (`539d00a`) returned the reconciliation verdict on the observation receipt, so a re-import clears the notice. #324 (`1d3ba03`) registered the plugin warning by its message rather than a minted id, superseding the reservation #321 (`f76aa81`) had made. #333 (`23c70ee`) returned site control, interlocks and the resting fade pair from `night.session`.
- **Wave 3, the 2026-09-01 test-session defects.** #342 (`965c5d5`) made start-night run readiness again when the stored result has aged out and refuse only if that fresh pass fails, rather than refusing on age alone. #343 (`41152b5`) scheduled the resting bed's fade-down to complete at the show boundary rather than start there.
- **Held-over browser work from 2026-09-02, and the audio session revision repair.** #310 (`2d3a08f`) and #311 (`00786ad`), both held the previous night pending browser evidence, merged. #314 (`f42be31`) carried audio session revisions as exact int64 and showed what is playing; #319 (`b7c02c3`) repaired the UI test that still expected the old revision type. #316 (`659221c`) let an operator address the audio sessions this coordinator mints and #317 (`6b1c470`) confirmed a gain the engine honored instead of demanding float equality. The dependabot bump #253 (`02e456b`) merged in the same window.
- **Outside this repository.** The FPP plugin can now be installed on FPP 10 without compiling on the player: prebuilt objects per architecture, digest-locked release manifest entries, and an installer that fetches by digest and falls back to compiling. Plugin `main` reached `9628aeb` through pull requests #21, #22, #23 and #24; packaging repository fpp-showmesh reached `e96de47` through its pull request #9.

**Decisions made:**

- The plugin warning is registered by its message rather than by a minted identifier, which supersedes the identifier #321 had reserved the same morning.
- `media.playlist` did not exist yet; schema v30 belongs to the tombstone delete. v31 onward is free, per [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md).
- The README status badge stays at pre-alpha. The badge tracks live-show and hardware evidence, not API surface, so a larger shipped contract is not a reason to move it.
- `showmeshctl`'s `If-Match` precedence is an explicit flag, then a revision carried in the operator's own payload, then a fresh read; `--force` sends none, and a not-yet-created object sends none so first creation still works.

**Questions raised with the owner:** two were left with him at stand-down. Whether to publish the candidate plugin release artifacts, which is the one thing standing between the prebuilt chain and a real install: the objects build, the manifest locks them, the installer fetches and verifies them, and the bench proves both paths, all against locally served artifacts. And whether `CHANGELOG.md`'s 0.1.0 entry needs extending before a tag, since it was written before the last night of merges.

**Deferred:**

- The armv7 node agent package is not produced by the release workflow: the cgo build fails on 32-bit. Filed separately.
- Two follow-ups were noticed and deliberately not absorbed: a pre-flight binding check for the macro-step-to-action and playlist-entry-to-cue edges, and the emergency-stop Resolume fan-out attributing each result to an instance it was not scoped to, which is unreachable while the schema caps Resolume instances at one.
- Three known environment reds were left as known reds rather than fixed, by the owner's word: gstengine cross-test contamination and two load-sensitive test flakes.

**Verification gates:** every merge carried a local gate on its exact pushed head and a GitHub check rollup, with the per-pull-request evidence in the session's handoffs. Certification content for #327 and #329 was written by the orchestrator from the manager's own message after that manager's session was lost in a Mac crash, and both files say so.

- `.github/workflows/release.yml` run `33816138250`, a `workflow_dispatch` on `main` at 2026-09-03T23:06:41Z, concluded `success`. That is the only end-to-end exercise of the release path, and it is a dispatch rather than a tag. **No tag has been cut and nothing has been published**, so no published image or package has been pulled or installed.
- #329 did not run `make check` and did not need to: it changes `deploy/.env.example` and `deploy/README.md` only. `docker compose config -q` was run instead on three configurations, including the negative case where the required variables are absent and the file correctly refuses. #323 is README-only and ran a documentation gate: the whole rendered file read start to finish and every relative link in the edited sections resolved with `test -f`, since this repository has no link checker.
- Browser evidence exists for #334, against a real coordinator with the three grouped outcome tables observed. Its audio node was a throwaway responder speaking the wire protocol rather than a real agent, and the check predates the write-deadline commit in the same pull request. #333's browser check ran against a disposable bench coordinator on isolated ports, torn down afterwards.
- The 502 that #341 fixes was found at that bench, not in the brief: nginx logged an upstream close for a request the coordinator was still handling, because the shared ten-second write timeout is shorter than every dispatch-confirm deadline in the API.
- Six known environment reds were recorded verbatim across the lanes with their dispositions and none was retired by a later green: the start-onset LTC red, gstengine cross-test contamination against two different victim tests, the UI store `waitFor` red, a `settings.test.tsx` label red, and a wall-clock night-prepare-site flake a builder disclosed itself rather than letting three green reruns bury.
- Two reds were not environment reds. #331's first gate found three real defects in its own diff, including a migration that was not replay-safe, all fixed before merge. #318's first gate failed on two Live Control tests that were reproduced failing on unmodified `main` at the same commit, caused by #311's assertions expecting the revision type #314 had changed, and fixed on `main` by #319.
- One CI run, `33851992920`, was cancelled deliberately by the orchestrator after a job hung past cancel-in-progress, against a head that was superseded anyway. It is recorded as a cancellation with no test name.
- The packaging repository has no CI. Its suite was run locally at the merged head: 319 passed, 0 failed.
- **No hardware, deployed-fleet or live-show evidence was produced or claimed by any lane.** Nothing has been installed on a real FPP player; every plugin result is containerized. The cross-host reproducibility of the prebuilt objects is a two-host result for amd64 and armv7, and arm64 was built on one host only. Real-host ARMv7 compile time is unmeasured; the emulated 12.7x ratio is a property of the emulator, not evidence about ARM silicon.

## 2026-09-02 (overnight wave: invocation reason text, per-host FPP MQTT staleness, OnFailure abort coverage, derivation-invalid boundary retries, UI reconcile worklist, framewriter stall test, evidence-broken marker schema v29, config PUT precondition coverage complete; `main` `58678ff` to `1fbda2b`)

**Goal:** land the overnight queue of independently-scoped pull requests: an action-invocation reason-text fix, per-host FPP MQTT collector staleness rows, a macro OnFailure test-coverage gap, resting-boundary retry handling for derivation-invalid state, the operator UI reconcile worklist, a framewriter stall test hardening, the evidence-broken marker (schema v29), and the last ten config PUT precondition handlers.

**Completed:**

- #304 fixed a resolved action invocation reporting its `outcomeReason` text as though it were still pending: the field now derives from the invocation's own resolved state instead of the pending-state text carried over from before resolution. Merged at `8870290`.
- #303 changed the FPP MQTT collector to emit one row per configured host instead of one row overall, each row independently sorted and each carrying its own staleness reason, distinguishing a host that has never published from one that went quiet. Merged at `2121009`.
- #305 added the `OnFailure` abort-path coverage to the macro run tests that the `OnUnconfirmed` path already had, a five-mutation test record with no production code changed. Merged at `59d86b5`.
- #306 added retries for a resting-night boundary that finds itself in a derivation-invalid state, instead of wedging the night outright: the retry keys on the `Kind` carried on the boundary's own JSON and fires only on an explicit derivation-invalid stamp, bounded to three attempts, with the existing degrade guard left untouched. One CI timing test in the audio engine ran red on the first attempt and green on an authorized rerun; both runs are recorded in the pull request. **Known limit, stated in the PR:** a session already wedged before this change stays wedged; the only remedy is `end-session` followed by `prepare-site`. Merged at `a9aab56`.
- #307 (doc-only) committed the operator UI reconcile worklist to `docs/build`, including the row-13 ruling that a control stays API-only rather than gaining a UI home. Merged at `d8453dc`.
- #308 changed the framewriter stall test to wait past two rate-window closes instead of one, proven against a forced two-close case where the old deadline failed as a negative control, and twenty green runs of the old test shown to have never actually exercised the defect it was meant to catch. Merged at `9259cd1`.
- #309 added an evidence-broken marker: a nullable `evidence_broken_at_millis` column (schema v29), set only when a sequence-regression is refused and cleared either by the instance's next accepted observation or by the operator reset route deleting the stored observation row. Surfaced on `GET /current-runs` and the per-instance reconciliation route. ADR-043 amended in the same pull request, dated. The PR's verification table records all five local gate invocations, including two environment-caused reds, verbatim. Merged at `d956b26`.
- #312 extended the `If-Match`/`If-None-Match` revision precondition to the ten remaining singleton config handlers via `checkRevisionPrecondition`, completing the coverage across all twenty config kinds that #300 began. **Stated limits:** the precondition is opt-in, no client sends the header yet, and UI/CLI adoption is pending. One CI timing test in the audio engine ran red on the first attempt and green on an authorized rerun; both attempts are recorded in the pull request's verification table. Merged at `1fbda2b`.

**Held open, not merged this session:**

- PR #311, restoring an apply-session control to Live Control's audio sessions drawer, is certified except for browser evidence; a morning bench session is planned.
- PR #310, keying the background-audio asset select by id and dropping the NUL-byte composite-key packing in `ui/src`, is likewise held for the same reason.

**Decisions made:** none by this entry.

**Questions raised with the owner:** none.

**Deferred:**

- PR #311 and PR #310, pending browser verification on the morning bench.
- Three test-reliability gaps found and filed as issues this session rather than fixed: `gstengine` timing sensitivity under load, a broker registry test's 2-second deadline, and a race-detector timeout observed on the `api` package. Referenced here generically; the issues carry the detail.

**Verification gates:** state of gates as recorded in each pull request at merge time. No hardware, deployed-fleet, or browser verification is claimed for any of the eight merges above.

- Each of #304, #303, #305, #306, #308, #309, #312 carried its own green GitHub check rollup at merge, per the pull request record. #307 is doc-only.
- #306 and #312 each had one audio-engine CI timing red followed by an authorized rerun, both attempts recorded in their pull requests as noted above.
- The rehearsal stack's coordinator and UI were redeployed from `main` this session, data preserved; no new browser or hardware evidence was collected against that redeploy.

**Environment:** the rehearsal stack's coordinator and UI were redeployed from `main` (schema and other data preserved across the redeploy).

## 2026-09-01 (operator UI overhaul branch: three owner review rounds, `main` merged in, UI gates re-run at `a257ad8`)

**Goal:** record the state of `feature/operator-ui-overhaul-2` as evidence, and bring the repository's own documentation into line with the UI that exists on it. No code was changed by this entry's author.

**Completed:**

- **Three owner review rounds are applied on the branch**, on top of the 2026-08-30 per-screen stack. Round one is `3734b72` (timecode offsets, terse copy, the transport row, now-playing absence, signed-out plates, the issued credential). Round two runs `1e03010` to `208c82e` (macro step editing, the chrome-bar show and mode pickers, fallback-program evidence, principal administration, the audio session transport, the kit `Drawer`, every inspector floated into it, and a layout pass). Round three runs `d5d5d6e` to `ec3991a` (node detail into a 960px drawer over Monitor › Fleet, one page width with every per-screen cap deleted, inline chip alignment, the `ReorderButtons` pattern, Live Control rebuilt on the kit with one `LifecycleCommands` element and a playlist select fed by imported FPP playlist definitions, the audio session drawer, and a copy pass that cut architecture prose and fabricated example names).
- **`main` was merged into the branch** at `a257ad8`, the first time the two have met. The branch is 177 commits ahead of `main` at `289806e` and 0 behind it. Pull request #301 was opened on 2026-09-01 on the owner's instruction after his click-through of the round-three build.
- The seven round-three rulings are recorded as **D-023 to D-029**, with the commit that applied each. They are kept with the operator UI design guide, [UI-DESIGN-GUIDE.md](../design_handoff_operator_ui_overhaul/UI-DESIGN-GUIDE.md); the working file they were first written in has since been retired.
- Documentation brought into line with the code: [UI-DESIGN-GUIDE.md](../design_handoff_operator_ui_overhaul/UI-DESIGN-GUIDE.md) rewritten from `ui/src` (tokens against `kit/styles/tokens.css`, layout against `shell.css` and `drawer.css`, the screen map against `app/App.tsx`, the component rules against the kit, and the pre-PR checklist gaining the defect classes that pass jsdom and fail in a browser); `AGENTS.md` and `CLAUDE.md` now point UI work at the guide and the kit rule; `docs/ui-rebuild/HANDOFF.md` and `REBUILD-PLAN.md` state the branch's real position; `CONTROL-INVENTORY.md` marks three node rows as not carried into the drawer, with the reason for each.

**Decisions made:** none by this entry. D-023 to D-029 are Eric's, given live during round three and recorded with the operator UI design guide.

**Questions raised with the owner:** none.

**Deferred:**

- The pull request to `main`, and the reconcile pass after it. Both are the owner's.
- Three of the four `design/revision1` features are drawn but not built (the Shows › Assets sequence-coverage roll-up, list-then-detail node routing with a Declare action, and Monitor › Fleet's playlist-definitions block). Recorded in that folder's README; no ruling exists for them.

**Verification gates:** run in this session in a worktree of the branch at `a257ad8`, with a clean tree apart from untracked `ui/node_modules`. UI gates only; the diff this session produced is documentation.

- `npm run typecheck` (both `tsconfig.json` and `tsconfig.node.json`): exit 0, no output.
- `npm run lint`: `2 problems (0 errors, 2 warnings)`. Both warnings are pre-existing: `react-refresh/only-export-components` in `ui/src/app/SessionBand.tsx:48`, `react-hooks/exhaustive-deps` in `ui/src/screens/NodeDetail.tsx:219`.
- `npm test` (vitest): `Test Files 1 failed | 40 passed (41)`, `Tests 2 failed | 826 passed (828)`. Both failures are in `src/api/store.test.ts`. Re-running that file alone immediately afterwards passed `88 passed (88)`. This is the interference `docs/ui-rebuild/HANDOFF.md` documents: those cases drive a real jsdom connection and fail when a dev server or fixture coordinator is listening. **The full suite was not observed green in one run this session.**
- `npm run build` (typecheck, then `check-old-design.mjs`, then `vite build`): built, 125 modules, `dist/assets/index-7WQ2WXky.js` 763.39 kB with the pre-existing 500 kB chunk-size advisory.
- Generated-client freshness, the `make ui-gen-check` body run by hand: `npm run gen:api` rewrote `ui/src/api/generated/schema.d.ts` and `git diff` on that file is empty, so the client matches `api/openapi.yaml`.
- **No documentation or link checker exists in this repository.** `grep -n "lint-docs\|markdown\|links" Makefile` matches only two unrelated comments about linking C libraries.

**Not run, and not claimed:**

- The Go half of `make check` (`fmt-check`, `vet`, `lint`, `test`) and `make check` itself. The review rounds' own diffs were `ui/`-only, and the merge of `main` at `a257ad8` has not been gated end to end anywhere this session can see.
- `make test-integration` and the FPP integration suite.
- Any browser check by this session. The three review rounds were driven in a browser against a rehearsal-coordinator deployment by the orchestrating session, but no screenshot, log or terminal capture from those runs was handed to this record, so no browser verification is claimed for this branch.
- Hardware, deployed-fleet and live-show verification. None exists for any part of this branch.

## 2026-09-01 (evening wave: ctl parity, catalog-deploy and render-restart hardening, audio wire deadlines and signal freshness, media-type asset identity v28, cue prepare-ahead, macro refusal outcome, session expiry; `main` `998d4a6` to `b4a60ae`; plugin repo #18/#19)

**Goal:** land the evening's queue of independently-scoped pull requests, following the morning's multi-node audio fold, covering `showmeshctl` response parity, catalog-deploy and render-restart defect fixes, a preflight/install hardening pair, audio session wire deadlines and signal freshness, asset identity's media-type gap (schema v28), coordinator-scheduled audio prepare-ahead, macro refusal-outcome documentation, and night-session expiry cleanup; plus two plugin-repository fixes.

**Completed:**

- #278 closed six response-parity gaps in `showmeshctl`'s GET decoding: `node.audio`, `snapshot.macroRuns`, `snapshot.auditStore`, night session authorization, Resolume recovery's `resolumeConfigured`, and observation entries' `resource` were silently dropped. `resolumeConfigured` absent now decodes to `*bool` nil rather than the bool zero value (which had rendered "not configured" for a coordinator that never said so), and the explicit-false path no longer skips the recovery record and last restore. `getResponseFieldExemptions` is now empty. Merged at `998d4a6`.
- #289 fixed `resolveCueCatalogDeployReplay` discarding two `json.Unmarshal` errors and `store.CallerIntentPayload`'s discarded bool on the replay path, which let a row that failed to decode return a confidently wrong, zero-valued Show/Generation/Revision instead of a visible failure. Both decode failures now produce a 409 conflict. A second pass added positive-evidence detection: a non-empty `commands.caller_intent` payload that decodes to no show, no generation, and no revision at all (an untagged wrong-family row landing without a decode error) is refused the same way, since this route's own writer never leaves all three blank. This narrows, but does not close, the underlying family-overlap gap for a wrong-family row carrying plausible non-zero values. Merged at `f5b47b7`.
- #291 added `getJSONKeepingRaw` and `printJSONBody` so `-output json` for `nodes`, `node <id>`, `snapshot`, `night status`, and `resolume recovery status` prints the coordinator's own response bytes instead of re-serializing a decoded struct, so a field the contract grows reaches a scripted consumer immediately. **Breaking change, owner-approved:** `showmeshctl node <id> --output json` no longer prints the bare node object; it prints the wrapped response (`{"serverTime": ..., "node": {...}}`). The PR body flagged this explicitly as needing an owner decision on sequencing before merge. Merged at `08f579a`.
- #287 stopped a mid-show catalog deploy that leaves the running Cue's resolved sequence and content hash unchanged from forcing a visible stop-then-start restart of the render frame writer: `surfaceAlreadyActivated` no longer gates on `CatalogRevision`, only `Show` and `Generation`; an empty content hash on either side of the comparison never counts as agreement, forcing the safe (restart) path instead. Persists the refreshed authorization tuple with no writer restart so a later reboot's boot-clearing rule does not wrongly discard it as unauthorized. A second commit added a mutex to the test helper `fakeClock` after the race detector caught concurrent unlocked access between a test goroutine and a frame writer's own tick, and routed the package's remaining direct `clock.t` reads through the locked accessor. Merged at `597b86d`.
- #282 exercised `install.sh`'s actual `preflight.sh --runtime-only` branch, unprivileged, with a normal login PATH, rather than only the build-host mode the bench previously ran as root (whose PATH already includes `/usr/sbin`, hiding that `ldconfig` lives there off an unprivileged user's PATH). The bench now runs the runtime-only branch twice: once with the runtime library present (must pass, naming `libltc.so.11` specifically) and once with it moved out of every `ld.so.conf` directory (must fail, naming it). Merged at `102c9a5`.
- #284 added an `ldd -r` runtime-library version-floor check to `install.sh`, replacing plain `ldd`'s presence-only check. Plain `ldd` only resolves sonames; a library present under the right name but too old (missing a symbol the binary needs) resolves cleanly under plain `ldd` and only fails later at load with an undefined-symbol error. `ldd -r` additionally resolves relocations and reports "undefined symbol" for that case. `ldd` itself stays optional (warns and proceeds if absent, like the installer's other soft checks). **The mechanism was proven against a synthetic library pair built with one symbol present and removed under the same soname**, not against a real GStreamer/GLib regression. Merged at `cf32953`.
- #292 set `CmdPayload.Deadline` for the nine classified `audio.session.*` commands (advance, apply, clear, pause, prepare, resume, seek, start, stop) via a new positive list, `audioCommandDeadlineActions`, with a 60-second generous deadline. Before this, the coordinator never set the deadline for these commands, so the agent's own staleness guard in `command.go` was dead code for all of them. An action not on the list, including one that does not exist yet, is unaffected. Merged at `cf1338a`.
- #293 fixed `node.audio.device`, `.program`, and `.outputs` signals being stamped with the agent's one-time startup probe time (`DiscoveredAt`) instead of the report tick's own evidence time (`ObservedAt`), which aged them out of the coordinator's 45s validity window shortly after agent start and kept them stale for the life of the process. Also changed `node.audio.ltc.state` to derive from the LTC generator's own live, per-tick state instead of a one-time startup capability probe run before the engine bound its LTC channel (which could read "unavailable" for a node actively emitting LTC). Scope confirmed as `internal/coordinator/collector/nodeaudio` only; `internal/agent/audio` and `pkg/mqttproto`'s wire fields are untouched. A follow-up commit added `TestPollDiscoveryCachedSignalsAllUseObservedAtNotDiscoveredAt`, which found three of seven signals (program, device reason, outputs enumerated/truncated) were not actually protected by the pre-existing evidence-time test because the test fixture set both timestamps equal. Merged at `a7d7a67`.
- #294 made media type part of asset identity (schema v28): `assets_current` and `assets_identity` both widen to key on `media_type`, so an FSEQ and its own audio uploaded under the same show/sequence/target no longer compete for one slot (the second upload had silently superseded the first, with a cue's render or audio resolution then handed the wrong file, decided by content-hash sort order). `store/assets.go`'s supersession, identity-match, and current-asset lookups, plus `assetsync/cuecatalog.go`'s `resolveAssetFor` and `assetsync/showmeshaudio.go`'s `resolveAssetForWithSize`, now take a caller-stated media type rather than resolving blind, matching `renderdispatch.go`'s already-merged sibling fix for render apply. ADR-028 decision 1 amended in-commit to record the widened identity. `docs/build/IDENTIFIER-REGISTER.md`'s v28 row records both widened indexes. **Unit and fixture level only; the rig reproduction (uploading audio for a sequence on the rehearsal rig and watching the render survive) was not performed and is the maintainer's**, per the PR's stated acceptance gap. Merged at `2398fdb`.
- #295 added `Manager.Promote` and a staging session identity (`PrepareStagingSessionID`) so a coordinator-scheduled prepare-ahead can move an already-loaded engine handle from a temporary staging session onto the show session and start it there, skipping the media load `Start` would otherwise do, closing the video-leads-audio gap at cue transitions. `activateAudio` now attempts `Manager.Promote` against the staging session before falling back to the ordinary Apply/Prepare/Start sequence. At cue N's activation the coordinator dispatches a staging `audio.session.apply` carrying cue N+1's resolved media (found via the playlist's own ordered entries) followed by a bare `audio.session.prepare` against the staging session id; this is deliberately not an authorization decision, since `Promote`'s own identity check at real activation time gates whether staged content is ever used. The dispatch path is best-effort with a recover so a panic there cannot crash the tick loop or affect cue N's own already-dispatched activation. Merged at `8e26718`.
- #296 documented, at the two existing collapse sites (`mapResolumeActionResult`, `mapAudioSessionCommandResult`), why a refused macro step reports outcome `failed` rather than `refused`: `OnFailure` is the only per-step continuation policy a macro step has, and a deliberate refusal needs the same abort/continue answer an unexpected failure does. No behavior changed; both mappers gained unit tests asserting on `outcome` and that the refusal's own reason survives into `outcomeReason`. Merged at `ce52a94`.
- #297 added an agent-computed expiry deadline to a background-audio bed session's desired state, closing the unreachable half of end-session's bed cleanup: when the coordinator cannot reach a node at end-session (dispatch error, refusal, or an outcome that never confirms), the `audio.session.clear` never lands, the agent's persisted session record survives, and `RestoreAll` had resurrected the orphaned bed at every agent start indefinitely. The coordinator sends a relative TTL (`expiresInMs`) on every apply and periodically re-affirms it while a bed plays steadily, piggybacked on the existing per-tick advance; the agent converts the TTL to an absolute deadline on its own clock at receipt, so the two sides' clocks never have to agree. `RestoreAll` retires a session only once its deadline has passed, never as live teardown of a playing session. A record with no expiry ever set is never retired on that account, so upgrading a fleet with existing sessions does not mass-retire them. `expiresInMs` is opt-in on apply; the field already existed on the wire in practice and `schema.d.ts` is now regenerated to match. Merged at `b4a60ae`.
- Plugin repository (`ShowMeshSystems/showmesh-fpp-plugin`): #18 moved the C++ canonicalization parser's container-depth check from the top of `parseValue` (which never ran for an empty container, since `parseValue` is only called for a container's first element) to container entry in `parseArray`/`parseObject`, matching the Go coordinator's own check and catching an empty 201st container the C++ side had missed; also added byte-level UTF-8 validation to `parseString`, since the parser previously copied unescaped multi-byte UTF-8 bytes into output without validating them, letting a lone continuation byte, a truncated sequence, or an over-long encoding canonicalize to a different hash than the coordinator (which refuses all three). Vendored `test/fixtures/fpp/canonicalization.json` verbatim from the merged coordinator `main` (`ShowMeshSystems/showmesh@e342bde8`), confirmed byte-identical by sha256 on both sides. Merged at `a37cbd0`. #19 added `-count=1` to the Makefile's `test` and `test-race` targets and to the CI Test step, since `go test ./...` and `go test -race ./...` trust Go's test result cache and can report `(cached)` for an unchanged package instead of re-running it; the CI step restores the build cache via `actions/setup-go`'s `cache: true` and can hit the same stale-result risk. Merged at `7d270c9`.

**Decisions made:** #291's node single-get response re-nesting was put to the owner before merge and ruled: convert to true passthrough now, since no scripted consumers exist and the CLI is pre-release; the passthrough shape is the pattern for the remaining GET commands. The owner also ruled media type into asset identity (#294, ADR-028 amendment) and the opt-in expiry design (#297) during this wave; both are recorded in their entries.

**Questions raised with the owner:** the system-wide wire-deadline question (whether every coordinator command should carry one, and what an elapsed deadline does on the render and cue paths) was filed for owner decision during #292's work and remains open.

**Deferred:**

- #289 narrows but does not close the underlying `commands.caller_intent` family-overlap gap: a wrong-family row carrying plausible non-zero values is still undefended, and waits on the requested_revision/caller_intent discriminator work tracked separately.
- #291's `showmeshctl` GET passthrough covers five commands only (`nodes`, `node <id>`, `snapshot`, `night status`, `resolume recovery status`); the remaining GET commands (audit, events, principals, tokens, FPP instances, Resolume instances, macro runs, audio settings, and the rest) and every write/command-dispatch path are unconverted, left for a follow-up. `fppconnect status <node>` and `render status <node>` carry the identical re-nesting risk if ever converted and were deliberately left alone.
- #294's rig reproduction (uploading audio for a sequence on the rehearsal rig, watching the render survive) is the maintainer's and was not run this session.
- #295's real prepare-ahead effect (whether the video-leads-audio gap actually closes at a cue transition) has no hardware or rehearsal-rig evidence from this session.
- #297's hardware acceptance (an actually-unreachable node at end-session, observed over a real fleet reconnect) is the maintainer's and was not run this session.

**Verification gates:** state as recorded in each pull request's own body; none of it re-run in this session by this entry's author. Every pull request in this wave shows all 12 GitHub checks green on its final merged commit, confirmed by the merge-time status rollup (`changed-files`, `integration`, `integration-fppmqtt`, `integration-broker`, `fpp-plugin-release`, `test (1.25.0)`, `test (1.26.6)`, `lint`, `ui`, `vuln`, `docker`, `test-gate`, all `SUCCESS`), and the plugin repository's two PRs show all 8 of its checks green (`go (1.25.0)`, `go (1.26.0)`, `lint`, `native-core (g++)`, `native-core (clang++)`, `fpp-adapters (fpp9)`, `fpp-adapters (fpp10)`, `release-artifacts`).

- #278: an earlier local `make check` run at the pushed commit failed on `TestFollowMacroRunJSONModePrintsEveryPollEvenWhenUnchanged` (untouched by this branch); a second run against the identical commit passed clean. GitHub's `test (1.25.0)` leg separately red on that same commit on `TestFrameWriterKeepsRenderingWhenFilenameMatches`, a hard-fenced, untouched path; `cmd/showmeshctl` itself passed on both Go versions on GitHub. Both reds are recorded as unretired/unexplained by the PR body; the merge-time rollup shows all 12 checks green. Mutation proof covers all four fixed decode paths; no mutation survived.
- #289: local gate history recorded four runs against the final commit, including one blocked by a lock-file misuse (`lockf` missing `-k`) and one hitting a known, unrelated TypeScript flake (a Go-only diff cannot reach it); the fourth run passed clean through every phase. Mutation proof: both decode-error checks and all four clauses of the new all-zero guard independently confirmed red when reverted, green on restore.
- #291: `make check` passed at the pushed commit (all phases); `go test ./cmd/showmeshctl/...`, `gofmt -l`, `go vet` all clean. Four mutation proofs (nil-check, negation, early-return suppression, audit-store nil-check), none survived. Text-mode-unchanged asserted by diff (no text-rendering function line changed) rather than solely by test. Integration not run locally per branch instruction; GitHub CI is the stated arbiter.
- #287: local gate red on `TestFrameWriterRateDropsToZeroAfterPipelineStalls` under a measured ~266 1-minute load average; the touched package (`internal/agent/pipeline`) is byte-identical between main and the branch, and the same test passed 6/6 on both in an unloaded clone. GitHub's `ui` job was named as arbiter for phases the loaded local run never reached; merge-time rollup shows all 12 green.
- #282: shell syntax check and shellcheck clean; bench run (`sm-node-install:dev` container) passed all checks including the new 6b.i/6b.ii unprivileged runtime-only cases. Integration not run (shell-script-only change).
- #284: shell syntax and shellcheck clean; bench run against the post-merge head passed all 15 named checks. Mechanism proof against a synthetic present/removed-symbol library pair under one soname, plus a regression check confirming reverting to plain `ldd` reproduces the failure the bench is meant to catch. Integration not run (shell-script-only change).
- #288: `go test ./internal/coordinator/api/... -run TestNightPrepareSite -count=1` passed. Two mutation proofs (unbounded dispatch, silently-uncounted skip) both caught by distinct assertions (dispatch count, warning log). Integration not run (test-only change).
- #292: `go test ./internal/coordinator/api/... -run TestAudio -count=1`, the pre-existing past-deadline-refusal test, `go test ./internal/agent/audio -count=1`, `gofmt -l`, `go vet` all passed/clean at the pushed commit. `make check` explicitly not run this branch (needed a lane-manager gate slot). Three per-clause mutation proofs on the new condition and its computed value, none survived. Integration not run (unit-level audio-session change, FPP suite does not cover it).
- #293: package-scoped `go test`, `gofmt -l`, `go vet` all clean; full `make check` passed (55 Go packages, 0 FAIL, 90 UI test files / 1119 tests), `make pr-ready-check` PASS, 12 GitHub checks. Six mutations (five ObservedAt/DiscoveredAt stamps plus one ValidFor bypass) each independently caught, run twice (author and lane manager, against both the prior and current commit); three of the six had survived against the first pushed commit before the added coverage closed the gap.
- #294: `make check` passed at the pushed commit despite a measured load spike (1-minute load average 16.91 to 270.06 across the run), 55 Go packages ok, 90 UI test files / 1119 tests. Narrow package tests (`store`, `assetsync`, `api`), `gofmt -l`, `go vet` all clean. 12 GitHub checks passed. Integration not run (not required by the changed subsystem; local gate already covers full Go and UI suites). Acceptance gap stated explicitly in the PR body: rig reproduction not performed, migration proven against a seeded pre-v28 database only.
- #295: `/build/bin/showmesh-check` (the `showmesh-dev-01` build VM gate) passed, EXIT_CODE 0. Integration not run (scheduling/session-handling change covered by the local gate's own unit and race-mode coverage; no FPP or broker-backed target run).
- #296: `make check` passed (55 Go packages, 0 FAIL, 90 UI test files); package-scoped `gofmt -l`, `go vet`, `go test -count=1` all clean; 12 GitHub checks. Four mutation rows (resolume and audio refusal outcome/reason, each independently run by builder and a certifier), all caught.
- #297: `make check` passed under a `lockf`-guarded gate run, 0 FAIL/panic/DATA RACE lines, tree clean before and after. A separate merged-tree check (merging `origin/main`, including #295's `8e26718`, into a detached copy) confirmed no conflicts, a clean `go build ./...`, and a race-mode run over the shared audio/coordinator packages with 0 DATA RACE lines. `make pr-ready-check` PASS, 12 GitHub checks.
- Plugin #18: fixture vendored byte-identical (sha256-verified) from the coordinator's merged `main`. No standalone gate table quoted in the commit message; the plugin repository's own 8-check CI rollup is green on the merge commit.
- Plugin #19: mechanical CI/Makefile change (`-count=1` at three call sites); the plugin repository's own 8-check CI rollup is green on the merge commit.

No hardware, deployed-fleet, browser, or live-show verification was performed for any item in this wave; every claim above is container/unit-level or CI-observed. #284's `ldd -r` mechanism is proven against a synthetic library pair, not a real GStreamer/GLib version regression. #294's rig reproduction, #295's hardware prepare-ahead effect, and #297's live-fleet-unreachable-node acceptance remain the maintainer's, per each PR's own stated acceptance gap.

## 2026-09-01

**Goal:** land the multi-node audio contract on `main` and clear a handful of standing PRs (PR template convention, register bookkeeping, a render-surface staleness fix, and a store-connection-pool regression test).

**Completed:**

- The `audio_sessions` re-key migration was renumbered from v21 to v27 on `dev/multi-audio` itself, pull request #274, merged at `6505b5d` into `dev/multi-audio` (not `main`). This matched the number `main`'s own `docs/build/IDENTIFIER-REGISTER.md` already reserved for the re-key, so a released binary that had already stamped a store at `main`'s shipped maximum (26) actually runs the re-key instead of silently skipping it. A new test, `TestMigrateV27AppliesToAStoreStampedAtMainsShippedMaximum`, migrates a store stamped at `PRAGMA user_version = 26` and asserts the composite key is enforced and every seeded row's data survives.
- `dev/multi-audio`'s content reached `main` through a fresh branch, `dev/multi-audio-rebuild`, rather than through `dev/multi-audio` itself. Pull request #280 transplanted all nine non-merge commits from `dev/multi-audio` onto current `main` (completeness proven by full-tree accounting per the PR body) and merged at `be44bfa`. `main` now carries: `audio.node` role and zone declarations, per-Cue audio/LTC/announcement output targets that can address one node or fan out across several, three new readiness conditions (`audio-ltc-emitter-ambiguous`, `audio-target-unbound`, `audio-target-unresolved`), the night-mode bed and announcements fanned out across configured target nodes, and the `audio_sessions` re-key at schema v27 (unchanged from what #274 had already set on `dev/multi-audio`). ADR-045 records the contract. The pull request originally tracking this fold, #234 (`dev/multi-audio` to `main` directly), is closed as superseded by #280; its branch is kept only for reference.
- `main`'s schema version now runs to v27 (`internal/coordinator/store/migrations.go`), one past the v26 backfill rename that shipped earlier the same day.
- Pull request #272 replaced the two em-dash separators in `.github/pull_request_template.md`'s verification table with colons, merged at `7348b20`. Every PR body written by following the template verbatim had inherited an em-dash and failed the repository's no-em-dash convention at the final gate.
- Pull request #273 corrected `docs/build/IDENTIFIER-REGISTER.md`'s v26 row from "reserved" to "shipped", matching `migrations.go`, merged at `ae08e93`.
- Pull request #275 stopped a render surface from continuing to draw its last held sequence once FPP's MultiSync timeline moved on to a sequence that surface has no content for. `internal/agent/pipeline/frame.go`'s frame writer now compares the timeline's reported filename against the sequence it actually opened on every content tick, falls to black, and reports a new, fourth `Drawing` state (`stale`) rather than falling through to the operator's configured idle output. Merged at `c9e25ff`.
- Pull request #276 added `TestOpenPinsMaxOpenConnsToOne` in `internal/coordinator/store/store_test.go`, pinning the asset store's connection pool at one open connection so a future widening fails this test by name instead of surfacing later as an intermittent UNIQUE constraint failure under concurrent asset upload. Merged at `4d070a9`.
- `main` is now at `be44bfa`, in merge order: `7348b20` (#272), `ae08e93` (#273), `c9e25ff` (#275), `4d070a9` (#276), `be44bfa` (#280).

**Decisions made:** none recorded as new decisions this session; ADR-045 (multi-node audio contract) is carried in from `dev/multi-audio` by #280, not authored in this session.

**Questions raised with the owner:** none this session.

**Deferred:**

- The two-node hardware acceptance for the multi-node audio work is owner-owned and was not run; #280's PR body states this explicitly, and #234's closing comment restates it.
- `dev/multi-audio`'s own migrations list and `IDENTIFIER-REGISTER.md` copy still stop at v21 in structure (per #274's PR body); reconciling that against `main`'s v22 through v26 was out of scope for #274 and is now moot for `main` itself since #280 transplanted the content directly rather than merging the branch.

**Verification gates:** state as recorded in each pull request's own body; none of it re-run in this session.

- #274: `showmesh-check` passed at `363069a3` (fmt-check, vet, lint, test, ui-lint, ui-test, ui-build, ui-gen-check). Mutation proof: reverting the migration entry back to version 21 fails the new test; restoring version 27 passes it. No integration run (store-schema renumber only, no FPP or hardware surface).
- #280: local gate passed at `d031600b` (fmt-check, vet, lint, gstengine, everything else, ui-lint, ui-test, ui-build, ui-gen-check). `make test-integration` passed at `d031600b` (0 failed). `SHOWMESH_FPP_TEST_PREBUILT=1 make test-integration-fpp` passed at `d031600b` against pinned image digest `ghcr.io/showmeshsystems/showmesh-fpp-test@sha256:94c38cd2168ae9d5da820a678360a55837685915ffc4deb1a283604e5f01d1ff` (0 failed). GitHub checks passed (12 checks) at `d031600b`. No browser, deployment, or live-show verification performed.
- #272: local `grep -c` check passed (0 em-dashes); no integration run (documentation-only).
- #273: no local or integration run (documentation-only, one word in a status cell).
- #275: `make check` passed against the pushed head `4c5605a7` (all eight targets). `make test-integration` explicitly withheld this session (shared broker/ports in use). GitHub checks settled after the body was written: all 12 passed and the repository's pr-ready-check reported PASS at `4c5605a7` before the merge (orchestrator-observed). No real-hardware or wall confirmation performed; the filename-match assumption this fix relies on has not been verified against real FPP MultiSync wire traffic.
- #276: `go test ./internal/coordinator/store/... -run TestOpenPinsMaxOpenConnsToOne -race -count=1` passed at `b8484ea0`. Mutation proof: widening the pool to 2 connections fails the test with a named message; reverted and reconfirmed passing. Full package test passed at the same commit. No integration run. GitHub checks: one required test leg went red on its first run on an unrelated wall-clock budget test in an untouched package (same-commit sibling leg green, base green); one labeled re-run was authorized with the red recorded permanently, after which all 12 checks passed and pr-ready-check reported PASS at `b8484ea0` (orchestrator-observed).

**CORRECTION:** earlier dated entries in this log describing the `audio_sessions` re-key migration as v21 are superseded. The migration is v27 on `main` as of `be44bfa` (pull request #280), renumbered from v21 by pull request #274 before the fold, because `main` had already shipped v21 through v26 as other migrations by the time `dev/multi-audio` reached it. This does not rewrite the earlier entries; it supersedes their v21 statements going forward.

## 2026-08-30 (`dev/multi-audio` takes `main`: schema v21, and the role default meets the optional LTC pair)

**Goal:** bring `main` into the multi-audio branch so the remaining SM-308
seams build against current code, without rebasing a published branch.

**Seven files conflicted; two more merged cleanly and were wrong.** The
conflicts were `api/openapi.yaml`, `cmd/showmeshctl/cmd_audio.go`,
`internal/coordinator/store/migrations.go`, its v20 test file (add/add: both
sides created one), `ui/src/api/generated/schema.d.ts`,
`docs/build/IDENTIFIER-REGISTER.md` and `docs/decisions/README.md`. The two
silent ones mattered more:

- `internal/coordinator/assetsync/manifest.go` merged with no conflict and did
  not compile. `main` added a `DecodeShowCuePayload` caller while this branch
  added a third argument to that function.
- `internal/coordinator/config/audionode.go` merged with no conflict into a
  contradiction. `main` made `ltcRoute` and `ltcChannel` an optional pair so a
  two-output interface can be declared program-only; this branch added the
  ADR-045 `role`, defaulting to `program+ltc`. Nothing tied the two together, so
  a program-only node defaulted into the one role only a single node may hold,
  and `ValidateAudioNodeRoleUniqueness` refused the second one over LTC neither
  of them emits. That is exactly the M4-with-LTC plus Pi-without installation
  ADR-045 exists to allow.

**Resolutions.** The `audio_sessions` re-key is now schema v21, behind `main`'s
v20 `audio.settings` backfill, and its test file is renamed to match. An
`audio.node` with no `ltcRoute` now defaults to role `program`, and an explicit
`program+ltc` with no `ltcRoute` is refused; ADR-045's role default is amended
to record it, and the amendment is **not owner-ruled**. The generated UI types
were regenerated from the merged spec rather than resolved by hand.

**Verification gates:** `make check` passed on the merged tree before the merge
commit. No hardware evidence: no installation has ever had two audio nodes.

**Deferred:** the remaining SM-308 seams (per-cue target-node resolution,
readiness for a second LTC emitter and an unbound target, night-mode target
lists) and the owner's two-node bench.

---

## 2026-08-30 (the schema-version register catches up with `main`: v20 was minted twice)

**Goal:** make the schema-version register match what `main` and
`dev/multi-audio` actually contain, before the multi-audio branch takes `main`.

**Two different migrations shipped as v20.** #185 (`822a286`) added
`migrateV20AudioSettingsBackfillMissingRequiredFields` to `main` on 2026-08-28.
The register had held v20 since #157 for the `audio_sessions` re-key, which had
already merged to `dev/multi-audio` under that number as #161 (`b5149d8`) on
2026-08-26. Both sides were green; nothing checks a reservation against the
migration table, so the collision only becomes visible when the branch merges.

**What this entry changes:** the register's v20 row now records #185's backfill
as shipped, v21 is reserved for the `audio_sessions` re-key, and the current-state
block no longer claims `main` runs to v19 or that v20 is free for the multi-audio
branch. The 2026-08-26 Lane 20 entry below is left as written: it was true when
it was written, and the register, not a dated entry, is the authority.

**Deferred:** the renumber itself, from v20 to v21 on `dev/multi-audio`, lands
with that branch's merge of `main`, along with the six other conflicts that merge
carries.

**Verification gates:** documentation-only. No code, tests, generated output or
`api/openapi.yaml` changed.

---

## 2026-08-28 (Lane 21: FPP Connect folds onto `main`)

**Goal:** land the `dev/fpp-connect` integration branch on `main` after the 28 August hardware test, on top of Lane 16's dispatch fixes, without rewriting the branch's published history.

**Completed:** `main` merged into `dev/fpp-connect` at `9fc037d` and again at `8c94392` for Track I's `ff56233`, `fppconnect status` documented in `showmeshctl --help` at `3163470`, and the branch folded onto `main` as pull request #178. The fold carries the whole FPP Connect upload base: `pkg/multisync`'s v3 ping reply, `internal/coordinator/config/fppconnectsettings.go` and the `fppconnect.configure` push, `internal/agent/fppconnecthttp.go`'s inbound listener, `internal/agent/fppconnectupload.go`'s chunked receiver and show binding, `internal/agent/fppconnectregister.go`'s registration through `POST /api/v1/assets`, and `cmd/showmeshctl/cmd_fppconnect.go`'s `settings` and `status` verbs. `docs/build/IDENTIFIER-REGISTER.md` now records `fppconnect.settings` as shipped.

**Decisions made:** none new. The fold is executed under [ADR-044](../decisions/ADR-044-agent-inbound-http-listener.md) as written. The merge-not-rebase rule is `docs/bench/HARDWARE-TEST-SESSION.md`'s, and it is why no force-push happened on a published branch.

**Questions raised with the owner:** none. The token-scope question this lane inherited was already ruled on 2026-08-28 (nodes keep the admin-scoped `SHOWMESH_AGENT_API_TOKEN` this season) and the narrowing is filed as its own after-Day-0 issue.

**Conflict resolutions worth recording**, all toward `main`'s fixes:

- `internal/coordinator/api/handlers.go` and `stream.go`: `main` had replaced a raw `NodeRenderObservations()` call with `nodeRenderView()` (the SM-281 render-assignment readiness fix) while the branch had added an `FPPConnectStatus` argument to `mapNode`. All four call sites keep `nodeRenderView()` and gain the FPP Connect argument.
- `internal/agent/renderreport.go` and `agent.go`: `runRenderReport` and `publishOneRenderReport` gained `main`'s `store *pipeline.AssignmentStore` (content-identity stamping) and the branch's `fcStatus`/`fcHeld` (listener and held-file evidence) together, with five further call sites in `renderreport_test.go` and `main`'s own `rendercontentreport_test.go` updated for the combined signature.
- `cmd/showmeshctl/main.go`: the two sides' help additions are both kept, and the missing `fppconnect status` entry was added. That subcommand arrived on the branch with #159 and the test enforcing help coverage arrived on `main` with #155, so the gap existed only in the merged tree.
- `ui/src/api/generated/schema.d.ts` was regenerated with `npm run gen:api` rather than hand-resolved. `api/openapi.yaml` and the API golden JSON files auto-merged with both sides' fields intact.
- `internal/coordinator/cueactivate`, `internal/coordinator/assetsync` and `internal/agent/cueactivation*` took no conflicts and are byte-identical to `main`.

**Deferred:** SM-293, the `fppconnect.settings` byte caps decoding through the platform `int` range so the documented default cannot round-trip on a 32-bit build. It is real and unfixed; the coordinator ships as an amd64 container, CI runs 64-bit only, and it is invisible until someone builds for `GOARCH=386` or `arm`.

**Verification gates:** `/build/bin/showmesh-check` passed on `showmesh-dev-01` at `3163470` (fmt-check, vet, lint, test, ui-lint, ui-test, ui-build, ui-gen-check; 0 golangci-lint issues, 1101 UI tests). `make test-integration` passed there at the same commit: `ok github.com/showmeshsystems/showmesh/test/integration 343.127s`, 72 passed, 13 skipped (FPP-dependent, no `fppd` reachable), 0 failed. Two earlier `showmesh-check` runs failed first: the help-coverage gap above, and one occurrence of the `TestLoadDeadlineDoesNotLeakElements` gstengine teardown flake already recorded against SM-252, which passed in isolation and did not recur. `8c94392` adds only the `IDENTIFIER-REGISTER.md` merge and was gated by GitHub checks on pull request #178 rather than by a fourth local run.

**Acceptance, unchanged by this fold:** nothing here has run against a real xLights, a real FPP, a browser, a node's hardware, or the fleet. RES-003 §9 stays at L1 and Track E's seam FC4 bench (Eric's, on his machine) is the only thing that moves it. The seven acceptance criteria in [TRACK-E-FPP-CONNECT.md](TRACK-E-FPP-CONNECT.md) are all unproven.

---

## 2026-08-28 (PTP research, two rulings, Track I opened; no code)

**Goal:** turn the multi-node audio synchronization question into a research record with a defensible architecture, verified against current FPP master rather than release notes, and record the owner rulings it produced.

**Completed:** `docs/research/RES-019-ptp-synchronized-multi-node-audio.md` (four-problem split, clock-provider model, scheduled start, two rate-lock candidates, failure and observability requirements, staged plan, FPP-originated AES67 as program source, upstream MultiSync opportunity, third-party listener note); `docs/decisions/ADR-046-rate-lock-to-a-shared-clock-is-not-chasing.md`; `docs/decisions/ADR-047-fpp-aes67-is-the-primary-program-source.md`; `docs/build/TRACK-I-clock-and-sync.md`; amendments in place to ADR-017, ADR-018, ARCHITECTURE §5, AUDIO-ENGINE §4.2 and §16, and Track C's principles; RES-019 indexed and allocated in the register. Upstream facts were read from `FalconChristmas/fpp` master at `d318b1d` (2026-08-28), linuxptp, GStreamer, PipeWire, and kernel sources, with commits and files cited in RES-019 §18.

**Decisions made:** ADR-046: a bounded ppm-scale rate trim of a whole audio interface against a locked shared PTP clock is permitted; slews, seeks as ordinary correction, and chasing the MultiSync position feed stay forbidden (the owner's 2025 skipping-CD test was the latter). ADR-047: FPP's AES67 stream is the primary program source, local playback the standby and the engine for every ShowMesh-owned source, with an ordering rule that clock provider and scheduled start land before AES67 receive.

**Questions raised with the owner:** whether continuous rate correction could ever be allowed (answered: yes, as ADR-046 bounds it); whether FPP's stream should be the preferred program source (answered: yes, ADR-047, with the source-priority model the owner supplied).

**Deferred:** every ShowMesh measurement (drift curve, output latency, audibility, LTC under trim) to Track I seams I0 and I4 to I5; the FPP "AES67-only output group keeps `secondsElapsed`" capture, which now gates ADR-047's primary source; the go-gst custom-clock question.

**Verification gates:** documentation-only; internal links checked, no em dashes, no executable file touched. `make check` not run.

## 2026-08-27 (the integration gate builds its binaries before its own timeout starts; open as #171, not on `main`)

**Goal:** stop `make test-integration` failing with zero assertion failures on a
loaded machine, so the gate again distinguishes a real hang from a busy host.

**The defect.** `test/integration`'s `TestMain` shelled out to `go build` three
times, for `showmesh-agent` with cgo, `showmesh-coordinator` and `showmeshctl`,
after `go test -timeout=8m` had already started its clock. On a cold cache those
builds cost about three minutes of the eight minute budget, measured on the
GitHub runner. The suite then timed out on a loaded build
host and in GitHub Actions with **zero assertion failures**, which is the
`integration` leg failure recorded against unmodified `main` in the Current state
block above.

**Completed** (one commit, `77264b4`, three files):

- `scripts/test-integration.sh` builds all three binaries into a `mktemp -d`
  before the broker container starts, so a compile error fails fast without
  touching Docker, and exports `SHOWMESH_TEST_AGENT_BIN`,
  `SHOWMESH_TEST_COORDINATOR_BIN` and `SHOWMESH_TEST_SHOWMESHCTL_BIN`. Its
  `cleanup()` trap removes the directory.
- `scripts/test-integration-fpp.sh` does the same for its own
  `./test/integration/...` invocation under its 20m timeout.
- `test/integration/harness_test.go` gains `resolveBinary`. A variable that is
  set and names an executable file is used as given, with no cleanup function,
  because the caller owns the file. A variable that is set but names a missing or
  non-executable path is a hard error. A variable that is unset falls back to the
  existing `buildBinary` unchanged, so a bare
  `go test -tags=integration ./test/integration/...` still works.

**Decisions made:**

- **`-timeout=8m` is deliberately unchanged.** A genuine hang must still fail
  this gate rather than be absorbed by a larger limit. The fix moves the build
  out of the window; it does not widen the window.
- **A supplied path that is wrong is a hard error, never a silent fallback.**
  Falling back to a build would hide the misconfiguration and reintroduce the
  cost inside the timeout; falling back to whatever is on disk would test a stale
  binary.
- **Both scripts pin `CGO_ENABLED` per binary rather than inheriting it**,
  matching the reasoning already in `buildEnvWithCGO`: ADR-042 requires the agent
  to link the real GStreamer/libltc engine, and ADR-012 requires the coordinator
  to build CGo-free. An inherited value would silently produce the wrong agent.

**Deferred:** the work is on a branch and open as pull request #171. It is **not
on `main`**, and the `integration` leg on `main` is still red for the reason
described in Current state.

**Verification gates**, all at `77264b4`:

- `make check` passed. An earlier run of it failed on
  `TestFadeHeldByStopStaysActive` in `internal/agent/audio/gstengine`, a package
  this change does not touch; that package passed in isolation on `main` and
  passed on the re-run, so it is read as a flake rather than a regression.
- `make test-integration` passed: 72 passed, 13 skipped, 0 failed, with `go test`
  reporting 340.5s against the unchanged 8m budget and 356s total wall. It was
  run with `SHOWMESH_TEST_FPP_URL` pointed at an unreachable address to isolate
  it from an unrelated `fppd` container already holding port 8090 on the build
  machine, which is why the 13 FPP-dependent tests skipped.
- `gofmt -l` clean, `go vet -tags=integration ./test/integration/...` clean, and
  `bash -n` plus `shellcheck` clean on both scripts, with only pre-existing
  SC2155 warnings on untouched lines.
- The fallback path was exercised with all three variables unset. The hard-error
  path was exercised with `SHOWMESH_TEST_AGENT_BIN=/nonexistent`, which exits in
  0.4s naming the variable and the reason.
- All twelve GitHub checks on `77264b4` passed, including `integration` and
  `test-integration-fpp`, the two legs this change touches. In the `integration`
  job the prebuild step, module downloads plus the three binaries on a cold
  cache, took 2m29.8s, and every second of it now falls outside the timeout.
  `go test` then reported 310.194s against the unchanged 480s budget, roughly
  170s of headroom where the same suite previously did not finish inside it. The
  job as a whole went from about 11m30s and failing to 8m52s and passing.

**Unverified:** nothing material remains. The earlier acceptance gaps closed on
the CI run described above: it supplied the cold-cache measurement this laptop's
warm cache could not, and it exercised `scripts/test-integration-fpp.sh` end to
end rather than only under `bash -n` and `shellcheck`.

---

## 2026-08-26/2026-08-27 (Lane 16, the Track H defect lane: ten pull requests, `main` from `85ed4bc` to `629754e`)

**Goal:** close the defects the 2026-08-26 Track H end-to-end run filed, and the
identifier reservations the lane needed before nine concurrent branches started.

**Completed.** Merged overnight on 2026-08-26:

- **#150 (`6da29d6`).** The identifier reservation, made before any builder
  started: eight readiness conditions, two render-surface signals and one new
  `surface.pipeline.state` member. It also adds a Playlist readiness condition
  section to [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md), because
  [TRACK-H-H2-SPEC.md](TRACK-H-H2-SPEC.md) section 6 had fixed five values as a
  closed vocabulary and this lane opens it.
- **#158 (`f6923ed`).** A missing asset now refuses only the cue whose own asset
  is genuinely absent, and the refusal names it, instead of refusing every cue on
  the node. This is the defect that blocked the first otherwise-working
  end-to-end run.
- **#156 (`533bbf2`).** A node holding no render assignment fails readiness by
  name, and an unreachable node is distinguished from a genuinely unassigned one.

Merged 2026-08-27, after a pre-merge review over all eight branches:

- **#152 (`bdd9bb1`).** The plugin/coordinator contract now fixes which of FPP's
  two playlist section spellings goes on the wire, with a shared fixture
  (`test/fixtures/fpp/section-mapping.json`) both implementations check against,
  so two correct implementations cannot disagree again.
- **#155 (`fd263fb`).** `showmeshctl --help` lists `cuecatalog deploy` and every
  other subcommand it was hiding, and a coverage guard now fails the build when a
  dispatcher gains a verb that help does not list.
- **#153 (`f9c589b`).** The deploy image build stamps the real
  `VERSION`/`COMMIT`/`BUILD_DATE`. A bare `docker compose up -d --build` with
  those unset now refuses to build rather than producing a coordinator that
  reports `version=dev commit=none build_date=unknown`.
- **#168 (`fa6cec9`).** A confirmed cue-catalog deploy establishes every one of
  the active Show's `show.surface` objects on that node with no sequence
  selected, so the first cue activation has something to swap an FSEQ onto. Before
  this, a render node that rebooted mid-show never rendered again on its own,
  because ADR-043's H0.7 clears assignments at boot and nothing but a manual
  `render.surface.apply` ever created one.
- **#167 (`5e178a9`).** A render held under a superseded show is reported as
  `superseded`, compared on the show and generation tuple rather than on catalog
  revision.
- **#163 (`795c48e`).** The `node-catalog-stale` and `exclusive-claim-conflict`
  readiness conditions, both built by reusing the existing resolvers rather than
  deriving a second computation.
- **#164 (`629754e`).** `definition-superseded` and `evidence-unavailable`.
  Readiness detects an edited FPP playlist directly from the definition store,
  so it no longer needs FPP to have played anything since the edit; and an
  observation that was received but could not establish identity is now its own
  failing condition rather than a warning alongside `ready: true`.

**Decisions made:**

- **The readiness condition list is not restated as a number anywhere.**
  `ReadinessCondition`'s own const list is the authoritative count, and
  `api/openapi.yaml` points at the `failingCondition` enum rather than naming a
  total. #163 and #164 were written concurrently, each opened the vocabulary by
  two, and each independently wrote "eight" into the same API description meaning
  two different eights. Caught in the pre-merge review; the fix is to stop
  counting in prose, not to correct the number.
- **Ordering: binding-specific conditions run before fleet-wide ones.**
  `node-render-unassigned`, `exclusive-claim-conflict` and `node-catalog-stale`
  hold or fail identically for every Playlist of a Show. Readiness stops at the
  first failing condition, so on an undeployed fleet a Playlist whose own binding
  had drifted would never surface that. The ordered list is now
  `definition-missing`, `definition-superseded`, `entry-not-in-definition`,
  `entry-filename-mismatch`, `cue-not-ready`, then the observation check
  (`evidence-unavailable` or `observation-hash-mismatch`), then
  `node-render-unassigned`, `exclusive-claim-conflict` and `node-catalog-stale`.

**Found in the pre-merge review, and worth keeping:**

- **#163 and #164 conflicted in five files** and were clean only in isolation.
  Merging #163 first and rebasing #164 onto it was a real conflict resolution
  across `api/openapi.yaml`, `TRACK-H-H2-SPEC.md`, `readiness.go`,
  `fppreconciliation.go` and `DomainBadges.tsx`, including renumbering the
  ordered conditions for the combined list. Two lanes editing one closed
  vocabulary is the shape that produces this; the identifier register prevented
  the name collision, not the prose collision.
- **Private references reached public files that the hygiene sweep did not
  cover.** "Lane 16" shipped into `api/openapi.yaml`, `readiness.go`,
  `fppreconciliation.go` and `DomainBadges.tsx`; `SM-291` into the `Dockerfile`,
  `Makefile`, `deploy/docker-compose.yml` and `deploy/.env.example`; a test
  fixture show was named for the lane that wrote it. All removed before merge.
  `TestNoLinearIssueReferencesInShippedSource` could not see any of it: it swept
  only `cmd`, `internal`, `pkg`, `test`, `ui/src` and `api/openapi.yaml`, and
  matched only the tracker key. Widened in #169, which immediately found two more
  that had already shipped, in `deploy/node/preflight.sh` and the `Makefile`.

**Deferred:**

- `assets-missing`, the fourth readiness condition Track H specified, was blocked
  on #158's rework of `assetsync.ExpectedAssetsForNode` and could not be built on
  an unmerged tip. Its dependency is now on `main`; the condition is not built.
- `output-policy-unsupported` and `plugin-capability-ungated` are recorded as out
  of scope this season, with reasons, in
  [TRACK-H-cues-and-playlists.md](TRACK-H-cues-and-playlists.md) section H6.

**Verification gates:** every one of the ten pull requests was green on all ten
GitHub checks before merge. #168 also ran `make test-integration` on its own
branch in an isolated broker slot, passing, including the rebuilt
clear/redeploy/re-establish sequence. #164's rebase onto #163 was re-gated
locally before merge: `go build ./...`, `go test` over every non-audio package,
`gofmt`, `tsc --noEmit`, and 1101 UI tests across 89 files, all passing on the
merged tree. **No hardware, deployed-fleet, browser or live-Arena evidence exists
for any of it.** #168's establishment path has never run against a real render
node, and none of the readiness conditions has been seen by a real FPP.

---

## 2026-08-26 (Lane 15: five defects from the Track H run and the audio lane fixed, `main` from `982fa2f` to `d297c05`)

**Goal:** fix the defects filed against `main` immediately after the Track H
end-to-end run and the 2026-08-26 audio lane, none of which needed new design.

**Completed:**

- **#146 (`85ed4bc`).** The FPP instance page's "Current playback" panel refetches
  the reconciliation verdict whenever that instance reports a new playlist entry,
  not only on reconnect, and shows the verdict's own fetch time so an operator can
  tell a stale verdict from a fresh one.
- **#147 (`ae3d431`).** `bench/track-h-chain/run-chain.sh` refuses to run unless
  both `COORD` and `FPP` resolve to loopback, before any write. Its idle wait is
  bounded and fails loudly instead of hanging, and `ADMIN_TOKEN` no longer appears
  in any process's argv. This laptop keeps a preserved `.env` pointing at the live
  fleet, which is why an unguarded bench script mattered.
- **#148 (`91f4c9a`).** `showmeshctl cuecatalog get` shows a node's held
  cue-catalog acknowledgement in both table and JSON output, matching what the API
  already returned.
- **#149 (`cc2f9f8`).** The four `surface.content.*` signals are stamped from a
  real content-read timestamp. They had reported the right values with an evidence
  time from before the content changed, which is the dangerous direction.
- **#151 (`d297c05`).** `defaultMaxBackgroundGainDb` gains a -60 dB floor.

**Verification gates:** each pull request green on GitHub before merge. No
hardware or deployed-fleet evidence; #149's fix addresses a defect that was
observed on running binaries, and the fix itself has not been re-observed there.

---

## 2026-08-26 (Lane 20, multi-node audio: the ADR and the first schema change, on `dev/multi-audio`, not on `main`)

**Goal:** record the multi-audio-node decisions durably and land the first
additive contract and storage changes behind them.

**Only the identifier reservation is on `main`.** #157 (`ccd83b7`) reserves
ADR-045 and schema v20 in [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md). The
two code pull requests merged into the integration branch `dev/multi-audio` and
are **not on `main`**:

- **#160 (`82c16c7`).** ADR-045 carries the five owner decisions (a target node on
  cue audio, LTC and announcement outputs; one LTC emitter per installation; an
  `audio.node` `role` and `zone`; `audio.settings` stays a singleton this season;
  night-mode targets become a list), plus the additive contract change itself.
- **#161 (`b5149d8`).** `audio_sessions` is keyed by `(node_id, id)` in schema
  v20. The cue and blackAndSilence session ids are global constants, so two nodes
  shared one row and `PutAudioSession`'s revision guard silently dropped the
  second node's write.

**Deferred:** the rest of the multi-audio work, and the rebase of
`dev/multi-audio` onto `main`. Readiness conditions for a second LTC emitter and
for a cue whose target node is missing or unbound are specified and not built.

**Verification gates:** both pull requests green on GitHub before merging to
`dev/multi-audio`. Nothing here has run on a real audio node, and no installation
has ever had two audio nodes.

---

## 2026-08-26 (Track E phase 2, FPP Connect: seams FC0, FC1a, FC1b, FC2 and FC3 built and merged to `dev/fpp-connect`; nothing on `main`)

**Goal:** build the FPP Connect upload base that [TRACK-E-FPP-CONNECT.md](TRACK-E-FPP-CONNECT.md) pulled forward on 2026-08-25, so xLights' FPP Connect dialog can discover a ShowMesh render node, upload a sequence to it in chunks, and have the completed file registered as a dispatchable asset through the coordinator's existing asset path.

**Integration branch, not `main`.** All five pull requests merged into `dev/fpp-connect` on 2026-08-26 and its tip is `5e57e9f`. **Nothing from this work reached `main`**, which is unchanged by this entry. The branch lands on `main` only after the 28 August hardware landing, per the schedule in the track document and in [BUILD-PLAN.md](BUILD-PLAN.md).

**Completed:** five seams, one pull request each, in merge order.

- **FC0, pull request #118, merged as `9292931`.** The render node's MultiSync discover-ping reply now advertises the values the FPP Connect dialog needs before it will offer the node as an upload target: `typeId` `0x7f` as its own constant rather than an alias for `0xC0`, version 9.5.0, and a channel range string read fresh from a holder at reply time. The v3 wire layout itself is unchanged; only the advertised field values and the source of the ranges field changed.
- **FC1a, pull request #127, merged as `e445e24`.** The coordinator holds a store-backed `fppconnect.settings` kind and computes each node's 0-based channel range string from its `show.surface` objects, then pushes that range, the active show, the show name list and the two byte caps to the node over the existing MQTT command path as `fppconnect.configure`, on every hello and on every write that changes an input. The render node persists what it was pushed before applying it, so a restart answers from disk. Adds the `GET`/`PUT`/`revisions` endpoints, their OpenAPI schemas, and `showmeshctl fppconnect settings get|set|revisions`.
- **FC1b, pull request #126, merged as `8e79e15`.** The render node's first inbound HTTP listener (ADR-044), serving the four xLights-required discovery routes on port 80 and 404 for everything else, including a known path with the wrong method. Adds `SHOWMESH_FPPCONNECT_LISTEN_ADDR` as a start-time override, `AmbientCapabilities=CAP_NET_BIND_SERVICE` on the node service unit, listener status on the render report, and the "Listener surface" section of the track document as the listener's specification in place of `api/openapi.yaml`.
- **FC2, pull request #136, merged as `31165fc`.** The chunked upload receiver and the show binding: xLights can PATCH a sequence, audio or video file in 16 MiB chunks, and the render node streams the bytes to disk, hashes incrementally, and holds the file, binding it to a ShowMesh show by playlist name or by the active-show fallback. Held bound, held unbound and refused are each recorded as evidence and published on the render report. A partial upload leaves nothing the node treats as complete.
- **FC3, pull request #144, merged as `5e57e9f`.** A held, bound FSEQ is registered through the coordinator's existing `POST /api/v1/assets` with `targetKind=node`, which makes it dispatchable over the existing `asset.fetch` path with no FPP Connect special case. Terminal statuses (`400`, `401`, `403`, `405`, `413`) are never retried; every other non-terminal `4xx`, every `5xx` including `507`, and every transport error retry with capped exponential backoff.

**Decisions made:** one owner ruling, made 2026-08-25 and implemented here. **The MultiSync ping's mode byte stays `remote`, while `player` is served over HTTP.** FPP unicasts sync only to nodes whose ping reports remote, and xLights reads `player` from `GET /api/system/info`'s `Mode` field instead, so the two fields carry different values deliberately. The durable record is [ADR-044](../decisions/ADR-044-agent-inbound-http-listener.md) decision 7, amended 2026-08-25, restated as item 6 of [RES-003](../research/RES-003-xlights-fpp-connect-compatibility.md) section 10.7. Nothing else in these five seams rose to an ADR. One reversible builder default is flagged on its own pull request rather than ruled: `fppconnect.settings.enabled` defaults to `true` (#127).

**Questions raised with the owner:** one, recorded on #144 and unanswered. Registration requires `SHOWMESH_AGENT_API_TOKEN` to carry `asset:write`, and whether a node principal should instead get a scoped write capability rather than that broad token is open.

**Reviews:** every seam had Hermes `showmesh-review` runs and independent Opus review rounds, all recorded on the pull requests. Round counts, as stated in the pull request bodies: FC0 two Opus rounds (six findings applied, delta pass confirmed all six), FC1a three (the blocking one: the push idempotency key repeated when a surface was moved off a node, so the vacated node kept advertising the old range), FC1b three (the two contract ones: `http.ServeMux` redirecting an uncleaned path with an HTML body, and 405 instead of 404 on a non-GET), FC2 five (among them: held files were reported nowhere an operator could see, refused uploads left no evidence, chunks were buffered whole, and a server-wide write timeout killed slow chunks after they had already been applied), and FC3 eight, with four Hermes runs alongside them. Hermes was clean at `7dfb797` and `572d1a6` (FC0), `cd847ef` and `15240de` (FC1a), `59d899e` (FC1b) and `89936f4` (FC2).

**Deferred, and the follow-ups this work leaves behind.**

- **A 32-bit coordinator build cannot write the byte caps the settings kind documents.** The decoder for `maxFileBytes` and `maxAssetDirBytes` reads them into Go's `int`, which is 32 bits on a 32-bit build, while the documented default per-file cap is 2 GiB, one byte past what such a build can hold. Read from the code on this branch, not measured against a 32-bit build.
- **There is no operator-visible evidence when a node's channel range is dropped.** When the coordinator cannot format a node's range (no surfaces, a refused range, or a string longer than the ping's 120-byte field) it pushes an empty string and logs a warning, and a pushed string the node cannot fit is clamped to empty with a warning in the node's log; nothing else records either case, and xLights treats an empty range as render everything. The same gap covers the listener's bind status and the held-file list: they travel on the render report, and no coordinator collector signal, API field or Operator UI surface reads them yet.

**Acceptance gaps, stated as the pull requests state them.**

- **Nothing ran against a real xLights or a real FPP.** Every behaviour above is implemented from RES-003's source-read protocol and ADR-044's decisions, not observed against a live client.
- **No multi-hundred-megabyte upload was exercised.** Tests use small in-memory payloads, plus one real `http.Server` drip test sized for timeout behaviour rather than volume.
- **No node has bound port 80 with `CAP_NET_BIND_SERVICE` on real hardware**, and no node has run any of this on real hardware.
- **Held-file and listener evidence exists only in the render report payload.** It has been exercised in unit tests against that payload, never watched by an operator.

**Verification gates, per pull request, as each body records them.** All are `showmesh-check`, the wrapper on the `showmesh-dev-01` build VM for `make check` (`fmt-check vet lint test ui-lint ui-test ui-build ui-gen-check`), plus GitHub checks.

- #118: `showmesh-check` passed against `6f77fc3`; GitHub checks passed at `6f77fc3` (10 checks).
- #127: `showmesh-check` passed against `833d4d8`; the comment-only final round was gated more narrowly with `gofmt -l internal/agent`, `go vet ./internal/agent/` and `go test -count=1 ./internal/agent/` against `bfd4242`; GitHub checks passed at `bfd4242` (10 checks).
- #126: `showmesh-check` passed against `eedd60d`; GitHub checks passed at `eedd60d` (10 checks).
- #136: `showmesh-check` passed against `0173f9c`, with `gstengine` run alone (ok 182.3 s) and every other package in the batch; GitHub checks passed at `0173f9c` (10 checks).
- #144: `showmesh-check` passed against `4c22174`, plus `go test -race ./internal/agent/... -run 'FPPConnect'` and `go test -race ./internal/coordinator/api/...` at the same commit; GitHub checks passed at `4c22174` (10 checks, after a re-run during the GitHub Actions incident of 2026-08-26).

**Not run and not claimed:** `make test-integration` was not run for any of the five, and each body says why: no FPP or broker behaviour changed (FC0), no FPP integration target exercises the seam (FC1a, FC1b, FC2), and no coordinator-plus-agent integration target was run on the VM's own Docker (FC3). Nothing ran on real hardware, in a browser, on a deployment, or against a real xLights or FPP.

**What is next:** rebase `dev/fpp-connect` onto `main` after the 28 August landing, open the pull request into `main`, then run FC4, the owner's bench against his real xLights, which is the acceptance gate for everything above and the only thing that raises RES-003 section 9's conclusions above L1.

---

## 2026-08-26 (SM-317: a two-output audio interface could not be declared as an `audio.node` at all)

**Goal:** make a program-only audio node declarable. Found while trying to
run the Lane 19 Raspberry Pi audio node, and it is neither arm64-specific
nor Pi-specific.

**The defect.** `audio.node` made `ltcChannel` and `ltcRoute` required,
and `ValidateAudioNodePlacement` then refused any `ltcRoute` absent from
the node's advertised discrete LTC-capable route list, which per ADR-018
needs a third channel beyond the program pair. A two-output interface
satisfies neither: its LTC-capable list is correctly empty, and the
fields could not be omitted. **No `audio.node` could be placed on such a
node on any platform.** Four refusals were observed against the running
coordinator, each a different point in the space: omitting `ltcChannel`
(`show-config-field-required`), sending `"ltcChannel": 0`
(`show-config-field-invalid`), `programChannels [1,2]` with `ltcChannel 3`
(`invalid-parameter`, no LTC-capable route), and mono program with LTC
discrete on channel 2 (the same). The agent agreed with the coordinator
rather than with its own engine: `internal/agent/audionodeops.go` also
rejected a non-positive `ltcChannel`, so there was no MQTT-direct path
around it either.

This contradicted already-recorded intent rather than raising a new
design question. SM-307's own description names program on channels 1
and 2 with no LTC as the expected configuration for this node, SM-316 is
explicitly "the Pi node without LTC", and ADR-042 section 5 already
treats an LTC failure as costing timecode and never the audience's
audio. `gstengine.Config.Validate` has always accepted `LTCChannel == 0`
and wires every unclaimed channel to silence, so the engine was the only
layer that had this right.

**The shape.** `ltcRoute` and `ltcChannel` become optional **together**.
Both absent declares a program-only node that emits no LTC. One without
the other is refused rather than half-honoured, in both the coordinator's
decode and the agent's, because a payload naming an LTC route with no
channel has two plausible readings and neither should be guessed. When
both are present every existing rule is unchanged: same-route, positive
1-based index, no overlap with `programChannels`, and the advertised
LTC-capable route check.

**ADR-018's clock-domain rule is untouched.** It governs the clock domain
when a node emits LTC; nothing in it requires every node to emit LTC.
`clockDomain` and `clockDomainProvenance` stay required on a program-only
node, where they name the clock the program route runs on.

Note where the capability condition had to live. The ruling was phrased
as "optional when a node advertises no discrete LTC-capable route", but
`DecodeAudioNodePayload` has no store access by design (its own doc
comment records that split, matching `showsurface.go`), so it cannot see
what a node advertised. Structural optionality therefore lives in the
decode and the capability-conditioned refusal stays in
`ValidateAudioNodePlacement`, which is where it already was. The
observable behaviour is the intended one: a node that advertises an
LTC-capable route still cannot name a bad one, and a node that advertises
none can now be declared program-only.

**Changed:** `api/openapi.yaml`'s `ConfigAudioNode` required set and
description, `internal/coordinator/config/audionode.go` (decode and
placement), `internal/coordinator/api/v1/audio.go`,
`internal/coordinator/audioconfigpush/push.go` (a program-only push omits
both LTC keys rather than sending an empty route and a zero channel, so
the agent sees the shape the operator declared), and
`internal/agent/audionodeops.go`.

The Operator UI came along because the contract change made the two
fields optional in the generated client and
`ui/src/views/AudioNodeDetail.tsx` assigned them to required strings, so
`typecheck` failed. It is the minimum to keep that screen honest:
clearing both LTC fields saves a program-only node with both keys
omitted, one without the other is refused client-side with the same
reason the coordinator gives, and a stored program-only payload loads
into blank fields. No new affordance was added and the screen was not
redesigned.

**Tests.** Program-only decode, program-only encode/decode round trip
through the store shape, half-declared LTC refused in both directions,
placement accepting a program-only node whose LTC-capable list is empty,
placement still refusing an unevidenced program route on a program-only
node, and placement still refusing an unevidenced LTC route when LTC is
declared. Agent-side equivalents including `audioNodeChannelCount`
returning 2 rather than asking the device for a third channel. The
placement guard was mutation-checked: removing it fails
`TestValidateAudioNodePlacementAcceptsProgramOnlyOnTwoOutputDevice` with
the original defect's own error text. Two Operator UI tests cover the
screen: a program-only save asserting both LTC keys are absent from the
PUT body rather than sent empty, and a half-declared pair refused before
any request is dispatched.

**Review found two blocking defects in the first cut, both fixed here.**

- **A program-only node broke cue-catalog resolution for the WHOLE show,
  not just its LTC cue.** `assetsync/cuecatalog.go`'s
  `scopeShowCueOutputsForNode` cleared `Outputs.LTC` only when the node
  had no `audio.node` at all. A program-only node HAS one, so
  `Outputs.LTC` survived scoping while `ShowCueClaimContext.LTCRoute` was
  empty, and `DeriveShowCueClaims` then refused with "outputs.ltc is
  declared but ShowCueClaimContext.LTCNode/LTCRoute is empty", which
  `ResolveCueCatalog` propagates as `return Catalog{}, err`. Every cue on
  that node failed, which is exactly the opaque failure the `Catalog`
  type's own doc comment forbids, and activation and deployment for all
  of them depend on it. The scoping function's comment stated the
  assumption in as many words: a node with no `audio.node` "leaves those
  context fields empty by construction". Making the LTC pair optional
  destroyed that by-construction guarantee, so the predicate is now
  explicit: `nodeHasLTC := nodeHasAudioNode && audioNode.LTCRoute != ""`,
  used for LTC scoping, LTC output projection and the LTC claim context,
  while `nodeHasAudioNode` still governs Audio and Announcement.
  `resolveCueOutputs` had the same wrong predicate and is fixed too; it
  was an independent second defect, not merely masked by the first, and
  reverting only that line makes the new tests fail with an `LTCOutput`
  shipped to a node that emits no LTC.
- **`showmeshctl` could not declare a program-only node.** `audio node
  set` hard-required `--ltc-route` and `--ltc-channel`, and
  `configAudioNode` carried no `omitempty`, so even a relaxed flag check
  would have sent `"ltcRoute":""`, which the new decode correctly refuses
  as field-empty. Operator capabilities are API-first and must stay
  usable through `showmeshctl` at practical parity with the UI, and a
  headless operator had no path at all to the exact device class this
  change exists to support. Both flags are now optional together with the
  same both-or-neither refusal the server applies, failing fast rather
  than spending a round trip. `printAudioNodeDetail` printed a blank "LTC
  route:" and "LTC channel: 0"; it now says "LTC: none (program-only
  node)" outright, removing from the CLI the same misleading channel-zero
  render that was removed from the UI.

`api/openapi.yaml` also gained `dependentRequired` ({ltcRoute:
[ltcChannel], ltcChannel: [ltcRoute]}) so a generated client refuses the
half-pair the server refuses, rather than accepting it and learning at
runtime. The document is 3.1.0, so the keyword is available.

**Gates.** `make check` run in the foreground, **exit 0, clean tree**,
against the final pushed commit; the commit identifier is recorded in the
pull request. `make test-integration` was not run: another lane was
exercising the same broker and container resources, and this change is
covered at the decode, placement, catalog-resolution, push, CLI and UI
layers rather than across the wire.

**Not verified.** No stored pre-change `audio.node` revision was migrated
or re-decoded; every existing revision carries both LTC fields and
decodes unchanged, but that was reasoned from the decode path rather than
exercised against a populated store. The Operator UI and CLI changes have
component and command-level test evidence only, with no browser or
terminal click-through. The end-to-end path (declare a program-only node,
prepare and play a session on the Raspberry Pi through the agent's own
session engine) was exercised against a branch build of this change and
is recorded on SM-181, not here.

Two related limitations are deliberately NOT addressed here and are filed
separately: the Operator UI's route picker still intersects program-
capable and LTC-capable routes, and nothing flags an LTC-capable node
accidentally declared program-only.

---

## 2026-08-26 (Installing a prebuilt node agent no longer needs a compiler; first arm64 install, on a Raspberry Pi 3B+)

**Goal:** install the native node agent on a Raspberry Pi from a prebuilt
tarball, which is the first time the agent has been installed on anything
other than x86_64 Debian 13, and fix what that path got wrong.

**Two defects, both found on the Pi and both fixed here.**

- **`install.sh` demanded a build toolchain to install an already-built
  binary.** It called `"$SCRIPT_DIR/preflight.sh"` with no arguments, so
  the build-time branch ran: a prebuilt-tarball install refused to
  proceed without `gcc`, `pkg-config`, `libgstreamer1.0-dev`,
  `libgstreamer-plugins-base1.0-dev` and `libltc-dev`, none of which the
  agent needs in order to run. Observed on the Pi as three `MISSING`
  lines for the `-dev` packages. `install.sh` only ever installs a binary
  it is handed, so it now calls `preflight.sh --runtime-only`. The
  build-time checks are unchanged and still reachable: `./preflight.sh`
  with no arguments runs them for anyone building on the host.
- **`preflight.sh --runtime-only` reported `libltc.so.11` missing when it
  was present.** The runtime branch resolved `ldconfig` through
  `command -v`, but on Debian 13 `ldconfig` exists only at
  `/usr/sbin/ldconfig` and an unprivileged user's PATH is
  `/usr/local/bin:/usr/bin:/bin:/usr/games`. Root's PATH does include
  `/usr/sbin`, so `install.sh` never hit it; anyone running preflight by
  hand as a normal user was told to install a package that was already
  installed. It now falls back to `/usr/sbin/ldconfig` and
  `/sbin/ldconfig`.

The Debian 13 floor is untouched in both scripts. No `raspbian` case was
added: this Pi OS Lite 64-bit image reports `ID=debian` and
`VERSION_ID="13"`, so the existing check passes as-is and the
`ID=raspbian` problem SM-307 anticipated does not occur on it.

**Hardware this was observed on.** A Raspberry Pi 3 Model B Plus Rev 1.3,
Raspberry Pi OS Lite 64-bit on the Debian 13 trixie base
(`DEBIAN_VERSION_FULL=13.5`), kernel `6.18.34+rpt-rpi-v8`, aarch64,
905 MB RAM, wired Ethernet. Runtime packages installed from
`deploy/node/README.md` section 3 only, with no compiler and no `-dev`
packages beyond what the image already carried. `libltc11` 1.3.2-1+b2
and GStreamer 1.26.2 are both available for arm64 on trixie, which
SM-307 listed as expected but unverified.

**Evidence, all post-dating the change.** `preflight.sh --runtime-only`
passes on the Pi as an unprivileged user, all checks OK. `sudo
./install.sh ./showmesh-agent-native` from an unpacked tarball completes
with exit 0, asking for no compiler, and correctly declines to start the
service until `SHOWMESH_NODE_ID` is set. After configuration the service
came up `active (running)` under systemd, which is **the first time this
unit has been started by systemd anywhere** (`bench/node-install` proves
the file and permission behaviour in a container, where systemd is not
PID 1 and activation is skipped by design). The agent advertised
platform `linux-arm64` and appeared in the coordinator's node list as
online, having discovered both of the Pi's output routes by itself.

**One thing found and not fixed.** `install.sh` printed `user showmesh
already exists`. That was not idempotency. On a host whose interactive
login account is already named `showmesh`, the installer adopts that
account as the service account instead of creating the system user it
intends, and the agent then runs as that account with its groups and
home directory. It worked in this case because the account was already
in the `audio` group, which is luck rather than design. Left as-is and
reported rather than changed.

**Gates.** `make check` in the foreground. No integration target was run:
this change touches two shell scripts and a README and no Go code, no
generated output and no API contract.

**Not verified.** Nothing here was exercised against a deployed fleet.
The installer's upgrade-in-place path was not re-run on the Pi; only the
fresh install was. Playing audio and measuring it is SM-181 and is
recorded separately.

## 2026-08-26 (`package-node-agent` names the tarball for the platform it actually built; first arm64 cgo build of the agent)

**Goal:** package the native node agent for a Raspberry Pi, which is the
first arm64 build of the cgo agent anywhere in this project, and stop the
target from mislabelling the result.

**The defect.** `package-node-agent` hardcoded `linux_amd64` in the
tarball name and in the SHA256SUMS entry regardless of the host it ran
on. Running it on an arm64 host produced an arm64 binary inside a file
called `showmesh-node-agent_<VERSION>_linux_amd64.tar.gz`, with a
checksums file that agreed. The target now derives `NODE_AGENT_PLATFORM`
from `go env GOOS` and `go env GOARCH`. That is the correct source for
this one target: `build-agent-native` is `CGO_ENABLED=1` and links host C
libraries (go-gst, libltc), so unlike the CGO-free FPP plugin it cannot
cross-compile and can only ever target the platform it is built on.

Two further packaging corrections came out of review. `NODE_AGENT_PLATFORM`
is a parse-time `:=`, so it runs on every `make` invocation including
`make help` on a host with no Go; it is now one guarded `go env GOOS
GOARCH` call like every other parse-time shell in this Makefile, and
`package-node-agent` refuses outright rather than producing a
`showmesh-node-agent_<VERSION>__.tar.gz` when the platform cannot be
determined. And now that the tarball name varies by platform, the
SHA256SUMS file is written with a glob covering every tarball at that
version, following `release-fpp-plugin`'s own precedent: packaging two
platforms into one dist directory previously left a sums file naming
only the last one, where before this change the collision was on the
tarball itself and the pair stayed self-consistent. Verified by
packaging twice into one directory: the sums file lists both tarballs
and `sha256sum -c` reports OK for each.

The deterministic tar and gzip discipline is untouched
(`--sort=name --owner=0 --group=0 --numeric-owner --mtime='@0'`,
`gzip -n -9`), and so is the `sha256sum -c` self-verification. Both were
exercised by the arm64 run below: the tarball's entries came out with
mtime `Jan 1 1970` and owner 0/0, and the self-check reported OK. The
artifact contract comment at the head of the target now reads
`showmesh-node-agent_<VERSION>_<GOOS>_<GOARCH>.tar.gz`.

**`deploy/node/README.md` section 2 corrected while here.** It offered
`apt-get install golang-go` as the primary way to get Go. Debian 13's
`golang-go` is older than the `go 1.25.0` line in `go.mod`, so that
instruction does not work today; installing Go by hand is the only path
that does, and the README now says so rather than listing it as an
alternative. The README also states that the tarball is named for its
build platform and that packaging for a Pi means running the target on
an arm64 host or in an arm64 container.

**The build, and it is a container build.** An arm64 `debian:13`
container on an arm64 host, resolved digest
`sha256:f324c7ff54321e8d9c588493a20244965938ce0aa50bbd1022d38010e9ffc4b1`,
`docker image inspect` reporting `Architecture: arm64` (native, not
emulated), `uname -m` = `aarch64`. Build packages from
`deploy/node/README.md` section 2. Toolchain inside the container:
gcc 14.2.0, GStreamer 1.26.2, GLib 2.84.4 (over the 2.80 floor),
libltc 1.3.2, Go 1.25.0 linux/arm64.

`make package-node-agent` with `CGO_ENABLED=1` completed in **113 s**
wall clock including module downloads, with no cgo warnings and no link
errors. **go-gst and libltc compile and link on arm64 on the first
attempt**, which was genuinely unknown before this: CI's arm64 leg is a
`CGO_ENABLED=0` cross-build and has never exercised the cgo backend on
that architecture. The binary is 15,662,032 bytes unstripped; the tarball
is 7,575,764 bytes and is named `..._linux_arm64.tar.gz`.

**The container-built binary loads and runs on the one Pi OS image
tested.** This was the open question and on that image the answer is
yes. On a Raspberry Pi 3 Model B Plus Rev 1.3 running Pi OS Lite 64-bit
on the Debian 13 trixie base (`DEBIAN_VERSION_FULL=13.5`, kernel
`6.18.34+rpt-rpi-v8`),
`sha256sum -c` verified the tarball on the Pi, `ldd` on the unpacked
binary resolved every dependency with no `not found` line, and the binary
ran and printed its version. Debian 13 in a container and Pi OS Trixie do
share a compatible glibc, GStreamer 1.26 and libltc 11 ABI, which SM-307
predicted but nothing had confirmed. State the limit plainly: the
Raspberry Pi archive ships `+rpt`-patched GStreamer (1.26.2-1+rpt3) while
the container had plain Debian 1.26.2, and the two proved soname
compatible **as observed by `ldd` and one successful start on one image,
one image revision and one Pi model**. That is an ABI observation, not a
general guarantee about Pi OS or about future `+rpt` revisions.

**Gates.** `make check` in the foreground. No integration target was run:
this change touches the packaging target's file naming and a README, and
no Go code, no generated output and no API contract.

**Not verified.** The linux/amd64 leg of this target was not re-run, so
the change is proven to produce the right name on linux/arm64 and on
darwin/arm64 and is unexercised on linux/amd64 since the edit. Byte-for-byte reproducibility across two runs was
not re-measured; only the deterministic flags and the self-check were
observed to work. Nothing was published as a release.

---

## 2026-08-26 (Track C audio node: four defects from the 2026-08-25 node run fixed, operator gain moves to decibels, `main` from `747ba9d` to `7276c9c`)

**Goal:** clear the audio-node defects the 2026-08-25 real-M4 session left open, and settle the operator-facing gain unit before any further audio screen is built on top of the wrong one.

**Completed:** five pull requests squash-merged between 06:09Z and 07:56Z, in merge-time order.

- **#130 (`747ba9d`), the rebind-while-playing recovery, proved rather than changed.** A session playing when a second `audio.node` revision rebinds the engine is invalidated to `Failed`/`FaultRouteChanged`. This adds the regression test pinning what an operator actually does next: the ordinary `audio.session.start` retry, with no explicit `Prepare`, recovers the session to `Playing` and never reports success while it has not. **No production code changed** in this pull request; the recovery path already worked on the then-current `main`, and the value here is that the path is now constrained by a test rather than believed.
- **#131 (`4d83cc3`), `node.audio.engine.state` and `.reason` stamped with the live report tick.** The agent re-checks `engine.Available()` fresh on every audio report tick, so those two signals are live evidence, but the coordinator's `nodeaudio` collector stamped them with `DiscoveredAt`, the agent's pinned startup-probe time. An online node publishing fresh engine evidence every tick therefore aged past the 45 second validity window and read permanently stale, indistinguishable from a node that had stopped reporting. This is the same class of defect as the render-side one recorded below and fixed separately: a continuously refreshed measurement judged against a one-shot lifecycle timestamp.
- **#133 (`510dedc`), a deferred audio restore re-queued instead of failed on a build refusal.** A binding delivered before discovery has published probe evidence for its route makes the engine correctly refuse to build. `restoreOne`'s retry path treated that refusal as a genuine failure and persisted the session `Failed`, consuming its one deferred restore, so a later binding that did have probe evidence could never resume it. A build refusal during a retry now re-queues the session, matching what an existing Start/Pause retry failure already did.
- **#135 (`c9933e6`), LTC observation no longer claims stopped while it is still on the wire.** `StartLTC` and `StopLTC` swap the LTC channel's encoder without flushing the appsrc, so up to about 0.29 s of the outgoing run's real audio stays on the wire after either call returns, measured via appsink. The observation used to overwrite the reported state with the incoming run's placeholder or a stopped claim immediately, so a Pause could report `LTCStopped` with no known timecode while real LTC was still audible. A transition guard now holds the outgoing evidence for that window. **The tail itself is not removed**, only stopped from being misreported; removing it needs a drain that does not break pipeline teardown, which is filed separately as SM-288 and is not attempted here.
- **#134 (`7276c9c`), operators enter audio gain in decibels on every surface.** Every operator-facing gain field took a linear amplitude multiplier, so an operator typed `-6` in a Cue and `0.5` in audio settings for the same level. All four now take decibels: `params.gainDb`, `params.targetGainDb`, `defaultMaxBackgroundGainDb` and `duckTargetGainDb`. 0 dB is unity, -60 dB is silence, and +12 dB is a typo guard. The conversion lives in one place, `pkg/audio`. This mints **schema v19**; see [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md). A stored `show.action` carrying a pre-change linear gain is refused rather than reinterpreted, which is filed as SM-301 and is not fixed here. The change also left `defaultMaxBackgroundGainDb` with a +12 dB ceiling and no floor while its sibling `duckTargetGainDb` had `minimum: -60`, so an operator reaching for the same number would have made every background bed inaudible with no warning; that gap was found in the 2026-08-26 review and closed the same evening at `d297c05` (PR #151).

These four close the node defects the 2026-08-25 real-M4 session filed: SM-239 (#130), SM-233 (#131), SM-238 (#133) and SM-231 (#135). SM-236 (background music resuming from position after an interrupting announcement) is still open with no pull request.

**Evidence level, and it is the same for all five: unit, fake-engine, and loopback or appsink only.** No real node, no real audio device, no browser, no deployed-fleet and no by-ear verification was performed for any of these five changes. #135's 0.29 s measurement is an appsink measurement on a loopback pipeline, not a listening check. #133 is SM-227's "it survives a reboot" step at the fake-engine level only; the real-node reboot-and-rebind re-check by ear is outstanding. The audio engine has not run on the real M4 since the 2026-08-25 session, so none of these fixes has been exercised against the hardware that produced the defects.

**Gates.** `make check` passed on each branch, run in the foreground under the machine-wide gate lock: `8942357` (#130), `d85ab54` (#131), `add6b7e` (#133), `4f1380a` (#135) and `adb3b1b` (#134). `make test-integration` was not run for any of them; none changes the coordinator-to-agent wire contract. #134 additionally passed `make pr-ready-check` with all ten GitHub checks green and merge state CLEAN.

**Reproduce-first and mutation evidence was obtained for the three behavioral fixes.** #131's reproduction failed against unmodified code with `engine.state StateAt(now) = stale, want current`, and reverting its one functional hunk back to `discoveredAt` fails both new tests. #133's reproduction failed with "persisted state after an engine that refuses to build = Failed, want the session left pending for a later binding", and each of its two kept hunks was reverted in turn to fail its own named test. #135 mutation-tested five hunks individually, each failing a named test, including the two that quantify the defect: removing `beginTransition`'s call in `StopLTC` produces 30 false stops in 292, and narrowing the guard duration back produces 8 in 295. #130 is test-only, so it has no hunk to mutate.

---

## 2026-08-26 (Track H's H7: the chain assembled and run end to end for the first time; bench merged at `f404ebd`, two of the six filed defects fixed on `main`)

**Goal:** run Track H's H1 through H5 seams together against running binaries for the first time, on a containerized FPP and a render node agent, and find out whether the multi-sequence case the track exists to fix actually works.

**Completed.**

*Outcome.* The chain was assembled and run end to end, and the multi-sequence swap works: FPP advanced a two-entry playlist, the coordinator resolved and dispatched one Cue per entry, and the node's own persisted assignment followed. The run found eight defects. The two that blocked the whole chain are in the plugin's observation path and are fixed and merged upstream, as plugin pull request #16 at plugin repository `main` `e9b511a`, with a fresh candidate being cut from it; six more are filed against this repository, and two of those six are now fixed on `main`: the coordinator shutdown panic at `4d4fb2d` (PR #138) and the missing render content identity at `e2d6274` (PR #137). The other four are unfixed. A seventh defect, SM-292, was filed later the same morning against `e2d6274`'s own fix and is now fixed at `cc2f9f8` (PR #149) by Lane 15. The fuller case-by-case record is [TRACK-H-CHAIN](../bench/TRACK-H-CHAIN.md) and the repeatable bench is `bench/track-h-chain/`, both merged at `f404ebd` (PR #140).

*What ran.* Coordinator rebuilt from `main` at `510dedc` and recreated as the deploy container at 2026-08-26T07:20:31Z; node agent `dev-node-01` rebuilt from the same commit and run natively on the development laptop; the existing Mosquitto container unchanged. FPP was a container built from `showmesh-bench/fpp:10.0`, reporting FPP version 10.0, installed through the real installer (`scripts/fpp_install.sh` at `1b7f87e`, `SM_REQUIRE_NATIVE=1`) with plugin candidate 0.1.0 at plugin source `3fcf4c34e210`. **The plugin that produced every observation below was not that candidate**: it was a locally rebuilt shared object from the branch that fixes the section-name defect, not an installed release candidate. Two things weaken the record and are worth stating: the coordinator container reports `version=dev commit=none`, because the deploy image build passes no version ldflags, so a running coordinator cannot say which commit it is; and a rebuild of candidate 0.1.0 at plugin source `3fcf4c34e210` did not reproduce the digests committed in `artifacts.lock.json` (the three go-helper tarballs differed in size and SHA-256, while the `git archive` native bundle reproduced its locked digest exactly), so the bench installed against a scratch lock carrying the digests of the tarballs actually served. That result contradicts the byte-for-byte rebuild recorded against the plugin release itself, so it is an open discrepancy rather than a settled fact about the build; it is tracked as Linear SM-280 and should not be cited as though either side were established.

*The blocking defect.* The plugin sent FPP's runtime section string, which FPP 10.0 sets to `LeadIn`, `MainPlaylist`, `LeadOut` or `New`, while the entry key is anchored to the playlist definition's member names, `leadIn`, `mainPlaylist` and `leadOut`. Two different SHA-256 inputs give two different entry keys, so every observation was accepted and then resolved to `unknown-entry` permanently, for every entry of every playlist. The shared fixtures both repositories run could not have caught it: they supply a section string and check the derivation, so both sides agree on a value neither side is required to produce. A second defect in the same few lines read the entry filenames out of `playlist[section]`, but the callback object is FPP's `Playlist::GetInfo()`, which carries no section arrays under any spelling, so `sequenceFilename` had been absent from every observation ever sent; the data is in `currentEntry`.

*What was proven, from the component that produced the evidence in each case.*

- **The multi-sequence swap.** The coordinator's read route recorded `"section": "mainPlaylist", "position": 0, "sequenceFilename": "Lane14-One.fseq"` at 07:51:15Z and `"position": 1, "sequenceFilename": "Lane14-Two.fseq"` at 07:51:35Z. The node's persisted assignment moved to `Lane14-One.fseq sha256:53637d46...` at `appliedAt=2026-08-26T02:51:15.290846-05:00` and to `Lane14-Two.fseq sha256:2a2c1aa7...` at `02:51:35.42392-05:00`, each about thirty milliseconds after the dispatch that caused it. This is the case a node was previously observed to fail by pinning one FSEQ for a whole session.
- **The same swap, re-read through the coordinator alone.** After PR #137 merged, the coordinator and the node were rebuilt from `main` at `e2d6274` and a three-entry run was sampled from `GET /api/v1/observations?resourceKind=surface`: `fseq_filename=Lane14-One.fseq` with hash `sha256:53637d46...` at 08:37:29Z, `Lane14-Two.fseq` with `sha256:2a2c1aa7...` and `cue_id=lane14-cue-two` at 08:38:04Z, and `Lane14-One.fseq` with `cue_id=lane14-cue-three` at 08:38:18Z. The reported hash is the hash of the file the node opened, and the first reading's `cue_id` is honestly not collected because that assignment came from a direct render apply rather than a cue activation. The proof no longer needs anything read off the node's disk.
- **The mismatch refusal names both filenames.** `outcome: apply-failed`, reason `surface "lane14-matrix": MultiSync reports filename "Lane14-Two.fseq" but activated Cue "lane14-cue-two" (revision 2) resolves to "Lane14-One.fseq"; refusing to switch content on a filename disagreement (ADR-043 decision 6)`. The assignment did not move.
- **Duplicate filenames resolve to different entries.** A third entry reusing the first entry's filename resolved as `resolved | ... |entry= e1 |cue= lane14-cue-one |pos= 0` and `resolved | ... |entry= e3 |cue= lane14-cue-three |pos= 2`. No filename guessing.
- **The cross-show refusal.** With a different show active, every entry resolved `cross-show`, naming both shows. Nothing was dispatched and node content did not change.
- **Broker loss and recovery.** With the broker stopped mid-playlist the node kept rendering and kept following MultiSync position locally; the coordinator's dispatch was recorded as failed rather than confirmed, and the node did not switch content on the filename change it could see. On recovery the coordinator dispatched the entry actually playing and did not replay the one it missed. For those twenty seconds the output showed the previous sequence while FPP played the next one, which is the designed direction and will still read to an operator as wrong.
- **The stale-catalog, sequence-regression and missing-asset refusals.** A Cue revised without redeploying the catalog produced `"outcome":"stale-catalog"` from the node's own evidence for all three Cues, and content did not change. An observation carrying a lower sequence than the last accepted one was refused with 409 naming both sequences, leaving the stored observation untouched. A missing asset was refused with `asset-missing`.

*What was found and filed.*

- The coordinator panics on shutdown with `sync: negative WaitGroup counter`: `backgroundWG.Add(10)` against eleven unconditional goroutines, the uncounted one being Track H's own cue activation loop. **Fixed on `main` at `4d4fb2d` (PR #138).**
- The node could not report which FSEQ it is rendering. The render surface report carried no filename, no content hash, no cue id and no catalog revision, so no coordinator read route could answer what a node was rendering, and the node-side evidence above had to be read off the node's own disk. **Fixed on `main` at `e2d6274` (PR #137)**, which adds the four `surface.content.*` signals; a follow-up remains open, because those signals carry the pipeline's last state-transition time rather than the time the content was applied, so on one reading the timestamp predated the swap it described by one minute and forty-one seconds.
- The node refuses every cue until an operator applies a render surface by hand. Authoring the show, cues, playlist and assets and deploying the catalog is not enough; a Track B `render.surface.apply` is required per surface first, so a node restarted mid-show never renders again on its own.
- Asset readiness gates on the node's whole asset manifest rather than the activated Cue's own assets, so one unrelated missing sequence refuses every Cue on that node, and the refusal reason names nothing: not the sequence, not the asset.
- Playlist readiness cannot see an edited FPP playlist while FPP is idle. It compares the bound hash against the latest stored observation, and the last callback of every run is legitimately an unavailable observation because FPP empties the playlist name when it goes idle, so from the end of one run until the next it reports `ready: true` with a warning. That window is the whole afternoon.
- A show switch leaves the previous show's content reported as healthy. The new generation and catalog take effect correctly and the node keeps rendering the old content as the transition policy asks, but it reports `pipeline.state: running` with no qualification: there is no superseded state and no authorization tuple on the render report, so stale content is indistinguishable from current content.

*What is still open.* Everything about real hardware: real FPP, a real render node, real NDI output, real audio hardware, a real Resolume instance and a wall. On this bench the render surface used the `hdmi` transport, which has no output sink in this build and therefore ran the diagnostic fallback sink, so frames were counted and nothing displayed them. The `ndi` transport was tried first and could not be used: `ndisink` resolves on this laptop's GStreamer with no NDI runtime behind it, so the pipeline failed to preroll five times and entered its failed lockout, reporting the error verbatim, which is the documented safe direction working.

**Decisions made.** No new ADR. The plugin is the side that changed, because the shared fixtures already use the definition member name and that is the frozen spelling.

**Questions raised with the owner.** None.

**Deferred.** Unknown-cue is not separately reachable on this bench, because any route to an unknown Cue also changes the catalog revision and the node refuses with `stale-catalog` first; it needs a hand-built activation. Resource conflict cannot be run at all: the resource claim model the track specifies is not built. Announcements, auxiliary audio concurrency and LTC were out of scope for this run.

---

## 2026-08-26 (Verification pass over the Operator UI fold: six defects fixed, the remaining five pull requests reviewed before merge, audit paging made correct)

**Goal:** verify what the Operator UI fold actually shipped, rather than what its pull requests claimed, and clean up what the session that produced it left behind.

**Completed.**

*Repository state it was left in.* Twenty-four agent worktrees, six of them locked; ninety-seven local branches; thirty remote branches, twenty of whose pull requests were already merged; and this lane's worktree checked out on a scratch branch. Every worktree was clean, so nothing was lost. All removed. Nine local branches and ten remote branches remain, none of them stale.

*Six defects found on `main` and fixed.* Listed in the fold entry below. Merged as #120, #119, #124, #123, #121, #122, taking `main` from `53d3db0` to `cf0c349`.

*The five pull requests still open from the fold were reviewed before merging, and three of them carried defects.* This is the finding that matters most from this session: all five were green, and a test run could not have caught any of what follows.

- **#113 was closed rather than merged.** Its audit walk advanced `since` by counting the entries it received, but `since` is a row id: `internal/coordinator/store/audit.go` is `WHERE id > ? ORDER BY id ASC LIMIT ?` and `audit_log.id` is `INTEGER PRIMARY KEY AUTOINCREMENT`. `pruneAudit` deletes by age and row count and ids are never reused, so after any prune the count-derived cursor lags the true id permanently and the walk re-reads the same page. With 1,200 pruned and 1,800 retained an operator would see the same 500 entries three times as separate rows. It duplicates rather than skips, which is why it tested clean: it was verified against a 131-entry log that had never pruned, where an id happens to equal its offset. Its 20-request cap had a second problem, 10,000 entries against a 200,000 retention, so any longer log always capped inside the oldest window and never reached recent activity, which was the point of the change.
- **#114 needed two fixes.** The show-mode badge it made clickable did not scroll anywhere: `ScrollToTop` skipped hash navigation believing the browser handles the anchor, but under `BrowserRouter` no `ScrollRestoration` is mounted and `pushState` neither scrolls nor fires `hashchange`. And keeping `role="status"` on the new link overrode its implicit `link` role, removing it from screen-reader link navigation at the moment it became the primary route to the mode control.
- **#117 could not be merged as it stood.** Its copy of `ShowPlaylistDetail.tsx` still held the raw NUL byte that `3044d85` had just fixed, so git classified the branch side as binary and could not three-way merge that file; resolving toward the branch would have silently reverted two fixes. It also polluted the control's accessible name with its explanation paragraph, and issued one `GET /config/show` per mounted instance, twelve on a night session with ten background-audio items.
- **#115 and #116 were merged before this review and then reviewed anyway.** Both had left defects: two em dashes back in rendered text after the sweep, a bare placeholder where a clip had never reported a signal, and two safety-relevant instructions moved below the Save button they govern, the FPP MQTT blank-password rule and the asset-store loopback warning. Fixed in #128.

*The audit paging fix was taken as a contract change* (#129, `d4aee09`), which is what it needed. `AuditEntry` gains a required `id`; `GET /audit` gains `order` (`asc` default, so no existing caller changes) and `before`, the exclusive upper bound mirroring `since` over the same id; `AuditResponse` gains `order` and `oldestRetainedId`. Contradictory parameters are a `400` rather than silently ignored. Coordinator read path, regenerated client, and `showmeshctl audit` parity per ADR-039, whose "this CLI cannot compute the next page's cursor" limitation block is deleted. The schema's own claim that the audit service "exposes no oldest-retained cursor for this endpoint to report one honestly" was itself wrong: the store already had `OldestAuditID` and nobody had wired it to the wire.

*The nav defect was only half fixed by CSS, and a browser said so.* Measured at 1440x809 on a preview built from `main` merged with #114: `.app-nav` needed `scrollHeight` 1247px in a `clientHeight` of 809px, so 10 of 25 links sat below the fold. The overflow rule made them reachable, but macOS auto-hides the scrollbar so it still read as truncated. The cause was density: the nav had grown to 25 top-level links in five groups, 13 under Configure alone, because every screen added after the #93 regroup was appended without revisiting whether the result still fit. Collapsible groups, merged in #114 at `349093a`, bring it to 809px with nothing clipped and all 25 routes still present. Verified in a browser, including that the group holding the current route opens even when stored state says closed, and that fully expanded the column still scrolls rather than clips.

**Decisions made.** No new ADR. Two standing owner decisions were answered by #129 and are recorded on the issues themselves: SM-62 (what happens to `since`) and SM-270. SM-62 had offered three options, all of which had costs; the answer was a fourth, since `since` was only unreconstructible because the entry carried no id, so exposing the id left its meaning untouched and kept both halves additive.

**Questions raised with the owner.** Whether SM-252 jumps the queue, recorded there with options and a recommendation, not acted on.

**Deferred.** Track H's H7 is not started. Browser acceptance for the fold is SM-273. The em dashes in code comments and JSDoc are deliberately untouched and are the owner's own sweep.

**Verification gates actually run.**

- `make check` on `origin/main` at `53d3db0` in a detached scratch worktree: exit 0.
- `make check` on the merged result at `cf0c349`: exit 0, 48 Go packages ok, golangci-lint 0 issues, 1032 UI tests across 86 files, `ui-gen-check` clean with no generated-client drift.
- `make check` on the audit contract branch before #129: exit 0, with the regenerated `schema.d.ts` committed.
- Every merged pull request carried all ten GitHub checks green on its own merged commit.
- `make test-integration` was not run. No change in this session touches the broker, MQTT or dispatch; #129 is an HTTP handler and a SQLite read path.

**Acceptance not obtained.**

- Browser evidence exists for the nav work only, and for the ADR-011 loudness fix by proof rather than by sight: the stylesheet was reverted to the broken state, the guard test was confirmed to fail, then the fix was restored and it was confirmed to pass. Every other screen in the fold remains unexercised in a browser. SM-273.
- No hardware, deployed-fleet, live-Arena or live-show evidence for anything in this session.
- #129's backward walk has not run against a coordinator whose audit log has actually been pruned in production. The pruned case is covered by store and API tests that force a prune.

**Flaky tests seen.** `internal/agent/audio/gstengine` failed on six separate branches across 2026-08-25 and 2026-08-26, none of which touched `internal/`, on both Go 1.25.0 and 1.26.6, in two shapes: a 30-second `Load` timeout and a 0.31-second `Load` failure with `Internal data stream error`. #125's identical content passed all ten checks when re-run with no source change, so it is not a property of any diff. Recorded on SM-252 with the evidence table. **A caveat was added there afterwards and matters:** laptop gates were not reliably serialized during this window despite a lock convention being in place, and two concurrent `make check` runs were confirmed. Since that package touches the host's real audio device, cross-lane contention is an alternative explanation for the local failures that needs no in-process contamination. The GitHub CI failures survive that caveat, because hosted runners are one job per machine; the local ones do not.


## 2026-08-25/2026-08-26 (Operator UI fold: twenty-two pull requests, Track H's H6 shipped, `main` from `643f492` to `53d3db0`)

**Goal:** fold the Operator UI pull requests, #91 through #112 (#109 excluded, a separate FPP Connect record merged in the same window), into `main`, and verify what actually shipped against Track H's H6 (Operator UI and readiness) rather than against the builders' own claims.

**Completed:** twenty-two pull requests squash-merged between 2026-08-25 18:40Z and 2026-08-26 01:30Z, in merge-time order: #91 `03a1cc5` (compact evidence), #92 `03db85a` (type scale and second column), #93 `4efc96c` (nav regroup), #94 `00f278e` (render transport probe), #95 `d846f15` (night background audio), #99 `bff51fb` (event and FPP list tables), #98 `87a2c63` (cue catalog panel and deploy), #96 `af06ddc` (node signal tables), #100 `89ca8ae` (reset observation sequence), #101 `fe3eb99` (FPP detail readability), #97 `2400f0d` (node audio transport controls), #102 `966cb16` (playlist readiness screen), #103 `21c65d1` (em dash removal), #104 `01b081d` (remaining audio session controls), #105 `03256b9` (cue authoring), #106 `a1ceb56` (playlist authoring), #107 `5c89297` (split status from authoring), #108 `3ed4ef5` (three admin gaps), #110 `d24a1c6` (audio session Apply control), #112 `3c6b06f` (FPP playlist definitions), #111 `53d3db0` (audio settings and per-node audio routing). `main` moved from `643f492` to `53d3db0`. PR #109 (`c7fd5e8`, FPP Connect decisions) also merged in this window; it is a separate track's docs-only record and is not part of this fold.

The diff `643f492..53d3db0` restricted to `ui/` is 101 files, +9970/-746. No Go, no `api/openapi.yaml`, no CLI, no workflow file, and no deployment config changed.

This closes Track H's **H6 (Operator UI and readiness)**: cue authoring and a status/authoring split, playlist authoring and a stored-FPP-playlist-definitions screen, a playlist readiness screen, audio session controls with an Apply control, per-node audio routing, FPP event and playlist detail tables, node signal tables, a render transport probe control, and a readability and navigation pass (type scale, a second column, nav regrouping, FPP detail readability, an em-dash removal pass later partially reversed, see Defects below).

**Decisions made:** none that rises to an ADR.

**Questions raised with the owner:** none raised by this fold. Six defects found during verification are recorded below as open findings, not as owner questions; none of them is an owner-only decision.

**Deferred:** Track H's H7 (integrated and failure verification) is not started. The six defects below are fixed and merged, so what remains deferred from this fold is its browser and hardware acceptance, recorded above.

**Verification gates actually run:**

- Each of the twenty-two pull requests carried all ten GitHub required checks green on its own merged commit (test 1.25.0, test 1.26.6, integration, integration-fppmqtt, integration-broker, lint, ui, vuln, docker, fpp-plugin-release).
- `make check` run this session on `origin/main` at `53d3db0`, in a detached scratch worktree: exit 0. go vet clean, golangci-lint 0 issues, all Go packages ok, 917 UI tests passed across 84 files, typecheck and Vite build clean, `ui-gen-check` confirmed the generated client matches `api/openapi.yaml`. Residual non-blocking noise: 7 eslint warnings (0 errors), one Rollup 624 kB chunk-size advisory.
- `make test-integration` was **not** run for this fold; no coordinator change was made in it.

**Acceptance not obtained, recorded as unverified rather than assumed:**

- Browser click-through was required per screen by the session brief and was obtained for exactly one pull request, #91 (node detail evidence panel), against the local compose stack at `f102ae6`. Every other pull request in the fold is recorded as "not exercised in a browser": the local stack has no audio node, no audio session, no configured cues, and no `audio.settings` revision, so the cue, playlist, audio session and audio routing screens have no reachable path on it.
- No hardware, deployed-fleet, live-Arena, or live-show evidence was obtained for any screen in this fold. Bench verification is tracked as SM-253, SM-254, SM-255 and SM-269.

**Tracking:** the parity audit behind this fold is SM-242 (144 API operations classified, 41 gaps found: 20 show-night, 12 authoring, 10 admin). Readability is SM-241. Gap issues SM-243 through SM-249 are Done. Follow-ups filed: SM-250, SM-251, SM-252, SM-256, SM-257, SM-258, SM-259, SM-268, SM-270, SM-271.

**Defects found during this verification pass, and fixed.** All six were present on `main` at `53d3db0`. All six are fixed and merged, taking `main` to `cf0c349`: #120 (1), #119 (2), #124 (3), #123 (4 and the NUL byte below), #121 (5), #122 (6). `make check` is green on `cf0c349` (exit 0, 1032 UI tests across 86 files, golangci-lint 0 issues, no generated-client drift). None of the six has browser evidence.

1. The readability pass inverted ADR-011 loudness in `ui/src/styles/status.css`: `.evidence__age` and `.evidence__reason`, now reachable only on non-current states, were demoted from `--font-size-sm` to `--font-size-xs`, while the new current-only `.evidence__age--inline` kept `sm`. Non-current freshness and reason text is therefore smaller than healthy-signal text.
2. `AudioCommandOutcome` in `AudioSessionPanel.tsx` drops the required `attributionDegraded` field that six sibling outcome renderers surface.
3. `PlaylistReadiness.tsx` and `CueCatalogPanel.tsx` fetch once on mount, never refetch, and never render the required `serverTime` their responses carry.
4. Five em dashes were reintroduced into on-screen table cells by PRs #105, #106, #111 and #112, after PR #103 removed them.
5. `ShowCueDetail.tsx` coerces blank millisecond fields to 0 rather than refusing them.
6. `FPPResetObservationSequenceControl.tsx` imports `api/generated/schema` directly, the first non-test file under `ui/src` to bypass the API barrel.

Also found and fixed: `ui/src/views/ShowPlaylistDetail.tsx` carried a literal NUL byte used as a composite key separator, which made git classify the file as binary so it produced no reviewable diff. #123 writes the separator as a source escape, leaving the runtime value and the collision check unchanged.

**Flaky tests seen:** none reported for this fold's gate runs.


## 2026-08-25 (The diagnostic idle output renders from a node with nothing else running; branch `claude/sm-34-owner-ruling-diagnostic-idle-output-must-render`, not merged)

**Goal:** honour the owner's ruling that the diagnostic idle output must appear regardless of the state of FPP, the MultiSync timeline, the coordinator or the asset manifest.

**Reproduced first, from the cold state the ruling names.** A node with nothing but the agent: no coordinator, no broker, no FPP master, no asset manifest, no FSEQ, no persisted assignment, no held cue catalog. Observed: zero pipeline processes started, zero surfaces in the render report, zero bytes written to any pipeline stdin. The cause is that the only route to `diagnostic` was `params.idleOutput` on a coordinator-delivered `render.surface.apply`, and `pipeline.NewFrameWriter` additionally requires an open FSEQ whose channel range it probes at construction, so with no assignment there is no writer and no frame.

**Completed.** Two routes to the diagnostic pattern, chosen by whether the named surface already has a writer.

- `pipeline.NewDiagnosticFrameWriter` (`internal/agent/pipeline/frame.go`) builds a writer whose timeline is `unknownTimeline` (permanently `multisync.StateUnknown`, already an idle state) and whose source is `emptyFrameSource`. Both are sentinel values, not nil: the frame loop dereferences both every tick and keeps its never-nil invariant, so a writer that depends on neither says so with a value rather than with an absence.
- `renderOperations.StartDiagnosticSurface` (`internal/agent/renderdiagnostic.go`) stands that writer up on its own pipeline from nothing: no assignment, no sequence, no held catalog, nothing persisted.
- `renderOperations.idleOutputFor` (`internal/agent/renderops.go`) overrides the assigned idle output with `diagnostic` for the one locally configured surface id, applied where every frame writer is built. This is the case the first version got wrong by refusing: a node holding a persisted assignment for that surface resumes it at boot with FPP dead, the timeline reads `unknown`, `unknown` is an idle state, and the assigned idle output defaults to `black`, so a refusal leaves a black wall and a log line.
- `internal/agent/config`: `SHOWMESH_RENDER_DIAGNOSTIC_SURFACE` plus `_WIDTH`, `_HEIGHT`, `_FRAME_RATE` and `_NDI_SOURCE_NAME`, documented in `deploy/node/agent.env.example` and in the env inventory. Geometry set without a surface id is refused at load rather than ignored.

**Decisions made:** [TRACK-B-BUILD-CONTRACT.md](TRACK-B-BUILD-CONTRACT.md) ruling 3 gains a node-local amendment: `diagnostic` is also configurable node-locally, and the node-local setting takes precedence over the assigned `render.settings.idleOutput` for that surface. It does not rise to an ADR and does not reopen ADR-039: that record requires operator configuration to be store-backed because the coordinator has a store; the node agent has none, and `internal/agent/config/envinventory_test.go` already records its environment surface as the total documented surface of a store-less process rather than a list of promotion candidates. The assigned idle output stays store-backed and coordinator-resolved. What is added is a second, local authority, which exists because the first cannot be relied on to arrive.

**Questions raised with the owner:** none. The ruling was already settled; this session implemented it.

**Deferred:** nothing about the feature. `api/openapi.yaml` and `showmeshctl` are unchanged, since this is node deployment configuration rather than an operator API capability.

**Verification gates:** `make check` and `go test -race -count=1 ./internal/agent/...`, both foreground. `make test-integration` not run: the coordinator/agent wire contract is unchanged, and an integration test exercising the real agent subprocess is written but deliberately not run in this worktree. Every kept hunk was mutation-tested. **Not run and not claimed:** no real display, projector, node or NDI runtime was involved, so that the pattern is visible on an actual output remains unverified.

**Flaky test seen:** `gstengine` `TestCloseTearsDownThreeConcurrentPlayingBranches` once locally under a loaded `make check`, passing alone in 0.4 s and on both later full runs; and on CI, `TestInterruptSuspendsAndResumesRealSession` hung to the 10 m timeout on Go 1.26.6 under `-race` while passing locally in 3.6 s. Neither is reachable from this diff: the audio packages use exactly one symbol from `internal/agent/pipeline`, `ResolveGstLaunch`, which this session did not touch.

---

## 2026-08-25 (Eight Lane 7 and Lane 7.5 pull requests folded into `main`, from `44b16fa` to `6eafb4e`)

**Goal:** fold the overnight Lane 7 and Lane 7.5 branches, pull requests #82 through #89, into `main` one at a time, gating each on its merged tree rather than on the base it was written against, then clear the merged worktrees and branches.

**Completed:** eight pull requests squash-merged in this order: 84 (`3e7cc4c`, the diagnostic idle pattern renders from a node with nothing else running), 85 (`e527f5d`), 86 (`1bb30b0`), 82 (`cf0b575`), 83 (`dde5fd5`), 87 (`15d95ae`), 89 (`96e2338`), 88 (`6eafb4e`). `main` moved from `44b16fa` to `6eafb4e`, then to `9f28832` with dependabot #79 (`docker/login-action` 3 to 4, CI workflow only). What each audio change does is listed in the Current state block above. The order was chosen by file overlap: #84 touches only the render path; #85 and #86 are `gstengine`-only; #82 and #83 share `interrupt.go` and `manager.go`; #83 and #87 share `audioreport.go`, the `nodeaudio` collector, `payload.go` and the identifier register; #89 and #88 share `audioengine.go` and `audionodeops.go`. Every branch merged cleanly against `main` and against each of its overlapping siblings (`git merge-tree` before the fold, then the real merge in each gate), so no conflict was resolved by hand this time. #83 registers `audio_session.stale`; #87 registers five `node.audio.engine.*` glitch signals as proposed and unconfirmed, flagged for the owner in [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md). No schema version was minted; v19 onward stays free.

**Fixes made during the fold:** none. No branch was changed between its overnight review head and its merge.

**Reviews:** every pull request had one overnight Hermes review pass, recorded as a comment on the pull request. Seven returned no findings. #86's single finding (a predicted six-frame reported-timecode lag) was refuted by running the test it named: six runs, lead 0 or -1 frame against a ±2 frame tolerance. #88's review raised, not as a finding, that a stored `audio.settings` revision written before `duckTargetGain` became required no longer decodes, so a coordinator holding one pushes no audio configuration after upgrade. Checked during the fold: the failure is not unlogged, since every caller goes through `audioconfigpush.BestEffort`, which logs the decode error at Warn; the operator surface still shows nothing. No change was made to #88; SM-240 owns the follow-up. The dev coordinator holds no stored revision; the fleet coordinator was not queried.

**Decisions made:** none that rises to an ADR. The owner accepted the required-field pattern for `duckTargetGain` as-is for now.

**Questions raised with the owner:** the five `node.audio.engine.*` signal names from #87 need owner confirmation in the identifier register.

**Deferred:** the plugin repositories' open pull requests (`showmesh-fpp-plugin` #13 and #14, `fpp-showmesh` #2 and #3) were not part of this fold and are unreviewed and unmerged. Dependabot #80 (`modernc.org/sqlite` 1.56.0 to 1.57.0) is open with CI failures on its post-fold rebase and is not merged; #26 (UI dev dependencies) stays open with its UI check failing. The node defects found on 2026-08-25 (SM-238, SM-239, SM-233, SM-231, SM-236) had no pull request at the time of this fold. Four of the five were fixed and merged later the same day; see the dated Track C entry below. SM-236 is still open with no pull request.

**Flaky tests seen:** none in the eight gate runs.

**Verification gates:** `make check` on the merged tree for each of the eight pull requests, run serially, one gate at a time; `make test-integration` on the merged tree for #88. Not run on `main` itself after the fold: CI on `6eafb4e` was in progress when this entry was written. **Not run and not claimed:** nothing ran on real hardware, in a browser, on a deployment, or against Resolume Arena during this fold. The eight agent worktrees and their eight remote branches were inspected (all clean, nothing unpushed) and removed after the fold.

## 2026-08-25 (Twenty-four overnight pull requests folded into `main`, from `e2d6c47` to `3d7d822`)

**Goal:** fold the overnight branches, pull requests #55 through #78, into `main` one at a time, gating each on a merged tree rather than on the base it was written against, and resolve the conflicts and defects that only appear once branches meet.

**Completed:** twenty-four pull requests squash-merged in this order: 67, 55, 56, 57, 63, 65, 62, 60, 68, 59, 66, 70, 61, 78, 69, 72, 74, 75, 58, 77, 64, 71, 73, 76. `main` moved from `e2d6c47` to `3d7d822`. Each pull request was first merged onto the then-current `main` in a temporary worktree and `make check` was run on that merged tree; #71, #73 and #76 also ran `make test-integration` there. What landed, by area, is listed in the Current state block above with its commit for each: Track H seams H3 (`4c107de`), H4 (`ed9f418`) and H5 (`3d7d822`); seven Track C audio defect fixes plus the positioned-channel-layout fix; ADR-033's show mode (`dfd24a8`); three deployment-path fixes; seven FPP contract, FPP 10 and collector changes; and two render observation fixes.

**Fixes made during the fold, before the pull request was merged.** #71: `dispatchedAt` honesty, a `context.WithoutCancel` cutover in `cuecatalogdeploy.go` and `renderdispatch.go`, `ErrResponseFailedBeforePublish` wrapped at `broker/response.go`'s publish path, and replay carrying `Revision`. #59: the upgrade path enforces `SHOWMESH_NODE_ID` and `Restart=on-failure`. #65: bench container names are no longer hardcoded. #66: a torn read in `handleGetShowModeConfigRevisions`, and that branch's own BUILD-LOG "Known remaining" entry corrected. #64: `schema.d.ts` confirmed regenerated, with no change. #78: the probe uses `pad.QueryAcceptCaps`.

**Conflicts resolved by hand, with the semantic ones stated.** Schema v16 was minted by both #64 and #71, so #71's cue-catalog acknowledgement table became v17 and #73's `entry_occurrence_sequence` column became v18; [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md) is updated and v19 onward is free. #69 over #61 (`audioengine.go`): `staticGstEngineConfig` validates before the close and `buildGstEngineConfig` runs one discovery after it, order validate, rebind, close, probe, build. #72 over #69 (`switchengine.go`): the never-bound error now wraps `ErrNoEngineBinding` so restore deferral still matches it, and `Manager.RebindEngine` skips the deferred-restore retry when `next` is nil. #77 over #75 (`gstengine`): `unblockFlow` is `doTeardown`'s first act and a `teardownClaimed` flag keeps `blockFlow`'s refusal meaningful; reverting the unblock reproduced the deadlock as a 180 s hang in `gst_element_set_state`, then it was restored. #70 over #62 (`frame.go`): `SetFrameCounts` keeps `framesObservedAt` and `SetDrawState` takes the `DrawState` struct.

**Reviews:** every pull request from #58 to #77 had Hermes review rounds overnight; the rounds are in each pull request's comments. #78, #73 and #76 were reviewed during the fold. #78's single finding, that `CanIntersect` would accept a partly overlapping fixed channel mask, did not reproduce: a test written to the finding's own 0x0f-versus-0x33 example passes on unmodified code, because GStreamer 1.28 compares fixed bitmask values by equality, and the path was guarded with `pad.QueryAcceptCaps` regardless. #73's single finding, stale `schemaV17` cross-references left by the renumbering, was fixed. #76 was clean. #63's headline review finding was checked against FPP upstream `upgrade/132/upgrade.sh` and refuted: [RES-002](../research/RES-002-fpp-multisync-compatibility.md) matches upstream.

**Decisions made:** none that rises to an ADR. The schema renumbering is recorded in [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md); the four semantic conflict resolutions are recorded above and in the code they touch.

**Questions raised with the owner:** none.

**Deferred:** Track H seams H6 (Operator UI and readiness) and H7 (integrated and failure verification) are not started. Real-device acceptance for the audio node is untouched by this fold.

**Flaky tests seen, all of which passed alone or on a re-run, and all recorded on the flaky-test issue:** the UI `store.test.ts` timing tests five times; the UI `NightSessionDetail` tests three times; broker `TestRegistryAwaitResponseResolvesPublishAndSubscribeToOneBroker` once on CI Go 1.25; gstengine `TestTimedOutSeekLeavesSegmentStartStale` once; gstengine `TestRepeatStartWhilePlayingReanchorsToNamedPosition` once under `-race`.

**Verification gates:** `make check` on the merged tree for each of the twenty-four pull requests, and `make test-integration` on the merged tree for #71, #73 and #76. On `main` itself: `make test-integration` after the group ending at `410bf22`, after the audio group ending at `3d2883b`, and on the final `main` at `3d7d822`, where `make check` also passed. **Not run and not claimed:** nothing ran on real hardware, in a browser, on a deployment, or against Resolume Arena during this fold.

## 2026-08-24 (Pausing or stopping an audio session now genuinely stops its flow; three adversarial review rounds; not merged)

**Goal:** fix `internal/agent/audio/gstengine.Pause`/`Stop` only freezing a branch's reported position while decode kept running underneath (a paused branch could reach EOS on its own and report `completed`; an announcement interrupt did not actually silence the bed it paused), and re-derive the fade completion bound's wall-clock term that depended on that bug.

**Completed, round 1:** `internal/agent/audio/gstengine/branch.go` and `methods.go`: `Pause` and `Stop` now block the branch's `queue` sink pad with a genuine GStreamer blocking pad probe (`blockFlow`/`unblockFlow`) instead of calling `SetState(PAUSED)` on elements that are siblings inside a pipeline that stays PLAYING; `Start` clears any block a prior `Stop` left behind, closing a latent silent-restart path; `teardown` releases a block before `SetState(NULL)` (reverting this hangs the whole test binary: a real deadlock, not a test failure); `blockFlow` refuses to install once teardown has claimed the branch, closing a race that could otherwise wedge teardown the same way. The fade completion bound (`fadeArrived`) drops its shared-pipeline wall-clock elapsed term, which only ever compensated for the same defect.

**Completed, round 2 (Resume's offset-only re-anchor discarded audio):** `Resume` issues a flushing seek back to the branch's own frozen position (not an offset-only re-anchor, which discarded the entire held duration once GstAudioAggregator's own output clock had moved past it: reproduced, a 3s hold on a 10s file compressed ~9.52s of remaining audio into ~6.81s of wall clock, corroborated independently at ~6.84s). `checkFadeCompletionLocked` (`internal/agent/audio/mix.go`) requires a loaded engine handle to observe a fade's completion, and `Manager.Stop`, `Manager.Clear`, and `Session.checkStopCompletionLocked` (`internal/agent/audio/manager.go`, `session.go`) all release that handle without resolving a still-pending fade; before this session, that never mattered because a "paused" or "stopped" fade kept running to completion in real time regardless. All three now call `resolveFadePendingStrandedLocked` before releasing the handle. `FakeEngine` (`internal/agent/audio/fakeengine.go`) is updated to match: `Pause` and `Stop` now freeze an in-progress fade's ramp (`freezeFade`), and `Resume` lets it continue from where it was held (`resumeFade`).

**Completed, round 3 (Resume's own seek broke the fade anchor; two more stranding paths; two uncovered/divergent hunks):** Resume's flushing seek resets `segmentStart`, which the fade completion bound had been measuring from (`fadeStartLocal`, segment-relative), so every Resume drove that measurement back toward zero while the actual gain ramp (correctly anchored by GstController to the buffer's own PTS, which stays continuous across a same-position seek) kept advancing normally: the ramp finished correctly but `FadeActive` could stay reported true for seconds after it had (confirmed: cleared 5.85s after a Resume for a fade with ~1.3s actually left, at one point never clearing at all before a session completed with `Gain=0`). Fixed at the root by anchoring both the GstController ramp and the completion bound on the branch's own raw stream position (`fadeStartPos`/`queryPosition`) instead of segment-relative local running time; `startFade`, `Fade`, `fadeArrived`, and `observe` in `branch.go`/`methods.go` all updated. New test `TestFadeAnchorSurvivesResumeSeek` uses a several-second `fadeStartPos` (4s), not the ~100ms the round-2 tests used, which was hiding exactly this bug; the round-2 pause/fade test's own pre-fade wait is raised from 100ms to 2s for the same reason.

`Manager.Stop`'s `!handleLoaded` early-return branch was still skipping `resolveFadePendingStrandedLocked` (confirmed reachable and unrecoverable: `invalidateActiveSessions`, an engine rebind after a route change, clears `handleLoaded` directly without resolving a pending fade, and a subsequent operator Stop hit exactly this branch and still did not clear it); now calls it too. `FakeEngine.Fade`'s "start already frozen if not Playing" guard had no dedicated test (an unconditional assignment left the suite green); added `TestFakeEngineFadeDispatchedWhilePausedStartsFrozen`, which kills that mutation. `FakeEngine.Stop` froze a fade's ramp but `FakeEngine.Start` never thawed one Stop had frozen, a fresh instance of the same fake/real behavioral split this session set out to close; `Start` now calls `resumeFade` too, covered by `TestFakeEngineStartResumesFadeFrozenByStop`.

**Decisions made:** the fade anchor is raw stream position (`queryPosition`), not segment-relative local running time, chosen over re-anchoring `fadeStartLocal` by hand inside `seekTo` on every seek: stream position is the same clock GstController itself evaluates buffers against, so it needs no compensating adjustment when a seek resets `segmentStart`, where a hand-synced second clock would need one on every future seek path and has already drifted twice in this cluster. The fade completion bound's durable rationale is recorded on `fadeArrived`'s and the `fadeStartPos` field's doc comments in `branch.go`; this entry is the fuller record.

**Deferred, and this stands as a named, measured limitation, not a silently accepted one:** `resyncMixerPads` reads `pipelineRunningTime()` synchronously, before the state change that resumes flow, so it measures "now" before decode has actually restarted and this branch's own queue has refilled; that gap is real and is discarded, not merely delayed. Measured (this session, `TestResumeSeekLossAcrossManyResumes`): a no-pause control run reached EOS in 8.022s; six pause/resume cycles on an identical file, wall time to EOS minus the exact 1.8s held, reached EOS in 6.703s active; loss = 1.319s over 6 cycles = ~220ms per resume, corroborating the reviewer's independent measurement of ~209ms per resume on a different file/cycle count. A fix attempt (computing and applying the mixer-pad offset from inside a probe on each pad's first post-resync buffer, rather than synchronously beforehand) was reverted: it regressed `TestStartAfterLoadGapPlaysFromNamedPosition` and `TestSeekAfterGapReanchors` outright (the branch's own build-time first-buffer probe on the same pad appears to consume the block/unblock cycle before a second, later-registered probe reliably gets to run) and did not improve the discard case either. Not fixed; `resyncMixerPads`' doc comment in `branch.go` records the attempt and the reason it was reverted. The two `released` checks in `blockFlow` (`branch.go`) are each independently sufficient to pass `TestBlockFlowNoopsOnceReleased`; only the post-`AddProbe` recheck actually closes the concurrent-teardown race (confirmed unreproducible by the reviewer in 40 staggered attempts under `-race`), and it has no dedicated test of its own, accepted as-is rather than chasing a race test.

**Verification gates:** `go build ./...` exit 0; `gofmt -l` clean; `go test -race -count=1 ./internal/agent/audio/...` exit 0 (macOS, real GStreamer 1.28.6 via Homebrew) and again via the `showmesh-gstrun:dev` container (`go test -race -count=1 ./internal/agent/audio/gstengine/...`); `make check` exit 0. Every kept hunk across all three rounds mutation-tested individually (reverted, confirmed a specific test fails, restored), with the one named exception above (the second `blockFlow` `released` recheck). Not run: `make test-integration` (no agent/coordinator wire contract change). No real audio hardware, device, or browser verification.

## 2026-08-23 (ADR-033's show mode: implemented, gated against a running coordinator, branch `claude/sm-112-show-mode`, not yet merged)

**Goal:** implement ADR-033, Accepted since 2026-08-14 and implemented by nothing. Before this branch, a grep for `showmode|show\.mode|ShowMode` across Go, TypeScript and YAML returned only three forward-looking comments deferring the work.

**Completed:** one installation-wide operating mode, `program` or `show`, held as the `show.mode` configuration singleton with the revision and audit semantics every other kind has, on all three ADR-039 surfaces.

- The kind and its validation: `internal/coordinator/config/showmode.go`. Closed enum, `default` singleton, full-replacement PUT, unknown top-level keys refused.
- The API: `internal/coordinator/api/showmode.go`, `internal/coordinator/api/v1/showmode.go`, routes in `internal/coordinator/api/api.go`, contract in `api/openapi.yaml` (three paths, `ConfigShowModePayload`, `ShowModeConfigResponse`, `show.mode` added to `ConfigRevisionsResponse.kind`), conformance in `internal/coordinator/api/openapi_showmode_test.go`.
- The CLI: `cmd/showmeshctl/cmd_showmode.go`, reachable as `showmeshctl show mode [get|set|revisions]`.
- The Operator UI: `ui/src/components/ShowModeIndicator.tsx` in `Layout.tsx`'s `app-header`, so it renders on every route and is deliberately not gated on `blockContent`, plus `ui/src/components/ShowModePanel.tsx` on the Configuration page for the write.
- The one behaviour that reads it: the Resolume WebSocket footprint switch, which had existed since Track D seam D-2 with nothing driving it. `internal/coordinator/showmode.go` resolves the active revision on a five second cadence and drives `resolumeManager.SetWebSocketEnabled`, which reaches the current bundle and seeds any bundle built later.
- Node delivery: `pkg/mqttproto/showmode.go` (one retained topic, `showmesh/events/show_mode`) and `internal/agent/showmode.go` (an atomic-backed holder read fresh at the point of decision).

**Decisions made:** ADR-033 deliberately left five gaps; all five were settled by the orchestrator and owner before this build began, and this branch transcribes rather than chooses.

1. The kind identifier is `show.mode`, object id `default`, minted in `docs/build/IDENTIFIER-REGISTER.md` along with an explicit statement that this build mints no exit code, no agent operation name, no scope, no observation signal and no audit action.
2. Exactly two consumers ship: the Resolume WebSocket switch and delivery to nodes. FPP poll cadence, the audio device-loss policy and the asset sync timer are named in ADR-033's own Context as future consumers and are untouched. Driving `SetPollInterval` from the mode was optional and was **not** done; the poll interval stays a startup-only debug override, and a test pins that the mode does not move it.
3. **The fresh-install default is `program`** (owner ruling): a fresh install is by definition being set up, and black in front of someone programming is worse than useless. This does not change ADR-033 decision 5. "Never been set" is `program`, a coordinator answering with a value it knows; "cannot be read" is `unknown`, which behaves as `show`. The code and tests keep them distinct in three places: the config default, the coordinator's fallback when no store read has ever succeeded (`show`, not `program`), and the node's never-received state (`unknown`).
4. **The read gate is a deliberate departure and is stated as one** in the OpenAPI path description, in `internal/coordinator/api/showmode.go`'s header comment, and in the route registration. Every other configuration singleton gates even its GET on `config:write`; the mode's current-value GET is gated on `observation:read`, the narrowest existing scope every signed-in role already holds, because ADR-033 decision 3's persistent visibility is about the operator at the console, who holds `observation:read` and not `config:write`. The revisions list keeps `config:write`; the write is unchanged.
5. **Nodes are told the mode on its own retained topic, not by re-dispatching `render.surface.apply`.** That path exists and bakes resolved configuration into a command; using it would tear down and rebuild frame writers on every mode flip, which is the wrong behaviour for a value whose whole purpose is to be safe during a show. `showmesh/events/show_mode` is the coordinator-published family ADR-008 already defines, retained per ADR-008's own "retained QoS 1 for state". This is the first thing in the project to publish on the events family at all.

**Deliberately out of scope, recorded rather than done.**

- **Mode-dependent edits.** ADR-033 decision 6 says a mode "may" make an edit louder, slower, or warned. Nothing here does: no edit gating, no warnings on writes, no confirmation prompts. ADR-033 decision 4 is honoured structurally rather than by discipline: the applier writes an atomic bool and publishes a message, it sits on no dispatch path, and no code path exists in which the mode can block a command.
- **A mode change mid-macro.** ADR-033's own Consequences section says the interesting bugs live in a transition that happens while a macro is mid-flight, and that nothing in the record claims it is solved. Nothing macro-related reads the mode in this build, so there is no transition to define. **This is unaddressed, not solved**, and is the first thing to specify when a second consumer lands.
- **The three other consumers** named above.

**The ADR-025 gap, stated plainly.** ADR-033 decision 5 says the mode is part of ADR-025's signed agent fallback cache. **That cache does not exist**, in this repository or anywhere else. No unsigned substitute was built, because ADR-025's own logic is that a cache failing verification leaves the mode `unknown`; an unsigned one would be strictly worse than none. So decision 5's durable-across-restart half has no substrate: the node holds the mode in memory, reports it as HELD rather than current once the coordinator stops confirming it, and **a restarted agent reads `unknown`, which behaves as `show`**. The broker's retained copy makes a reconnecting agent relearn the mode promptly in practice, but that is broker retention, not a signed cache, and it does not survive a broker with persistence off.

**Verification gates.** Only what was actually run against commit `e6276c6` is recorded.

- `make check`: exit 0, including `ui-gen-check`, `ui-lint`, `ui-test` (781 tests, 72 files) and `ui-build`.
- `SHOWMESH_TEST_MOSQUITTO_CONTAINER=showmesh-test-mosquitto-sm112 SHOWMESH_TEST_MQTT_PORT=11985 make test-integration`: exit 0, `ok github.com/showmeshsystems/showmesh/test/integration 183.575s`, zero failures, on this worktree's own isolated broker.
- Narrow unit tests for the kind, its validation including unknown-key rejection and the closed enum, the API handlers and their scope postures, the CLI verb, the live configuration source including its failed-read behaviour, the Resolume driver in both directions, and the agent's held-value semantics including never-received and coordinator-lost.

**Acceptance, against a running coordinator on isolated ports (HTTP 18112, broker 11986) with its own throwaway Mosquitto, not the reference deployment and never a fleet broker.**

1. `GET /api/v1/config/show.mode` on a fresh store answered `200` with `mode: program`, `revision: 0`, `source: "default"`.
2. `showmeshctl show mode` read it, `showmeshctl show mode set show` wrote it, the API reflected revision 1 with `source: "api"` and `createdByPrincipalName: "acc-admin"`, and `GET /api/v1/audit` carried one `config.write` entry targeting `show.mode` naming that principal and the mode written.
3. **Both directions, observed, with no coordinator restart.** With a Resolume instance configured, setting `program` opened the WebSocket and setting `show` closed it, seen from both ends: the coordinator logged `resolume watcher connected` then `resolume watcher disconnected`, and the stand-in logged the matching open and close. The coordinator's pid and start time were unchanged across both flips. **The stand-in is not Resolume Arena**: no Arena is reachable from this machine, so what is proven is that the mode drives this coordinator's WebSocket client open and closed at runtime, and nothing here is evidence about Arena's own behaviour or about the crash the footprint switch exists to reduce exposure to.
4. **A running agent received the mode and held it through coordinator loss.** On connect it logged `show mode received mode=show revision=3 previous_mode=unknown` from the retained topic, followed a change to `program` at revision 4, and after the coordinator process was stopped logged `show mode is HELD, not current: the coordinator has stopped confirming it` still carrying `mode=program revision=4`. It fell back to nothing.
5. **The UI indicator was NOT verified in a browser.** The Chrome extension was not connected, so no browser drove the page. What was verified: the production bundle serves and contains the indicator's own markup and styles, and the exact same-origin request the indicator makes returns `200` with the mode through the served origin. Component and Layout tests pass and pin that the indicator renders on an ordinary route, before any snapshot has arrived, and while content is blocked. **None of that is browser evidence** and it must not be reported as such.

**Also unverified:** nothing ran on real hardware, on a real fleet, or against a real Resolume Arena. No node subsystem reads the mode yet, so no mode-dependent node behaviour has been observed; the renderer's own fail-visible behaviour is a separate follow-up and is not in this branch.

**Review addendum, 2026-08-24: one torn read found and fixed on the branch.** `GET /api/v1/config/show.mode` could answer with one revision's number and metadata paired with a different revision's payload. `resolveShowMode` read the config object, read the current revision, and decoded the payload; `handleGetShowModeConfig` then re-read the object and the revision to build the response, so a PUT that activated a new revision between those reads produced a response naming the new revision while carrying the old mode. `resolveShowMode` now returns the exact store records its payload was decoded from, and the handler builds the response from those records with no re-read. `TestGetShowModeConfigDoesNotTearReadAcrossAConcurrentActivation` in `internal/coordinator/api/showmode_test.go` drives that interleaving deterministically through a `ConfigStore` wrapper, with no sleeps and no goroutines, and was confirmed failing against the unmodified handler before the fix.

**Gates re-run for that fix, and only these are recorded as run:** `go test ./internal/coordinator/api/ -count=1` exit 0; `go vet` clean; `make check` exit 0, with 7 pre-existing lint warnings and 0 errors. Nothing was re-run on hardware, in a browser, on a deployment, or against a real Resolume Arena, and every limit recorded above still stands, including the unverified UI indicator.

**Known remaining, not fixed here.** The same read-then-re-read shape still exists in the sibling configuration singletons: `handleGetRenderSettingsConfig` in `internal/coordinator/api/rendersettings.go` and `handleGetAudioSettingsConfig` in `internal/coordinator/api/audiosettings.go` each call their own `resolve...` helper and then re-read the object and the active revision to build the response. This branch fixes `show.mode` only. **The evidence for the siblings is reading their code and nothing more**: neither has been reproduced torn by a test, and neither has been changed. `handleGetShowModeConfigRevisions` carried the same shape (a separate `GetConfigObject` read for the active revision number, paired with a separate `ListConfigRevisions` read) and is no longer remaining: it was reproduced torn by `TestGetShowModeConfigRevisionsDoesNotTearReadAcrossAConcurrentActivation` and fixed on this branch, in `internal/coordinator/api/showmode.go`.

**Cleanup:** every process this session started was terminated by its own binary path, the one container it created (`showmesh-acc-sm112-mosquitto`) was removed, `./scripts/cleanup-stray-test-processes.sh --dry-run` reported no orphaned test processes, and `pgrep -fl 'gst-launch|showmesh-agent|showmesh-coordinator'` returned nothing.

---

## 2026-08-22 (Track F seams F5, F6, and F7's UI half: built, reviewed, gated and merged to `main`)

**Goal:** record Track F's three remaining seams as they landed on their own branches, from evidence captured by the orchestrator against each pushed commit, not from any builder's report.

**Completed**, all three merged to `main`:

- **F5, audio integration.** Branch `claude/sm-191-night-background-audio`, PR #51, head `9a65363`, 8 commits. Adds `audio` as a fourth `show.action` target integration alongside `fpp`, `resolume`, and `mqtt`, so a night cue reaches an audio session through an ordinary logical action binding. Applies the whole pinned `PlaylistRef` once and lets the engine own item advancement, repeat, and resume per AUDIO-ENGINE section 3. Gives announcement ducking one owner, the node: the controller declares `sourceRole` and `mixPolicy` and drives no gain itself, running the clear, apply, and start sequence as durable outbox rows. Removes the background-audio vocabulary duplicated in `internal/coordinator/config/nightsession.go`, now spelled from `pkg/audio`'s four pinned wire spellings. Adds background and announcement steps to the night-session response and `showmeshctl night status`.

  Two independent review passes, run after this seam's own gates were already green, found their defects by probing the real `audio.Manager` rather than by reading the diff. The controller sent `media` where the wire contract expects `playlist`, so the node reported item id `media` while the controller waited for the true item id, and resting music played exactly one track before the site went silent for the rest of the night. The coordinator's explicit duck and the node's own duck compounded, and the node's restore ran last and replayed an already-superseded ducked value, leaving the bed at a quarter gain for the rest of the night, the stranded-quiet failure the mechanism exists to prevent. Announcements never played at all, because policy was declared on `audio.session.apply` while the node resolves ducking only in `Manager.Start`, and a night cue binds one action to one target, so the only shape the controller could declare a policy on was the one shape that could never duck anything, while readiness reported healthy throughout. Also found and fixed: a revision counter that could rewind past unrecognized rows and wedge the bed for a night, and a duck restore that discarded the newest intended gain and could return the bed above its configured maximum.

- **F6, optional site control.** Branch `claude/sm-192-night-site-control`, PR #46, head `b6e37e0`, 3 commits. Implements RESTING-MODE section 10.1's closed behavior matrix over `observe`, `block`, and `disabled` postures, with the nine-value phase enum and phase-filtered evaluation. Adds power-domain and provenance declarations, with `power-down-presentation` accepting only the `presentation` domain. Adds a removal policy of `immediate` with attestation or `after-actions` with ordered prerequisites and cycle detection, with no default. Mints the `night:override` scope, admin-only and not implied by `night:command`. Gates five lifecycle phases: `prepare-site`, `run-readiness`, `fade-out-night`, and `power-down-presentation` on live evidence dispatched at command time; `start-preshow` and `start-night` on the stored readiness result, honoring the stricter of the rule's own freshness and the readiness max age. `projector-strike`, `enter-resting`, and `presentation-power-on` are validated and displayed with no control effect.

  The finding that matters: the stored readiness gate discarded evidence older than 30 minutes, so at end of night a blocking rule on either shutdown phase withheld it, `run-readiness` could not refresh while degraded, and `end-session` reached `stopped` without ever issuing the FPP stop, leaving the show running with ShowMesh no longer tracking it. Closed two ways: shutdown-phase rules now evaluate live evidence rather than the stored result, and a blocking rule on a shutdown phase declaring `overridePolicy: none` is refused at write time. Also found and fixed: an accepted override on the two degraded-exempt commands was not audited at all.

- **F7, operator UI half.** Branch `claude/sm-193-night-session-ui`, PR #45, head `0658d5e`, 2 commits. Adds the night operating view: the `night.session` list, create, and detail with revision history and per-revision read; the `night.session.active` pointer screen; all eight lifecycle commands behind `night:command`, rendered disabled with a stated reason rather than hidden; the three 409 problem types and the 503 each distinguishable. Documents `nightSession.changed` in the `/stream` event table with a `NightSessionChangedEvent` schema and handles the frame in the UI store, which had been dropping it through its default branch; adds the `fppPlaylistEntry.changed` row the same table was already missing.

  An independent reviewer found 13 defects plus 2 suspicions that both proved real, fixed at head `0658d5e`. Two matter beyond style: a stale `GET /night/session` response could overwrite a newer stream frame, leaving the display backward until the next real transition, fixed by having the newer of the two win on `updatedAt` rather than on arrival order, because `NightSessionState` carries no `seq` and the wrapping event's `seq` is per-connection and non-durable under ADR-020 decision 3. A failed reload discarded the loaded state entirely, blanking lifecycle state, cues, readiness, and the degraded flag behind one error line, which is ADR-024 constraint 23's failure shape; fixed to preserve what was already shown.

**Decisions made:** none rising to a new ADR this session. `night:override`'s admin-only, not-implied-by-`night:command` shape and the shutdown-phase live-evidence rule are fixes within RESTING-MODE's existing design, not new architecture.

**Questions raised with the owner:** none new.

**Deferred:**

- F5: no audio has been heard on any tree. `FakeEngine` reports itself unavailable by design. No hardware, node, deployment, or browser evidence exists for any of it.
- F6: no real projector, relay, thermostat, Home Assistant instance, or MQTT broker was exercised. The removal-policy runtime specified in RESTING-MODE section 10 is not built.
- F7: proven only under jsdom against a mock HTTP and stream server. No browser run has occurred.
- The merge itself produced one defect and one process finding. Merging the UI seam and then the audio seam broke `main`'s UI typecheck, because each was green against a base that did not contain the other and GitHub's CLEAN merge state reports conflicts rather than semantic compatibility. Repaired by PR #52 (`ea8ea2f`), reviewed before merge. Folding F6 afterwards required resolving five conflicting files as a union of both sibling features; a second review verified line by line that nothing from either sibling was lost, that the shipped test count went from 9 to 13 with none dropped, and that all three of F6's own critical review fixes survived.
- Nothing here changes the standing gap: no seam has run against real hardware.

**Verification gates, run this session by the orchestrator against each pushed head, not reported by the builder:**

- F5 (`9a65363`): `make check` exit 0. `make test-integration` exit 0, ok in 134.771s, isolated Mosquitto container name and port. `make test-integration-fpp` not run: no FPP behavior changed.
- F6 (`b6e37e0`): `make check` exit 0. `make test-integration` exit 0, ok in 142.508s, isolated broker. `make pr-ready-check` PASS, 10 of 10 GitHub checks, merge state CLEAN. One CI flake on `TestLoadStartObservesAdvancingPosition` in `internal/agent/audio/gstengine`, a package this branch does not touch; passed on re-run.
- F7 (`0658d5e`): `make check` exit 0, `ui-gen-check` no diff, UI suite 764 tests across 70 files. `make pr-ready-check` PASS, 10 of 10 checks, merge state CLEAN. Integration suites not run: the branch changes only `ui/`, two `/stream` documentation rows, and one added response schema, with no coordinator behavior changed.

---

## 2026-08-21 (SM-150: the FPP plugin/coordinator wire contracts frozen, and the coordinator half of observation ingestion: branch `djbartos93/sm-150-brightness-playlist`, commit `ed164cd`, pushed, not merged)

**Goal:** give the two contracts RES-018 section 6 had decided but not specified an exact wire shape, and build the coordinator half of the first one, so the FPP plugin repository and this repository can be built independently and still meet.

**Completed**, on `djbartos93/sm-150-brightness-playlist` at `ed164cd` (32 files, +5447/-14):

- **[FPP plugin coordinator contracts](FPP-PLUGIN-COORDINATOR-CONTRACTS.md) is frozen** (new record, 2026-08-21). It fixes the endpoint, the versioned payload, the refusal vocabulary, the `unavailable` wire spellings, the persistent-sequence requirement, and the coordinator-facing brightness transition-gain write. RES-018 keeps the design and the evidence; this record carries the bytes. RES-018, Track F and Track H were pointed at it and nothing was restated into them.
- **`pkg/fppidentity`** implements RFC 8785 JSON canonicalization, the SHA-256 playlist hash, and the deterministic five-member entry key (`instanceUuid`, `playlistHash`, `playlistName`, `position`, `section`).
- **`POST` and `GET /api/v1/integrations/fpp/playlist-entry-observations`**, guarded by a new `fpp:observe` scope granted to the `scheduler` and `admin` roles and deliberately **not** to `operator`, so an operator credential cannot forge plugin evidence.
- **Store schema v14**, one row per FPP instance holding the latest accepted observation, refusing a sequence regression inside the write transaction rather than after it.
- **A `fppPlaylistEntry.changed` change-stream kind**, rendered from the store on the hub's own pass, so observations accepted between two passes converge to one frame.
- **Audit action `fpp.observe_playlist_entry`, written on refusals only.** An accepted observation is not audited; a per-entry entry would flood the log during an ordinary show.
- **`test/fixtures/fpp`**, plain JSON contract fixtures the plugin repository can consume without importing this one.

**The brightness half is a frozen contract only.** No code was written for it on either side, in this repository or the plugin's. Track F's readiness check `nightCheckNoUnbuiltBrightnessComposition` still rejects any cue requiring compositional brightness, and that remains correct and deliberate until the plugin serves the transition-gain path and RES-018 section 8's decisive mid-fade case is observed on a real host.

**Identifier register changes, in the commit:** `fpp:observe` moved from reserved to shipped; schema v14 allocated, leaving the reserved v9 through v13 gap intact; `fppPlaylistEntry.changed` and `fpp.observe_playlist_entry` registered as shipped.

**Decisions made:** none rising to a new ADR. The contract record is a specification of decisions RES-018 already carried.

**Questions raised with the owner:** none new.

**Deferred:**

- The plugin's `ObservationSink` has no coordinator implementation, so no plugin binary posts to this endpoint yet and the end-to-end path is unexercised.
- The plugin's per-instance sequence still resets to `0` on every `fppd` start, because `SequenceState::restore()` has no caller. The frozen contract **requires** that sequence to survive a plugin restart, so until the plugin persists it, every observation after a restart would be refused as a regression. This is a deliberate ordering: the contract states the requirement, the follow-up plugin work satisfies it.
- The brightness transition-gain path is unbuilt on both sides.
- No explicit, authenticated operator action exists to clear a stored per-instance sequence; the contract names it as out of scope here.

**Verification gates, run this session, on the tree that became `ed164cd`:**

- `make check` exit 0, clean.
- `go vet ./...` clean.
- **Cross-language verification against the plugin's merged C++.** The Go canonicalizer and entry-key derivation were checked against the plugin repository's `native/src/json.cpp` and `native/src/playlist_identity.cpp` by compiling throwaway harnesses against those sources. The first harness found no disagreement on any case exercised. The second, reading the committed fixture files with the plugin's own JSON parser, passed **19 of 19** cases. The plugin repository was not modified.
- The plugin's own native test suite ran green at **103 cases, 0 failing**, as context for the above.
- **Not run this session:** anything against a real FPP host, the deployed fleet, a browser, or any deployed environment.

**An observed flake, recorded so a later session does not attribute it to this change.** `TestFollowMacroRunTextModeSuppressesDuplicateLines` in `cmd/showmeshctl` failed once during this session with `pollCount = 4, want at least 5`, then passed 5 runs out of 5 with the same changes applied and also passed on a stashed clean tree. It is wall-clock sensitive and unrelated to this change; it is neither a defect this work introduced nor one it fixed.

---

## 2026-08-20 (Track C: audio.node channels, a proven broker-loss test, a real GStreamer engine package, and reliability fixes)

**Goal:** advance Track C toward a real audio engine without claiming more than what merged. Land explicit program/LTC channel configuration, prove the broker-loss reliability property that had previously been quarantined, build the real GStreamer engine package the owner selected, and fix reliability defects found against the existing fake-backed session layer.

**Completed**, five merges: `7f3b102`, `2396351`, `0b5593f`, `f128049`, `49c95bb`. Full technical detail is in `docs/build/TRACK-C-audio-node.md`'s 2026-08-20 section, `docs/bench/TRACK-C-AUDIO-BENCH.md`, and `docs/research/RES-007-audio-node-architecture.md`; not repeated here beyond the summary below.

- **`audio.node` carries explicit `programChannels`/`ltcChannel` indices** (`7f3b102`), replacing route-only placement with a required, ordered, distinct channel list and a required LTC channel disjoint from it. `programRoute`/`ltcRoute` must name the same route. Full API/CLI/OpenAPI/UI-schema-type parity shipped in the same change. Refusals verified through the compiled `showmeshctl` binary against a live coordinator; the happy-path accept was not, because it needs a node with real advertised capabilities over a real broker. No Operator UI control exists for this configuration kind.
- **The broker-loss integration test now runs against its own isolated, dynamically-ported Mosquitto rather than being skipped** (`2396351`). Three consecutive passes (14.89s, 11.74s, 13.73s) plus a 77-pass, 0-failure full-suite run with no stray containers. The reconnect mechanism is explained with no defect found: `runAudioReport` is an unconditional ticker and `autopaho.Publish` fails fast rather than queueing while disconnected, so the first tick after reconnect carries current (already-completed, locally-driven) state. This proves the node-local session state machine and report loop survive broker loss; it does not prove audible playback does, because the wired engine is still the fake.
- **A real GStreamer audio engine package exists**, `internal/agent/audio/gstengine` (`0b5593f`), built behind `//go:build cgo` with a truthful `!cgo` companion. Preceded by a phase-1 spike (`bench/audio-node/spike-phase1/`) answering five design questions against real GStreamer 1.28.6 through go-gst on macOS arm64. Package tests run against real GStreamer with a `fakesink`; no sound was produced or heard. `internal/agent/agent.go` still constructs `audio.NewFakeEngine`; wiring the real engine in is not part of this merge.
- **Three reliability defects fixed** (`f128049`), each reproduced failing before the fix: a duck left stuck on a failed `Engine.Stop` because nothing read `StateStopping`; a fade restored across an agent restart resolved against a freshly loaded engine handle that had never received it; and desired state that only ever persisted on a `confirmed` outcome, which ordinary dispatch never produces since `unconfirmable` is the normal result, so desired state was effectively never persisted at all.
- **A session on a dead output pipeline no longer answers with the state it last held** (`49c95bb`). Found by the orchestrator in an adversarial pass, not a test: the bus watcher marked the shared output pipeline broken and nothing read that flag on a per-handle call, so a session kept reporting `playing` after its output died. The session layer's availability gate rewrites command outcomes but does not touch the retained telemetry snapshot, a second, unguarded surface. Fixed in `branchFor`, the one choke point every handle-addressed method passes through.

**Decisions made:** none rising to a new ADR this session.

**Questions raised with the owner:** none new. The standing SM-69/SM-84 conflict over the production LTC generator shape remains unresolved and continues to block SM-69.

**Deferred:**

- Wiring `internal/agent/audio/gstengine` into `internal/agent/agent.go` in place of the fake engine (SM-68). This is the next action.
- Production LTC generation (SM-69), blocked on the owner's ruling between SM-69 and SM-84's conflicting shapes.
- No Operator UI control for `audio.node`'s new channel fields.
- Real ALSA, real multichannel hardware, channel discreteness, and program-to-LTC alignment measurement all remain untouched; the development machine is macOS arm64 and has no ALSA at all.

**Verification gates, run this session, on merged `main`:**

- `go build ./...` exit 0.
- `go vet ./...` exit 0.
- `go test -race -count=1 ./...` exit 0, 39 packages ok, no data races.
- `make check` exit 0.
- `./scripts/test-integration.sh` with an isolated Mosquitto container and port: exit 0, 77 passes, 0 failures, `ok github.com/showmeshsystems/showmesh/test/integration 305.570s`.
- `TestProbeAssetRealDecode*` re-run separately to settle a historical environment-sensitive failure: 7 of 7 pass in a Debian bookworm container with the exact CI package set at GStreamer 1.22.0, and 7 of 7 on macOS at 1.28.6. The historical failure was a missing `wavparse` from `gstreamer1.0-plugins-good`, fixed by `12db1a7`; it is a test-environment problem, not a production defect.
- **Not run this session:** anything against real ALSA, real audio hardware, or a real audience-audible output. Every engine result recorded today is macOS-only and is not Linux evidence for this package's Go code.

---

## 2026-08-20, later the same day (Track C: live LTC generation via libltc-cgo, branch `track-c/sm-69-ltc`, SM-69, not yet merged)

**Goal:** replace SM-69's dormant supervised-external-process LTC design (`f7743c5`, already recorded as incomplete above) with the owner-ruled shape: libltc linked into the native agent through cgo, generating LTC inside the same GStreamer pipeline `gstengine` already runs for program audio, with no separate `showmesh-ltcgen` executable. This is branch work, not yet merged to `main`; nothing below is a claim about `main`'s current state.

**Completed**, on `track-c/sm-69-ltc` (`git diff main...HEAD`, 43 files, +3322/-1489):

- **`internal/agent/audio/ltcgen`** (new, `//go:build cgo` with a truthful `!cgo` stub) links libltc and generates PCM in C; no Go code computes, mixes, or resamples a sample, per the new ADR-042.
- **`internal/agent/audio/ltc.go` rewritten as a contract**: `LTCSpec`, a four-state `LTCObservation` (`stopped`/`running`/`failed`/`unsupported`, each carrying a reason), and an optional `LTCGenerator` interface an `Engine` may implement. An engine that cannot generate LTC reports `unsupported` with a reason rather than silence.
- **`pkg/audio/ltc.go` gained timecode arithmetic.** Non-drop is asserted at every rate, including that a wall-clock hour at 29.97 advances the timecode 107,892 frames (108 short of an hour). libltc sets the drop-frame bit automatically near 29.97; a C shim clears it and recomputes parity. All four rates were encoded at a zero and a non-zero start offset and **decoded back with libltc's own decoder**, asserting an exact consecutive frame sequence, with every 29.97 decoded frame's drop-frame bit asserted 0.
- **The LTC channel is fed by an `appsrc`** that always produces (silence when idle, LTC when running), paced by the pipeline's own backpressure with no Go-side sleep — the mechanism ADR-042 §3 requires.
- **Lifecycle in `internal/agent/audio/ltclifecycle.go`**: only a `show`-role session drives LTC; start, resume, and seek-while-playing anchor it at the offset advanced by the session's own position; pause, stop, natural completion, clear, failure, and interrupt-suspension stop it; a rebind carries no run forward; one run has one owner, and a second show session cannot take it from the first (`ltcOwner.claim`/`release`). An LTC failure never fails the session operation it accompanied.
- **`audio.settings`'s `ltcFrameRate` and `ltcDefaultStartOffset` are now consumed**, not merely stored and ignored (`settings.go`, `resolveLTCSpec`). Unconfigured settings refuse to run LTC with a stated reason rather than falling back to a plausible-looking default.
- **[ADR-042](../decisions/ADR-042-cgo-in-the-native-agent.md) issued**, narrowing ADR-006 for the native agent and restating ADR-007's per-sample line for audio, without superseding either; ADR-012's coordinator CGo-free rule is unchanged. CI installs `libltc-dev` and asserts `pkg-config --modversion ltc` resolves on both jobs that build the agent. Runtime dependency is `libltc11`; the Debian 13 / GLib 2.80 floor recorded 2026-08-20 (third pass, above) is unchanged.
- **The previously merged external-process supervisor is deleted, not extended**: the heartbeat watchdog, restart lockout, and `gst-launch` graph builder that nothing ever executed (`internal/agent/audio/ltcgraph.go` and its test, `ltc_fake_test.go`, `ltc_test.go`) are removed along with roughly 700 lines of superseded LTC contract in `ltc.go`.

**Ten defects found by building and reviewing this branch, all fixed on it:**

1. `buildGstEngineConfig` dropped the binding's `ltcChannel`, so every engine the agent built had channel 0 and could never generate LTC, with nothing reporting it as a fault.
2. Wiring the LTC `appsrc` into `interleave` crashed the pipeline: the LTC branch settled on S16LE while the program branch negotiated F64LE later, and sink pads feeding one `interleave` must agree on format. Fixed by pinning one format on every pad feeding it; the race was reachable by any second branch type, not only LTC.
3. The first feeder implementation slowed program audio to 88% of real time (measured A/B), 94% with LTC running, because it pushed a buffer then slept for that buffer's duration while `interleave` paces the whole pipeline to its slowest sink pad — merely declaring an `ltcChannel` cost 12% before LTC was ever requested. Fixed per ADR-042 §3: the channel is paced by pipeline backpressure, never a Go timer.
4. An `audiomixer` with no connected sink pads produces nothing at all, so `interleave` stalled until a branch loaded. Fixed with a permanent silent keep-alive pad on every program mixer.
5. That keep-alive then made every later cue play from the middle of its file, because the aggregator's clock advances from pipeline start and a branch joining later was discarded as late — measured: 25 s of engine uptime, `Start` at position 0, position reported 29.4 s; with a 10 s file the branch reported `completed` within half a second. Reproduced with no LTC channel configured at all, so it broke program audio on every node, not only LTC-carrying ones. Fixed with per-branch pad offsets.
6. Fades then stopped running on any branch started after the engine had been up, because the ramp was anchored to the shared pipeline clock while the volume element sits upstream of the pad offset. Measured: a 400 ms fade to 0.25 left the gain at 1.0, completing 14.5 s late on a 15 s old engine, with `Observe` reporting it complete before it began.
7. Program audio ran 17% fast under `-race` (1.1678, 1.1838, 1.1679 against a [0.95, 1.05] bound). Cause: `queue`'s default limits let decode bank up to a second ahead of the mixer within milliseconds of a start. Fixed by bounding the branch queue. **The bound is a chosen value measured against a non-hardware sink and is not validated on a device**, and the failure mode of getting it wrong is silent: a branch that underruns is skipped by the mixer's own inactive-pad handling, filled with silence from the keep-alive pad, and produces no bus message, no fault, and no change in any observation, with nothing re-anchoring it afterwards. RES-007 carries the measurements and the commissioning obligation. **A claim made during that work, that attaching any pad probe to the branch's output disables the queue's backpressure, did not survive review**: four separate probe placements and types were re-measured and none of them changed the rate, and the branch already carries a permanent event probe on that same pad for end-of-stream detection while the queue bound demonstrably still works. The claim was withdrawn rather than left standing, because the LTC channel's only liveness evidence is a buffer probe on its own chain and a reader who believed the general form would either remove it or stop trusting it.
8. Teardown ran on an unbounded context, so a stuck state change waited forever; one test hung over nine minutes in a full `-race` run while passing in eleven seconds alone. Teardown is now bounded.
9. The fake engine reported `running` the instant `StartLTC` was called, so the entire lifecycle suite was calibrated to semantics ADR-042 §4 forbids and would have passed against a backend emitting nothing. The fake now records the request and reports `running` only once a test says a frame was emitted.
10. A second show session silently took the LTC run from the first and then killed it on its own stop, telling the operator "no LTC run has been started" while the first session still played. Fixed by `ltcOwner`'s single-owner claim/release, item 4 above in the "Completed" list.
11. A fade issued before `Start` ran its whole ramp during preroll, reported itself complete at the target gain, and then replayed the entire ramp across the opening seconds of real playback with `FadeActive` false throughout, which the session layer records as a completed fade while the audience hears the opposite. A fade before playback is now refused with a stated reason; `SetGain` remains the verb for presetting a gain.
12. `Load` on an expired deadline leaked the whole branch permanently: teardown was handed the already-dead context, marked the branch released, and returned before releasing pads or removing elements, so six elements plus a request pad per program channel stayed attached to the live mixers for the process lifetime and accumulated with every timeout. Measured directly against a one millisecond budget.
13. Fade completion was gated on the branch's decode position, which freezes, so `FadeActive` latched true forever whenever a fade was interrupted by a pause or a stop, which is the ordinary end-of-cue path. It now clears on an elapsed-duration bound **and** the gain having actually arrived at the target, so a ramp held short of its target still reports as in progress rather than falsely complete.

**Five review passes ran over this branch, and each one found that the previous round's fix had made something else worse.** Defects 4 through 7 and 11 through 13 are that chain: a stall fixed by a keep-alive pad, which broke late-joining branches, which was fixed by pad offsets, which broke fades, which were fixed by re-anchoring, which exposed a fast-start, which was fixed by bounding the queue, which exposed the fade latch. The pattern stopped being about LTC after defect 3; everything from 4 onward is the shared program pipeline. That is recorded here because the sequence, not any single defect, is the thing worth learning from.

**The inter-item playlist gap is now measured** (`internal/agent/audio/session.go`, `audio_session.item_gap_ms` and `audio_session.item_gap.reason`): the interval between the predecessor's completion evidence time and the successor's start evidence time, both from the engine's own observations, never derived from the requested transition or from item durations. Six distinct cases report unknown with a stated reason rather than a zero: never advanced, an operator-forced advance, a stopped session, a cleared session, a successor that never reached a confirmed start, and a playlist that ended with no successor. The value persists across a restart so genuine prior evidence is not discarded.

**Decisions made:** [ADR-042](../decisions/ADR-042-cgo-in-the-native-agent.md), on `main`'s decisions register per this branch's diff, pre-approved by the owner 2026-08-19 with the go-gst backend selection and issued 2026-08-20 with the LTC shape.

**Questions raised with the owner:** none new this session.

**Deferred:**

- Pausing or stopping a session does not actually stop its audio — a pre-existing defect, measured again this session, not caused by this branch and not fixed on it.
- The LTC ownership refusal (defect 10 above) reaches only the node's log; no operator surface exists for it.
- Per-item LTC timecode across a playlist, and LTC behavior during an announcement, are unruled owner decisions.
- The coordinator API package's race-suite runtime (see gates below) is unchanged by this branch, and now exceeds Go's default per-package timeout, so `go test -race ./...` passes only with a raised timeout.
- Four further gstengine defects the fifth review found are tracked rather than fixed here: a timed-out seek leaves the branch's segment anchor known-stale, the teardown guard does not cover an abandoned transition to playing, concurrent teardown has no coverage in the suite, and the fade completion bound's correctness is coupled to the paused-branch defect above and must be re-derived when that is fixed.
- Real ALSA, real multichannel hardware, channel discreteness, and program-to-LTC alignment measurement remain untouched. The development machine is macOS arm64 and has no ALSA at all; every number in this entry is macOS arm64 with GStreamer 1.28.6.

**Verification gates, run this session, on this branch:**

- `gofmt -l .` clean.
- `CGO_ENABLED=0 go build ./...` exit 0.
- `CGO_ENABLED=1 go build ./...` exit 0.
- `go vet ./...` clean.
- `go test -race -count=1 ./internal/agent/audio/gstengine/`, run in isolation three consecutive times after each fix round, all ok, most recently 69.2s, 69.0s, 69.2s.
- `make check` exit 0, on a machine with nothing else running.
- `./scripts/test-integration.sh` exit 0, **128 passes, 0 failures**, including `TestLocalAudioSessionSurvivesBrokerLoss`, on a machine with nothing else running.
- `go test -race -count=1 ./...` green, 41 packages, with the package timeout raised. `internal/coordinator/api` measured 573.1s, 600.1s and 613.6s across the session against Go's default 10-minute per-package timeout, so it fails or passes on machine load rather than on code. Pre-existing and independent of this branch; tracked separately.
- `go test -race -count=1 ./...` in its parallel default also produced one `gstengine` failure, `TestSeekReanchorsPosition` reporting `Load: context deadline exceeded` after 30s, while the same package passed twice in isolation immediately afterwards at 68.5s each. The engine package drives real GStreamer pipelines in real time and its `Load` bound is not derived from how long preroll legitimately takes on a loaded machine; tracked separately, along with the fact that a timed-out `Load` is currently indistinguishable from an undecodable asset.
- **A contention lesson worth carrying:** an earlier `make check` and integration run, taken while a review agent was driving GStreamer probes on the same machine, produced `decode failed: Internal data stream error` in the engine package and a broker-credential failure in integration. Both vanished when the same suites ran with the machine to themselves. Neither failure named anything related to its real cause, which is the expensive shape this project has now hit three times.
- **Not run this session:** anything against real ALSA, real audio hardware, or a real audience-audible output. Every sink in every test is `fakesink`.

### Addendum, 2026-08-20 late: PR #28's review rounds, and the merge to `main`

The entry above stops at `423ad57`. Seven further commits landed on the branch afterwards, all of them review findings fixed and folded, and none of them was recorded above. They are recorded here.

**The API contract and CI (`830270b`, `d4ad69d`).** Two findings from the gap review. The three `audio.node` problem-type URIs the validation path returns were not declared in `api/openapi.yaml`'s `Problem.type` enum, so the contract did not name errors the implementation could produce; the enum now declares them and a test reads the enum out of the document and fails if the code's set ever grows past it, rather than asserting three fixed strings. And **CI had never built anything with cgo**, so the integration test's own doc comment claiming it exercised "the real cgo backend" rested on the runner's ambient `CGO_ENABLED` default rather than on anything the workflow stated. The test job now has an explicit cgo build step, and the integration harness forces `CGO_ENABLED=1` for the agent and `=0` for the coordinator and `showmeshctl` instead of inheriting the environment unchanged. Three mediums came with them: the two audio-configuration push paths now fan out on detached per-node bounded contexts, so one stuck node no longer poisons the rest and a client disconnect no longer truncates the fan-out; `showmeshctl audio node set` uses `fs.Visit` so `--ltc-channel=0` is distinguishable from the flag being absent and reaches the coordinator's own `400` instead of a local refusal; and the binding's older-revision-refused and same-revision-replay paths gained direct tests, which nothing exercised before.

**The session lifecycle (`66cfc39`, `bbeb7dc`).** `Start` on a still-paused session for the same item reused the pause-time bookmark and could seek the engine backwards; it is now refused. The automatic post-announcement `Resume` got the recoverable-not-`Failed` treatment the operator path already had. `RestoreAll` now releases a redundant in-memory session's engine handle and resets LTC ownership before rebuilding, so two restores in a row cannot leak a handle or strand ownership. Operator-supplied audio settings are validated field by field, with the substituted field named rather than the whole payload accepted or silently replaced. LTC ownership is released on an engine-spontaneous stop, and a fade stranded by natural playlist completion is resolved. Four tests were tightened to prove what their names claimed.

**The engine internals (`f8bbae3`, `f610b11`).** Six findings, each with a test confirmed to fail against the unfixed code. The LTC feeder no longer treats an unresolved `gst.ClockTimeNone` running time as a zero PTS anchor and never reports `LTCRunning` until a genuine running time has been read; **a blocking `GetState` wait was tried first and reverted**, because it stalled the feeder goroutine long enough to starve `interleave`'s LTC sink pad and drag program audio down with it, which the `-race` suite's own program-rate tests caught. `Close` records its reason as its literal first action so `markBroken`'s first-write-wins guard beats a bus error that teardown itself causes. `branchForSource` no longer holds the engine lock across an unbounded `GetParent()` cgo walk. `Resume`'s two-clock read happens back to back, which narrows the sampling gap rather than eliminating it. The LTC feeder goroutine recovers from a panic instead of taking the agent process down. Two test names were corrected to state what they prove, and the encode/decode round trip was mutation-tested by disabling the drop-frame-bit fix and confirming the test catches it. **Several of these are backed by AST guard tests rather than live races**, because the underlying properties could not be reproduced against `fakesink` on this machine; that is stated rather than dressed up as a timing proof.

**One doc-comment correction (`9a1e029`).** `SetSettings` claimed its fallback "is never silent" and pointed at `SettingsValidationIssues` as the observable half. Nothing in production reads that accessor and no coordinator surface reports it, so the comment described a surface that does not exist. Both comments now say the substitution is visible on the node and nowhere else. Giving it an operator-visible surface remains owed, alongside the LTC ownership refusal recorded above with the same defect.

**Merge state.** `origin/main` was merged into the branch at `2ff62be`; the only conflict was `docs/decisions/README.md`, where ADR-042 (this branch) and ADR-043 (`main`, show-scoped Cues) were issued into the same register row and both are kept.

### Addendum, 2026-08-21: the first CI run of this project's cgo, and what it found

**`main` carried no `go-gst` at all.** The dependency is absent from `main`'s `go.mod`, so this branch is the first in this project's history to put cgo, GStreamer and libltc through CI. Nothing before it could have caught any of the following, and every engine measurement recorded above was taken on macOS.

**The agent does not build on the CI runner.** `ubuntu-latest` is Ubuntu 24.04 and ships GStreamer 1.24.2; `go-gst` v0.0.2 calls symbols added in 1.26 (`GstIdStr` and the static-string caps API). Only two `go-gst` versions exist, so there is no downgrade path. **The floor this branch had added to CI asserted GLib 2.80, which 24.04 satisfies**, so the guard passed and the build then failed as a wall of undefined C symbols in a dependency. A version floor that names the wrong library is worse than none: it reports the platform as adequate and moves the failure somewhere unrecognisable.

`test`, `lint` and `vuln` now run in a `debian:trixie` job container, the platform the engine was measured green on, and each asserts `gstreamer-1.0 >= 1.26` alongside the existing GLib floor. **`lint` and `vuln` had never had the GStreamer dev headers at all**, so neither could load the engine packages once they existed; neither had ever linted or scanned them.

**`integration` cannot be a container job.** `scripts/test-integration.sh` starts the real pinned Mosquitto itself, deliberately, so the suite tests the shipped `deploy/mosquitto` config rather than a `services:` stand-in. That needs the host Docker socket and host networking, and GitHub's `container:` field cannot express `--network`. It runs the suite in a nested `golang:1.25.0-trixie` container instead, with the workspace mounted at its own absolute path and `TMPDIR` inside it, so the seed-file bind mounts the script hands to the host daemon resolve identically on both sides.

**Two smaller ones, both container-shaped.** The workspace is checked out by the host runner and read as root inside the container, so git refuses it as dubiously owned and every `-buildvcs` stamp fails as a typecheck error, which is how `lint` reported it. And Debian's `docker.io` only *recommends* `docker-cli`, so `--no-install-recommends` left the integration container with no `docker` binary.

**The FPP integration workflow compiles the whole `test/integration` package**, which reaches the cgo engine even though that suite starts no agent and proves nothing about audio. It now compiles without cgo and states that it does not cover the cgo backend.

**A finished-work gap the merge found.** The review fix that declared the three `audio.node` problem-type URIs in `api/openapi.yaml` never regenerated `ui/src/api/generated/schema.d.ts`, so `make check` failed on `ui-gen-check`. The generated file is checked in and the gate compares against git, so an uncommitted regeneration still reads as stale.

**Two defects the first green-building CI run then found in the engine itself**, both tracked and neither yet closed at the time of writing: a branch joining a running pipeline reporting a position matching the engine's uptime rather than its own start position, deterministic across two runs of the same commit; and `Load: context deadline exceeded` at the full 30 s bound, landing on a different set of tests each run. **Neither reproduces on Linux locally** in a `debian:trixie` container at any of isolation, full package, `-race`, one, two or four CPUs, or amd64 under emulation. The unreproduced condition is the command the `test` job actually runs, `go test -race ./...` across roughly forty packages on a four-core runner, where this package competes with `internal/coordinator/api`'s 570 to 613 second race suite.

**The lesson, and it is this project's recurring one in a new disguise.** A test environment that differs from the deployment environment reports success on exactly that difference, and here the difference was that the deployment environment had never been tested at all: the audio node runs on Linux, every number recorded for it was macOS, and the first Linux run disagreed. The guard that should have caught the platform gap checked the wrong library and waved it through.
## 2026-08-18 (Track F seams F0 through F4, plus F7 CLI coverage for F1: built on `track-f/night-session`, not merged)

**Goal:** build Track F's night-session controller past its specification: F0's FPP evidence capture, F1's configuration kind, F2's persisted lifecycle controller, F3's FPP timeline/playlist integration, F4's cue runner, and the `showmeshctl` coverage F7 requires for what F1 ships. Against fakes, a throwaway bench `fppd`, and F0's recorded observations. No integrated acceptance is claimed and nothing in this session ran against the deployed fleet.

**Completed**, all in the worktree at `/Users/erbartos/Documents/code/showmesh-track-f`, branch `track-f/night-session`:

- **F0, FPP night-loop evidence capture (`369ad34`).** Captured against a dedicated bench `fppd` 9.5.3 on `:8091`, never the shared bench container and never the deployed fleet, with every claim in its `SUMMARY.md` backed by the raw request/response saved beside it. **The finding that reshapes the track: stock FPP has no brightness command at all**, verified against all 40 registered commands in `Commands.cpp` and independently against Step 8's own vocabulary capture. The only brightness-shaped control is a static per-channel-range output processor whose `POST` handler overwrites the entire config file, and `/api/fppd/status` carries no brightness field, so neither half of RESTING-MODE section 7.3's compositional model (observe the ceiling, apply an independent multiplier) is available. F4 therefore implements no brightness fade and readiness rejects a configuration that needs one; the owner decision was queued and answered (see Questions raised, below). Four other measurements shape F3: duration is `FrameCount * StepTimeMS` and nothing else carries it; a playlist definition is readable while idle and distinguishes a bare-FSEQ playlist from one carrying audio; `stopgracefully` returns `Stopping` in about 22 ms while the item plays to its natural end, so completion is the status transition to idle and nothing else; and `milliseconds_elapsed` advances in exact 50 ms quanta, which is the resolution a cue deadline needs. The superseded first cadence poll, taken in the window before the host's Docker daemon died, was deleted rather than kept.
- **F1, the `night.session` and `night.session.active` configuration kinds (`e48660f`).** End to end: the kind and its validation, the versioned API, OpenAPI conformance in both directions, and full `showmeshctl` coverage (F7's slice for what F1 ships). No `audio-playlist` kind is minted; ordered background-audio slots live inside `night.session`, pinned against Track C's `pkg/audio` wire vocabulary (stable `itemId`, `resume` as `resume|restart` rather than a bool, and the package's own `repeat`/`itemTransition` spellings) so F5 has nothing to reconcile. Validation refuses a calendar field at any depth (ADR-038 decision 1), a duplicated rest duration, an empty or duplicate-`itemId` audio list, a crossfade without its duration, a positive gain ceiling, dangling asset and action references, duplicate cue names, and negative durations. `siteControl` and `interlocks` are refused with a problem naming RESTING-MODE section 10 and Track F's F6, rather than accepted and ignored.
- **F2, the persisted night-session lifecycle controller (`49189d7`).** Schema v10, the closed state machine from RESTING-MODE section 3, the seven ADR-038 lifecycle commands, the durable cue outbox table F4 fills, the versioned API and its `nightSession.changed` stream event, and full `showmeshctl` coverage. Every row of RESTING-MODE section 4.4's start-night table and section 4.5's request-final-show table is its own named test.
- **F3, FPP timeline and playlist integration (`63f4770`).** Starting the configured resting playlist, deriving the content boundary from the pinned FSEQ's own duration plus observed position, arming and invalidating relative deadlines, launching the show behind the transition barrier, detecting real playlist completion, and the FPP-facing half of readiness. Also adds `fpp.position.elapsed.ms` to both collectors (identifier reserved on `main` beforehand): absent decodes `unsupported` with a reason, and an explicit `null` decodes as collection failed, never a plausible zero. The seam's own pause capture found something F0 had not exercised: FPP's position counters keep advancing in real time while playback is paused, which is why a paused observation invalidates the boundary outright rather than being adjusted for.
- **F4, the transition action runner and its durable cue outbox (`506c6c0`).** The `enterShow` and `enterResting` cue lists from the pinned revision, dispatched through named logical actions, with barriers where the show launch depends on their outcomes and no protocol path in any cue. RESTING-MODE section 7.1.1's commit boundary is the seam: `showCommitted` and the first outward cue's outbox record are written in one transaction before any dispatch, and **both crash sides are exercised structurally through hooks at the true seam points rather than by racing a timing window.** Retryability was read rather than assumed: only FPP is retryable by identity, because `dispatchFPPCommand` resolves an idempotency hit before its pre-dispatch guard and is structurally incapable of re-sending; Resolume and MQTT are conservatively non-retryable. Schema v10 was amended in place (unmerged) to carry the cue phase in the outbox identity.

**Defects found by review after each seam's own gates were already green.** This is the pattern of the session, and it repeats at every seam:

- **F1 (nine found):** a payload that could not be `PUT` back — `crossfadeMs` carried `omitempty` while the validator required the key present and accepted `0`, so a valid write returned a document missing a field the operator never removed, and the ordinary get/edit/set loop failed on its own output; its round-trip test passed either way because it round-tripped through plain `json.Unmarshal` rather than the real decoder. And two published surfaces claimed cue actions must name a `show.action` in the same show while nothing read the action's show and the checking function took a `show` parameter its body never used. That same-show check is now implemented (extended by orchestrator ruling to `timelineAsset` and every background-audio item, since ADR-027 makes a Show a namespace precisely so programming Christmas cannot break Halloween).
- **F2 (thirteen found, two of them this project's own recorded lessons arriving in a new subsystem):** a degraded session refused every command, including `fade-out-night` and `power-down-presentation`, and nothing anywhere could clear the degraded flag — one coordinator restart mid-transition bricked the controller for every subsequent night, recoverable only by hand-editing SQLite, while the problem detail promised an operator recovery that existed on no surface. That is D-3's guard defect again: a refusal for want of ShowMesh's own evidence is strictly worse than the coordinator being switched off, since a `409` is a successful conversation with a healthy coordinator and fires no fallback. The three admission-closing commands are now exempt from the degraded gate. And the read-decide-write sequence ran outside any transaction: concurrent `start-night` and `fade-out-night` left admission open in 18 of 20 runs while the operator was told the fade applied, and concurrent `prepare-site` produced two sessions and two epochs in 20 of 20 runs. The whole sequence now runs inside one transaction against a `_txlock=immediate` DSN with `SetMaxOpenConns(1)`, serializing by construction rather than by timing.
- **F3 (ten found across two review rounds, most proved by probing the real functions rather than by reading them):** an invalidated boundary silently re-armed — the contradiction check ran and wrote its reason, then the next tick recomputed from the same stale anchor and armed the show anyway while the operator surface still rendered the invalidated boundary; combined with the pause finding above, a resume 100 seconds later launched the show immediately. An invalid boundary is now load-bearing and forces a fresh anchor. The show launch could reach `ifBusy=replace` without a positive identification, three ways, the operational one being evidence 44 seconds old still counting as current against a general 45-second currency window while two missed polls let FPP's own scheduler start something else; replacement now requires the same instance, a non-empty configured name, current playlist evidence, and a five-second age bound rather than the general currency window. And a stale or absent playlist-name signal left an empty string indistinguishable from FPP's genuine idle empty string, read as the show having finished — the ports-payload `ma` defect again, at the point that decides the show is over; observations now carry their own currency flags and missing evidence is `unknown`.
- **F4 (sixteen found across two rounds, several proved by execution):** every cue offset collapsed to zero, because cues ran only after entering `transition-to-show` and that state is entered at the content boundary, so a fade authored twenty seconds before the resting sequence ends ran at the end instead. The audience would have seen the sequence finish at full brightness and everything fade afterwards, which is backwards from section 7.1's staging and defeats two acceptance criteria by name; it also put the commit at the wrong moment, since the first outward cue is normally the earliest fade and therefore precedes the boundary. The show-launch barrier was **unbounded**, so a cue whose adapter never reported completion held the show all night, inverting ADR-035, ADR-031 decision 2 and ADR-029 decision 4 at once: a monitoring gap must never stop a show, and this stopped the show precisely because ShowMesh could not watch. The Track C session's own finding that night, that a single-media audio session never reported completion at all, is the concrete case, and it reached this track from another one while the seam was being built. An adapter error that provably never reached the wire was recorded as `dispatched`, timed out to `ambiguous`, and deadlocked the night with no show, no fade-out (the commit had already made the show final) and only `end-session` as an exit, with an unconfigured Resolume enough to trigger it. An MQTT first cue passed readiness as confirmable while its dispatcher is a stub, committing a show for which nothing was ever emitted. A cue name shared between `enterShow` and `enterResting` resolved the wrong list's row and reported success for a cue that never ran. Five more: a `pending` barrier cue blocked forever despite `onFailure: continue`; the boundary fallback silently reproduced the collapse-to-zero defect on the first show of every night; entering early left the resting playback unsupervised through the lead window; a clock jump could satisfy the hold and time out every barrier cue at once; and `enterResting` evaluated a launch barrier it does not have.

**The F0 finding that reshaped the track, and the owner decision it produced.** Stock FPP has no brightness command; the owner decided (RES-018, Linear SM-49) on a ShowMesh-owned FPP component with two independently owned values rather than trusting FPP's destructive absolute-brightness write. None of that component is built. F4 as built implements no brightness fade, and readiness rejects a configuration that needs one.

**Decisions made.** The brightness question (RES-018, Linear SM-49) is the owner's; every other decision below is an **orchestrator ruling made in this session**, not an owner decision, and is labelled as such here because five code comments in the branch had mislabelled orchestrator rulings as owner rulings and were corrected during review:

- Same-show enforcement (F1) is extended to `timelineAsset` and every background-audio item, not only cue actions.
- Structurally unverifiable readiness checks get their own state and are excluded from the readiness aggregate, so `ready` stays reachable rather than permanently blocked by a check that cannot run.
- Pre-show starts the resting playlist with repeat enabled: the reference day's 4:30 PM pre-show against a five-minute resting FSEQ would otherwise leave twenty-five minutes of dark house.
- Show-launch replacement (F3) is conditional on positive instance/name/evidence identification rather than on FPP simply being busy.
- A dispatch with no attributed principal is refused (found reachable through a restart during preshow in F3).
- `RoleScheduler` gains `night:command`, without which ADR-038's own actor could not invoke ADR-038's own vocabulary.
- `end-session` is added as a provisional operator recovery action (F2) that abandons a degraded session, reaches `stopped`, and launches nothing; it deliberately does not clear the degraded flag and continue, since resuming a session whose real state cannot be confirmed is the guess ADR-038 forbids. Provisional pending the owner's ruling on whether an operator recovery verb belongs inside ADR-038's closed lifecycle vocabulary (Linear SM-82, open).

**Questions raised with the owner:**

- Linear SM-49 (brightness): stock FPP has no brightness-shaped, non-destructive control; the owner decided on a ShowMesh-owned FPP component with two independently owned values (RES-018). **Answered.**
- Linear SM-82: whether `end-session`, an operator recovery verb, sits inside ADR-038's closed command vocabulary. **Open**, and `end-session` ships provisionally in F2 pending the ruling.
- Linear SM-48: whether a `show.action` can declare its own idempotence, raised by F4's recovery-path work on non-idempotent action rejection. **Open.**

**Deferred:**

- F5, audio integration, is blocked on Track C's `pkg/audio` reaching `main`. The wire contract is pinned in F1 and has already moved once; the block is the merge landing, not the design.
- F6, optional power/thermal/interlock integration. F1 rejects the `siteControl` and `interlocks` configuration blocks outright with a problem naming F6, rather than accepting configuration nothing yet enforces.
- F8, integrated and failure verification against the acceptance scenarios in `RESTING-MODE.md`.
- F4's own `make test-integration` run had not happened at the time of writing (see Verification gates).

**Verification gates**, run by the orchestrating session on the folded tree, one seam at a time, never by the builders themselves:

- `make check` exit 0 on each of F0 through F3.
- `make test-integration`, each with an isolated broker container and port: F1 `ok github.com/showmeshsystems/showmesh/test/integration 287.957s`, zero failures; F2 `ok ... 292.492s`, 74 passed, zero failures; F3 `ok ... 298.666s`, zero failures.
- `make test-integration-fpp` on F3: `ok ... 176.682s`, 29 cases. The FPP primitive suite had been seen to flake at host load average 106 during the same session and was correctly flagged rather than asserted away; it passed clean at load 51.
- F4, after its second review round: `make check` exit 0; `make test-integration` `ok ... 303.774s`, zero failures. This gate was deliberately deferred twice while host load sat between 80 and 167 with several parallel sessions running, and run only once the machine was quiet, because this project has already recorded that a loaded host produces failures that are plausible, unrelated to the diff, and different on each run.

**What this track may not claim.** Everything in this session is built against fakes, a throwaway bench `fppd`, and F0's recorded observations. Nothing ran against the deployed fleet. `TRACK-F-resting-mode.md`'s own acceptance section says unit tests alone cannot complete this track; that remains true after this session. Linear SM-50, SM-51, and SM-66 carry the hardware-dependent verification items this track cannot close on this machine.

### Addendum, 2026-08-21: merged to `main` at `ba9dc38`, and the three defects the first green build found

**Merged with all eleven checks green.** `make check` exit 0 and `./scripts/test-integration.sh` 128 passes on the merged tree, plus CI across both Go versions, all four integration jobs, lint, ui, vuln, docker and the FPP bench suite.

**Getting CI to build at all took ten fixes**, listed above and completed here. Two more were found after that entry was written. **Matrix `fail-fast` was cancelling the 1.26.6 leg** on every failure, so a run reported one failure where it could have reported two, and each hidden one cost a full round trip; that leg then produced the cleanest evidence for the position defect. And **a single large `apt-get install` was observed exiting 0 having installed `libgstreamer-plugins-base1.0-dev` but not `libgstreamer1.0-dev`**, in a run where the identical command had installed it before, surfacing several steps and one seven-minute `fppd` build later as `pkg-config` resolving nothing. The cgo dependencies now install in their own call and are verified immediately, so a missing one fails where it happened and names itself.

**Three defects were then found by CI actually running the engine, and all three are fixed here.**

**A branch reported position from the decode frontier rather than from playback.** `queryPosition` read `decodebin.QueryPosition`. `decodebin` is a `GstBin`, and a position query on a bin is resolved by GStreamer's bin and pad forwarding, which on this flat topology, where every branch element is a direct sibling of the shared mixers in one pipeline, can be answered on the shared pipeline's timeline. Measured reporting 5.04 s against a 4 s engine uptime, and 4 s past a named start position of 0 s. It now queries `volume`, which is branch-local.

**The first fix for that was rejected in review, and it is the more useful half of the story.** It derived position arithmetically as `segmentStart + pipelineRunningTime() - mixerOffset`. The arithmetic was self-consistent, its concurrency was independently verified complete, and it made both failing tests pass. It was still wrong, because every term was a value the package had written from its own arguments: the expression had no data dependency on `filesrc`, `decodebin`, the queue or the mixer, so it could not disagree with the code's own intent, and a seek returning true without moving the stream would have reported the requested position forever. **Two existing tests measured that loss of power directly**: the LTC back-pressure check returned exactly `1.0000` by construction and its empirically calibrated run-ahead bound read `~0`, so a regression halving the program rate or doubling the queue cap would have been invisible. Against a real query the same tests read 1.0230 and 1.0153, and 259 ms and 257 ms inside a band whose edges were measured at 219 ms and 298 ms. **A derived value that replaces an observation stops being evidence, and the tests that depended on it stop being tests.**

**`Load` was starved rather than slow.** `go test -race ./...` schedules all 45 package binaries on a four-core runner, and `internal/coordinator/api`'s race suite alone runs 570 to 780 seconds. The failure landed on a different set of tests every run, which is the tell. The engine package now runs alone, first, in its own step, and **no timeout was widened**. Two guards travel with the split because a split creates two new ways to pass while covering nothing: every engine test is behind `//go:build cgo`, and **`go test` on a package whose files are all excluded prints `ok` and exits 0**, measured at 8 ms with one surviving test file out of eleven, so the step whose whole purpose is proving the engine works could have ticked green over an empty set; and the second step's exclusion is `grep -vx` on the full import path, because an unanchored match would also exclude a future sibling that the first step's pattern would not pick up, leaving it tested by neither. That is the same silent-skip shape `scripts/test-integration-fpp.sh` already guards against.

**A restarted broker was called ready as soon as a port accepted.** `TestLocalAudioSessionSurvivesBrokerLoss` failed two of its three CI runs on `CONNECT: EOF` and `connection reset by peer`. A container's published port is served by Docker's port proxy the instant the mapping exists, which says nothing about whether Mosquitto behind it will serve a session. Readiness now comes from a real MQTT CONNECT retried under a bound matching the client it gates. Review then caught that the first version of that fix **turned a deterministic auth refusal into a fifteen-second timeout carrying an empty message**, because paho returns both the CONNACK and a non-nil error on reason codes 0x80 and above and its message carries only the broker's usually-empty reason string; the code is now read off the ack, and 0x85, 0x86 and 0x87 fail immediately, because a broker that answered and refused made a decision rather than reporting a readiness state.

**Two claims were withdrawn rather than left standing.** The position defect was filed as "a cue plays from the middle of its file", an audible show defect; the audio was always correct and only the reported number was wrong, which is still serious because position drives the operator surface, the inter-item gap and seek re-anchoring, but nobody would have heard it. And the distinct `Load`-timeout sentinel was reported as fixing a misclassification; review established that a timed-out `Load` never classified as a decode failure, since `ClassifyFault` returns `FaultOther` for anything not wrapping one of six sentinels and `context.DeadlineExceeded` wraps none. The change is a readability improvement guarding a future regression, and is recorded as that.

**Unchanged by any of this: nothing has produced sound.** Every sink in every test is `fakesink`. No real ALSA, no multichannel hardware, no channel discreteness, no program-to-LTC alignment. Track C's fifteen acceptance criteria remain unobserved on an assembled path.

---

## 2026-08-18 (Track E seam E7: actions and bindings; asset rollback PR #17; render idempotency 409 PR #18; fpp.mqtt credential rework returned undone)

**Goal:** build Track E's E7 (ADR-029's action vocabulary and binding configuration, deferred since 2026-08-16 pending ADR-037 seam B), fold the owner's 2026-08-17 ADR-028 decision 10 ruling into a shipped rollback path, close a render-dispatch idempotency gap, and carry out the owner's 2026-08-17 ruling to rework the `fpp.mqtt` credential to ADR-039 decision 7's literal form. Four branches; nothing merged to `main` this session except the three register/ADR commits already on `main` before work started.

**Completed:**

- **Track E seam E7**, branch `track-e/e7-actions-bindings`, commits f0d5c6f, 50d1fa1, b7b9ee8, 69c9302, 2638a1b. Reading the code changed the seam's shape: ADR-029's logical action and its binding already existed as the `show.action` config kind and `show.macro.steps[].action` from Step 9, with Track D seam C already routing Resolume actions through the shared dispatcher and seam B already making references names rather than object ids. E7 built the remainder:
  - **E7-3**, the ADR-027 namespace enforced. `show.action` and `show.macro` previously validated their `show` reference for string grammar only (`validateShowRef`, whose comment still claimed the Show object "does not exist yet" — it has existed since E1). Now existence-validated through an injected `showExists` callback declared at the consumer, on the `show.surface` precedent. A macro step may not reference an action belonging to a different show. `?show=` filters both list endpoints server-side, with an unknown show id returning an empty list rather than a refusal. `showmeshctl --show` and a UI filter.
  - **E7-2**, `GET /actions/{id}/binding` and `GET /actions/bindings`, `showmeshctl action check`, and a UI badge. Three-valued (ok/broken/unknown), every state carrying a non-empty reason. Exit code 29 (`exitActionBindingBroken`) fires only for broken, never for unknown. The check dispatches nothing and needs no credential.
  - **E7-1**, `POST /actions/{id}/invocations` behind new scope `show:action:invoke`, which Track F is specified to consume. The request body accepts only `idempotencyKey`; outcomes use the existing five-word vocabulary with a reason on each.
  - Identifiers for E7 (scope `show:action:invoke`, exit code 29) were reserved on `main` before build work started, commit a5ff63c. E7 minted no configuration kind, schema version, event kind, observation signal, or agent operation, and IDENTIFIER-REGISTER now records why.
  - **Review (Opus) findings, all fixed in 2638a1b:**
    - Two code comments cited tests that did not exist, claiming the server's 150s deadline and the CLI's 170s floor were reconciled; they were two independent literals with nothing holding them together. Both tests were written, porting the Resolume precedent that computes the floor from the server constant.
    - The MQTT dispatch for `show.action` is a deliberate fork of the macro package's dispatch (disclosed by the builder: `macro` imports `api`, so there is no api-level MQTT seam for `show.action` the way there is for FPP and Resolume). Line-by-line diff against the macro implementation found two behavioral divergences: an unwired broker registry made the invoke path report a dispatch that never left the process while macro reported the opposite, and `dispatchedAt` was stamped at response resolution rather than before the publish, capable of diverging from actual dispatch time by up to the full 120-second expect deadline on the field that anchors "evidence post-dates dispatch" (ADR-003). Both fixed; a table-driven parity test now drives both implementations over one input set in the macro package, and it caught a further divergence on its first run ("this step" vs. "this action" in the retained-delivery reason).
    - Nothing reconciled the new `show.action` command kind on coordinator restart: an invocation interrupted mid-flight stayed pending with an empty result permanently and replayed that empty outcome on every subsequent idempotent request, while the OpenAPI text described the empty outcome as a narrow race. This is D-3's review fix 1, reintroduced in a new command kind. `ReconcileStrandedActionInvocations` added.
    - The binding check's Resolume reference resolver had hand-copied the unexported switch in `config`, and the copies disagreed in the default branch: an eighth Resolume action added to config without updating the copy would report every action using it as `broken` rather than as "broken for a check that could not run." The `config` function is now exported and called from both sites.
    - A `blackout` binding reported `ok` with the reason "resolves unambiguously against the currently stored composition" when no composition had ever been uploaded — a defensible state with a false reason. Found by the orchestrator driving it directly. Reason corrected to "this resolume action carries no reference to resolve," verified on the fixed binary.
    - Unknown request-body keys on the invoke endpoint were silently ignored, so a caller could smuggle protocol parameters and receive a 200. Now refused with 400 naming the offending keys, verified on the fixed binary — load-bearing because this endpoint must not become ADR-029 decision 3's raw protocol hatch by accident.
    - Code comments asserted the per-integration dispatch underneath still checks `fpp:command` / `resolume:action`; it does not, authorization lives entirely in the HTTP write guard. Comment corrected to match `show:macro:run`'s existing pattern; behavior unchanged.
  - **Disclosed incident**: during the commit split, a `mv` collision destroyed `internal/coordinator/api/actioninvoke.go`, which was rewritten from scratch using the surviving test file as the contract. The review then correctly treated that file as new unreviewed code rather than as an incremental diff, which is what surfaced the reconciliation gap above.
  - **E7-3 reviewed separately and passed**: the reviewer added the forbidden read-time and run-time cross-show checks itself and confirmed by mutation, not by reading, that all four mutations were killed.
  - **Acceptance driven by the orchestrator against a running coordinator via `showmeshctl` and `curl`**, isolated port and fresh data dir, bench `fppd` at :8090: an action write against zero configured shows is refused (`show "halloween-2026" is not a configured show; create it first`); after creating the show, the byte-identical write succeeds; a cross-show macro step is refused (`steps[0].action: action "xmas-stop" belongs to show "christmas-2026", not this macro's show "halloween-2026"`); `?show=` verified server-side by hitting the API directly, not only the CLI; deleting the FPP endpoint under a stored action flips its binding to `broken` naming the instance, while the action still reads and still lists; exit codes checked without a pipe masking them (29 broken, 0 ok); invoke reported `confirmed: Reached the expected state (fpp.status "idle", via fpp-rest)`; idempotency verified both directions (409 naming both actions on reuse with a different action, same-action replay returning the prior outcome verbatim with `replay: true`); binding check answers 200 with no credential, invoke without one is 401.
- **Asset rollback**, branch `track-e/asset-rollback`, PR #17, commits 3b9c7df, b082c40, eb8d633. Implements ADR-028 decision 10 as amended 2026-08-17: re-uploading a superseded asset's exact bytes now un-supersedes that row and supersedes the current row in one transaction, with the API response, `showmeshctl`, and the UI all stating plainly that a rollback occurred. Review verified independently rather than by reading: the UNIQUE partial index backing atomicity is real and its firing was reproduced; the no-duplicate-current-row claim holds under a second cycle form the builder had not considered, where after a rollback the current row has an older `created_at` than the row it supersedes, so any newest-wins ordering would pick the wrong row (there is none); the rollback reaches nodes, traced through to the agent's `os.Rename`. One blocking finding, fixed: `POST /assets`'s OpenAPI operation description still claimed re-uploading identical bytes is always idempotent with no new row, so the public contract had drifted from the already-corrected CLI help — no gate reads prose. `AssetUpload.tsx` had no test file at all; three were added and mutation-verified.
- **Render idempotency 409**, branch `track-b/render-idempotency-409`, PR #18, commits dd4894a, 9c32460. Render dispatch previously had no idempotency-conflict detection, so a reused key against a differing action, node, or canonical params silently returned the first request's result. Now refused with 409, matching the existing `fppcommand` behavior. Review attacked the params-comparison claim and produced a stronger form: the old bare `json.Marshal` and the new `canonicalParamsJSON` emit byte-identical output for every map this dispatch path can construct, so no stored idempotency key is invalidated by the upgrade, and neither shipped client can trigger the new 409 because both mint a fresh key per call. One finding fixed: the replay path wrote no audit entry while its own comment claimed it mirrored `resolveFPPCommandReplay` (which does write one) — the gap on replay was pre-existing and the gap on the new conflict refusal was introduced by this seam.
- **`fpp.mqtt` credential rework: no code change, and that is the finding.** The owner ruled 2026-08-17 to rework the credential to ADR-039 decision 7's literal form, on the stated premise that the password lives in a 0600 file "rather than carrying it write-only in the PUT payload," so rotation needs filesystem access. That premise did not survive measurement. Verified end to end on a freshly bootstrapped coordinator, isolated port and data dir, driven entirely through `showmeshctl`: zero-to-one, rotate, absent-key-keeps, `--clear-password`, zero-to-one again, all worked with no restart; `GET` reports `passwordSet` only; the plaintext is absent from `showmesh.db` and its WAL, searched in the raw files. All three of decision 7's rules already hold. The only real difference from decision 7's text is that the secret lives in a 0600 file on the data volume rather than inside SQLite, and decision 7's consequence paragraph already says "volume," which the file is on. The distinguishing failure mode was tested directly: with the secret file removed and the revision still recording `passwordSet`, `GET` reports "not set," because the handler reads live presence rather than the revision's own claim — it degrades honestly. Nothing was reworked. One test was added, for the explicit empty-string clear (the one write-surface meaning the existing suite never asserted). The builder stopped rather than minting a schema version to satisfy the brief as written, which is why this was caught rather than shipped. Returned to the owner as Linear SM-59.

**The lesson from this session, and it is about the parallel-session rules rather than about E7.** E7-3 added a refusal to a write path that had previously accepted anything, and the branch's own gates were green: `make check`, `go test -race ./...`, two Opus reviews, and an orchestrator acceptance run against a running coordinator. **`make test-integration` then failed on the first try**, because `test/integration` writes a `show.action` naming `bench-show` and never creates that show. The refusal was correct and the fixture predated it. About a dozen unit tests had been updated with the prerequisite; the integration suite was outside anything a builder is permitted to run, since CLAUDE.md's multi-track rule keeps builders out of it to avoid the Mosquitto container and port collision, so **no gate the builder could execute could have reached it.** That is the standing cost of the rule, and it is why the orchestrator runs that suite before a merge rather than after one. The general form is one this project already knows in a different disguise: when you turn a permissive path into a refusing one, enumerate what becomes unreachable, and test fixtures are part of what becomes unreachable. The fix swept the whole suite rather than the one failing line, found two write sites, and put the prerequisite in a shared `ensureShow` helper in `harness_test.go` so the next fixture author has a precedent to copy rather than a pattern to rediscover.

**And the second half of that story is the opposite error, caught by a control run rather than by an argument.** After the fixture fix, the next integration run failed again, on two different FPP tests, with reasons of the form `fpp.status is paused, want "idle"`. Those look exactly like a real regression in the command confirmation path. They are not. Four runs produced **four disjoint failure sets**, no test failed twice, and the decisive run was `make test-integration` on **unmodified `main`**, which also failed, on a fifth test, with `POST /api/v1/fpp/.../commands: EOF`, meaning the coordinator process died mid-request. The mechanism: `showmesh-bench-fpp-master` is a single shared container holding real playlist state, driven by every worktree's integration run, and the script isolates the Mosquitto container and port but has no equivalent isolation for the bench `fppd`. A concurrent run from another session was directly confirmed in the process table during one of them. **One evening produced both error directions this project warns about**: a genuine regression that could have been dismissed as flake, and contention noise that could have been chased as a regression. The discipline that separated them was not judgement, it was running the same suite on unmodified `main`. Filed as Linear SM-87 with the recommendation to give the bench `fppd` the same per-run isolation Mosquitto already has.

**Addendum, 2026-08-19: three dedicated per-PR reviews, run after this session's seams were already built and gated, found eleven further defects, four of them merge blockers.** They replaced an earlier bundled review that read all three PRs (E7, asset rollback, render idempotency) in one pass; the bundled pass produced six findings, of which only two held up, plus scrambled bookkeeping. The owner's own conclusion, recorded here because it is the reason the per-PR reviews were run at all: reviewing three unrelated PRs in one sitting was itself the mistake. Everything below **corrects and extends** the "Completed" bullets above rather than replacing them; each earlier bullet's review record stands for what it found at the time, not for the last word on that PR.

- **PR #19 (Track E seam E7), four blockers, all fixed:**
  - Action invocation could not pin an action revision, so a Track F cue queued against revision 3 would execute revision 4 if an operator activated it first in between. Idempotency prevented duplication but not meaning. Fixed with an optional `requestedRevision` on the invocation request; the response always states which revision actually ran.
  - Restart and replay could not preserve a truthful result, in four distinct ways: degraded attribution was not persisted, a failed outcome journal still returned a resolved result, reconciliation overwrote a durable confirmed FPP child with `unconfirmed`, and reconciliation only ran once at coordinator startup.
  - MQTT's precise outcome state was discarded, so the same underlying action failure recorded its reason when run through a macro and recorded nothing when triggered by a direct invocation.
  - Idempotency replay compared only the target id and never the command family, so a command from a different family that happened to collide on the same key returned its own unrelated result as a successful replay. Reproduced with `status = 200, want 409`.
  - Three further, non-blocking correctness defects also found in PR #19: a Resolume-only binding check returned `500` when an unrelated FPP inventory lookup failed; both MQTT implementations could report a dispatch that never reached the wire; and comment discipline still carried review history and test narration after three prior cleanup passes on this same code.
- **PR #17 (asset rollback), two blockers, both fixed:** the rollback audit recorded the asset that was restored but not the one it displaced, and the audit timestamp was captured before the bytes finished streaming, so it could predate the actual state change by the entire upload duration and misorder concurrent transitions. A third instance of the same timestamp-before-the-work defect was found by the builder, not by the review: the response's `serverTime` used the same stale value, so a response could report a `createdAt` newer than its own `serverTime`.
- **PR #18 (render idempotency), one blocker, and it corrected the filed issue as much as the code.** The filed fix, "look the idempotency key up before resolving params," was itself insufficient: render dispatch stores resolved wire parameters and never retained the caller's original `sequenceId`, so an early lookup keyed on action and node alone would have let a genuinely different sequence replay as a false success. Trading a false `409` for a false confirmation is worse. Fixed by durably retaining a canonical caller-request identity and checking it before any mutable resolution, keeping the existing UNIQUE insert as the concurrency authority.

**Two owner rulings came out of the PR #19 review, both 2026-08-19.** The empty-string `outcome` broke ADR-020 for any client that is not this project's own: the CLI and UI silently repaired the blank, but an independent v1 client has no such repair and no contract basis for one. It is replaced by an explicit `pending`/`resolved` lifecycle state, with the existing five outcome words reserved for resolved results only. Separately, `show:action:invoke` is ruled umbrella authority rather than conjunctive with the per-integration scopes (`fpp:command`, `resolume:action`); the code already behaved that way, and IDENTIFIER-REGISTER had recorded the opposite, which means the register was describing a security property the code did not actually have.

**A punch-list item closed.** The PR #17 review drove a genuine xLights FSEQ from A to B and back to A through the real coordinator, CLI, Mosquitto, agent, HTTP fetch, rename and inventory, measured end to end at 55.641s. This retires the standing caveat that no real xLights FSEQ had ever been uploaded (carried in this file's Current state block as of 2026-08-17, now stale on that point), and it exercised the exact case the rollback design turns on: A and B sharing one runtime filename. The run was loopback, so the real-network-link half of that caveat is not retired and remains SM-18.

**The lesson this addendum exists to record.** Eleven defects survived four earlier review passes on this same code, and the misses were not random: every one was invisible from a single-request read of a diff. Durability and recovery across a restart, a key namespace shared between command families, a timestamp taken before the work it timestamps, and a stored value that was derived rather than original are all properties of the system over time, not of one call in isolation. The earlier passes read each change as a sequence of individual calls, which is exactly the frame those defects hide from; the dedicated per-PR sessions had room to model the system over time instead. Two of the eleven were caught only because the tests written for them were checked to fail first: reintroducing the exact defect a PR had just fixed left the entire package tree green, and an assertion meant for one boolean was silently satisfied by a different flag. This stands alongside the existing "a test's name is a claim" lesson from Step 3, not as a new one.

**Decisions made:** none rising to a new ADR this session. ADR-028 decision 10 (owner, 2026-08-17, already recorded in the ADR and in `docs/decisions/README.md`) is now implemented by the asset-rollback branch above. No decision was made or superseded regarding `fpp.mqtt`; the owner's 2026-08-17 ruling stands unimplemented pending SM-59. Two further rulings, both owner, both 2026-08-19, recorded in the addendum above: the invocation outcome field gains an explicit `pending`/`resolved` lifecycle state (ADR-020 conformance for third-party clients), and `show:action:invoke` is confirmed umbrella authority over the per-integration scopes, correcting IDENTIFIER-REGISTER rather than the code.

**Questions raised with the owner:** SM-59 (Linear), the `fpp.mqtt` credential finding above — the premise behind the 2026-08-17 ruling does not hold under measurement, and no rework has occurred. Not yet answered.

**Deferred:**

- E8 (the authoring UI for actions and bindings) remains not started; see TRACK-E's own status.
- ADR-029 decision 3 (the raw-protocol escape hatch) remains unbuilt; the E7 review's finding on unknown request-body keys was a guard against the invoke endpoint becoming that hatch by accident, not an implementation of it.
- Nothing in this session, including its addendum, ran against real show hardware, a real Resolume instance, a real FPP player, or a browser. Tracked as SM-80.
- None of the four branches are merged to `main` as of this entry; see the addendum's gate evidence below for the merge candidate's status.

**Verification gates, run this session:**

- Track E seam E7: `make check` exit 0 (builder, foreground, 703 UI tests); `go test -race` on api, config, macro, identity and showmeshctl all exit 0. `make test-integration` run four times by the orchestrator with an isolated Mosquitto container and port. The first run found the real `bench-show` fixture regression above. After the fix, that failure never recurred; the remaining failures were the shared bench `fppd` contention described above and were reproduced on unmodified `main`. **No run of the full suite on this branch was clean end to end, and the reason is the shared bench, not the diff.** Acceptance was additionally driven by the orchestrator against a running coordinator through `showmeshctl` and `curl` (isolated port, fresh data dir, bench `fppd` at :8090); see the specific checks listed above.
- Asset rollback (PR #17): `make check` exit 0 (33 packages); `make test-integration` exit 0, `ok test/integration 291.497s`, zero failures, isolated Mosquitto container and port.
- Render idempotency 409 (PR #18): builder ran build, test, `-race`, and `make check`, all exit 0. Orchestrator ran `make test-integration` exit 0, `ok test/integration 289.371s`, zero failures.
- `fpp.mqtt` credential (branch `track-g/fpp-mqtt-credential`, one test-only commit): `make check` exit 0, run by the orchestrator. `make test-integration` deliberately not run, because the branch changes no production code. Verified end to end through `showmeshctl` against a freshly bootstrapped coordinator as described above.
- **Not run, on any branch this session, before the addendum:** anything against real render hardware, a real Resolume instance, a real FPP player, or the deployed fleet.

**Verification gates, addendum (2026-08-19), run by the orchestrator after the per-PR fixes above:**

- `make check` exit 0 on all three code branches (PR #19/E7, PR #17/asset rollback, PR #18/render idempotency).
- `make test-integration` exit 0, zero failures, on each of the three, isolated Mosquitto container and port: 295.615s (asset rollback), 347.966s (render idempotency), 298.905s (E7).
- The merge candidate, all four branches (E7, asset rollback, render idempotency, and the `fpp.mqtt` test-only branch) merged in simulation: builds clean, generated types self-consistent against `api/openapi.yaml`, full unit suite zero failures. Its `make test-integration` run was still in flight at the time of writing; **no result is recorded for it here.**
- **Nothing in the addendum ran on real show hardware either**: no Arena, no real FPP player, no browser. Tracked as SM-80.

---

## 2026-08-18 (Track C seams C5 and C8: live LTC generation and the generic remote-output mock)

**Goal:** ship C5 (LTC generated live by a supervised external process, program/LTC channel split) and C8 (the generic synchronized-remote-output mock), closing Track C's eleven-seam deliverable list on `track-c/audio-node`.

**Completed:**

- **C5** (`f7743c5`): LTC generated live by a supervised external `libltc`-based process (owner ruling, Linear SM-69), frame rate a closed vocabulary of 24/25/29.97/30 (Linear SM-83), non-drop shipped explicitly at every rate with the reason recorded in the configuration field itself because RES-001 leaves Resolume's drop-frame expectation unresearched, generator liveness observed from a heartbeat emitted after the current attempt started rather than from OS process existence, program on channels 1–2 and LTC on a discrete channel 3 (`internal/agent/audio/ltc.go`), and the start offset recorded as the generating half of RES-001 §54's per-clip Offset convention (default in `audio.settings`, per-session override in the apply payload). Still no audio engine: the generator's output reaches a fake pipeline and nothing here has produced timecode on a wire.
- **C8** (`cb8a45a`): the `AUDIO-ENGINE.md` §8.1 boundary against a deterministic fake (`internal/agent/audio/remoteoutput/`), generic — no product named anywhere. Provisioning and playout are separate interfaces so a playout-only holder cannot call `Provision` (a compile error, not a runtime check). The six-member evidence vocabulary has no `ready`. Unknown capability support is refused identically to unsupported. Required coverage needs every content hash, so one verified item beside one unverified item in a two-item playlist stays unsatisfied. Passing the mock proves ShowMesh's side of the boundary and nothing else; RES-016 stays L0.

**Decisions made:** none new; C5 implements the owner's prior rulings (Linear SM-69, SM-83). No ADR is superseded or added by this session.

**Questions raised with the owner:** none this session.

**Deferred:** C0b (per-device commissioning) — cannot start until an interface is selected. The Operator UI controls for `audio.settings`/`audio.node`/telemetry (Linear SM-73). At this session's close, the real pipeline-control backend and owner decisions were recorded under Linear SM-68, SM-70, SM-71, SM-72, SM-78, and SM-84. **Current correction:** go-gst is selected and SM-68 now owns implementation; SM-70, SM-78, and SM-83 are resolved; SM-84 remains open for package-shape reconciliation.

**Verification gates.** On `f7743c5` (C5): `go build ./...` exit 0; `go test -race ./...` exit 0; `make check` exit 0; `make test-integration` exit 0, `ok github.com/showmeshsystems/showmesh/test/integration 320.719s`, **75 tests**, broker isolated. On `cb8a45a` (C8): `go build ./...` exit 0; `go test -race ./...` exit 0; `make check` exit 0 (run by the builder); `make test-integration` exit 0, `ok github.com/showmeshsystems/showmesh/test/integration 300.739s`, **75 tests**, broker isolated, run by the orchestrator. **NOTHING HAS PRODUCED SOUND**: both seams remain built against the fake engine, and no audio hardware, interface, or real show has been touched by either.

Full record: [TRACK-C-audio-node.md](TRACK-C-audio-node.md) ("C5, INCOMPLETE", "C8, scaffolded 2026-08-18", and "Track C, end state"), and the two commit messages (`git show f7743c5`, `git show cb8a45a`).

---

## 2026-08-18 (Track C seams C6 and C7: session telemetry, fault containment, and the follow-up fix)

**Goal:** ship session telemetry, readiness, and command outcomes (C6) and failure containment plus manual recovery (C7) on `track-c/audio-node`, built together because C7's faults are only observable through C6's evidence.

**Completed:** all recorded in [TRACK-C-audio-node.md](TRACK-C-audio-node.md)'s "C6 and C7, complete 2026-08-18" section.

- **`9e613d7`:** eighteen `audio_session.*` signals under the reserved `audio_session` resource kind; one new node-level signal, `node.audio.clock.alignment` (the twelfth `node.audio.*` signal), which reports `not_collected` with a reason always — nothing in this seam measures program-to-LTC alignment, and `TestClockAlignmentAlwaysNotCollected` fails if the signal is ever made to look measured; six named fault classes (plus `none` and `other`) that never collapse into `stopped` or into each other, clearing only on a successful `prepare` since that is the one choke point every `prepare`/`start`/`advance`/restore-time revalidation passes through (`TestFaultClearsOnlyOnRevalidation`, `TestRestartRevalidatesRatherThanBlindlyCarryingAFault`); and the manual recovery procedure at [AUDIO-ENGINE.md §11.4](../architecture/AUDIO-ENGINE.md), required by ADR-019's removal of automatic fallback. Two defects fixed beyond the seam's own stated scope, both in `internal/agent/audio/mix.go`: the fade-completion read's error path was previously unclassified (a real backend erroring there produced no fault); and fade completion compared reported gain to target with exact float equality, which a real ramp backend would miss by floating-point error (`0.19999999999999998` vs. a `0.2` target) and report `unconfirmable` forever — now a `1e-6`-tolerance comparison, mutation-verified by `TestFadeCompletionToleratesFloatingPointDrift`.
- **`84c4865`:** a single-media session (no playlist) never completed — `advanceLocked` refused unconditionally with no playlist, and the natural-completion watcher calls that same method, so a finished single-asset session reported `state=playing` forever at its full-duration position, measured unchanged for 25+ seconds; fixed so an unforced advance completes a single-media session the way a playlist running off its end with `RepeatNone` does (`TestNaturalCompletionOfASingleMediaSession`). A content-hash mismatch had been classified as `media_disappeared`; it is now its own fault, `media_mismatch` (`TestMediaMismatchFaultDistinctFromDisappeared`), since the asset being absent and the asset being present-with-wrong-content send an operator to different places — AUDIO-ENGINE.md §11.4 updated accordingly. Two defects in the broker-loss integration test itself: commands dispatched before the agent's subscribe completed (dropped, not delayed — every other test in the package calls the documented warm-up barrier first, this one hadn't), and the test's own observer had no reconnect after the broker container restarted.

**Review findings:** the C6/C7 defects above were found by the builder chasing a reproducibly-failing new integration test, not by a separate review pass. Two new LESSONS.md entries: "A test must exercise the ordinary case, not only the elaborate one" and "A defect that only a real backend can produce, hidden by a fake that is too clean."

**Decisions made:** none rising to an ADR this session. `media_mismatch` is a new fault-vocabulary member, not a durable architectural constraint, and is recorded in `pkg/audio/fault.go` and AUDIO-ENGINE.md §11.4 rather than a new ADR.

**Questions raised with the owner:** none new in this entry. Linear SM-68 (how the agent controls a running GStreamer pipeline) remains open and is what every seam here is written against a fake in place of. SM-69 and SM-83 were answered on 2026-08-18 and unblock C5.

**Deferred, and recorded plainly as owed in TRACK-C-audio-node.md:**

- C5 and C8 remain unbuilt. C5's own blocker was cleared by the owner's SM-69 and SM-83 rulings; a real pipeline backend for every seam still waits on SM-68.
- No audio hardware exists in this loop; no interface is selected; no drift or alignment measurement has been made over a real show.
- Every fault class is exercised only by injecting the corresponding sentinel error into the fake; none has been triggered by a real device or a real decode/route failure.
- No Operator UI control exists for the new telemetry or fault surfaces.

**Verification gates:** the orchestrator ran the full gate suite against `84c4865` (C6/C7 plus the follow-up fixes, current branch HEAD): `go build ./...` exit 0; `go test -race ./...` exit 0; `make check` exit 0; `make test-integration` exit 0, **75 tests**, `ok github.com/showmeshsystems/showmesh/test/integration 309.808s`, broker isolated to its own container and port. **Caveat:** an earlier `make check` on the same tree failed at `TestFollowMacroRunNeverIdlesOutWhileTheCoordinatorKeepsAnswering` in `cmd/showmeshctl`, a package Track C never touched; it passed 5 of 5 in isolation, with failure text `"no update on run run-1 in 50ms"` while a 78-second suite ran alongside it — consistent with this project's documented shared-host load sensitivity for `make test-integration`, not a Track C defect. Tracked as **Linear SM-97**; the subsequent `make check` on a quiet machine passed clean. Reported here as a load-sensitive pre-existing test, not ignored and not attributed to Track C. **Not proven and not claimed**: no audio hardware, no interface selected, no drift or alignment measurement over a real show, no working audio engine (Linear SM-68 remains open).

**Cross-track note, not Track C work:** Track F reported that their show-launch barrier was unbounded — a barrier cue that never resolves means the show never launches — and that the frozen single-media session found and fixed above (`state=playing` forever, position pinned at full duration) is exactly the adapter behaviour that would have triggered it. That barrier's unboundedness is Track F's own defect, and Track F is fixing it; it is recorded here only because Track C's fix removed the one trigger this session's evidence can speak to, not because Track C owns or has verified the barrier fix itself.

---

## 2026-08-18 (Track C seams C2 and C3: the media probe and the session layer, against a fake engine)

**Goal:** ship asset resolution and the audio media probe (C2) and the authoritative playback session layer (C3) on `track-c/audio-node`.

**Completed at the isolated-seam level:** all recorded in [TRACK-C-audio-node.md](TRACK-C-audio-node.md)'s "C2, scaffolded 2026-08-18" and "C3, scaffolded 2026-08-18" sections. These are not operational-completion claims.

- **C2** (`93ff42c`): `audio.media.probe`, a six-outcome fault vocabulary (`missing`, `hash_mismatch`, `undecodable`, `unsupported_format`, `duration_unknown`, `ready`, with `unknown` kept separate and explicitly not a fault), playlist readiness covering every pinned item, metadata sourced from `gst-discoverer-1.0` with a bounded decode still gating decodability (a discoverer success never overrides the decode verdict), and provenance recorded on every result per ADR-011.
- **C3** (`0b307b7`): the session state machine, revision and idempotency handling with restore-across-restart, playlist advancement with both crash sides persisted before the engine is told, coordinator dispatch for nine `audio.session.*` operations behind the `audio:command` scope, `showmeshctl audio session`, and schema v9. **C3 ships no audio engine.** It is built against a small `Engine` interface with a fake behind it: `Available()` is false everywhere, every outcome except the session layer's own `refused`/`failed` is forced to `unconfirmable`, no playback capability is advertised, and tests assert both. **Current correction:** the pipeline-control decision is now go-gst; this remains true until SM-68 implements and production-wires that backend.

**Review findings:** C3's `api/openapi.yaml` audit (writing entries for the nine previously-undocumented endpoints) found two real defects, both fixed on `0b307b7`: an idempotency replay answered without checking the existing command's action and params actually matched, and a replay response reading the outcome from the generic `commands` table rather than the session-specific outcome actually dispatched. The same missing action/params check is still open on render dispatch (**Linear SM-60**). New LESSONS.md entry: "Describing a contract accurately is a way of auditing behaviour."

**Decisions made:** none rising to an ADR this session. At this session's close, the pipeline-control question (Linear SM-68) remained with the owner. **Current correction:** go-gst has since been selected; SM-68 is an implementation issue, not a pending decision.

**Questions raised with the owner:** none new. At this session's close, Linear SM-68 (pipeline control backend) and SM-60 (render dispatch idempotency check) were open. **Current correction:** SM-68's backend choice is resolved as go-gst, while its implementation remains open.

**Deferred, and recorded plainly as owed in TRACK-C-audio-node.md:**

- C4 through C8 remain unbuilt. C4 (program mix and Resting Mode primitives) needs a real engine and is blocked on Linear SM-68.
- No audio hardware exists in this loop; no interface is selected.
- No drift measurement has been made over a real show.
- No broker-plus-real-agent integration test exercises the session dispatch path specifically — the 74 integration tests passing on both `93ff42c` and `0b307b7` are the pre-existing suite; C3 added no new integration test to it.
- No Operator UI control exists for the audio session endpoints C3 added.

**Verification gates:** on `93ff42c` (C2): `go build ./...` exit 0; `go test -race ./...` exit 0; `make check` exit 0; `make test-integration` exit 0, 74 tests, `ok github.com/showmeshsystems/showmesh/test/integration 290.726s`. On `0b307b7` (C3, current branch HEAD): `go build ./...` exit 0; `go test -race ./...` exit 0 across 36 packages; `make check` exit 0; `make test-integration` exit 0, 74 tests, `ok github.com/showmeshsystems/showmesh/test/integration 290.879s`, first run, broker isolated to its own container and port. All four gates on both trees were run by the orchestrator. Additionally, the orchestrator personally measured, in a Debian container with real GStreamer 1.26.2, a ten-minute FLAC probed two ways: full decode to a temp PCM file, 658 ms and 110 MB written; `gst-discoverer-1.0`, 11 ms, nothing written, `Duration: 0:10:00.000000000` reported exactly. Folded into [RES-007](../research/RES-007-audio-node-architecture.md)'s existing L2-for-graph-behaviour finding as a new C2 subsection; no hardware- or device-dependent question in RES-007 moved off L0. **Not proven and not claimed**: no audio hardware, no interface selected, no drift measurement over a real show, no working audio engine, and no broker-plus-real-agent integration test of the session dispatch path specifically. **Current correction:** go-gst is selected, but SM-68 has not implemented or production-wired it.

---

## 2026-08-18 (Track C seams C1a and C1b: audio discovery, reporting, configuration, CLI)

**Goal:** ship probe-evidence-based audio capability discovery and advertisement (C1a) and the retained node audio report, the `nodeaudio` collector, and the two Track C configuration kinds with full API and `showmeshctl` coverage (C1b), on `track-c/audio-node`.

**Completed:** all recorded in [TRACK-C-audio-node.md](TRACK-C-audio-node.md)'s "C1a and C1b, complete 2026-08-18" section — probe-evidence-based `audio.engine`/`audio.output.local`/`audio.output.ltc` advertisement; the retained `showmesh/nodes/<node-id>/observed/audio` report; the `nodeaudio` collector (source id `node-audio`, eleven signals under the `node` resource kind); the `audio.settings` singleton and `audio.node` per-node configuration kinds, each with API paths and `showmeshctl` verbs; and placement refusal (`config.ValidateAudioNodePlacement`) that reads live probe evidence so a node cannot be declared as carrying LTC on a route it never advertised. Commit `597e967`.

**Review findings:** thirteen on the combined diff; three changed behaviour and are recorded in full in TRACK-C-audio-node.md and in two new LESSONS.md entries ("A diagnostic that exercises a real output is itself show-affecting" and "A setting that reached the store and stopped"). In outline: the capability probe built an audible tone (`audiotestsrc wave=sine`, default volume 0.8) into a fifteen-second periodic re-probe loop, fixed to a silent, guarded, run-once-at-startup probe; a hardcoded `"undeclared"` clock domain was stamped into agent evidence while `audio.node` (built to supply the real value) had no reader anywhere, fixed by having the coordinator emit both clock-domain signals from its own store instead; and an unconstrained LTC probe reflected whatever the sink negotiated by default rather than probing explicitly at the channel count that matters, which would have permanently refused placement on hardware that plainly qualifies. Ten smaller findings, also fixed, are listed in TRACK-C-audio-node.md.

**Decisions made:** none rising to an ADR this session.

**Questions raised with the owner:** none new this session; the three queued from the prior session (LTC sample source, linear-vs-dB operator-facing gain, whether the audio node's image may install packages) remain open in `docs/private/DECISION-QUEUE.md`.

**Deferred, and recorded plainly as owed in TRACK-C-audio-node.md:**

- No Operator UI control exists for `audio.settings` or `audio.node` — an ADR-039 parity gap neither of ADR-039's own enforcement tests can catch (they cover the `SHOWMESH_*` environment boundary and `api/openapi.yaml`'s non-`GET` paths, not the UI).
- `audio.settings`'s four fields (drift-ignore threshold, default fade curve/duration, default background gain ceiling) have no consumer; nothing reads them until the C3/C4 session engine exists.
- No configuration kind in this codebase can be deleted, so a mis-declared or decommissioned node's `audio.node` object cannot be removed. Queued for the owner.
- `audio.node` names a route (`programRoute`/`ltcRoute`) but not which channel within a route carries LTC. Queued for the owner.
- C2 through C8 remain unbuilt; no engine exists and the pipeline-control decision is open with the owner.

**Verification gates:** `go build ./...` exit 0; `make check` exit 0; `make test-integration` exit 0, 74 tests passing, `ok github.com/showmeshsystems/showmesh/test/integration 288.948s`, first run, no retry needed, run with the broker isolated to its own container name and port — all run by the orchestrator on the committed tree `597e967`. `go test -race ./...` exit 0 was run by the builder on the same tree, not independently re-run by the orchestrator this session. Additionally, the orchestrator personally ran two measurements inside a Linux container with real GStreamer and ALSA (image: golang trixie plus `gstreamer1.0-{tools,plugins-base,plugins-good,alsa}`): `TestProbeOutputAgainstRealNullDevice` passes against the real pipeline and fails with `"Channels = 0, want at least 1"` / `"Rate = 0, want a positive negotiated rate"` when `ProbeOutput` is mutated to return the requested values instead of the negotiated ones; and the fixed probe pipeline measured peak absolute sample 0 across 51,200 frames (1.07 s at 48 kHz) against the pre-fix pipeline's peak absolute sample 26,213 (roughly -2 dBFS). Both measurements are folded into [RES-007](../research/RES-007-audio-node-architecture.md)'s existing L2-for-graph-behaviour finding as a new subsection; **no hardware- or device-dependent question in RES-007 moved off L0** — the mirror problem, physical channel independence, real-device alignment, drift over a real show, hot-plug, and sample-rate change are all untouched, because both measurements are on a null device and a captured file, never a physical interface. **Not proven and not claimed**: no audio hardware, no interface selected, no real show, and no engine. **Current correction:** the pipeline-control decision is go-gst; SM-68's implementation and production wiring remain open.

---

## 2026-08-18 (Track C seams C0a-1 and C0a-2: the device-independent GStreamer bench and the pinned audio session contract)

**Goal:** answer RES-007's first bench item — can agent-supervised GStreamer deliver click-free ducking, gapless-in-graph playback, multichannel interleave, and LTC generated inside the pipeline and sample-aligned to program, measured rather than assumed — before any engine code is written against the answer; and separately pin `pkg/audio`'s session command contract so Track F's F5 seam has something stable to bind to.

**Completed:**

- **C0a-1**, `bench/audio-node/`: a Debian 13.6 / GStreamer 1.26.2 container bench, seven runs (R1–R7). Full capture record: [docs/bench/TRACK-C-AUDIO-BENCH.md](../bench/TRACK-C-AUDIO-BENCH.md). The run that could have come back negative did, in part: no installed GStreamer plugin generates LTC audio, and the working approach is a pre-rendered file from an external `libltc`-based generator (`bench/audio-node/ltcgen.c`) played back as an ordinary source in the same pipeline as program. Measured alignment: 1-sample baseline/restart offset, 2-sample track-change offset, exact-zero seek error across three targets, exact-zero program-channel crosstalk with a live tone on the LTC channel. `gst-device-monitor-1.0` is not present in this Debian 13 package set. Evidence folded into [RES-007](../research/RES-007-audio-node-architecture.md), whose evidence section moved from "no evidence collected" to a recorded L2-for-graph-behaviour split.
- **C0a-2**, `pkg/audio/`: the vocabularies (`SourceRole`, `State`, `RepeatMode`, `ItemTransition`, `MixPolicy`, `ResumePolicy`, `FadeCurve`), identity and revision rules (`SessionID`, `InvocationID`, `Revision`, `RevisionState`'s anti-rewind and idempotent-replay guarantees, `MediaRef` identity per ADR-028), the fifteen reserved operation names, the tri-state `Field[T]` write rule, and outcome reporting (`Outcome`, `OutcomeResult`). Types only — no GStreamer, no MQTT, no HTTP, no import of anything under `internal/`. Full contract recorded in [TRACK-C-audio-node.md](TRACK-C-audio-node.md).

**Decisions made:** none rising to an ADR this session.

**Questions raised with the owner:** none this session.

**Review findings on C0a-2, folded before this entry:** the tri-state `Field[T]`'s decode side was correct and its encode side emitted JSON `null` for an unmentioned field, so an `audio.session.apply` meant to raise gain would have wiped the pinned playlist, ceiling, mix policy, and output set and reported success — the SHOWMESH_FPP_ENDPOINTS defect shape, found this time inside the type written to stop it recurring; `MarshalJSON` now errors on an unset field instead. `RevisionState` had no rehydration path, so a restart reset the anti-rewind guarantee to zero in exactly the recovery case Track F is meant to rely on; `RestoreRevisionState` now rebuilds it from persisted state. `ApplyCeiling` was fully tested and called by nothing, leaving the gain ceiling decorative; `ApplyRequest.Merge` now calls it and reports the clamp outcome. Nothing enforced AUDIO-ENGINE §3's rule that a session source is either one asset or one playlist, never both; `SessionDesiredState.Validate` now refuses both being set. All four, plus a windowed-envelope fade-verification finding and a `GstController` binding-method finding from C0a-1, are in [LESSONS.md](LESSONS.md).

**Deferred:**

- C0b (per-device commissioning) stays owner hardware work on `docs/private/PUNCH-LIST.md`. No interface is selected.
- Track C seams C1 through C8 are unbuilt. Three things the bench hands them, recorded in [TRACK-C-audio-node.md](TRACK-C-audio-node.md): C1's capability discovery cannot call `gst-device-monitor-1.0` on this package set; C4's fade-completion verification needs a windowed envelope step rather than a raw sample delta; a controller driving a gain property needs `DirectControlBinding.new_absolute`, not `new()`.
- Track F's F5 seam, and any real Track F integration against `pkg/audio`, is separate work; F1–F3 may keep using fakes until the engine seams past C0a exist.
- Merge of `track-c/audio-node` to `main` is a separate session.

**Verification gates**, run by the orchestrating session on the settled tree: `go build ./...` exit 0; `go test -race ./...` exit 0, 34 packages, zero failures; `make check` exit 0. **`make test-integration` was not run** — neither seam touches the broker, the coordinator, or the agent. **Nothing ran on any audio hardware.** No claim in this entry, in [TRACK-C-audio-node.md](TRACK-C-audio-node.md), or in [RES-007](../research/RES-007-audio-node-architecture.md) rests on hardware evidence that was not captured.

---

## 2026-08-17 (Track B PR #14: three external-review findings fixed and folded on `track-b/integration`)

**Goal:** fold the three findings from an external review of PR #14 (`track-b/integration`) back into the branch, and re-run the gates the review specified.

**Completed:**

- **`IdleOutputDiagnostic` no longer draws two greys.** The prior implementation satisfied "generated, never frozen" literally but minimally: a uniform field alternating between two grey values at 0.5 Hz reads as a plausible frozen picture on a dark wall. Replaced with a vertical bar swept across a constant non-black background. Position derives from the tick's wall-clock time rather than an incrementing counter, so the bar is itself a clock: a stalled writer produces a stalled bar rather than one that resumes smoothly and hides the gap. Drawing is erase-and-redraw (cost proportional to bar width times height, independent of surface width) rather than a full-buffer rewrite, which at a 1080p-equivalent matrix would be roughly 6.2 MB per frame and 249 MB/s at 40 fps spent on an idle screen, against RES-004's roughly 14% spare on one thread. The ADR-040 boundary (ShowMesh may extract/generate, GStreamer owns frames) is argued in the code comment: every byte written is one of two constants at a computed offset, a fill rather than a render, with no content byte read, scaled, or blended. Two tests were added and mutation-verified by the orchestrator independently of the builder: the buffer changes between ticks, and the bar advances by exactly the expected number of columns between two known time samples.
- **The Operator UI's O(M) client-side fan-out is gone.** `RenderSurfacePanel` listed `show.surface` summaries then issued one detail fetch per row purely to filter by node. Replaced with a server-side `?node=` filter on the existing list endpoint (the review's preferred Shape A, consistent with ADR-014's rule against one-off endpoints) — the per-row calls are removed, not reduced. A `?node=` filter passed to a config kind with no node concept is refused with a problem naming the kind, never silently ignored, because a quietly dropped filter would let a client act on a set it did not ask for.
- **`render_kill_test.go`'s comment no longer claims a guarantee it doesn't need.** The prior comment argued that a 100 ms report interval structurally guarantees the transient `restarting` state lands in a report — sound, but attached to the wrong thing, since the test's actual verdict is steady state (`restart_count >= 1` plus the surface returning to `running` on evidence post-dating the kill). The comment now scopes the structural claim to the transient indicator and states what actually decides pass/fail.
- **The 100 ms report interval is kept, and the stated reasoning for keeping it was corrected.** The review proposed 500 ms and characterized 1:1 sampling as a coin flip. That framing was off: a window of length T sampled every T is pigeonhole-guaranteed to be caught by a clean periodic ticker, so the real objection is zero jitter margin, not a coin flip. Measured: 30 runs at 500 ms all passed, including under synthetic CPU load. 100 ms is kept for jitter margin, and the comment now says so rather than asserting correctness was ever at stake.

**Decisions made:** none rising to an ADR; all three findings and the interval reasoning are recorded above and in the code comments they correct, not restated elsewhere.

**Questions raised with the owner:** none this session.

**A measurement worth recording as a lesson.** The 20-run stability check the review asked for was run twice; the first run's result was wrong because of how it was run, not what it measured. First attempt: 5 of 20 passed, all five failures traced to shared-host infrastructure (a builder's Mosquitto container still bound to the port the loop used, host load average 62 from concurrent agents) — `port is already allocated`, a process killed externally, a container vanishing mid-run. Zero assertion failures, zero transient-wait timeouts. Second attempt, after removing stray containers, waiting for load to fall, and using an isolated port: 20 of 20 passed. The generalizable point runs in both directions: earlier the same day a builder attributed a real regression to shared-host flake, and here the orchestrator nearly attributed healthy behavior to a flaky test. The discipline is the same either way — isolate the container name and port, remove leftovers, re-run, and read *why* each failure happened rather than counting them. A failure that moves between runs is a tell, not a verdict.

**Deferred:**

- Nothing has run on real render hardware or against a real FPP player driving a wall; Track B's acceptance criteria 2 and 6 remain open, and criterion 1's Operator UI half remains unverified in a browser. These stay on `docs/private/PUNCH-LIST.md`.
- `render.settings.restartPolicy` remains configurable and ignored: it is Supervisor-scoped rather than surface-scoped and needs its own distribution mechanism. Owner decision, not made this session.
- The FSEQ's own step time is still never reconciled against the surface's configured `frameRate`. Owner decision (refuse, or trust the file), not made this session.
- The merge to `main` and the Track G rebase are a separate session; this branch is deliberately not rebased here.
- [TRACK-B-RENDER-NODE.md](../bench/TRACK-B-RENDER-NODE.md) was written this session: the procedure for the real-hardware render bench that closes the two open acceptance criteria above.

**Verification gates**, run by the orchestrating session on the folded tree, in the order the review specified: `go build ./...` exit 0; `go test -race ./...` exit 0, 33 packages, zero failures; `make check` exit 0; `make test-integration` exit 0, `ok github.com/showmeshsystems/showmesh/test/integration 289.322s`, zero failures; plus the isolated 20-run stability check on the kill test, second attempt: 20/20. **Not run:** anything against real render hardware, a real FPP player, or a real Resolume/wall. No claim in this entry rests on hardware evidence that was not captured.

---

## 2026-08-17 (Track B: pipeline supervision, FSEQ extraction, NDI output, capability advertisement — built and gated, not yet merged)

**Goal:** build the render node past B0's transport spike and B1's stub agent: real GStreamer pipeline supervision, MultiSync-driven FSEQ extraction, NDI output, and capability advertisement, per [TRACK-B-BUILD-CONTRACT.md](TRACK-B-BUILD-CONTRACT.md) and [ADR-040](../decisions/ADR-040-renderer-extracts-channels-gstreamer-owns-frames.md).

**Completed:** seams B2 (`internal/agent/pipeline`, the `Supervisor`, bounded-backoff restart, `render.surface.apply|clear`, `render.pipeline.restart`), B2b (coordinator dispatch endpoints, `render:command` scope, `showmeshctl render status|apply|clear|restart`, Operator UI render controls and dashboard attention items, an end-to-end integration test against a real agent), B2c (`render.settings`, store-backed and revisioned per ADR-039, applying without a restart per ADR-036), B3 (`pkg/fseq`, a pure-Go FSEQ v2 reader; the agent's own MultiSync listener and `Timeline`; the frame writer extracting the surface's channel range from the local FSEQ at the timeline's reported frame and writing it to the pipeline's stdin), B4 (the NDI sink stage, `render.transport.probe` driving a real state transition rather than trusting element presence, `showmeshctl render transport`), and B5 (real capability detection replacing `SHOWMESH_NODE_CAPABILITIES` as the only source, `render.surface` and `transport.ndi.send` advertised independently and only from evidence). [RES-017](../research/RES-017-fseq-format.md) (the FSEQ v2 format, researched from real per-target files) and [ADR-040](../decisions/ADR-040-renderer-extracts-channels-gstreamer-owns-frames.md) (the ADR-007 per-frame boundary, narrowed to name FSEQ extraction as ShowMesh-owned and everything past it as GStreamer's) were both drafted this track and accepted by the owner 2026-08-17. All work is on `track-b/integration` at `b1789ac` and has not been folded to `main`.

**Decisions made:** ADR-040 (owner, 2026-08-17), narrowing ADR-007 to say ShowMesh may open, parse, and extract from the FSEQ, and must not touch a frame past that point. Ruling 3's idle-output default (`black`) confirmed by the owner 2026-08-17 with one refinement: `diagnostic` must be generated content, never a held frame, because a still picture on a house is indistinguishable from a crashed renderer, which is the exact failure `diagnostic` exists to surface. Both recorded in the build contract and in ADR-040 rather than restated here.

**Full-track review, after every seam's own `make check` and `make test-integration` were already green, found 21 findings plus 2 more in a `pkg/fseq`-focused addendum.** All 23 are fixed at `b1789ac`. The reviewer's own framing: *every mechanism this track built to prove a frame reached the wall reports success, or a plausible zero, in the exact case where it did not.*

The two worst:

- **Nothing reported whether a surface was drawing content or holding idle black.** With the MultiSync listener unable to bind UDP 32320, the timeline correctly stayed `unknown`, which the build contract's ruling 3 correctly routes to the idle output (`black` by default) — that part worked as specified. What was missing is that the node's own render report carried no signal distinguishing that case from real playback: `pipelineState: running`, frames climbing at 40/s, zero late, zero dropped, rate 40.0, identical in every field to a surface actually rendering the show. A green dashboard and a black wall were indistinguishable from the coordinator's evidence, all night. The build contract itself warns about exactly this shape of failure (ruling 5: "the process is up" is not "frames are arriving somewhere") and the shipped code produced precisely that gap on the timeline side rather than the pipeline-liveness side the contract's own example names.
- **The fast-failure lockout meant to catch a crash-looping pipeline was dead code.** It reset `consecutiveFailures` on the stdout string `"Setting pipeline to PLAYING"`, which `gst-launch` prints *before* attempting the state change, not after. Reproduced by hand on this machine against real `gst-launch-1.0`: the marker prints, the pipeline errors roughly 70 ms later, and the process exits 1 — so a pipeline that fails identically and immediately on every restart printed the marker every time and `consecutiveFailures` never left zero. Fixed by keying the reset to `"New clock:"`, which only appears after a successful transition, verified against both a succeeding and a forced-failing real pipeline.

A third, more severe class from the `pkg/fseq` addendum: **a corrupt FSEQ could OOM-kill the agent.** A `uint32` underflow in the block table (`firstFrame` never validated against `frameCount`) wrapped on a bad entry, and the decode-size bound takes the max across all blocks, so one corrupt entry poisoned the whole file's bound — a file whose correct bound is the 64 MiB floor produced a computed zstd memory limit of 9,665,488,683,008 bytes, and `Open` succeeded regardless. This is reachable by corruption alone, not only malice, and it sits on the boot-resume path that exists precisely for when no coordinator is reachable to supply a fresh file. Compounding it, the pre-decode size check read only the first zstd frame of a block while `DecodeAll` loops over every frame in it, and an existing test asserted the check was correct while only ever constructing single-frame blocks.

**Also fixed**, recorded here rather than restated in TRACK-B (link, don't restate): `render.surface.apply` could confirm off the pipeline it was in the process of killing; `framesRate` froze at its last good value forever once frames stopped, rather than reporting the staleness; the late/dropped counters never used the tick time they were handed, so they could not see missed ticks; `SetStepTime` was never called in production despite a comment claiming it was, so the timeline ran permanently at the 25 ms default regardless of the FSEQ's own step time; a failed boot resume reported nothing at all; a rejected `apply` overwrote the last known-good persisted assignment before validating the new one; the coordinator discarded the node's own evidence timestamp and substituted its own receipt time (the fourth time this project has made that specific ADR-011 mistake); six error paths dispatched `"params": null` and reported a coordinator store failure as if the node had rejected the command; capability advertisement claimed pixel formats the renderer refuses, and a large-enough claim could consume the node's entire advertisement budget so it published no hello at all and vanished from inventory; `render.transport.probe` was implemented and wired to nothing that could call it before this review.

**Questions raised with the owner:** two, both 2026-08-17, both answered and recorded above and in ADR-040/the build contract rather than here — the ADR-007 boundary (ADR-040) and the idle-output diagnostic-mode refinement (ruling 3).

**Deferred:** the two acceptance criteria that need real hardware — see Current state above and TRACK-B's own status. Recovery behavior (sender/receiver surviving each other's restart) stays unverified; B0's spike run 5 never ran and nothing in this session ran it either.

**Verification gates.** Run by the orchestrator personally on the final commit `b1789ac`: `go build ./...` exit 0; `go test -race ./...` exit 0, 33 packages, zero failures; `make check` exit 0; `make test-integration` exit 0, `ok github.com/showmeshsystems/showmesh/test/integration 274.218s`, zero failures. **Not run:** anything against real render hardware, a real FPP player, or a real Resolume/wall. No claim in this entry rests on hardware evidence that was not captured.

**One lesson beyond the pattern above, worth carrying past this track:** three of the twenty-three findings lived in the seam between two individually-correct, individually-green changes rather than in either change alone — a fix for a two-node surface-id collision removed the property that made clear-confirmation work, which a review had verified as safe roughly an hour earlier; a test assertion that was correct when written became wrong once a legitimately-`not_collected` signal was added later; and a correct `ObservedAt` fence was sound only because of an invariant a different, concurrent seam was violating. See [LESSONS.md](LESSONS.md) for this and three more that generalize past Track B.

---

## 2026-08-16 (B0, the NDI transport spike, run on the owner's bench and passed)

**Goal:** fold the owner's overnight NDI spike result into the record, and establish what it does and does not license.

**Completed:** documentation only, no code. The spike itself was owner bench work.

The measurement: **982,100 frames rendered, 0 dropped, 0 late, 0 errors, `current: 40.00 average: 40.00`, over 6 h 49 min continuous**, ending 23:32 on 2026-08-16 and still clean when stopped. Renderer node a Dell OptiPlex Micro 7050 (Core i7, 16 GB, 256 GB M.2) on bare-metal Debian 13, canvas 1920x1080 UYVY at 40 fps, wired Ethernet to the core switch on a UniFi fabric with NDI enabled, GStreamer NDI plugin compiled from `gst-plugins-rs` on the node. **Two receivers attached for the duration**, Resolume Arena displaying and NDI Video Monitor on a second machine, neither reporting a drop or an error.

Records updated: [RES-006](../research/RES-006-linux-ndi-support.md) (open item 1 discharged, status to L2 for the amd64 sender, packaging check answered, two new open items), [RES-005](../research/RES-005-ndi-vs-hdmi-transport.md) (L2 for single-surface wired NDI stability and pacing, explicit list of criteria still L0), [RES-004](../research/RES-004-virtual-matrix-renderer-performance.md) (stays L0, with the reason stated), the [research tracker](../research/README.md), [Track B](TRACK-B-nodes-and-projection.md) (B0 marked done, B4 unblocked), and the punch list.

**Decisions made.** Two, both the owner's, both 2026-08-16.

**The NDI plugin is compiled from source and that is accepted for day-0.** The Debian 13 packaging check the spike doc demanded was run and returned no: no usable packaged element could be located, and the source build was four steps. The downsides are understood and accepted (a cargo toolchain on the node, a `.so` with no distribution provenance, a rebuild to redo between seasons); the mitigation is a scripted build. **Node build mechanics are owner work outside the build sessions.** This spends one of the three arguments RES-006 used to prefer Debian over RHEL-family, since ShowMesh now owns that cargo build anyway; the two structural arguments (FPP is Debian-based, Raspberry Pi OS is Debian) are untouched and are why Debian stands.

**1920x1080 is recorded as a tested dimension, not a ceiling.** Day-0 intent is roughly one 1080p-equivalent surface per node across three nodes, portrait 1080x1920 in practice at the same pixel count, which is about a 1.5x pixel increase over last season. RES-004's treatment of pixel count as a test parameter is unchanged, and hardware determines what a given show can run.

**Questions raised with the owner:** four, and the fourth turned out to matter more than the three that prompted it.

Three were about whether the result meant what it looked like. Canvas dimensions, because 40 fps means nothing without the pixel count. Whether the sink ran `sync=true`, because with QoS disabled `dropped: 0` is structurally zero rather than measured. And whether Resolume was actually attached, because an NDI sender runs perfectly happily with nobody listening. Answers: 1920x1080, yes, and yes plus a second independent receiver.

The fourth was CPU utilisation, asked because RES-004's renderer has to fit in whatever the encode leaves. **The answer was 86% of one core, load average `0.58 0.30 0.38`, and it changed the shape of the result rather than confirming it.** The spike's pipeline has no `queue`, so generation, encode and send shared one streaming thread; the box was near idle while that one thread ran at 86%. **The ceiling is per-core, not per-machine**, so a node reporting itself 85% idle will drop frames when that thread passes 100%. Three design inputs for B2 and B3 fall straight out of it and are recorded in RES-004: put a `queue` between renderer and sink so the idle cores are reachable, emit UYVY natively because the measurement was taken on the zero-conversion path, and treat pixel count as spending a thread budget with 14% spare rather than a machine budget with 75% spare. The load averages are **not** steady-state figures: the one-minute value sits above the five and fifteen minute values, which means load was still climbing when the sample was taken, so the 0.38 must not be read as a soak average.

The source pattern was bars plus snow. **No further spike bench time is being spent characterising the encode against synthetic patterns; B0 passed and is closed** (owner, 2026-08-16). The measurement that decides RES-004 is B3 rendering real content through the same path, not another test pattern.

**Deferred.** Spike run 5 (recovery) not run. The plugin build recipe is unrecorded and exists only on the bench machine. The `videotestsrc` pattern is unresolved, which is what qualifies the 86% CPU figure. `arm64` and the Ubuntu 24.04 release target remain RES-006 open items. All on the punch list.

**Verification gates:** none run. This session changed documentation only and touched no code, so `make check` and `make test-integration` were not re-run and no claim here rests on them.

**One thing worth carrying, and it is the reverse of this project's usual lesson.** The first read of this result argued against it on the strength of the average frame rate, which is genuinely near-unfalsifiable: `videotestsrc is-live=true` into a `sync=true` sink is clocked to 40 fps, so 40.00 is roughly what that pipeline prints whether or not the far side is coping. That was the right thing to distrust and the wrong thing to lead with, because the operator already had the number that settled it. **`dropped: 0` across 982,100 consecutive frames on a QoS-active sink is a measurement; the average is close to a tautology.** The harness says exactly this in its own summary output (`run-spike.sh:262`, "min and p05 are the numbers that matter. Report them, not the mean"), which is worth remembering the next time a bench result arrives as a headline figure: ask which number in it could have come out differently.

---

## 2026-08-17 (Track G: operator surface parity, specified and built in one session)

**Goal:** the owner could not connect Resolume Arena to the running test stack from any operator surface. Find out why, audit whether it was one variable or a pattern, and close it.

**What it turned out to be.** `SHOWMESH_RESOLUME_URL` is an environment variable read once at startup, so connecting one of the three founding problems meant editing `deploy/.env` and restarting the container. **Every existing rule passed**: CLAUDE.md's CLI-parity constraint and ADR-030 are both conditioned on an endpoint existing, so a capability with zero surfaces owes nothing and is in perfect parity. FPP had already been rescued from this exact pattern in Step 7, and Track D seam D-1 reproduced it afterwards because the rescue was recorded as work done to FPP rather than as a rule.

**The audit**, over 44 API paths, 22 `showmeshctl` commands, 16 UI routes, all 30 coordinator environment variables and the coordinator binary's own subcommands, found four capabilities on no surface at all (Resolume host, the FPP MQTT collector, the asset store settings, identity administration behind `docker exec` into a shell-less image), one the UI could do and the CLI could not (`PUT /config/show.macro/{id}`), and Track E's entire operator surface missing from the UI. Plus `principal:write`, declared and bundled into the admin role since Step 6 and checked by no handler, the fourth capability this project has shipped that nothing could reach.

**Completed.** [ADR-039](../decisions/ADR-039-operator-configuration-is-store-backed.md), accepted by the owner, and seven seams built in parallel worktrees and opened as PRs #6 through #12. [TRACK-G-surface-parity.md](TRACK-G-surface-parity.md) carries the seam table and what each closes. [IDENTIFIER-REGISTER.md](IDENTIFIER-REGISTER.md) is new: the authoritative register for every scarce identifier except ADR numbers, which is why there was no such register when two branches minted ADR-034 twice and exit codes 11 and 12 collided.

**Decisions made:** ADR-039 (owner). Class 3 scoped out and back in the same day as seam G-8 (owner). Two queued for the owner in `docs/private/DECISION-QUEUE.md`: G-3's broker credential stored in a 0600 file rather than in the payload, which honours decision 7's load-bearing half and diverges from its literal text; and `SHOWMESH_INTEGRATION_BROKERS`, a fifth stranded capability.

**A specification error, caught by a builder.** Track G's G-5 section listed `invalidate-all-sessions` as an API capability. That contradicts ADR-024 decision 9, which puts lockout recovery on a host-level subcommand not reachable over the API at any scope. An API path for it would undo every session revocation, reachable exactly when the API's own authority is in doubt. The builder refused to build it and said why; the spec was corrected rather than the code.

**Verification gates.** `make check`, `go test -race ./...` and `make test-integration` green per seam and on the folded tree (645 UI tests, 435s race run on `internal/coordinator/api`). Both G-7 guards were deliberately broken and confirmed to fail naming the right thing, then reverted, verified independently by the orchestrator rather than taken on report. Cold-start acceptance runs per seam proved zero-to-one-and-back-to-zero with no restart.

**Not proved.** Nothing ran against real show hardware. G-2 used a stub rather than a real Arena. G-8's write-scope flows were never exercised authenticated in a browser, and that seam added roughly 2,450 lines of UI with no test files of its own. Both are on `docs/private/PUNCH-LIST.md`. **No Track G PR has merged to `main`.**

**Deferred:** `SHOWMESH_INTEGRATION_BROKERS`; `GET /audit` cannot be paged past 500 entries because its wire type carries no cursor; the `Access.tsx` and Track E view unit tests.

---

## 2026-08-16 (Both track PRs reviewed, fixed, and merged; the repository consolidated; a local test stack stood up)

**Goal:** review and merge PR #3 (Track E) and PR #4 (Track D), verify the work against each track's specification, clean up the build worktrees, and deploy a local test stack with a bootstrapped administrator.

**Completed:**

- **Pre-merge reviews of both branch diffs** (one reviewer per PR, instructed to verify findings before reporting and to check end-to-end reachability specifically). Track E: constraints held, all six seams reachable, two blocking defects (the asset download path bounded by the server's whole-response 10 s `WriteTimeout`; the fresh-node asset-directory deadlock). Track D: structural rules held (no OSC, no positional addressing, no runtime `GET /composition`, `ParameterID` unserializable, no process supervision), ADR-037 decisions 1–6 and 8 verified implemented; four blocking defects (the unwired `OnUnreachableTransition` hook; the survey clobbering the recovery target while identity was unconfirmed; the full survey issued on the return-observing poll cycle inside the settle window; the UI clip pickers collapsing duplicate names). All six fixed on their branches (`5c0e0f0`, `b9c86f5`, `aab7c8e`, `cd6a1ab`), each with a test proven to fail with its fix reverted, full gates re-run green per branch.
- **Track F's specification package committed to `main`** (`d53d790`): RESTING-MODE.md, ADR-038, TRACK-F-resting-mode.md, RES-016, and the `.nvmrc`/`ui-node-check` Node-major guard.
- **Folds, one track at a time, gates after each**: Track E merged (`f376e01`), then Track D (`063f979` plus merge-seam fixup `b8a382e` — the union of both tracks' additions to `ConfigRevisionsResponse` left two `enum` keys on one YAML mapping, which the OpenAPI conformance suite caught; one enum now carries all seven kinds). `make check`, `go test -race` (29 packages), and `make test-integration` green on `main` after each fold; CI green on the pushed result.
- **Dependabot**: PR #1 (setup-node v7) rebased and merged. PR #2 held open with the reason stated on the PR: its typescript 7.0.2 bump violates typescript-eslint@8.67's peer range, so `npm ci` fails with ERESOLVE before any test runs.
- **Worktree cleanup**: ten worktrees removed, all merged local and remote branches deleted, untracked seam specs preserved in `docs/private/seam-specs/`.
- **Local test stack**: `deploy/` bundle brought up on fresh volumes with generated broker credentials; first administrator claimed via the one-time bootstrap code; a machine token minted; `bench-fpp` configured through `showmeshctl config set` (ADR-036's no-restart apply observed live); a native `dev-node-01` agent launched, which created its own asset directory on first boot (the Track E merge fix working in the field) and reports an honest manifest `unknown` with "no active show is configured". The stale live-fleet `.env` was preserved out of the way as `.env.live-fleet-run.bak` before anything write-capable started.

**Decisions made:** none rising to an ADR. Sequencing (Track F commit first, then E, then D) followed from PR #3 being opened first and both PR bodies deferring sequencing to this session.

**Questions raised with the owner:** none blocking; the owner-action queue (clip renaming, playout-host verification, the two Track E DECISION-QUEUE items) is restated in the next-steps report.

**Deferred:** everything in "What today's merges do NOT prove" above; Track D and E's non-blocking review findings, recorded in the reviews and carried into the Track B handoff's parallel-seams list rather than fixed in the merge window.

**Verification gates:** stated inline above; every gate named was actually run this session, on the branch or on the folded `main` or both.

---

## 2026-08-16 (Track D seam D-4: the last seam, a bootstrap regression D-4 found in D-3a, and a local toolchain condition found and resolved)

**Goal:** build [D-4](TRACK-D-resolume.md), the Operator UI seam, the last of Track D's five and the one every earlier seam had been building the API surface for. Browser work only. Same branch, same worktree (`/Users/erbartos/Documents/code/showmesh-integration`, `track-d/integration`), same day as the seams B/E/C/D-3a session recorded in the entry below.

**Completed:**

- **A Resolume dashboard panel** (reachability with provenance and freshness, an explicit "not configured" state for an empty instance list, an unknown-health attention item kept distinct from warning).
- **A `/resolume` view**: the observation list rendered through the shared evidence component, the composition inventory (decks, layers, columns, clips, with generated labels flagged), the ambiguous-clip list, and the crash-recovery record with its Restore-now control.
- **A name-based action controller** driving all seven D-3 actions by seam B's named-reference vocabulary, with a Go button, disambiguated deck/layer/column/clip pickers keyed on object id rather than name so two decks sharing a name cannot cross-wire the lists, and outcome rendering that treats `unconfirmable` as neither success nor failure per ADR-029.
- **Resolume authoring in `ShowActionDetail` and `MacroDetail`**: named-reference pickers writing into `show.action.target`, with the `localFallback.class: coordinator-required` constraint mirrored (never enforced client-side) for a step whose action targets Resolume.
- Built in three commits (`3a97130` API-client wiring, `71b231d` pickers/controller/outcome rendering, `b21e9bb` the view, dashboard panel and macro authoring), then a review round (`74b575e`) that closed three blocking findings and five non-blocking ones before merge (`5610f2e`).
- **API boundary respected and checked**: `git diff --stat aa56192 5610f2e -- internal/ cmd/ api/openapi.yaml ui/src/api/generated` is empty, confirmed directly in this documentation pass. Every route D-4 calls was already shipped by seams B, D-3 or E.

**Review found three blocking defects, all fixed in `74b575e` before merge:**

1. **An unbounded retry loop reachable from an ordinary browser action.** `MacroDetail.tsx`'s action-integration lookup ran in an effect that depended on the state it unconditionally rewrote on every result, including a failure, so a failed lookup was never recorded as failed and the effect fired again immediately. **Measured at roughly 1,200 requests per second from a single browser tab** (the commit message's own figure, "367 req/300ms"), reachable by opening a saved macro whose referenced action had been deleted, by any `403`, or simply by typing in the free-text action field. Fixed by caching failures too and updating state only when something actually changed. This inverts ADR-014's own test — "if every browser disappeared right now, the show continues correctly" — because the UI was, for as long as that tab stayed open, a load generator against the coordinator it is supposed to be optional to.
2. **Two exported guard constants asserted against by nothing.** `MIN_RESOLUME_ACTION_CLIENT_TIMEOUT_MS` and `MIN_RESOLUME_RECOVERY_RESTORE_SERVER_BOUND_MS` existed in `ui/src/api/client.ts` alongside the FPP sibling constants whose own doc comment (`FPP_COMMAND_REQUEST_TIMEOUT_MS`, roughly forty lines above) narrates this exact defect as already paid for once, in Step 8's client-side review. It recurred anyway: a reviewer set the Resolume action budget to 6 seconds against the coordinator's 55-second write deadline (`resolumeActionHTTPWriteDeadline`, `internal/coordinator/api/resolumeaction.go`) and all 596 UI tests, typecheck, lint and build stayed green, because nothing compared the two numbers. Fixed with reconciliation tests that fail on exactly that mutation, and the action-client margin now includes the same round-trip margin the FPP sibling already required. **This is the same equal-bound shape D-3a's own review had caught hours earlier the same day**, finding 3 in `d282dbd`: the recovery-restore client floor was reconciled with `>=` against the server bound rather than strict `>`, so a client that gives up at the exact instant the server might still be answering is a defect the reconciliation test was written to prevent and did not, because it accepted equality.
3. **Four operator-facing surfaces rendered raw Arena object ids.** Action-outcome text, the restore report, the crash-recovery record, and the ambiguous-clips-adjacent copy all pass through server-built strings that can embed a bare Arena id — `deckSelectionRefusal`'s `formatRef` was the reproducible case, and a `by-id/<id>` REST path segment inside a Go error string was a second shape found only by driving a live launchClip dispatch against an unselected deck on the operator's real Arena. **This is the refusal an operator hits first**, because a clip id resolves only while its own deck is selected (ADR-032 decision 6). The review-fix commit itself captured live evidence: it uploaded the real `Christmas 25` composition to a real Arena 7.23.2 instance and captured a genuine `deckSelectionRefusal` from a live dispatch, then confirmed the new `sanitizeResolumeValueString` helper strips both raw-id shapes from it losslessly. **The test that should have caught this originally did not, because its fixture used a hand-written paraphrase of the refusal string instead of the string the server actually produces** — the same failure-path blind spot named as a lesson below.

Five non-blocking findings closed in the same commit: the ambiguous-clips panel read "no ambiguous clips" for the loading, unauthenticated, and never-uploaded states alike, now gated on composition state; the composition-upload control lost its `config:write` scope gate when it moved out of `Configuration.tsx`, now wrapped in `ScopedButton`; the clip picker displayed a disambiguated label ("Snow (on Layer B)") but saved a bare clip name with no layer, so an authored macro reference was ambiguous again the moment it ran; `useResolumeComposition` fired on every show-action form regardless of integration and gave no reason for an empty picker, now gated on the `resolume` integration with all five composition states rendered explicitly; and two decks sharing a name resolved the deck picker to the wrong one, now keyed on deck id.

**A fourth defect, found by the same real-browser requirement but not in D-4's own code:** building D-4 meant standing up a coordinator from scratch and claiming it as an operator would. That could not be done. **D-3a's built-in, non-deletable `system-resolume-recovery` principal is created at every coordinator startup regardless of claim state**, and `Store.HasAnyPrincipal` was a bare `SELECT EXISTS(SELECT 1 FROM principals)`, so the reserved principal always satisfied it, `EnsureBootstrap` always no-opped, the bootstrap file was never written, and **no operator could ever claim a fresh deployment running D-3a's wiring.** Every test in both D-3a's and D-4's suites passed throughout, because nothing in either suite exercised bootstrap against a store that already held the reserved principal. Fixed in `aa56192`: `HasAnyPrincipal`'s predicate becomes `WHERE id != ?` bound to `ReservedPrincipalID`, so every caller — `EnsureBootstrap`, the startup warning loop, and `GET /api/v1/session`'s `bootstrapRequired` — inherits the fix from one place, rather than the fix being an ordering change between the two startup steps. A regression test (`TestHasAnyPrincipalExcludesReservedPrincipal`) asserts both directions: false with only the reserved principal present, true once a real one is created.

**A local toolchain condition, found, diagnosed, and resolved the same day — resolved, not merely worked around.** `ui/src/api/client.test.ts` and two sibling files failed locally on every branch checked, **including `main` with no Track D code present**: 82 of 528 UI tests, all with `RequestInit: Expected signal ("AbortSignal {}") to be an instance of AbortSignal`, reproducing deterministically in 3.8 seconds rather than by timeout. Track D's own 63 new UI tests across 5 files passed cleanly in the same run, which correctly ruled out the repository as the cause. **The mechanism was diagnosed twice, and the first diagnosis was wrong in a way worth keeping.** It correctly identified a Node 26.7.0 toolchain as the proximate cause and correctly ruled out the repository, but concluded Node 22 was no longer installed locally, which was false: Node 22.21.1 was installed under nvm the entire time, with nvm's own `default` alias already pointed at it. A tool install on 2026-08-16 at 12:54 had planted `node`, `npm` and `npx` symlinks in `~/.local/bin` pointing at its own bundled Node 26.7.0, and the shell profile prepends `~/.local/bin` after nvm loads, so those symlinks sat in front of nvm's Node 22 on every interactive shell. Node 22 was shadowed, not missing. **A correct diagnosis of the cause is not a correct diagnosis of the mechanism, and the remedy follows from the mechanism**: "reinstall Node 22" and "stop shadowing the Node 22 that is already there" are different fixes, and only the second one is what actually happened. Fixed the same day by removing the shadowing symlinks; nothing in the repository was changed. `which node` now resolves to nvm's `v22.21.1`, matching `ci.yml`'s pin, and `npm test -- --run` in `ui/` reports **54 test files, 615 tests, 0 failures**, reproduced directly in this documentation pass. Full incident detail is in `docs/private/PUNCH-LIST.md` under its "Completed" heading, not repeated here.

**Decisions made:** none owner-level this session.

**Questions raised with the owner:** none this session.

**Deferred:**

- **The three manual browser checks the D-4 review specified could not be completed.** The `claude-in-chrome` extension would not connect in this environment across repeated retries during the review-fix pass, so those checks are still owed against a real browser. Earlier in the same build (`b21e9bb`) a real Chrome session did drive a real dispatch against the operator's Arena and disambiguate a real ambiguous clip in the launchClip picker — that evidence stands — but it does not cover the code as it existed after the review-fix commit, so **the "Resolume state appears in the Operator UI with provenance and freshness" criterion closes with that qualifier, not as a completed end-to-end browser pass.** See the updated criterion in [TRACK-D-resolume.md](TRACK-D-resolume.md).
- D0 (the RES-001 timecode-fault bench) has not run.
- D-3a's settle delay remains an unmeasured guess.
- **None of Track D's five seams has merged to `main`, and none has been driven against a real Arena as the code stands after today's review fixes.** The only live-Arena evidence this project holds predates all five seams' review rounds: D-1/D-2/D-3 from 2026-08-15 ([TRACK-D-LIVE-VERIFICATION.md](../bench/TRACK-D-LIVE-VERIFICATION.md) §6) plus the two isolated captures described above (the D-4 review's sanitizer proof, `b21e9bb`'s browser dispatch).
- **Sequencing this branch against the rest of the repository is the owner's call**, not built here: Track E's PR #3 and uncommitted Track F work both sit outside this worktree.

**Verification gates:** `gofmt -l .`, `go vet ./...`, and `go build ./...` reproduced directly in this documentation pass on the merged tree (`5610f2e`): all clean. `go test -race -count=1 ./...` reproduced directly in this documentation pass on the merged tree (`5610f2e`): **27 packages report `ok`, 0 failures**, including `internal/coordinator/api` at 339.505s (the package carrying the Resolume HTTP surfaces). `make fmt-check`, `make vet`, `make lint`, `make ui-lint`, `make ui-build`, and `make ui-gen-check` were run and reported green by the review-fix commit (`74b575e`)'s own message; this pass did not independently re-run `make check` in full, for the same worktree-contention reason recorded in the prior entry's verification-gates note. **The UI test step, `make check`'s `ui-test`, was reproduced directly in this documentation pass** after the toolchain condition described above was resolved: `npm test -- --run` in `ui/` reports **54 test files, 615 tests, 0 failures**, under `node` now correctly resolving to nvm's pinned `v22.21.1`.

---

## 2026-08-16 (Track D: seams B, E, C and D-3a built and merged to the integration branch)

**Goal:** build the four items the previous same-day session cleared for building — [ADR-037](../decisions/ADR-037-resolume-references-are-names-not-ids.md) seam B, seam E (Resolume observability), seam C (a macro step can drive Resolume), and [D-3a](TRACK-D-D3A-CRASH-RECOVERY-SPEC.md) (crash recovery) — in parallel worktrees off `track-d/integration`, fold them, and run the combined tree's gates. All work stayed inside `/Users/erbartos/Documents/code/showmesh-integration`; no other worktree was touched.

**Completed:**

- **Seam B** (built `fc8b243` through `d14370c`, review fixes `1059914`/`3d5e2a8`/`efaea74`, merged `3b62d1b`): implements ADR-037 decisions 1 through 6. Every operator-facing Resolume reference is now a scoped name, not an object id; object ids remain the only addressing on the wire to Arena, and the positional-addressing guard is untouched. Measured against the operator's real `Christmas 25.avc` rather than assumed from the ADR's own Context section: deck plus layer plus name still leaves **seven groups covering 16 of 36 clips ambiguous, all on `Main`**. Those refuse by name rather than falling back to a column term or an ordinal, which ADR-037 rejects outright as positional addressing wearing a name. Review fixed four defects before merge: rename advice fired when *any* candidate layer was shared rather than all; "an unknown layer" was both a matchable reference string and the refusal's own error text; a rename plus re-upload landing mid-dispatch could launch the clip just renamed away, since Arena preserves `uniqueId` across a rename; and the audit trail had lost the object id an action actually addressed, restored additively as `resolvedId`.
- **Seam E** (built `98b4cd4` through `05e8456`, review fixes `d4cbba0`/`955566c`/`3ca96b7`/`17f45fd`/`05a3a75`, merged `9030cd5`): `GET /api/v1/resolume/instances` and `/instances/{id}`, the `resolume` snapshot field, the `resolume:<id>` change-stream resource, health derived through the existing aggregator, and `showmeshctl resolume status`. Resolume observations existed in the store and reached no client except the flat `/observations` list before this seam; the SSE hub broadcast only `node:`, `fpp:` and `macrorun:`. Review found and fixed a defect this seam inherited and turned into a wrong health verdict: `identityObservation` returned `ok=false` for a deck mismatch intending to leave the signal untouched, while `complete=true` delivery pruned the row anyway, so the signal vanished and the instance rolled up healthy. It now emits a `deck_mismatch` observation naming both decks and maps that state to `unknown` rather than `degraded`, because the expected clips failed to resolve on account of the deck changing, not because anything is actually wrong.
- **Seam C** (`b4f25da`/`393136e`, review fixes `ae6ac0b`): `show.action.target.integration` gains `resolume`, carrying one of D-3's seven action names and seam B's named-reference vocabulary. Every reference resolves against the stored composition at config-write time (ambiguity refuses the write, naming every candidate) and again at run time (a stale reference refuses naming the clip, and the run keeps going per ADR-035). `blackout` and `clearLayer` must be authored `safetyClass: blackout`; the other five, `none`; a cross-package test reconciles this table against `resolume`'s own registry so the two cannot silently diverge. A Resolume macro step must declare `localFallback.class: coordinator-required` (ADR-016: a controlled device holds no fallback). `showmeshctl` gained `action put`, the first CLI write path for `show.action` of any integration — PUT was reachable over the API with no CLI caller until now. Review fixed five findings: a stored `blackout` action could never be re-PUT, because `ref` was unconditionally required while `blackout`'s own vocabulary is empty and Go's `omitempty` drops an empty map on encode, so the coordinator's own read-then-write round trip failed on exactly the action whose point is that ShowMesh never refuses to make the wall darker (`ref` is now required only for the six actions with a non-empty vocabulary); the macro-run audit trail named the action but never the reference or resolved id, so "which clip did that hit" was unanswerable from the audit log for a macro run, unlike the HTTP path; a `show.action` write that changed its integration to `resolume` could bypass the `coordinator-required` guard by write ordering (author `fpp`, bind a macro step at `none`, then rewrite the action as `resolume`) — the fix refuses the action write rather than rewriting the macro, since revisions are immutable; two code paths shipped with no direct test coverage and now have it, including a real end-to-end run through `*resolume.ActionDispatcher` against a fake Arena; and the safety-class reconciliation test only compared values in one direction and, while being fixed to compare key sets, was found to be reading the wrong vocabulary list entirely.
- **D-3a** (`44bd1b2`/`ad71723`, review round `d282dbd`, contract addendum `0acba13`, CLI coverage `b64bda2`): the in-memory recovery record, the four-term return gate (REST answers; an 8-second default settle delay, configurable and explicitly a guess per the spec's own §5; identity confirmed by a survey that bypasses the transition-survey throttle; that survey must post-date the observed return), the bounded restore with its five skip rules, the `resolume.recovery` toggle (API, CLI, and its own dashboard switch per the spec's §10.3), the built-in non-deletable `system-resolume-recovery` principal holding exactly `resolume:action`, and an AST guard forbidding any code in this repository from starting, restarting, or signalling the Arena process. **The review found the seam did not work, and its own tests were green either way**: a survey overwrote every action-sourced recovery entry, and the reader then reclassified every survey-sourced entry to `unknown`, so any survey erased the restore target before a gate could read it — full account in LESSONS.md. Twelve more findings closed in the same review round: an all-refused restore reported `nothing_to_do` and exit 0 rather than `failed`; the restore's write deadline and CLI timeout floor now scale from the composition's actual layer count rather than a fixed bound; a precomputed age embedded in a "never observed" reason string was re-broadcasting the change-stream resource on every render tick against ADR-020; the SSE event and two new response fields were missing from `api/openapi.yaml`; the gate no longer fires on a coordinator's first-ever liveness result; supersession is now checked between layers during a restore, with the settle wait polled in short steps; an absent `active_clip` field is now reported as unreadable rather than as "playing something else"; a composition-store read error renders as a stated row with a reason instead of a bare empty list; `issue-token` now refuses the reserved recovery principal at both the identity and store layers; and criterion 3's identity-gate isolation, the restore's five skip rules, and the wiring adapter's `Notify` call each gained direct test coverage they had shipped without.
- **Two cross-seam breaks, found only by the post-fold gate suite** (`1d9ce14`, `0c9bdd3`; full account in LESSONS.md): seam E's `TestPackageNeverImportsACollector` guard forbade `internal/coordinator/api` from importing any collector package, while seam B needed exactly that import for its label and ambiguity helpers — both specifications came from this orchestrator and contradicted each other. Fixed by moving the shared vocabulary into `pkg/resolumecomp`, which both `api` and the collector already import legitimately. Separately, D-3a added a parameter to `newResolumeWiring` and updated every call site its own branch could see; seam C created a new test file calling the same constructor in parallel; git merged both branches cleanly into a tree that did not compile, fixed in `0c9bdd3`.
- **One flaky test fixed and re-verified by mutation** (`269218d`): `TestRetainedHeartbeatReplayNeverReadsHealthy` failed about 4% of the time from two independent HTTP round trips per polling iteration racing a real state transition. Fixed by decoding the gate condition from the same response that captures the raw body; full account, including the mutation that re-confirmed the test still catches the defect, in LESSONS.md.

**Decisions made:** none owner-level this session; all six D-3a decisions this build depended on were made 2026-08-15 and 2026-08-16 in the prior review session (see that entry below and the spec's §7 and §10). No new decision went to `docs/private/DECISION-QUEUE.md`.

**Questions raised with the owner:** none this session.

**Deferred:** **Seam D-4, the Operator UI, is building on its own branch and is explicitly not part of this session or this merge.** Track D is not complete: D-4's clip/layer/column dropdowns and Go button do not exist yet, D0 (the RES-001 timecode-fault bench) has not run, D-3a's settle delay is an unmeasured guess pending a real Arena restart, and **none of tonight's four seams has been merged to `main` or driven against a real Arena** — the only live-Arena evidence this project holds is D-1/D-2/D-3's from 2026-08-15, recorded in [TRACK-D-LIVE-VERIFICATION.md](../bench/TRACK-D-LIVE-VERIFICATION.md) §6, and it does not cover anything built tonight.

**Verification gates:** `gofmt -l`, `go vet ./...`, and `go build ./...` reproduced directly in this documentation pass, all clean/green. `go test -race -count=1 ./...` also reproduced directly in this pass on the combined tree: **27 packages report `ok`, 0 failures**, including `internal/coordinator/collector/resolume` (5.838s) and `internal/coordinator/api` (313.706s, the package carrying seams B, E and C's HTTP surfaces). `make check` (which additionally runs `golangci-lint` and the UI suite) and `make test-integration` (236s) were run and reported green by the builder/review sessions that produced the commits above; this documentation pass did not independently re-run `make test-integration`, deliberately — see the concurrency lesson recorded the same night in LESSONS.md, and re-running it here against other worktrees' fixtures risked exactly the contention that entry describes.

**Merge-review addendum, 2026-08-16, written at the fold to `main`.** A pre-merge review of the complete branch diff found four blocking defects, all fixed on the branch before the fold (`aab7c8e`, `cd6a1ab`), each with a test proven to fail with its fix reverted, and the full gate suite re-run green after both commits. **The automatic crash restore was never wired in production**: `Options.OnUnreachableTransition` was declared, fired, implemented by `CaptureCrashTarget`, and assigned only by a test fixture, so a real crash always restored `nothing_to_do` — the Step 6 lesson ("a test suite cannot tell you that nothing calls the function") landing on the exact seam built to fix the previous survey-erases-the-target defect. **The manual restore was dead after a crash**: every survey rewrote recovery entries from live state regardless of whether composition identity was confirmed, so the post-return survey demoted the pre-crash target to survey-sourced/`unknown` before an operator could type anything; surveys now update the recovery record only on confirmed identity. **The collector fired its full survey on the same poll cycle that observed Arena's return**, inside the settle window the owner asked for; a genuine return now defers the transition survey past `TransitionSurveySettle`. **And the UI clip pickers keyed duplicate clip names by name**, so the second of two same-named clips was unselectable and the first's layer could be dispatched or persisted into a stored macro binding while reporting confirmed; both pickers now key on the clip id and the two-duplicates test selects the second and asserts the dispatched layer.

---

## 2026-08-16 (Local Node toolchain unblocked `make check`, and the repository now says which Node it wants)

**Goal:** resolve the punch-list item that had `make check` failing on every branch, including `main`, so build sessions can run their own gates again.

**Completed:** `make check` exits 0 on `main` again. The cause was a shadowed `node`, not a missing one. A hermes install at 12:54 the same day had planted `node`, `npm` and `npx` symlinks in `~/.local/bin` pointing at its bundled Node 26.7.0, and `~/.zshrc` prepends `~/.local/bin` *after* nvm loads, so those three sat in front of nvm's Node 22 on every interactive shell. Under Node 25 or 26 the UI suite fails 82 tests in 3 files with `Expected signal ("AbortSignal {}") to be an instance of AbortSignal`, a cross-realm mismatch between jsdom's `AbortSignal` and the `undici` those majors bundle. The three symlinks were removed — hermes itself is a Python program invoked through absolute paths and resolves its own bundled Node internally, and its source documents `HERMES_NODE_SKIP_LINKS=1` precisely so it "does not shadow the user's own node/npm on PATH", which its install path does not pass.

Two repository changes came out of it, both about the next occurrence rather than this one. **`.nvmrc` (`22`) at the root**, with `.github/workflows/ci.yml` switched from a literal `node-version: "22"` to `node-version-file: .nvmrc`, so the Node major CI runs and the one enforced locally cannot drift. And **`ui-node-check`, a new prerequisite of `ui-install`**, which reads `.nvmrc` and refuses the UI targets on a different major, printing the version found, the version wanted, and the resolved `node` path.

**The reason for the guard is the recurrence, and it is certain rather than hypothetical.** The `ln -sf` in hermes' `node-bootstrap.sh` is unconditional, so its next install or update re-plants those symlinks. The failure it produces names neither Node nor a version, so it reads as a repository defect: the previous session spent a diagnosis on it and wrote a 25-line punch-list entry concluding, correctly, that nothing in the repository should change to accommodate the newer Node. **That conclusion still stands — the guard does not accommodate the wrong Node, it names it.**

**One fact in the punch-list entry was wrong and is corrected there:** it recorded "No Node 22 is installed locally any more". nvm held v22.21.1 and v22.16.0 throughout and its `default` alias was already `22`. Nothing was installed to fix this; three symlinks were deleted. **A tool that is on PATH but loses a precedence contest looks exactly like a tool that is absent**, and the difference decides whether the fix is an install or a deletion.

**Decisions made:** none rising to an ADR. The repository's target Node major is now stated in one place (`.nvmrc`) that CI and the Makefile both read, rather than in two literals and a `@types/node` range.

**Questions raised with the owner:** none.

**Deferred:** Homebrew's `/opt/homebrew/bin/node` (v25.8.2) was left in place. It loses to nvm in an interactive shell, and unlinking it would break brew-installed tools that shebang `node`. It does win in a non-interactive login shell, where `.zshrc` is never sourced and nvm therefore never loads — measured, and the reason `zsh -lc` reports a different `node` than the shell an operator types in. The guard catches that case rather than the 82 failures.

**Verification gates:** `make ui-node-check` passes on Node 22 and exits 2 on Node 26, forced by prepending `~/.hermes/node/bin` to PATH. **`make check` exits 0**: `go vet` clean, `go test -count=1 ./...` green across 27 packages, 523 of 523 UI tests green in 49 files, UI build clean, `ui-gen-check` byte-identical. `make test-integration` was not run this session — it uses no Node and nothing changed here reaches it. The CI change to `node-version-file` has not yet been exercised on a runner.

---

## 2026-08-16 (Track E seams E1 through E6: show authoring, the asset store, and sync — built, reviewed, fixed and acceptance-run)

**Goal:** build Track E's E1 through E6 per [TRACK-E-SESSION-SPEC.md](TRACK-E-SESSION-SPEC.md), which the same session specified and pre-minted every scarce identifier for: the Show/Surface/active-show configuration kinds, the content-addressed asset store and manual upload, the per-node readiness manifest, and the sync service that gets assets onto nodes. E7 and E8 were explicitly out of scope.

**Completed**, in the order built:

- **E1/E2, the configuration objects** — `internal/coordinator/config/show.go`, `showsurface.go`, `showactive.go`; API handlers in `internal/coordinator/api/showobjects.go` and wire types in `internal/coordinator/api/v1/showobjects.go`; `showmeshctl` verbs in `cmd/showmeshctl/cmd_show.go` and `cmd_surface.go`. Eleven routes, ten CLI verbs. No schema migration — new `kind` values on the existing `config_objects`/`config_revisions` tables.
- **E3/E4, the asset store and manual upload** — schema v8 in `internal/coordinator/store/migrations.go`; metadata store in `internal/coordinator/store/assets.go` and `node_assets.go`; the volume backend in `internal/coordinator/assetstore/{backend,volume,budget,doc}.go`; upload/list/get/content handlers in `internal/coordinator/api/assets.go` and wire types in `internal/coordinator/api/v1/assets.go`; `showmeshctl assets upload/get/list/fetch` in `cmd/showmeshctl/cmd_assets.go`; the agent's `asset.fetch` operation and hash verification in `internal/agent/assets.go`; the coordinator wiring in `internal/coordinator/coordinator.go`.
- **E5, the manifest** — the three-valued readiness function and its four distinct `unknown` reasons in `internal/coordinator/assetsync/manifest.go`; the agent's inventory report in `internal/agent/assetinventory.go` and its wire payload in `pkg/mqttproto/payload.go`; read routes in `internal/coordinator/api/assetmanifest.go`; `showmeshctl assets manifest [--require-ready]` with exit codes 20/21.
- **E6, the sync service** — `internal/coordinator/assetsync/sync.go`, dispatching `asset.fetch` over the existing agent command path, bounded concurrency, never triggered by a show starting.
- **Lint fix** — 17 `errcheck` findings across the new asset code, fixed before the fold.
- **Review fold** — two independent reviews returned eleven findings; the five production defects are the lessons below, folded into `internal/coordinator/api/assets.go` (write deadline), `internal/coordinator/api/assetmanifest.go` and `assets.go` (unwired-store rendering), `internal/coordinator/assetsync/sync.go` and `manifest_test.go` (readiness routing, `Nudge` call sites), `internal/coordinator/store/node_assets.go` (incomplete-report handling), `internal/agent/assets.go` (read-back pinning, dropped the manufactured `VerifiedAt` stamp on a cache hit), and `internal/coordinator/assetstore/volume_test.go` (path-traversal and fileless-form-field test fixtures untangled).
- **Acceptance run** — `test/integration/assets_test.go` and `harness_test.go`, eleven criteria driven through `showmeshctl` as a real subprocess against a real coordinator, real agent processes and a real broker, with no UI container. Two of the eleven were not proving what they claimed and both are lessons below (`scripts/test-integration.sh` updated to run the suite).

**Decisions made:** none rising to an ADR. The session specification's own §4.1 correction (a `show.surface` carries no sequence reference; the expected-asset gap is inferred from the show's own asset rows) is recorded in the `58a12e4`/`3e667b2` commit messages and in the spec itself, not restated here.

**Questions raised with the owner:** two, both filed as queued rather than answered in this session — superseded-bytes rollback, and filename collision within one node's expected set — in `docs/private/DECISION-QUEUE.md`. Neither blocks E1 through E6.

**Deferred:** E7 (logical actions and bindings, blocked on Track D's ADR-037 seam B landing first) and E8 (the authoring UI, blocked on D-4). FPP Connect compatibility stays scheduled for early October, unchanged. Known gaps recorded rather than hidden: no delete for shows, surfaces, or assets; superseded assets leave orphaned blobs (retention's problem, out of scope); agent credential provisioning has no path when a deployment closes reads — `SHOWMESH_AGENT_API_TOKEN` must be set by hand, a punch-list item; `internal/coordinator/assetsync` takes a concrete `*store.Store` rather than an interface, a deliberate deviation from the `Dependencies` convention.

**Verification gates, all run 2026-08-16 on the folded tree:** `gofmt -l` over `internal cmd pkg test` empty; `go vet ./...` clean; `make lint` (golangci-lint v2.6.2) 0 issues; `go test -race -count=1 ./...` green across 29 packages (slowest: `internal/coordinator/api` 342s, `internal/coordinator/identity` 46s); `make ui-gen-check` byte-identical, no UI screens added; `make test-integration` green, 247s, including all eleven new acceptance tests. **Not run:** anything against real show hardware, a real xLights FSEQ upload, an upload over a real network link, or disk exhaustion against a real full volume (tested by error injection instead).

**Six lessons from this session are in [LESSONS.md](LESSONS.md)**, all generalizing past Track E: extending one half of a timeout pair is not extending the timeout; a function with a no-op default and no caller is an unreachable capability wearing a type; a "replace" that runs on an incomplete report converts absence of evidence into evidence of absence, in the store; strengthening a decorative test can leave it decorative; a test can catch its mutation for the wrong reason; and integration found what neither review did, with one of the two failures being a fix working rather than a defect. A seventh, verify a reviewer's finding before acting on it, closes the set — one of eleven review findings did not survive checking, and no change was made for it.

**Merge-review addendum, 2026-08-16.** A pre-merge review of the full branch diff found two blocking defects the branch's own reviews and suite had passed over, both fixed on the branch before the fold (`5c0e0f0`, `b9c86f5`). **The asset download path had only the server's 10-second `WriteTimeout` for the entire response body**, so any transfer past the project's own 1 MiB/s floor dropped mid-body — the session's own "one half of a timeout pair" lesson, applied to the upload handler and missed on the download handler one function over; `handleGetAssetContent` now extends the write deadline from the record's `SizeBytes` via the same `assetstore.UploadBudget` both other parties to the contract already use. **And a node that had never held an asset could never receive its first one**: nothing created `AssetDir`, a missing directory enumerated as incomplete, incomplete mapped to `unknown`, and the sync service dispatches only to `not_ready` — a closed loop every integration test stepped over by pre-creating the directory. The agent now creates its own asset directory at startup, so an empty directory honestly reports complete-and-empty. Both fixes carry tests proven to fail with the fix reverted, and the full gate suite was re-run green on the branch after both.

---

## 2026-08-16 (Track D seam D-3a reviewed before building it, and six owner decisions)

**Goal:** review Track D's open items and the D-3a crash-recovery specification, find every question a builder would have to guess at, and get them answered before a build session opens. No code.

**Completed:** the specification was read against the adapter as built rather than on its own terms, which is what produced the sharpest finding below. Six questions went to the owner and all six came back the same day. `docs/build/TRACK-D-D3A-CRASH-RECOVERY-SPEC.md` now carries them as §10, with each answer also folded into the section it governs (§1, §3, §5, §7.1, §7.3, §9, and five new acceptance criteria). Nothing was built.

**One owner question from the previous session had been answered in the document and never said back to him**, which is why he asked it again: whether driving a Resolume host that is not the coordinator needs a helper app on that host. It does not, §7a has the measurement, and the answer is now in his hands rather than only in the file. **Recording an answer is not delivering it.**

**Decisions made**, all owner, all 2026-08-16, all recorded in D-3a §10:

- **The restore covers what ShowMesh drove and states its own coverage honestly** (§10.1). No periodic survey, no widening of D-2's steady-state footprint. The owner's reason is that a timecode-driven timeline should resume on its own when LTC keeps rolling; **that is an assumption and travels as one**, and it goes into RES-001's matrix as a D0 case rather than being asserted here.
- **ADR-037 seam B lands before D-3a, which lands before D-4** (§10.2).
- **The recovery toggle's UI switch ships in D-3a**, not deferred to D-4 (§10.3). This resolved a contradiction inside the specification, where criterion 9 required dashboard visibility while §9 excluded all UI work.
- **The recovery principal is built in and cannot be deleted, disabled, or stripped of scope** (§10.4). The toggle is the one off switch.
- **Recovery bypasses the transition-survey throttle, behind a settle delay of 5 to 10 seconds** (§10.5). The bypass changes when the survey may run, never how many requests it makes.
- **A watchdog stays out of core and stays buildable elsewhere** (§10.6, amending §1). Revisit after the November Resolume upgrade; if it is ever built it is its own repository. Three properties keep it a small external program and all three already exist.

**The finding that changed the seam's scope, because it is a shape worth recognising.** §3 of the specification described the survey source as "event-driven, so this can be hours old". Read against `collector.go` and `resolumewiring.go` it is sharper than that: a survey runs on a WebSocket connect, an explicit request, a liveness transition, and a composition upload, and **a WebSocket change message triggers only a `/product` nudge, never a survey**. The live verification had already measured the consequence without anyone drawing it out: the survey ran once at startup and never repeated across 180 seconds. Combined with Track D's own path one, where **LTC launches the timeline clips and ShowMesh does not**, the recovery record as specified would hold nothing at all for the timeline. **A specification that describes its own dependency approximately hides its own scope.** The document was written from the seam's point of view; the correction came from reading the thing it depends on.

**Two stale claims corrected.** The Current state block still said that gating the restore on Show Mode makes D-3a the seam that builds ADR-033's mode, which the owner had already rejected in §7.2 on 2026-08-15; a builder following CLAUDE.md's instruction to read Current state first would have built Show Mode for no reason. **A correction that adds the new fact without deleting the old one leaves both.** The Track D document's status line still listed D-3a's three decisions as outstanding.

**Questions raised with the owner:** all six above, all answered. One was asked badly enough that the answer came back about a different subject: the survey-throttle question was read as the auto-relaunch question, which is a fair reading of how it was worded. Restated in plainer terms, it was answered directly, and the misread turned into the watchdog decision in §10.6.

**Deferred:** everything. No build. D0's timecode matrix gains the "does the timeline resume through a Resolume restart" case, which is now load-bearing for §10.1 rather than a curiosity.

**Verification gates:** none run. This session touched only `docs/`.

---

## 2026-08-15 (Multi-track orchestration codified, and the state block caught up with Track D)

**Goal:** review overall progress across the tracks, codify the rules for unattended multi-track orchestration sessions, and correct the Current state block where it had fallen behind Track D's own documents.

**Completed:**

- **CLAUDE.md's Build workflow section gained the multi-track session rules** (owner, 2026-08-15): per-track worktrees with serialized merges, orchestrator-only minting of scarce identifiers, documentation delegated to a docs agent that writes from evidence rather than builder claims, an owner decision queue and a hardware punch list in `docs/private/`, running-binary gates at the end of every seam, and the live-fleet and unpublished-release rules restated as absolute when no owner is present.
- `.claude/agents/showmesh-docs.md` (the docs agent definition, untracked tooling), `docs/private/DECISION-QUEUE.md` and `docs/private/PUNCH-LIST.md` created. The punch list opens with the hardware items already owed: the B0 NDI spike, the playout-host repeat of the thirteen live Arena checks, the phone recheck of the CSRF Origin fallback, RES-002's physical bench, the first real-host plugin install, and Track C's per-device tone test.
- **Two stale claims in the Current state block corrected against the documents they summarize:** D-3a's §7 decisions were answered by the owner on 2026-08-15 and the seam is buildable as written, and the D-3 §9 wire-id question is answered by ADR-037 rather than open.
- Confirmed the close-out flags session landed clean: working tree clean at `c041c6f`.

**Decisions made:** the owner reconfirmed that no interface gates Track C (already recorded 2026-08-14 in BUILD-PLAN; nothing new to record) and directed that unattended sessions run under the multi-track rules now in CLAUDE.md.

**Questions raised with the owner:** none.

**Deferred:** the B0 NDI spike remains the owner's own bench work and the most schedule-critical unrun item.

**Verification gates:** `go build ./...` and `go test ./internal/coordinator/... -count=1` green on `c041c6f` this session. No other gates run; this session changed no code.

---

## 2026-08-15 (The close-out's two owner flags, closed: the shutdown budget and the write guard)

**Goal:** close the two flags the close-out session handed to the owner: an in-flight macro run starving the clean MQTT disconnect out of the shared shutdown budget, and the FPP write suites' safety resting on a comment rather than a check. Two builders in parallel, one adversarial review over the combined diff, findings folded by the orchestrator.

**Completed:**

- **Shutdown rebudget** (`internal/coordinator/coordinator.go`, new `internal/coordinator/shutdown_test.go`). `macroExecutor.Stop` now runs against the shared 10 second deadline minus a 3 second reserve (`macroExecutorStopReserve`, a stated hypothesis, not a measurement), and the broker disconnects run on a fresh context carrying whatever remains of the original deadline, so a run in flight can no longer cost the clean DISCONNECT. Runs stay uncancellable; the store still closes last; the total envelope is unchanged at 10 seconds, inside both the harness's 15 and the bundle's existing `stop_grace_period: 30s`. The stop-timeout log line makes no causal claim, because it is also reachable with zero runs in flight when earlier steps ate the budget.
- **The FPP write guard** (`test/integration/fpp_write_guard_test.go`, call sites swapped in the three command-dispatching suites). `requireLiveFPPForWrites` refuses, with `t.Fatalf` and never a skip, any non-loopback target, and it decides **before any probe**, because FPP invokes commands over GET and even a reachability probe is not a request to send a host the guard is about to refuse. The override is not a blanket boolean: `SHOWMESH_TEST_FPP_ALLOW_NONLOCAL_WRITES` must name the one host it authorizes, so a stale export in a shell profile re-authorizes one named machine and not whatever the URL points at later. Read-only tests keep the permissive guard, per the standing rule that reads against real hosts are allowed.
- **Review findings folded**, the sharpest three: the reserve was asserted from above but not below, so a mutant that gave `Stop` zero budget on every path passed the whole package (the bound is now two-sided and the mutant fails); the guard probed the host before deciding whether it was allowed to touch it; and the first override design (`=yes`) unlocked writes against every host forever. The reviewer also ran the shutdown tests 15 times under race with no flake, and pushed 22 URL forms through the guard (IPv6 brackets, userinfo spoofs, schemeless forms, parse failures) with every ambiguous input failing closed.

**Decisions made:** none rising to an ADR. The 3 second reserve is recorded as a hypothesis at its declaration.

**Questions raised with the owner:** none. One residual note for whenever it matters: the collector package's own destructive container test gates on default-URL-only via skip rather than fatal; aligning it with the new guard's posture is cheap but was out of this session's scope.

**Deferred:** unchanged from the close-out entry.

**Verification gates:** `gofmt` and `go vet` clean (including `-tags=integration`); `go test -race -count=1 ./internal/coordinator/...` green; the guard's 12-case table green; both shutdown mutations and the guard mutation each fail their test and pass restored; `make test-integration-fpp` green at 29 cases with the guards in place. CI results for the push are in the Current state block if they differ from local.

---

## 2026-08-15 (Step 9 close-out: two clients caught up with the ADRs, and the red CI gate was made real)

**Goal:** fold two review passes over the merged Step 9 into fixes. Three seams built in parallel and one review pass over the combined diff, per the standing orchestration convention.

**Completed:**

- **`showmeshctl` caught up with ADR-036** (`cmd/showmeshctl/printers.go`, `cmd_config.go`, `types.go`, plus `internal/coordinator/api/v1/types.go`'s doc comment). The CLI had been printing `RESTART REQUIRED:` unconditionally in front of a server reason saying no restart is needed, and two help texts still claimed changes wait for the next restart. The printer now branches on the wire boolean; the env-var 409 remedy (a real restart, the `SHOWMESH_FPP_ENDPOINTS` precedence rule) is deliberately untouched. The rewritten test was mutation-checked in both directions. The Operator UI's component was already correct; only its test fixtures pinned the retired payload, and they now carry the real one.
- **The public contract lost the macro-run `503` ADR-035 abolished** (`api/openapi.yaml`, regenerated UI types). `POST /macros/{id}/runs` still documented ADR-031 decision 5's submission refusal, which no handler produces; the conformance suite cannot catch that direction of drift because it checks what handlers produce, never what documented responses cannot occur. The two legitimate fail-closed `503`s (single FPP primitive, single Resolume action) are untouched. Two exports that existed solely for the abolished gate, `FPPCommandAllStepsExempt` and `FPPCommandAuditUnavailableProblem`, had no caller left and doc comments asserting the old rule verbatim; both deleted, and the test proving the surviving per-primitive refusal was rewritten against the unexported constructor rather than deleted.
- **`make test-integration-fpp` became a real gate** (`scripts/test-integration-fpp.sh`, the workflow's path filter). The suite had been red in CI since the Step 8 primitives landed and green locally, because the tests hardcode two playlists that existed only as hand-made state in the local bench container. The script now seeds them idempotently, skipped entirely when `SHOWMESH_TEST_FPP_URL` is overridden; proven against a virgin container from the already-built image. The path filter gains the three FPP command test files it was missing, and the `-run` pattern gains the macro submit-timeout test the filter would otherwise advertise without executing.
- **That never-run test found a real defect on its first execution.** With a macro run in flight the coordinator legitimately holds shutdown for its full 10 second `shutdownCtx` budget, because a run is uncancellable by design and `Executor.Stop` waits bounded for its bookkeeping; the integration harness's SIGTERM patience was also exactly 10 seconds, so the first test to tear down mid-run SIGKILLed a coordinator that was 60 milliseconds from a clean exit. The harness now waits 15 seconds (`test/integration/harness_test.go`). Two timeouts on opposite sides of one contract are a single decision, met a third time.
- **Docs**: the STEP-9-SPEC §5.6 paragraph endorsing the old abort default got its ADR-035 banner; LESSONS.md gained "a branch that is never pushed is never linted" and the fixture-state amendment to the environment-difference rule; the completed step-9 recovery handoff in `docs/private/` was deleted per its own header.

**Decisions made:** none rising to an ADR. The ADR-020 reading is recorded here because a future session will meet it again: removing a documented response that no build has ever produced is drift correction, not a contract break. Decision 8's additive-only rule protects payload shape clients rely on receiving; nothing can rely on a response that has never been sent, and decision 9 already calls a specification that lies worse than none. The reviewer confirmed this reading against the ADR text independently.

**Questions raised with the owner:** none blocking. Two flags for later: with a run in flight, `Executor.Stop` consumes the entire shared shutdown budget, so the MQTT disconnect then runs on an expired context and is never clean in that case; and `test/integration/fpp_command_primitives_test.go`'s header overstates what `requireLiveFPP` protects, since nothing constrains a caller-supplied URL to the bench.

**Deferred:** the phone re-test of the CSRF fix, the packaging repository's creation, and Track B's B0 spike, all already recorded as open.

**Verification gates:** `gofmt` and `go vet` clean (including `-tags=integration`); `go test -race -count=1 ./...` green across the tree; UI typecheck clean and 523 tests green; `make test-integration-fpp` green at 29 cases including the newly enabled test, twice (before and after the harness fix, the first run failing exactly once on the timeout equality above); the fresh-container proof ran the full suite against a previously virgin `fppd`. `golangci-lint` was not run locally (not installed here); CI runs it on the push. The reviewer additionally mutation-tested the CLI test in both directions and verified the seeding payload live against the bench `fppd` with a probe playlist it then removed. CI results for the push are recorded in the Current state block.

---

## 2026-08-15 (Step 9 merged to `main`, and the collision the merge was carrying)

**Goal:** close Step 9. It had been built and acceptance-run on 2026-08-14 and then left unmerged, with the tracked documentation still describing it as in progress and one deliverable living in a repository nothing referenced.

**Completed:** the branch was renumbered, merged, fixed, and the record closed.

- **The ADR collision resolved before the merge, as its own commit.** The branch's ADR-033 and ADR-034 became ADR-035 and ADR-036; 16 references across 7 markdown files. Show mode kept 033, decided by reference count: renumbering it would have touched 21 references across 9 files, 16 of them Go source. `main`'s decision register had already reserved 035 and 036 for exactly this. **034 was deliberately left unused** rather than reassigned, so an older reference to "ADR-034" resolves to nothing rather than to the wrong record.
- **Seventeen files conflicted and four resolutions were not mechanical.** The CLI exit codes 11 and 12 had been claimed twice with different meanings; `classifyProblemResponse` had been refactored on one side and given a new argument on the other; both copy guards had been inverted from a file list to a directory walk on one side while the other added filenames to the list being replaced; and `coordinator.go` had two construction blocks sharing one error-handling tail. Details in the merge commit.
- **One defect, found by reading `coordinator.go` during the merge rather than by any test.** Endpoint ids were never checked against the fixed ids the coordinator registers its own collectors under. `Runner.Add` returns early on a duplicate id, so an endpoint named `fpp-mqtt` would have been accepted, logged as "started its collector", never polled, and would have torn down the real FPP MQTT collector when removed later. Fixed in `validateFPPEndpoints`, the single choke point startup and the API write path already share. **Two tests, both mutation-checked**: one ties the reserved list to the id this package really registers, since the list is held as literals to avoid an import; the other is the test the recovery handoff asked for, that a non-FPP collector on the same Runner survives a reconcile pass. Breaking the loop to reconcile every id it can see empties the Runner, which is the defect itself.
- **The record closed in the same session as the merge**, which is the part that did not happen last time: BUILD-PLAN's Step 9 row, this file's Current state block, ADR-024 decision 7 marked discharged with its evidence, a RES-008 note that schema v7 is run history and does not invalidate its survey, and the packaging repository referenced from three tracked places instead of none.

**Decisions made:** two, both the owner's, both recorded in BUILD-PLAN's Step 9 section and this file's Current state block. **The FPP plugin packaging gets its own public repository under `ShowMeshSystems`**, matching FPP's convention that a plugin is a standalone repository, and it is not created yet. **Release artifacts stay unpublished until the first real-host install**, so CI keeps building and verifying three architectures and publishing nothing, and installs use the `SHOWMESH_PLUGIN_ARTIFACT_BASE_URL` bench override. Neither was blocking; both were asked because the alternative was a state nobody had stated.

**Questions raised with the owner:** the two above. A third was decided without asking, and is flagged here because it is a contract change: **the `showmeshctl` exit-code collision.** Both sides had independently claimed 11 and 12 for different meanings and neither was published, since `origin/main` topped out at exit 10. `main` keeps 11, 12 and 13 and the branch's two moved to 14 and 15, on the same principle that settled the ADRs, and because main's three are an action-outcome family ADR-029 will reuse for every adapter rather than a Resolume-specific set. Reversing it is mechanical if the owner disagrees.

**Deferred:** real-host plugin install, unchanged and by standing owner decision, so RES-015 stays L1. The phone re-test of the `Sec-Fetch-Site`/Origin fallback, which needs the owner's device and two minutes on the acceptance rig. And `scripts/lib/fetch.sh`'s default artifact URL, which points at this monorepo's releases and is either a deliberate cross-repo split or wrong once the packaging repository exists; it costs nothing while the bench override is what runs.

**Verification gates:** all run on the merged tree. `gofmt -l` and `go vet ./...` clean; `go test -race -count=1 ./...` green across 27 packages; `make test-integration-fpp` green across 28 cases against the running bench `fppd`; `make ui-gen-check` byte-identical after regeneration; UI typecheck clean; 523 UI tests green. `ui/src/api/generated/schema.d.ts` was regenerated from the merged `api/openapi.yaml` rather than hand-merged, per the standing rule for that file.

**The lint gate was not in that list until CI said so, and that is the miss worth recording.** `golangci-lint` is a CI gate this session did not run locally before pushing, so the first push went out red. It found 63 issues: 55 mechanical `errcheck` in Track D test files, four De Morgan rewrites, one staticcheck suggestion now suppressed with its reason, and **three symbols nothing called**. Two of those three are Step 9's own, and one of them is a decision leaving its code behind: `macro.stepSafetyClasses` collected every step's ADR-024 decision 11 safety class for the submission-time audit gate that ADR-035 deleted, so it had no caller left. **CI had been red on `main` since 2026-08-14 regardless**, on Track D findings, because a branch that is never pushed is never linted, and the fix landed in the same session as the merge rather than becoming someone else's cleanup.

**The FPP integration workflow is still red on `main` and it is not this step's.** Every `startPlaylist`-dependent primitive fails in CI with `fpp.status is idle, want "playing"` while passing locally. The same failure is on `ec042db` in the 05:42 scheduled run, before the merge, and on three pushes before that. The local bench container carries state a fresh CI container does not, so the local pass and the CI failure are both honest reports about different environments. Left for whoever owns the bench harness, and stated here rather than left in a CI notification.

## 2026-08-15 (Track D driven against a real Arena, and two owner decisions that follow from it)

**Goal:** with the owner's explicit authorisation to open, drive and crash Resolume on the development laptop, run the live-verification checklist that had just been written, and answer the questions D-3's review had left open.

**Completed:** thirteen checks run against Arena 7.23.2 (r51094) with the operator's real `Christmas 25` composition, 18 layers and 36 clips across 3 decks. All thirteen passed. Full record and exact outputs in [the checklist](../bench/TRACK-D-LIVE-VERIFICATION.md) §6. Two owner decisions came back and are now recorded: [ADR-037](../decisions/ADR-037-resolume-references-are-names-not-ids.md) and the answers folded into [D-3a](TRACK-D-D3A-CRASH-RECOVERY-SPEC.md) §7 and §7a.

**The measurement worth keeping** is the steady state, counted through a proxy rather than asserted against a fake: one `GET /product` per 10-second interval and nothing else, with the survey running once at startup and never repeating. Everything else the checklist covers could in principle be faked convincingly. That one could not.

**A near miss worth recording, because it is the shape of a false defect.** Partway through I concluded the CLI was reporting "no Resolume composition has been uploaded yet" while the API returned `200` with the composition, and started writing it up as a confirmed bug in the emergency path. It was not. The shell had lost `SHOWMESH_SERVER`, so `showmeshctl` fell back to its default `localhost:8080` and reached **a Step 8 coordinator left running from a session the previous day**. The lesson is the ordinary one and it caught me anyway: **when a tool and a direct `curl` disagree, check they are talking to the same process before believing either.** The same reflex the capture already recorded as "reproduce it with `curl` before believing either explanation", pointed the other way.

**Two facts about the composition file came out of it, and both constrain ADR-037.** Layers **do** carry user-assigned names, in a nested `<Param name="Name" T="STRING">`, the same shape the parser already reads **clip** names from. (I first wrote "deck names" in ADR-037 and in this entry, and the implementer caught it: deck names are joined from `CompositionInfo/DeckInfo` by id, a different mechanism. Corrected in both.) 13 of 18 layers in the real show have one, including `Peak Only`, `All Front Windows` and `Bedroom Window`, and ShowMesh currently drops all of them, so the CLI prints eighteen bare eighteen-digit integers. And clip names are **not unique**: 36 clips carry 18 distinct names, while columns carry no name attribute at all.

**Decisions made.** [ADR-037](../decisions/ADR-037-resolume-references-are-names-not-ids.md): every operator-facing Resolume reference is a name rather than an object id, object ids stay the only thing on the wire to Arena, references are scoped because names are not unique, unnamed objects get a stable generated label rather than a blank, and an ambiguous reference is an error at bind time rather than a coin flip at showtime. The owner's own words settled it: he could not find the id numbers, which is ADR-029's test failing in the field, and the durability half matters more, since re-authoring a composition mints new ids and would silently break every stored binding.

For [D-3a](TRACK-D-D3A-CRASH-RECOVERY-SPEC.md): the automatic restore runs at any time with an operator toggle, **Show Mode does not gate it**, and the automatic path acts as a named system principal that is never refused for want of an audit write. The second of those **removes scope**: the earlier draft would have made crash recovery the seam that builds ADR-033's mode, and it no longer does.

**Questions raised with the owner:** he asked how ShowMesh controls the Resolume machine when it is not the coordinator, and whether that needs a helper app. **Answered by measurement: it does not.** Arena's REST server binds `0.0.0.0` on port 9080 in his own `Preferences/server.xml`, so the coordinator reaches it over the network exactly as it reaches an FPP host, and nothing in D-1 through D-3a needs code on the Resolume box. The one thing a helper would genuinely add is telling apart "Arena crashed" from "the machine is off" from "the network is down", which are identical from the coordinator's side. Recorded in D-3a §7a as worth revisiting only against that named problem, since a helper means a new deployment target on a Windows or macOS box.

**Deferred:** implementing ADR-037, which is the next build item and is specified but not started. Checks 1.5, 1.6 and 1.7 need hand edits in Arena's UI or sub-second sampling across a restart. A repeat of the whole checklist on the playout machine.

**Verification gates:** the thirteen live checks above. No code changed in this session beyond what the earlier D-3 review pass had already landed and gated.

---

## 2026-08-15 (Track D seam D-3 reviewed and closed: the exported bound that was not one)

**Goal:** review the D-3 action-vocabulary code that landed in `beb972c` with its record deliberately left open, fold the findings back, and close the record. D-3 shipped seven actions, dispatch and confirmation, the API surface, `showmeshctl` coverage and regenerated UI types, green under `-race`, with no review pass, no build-log entry and a specification still reading "Not built". Nothing about it had been accepted.

**Completed:** three review passes on disjoint seams (the adapter core, the API and authorization surface, and the CLI plus guards plus comment density), then three fix waves. Twelve defects fixed, two acceptance criteria amended, two new AST guards, and the comment convention applied to the package that was the repository's worst offender.

### The one defect both reviewers found from opposite sides, and it is Step 7 again

`MaxActionConfirmDeadline` was documented as "the single, exported upper bound on how long ANY call to `Dispatch` will wait", and `internal/coordinator/api` sized its HTTP write deadline from it. **It was not that bound**, and two reviewers established it independently without seeing each other's work.

Three holes. `blackout` read a pre-dispatch baseline for every tracked layer, sequentially, before `dispatchedAt` existed, bounded only per request: eighteen layers at a five-second request timeout is ninety seconds before dispatch is even attempted. The confirmation loop called `check()` first and tested its deadline only *between* attempts, so one in-flight blackout check added another ninety. And `Dispatch` was invoked on a context with no deadline of any kind. Measured on a real clock at three layers, three hundred milliseconds per request and a 1.1-second derived deadline: `unconfirmed` returned at **2.256 seconds**, an overrun that scales linearly in layer count. The fix's own regression test reproduced the reviewer's eighteen-layer figure exactly: **one minute thirty on the fake clock** with the budget check removed.

The consequence is Step 7's defect verbatim, in the file whose comments cite Step 7's defect. The CLI's forty-five-second budget and the server's sixty-second write deadline both expire before the coordinator answers, so `unconfirmed` is unreachable by the only shipped client and the operator is told a transport failure for a healthy conversation with a healthy coordinator. **It lands hardest on `blackout`**, the one action ADR-024 decision 11 insists must get through.

The bound is now composed and every phase enforces its own share, held on the dispatcher's own clock so a fake clock can drive it: a five-second baseline phase checked before each read, a five-second write phase, the thirty-second confirmation clamp, summing to `MaxDispatchDuration`. The handler sizes its write deadline from that plus its own bookkeeping, and the CLI's floor from the write deadline. **Two timeouts on opposite sides of one contract are a single decision, and there turned out to be three sides**: the dispatcher, the handler, and the client. The middle one had been sizing itself off a number the first one was not honouring.

### Three fail-closed inversions, all in the same direction, all found in one step

This project has now caught the fail-closed inversion four times, and three of them were in this diff.

**A baseline read that fails must not refuse a stop.** "If the baseline cannot be read, the action reports why" was implemented as a refusal for every action. Refusing `launchClip` costs only that the clip does not start. Refusing `blackout` because a *read* failed is the same inversion ADR-024 decision 11 settled for the audit write. `blackout` and `clearLayer` now dispatch anyway and report `unconfirmable`; blackout's confirming predicate is absolute rather than a delta, so the baseline only ever fed the already-satisfied test. **Owner decision, and reversible.**

**A stale identity reading must not refuse a stop either.** The identity gate needed a freshness fence, and unlike the deck term it cannot be re-read cheaply, so it took an age fence set deliberately to the same fifteen minutes at which the dashboard renders that reading stale. But surveys are event-driven and Show Mode closes the WebSocket, so a coordinator sitting quietly for fifteen minutes would have refused `blackout`, permanently until something else triggered a survey. **Staleness is a fact about ShowMesh's own evidence pipeline**, and an identity of `unknown` or `false` is a fact about the composition; the first no longer refuses an exempt action and the second still refuses every action.

**And the one that says why this keeps happening.** Each of the three was written by someone applying a rule correctly. The rule is "do not act on evidence you do not have". What it misses every time is that **a refusal is not a null action**: it is a decision to leave the wall lit, and per ADR-024 decision 7 it fires no fallback, so it is strictly worse than the coordinator being switched off. Before writing a guard, name what the refusal leaves running.

### The deck term rested on a reading that could be arbitrarily old

§3.4 says the `selected` reading is fenced like any other evidence and names the failure by name: deciding "deck mismatch" from a reading the operator has since changed. As built it read `selected` off the cached survey snapshot with **no age check at all**, while the same reading renders `stale` on the dashboard at fifteen minutes. Under Show Mode the snapshot freezes indefinitely, so a forty-minute-old reading would refuse a clip on a deck the operator selected in Arena's own UI half an hour ago.

An age fence is the obvious fix and it is the wrong one, because any threshold either refuses legitimate actions or trusts stale ones. **The deck term now rests on a targeted `by-id` read of the clip's own deck taken at decision time**, which answers the question directly. That changes acceptance criterion 3 from "no HTTP request at all" to "exactly one `by-id` deck read, no clip read, no write", and the amendment is recorded in the specification rather than left as a quietly failed criterion.

### Six tests that passed whether or not the bug was present, and one that hid one layer down

The project's recurring lesson, and this pass ran the mutations rather than reasoning about them.

**Acceptance criterion 4 had no real test at all.** Replacing `deriveClearDeadline`'s body with a flat constant left the entire package green; deleting blackout's max-over-affected-layers derivation was also green, and blackout's deadline row had no test whatsoever. The existing test measured a wall-clock difference **the fake itself produced**, via a delay field the test set, entirely independent of the deadline it claimed to be checking. Rewritten as a state assertion: a clear resolving at 2.59 s must confirm against a 2.5 s transition and must report `unconfirmed` against a 0.1 s one.

**Criterion 1 was tested for one of its three named cases.** With the post-dispatch fence forced true, the clip test failed and the layer-clear and column tests both passed. **Criterion 6 had two decorative tests of three**: with the identity gate disabled they still passed, because the fake refused for an unrelated reason.

And the sharpest one. Adding the missing `ConfirmedAt` assertion to the layer-clear test **still did not catch the mutation**, because the fake's own delay advanced the clock enough that the assertion held with the fence removed. It only became load-bearing at zero delay. **A decorative assertion can hide inside the fix for a decorative assertion**, and the only way anyone found out was running the mutation a second time after the fix.

### The confirmation poll was a hundred times its own comment

§4.3 asks for "1 to 3 by-id reads at the moment of the action", which was never achievable: the evidence arrives when the transition finishes, so confirmation has to be a poll. At a flat fifty milliseconds, `launchClip` issued about forty-one reads across its two-second deadline and `blackout` at eighteen layers could reach the low thousands, each layer read being roughly sixty-two kilobytes on the operator's composition. The constant's doc comment said "tens, not thousands". Arena's crash is a use-after-free in its own HTTP response serialiser, sensitive to connection churn, so **understating this seam's own request volume by two orders of magnitude is the wrong direction to be wrong in.** The poll now starts at twenty-five milliseconds and doubles to a five-hundred-millisecond cap; a single-object action went from forty-one reads to nine, with a test that fails above twelve.

### Two guards that should have existed since D-1

The package had an AST guard for "no `GET /composition`" and none for its other two standing prohibitions, which the D-1 review had already flagged. Writes are what made it worth closing: **a positional path is the single most likely wrong thing a future builder adds**, and OSC is what the original Track D design called for before the capture reversed it.

Both are AST-based rather than byte greps, for a reason the existing guard already wrote down: `doc.go`'s own prose states these rules, so a grep fails the build on the comment that documents the rule. The positional guard splits string literals on `/` and requires `by-id` after any collection segment, which passes every real path in the package and fails `/composition/layers/3/clips/2/connect`, the `%d` formatting version, and the bare-collection prefix a concatenation would leave. It bans `/composition/objects/` outright, since that is the OSC shortcut-binding space. The OSC guard is an import check plus a UDP-socket AST check, and it deliberately does **not** match the word "position": `idmap.go` legitimately resolves positional attributes out of the composition file into ids, which is exactly what ADR-032 asks for, so a guard on the word would fail the build on the code implementing the rule.

### Smaller, and each one is a shape worth recognising

A **replay observed mid-flight emitted `"outcome": ""`**, which this endpoint's own schema forbids. FPP hit the identical race and documented it, carrying the empty value in its enum with a stated meaning; D-3 copied the code path and not the contract. Worse, it was permanent for any row stranded by a restart mid-dispatch, because the startup reconciliation pass skipped every row that was not FPP's, so that key would replay a blank outcome for the life of the database, under a schema comment claiming stranded rows are resolved before a client can see them.

**A Resolume URL and object id reached the operator-facing reason string.** `ClassifyError` had no vocabulary entry for connection reset, so it fell through to the raw error, and a reset mid-response is the documented signature of the Arena use-after-free this track is engineered around. The existing copy guard could not see it because it walks string literals in the API package and this text exists only at run time, in another package's error value.

**The audit entry's `OutcomeState` carried the wrong vocabulary entirely**, filling a field documented as ADR-020's evidence states with this endpoint's five-word outcome words. The schema had it as an open string, so nothing caught it, and an audit reader filtering on evidence states would have silently dropped every Resolume entry.

**`refused` shared an exit code with `409`**, two different facts with different remedies, in a CLI whose own doc comment argues that collapsing distinct facts sends a retry script to the wrong branch.

**Decisions made:** two, both recorded as dated amendments in [TRACK-D-D3-SPEC.md](TRACK-D-D3-SPEC.md) rather than as new ADRs, because both apply ADR-024 decision 11's existing principle rather than establishing a new one: an exempt action is not refused for want of a pre-dispatch baseline read, and an exempt action is not refused for a stale identity reading. Acceptance criterion 3 was amended in the same file. [ADR-033](../decisions/ADR-033-show-mode.md) was added to the decision register, which had no row for it, and ADR-035 and ADR-036 were reserved there for the `step-9-wave-3` branch's two ADRs, which are numbered 033 and 034 on that branch and collide.

**Questions raised with the owner:** one, still open and recorded as §9 of the D-3 specification. `ActionParams` holds the numeric Resolume object id parsed out of the `.avc`, and the wire contract passes it as a string while describing it as a ShowMesh reference resolving through the stored id map. Resolving a raw Resolume id against a map keyed on raw Resolume ids is not an indirection, and ADR-029's point is that rebinding once keeps every macro correct: as built, re-authoring the composition changes ids and every stored binding starts silently refusing. Both reviewers reached it independently. The two readings are "D-3 scoped reference to mean the id out of the file, and nobody recorded that", or "the reference layer is missing and belongs with the Show object in D-4 or Track E". **Nothing was changed in the code pending the answer.**

**Deferred:** the crash-recovery seam and D-4, which are the next build work. The reserved-collector-id fix is assigned to the Step 9 merge session and was deliberately not duplicated here.

**Verification gates:** `gofmt`, `go vet`, `go test ./... -race`, and `make ui-gen-check` all green. Every acceptance-criterion fix was verified by mutation: the production behaviour was broken, the named test was confirmed to fail, and the code was restored. **All of it is unit-test evidence.** [docs/bench/TRACK-D-LIVE-VERIFICATION.md](../bench/TRACK-D-LIVE-VERIFICATION.md) is the owner-run checklist that would change that for D-2 and D-3, and it has not been run.

---

## 2026-08-14 (Track D seam D-1: the Resolume adapter's read-only foundation, and a crash in Resolume)

**Goal:** build [TRACK-D-ADAPTER-SPEC.md](TRACK-D-ADAPTER-SPEC.md) §4's D-1 row and nothing past it — the REST client, the WebSocket held purely as a change signal, the object-id resolver, and the reachability observation — verified against the running Arena rather than against the test suite.

**Completed.** `internal/coordinator/collector/resolume` (client, minimal composition decode, resolver, adapter with its own resolve loop, watcher, collector), config (`SHOWMESH_RESOLUME_URL`, `SHOWMESH_RESOLUME_ID`), wiring in `internal/coordinator/resolumewiring.go`, `resolume` added to the API's `resourceKind` vocabulary and to `api/openapi.yaml` with the UI types regenerated, and `ResourceResolume` added to `pkg/observation`. Two signals ship: `resolume.reachable` and `resolume.product`. Nothing from §5 beyond those, no action from §6, no §3.7 conjunction, no §3.8 identity, no UI, no CLI.

**Verification, against a real Arena 7.23.2 and a real coordinator binary.**

- `resolume.product` = `Arena 7.23.2 (r51094)`, `resolume.reachable` = `true`, both `current`, with `source`, `quality`, `observedAt`, `collectedAt` and `validForSeconds`.
- Arena stopped: both signals `collection_failed`, reason `connection refused`, no value, `observedAt` null. Never healthy, and never a `false` that looks like a measurement.
- **Parameter ids re-resolved across three Arena restarts with no coordinator restart.** Object fingerprint `30884728` all three times; parameter fingerprint `0f233ab2` → `45996520` → `af7ffd79`. That is the capture's 14/14-vs-0/14 finding reproduced by ShowMesh's own code.
- WebSocket wake-up → REST read: a clip connect produced a nudged poll **126 ms after dispatch**, 5.4 s into a 10 s cadence. Consistent with the capture's 102–134 ms full-push latency on this machine. No value was read out of the socket.

**Two defects the live run found that the suite did not, and one the review found.**

**The resolver caught the load window and never recovered.** Arena restart, WebSocket accepted at t≈1.5 s, resolver held `clip_count 27, layer_count 3, column_count 9, deck "empty"` — Arena's default empty composition, exactly §7.2's prediction. Ninety seconds later Arena held `Christmas 25` with 18 layers and the resolver still held ids from a composition that no longer existed. Root cause: the resolve was one-shot on a **transport** event, and the transport comes up before the composition does. The Adapter now owns a serialized resolve loop with a bounded convergence window, which also fixed three review findings sharing that root cause — a failed resolve was never retried, backoff reset before a connection had proven itself, and the callback ran synchronously inside the WebSocket read loop for up to a 30 s composition timeout.

**A persistently failing WebSocket dial was completely silent.** `recordError` wrote to a `WatcherStats` struct that no production code read — `grep '\.Stats()'` outside tests found only an unrelated probe binary. Arena was gone 3.5 minutes and logged nothing. Fixed by logging dial failures rate-limited and putting every counter on the connect and disconnect lines. The counter that claimed a wrong discriminator bound would be "findable in the field" now actually is.

**The configuration `PUT` could create a boot loop**, and this is Step 7's lesson repeating in the same repository. The new fatal startup check on the Resolume/FPP id collision had no matching refusal on the write surface, so `{"id":"resolume"}` in an endpoint list would be accepted with `200`, activated, audited, and then refuse to boot under `restart: unless-stopped`. The identical guard for `SHOWMESH_FPP_MQTT_HOSTS` sat two files away with a doc comment calling it "Defect 4".

**Also fixed from the review:** `ObjectFingerprint` folded in deck-scoped clip and column ids, so the diagnostic built to prove object ids survive a restart gave two different answers depending on which deck was selected — false for any operator not on the default deck, and invisible because both fixtures shared one. A null or absent parameter envelope was indexed as successfully resolved, returning a fabricated zero with `ok == true`, which is `"ma": null` in a second vendor's API. An unrecognised WebSocket `type` was silently dropped while the ambiguous branch one line above fired a wake-up on the same reasoning. `TestWatcherRunLeavesNoGoroutineAfterCancel` **passed with the behaviour it names removed** — the test server's handler slept 3 s inside a 5 s window, so the server closing ended the read, not the cancellation.

**Decisions made:** OSC is absent from the adapter entirely, per §3.1; parameter-id non-persistence is enforced structurally by `ParameterID.MarshalJSON` always returning an error rather than by a comment; `resolume.product` ships alongside `resolume.reachable` because both come from the same 64-byte read and the capture makes a product change a revalidation trigger for the whole specification; the resolver indexes a closed, named set of parameters rather than the whole tree; and change-driven re-enumeration is bounded to a convergence window after each connect rather than running on a show-time cadence, which is a direct consequence of the crash below.

**Questions raised with the owner:** one, and it is the significant output of this session. **`GET /composition` crashes Arena 7.23.2** — four `SIGSEGV`s with byte-identical faulting frames, the fourth from `curl` alone with no ShowMesh running. Idle, `/product` polling and holding a WebSocket were each run as controls and none crashed it. Recorded as the capture's §14 with what it does and does not establish. The decision the owner has to make is how much of Track D may depend on enumerating the composition at all, given §2.3 leaves the full read as the only way to do it.

**Deferred:** everything in §5 beyond the two signals, the §3.7 readiness conjunction, §3.8 composition identity, the action vocabulary, `showmeshctl` and the UI — all D-2 through D-4. `null`-vs-absent is modelled for `active_clip` and `transport.controls` only; every other leaf still collapses to a zero value, which is latent now and live in D-2, where `"bypassed": null` → `false` → "not bypassed" would make the readiness conjunction read healthy on a layer it knows nothing about. That is recorded in a comment naming the D-2 consequence. The review also noted this package has no import-graph or AST guard enforcing "no OSC, no positional addressing" the way `internal/coordinator/collector/fpp/importgraph_test.go` guards its own prohibitions; worth adding before D-3 makes writes real.

**Verification gates:** `gofmt`, `go build`, `go vet`, `go test ./...` and `go test -race -count=10` on the resolume package all pass, `go mod tidy -diff` is clean, UI typecheck clean and 401/401 UI tests pass. `gorilla/websocket v1.5.3` moved from indirect to direct and **no new module entered the graph**; it is pure Go, so ADR-012 is unaffected. Acceptance: §10's criterion 1 is met for the two signals D-1 owns, and criterion 5 is met for the parameter-id half — the adapter re-resolves across an Arena restart without a coordinator restart. Criterion 5's other half, that the adapter does not report the show as present during the load window, is **not** met and is not D-1's to meet: it needs §3.8 and is D-2.

**The operator's installation was left as found.** Arena was restarted several times and one clip was connected and disconnected during verification; final state is 18 layers, 0 connected clips, layer 1 at `master 0.9173828125` / `bypassed false` / `transition 2.5`, deck `Main` selected, which is byte-for-byte the baseline the capture recorded. `Christmas 25.avc` still carries its 2025-12-20 mtime, because Arena never wrote it.

## 2026-08-14 (Step 9 wave 3 acceptance: eleven criteria run, three of this project's own rules reversed)

**Goal:** finish Step 9 wave 3 by running the acceptance criteria against a running coordinator rather than against the suite, which is where this project's defects have consistently been found.

**Completed:** the eleven criteria that had no evidence were run against the acceptance rig (throwaway coordinator, bench `fppd` container, three throwaway brokers, the UI container, real Chrome). All 22 now have evidence. Nineteen passed as written. Three findings needed owner decisions, all three were taken, and all three produced code changes that are proved live.

**What passed, with the number that is the evidence.** Criterion 6, a `409` carrying its own problem type and a `conflictingRunId` field. Criterion 17, all four idempotency cases, with the two 409s distinguishable by `type`. Criterion 19, broker routing proved in both directions: answering on the wrong broker left the step `unconfirmed` at 20.0 s, answering on the right one confirmed at 2.0 s, which is what pins the *wait* rather than only the publish. Criterion 10, `reduced` rejected with its own code, and absent, `null` and unknown-class each rejected differently. Criterion 16, an in-flight run present in `/snapshot` for a client with no stream history. Criterion 22, both retention bounds fired (50,130 rows to 50,000), zero orphaned steps, and a pruned command rendering `not_retained`. Criterion 13, the census over a four-step run showing exactly four `POST /api/command` and no other non-`GET`. Criterion 12, the full suite plus `test-integration-fpp`, with no Step 8 test touched by the §4 refactor (two were touched later by the recorded nudge deletion, one by wave 2's copy-guard inversion). Criterion 21 through both clients. Criteria 8 and 9, all four plugin classes distinguishable in the local status record, and the buffer surviving a `404` and a `409` while flushing on `2xx` into coalesced `macro.run.prior_failure` events.

Criterion 1 was re-measured for free during the census: **0.509 / 15.010 / 0.507 / 15.019 s** against a 20 s deadline, reproducing the alternating pattern the nudge deletion was decided on.

**Decisions made:** three, all owner decisions, all recorded as ADRs rather than as code comments.

**[ADR-035](../decisions/ADR-035-a-run-always-runs-every-step.md): a run always runs every step.** Two separate mechanisms were dropping commands, and both were specified, reviewed and shipped on purpose.

The first was the audit gate. With `audit_log` genuinely unwritable, a macro of `[stopPlaylist, startPlaylist]` was refused **in its entirety** with `503`, so the stop did not run, because one non-exempt step made the whole run refusable. STEP-9-SPEC §2.5 contained **both** the per-step rule and the all-exempt submission gate, in adjacent paragraphs, and the implementation followed the second. The owner's rule replaced both: "we cannot risk the show because a logging or audit system is down, thats not how show critical infrastructure works." Every step now dispatches whatever its safety class, carrying `attributionDegraded`.

The second was the abort default, and it was found by the owner reading a boundary this session had *assumed* rather than asked about. A failed step suppressed every step after it. `onFailure` now defaults to `continue`; `abort` survives as an explicit per-step choice, which is an operator deciding rather than ShowMesh deciding for them.

**That second change forced a third, and it is the interesting one.** `completed` was keyed on whether the run aborted. Once a failure no longer aborts, that made a run whose first step failed and whose later steps succeeded report `completed: true`. Those were the same flag only because a failure always stopped the run; they are different facts and are now computed separately. Leaving it would have been the "reports success regardless" shape ADR-029 decision 4 names by hand as worse than no report at all.

**[ADR-036](../decisions/ADR-036-dispatch-configuration-applies-without-a-restart.md): configuration that governs dispatch applies without a restart.** Criterion 20's in-flight half did not hold: removing an endpoint mid-run returned `200` and the run's next step dispatched to the removed endpoint and **confirmed**. The endpoint list was captured at process start. The coordinator was not lying about this — every response carried `restartRequired: true` with a sentence explaining exactly that — and **being honest in the response turned out not to be the same as being safe**, because the operator reads the response at the moment of the change and meets the consequence hours later. The owner's decision was to follow the specification instead of documenting the gap.

The fix has two halves and the second is the one worth recording: **live resolution alone would have been a worse bug than the one being fixed.** An endpoint added through the API would have become dispatchable while nothing polled it, so every command against it would dispatch and then fail to confirm, which reads as broken hardware rather than as configuration that has not landed. So `collector.Runner` gained the dynamic registry its own doc comment had ruled out on purpose, and the collector set is reconciled on a ten second interval chosen against the 20 s confirmation deadline. Measured live: `PUT` at `T`, collector running and first poll complete at `T+3s`; and the mid-run removal now resolves step 2 `failed` with `no FPP instance with id "bench-fpp" is configured`.

**The browser could only sign in on `localhost`, and this one was invisible to every test.** Same page, same `POST`, same credentials, only the origin differing: refused from `http://<lan-ip>:18081`, `200` from `http://localhost:18081`. **Chrome sends no `Sec-Fetch-*` header at all to an origin it does not consider potentially trustworthy**, which is every plain-HTTP LAN address, and ShowMesh terminates no TLS. ADR-024 decision 6's cost estimate named only "Safari before 16.4", so the refusal an operator got on Chrome 151 told them to update Safari. The predicate now accepts an `Origin` whose host matches when `Sec-Fetch-Site` is absent, and refuses when neither is present.

**ADR-024's argument against that fallback was right about the mechanism, and its prediction arrived within minutes.** It warned that a proxy rewriting `Host` would break an `Origin` comparison and create pressure to trust `X-Forwarded-Host`. `ui/nginx.conf` forwarded `Host $host`, which strips the port, so the browser said `<ip>:18081` and the coordinator heard `<ip>`, and every sign-in was refused over a port mismatch nobody could see. **The fix was to stop the proxy rewriting `Host` (`$http_host`), not to start trusting a forwarded header** — which is what ADR-022 decision 3 asks for independently. The prohibition stands; only the input to the comparison changed.

**Questions raised with the owner:** three, all answered. Finding 1 was held for an explanation and then decided ("make it work immediately"). Finding 2's first framing was rejected as badly worded and replaced with the owner's own rule, which was stronger than either option offered and also corrected an abort boundary this session had assumed without asking. Finding 3 was approved without qualification, with the standing context that this runs on an isolated show VLAN with no internet and only trusted hosts.

**Deferred:** the branch is **not merged and not pushed**. An integration merge of `main` (Track D seams D-1 and D-2a) into this branch conflicts in fifteen files including `ui/` and the generated API types, and merging is the owner's call rather than a tidy-up. The BUILD-LOG "Current state" block is therefore **not** updated here; it belongs to whichever session lands the merge, and updating it on a branch that has not integrated would describe a repository that does not exist yet.

**Verification gates:** `gofmt` and `go vet` clean; `go test -race -count=1 ./...` green; `make test-integration-fpp` green; UI typecheck and 496 tests green; generated API types regenerated from `api/openapi.yaml`. Ten tests asserted rules that this session reversed, and **every one was rewritten to assert the new rule rather than deleted**, including one whose original assertion ("the two policy defaults must differ") would now fail on correct code while proving nothing, and which was rewritten to prove the property that actually mattered (the two axes are independent) by moving one at a time. The two new `collector.Runner` tests were mutation-checked: breaking Add-after-Run and breaking Remove-cancels each made the matching test fail.

**Not verified:** anything on real show hardware. The plugin ran against the bench `fppd` container, per the owner's standing decision, so RES-015 is not raised and the on-host install path, permissions and packaging remain deferred. The browser half was Chrome on macOS only; the phone was not re-tested after the `Sec-Fetch-Site` fix, and that is the device the fix exists for.


---

## 2026-08-14 (Track D: Resolume's control surface captured, and the adapter specified against it)

**Goal:** capture what Resolume Arena actually exposes over REST, WebSocket and OSC before any adapter is designed, on the reasoning that Step 8's FPP capture overturned four plausible assumptions and Track D's entire adapter design rested on documentation and forum posts. Then specify the adapter against the capture.

**Completed:**

- [`docs/bench/resolume-control-surface.md`](../bench/resolume-control-surface.md), the capture. Arena 7.23.2 (revision 51094) on macOS 26.5.2, arm64, driven live: REST path inventory against the application's own served OpenAPI spec, WebSocket protocol read out of the bundled example app's bundle, OSC input tested from a bound socket and OSC output captured by temporarily pointing it at loopback, confirmation latency measured over eight runs, four restarts, and a deck-scoping test.
- [`docs/build/TRACK-D-ADAPTER-SPEC.md`](TRACK-D-ADAPTER-SPEC.md), the implementation specification for D1–D4, in four seams with read-only first.
- Corrections in place, all dated, to [`TRACK-D-resolume.md`](TRACK-D-resolume.md) (four claims), [`RES-001`](../research/RES-001-resolume-smpte-behavior.md) (four claims plus its open-item list and its decision section), [`BUILD-PLAN.md`](BUILD-PLAN.md) (the Track D line and the retired page-race cut), and the research tracker row.
- [`docs/README.md`](../README.md) gained a bench-captures section; neither capture had been indexed.

**Decisions made:**

- **OSC is not used for control, at all, in v1** (spec §3.1), and Resolume's OSC output is not used for observation (§3.2). Both are reversals of Track D.
- **One authority for confirmation**: a targeted REST `by-id` read. The WebSocket is a wake-up and never an authority, and no observed value is ever taken from a WebSocket message (§3.4). This exists as a decision because of Step 7's `precedence.go` defect, where a shared resolver was bypassed by the one path that most needed it. One authority means there is nothing to arbitrate.
- **Deadlines are derived per action from `layers[i].transition.duration`**, never fixed (§3.5), and a deadline expiring produces `unconfirmed` rather than `failed`.
- **Parameter ids are never persisted, cached across a reconnect, or written to configuration** (§3.6).
- **Composition identity is asserted structurally, by the expected clip ids resolving, never by name** (§3.8).
- The adapter is treated as an [ADR-029](../decisions/ADR-029-logical-actions-and-integration-bindings.md) integration target rather than an [ADR-016](../decisions/ADR-016-controlled-devices-and-control-providers.md) controlled device, which is the smaller and reversible commitment while RES-014 is unresearched.

**Questions raised with the owner:**

- Whether "page" means deck. **It does**, and he uses both words interchangeably. That made the race testable, and it turned out to be a clip race rather than the layer race Track D describes.
- Whether the confirmation model needed rethinking. **No**, but it needed the derived deadline and a single authority; his framing was that all signals combine into one official confirmation, which §3.4 implements as one authority plus wake-ups.
- How often Arena restarts in practice. **It runs 24/7 once the show is up**; the only restarts are deliberate, or a new composition version arriving from another computer. That promotes the untested composition-swap case above the restart case.
- Whether ShowMesh should write Resolume configuration. **No.** Configuration belongs to the programmer, in Resolume, before the show. The one exception he wants later is SMPTE drift detection with a fix-it action, which needs show configuration that does not exist yet.

**Deferred:**

- **D0, the timecode bench.** Untouched by design: it needs an LTC generator and a cable, and RES-001's fault behaviour stays L0.
- A **controlled save-and-reload** to measure a composition swap without a restart. The identifier question was answered observationally from six of the owner's real `.avc` files, which is enough to build on; what the API reports *during* a swap is not measured, and given the restart's loading window, assuming it is atomic would be unwise.
- Whether the crossfader is an eighth term in the layer-readiness conjunction.
- Connect-to-photons latency, which needs a camera or capture card. Only connect-to-observable-state was measured.

**Verification gates:** none run. **No ShowMesh code was written or changed this session**, so no test or CI gate applies. The capture's evidence level is L2 for Arena 7.23.2 on the machine described in its provenance table, which is **not the deployed show host**: protocol and schema findings should travel, and every timing number must be re-measured on the show machine before a deadline is set from it.

**One correction made mid-capture, recorded because the error is the instructive part.** An initial 16-operation tally read as `parameter_update` dropping events, which would have been a serious finding about the WebSocket. It was wrong: the harness was sampling inside the 2.5 s layer transition, during which a clip legitimately stays `Connected`, so the parameter had not changed at the sample points. Re-run with transition-aware waits it was 12/12 with no drops. **A test that samples faster than the system settles reports a defect that is not there, as confidently as one that samples slower reports success that is not there.**

---

## 2026-08-14 (Step 9 wave 2: the macro layer, the run API, and a command that confirmed while doing the wrong thing)

**Goal:** build STEP-9-SPEC §13's wave 2 on top of the merged wave 1: the two configuration kinds, the macro executor, and the API surface over both.

**Completed**, in three seams, two in parallel and the third alone:

- **`internal/coordinator/config/`**: the `show.action` and `show.macro` payloads, codecs and validators, the `SHOWMESH_INTEGRATION_BROKERS` declaration, and an `FPPPrimitiveRegistry` interface implemented in `internal/coordinator/api/showaction_registry.go` so the two kinds validate against the Step 8 registry rather than a second copy of the primitive list.
- **`internal/coordinator/macro/`**: the executor. Run submission with revisions pinned, the three-way run idempotency rule ahead of the overlap guard, sequential step execution under the two policy axes, per-step audit exemption, the five-mode MQTT response contract, startup reconciliation, and coalesced prior-failure events.
- **`internal/coordinator/api/`**: seven new routes, the v1 wire types, `api/openapi.yaml`, in-flight runs in `/api/v1/snapshot`, a `macroRun.changed` stream event, and the wiring that builds one broker manager per declared identifier and runs reconciliation before the server listens.

**The seam decisions, taken by the orchestrating session before any builder started**, because each has a wrong answer that is cheap to reach and expensive to undo. The import direction is forced: wave 1 exported the FPP dispatch seam for the executor, so `macro` imports `api` and `api` may never import `macro`, which puts every crossing type in `api/macro_seam.go` and is now enforced by a test. `config` may not import `api` either, so it declares the primitive-registry interface it needs and `api` supplies the adapter.

**The defect worth carrying forward, and it is the sharpest one this step has produced.** A macro `setVolume` step dispatched volume **0** and reported `confirmed`. The config write path normalizes params to `int64`; storing marshals that to JSON; resolving unmarshals it back into `map[string]any`, which yields `float64`. Every integer-valued primitive reads its own parameter through a `params["x"].(int64)` assertion whose `ok` is deliberately discarded, because at the command endpoint the value genuinely cannot be anything else. Through the macro path it can. So the dispatch, the desired state and the confirmation predicate all read the same zero, and a correct-looking run went green while the show played muted. Fixed by re-deriving params through the same registry the write path uses, never by coercing `float64` to `int64`, which would be a second normalization rule free to drift from the first. Now in LESSONS.md.

**Five more found by review and each fixed with a test that was broken first and watched to fail.** An FPP host that was powered off resolved `unconfirmed` and the run reported `completed: true`, so a four-step macro against a dead host dispatched nothing and claimed every step dispatched; `FPPCommandOutcome` gained an explicit `DispatchFailed`, because the obvious discriminator, `collection_failed`, is also what a failed read of the coordinator's own observation store returns, and keying on it would have pushed a monitoring gap onto the failure axis. `Reconcile` reported `confirmed: true` for a run in which nothing ever ran, by starting from true and skipping unresolved steps. An MQTT step recorded a `dispatchedAt` on paths where no publish was attempted. The prior-failure event writer used a caller-supplied class string as its coalescing key, so 50 invented classes wrote 50 events into a retention-bounded table, and a report carrying only a dropped count wrote nothing at all. And a raw Go error reached the operator, package path and internal URL included, in the run's own reason, while a doc comment two files over asserted that never happened.

**Decisions made:** ADR-031 is unchanged. STEP-9-SPEC §5.3 now records the two payload keys where an absent value carries meaning and why each is safe, §6.3 records that its own reservation mechanism does not fit the seam it targets, and `v1.Problem` gained `conflictingRunId` so the macro-run conflicts name their run in a field rather than in prose.

**Questions raised with the owner:** three, all answered the same day. Wave 2 is committed on the branch and not pushed. **The reviewer's second recommended scope cut, the show.action UI authoring surface, was declined**, so wave 3 ships authoring for both kinds in the browser and the schedule pressure the reviewer was answering lands elsewhere; STEP-9-SPEC section 13 records that criteria 8 and 9 are what must not absorb it. And the nudge margin is **measured before anything changes**: acceptance criterion 1 already produces the number, and changing shipped Step 8 behaviour ahead of it would be acting on a plausible reading rather than on what the system did.

**Deferred:** `NextNudgeAt` still has no production consumer. `Dispatch` owns the whole nudge-then-poll cycle and returns resolved, so there is no executor-owned confirmation read for a reservation to schedule. The starvation §6.3 describes is real and unmitigated, and §2.2's correction is what keeps it to latency rather than a stopped show. The identified fix is a re-nudge inside `confirmFPPCommand`'s existing tick; per the owner's decision it waits on criterion 1's measured latency, and if that margin holds the export becomes a deletion rather than a fix.

**Verification gates:** `go build`, `go vet` and `gofmt` clean across the repo, the full Go suite green with `-count=1`, and `make test-integration-fpp` green at 28 cases against the bench `fppd`, with no Step 8 test edited. The wave's acceptance criteria are not yet claimed: they are verified against the running stack in wave 3, and the criteria this step's clients exist to exercise have no clients until then.

---

## 2026-08-14 (Track C stops depending on one interface, and Track D stops depending on Track C)

**Goal:** find what could start in parallel, given that Step 9 is building, the owner holds Track B's bench queue, and the fixture-identity work is in the working tree.

**Completed:** two blockers removed, both of which were narrower than they read.

**No specific audio interface gates [Track C](TRACK-C-audio-node.md).** The track opened with a twenty-minute check that outputs 3/4 on a purchased Behringer U-Phoria UMC204HD were not a hardware mirror of 1/2, and gated everything behind it. The order turned out to be a backorder and the unit is widely out of stock, which is the occasion for the change and not its reason. **The reason is that [ADR-018](../decisions/ADR-018-program-and-ltc-share-a-clock-domain.md) names a property, not a product.** The engine is now built against whatever channel count and output addressing the audio stack reports, and the ADR-018 placement constraint is enforced from advertised capability attributes, so a node whose interface cannot supply a discrete output outside the program pair is refused placement by the coordinator rather than discovered by a listener during a show. That was already C5's job; it is now load-bearing rather than last. The tone test survives as a per-device commissioning check that blocks **that interface** rather than the track, because the mirror problem is a hardware property only partly visible to software: a driver can report four outputs on a unit that routes the second pair from the first downstream of anything ALSA can see. **ADR-018 is unchanged and needed no supersession**, which is the test that this was a delivery change and not a constraint change.

**[Track D](TRACK-D-resolume.md)'s D0 does not wait for Track C.** That document said nothing in the timecode half could be benched before the audio node generates LTC, and that is false: **D0 needs LTC, not ShowMesh's LTC.** Any working generator answers RES-001's open question, which is what Resolume does when timecode is late, absent, jumps, or restarts. The finished chain still runs from the audio node, so the tracks converge before day-0; the bench does not. Corrected in the track document, in BUILD-PLAN's track list, and in RES-007.

**Decisions made:** both above, by the owner. Recorded in TRACK-C-audio-node.md, TRACK-D-resolume.md, BUILD-PLAN.md's track list and its unsequenced-entry history, and [RES-007](../research/RES-007-audio-node-architecture.md), whose 2026-08-13 purchase note is superseded in place rather than deleted. `*.fseq` and `*.eseq` were added to `.gitignore`: show media belongs on a scratch path outside the repository, and this is the backstop rather than the policy.

**Deferred:** an FSEQ format survey was proposed and withdrawn. The owner is holding the channel-model question until Track D surfaces it, and the container format is a layer below that question rather than an answer to it, but the ordering is his call and the shape was wrong for where the work is.

**Next:** Track D starts with a capture of what Resolume 7.23.2's REST, WebSocket and OSC surfaces actually expose, against a local Arena on the owner's Mac, before any adapter is designed. **This is the Step 8 ordering applied to a second vendor**: that step captured FPP's real command vocabulary before naming a single command and immediately overturned four assumptions that read as entirely plausible. Everything in D1 through D4 currently rests on documentation and on forum posts that are bot-gated even to read. The deliverable is `docs/bench/resolume-control-surface.md` and no Go code.

**Verification gates:** none run. No code changed this session.

---

## 2026-08-14 (Deployment identity removed from the tracked tree)

**Goal:** settle the open item at the top of this log. The owner's constraint was that host names and addresses must not appear in the fixtures in any form. He had rejected the options offered on 2026-08-13 and asked that the question be re-derived rather than re-argued, so this session investigated first and proposed second.

**Investigation, run as four parallel agents before anything was changed.** Inventory of every identifier in tracked files, git archaeology on how the fixtures came to exist, a map of how tests actually consume them, and a survey of the project's own rules against outside prior art. Four premises in the original framing turned out to be wrong or much weaker than recorded, and they are listed in the settled block at the top of this log. The short version: the files were never verbatim captures, `"ma": null` is in none of them, exactly two assertions depend on a host name, and the scope was roughly three times what the note said and included classes the note never mentioned.

**The reframing that made the decision easy.** The question was posed as "why is this shipped," and the answer is that it is not. The final image carries the binary and the licence, Go excludes `testdata/` and `_test.go` from every build, the UI fixtures are imported only by tests, and production config defaults are empty with host identity read off the device at run time (`internal/coordinator/collector/fpp/signals.go:105`). Nothing about the operator's environment is baked into the running system. What existed was publication in a public repository, which is a smaller problem with a cheaper fix, and separating the two is what turned a stalled decision into a mechanical one.

**What changed.** 292 substitutions across 37 files and 13 fixture renames, applied consistently to fixtures, test source, production doc comments, filenames, MQTT topic strings, URLs and documentation. Host names became `fpp-player`, `fpp-remote-a`, `fpp-remote-b`, `fpp-ghost`; addresses became RFC 5737 TEST-NET-1 values, with one third-party target moved to TEST-NET-2 so that the real two-subnet difference survives; board serials became synthetic values of the same length and prefix, still matching each other where the originals did; the third-party device name became `wled-example`. `README.md` files were added to both `testdata/` directories stating what was substituted, what was not, and the rule that a failing test there means the decoder is wrong and never the fixture. The header of `ui/src/app/test-support/fppFleetFixtures.ts` states the same.

**One correction to a tracked document, and it is the failure mode the document was written to prevent.** `docs/reference-installation.md`'s identifier note, added earlier the same day, claimed host names were deliberately omitted while the real ones were printed in the table immediately below it. The note now says what is a placeholder and points at the mapping.

**Decisions made:** substitution in place rather than any of the four angles previously listed, because a load-time stripping helper leaves the identifiers in the file and so does not meet the constraint, regenerating from the bench `fppd` loses the fleet anomalies that justify the fixtures, and untracking with CI synthesis breaks fresh clones. Recorded here rather than as an ADR: this is a repository-hygiene decision, not a durable architectural constraint.

**Git history was deliberately not rewritten**, on the owner's call. The repository is public and already cloneable, so a force-push breaks every existing clone and recalls nothing. Note the precedent above: history *was* rewritten on 2026-08-10 for a third-party product name, and the difference is that a product name under NDA-like sensitivity is not the same class as an RFC1918 address, which this project's own `SECURITY.md` never classifies as a secret.

**Incidental finding, recorded because it closes an open question.** `fpp-ghost` and `fpp-remote-a` reported the same board serial roughly ten months apart, so the unaccounted fourth FPP is the same physical board under an earlier host name and firmware. `docs/reference-installation.md` had this as an open question for the operator. It also demonstrated concretely that these files supported cross-capture re-identification, which is the argument for the substitution that does not depend on whether an address is "sensitive."

**Deferred:** the `10.0.1.x` synthetic addresses in `config_test.go` and elsewhere were left alone. They predate the live probe, are not the operator's, and converting them is churn without benefit. Whether to add a CI guard that fails on a reintroduced RFC1918 address or a real host name was not decided; the existing operator-copy guard tests are the obvious model if it is wanted.

**Verification gates:** `go build ./...` clean, full `go test ./...` clean, `npm test` 401 of 401 passing, `tsc --noEmit` clean. A tracked-tree sweep for every original identifier returns nothing. No test was modified to accommodate the substitution beyond the two host-name assertions in `internal/coordinator/collector/fppmqtt/decode_test.go`, which moved in lockstep with the fixtures they read.

---

## 2026-08-14 (Track B seam B1: the node agent receives and acts on a command)

**Goal:** deliver Track B's B1 — the node agent subscribes to its own MQTT command topic, executes only an allowlisted operation, and reports the outcome as evidence, per ARCHITECTURE §10.4 ("agents accept only allowlisted operations," recorded in ADR-024's consequences as not yet delivered) and ADR-003 (a command is not successful because it was received). Branch `track-b/agent-foundation`, worktree `/Users/erbartos/Documents/code/showmesh-track-b`, branched from `docs/renderer-transport-adr` per the Track B spec. Orchestrated per CLAUDE.md's build workflow: this session wrote the spec and did not implement; a Sonnet subagent implemented; an Opus subagent reviewed against the named ADRs; findings were folded back and re-verified independently. GStreamer, media, NDI, FSEQ, the ADR-025 signed fallback cache, and any coordinator-side dispatcher were explicitly out of scope — this seam proves the agent's receiving half only, with one deliberately trivial allowlisted operation (`agent.echo`).

**Completed:**

- `pkg/mqttproto/payload.go`: `CmdPayload`/`ResultPayload`/`AgentEchoPayload` wire types (schemas `showmesh.node.cmd/v1`, `showmesh.node.result/v1`, `showmesh.node.agent.echo/v1`), each with `Validate()`, `Decode*Payload`, and `New*Envelope`, following the existing `HelloPayload`/`HealthPayload`/`LWTPayload` pattern exactly. Deliberately independent of `pkg/command.Envelope` rather than importing it — same field semantics, JSON-tagged separately — both because that package stays "deliberately thin" by its own doc comment and because Step 8 may be concurrently editing it on `main`; nothing outside `pkg/mqttproto`, `internal/agent`, and `test/integration` was touched. Stale doc comments in `payload.go`/`topic.go`/`doc.go` claiming "pkg/command is still a stub" and "no cmd/result payload type lives here yet" were corrected.
- `internal/agent/command.go`: the allowlist (`newOperationRegistry`, one entry today, `"agent.echo"`), the idempotency mechanism, and `CommandHandler.HandleMessage`, which validates topic/envelope/target/confirmation-method, checks idempotency, checks the deadline, executes, and always publishes a result — refusal included, never a silent drop, except for a structurally undecodable message with no trustworthy command ID.
- `internal/agent/mqtt.go`: the agent now subscribes to its own cmd topic and routes inbound publishes to the handler, wired inside the existing `OnConnectionUp` callback via `cm.AddOnPublishReceived`/`cm.Subscribe` so it survives reconnects — verified against the vendored `autopaho` v0.23.0 source rather than assumed.
- `test/integration/agent_command_test.go`: three tests against a real `showmesh-agent` subprocess and a real Mosquitto broker (`echo` confirms and is observed retained; a non-allowlisted action is refused; a redelivered idempotency key executes once).

**Decisions made:**

- **Wire types mirror `pkg/command.Envelope`'s field semantics without importing it.** This project's established idiom (per `cmd/showmeshctl`'s own import-graph enforcement and doc comments) is independent, JSON-tagged wire types at each boundary, reconciled by integration tests rather than by cross-package type sharing — applied here rather than inventing a new rule.
- **Evidence collection is a distinct step from execution, even when synchronous.** `agentEchoState` writes, then performs a separately-coded read-back before declaring an outcome confirmed, so the shape is right for a future asynchronous operation (e.g. a GStreamer pipeline reaching a running state) that must poll for its own evidence rather than trusting that a write call returning is sufficient. `OperationResult` carries `ExecutedAt` and `ObservedAt` as two distinct fields for the same reason, after review caught them aliased to one pointer in an earlier draft.
- **Idempotency is enforced as an atomic claim, not a check-then-act.** `idempotencyCache.claimOrAwait`/`complete` implement a hand-rolled singleflight rather than a separate `get` then `put`, because `HandleMessage` runs concurrently per inbound publish (one goroutine per message, so it can't block the MQTT read loop) — see Findings below for why this was not the first draft.

**Findings from review (Opus, given the diff plus CLAUDE.md, told to hunt for constraint violations and break the work rather than read it):**

- **SEVERE, confirmed empirically.** The first draft's idempotency cache was a plain `get`/`put` pair, which is two lock acquisitions with the operation executing in the gap — two concurrent deliveries of the same idempotency key could both miss the cache and both execute, making ADR-008's "a redelivered command executes exactly once" false under exactly the condition it exists for. The existing sequential redelivery test passed regardless, because it never created the race. The reviewer proved the double-execution deterministically before a fix existed. Fixed by the atomic claim above; a new test forces the concurrent interleaving deterministically (an operation held open by a channel until both goroutines have reached it, not a timing hope) and was confirmed to fail against the reintroduced bug and pass against the fix.
- **A test's name was a claim the test didn't support.** `TestHandleMessageMalformedPayloadDropsWithNoPublish` asserted "no publish happens" for a malformed payload, but removing the actual decode-error guard still produced no publish — for an unrelated reason further downstream (an empty command ID failing result-topic construction) — so the test passed with the guard it named entirely removed. Fixed by asserting the specific decode-failure log line instead of only the absence of a publish, and re-confirmed the fixed test now fails without the guard. This is the same "a test's name is a claim; break the behavior and confirm it fails" rule Step 3's review already established, holding on a fourth subsystem.
- Four smaller findings, all fixed: the confirmation-method literal's issuer was decoded and required by `Validate` but never logged (now logged); `RequestedRevision` was decoded but silently unenforced (now documented as such rather than left looking like it participates — the one allowlisted operation isn't revision-sensitive); the MQTT publish-received callback reported every inbound message as "handled" regardless of topic (now scoped, so a future second subscription doesn't get silently swallowed); `CmdPayload.Params` used `omitempty`, collapsing an absent key and an explicit empty object into the same wire value — this project's absent/null/empty distinction, now shipped correctly instead of as a fifth occurrence of the bug.
- **One additional defect, found by the implementer while chasing an integration-suite failure cascade, not by the reviewer:** the integration test's own setup called `provisionBrokerCredential(t, "coordinator")`, which rotates that shared role's broker password rather than fetching it, invalidating the credential for every other test running later in the same suite. Reproduced identically across two independent full-suite runs (~20 unrelated tests failing on `CONNACK 0x87 Not Authorized`) before being traced to this cause. Fixed by reusing the harness's already-seeded coordinator credential instead of rotating it.
- A second, unrelated collision was hit independently: two `make test-integration` invocations running concurrently in the same worktree (one from re-verification, one from the implementer) share the fixed container name `showmesh-test-mosquitto`, and one run's teardown removed the container out from under the other mid-suite, producing a wall of unrelated failures with no code cause at all. Not a code defect; recorded here because a future session hitting an identical-looking failure wall in this worktree should suspect a concurrent run before suspecting the diff.

**Deferred:** everything explicitly out of scope per the Track B spec — GStreamer pipeline supervision, NDI, FSEQ extraction, the ADR-025 signed fallback cache, and a coordinator-side API or UI to dispatch a command to a node (the integration test publishes directly to the broker for exactly this reason). `RequestedRevision` enforcement is deferred to whichever future operation is actually revision-sensitive; `agent.echo` is not. Capability advertisement for anything this seam adds is unchanged — B1 is receive-and-act only, not advertisement, per the Track B deliverable split.

**Verification gates:** `gofmt -l .` clean; `go vet ./...` clean; `go test ./pkg/mqttproto/... ./internal/agent/... -race -count=1` clean, including the new deterministic concurrency regression test; `go build`/cross-compile clean for `linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64` with `CGO_ENABLED=0`; `make test-integration` (real Mosquitto, real `showmesh-agent` and `showmesh-coordinator` subprocesses) clean at 90.8s in an uncontested solo run, including all three `TestAgentCommand*` tests. Nothing committed; the worktree stands ready for rebase and merge proposal against `track-b/agent-foundation`'s base.

---

## 2026-08-13 (Steps 8 and 9 sequenced, and a contradiction between four documents resolved)

**Goal:** close Step 7 in the repository rather than only in the working tree, then decide what comes next. No implementation.

**Completed:** the Step 7 loose-end work committed (`14e0e35`), and Steps 8 and 9 specified in BUILD-PLAN.

**The contradiction, because finding it was most of the work.** BUILD-LOG's current-state block, CLAUDE.md's prose, and CLAUDE.md's build order all said the next action was Step 8, the agent's GStreamer pipeline supervision into an NDI sink. BUILD-PLAN's "not yet sequenced" section listed that same work as **blocked** on RES-004 (unresearched, L0, critical), RES-005 (unresearched, L0, critical), and RES-006 (L1). All three were checked and all three still read that way. So three documents named a next action that the fourth said could not start, and CLAUDE.md's own rule says BUILD-PLAN wins any disagreement about a step. The working convention that architecture-critical claims need L3 before adoption says the same thing independently. That work is now sequenced after the bench that raises those records, and is described as a bench step whose product is evidence rather than an implementation step.

**Step 8 is the primitive command vocabulary, and the ordering was the owner's correction.** The first proposal was macros. The owner pointed out that Step 7 shipped one command out of a family, and that finishing the commands was the alternative. That is the better order, and ADR-004's own formulation says so: primitives, then macros, then reduced local fallback. A macro is a sequence of primitives and exactly one exists, the deliberately safe zero-argument stop, so the first macro would be a sequence of one or the primitives would get built inside the macro step. **Step 7 is the evidence for the second outcome**, having been specified as one write and shipped three. The macro step separately carries the plugin, RES-015's distribution question, ADR-024 decision 7, ADR-004's per-macro fallback definitions, and macro definitions as configuration objects, which is already more than one reviewable step.

**Two authorization decisions settled before Step 8 could be specified, both by the owner.**

**Target-scoped authorization is declined, not deferred.** ADR-024 decision 4 delivers authorization by action and explicitly not by target, leaving ARCHITECTURE §10.4 partially satisfied, and its supersession clause says a future record must revisit it "once there is a consumer to design its taxonomy against." Step 9's plugin credential technically is that consumer, since RES-015 §7.4 establishes that an FPP host cannot keep a secret from anyone who can reach it. The owner's decision is that this installation has no such need and will not acquire one: one operator, owned hardware, and a second person helping would be trusted with full control rather than issued a narrowed grant. **The distinction between declined and unmet is the whole point of recording it.** A future session reading ADR-024's supersession clause in Step 9 would otherwise see a stated trigger fire and reopen a question that has an answer. No ADR amendment, because re-affirming an existing deferral changes no constraint.

**`fpp:command` stays a single scope.** The alternative weighed was splitting the safe direction from the show-affecting one, so that Step 9's plugin credential could hold stop without holding start. The owner's argument against is that the role name already carries the meaning: `operator` means the principal operates the show, and starting it is operating it. The concern this was weighed against, that adding a start command silently widens every existing grant, does not survive a check of who holds the scope: only `operator` and `admin`, both of which should hold every command, while `viewer` holds no write scope and `scheduler` holds only `show:macro:run`. Nothing gains a capability its role did not already imply.

**Step 9 ships the plugin against the container, by the owner's decision**, on the same reasoning that has governed the bench since Step 1: a working system in a controlled environment first, hardware differences addressed when it lands there. Recorded with its limits rather than as a blanket, because RES-015 says every one of its acceptance criteria needs the bench Pi and the deployed fleet is not uniform. So Step 9 completes without raising RES-015 above L1, and the on-host install path, permissions, packaging, and cross-version compatibility are a stated deferral rather than a discovery.

**One accepted risk written into Step 9 rather than mitigated.** The plugin credential holds `fpp:command` in full and lives on a host that cannot keep it secret, so anyone reaching any FPP host has fleet-wide command authority. Accepted on the same grounds `SECURITY.md` already accepts cleartext on the show LAN. It is recorded so that the day this software runs somewhere with a crew, the accepted risk is findable rather than reconstructed.

**Documentation corrected.** BUILD-PLAN's Step 7 status now records the 08-13 repair, having read as though nothing had changed since the 08-12 verification. RES-008's status line no longer claims every decision it exists to make is undecided, which stopped being true when its own section 6a was written on 08-12 and was wrong once D1 and D2 shipped as code; its section 3 is marked stale at schema v6, with the re-run named as a blocking prerequisite for Step 9 per the record's own instruction that a stale survey claiming there is no configuration table is worse than no survey. The research tracker row is resynced.

**Two follow-ups after the step sections were written, both the owner's calls.**

**Step 8's filter must report its own exclusions.** The filter admits only commands whose effect the collector can already observe. The owner's addition is that every command excluded by it is listed with its reason, split by owner: those ShowMesh cannot yet confirm, which are candidates for a later step, and those FPP does not expose at all, which would need upstream FPP work and are out of scope for the foreseeable future. The argument is this project's own: a rule about absence, left unstated, is absence presented as nothing at all, which is the defect ADR-020's evidence vocabulary exists to prevent.

**RES-008 section 3 re-surveyed**, discharging Step 9's prerequisite; see the current-state block for what it found and what it now blocks.

**Deferred:** RES-002's bench captures, by the owner, to Sunday 2026-08-16. Not a blocker for Steps 8 or 9.

**Verification gates:** `gofmt`, `go vet`, and the full `go test ./...` clean before the commit; UI typecheck and 351 tests clean. No new code, so no acceptance criterion was touched.

---

## 2026-08-13 (The startup migration's failure direction)

**Goal:** fix the one Step 7 finding that was raised in review, judged correct, and left alone anyway: the `SHOWMESH_FPP_ENDPOINTS` to store migration failed closed on its audit write, so an unwritable `audit_log` meant the coordinator would not start at all. The owner agreed with the reviewer that this is the wrong failure direction.

**Completed:** `internal/coordinator/configsync.go`'s `migrateFPPEndpointsFromEnv` now logs at ERROR, persists nothing, returns the environment's endpoint list, and starts, for **both** failure modes `identity.Service.AuditedWrite` keeps distinguishable: the audit append failing (`identity.ErrAuditWrite`) and the config revision write itself failing (`fn`'s own error, returned unwrapped). The two are named apart in the message because their remedies differ. Three tests in `configsync_test.go` cover starting, returning the environment's list rather than nothing, persisting nothing, and completing the migration on a later boot.

**Why it was the wrong direction**, since the argument is the reusable part and is now in LESSONS.md. ADR-024 decision 11's fail-closed rule exists so an operator cannot act without a trace, and **a startup migration has no principal**, so refusing it protects nobody. Constraint 23 and decision 7 scope an identity or audit failure to "you cannot act", never "you cannot see"; exiting costs the reads, the writes, the API, the change stream, and the process at once. The shipped bundle sets `restart: unless-stopped`, so it is a restart loop rather than a stop. And the branch is reachable only on the first boot after an existing deployment upgrades into Step 7, which the operator would read as the upgrade having broken their coordinator. The same function already made the opposite call twice, eight lines above, for a zero `current_revision` and a dangling revision pointer, with a comment saying a store-integrity question must not become an availability outage.

**No ADR change, deliberately.** The fix exempts nothing from decision 11: `AuditedWrite` still rolls the whole transaction back, so the unattributable write still does not proceed. Only the process-level response changes, which belongs to constraint 13. Writing the revision anyway with degraded attribution, the posture seam C's blackout/stop/power-off safety class takes, **would** have been a second exemption to decision 11 and would have needed one; a configuration migration is not in that safety class, and retrying next boot costs nothing.

**The review found that the fix was incomplete in a way the fix itself created, and this is the part worth reading.** Making the failure non-fatal made a state reachable that had previously been impossible: *coordinator serving, `SHOWMESH_FPP_ENDPOINTS` set and in effect, store holding no `fpp.endpoints` configuration at all.* Before the deferral, the migration either created the object or the process exited, so no surface had ever needed an answer for it. Two had answers written under the old invariant, and both were now false.

`GET /api/v1/config/fpp.endpoints` answered `404` with *"no fpp.endpoints configuration has been created yet"*, and the Operator UI turned that into an empty table reading *"No `fpp.endpoints` configuration exists yet"*, while `GET /api/v1/fpp` listed every host being polled from the very list that failed to persist. That is ADR-020's own rejected alternative: a missing field renders as blank and blank reads as fine.

Worse, and closing with the operator making no mistake at any step: the `409` refusing a configuration write says *"Remove SHOWMESH_FPP_ENDPOINTS from this coordinator's environment and restart it once, then retry this write."* That is correct once a migration has landed, because removing the variable then leaves the migrated store configuration behind. While the migration is deferred there is no store configuration, so following the API's own written instruction resolves the coordinator to **zero endpoints**, and the retried write then fails on the same unwritable store. The pre-fix behavior was a loud restart loop; this would have been a quiet total loss of FPP observability reached by obeying the coordinator.

Both are fixed by threading the deferral through as data (`api.Dependencies.FPPEndpointsMigrationDeferred`, the same pattern `FPPEndpointsEnvVarSet` already uses so the API package still reads neither the environment nor the store's startup history). The read handler states the deferral and points at `GET /api/v1/fpp` for what is actually in effect; the write refusal keeps the same `409` and swaps in a non-destructive remedy that begins **"Do NOT remove SHOWMESH_FPP_ENDPOINTS"**; and the UI renders the coordinator's own detail verbatim instead of authoring its own sentence, because one of the two facts that `404` now carries is a warning.

**The review also caught the fix's own log line making a false causal claim** ("the store holds no configuration, **so** PUT stays refused with 409"). The `409` is caused solely by the variable being set and fires identically after a successful migration, so the sentence implied the refusal would lift once the migration landed. Corrected, along with a doc comment calling the deferred state "a coherent pre-migration posture", which the two findings above disprove.

**And it rejected the new tests' fake, correctly.** The first version overrode `identity.Service.AuditedWrite` to fail. The assertion those tests exist to make is that *nothing is persisted*, and the reason that holds is decision 11's same-transaction rule inside the real `AuditedWrite`. A fake that substitutes its own transaction proves that property about the fake: rewriting `AuditedWrite` to commit `fn`'s work and append the audit row separately, a direct violation of decision 11, would have left them green. They now install a real `BEFORE INSERT ... RAISE(ABORT)` trigger on `audit_log` or `config_revisions` over a second connection to the store's own SQLite file, which is both a truer fault and the same mechanism as the real-binary verification. One of the two also turned out to be testing a state unreachable in production, since `syncFPPEndpointsConfig` only calls `migrateFPPEndpointsFromEnv` on `ErrConfigObjectNotFound`.

**Decisions made:** two boundaries drawn rather than assumed. `DecodeFPPEndpointsPayload` failing on a corrupt stored payload still exits, and so does a non-`NotFound` error reading the config object; the latter is in the same family as `store.Open` failing, which `coordinator.go` makes deliberately fatal with a comment telling future sessions not to soften it. Both were raised with the owner and scoped out. `reportDeferredFPPEndpointsMigration` deliberately does **not** also write to stderr the way seam C's degraded-attribution report does: that one exists because an unattributed state change really happened and the audit row that would have recorded it is gone, so stderr is the substitute record. Here nothing was persisted, so this is a diagnostic rather than a record.

**A test written in the same commit as its code still lied, and mutation caught it.** `TestSyncFPPEndpointsConfigAuditWriteFailureStartsWithoutMigrating` asserted the log named the audit failure mode apart from a plain store failure by looking for `"audit entry could not be written"`. That phrase **also appears in `identity.ErrAuditWrite`'s own text**, which the log line attaches as its error field, so the assertion passed whether or not the two modes were distinguished at all. Replacing the cause clause with `MUTANT` left the test green. The distinguishing wording is now unique to the message, and both cause clauses were re-mutated to confirm each fails exactly the test that claims it. This project's "a test's name is a claim" rule usually catches old tests; here it caught one an hour old.

**Verification gates:** `gofmt`, `go vet`, and the full `go test ./...` clean; the UI's `typecheck`, `lint`, and all 351 tests clean. Mutation: the three coordinator tests all fail when the fix is reverted to `return nil, err`, and each of the two cause clauses fails exactly its own test.

Then, per the standing rule that the suite proves nothing on its own, **against a real coordinator binary with a genuinely unwritable `audit_log`**, twice. The first pass proved the failure direction: the binary built from `HEAD` exits **1**, the fixed binary starts, stays up, serves `GET /api/v1/fpp` with both configured instances, and leaves `config_objects`, `config_revisions` and `audit_log` at **zero rows**; dropping the trigger and restarting completes the migration with revision 1, source `env_migration`, and exactly one `config.migrate` audit entry with no principal.

The second pass, after the review, bootstrapped a real administrator with the `bootstrap` subcommand and minted a real API token so the two corrected messages could be read the way an operator reads them. In the deferred state, `GET /api/v1/config/fpp.endpoints` returns the `404` that states the deferral and points at `GET /api/v1/fpp`, and `PUT` returns the `409` titled *"the startup migration of SHOWMESH_FPP_ENDPOINTS was deferred"* whose detail begins *"Do NOT remove SHOWMESH_FPP_ENDPOINTS yet"*. The control was run in the same session: with the trigger dropped and the coordinator restarted, `GET` returns revision 1 from `env_migration` with both endpoints, and `PUT`'s refusal reverts to the standard remedy. `/readyz` is 503 throughout because no broker was running in the scratch environment, which is correct and unrelated.

**Not verified:** anything about a running show. No live fleet, no MQTT publish, no broker. Step 8 was still unspecified at the time of this entry, and was specified later the same day; see the entry above, which also changes what Step 8 is.

---

## 2026-08-12 (Step 7 seams A, B and C: the first three writes, reviewed and repaired)

**Goal:** finish Step 7. The three write seams were built and merged before this session but only seam 0 had been reviewed, so this session ran the missing reviews, folded their findings back, re-ran every gate on the merged tree, and re-proved the acceptance criteria against one running coordinator.

**Completed:** the configuration write surface (seam A), node discovery and declaration (seam B), and the FPP command path (seam C), each reviewed by a constraint pass and a test-honesty pass on the stronger model, then repaired across two fix rounds. Documentation brought back in line with the code: `deploy/README.md`, the root `README.md`, `api/openapi.yaml`'s `MethodNotAllowed` description, and this plan's own settled decisions, all of which still asserted a read-only API.

**Review found real defects in all three seams, and the two worst were reproduced by hand before anything was changed.**

**The sanctioned workflow destroyed the data it was editing.** `showmeshctl config get --output json | config set` is the round trip the CLI's own doc comment recommends. It does not compose: `get` nests the endpoints under `payload`, `set` expects them at the top level, so the body decoded to nil, an absent key was read as "configure zero endpoints", and the write returned `200` with "revision 2 is now active" and "(no FPP endpoints configured)". Then the coordinator refused to start, because the store now disagreed with `SHOWMESH_FPP_ENDPOINTS`, and the only recovery was editing `.env` on the host, which is the exact act RES-008 D1 built the seam to eliminate. Two defects that chain into a bricked coordinator, reached by following the documentation.

The fix is in four places rather than one, because one would have left the trap reachable from another direction. The server now distinguishes absent, `null`, and explicitly empty, and rejects an unknown top-level key, so a typo is a `400` rather than a wipe; an explicit `[]` is still accepted, because decommissioning your last FPP is legitimate. The CLI accepts both shapes deliberately rather than by trial unmarshalling, and refuses client-side to send a body with no endpoints key at all. The write is refused with `409` while `SHOWMESH_FPP_ENDPOINTS` is still set, which puts the refusal at a moment when the coordinator is up and the operator can read it. And the boot that performs the migration now logs the "remove this variable" warning, which previously existed only in the branch that cannot run on that boot.

**A command reported success 179 microseconds after dispatch.** Confirmation compared the current observation to the desired value and never asked whether that evidence post-dated the dispatch, while `DefaultValidFor` is 45 seconds. FPP is the authoritative scheduler and starts playlists on its own, so the failure is not exotic: the collector records `idle`, FPP's own schedule starts the show, the operator dispatches Stop, FPP answers `200` and playback continues, and confirmation reads the pre-dispatch `idle` and reports **confirmed** while the show is running. ADR-003 asks for evidence that observed state *moved*; nothing here established movement. The defect was enshrined in a test that seeded `idle` before the request and asserted `confirmed`, with a comment explaining that the state was already idle.

**And the outcome that reports honest failure was unreachable by both shipped clients.** The server holds an unconfirmed response for its full 20 second deadline; the CLI defaulted to 10 seconds and the browser to 15. So `unconfirmed` and the CLI's exit code 9 were dead at default settings, and the operator was told a **transport failure** for a successful conversation with a healthy coordinator. That is ADR-024 decision 7's inversion arriving in a new place, which is now the fourth variant of it this project has recorded.

**Three capabilities existed that nothing called, again.** `Tx.InsertCommand`, `Tx.SetDesiredState` and `Tx.UpdateCommandOutcome` were built by seam 0 precisely so the command insert and its dispatch audit entry could share a transaction, and seam C used the non-transactional forms, so a crash between the insert and the audit write left rows with no record. Seams A and B called their `Tx` forms correctly. This is Step 6's failure mode for the third time in this project, and it was found by grepping for callers rather than by any test.

**The test-honesty passes mutated production code against every acceptance criterion.** The headline claims held: the same-transaction rule, config revision immutability, discovery never deleting, the four-state verdict, the deletion confirmation, and the whole ADR-024 decision 12 scope gate all have tests with real teeth. The failures were at the edges, and two mattered. `crypto.randomUUID()` is secure-context gated, so the UI's only write path throws on the plain-`http` LAN address a phone must use, while Node and jsdom expose it unconditionally: the Step 4 `fetch`-receiver lesson wearing new clothes. And the three seam B write methods in the UI client could be pointed at wrong paths with wrong body keys while all 331 tests passed, because the view tests mock them.

**`make test-integration-fpp` had been reporting success without running.** Recorded in full in LESSONS.md. The repair was real, and the test-honesty pass then proved the same defect had simply moved: the readiness gate used `curl` without `--fail`, so a wedged `fppd` whose web server still answered any path let the main test skip and the script exit `0`.

**Decisions made:**

- **A configuration write is refused while `SHOWMESH_FPP_ENDPOINTS` is still set** (`409`), rather than accepted and discovered at the next restart. This preserves the owner's refuse-to-start-on-disagreement decision exactly and only makes it unreachable by accident. It is flagged to the owner as a design call taken during implementation.
- **Confirmation requires evidence collected after the dispatch instant.** An already-idle daemon still resolves, but on fresh evidence rather than on a stale reading that happens to agree.
- **Confirmation resolves multiple collector sources through `ResolveObservations`**, the rule `precedence.go` already owns, instead of taking the first matching row. Two collectors emit `fpp.status` for the same resource, so the previous behaviour was a coin flip in both directions, and the outcome reason now names the deciding source.
- **Client timeouts are derived from the server's confirmation deadline** rather than being three independent literals, with a test that fails if a client budget is ever set below it.
- **A run finishes incomplete when any declared entity's evidence is ambiguous.** `complete=true` is the licence to assert absence, and it was being granted on runs whose evidence source was not working, so a 40 second broker outage could flip an entire installation to `not_seen`. `LivenessOffline` is real evidence and still supports `not_seen`; `LivenessUnknown` is not and now does not.

**Verification gates:** `gofmt`, `go vet`, `make lint` at 0 issues, `go test -race -count=1 ./...`, `make test-integration` with **zero skips**, and `make test-integration-fpp` with its main tests genuinely executing against the bench `fppd`, all re-run by the orchestrator on the merged tree rather than taken on a builder's report. UI typecheck, lint and 331 tests green, and the generated API types regenerate idempotently from the current `api/openapi.yaml`.

**The acceptance criteria were re-proved against one running coordinator**, with an isolated broker and data volume, deliberately not `deploy/docker-compose.yml`, whose `env_file: .env` would have loaded the live fleet. `401`, `403` naming the missing scope, and `200` for an operator. A missing idempotency key refused `400`, which matters because without it two separate commands collide on the empty-string unique constraint and the second reports `confirmed` while dispatching nothing. A replay returning the original command id, dispatching nothing, and writing a third audit entry alongside dispatch and outcome. A command that FPP genuinely executed (`/api/command/Stop%20Now -> 200`, observed in the proxy log) against an instance whose state never moved, reported `unconfirmed` with the reason `observed fpp.status = playing (source fpp-rest), want "idle"` after the full 20 second deadline, and read correctly by `showmeshctl` at its bare 10 second default. A declared node rendering `present` immediately after promotion, surviving its agent's death, and rendering `not_seen` with the missing run named in its own field. Deletion refused without an explicit confirmation in the request body, by both `curl` and the CLI, then audited.

**ADR-024 decision 11's two halves were proved in one process**, against a real SQLite `RAISE(ABORT)` trigger installed on the live database rather than a mock, which is the pairing nothing had exercised together: a `config:write` refused with the revision count unchanged and no orphan row, and a stop command succeeding in the same coordinator with `attributionDegraded: true`, both degraded-attribution lines on stderr carrying full attribution, and zero audit rows written.

**The ADR-014 test passed by construction:** every one of those verifications ran with no UI container in the stack at all.

**The browser half was done in real Chrome against the UI container, deliberately over the machine's LAN address rather than `localhost`**, because that is the origin the operator's phone actually uses and it is not a secure context. Confirmed there: `window.isSecureContext` is `false` and `crypto.randomUUID` is `undefined`, which is the condition that made the UI's only write path throw before the fix. Signed out, the Stop Playlist control renders disabled reading "Sign in to use this control." Signed in as `viewer`, it renders disabled reading `viewer does not include "fpp:command"`, with an actionable next step, which is the ADR-024 decision 12 criterion and the defect class Step 4 was burned by. Signed in as `operator` it enables, and clicking it dispatched a real command whose idempotency key, minted by the `getRandomValues` fallback, landed in the command journal as a well-formed v4 UUID with dispatch and outcome audit entries attributed to that principal. No console errors.

Two things that browser check turned up which no test would have. The strict login CSRF rule refuses a request whose `Sec-Fetch-Site` header is absent, and the UI renders that refusal as a specific, actionable message naming the header and offering the token path, rather than as a bare failure. And a genuine small defect, recorded rather than fixed here because it is not Step 7's: **while authenticated by a token, the UI offers a "Sign out" button that cannot work.** `DELETE /api/v1/session` revokes the session that authenticated the request, and a bearer token has no session, so the API answers with an accurate explanation and the operator stays signed in with no other control offered. The token survives a reload in `sessionStorage`, so there is no way to clear it from the UI at all.

**One defect made it to CI, which is the point of pushing before declaring anything.** The skip-to-failure mechanism shipped as a boolean, so `make test-integration`, which starts a broker and no `fppd`, began demanding an FPP it never supplies and failed three legitimately-skipping tests. It passed locally only because a bench `fppd` was still running on `localhost:8090` from earlier in the session, so the guards never fired. The variable now names the dependencies each harness actually starts, and the fix was verified by stopping the bench container rather than by running where it happened to be present.

**A pre-existing flake is recorded rather than papered over.** `TestRetainedHeartbeatReplayNeverReadsHealthy` failed once in five runs of `make test-integration` under heavy load and passed the other four. `test/integration/restart_test.go` is untouched by Step 7, and the test polls across a window sized from the staleness override, so this is a timing test surfacing under load rather than anything this step introduced. Left alone deliberately: this project's rule is that a flaky test is a defect in its own right, and fixing one properly means characterizing it, which is its own task rather than a footnote to this one.

**Deferred:** the flaky test above; the token-authenticated "Sign out" dead end described above, which needs a "forget this token" control rather than a session revocation, and is a Step 6 surface rather than a Step 7 one. `Store.Readiness` still reports "sqlite store is not reachable" when the store is merely busy, because it pings with a two second deadline and takes no context. Pre-existing, an ADR-011 falsehood in its own right, and deliberately not fixed here; the shipped bundle puts no healthcheck on the coordinator service, so it is a truthfulness problem rather than a restart risk. Seam B's `FirstSeenAt`/`UpdatedAt` on a declared-but-never-observed node report the declaration's own timestamps rather than being made nullable across the contract, a pragmatism the builder flagged rather than hid. A collector poll triggered by dispatch, which would cut confirmation latency, was left alone rather than reaching into the collector's internals.

**Not verified:** anything about a running show. Nothing here touched the live fleet or published to any MQTT topic; every FPP interaction was against `bench/fpp-multisync`'s containerized `fppd` on localhost. No research record is raised.

---

## 2026-08-12 (Step 7 seam 0: the foundation the three writes stand on)

**Goal:** land Step 7's blocking seam. No write endpoint. The `identity.Service` atomic audit variant that ADR-024 decision 11 requires and Step 6 could not achieve, the whole of schema v6 in one pass, and a deliberate decision on login CSRF. One builder alone, then a constraint review and a test-honesty review on the stronger model, then two fix rounds.

**Completed:** `store.Tx`/`Store.InTx` with a shared `querier` so no SQL is written twice; `identity.Service.AuditedWrite`, with `ClaimBootstrap` and `CreateSession` converted to it so the fix ships with real callers rather than as a fourth unreachable capability; schema v6's six tables (`config_objects`, `config_revisions`, `node_declarations`, `discovery_runs`, `commands`, `desired_state`) with repository methods in both `*Store` and `*Tx` form; retention for `commands` and `discovery_runs`; strict login CSRF on `POST /api/v1/session` and `POST /api/v1/bootstrap`; the ADR-024 decision 6 amendment, the ADR-020 decision 8 exception, and `deploy/README.md`'s bootstrap instructions.

**Decisions made:**

- **Login CSRF is strict**, the owner's call: the same `Sec-Fetch-Site: same-origin` predicate every other write carries, refused when the header is absent, on login and bootstrap alike. Amended into ADR-024 decision 6 rather than settled in code, because which requests may set a session cookie is a durable constraint. The deciding argument was that a deny-known-bad variant protects the same browsers and costs a second cross-site rule that reads almost like the first, and a near-duplicate that diverges quietly is this project's recurring defect.
- **That break is recorded in ADR-020 rather than argued away.** Requiring a header two v1 endpoints did not require yesterday is not additive, and calling it additive because no response field changed would be a lawyer's reading of a promise made to clients. ADR-020 decision 8 now carries its one exception plus the rule that keeps it from spreading: a break inside a major version is permitted only to close a security defect, and only when recorded at the time it is taken.
- **Bootstrap stays fail-closed on an audit failure**, and the comment arguing the opposite was corrected rather than the behaviour reverted. `subcommands.go` carried a rationale for host-level recovery being best-effort, reasoning from disk exhaustion. That reasoning no longer holds: the principal insert and the audit insert now share one transaction, so a full disk fails both and the exemption would buy nothing in the case that justified it.
- **Discovery, configuration and command tables are landed but inert.** `desired_state` in particular has no reconciler and its doc comment says so, because a loop closing the gap between desired and observed is ShowMesh becoming a second scheduler, which is ADR-001.

**Three defects worth carrying past this seam, each found by running something rather than reading it.**

**The guard was on every database method except the one that opens the transaction.** `SetMaxOpenConns(1)` means a `*Store` call from inside an `InTx` closure blocks forever instead of erroring, so every guarded method panics with a message naming the call site. `InTx` itself was unguarded, and the realistic path was not a contrived nested call: `CreateSession` and `ClaimBootstrap` now route through `AuditedWrite`, so any later seam composing an identity write inside an `AuditedWrite` closure would have wedged the coordinator with no error and no log line. Reproduced by a reviewer, fixed, and both the nested case and the realistic identity case now have tests that hang and fail if the guard is removed.

**A migration test that could not fail.** `TestMigrationV6PreservesV5DataAndAddsFiveTables` built its "v5 database" through `open()`, which always migrates to the newest known version, so the database was already v6 before the test did anything. A reviewer made `schemaV6` delete every principal and audit row and **the entire repository suite stayed green**. The production code was correct throughout; only the test was a lie, and the honest pattern already existed a file away in `identity_test.go`, whose own comment warns about exactly this trap. This is the project's "a test's name is a claim" rule catching a test that named the one thing it did not do.

**An audit path with no bound, found by a stale cookie in a real browser.** The credential-resolution failure branch in `withIdentity` wrote an audit row on every request, on every route, including open reads. The branch immediately above it, credential-in-url, is throttled per source and its comment explains why: reachable by any request with no authentication and no bound at all. The same property, one function apart, added by the same Step 6 fold-in. It surfaced by accident during the browser check: a `showmesh_session` cookie left over from an unrelated local stack, which ADR-024 decision 5 documents as expected since cookies are scoped by host and ignore port, produced six `credential.resolve` rows in a few seconds of ordinary page loads. **The consequence is erasure rather than growth**: retention keeps the newest rows, so a forgotten tab with a dead cookie quietly evicts the attribution history decision 11 exists to preserve, and nothing clears that cookie until the operator signs in or ninety days pass. Now throttled through the sibling branch's own mechanism, with the residual (a parallel burst is throttled less than a sequential one) stated rather than papered over.

**What review cost and returned.** Two reviews produced twenty-one findings, of which two were high severity and both were invisible to a green test suite. The test-honesty pass ran a mutation against every acceptance criterion; every builder claim except one survived, and the one that did not was the migration test above.

**Deferred:** `Store.Readiness` reports "sqlite store is not reachable" when the store is merely busy, because it pings with a two second deadline and takes no context. Pre-existing, an ADR-011 falsehood in its own right, and not this seam's to fix; the shipped bundle puts no healthcheck on the coordinator service, so it is a truthfulness problem rather than a restart risk today. `InTx`'s doc comment carries the rule that keeps it from getting worse: no slow work and no network I/O inside a closure.

**Verification gates:** `gofmt`, `go vet`, `make lint` at 0 issues, `go test -race -count=1 ./...`, `CGO_ENABLED=0 go build ./...`, and `make test-integration` against real Mosquitto, all green and re-run independently by the orchestrator rather than taken on report. UI typecheck, lint and 287 tests green; the UI is unchanged by this seam. The audit-failure criteria were proven with a real SQLite `RAISE(ABORT)` trigger on a live database rather than a mock: a bootstrap claim and a login are each refused with no principal and no session row left behind. **The browser half was verified by the orchestrator in real Chrome** against an isolated stack, deliberately not `deploy/docker-compose.yml`, whose `env_file: .env` would have loaded the live fleet's endpoints and the operator's broker credentials regardless of any `--env-file` override. Through the nginx proxy: `403` with no header, `403` cross-site, and authentication reached with the header; then a bootstrap claim and a sign-out and sign-in cycle in the browser, with the resulting audit rows inspected.

**Not verified:** anything about a running show, and nothing here touched the live fleet or published to any MQTT topic. No research record is raised. `make test-integration-fpp` is untouched by this seam and remains seam C's.

---

## 2026-08-12 (Step 7 specification, RES-008 and RES-015 research, ADR-025)

**Goal:** find what was left before Step 7, specify it, and run the research the owner wanted kicked off. No implementation.

**Completed:** BUILD-PLAN Step 7 written; [RES-008](../research/RES-008-configuration-model.md) and [RES-015](../research/RES-015-fpp-plugin-distribution-model.md) rewritten from three parallel source-verification passes; [ADR-025](../decisions/ADR-025-agent-fallback-cache-is-signed.md); amendments to ADR-024 and ADR-009; `SECURITY.md`'s LAN and FPP-host posture; one code comment corrected. The only code change is that comment.

**The research was delegated and the fold-in was not, which caught something.** Three agents ran in parallel: RES-015 packaging, RES-015 hooks plus FPP's command-invocation path, and the RES-008 survey. The second returned the most consequential claim in the session, that FPP discards the HTTP status of its own outbound calls. **I fetched `src/commands/MediaCommands.cpp` at all three refs and checked it personally before writing it down**, because it corrects an accepted ADR's reasoning and this project treats a false claim about what an ADR or a source says as a defect. It held exactly, including FPP's own comment at master line 122 stating the consequence. The deployed `9.4` and `9.5.3` are worse than master: `isError()` is `m_curl == nullptr || m_curlm == nullptr`, so a refused connection reports success.

**One agent's result arrived as an addendum citing a base report that never came through.** It referenced numbered facts and bench items I did not have. Rather than reconstruct them, I asked it to return the consolidated findings with no new research. Recorded because writing a record from a partial agent result would have produced a document that looked complete and cited facts nobody could check.

**What the corpus survey inverted.** RES-015 reserved "vendor a prebuilt binary in the plugin repo" as its fallback if the FPP registry would not tolerate an external fetch. A survey of the other 56 listed plugins, 3,976 blobs and 145 scripts, found that strategy has **zero precedent**, while the external fetch has three. The prohibition the record feared does not exist. The fallback was struck rather than left standing, because a fallback nobody should take is a trap. The working assumption also got a better justification than it had: the corpus overwhelmingly builds from source because FPP's toolchain exists to compile C++ against `/opt/fpp/src`, and the Step 9 Go helper cannot use that path because FPP hosts carry no Go toolchain. Fetching a prebuilt Go artifact is required, not a preference. **Correction 2026-08-18:** the original paragraph said ShowMesh could not use the C++ build path “at all” and that prebuilding was the only option. RES-018 adds a native C++ brightness component compiled locally against FPP headers, so that categorical statement was false outside the Go helper.

**Two hazards from that survey worth carrying.** `uname -m` must never select an artifact, because a Pi 4 or 5 boots a 64-bit kernel under a 32-bit FPP; two plugins by unrelated authors defend against it by different mechanisms, which is this project's own "duplication found the bug" pattern in someone else's ecosystem. And **zero of 145 corpus scripts verifies a checksum or signature**, which turns checksum verification from advisable into differentiating, since the registry's leeway on unverified installs is explicitly not extended to first-time submissions.

**The gap between the plan and reality that nobody had noticed:** CI builds `linux/amd64` and `linux/arm64` only, as container images, and the deployed fleet includes a BeagleBone Black, which is armhf. ADR-012's pipeline does not cover the fleet.

**Decisions made:**

- **Step 7 carries three writes, not one**, after RES-008 showed that the configuration surface and node discovery are the only shapes that exercise ADR-024 decision 11's same-transaction audit rule. A device command uses the write-before-dispatch rule instead, so it cannot prove the fix Step 7 must ship.
- **Operator-facing configuration moves into the ADR-009 store**, starting with `SHOWMESH_FPP_ENDPOINTS`. The deciding argument is not architectural: a non-technical operator cannot be asked to edit an environment file, and "it is only a file" is no defence when the person changing it did not deploy it. Deployment **secrets** stay in the environment; the split is operator-facing configuration versus deployment secrets.
- **Node rows are discovery-seeded and then declared.** This threads ADR-003 rather than crossing it: that record rejects discovery as authoritative desired configuration, and what happens here is discovery **proposing** while an operator action **promotes**. It also gives macro validation a stable target, which the survey had identified as its hardest open question.
- **Discovery never deletes**, per above.
- **The agent cache is signed** (ADR-025), with the verifying key pinned at enrollment.
- **Cleartext on the show LAN is accepted for everything except a credential.** Recorded in `SECURITY.md` with the FPP-host exposures listed as out of scope for a report.
- **Secrets may be exported by explicit opt-in**, so ARCHITECTURE §10.4's "by default" hedge stands. The honest cost is that an opted-in bundle is FPP's `unprotected_` backup pattern, and the export surface must say so at the point of use.
- **The `migrations.go` export-exclusion comment now separates its own recommendation from what ADR-024 actually says.** It had attributed a whole-table rule to a record that names specific secret columns.

**Questions raised with the owner:** the Step 7 scope (one primitive command, then widened to three writes); which research to start (RES-008 and RES-015 now, RES-002 at the weekend, RES-012 blocked on projectors); whether to write the ADR-024 amendment (yes); the agent cache trust model (signing); and discovery's delete semantics (flag, never delete, with deletion a confirmed operator action).

**Deferred:** which primitive command Step 7 implements; whether `make test-integration-fpp` enters CI; building the agent cache and its distribution, which belongs to the macro step; everything in RES-008 §4 that a macro definition forces; and the whole-UI styling pass, still parked.

**Verification gates:** `go build ./...`, `go vet ./...`, and `gofmt` clean after the comment change. **No test was run and none was needed**, because no behaviour changed. **Nothing in this session raises any research record above L1, and L1 here means read in the source, not observed running.** Every RES-015 acceptance criterion still needs the bench Pi, and the FPP findings in particular carry an open bench item to reproduce the discarded-status behaviour against the containerized `fppd` before any fallback design depends on it.

---

## 2026-08-12 (Step 6)

**Goal:** implement ADR-024, lifting ADR-021 rule 5's bar on the first write endpoint. Five parallel builders on disjoint seams, three Opus reviews, two fix rounds.

**Completed:** `internal/coordinator/identity` and schema v5; the API auth surface, session and audit endpoints, CSRF, login limiter and stream revalidation; `allow_anonymous false` with a four-class ACL and per-deployment credential generation; the UI's cookie session, persistent signed-out banner and scope gate; `showmeshctl` token support, `session` and `audit`; and the host-level subcommand surface. Go test functions 552 to 804; UI 266 to 287.

**The finding that mattered most, because it defeated the record's own governing constraint.** ADR-024 is shaped around one sentence: the operator is outdoors, at night, on a phone, and nothing may demand a credential at that moment. Decision 8 therefore forbids a per-principal lockout and specifies a concurrency bound plus per-source delay instead. The implementation applied the delay **while holding a concurrency slot**, so an attacker who built their own delay to the cap and then sustained a trickle of attempts held all four slots in sleep indefinitely. Reproduced against the real binary: a login with the **correct password** returned `429` after the queue wait. No principal was ever locked out, and nobody could log in. The error body even cited "ADR-024 decision 8" while doing the thing decision 8 exists to prevent.

Two reviews disagreed about it, which is the part worth carrying forward. The adversarial reviewer tested "a correct password from a throttled source still succeeds", got `200`, and rated it low. That test is correct and it is not the attack: it measures the no-lockout property the record names, not the starvation property the record wants. **Testing the property a record names is not the same as testing the property it wants.** Settled by reproducing it, fixed by moving the delay outside the semaphore, and confirmed by re-running the same attack for `200`.

**Three features that compiled, tested green, and could not be reached.** `ClaimBootstrap` had no caller, so no first principal could be created. `IssueToken` had no caller, so no machine credential could exist and ADR-024's whole FPP and CLI credential story was unusable; the builder who needed one wrote a throwaway Go program. `CreatePrincipal`'s only caller was hardcoded to `admin`, so the `scheduler` principal decision 7 is written around could not be provisioned. Each was found by someone trying to use the system rather than by a test, and the third was found only because a reviewer needed a non-admin role to attack. **A test suite cannot tell you that nothing calls the function.**

**What the reviews corrected in the record itself**, now written into ADR-024 under "What implementation proved this record got wrong": decision 5's claim that a database restore increments the generation counter is false, because the counter is inside the database and rolls back with it, reproduced end to end; auto-detection is structurally impossible, so the mechanism is now an explicit `invalidate-all-sessions` subcommand and a runbook step. Decision 11's same-transaction audit rule is not achieved and cannot be from the API layer. Decision 7 exists nowhere in code. And the record never addressed login CSRF at all, where `SameSite=Lax` governs cookie sending rather than setting, so a cross-site login post makes the victim's browser hold the attacker's principal.

**Tests that could not fail, found by mutation rather than by reading.** The entire per-source login throttle was untested: six independent mutations passed the whole package, including inserting a genuine per-principal lockout, the one thing decision 8 forbids. `fastLoginOptions` sat declared and uncalled, its comment describing tests that were never written. `TestAuditNeverAppearsOnTheChangeStream` asserted on a counter audit never touches, so adding a real `audit.recorded` frame passed. `TestOpenAPIProblemSchemaMatchesEveryClass` omitted two of the classes this step added and cited a sibling test that does not exist. `assertAudited` compared an audit entry's form against the production constant itself, a tautology. Read-API scope authorization had no test at all. In the UI, `<SessionPanel />` could be deleted from `Layout.tsx` with all 266 tests green, because every fixture set `session: null`.

**One review finding retracted on evidence.** The broker builder reported that its ACL test gave a false pass under full-suite load, with the mutated ACL confirmed present. The test-honesty review could not reproduce it in either of two mutation vectors and found the mundane cause: `scripts/test-integration.sh` does `docker rm -f` and re-copies a fresh `acl.conf` on every run, so an in-container mutation cannot survive, and the confirming `docker exec` was against a different container instance. The test is sound. Recorded because "I could not root-cause this" is sometimes a harness artifact, and treating it as a defect would have discarded a good test.

**CI was red at HEAD and nothing but the review caught it.** Two integration tests still set `SHOWMESH_API_TOKEN`, which this step made a hard startup refusal, so the coordinator subprocess exited 1 before `/healthz` answered. The same commit had updated that file's broker plumbing and missed them. The review fixed that first failure and then claimed the final Step 6 gates below were green without checking the pushed GitHub run. They were not: `lint` rejected 68 unchecked CLI output writes and an unused test helper; `integration-fppmqtt` mounted an authenticated Mosquitto configuration without its required password or ACL files; and `integration` timed out because `TestWatchResnapshotsAfterStreamReset` still tried to create a structural overflow with a timing-dependent MQTT burst. That claim is corrected here rather than preserved as if a local pass and a GitHub result were interchangeable.

**The follow-up repair exposed two security gaps while making the build honest.** Invalid bearer tokens and revoked/invalid session cookies disappeared into the same anonymous result as no credential and created no `auth_failure` audit entry. They now record credential form, request path, and a closed reason without recording credential bytes; a missing credential still records nothing, and an audit outage does not change authentication behavior. More seriously, Mosquitto applies every `pattern` rule to every authenticated username, so the `%u` agent grants also gave `coordinator`, `fpp`, and `healthcheck` agent access beneath `showmesh/nodes/<their username>/...`, despite the ACL comments saying the opposite. The effective ACL is now generated from a fixed-role base plus one explicit block per valid agent username; fixed names are reserved, upgrades preserve existing passwords, and the renderer refuses ambiguous non-node usernames rather than granting them anything.

**Decisions made:**

- **Token issuance and non-admin principal creation are subcommands, not endpoints.** ADR-024 decision 0 defines no write endpoint; principal management over HTTP is a surface the record never specified, and a local subcommand matches decision 9's posture that filesystem access is the proof of authority.
- **A database restore is an operator step**, since auto-detection is impossible from inside the restored database.
- **`AuthenticateToken` now checks generation**, and tokens carry one. Without it, decision 12's stale-scope bound held for cookies and silently did not for tokens, including the UI's own break-glass path.
- **The CSRF check is a deny-list**, `Form != FormToken`, not an allow-list on `FormSession`. The credential vocabulary had already grown by two values outside the package that owns it, which is the evidence it will grow again, and an allow-list fails open when it does.
- **Schema v5 was edited in place rather than superseded by a v6**, which is safe only because v5 had never been pushed. Appending remains the rule for anything released.

**Questions raised with the owner:** none blocking. The owner noted the security posture is heavy for a local-only application and chose to proceed for future-proofing, and separately calibrated an incident report: a builder ran `docker compose down -v` from a temp directory sharing the basename `deploy`, which tore down the local dev stack, and that stack is scratch rather than production.

**Deferred:** login CSRF; decision 7's fallback trigger and decision 11's audit atomicity, both now obligations on the first write step; audit pagination, which has no cursor because the wire type carries no row id; the phone check of the new auth components; and the whole-UI styling pass, still parked.

**Verification gates, corrected 2026-08-12:** the original Step 6 session observed `gofmt`, `go vet`, `CGO_ENABLED=0 go build ./...`, local race tests, UI typecheck/lint/tests, the login starvation reproduction and repair, and the listed real-binary/browser checks. It did **not** establish a green pushed CI run; the three red jobs above were present at commit `1ba0d01`. The follow-up repair observed the pinned `make lint` gate at 0 issues, `go test -race -count=1 ./...` across every package, `make test-integration-fppmqtt` against authenticated Mosquitto with separate least-privilege collector and publisher credentials, and the complete `make test-integration` suite against the shipped broker configuration. That full suite includes the real binaries, the structural `showmeshctl` reset/resnapshot path, and direct broker checks proving `coordinator`, `fpp`, and `healthcheck` neither publish nor receive through agent-only grants while a provisioned agent still receives its own command. Commit `0e06e5b` then passed GitHub Actions run `31625186451`: lint, both Go/race versions, the authenticated FPP MQTT integration, the full control-plane integration, UI, and the multi-architecture Docker build were all green.

**Not verified:** anything about a running show. RES-009 is unresearched and gained nine failure rows from ADR-024. Nondeterminism checks ran on macOS only, and this project has already shipped a test that never failed on macOS and failed 15% of the time on Linux.

---

## 2026-08-11 (ADR-024, design session)

**Goal:** write the identity and authorization record ADR-021 rule 5 demands, so the first write endpoint becomes possible. A design session by the owner's instruction: no implementation, no code.

**Completed:** [ADR-024](../decisions/ADR-024-identity-authorization-and-audit.md), superseding ADR-021 and ADR-022 decision 4. Twelve numbered decisions covering principals and credential forms, the write/read authentication split, the three ADR-021 rules carried forward, action scopes and roles, the browser session, CSRF and HTTP methods, login cost bounds, bootstrap and recovery, the fallback-trigger rule, MQTT authorization, audit, and server-side scope expression. Step 6 added to BUILD-PLAN; ADR-021, ADR-022, the ADR index, OPERATOR-UI §14, and CLAUDE.md updated.

**Questions raised with the owner:** four before drafting, on identity source, whether authentication becomes mandatory, MQTT authorization strength, and authorization granularity. Answers: coordinator-local principals in two credential forms; writes only, with the caveat below; per-client broker credentials and ACLs; roles as named scope bundles. Two after: session lifetime (90 days sliding) and whether the owner's own deployment keeps reads open (yes).

**The answer that shaped the record more than any security argument.** Asked whether authentication should be mandatory, the owner chose writes-only and added: *"I really don't want to be messing with credentials when I'm mid show, out in the cold with my phone."* That eliminated more of the design space than anything else in the session. It ruled out short idle timeouts, refresh cycles, per-tab storage, and per-principal lockout, and it turned "reads stay open" from a leftover of ADR-021 into an operational safety property: a credential problem costs the ability to act and never costs visibility, so the failure is one an operator can understand rather than a blank screen indistinguishable from a dead coordinator. It also created a tension the record had to resolve rather than inherit, since every conventional defence against password guessing is a lockout. Decision 8 resolves it with a concurrency bound and per-source latency, neither of which can put a principal into a state a correct password cannot escape.

**Three Opus reviews ran, on constraints, on adversarial attack, and on fact-checking every claim.** All three were told to break the record rather than proofread it. They were worth more than the drafting.

**The two findings that changed the design:**

- **An authorization refusal is not coordinator loss.** Recorded in the current-state block above. The draft used the false equivalence twice, and it was the load-bearing sentence of the lockout argument.
- **Audit fail-closed pointed degradation the wrong way.** Also above. The adversarial reviewer's judgement was that this was the clause the project would most regret, because future decisions would cite its reasoning, and that is why it is now an explicit named safety class rather than a softened rule.

**Four claims the fact-check found simply false**, which is the category this project treats as a defect rather than untidiness:

- The draft said ADR-008 forbids the broker depending on the coordinator. It does not. The recorded constraint runs the **opposite** direction, from the Step 0 review's `depends_on` finding, where the coordinator depended on the broker. The rejection it supported was still right on ADR-012's pure-Go ground; the ADR-008 ground was invented.
- It claimed both Step 5 reviews independently judged the anonymous broker the larger exposure. They did not; they independently found the `CheckRedirect` defect. The broker judgement is ADR-021's own and `SECURITY.md`'s. The draft had manufactured independent corroboration that did not exist.
- It asserted "a running show already survives coordinator loss entirely" as accomplished fact. It is a requirement. RES-009 is unresearched and every step so far has explicitly recorded that nothing about a running show is verified.
- It said no v1 client had ever worked without a credential. Every v1 read client works with none today, since the default is open. The additive argument is sound for a different reason: no v1 client has called a write endpoint because v1 has none.

**Eleven interaction defects the reviews found that the draft had no answer for**, listed because they are the substance of what changed:

- Superseding ADR-021 "in full" silently orphaned three live rules: unauthenticated health probes, credential redaction in logs and problem documents, and the CORS posture. The third matters most now, because the existing middleware already emits `Access-Control-Allow-Credentials: true` for an allow-listed origin, which is close to inert against a hand-typed bearer token and not inert against an auto-attached cookie.
- Session revocation had no effect on an open change stream, because authentication is evaluated once at request start and `/api/v1/stream` stays open indefinitely. The lost phone in a coat pocket is exactly the device holding that connection.
- A stale scope list rendered permissive. It was the one piece of server-returned state exempt from the evidence model, so it had no freshness and defaulted to enabled: ADR-011's defect applied to authorization instead of telemetry.
- `POST /api/v1/session` was an unauthenticated argon2id amplifier with no rate story, and the cold-phone constraint had eliminated the standard mitigation by name without the draft noticing.
- `SameSite=Lax` permits cross-site top-level GET, so "closed structurally" was false without a rule barring state-changing GET, in a project whose own Step 5 lesson is that GET-only is not read-only.
- The `Origin` fallback in the CSRF check could not be implemented without trusting a forwarded header, and its failure mode under the TLS-proxy deployment ADR-022 invites is every write returning `403` while every read works.
- The bearer exemption, if keyed on header presence rather than on the credential that authenticated, is bypassable via URL userinfo attaching `Authorization: Basic` to a top-level navigation.
- ADR-008 recommends one broker carrying FPP, and the draft's ACL model had no FPP client in it, so decision 10's own reopening condition was met by the topology ADR-008 recommends. `allow_anonymous false` would also have silently cut FPP's MQTT output on upgrade, and it breaks the bundle's own broker healthcheck, which runs `mosquitto_sub` against `$SYS/#` with no credentials.
- Broker credentials "generated as part of the deploy bundle" would ship identical in every installation, which is the failure ADR-021 named when it rejected a mandatory shared secret with no distribution mechanism.
- The audit entry recorded an `outcome` that cannot exist at write time, since ADR-003 says a command is not successful because it was sent, and made the idempotency key optional where ARCHITECTURE §8.1 requires it on every command.
- Deleting ADR-022 decision 4 removed the UI's only credential path independent of the session store, leaving every failure of the principal store with no phone-reachable workaround. The input affordance is now kept as break-glass while the shared-secret semantics are deleted.

**What the reviews verified rather than assumed**, which is worth recording separately: argon2 was compiled with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64` to confirm the ADR-012 claim rather than take it on faith; the middleware ordering that puts version negotiation before authentication was read in the source; the Mosquitto `%u` pattern was checked against the man page, including that `%c` is self-granting and that `pattern` rules apply to all users regardless of preceding `user` lines; `Sec-Fetch-Site` was checked to need Safari 16.4 or later, which is why the record names old iOS as needing the bearer path; and `ui/nginx.conf` was confirmed to forward cookies correctly today.

**One mitigation that survives review as good engineering and wrong target.** The FPP MQTT collector is subscribe-only by construction, with no publish method, no Last Will, and per-suffix filters. Every one of those binds ShowMesh's code and none of them binds anyone who reads the credential out of `.env` or `docker inspect`, where it is a shared home-automation account with publish rights on a broker whose topics drive the display. The record now requires a dedicated read-only account on the foreign broker in documentation, and states that the code-level construction does not address the exposure it appears to.

**Decisions made:** all twelve are in ADR-024 and are not restated here. The four that were genuinely close: reads staying open rather than closing (operational safety beat OBSERVABILITY §13, recorded as knowingly unmet); refusing to start when `SHOWMESH_API_TOKEN` is still set, which is the harshest of three options and the only one that cannot silently reopen a closed API; keeping the bearer-paste field as break-glass rather than deleting ADR-022 decision 4 outright; and carving blackout out of audit fail-closed.

**Deferred, with reasons:** target-scoped authorization, because there is one operator and no consumer to design the taxonomy against, which is ADR-021's own argument and still true; message-level command authentication, with an explicit named condition that reopens it; OIDC and forward-authentication as extension points; and node enrollment automation, with a constraint recorded for whoever builds it, since delivering broker credentials from the coordinator would give a rebooting node a boot-time coordinator dependency it does not have today.

**Verification gates:** none run, and none applicable. No code was written, no test was added, and nothing in this session raises any research record above its current level. ADR-024's survivability argument is an argument from requirements; RES-009 remains unresearched and the failure cases the record's consequences list are its work, not this session's.

---

## 2026-08-11 (Step 5 follow-through)

**Goal:** close the loose ends Step 5 recorded rather than fixed, chosen by the owner over starting the identity ADR.

**Completed:**

- [ADR-023](../decisions/ADR-023-change-stream-observation-deltas.md), plus its implementation in the coordinator, `showmeshctl` and the UI.
- Observation pruning, with a completeness flag on the collector boundary.
- `make test-integration-fppmqtt` wired into CI, so the retained-versus-live rule finally has end-to-end coverage on every push. `make test-integration-fpp` stays out deliberately; its image is a multi-gigabyte FPP source build.

**The measurement that mattered, and the two defects it found that tests did not.**

The point of the ADR was payload size, and the honest way to check it was to run the real stack against the real fleet and count bytes. Three measurements, each one exposing something the suite was happy with:

1. **43.2 KB/s full versus 10.3 KB/s delta, a 4.2x reduction.** Good, and wrong. Delta frames carried **67 to 76 signals each** where four to nine had actually moved, and the list included signals that cannot change: `fpp.host_name`, `fpp.mode`, `fpp.mqtt.configured`.
2. The cause was `ValidForSeconds`, a **per-collector constant** (45s for `fpp-rest`, 30s for `fpp-mqtt`) left out of the diff mask. It flips for exactly the same reason `Source` does and at the same instant, so every precedence flip made all ~151 overlapping signals of an instance look changed. `fppInstanceDiffProjection`'s own doc comment named `ValidForSeconds` as deliberately remaining in the projection, which was internally inconsistent with the sentence above it deciding that provenance is not substance.
3. Masking it moved the average from 67-76 to **53** signals per frame, with a max of 150. Still wrong, and the second measurement is what caught it: **the masking rule existed twice.** `fppInstanceDiffProjection` and `maskEvidenceForDiff` were separate implementations, each carrying a comment asserting it applied "EXACTLY" the rule the other applied. Fixing one did not fix the delta path. Final measurement after collapsing them into one function: **1.0 KB/s, averaging 4.7 signals per frame, min 2, max 9, a 44x reduction against the full stream.**

That is the second time in one day this project shipped two implementations of one rule with a comment claiming they agreed, and the second time the duplication was found by behaviour rather than by review. The decoder case was caught during fold-in; this one survived a builder, a mutation-checked test suite, and my own first fix. `TestDiffMaskingRuleHasExactlyOneImplementation` now fails if they diverge again for any field, without anyone needing to notice a comment went stale.

**Decisions made:**

- **Delta frames are opt-in per connection, not the default** (ADR-023). Both alternatives fail silently: a client that replaces on a delta renders four signals out of 349 and looks healthy, and a client ignoring an unknown event kind stops updating on a connection that stays green. ADR-020's non-resumability rule exists because a gap is indistinguishable from a quiet system; defaulting to deltas would recreate that ambiguity at the client instead of the transport.
- **The two frame kinds have opposite merge semantics, and that is now written down** (decision 3a) rather than left to be inferred from the coordinator's behaviour. It was added *after* the coordinator landed, because implementing it is what surfaced the ambiguity.
- **Only a complete poll may prune.** A backed-off poll returns no observations deliberately, and treating that as "everything is gone" would erase an instance's entire evidence on its first backoff cycle.
- **`Quality` is deliberately not masked** in the diff, unlike `Source` and `ValidForSeconds`. It describes how a value was determined rather than which collector won, and it does not currently vary between the two sources for one signal. If a future source makes it flip, it belongs with the others.

**Verification gates:** `gofmt`, `go vet`, `make lint` at 0 issues, `go test -race -count=1 ./...` across all packages, `go test -count=20` on `internal/coordinator/api` for nondeterminism, `CGO_ENABLED=0 go build ./...`, UI typecheck, lint, 213 tests, and a production build. The UI's request-path change was verified in a real Chrome tab against the running Compose stack, which is the specific defect class Step 4 was burned by. Both the `ValidForSeconds` masking and the single-implementation guard were mutation-checked. Measured read-only against the live fleet through the shipped Compose bundle and its ADR-022 proxy, not a dev server.

**Verified on a real phone by the owner, which closes the gap Step 4 taught this project to distrust.** The port grid reads correctly on a real device: a smart-receiver blind spot is obviously distinct from a measured zero, which is the single guarantee Step 5 exists to provide and the one that had only ever been checked in jsdom and a 390px iframe. The desktop sidebar, broken since Step 4 and fixed in Step 5, is also confirmed good on a real browser.

**One finding from that check, filed rather than fixed: the observation list is hard to read.** The owner's assessment is that this is a design problem rather than a functional one, and it joins the deferred styling pass rather than being patched now. Recording it here because "hard to read" on an operator surface stops being cosmetic at some volume, and 351 observations on one instance is already past what the Step 4 layout was designed for. The whole-UI styling pass remains deliberately deferred to the end, per the Step 4 decision.

**Still open:** everything Step 5 deferred to RES-013 (metric history, retention tiers, and the write amplification of re-upserting every signal each poll).

---

## 2026-08-11 (Step 5)

**Goal:** fill the Step 4 surface with the four signal groups an operator actually looks at, collected read-only from the deployed fleet rather than from a container. Still read-only; ADR-021 rule 5 continues to bar every write endpoint.

**Completed:**

- `internal/coordinator/collector/fpp` extended to `/api/fppd/ports` and `/api/system/info`, with the full playback, controller-health, platform and per-port signal vocabulary. Its decoders are exported as pure `SignalValue` functions that know no clock.
- `internal/coordinator/collector/fppmqtt`: a second collector behind the same interface, subscribing read-only to FPP's own MQTT status topics on the operator's existing broker. Push-to-poll: a subscription callback keeps the latest message per topic with its retain flag, and `Poll` renders it.
- Store schema v4: `source` added to the observations primary key.
- `internal/coordinator/api/precedence.go`: read-time resolution of multi-source evidence.
- `deriveInstanceHealth` rewritten; see the decisions below.
- `ui/`: signal grouping, a port grid distinguishing measured current from a smart-receiver blind spot from a collection failure, warnings, version skew, and four new dashboard panels.
- `make test-integration-fppmqtt` against a throwaway local broker.

**The live probe came first, and it corrected the specification before any code was written.** BUILD-PLAN's Step 5 was written from an earlier partial probe. A fresh read-only pass over all three hosts found five things it did not have, each of which changed the work:

- **Three different `/api/fppd/ports` shapes on one fleet.** fpp-player returns `[]`, fpp-remote-a returns 32 elements (16 with `ma`, 16 smart-receiver), fpp-remote-b returns 48 (16 and 32). An empty array is a Pi with no output cape and is a measured zero, not a failure and not an absence.
- **Player and remote report structurally different status documents.** `current_playlist`, `next_playlist`, `scheduler` and `repeat_mode` are absent on both remotes, replaced by `playlist`, `sequence_filename`, `media_filename`, `seconds_elapsed`. The collector had been reporting those absences as `collection_failed`, which is false: nothing failed.
- **The fleet was already on a broker, and not ours.** All three report `MQTT: {configured: true, connected: true}` against the operator's existing home-automation broker. BUILD-PLAN recorded `connected: false`. Repointing them is a settings write to a live show host, so the collector subscribes to the foreign broker instead.
- **A fourth FPP exists only as retained state.** `fpp-ghost`, branch v9.2, is not in the reference installation. Every one of its topics arrived retained and it published nothing live in a 60-second capture: a complete, plausible, healthy-looking status document of entirely unknown age. It became this step's best acceptance test.
- **`GET /api/settings/MQTTPrefix` returns a schema with no `value` key at all**, while `MQTTHost` and `MQTTUsername` have one. The RES-002 trap, live, on two more settings.

**Decisions made:**

- **The FPP MQTT collector subscribes to the operator's existing broker** rather than requiring FPP to be repointed at ShowMesh's. Chosen because the alternative is a settings write to a live display. It is a collector source and must never be merged with the ADR-008 control plane, which is stated in the package doc comment because merging them later would look like a tidy-up.
- **The connection is subscribe-only by construction**, not by convention: the client sits behind an interface with no publish method, no Last Will is registered, and the subscription filters are an explicit per-suffix list rather than a host-scoped `#`. That last one was a builder's deliberate deviation from the specification and it was right: `falcon/player/<host>/#` would still have matched `command/run`, which FPP acts on.
- **Both sources emit the same `SignalID` for the same fact, and the store keeps both rows.** Resolution happens once, at read: a value with a known observation time beats a value of unknown age, which beats an absence; within the first tier the later observation wins; ties break toward `fpp-rest`, because a REST value came from a round trip this coordinator initiated while an untimed MQTT value is a replay. Adding `source` to the primary key rather than arbitrating at write time is an ADR-011 consequence: discarding evidence on the way in destroys provenance and makes the rule untestable from outside the process.
- **Only three signals are health-critical**, and `fpp.warnings.*` is deliberately not among them. FPP's own list mixes "A Log Level is set to Debug" with "Cannot Ping ArtNet Channel Data Target"; classifying those strings would be ShowMesh inventing a verdict from text it does not understand. Warnings are surfaced prominently and never colour the badge.
- **A `healthy` verdict requires `fpp.fppd.state` to be present and running.** `fpp.reachable` alone was sufficient, which means an instance could report healthy on the strength of its HTTP server answering. Not reachable in today's code, but one modelling decision away, and this step made exactly that kind of decision five times.
- **An unreachable instance reports `unknown`, never `failed`.** The Step 5 specification's own table said `failed`; the code was right and the table was wrong, because Step 3 decided this deliberately and nothing here supplies the lifecycle context that would justify a more confident verdict.
- **Observation changes still produce no `/api/v1/events` entries.** Which transitions deserve durable history is an OBSERVABILITY question this step did not answer, and inventing one here would fill the event log with playlist churn.

**One piece of L1 verification, because absence and emptiness are different claims.** fpp-remote-b omits `warnings` from its REST status while its MQTT topic publishes `[]`. Rather than guess which FPP means, the builder read `src/httpAPI.cpp` at commit `7e3c6acb0`, which is the `RemoteGitVersion` fpp-player itself reports, and found the field built only inside `for (auto& warn : WarningHolder::GetWarnings())`. The key is never created when the list is empty. Independently re-verified from the FPP repository during fold-in, at lines 120-124 of that file. Recorded in RES-002's evidence section.

**What the live read-only run actually produced**, against three hosts and the broker:

| Instance | Health | Observations | Note |
|---|---|---|---|
| `fpp-main` | healthy | 51 | `fpp.ports.count` = 0, measured |
| `fpp-remote-01` | healthy | 253 | 32 port elements |
| `fpp-remote-04` | healthy | 351 | 48 port elements |
| `fpp-01` | unknown | 61 | retained-only ghost, every signal `unknown_age`, none with a non-null `observedAt` |

On fpp-remote-b all 48 `current_ma` signals resolved correctly: 16 `current` at 0 mA with unit `milliamps`, and 32 `unsupported` carrying no value at all. Precedence ran live and mixed per signal: MQTT won `fpp.power.bad`, `fpp.fppd.state` and `fpp.ports.count` on freshness at roughly 1 Hz against a 15 s REST poll, while REST won `fpp.reachable` because MQTT has no such signal.

**Findings from review that mattered.** Two Opus reviews ran, on constraints and on test honesty, both instructed to break the code rather than read it. Both independently found the same top defect.

- **GET-only is not read-only.** Neither HTTP client set `CheckRedirect`, so Go's default followed up to ten hops to any host and any path. A server answering `/api/fppd/status` with a 302 to another host's `/api/command/Start%20Playlist/Christmas?repeat=1` had all four of the collector's requests land there, reproduced against a recorder. Since FPP invokes commands over GET, the "never a non-GET" guarantee this step was built around protected nothing on its own. The fix must live inside the package because `Options.HTTPClient` lets a caller supply the transport; a reviewer proved a custom `RoundTripper` could rewrite the method to POST.
- **A JSON `null` fabricated a measured value**, including 0 mA on a blind port and `powerBad: false` contributing healthy. The realistic trigger is not FPP but the broker, since any publisher there can put that payload on a `port_status` topic.
- **The precedence rule was never proven to be applied.** Deleting `ResolveObservations` from `mapFPPInstance` left the entire Go suite green, and so did deleting it from `handleObservations`. The function was tested exhaustively in isolation and the store was tested for coexistence; nothing tested the layer where resolution has to happen. That is acceptance criterion 4, tested one layer away from where it holds, which is the Step 3 and Step 4 shape exactly.
- **A tier of the precedence rule could be deleted with no test failing.** Making `absenceRank` a constant, removing "unsupported beats collection_failed beats not_collected" entirely, left the package green: all three cases for that tier put the winner on `fpp-rest`, so the static source tie-break alone produced the right answer and the named rule was never the deciding factor.
- **`TestSubscriptionFiltersNeverIncludeCommandTopics` could not fail.** It substring-matched filter strings, so `falcon/player/fpp-player/#` passed while subscribing to the live command topic. It now resolves each filter against concrete forbidden topics using real MQTT wildcard semantics.
- **`RetainAsPublished: false` was load-bearing and untested.** Flipping it green-lit the suite. Since this fleet publishes every topic retained, `true` would set the retain flag on live forwards too and every signal on every healthy host would read `unknown_age` forever: the ghost rule applied to the whole fleet, on one boolean.
- **A present-but-undecodable field on a remote-mode host reported `unsupported`** with the reason "host is in remote mode; FPP does not report a repeat mode", when FPP did report it. Criterion 3 failing in the honest-looking direction.
- **The MQTT password leaked when supplied inside the broker URL.** `SHOWMESH_FPP_MQTT_PASSWORD` was redacted; the same secret by another door was echoed into three validation errors and logged verbatim at startup. The ordering of the fix is load-bearing: a value that is both malformed and credentialed reaches `url.Parse`, whose `*url.Error` embeds the URL in its own message, so the userinfo check must run before the parse. Mutating the fix printed the full password back out, which is how that was confirmed.
- **The UI rendered the ghost's version as a confident bare string**, ignoring its `unknown_age` state, in three places that reached for `.value` without `.state`.
- **`trapPrefix` could never fail a test.** Its panic fires inside an `http.Handler`, which `net/http` recovers, so a regression into `/api/settings` would have surfaced only as `collection_failed`, looking exactly like an unreachable FPP.

**What the reviews tried hardest to break and could not:** the retained-versus-live rule. Verified against a real broker that a retained replay yields `unknown_age`, that a retained publish arriving while subscribed correctly yields `current`, and that polling again does not move `observedAt`. The fourth attempt at this project's three-times-caught defect did not land. The precedence resolver is also order-independent across 20,000 random groups in six permutations each, the schema v4 migration genuinely builds a v3 database and proves preservation, and the OpenAPI change is additive.

**Duplication found the bug in the code that replaced it.** The MQTT collector was built in parallel with the REST collector and, not yet having its decoders, wrote its own. Unifying them was ordered as a defect fix, and the throwaway copy turned out to be the correct one: `fpp.PortSignals` leaked a duplicate-key port element's signals before detecting the collision, violating its own doc comment, while the copy had independently got it right. A quieter divergence surfaced too, `fpp.position.*` typed `float64` on one path and `int64` on the other.

**The SSE finding, measured twice and deliberately not closed.** A first live run showed 860 KB in 20 seconds, about 43 KB/s per connected browser, on an idle system with the display de-energized. The obvious hypothesis, that timestamp refreshes were firing the hub, was **refuted** by measurement: an MQTT poll with no new message produces byte-identical JSON. Three real causes were found instead. One is an ADR-020 violation dating to Step 3: the stale-evidence reason was built with `fmt.Sprintf("value is %s old, ...")`, a precomputed age inside a payload, which re-renders differently every tick and defeats the diff outright. That is fixed, and the diff key is now state-aware. A second live run then confirmed the suppression works perfectly, **zero no-op frames in 17 frame-pairs**, and that stream volume did not improve, at roughly 57 KB/s for three hosts.

The reason is the part worth carrying forward. Every frame was triggered by a genuine value change, always from the same few signals: `fpp.uptime.seconds` increments every second by definition, and the K16 voltage and temperature sensors jitter continuously. So four to nine signals genuinely change and the coordinator re-sends all 349 observations, about 90 KB for fpp-remote-b, to report it. **The problem is not churn, it is that the change stream has no delta granularity.** Fixing it means per-observation delta frames, which changes the SSE contract and belongs to ADR-020 rather than to a patch at the end of a step. Measured consequence, from Step 4's back-pressure numbers: a phone with roughly 20 KB/s of usable wifi falls the 64-frame buffer behind in about five minutes, is reset, re-fetches a snapshot, and repeats.

**Questions raised with the owner:** how to ingest FPP MQTT given the fleet is on a foreign broker (answer: subscribe to it read-only, since repointing FPP is a write to a live display); how to structure the live fleet run (answer: a one-off recorded manual run, so no committed test can ever be pointed at the display by accident); and how the collector should get broker credentials (answer: reuse the existing account, with the shared-credential exposure noted).

**Deferred, with reasons:**

- **Per-observation delta frames on the change stream.** Measured above. Needs an ADR-020 decision, not a patch.
- **Observation rows are never pruned.** A 48-element `port_status` followed by `[]` leaves 288 per-port rows behind forever, aging to `stale` and rendering as ghost ports of a cape that is no longer installed. Same for a renamed port, a removed sensor, or an instance dropped from configuration. RES-013 owns retention and the fix has real semantic content, since absence from one poll is not deletion.
- **Write amplification.** Each MQTT poll re-upserts every signal, roughly 140 SQLite writes per second across the fleet at idle, almost all unchanged. Same owner.
- **`SHOWMESH_MQTT_BROKER` is redacted in logs but not rejected for carrying userinfo**, unlike the FPP MQTT one, because it is the ADR-008 control-plane broker and an existing deployment may legitimately be configured that way.
- Alerting, metric history, the preview wall, controlled devices, and every write operation.

**Verification gates:** `gofmt` clean; `go vet ./...` clean; `make lint` at 0 issues; `go test -race -count=1 ./...` passing across all 19 packages; `CGO_ENABLED=0 go build ./...` clean; UI typecheck, lint, and 207 tests passing; a production UI build. Go test functions now total 552. The test-honesty review ran the Go suite at `-count=20`, then `-count=30` at two CPU counts under deliberate load, and the UI suite five times, finding no nondeterminism; no new test uses a real sleep, timer, or wall clock for an assertion. `make test-integration` passing against real Mosquitto; `make test-integration-fppmqtt` passing against a throwaway broker.

Verified against the real fleet, read-only: all three hosts plus the broker, with every acceptance criterion demonstrated on live data rather than a fixture. **Not verified:** anything about a running show, anything about the reference switch, and anything requiring an energized display. No non-GET request and no MQTT publish was issued to any live host or the operator's broker at any point in this session.

**What this step does not claim.** Every `ma` on the fleet reads 0 because the display is de-energized. That confirms shape and type and proves nothing about whether current telemetry works. RES-011 is not raised. Everything here is verified against FPP 9.4, `9.x-master-822-g56515e4d`, and these OS builds only; the intended fleet-wide move to a 9.x release or the FPP 10 beta is a material environment change that will make these conclusions stale.

---

## 2026-08-11 (Step 4)

**Goal:** the first operator-facing surface, and the two decisions ADR-021 and OPERATOR-UI §4 deferred to the step that builds it.

**Completed:**

- [ADR-022](../decisions/ADR-022-operator-ui-serves-the-api-same-origin.md), settling UI-to-API topology and browser token handling before any UI code was written.
- `ui/`: a React and Vite TypeScript SPA. API client with a hand-written `text/event-stream` parser, a connection state machine with bounded backoff and jitter, version negotiation, and a framework-free model exposed to React through `useSyncExternalStore`. Dashboard, node list and detail, capability grouping, FPP list and detail, and event history. Plain CSS with custom properties, no framework, no component library, no runtime fetch of anything.
- `ui/Dockerfile` and `ui/nginx.conf`: a static-asset container that also forwards `/api/*`, and the `ui` service in the Compose bundle.
- API types generated from `api/openapi.yaml`, committed, with a CI check that fails on any diff.
- 111 unit tests, including a real `node:http` server driving the store rather than a mocked `fetch`.

**Decisions made:**

- **The UI container serves the API same-origin** (ADR-022 decision 1). Not chosen on architectural purity, which favored the direct alternative, but on the two operator-facing costs it removes: a runtime base-URL document written at container start, and a CORS allow-list whose misconfiguration is indistinguishable from an outage.
- **The proxy forwards credentials and never holds or mints them** (decision 2). This is the load-bearing rule and it outlives the shared-secret posture that motivated it. Its test is that removing the proxy and pointing a client straight at the coordinator changes nothing except the origin.
- **The browser holds the ADR-021 secret in `sessionStorage`** (decision 4), prompted by a `401`, with no login, identity, expiry, or logout. ADR-021 feared that answering early would force a session model the superseding ADR must unwind; the answer chosen is small enough to delete.
- **The dashboard renders only subsystems the coordinator models.** No empty audio, SMPTE, projector, or weather panels. An empty panel asserts that a subsystem exists and is not reporting, which is a false statement about the system. Deliberately not the same rule as evidence absence within a modeled subsystem.
- **The UI does not recompute the coordinator's health verdict**, even when disconnected and the evidence is provably old. The verdict has provenance; the UI inventing its own is what ADR-011 forbids. What was corrected was the age claim attached to it.

**Questions raised with the owner:** the ADR-021 topology and token questions above, the framework choice ADR-015 left open (React and Vite), and whether a disconnected client should degrade the coordinator's evidence badge itself (answer: no, keep the verdict, fix the age).

**What only a running browser could catch, and why it matters more than the fixes:**

- **The client could not make a single request in Chrome.** `fetch` was invoked as `this.fetchImpl(...)`, so its receiver was the client instance rather than `Window`, which a browser rejects with `Illegal invocation` and Node does not check. This survived 99 passing unit tests, three independent reviews, and a clean build of the shipped image. The generalizable lesson is not "run the app": it is that **a test environment differing from the deployment environment in one detail will report success on exactly that detail**, and the closer the harness gets to real (a real HTTP server, real SSE bytes) the more convincing that false success looks.
- **Evidence ages froze while the freshness notice advanced.** Stopping the coordinator for 100 seconds left the evidence panel reading `current` and "observed just now" while the banner correctly reported the disconnection. Ages were anchored to the last response's `serverTime` as a fixed "now", so they stopped moving exactly when an operator most needs them. Fourth appearance of this project's recurring defect: a time presented more favorably than the evidence supports.

**Findings from review that mattered:**

Three reviews ran: constraints and ADRs, test honesty, and a fix-verification pass. The test-honesty review applied 87 mutations to production code and attacked all 51 tests then present.

- **`env_file` put `SHOWMESH_API_TOKEN` and the broker password into the UI container.** Only two variables were named under `environment:`, and `env_file` loads the whole file. Three comments in the bundle asserted the container never holds the token. Confirmed by resolving the config with a real `.env` present, and confirmed fixed the same way.
- **The client loaded the hundred *oldest* retained events and labelled them "Recent events".** `since` defaults to 0 and is an exclusive lower bound in ascending order, so the initial fetch returned the beginning of history, which was then reversed and rendered as newest-first. `latestEventSeq` sits in the snapshot for exactly this and was unused. Confirmed by driving the real store against a server implementing the coordinator's own `/events` semantics with 250 events.
- **A half-open connection rendered as "Live" indefinitely.** No idle deadline on the stream read and no request timeout, while the coordinator emits `: keepalive` precisely so a quiet connection can be told from a dead one.
- **Collector state and reason were dropped entirely**, rendering a failed collector as the number `1`.
- **The dashboard never surfaced FPP `unknown` health**, so a system that knows nothing reported "nothing needs attention".
- **An empty `supportedVersions` rendered as a positive claim** about what the coordinator supports, made from no information.
- **Five tests passed with the behavior they named removed.** The worst was the only test in the suite that sent an `event.recorded` frame: its dedupe assertion was "the duplicate does not appear", which is also what happens when the feature is absent, so live event delivery had no test that failed when broken. Two others were guaranteed by their own fixtures, and one carried a comment describing an assertion that did not exist.
- The Step 3 defect shape did **not** recur: deleting the snapshot fetch outright fails five tests.

**A flaky test, fixed rather than tolerated:** the full suite failed roughly one run in ten under load, from a real 15ms keepalive write interval racing a real 40ms idle deadline. Fixed with an injectable clock seam so the production path is exercised against time the test controls, not by widening the timeout, which would have discarded the claim. Verified 30 consecutive clean runs under deliberate CPU load.

**Deferred:**

- **Overall visual styling.** The operator's assessment is that it works and looks unfinished, and that a styling pass belongs at the end rather than now. Deliberately deferred, not overlooked.
- No browser-driving end-to-end suite. The five acceptance criteria were verified by hand against the running stack; automating them needs a browser in CI and its own decision.
- Desired state, assignments, and reconciliation status, which the API deliberately does not ship.
- Alerting, the preview wall, the house topology map, controlled devices, and every write operation.

**Two things found after the step first landed, both worth more than the fixes:**

- **The verification gap I recorded was the wrong one.** The phone layout went in as "unverified" because the tooling could not force a phone-width viewport. The operator checked it on a real phone: the phone view was fine, and the **desktop sidebar** was the broken surface, with `flex: 1` inherited from the bottom tab bar stretching each nav link to a fifth of the viewport height. The surface I flagged was correct and the surface I never doubted was not. An emulated viewport and a real device are different claims, and so are "I could not check this" and "this is probably wrong".
- **A CI test that was a coin flip, and passed or failed regardless of correctness.** `TestSlowSSEConsumerGetsResetAndDisconnected` failed twice on Linux while passing 6/6 on macOS in 1.6 s against a 20 s bound. Measurement refuted the obvious hypothesis: the handler wrote the entire 200-frame burst with **no write exceeding 20 ms**, and the overflow branch never executed, so no reset was correctly ever sent. Two findings came out of instrumenting it. The real variable is **frames per render pass**, because an MQTT burst arrives one hello at a time and each poke of the hub renders separately: Linux produced 165 passes of one frame where macOS produced 109 of one, 49 of two, and 29 of three, so a buffer of 2 survives one distribution and not the other. And **"the client is not reading" is nearly useless as back-pressure**: a probe measured 4.0 MB into the kernel on Linux and 1.5 MB on macOS before a single write blocked, against a burst whose entire wire volume is roughly 120 KB. The test now creates the overflow structurally, by starting a second coordinator over a database already holding 200 nodes so its first render pass hands the hub all 200 at once, with no broker attached so another test's retained messages cannot consume that pass. Verified on Linux at 0 failures in 25 runs, from 3 in 20 before, and both mutations of the production behaviour it names make it fail. The coordinator also now logs when it queues a reset for a full buffer, because it was disconnecting clients and keeping no record that it had.

**Verification gates:** `gofmt` clean; `go vet ./...` clean; `make lint` at 0 issues; `go test -race -count=1 ./...` passing; `CGO_ENABLED=0 go build ./...` clean; `make test-integration` passing against real Mosquitto with real subprocesses; UI typecheck, lint, and 111 tests passing, the suite run 30 times under load without a failure; generated API types byte-identical to a fresh generation from `api/openapi.yaml`; both images building. All five acceptance criteria verified against running containers with two real agent subprocesses advertising over the bundled broker, and a fake version-2 coordinator for the version-negotiation criterion. Not verified: anything on real show hardware, and the phone layout.

---

## 2026-08-11 (Step 3)

**Goal:** the first slice of real observability, and the versioned public control API and change stream that ADR-014 requires, designed and shipped before any UI exists.

**Completed:**

- `pkg/observation`: the OBSERVABILITY §4.1 model. Provenance, freshness, a six-state evidence vocabulary (`current`, `stale`, `unknown_age`, `not_collected`, `collection_failed`, `unsupported`), and the five health states. Constructors make it impossible to build a value with a fabricated observation time, and `SignalID` syntax is validated rather than merely documented.
- `internal/coordinator/collector` plus `collector/fpp`: a source-neutral collector shape and the FPP REST collector, with bounded timeouts, non-overlapping polls, and backoff with jitter.
- `internal/coordinator/store`: observation persistence (latest-only) and an append-only event history with retention bounds by age and row count.
- `internal/coordinator/api` and `api/openapi.yaml`: the `/api/v1` surface, the SSE change stream, version negotiation, RFC 9457 problem documents, optional bearer authentication, and CORS.
- `cmd/showmeshctl`: the independent non-UI client.
- The integration harness now execs the **real coordinator binary** and observes it through the new API, instead of wiring the components in-process.
- [ADR-020](../decisions/ADR-020-control-api-shape-and-change-stream.md) and [ADR-021](../decisions/ADR-021-read-api-authentication-posture.md).

**Decisions made:**

- **Server-Sent Events, not WebSocket** ([ADR-020](../decisions/ADR-020-control-api-shape-and-change-stream.md)). The deciding argument was the acceptance criterion itself: with SSE, exercising the contract without a browser is `curl -N`, and a contract that needs a client library before anyone can inspect it drifts towards private. The stream is deliberately not resumable, which is enforced structurally rather than documented: no `id:` field so browsers never ask for resume, per-connection sequence numbers so no cursor can become global, and a `stream.start` frame demanding a snapshot on every connection.
- **Optional shared-secret authentication, off by default** ([ADR-021](../decisions/ADR-021-read-api-authentication-posture.md)), with a startup warning when unset. The ADR records bluntly that one shared secret is not an identity and does not satisfy ARCHITECTURE §10.4, and it bars the first write endpoint until superseded. It is expected to be superseded, and it says so.
- **The API warranted its own ADR** rather than sitting behind ADR-014. ADR-014 settled what the API is; the transport, the non-resumability rule, the evidence-absence vocabulary, and additive-only compatibility are durable constraints a future contributor could otherwise improve away one at a time.
- **Wire types are a separate layer from domain types**, mapped between. Duplication on purpose: if domain structs carried the JSON tags, an ordinary refactor would silently change a public contract and the version in the path would be a lie.
- **The published contract is permissive; strictness is a test-only overlay.** `additionalProperties: false` on 26 schemas made the conformance test catch drift in both directions, and simultaneously told every generated client to reject the additive changes v1 explicitly permits. Both properties were wanted, so they were separated.
- **No desired state, assignments, or reconciliation status in v1.** OPERATOR-UI §5 lists them as the API's eventual minimum; the coordinator does not model them, and a `reconciliationStatus` that no code computes would be rendered by a UI and read by an operator as a verdict.
- **`FPPInstance.health` stays `unknown` for a persistently unreachable configured instance** rather than `failed`. OBSERVABILITY §4.2 arguably supports `failed`, but Step 3 has no concept of an instance being required and no lifecycle context to judge against; inventing one to reach a more confident verdict is what ADR-011 forbids.
- **Version negotiation runs before authentication**, so version skew stays diagnosable without credentials. Recorded as a choice rather than left to be rediscovered.

**Questions raised with the owner:** whether FPP MQTT ingestion belonged in this step (answer: defer it, record the narrowing, since REST supplies the whole signal set and FPP MQTT depends on operator-side configuration that cannot be verified here), and what authentication posture ships (answer: the optional shared secret above).

**What the FPP bench caught before a line of collector code was written:** `GET /api/settings/MultiSyncEnabled` returns the setting's *schema*, not its value. A Go struct with a `value` field decodes that body without error and yields `false`. Since `MultiSyncEnabled` defaults to off, the wrong implementation produces the right answer today and its test passes; it breaks the moment MultiSync is enabled. Worse, once the setting has been written even once the endpoint *does* gain a `value` key, as a string rather than a boolean, so two FPP hosts behave differently and are indistinguishable without knowing this. The usable signal is the running daemon's own `multisync` flag in `/api/fppd/status`, which flips only after an `fppd` restart because the setting carries `restart: 2`. Verified end to end against FPP 9.5.3. Also recorded: several numeric-looking status fields arrive as JSON strings, so a struct declaring an integer fails to unmarshal the whole document and the collector reports the FPP unreachable, a decoding bug wearing a network fault's clothes. All of this is in RES-002's evidence section.

**Findings from review that mattered:**

Three independent reviews ran: constraints and ADRs, test honesty, and the public contract. Two of the three verified by running the real binary or by breaking production code and confirming a test failed.

- **Three tests passed with the behavior they named removed.** The worst asserted that the change-stream client never applies a delta before fetching an authoritative snapshot, and stayed green with the snapshot fetch deleted entirely, because it accepted "connected" or "snapshot" as the first line and the client prints "connected" first. It sat on this step's own acceptance criterion. A second claimed a slow consumer receives `stream.reset`, and only checked that the stream ended. A third claimed shutdown closes streams, and passed with the shutdown path deleted, because the test closed the client connections itself. This is the same shape as Step 2's fake-connection shutdown test, twice over, and it is why the reviewer was told to break the code rather than read it.
- **A wedged subscriber could never be told it was wedged.** Clearing the connection write deadline was the correct fix for a 10 second `WriteTimeout` killing every stream, but clearing it with nothing in its place meant a client that stops reading blocks its own handler forever, so the buffer-overflow reset the hub queued was never written, the connection never closed, and the goroutine and its buffers were pinned until process exit. Precisely the silent drop ADR-020 exists to forbid, reachable by anyone on the show VLAN with authentication off by default.
- **The published contract told clients to ignore unknown fields while declaring every schema closed.** A client generating types from the document breaks the first time a field is added additively, which ADR-014 makes a permanent condition rather than an edge case.
- **`/api/v1/observations` could never return node evidence while documenting that it did**, because node evidence is synthesized on read and only collector output is persisted. Fixed by unioning at read time rather than by persisting node evidence, which would have created two sources of truth for the same facts.
- **The snapshot read its event cursor after its resources**, so the "no gap" guarantee in its own doc comment was false: a transition landing between the two reads is invisible to a client that follows the documented snapshot-then-events sequence.
- **Event retention did not do what its comment claimed.** Pruning fired on every hundredth append within one process lifetime, with an in-memory counter, so a coordinator that records a few transitions per week and restarts between shows never pruned at all and the documented 30 day age bound was fiction. Two comments asserted as fact things that were false.
- **Staleness-driven offline transitions never reached the event history**, because transitions were only recorded when a message arrived. A node whose heartbeats simply stop is the transition an operator cares most about, and the durable history said it had been online since its last message.
- **`collectedAt` was populated on evidence that was never collected**, which is the `observedAt` fabrication this project already guards against, one field over.
- **Two doc comments asserted behavior nothing implemented**, and one asserted a guarantee about the OpenAPI document that did not exist. This project treats that as a defect rather than untidiness, and it has now been found in three consecutive steps.
- The API's own `POST` on a real route answered "no route matches", which is false, and is exactly where a client discovers that a deliberately read-only API is read-only.

**Deferred:**

- FPP MQTT ingestion, with the reason recorded in BUILD-PLAN.
- Metric history, retention tiers, and downsampling. Observations are latest-only; RES-013 owns the design and guessing here would pre-empt it.
- Full de-typing of the integration suite, which still decodes some assertions through the server's own wire types. Raw-key assertions were added for the load-bearing cases.
- Alerting, the preview wall, controlled devices, and every write operation.
- Running the multisync probe against the real FPP player, and everything else RES-002 tier 2 needs.

**A harness gap found while proving a fix, worth its own line:** `SHOWMESH_TEST_STALENESS_WINDOW` was never forwarded into the coordinator subprocess's environment, so every coordinator in the integration package had silently been running with the production 30 second window regardless of the override. Nothing failed because of it, which is the point: a test knob that is quietly ignored makes a suite slower and its timing assumptions wrong without ever reporting anything. Found only because a new test needed the window to actually be short.

**Verification gates:** `gofmt` clean; `go vet ./...` clean; `make lint` at 0 issues; `go test -race -count=1 ./...` passing; `CGO_ENABLED=0 go build ./...` clean with zero CGo packages in the coordinator's dependency graph after adding a pure-Go JSON Schema validator; cross compiles clean for `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64`; the coordinator image builds at 13.4 MB.

`make test-integration` runs 28 tests against Mosquitto 2.0.22 with the agent **and now the coordinator** as real subprocesses, all passing on a cleared test cache. `make test-integration-fpp` passes against the containerized FPP 9.5.3, including a coordinator subprocess pointed at the live daemon that proves the whole chain from collector through store and mapping to JSON, and it skips cleanly rather than failing when no FPP is reachable.

Verified by hand against the shipped image with the broker unreachable and an FPP endpoint refusing connections: `/healthz` 200, `/readyz` 503, `ShowMesh-API-Version: 1` on every response, an unreachable FPP rendering `state: "collection_failed"` with a reason and `observedAt: null` rather than a 500 or a fabricated value, an unsupported version request answering `application/problem+json` naming the supported versions, an unknown path answering the same way, and SIGTERM exiting 0.

Not verified: anything on real show hardware, anything about the reference switch, and anything about live-show behavior. Nothing in this step raises any research record above its current level.

---

## 2026-08-10 (Step 2 round 2)

**Goal:** finish the control plane skeleton, and prove Step 2's acceptance criteria against a real broker rather than by hand.

**Completed:**

- `internal/agent`: retained hello and online state republished on every connect and reconnect, a Last Will registered at CONNECT, a health heartbeat, and a clean shutdown that publishes its own offline state before disconnecting.
- `internal/coordinator/store`: SQLite via `modernc.org/sqlite`, transactional migrations, a newer-than-known schema refused, and an observation model carrying provenance and freshness as columns.
- `internal/coordinator/inventory`: subscription, message handling, and liveness derivation.
- `test/integration` plus `scripts/test-integration.sh`, a `make test-integration` target, and a CI job, all sharing one script and exercising the shipped `deploy/mosquitto/mosquitto.conf` rather than a stand-in.

**Decisions made:**

- **A retained MQTT delivery is not evidence of the present.** The broker replays every retained message when a subscriber connects, so stamping receipt time as the observation time would make an hours-old heartbeat from a node that has since lost power read as perfectly fresh. A retained delivery records values with no observation time and can never produce a healthy verdict. A node reading `unknown` immediately after a coordinator restart is the correct behavior, resolving within one heartbeat, and the code says so to stop a future contributor "fixing" it.
- **Liveness requires two signals.** If a node loses power and the broker is then killed uncleanly before writing its persistence file, the retained will still reads online. So `online` requires the will saying online *and* a live heartbeat inside the staleness window.
- **Contradictory evidence resolves to `unknown`, and the rule turns on ordering.** The first version keyed on freshness, which was wrong: a clean shutdown publishes an offline will *after* its last heartbeat, which is a sequence of events rather than a conflict, and the freshness rule made the coordinator ignore a node's own announcement of its death in favour of stale history for the whole staleness window. A contradiction exists only when a live heartbeat is observed no older than the offline will.
- **The agent advertises an empty capability set,** because it can do nothing yet and advertising otherwise would be a false claim. The environment override exists for tests, not because the agent has capabilities.
- **`offline` means the control-plane connection is gone, not that the node is dead.** Recorded in BUILD-PLAN alongside the corrected acceptance criterion, because a running show survives coordinator and broker loss, and "offline" on an operator surface reads as "dead".

**Findings from review and integration that mattered:**

- **Clean shutdown never published its offline message.** `Run` passed the signal context to the connection manager, so SIGTERM made autopaho send a normal DISCONNECT, which discards the will, before the explicit publish could run. Every planned stop left the broker claiming the node was up. The unit test asserting publish-before-disconnect ordering passed throughout, because it asserted ordering inside one function against a fake connection while the real wiring did the opposite. Its name claimed more than it verified.
- **A forged health message permanently wedged a node.** A node's boot ID is readable on its retained hello topic, so any client with publish rights could send one payload with that boot ID and the maximum sequence, after which every genuine heartbeat from that node was dropped at debug level until the agent process restarted. A sequence with the high bit set also could not be bound by `database/sql` at all, a type mismatch between the wire model and the column that nothing validated.
- **Retained last-will evidence stored the coordinator's receipt time,** so after a restart an operator would have been shown six-hour-old state described as seconds old. Today's verdict was unaffected because the derivation never reads that field, which is exactly why it would have survived to Step 3's read API.
- **`LWTDeliveryPolicy` shipped as `Retain: false` in round 1.** Correct for a will in the abstract, wrong here, where the topic is presence state read on subscribe: non-retained, a dead node and a never-seen node are indistinguishable. Caught only because a builder refused to follow a specification it judged wrong, and now pinned by a test carrying its own rationale.
- **A doc comment asserted a dependency's dispatch mechanics as fact and had them wrong.** The standing rule against claiming unverified behavior applies to dependencies, not only to hardware.
- **One integration test initially passed for the wrong reason.** Reusing the same database across a coordinator restart meant the replayed retained heartbeat carried an identical boot ID and sequence, so the anti-replay logic correctly ignored it and the path under test never ran. Caught by its author.

**Questions raised with the owner:** none. The two open decisions from round 1 were settled in round 1.

**Deferred:**

- The heartbeat interval and staleness window remain unmeasured hypotheses, and they determine how quickly a failed node is noticed during a show. Belongs in RES-009.
- Retention and pruning for observed-state history, which ADR-009 names as a consequence and this step does not address; the store keeps latest evidence only.
- Any client with publish rights can create unbounded node rows by publishing on arbitrary syntactically valid node IDs. Bounded payload sizes landed; authorization did not, and ARCHITECTURE §10.4 still governs.
- Running the probe against the real FPP player. RES-002 stays at L1 with status `planned`.

**Verification gates:** `make check` with lint at 0 issues; `go test -race ./...` passing; `CGO_ENABLED=0 go build ./...` clean with zero cgo packages in the coordinator's dependency graph; builds clean for `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64`; the integration build tag confirmed to exclude the tagged suite from an untagged `go test ./...`; and all six integration tests passing against Mosquitto 2.0.22 with the agent as a real subprocess, including SIGKILL, SIGTERM, coordinator restart, and broker restart. Not verified: anything on real show hardware, and anything about FPP.

---

## 2026-08-10 (Step 2 round 1)

**Goal:** commit the pending documentation package, then build the two independent seams of the control-plane skeleton that need no broker: the shared models, and the `internal/coordinator` split that Step 0 deferred to here.

**Completed:**

- Reviewed and committed the Operator UI and Audio Engine documentation package.
- `pkg/mqttproto`: ADR-008 v1 topic builders and parser, versioned JSON envelope with an opaque payload, hello/health/last-will payloads, and the per-kind retain and QoS policy exported as data.
- `pkg/capability`: identifier syntax validation, sets, and a canonical encoding.
- `internal/coordinator` split into `config`, `broker`, `httpapi`, and `readiness`, with the run loop moved out of `cmd/showmesh-coordinator/main.go`.

**Decisions made:**

- **The envelope is the sole carrier of node identity and send time.** The first implementation duplicated both into the hello and health payloads on a self-describing-payload argument. Rejected: payloads never travel apart from their envelopes, the coordinator records observations with its own receipt time and provenance per ADR-011 rather than storing bare payloads, and a duplicated send time inside a payload invites exactly the freshness misuse the envelope's own doc comment warns against. It also left the last-will payload following a different rule than its two siblings for no stated reason.
- **`readiness` is its own package so the transport layer does not depend on the HTTP layer.** The first implementation had `broker` importing `httpapi` to return its report type. In Step 3 the SQLite store and the FPP collectors also report readiness, and that shape would have every one of them importing the HTTP package to describe its own health.
- **Unknown capability identifiers are accepted, not rejected.** ADR-002 exists so hardware support expands without core changes, and OPERATOR-UI requires an unrecognized capability to render as a generic panel. Syntax is validated; the known vocabulary is informational only.
- **Subagent build workflow recorded in CLAUDE.md.** Specification and review folding stay with the orchestrating session; implementation is delegated per independent seam; review is delegated with the binding ADRs named.

**Findings from review that mattered:**

- **ADR-011 freshness had degraded from a structural guarantee to a convention.** Before the split, the HTTP handler computed the observation age itself, so a readiness response could not omit it. After, the typed observation timestamp was set by the broker and read by nothing, and the age reaching the body was a hand-built map key. Every current source happens to set it; a Step 3 source that did not would emit a health verdict carrying no freshness at all, which is the bare-boolean defect a Step 0 review already caught once in this project, reintroduced one layer up. The HTTP layer now derives the age from the typed field.
- **A null payload decoded as a valid capability advertisement.** Unmarshalling JSON `null` is a no-op that returns no error, so a retained hello with a null payload was accepted as genuine with an empty boot ID, and boot ID is the only signal distinguishing an agent restart from a continuous session. The envelope had explicit required-field validation precisely because strict decoding was rejected as the mechanism, and that principle had been dropped one level down, at the layer where data arrives from an untrusted node.
- **The canonical capability encoding was not canonical.** Two sets differing only in the ordering of a duplicate identifier produced different bytes while the doc promised byte equality for logically identical sets, so a checksum-based change detector would report a capability change from pure reordering, which ADR-003 makes consequential.
- The keepalive derived from the staleness window through a runtime float-to-integer conversion that would wrap silently rather than fail, the same never-panics numeric shape a Step 1 review found. It is now a constant conversion that does not compile on overflow.
- `Disconnect` never joined the broker probe goroutine, so its wait group read as synchronization while being decoration.
- The review confirmed the split's no-behavior-change claim by running the pre-split and post-split binaries side by side rather than by reading the diff, and could not defeat the node-identifier validation across roughly a dozen injection attempts including unicode lookalikes and line terminators.

**Questions raised with the owner:** how far to automate Step 2's acceptance criteria (answer: a Mosquitto service container in CI, so they are re-proven on every push); whether the RES-002 bench run happens alongside Step 2 (answer: no bench time yet, so RES-002 stays at L1 and the probe is untouched); and how to handle a third-party product name left in git history (answer: rewrite history and force-push while the repository is private and has five commits).

**Deferred:**

- All of Step 2 round 2: the SQLite store, inventory, and the agent's hello, Last Will, and heartbeat, plus the CI broker harness they need.
- Running the probe against the real FPP player. RES-002 stays at L1 with status `planned`.

**History rewrite:** the git history was rewritten in this session to remove a third-party product name that survived in the initial commit after being taken out of the working tree, and the result was force-pushed. Every commit hash changed. A pre-rewrite bundle was taken first and verified complete. GitHub may retain the pre-rewrite objects internally for some period; that was accepted rather than deleting and recreating the repository, which would have discarded the CI history including the run that caught the `SO_REUSEADDR` bug.

**Verification gates:** `make check` passing with lint at 0 issues; `go test -race ./...` passing; `CGO_ENABLED=0 go build ./...` clean; builds clean for `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64`; `FuzzDecodeEnvelope` clean; the coordinator serving `/healthz` 200 and `/readyz` 503 against an unreachable broker, with an identical response body before and after the split, and exiting cleanly on SIGTERM. Not verified: anything involving a real broker, a real agent, or real hardware. Step 2's own acceptance criteria are all unmet, because all three require a broker.

---

## 2026-08-10 (Audio Engine specification, no code)

**Goal:** fold the owner's brainstorm specification for the Audio Engine into the docs package. Unlike the UI package, this one changes an authority boundary, so the ADRs matter more than the specification does.

**Completed:**

- `docs/architecture/AUDIO-ENGINE.md`: authority model, playback sessions, timing and drift policy, clock domains, buses and routing, rendering boundary, output adapters, mixing and priority, media management, failure behavior, platform, capabilities, control surface, telemetry, scope, open questions.
- [ADR-017](../decisions/ADR-017-showmesh-owns-audience-audio.md): ShowMesh is authoritative for audience-facing audio, and nodes play complete local media against their own audio clock rather than following a sample stream.
- [ADR-018](../decisions/ADR-018-program-and-ltc-share-a-clock-domain.md): program audio and LTC share one clock domain.
- [ADR-019](../decisions/ADR-019-audio-device-loss-fails-silent.md): audio device loss fails silent with no automatic fallback to FPP audio.
- [RES-007](../research/RES-007-audio-node-architecture.md) rewritten as the work queue for the decisions, with measurable acceptance criteria replacing impressions.
- ARCHITECTURE §3.1 authority table, §4.5, a new §5.5 on clock domains, the §6 audio capability vocabulary, §10.2 platform, and Phase 1 and Phase 2 roadmap bullets. Build plan, indexes, and CLAUDE.md updated.

**Decisions made:**

- **Rendering stays in GStreamer**, so ADR-007 applies unchanged to audio: mixing, fades, ducking, interleave, and LTC generation are pipeline work, never a Go sample path. This is the constraint most likely to be breached accidentally, because writing an LTC generator in Go is easy and wrong. Whether GStreamer can actually hold LTC sample-aligned to program is now RES-007's first bench item, and a negative result requires a superseding ADR rather than a workaround.
- **Fail silent on audio device loss**, superseding RES-007's previous "FPP-hosted stereo playback remains the conservative fallback". The reference installation's FM transmitter is what settles it: an automatic handover to a path ShowMesh does not control produces unknown audio at unknown gain into a transmitter, which is worse than silence. Recorded in ADR-019 as an explicit, narrow exception to ADR-004, with the obligation that macro definitions state it and that a tested manual recovery procedure exists.
- **The §6 audio capability vocabulary was migrated rather than extended.** `audio.playback`, `audio.multichannel`, `audio.dante`, and `timecode.ltc.generate` are withdrawn in favor of `audio.engine` plus `audio.output.*`. Nothing advertises capabilities yet, so this cost nothing today and would have been expensive after the agent ships.
- **Historical note, superseded 2026-08-14, clarified 2026-08-17, and amended 2026-08-19:** audio was left unsequenced here because its physical evidence was a bench fact and the interface was unpurchased. That does not block Track C implementation. ADR-018 is a purchasing and per-device placement constraint: the interface needs independently addressable outputs for the configured program channel set plus one non-overlapping LTC channel from the same clock. The stereo reference therefore needs at least three outputs (program 1–2, LTC 3); a mono installation needs at least two (program 1, LTC 2). The device-agnostic engine proceeds against runtime-discovered Linux capabilities, virtual devices, and any available supported interface.

**Conflicts found between the brainstorm specification and the accepted package:**

- **Audio deliberately diverges from the MultiSync sync model.** CLAUDE.md's standing rule to follow FPP remote semantics — slew four frames, jump beyond half a second — is correct for pixels and audible in program audio. The specification is right to reject it; the risk was that a future contributor would read the divergence as an inconsistency and "fix" it. Recorded in ADR-017, ARCHITECTURE §5.5, and CLAUDE.md so the divergence is visibly intentional.
- **Free-running versus ARCHITECTURE §5.1.** §5.1 forbids a node free-running indefinitely from receipt time while reporting itself synchronized. An audio node aligning at start and correcting discretely satisfies that only because it stays continuously measured against the show timeline. AUDIO-ENGINE §4.2 states the reconciliation explicitly rather than leaving the two documents in apparent contradiction.
- **The Windows Dante bridge contradicts the specification's own deferrals.** Bridging program audio from a Linux audio node to a Windows Dante node is real-time audio transport between ShowMesh nodes, which the specification excludes from show audio and defers, and it introduces the second independent clock domain ADR-018 exists to prevent. Recorded as a deferred configuration with a stated cost, not a free deployment option.
- **A third-party audio integration on the FPP host may conflict with ADR-017.** One line in the reference installation questionnaire suggests an existing listener application runs on the FPP host and takes over its audio output, which would be the position ADR-017 vacates. That single hedged operator note was not enough to justify publishing a conflict as though it were established, so on the owner's instruction every mention was moved out of the tracked docs to local untracked notes under `docs/private/` while the integration is discussed with the product's developer. Nothing about it belongs in ARCHITECTURE, AUDIO-ENGINE, the ADRs, or the research tracker until there is something source-verified to record. The architectural concepts it had motivated survived on their own merit: synchronized remote outputs remain an adapter class, and adapters still declare unsupported functionality rather than pretending.
- **Failover, again.** Same shape as the UI package: ARCHITECTURE §12 defers automatic failover during a live set and puts reassignable workloads in Phase 3, so audio-node failover is operator-initiated with ShowMesh performing eligibility verification, not automatic.
- **Output adapters are not control providers.** Structurally similar to ADR-016's providers and fundamentally different — adapters are in the media path, providers are management-plane only. Stated explicitly in AUDIO-ENGINE §8.1 to prevent a later refactor unifying them. In the reference installation the FM transmitter and the BSS BLU-DAN are controlled devices while the interface output and Dante transmit path are adapters, and the same signal chain crosses both models on purpose.

**Questions raised with the owner:** rendering engine (answer: GStreamer per ADR-007), device-loss fallback (answer: fail silent, ADR it), capability vocabulary (answer: adopt the new scheme and migrate §6), and sequencing (**historical answer superseded 2026-08-14 and clarified 2026-08-17:** Track C is sequenced; RES-007's device-independent bench begins immediately, while physical evidence blocks only commissioning and Day-0 readiness for the selected interface and route).

**Deferred:** everything in AUDIO-ENGINE §16's deferred list, plus the audio interface selection itself, the LTC frame rate configuration question that depends on RES-001, and whether announcements ever interrupt show audio or only duck it.

**Verification gates:** none run. No code, no build, no bench. The entire audio package is unimplemented design intent at L0.

---

## 2026-08-10 (Operator UI specification, no code)

**Goal:** fold the owner's brainstorm specification for the Operator UI into the docs package before Step 2 starts, so that the API work in Step 3 is designed knowing a UI will consume it.

**Completed:**

- `docs/architecture/OPERATOR-UI.md`: the client contract — isolation, API contract, real-time transport, connection and staleness behavior, information architecture, capability-driven composition, desired-versus-observed rendering, control safety, overrides, responsiveness, authorization posture, HA compatibility, first-release scope, and open questions.
- [ADR-014](../decisions/ADR-014-operator-ui-is-an-api-client.md): the UI is an optional client of a versioned public control API, deployed as its own container.
- [ADR-015](../decisions/ADR-015-typescript-spa-frontend.md): the UI is a TypeScript SPA. This closes the frontend clause ADR-006 deliberately deferred; a pointer was added to ADR-006 rather than editing its decision.
- [ADR-016](../decisions/ADR-016-controlled-devices-and-control-providers.md): controlled devices are a resource class distinct from nodes, driven by self-describing control providers.
- [RES-014](../research/RES-014-control-provider-model.md): the provider metadata contract and the metadata-generated-surface hypothesis, at L0.
- ARCHITECTURE §4.9, §4.10, §9, §10.1, and the Phase 0 and Phase 2 roadmap bullets; an ownership note at the head of OBSERVABILITY §6; BUILD-PLAN Step 3 amendments, a new Step 4, revised "not yet sequenced" entries, and a new standing constraint; index and CLAUDE.md updates.

**Decisions made:**

- **Document ownership was split explicitly.** OBSERVABILITY §6 already specifies the dashboard's required content in detail, and the brainstorm specification restated most of it in different words. OBSERVABILITY now owns what the operator surface must show; OPERATOR-UI owns how the client is built. Keeping both lists would have guaranteed drift, and the drift would have surfaced as a UI that satisfies one document and violates the other.
- **The API contract work moved into Step 3, ahead of any UI.** If the API is designed alongside the UI that consumes it, behavior settles in whichever layer is easier to change and the API stops being independently usable without anyone deciding that. Step 3 now has an acceptance criterion that a non-UI client exercises it.
- **Separate UI container over embedding**, chosen by the owner. Recorded honestly in ADR-014: the isolation argument usually given for this is weak in ShowMesh, because a coordinator restart already does not interrupt a show. The real justification is contract discipline and independent release cadence, and the costs — second image, CORS, TLS termination, permanent version skew — are recorded rather than glossed.

**Conflicts found between the brainstorm specification and the accepted package:**

- **Failover.** The specification asks the dashboard to show failover state and let an operator initiate failover. ARCHITECTURE §12 explicitly defers automatic failover during a live set until evidence supports it. A UI cannot display a capability the system does not have, so first-release scope was narrowed to showing current capability assignment and operator-initiated reassignment. This is the kind of item that silently becomes a commitment if it is copied into a spec unexamined.
- **Audio authority.** "Primary audio authority lost" as a critical alert presumes a clock-ownership model that RES-007 has not researched. Recorded as an open question rather than specified.
- **HA compatibility.** The specification asks the design not to block high availability. ADR-009 makes the coordinator single-writer today, so the obligation was reduced to four concrete requirements with an explicit prohibition on speculative multi-coordinator machinery in the frontend.
- **Terminology.** The specification's "roles and workloads" is the existing capability-assignment model, and its reconciliation vocabulary was aligned to ARCHITECTURE §7.2 (`converged`, `progressing`, `degraded`, `unknown`, `conflicted`) rather than introducing a parallel set.
- **MQTT to the browser.** Not proposed by the specification, but it is the obvious shortcut given ADR-008 and it violates the specification's own rule against the UI touching message queues. Recorded as an explicitly rejected alternative with reasons, so it is not rediscovered as a clever idea later.
- **Controlled devices versus ADR-004.** Found in review, not in the specification. ADR-004 requires every critical macro to define what runs locally without the coordinator, and ADR-016 creates a resource class with no local fallback whose network-reachable providers may live in the coordinator — meaning a `Blackout` or `Enter Pre-Show Mode` step touching a projector could be unavailable exactly when the coordinator is. ADR-016 now requires such steps to be labelled coordinator-required, and pushes genuinely show-critical device control onto a node instead. This does not weaken the guarantee that a *running* show survives coordinator loss; it constrains lifecycle transitions, and RES-009 must cover it.
- **A sixth health state.** The first draft of ADR-016 introduced `unconfirmable` for devices with no status query. OBSERVABILITY §4.2 already defines five states and already assigns insufficient evidence to `unknown`. Replaced with `unknown` plus a provenance reason rather than growing the vocabulary.

**Questions raised with the owner:** frontend stack (answer: TypeScript SPA), UI deployment shape (answer: separate container), and whether the controlled-device model belongs inside the UI specification (answer: split it out into ARCHITECTURE plus its own research record).

**Deferred:**

- Real-time transport choice (WebSocket versus SSE), to be made with the Step 3 API work.
- The initial authentication mechanism, which must be decided before the API gains write endpoints.
- Origin, proxying, and TLS termination between the UI container and the coordinator.
- The preview wall, blocked on RES-010, and controlled-device control, blocked on RES-014 and RES-012 bench work.

**Verification gates:** none run. This session produced no code and touched no build; nothing here has been verified, and the entire UI package is unimplemented design intent.

---

## 2026-08-10 (Step 1, later in the same session)

**Goal:** implement `pkg/multisync`, the FPP MultiSync wire protocol and timeline model, plus the bench probe that can close RES-002's five open items.

**Completed:**

- `pkg/multisync/packet.go`: codec for the `FPPD` header and packet types 0x01 sync, 0x03 blank, 0x04 ping and discover, and 0x06 FPP command. The byte-offset table in `doc.go` was derived from FPP's `ControlProtocol.txt`, `MultiSync.h`, and `MultiSync.cpp`, then independently re-verified field by field during review.
- `pkg/multisync/timeline.go`: the state machine on an injectable clock. Free-runs through sync silence (RES-002 is emphatic that silence is not a teardown trigger), classifies corrections, holds a blank delay after STOP, tolerates START without OPEN and a bare SYNC, and ages into `unsynchronized` while continuing to run.
- `pkg/multisync/listener.go`: multicast, broadcast, and unicast on one socket, per-interface join reporting, and an opt-in discover-ping responder.
- `cmd/showmesh-multisync-probe`: the bench instrument, with JSONL evidence output and a summary organized explicitly by RES-002's five open items.
- `docs/bench/RES-002-capture-procedure.md`: the operator procedure for running the captures.

**Findings from review that mattered:**

- The discover-ping responder replied to the datagram's source port. FPP's send sockets are unbound, so its pings arrive from an ephemeral port and the reply went nowhere. As written the responder could never have worked, and the failure would have looked like a protocol or device-type problem rather than a delivery one.
- Competing-master detection was keyed on `ip:port`. A single FPP master fans out over several unbound sockets and therefore appears under several ports, so the timeline treated one master as many, dropped 40 consecutive syncs, and wedged with a frozen position until the filename changed.
- A non-finite or absurd `SecondsElapsed` float poisoned the position estimate through an out-of-range float to int conversion, producing a large negative position on `linux/amd64` and a large positive one on `darwin/arm64`, with no state change to signal it. Fuzzing could not find this because it never panics.
- `SO_REUSEPORT` on port 32320 load balances unicast datagrams by 4-tuple hash rather than fanning them out, so a co-located listener can intercept fppd's own unicast sync stream. Verified on Linux. See the decision note below.

**Decisions made:**

- Port sharing (`SO_REUSEPORT`) defaults to OFF in the listener configuration. With it off, a bind conflict against a running fppd fails loudly, which is the correct outcome. With it on, ShowMesh could silently take FPP's unicast sync traffic, which would put ShowMesh inside the timing path in violation of ADR-001 and standing constraint 6. Recorded here and in the capture procedure. Whether this rises to an ADR is an open question for the owner.
- Callers supply the timeline's source identity and must key it on IP, never `ip:port`. The contract is documented on `Observe` rather than enforced by stripping ports inside the package, because the package should not silently reinterpret what a caller passes.
- Several thresholds are ShowMesh hypotheses rather than FPP-derived values, and are labelled as such in the code: the silence interval before `unsynchronized`, the no-correction band, the slew ramp fraction, and the accepted bound on `SecondsElapsed`. The FPP-derived values (slew at four frames or fewer, jump beyond 0.5 seconds, roughly five frames of blank delay) are marked separately with their RES-002 provenance. That separation is deliberate and should be preserved.

**Questions raised with the owner:** whether the port 32320 sharing constraint becomes ADR-013 (answer: yes, and it is now Accepted), and whether the `showmeshsystems` organization exists yet so this can be pushed (answer: yes; the repository was pushed private and CI ran, which is what produced the finding below).

**Deferred:**

- Running the probe against the real FPP player. Nothing here has been seen by real FPP traffic, so RES-002 stays at L1 with status `planned`.
- Whether ShowMesh actually appears in the FPP MultiSync UI once discover responses are enabled. Unverified, and part of RES-002 open item 5.
- Splitting `internal/coordinator`, still carried into Step 2.

**What the first CI run caught, and why it matters:** the repository was pushed to `github.com/ShowMeshSystems/showmesh` (private) and CI ran on a real runner for the first time. It failed, on a test that passes on macOS. `SO_REUSEADDR` was being set unconditionally on the assumption that for UDP it cannot by itself let two processes share a port. That is true on BSD and false on Linux. Verified in a Linux container: two sockets setting only `SO_REUSEADDR` both bind the same UDP port, and 20 unicast datagrams went 20 to one socket and 0 to the other, reproducing the exact interception hazard ADR-013 exists to prevent.

The fix gates both options behind `AllowPortSharing` rather than only `SO_REUSEPORT`, so the default path sets nothing. That also removed a dependency the decision should never have had: previously ShowMesh was protected from binding alongside fppd only because fppd sets `SO_REUSEPORT` and not `SO_REUSEADDR`, so the mismatch failed. That is an accident of FPP's implementation, not a property of ours, and a future FPP release adding `SO_REUSEADDR` would have silently removed it. ADR-013 was updated to record both the finding and the reasoning.

The general lesson worth keeping: a socket-semantics claim verified only on macOS is not verified for a project that deploys on Linux. This is the same L1 versus L2 discipline the research records apply, applied to platform behavior.

**Verification gates:** `make check` passing; `go test -race ./...` passing on macOS and, in a Linux container, on Linux; builds clean for `darwin/arm64`, `linux/amd64`, `linux/arm64`, and `windows/amd64`; `make lint` reporting 0 issues; `FuzzDecode` clean across roughly 17 million total executions. The probe was exercised end to end against a synthetic loopback sender, including the two-source-port case that reproduced the competing-master wedge, which now applies both ports under one identity and reaches `stopped` correctly. CI ran on a real GitHub runner for the first time in this session and is green on `main` as of the last commit. Not verified: anything involving real FPP traffic.

---

## 2026-08-10

**Goal:** move from design package to implementation start: settle the deployment mechanism the architecture had left open, choose a module path, and lay out the build sequence so concurrent implementation work has an unambiguous order to follow.

**Completed:**

- Reviewed the design package (CLAUDE.md, ARCHITECTURE.md, OBSERVABILITY.md, the ADR set, and the research tracker) to confirm the packaging decision and build order would not contradict any accepted constraint.
- Recorded Docker as the primary coordinator deployment method in [ADR-012](../decisions/ADR-012-docker-coordinator-deployment.md) and added it to the [decisions index](../decisions/README.md).
- Wrote [BUILD-PLAN.md](BUILD-PLAN.md), sequencing Steps 0-3 and naming what is deliberately not yet sequenced.
- Started this log.
- Built all of Step 0: Go scaffold under `github.com/showmeshsystems/showmesh`, the coordinator binary (`internal/coordinator` plus `cmd/showmesh-coordinator`), an agent placeholder, package stubs under `pkg/`, Makefile, `.golangci.yml`, the multi-stage Dockerfile, the `deploy/` Compose bundle with Mosquitto, and `.github/workflows/ci.yml`.
- Ran a full review pass over the result and fixed everything it found. The review is worth summarizing because several findings were architectural rather than cosmetic:
  - `BrokerManager` originally exposed connection state as a bare boolean, which is precisely the shape ADR-011 rejects for health evidence. It now returns a `BrokerState` carrying `Connected`, `Since`, and `ObservedAt`, a probe goroutine re-stamps freshness every 5 seconds, and `/readyz` returns 503 with the observation age when evidence goes stale rather than reporting healthy on unrefreshed evidence. Partition detection remains bounded by the MQTT keepalive, now set to 15 seconds; that bound is documented in the code as a floor on confidence, not a guarantee.
  - `deploy/docker-compose.yml` used `depends_on` with `condition: service_healthy`, which reintroduced at the deployment layer exactly the broker dependency ADR-008 forbids: a failing Mosquitto healthcheck left the coordinator in state `Created`, never started. Changed to `service_started`.
  - `mosquitto.conf` set no `autosave_interval`, so retained state did not survive an unclean broker stop, while the file's comments claimed it did. ADR-008 depends on retained topics for state recovery, so a power cut would have produced a silently stale inventory. Now set to 30 seconds and verified by killing the broker with SIGKILL and confirming the retained message returned.
  - `deploy/README.md` documented a backup command using the wrong volume name. Compose prefixes volume names with the project name, so the command silently created a new empty volume and wrote an empty tarball with exit code 0. An operator's only disaster recovery artifact would have been empty with no error.
  - The documented rollback procedure did not roll back: with `image:` commented out and `build:` active, changing the version variable rebuilds the working tree and stamps it with an old version string, so `/version` would actively lie. The README now describes what is true today (check out the ref and rebuild) and marks the tag-based workflow as not yet available. ADR-012's matching consequence was corrected to state the same sequencing.
  - `.editorconfig` trimmed trailing whitespace on all files, which would have silently collapsed the trailing-double-space hard breaks used in all 11 ADRs plus ARCHITECTURE.md and OBSERVABILITY.md on the first editor save.
  - Lint found an unchecked error that CI would have caught and local gates would not, because `make check` did not run `lint`. Both fixed; `check` now runs lint.
  - The image shipped an Apache-2.0 binary with no license text, which section 4(a) requires. `LICENSE` is now copied into the image.

**Decisions made:**

- Go module path is `github.com/showmeshsystems/showmesh`. Recorded here; not architecture-critical enough for an ADR, but binding for scaffold work in Step 0.
- Docker is the primary and supported coordinator deployment method, recorded as ADR-012. This decision had been made verbally by the project owner previously and was formalized in this session.
- Build order follows CLAUDE.md's walking-skeleton sequence rather than starting with observability collectors, even though observability is the nearer-term product goal. Rationale: RES-002 (FPP MultiSync compatibility) is the project's only critical-risk research record still at L1, and building `pkg/multisync` first produces the `showmesh-multisync-probe` instrument needed to close RES-002's open bench items. Sequencing observability first would defer the highest-risk unknown instead of retiring it.
- MQTT client library is `github.com/eclipse/paho.golang/autopaho` speaking MQTT v5, chosen over the legacy `eclipse/paho.mqtt.golang` (in maintenance mode) for genuine reconnect handling and reason codes on results. Recorded here rather than as an ADR: it is a reversible implementation choice behind ADR-008's transport decision, not a durable constraint. Revisit if FPP's own MQTT output or a broker in a real deployment turns out to interoperate badly with a v5 client.
- SQLite driver will be `modernc.org/sqlite` (pure Go) rather than `mattn/go-sqlite3`. This follows from ADR-012's CGo-free requirement rather than being an independent choice, and is recorded in ADR-012's consequences.
- Only the coordinator is containerized. Node agents stay native per ARCHITECTURE §10.2 because they need direct GPU, HDMI, audio, EDID, and NDI access. Stated in ADR-012 so that "Docker first" is not later read as a project-wide mandate.

**Questions raised with the owner:**

- Deployment mechanism for the coordinator (Docker vs. native packages vs. Kubernetes vs. build-from-source). Answer: Docker Compose with a bundled Mosquitto broker, with support for pointing at an external broker; native and other packaging remain possible later but are not the supported path now. Recorded in ADR-012.
- Go module path. Answer: `github.com/showmeshsystems/showmesh`.
- Whether to commit and push. Answer: commit locally now, push once the `showmeshsystems` organization has been created.

**Deferred:**

- The host-networking question for coordinator-side multicast observation (flagged as a known constraint in ADR-012) is deferred to when coordinator-side MultiSync-observing collectors are built.
- Native/systemd packaging for the coordinator, considered and rejected as the *primary* path in ADR-012, remains open as a possible future addition.
- Splitting `internal/coordinator` into focused packages is deferred to the start of Step 2. At three files (config, HTTP server, MQTT client) the split would be ceremony; once the SQLite store, inventory, and reconciliation land it becomes necessary. Recorded as a known follow-up in BUILD-PLAN.md's Step 0 so it is not forgotten.
- The MQTT Last Will and session-expiry settings are deliberately unset. ADR-008 makes LWT the liveness mechanism, but it belongs to the agent in Step 2 and should be set deliberately there rather than guessed at now.
- No release or image-publishing workflow. CI builds the multi-arch image and does not push. This is why the rollback documentation had to describe rebuilding from a git ref.

**Verification gates:**

Run at the end of the session, all passing:

- `gofmt -l .` clean, `go vet ./...` clean, `go test -race ./...` passing, `CGO_ENABLED=0 go build ./...` clean, `make lint` reporting 0 issues (golangci-lint v2.6.2, pinned identically in the Makefile fallback and in CI), `make check` passing.
- `docker build` succeeds; the resulting image is roughly 8.8 MB, runs as UID 65532, and carries the license text.
- `docker compose config` validates with no `.env` file present, and the full stack comes up with the coordinator reaching `/readyz` 200 against the bundled broker.
- Coordinator behavior under broker failure verified by hand: unreachable broker at startup gives `/healthz` 200 and `/readyz` 503 with no exit and no crash loop; broker stopped for an extended period gives no exit; broker restarted returns `/readyz` to 200; SIGTERM exits cleanly both connected and never-connected.
- Retained-message survival across an unclean broker kill verified after setting `autosave_interval`.
- Not verified: CI has never run on a GitHub runner, because there is no remote yet. The workflow is unproven. The `linux/arm64` image leg is proven by cross compilation locally, not by running an arm64 container.
