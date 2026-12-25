package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
)

// ADR-070's timing and bounds, all set here.
const (
	companionStatusReportInterval = 5 * time.Second
	companionStatusNotReporting   = 15 * time.Second
	companionStatusSaveInterval   = 60 * time.Second
	// companionStatusFrameFresh is the oldest last frame a rate comparison uses.
	companionStatusFrameFresh = time.Second

	companionStatusSchemaVersion       = 1
	maxCompanionStatusRequestBodyBytes = 16 << 10
	maxCompanionStatusNameLength       = 128
	maxCompanionStatusWordLength       = 64
	maxCompanionStatusReasonLength     = 512
	maxCompanionsPerAccount            = 16
	maxCompanionCapabilities           = 32

	auditActionCompanionStatusRegister = "companion.status.register"

	companionStateUnknown = "unknown"

	showTimecodeSet        = "set"
	showTimecodeNotSet     = "not_set"
	showTimecodeUnreadable = "unreadable"

	rateMatch         = "match"
	rateMismatch      = "mismatch"
	rateNotComparable = "not_comparable"
)

var (
	companionResolumeStates = []string{"disabled", "not-configured", "path-missing", "present",
		"absent-disarmed", "absent-armed", "launching", "launch-failed", "backoff"}
	companionTimecodeStates = []string{"disabled", "not-configured", "not-started", "device-unavailable",
		"channel-unavailable", "no-audio", "no-lock", "locked", "decode-failed"}
	companionFrameRates = []string{"24", "25", "29.97-df", "29.97-ndf", "30"}

	digitRuns = regexp.MustCompile(`[0-9]+(\.[0-9]+)?`)

	errCompanionStatusNotWired = errors.New("companion status storage is not wired")
	errTooManyCompanions       = errors.New("too many companions reporting under one account")
	errCompanionAccountDeleted = errors.New("the companion's account was deleted")
)

type companionStatusKey struct{ principalID, companionID string }

// companionStatusEntry is one companion's latest status. live is false for
// an entry read back from the store: this process has not heard from it.
type companionStatusEntry struct {
	rec     store.CompanionStatusRecord
	facts   *v1.CompanionFacts
	live    bool
	savedAt time.Time
	stored  bool
	// replaces is the stored companion this one displaced. It is removed
	// from the store when this one is first saved.
	replaces *store.CompanionStatusRecord
}

func (e companionStatusEntry) reporting(now time.Time) bool {
	return e.live && now.Sub(e.rec.LastReportAt) < companionStatusNotReporting
}

// companionStatusTracker holds the latest status per account and companion.
// The store only remembers it across a restart.
type companionStatusTracker struct {
	st     *store.Store
	logger *slog.Logger

	mu      sync.Mutex
	loaded  bool
	entries map[companionStatusKey]companionStatusEntry
	// deleted holds accounts deleted by this process, so a report already
	// past sign-in cannot bring its companion back.
	deleted map[string]struct{}
}

func newCompanionStatusTracker(st *store.Store, logger *slog.Logger) *companionStatusTracker {
	return &companionStatusTracker{st: st, logger: logger, entries: map[companionStatusKey]companionStatusEntry{}, deleted: map[string]struct{}{}}
}

func (t *companionStatusTracker) loadLocked(ctx context.Context) error {
	if t.loaded {
		return nil
	}
	recs, err := t.st.ListCompanionStatuses(ctx)
	if err != nil {
		return err
	}
	for _, rec := range recs {
		entry := companionStatusEntry{rec: rec, stored: true}
		var facts v1.CompanionFacts
		if err := json.Unmarshal([]byte(rec.StatusJSON), &facts); err != nil {
			t.logger.Warn("stored companion status could not be read", "companion", rec.CompanionID, "error", err)
		} else {
			if facts.Capabilities == nil {
				facts.Capabilities = []v1.CompanionCapability{}
			}
			entry.facts = &facts
		}
		t.entries[companionStatusKey{rec.PrincipalID, rec.CompanionID}] = entry
	}
	t.loaded = true
	return nil
}

// forgetPrincipal drops every companion of a deleted account and reports
// whether there was one. The store drops its rows with the account.
func (t *companionStatusTracker) forgetPrincipal(principalID string) bool {
	if t == nil || t.st == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.deleted[principalID] = struct{}{}
	removed := false
	for key := range t.entries {
		if key.principalID == principalID {
			delete(t.entries, key)
			removed = true
		}
	}
	return removed
}

