# Identifier register

[Build plan](BUILD-PLAN.md) · [Build log](BUILD-LOG.md) · [ADR register](../decisions/README.md)

**This file is the authoritative register for every scarce identifier in
ShowMesh except ADR numbers, which live in
[`docs/decisions/README.md`](../decisions/README.md).**

CLAUDE.md's multi-track rule says the orchestrator alone mints scarce
identifiers, "from the authoritative registers." Until 2026-08-17 only one
such register existed. That is why two branches minted ADR-033 and ADR-034
independently on 2026-08-14, leaving 034 permanently unused, and why
`showmeshctl` exit codes 11 and 12 were issued twice and had to be
renumbered to 14 and 15 on the merge.

## How to use this file

**Builders never edit this file.** A builder that needs an identifier
requests one from the orchestrator, names what it is for, and waits.

**The orchestrator assigns from here before the work begins**, not at merge.
Assigning at merge is assigning after both branches have already written
the value into code, tests, help text, and documentation.

**A reserved identifier is taken.** An identifier reserved for planned work
is as unavailable as one already shipped. The `Status` column says which.

**Reserving costs nothing and collisions cost a rename across a whole
branch.** When in doubt, reserve.

---

## `showmeshctl` exit codes

Defined in `cmd/showmeshctl/problem.go` and documented in `--help`
(`usage.go`). Scripts branch on these, so a reused number is a wrong branch
taken silently.

| Code | Name | Status |
|---|---|---|
| 0 | `exitOK` | shipped |
| 1 | `exitUsage` | shipped |
| 2 | `exitUnreachable` | shipped |
| 3 | `exitUnauthorized` (401) | shipped |
| 4 | `exitVersionIncompatible` | shipped |
| 5 | `exitNotFound` | shipped |
| 6 | `exitAPIError` | shipped |
| 7 | `exitForbidden` (403) | shipped |
| 8 | `exitRateLimited` (429) | shipped |
| 9 | `exitCommandUnconfirmed` | shipped |
| 10 | `exitConflict` (409) | shipped |
| 11 | `exitActionUnconfirmable` | shipped |
| 12 | `exitActionFailed` | shipped |
| 13 | `exitActionRefused` | shipped |
| 14 | `exitFollowStillWatching` | shipped (was 11 on the Step 9 branch) |
| 15 | `exitMacroRunAborted` | shipped (was 12 on the Step 9 branch) |
| 16 to 19 | unallocated | free |
| 20 | `exitAssetsNotReady` | shipped |
| 21 | `exitAssetsUnknown` | shipped |
| 22 | `exitRenderUnavailable` | shipped (Track B seam B4) |
| 23 | `exitRenderPipelineDown` | shipped (Track B seam B2) |
| 24 | `exitAudioDeviceUnavailable` | reserved (Track C seam C1) |
| 25 | `exitAudioSessionFailed` | reserved (Track C seam C3) |
| 26 | `exitNightNotReady` | reserved (Track F seam F2) |
| 27 | `exitNightStateRejected` | reserved (Track F seam F2) |
| 28 | `exitNightAmbiguous` | reserved (Track F seam F2) |
| 29 | `exitActionBindingBroken` | reserved (Track E seam E7) |
| 30+ | unallocated | free |

**16 to 19 are deliberately free.** The asset codes were placed at 20 to
leave room below them; do not close that gap without a reason.

