# ADR-070: Companions report their status every few seconds

Status: Proposed
Date: 2026-12-24
Extends: [ADR-059](ADR-059-companions-report-to-the-coordinator-with-a-companion-token.md)

## Context

ADR-059 gave a ShowMesh Companion an account with the `companion` role and one
use for it, uploading crash reports. The coordinator still cannot tell whether
a companion is running, armed, watching Resolume or receiving timecode. The
companion cannot tell whether the timecode it reads has the right rate: the
show's rate is in `audio.settings`, which needs `config:write`, and a
companion must not hold that.

## Decision

1. **`POST /api/v1/companion-status` carries one versioned status, and `GET`
   on the same path lists every companion.** A status is one latest value, not
   a file, so it does not belong under `/companion-reports`. The POST uses
   `companion:report`: the role exists for the companion's own reports, and a
   second scope would always be granted with the first. The GET is an
   observation read.

2. **The body has a schema version, the companion ID used for crash reports, a
   display name, a version, capabilities, and three separate facts:** arming,
   Resolume supervision and timecode. A running process is not a working
   Resolume, and timecode at that computer is not proof that Resolume received
   it. Unknown members are ignored, and an unknown state word reads back as
   `unknown` beside the word sent. Every text is bounded, the
   capability list to 32 entries and the body to 16 KiB. `schemaVersion` changes only for a change that an older
   coordinator would misread; any other version is refused.

3. **The coordinator's receipt time decides who is reporting.** A companion
   reports every 5 seconds and counts as not reporting after 15, which is
   three missed reports. The answer carries both numbers, so the companion
   does not hold its own copy. They are set together in
   `internal/coordinator/api/companionstatus.go`.

4. **Old values are never in the same place as current ones.** `current` is
   null while a companion is not reporting. `lastKnown` then holds the old
   values, with the time of the last report. After a coordinator restart every
   companion is not reporting until its next report.

5. **The answer carries the show's timecode rate, or says that none is set or
   that it could not be read.** A rate nobody has saved is `not_set`, even
   though `audio.settings` has a built-in default.

6. **The coordinator compares the rates as `match`, `mismatch` or
   `not_comparable`.** A comparison needs a reporting companion, a saved show
   rate, a `locked` timecode state, a recognized rate, and a last frame at
   most 1 second old when the report was sent. Anything else is
   `not_comparable`. The show's timecode is non-drop at every rate, so a
   detected 29.97 drop-frame does not match a show rate of 29.97.

7. **The latest status lives in memory, and one row per companion survives a
   restart.** The row is written when a fact changes, when a companion starts
   reporting again, and otherwise once every 60 seconds. After a restart the
   last contact can therefore be up to 60 seconds too early. A failed write is
   logged and tried again on the next report.

8. **Only the first report of a companion under an account is audited.** A
   line every 5 seconds would bury the log, and a repeat changes no authority
   or setting.

9. **A companion is identified by its account and companion ID together.** Two
   accounts using one ID are two entries that name their accounts, and both
   carry a name conflict while both report. One account keeps at most 16
   companions. A new one replaces the longest silent one, and is refused when
   all 16 are reporting.

10. **The change stream sends `companionStatus.changed` with the complete list
    when something changes.** Receipt times, the frame age and numbers inside
    a reason do not count as a change, because they move on every report.

11. **A companion is optional.** Nothing here feeds night readiness, and the
    coordinator sends no command to a companion.

## Consequences

- The companion needs one more outbound call and still listens on nothing.
- Two computers that share one token and one companion ID cannot be told
  apart, and their reports replace each other. Each companion needs its own
  account.
- Deleting an account removes its companions. A renamed companion on an
  account that stays in use remains listed under its old ID as not reporting,
  until that account reaches the limit. It cannot be removed by hand.

## Alternatives

- **Adding the status to `GET /night/session` polling.** Rejected: that read
  is open and has no account, so anyone could forge a status.
- **Giving the companion a read scope for `audio.settings`.** Rejected: it
  needs one value, and the answer to its own report can carry it.
- **Saving every status to disk.** Rejected: signing in with a token already
  writes the token's last use on every request, which is harmless at this
  interval. Saving the status too would double those writes for values that
  are not current after a restart.