// list returns every entry, ordered by companion then account.
func (t *companionStatusTracker) list(ctx context.Context) ([]companionStatusEntry, error) {
	if t == nil || t.st == nil {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.loadLocked(ctx); err != nil {
		return nil, err
	}
	out := make([]companionStatusEntry, 0, len(t.entries))
	for _, e := range t.entries {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b companionStatusEntry) int {
		return cmp.Or(cmp.Compare(a.rec.CompanionID, b.rec.CompanionID), cmp.Compare(a.rec.PrincipalID, b.rec.PrincipalID))
	})
	return out, nil
}

// companionStatusRegister stores an account's first report for a companion,
// deleting replaced when it is not nil.
type companionStatusRegister func(ctx context.Context, rec store.CompanionStatusRecord, replaced *store.CompanionStatusRecord) error

// record keeps rec as the companion's latest status and reports whether
// anything beyond ages and receipt time changed. A failed save is logged
// and retried on the next report; the status is still kept in memory.
func (t *companionStatusTracker) record(ctx context.Context, rec store.CompanionStatusRecord, facts v1.CompanionFacts, register companionStatusRegister) (changed bool, err error) {
	if t.st == nil {
		return false, errCompanionStatusNotWired
	}
	statusJSON, err := json.Marshal(facts)
	if err != nil {
		return false, err
	}
	rec.StatusJSON = string(statusJSON)
	now := rec.LastReportAt

	t.mu.Lock()
	defer t.mu.Unlock()
	if _, gone := t.deleted[rec.PrincipalID]; gone {
		return false, errCompanionAccountDeleted
	}
	if err := t.loadLocked(ctx); err != nil {
		return false, err
	}
	key := companionStatusKey{rec.PrincipalID, rec.CompanionID}
	prior, known := t.entries[key]
	replaces, stored := prior.replaces, prior.stored
	if !known {
		if replaces, stored, err = t.makeRoomLocked(key, now); err != nil {
			return false, err
		}
	}
	changed = !known || !prior.reporting(now) || prior.facts == nil ||
		prior.rec.Name != rec.Name || prior.rec.PrincipalName != rec.PrincipalName ||
		!reflect.DeepEqual(maskCompanionFacts(*prior.facts), maskCompanionFacts(facts))
	entry := companionStatusEntry{rec: rec, facts: &facts, live: true, savedAt: prior.savedAt, stored: stored, replaces: replaces}

	if !stored {
		err = register(ctx, rec, replaces)
	} else if changed || now.Sub(prior.savedAt) >= companionStatusSaveInterval {
		err = t.st.PutCompanionStatus(ctx, rec)
	} else {
		t.entries[key] = entry
		return changed, nil
	}
	if err != nil {
		t.logger.Warn("companion status was not saved; the next report tries again", "companion", rec.CompanionID, "error", err)
		entry.savedAt = time.Time{}
	} else {
		entry.savedAt, entry.stored, entry.replaces = now, true, nil
	}
	t.entries[key] = entry
	return changed, nil
}

// makeRoomLocked drops the account's longest silent companion when the
// account is at its limit, and refuses when every one is still reporting.
// It returns the stored companion that incoming must remove once saved, and
// whether incoming's own row is still in the store.
func (t *companionStatusTracker) makeRoomLocked(incoming companionStatusKey, now time.Time) (replaces *store.CompanionStatusRecord, stored bool, err error) {
	count := 0
	var oldest *companionStatusEntry
	for key, e := range t.entries {
		if key.principalID != incoming.principalID {
			continue
		}
		count++
		if !e.reporting(now) && (oldest == nil || e.rec.LastReportAt.Before(oldest.rec.LastReportAt)) {
			oldest = &e
		}
	}
	if count < maxCompanionsPerAccount {
		return nil, false, nil
	}
	if oldest == nil {
		return nil, false, errTooManyCompanions
	}
	delete(t.entries, companionStatusKey{oldest.rec.PrincipalID, oldest.rec.CompanionID})
	replaces = oldest.replaces
	if oldest.stored {
		replaces = &oldest.rec
	}
	if replaces != nil && replaces.CompanionID == incoming.companionID {
		return nil, true, nil
	}
	// incoming may be back before its own removal was saved. Its row stays,
	// and the companion that displaced it removes this one instead.
	for key, e := range t.entries {
		if key.principalID == incoming.principalID && e.replaces != nil && e.replaces.CompanionID == incoming.companionID {
			e.replaces = replaces
			t.entries[key] = e
			return nil, true, nil
		}
	}
	return replaces, false, nil
}

