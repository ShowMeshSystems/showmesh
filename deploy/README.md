# ShowMesh coordinator appliance bundle

Docker Compose bundle for the coordinator and its Mosquitto broker (ADR-008), suitable for the appliance deployment described in ARCHITECTURE.md section 10.1. Node agents are not part of this bundle; they run natively on media-node hosts (section 10.2).

## Bring the stack up

```sh
cd deploy
cp .env.example .env   # edit as needed, especially before exposing beyond an isolated show VLAN
./mosquitto/generate-credentials.sh   # REQUIRED, once, before the first `up` — see below
make -C .. deploy-up
```

This builds the coordinator image from the repo root Dockerfile, the Operator UI image from `../ui/Dockerfile`, and starts both alongside the bundled Mosquitto broker. Check status with `docker compose ps` and `curl -fsS localhost:8080/healthz`.

`make -C .. deploy-up` (and `make -C .. deploy-build`, if you only want the image without starting the stack) pass this repository's own `VERSION`/`COMMIT`/`BUILD_DATE` — the same values `make build` stamps into the native binaries — as the coordinator image's build args, so `curl -fsS localhost:8080/version` and the coordinator's own startup log report the commit actually running. Running `docker compose up -d --build` directly instead, bypassing those make targets, now **refuses to start**: `docker-compose.yml` requires all three variables and names `make deploy-up`/`make deploy-build` in the error, because a deployed coordinator that cannot say which commit it is running is not a safe default to fall back to.

The `generate-credentials.sh` step is not optional: the bundled Mosquitto now requires authentication (`allow_anonymous false`), and it will not start with a usable password file until that script has run at least once. If you skip it, `docker compose ps` will show the `mosquitto` service crash-looping and its own log will say plainly why (`Error: /mosquitto/config/passwd is not a file.`) — run the script and `make -C .. deploy-up` again.

## MQTT broker credentials (ADR-024)

**This changed from earlier releases, and it changes what an existing deployment must do before upgrading.** The bundled Mosquitto used to accept anonymous connections (`allow_anonymous true`); it now requires a credential and enforces an access-control list, per [ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md) decision 10.

**What breaks on upgrade, stated plainly, because this record claims to know what it breaks:**

- **The bundled broker's own container healthcheck**, which used to run an unauthenticated `mosquitto_sub` against `$SYS/#`. It now needs a credential (see below); an upgraded deployment that has not run `generate-credentials.sh` will see the `mosquitto` service report unhealthy, or fail to start at all if the password file does not exist yet.
- **Every ShowMesh agent**, which used to connect anonymously. Each one now needs its own broker credential (`./mosquitto/add-agent-credential.sh <node-id>`, run once per node) and `SHOWMESH_MQTT_USERNAME`/`SHOWMESH_MQTT_PASSWORD` set in that node's own agent configuration — not in this bundle's `.env`, since agents run natively on media-node hosts, not in this Compose bundle. An agent with no credential, or the wrong one, does **not** exit: it keeps running and keeps retrying, exactly as it already did for an unreachable broker, but now logs a distinct `mqtt broker rejected connection: not authorized` message instead of the generic "will retry" line, and appears in the coordinator's inventory as control-plane offline, not as a crashed process.
- **FPP's own MQTT output**, if you followed [ADR-008](../docs/decisions/ADR-008-mqtt-control-plane.md)'s recommendation to point FPP at this same broker rather than running a second one. FPP needs the dedicated `fpp` publisher-role credential this script also generates (printed once — see below), set in FPP's own MQTT configuration (System Configuration → MQTT in FPP's UI), or its status output silently stops arriving at this broker the moment anonymous access closes.

**How credentials are generated, and why never by hand-editing a file in this repository:** run, once, before the first `docker compose up`:

```sh
./mosquitto/generate-credentials.sh
```

