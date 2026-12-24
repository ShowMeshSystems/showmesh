# ShowMesh agent guidance

These rules apply to every coding agent working in this repository. `CLAUDE.md`
imports this file and adds nothing that contradicts it.

ShowMesh is an open-source orchestration and observation layer for displays
built around FPP, xLights, and Resolume Arena. Its overriding property is that
the show continues, degrades safely, recovers cleanly, and stays manually
controllable when individual components fail.

## Work from the repository

- `README.md` and `CONTRIBUTING.md`: project and contribution guidance.
- `docs/build/BUILD-LOG.md` (current-state block) and `docs/build/BUILD-PLAN.md`:
  recorded build state and delivery order. Treat both as history until the
  relevant code, branch, or pull request is checked.
- `docs/decisions/README.md` and the accepted ADRs: durable architecture. Do not
  relitigate an accepted decision during implementation. New evidence can
  justify a superseding ADR, never a silent contradiction.
- `docs/research/README.md` and the RES records: researched facts, hypotheses,
  and the evidence ladder.
- `api/openapi.yaml`: the public API contract. Check it against the
  implementation whenever an API changes.

## Scope and judgment

- Implement a small, well-scoped change directly. For multi-file,
  architectural, ambiguous, or risky work, inspect the affected code and
  present a concrete plan first.
- Decide reversible implementation details and continue. Ask only for a real
  contradiction, a destructive action, a missing credential, or a choice that
  changes scope. When evidence contradicts a settled decision, say so in a
  sentence and ask.
- Fix what you were asked to fix. Report an adjacent defect in a sentence
  instead of fixing it.
- Preserve unrelated worktree changes. Never use destructive Git operations or
  force-push without explicit authorization for that exact action.
- After two materially similar failed attempts, change approach or report the
  blocker.

## Evidence

The maintainer runs the real-hardware test. An agent's work ends at built, unit
tested, run against the containerized benches where they cover it, and pushed.
Real hardware, the deployed fleet, and the live show are the maintainer's:
never simulate them to manufacture evidence.

- Say what was observed, what is inferred, and what is unverified. A sent
  command, a 200 response, a compiling package, or a passing unit test is not
  proof the user-visible behavior works.
- When behavior changes, exercise the affected path at the closest practical
  level, including the original failure and a relevant error path.
- Unit tests never raise a research record above L1. Use the ladder in
  `docs/research/README.md`.
- Never write to the deployed fleet, publish on its broker, change a live
  service, publish a release, or expose a credential without explicit
  authority.

## Gates

A change is documentation-only when every changed file is prose Markdown
(research, decision, build history, contributor or agent guidance) and nothing
executable changed. `api/openapi.yaml`, workflow files, issue-form YAML,
generated files, and configuration consumed by tests or deployment are not
documentation, whatever they look like.

- **Documentation-only:** review the rendered prose, links, consistency,
  evidence wording, and any index or status table the change affects. Do not
  run code gates, and push without waiting for CI.
- **Code or contract changes:** run the narrow tests that exercise the change,
  plus the FPP or integration bench when that subsystem changed. The full gate
  (`make check`) and the integration suites run in CI on the pull request; run
  them locally only to reproduce or diagnose a CI failure. Never run
  `make test-integration` concurrently across worktrees: they share its broker
  and containers.
- Hardware, browser, deployment, and third-party runtime checks are separate
  acceptance evidence. Record them as unverified when unavailable; their
  absence does not block publishing the branch.

## Delivery

- Work on a task branch, never directly on `main`. Scope a branch to one
  independently reviewable unit of work and open its PR when that unit is done.
- Committing and pushing the current task branch after its gates pass is part
  of the task, including `git push -u origin HEAD` for a new branch. Do not
  claim delivery while commits exist only locally.
- If a push is rejected or the branch diverged, report the exact error and
  reconcile without force-pushing.
- Merge only when the task includes that authority, through the repository's
  pull-request policy. Use auto-merge when only required checks remain.

## Pull requests

Use `.github/pull_request_template.md` exactly, as a compact handoff:

- the outcome in two or three sentences and at most five concrete changes;
- only verification run against the final pushed commit, with the command and
  result, or `Not run` and why;
- verification, review, and acceptance kept separate;
- `make pr-ready-check` run against the final pushed commit before ticking
  merge readiness, with its commit identifier.