// maskCompanionFacts clears what moves on every report: the last frame's
// age and the numbers inside a reason. Used only to detect a change.
func maskCompanionFacts(f v1.CompanionFacts) v1.CompanionFacts {
	mask := func(s string) string { return digitRuns.ReplaceAllString(s, "#") }
	f.Arming.Reason = mask(f.Arming.Reason)
	f.Resolume.Reason = mask(f.Resolume.Reason)
	f.Timecode.Reason = mask(f.Timecode.Reason)
	f.Timecode.LastFrameAgeMs = nil
	return f
}

func companionStatusDiffProjection(ev v1.CompanionStatusChangedEvent) v1.CompanionStatusChangedEvent {
	companions := make([]v1.CompanionStatus, len(ev.Companions))
	for i, c := range ev.Companions {
		c.LastReportAt = ""
		if c.Current != nil {
			masked := maskCompanionFacts(*c.Current)
			c.Current = &masked
		}
		companions[i] = c
	}
	return v1.CompanionStatusChangedEvent{ShowTimecode: ev.ShowTimecode, Companions: companions}
}

// boundedText trims s, turns control characters into spaces and cuts it to
// limit characters.
func boundedText(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
	if runes := []rune(s); len(runes) > limit {
		return string(runes[:limit])
	}
	return s
}

func knownWord(word string, known []string) string {
	if slices.Contains(known, word) {
		return word
	}
	return companionStateUnknown
}

func companionFactsFromReport(req v1.CompanionStatusReportRequest) v1.CompanionFacts {
	facts := v1.CompanionFacts{
		Version:      boundedText(req.Version, maxCompanionStatusWordLength),
		Capabilities: make([]v1.CompanionCapability, 0, len(req.Capabilities)),
		Arming:       v1.CompanionArming{State: companionStateUnknown},
		Resolume:     v1.CompanionResolumeSupervision{State: companionStateUnknown},
		Timecode:     v1.CompanionTimecode{State: companionStateUnknown},
	}
	for _, c := range req.Capabilities {
		c.ID = boundedText(c.ID, maxCompanionStatusWordLength)
		facts.Capabilities = append(facts.Capabilities, c)
	}
	if a := req.Arming; a != nil {
		facts.Arming.Reason = boundedText(a.Reason, maxCompanionStatusReasonLength)
		if a.Armed != nil {
			facts.Arming.State = "disarmed"
			if *a.Armed {
				facts.Arming.State = "armed"
			}
		}
	}
	if r := req.Resolume; r != nil {
		facts.Resolume = v1.CompanionResolumeSupervision{
			State: knownWord(r.State, companionResolumeStates), ReportedState: boundedText(r.State, maxCompanionStatusWordLength),
			Reason: boundedText(r.Reason, maxCompanionStatusReasonLength),
		}
	}
	if tc := req.Timecode; tc != nil {
		facts.Timecode = v1.CompanionTimecode{
			State: knownWord(tc.State, companionTimecodeStates), ReportedState: boundedText(tc.State, maxCompanionStatusWordLength),
			Reason: boundedText(tc.Reason, maxCompanionStatusReasonLength),
		}
		if tc.DetectedFrameRate != nil {
			rate := knownWord(*tc.DetectedFrameRate, companionFrameRates)
			facts.Timecode.DetectedFrameRate = &rate
		}
		if tc.LastFrameAgeMs != nil && *tc.LastFrameAgeMs >= 0 {
			age := *tc.LastFrameAgeMs
			facts.Timecode.LastFrameAgeMs = &age
		}
	}
	return facts
}

// resolveShowTimecode reads the show's configured rate. A rate nobody has
// saved is not_set, even though audio.settings has a built-in default.
func resolveShowTimecode(ctx context.Context, cs ConfigStore, logger *slog.Logger) v1.CompanionShowTimecode {
	payload, configured, err := resolveAudioSettings(ctx, cs)
	switch {
	case err != nil:
		if logger != nil {
			logger.Warn("the show's timecode rate could not be read for companion status", "error", err)
		}
		return v1.CompanionShowTimecode{State: showTimecodeUnreadable}
	case !configured || payload.LTCFrameRate == "":
		return v1.CompanionShowTimecode{State: showTimecodeNotSet}
	}
	rate := payload.LTCFrameRate
	return v1.CompanionShowTimecode{State: showTimecodeSet, FrameRate: &rate}
}