It creates `mosquitto/passwd` (gitignored in this repository's `.gitignore`, and hashed with PBKDF2-SHA512 by Mosquitto 2.0's own `mosquitto_passwd`, using the exact `eclipse-mosquitto` image version this bundle runs) with three fixed roles this bundle itself needs: `coordinator` and `healthcheck`, whose freshly generated passwords it writes directly into `deploy/.env` for you, and `fpp` (the publisher role above), whose password it prints once to the terminal for you to copy into FPP's own configuration. It is idempotent: it is safe to run again and never rotates an existing password. It never authors a credential into anything checked into version control: a password file committed to the repository would be identical in every ShowMesh installation, which is precisely the failure [ADR-021](../docs/decisions/ADR-021-read-api-authentication-posture.md) named when it rejected a mandatory shared secret with no distribution mechanism, and which [ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md) decision 10 repeats for the broker specifically.

On every run it also rebuilds the gitignored `mosquitto/acl.generated.conf` from the committed fixed-role base (`mosquitto/acl.conf`) and the existing password-file usernames. That migration is intentional: older bundles used a Mosquitto `pattern` grant for agents, but Mosquitto applies a pattern to every authenticated user, including `coordinator`, `fpp`, and `healthcheck`. The generated file has a separate explicit block for every agent and no pattern grants, so those fixed users receive only their documented role permissions. If an existing password file contains a non-fixed username that is not a valid ShowMesh node ID, the script stops before replacing the generated ACL and names the entry to repair; it will not guess whether that account was intended as an agent.

**Each ShowMesh agent (node) needs its own credential**, provisioned individually as that node is set up:

```sh
./mosquitto/add-agent-credential.sh <node-id>
```

`<node-id>` must be the exact node id that node's agent will present as `SHOWMESH_NODE_ID` — the script enforces the same character rule `pkg/mqttproto` validates a node id against (lowercase letters, digits, and internal hyphens only) before ever writing to the password file, because the broker username being provisioned is what the ACL's per-agent rules trust to equal the node's own id (see `mosquitto/acl.conf`'s header comment for exactly why that matters and what goes wrong if it is not enforced). The printed password is shown once; set it as that node's own `SHOWMESH_MQTT_USERNAME`/`SHOWMESH_MQTT_PASSWORD` (not in this bundle's `.env` — see "The full picture" below).

**Access control**, not just authentication: `mosquitto/acl.conf` is the committed base for fixed roles, and the generated effective file adds a separate explicit block for each agent. Each agent may publish only to its own hello/lwt/observed/result topics (explicitly **excluding** its own `cmd` topic) and subscribe only to its own `cmd` topic; only the coordinator may publish to any node's `cmd` topic; the `fpp` role is confined to FPP's own status topics (`falcon/player/#` by default) with no access to any `showmesh/` topic at all; the coordinator additionally READS those same FPP status topics, which is what the `fpp.mqtt` collector needs and without which it subscribes and silently receives nothing; the `integration` role, which the coordinator creates for itself at startup, may read and write `showmesh-actions/#` only and carries MQTT actions sent to the built-in broker; the optional `observer` role is read-only everywhere and is never created by default; and the `healthcheck` principal can only read `$SYS`. Agent node IDs `coordinator`, `fpp`, `healthcheck`, `observer`, and `integration` are reserved and rejected by the provisioning script, because they name these fixed roles.

**Upgrade sequence for a running older bundle:** older tooling allowed node IDs named `coordinator`, `fpp`, `healthcheck`, `observer`, or `integration`, even though those usernames also carried the fixed-role grants. The password file cannot reveal which meaning an operator intended, so migration deliberately refuses to guess. First confirm those entries are the bundle's fixed roles and rename any legacy agent using one of those node IDs. If a node still uses the `integration` login when the coordinator starts, the coordinator leaves that password alone, both access list renderers keep the node's existing topic block, and the coordinator does not offer the built-in broker for MQTT actions; enroll the node under another ID and remove the `integration` line from `mosquitto/passwd`, and the coordinator creates its own login within about a minute. Then run `./mosquitto/generate-credentials.sh --migrate-existing`; it preserves the passwords, renders explicit agent blocks for every other valid username, and writes a private migration marker distinct from the generated ACL itself. An empty or manually copied ACL file is therefore not mistaken for acknowledgement. Finally run `docker compose up -d --force-recreate mosquitto` once, because an older container bind-mounts the former single ACL path and cannot see the generated file. Future plain `generate-credentials.sh` and `add-agent-credential.sh` runs rebuild the ACL atomically and HUP a current directory-mounted Compose broker automatically; if the broker is not running, the next start reads the generated file.

