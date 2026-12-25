package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, time.Now))
}

// run is main's testable core. Every subcommand handler takes explicit
// stdout/stderr and a clock function rather than reaching for os.Stdout,
// os.Stderr, or time.Now directly, so tests can capture output and inject
// a fixed clock — task spec §3 requires the clock-skew behaviour be tested
// "with a fixed clock", and that is only possible if the clock is a
// parameter, not a global.
func run(args []string, stdout, stderr io.Writer, clock func() time.Time) int {
	if len(args) == 0 {
		printTopLevelUsage(stderr)
		return exitUsage
	}

	cmd, rest := args[0], args[1:]

	switch cmd {
	case "-h", "-help", "--help", "help":
		printTopLevelUsage(stdout)
		return exitOK
	case "nodes":
		return cmdNodes(rest, stdout, stderr, clock)
	case "node":
		return cmdNode(rest, stdout, stderr, clock)
	case "fpp":
		return cmdFPP(rest, stdout, stderr, clock)
	case "events":
		return cmdEvents(rest, stdout, stderr, clock)
	case "snapshot":
		return cmdSnapshot(rest, stdout, stderr, clock)
	case "watch":
		return cmdWatch(rest, stdout, stderr, clock)
	case "session":
		return cmdSession(rest, stdout, stderr, clock)
	case "audit":
		return cmdAudit(rest, stdout, stderr, clock)
	case "config":
		return cmdConfig(rest, stdout, stderr, clock)
	case "discover":
		return cmdDiscover(rest, stdout, stderr, clock)
	case "declare":
		return cmdDeclare(rest, stdout, stderr, clock)
	case "undeclare":
		return cmdUndeclare(rest, stdout, stderr, clock)
	case "macro":
		return cmdMacro(rest, stdout, stderr, clock)
	case "run":
		return cmdRun(rest, stdout, stderr, clock)
	case "action":
		return cmdAction(rest, stdout, stderr, clock)
	case "show":
		return cmdShow(rest, stdout, stderr, clock)
	case "surface":
		return cmdSurface(rest, stdout, stderr, clock)
	case "cue":
		return cmdCue(rest, stdout, stderr, clock)
	case "playlist":
		return cmdPlaylist(rest, stdout, stderr, clock)
	case "media-playlist":
		return cmdMediaPlaylist(rest, stdout, stderr, clock)
	case "night":
		return cmdNight(rest, stdout, stderr, clock)
	case "emergency-stop":
		return cmdEmergencyStop(rest, stdout, stderr, clock)
	case "sitepower":
		return cmdSitePower(rest, stdout, stderr, clock)
	case "seqtest":
		return cmdSeqTest(rest, stdout, stderr, clock)
	case "weather-delay":
		return cmdWeatherDelay(rest, stdout, stderr, clock)
	case "resolume":
		return cmdResolume(rest, stdout, stderr, clock)
	case "render":
		return cmdRender(rest, stdout, stderr, clock)
	case "audio":
		return cmdAudio(rest, stdout, stderr, clock)
	case "node-clock":
		return cmdNodeClock(rest, stdout, stderr, clock)
	case "fppconnect":
		return cmdFPPConnect(rest, stdout, stderr, clock)
	case "fpp-mqtt":
		return cmdFPPMQTT(rest, stdout, stderr, clock)
	case "mqtt-broker":
		return cmdMQTTBroker(rest, stdout, stderr, clock)
	case "assets":
		return cmdAssets(rest, stdout, stderr, clock)
	case "cuecatalog":
		return cmdCueCatalog(rest, stdout, stderr, clock)
	case "fallback":
		return cmdFallback(rest, stdout, stderr, clock)
	case "companion":
		return cmdCompanion(rest, stdout, stderr, clock)
	case "companion-reports":
		return cmdCompanionReports(rest, stdout, stderr, clock)
	case "principal":
		return cmdPrincipal(rest, stdout, stderr, clock)
	case "token":
		return cmdToken(rest, stdout, stderr, clock)
	case "system":
		return cmdSystem(rest, stdout, stderr, clock)
	case "release":
		return cmdRelease(rest, stdout, stderr, clock)
	case "events-mqtt":
		return cmdEventsMQTT(rest, stdout, stderr, clock)
	case "preview":
		return cmdPreview(rest, stdout, stderr, clock)
	case "version":
		return cmdVersion(rest, stdout, stderr, clock)
	default:
		_, _ = fmt.Fprintf(stderr, "showmeshctl: unknown command %q\n\n", cmd)
		printTopLevelUsage(stderr)
		return exitUsage
	}
}