// companionRateLabel names a rate word for an operator.
func companionRateLabel(rate string) string {
	switch rate {
	case "29.97-df":
		return "29.97 drop-frame"
	case "29.97-ndf":
		return "29.97 non-drop"
	}
	return rate
}

func compareCompanionRate(reporting bool, facts *v1.CompanionFacts, show v1.CompanionShowTimecode) v1.CompanionRateComparison {
	notComparable := func(message string) v1.CompanionRateComparison {
		return v1.CompanionRateComparison{Result: rateNotComparable, Message: message}
	}
	if !reporting || facts == nil {
		return notComparable("The timecode rates cannot be compared because this companion is not reporting.")
	}
	tc := facts.Timecode
	switch {
	case show.State == showTimecodeUnreadable:
		return notComparable("The show's timecode rate could not be read. Check the coordinator log.")
	case show.FrameRate == nil:
		return notComparable("No timecode rate is set for the show. Set one in the audio settings to compare it.")
	case tc.State != "locked" || tc.LastFrameAgeMs == nil:
		return notComparable("No timecode is being read at the companion's computer, so there is no rate to compare.")
	case time.Duration(*tc.LastFrameAgeMs) > companionStatusFrameFresh/time.Millisecond:
		return notComparable("The last timecode frame at the companion's computer is too old to compare.")
	case tc.DetectedFrameRate == nil || *tc.DetectedFrameRate == companionStateUnknown:
		return notComparable("The companion has not recognized the rate of the timecode it reads.")
	}
	// The show's timecode is non-drop at every rate.
	want, detected := *show.FrameRate, *tc.DetectedFrameRate
	if want == string(pkgaudio.LTCFrameRate2997) {
		want = "29.97-ndf"
	}
	if want == detected {
		return v1.CompanionRateComparison{Result: rateMatch, Message: fmt.Sprintf(
			"Timecode at the companion's computer is %s, the same as the show's rate.", companionRateLabel(detected))}
	}
	return v1.CompanionRateComparison{Result: rateMismatch, Message: fmt.Sprintf(
		"Timecode at the companion's computer is %s, but the show's rate is %s. Set both to the same rate.",
		companionRateLabel(detected), companionRateLabel(want))}
}

func mapCompanionStatuses(entries []companionStatusEntry, show v1.CompanionShowTimecode, now time.Time) []v1.CompanionStatus {
	reportingAccounts := map[string]int{}
	for _, e := range entries {
		if e.reporting(now) {
			reportingAccounts[e.rec.CompanionID]++
		}
	}
	out := make([]v1.CompanionStatus, 0, len(entries))
	for _, e := range entries {
		reporting := e.reporting(now)
		c := v1.CompanionStatus{
			CompanionID: e.rec.CompanionID, Name: e.rec.Name, PrincipalID: e.rec.PrincipalID, PrincipalName: e.rec.PrincipalName,
			Reporting: reporting, LastReportAt: formatTime(e.rec.LastReportAt),
			RateComparison: compareCompanionRate(reporting, e.facts, show),
		}
		if reporting {
			c.Message = "This companion is reporting."
			c.Current = e.facts
			if reportingAccounts[e.rec.CompanionID] > 1 {
				conflict := "Another account is reporting under this companion name. Give each companion its own name."
				c.NameConflict = &conflict
			}
		} else {
			c.Message = "This companion is not reporting. Check that ShowMesh Companion is running on that computer and can reach the coordinator."
			c.LastKnown = e.facts
		}
		out = append(out, c)
	}
	return out
}