**Outside brokers that restrict client IDs:** the coordinator connects to each broker in Settings, MQTT brokers as `<coordinator client ID>-integration-<broker ID>`, where the coordinator client ID is `SHOWMESH_MQTT_CLIENT_ID` (default `showmesh-coordinator`). Each time that broker's settings change it reconnects with a numbered ID ending in `_2`, then `_3`, and so on until the coordinator restarts. For a broker `home-assistant`, allow `showmesh-coordinator-integration-home-assistant` and the same ID followed by `_` and a number.

**What "revocable" does and does not mean here — two limits, stated so an upgrade does not surprise you at showtime:**

- Mosquitto re-reads `passwd` and `acl.generated.conf` on `SIGHUP`. Removing a login drops the connected node after the reload and refuses its reconnect (observed on `eclipse-mosquitto:2.0.22`). The provisioning script reloads a current Compose broker after it atomically rebuilds the generated file. Rotating a compromised agent's password takes effect only when that agent's connection actually drops and it reconnects, or when the broker itself restarts (which flips every node's control-plane state to offline at once, so use it deliberately).
- Every credential this bundle provisions is a **hand-provisioned, permanent-in-practice** credential, not a rotating one. A node agent's credential lives in that node's own configuration on a controller that may be mounted in a yard; rotating it means editing that node's config and restarting its agent, which for a physically deployed node means a visit. Node enrollment (below) is the way to rotate a node's credentials without editing files by hand: a re-enrollment code replaces both.

**Residual exposure, recorded rather than glossed over:** the ACL bounds what a compromised *agent* credential can do (a stolen node, per ADR-024 decision 10's own reasoning: "a node is a Pi in a weatherproof box in a front yard, physically reachable by anyone walking past"). It does not defend against a compromised *coordinator* broker credential: anyone holding it can publish a forged command to any node's `cmd` topic, and an agent has no way to tell. Message-level command authentication would close that and is deliberately not built here (see ADR-024's own consequences and alternatives sections). If FPP's own broker credential — whether on this bundle's broker or, as in the reference installation, a separate home-automation broker — is ever a shared, general-purpose account with publish rights rather than a dedicated read-only or FPP-scoped one, that account is a larger command-authority exposure than anything this ACL restricts; see ADR-024 decision 10's own closing paragraphs.

## Node enrollment (ADR-055)

A node can get its broker login and API token from the coordinator instead of from `add-agent-credential.sh`. An administrator mints a one-time code:

```sh
showmeshctl node enroll <node-id>            # add --reenroll to replace an enrolled node's credentials
showmeshctl node enrollments                 # list codes; "node enrollments cancel <id>" cancels one
```

The node's installer sends the code to `POST /api/v1/node-enrollments/redeem` and writes what comes back into `/etc/showmesh/agent.env`. On the built-in broker the coordinator writes the node's entry into `mosquitto/passwd` and rebuilds `mosquitto/acl.generated.conf` by the same rules as `generate-credentials.sh`. Both scripts keep working alongside enrollment. Once the directory has the owner and mode layout below, run `generate-credentials.sh` and `add-agent-credential.sh` with `sudo`, because they write into a directory the coordinator's user owns. The first run of `generate-credentials.sh` creates `passwd` with mode `0600`, which Mosquitto cannot read, so apply the layout after that run. A later run of either script leaves an existing `passwd` at its owner and mode.

A redeem is refused for a minute after 5 wrong or used codes from one address. 30 failed redeems within an hour, from any address, pause every enrollment until that hour has passed.

`docker-compose.yml` mounts `./mosquitto` into the coordinator read-write at `/showmesh/broker-config` and sets `SHOWMESH_BROKER_CONFIG_DIR` to that path. The `mosquitto` service runs `mosquitto/run-with-reload.sh`, which reloads the broker within two seconds of either file changing, so a new node connects without a broker restart.

**Owner and mode.** The coordinator image runs as uid 65532 and Mosquitto 2.0.22 runs as uid and gid 1883. Mosquitto cannot read a `root:root 0600` password file. Set the directory and the two generated files up like this, once:

| Path | Owner:group | Mode |
| --- | --- | --- |
| `mosquitto/` | `65532:1883` | `2755` (setgid, so new files get group 1883) |
| `mosquitto/passwd` | `65532:1883` | `0640` |
| `mosquitto/acl.generated.conf` | `65532:1883` | `0644` |

```sh
sudo chown 65532:1883 mosquitto mosquitto/passwd mosquitto/acl.generated.conf
sudo chmod 2755 mosquitto
sudo chmod 0640 mosquitto/passwd
sudo chmod 0644 mosquitto/acl.generated.conf
```

The coordinator writes each file to a temporary file in the same directory, sets mode `0640` or `0644` explicitly, and renames it into place, so the group comes from the setgid directory. Mosquitto 2.0.22 logs "owner is not mosquitto" and "world readable" warnings for these files and loads them anyway. If the directory is not set up, or `generate-credentials.sh` has not run, `showmeshctl node enroll` is refused with a message naming what to fix.

**External broker.** Set `SHOWMESH_BROKER_MODE=external` and the coordinator writes no broker files. Every enrolled node receives `SHOWMESH_NODE_MQTT_USERNAME` and `SHOWMESH_NODE_MQTT_PASSWORD`, or empty strings when they are unset. On such a broker any client that can reach it can command every node; the per-node access list above does not apply.

**Addresses a node is told.** The broker address is `SHOWMESH_NODE_BROKER_URL` when set, otherwise `tcp://<the host the node reached the coordinator on>:1883`. The coordinator address is `SHOWMESH_PUBLIC_URL` when set, otherwise the address the node used.

## The control API

The coordinator serves a versioned, public API at `/api/v1` on the same HTTP port as the health endpoints, with a Server-Sent Events change stream at `/api/v1/stream`. Reads are open by default; every write requires an authenticated principal holding the named scope ([ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md)), and write endpoints have existed since Step 7 (2026-08-12). It is a documented contract designed to be used without any browser ([ADR-014](../docs/decisions/ADR-014-operator-ui-is-an-api-client.md), [ADR-020](../docs/decisions/ADR-020-control-api-shape-and-change-stream.md)), so a CLI, a script, or an automation system is a first-class client:

```sh
curl -s  localhost:8080/api/v1/nodes | jq
curl -s  localhost:8080/api/v1/fpp   | jq
curl -N  localhost:8080/api/v1/stream        # watch changes as they happen
```

`showmeshctl`, built from this repository, is the same thing with readable output: `showmeshctl nodes`, `showmeshctl fpp`, `showmeshctl events`, `showmeshctl watch`. The machine-readable contract is `api/openapi.yaml`.

Everything the API reports carries provenance and freshness, and absent evidence is stated rather than omitted ([ADR-011](../docs/decisions/ADR-011-context-aware-observability.md)). A field you cannot see a value for will tell you whether it was never collected, whether collection failed, whether the source does not support it, or whether the value has gone stale. Two of those states are worth knowing about specifically:

- `unknown_age` means a value exists but its observation time genuinely is not known, which happens when the coordinator learns something from a retained MQTT message after a restart. It is never treated as fresh.
- A node reported as `controlPlane.state: offline` has lost its **control-plane connection**. It does not mean the node is dead or the show has stopped: a running show survives coordinator loss and broker loss by design.

### Security posture, stated plainly

**By default the read API is open to anyone who can reach this port**, and the coordinator logs a warning saying so at startup. Setting `SHOWMESH_API_CLOSE_READS=true` in `.env` closes it, requiring an authenticated principal. Writes always require one and cannot be opened.

**Upgrading: remove `SHOWMESH_API_TOKEN` from your environment before you start this release.** [ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md) retired it, and a coordinator that still sees it set **refuses to start**, naming the migration in the error. That is deliberate and it is the most operator-visible hazard in this upgrade: ignoring the variable would silently reopen a read API you had deliberately closed, on nothing more than a container tag change. Set `SHOWMESH_API_CLOSE_READS=true` instead, then create your first administrator from the one-time bootstrap code the coordinator writes to its data volume (`POST /api/v1/bootstrap`, or `showmesh-coordinator bootstrap` against the volume). Machine credentials for `showmeshctl` and automation come from `showmesh-coordinator issue-token`.

**`POST /api/v1/bootstrap` and `POST /api/v1/session` require a `Sec-Fetch-Site: same-origin` request header and refuse the request without it**, which closes cross-site forgery against the two endpoints that create or mint a credential ([ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md) decision 6). A browser sends that header by itself, so the Operator UI needs nothing; a script does not, so a `curl` call must pass it:

```bash
curl -sS -X POST http://localhost:8080/api/v1/bootstrap \
  -H 'Content-Type: application/json' \
  -H 'Sec-Fetch-Site: same-origin' \
  -d '{"code":"<the code from the data volume>","name":"admin","password":"..."}'
```

Two consequences worth knowing before you hit them. A browser that sends no `Sec-Fetch-Site` at all, which means Safari before 16.4, cannot sign in; that device was already unable to perform any authenticated write and its path is pasting a machine token. And this is a **deliberate compatibility break** against a v1 endpoint that shipped without the requirement, recorded as [ADR-020](../docs/decisions/ADR-020-control-api-shape-and-change-stream.md) decision 8's one exception: if you have a script that logged in before this release, it needs the header added and nothing else.

What replaced `SHOWMESH_API_TOKEN` is not another shared secret. [ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md) gives this coordinator real principals with roles and audit attribution, in two credential forms, a browser session and an API token. Roles are named scope bundles, which satisfies ARCHITECTURE section 10.4 for **which action** a principal may perform and explicitly **not** for which target: any principal holding a scope holds it everywhere. **The show VLAN remains the actual security boundary**, and ShowMesh terminates no TLS ([ADR-022](../docs/decisions/ADR-022-operator-ui-serves-the-api-same-origin.md)), so the session cookie is readable on the wire without a TLS proxy in front.

*This paragraph is narrower than it used to be, and on purpose.* Earlier revisions of this document also named the bundled Mosquitto's anonymous access as "the larger exposure of the two". That is no longer accurate: the bundled broker now requires authentication and enforces an access-control list ([ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md) decision 10) — see "MQTT broker credentials" above for what that means and what it does not close (a compromised *coordinator* broker credential can still forge a command to any node; that residual exposure is recorded there, not solved here).

**This release has write operations, and until Step 7 it did not.** Three of them: the FPP endpoint configuration surface (`config:write`), node discovery and declaration (`config:write`), and one native FPP lifecycle command, Stop Now (`fpp:command`). The first two change only this coordinator's own store. The third leaves this machine: it dispatches FPP's own command to a configured FPP host and then waits for evidence that observed state actually moved, because [ADR-003](../docs/decisions/ADR-003-desired-and-observed-state.md) does not accept an HTTP `200` as success.

Every one of them requires an authenticated principal holding the named scope. Reads stay open by default ([ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md) decision 2), so a credential problem never costs you sight of the show; set `SHOWMESH_API_CLOSE_READS=true` to require a principal for reads too.

Two things follow that an operator should know before pointing this at a display. A coordinator restart is required before an endpoint configuration change takes effect. This coordinator does not hot-reload configuration, and the API response and the UI both say so at the point of use. And ShowMesh still never becomes a second scheduler ([ADR-001](../docs/decisions/ADR-001-fpp-is-authoritative.md)): there is exactly one command here, it is FPP's own, and nothing in this release starts, schedules, or sequences anything.

## The Operator UI

The `ui` service is a separate container built from `../ui/Dockerfile`: a static TypeScript SPA served by nginx, which also proxies `/api/*` to the coordinator so the browser sees one origin ([ADR-014](../docs/decisions/ADR-014-operator-ui-is-an-api-client.md), [ADR-015](../docs/decisions/ADR-015-typescript-spa-frontend.md), [ADR-022](../docs/decisions/ADR-022-operator-ui-serves-the-api-same-origin.md)). Point a browser at:

```
http://localhost:8081
```

(the published host port; override with `SHOWMESH_UI_PORT` in `.env`.)

**The browser talks only to this container**, never to the coordinator's own port directly. The UI container forwards every `/api/*` request through unchanged and forwards responses back unchanged; it performs no aggregation, retry, rewriting, or caching of API responses ([ADR-022](../docs/decisions/ADR-022-operator-ui-serves-the-api-same-origin.md)). The browser signs in against the coordinator and holds an `HttpOnly` session cookie the coordinator mints, which this proxy forwards along with `Set-Cookie` unchanged. **The UI container is deliberately never given a credential of its own** and cannot be configured with one, because a proxy that held one would make reaching the UI equivalent to reaching the API ([ADR-022](../docs/decisions/ADR-022-operator-ui-serves-the-api-same-origin.md) decision 2). A pasted machine token remains available as a break-glass path when the session path is broken. Do not add `proxy_cookie_path` or `proxy_cookie_domain` to `nginx.conf`: either one breaks sign-in in a way that presents as a session that does not stick.

**ShowMesh terminates no TLS**, in this container or the coordinator's. A deployment that needs TLS puts a reverse proxy of its own in front of the `ui` service; nothing here does it.

This container is a client, not a dependency: the coordinator, the broker, and any running show are unaffected by the `ui` service being stopped, restarted, rebuilt, or removed from `docker-compose.yml` entirely. There is no `depends_on` between them in either direction, and its healthcheck never contacts the coordinator — a coordinator outage shows up as the *application* reporting disconnected, not as this container reporting unhealthy.

## Bridging to a Home Assistant broker

When Home Assistant runs its own MQTT broker, the bundled broker can bridge to it so FPP's `falcon/player/#` topics flow both ways: Home Assistant sees every FPP topic, including FPP's `homeassistant/` discovery announcements, and the commands and `set/` requests Home Assistant publishes reach FPP. The bridge also carries `showmesh-actions/#` both ways, so an MQTT action on the `built-in` broker reaches Home Assistant and Home Assistant's reply reaches the action. A bridge set up before this line existed needs the script run again to pick it up. The FPP login in `mosquitto/acl.conf` may publish anywhere under `falcon/player/` and `homeassistant/` and subscribe to any topic, so nothing FPP sends is held back. No second client or credential is needed on the ShowMesh side.

On a coordinator installed with `showmesh-install`, set it up with the installer's `--home-assistant` options (see `deploy/install/README.md`). On a hand-run Compose bundle, run the script the installer uses:

```sh
sudo ./mosquitto/add-home-assistant-bridge.sh --host <home-assistant> --user <login> --password-file <file>
```

The login is one you create on the Home Assistant broker for this bridge. The script writes `mosquitto/conf.d/home-assistant-bridge.conf`, readable only by the broker, restarts the broker container (nodes show offline for a few seconds and reconnect on their own), and reports whether the bridge connected. Add `--share-showmesh` to also mirror `showmesh/#` to Home Assistant read-only. `--remove` takes the bridge down. The built-in broker keeps serving the show when the Home Assistant broker is unreachable; the bridge reconnects on its own.

The shipped `mosquitto.conf` loads every `*.conf` file in `mosquitto/conf.d`, and an installer upgrade keeps that directory, so the bridge survives upgrades.

## Using an external broker

If you already run Mosquitto (or another MQTT broker) elsewhere on the show network, point the coordinator at it instead of the bundled one:

1. Set `SHOWMESH_MQTT_BROKER=tcp://<host>:<port>` in `.env`.
2. Set `SHOWMESH_BROKER_MODE=external` in `.env`. Without it the coordinator tries to manage logins in the bundled broker's files, and Settings, MQTT brokers shows a notice that it cannot. On a bundle that is already running, `docker compose up -d` applies the change.
3. Remove or comment out the `mosquitto` service and its `depends_on` reference in `docker-compose.yml`, and drop the `mosquitto-data`/`mosquitto-log` volumes if unused.

## Where data lives

The coordinator's SQLite database (ADR-009) and other runtime state live in the named volume `showmesh-data`, mounted at `/var/lib/showmesh` inside the container. The bundled broker's persistence and logs live in `mosquitto-data` and `mosquitto-log`. Named volumes are used instead of bind mounts so ownership and filesystem semantics stay consistent across host platforms.

This volume is credential-bearing and must be treated as sensitive: alongside principal password hashes and token digests, it now also holds the `fpp.mqtt` configuration kind's broker password in the clear, in its own file (`fpp-mqtt-broker-password.txt`) rather than in the SQLite database — ADR-039 decision 7 keeps a rotatable secret out of SQLite's immutable configuration-revision history, but the value still has to live somewhere the coordinator can read it back to authenticate to the broker, and that somewhere is this volume. Back it up and restore it with the same care as any other credential store.

## Backup

Compose prefixes every volume name with the project name (the directory name by default, `deploy` if you brought the stack up as shown above, or whatever you pass via `-p`/`COMPOSE_PROJECT_NAME`). The named volume is therefore not literally `showmesh-data` on disk; running a backup command against that literal name silently creates a brand-new, empty volume and writes an empty tarball with exit code 0, so always discover the real name first:

```sh
docker volume ls --filter name=showmesh-data
```

That prints the actual volume, typically `deploy_showmesh-data` for the default project name. Named volumes back up with a plain volume copy; no database needs to be quiesced beyond SQLite's own WAL consistency:

```sh
docker run --rm -v deploy_showmesh-data:/data -v "$(pwd)":/backup alpine \
  tar czf /backup/showmesh-data-$(date +%Y%m%d).tar.gz -C /data .
```

Replace `deploy_showmesh-data` with whatever `docker volume ls` actually printed if you used a different project name. Confirm the tarball is non-empty and contains what you expect (`tar tzf backup.tar.gz`) before trusting it as a disaster-recovery artifact; an empty tarball with exit code 0 gives no other signal that the volume name was wrong.

Restore by extracting the same tarball back into the same real volume name before starting the coordinator, for example:

```sh
docker run --rm -v deploy_showmesh-data:/data -v "$(pwd)":/backup alpine \
  sh -c "cd /data && tar xzf /backup/showmesh-data-YYYYMMDD.tar.gz"
```

**After any restore, invalidate every session:**

```sh
docker compose exec coordinator showmesh-coordinator invalidate-all-sessions -yes
```

This is not optional and it is not automatic. Session validity is bounded by a per-principal generation counter that lives **inside** the database, so restoring a backup rolls the counter back along with everything else and every session revoked after that backup point comes back to life. Verified during Step 6: a session killed by a password change authenticated again as `admin` after the data directory was restored from an earlier copy. Auto-detecting a restore from inside the restored database is structurally impossible for the same reason, which is why this is an operator step ([ADR-024](../docs/decisions/ADR-024-identity-authorization-and-audit.md) decision 5).

Prefer the coordinator's own YAML export (ADR-009) for reviewable, secret-free configuration backups; the volume copy above is the full-fidelity disaster-recovery path.

## Upgrade and rollback

Building from source, as `docker-compose.yml` does by default, means `SHOWMESH_VERSION` only stamps the build's `-ldflags` version string; it does not select what gets built. `SHOWMESH_COMMIT` and `SHOWMESH_BUILD_DATE` are not meant to be set by hand at all: `make deploy-build`/`make deploy-up` (see Bring the stack up, above) derive them from the checked-out git ref automatically. Concretely, on the from-source path, "upgrading" or "rolling back" means checking out the corresponding git ref and rebuilding:

```sh
git checkout <ref>          # the version you want running
make deploy-up
```

The named data volume persists across this untouched. SQLite schema migrations in ADR-009 are forward-only and refuse to downgrade, so rolling back to an older git ref against a database that a newer ref has already migrated forward is not supported without restoring a pre-upgrade volume backup (see Backup, above).

Do not set `SHOWMESH_VERSION` expecting it to select which code runs; it only labels whatever is in the working tree at build time, and `/version` will report that label even if it does not match the tree. `/version`'s `commit` field is not a label: `make deploy-build`/`make deploy-up` set it to the actual checked-out git ref, so it always matches the tree that was built.

**Published images**, once a release tag has been pushed, are the alternative to the from-source path above: see "Running from published images" below. Rolling forward or back with published images is a pure image-tag change (set `SHOWMESH_RELEASE_VERSION` to the desired tag and re-run), still subject to the same forward-only migration constraint above.

## Running from published images

`.github/workflows/release.yml` publishes three images to GHCR on every pushed `v<VERSION>` release tag: `ghcr.io/showmeshsystems/showmesh-coordinator`, `ghcr.io/showmeshsystems/showmesh-ui` and `ghcr.io/showmeshsystems/showmesh-preview-gateway`, each tagged with the bare version (for example `0.1.0`) and the full commit SHA. See [`docs/RELEASING.md`](../docs/RELEASING.md) for what a release tag produces in full, including the node agent packages.

To run the bundle from a published version instead of building from source, add the `docker-compose.published.yml` override, which replaces each service's `build:` with the matching `image:` (the preview gateway runs only with `--profile preview`):

```sh
make -C .. deploy-up-published SHOWMESH_RELEASE_VERSION=0.1.0
```

or directly with Compose:

```sh
SHOWMESH_RELEASE_VERSION=0.1.0 SHOWMESH_VERSION=unused SHOWMESH_COMMIT=unused SHOWMESH_BUILD_DATE=unused \
  docker compose -f docker-compose.yml -f docker-compose.published.yml up -d
```

The three `unused` values are needed only because Compose validates each `-f` file's own required variables before merging them; the override's `build: !reset null` then drops the base file's build args from the merged configuration entirely, so nothing is ever built and those three values are never read. `docker-compose.yml` itself is unchanged and still builds from source by default; `make deploy-build` and `make deploy-up` keep working exactly as before.

## Preparing for an offline install

ADR-012 requires the stack to start and run with no internet access once images are present, and [ADR-015](../docs/decisions/ADR-015-typescript-spa-frontend.md) extends the same requirement to the Operator UI: no CDN fonts, scripts, or stylesheets fetched at runtime, everything shipped in the image. Neither the bring-up path in this document (`make -C .. deploy-up`) nor the UI build is offline-capable *as written*, though: the coordinator build needs the Go module proxy, the UI build needs the npm registry (`npm ci` in `../ui/Dockerfile`), and the backup commands above pull the `alpine` image. Genuinely offline installation is possible today only by preparing the bundle on a connected machine first:

```sh
# On a connected machine:
make -C .. docker-build IMAGE=showmesh-coordinator UI_IMAGE=showmesh-operator-ui VERSION=offline
docker save showmesh-coordinator:offline showmesh-operator-ui:offline eclipse-mosquitto:2.0.22 -o showmesh-bundle.tar

# Transfer showmesh-bundle.tar to the offline host, then:
docker load -i showmesh-bundle.tar
```

Then, on the offline host, edit `docker-compose.yml` to comment out `build:` and set `image: showmesh-coordinator:offline` for the coordinator service and `image: showmesh-operator-ui:offline` for the `ui` service (or tags of your choosing), and run `docker compose up -d`, which only needs the images already loaded, not a build. This is a manual, unpublished-image workaround, not a polished tag-pull workflow; expect to redo it for every version until published images exist. Runtime operation of the built UI image genuinely needs no network access — it is the *build* step that does, and only on a connected machine.