**`exitActionBindingBroken` is a distinct code because a broken binding is
not an action that failed.** Codes 11 to 13 say a dispatched action did not
confirm, could not be confirmed, or was refused; 29 says the action was
never dispatchable, because what it names no longer exists in the
integration (ADR-029's own consequence: an action bound to a deleted clip).
A pre-show script wants to branch on that difference. Track E seam E7's
invoke verb reuses 9 and 11 to 13 unchanged — the ADR-020 outcome vocabulary
does not fork per surface.

**Lane 17a SM-129 mints no new exit code for the hard-stop arm/fire gate**
(orchestrator ruling): `showmeshctl emergency-stop hard-stop fire` reuses
`exitActionRefused` (13) for a refused arm (never armed, the wrong token,
or the token expired, all one class since the remedy is identical: "arm
again, then fire promptly"), and `exitConflict` (10) for the compare-and-
swap-race case, an arm token already consumed by an earlier fire. A new
code would add vocabulary without adding discrimination a script could
actually branch on.

## Configuration kinds

`config_objects.kind` and `config_revisions.kind`, used verbatim as the
second path segment of `/api/v1/config/<kind>`. Defined in
`internal/coordinator/config/`.

| Kind | Object id | Status | Owner |
|---|---|---|---|
| `fpp.endpoints` | `default` singleton | shipped | Step 7 seam A |
| `resolume.recovery` | singleton | shipped | Track D seam D-3a |
| `show` | operator-chosen | shipped | Track E |
| `show.active` | singleton | shipped | Track E |
| `show.mode` | `default` singleton | shipped | ADR-033 |
| `show.surface` | operator-chosen | shipped | Track E |
| `show.action` | operator-chosen | shipped | Step 9 |
| `show.macro` | operator-chosen | shipped | Step 9 |
| `show.cue` | operator-chosen | shipped | Track H seam H1 |
| `show.playlist` | operator-chosen | shipped | Track H seam H1 |
| `resolume.instances` | `default` singleton | shipped | Track G seam G-2 |
| `fpp.mqtt` | `default` singleton | shipped | Track G seam G-3 |
| `assets.settings` | `default` singleton | shipped | Track G seam G-4 |
| `render.settings` | `default` singleton | shipped | Track B seam B2 |
| `audio.settings` | `default` singleton | shipped | Track C seam C1b |
| `audio.node` | operator-chosen (the node id) | shipped | Track C seam C1b |
| `night.session` | operator-chosen | reserved | Track F seam F1 |
| `night.session.active` | `default` singleton | reserved | Track F seam F1 |
| `fppconnect.settings` | `default` singleton | shipped | Track E phase 2 seam FC1a |
| `node.clock` | operator-chosen (the node id) | reserved | Track I seam I1 |
| `show.emergencystop` | `default` singleton | shipped | Lane 17a SM-129 |
| `show.sitepower` | `default` singleton | reserved | ADR-065: global shutdown sequences and the power-on action list |
| `show.sequencetest` | the show id | shipped | ADR-067: FPP sequence filename to Cue mappings that run outside a night session |
| `show.weatherdelay` | `default` singleton | shipped | ADR-053 weather delay: the alert assets and repeat count, the target nodes, the operator-defined power groups and their optional heartbeat, the trigger sources and their answer windows. Every field optional |
| `media.playlist` | operator-chosen | shipped | SM-524 / SM-457 |
| `release.settings` | `default` singleton | shipped | the newest-release check: enabled and interval |
| `preview.gateway` | `default` singleton | shipped | ADR-060: the preview gateway address and its token (credential) |
| `preview.camera` | operator-chosen | shipped | ADR-060: one RTSP camera; its URL is a credential |
| `events.mqtt` | `default` singleton | shipped | ADR-068: publish coordinator events to one integration broker; `enabled`, `broker`, `topicPrefix`, all optional |
| `preview.ndi` | operator-chosen | shipped | ADR-060: one NDI source added by hand, by NDI name and optional address |
| `dashboard.layout` | `default` singleton | shipped | ADR-060: the dashboard preview order and hidden tiles |

**Track B deliberately mints no per-surface kind.** `show.surface` already
exists (Track E) and Track B consumes it unchanged. `render.settings` holds
only what is renderer-wide and operator-settable, the sync-loss output
behaviour being the first entry. **Track B must not add a field to
`show.surface` tonight**: Track G seam G-8 is building that object's
Operator UI in a parallel worktree, and an additive payload field plus a new
UI over the same object is the collision this register exists to prevent.
A per-surface override of the renderer default is future work, sequenced
after G-8 folds.

**`node.clock` is a new kind rather than fields on `audio.node`, and that is
deliberate.** The media clock is a node-level facility: RES-019 §11 states the
reusable asset is the media clock and timeline, not the local playback engine,
and the renderer and a later AES67 send read the same clock. `audio.node`
requires a program route and channel map, so folding the PTP provider into it
would make declaring a clock impossible on a node with no audio placement, and
would put a non-audio setting behind an audio object. ADR-052 removed
`audio.node.clockDomain` and `clockDomainProvenance`: the node's local clock is
derived from its program route, which is still a different statement from
which PTP domain that clock follows.

**`audio.node.outputLatency` (RES-019 §8, Track I seam I5) is an additive field
on the existing `audio.node` object, not a new kind.** A signed per-output
offset in microseconds with provenance (`valueUs`, `method`, `measuredAt`,
`reference`, `confidence`, `configuration`), subtracted from that node's
scheduled start instant. Absent on every pre-I5 stored revision, which decodes
to `method: unmeasured` and applies zero unchanged. No node in this repository
ships a non-`unmeasured` value from this seam; the loopback/acoustic
measurement procedure is documented in RES-019 §8.2, and the real measurement
that motivated the seam is recorded there as hardware evidence, never as a
shipped default.

**`fppconnect.settings` holds the two byte caps and the enable flag for the
node's xLights ingestion listener** (`enabled`, `maxFileBytes` default 2 GiB,
`maxAssetDirBytes` default 20 GiB), store-backed per
[ADR-039](../decisions/ADR-039-operator-configuration-is-store-backed.md)
decision 1 and ruled by
[ADR-044](../decisions/ADR-044-agent-inbound-http-listener.md) decision 5. It
takes **no schema version**: the ingested file registers through the existing
asset tables. **Track E phase 2 adds exactly one environment variable,
`SHOWMESH_FPPCONNECT_LISTEN_ADDR`**, which is a start-time setting under
ADR-039 decision 9's allow-list because a bind address must be known before
the process starts. This file does not otherwise track environment variables;
the allow-list test is where that boundary is enforced. Every other operator
value this feature needs is in the kind above.

**Track C's two kinds split engine-wide defaults from per-node physical
binding.** `audio.settings` holds what is engine-wide and operator-settable
(drift ignore threshold, LTC frame rate, default fade curve and duration,
default background gain ceiling; the two gain fields are decibels on the
operator surface and are converted to the engine's linear multiplier at
the coordinator's own boundary). `audio.node` holds what is true of one
node's installed interface: which discovered output route carries program,
which carries LTC, and the declared clock domain. Both are store-backed
because ADR-039's test is temporal — the coordinator reads them from its own
store, so they may not be environment variables, and "which output is LTC"
is exactly the class of value that shipped as an environment variable in the
Resolume case and left the subsystem unconnectable from every operator
surface. **Track C mints no audio-playlist configuration kind**: Track H owns
the show-level `show.playlist` authoring object, while Track C's `PlaylistRef`
remains an execution primitive beneath the `showmesh-audio` runner.

**Track F mints two kinds and no Playlist kind.** `night.session` is
operator-chosen because a deployment holds more than one (the Christmas and
the Halloween definition differ in content and in FPP playlist references
while sharing a shape), and `night.session.active` is the singleton pointer
saying which one a session activation pins, on the `show`/`show.active`
precedent. `night.session` references and pins a same-show `show.playlist`
revision for background audio; Track H is the only authoring path for that
ordered list. **`night.session`
carries no calendar field of any kind** (ADR-038 decision 1), and F1's
validation rejecting one is part of the kind rather than a later check.
`night.session.active` may be released back to `free` if the active-show
reference turns out to be sufficient to resolve the session; it is reserved
now because releasing an unused reservation is free and colliding is not.

**Track H mints exactly two kinds.** `show.cue` is the stable show intent for
one synchronized playback item. `show.playlist` is the ordered program whose
entries reference same-show Cues and declare a runner. The Audio Engine's
`PlaylistRef` is not registered because it is not an authored configuration
kind. An FPP playlist name, index, filename, or imported hash belongs inside
the runner binding of `show.playlist`; none becomes a new global kind or a
Cue id.

**Track E seam E7 mints no configuration kind, no schema version, no change
stream event kind and no observation signal, and that is the finding rather
than an omission.** ADR-029's logical action and its binding are already
`show.action` and `show.macro.steps[].action`, shipped in Step 9 and
extended by Track D seam C. E7 is the part of ADR-029 that was never built
on top of them: invoking one action outside a macro, checking a binding
still resolves before a show rather than at showtime, and enforcing the
ADR-027 show namespace those objects have only ever range-checked. A
binding check is derived from configuration the coordinator already holds,
so it is a computed read on the asset-manifest precedent, not an observation
with provenance and freshness. If a builder finds itself wanting a new kind
here, the design has drifted and the orchestrator decides, not the builder.

**ADR-033 mints exactly one kind, `show.mode`, and nothing else.** It is the
installation-wide operating mode, `program` or `show`, held as a singleton
because ADR-033 decision 1 says there is exactly one value for the
installation: not per-node, not per-device, and not per-subsystem. Its two
members are a closed enum, and a third member requires an amendment to
ADR-033 rather than a payload that happens to parse.

**`show.mode` is a different thing from `show.active`**, which names which
Show is currently programmed. `show.active` says what is loaded;
`show.mode` says whether the installation is being programmed or is running.
The register lists them adjacently for that reason: an implementer reaching
for one when they meant the other is the collision worth catching here.

**ADR-033's build mints no other identifier.** No exit code: `showmeshctl
show mode` reads and writes an ordinary configuration kind and reuses the
existing outcome vocabulary. No agent operation name: the mode reaches nodes
as one retained, installation-wide message on the `showmesh/events` family,
never as a per-node command, so nothing is added to `newOperationRegistry`.
No new authorization scope: the write reuses `config:write`, and the
current-value read reuses `observation:read` rather than inventing the
`config:read` ADR-024 decision 4 deliberately does not define. No new
observation signal or resource kind: nothing publishes the mode as
observed state in this build. No new audit action: the write is
`config.write` targeting `show.mode`, like every other configuration write.

Note the Resolume composition is **not** a configuration kind. It is stored
behind `/api/v1/config/resolume/composition` with its own upload path
(ADR-032), and the path shape differs deliberately.

**`show.emergencystop` (Lane 17a SM-129) holds only the three emergency-stop
levels' own optional, per-level follow-up action lists**: an ordered list
of existing `show.action` ids per level, invoked best-effort after that
level's own immediate stop. It is the shared-pool-with-per-level-selection
design: `show.action` is already the namespace-scoped, validated authoring
surface, so this kind adds no new way to author an action's own target, only
which already-authored actions each level's own list names. Field names
(`stop`, `stopPowerDown`, `hardStop`) match the wire level names in
`/api/v1/emergency-stop/*` and this build's own audit action strings below
exactly. Referenced `show.action` ids are validated to exist at write time,
of ANY show: this kind is installation-wide, never scoped to whichever show
happens to be active, unlike `night.session`'s own action references.

### show.action target integrations

`show.action.target.integration`, defined in
`internal/coordinator/config/showaction.go`. ADR-029: a macro or night-
session cue invokes the named action, and the action's own adapter owns
the protocol underneath it — a new member here is a new integration an
operator can bind an action to, not a new way to reach one that already
exists.

| Integration | Status | Owner |
|---|---|---|
| `fpp` | shipped | Step 9 |
| `resolume` | shipped | Track D seam C |
| `mqtt` | shipped | Step 9 |
| `audio` | shipped | Track F seam F5 |

`audio`'s own `target.audioAction` names one of the already-registered
`audio.session.*`/`audio.gain.*`/`audio.output.*` operation names in this
file's own "Agent operation names" table; it mints no new operation name.

## Authorization scopes

Defined in `internal/coordinator/identity/types.go`. Roles are named
bundles of these (ADR-024).

| Scope | Status | Guards |
|---|---|---|
| `node:read` | shipped | node reads |
| `fpp:read` | shipped | FPP reads |
| `observation:read` | shipped | observation reads |
| `event:read` | shipped | event reads |
| `show:macro:run` | shipped | macro run submission |
| `device:power` | shipped | controlled-device power |
| `fpp:command` | shipped | the eight FPP primitives |
| `fpp:observe` | shipped | SM-63/Track H: authenticated FPP playlist-entry observation ingestion |
| `node:observe` | shipped | Track H seam H3: authenticated node cue-catalog acknowledgement |
| `cuecatalog:deploy` | shipped | Track H seam H3: pushing a resolved cue catalog to a node |
| `config:write` | shipped | every configuration write |
| `audit:read` | shipped | audit log reads |
| `resolume:action` | shipped | the seven Resolume actions |
| `asset:write` | shipped | asset upload |
| `render:command` | shipped | Track B seam B2: surface apply/clear, pipeline restart |
| `principal:write` | shipped | the nine principal/token administration writes (Track G seam G-5) |
| `principal:read` | shipped | principal/token/audit administration reads (Track G seam G-5) |
| `audio:command` | reserved | Track C seams C3/C4: session, gain, fade, mute |
| `night:command` | reserved | Track F seam F2: the ADR-038 lifecycle command vocabulary |
| `night:override` | shipped | Track F seam F6: interlock override where a rule declares `authorized-operator` (force-power-off instead reuses `show:action:invoke`, see RESTING-MODE.md §10.4) |
| `show:action:invoke` | reserved | Track E seam E7: dispatching one named logical action outside a macro run |
| `fpp:fallback` | shipped | Track J seam J1: an FPP host fetches its current fallback program and posts its acknowledgement |
| `show:emergencystop:invoke` | shipped | Lane 17a SM-129: the four emergency-stop trigger routes (stop, stop-power-down, hard-stop arm/fire) |
| `show:weatherdelay:invoke` | shipped | ADR-053 weather delay: start a weather delay, start a cancel night, change a delay into a cancel night |
| `show:weatherdelay:resume` | shipped | ADR-053 weather delay: resume from a weather delay or clear a cancel night. Separate from `invoke` because starting is safe to grant widely and resuming is not |
| `show:weatherdelay:decide` | shipped | ADR-053 weather delay: answer a pending trigger question, report a trigger. Held by the `operator` role and by admin |
| `cue:activate` | shipped | Lane 2 SM-364: an operator hand-firing one Cue directly from Live Control's Announcements control, outside the automatic FPP-observation-driven activation loop |
| `node:enroll` | reserved | ADR-055: minting, listing and cancelling node enrollment codes. Admin role only |
| `dashboard:write` | shipped | ADR-060: arranging the dashboard preview grid (`dashboard.layout`). Held by the `operator` role and by admin, because the operator arranges the grid; every other preview setting stays behind `config:write` |
| `companion:report` | shipped | ADR-059: a ShowMesh Companion uploading a file from its own machine (`POST /api/v1/companion-reports`). Held by the `companion` role and by admin |

| Role | Status | Holds |
|---|---|---|
| `weather` | shipped | ADR-024 decision 4: `show:weatherdelay:invoke` and nothing else, for an automation that starts a weather delay or cancels the night |

**`night:override` is separate from `night:command` deliberately.** RESTING-MODE
§10.1 accepts an override only when the rule itself declares
`authorized-operator` *and* the caller holds the required permission; folding
that into `night:command` would mean every principal that can start a night
can also bypass a blocking interlock, which is the opposite of what a
blocking interlock is for. Night-session **reads** stay open per ADR-024
constraint 23; a credential problem never costs the operator visibility of
the lifecycle state.

`principal:write` sat in the admin bundle unchecked from Step 6 until Track
G seam G-5 landed its first callers (merged 2026-08-17).

**`show:action:invoke` is separate from `show:macro:run` deliberately, and
from the per-integration scopes as well.** A macro run is a submission of a
reviewed, revision-pinned sequence; invoking one action is an operator
pressing a button on the wall right now, and the two want to be grantable
independently. It is also not `resolume:action` or `fpp:command`: the whole
point of ADR-029 is that the caller names an action and never learns which
protocol it reaches, so a scope named after a protocol would leak the
binding back into the authorization model. Reads of an action, its
bindings, and their validation stay open per ADR-024 constraint 23.

**It is umbrella authority, not conjunctive** (owner, 2026-08-19, Linear
SM-104). A principal holding `show:action:invoke` may invoke any stored
action, including ones that reach FPP or Resolume, without also holding
`fpp:command` or `resolume:action`. This paragraph previously claimed the
opposite, that the dispatch path underneath still checked the
per-integration scope, and **that was simply false**: authorization lives
entirely in the HTTP write guard, and neither `dispatchFPPCommand` nor the
Resolume dispatcher checks a scope. The register described a security
property the code did not have, which is worse than describing none.

The ruling follows the shape rather than the plumbing. A caller selects a
stored logical action and supplies no protocol parameters, so what it is
authorized to do is bounded by what an operator already authored and an
administrator already accepted. That is the same argument `show:macro:run`
rests on, and it is ADR-029's own: the caller names an action and never
learns which protocol it reaches, so requiring a protocol-named scope would
reintroduce the binding the ADR exists to hide. The grant to watch is
therefore `config:write`, which decides what an action may be bound to, not
this one.

**`show:emergencystop:invoke` (Lane 17a SM-129) is `show:action:invoke`'s own
umbrella-authority precedent, applied to the same problem one layer up.** A
principal holding it may stop playout, force the active night session's own
existing shutdown sequence, and invoke every follow-up action configured for
whichever level it triggers, without separately holding `fpp:command`,
`night:command`, or `show:action:invoke`. It is granted to `RoleOperator`
(the console operator during a live show is exactly who must be able to
reach this without first being handed the individual scopes those actions
would otherwise need), the same reasoning that already puts
`show:action:invoke` in `operatorActionScopes`. It is the ONLY scope check on
all four emergency-stop routes; the dispatch primitives underneath authorize
nothing of their own for an in-process caller.

## Node capability identifiers

`capability.ID` in `pkg/capability/id.go`: what a node advertises it can
actually do, read by the coordinator and rendered by the Operator UI. The
syntax is two or more lowercase dot-separated segments, each starting with a
letter (`idPattern`), so no underscores and no digits in a leading position.

**This section did not exist until 2026-08-30**, which is why the vocabulary
in `knownIDs` was never reserved anywhere. ADR-002 makes an unknown identifier
valid, so nothing fails loudly when two branches mint two spellings for one
ability; that is the same silent condition the audit action strings section
above was added for.

| Capability | Status | Owner |
|---|---|---|
| `matrix.render` | shipped | ARCHITECTURE section 6 |
| `video.playback` | shipped | ARCHITECTURE section 6 |
| `media.cache` | shipped | ARCHITECTURE section 6 |
| `display.hdmi` | shipped | ARCHITECTURE section 6 |
| `transport.ndi.send` | shipped | ARCHITECTURE section 6 |
| `transport.ndi.receive` | shipped | ARCHITECTURE section 6 |
| `audio.engine` | shipped | ARCHITECTURE section 6 |
| `audio.output.local` | shipped | ARCHITECTURE section 6 |
| `audio.output.fm` | shipped | ARCHITECTURE section 6 |
| `audio.output.ltc` | shipped | ARCHITECTURE section 6 |
| `audio.output.dante` | shipped | ARCHITECTURE section 6 |
| `timecode.ltc.observe` | shipped | ARCHITECTURE section 6 |
| `process.supervise` | shipped | ARCHITECTURE section 6 |
| `clock.ptp` | shipped | Version 1 attributes: `interfaces` (each `name`, plus `phcDevice` when that interface has a PTP hardware clock) and `externalProvider` (a PTP service outside ShowMesh runs on the node). Read by Node routing and node.clock validation. |
| `audio.playback.background` | shipped | Lane 17a SM-201 |
| `audio.playback.announcement` | shipped | Lane 17a SM-201 |
| `audio.playback.playlist` | shipped | Lane 17a SM-201 |
| `audio.playback.loop` | shipped | Lane 17a SM-201 |
| `audio.playback.gain` | shipped | Lane 17a SM-201 |
| `audio.playback.fade` | shipped | Lane 17a SM-201 |
| `audio.playback.seek` | shipped | Lane 17a SM-201 |
| `audio.playback.position` | shipped | Lane 17a SM-201 |
| `audio.playback.ceiling` | shipped | Lane 17a SM-201 |
| `audio.mix.concurrent` | shipped | Lane 17a SM-201 |
| `audio.mix.duck` | shipped | Lane 17a SM-201 |
| `audio.mix.interrupt` | shipped | Lane 17a SM-201 |
| `audio.transition.sequential` | shipped | Lane 17a SM-201 |
| `audio.transition.gapless` | reserved | Lane 17a SM-201 |
| `audio.transition.crossfade` | reserved | Lane 17a SM-201 |
| `cue.testtriggers` | shipped | ADR-067: the agent honors a cue catalog's `testTriggers`. Version 1, no attributes. The coordinator leaves test mappings out of the catalog for a node that does not advertise it |
| `audio.ltc.test` | shipped | The agent can start and stop test timecode, and its applied audio settings name a timecode channel. Version 1, no attributes. The coordinator sends `audio.ltc_test.start` and `audio.ltc_test.stop` to no node that does not advertise it |

**`audio.playback`, `audio.multichannel`, `audio.dante` and
`timecode.ltc.generate` are withdrawn**, recorded in `withdrawnIDs` and
still syntactically valid so a node advertising one fails informatively
rather than being dropped. They are not free to re-mint.

**The fourteen Lane 17a rows are RESTING-MODE section 13's own vocabulary,
one identifier per ability it names.** That section requires a configured
audio output to declare the background, announcement, playlist, mix, duck,
interrupt, loop, gain, fade, seek, position and requested item-transition
abilities a night session needs. Twelve of the fourteen ship: a node
advertises them alongside `audio.engine` whenever its bound session engine
reports itself available (`internal/agent/audiocapabilities.go`), and
`internal/coordinator/api/nightaudioreadiness.go` reports
`resting:background-audio-output-capabilities:<node>` as `not_verifiable`,
`unknown`, `failed`, or `healthy` against that real advertisement,
narrowed to what a configured `resting.backgroundAudio` session
concretely needs on its own output node
(`audio.playback.background`/`playlist`/`gain` always, `loop` only when
a repeat mode is configured). `not_verifiable` (excluded from the
aggregate outcome, same as before this PR) is for a node that has never
published a Hello at all, or never appeared in inventory: an agent built
before this signal existed makes no claim either way, and reading that
as a negative claim would be the identical dishonesty this whole change
exists to remove, aimed the other way. `unknown` covers every other case
this coordinator cannot currently confirm: a node whose Hello exists but
is not currently online, AND a node that is online with an empty
capability set but this coordinator's own independent
`node.audio.engine.state` observation (`internal/coordinator/collector/
nodeaudio`) either confirms the session engine usable right now (still
probing: the Hello capability cycle can take up to 120s to catch up
after a binding change) or offers no current evidence either way yet
(this node's own audioreport can land 60-90s after connect on real
hardware, and evidence that cannot exist yet is not evidence of
absence). `failed` names whichever abilities a currently-confirmed
node's own live advertisement genuinely omits, or, for the empty-set
case above, only fires when `node.audio.engine.state` POSITIVELY,
CURRENTLY confirms the engine unavailable. `healthy` once a live node
declares every one. `audio.transition.gapless` and
`audio.transition.crossfade` remain reserved and unshipped: no engine
this repository binds ever eliminates the inter-item gap
`Session.advanceLocked` measures, so no node can honestly confirm
either, and `resting:background-audio-item-transition` (the separate,
pre-existing check for the requested item-transition ability) reports
`not_verifiable` for an output that has never published a Hello at all,
`unknown` for one whose Hello exists but is not currently confirmed
online, and `failed` for a currently-confirmed live output whose
advertisement genuinely omits the requested ability, never a blanket
refusal (this check does not consult `node.audio.engine.state`: neither
`audio.transition.gapless` nor `audio.transition.crossfade` ever ships
regardless of engine availability, so there is no "still probing" story
for it to distinguish). `audio.mix.concurrent` is
the section's bare "mix": whether the output can carry more than one
session at once, which is a different statement from `audio.mix.duck`.

**`audio.mix.concurrent` ships identically to the other eleven shipped
rows above, but rests on a different kind of evidence, and that
difference is not visible from the table alone.** The other eleven are
Manager-level behavior (`internal/agent/audio`'s session/mix/engine code)
implemented once against the `Engine` interface, true for any bound
engine. `audio.mix.concurrent` is a claim about one specific Engine
implementation, `internal/agent/audio/gstengine` (concurrent sessions
mixed onto one physical sink by a single audiomixer, per that package's
own doc comment), asserted whenever ANY engine reports itself available,
because `agent.go`'s own real wiring only ever binds `newGstEngine` to
that one implementation. Nothing in code enforces that: no type or
runtime check ties "available" to gstengine specifically, and a test
double reporting itself available gets this identifier too, proven
directly by a test in this codebase
(`TestInstallAudioCapabilityRepublishRepublishesOnRebuild`,
`internal/agent/audioengine_test.go`). This is a build-time assumption a
second real `Engine` implementation would require re-examining before
`audio.mix.concurrent` keeps shipping unconditionally.

**They are split across three namespaces deliberately.** `audio.playback.*`
is what one session can be asked to do, `audio.mix.*` is what happens when
two sessions meet on one output, and `audio.transition.*` is the closed
`pkg/audio.ItemTransition` vocabulary `ValidateItemTransitionSupport` already
gates on. A single flat `audio.*` list would have made the item-transition
members indistinguishable from the per-session abilities, and the transition
check is the one with a caller that refuses today.

**A builder ships the rows its declaration actually supports and leaves the
rest reserved**, on the rule the observation signals section states: releasing
a name only to re-mint it later is how a spelling drifts.

## Collector source ids

The `source` field on an observation and the id in `GET /api/v1/snapshot`'s
`collectors` list. A duplicate id makes an out-of-band poll nudge retarget
the wrong device, because every collector shares one
`internal/coordinator/collector.Runner` keyed by id.

| Id | Status | Package |
|---|---|---|
| `fpp-rest` | shipped | `collector/fpp` |
| `fpp-mqtt` | shipped | `collector/fppmqtt` |
| `resolume-rest` | shipped | `collector/resolume` |
| `resolume-survey` | shipped | `collector/resolume` (composition-derived) |
| `node-render` | shipped | Track B seam B2 (`collector/noderender`) |
| `node-audio` | shipped | Track C seam C1a (`collector/nodeaudio`) |
| `node-clock` | reserved | Track I seam I1 (`collector/nodeclock`) |
| `node-fallback` | shipped | Track J seam J3 (`collector/nodefallback`) |
| `fallback-reconcile` | shipped | Track J seam J3 (`fallbackreconcile`). A direct source written by the fallback reconciler on each pass, not a `collector.Runner` entry |
| `fallback-player-state` | shipped | Track J seam J5 (`fallbackhold`). A direct source written when an FPP plugin reports its fallback state and every 5 seconds after, not a `collector.Runner` entry |
| `fpp-brightness` | shipped | `collector/fppbrightness`, the plugin's own brightness route. Its `collector.Runner` key is `fpp-brightness:<instanceId>`, never the bare instance id the FPP REST collector already holds on the same Runner |
| `coordinator-release` | shipped | the coordinator's own newest-release check |

**Instance ids share this namespace.** A Resolume instance id must not
collide with any FPP endpoint id, for the same `Runner` reason. Validation
enforces it (`config.ValidateResolumeIDAgainstFPPEndpoints`); this table is
not the enforcement, it is where a builder looks before choosing.

## Agent operation names

The keys of `newOperationRegistry` in `internal/agent/command.go`. **That map
is the ARCHITECTURE §10.4 allowlist and there is no second path**, so a name
here is a name the node will execute. The value also travels as
`CmdPayload.Action` and is recorded in the audit trail, which makes a rename
after shipping a breaking change to stored history.

| Operation | Status | Owner |
|---|---|---|
| `agent.echo` | shipped | Track B seam B1 |
| `asset.fetch` | shipped | Track E |
| `asset.remove` | shipped | SM-306: delete one held asset from a node's disk, by verified content hash, so an operator can remove an asset no Cue references (`GET`/`POST /api/v1/nodes/{nodeId}/assets/unused`\|`/remove`, `api/openapi.yaml`). Result signal `node.asset.removed` is not its own register row: it falls under the already-shipped `node`/`node.*` observation namespace below, matching `node.asset.held`/`node.asset.fetch_failed`, neither of which has an individual row either |
| `asset.inventory.request` | shipped | SM-521: no params; ask a node to republish its asset inventory immediately rather than waiting for its own next scheduled interval. The coordinator dispatches this once, fire and forget, to every declared node from `internal/coordinator/broker/broker.go`'s own reconnect handling, so a node that rode out a broker outage cleanly gets to prove its inventory is current sooner than the ordinary tick would. Result signal `node.asset.inventory_requested` is not its own register row, matching `asset.remove`'s identical reasoning for `node.asset.removed` immediately above |
| `render.surface.apply` | shipped | Track B seam B2 |
| `render.surface.clear` | shipped | Track B seam B2 |
| `render.surface.blackout` | shipped | This PR (ADR-053 decision 6, amended 2026-09-21): forces black on a surface without touching its assignment, pipeline, or NDI source |
| `render.pipeline.restart` | shipped | Track B seam B2 |
| `render.transport.probe` | shipped | Track B seam B4 |
| `audio.session.apply` | reserved | Track C seam C3 |
| `audio.session.prepare` | reserved | Track C seam C3 |
| `audio.session.start` | reserved | Track C seam C3 |
| `audio.session.pause` | reserved | Track C seam C3 |
| `audio.session.resume` | reserved | Track C seam C3 |
| `audio.session.seek` | reserved | Track C seam C3 |
| `audio.session.advance` | reserved | Track C seam C3 |
| `audio.session.stop` | reserved | Track C seam C3 |
| `audio.session.clear` | reserved | Track C seam C3 |
| `audio.gain.set` | reserved | Track C seam C4 |
| `audio.gain.fade` | reserved | Track C seam C4 |
| `audio.output.mute` | reserved | Track C seam C4 |
| `audio.output.unmute` | reserved | Track C seam C4 |
| `audio.device.probe` | shipped | Track C seam C1a |
| `audio.media.probe` | shipped | Track C seam C2 on the agent; the coordinator sends it from Run readiness to check that a node can play each background audio track and read its length |
| `audio.node.configure` | shipped | Track C seam C5 |
| `audio.settings.configure` | shipped | Track C seam C5 |
| `audio.node.silence` | shipped | SM-494: the installation-wide emergency stop's node-scoped, unconditional per-node audio silence, no sessionId, no revision |
| `audio.ltc_test.start` | shipped | Node timecode test: node-scoped, params `startTimecode` and `frameRate`. Sends test timecode until a stop, a show session's start or the node's own time limit. Refused while a show session holds the timecode |
| `audio.ltc_test.stop` | shipped | Node timecode test: node-scoped, no params. Ends the test and never touches a show session's timecode |
| `weatherdelay.start` | shipped | ADR-053 weather delay: node-scoped. Mutes every other session at the mixer, starts the alert with its repeat count, then stops the other sessions, and sets the node's own delay state |
| `weatherdelay.resume` | shipped | ADR-053 weather delay: node-scoped. Ends the alert and clears the node's own delay state. Never accepted on the node's inbound HTTP listener |
| `node.clock.configure` | reserved | Track I seam I1: the coordinator pushing the node's `node.clock` object over the existing MQTT command path, on write and on hello, exactly as `audio.node.configure` does. Payload schema string `showmesh.node.clock.config/v1` (ADR-044); the retained `observed/clock` payload is `showmesh.node.clock/v1` |
| `cuecatalog.deploy` | shipped | Track H seam H3: the coordinator pushing a resolved Cue catalog onto a node over the existing MQTT command path (build ruling: the agent has no configured coordinator base URL to fetch one from) |
| `fppconnect.configure` | shipped | Track E phase 2 seam FC1a: the coordinator pushing the node's `channelRanges` string, active show, show name list and `fppconnect.settings` over the existing MQTT command path. Payload schema string `showmesh.node.fppconnect.config/v1` (ADR-044) |
| `cue.activate` | shipped | Track H seam H4: a runner-neutral Cue activation envelope carried over the existing MQTT command path, authorized against the node's held Cue catalog and applied to rendering, audio, and LTC |
| `night.state.set` | shipped | ADR-067 sequence testing: node-scoped, params `{"open": bool}`. The coordinator sends whether a night session is open on change, on node hello, and once a minute. The node persists it and honors catalog `testTriggers` only while it is false; a node that never received it treats the night as open. Result signal `node.night.open` falls under the `node.*` observation namespace. Resends of one state reuse one idempotency key for 10 minutes (`keyBucket` in `internal/coordinator/nightstatepush`), and a node answers a known key from its cache without applying it, so a node left wrong by pushes that landed out of order is corrected by the first resend in the next 10 minute window |
| `fallback.program.deploy` | released | Track J seam J1 landed WITHOUT it, which is the condition its own reservation named. The plugin fetches over the HTTP paths under `/api/v1/fallback-programs`; the coordinator never pushes. Free to reuse |

**AUDIO-ENGINE §14's `select_media`, `select_playlist`, `set_loop`,
`announce` and `duck` mint no operation of their own.** §14 permits combining
operations where confirmation and idempotency stay unambiguous, and all five
are properties of the session being applied: an announcement is
`audio.session.apply` with source role `announcement` and a declared
`mix`/`duck`/`interrupt` policy, followed by `audio.session.start`. A
separate `audio.session.duck` would be a second way to reach the same state
with no way to say which one won.

## Audit action strings

The `Action` field of an `identity.AuditEntry`, written into the audit
table and read back by `GET /api/v1/audit`, the `showmeshctl audit` verb,
and the Operator UI's audit view.

**This section exists because the register had no place for these until
2026-08-18**, when a review of Track E's asset rollback asked where its new
`asset.rollback` string had been reserved. The answer was nowhere. The
"Agent operation names" section above already states the reason this
matters, and it applies here word for word: the value **is recorded in the
audit trail, which makes a rename after shipping a breaking change to
stored history.** An operator asking what happened on the night of the 17th
is reading strings minted months earlier.

**There is no central constant.** Every call site passes a literal, so
nothing collides at compile time and nothing would catch two branches
minting one name with different meanings. That is the same condition that
produced the exit code 11 and 12 collision, minus the crash.

Written from the code on 2026-08-18 by enumerating `identity.AuditEntry`
construction sites, following this file's own correction rule that a
register entry comes from the code and never from a plan.

| Action | Status | Owner |
|---|---|---|
| `bootstrap.claim` | shipped | Step 6 |
| `session.create` | shipped | Step 6 |
| `session.revoke` | shipped | Step 6 |
| `credential.resolve` | shipped | Step 6 |
| `credential_in_url` | shipped | Step 6 |
| `principal.create` | shipped | Step 6 |
| `principal.enable` | shipped | Track G seam G-5 |
| `principal.disable` | shipped | Track G seam G-5 |
| `principal.set_role` | shipped | Track G seam G-5 |
| `principal.reset_password` | shipped | Track G seam G-5 |
| `principal.delete` | reserved | an account was deleted together with its sessions and tokens; the dispatch row is written before the delete and the outcome row after it |
| `config.write` | shipped | Step 7 |
| `config.migrate` | shipped | Step 7 |
| `node.declare` | shipped | Step 7 |
| `node.declaration.delete` | shipped | Step 7 |
| `discovery.run.start` | shipped | Step 7 |
| `fpp.start_playlist` and the seven other `fpp.<primitive>` names | shipped | Step 8 |
| `macro.run.submit` | shipped | Step 9 |
| `mqtt.publish` | shipped | Step 9 |
| `resolume.<action>` (seven, via `resolumeActionAuditAction`) | shipped | Track D seam D-3 |
| `resolume.recovery_restore` | shipped | Track D seam D-3a |
| `render.surface.apply` / `render.surface.clear` / `render.pipeline.restart` / `render.transport.probe` | shipped | Track B |
| `asset.upload` | shipped | Track E |
| `asset.fetch` | shipped | Track E |
| `asset.rollback` | shipped | Track E, ADR-028 decision 10 |
| `asset.delete` | shipped | `DELETE /api/v1/assets/{id}`: an operator removing one registered asset row from the coordinator. Distinct from `asset.remove`, which deletes held content from a node's disk |
| `asset.remove` | shipped | SM-306: `POST /api/v1/nodes/{nodeId}/assets/remove`'s own audit entries (Kind distinguishes dispatch from outcome), the same action string the Agent operation names table above reserves for the MQTT command itself |
| `fpp.observe_playlist_entry` | shipped | SM-150, RES-018 section 6.3: written on a REFUSED ingestion only |
| `fpp.instance_uuid.acknowledge` | shipped | per-endpoint observed FPP instance uuid conflict acknowledgment |
| `cuecatalog.acknowledge` | shipped | Track H seam H3: a node's cue-catalog acknowledgement |
| `fallback.program.publish` | shipped | Track J seam J1: the coordinator building and signing a new fallback-program revision |
| `fallback.program.refuse` | shipped | Track J seam J1: the compiler refusing to publish, for an ambiguous entry key, a cross-show reference, a missing node catalog acknowledgement, an unresolvable target, an unsupported output, or an unsigned result |
| `fallback.program.acknowledge` | shipped | Track J seam J1: an FPP host acknowledging the installed package |
| `fallback.program.withdraw` | shipped | the coordinator withdrawing one FPP host's fallback program when its playlist no longer has a cue or the show is deactivated; the host's installed copy expires on its own TTL |
| `fallback.executor_key.register` | shipped | Track J seam J3: a paired FPP plugin registering or replacing the public key it signs fallback activations with |
| `fallback.player_state.report` | shipped | Track J seam J5: a paired FPP plugin reporting that its fallback state changed. Written on a change of state only, never for the 10 second repeat |
| `fallback.player_state.clear` | shipped | Track J seam J5: an operator clearing what the coordinator stored about one FPP player's fallback state |
| `fallback.player_state.auto_clear` | shipped | Track J seam J5: the coordinator clearing that stored state itself, under the system principal `system-fallback-hold`, when the plugin has gone silent and the coordinator's own reading shows the playlist it was running is over |
| `cue.activate` | shipped | Track H seam H4: the coordinator's own dispatch of, or independent `pkg/cueauth` refusal of, one node's cue.activate command — the same action string the Agent operation names table above already reserves, reused here for its audit entries (Kind distinguishes dispatch from refusal) |
| `show.emergencystop.stop` | shipped | Lane 17a SM-129: level 1 (stop) dispatch |
| `show.emergencystop.stop_power_down` | shipped | Lane 17a SM-129: level 2 (stop-power-down) dispatch |
| `show.emergencystop.hard_stop` | shipped | Lane 17a SM-129: level 3 (hard-stop) dispatch, only after fire consumes its own arm token |
| `show.sitepower.on` | reserved | ADR-065: System power on ran the power-on actions |
| `show.sitepower.off` | reserved | ADR-065: System power off ran every shutdown sequence |
| `show.weatherdelay.start` | shipped | ADR-053 weather delay: a weather delay started, by an operator or by a trigger |
| `show.weatherdelay.cancel_night` | shipped | ADR-053 weather delay: a cancel night started, or a delay changed into one |
| `show.weatherdelay.resume` | shipped | ADR-053 weather delay: a delay resumed or a cancel night cleared |
| `show.night.resume_show` | reserved | ADR-054: the resume-show night command cleared a level 1 stop hold and started the show playlist from its first entry |
| `show.weatherdelay.enforce` | shipped | ADR-053 weather delay: the coordinator re-sent a stop or re-closed an output gate during an active delay |
| `show.weatherdelay.presign` | shipped | ADR-053 weather delay: a pre-signed start was minted for an outside system to hold |
| `show.weatherdelay.adopt` | shipped | ADR-053 weather delay: the coordinator entered a delay it had no record of because a node reported one |
| `show.weatherdelay.trigger` | shipped | ADR-053 weather delay: an automatic trigger was received from a source |
| `show.weatherdelay.decision` | shipped | ADR-053 weather delay: a trigger's question was answered by an operator or defaulted at its deadline |
| `audio.ltc_test.start` | shipped | Node timecode test: the coordinator sent test timecode to a node, and what the node answered |
| `audio.ltc_test.stop` | shipped | Node timecode test: an operator or the coordinator itself stopped it, and what the node answered |
| `audio.alignment_run.start` | shipped | long-run program-to-LTC drift recording: starting a run |
| `audio.alignment_run.stop` | shipped | long-run program-to-LTC drift recording: stopping a run |
| `fpp.pair` | shipped | FPP plugin pairing: the dispatch entry when an operator opens a pairing, and the outcome entry when the plugin claims its token |
| `fpp.set_brightness_ceiling` | shipped | an operator set the display brightness ceiling every FPP follows (ADR-062); target `display` |
| `fpp.set_brightness_excluded_ranges` | shipped | an operator changed the channel ranges the brightness ceiling leaves alone on one FPP player |
| `node.enrollment.create` | reserved | ADR-055: an enrollment code was minted for a node ID |
| `node.enrollment.cancel` | reserved | ADR-055: an unused enrollment code was cancelled |
| `node.enrollment.redeem` | reserved | ADR-055: a node redeemed an enrollment code and received its credentials, attributed to the principal who minted the code |
| `companion.report.upload` | shipped | ADR-059: a companion uploaded a report, or re-sent one already stored |
| `companion.status.register` | shipped | ADR-070: an account sent its first status for a companion |

**Two naming conventions are in use and neither is being changed
retroactively.** Most names are `<noun>.<verb>` with an underscore inside
the verb (`principal.reset_password`, `fpp.stop_playlist_gracefully`).
`credential_in_url` has no noun segment at all. Renaming any of them
rewrites the meaning of history that is already stored, so the rule going
forward is `<noun>.<verb>`, and the existing outliers stay.

**The three `show.emergencystop.*` names above apply this rule, not the
orchestrator's own first guess.** Lane 17a SM-129 was handed
`show.emergencystop.stop-power-down`/`hard-stop` (hyphenated) as a semantic
placeholder and asked to check this section's own convention before
committing to a spelling; this section's own words above are unambiguous
(underscore inside a multi-word verb, matching `stop_playlist_gracefully`
and `reset_password`), so the shipped spellings use `stop_power_down` and
`hard_stop` instead. The noun segments (`show.emergencystop`, three dots
deep) mirror `fallback.program.*`'s own noun.subnoun.verb shape rather than
inventing a fourth pattern.

**Four of these names are shared with other namespaces, deliberately and
harmlessly.** `asset.fetch`, the four `render.*` names, and `cue.activate`
are also agent operation names (the same MQTT action string the "Agent
operation names" table above reserves), and the `fpp.*` and `resolume.*`
audit actions echo their primitive and action names. They are different
tables reached by different code, and an audit action that matched its
operation is easier to read than one that did not. Do not "fix" the
duplication.

## Observation resource kinds and signal namespaces

`observation.ResourceKind` in `pkg/observation/observation.go:64`, and the
dotted `SignalID` namespace that hangs off each one.

| Resource kind | Signal namespace | Status | Owner |
|---|---|---|---|
| `node` | `node.*` | shipped | Step 2 |
| `fpp` | `fpp.*` | shipped | Step 3 |
| `coordinator` | `coordinator.*` | shipped | Step 3 |
| `resolume` | `resolume.*` | shipped | Track D |
| `surface` | `surface.*` | shipped | Track B seam B2 |
| `node` | `node.audio.*` | shipped | Track C seam C1a (engine, device, buses) |
| `audio_session` | `audio_session.*` | registered, unpopulated | Track C seam C1a; first signals in C2/C3 |
| `node` | `node.clock.*` | reserved | Track I seam I1 (PTP media clock) |
| `night_session` | `night_session.*` | reserved | Track F seam F2 |
| `fallback_program` | `fallback_program.*` | shipped | Track J seam J1. Track J seam J3 writes the first signal in it: `fallback_program.executor_key_present`. Track J seam J5 adds four, from what the FPP plugin reports: `fallback_program.player_state`, `fallback_program.coordinator_holding`, `fallback_program.plugin_reporting`, `fallback_program.acknowledgement_wait_seconds` |
| `node` | `node.fallback.*` | shipped | Track J seam J3 (what a node holds and answered on its fallback routes): `coordinator_key_loaded`, `program_count`, `enrolled_program_count`, `unenrolled_fpp_instance_uuids`, `execution_record_problem`, `accepted_count`, `refused_count`, `last_outcome`, `last_reason`, `last_at`, `last_refusal_outcome`, `last_refusal_reason`, `last_refusal_at`, `last_refusal_fpp_instance_uuid` |
| `coordinator` | `coordinator.release.*` | shipped | the coordinator's own newest-release check: `coordinator.release.newest_tag`, `coordinator.release.checked_at`, `coordinator.release.available` |

**`surface` is a new resource kind and that is deliberate.** A render node
may host `N` surfaces (ADR-026 decision 3), so a signal keyed on the node id
cannot address one of them. Minting the kind now costs a constant and a
validation case; minting it after `N=1` has spread through the signal names
is the latent defect ADR-026 decision 3 warns about. The resource id is the
`show.surface` configuration object id.

**Track C splits its signals across two kinds, on the `node.multisync.*`
precedent above.** One audio engine, one installed interface, and two logical
buses (AUDIO-ENGINE §6) exist per node, so engine, device, program-bus,
LTC-bus and program-to-LTC-alignment signals are node-level: attributing them
to a session would report the same fact once per session and imply that many
independent faults. A **session** is a distinct observed thing with its own
lifecycle, exactly as a surface is, so it gets its own kind and its resource
id is the session id. The namespace carries no dynamic segment: the two buses
are `node.audio.program.*` and `node.audio.ltc.*` by name, never
`node.audio.output.<id>.*`.

**Track F's `night_session` kind is reserved with its namespace and without
its individual signal rows.** The rows are written from the code when seam F2
lands, following this file's own correction below: four of ten `surface.*`
rows were wrong because they were written from a plan. The resource id is the
night-session identity, not the `night.session` configuration object id,
because one definition is activated many times and a signal keyed on the
definition could not distinguish tonight's session from last night's.

**Track J's `fallback_program` kind is reserved with its namespace and
without its individual signal rows**, for the reason the paragraph above
gives: the rows get written from the code when seam J1 lands, never from
this plan. The resource id is the FPP host identity, not the program's own
package id, because a host holds one current program at a time and an
operator asking whether that host can survive a coordinator outage is asking
about the host. ADR-048 names the reported facts (package id, revision,
verification result, installed time, age) and makes a missing, stale,
mismatched, or unacknowledged package a readiness failure before showtime.

Adding a resource kind is not only a constant: `internal/coordinator/api/
handlers.go:301` switches over the allowed kinds and silently rejects any
kind not listed there.

**One `fpp.*` signal reserved 2026-08-18 for Track F.** The shipped FPP
collector exports `fpp.position.elapsed.seconds`, whole seconds, which is too
coarse to arm a cue deadline: Track F seam F0 measured FPP's own
`milliseconds_elapsed` advancing in exact 50 ms quanta (the FSEQ's step time),
and the night controller's cue tolerance is finer than a second.

| Signal | Status | Owner |
|---|---|---|
| `fpp.position.elapsed.ms` | reserved | Track F (night-session cue timing) |

**Five `fpp.brightness.*` signals**, written from the code that emits them
(`internal/coordinator/collector/fppbrightness`). The resource is the FPP
endpoint id, not the plugin, because a host serves one brightness state.

| Signal | Status | Owner |
|---|---|---|
| `fpp.brightness.ceiling` | shipped | plugin brightness readout |
| `fpp.brightness.transition_gain` | shipped | plugin brightness readout |
| `fpp.brightness.effective_output` | shipped | plugin brightness readout |
| `fpp.brightness.fade_active` | shipped | plugin brightness readout |
| `fpp.brightness.excluded_ranges` | shipped | the channel ranges the plugin leaves untouched under any ceiling, as reported by the plugin |
| `fpp.plugin.version` | shipped | the plugin's own release number, from the same brightness readout |

Track F seam F3 built against the existing whole-second signal rather than
minting this one, and **reported the need instead of inventing the name**,
which is what this register is for.

**Individual `surface.*` signals**, all inside the namespace reserved above,
listed because the last row was minted after the others had shipped:

| Signal | Status | Owner |
|---|---|---|
| `surface.pipeline.state` | shipped | Track B seam B2 |
| `surface.pipeline.changed_at` | shipped | Track B render confirmation (the node's last real pipeline-state transition time, RFC3339Nano UTC; render apply confirmation fences on it) |
| `surface.pipeline.reason` | shipped | Track B seam B2 |
| `surface.pipeline.restart_count` | shipped | Track B seam B2 |
| `surface.pipeline.consecutive_failures` | shipped | Track B seam B2 |
| `surface.frames.written` | shipped | Track B seam B2 |
| `surface.frames.late` | shipped | Track B seam B2 |
| `surface.frames.dropped` | shipped | Track B seam B2 |
| `surface.frames.rate` | shipped | Track B seam B5 (ADR-040's measurement obligation) |
| `surface.transport.available` | shipped | Track B seam B4 |
| `surface.transport.reason` | shipped | Track B seam B4 |
| `surface.timeline.state` | shipped | Track B review fix, finding 7 |
| `surface.timeline.position_ms` | shipped | Track B review fix, finding 7 |
| `surface.output.mode` | shipped | Track B review fix, finding 7 |
| `surface.output.idle_mode` | shipped | Track B review fix, finding 7 |
| `surface.output.failure` | shipped | Owner ruling: a broken assignment must not look like a healthy idle |
| `surface.content.fseq_filename` | shipped | Track H (node's own evidence for the FSEQ it is actually rendering) |
| `surface.content.fseq_content_hash` | shipped | Track H |
| `surface.content.cue_id` | shipped | Track H |
| `surface.content.catalog_revision` | shipped | Track H |
| `surface.content.show` | reserved | Lane 16, SM-289 (the show that authorized the held render) |
| `surface.content.generation` | reserved | Lane 16, SM-289 |
| `node.multisync.listening` | shipped | Track B review fix, finding 7 (node-level, not surface) |
| `node.multisync.reason` | shipped | Track B review fix, finding 7 (node-level, not surface) |
| `node.fppconnect.channel_range.state` | reserved | Lane 16, SM-294 (node-level; one push per node) |
| `node.fppconnect.channel_range.reason` | reserved | Lane 16, SM-294 |

**Track I's `node.clock.ptp.*` signals, reserved 2026-08-28 before seam I1
starts.** All are on the `node` resource kind, resource id the node id, from
RES-019 §5.2 (provider status) and §10 (observability). A seam that emits a
spelling not in this table renames the code before it ships, the way Track C's
divergence was reconciled below.

| Signal | Status | Owner |
|---|---|---|
| `node.clock.ptp.state` | reserved | Track I seam I1 (`unsynchronized`, `acquiring`, `locked`, `holdover`, `failed`) |
| `node.clock.ptp.reason` | reserved | Track I seam I1 (why the state is what it is; required whenever state is not `locked`) |
| `node.clock.ptp.provider` | reserved | Track I seam I1 (`managed`, `external`, `fpp`, `none`) |
| `node.clock.ptp.role` | reserved | Track I seam I1 (`grandmaster`, `follower`, `passive`, `listening`) |
| `node.clock.ptp.owner` | reserved | Track I seam I1 (which component runs `ptp4l` on the interface) |
| `node.clock.ptp.interface` | reserved | Track I seam I1 |
| `node.clock.ptp.domain` | reserved | Track I seam I1 |
| `node.clock.ptp.grandmaster_identity` | reserved | Track I seam I1 |
| `node.clock.ptp.timescale` | reserved | Track I seam I1 (`ptp`, `arb`, `unknown`) |
| `node.clock.ptp.offset_ns` | reserved | Track I seam I1 (`master_offset`) |
| `node.clock.ptp.frequency_ppm` | shipped | how far the node's PTP-steered clock is being adjusted, in parts per million, read from the kernel with no mode set: the interface's hardware clock on a hardware-timestamping node, the system clock on a software-timestamping one. Not the audio interface's rate, which no build measures yet |
| `node.clock.ptp.clock_class` | reserved | Track I seam I1 |
| `node.clock.ptp.timestamping` | reserved | Track I seam I1 (`hardware`, `software`) |
| `node.clock.ptp.locked_seconds` | reserved | Track I seam I1 (seconds since the current lock began) |
| `node.clock.ptp.last_step_at` | reserved | Track I seam I1 |
| `node.clock.ptp.last_step_ns` | reserved | Track I seam I1 (signed magnitude of the last step) |
| `node.clock.ptp.mismatch` | reserved | Track I seam I1 (RES-019 §9: locked, but not to the declared domain or grandmaster) |

**A new `observed/` subpath is only half the work**, as this file's MQTT
section already says: `showmesh/nodes/<id>/observed/clock` needs a `case` in
the coordinator's ingest switch (`internal/coordinator/inventory/inventory.go`),
or the retained payload is dropped at Debug level and the collector reports
nothing forever.

**Track C's `audio_session.*` signals, as shipped by seams C6/C7 on
2026-08-18.** They were reserved before C3 and C4 were written; the table
below is rewritten from
`internal/coordinator/collector/nodeaudio/signals.go` after the seam
landed, and **eight of the reserved spellings changed on the way**. The
builder emitted its own names, the orchestrator ruled a canonical set
mixing both (taking the reservation where it was as good or better, and
the builder's where it carried a fact the reservation could not), and the
code was renamed to match before anything shipped. Reserving still paid
for itself: the divergence was caught by comparing code against register
rather than by two tracks colliding.

All are on the `audio_session` resource kind, resource id the session id:

| Signal | Status | Owner |
|---|---|---|
| `audio_session.state` | shipped | C6/C7 |
| `audio_session.state.reason` | shipped | C6/C7 (replaces the reserved `.reason`) |
| `audio_session.source_role` | shipped | C6/C7 |
| `audio_session.playlist.revision` | shipped | C6/C7 |
| `audio_session.playlist.item_id` | shipped | C6/C7 |
| `audio_session.playlist.item_index` | shipped | C6/C7 |
| `audio_session.position_ms` | shipped | C6/C7 |
| `audio_session.reference_position_ms` | withdrawn | no longer emitted; stored rows are purged when the coordinator starts. Not free to re-mint: a build that measures it re-ships this name |
| `audio_session.drift_ms` | withdrawn | no longer emitted; stored rows are purged when the coordinator starts. Not free to re-mint: a build that measures it re-ships this name |
| `audio_session.desired_revision` | shipped | C6/C7 |
| `audio_session.gain.effective` | shipped | C6/C7 |
| `audio_session.gain.ceiling` | shipped | C6/C7 |
| `audio_session.fade.state` | shipped | C6/C7 |
| `audio_session.mix.ducked_by` | shipped | C6/C7 |
| `audio_session.readiness.state` | shipped | C6/C7 |
| `audio_session.readiness.reason` | shipped | C6/C7 |
| `audio_session.fault.kind` | shipped | C6/C7 |
| `audio_session.fault.reason` | shipped | C6/C7 |
| `audio_session.item_gap_ms` | shipped | the measured gap between consecutive playlist items (Track C) |
| `audio_session.item_gap.reason` | shipped | why no gap could be measured (Track C) |
| `audio_session.stale` | shipped | true when a session's other signals are last-known evidence, not fresh this tick (a wedged engine call review fix) |
| `audio_session.unreferenced` | shipped | a stopped session with nothing loaded that no cue-activation path owns; the coordinator lists it apart from sessions in use |

**`audio_session.item_gap_ms` is a measurement, never a restatement of the
requested transition.** It is reported only from the node's own evidence of
one item ending and the next producing output, and is absent with a stated
reason otherwise, never zero.

**Reserved and never shipped**, deliberately: `audio_session.media.asset_id`,
`audio_session.media.content_hash`, `audio_session.playlist.repeat`,
`audio_session.mix.state`, `audio_session.last_outcome` and
`audio_session.last_outcome_reason`. The media identity and repeat mode
travel in the session's desired state rather than as observations;
`mix.state` was dropped because `mix.ducked_by` empty already means "not
ducked" and `interrupt` is refused, so a second signal could only
disagree with the first. They stay reserved rather than released, since
releasing a name only to re-mint it later is how a spelling drifts.

**Four more node-level `node.audio.ltc.*` signals, reserved 2026-08-19,
shipped 2026-08-20** by seam C5. The reservation originally recorded a
rationale the owner then overruled: LTC was to be generated by an external
libltc process streamed into the pipeline, and it is instead generated by
libltc linked into the agent, inside the same pipeline that carries program
audio. The rationale is corrected here rather than left standing, because a
builder looking this up would otherwise find a description of a design that
does not exist.

| Signal | Status | Owner |
|---|---|---|
| `node.audio.ltc.frame_rate` | shipped | Track C seam C5 |
| `node.audio.ltc.timecode` | shipped | Track C seam C5 |
| `node.audio.ltc.generator.state` | shipped | Track C seam C5 |
| `node.audio.ltc.generator.reason` | shipped | Track C seam C5 |
| `node.audio.ltc.test.running` | shipped | Node timecode test: true while a test, and not a show session, holds the node's timecode run. Not collected from an agent that does not report it |

**The generator gets its own liveness signal deliberately.** A generator
process inside the media path can die while the pipeline keeps running, and
silent timecode loss looks exactly like a show sitting between cues. The
orchestrator raised that cost when recommending against live generation;
the owner ruled for it anyway on stronger grounds (a pre-rendered file
cannot carry a per-sequence start offset), so the failure mode is
engineered rather than argued: generator liveness is observed in its own
right and never inferred from the pipeline still being up.

**One new node-level signal shipped with them**, on the `node` kind:

| Signal | Status | Owner |
|---|---|---|
| `node.audio.clock.alignment` | shipped | C6/C7; measured since 2026-09-11 (PR #451): the node's signed program-to-LTC offset in ms, observedAt = the node's own sample time |
| `node.audio.clock.alignment.state` | shipped | drift-threshold warning (2026-09-11): `within_threshold` or `beyond_threshold` against `audio.settings.driftIgnoreThresholdMs`, `not_applicable` when no playing session holds the LTC run or no threshold is set, `not_collected` when a sample was missed |
| `node.audio.clock.local` | shipped | ADR-052 decisions 2 and 3: the node's local clock, the interface its program route leaves through, or the operator's override. Replaces `node.audio.clock.domain` |
| `node.audio.clock.local.source` | shipped | ADR-052 decisions 2 and 3 (`derived`, `override`). Replaces `node.audio.clock.provenance` |
| `node.audio.sync.state` | shipped | ADR-052 decision 6 (`locked`, `acquiring`, `free_running`) |
| `node.audio.sync.follows` | shipped | ADR-052 decision 6: what the local clock follows, the PTP grandmaster identity and domain; blank when free-running |
| `node.audio.sync.offset_ns` | shipped | ADR-052 decision 6: offset from the global clock; omitted when not measured |
| `node.audio.sync.rate_ppm` | withdrawn | no longer emitted; stored rows are purged when the coordinator starts. Not free to re-mint: a build that measures it re-ships this name |

**Until 2026-09-11 it was always `not_collected`, with a reason, by design.** Nothing in
software could measure program-to-LTC alignment, so it was never derived
from both outputs being usable and never from configuration declaring a
shared clock. A test failed if the signal was made to look measured. The
whole value of the signal is that a green alignment light means measured
rather than configured, and only the hardware work can make it say
anything else.

**Seven node-level `node.audio.engine.*` signals, owner-confirmed
2026-08-26.** Five of them were added on the real-node audio acceptance
bench review fold and carry gstengine's bus-level glitch evidence (ALSA
xrun/underrun-class and clock-drift WARNING messages, bucketed by GError
domain, and QOS-class dropped-buffer counts) into an observation for the
first time; before this they were counted in the agent process and
discarded before reaching the coordinator. The spellings were the
builder's own naming and were flagged for confirmation, per this section's
no-additions-without-the-owner rule for the sibling LTC block above. The
owner confirmed all five as they stand and ruled that further
`node.audio.engine.*` signals may be added later without another ruling.
`state` and `reason` shipped with the same collector and are recorded here
alongside them.

| Signal | Status | Owner |
|---|---|---|
| `node.audio.engine.state` | shipped | C6/C7 |
| `node.audio.engine.reason` | shipped | C6/C7 |
| `node.audio.engine.started_at` | shipped | owner-confirmed 2026-08-26 |
| `node.audio.engine.warnings.stream` | shipped | owner-confirmed 2026-08-26 |
| `node.audio.engine.warnings.resource` | shipped | owner-confirmed 2026-08-26 |
| `node.audio.engine.warnings.other` | shipped | owner-confirmed 2026-08-26 |
| `node.audio.engine.qos_drops` | shipped | owner-confirmed 2026-08-26 |
| `node.audio.engine.restore.state` | shipped | SM-384 (`idle`/`scheduled`/`exhausted`; a node with a delivered `audio.node` binding and no persisted session has nothing in the per-session `audio_session.restore.*` fields, so this is its only remaining wire evidence that the automatic retry driver gave up) |
| `node.audio.engine.restore.attempts` | shipped | SM-384 (node-level counterpart to `audio_session.restore.attempts`) |
| `node.audio.engine.restore.next_attempt_ms` | shipped | node-level counterpart to `audio_session.restore.next_attempt_ms`; not_applicable, not zero, once the state is not `scheduled` |
| `node.audio.engine.restore.last_reason` | shipped | SM-384 (node-level counterpart to `audio_session.restore.last_reason`) |
| `node.audio.engine.sink_backend` | shipped | RES-019 section 7.2 candidate A, ADR-046 (`alsasink` or `pipewiresink`; the sibling `node.audio.engine.*` rows above already carry this section's no-additions-without-the-owner rule's standing exception) |
| `node.audio.engine.sink_target` | shipped | RES-019 section 7.2 candidate A, ADR-046 (the PipeWire node name pipewiresink was configured to target; blank when `sink_backend` is not `pipewiresink` or no target was named at all) |
| `node.audio.engine.clock_source` | shipped | RES-019 section 7.2 candidate A, ADR-046 (`phc`, `realtime` -- a node with no PHC hardware, clocked from CLOCK_REALTIME instead -- or `default`) |
| `node.audio.engine.clock_reason` | shipped | RES-019 section 7.2 candidate A, ADR-046 (required whenever `clock_source` is `default` because a clock was configured but could not be used; blank when nothing was configured at all) |

**The three `node.audio.engine.sink_backend`/`clock_source`/
`clock_reason` rows are Track I's rate-lock step, 2026-09-11.** Candidate
A runs the output pipeline's own clock off the node's PTP hardware clock
(PHC) instead of the system clock, and lets the binding choose PipeWire
as the output backend instead of alsasink directly, so an operator
comparing two nodes needs to see which backend and which clock each one
actually built with, not only whether the engine is available. Both are
live evidence from the bound [gstengine.Engine] itself
(`SinkBackend`/`ClockSource`), never derived from the audio.node binding
alone: a binding can request `pipewiresink` and a PHC clock can be
configured, and either can still fail to build, in which case these
report what actually happened, not what was asked for.

**`node.audio.engine.sink_target` closes a gap the real-node acceptance
run found the same night, 2026-09-11.** `pipewiresink` with no explicit
target plays to whatever PipeWire's own default sink happens to be:
on the acceptance node that was the motherboard's onboard output, not the
MOTU M4, until an operator changed the default by hand. `audio.node` now
carries an optional `pipewireTargetNode`, and the agent builds
pipewiresink's `target-object` property from it instead of reusing
`programRoute` (an ALSA device identity such as `hw:CARD=M4,DEV=0`,
never a PipeWire node name: the earlier code's mistake, which
pipewiresink silently ignored rather than refusing). `sink_target`
reports the resulting `target-object` value the engine's own bound sink
was actually built with, live off [gstengine.Engine.SinkTarget]. It is
NOT confirmation that PipeWire resolved that name to a real node:
pipewiresink accepts an unrecognized `target-object` without raising a
GStreamer bus error (measured against the same behavior that made the
acceptance node's misconfigured `programRoute`-as-target silently fall
back to the default sink instead of failing visibly), so a wrong name and
a correct one are not distinguishable by anything this engine observes.
What this signal removes is the PRIOR gap, where a node reported no
target at all, and an operator's only way to notice a wrong or missing
one was to hear sound come out of the wrong device.

**The four `node.audio.engine.restore.*` rows close a gap the widened
retry driver opened, 2026-09-03.** `Manager.SetRestoreRetryStatus` only
ever writes to sessions currently in `m.pendingEngineRestore`, so a node
holding a delivered `audio.node` binding with NO persisted session has
zero entries to write to: the driver's attempts, its countdown, and its
eventual exhaustion all land in an empty map and are silently dropped,
leaving only a `logger.Warn` line on the node as evidence that eight
automatic attempts over roughly nineteen minutes ran and failed. `state`
is a three-value string, not a countdown or a boolean, for the same
reason `audio_session.restore.next_attempt_ms`'s own doc comment already
gives: 0 means both "before the driver's first attempt" and "the bounded
schedule is exhausted", and a boolean cannot separate "never started"
from "gave up" either. All four fields on
`mqttproto.AudioPayload` are optional; an agent built before they existed
omits them, and an absent `engineRestoreState` reads as `idle`.

**None of the five is confirmed to identify an ALSA xrun/underrun
specifically.** alsasink logs a recovered xrun via `GST_WARNING_OBJECT`,
a debug-log call, never a bus message, so no WARNING of any domain is
known to correlate with one on this pipeline; `warnings.stream` is the
closest-available bucket, not verified evidence. `qos_drops` is live
evidence once the sink's `qos` property is enabled (done as part of this
change), independent of the xrun question. See gstengine's own
`classifyWarningDomain` doc comment.

**Three node-level `node.audio.settings.*` signals, SM-161.**
`internal/agent/audio.Manager.SetSettings` already refuses a bad field and
falls back to the package default for that field only, so every other
value an operator set still lands; before this the substitution went to
the node's own log and into an accessor nothing in production called, so
an operator saw a successful coordinator write and a silently different
value in effect on the node with no coordinator-visible evidence either
way. `state`/`reason` match the pairing already shipped on
`node.audio.engine.*` and `node.audio.ltc.generator.*` rather than
inventing a second convention; `substituted_fields` is the one addition,
naming which `Settings` struct field was refused.

| Signal | Status | Owner |
|---|---|---|
| `node.audio.settings.state` | shipped | SM-161 (`accepted` or `substituted`; `""` from an older agent reads as `accepted`) |
| `node.audio.settings.substituted_fields` | shipped | SM-161 (the refused field names, joined with `"; "`; empty and current when state is `accepted`) |
| `node.audio.settings.reason` | shipped | SM-161 (why, in the node's own words; empty and current when state is `accepted`) |

**One more node-level signal, SM-494.** `audio.node.silence`'s own
result reports a per-session outcome and count directly in its
`OperationResult.Value`, not through a retained observation, so it mints
no per-session signal of its own; this is the operation's node-level
report signal only.

| Signal | Status | Owner |
|---|---|---|
| `node.audio.silence` | shipped | SM-494 |

**Six node-level `node.audio.timeline.*` signals, owner-minted for Track
I seam I2, 2026-09-08.** RES-019 section 10's timeline namespace, spelled
by the owner and closed: a seventh name needs another ruling. `scheduled_at`
is the `T0` the running session was given, on the reporting node's media
clock, in nanoseconds as an `int64` (past `Number.MAX_SAFE_INTEGER`, so
every decoder on the path preserves the literal rather than rounding it);
`expected_ms` is `media_now` minus `T0`; `actual_ms` is the presented
sample count over the nominal rate, read from the sink clock and never
from the decode frontier; `error_ms` is expected minus actual; `resyncs`
counts discontinuity seeks performed; `last_resync_reason` names why the
most recent one fired, one of `ptp_step`, `provider_restart`,
`device_change` or `agent_restart`. A session that rejoined its schedule
after the agent restarted reports `agent_restart` from the rejoin itself,
which is not a seek and is not counted in `resyncs`. A node with no locked clock provider keeps
start-on-arrival and reports all six as `not_applicable`.

| Signal | Status | Owner |
|---|---|---|
| `node.audio.timeline.scheduled_at` | reserved | Track I seam I2 |
| `node.audio.timeline.expected_ms` | reserved | Track I seam I2 |
| `node.audio.timeline.actual_ms` | reserved | Track I seam I2 |
| `node.audio.timeline.error_ms` | reserved | Track I seam I2 |
| `node.audio.timeline.resyncs` | reserved | Track I seam I2 |
| `node.audio.timeline.last_resync_reason` | reserved | Track I seam I2 |

**Lane 18a signal reservations, 2026-08-28.** Reserved by the lane before
its builders start, so that two branches cannot mint two spellings for the
same fact. A builder ships the rows its chosen shape needs and leaves the
rest reserved rather than released.

| Signal | Status | Owner |
|---|---|---|
| `audio_session.gain.effective_db` | reserved | Lane 18a (dB companion to `audio_session.gain.effective`) |
| `audio_session.gain.ceiling_db` | reserved | Lane 18a (dB companion to `audio_session.gain.ceiling`) |
| `audio_session.ltc.claim.state` | shipped | Lane 18a (`held`, `refused` or `none`: whether this session drives the node's one LTC run) |
| `audio_session.ltc.claim.reason` | shipped | Lane 18a (why a claim was refused; required whenever the state is `refused`) |
| `node.audio.ltc.owner_session_id` | reserved | Lane 18a (which session holds the node's single LTC run, so a mismatch is legible from node-level evidence) |
| `audio_session.start.trigger` | shipped | ADR-051 decision 6 (`multisync` or `coordinator`: how this session started) |
| `audio_session.start.trigger_sequence_filename` | shipped | ADR-051 decision 6 (the FPP sequence filename a MultiSync START answered; present only when `start.trigger` is `multisync`) |
| `audio_session.start.trigger_arrival_ns` | shipped | ADR-051 decision 6 (the MultiSync START packet's arrival on the node's media clock; present only when `start.trigger` is `multisync`) |
| `audio_session.start.lead_ms` | shipped | ADR-051 decision 6 (the fixed lead applied after arrival; present only when `start.trigger` is `multisync`) |
| `audio_session.start.prepared_late` | shipped | ADR-051 decision 6 (true when prepare ran on the OPEN packet instead of ahead of time) |

**A refused LTC claim's own shape, 2026-08-28.** The session-level pair
above ships; `node.audio.ltc.owner_session_id` stays reserved. A session
whose claim on this node's one LTC run is refused now carries that fact
itself (`audio_session.ltc.claim.state` = `refused`, with `.reason`
naming the session that holds the run) — legible from the refused
session's own evidence, not only inferable by cross-referencing which
session started the node's LTC generator. The node-level owner id would
answer the same question from the other direction and remains available
to a future builder who needs it; shipping both was not required to make
the refusal itself observable.

**The two gain rows are companions, not replacements.** Operators enter
gain in decibels, so the observation must read in decibels; whether that
is a new pair beside the linear values or a conversion of the existing two
signals is the builder's call. If the existing signals are converted in
place, these two rows stay reserved and unshipped, because releasing a
name only to re-mint it later is how a spelling drifts.

**Lane 18b reservations, 2026-08-28.** Reserved by the lane before its
builders start. SM-295 needs a way to say "a restore is queued and nothing
is playing" and SM-296 needs the automatic retry to be visible without
opening the node log; both are one design, so both names are minted here
rather than by whichever branch lands first.

| Signal | Status | Owner |
|---|---|---|
| `audio_session.restore.attempts` | reserved | Lane 18b SM-296 (how many automatic restore attempts this session has made) |
| `audio_session.restore.next_attempt_ms` | reserved | Lane 18b SM-296 (milliseconds until the next backed-off attempt) |
| `audio_session.restore.last_reason` | reserved | Lane 18b SM-296 (why the last attempt did not build an engine) |

`pkg/audio.State` value `restore_pending` is reserved for Lane 18b SM-295.
SM-295 leaves the choice of shape to its builder: a new `State` member or a
documented state-plus-fault combination. If the builder takes the
combination, this value stays reserved and unshipped rather than released,
on the same rule the gain rows above follow. Either shape changes what
`audio_session.state` can report, so it is an API change and is recorded on
SM-310.

**Lane 18b coordinator reservation, 2026-08-28.** A coordinator that cannot
decode its stored `audio.settings` stops pushing audio configuration to every
node and says so only in one Warn line. Making that legible needs a name, and
the shape is the builder's call: a coordinator-level signal, a readiness
condition, or a refusal surfaced through the API. The signal pair is reserved
here so the choice does not also mint a spelling.

| Signal | Status | Owner |
|---|---|---|
| `coordinator.audio.config.push.state` | reserved | Lane 18b SM-357 (whether the coordinator can use its stored `audio.settings` to configure nodes) |
| `coordinator.audio.config.push.reason` | reserved | Lane 18b SM-357 (why it cannot; required whenever the state is not usable) |

If the builder takes the readiness-condition or API-refusal shape instead,
both rows stay reserved and unshipped rather than being released.

**Lane 17a reservation, 2026-08-30, shipped 2026-08-30.** SM-86 makes
audit-store unavailability stop refusing actions, which means the condition
has to be legible somewhere other than the refusal it removes. Shipped as a
field on an existing response, not an observation: `GET /api/v1/snapshot`'s
`auditStore.state`/`auditStore.reason`, live from
`identity.Service.AuditWriteStatus()`, rendered by a new Operator UI banner.

| Signal | Status | Owner |
|---|---|---|
| `coordinator.audit.store.state` | shipped | Lane 17a SM-86 (whether the coordinator can write to its audit store; `GET /api/v1/snapshot`'s `auditStore.state`) |
| `coordinator.audit.store.reason` | shipped | Lane 17a SM-86 (why it cannot; required whenever the state is not usable; `auditStore.reason`) |

No new audit action string, no new exit code, no new API path (the field
lives on the existing snapshot response): SM-86 removes the fail-closed
refusal on every non-exempt request path ADR-024 decision 11 governed -
direct action invoke, audio session commands, FPP commands, Resolume
actions, and the four night-session admission commands - and records
`attributionDegraded` the way safety-class actions already did.

**`drift_ms` is reported, never acted on continuously.** ADR-017 makes
audio's divergence from the MultiSync slew/jump model deliberate: the
signal exists so the threshold can be set from measurement, and a future
reader who "fixes" audio to chase it has reintroduced the defect the ADR
exists to prevent.

**A probe result is a command outcome, not an observation.**
`audio.media.probe` answers about an asset, which is not a session and has
no resource of its own; only a session's own readiness becomes an
observation, which is why the two readiness rows above are the seam C2
entries and there are no node-level probe signals.

**Four rows above were wrong until 2026-08-17 and the review caught it.** The
register recorded `surface.reason`, `surface.restart.count` and
`surface.consecutive.failures` while the code shipped
`surface.pipeline.reason`, `surface.pipeline.restart_count` and
`surface.pipeline.consecutive_failures`, and `surface.transport.reason` was
absent from the register entirely. Four of ten wrong, in the register that
exists for exactly this. Reserving is only worth anything if the reservation
matches what ships, so a register entry is now written from the code rather
than from the plan.

**The six new rows are what finding 7 costs.** Nothing in this system reported
whether a surface was drawing content or idle black, so a node whose MultiSync
listener failed to bind emitted black at full rate while every counter and
health signal read normal: a green dashboard and a black wall. The first four
are per surface. The last two are **node-level rather than surface-level**,
deliberately: one MultiSync listener serves every surface on a node, so
attributing its failure to a surface would report the same fact N times and
imply N independent faults.

**`surface.output.failure` is what one owner ruling costs.** The frame
writer's coverage-gap fallback used to report `surface.output.mode` as
`idle` with `surface.output.idle_mode` as `black`, which kept a broken
assignment from being mislabelled as a `hold` idle and, in the same move,
made it indistinguishable from a surface an operator had deliberately set to
idle black. `surface.output.mode` now carries a third value, `failure`, and
this signal says which fallback that failure actually put on the wire:
`alert` in Program Mode, `black` in Show Mode. It is `not_collected` with a
stated reason for every other drawing state.

**`surface.output.mode` gains a fifth value, `blackout`, shipped in this
PR** (ADR-053 decision 6, amended 2026-09-21): what a surface reports while
render.surface.blackout's own held-black flag is set, or while a weather
delay is active, and forced black outranks the surface's configured idle
output, whatever MultiSync reports, and whether or not content is
available. Distinct from `idle`: an idle surface may still be drawing its
last held content (`surface.output.idle_mode` = `hold`), and `blackout`
never is.

**`surface.pipeline.state` gains a `superseded` member, and that is a
value not a signal.** ADR-043's H0.7 transition policy says a render held
across a show switch "is never reported as current or healthy". SM-289 adds
`superseded` to the existing state vocabulary rather than minting a parallel
signal, and adds the two `surface.content.*` rows above so the report names
the show and generation that authorized what is still on the wall.
`surface.content.catalog_revision` already exists and is not duplicated.

**The two `node.fppconnect.channel_range.*` rows are node-level on the
`node.multisync.*` precedent.** One `fppconnect.configure` push carries one
channel-range string per node, so attributing a dropped range to a surface
would report the same fact once per surface and imply that many faults.

**`surface.frames.rate` is what ADR-040 costs.** That record makes matrix
size a performance parameter rather than an architectural boundary, so
nothing refuses a large surface; the achieved frame rate at the configured
geometry therefore has to be reported as evidence, or an operator who
authors a matrix the hardware cannot sustain finds out from the wall rather
than from the dashboard. It is a measured rate: where no measurement exists
it is `not_collected` with a stated reason, never a plausible-looking zero
and never the configured target rate echoed back.

## Playlist readiness conditions

`ReadinessCondition` in `internal/coordinator/fppreconcile/readiness.go`,
returned as `failingCondition` on the playlist readiness route and rendered
as a badge in the Operator UI. TRACK-H-H2-SPEC.md section 6 fixed the first
five as a closed vocabulary; Lane 16 opens it, so it needs a register.

An operator and a script both branch on these strings, so a reused or
renamed value is a wrong branch taken silently, exactly like an exit code.

| Condition | Status | Owner |
|---|---|---|
| `definition-missing` | shipped | Track H seam H2 |
| `entry-not-in-definition` | shipped | Track H seam H2 |
| `entry-filename-mismatch` | shipped | Track H seam H2 |
| `cue-not-ready` | shipped | Track H seam H2 |
| `observation-hash-mismatch` | shipped | Track H seam H2 |
| `definition-superseded` | reserved | Lane 16, SM-290 |
| `evidence-unavailable` | reserved | Lane 16, SM-290 |
| `node-render-unassigned` | shipped | Lane 16, SM-281 (merged `main` at `533bbf2`, PR #156) |
| `fpp-plugin-reports-refused` | reserved | the coordinator is refusing the FPP plugin's playlist entry reports (sequence regression after a plugin reinstall or wiped state directory). Also the night readiness check name, reported as failing on any show that binds the instance, cleared by the next accepted report or the clear-observation route |
| `assets-missing` | shipped | Lane 20.1, SM-329 |
| `node-catalog-stale` | reserved | Lane 16, SM-285 |
| `output-policy-unsupported` | reserved | Lane 16, SM-285 — recorded out of scope for this season, see [TRACK-H-cues-and-playlists.md](TRACK-H-cues-and-playlists.md) |
| `exclusive-claim-conflict` | reserved | Lane 16, SM-285 |
| `plugin-capability-ungated` | reserved | Lane 16, SM-285 — recorded out of scope for this season, see [TRACK-H-cues-and-playlists.md](TRACK-H-cues-and-playlists.md) |
| `audio-ltc-emitter-ambiguous` | shipped | Lane 20.1, SM-314 |
| `audio-target-unbound` | shipped | Lane 20.1, SM-314 |
| `audio-target-unresolved` | shipped | Lane 20.1, SM-314 |
| `cue-multisync-trigger-missing` | shipped | ADR-051 decision 2 — reported only as `warning`, never `failingCondition`; see this file's own note below |
| `fpp-multisync-disabled` | shipped | ADR-051 decision 4 — reported only as `warning`, never `failingCondition`; see this file's own note below |
| `sequence-test-file-claimed` | shipped | ADR-067: the show's saved sequence test list maps a file another cue plays or renders; warning only, never `failingCondition`. Also the night readiness check name |
| `audio-node-not-multisync-remote` | shipped | ADR-051 decision 4 — reported only as `warning`, never `failingCondition`; see this file's own note below |
| `audio-nodes-defaulted` | shipped | ADR-049 decision 10 — reported only in `warnings`, never `failingCondition`; the same condition name is used at the night readiness layer for the background bed and announcements, which report through `nightReadinessCheck`, not this file's own `ReadinessCondition` |
| `version-mismatch` | shipped | a node or FPP plugin runs a version the coordinator's compatibility rule does not accept; warning only, never `failingCondition` |
| `audio-ltc-separate-local-clock` | shipped | ADR-052 decision 4: a node's LTC route names a different interface than its program route and no local clock override says they share a clock. Reported only as `warning`, never `failingCondition` |
| `audio-ltc-capable-unconfigured` | shipped | a node advertises a discrete LTC-capable route and its `audio.node` names no LTC channel; warning only, never `failingCondition` |
| `audio-route-missing` | shipped | a node's stored program or LTC route is no longer among the routes the node reports; the interface is unplugged or failed; warning only, never `failingCondition` |

**`cue-multisync-trigger-missing`, `fpp-multisync-disabled`,
`audio-node-not-multisync-remote`, `audio-nodes-defaulted`, `version-mismatch`,
`audio-ltc-separate-local-clock`, `audio-ltc-capable-unconfigured`,
`audio-route-missing` and `sequence-test-file-claimed` are warning-only, not a `failingCondition`.** Every condition above the
`cue-multisync-trigger-missing` row can make `ready` false; these never do (ADR-051 decisions 2 and 4: a Cue with an
audio output and no trigger, an FPP instance with MultiSync turned off, or
a target audio node absent from that instance's own MultiSync systems
list still plays, from the coordinator's own fallback, only later). They
are registered here because they are still part of the same closed,
script-branchable vocabulary this section exists to protect, even though
they surface on `warning` rather than `failingCondition`.

**Lane 20.1's three audio-target conditions are registered here after the
fact.** SM-314 shipped them on `dev/multi-audio` (PR #210) without a
register row; `internal/coordinator/fppreconcile/readiness.go` already
declares all three. This is bookkeeping for that omission, not new work.

**`definition-superseded` and `observation-hash-mismatch` answer different
questions and must not be merged.** The shipped condition compares the
binding's hash against the latest accepted observation, which requires FPP
to have played the playlist. SM-290's condition compares the binding's hash
against the newest stored playlist definition for the same instance and
playlist name, which needs no playback at all and is therefore the one that
works in the afternoon.

**`evidence-unavailable` exists because `ready: true` with a warning is the
wrong shape.** SM-290's own words: "if the check cannot run, readiness does
not know, and 'I could not check' should not read the same as 'I checked and
it is fine'." This condition is how readiness says it could not evaluate a
required check, and it is a failing condition rather than a warning.

**`node-render-unassigned` shipped; the rest of Lane 16's rows above have
not, because their branches have not merged to `main`.** SM-281 merged as
`533bbf2` (PR #156); `internal/coordinator/fppreconcile/readiness.go` on
`main` declares `ReadinessNodeRenderUnassigned ReadinessCondition =
"node-render-unassigned"`. SM-285's own branch, which builds
`node-catalog-stale` and `exclusive-claim-conflict`, has not merged, so both
stay reserved.

**`output-policy-unsupported` and `plugin-capability-ungated` are reserved
names recorded out of scope for this season, not pending work.** SM-285's
acceptance lets a condition be recorded as explicitly out of scope instead
of built, and neither name has any representation in this codebase: H0.6's
enforcement-boundary section in
[TRACK-H-cues-and-playlists.md](TRACK-H-cues-and-playlists.md) never
assigns either one to Authoring, Readiness, Activation or Dispatch. The
reservation stands so the name is not minted differently by Lane 20's
SM-314, which shares the per-node readiness resolution.

**`assets-missing` is now built.** Its dependency, SM-287's narrowing of
`ExpectedAssetsForNode` (`NodeCueSequenceIDs`, merged to `main` at `f6923ed`,
PR #158), reached `main` after SM-285 was cut, leaving nothing to build the
condition against at the time. SM-329 builds it on `dev/multi-audio`.

## MQTT topics

ADR-008 conventions, `pkg/mqttproto`. No track has needed a new topic since
Step 2; add rows here before minting one.

| Topic pattern | Status | Owner |
|---|---|---|
| `showmesh/nodes/<id>/hello` (retained) | shipped | Step 2 |
| `showmesh/nodes/<id>/lwt` (retained, Will) | shipped | Step 2 |
| `showmesh/nodes/<id>/observed/health` (retained) | shipped | Step 2 |
| `showmesh/nodes/<id>/observed/assets` (retained) | shipped | Track E |
| `showmesh/nodes/<id>/observed/agent/echo` (retained) | shipped | Track B seam B1 |
| `showmesh/nodes/<id>/cmd` | shipped | Step 2 |
| `showmesh/nodes/<id>/result/<cmd-id>` | shipped | Step 2 |
| `showmesh/nodes/<id>/observed/render` (retained) | shipped | Track B seam B2 |
| `showmesh/nodes/<id>/observed/audio` (retained) | shipped | Track C seam C1a |
| `showmesh/nodes/<id>/observed/clock` (retained) | reserved | Track I seam I1 |
| `showmesh/nodes/<id>/observed/fallback` (retained) | shipped | Track J seam J3. The existing `observed/#` write grant for each node and read grant for the coordinator cover it, so the generated ACL is unchanged |
| `showmesh/fpp/<instance-id>/fallback/program` (retained) | released | Track J seam J1 landed without it. Free to reuse, and the `showmesh/fpp/` prefix is no longer claimed |
| `showmesh/fpp/<instance-id>/observed/fallback` (retained) | released | Track J seam J1 landed without it. Free to reuse |
| `showmesh/events/weather_delay` (retained) | shipped | ADR-053 weather delay: the system-wide delay state, on `showmesh/events/show_mode`'s own precedent |
| `showmesh/events/weather_delay/dark/<group-id>` | shipped | ADR-053 weather delay: the optional per-power-group "confirmed dark" heartbeat an outside power controller listens for. Not retained: a heartbeat that stops must read as stopped |
| `<topicPrefix>/events/<category>` on an integration broker | reserved | ADR-068: every event-history row, not retained. On the built-in broker the prefix must start with `showmesh-actions/`; `topicPrefix` defaults to `showmesh` |
| `<topicPrefix>/night/state` (retained) on an integration broker | reserved | ADR-068: the current night state. On the built-in broker the prefix must start with `showmesh-actions/` |

**Corrected 2026-08-17.** Every row in this table was previously wrong in
both halves: the prefix read `showmesh/node/` where `pkg/mqttproto/topic.go:14`
has `nodesPrefix = "showmesh/nodes"`, and three of the four leaf names
(`status`, `heartbeat`, `command`) do not exist — they are `lwt`,
`observed/health` and `cmd`. A builder minting a topic from the old table
would have produced one on a prefix nothing subscribes to. The table is now
generated from the builders in `topic.go:212-256`.

**Subpath charset is narrower than the topic charset.** Each `observed/`
segment must match `^[a-z0-9][a-z0-9_-]*$` (`topic.go:158`): no dots, no
uppercase. `observed/render` is legal, `observed/renderPipeline` is not.

**A new `observed/` subpath is only half the work.** The coordinator's
ingest switch (`internal/coordinator/inventory/inventory.go:315`) drops any
subpath it has no `case` for, at Debug level, silently. `observed/agent/echo`
is being dropped that way today.

**Track J's two rows are RELEASED and `showmesh/fpp/` is no longer claimed.**
They were reserved defensively, on the expectation that the plugin's outbound
HTTP would carry the program and its acknowledgement instead of a broker topic.
J1 shipped on 2026-08-31 and did exactly that, so the condition the reservation
itself named is met and both rows are free. The next work that needs a
non-node top-level prefix may take `showmesh/fpp/`, and should note that an FPP
host is not a node agent, which is why the node topic space did not fit here.

**A defensive reservation is only worth keeping if someone actually releases
it.** These two, and `fallback.program.deploy`, cost nothing to reserve and
would have cost a rename across a whole branch to get wrong. What makes that
trade honest is checking afterwards. All three were released by grepping merged
`main` for each identifier and finding zero uses outside this file.

**Never publish on `falcon/player/<host>/command/run` or any other
`falcon/` topic against the live fleet.** FPP acts on it. This is a safety
rule, not a naming convention, and it is in CLAUDE.md for the same reason.

## Configuration field names

**This section is deliberately narrow, and the scope statement comes before
the rows because without it this becomes a mirror of every configuration
struct and stops being read.** Record a settings field name here only when it
meets one of two tests:

1. a migration backfills it into stored revisions, so two branches adding
   different fields under the same schema version collide; or
2. a wire boundary requires it, so a field name disagreeing across the API,
   the agent and the UI is a runtime failure rather than a compile error.

Every other configuration field is an ordinary code identifier. It is not
scarce, a collision in one is a merge conflict rather than a silent wrong
value, and it does not belong here.

| Field | Status | Owner and meaning |
| --- | --- | --- |
| `duckFadeDurationMs` | shipped | how long the duck ramp takes when an announcement bed starts. Backfilled into every stored `audio.settings` revision by schema v24, which is what puts it in scope for this section |
| `duckRestoreFadeDurationMs` | shipped | how long the restore ramp takes when the bed ends. Backfilled by the same v24 migration |
| `multisyncStartLeadMs` | shipped | ADR-051 decision 1's fixed lead a MultiSync-triggered Cue audio start waits past packet arrival before presenting the first sample. No migration: `audio.settings.configure`'s wire boundary decodes it as optional, defaulting to 100 when absent, which is what puts a plain node-local default field in scope for this section — a coordinator that has never sent it and one that always sends it must agree on the same node-side value |
| `localClockOverride` | shipped | ADR-052 decision 3: the optional `audio.node` field naming the local clock when the node cannot see it. No migration: absent means derived. In scope because `audio.node.configure` carries it to the agent, so the coordinator and the node must agree on the name |
| `stopHold` | reserved | ADR-054: the night session record's hold set by a level 1 emergency stop (reason and time), absent when no hold stands. In scope because the API, `showmeshctl` and the UI must agree on it |
| `nextCueId` | reserved | the optional field on the `cue.activate` activation (`pkg/cueactivation.Activation`) naming the Cue the bound playlist plays next, so a render node can open that sequence ahead and switch without drawing black. No migration: older agents ignore it. In scope because the coordinator and the agent must agree on the name across the wire |

**Both rows are recorded after the fact, which is the exception and not the
pattern.** v24 shipped before this section existed. Anything meeting the two
tests above is reserved before the work begins, like every other identifier in
this file.

## Schema versions

The store schema version, bumped by migrations in
`internal/coordinator/store/`.

| Version | Status | Introduced by |
|---|---|---|
| v6 | shipped | Step 7 seam 0 (atomic audit variant, strict login CSRF) |
| v7 | shipped | Step 9 wave 1a (macro execution history, ADR-031) |
| v8 | shipped | Track E (asset store tables, ADR-028) |
| v9 | shipped | Track C seam C3 (audio session desired state, `audio_sessions`) |
| v10 | shipped | Track F seam F2 (night-session lifecycle, ADR-038; cue outbox filled by seam F4) |
| v11 | released, dead | was credential storage moving from the data directory into SQLite, reserved 2026-08-18. Stale by the time this was built: v32 had already shipped, so v11 sits at or below the stamped maximum and a migration numbered here can never run, for the identical reason v21/v22/v23 moved. The work ships as v33 instead |
| v12 | released | was durable action-invocation attribution and lifecycle state, reserved 2026-08-19 (Linear SM-100/SM-102). Released 2026-09-08 for the same reason as v11, v13, v21, v22 and v23: v33 has shipped, so v12 sits far below the stamped maximum and a migration numbered here can never run. The work renumbers above the maximum when it is built, and is not cancelled |
| v13 | released | reserved 2026-08-19 for the `commands.requested_revision` rename and never built; that work runs as v22 |
| v14 | shipped | SM-150: latest FPP playlist-entry observation per instance (RES-018 section 6) |
| v15 | shipped | Track H seam H2: FPP playlist definition storage (FPP-PLUGIN-COORDINATOR-CONTRACTS.md §3, TRACK-H-H2-SPEC.md §3) |
| v16 | shipped | per-endpoint observed FPP instance uuid history (`fpp_instance_uuid_observations`), closing the gap FPP-PLUGIN-COORDINATOR-CONTRACTS.md §1.5 recorded between `fpp.endpoints`, the plugin's `instanceUuid`, and `node_declarations` |
| v17 | shipped | Track H seam H3: per-node cue-catalog acknowledgement storage (TRACK-H-H3-SPEC.md §4) |
| v18 | shipped | Track H seam H4 defect fix: `entry_occurrence_sequence` on `fpp_playlist_entry_observations`, the entry-start identity a looping FPP playlist needs to re-activate its Cues |
| v19 | shipped | operator-facing audio gain moves to decibels: every stored `audio.settings` revision's `defaultMaxBackgroundGain`/`duckTargetGain` is rewritten to `defaultMaxBackgroundGainDb`/`duckTargetGainDb` so an existing revision reads back at the same audible level |
| v20 | shipped | every stored `audio.settings` revision is backfilled with any of the seven currently-required top-level keys it is missing, using each field's own stated default, so a revision written before `ltcFrameRate`, `ltcDefaultStartOffset` and `duckTargetGainDb` joined the required set still decodes and can be pushed |
| v21 | released, dead | was the multi-node audio branch's `audio_sessions` re-key. Released 2026-08-31: v24 shipped, so v21 is at or below the stamped maximum and a migration numbered here can never run. The re-key renumbers to v27 when `dev/multi-audio` takes `main` |
| v22 | released, dead | was Lane 17a SM-111's `commands.requested_revision` rename. Released 2026-08-31 for the same reason as v21. The rename moves to v26 |
| v23 | released, dead | was Track J seam J1's fallback-program storage. Released 2026-08-31 for the same reason as v21 and v22. J1 takes v25 |
| v24 | shipped | every stored `audio.settings` revision is backfilled with `duckFadeDurationMs`/`duckRestoreFadeDurationMs` when either is missing, using each field's own stated default, so a revision written before a duck fade (rather than an instant step) existed still decodes and can be pushed |
| v25 | shipped | Track J seam J1: signed fallback-program revisions and per-FPP-host acknowledgement storage, `fallback_programs` and `fallback_program_acknowledgements` (ADR-048, TRACK-J-fpp-fallback.md J1). Renumbered from v23 |
| v26 | shipped | Lane 17a SM-111: renaming `commands.requested_revision` and formalizing its per-family discriminator (owner, 2026-08-19). Renumbered from v22, which was renumbered from v13 |
| v27 | shipped | re-key `audio_sessions` from `id TEXT PRIMARY KEY` to a composite `(node_id, id)` primary key, so two nodes dispatching the same session id no longer share one row and one node's revision guard silently drops the other's write. Renumbered from v21: a number at or below main's shipped maximum can never run |
| v28 | shipped | widens both `assets_current` and `assets_identity` to key on `media_type` as well as show/sequence/target, so an FSEQ and an audio asset may both be current for one sequence at once instead of the second upload superseding the first, and identical bytes registered under two different media types are a new identity rather than a raw constraint violation (ADR-028 decision 1's amendment). A pure widening for both indexes: every pre-v28 row already holds exactly one media type per tuple, so no data fix runs |
| v29 | shipped | adds `fpp_playlist_entry_observations.evidence_broken_at_millis`, a nullable marker recording a persisted sequence-regression discontinuity for one instance, read directly by `cueactivate.Decide` (owner ruling 2026-09-02, cue-deactivate-on-jump). NULL/absent leaves the row unaffected for every earlier row; nothing sets it retroactively |
| v30 | shipped | SM-72: adds `config_objects.deleted_at`, a nullable tombstone marker for delete on the eight per-object configuration kinds (audio.node, show, show.surface, show.action, show.macro, show.cue, show.playlist, night.session). `config_revisions` is untouched: a delete never removes or rewrites a revision, only marks the owning object gone. A pure addition: every pre-v30 row's `deleted_at` is implicitly NULL, so every existing object reads back live, unchanged, with no data fix |
| v31 | shipped | rewrites every stored timestamp from schemaV1's original trimmed `time.RFC3339Nano` text to `timeLayout`'s fixed nine-digit-fraction format (`migrateV31FixedWidthTimestamps`, `migration_v31.go`), so a plain string `ORDER BY` on any of this package's timestamp columns sorts in true chronological order rather than lexically |
| v32 | shipped | adds `fpp_playlist_entry_observations.playlist_loop`, FPP's own `mainPlaylist` pass counter exactly as the plugin reported it, NULL when it reported none (`migrateV32AddFPPPlaylistEntryObservationPlaylistLoopColumn`, `migration_v32.go`). Ingestion compares it to see a playlist loop back into an entry it already visited, which is the only signal that does so on FPP 10 |
| v33 | shipped | a general-purpose `(kind, object_id, field) -> value` credentials table; the fpp.mqtt broker password moves out of its legacy data-directory file into it (owner ruling 2026-09-08, "credentials into SQLite"). Renumbered from the stale v11 reservation above |
| v34 | shipped | every stored `audio.settings` revision is backfilled with `scheduledStartDeliveryBoundMs`/`scheduledStartMarginMs` when either is missing, using each field's own stated default, so a revision written before the two scheduled-start keys joined the required set still decodes and can be pushed (`migrateV34AudioSettingsBackfillScheduledStartFields`, `migration_v34.go`). Same defect class as v20 and v24. Renumbered from v33 when `dev/clock-sync` took `main`: v33 had already shipped as the credentials table, and a number at or below the stamped maximum can never run |
| v35 | shipped | long-run program-to-LTC drift recording (2026-09-11): `audio_alignment_runs` plus `audio_alignment_samples`, coordinator-side, appended from the node's own `alignmentSampledAt`/`alignmentOffsetMs` report fields while a run is active |
| v36 | shipped | cue-catalog deploy operator override (SM-632): `node_cue_catalog_override`, one row per node recording an operator's accepted H0.5 exclusive-claim conflict, scoped to the revision it was accepted for |
| v37 | shipped | re-keys `node_asset_inventory` (schemaV8) from `PRIMARY KEY (node_id, content_hash)` to a composite `(node_id, content_hash, runtime_filename)` primary key, so a node reporting one content hash under two runtime filenames (asset sync deliberately dispatches a second copy of an already-held hash under a second filename when a node plays another node's upload) no longer fails its whole inventory report on a UNIQUE constraint violation. A pure widening, matching v27/v28's identical reasoning: every pre-v37 row is already unique under the old key, so no data fix runs |
| v38 | shipped | PCM show audio (owner ruling 2026-09-18): adds `audio_renditions`, one row per original audio asset content hash recording its 48kHz/16-bit/stereo WAV rendition status (rendering/ready/failed) and, once ready, the rendition's own content hash, size, duration, and format string (`audio_renditions.go`'s own doc comment). A pure addition, like schemaV17/schemaV25/schemaV33/schemaV36: no existing table is touched, and an audio asset with no row yet simply has no rendition, which the expected-set computation treats as "keep naming the original" rather than an error |
| v39 | shipped | ADR-051 decisions 1 and 4: backfills audio.settings' `multisyncFallbackWindowMs` and `multisyncStartLeadMs` keys into every stored revision written before they were required (`migrateV39AudioSettingsBackfillMultisyncFields`'s own doc comment, `migration_v39.go`), the same defect class v20/v34 already fix for earlier fields |
| v40 | shipped | owner ask 2026-09-18: adds `night_cycle_outcomes`, one row per night session cycle recording how its show ended (`nightcycleoutcome.go`'s own doc comment), so a finished cycle can be reported instead of the operator UI's placeholder. A pure addition, like schemaV17/schemaV25/schemaV33/schemaV36/schemaV38: no existing table is touched, and a cycle that ran before this migration simply has no row |
| v41 | shipped | ADR-053 weather delay: the persisted delay state (active or not, delay or cancel night, who or what started it, when) so a coordinator restart comes back delayed |
| v42 | shipped | ADR-053 weather delay: adds `started_by_name` to the persisted delay state, so an operator sees a name they recognise beside the principal id |
| v43 | shipped | ADR-053 weather delay: a one-row `weather_delay_pending_decision` table, so a trigger's question and its deadline survive a coordinator restart |
| v44 | shipped | ADR-054 level 1 stop hold (`migration_v44.go`): `night_sessions` gains `stop_hold_reason`, `stop_hold_at`, `stop_hold_principal` |
| v45 | shipped | ADR-055 (`migrations.go` schemaV45): the `node_enrollment_codes` table (hashed code, node ID, re-enrollment flag, minting principal, expiry, redemption time) |
| v46 | shipped | `night_cue_outbox` gains nullable `node_responded_at` (`migration_v46.go`): when the node published a bed step's answer, on the node's clock, so a node report built before the answer is not read as the step's result |
| v47 | shipped | `fallback_executor_keys`: the public key a paired FPP plugin registers, one per FPP instance, which the coordinator carries in that FPP's signed fallback program (ADR-048 decision 3) |
| v48 | shipped | `fallback_player_states`: the latest fallback state an FPP plugin reported for its player, one row per FPP instance, with when the coordinator stopped waiting on it (ADR-048 decision 4) |
| v49 | shipped | `companion_reports`: files ShowMesh Companions uploaded, newest 200 per companion (ADR-059) |
| v50 | shipped | `display_brightness_ceiling`: the one brightness ceiling every FPP follows, one row, with when and by whom it was set (ADR-062) |
| v51 | shipped | `companion_status`: the last contact and last status of each ShowMesh Companion, one row per account and companion (ADR-070) |
| v52+ | unallocated | free |

**v23 was taken while v22 was still free, deliberately.** Lane 17a was
holding v22 unregistered, so J1 took the next number rather than the lowest
free one. That follows this file's own rule at the top: reserving costs
nothing and a collision costs a rename across a whole branch. v22 is now
registered to SM-111 in the row above, so the gap is closed rather than
standing.

**v12 is released on the same rule, 2026-09-08.** It was held from 2026-08-19
and never built, and v33 shipped in the meantime, so it sits twenty-one versions
below the stamp. A row that says reserved below the maximum is not a reservation,
which is why it is marked rather than left standing. The work it was held for
renumbers above the maximum when it is built.

**v21, v22 and v23 are released as dead, and nothing at or below the shipped
maximum is ever reserved again.** v24 shipped on 2026-08-31. `migrate()` targets
the MAXIMUM version across the slice and returns early when the database's
stored version already equals that maximum, so a migration numbered at or below
an already-shipped number can never run on a store a prior binary has stamped:
the runner reports the database current, because by its own rule it is, and the
tables the migration would have created are simply never created. Nothing
errors. That is why these three moved rather than waiting: a reservation below
the stamp is not a reservation, it is a migration that will silently do nothing.

This is the rule to apply next time, not just the record of this one. Reserve
the next number ABOVE the current maximum, never the lowest free one, and
re-check the maximum before the branch lands rather than when it was written.
Three reservations went stale here because `main` took a number underneath them
while they were unmerged, which is ordinary and will happen again.

**Write the Status column in its post-merge tense, and never describe a branch.**
A version's row lands in the same commit as its migration, so the row is authored
inside a branch where "reserved" and "pull request pending" are the accurate
words. They stop being accurate the moment that commit reaches `main`, and
nothing updates them, because the merge is not an edit. v31 and v32 were missing
from this table for the opposite reason, rows written too late: both shipped on
2026-09-08 and neither was ever added, so the table advertised v31 as free while
a v31 migration existed. v33 was wrong from the minute it landed, a row written
too early. Both are the same defect from opposite ends, and both were live at
once on the same day. A row that says `shipped` is briefly ahead of reality inside its own
branch, which costs nothing because the branch is the only place it is wrong and
the branch is temporary.

Status carries three meanings and only one of them is derivable, which is why the
column stays rather than being dropped for being redundant. Shipped restates what
`migrations.go` already proves, and is kept only because this table is read on
its own. Reserved is a claim on a number with no migration behind it yet, and
nothing in the code records that, so it exists here or nowhere. Released marks a
number that was claimed and then abandoned, and it is the one that matters most:
`migrations.go` has no entry for v11, v13, v21, v22 or v23, and a missing entry
cannot tell a reader whether a number was never allocated or given up. Without
those rows the next person reuses one.

**SM-111 moves from v13 to v22, and v13 is released.** The rename was
reserved as v13 on 2026-08-19 and never built; v14 through v21 were taken by
other work in the eleven days since, so the number is long past. v13's own
sequencing note below still records why the rename waited, and it is kept
because it names the three writers a rename has to see at once. The number it
runs as is v22.

**v13 must not run until PRs #17, #18 and #19 are merged**, and that is a
sequencing constraint rather than a preference. The column's writers are
split across `main` (the `macro:`-prefixed macro-run revision) and two
unmerged branches: PR #19 writes an action configuration revision to it, and
PR #18 writes a JSON caller-identity struct that contains no revision at
all. A rename branched from `main` today would compile against one writer
and break when the other two land. Merge first, then rename with every
writer visible.

Note the column already carries an informal discriminator: values written by
a macro run begin with `macro:` (`store/macro_runs.go`; formalized as
`store.CallerIntentMacroRun` when v26 landed). Three shapes now share the
column, so v13 should formalize that convention rather than leave a fourth
reader guessing.

**v12 is reserved defensively and may well come back.** SM-100's lifecycle
state and SM-102's durable dispatch and outcome attribution may fit in the
existing `commands.result_json` payload and `commands.requested_revision`,
in which case no migration is needed and v12 is released. It is reserved
now because three sessions are running and discovering mid-build that the
number is taken costs a rename across a branch, while releasing an unused
reservation costs nothing.

**Track B took no schema version.** Its render state travels through the
existing observations table via a collector `Sink`, so the v7 it had reserved
was released and went to Step 9.

**media.playlist took no schema version.** The v30 tombstone-delete path in
`internal/coordinator/store/config.go` is kind-agnostic, so media.playlist
joins the same delete-by-tombstone set v30 already gave every other
per-object configuration kind with no migration of its own.

A track that needs a schema change requests the next version number here
before writing the migration. Two branches writing migration `v7`
independently is the ADR-034 failure with data attached.

**The stamped version is the maximum migration version, not the count, and
that distinction is invisible except while a branch holds a gap** (Track C
and Track F, 2026-08-18, agreed across both sessions). `migrate()` stamps
`PRAGMA user_version` and skips any migration whose version is `<=` the
stamp. Those two numbers were interchangeable for the whole life of this
project because versions were contiguous, and they stopped being
interchangeable the moment Track F took v10 while Track C's v9 was still
unwritten: a fresh database on that branch applied nine migrations, the last
of them v10, and a count-based stamp wrote `9`, which on the other branch
means "has the audio tables". One number, two schemas, and the equality
fast-path then skips whichever migration the other branch needs. The change
to a maximum is a no-op for every database that has ever existed, which is
why it landed mid-flight rather than at merge.

**Once both branches merge the versions are contiguous again and the fix
becomes invisible**, which is the reason it is written down here rather than
left to the line itself.

**A coordinator database created by a branch binary cannot survive a merge,
in either direction**, and no stamp scheme fixes it: the apply loop's guard
is `version <= current`, so a database stamped 10 skips v9 and one stamped 9
skips v10. Per-version tracking (a migrations table rather than one integer)
is the only thing that would, and that is a change to the store's contract
rather than a merge-week edit. Discard and recreate branch dev databases.
The deployed local dev stack is at v8 and is unaffected: a merged binary
sees 8 and applies v9 then v10 in order.

## FPP plugin warning messages

What the ShowMesh FPP plugin passes to FPP's `WarningHolder` when it raises a
warning into the player's own notification center. FPP's numeric warning ids
are FPP's, defined in its `warnings-definitions.json`; a plugin has no
allocation authority there and raises under the unknown-warning id `0`, the
same way FPP's own ad hoc plugin-sourced warnings do. FPP deduplicates and
clears on the exact `(id, message, plugin)` triple, so with the id fixed at
`0` and the plugin name constant, the MESSAGE string is the identity. Two
features sharing a message would clear each other's warnings, so message
strings are registered here.

| Warning message | Status | Owner |
|---|---|---|
| the coordinator's operator mismatch instruction (`fppreconcile.Result.OperatorInstruction()`, one text per outcome, some naming the playlist; the plugin clears with the exact text it last raised) | reserved | pre-release notice: what FPP is playing does not match the ShowMesh playlist; raised under id `0`, plugin name constant, C++ constant `ShowMesh_PlaylistMismatch` names the id in the plugin source |
| `ShowMesh_ReportsRefused`: the coordinator's refusal reason followed by the sentence "Clear the playlist observation on the coordinator's Monitor screen, or run showmeshctl fpp reset-observation-sequence" | reserved | pre-release notice: the coordinator refused the plugin's last playlist entry report; raised under id `0`, cleared by the next accepted report |

## Change stream event kinds

The `event:` field of an SSE frame, written by
`internal/coordinator/api/stream.go`. ADR-020 makes the stream
additive-only within a major version, so a client ignores a kind it does not
know — which is exactly why two tracks can mint the same name without
anything failing loudly.

| Event kind | Status | Owner |
|---|---|---|
| `node.changed` | shipped | Step 3 |
| `fpp.changed` | shipped | Step 3 |
| `fpp.observations.changed` | shipped | Step 3 |
| `event.recorded` | shipped | Step 3 |
| `macroRun.changed` | shipped | Step 9 |
| `resolume.changed` | shipped | Track D |
| `resolumeRecovery.changed` | shipped | Track D seam D-3a |
| `nightSession.changed` | reserved | Track F seam F2 |
| `fppPlaylistEntry.changed` | shipped | SM-150, Track H: latest accepted FPP playlist-entry observation |
| `weatherDelay.changed` | shipped | ADR-053 weather delay: one kind for every change of the delay state and of any power group's confirmed-dark report |
| `companionStatus.changed` | shipped | ADR-070: the complete companion list, sent when a companion's facts, the show's timecode rate or who is reporting changes |

**Track F mints one kind, not one per lifecycle transition.** ADR-020 makes
the stream non-resumable, so a client that misses frames re-fetches the
authoritative session state rather than reconstructing it from a sequence of
transition events; a per-transition kind would invite exactly the
reconstruction the non-resumable rule forbids.

## Event history categories

`store.EventRecord.Category`. Since ADR-068 these are MQTT topic segments a
subscriber filters on, so a new or renamed category is recorded here. Older
categories predate this section and are not yet listed.

| Category | Status | Owner |
|---|---|---|
| `night.command.refused` | shipped | ADR-068: a night command was refused; the reason the operator saw |
| `night.command.applied` | shipped | ADR-068: a night command was applied |
| `night.readiness.completed` | shipped | ADR-068: Run readiness finished; outcome and failing checks |
| `night.state.changed` | shipped | the night moved from one state to the next |
| `night.degraded` | shipped | the night became degraded, with the reason |
| `night.recovered` | shipped | the night left degraded |
| `night.resumed` | shipped | the night carried on after a coordinator restart |
| `audio.test.stop_unconfirmed` | shipped | Node audio test: a node did not confirm that its test stopped, so it may still be playing |
| `audio.test.stopped` | shipped | Node audio test: a node confirmed the stop after an earlier one went unconfirmed |
| `audio.ltc_test.stop_unconfirmed` | shipped | Node timecode test: a node did not confirm the coordinator's automatic stop, so test timecode may still be running |
| `audio.ltc_test.stopped` | shipped | Node timecode test: a node confirmed a stop or a silence after an automatic stop went unconfirmed |
| `fpp.lost` | shipped | an FPP player stopped answering |
| `fpp.returned` | shipped | that FPP player answers again |
| `resolume.lost` | shipped | a Resolume instance stopped answering |
| `resolume.returned` | shipped | that Resolume instance answers again |

## Research record numbers

`docs/research/RES-NNN-*.md`, tracked in
[`docs/research/README.md`](../research/README.md). Not previously in this
register, which is how ADR numbers came to collide, and there are three
sessions running.

| Number | Status | Subject |
|---|---|---|
| RES-001 to RES-017 | shipped | see the research tracker |
| RES-018 | issued | FPP brightness, ADR-043 playlist identity, and the three-repository plugin runtime (Tracks F/H) |
| RES-019 | issued | PTP-synchronized multi-node audio: clock provider, scheduled start, rate lock, output latency |
| RES-020+ | unallocated | free |

## API paths

Not enumerated here, because `api/openapi.yaml` is the machine-readable
register and is conformance-tested against real handler responses in both
directions. Two tracks adding paths to it collide in a merge conflict,
which is visible, rather than silently, which is what this file exists to
prevent everywhere else.

**The node's FPP-compatible HTTP paths are not ShowMesh API paths.** The
agent's inbound listener answers another project's paths, shaped by another
project's client, and no operator, `showmeshctl` verb or UI screen is meant
to call them. They are excluded from `api/openapi.yaml` by intent per
[ADR-044](../decisions/ADR-044-agent-inbound-http-listener.md) decision 2,
specified in [TRACK-E-FPP-CONNECT.md](TRACK-E-FPP-CONNECT.md), and tested
there. They reserve nothing here and collide with nothing here.

**Track J seam J1 owns every path under `/api/v1/fallback-programs`.**
That prefix is recorded here rather than the individual paths, because
`api/openapi.yaml` remains the register for the paths themselves. J1 is
expected to add a listing, a per-FPP-host current-program read, and an
acknowledgement write beneath it, guarded by the `fpp:fallback` scope above.

**Track J seam J3 adds one path under that prefix and two on the node's
inbound listener**, on the `/api/v1/fallback-programs` precedent.
`PUT /api/v1/fallback-programs/{fppInstanceId}/executor-key` is in
`api/openapi.yaml`, behind `fpp:fallback`, and answers only the plugin paired
as that FPP instance. `PUT /showmesh/v1/fallback/programs/{fppInstanceUuid}`
and `POST /showmesh/v1/fallback/activations` are served by the node agent,
accept only coordinator-signed and executor-signed bodies, and stay out of
`api/openapi.yaml` like the weather delay start beside them. Their wire shape
is section 5 of
[FPP-PLUGIN-COORDINATOR-CONTRACTS.md](FPP-PLUGIN-COORDINATOR-CONTRACTS.md).

**Track J seam J5 adds one more path under that prefix**, with two methods,
and the `showmeshctl fallback` subcommand (`list`, `show`, `clear`).
`PUT /api/v1/fallback-programs/{fppInstanceId}/fallback-state` is behind
`fpp:fallback` and answers only the plugin paired as that FPP instance.
`DELETE` on the same path is behind `fpp:command` and is an operator's.
Both are in `api/openapi.yaml`. Their wire shape is sections 5.15 and 5.16 of
the same document.

**Node-reported audio routing choices (2026-09-28) own `/api/v1/nodes/{nodeId}/audio/routing-choices`** and the `showmeshctl audio node choices` subcommand. The agent reports the evidence as `outputs`, `discoveryComplete` and `discoveryIncompleteReason` attributes on the existing `audio.output.local` capability; no new capability id.

**The long-run drift recording (2026-09-11) owns every path under
`/api/v1/nodes/{nodeId}/audio/alignment-runs`**, and the `showmeshctl audio
alignment-run` subcommand. Recorded on the `/api/v1/fallback-programs`
precedent below; `api/openapi.yaml` remains the register for the paths
themselves.

**ADR-053 weather delay owns every path under `/api/v1/weather-delay`**, the
`/api/v1/config/show.weatherdelay` pair, and the `showmeshctl weather-delay`
subcommand, on the `/api/v1/fallback-programs` precedent. It also owns one
path on the node agent's inbound listener and one on the FPP plugin,
`/showmesh/v1/weather-delay/start`, which
[ADR-053](../decisions/ADR-053-weather-delay.md) decision 9 adds as the single
exception to the paragraph above about that listener. That path accepts a
signed start and nothing else, and stays out of `api/openapi.yaml`.

**ADR-070 owns `/api/v1/companion-status`** (shipped), POST and GET.

**ADR-055 owns every path under `/api/v1/node-enrollments`**, including the
unauthenticated `POST /api/v1/node-enrollments/redeem`, and the `showmeshctl
node enroll` and `showmeshctl node enrollments` subcommands, on the
`/api/v1/fallback-programs` precedent. It also mints the `node` role
(`internal/coordinator/identity/types.go`), the machine role an enrolled
node's API token carries.

**Lane 17a SM-129 owns every path under `/api/v1/emergency-stop`**, plus
`/api/v1/config/show.emergencystop` and its `/revisions`. Recorded here on
the identical `/api/v1/fallback-programs` precedent immediately above;
`api/openapi.yaml` remains the register for the paths themselves. Its own
schema components (`EmergencyStop*`, `ConfigEmergencyStop*`) follow the
existing `<Domain><Verb>Request`/`Response` naming precedent
(`IssueTokenRequest`/`Response`, `RenderApplyRequest`) rather than a new
shape.

**Lane 17a wave 1 component and field reservations, 2026-08-30.** Schema
component names and response field names are not otherwise tracked here,
for the reason this section already gives: two branches editing
`api/openapi.yaml` collide visibly. These four are recorded anyway because
Lane 20.1's SM-315 is editing the night-session API on `dev/multi-audio` at
the same time, so the names have to be agreed before the fold rather than at
it.

| Name | Status | Owner |
|---|---|---|
| `AudioSessionCommandParams` (discriminated on `command`) | superseded | Lane 17a SM-259: a shared request schema keyed only by which endpoint a caller happened to call let one operation's body validate against another's; replaced by the five per-operation request schemas below (2026-08-30 review) |
| `AudioSessionApplyParams` | reserved | Lane 17a SM-259 |
| `AudioSessionSeekParams` | reserved | Lane 17a SM-259 |
| `AudioSessionGainParams` | reserved | Lane 17a SM-259 |
| `AudioSessionGainFadeParams` | reserved | Lane 17a SM-259 |
| `AudioSessionApplyRequest` | reserved | Lane 17a SM-259 |
| `AudioSessionSeekRequest` | reserved | Lane 17a SM-259 |
| `AudioGainSetRequest` | reserved | Lane 17a SM-259 |
| `AudioGainFadeRequest` | reserved | Lane 17a SM-259 |
| `AudioSessionNoParamsRequest` | reserved | Lane 17a SM-259 |
| `pinnedMaxGainDb` on `NightSessionState.backgroundAudio` | reserved | Lane 17a SM-202 |

**`pinnedMaxGainDb` is named apart from the configured `maxGainDb`
deliberately.** `ConfigNightSessionBackgroundAudio.maxGainDb` is what the
configuration currently says; this field is the ceiling the running session
pinned when it started, and the 2026-08-28 ruling turns on the two differing
across a revision. Reusing the one name for both values would make the read
side unable to say which it meant.

**The one thing that does not conflict visibly is a shared `enum`.** Track D
and Track E both added a kind to `ConfigRevisionsResponse` and the union
left two `enum` keys on one YAML mapping; the conformance suite caught it,
not git. When adding to an existing enum, say so in the seam spec.