func decodeCompanionStatusReport(w http.ResponseWriter, r *http.Request) (v1.CompanionStatusReportRequest, *v1.Problem) {
	var req v1.CompanionStatusReportRequest
	fail := func(p v1.Problem) (v1.CompanionStatusReportRequest, *v1.Problem) { return req, &p }
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCompanionStatusRequestBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return fail(payloadTooLargeProblem(maxCompanionStatusRequestBodyBytes, "a companion status", ""))
		}
		return fail(invalidParameterProblem("The request body could not be read. Send the status again."))
	}
	// Unknown members are ignored: the companion is released separately and
	// may know fields this coordinator does not.
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&req); err != nil || dec.More() {
		return fail(invalidParameterProblem("The status could not be read as JSON. Check the companion version and send it again."))
	}
	tooLong := len([]rune(req.Name)) > maxCompanionStatusNameLength
	req.Name = boundedText(req.Name, maxCompanionStatusNameLength)
	switch {
	case req.SchemaVersion != companionStatusSchemaVersion:
		return fail(invalidParameterProblem("This coordinator cannot read this companion's status format. Update the coordinator and the companion to matching versions."))
	case !companionIDPattern.MatchString(req.CompanionID):
		return fail(invalidParameterProblem("The companion ID must be 1 to 64 letters, digits, dots, dashes or underscores. Rename the companion and send again."))
	case req.Name == "" || tooLong:
		return fail(invalidParameterProblem(fmt.Sprintf("The companion name must be 1 to %d characters. Rename the companion and send again.", maxCompanionStatusNameLength)))
	case len(req.Capabilities) > maxCompanionCapabilities:
		return fail(invalidParameterProblem(fmt.Sprintf("The status lists more than %d capabilities. Update the companion and send again.", maxCompanionCapabilities)))
	}
	return req, nil
}

// handlePostCompanionStatus serves POST /companion-status. Only an account's
// first report for a companion is audited; repeats would bury the log.
func (h *handlers) handlePostCompanionStatus(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	ctx := r.Context()
	principal := authFromContext(ctx).result

	req, problem := decodeCompanionStatusReport(w, r)
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	register := func(ctx context.Context, rec store.CompanionStatusRecord, replaced *store.CompanionStatusRecord) error {
		return h.deps.Identity.AuditedWrite(ctx, func(ctx context.Context, tx *store.Tx) (identity.AuditEntry, error) {
			params := map[string]any{"companionId": rec.CompanionID, "name": rec.Name}
			if replaced != nil {
				params["removedCompanionId"] = replaced.CompanionID
				if err := tx.DeleteCompanionStatus(ctx, replaced.PrincipalID, replaced.CompanionID); err != nil {
					return identity.AuditEntry{}, err
				}
			}
			return identity.AuditEntry{
				Timestamp: now, PrincipalID: principal.Principal.ID, PrincipalName: principal.Principal.Name,
				Form: principal.Form, CredentialID: principal.CredentialID, ClientAddr: h.clientAddr(r),
				Action: auditActionCompanionStatusRegister, Target: rec.CompanionID, Params: params,
				Kind: identity.AuditOutcome, OutcomeReason: "first status from this account",
			}, tx.PutCompanionStatus(ctx, rec)
		})
	}
	changed, err := h.companionStatus.record(ctx, store.CompanionStatusRecord{
		PrincipalID: principal.Principal.ID, PrincipalName: principal.Principal.Name,
		CompanionID: req.CompanionID, Name: req.Name, LastReportAt: now,
	}, companionFactsFromReport(req), register)
	if errors.Is(err, errTooManyCompanions) {
		writeProblem(w, h.logger, now, v1.Problem{
			Type: ProblemTypeConflict, Title: "Too many companions on one account", Status: http.StatusConflict,
			Detail: fmt.Sprintf("This account already has %d companions reporting. Create a separate account for this companion.", maxCompanionsPerAccount),
		})
		return
	}
	if errors.Is(err, errCompanionAccountDeleted) {
		writeProblem(w, h.logger, now, unauthorizedProblem("This account was deleted. Create a new account for this companion."))
		return
	}
	if err != nil {
		h.writeInternalError(w, now, "record companion status", err)
		return
	}
	if changed {
		h.notifyStreamHub()
	}
	jsonWrite(w, v1.CompanionStatusReportResponse{
		ServerTime:               formatTime(now),
		ReportIntervalSeconds:    int(companionStatusReportInterval / time.Second),
		NotReportingAfterSeconds: int(companionStatusNotReporting / time.Second),
		ShowTimecode:             resolveShowTimecode(ctx, h.deps.Config, h.logger),
	})
}

// handleListCompanionStatus serves GET /companion-status.
func (h *handlers) handleListCompanionStatus(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	entries, err := h.companionStatus.list(r.Context())
	if err != nil {
		h.writeInternalError(w, now, "list companion status", err)
		return
	}
	show := resolveShowTimecode(r.Context(), h.deps.Config, h.logger)
	jsonWrite(w, v1.CompanionStatusListResponse{
		ServerTime:               formatTime(now),
		ReportIntervalSeconds:    int(companionStatusReportInterval / time.Second),
		NotReportingAfterSeconds: int(companionStatusNotReporting / time.Second),
		ShowTimecode:             show,
		Companions:               mapCompanionStatuses(entries, show, now),
	})
}