No investigation history, review narration, or repeated design rationale; link
the ADR, research record, or build log instead. Comment on a PR only for a
blocker, a decision, a failed check, or a reply to review.

## Durable rules

- The API is a public contract. Every operator capability is API-first and
  usable through `showmeshctl` at practical parity with the UI.
- The coordinator and UI are not in the real-time timing or media path. A
  running show survives their loss, and broker loss, as the ADRs specify.
- Desired and observed state stay separate. Report success only from evidence
  that post-dates the action.
- Preserve manual and reduced local fallback paths. A control-plane failure
  never stops the show or removes operator visibility.
- Operator-visible strings (API, CLI, UI) state the fact first, then the
  action, in one or two sentences, with no nested parentheticals, no internal
  vocabulary (`interlock`, `revision`, `epoch`, `evidence`, `boundary`, `armed`
  and the like), no ADR citations, and no invariant numbers. The UI and
  `showmeshctl` render backend messages verbatim, so fix wording at the Go
  source. See section 5.1 of
  `docs/design_handoff_operator_ui_overhaul/UI-DESIGN-GUIDE.md`.
- Human-facing operator and integration documentation belongs in
  `ShowMeshSystems/showmesh-docs`. This repository owns code, tests,
  engineering specifications, ADRs, research, build state, OpenAPI, and agent
  guidance.
- Implementing another project's protocol is interoperability. Shipping
  content that falsely identifies ShowMesh as another vendor's product is
  prohibited.
- ShowMesh is Apache-2.0. Do not vendor or link NDI runtime binaries; use the
  runtime-loading approach from the accepted licensing decision.
- No private tracker identifiers, URLs, owner-only priorities, private notes,
  credentials, or deployment secrets in code, tests, API descriptions, docs,
  commits, issues, or pull requests. `docs/private/` stays untracked.

## Code and documentation conventions

- Prefer names, types, small functions, and tests over comments. A comment is
  at most three lines (longer only to document a wire format or an external
  system's exact behavior) and states a non-obvious rule, guarantee, or safety
  reason, never history or review narration.
- Design rationale goes in ADRs, measurements in research records, build
  history in the build log, and user-facing behavior in the docs. When
  research changes a durable constraint, add or supersede an ADR.
- Keep ADR and research indexes in sync when their records change.

## Operator UI

Before changing anything under `ui/`, read
`docs/design_handoff_operator_ui_overhaul/UI-DESIGN-GUIDE.md`. It is normative
and wins a tie; the `.dc.html` mocks beside it break ties where it is silent,
and its section 11 carries the owner's rulings.

- `ui/src/kit` is the only stylesheet tree. Every screen composes from the kit;
  an element the kit lacks is added to the kit with a specimen entry.
- `--page-max` is set once in `ui/src/kit/styles/shell.css`; no screen
  overrides it.
- Never drop a control. A new feature reaches the UI as a working control in
  the same change, on the closest screen that fits when no mock has a home for
  it. `NotWired` is only for a control with no endpoint. A fabricated number is
  dropped.
- Verify a UI change in a browser against a running coordinator. Layout, route
  parameters, and CSS ordering defects all pass the unit suite.

## Issue tracking

Public contributors use GitHub issues. Maintainer agents with access to the
internal tracker follow [`docs/ISSUE-TRACKING.md`](docs/ISSUE-TRACKING.md):

- Search for a duplicate first. File at most one follow-up issue per task, and
  only for something that breaks the assigned work; mention everything else in
  your reply.
- One independently verifiable outcome per issue, in plain language. New or
  uncertain work starts in `Backlog`.
- Make a decision request say exactly what must be chosen. Never use
  `OWNER DECISION` or `OPERATOR DECISION` title prefixes.
- Keep a comment to one screen; gate output goes in a fenced block or a link.
- Before changing tracker configuration or bulk-editing existing issues,
  present the draft the guide's mutation gate requires and wait for approval.
- The build log is history. Do not rewrite or flag explicitly superseded
  statuses as current inconsistencies.

## Local agent overrides

A maintainer may keep private agent guidance outside the repository. It must
not be required for a public contribution, copied into a commit, or allowed to
override this file's architecture, safety, security, evidence, or contribution
rules.

When asked to change a local override, edit its external source (not an
injected copy or a file in this repository), follow its own maintenance notes,
preserve unrelated user configuration, and verify it loads in a matching
repository and stays silent in a non-matching one.