// printTopLevelUsage documents every subcommand, every global flag, and
// the exit code table (task spec §3: "Document them in --help. A script
// wrapping this tool should not have to grep stderr."), so `showmeshctl
// help` alone is enough to use this tool without reading source.
func printTopLevelUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `showmeshctl is the non-UI client for a ShowMesh coordinator's public
control API. Reads and the audit log are gated by an authenticated
principal's scopes rather than by one shared secret; see --token below
and "showmeshctl session --help".

Writes are grouped by the scope they need. "config set", "discover",
"declare" and "undeclare" change this coordinator's own configuration and
inventory, and need config:write. Each "fpp <verb>" dispatches one
primitive FPP command and needs fpp:command. "render apply", "clear",
"restart" and "probe" drive one node's render surfaces and need
render:command. "macro run" and "run show" submit a show macro run and
need show:macro:run. "principal" and "token" administer identity: reads
need principal:read, writes need principal:write and are audited.

No subcommand reports success on an HTTP 200 alone. Evidence that observed
state actually moved is required before this program calls anything
confirmed.

A macro run is accepted asynchronously (202), so "macro run" and "run
show" never wait for a run to finish unless given --follow, and --follow
itself times out on IDLE silence, never on total duration; see
"showmeshctl macro run --help".

Disabling the coordinator's last enabled administrator, changing its role
away from one that holds principal:write, or revoking the last credential
able to reach that scope, is refused with 409 (ADR-039 decision 8). The
coordinator's own host subcommands ("showmesh-coordinator
list-principals", "create-principal", and friends) remain the break-glass
path for a coordinator with no reachable administrator at all.

Usage:
  showmeshctl <command> [flags] [args]

Commands:
  nodes                    list the node inventory
  node <id>                show one node in detail
  node enroll [--reenroll] [--expires 15m] <id>
                           mint a one-time enrollment code for a node and print the
                           command to run on it (write, requires node:enroll)
  node enrollments         list enrollment codes, never the code itself (requires node:enroll)
  node enrollments cancel <id>
                           cancel a pending enrollment code (write, requires node:enroll)
  fpp [id]                 list configured FPP instances (or show one, if id given)
  fpp stop-playlist <id>              dispatch FPP's Stop Now and confirm by evidence (write)
  fpp start-playlist <id> <name>      dispatch FPP's Start Playlist and confirm by evidence (write)
  fpp stop-playlist-gracefully <id>   dispatch FPP's Stop Gracefully and confirm by evidence (write)
  fpp pause-playlist <id>             dispatch FPP's Pause Playlist and confirm by evidence (write)
  fpp resume-playlist <id>            dispatch FPP's Resume Playlist and confirm by evidence (write)
  fpp next-playlist-item <id>         dispatch FPP's Next Playlist Item and confirm by evidence (write)
  fpp prev-playlist-item <id>         dispatch FPP's Prev Playlist Item and confirm by evidence (write)
  fpp set-volume <id> <volume>        dispatch FPP's Volume Set and confirm by evidence (write)
  fpp reset-observation-sequence --confirm <id>
                                       clear one instance's stored playlist-entry observation and
                                       its sequence anchor (write, requires fpp:command, TRACK-H-H2-SPEC.md §5.1)
  fpp reset-observation-sequence --all --confirm
                                       clear every FPP whose playlist observations do not match
                                       (write, requires fpp:command)
  fpp acknowledge-instance-uuid-change --confirm <id>
                                       clear a pending, unacknowledged FPP instance uuid change
                                       (write, requires config:write)
  fpp remove --confirm <id>            delete one saved FPP connection; refused while something
                                       stored still uses it (write, requires config:write)
  fpp set-transition-gain <id> <percent 0-100>
                                       write the brightness transition gain, a multiplier over FPP's
                                       own scheduled ceiling (write, requires fpp:command)
  fpp set-brightness-excluded-ranges <id> <ranges>
                                       replace the channels the brightness ceiling never changes,
                                       as start-count pairs like "1-512, 1025-512" (write,
                                       requires fpp:command)
  fpp republish-playlist-definitions <id>
                                       ask that host's plugin to resend its playlist definitions;
                                       reports an accepted request, never an import (write,
                                       requires fpp:command)
  fpp playlist-definitions list        metadata for every stored playlist definition (read,
                                       requires observation:read)
  fpp playlist-definitions get <id> <hash>
                                       the stored playlist definition itself (read)
  fpp playlist-definitions entries <id> <hash>
                                       its parsed leadIn/mainPlaylist/leadOut entries (read)
  fpp playlist-entry-observations list the latest accepted observation for every known instance
                                       (read, requires observation:read)
  fpp playlist-entry-observations reconciliation <id>
                                       what the coordinator makes of one instance's latest
                                       accepted observation (read)
  fpp playlist-readiness <playlistId>  whether one FPP-backed Playlist is ready (read)
  events                   show event history
  snapshot                 show the authoritative snapshot
  watch                    fetch the snapshot, then stream live changes
  session                  show the current principal, role, and effective scopes
  audit                    show the audit log (requires the audit:read scope)
  config get               show the active fpp.endpoints configuration
  config set               write a new fpp.endpoints revision (write, requires config:write)
  config revisions         list fpp.endpoints revision history, newest first
  discover                 run discovery and print proposals (write)
  declare <id>             promote a node to declared, or update its label/notes (write)
  undeclare <id>           list what deleting a node changes; --confirm deletes it (write)
  macro list                          enumerate show.macro objects
  macro show <id>                     show one macro's full definition
  macro run <id> [--follow]           submit a macro run (write, 202 accepted; asynchronous unless --follow)
  macro put <id>                      write a new show.macro revision (write, full replacement,
                                       requires config:write)
  macro delete --confirm <id>         tombstone this macro (write); revision history preserved
                                       server-side
  run show <runId> [--follow]         show one macro run, including every step's outcome
  run list [--macro <id>] [--show <id>] [--state]
                                       list macro runs, most recent first
  action list                         enumerate show.action objects
  action show <id>                    show one action's full definition
  action put <id>                     write a new show.action revision (write, full replacement,
                                       requires config:write)
  action check [<id>] [--show <id>]   re-resolve one action's (or every action's) stored target;
                                       exits 29 if any checked binding is broken (read)
  action invoke <id>                  invoke one stored action outside of a macro run (write,
                                       requires show:action:invoke)
  action delete --confirm <id>        tombstone this action (write); revision history preserved
                                       server-side
  show list                           enumerate show objects
  show get <id>                       show one show's full definition
  show set <id>                       write a new show revision (write, full replacement, except
                                       that an instance selection you do not name is carried
                                       forward rather than cleared)
  show revisions <id>                 list show revision history, newest first
  show participation                  read or change which FPP and which Resolume instances
                                       take part in a show
  show participation get <id>         print one show's selected instances, including whether
                                       a selection has ever been recorded
  show participation set <id>         change the selection alone, carrying the rest of the
                                       show forward (write, requires config:write)
  show delete --confirm <id>          tombstone this show (write); refused 409 while "show
                                       active" names it; never cascades to objects still
                                       naming this show id
  show active                         print the currently active show (404 if none set)
  show activate <id>                  make <id> the active show (write, full replacement)
  show mode                           print the installation-wide operating mode, program or
                                       show (ADR-033; needs only observation:read)
  show mode get                       same as bare "show mode" (explicit form)
  show mode set <program|show>        set the operating mode (write, requires config:write)
  show mode revisions                 list show.mode revision history, newest first
  surface list [--show <id>]          enumerate show.surface objects, optionally by show
  surface get <id>                    show one surface's full definition
  surface set <id>                    write a new surface revision (write, full replacement)
  surface revisions <id>              list surface revision history, newest first
  surface delete --confirm <id>       tombstone this surface (write); revision history stays
                                       readable via "surface revisions"
  cue list [--show <id>]              enumerate show.cue objects, optionally by show
  cue get <id>                        show one cue's full definition
  cue set <id>                        write a new cue revision (write, full replacement)
  cue revisions <id>                  list cue revision history, newest first
  cue delete --confirm <id>           tombstone this cue (write); revision history stays
                                       readable via "cue revisions"
  cue activate <id>                   fire this cue directly, on every node it resolves to
  playlist list [--show <id>]         enumerate show.playlist objects, optionally by show
  playlist get <id>                   show one playlist's full definition
  playlist set <id>                   write a new playlist revision (write, full replacement)
  playlist revisions <id>             list playlist revision history, newest first
  playlist move-to-newer-fpp <id>     preview, or with --confirm save, following FPP's newest playlist (write)
  playlist delete --confirm <id>      tombstone this playlist (write); revision history stays
                                       readable via "playlist revisions"
  media-playlist list [--show <id>]   enumerate media.playlist objects, optionally by show
  media-playlist get <id>             show one media playlist's full definition
  media-playlist set <id>             write a new media playlist revision (write, full replacement)
  media-playlist revisions <id>       list media playlist revision history, newest first
  media-playlist delete --confirm <id>
                                       tombstone this media playlist (write); revision history
                                       stays readable via "media-playlist revisions"
  night list                          enumerate night.session objects
  night get <id>                      show one night session's full definition
  night set <id>                      write a new night.session revision (write, full replacement)
  night revisions <id>                list night.session revision history, newest first
  night revision <id> <n>             show one past revision's full payload
  night delete --confirm <id>         tombstone this session (write); refused 409 while "night
                                       active" names it
  night active                        print the currently active night session (404 if none set)
  night activate <id>                 make <id> the active night session (write, full replacement)
  night deactivate                    clear the active night session back to unset (write)
  night status                        print the current night session lifecycle state (read)
  night prepare-site                  start preparing the site for tonight (write, requires night:command;
                                       a blocking safety rule can refuse this, see --override;
                                       --stop-fpp-playback also stops what FPP is playing)
  night readiness                     run readiness for the current preparation epoch (write,
                                       requires night:command; rejected with no open epoch)
  night preshow                       enter the configured pre-show presentation (write, requires
                                       night:command; requires the current preparation epoch)
  night start                         authorize the night session (write, requires night:command;
                                       requires a completed readiness result from the same epoch)
  night final-show                    close admission after one final complete show (write,
                                       requires night:command; accepted even while degraded)
  night fade-out                      fade the active presentation out and stop FPP (write,
                                       requires night:command; accepted even while degraded)
  night power-down                    close the session after playback and the fade have stopped
                                       (write, requires night:command; accepted even while degraded;
                                       --force skips the wait but not a blocking safety rule)
  night end-session                   PROVISIONAL: abandon the current session, reaching "stopped"
                                       without clearing its degraded record (write, requires
                                       night:command; the only lifecycle command accepted while
                                       degraded besides the three above)
  night resume-show                   after Stop holds the night, start the show playlist from its
                                       first song (write, requires night:command)
  emergency-stop stop                 stop playout immediately on every configured FPP instance
                                       (write, requires show:emergencystop:invoke)
  emergency-stop stop-power-down      stop playout immediately, then force the active night
                                       session's own standard graceful shutdown to start now (write)
  emergency-stop hard-stop arm        arm the hard stop: mint a single-use token, no effect on
                                       the show by itself (write)
  emergency-stop hard-stop fire       fire the hard stop using --arm-token from "arm": immediate stop,
                                       abandon the active night session with no wait (write; never
                                       chained with "arm" by one command; see cmd_emergency_stop.go)
  emergency-stop config get           show each level's own optional follow-up action list
  emergency-stop config set           write a new show.emergencystop revision from a JSON payload
                                       (write, full replacement, requires config:write)
  emergency-stop config revisions     list show.emergencystop revision history, newest first
  sitepower get                       show the shutdown sequences and power-on actions
  sitepower set                       write a new show.sitepower revision from a JSON payload
                                       (write, full replacement, requires config:write)
  sitepower revisions                 list show.sitepower revision history, newest first
  sitepower on                        System power on: run the power-on actions (test command,
                                       requires show:emergencystop:invoke)
  sitepower off                       System power off: run every shutdown sequence (test command,
                                       requires show:emergencystop:invoke)
  seqtest get --show <id>             show a show's sequence test list and whether it runs now
  seqtest set --show <id>             write a show's sequence test list from a JSON payload
                                       (write, full replacement, requires config:write)
  seqtest sequences                   list the sequence files the configured FPPs hold
  weather-delay start                 start a weather delay: nothing starts output until resumed
                                       (write, requires show:weatherdelay:invoke, no confirmation)
  weather-delay cancel-night          cancel the night for weather: the show will not resume
                                       (write, requires show:weatherdelay:invoke, no confirmation)
  weather-delay resume                resume from an active weather delay (write, requires
                                       show:weatherdelay:resume, a separate scope from start)
  weather-delay clear                 clear a cancelled night; does not restart the show (write,
                                       requires show:weatherdelay:resume)
  weather-delay status                report the current state and each plan node's own alert
                                       asset readiness
  weather-delay presign               mint a pre-signed start an outside system can hold and send
                                       to a node directly (write, requires config:write)
  weather-delay decision              answer the one pending automatic-trigger decision (write,
                                       requires show:weatherdelay:decide)
  weather-delay trigger               report an automatic trigger from an outside system (write,
                                       requires show:weatherdelay:decide, never resumes)
  resolume composition upload <path>   parse and store a Resolume composition file (write)
  resolume composition show            show the stored composition (requires config:write)
  resolume action list                 show the Resolume action vocabulary this coordinator supports
  resolume action launch-clip <id>            launch (connect) a clip and confirm by evidence (write)
  resolume action clear-layer <id>            clear (disconnect) a layer and confirm by evidence (write)
  resolume action launch-column <id>          launch (connect) a column and confirm by evidence (write)
  resolume action select-deck <id>            select a deck and confirm by evidence (write)
  resolume action blackout                    disconnect every tracked layer and confirm by evidence (write)
  resolume action set-layer-bypass <id> <bool>   set a layer's bypass and confirm by evidence (write)
  resolume action set-layer-master <id> <value>  set a layer's master level (write)
  resolume action fade-layer <layer> <percent>  fade a layer's master over OSC (write)
  resolume action launch-group-column --group <n> --deck <deck> <column>  launch a column in one layer group (write)
  resolume action clear-group <n>             clear every layer in a layer group (write)
  resolume instance list               show the configured resolume.instances configuration
                                       (requires config:write)
  resolume instance set --id --url     write a new resolume.instances revision naming exactly
                                       one instance (write, requires config:write)
  resolume instance remove [id]        delete the saved Resolume connection; refused while
                                       something stored still uses it (write, requires
                                       config:write)
  resolume recovery status             the auto-restore toggle, recovery record, and last
                                       restore report (read)
  resolume recovery enable             turn Arena crash-recovery auto-restore on (write,
                                       requires config:write)
  resolume recovery disable            turn Arena crash-recovery auto-restore off (write,
                                       requires config:write)
  resolume recovery restore            run the crash-recovery restore on demand (write,
                                       requires resolume:action)
  resolume recovery revisions          list the auto-restore toggle's revision history, newest
                                       first (requires config:write)
  assets list [--show <id>] [--node <id>] [--sequence <id>]
                           enumerate asset metadata
  assets get <assetId>    show one asset's full metadata
  assets delete --confirm <assetId>
                           remove one asset row (write, requires asset:write);
                           a hard delete, no revision history to preserve
  assets upload            stream a file into the asset store (write, requires
                           asset:write; --show --sequence --media-type
                           --target-kind [--target] --file)
  assets fetch <assetId> --out <path>
                           download one asset's bytes, verifying the content
                           hash before the file lands at --out
  assets manifest [--node <id>] [--require-ready]
                           what each node should hold for the active show,
                           versus what it actually holds (Track E seam E5)
  assets unused <nodeId>  which of this node's held assets no Cue in its
                           resolved catalog references
  assets remove <nodeId> <contentHash>
                           remove one asset from a node (write, requires
                           asset:write); refused (409) if a Cue still
                           references it
  assets resync <nodeId>  ask the coordinator to re-check this node now
                           (write, requires asset:write); accepted only
  assets settings get     show the active assets.settings configuration (Track G seam G-4,
                           ADR-039)
  assets settings set     write a new assets.settings revision; only the flags passed are
                           changed (write, requires config:write)
  cuecatalog get <nodeId>              one node's resolved Cue catalog (Track H seam H3)
  cuecatalog acknowledge <nodeId> <revision> -show <show> -generation <n>
                                        report which catalog revision this node holds (write,
                                        requires node:observe; NOT readiness)
  cuecatalog deploy <nodeId>           resolve this coordinator's current Cue catalog for
                                        <nodeId> and push it to the node (write, requires the
                                        cuecatalog:deploy scope, admin only)
  fallback list                        every FPP player's fallback program, and whether its
                                        plugin is running the show from it
  fallback show <fpp-instance-uuid>    one FPP player's fallback state in full
  fallback clear --confirm <fpp-instance-uuid>
                                        forget one player's stored fallback state (write,
                                        requires fpp:command)
  companion list                       every ShowMesh Companion, whether it is reporting, and
                                        what it says about its own computer
  companion show <companion-id>        one companion in full
  companion-reports list               files companions uploaded, such as Resolume crash
                                        reports, newest first
  companion-reports get <report-id>    print one uploaded report's content
  resolume status [id]                 show the configured Resolume instance's health, loaded
                                        composition, and every resolume.* observation
  render settings get                  show the active render.settings configuration (Track B,
                                        ADR-039; never 404s — reports the built-in default)
  render settings set                  write a new render.settings revision (write, full
                                        replacement, requires config:write)
  render settings revisions            list render.settings revision history, newest first
  render status <nodeId>               show per-surface render evidence for one node (exits 22
                                        if it has never published a render report at all)
  render apply <nodeId> <surfaceId> <sequenceId>
                                        dispatch render.surface.apply and confirm by evidence
                                        (write, requires render:command)
  render clear <nodeId> <surfaceId>    dispatch render.surface.clear and confirm by evidence
                                        (write, requires render:command)
  render restart <nodeId> <surfaceId>  dispatch render.pipeline.restart and confirm by evidence
                                        (write, requires render:command)
  render probe <nodeId> <surfaceId>    dispatch render.transport.probe and confirm by evidence
                                        (write, requires render:command)
  render transport <surfaceId>         read the most recently probed output-transport
                                        evidence already on file (read; never probes)
  audio settings get                   show the active audio.settings configuration (Track C,
                                        ADR-039; never 404s — reports the built-in default)
  audio settings set                   write a new audio.settings revision (write, full
                                        replacement, requires config:write)
  audio settings revisions             list audio.settings revision history, newest first
  audio node list                      enumerate audio.node objects (id is the node id)
  audio node get <nodeId>              show one node's audio placement
  audio node choices <nodeId>          show the program and LTC channels the node's own
                                        outputs offer
  audio node set <nodeId>              write a new audio.node revision (write, full
                                        replacement; refused unless the node has already
                                        advertised both routes, requires config:write)
  audio node revisions <nodeId>        list audio.node revision history, newest first
  audio node delete <nodeId>           list what deleting a node's audio settings changes;
                                       --confirm deletes them (write)
  audio session show [sessionId]        show a session's audio_session.* observations (read,
                                        open, no node scope); all sessions if id omitted
  audio session apply <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.apply (write, requires audio:command)
  audio session prepare <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.prepare (write, requires audio:command)
  audio session start <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.start (write, requires audio:command);
                                        --scheduled-at-ns starts at an instant on that node's media clock
  audio session aligned-start <sessionId> <nodeId>...
                                        prepare several nodes and start them all at ONE instant on the
                                        shared media clock (write, requires audio:command)
  audio session pause <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.pause (write, requires audio:command)
  audio session resume <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.resume (write, requires audio:command)
  audio session seek <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.seek (write, requires audio:command)
  audio session advance <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.advance (write, requires audio:command)
  audio session stop <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.stop (write, requires audio:command)
  audio session clear <nodeId> <sessionId> [params-json]
                                        dispatch audio.session.clear (write, requires audio:command)
  audio gain set <nodeId> <sessionId> [params-json]
                                        dispatch audio.gain.set (write, requires audio:command)
  audio gain fade <nodeId> <sessionId> [params-json]
                                        dispatch audio.gain.fade (write, requires audio:command)
  audio output mute <nodeId> <sessionId>
                                        dispatch audio.output.mute (write, requires audio:command)
  audio output unmute <nodeId> <sessionId>
                                        dispatch audio.output.unmute (write, requires audio:command)
  audio silence <nodeId>
                                        dispatch audio.node.silence: the unconditional
                                        per-node emergency stop (write, requires audio:command)
  audio test list <nodeId>              list the audio files a node holds and whether a test is
                                        allowed now (requires audio:command)
  audio test play <nodeId> <file>       play one held file on the node as a test
                                        (write, requires audio:command)
  audio test pause <nodeId>             pause the node's test (write, requires audio:command)
  audio test resume <nodeId>            resume the node's test (write, requires audio:command)
  audio test stop <nodeId>              stop the node's test (write, requires audio:command)
  audio ltc-test status <nodeId>        show whether a timecode test is running, whether one is
                                        allowed now and how long one lasts (requires audio:command)
  audio ltc-test start [--start-time HH:MM:SS:FF] [--frame-rate <rate>] <nodeId>
                                        send test timecode from the node (write, requires audio:command)
  audio ltc-test stop <nodeId>          stop the node's timecode test (write, requires audio:command)
  audio alignment-run start --node <id>
                                        start a long-run program-to-LTC drift recording
                                        (write, requires audio:command)
  audio alignment-run stop --node <id> --run <id>
                                        stop it (write, requires audio:command)
  audio alignment-run list --node <id>
                                        list a node's runs, newest first (requires observation:read)
  audio alignment-run get --node <id> --run <id>
                                        read one run's series and summary (requires observation:read)
  node-clock list                      enumerate node.clock objects (id is the node id)
  node-clock get <nodeId>              show one node's clock configuration
  node-clock set <nodeId>              write a new node.clock revision (write, full
                                        replacement, requires config:write)
  node-clock revisions <nodeId>        list node.clock revision history, newest first
  fppconnect settings get              show the active fppconnect.settings configuration
                                        (ADR-044; never 404s, reports the built-in default)
  fppconnect settings set              write a new fppconnect.settings revision (write,
                                        full replacement, requires config:write)
  fppconnect settings revisions        list fppconnect.settings revision history, newest first
  fppconnect status <node-id>          show one node's most recently pushed FPP Connect
                                        channel-range outcome: formatted, empty because no
                                        surface is configured, or dropped and why (read)
  fpp-mqtt get              show the fpp.mqtt configuration (broker, credentials, topic
                            prefix, host map); the password is never returned
  fpp-mqtt set              write a new fpp.mqtt revision, changing only the fields
                            named on the command line (write, requires config:write)
  mqtt-broker list          the MQTT brokers an MQTT action can use, built-in first (read)
  mqtt-broker get <id>      show one MQTT broker (read)
  mqtt-broker revisions <id>
                            list one broker's saved changes, newest first (read)
  mqtt-broker set <id> --url <url> [--username <name>] [--password-file <path>]
                            add or change a broker (write, requires config:write)
  mqtt-broker remove <id>   remove an unused broker (write, requires config:write)
  principal list                       list every principal (requires principal:read)
  principal create -name -kind -role [--password|--password-stdin]
                           create a principal (write, requires principal:write)
  principal delete --confirm <id>     delete a principal and its tokens (write)
  principal disable <id>              disable a principal (write; refused 409 if this
                                       is the last enabled administrator, ADR-039)
  principal enable <id>               enable a principal (write)
  principal reset-password [--password|--password-stdin] <id>
                           reset a principal's password (write)
  principal set-role <id> <role>      change a principal's role (write; refused 409 if
                                       this would leave no reachable administrator)
  token list <principalId>            list a principal's API tokens (requires principal:read)
  token issue [--label] [--expires] <principalId>
                           issue an API token (write; value shown exactly once)
  token revoke <principalId> <tokenId>
                           revoke an API token (write; refused 409 if this is the last
                           credential able to reach principal:write, ADR-039)
  system versions          every component's version, a warning per mismatch, and the newest release
  release settings get     show the newest-release check settings: on or off, and how often
  release settings set     change them (write); only the flags passed are changed
  release settings revisions
                           list every saved change, newest first
  events-mqtt get          show where events are published: on or off, broker and topic prefix
  events-mqtt set          change it (write); only the flags passed are changed
  events-mqtt revisions    list every saved change, newest first
  preview list             the preview gateway state and every dashboard tile with its key
  preview snapshot <key> -o <file.jpg>
                           save the latest frame of one tile
  preview gateway set --url <url> --token-file <path>
                           set the preview gateway (write, requires config:write)
  preview camera add <id> --name <name> --url-file <path>
                           add or change a camera; its address is read from a file (write)
  preview camera remove <id>
                           remove a camera and its stored address (write)
  preview ndi add <id> --ndi-name <name> [--label <label>] [--address <host:port>]
                           add or change an NDI source that discovery cannot reach (write)
  preview ndi remove <id>
                           remove an NDI source added by hand (write)
  preview layout move <key> --to <index>
                           move a tile to a position, counting from 0 (write)
  preview layout hide <key>
                           hide a tile from the dashboard (write)
  preview layout show <key>
                           show a hidden tile again (write)
  version                  show this CLI's and the coordinator's version and API negotiation
  help                     show this help

Global flags (place before any positional arguments):
  --server <url>    coordinator base URL (default http://localhost:8080,
                     or $SHOWMESH_SERVER)
  --token <token>   API bearer token: a token minted for a
                     principal by an admin (see "showmesh-coordinator
                     issue-token" on the coordinator host), sent as
                     "Authorization: Bearer <token>" and NEVER placed in a
                     URL or query string — the coordinator rejects any
                     request whose query string carries the token prefix
                     with 400 credential-in-url. Prefer $SHOWMESH_CTL_TOKEN
                     over this flag: a value passed on the command line is
                     visible to anyone on the same host who can read the
                     process table (ps, /proc), while an environment
                     variable is not. This is deliberately NOT
                     $SHOWMESH_API_TOKEN, an older shared-secret variable
                     this coordinator retired: a coordinator that still
                     sees that variable set refuses to start, so this CLI
                     uses a distinct name rather than colliding with a
                     variable an operator may still have exported for an
                     unrelated reason. Kind does not restrict credential
                     form: a human principal may mint a token and use it
                     here exactly as a machine principal would, and every
                     action taken this way is attributed to that human in
                     the audit log, not to a robot.
  --output text|json
                     output format (default text). json re-serializes this
                     CLI's OWN decoded structs, not the coordinator's raw
                     response bytes: the decoder tolerates unknown fields
                     by design (a newer coordinator will not break this
                     CLI), but that also means a field this build does not
                     know about is silently absent from --output json, not
                     merely unrendered as it would be in the text tables.
  --timeout <dur>   request timeout, e.g. 10s (default 10s; ignored by watch,
                     which is long-lived by design). Every "fpp <verb>"
                     write subcommand RAISES this to its own, larger
                     minimum (currently 35s) when given a smaller value:
                     the coordinator holds a dispatched command's response
                     open for its own confirmation deadline before
                     answering, so a shorter client budget could only ever
                     abort a healthy, still-working conversation and
                     report it as a transport failure. A too-small
                     --timeout on one of those subcommands prints a note
                     to stderr naming both values rather than silently
                     waiting longer than requested; see
                     "showmeshctl fpp <verb> --help". Every "macro"/"run"/
                     "action" subcommand RAISES --timeout to its OWN,
                     smaller minimum (currently 5s) on the same terms —
                     see "showmeshctl macro run --help" for why that floor
                     is much smaller than the fpp one (a macro run is
                     accepted asynchronously; nothing on this surface
                     holds a response open the way a dispatched fpp
                     command's confirmation wait does). --idle-timeout on
                     "macro run --follow"/"run show --follow" is a
                     SEPARATE, unrelated setting: it bounds how long that
                     follow loop goes without any update, never the
                     request budget for one HTTP call.

Run "showmeshctl <command> --help" for flags specific to one command.

Exit codes:
  0  success
  1  usage error (bad flags, bad arguments, unknown command)
  2  coordinator unreachable (connection refused, DNS failure, timeout)
  3  unauthorized (401: no valid credential was presented)
  4  API version incompatible (the coordinator does not serve a version
     this CLI supports)
  5  not found (404 from the coordinator)
  6  the coordinator returned some other error (see stderr for the
     RFC 9457 problem detail), OR (Step 9) "macro run"/"run show" read
     back a FINISHED run that did not report whether it completed or
     confirmed at all — this program never guesses at an outcome the
     coordinator's own response left out, and never reports it as either
     a success or as exit 9/12's specific, named failures
  7  forbidden (403: authenticated, but missing a required scope — see
     stderr for the scope name; distinct from 3, which means no credential
     authenticated at all)
  8  rate limited (429: the login concurrency bound was exceeded — see
     stderr for how long to wait before retrying)
  9  command unconfirmed. Two different sources share this one code on
     purpose: any "fpp <verb>" write subcommand (the request itself
     succeeded and the coordinator answered honestly that the command's
     effect was not confirmed by evidence), and (Step 9) "macro run"/
     "run show" reading back a FINISHED run whose completed=true but
     confirmed=false — every step dispatched and none aborted, but at
     least one produced no confirming evidence (an MQTT step that
     declares no expected response reports this on every correct run, by
     design). Never conflated with exit 6, which means the request itself
     failed; distinct from exit 15 below, which is a run that did NOT
     complete
  10 conflict (409: the request was valid, but this coordinator's current
     state makes it unsafe or meaningless to act on right now — a
     different playlist is playing and ifBusy=refuse, the evidence needed
     to decide that is not current, an idempotency key was reused against
     a different action/target/params, or (Step 9) a macro run's
     idempotency key was reused against a different macro/revision, or the
     same macro already has a run in flight; see stderr for the specific
     reason and remedy. Distinct from exit 6: the coordinator is healthy
     and answered correctly, it declined on purpose)
  11 action unconfirmable (a "resolume action <verb>" subcommand only:
     the action was dispatched, but its own effect could not be told
     apart from its state before dispatch, so the coordinator cannot say
     whether it did anything — never conflated with exit 0, which means
     the effect WAS observed, or exit 9, which means a deadline expired
     with no evidence either way)
  12 action failed (a "resolume action <verb>" subcommand only: dispatch
     was attempted and the attempt itself failed — distinct from exit 6,
     which means this program's own request to the coordinator failed;
     here the coordinator answered normally and reported, honestly, that
     its own attempt to reach Resolume did not work)
  13 action refused (a "resolume action <verb>" subcommand only: the
     coordinator answered "refused" — no HTTP request ever reached
     Resolume, see stderr for why. Distinct from exit 10: this is not an
     idempotency-key conflict, and minting a fresh key will not help)
  14 still watching (Step 9: "macro run --follow"/"run show --follow"
     stopped watching because its --idle-timeout elapsed with no run
     update at all — never because a total duration was exceeded. This is
     NOT a reported failure: the request itself succeeded and the run may
     still be in progress, or may already have finished: check with
     "showmeshctl run show <runId>". It is still a NON-ZERO exit, though:
     a shell "&&" chain, or a script running under "set -e", treats this
     exactly like any other failure and stops there — a caller that wants
     to keep going after "still watching" must check for 14 explicitly
     rather than relying on "&&"/"set -e" alone)
  15 macro run aborted (Step 9: a macro run reached its terminal state
     with completed=false — a step failed and the remainder was not
     dispatched, or a step's target was removed mid-run; see stderr/the
     run's own "reason" for which step and why. Distinct from exit 9,
     which this program still uses for a run that completed but did not
     confirm — "completed" and "confirmed" are two separate facts and
     this CLI's exit codes keep them separate too. A FINISHED run whose
     coordinator response did not even report completed/confirmed at all
     is neither of these: see exit 6)
  20 assets not ready ("assets manifest --require-ready" only: at least one
     node is not_ready — a fresh, complete inventory report is MISSING a
     named asset. "I checked, and it is missing.")
  21 assets unknown ("assets manifest --require-ready" only: at least one
     node is unknown, and none is not_ready — no report has ever arrived,
     the last one is stale, it said complete:false, or no active show is
     configured. "I cannot tell." Deliberately distinct from exit 20: a
     script that collapses "checked and missing" into "cannot tell", or the
     reverse, will either start a show it should not or block one it
     should not)
  22 render unavailable ("render status" only: this node has never
     published a render report at all — distinct from a node that HAS
     reported and is simply stale/unknown/failed, which prints normally
     and exits 0)
  23 render pipeline down ("render apply"/"render clear"/"render restart"
     only: the confirmation wait ended with DIRECT evidence the surface's
     pipeline is in its "failed" state — distinct from exit 9, which
     covers every other unconfirmed case, including a deadline that
     simply elapsed with no evidence either way)
  26 night session not ready (a "night <verb>" lifecycle command only: a
     precondition it needs is not yet met — no open preparation epoch, or
     no fresh readiness result from the CURRENT epoch; see stderr for the
     specific missing prerequisite)
  27 night command rejected by current state (a "night <verb>" lifecycle
     command only: the command's own closed state table refuses it from
     the session's current lifecycle state, not merely because it is
     early — e.g. start-night after the session has already reached
     end-of-night-resting)
  28 night session degraded (every "night <verb>" lifecycle command except
     fade-out, power-down, request-final-show, and end-session: the
     session is degraded after an ambiguous restart and requires
     "showmeshctl night end-session" followed by "prepare-site" before any
     further command can proceed)
`)
}

