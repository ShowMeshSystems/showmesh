import type { components } from './generated/schema'

export type Problem = components['schemas']['Problem']

/**
 * The RFC 9457 `type` values api/openapi.yaml's Problem schema declares
 * as its complete enum. A client dispatches on `type`, never on the
 * human-readable `title` or `detail` (spec section 5.4) — those are
 * present for a human reading `curl` output, not for program logic.
 */
export const PROBLEM_TYPE = {
  unsupportedApiVersion: 'https://showmesh.dev/problems/unsupported-api-version',
  resourceNotFound: 'https://showmesh.dev/problems/resource-not-found',
  invalidParameter: 'https://showmesh.dev/problems/invalid-parameter',
  unauthorized: 'https://showmesh.dev/problems/unauthorized',
  methodNotAllowed: 'https://showmesh.dev/problems/method-not-allowed',
  internalError: 'https://showmesh.dev/problems/internal-error',
  // ADR-024's four additions (api/openapi.yaml Problem.type enum, and this
  // document's own top-level description: "Four of the thirteen are
  // ADR-024"). forbidden is 403-authenticated-but-missing-scope, distinct
  // from unauthorized's 401-no-credential-at-all; csrfRejected is 403 too,
  // but names a different cause (a cookie-authenticated write missing
  // Sec-Fetch-Site) that a client must explain differently — never dispatch
  // on HTTP status alone for either.
  forbidden: 'https://showmesh.dev/problems/forbidden',
  // A config PUT whose If-Match revision is no longer current.
  configRevisionPreconditionFailed: 'https://showmesh.dev/problems/config-revision-precondition-failed',
  csrfRejected: 'https://showmesh.dev/problems/csrf-rejected',
  tooManyRequests: 'https://showmesh.dev/problems/too-many-requests',
  credentialInUrl: 'https://showmesh.dev/problems/credential-in-url',
  // Step 7 seam A: PUT /config/fpp.endpoints refused (409) because
  // SHOWMESH_FPP_ENDPOINTS is still set in the coordinator's own process
  // environment (RES-008 D1). No dedicated error class dispatches on this
  // the way ForbiddenError/CSRFRejectedError do — the coordinator's
  // `detail` text is already the full actionable message (names the
  // variable, states the remedy), so the generic ApiError path
  // (describeApiError in app/session.ts) already renders it correctly.
  // This entry exists so PROBLEM_TYPE stays what its own doc comment
  // claims: every class this coordinator currently produces.
  conflict: 'https://showmesh.dev/problems/conflict',
  // The one 409 `POST .../cue-catalog/deploy` allows bypassing by
  // resending with `override: true`. NodeDetail.tsx dispatches its
  // "Deploy anyway" affordance on this, not on `detail` prose.
  cueCatalogClaimConflict: 'https://showmesh.dev/problems/cue-catalog-claim-conflict',
  // FPP command problems. The two start-playlist types are separate from `conflict` so a client can branch on
  // `type`: busy means resend with `ifBusy: "replace"`, an idempotency `conflict` means mint a fresh key.
  // The audit-unavailable refusal needs no error class: its `detail` is the whole message.
  fppCommandRefusedAuditUnavailable: 'https://showmesh.dev/problems/fpp-command-refused-audit-unavailable',
  fppStartPlaylistEvidenceNotCurrent: 'https://showmesh.dev/problems/fpp-start-playlist-evidence-not-current',
  fppStartPlaylistBusy: 'https://showmesh.dev/problems/fpp-start-playlist-busy',
  // Macro run conflicts, all 409 and distinct so a client branches on `type`, never on `detail` text:
  // macroRunAlreadyInFlight means look at the running run (ApiError.conflictingRunId), the others
  // mean mint a fresh idempotency key.
  macroRunAlreadyInFlight: 'https://showmesh.dev/problems/macro-run-already-in-flight',
  macroRunIdempotencyMacroConflict: 'https://showmesh.dev/problems/macro-run-idempotency-macro-conflict',
  macroRunIdempotencyRevisionConflict: 'https://showmesh.dev/problems/macro-run-idempotency-revision-conflict',
  // Step 9's eleven show.action/show.macro write-time validation problem
  // types (internal/coordinator/config's ValidationError.Code, mapped
  // mechanically per api/openapi.yaml's Problem description). None of
  // these has a dedicated error class below, for the same reason
  // `conflict`/`fppCommandRefusedAuditUnavailable` above do not: the
  // coordinator's own `detail` is already the full actionable message
  // (which field, what was wrong with it, or — for
  // showConfigLocalFallbackReduced specifically — that no delivery path
  // exists for `reduced`, per STEP-9-SPEC.md section 5.4). Listed
  // individually, rather than left undispatchable, purely so this
  // constant stays what its own doc comment claims: every class this
  // coordinator currently produces.
  showConfigBodyInvalid: 'https://showmesh.dev/problems/show-config-body-invalid',
  showConfigFieldRequired: 'https://showmesh.dev/problems/show-config-field-required',
  showConfigFieldNull: 'https://showmesh.dev/problems/show-config-field-null',
  showConfigFieldEmpty: 'https://showmesh.dev/problems/show-config-field-empty',
  showConfigFieldInvalid: 'https://showmesh.dev/problems/show-config-field-invalid',
  showConfigFieldUnknownReference: 'https://showmesh.dev/problems/show-config-field-unknown-reference',
  showConfigSafetyClassMismatch: 'https://showmesh.dev/problems/show-config-safety-class-mismatch',
  showConfigLocalFallbackReduced: 'https://showmesh.dev/problems/show-config-local-fallback-reduced',
  showConfigStepsEmpty: 'https://showmesh.dev/problems/show-config-steps-empty',
  showConfigStepsTooMany: 'https://showmesh.dev/problems/show-config-steps-too-many',
  showConfigStepIdDuplicate: 'https://showmesh.dev/problems/show-config-step-id-duplicate',
  // Track F seam F2 (ADR-038): POST /night/commands/{command}'s three
  // distinct 409 causes and one 503 cause, all naming `detail` as the
  // full actionable message (which precondition, which state rejected it,
  // or that the session is degraded and end-session/prepare-site is the
  // recovery path). No dedicated error class dispatches on any of these
  // — see ShowNight.tsx for the caller that branches on `type` directly,
  // matching this file's own "listed individually so this constant
  // stays complete" posture for showConfig*/fppCommand* above.
  nightNotReady: 'https://showmesh.dev/problems/night-not-ready',
  nightStateRejected: 'https://showmesh.dev/problems/night-state-rejected',
  nightAmbiguous: 'https://showmesh.dev/problems/night-ambiguous',
  nightCommandRefusedAuditUnavailable: 'https://showmesh.dev/problems/night-command-refused-audit-unavailable',
  // GET /config/assets.settings 404 when the settings are in effect but could not be saved.
  assetsSettingsNotStored: 'https://showmesh.dev/problems/assets-settings-not-stored',
} as const