// globalFlags are the flags every subcommand accepts, per task spec §2.
type globalFlags struct {
	server  string
	token   string
	output  string
	timeout time.Duration
}

// outputText and outputJSON are the only values --output accepts.
const (
	outputText = "text"
	outputJSON = "json"
)

// newFlagSet builds a flag.FlagSet pre-registered with the global flags,
// shared by every subcommand so --server/--token/--output/--timeout behave
// identically everywhere. flag.ContinueOnError (rather than the default
// flag.ExitOnError) is required for this to be testable at all: the
// default calls os.Exit from inside Parse, which a unit test cannot
// observe or recover from.
func newFlagSet(name string, stderr io.Writer) (*flag.FlagSet, *globalFlags) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := &globalFlags{}
	fs.StringVar(&g.server, "server", envOr("SHOWMESH_SERVER", "http://localhost:8080"), "coordinator base URL")
	// SHOWMESH_CTL_TOKEN, deliberately not SHOWMESH_API_TOKEN: that name is
	// the ADR-021 shared secret ADR-024 decision 2 retired, and a
	// coordinator that still sees it set refuses to start by design. An
	// operator who exports SHOWMESH_API_TOKEN to use this CLI would
	// otherwise be unable to start a coordinator from the same shell, and
	// the resulting refusal names a migration that has nothing to do with
	// what they set. This flag intentionally does NOT fall back to the old
	// name — a fallback would recreate the exact collision this rename
	// exists to remove.
	fs.StringVar(&g.token, "token", os.Getenv("SHOWMESH_CTL_TOKEN"), "API bearer token")
	fs.StringVar(&g.output, "output", outputText, "output format: text|json")
	fs.DurationVar(&g.timeout, "timeout", 10*time.Second, "request timeout")
	return fs, g
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// flagParseExit turns a non-nil flag.FlagSet.Parse error into this
// program's exit code convention: -h/--help is success (flag.ErrHelp),
// anything else is a usage error. Parse itself has already written its
// message to stderr via fs.SetOutput, so callers do not print anything
// more. Every call site is of the form:
//
//	if err := fs.Parse(args); err != nil {
//	    return flagParseExit(err)
//	}
func flagParseExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	return exitUsage
}

// validateOutput rejects an --output value other than text/json as a
// usage error, before any request is attempted.
func validateOutput(g *globalFlags) error {
	if g.output != outputText && g.output != outputJSON {
		return newCLIError(exitUsage, "invalid --output value %q: must be text or json", g.output)
	}
	return nil
}

// newRequestClient builds the client used by every one-shot (non-watch)
// subcommand: an http.Client whose Timeout is the --timeout flag, so a
// hung coordinator cannot hang the CLI indefinitely.
func newRequestClient(g *globalFlags) (*client, error) {
	return newClient(g.server, g.token, &http.Client{Timeout: g.timeout})
}

// reportError writes err to stderr in a form appropriate to its type and
// returns the exit code to use. A *cliError already carries the right
// code; anything else (a bug in this program, not a modeled failure) is
// reported as exitAPIError so it is at least visible and non-zero.
func reportError(stderr io.Writer, cmdName string, err error) int {
	var ce *cliError
	if errors.As(err, &ce) {
		_, _ = fmt.Fprintf(stderr, "showmeshctl %s: %s\n", cmdName, ce.Error())
		return ce.code
	}
	_, _ = fmt.Fprintf(stderr, "showmeshctl %s: %v\n", cmdName, err)
	return exitAPIError
}
