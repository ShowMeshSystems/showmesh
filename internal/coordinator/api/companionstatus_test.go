package api

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

const companionStatusPath = "/api/v1/companion-status"

type companionStatusHarness struct {
	t        *testing.T
	api      *API
	st       *store.Store
	svc      identity.Service
	storeDir string
	now      func() time.Time
	advance  func(time.Duration)
	auth     map[string]map[string]string
	ids      map[string]string
}

func newCompanionStatusHarness(t *testing.T) *companionStatusHarness {
	t.Helper()
	advance, now := mutableClock(testNow)
	svc, st, storeDir := newTestIdentityServiceWithStore(t, now)
	h := &companionStatusHarness{t: t, st: st, svc: svc, storeDir: storeDir, now: now, advance: advance, auth: map[string]map[string]string{}, ids: map[string]string{}}
	for name, role := range map[string]identity.Role{
		"mac-1": identity.RoleCompanion, "mac-2": identity.RoleCompanion,
		"operator-1": identity.RoleOperator, "admin-1": identity.RoleAdmin,
	} {
		p := mustCreatePrincipal(t, svc, name, role)
		h.ids[name] = p.ID
		h.auth[name] = map[string]string{"Authorization": "Bearer " + mustIssueToken(t, svc, p.ID)}
	}
	h.restart()
	return h
}

// restart builds a second API over the same store, as a coordinator restart does.
func (h *companionStatusHarness) restart() {
	deps := assetsTestDeps(h.t, h.svc, h.st)
	deps.CompanionStatus = h.st
	h.api = New(deps, Options{Clock: h.now, Logger: testLogger(), StreamTickInterval: time.Hour, StreamKeepaliveInterval: time.Hour})
}

func (h *companionStatusHarness) post(account, body string) (int, string) {
	h.t.Helper()
	resp, out := doRawRequest(h.t, h.api.Handler, newJSONRequest(h.t, http.MethodPost, companionStatusPath, body, h.auth[account]))
	return resp.StatusCode, string(out)
}

func (h *companionStatusHarness) mustPost(account, body string) v1.CompanionStatusReportResponse {
	h.t.Helper()
	status, out := h.post(account, body)
	var resp v1.CompanionStatusReportResponse
	if err := json.Unmarshal([]byte(out), &resp); status != http.StatusOK || err != nil {
		h.t.Fatalf("POST status = %d err %v; body: %s", status, err, out)
	}
	return resp
}

func (h *companionStatusHarness) list() v1.CompanionStatusListResponse {
	h.t.Helper()
	resp, out := doRawRequest(h.t, h.api.Handler, newJSONRequest(h.t, http.MethodGet, companionStatusPath, "", nil))
	var decoded v1.CompanionStatusListResponse
	if err := json.Unmarshal(out, &decoded); resp.StatusCode != http.StatusOK || err != nil {
		h.t.Fatalf("GET status = %d err %v; body: %s", resp.StatusCode, err, out)
	}
	return decoded
}

func (h *companionStatusHarness) only() v1.CompanionStatus {
	h.t.Helper()
	got := h.list().Companions
	if len(got) != 1 {
		h.t.Fatalf("companions = %+v, want exactly one", got)
	}
	return got[0]
}

func (h *companionStatusHarness) setShowRate(rate string) {
	h.t.Helper()
	body := strings.Replace(validAudioSettingsBody, `"ltcFrameRate":"30"`, `"ltcFrameRate":"`+rate+`"`, 1)
	resp, out := doRawRequest(h.t, h.api.Handler, newJSONRequest(h.t, http.MethodPut, "/api/v1/config/audio.settings", body, h.auth["admin-1"]))
	if resp.StatusCode >= 300 {
		h.t.Fatalf("PUT audio.settings status = %d; body: %s", resp.StatusCode, out)
	}
}

func companionTimecodeBody(state, rate, ageMs, reason string) string {
	return fmt.Sprintf(`{"schemaVersion":1,"companionId":"booth","name":"Booth Mac","version":"0.3.0",
		"capabilities":[{"id":"process.supervise","version":1}],
		"arming":{"armed":true,"reason":"Following Show Night: live."},
		"resolumeSupervision":{"state":"present","reason":"Resolume Arena is running."},
		"timecode":{"state":%q,"reason":%q,"detectedFrameRate":%s,"lastFrameAgeMs":%s}}`, state, reason, rate, ageMs)
}

func companionStatusBody() string { return companionTimecodeBody("locked", `"30"`, "40", "") }

func TestCompanionStatusIsReadBackAsSeparateFacts(t *testing.T) {
	h := newCompanionStatusHarness(t)
	answer := h.mustPost("mac-1", companionStatusBody())
	if answer.ReportIntervalSeconds != 5 || answer.NotReportingAfterSeconds != 15 || answer.ShowTimecode.State != "not_set" || answer.ShowTimecode.FrameRate != nil {
		t.Errorf("answer = %+v, want 5 s, 15 s and no show rate", answer)
	}
	got := h.only()
	if !got.Reporting || got.LastKnown != nil || got.Current == nil || got.CompanionID != "booth" || got.Name != "Booth Mac" ||
		got.PrincipalName != "mac-1" || got.LastReportAt != formatTime(testNow) || got.NameConflict != nil {
		t.Fatalf("companion = %+v", got)
	}
	f := got.Current
	if f.Version != "0.3.0" || len(f.Capabilities) != 1 || f.Arming.State != "armed" || f.Arming.Reason != "Following Show Night: live." ||
		f.Resolume.State != "present" || f.Timecode.State != "locked" || *f.Timecode.DetectedFrameRate != "30" || *f.Timecode.LastFrameAgeMs != 40 {
		t.Fatalf("facts = %+v", f)
	}
}

func TestCompanionStatusStopsBeingCurrentWhenReportsStop(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.mustPost("mac-1", companionStatusBody())
	h.advance(companionStatusNotReporting - time.Millisecond)
	if !h.only().Reporting {
		t.Fatal("not reporting before the limit")
	}
	h.advance(time.Millisecond)
	got := h.only()
	if got.Reporting || got.Current != nil || got.LastKnown == nil || got.LastReportAt != formatTime(testNow) || got.RateComparison.Result != "not_comparable" {
		t.Fatalf("stopped companion = %+v, want its last report time and only old values", got)
	}
	h.mustPost("mac-1", companionStatusBody())
	if got = h.only(); !got.Reporting || got.LastKnown != nil {
		t.Fatalf("resumed companion = %+v", got)
	}
}

func TestCompanionStatusAfterARestartShowsLastContactAndNothingCurrent(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.mustPost("mac-1", companionStatusBody())
	h.restart()
	got := h.only()
	if got.Reporting || got.Current != nil || got.LastKnown == nil || got.LastReportAt != formatTime(testNow.UTC()) {
		t.Fatalf("after a restart = %+v, want last contact only", got)
	}
	h.advance(time.Second)
	h.mustPost("mac-1", companionStatusBody())
	if got = h.only(); !got.Reporting || got.LastReportAt != formatTime(testNow.Add(time.Second)) {
		t.Fatalf("first report after a restart = %+v", got)
	}
}

func TestCompanionStatusSavesOnChangeAndOncePerMinute(t *testing.T) {
	h := newCompanionStatusHarness(t)
	saved := func() time.Duration {
		recs, err := h.st.ListCompanionStatuses(context.Background())
		if err != nil || len(recs) != 1 {
			t.Fatalf("stored = %+v err %v", recs, err)
		}
		return recs[0].LastReportAt.Sub(testNow)
	}
	noLock := func(level string) string {
		return companionTimecodeBody("no-lock", "null", "null", "Observed level: "+level+".")
	}
	h.mustPost("mac-1", noLock("0.4100"))
	for range 11 {
		h.advance(5 * time.Second)
		h.mustPost("mac-1", noLock("0.4242"))
	}
	if got := saved(); got != 0 {
		t.Fatalf("unchanged reports were saved at %s", got)
	}
	h.advance(5 * time.Second)
	h.mustPost("mac-1", noLock("0.4242"))
	if got := saved(); got != time.Minute {
		t.Fatalf("saved at %s, want the one minute save", got)
	}
	h.advance(5 * time.Second)
	h.mustPost("mac-1", companionStatusBody())
	if got := saved(); got != 65*time.Second {
		t.Fatalf("saved at %s, want the change saved at once", got)
	}
}

func TestCompanionStatusAuditsOnlyTheFirstReport(t *testing.T) {
	h := newCompanionStatusHarness(t)
	for range 5 {
		h.mustPost("mac-1", companionStatusBody())
		h.advance(5 * time.Second)
	}
	h.restart()
	h.mustPost("mac-1", companionStatusBody())
	entries := h.registrations()
	if len(entries) != 1 || entries[0].PrincipalName != "mac-1" || entries[0].Target != "booth" {
		t.Fatalf("audit entries for six reports = %+v, want one", entries)
	}
}

func (h *companionStatusHarness) registrations() []identity.AuditEntry {
	h.t.Helper()
	entries, err := h.svc.ListAudit(context.Background(), 0, 1000)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []identity.AuditEntry
	for _, e := range entries {
		if e.Action == auditActionCompanionStatusRegister {
			out = append(out, e)
		}
	}
	return out
}

func TestCompanionStatusSurvivesAFailedSave(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.list()
	installFailAuditTrigger(t, h.storeDir)
	h.mustPost("mac-1", companionStatusBody())
	if got := h.only(); !got.Reporting || got.Current == nil {
		t.Fatalf("companion after a failed save = %+v, want the received status", got)
	}
	removeFailAuditTrigger(t, h.storeDir)
	h.advance(5 * time.Second)
	h.mustPost("mac-1", companionStatusBody())
	recs, err := h.st.ListCompanionStatuses(context.Background())
	if err != nil || len(recs) != 1 || !recs[0].LastReportAt.Equal(h.now()) || len(h.registrations()) != 1 {
		t.Fatalf("after an unchanged report with saving restored: stored %+v err %v, %d audit entries; want one of each", recs, err, len(h.registrations()))
	}
}

func removeFailAuditTrigger(t *testing.T, storeDir string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(storeDir, "showmesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(context.Background(), `DROP TRIGGER fail_audit`); err != nil {
		t.Fatal(err)
	}
}

func companionNamed(id string) string {
	return strings.Replace(companionStatusBody(), `"booth"`, `"`+id+`"`, 1)
}

func (h *companionStatusHarness) storedIDs() []string {
	h.t.Helper()
	recs, err := h.st.ListCompanionStatuses(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	out := []string{}
	for _, rec := range recs {
		out = append(out, rec.CompanionID)
	}
	return out
}

func (h *companionStatusHarness) listedIDs() []string {
	h.t.Helper()
	out := []string{}
	for _, c := range h.list().Companions {
		out = append(out, c.CompanionID)
	}
	return out
}

// fillAccount registers the limit of companions, old-00 the longest silent,
// and leaves all of them not reporting.
func (h *companionStatusHarness) fillAccount() {
	h.t.Helper()
	for i := range maxCompanionsPerAccount {
		h.mustPost("mac-1", companionNamed(fmt.Sprintf("old-%02d", i)))
		h.advance(time.Millisecond)
	}
	h.advance(companionStatusNotReporting)
}

func TestCompanionStatusEvictionSurvivesFailedSaves(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.fillAccount()
	installFailAuditTrigger(t, h.storeDir)
	fresh := func(i int) string { return companionNamed(fmt.Sprintf("new-%02d", i)) }
	for i := range 6 {
		h.mustPost("mac-1", fresh(i))
	}
	if got := h.listedIDs(); len(got) != maxCompanionsPerAccount {
		t.Fatalf("listed while saves fail = %v", got)
	}
	removeFailAuditTrigger(t, h.storeDir)
	for i := range 6 {
		h.mustPost("mac-1", fresh(i))
	}
	listed := h.listedIDs()
	if got := h.storedIDs(); len(got) != maxCompanionsPerAccount || !slices.Equal(got, listed) {
		t.Fatalf("stored %v, listed %v; want the same %d", got, listed, maxCompanionsPerAccount)
	}
	removed := map[any]bool{}
	for _, e := range h.registrations() {
		if id, ok := e.Params["removedCompanionId"]; ok {
			removed[id] = true
		}
	}
	for i := range 6 {
		if !removed[fmt.Sprintf("old-%02d", i)] {
			t.Errorf("no audit entry says old-%02d was removed: %v", i, removed)
		}
	}
	h.restart()
	if got := h.listedIDs(); !slices.Equal(got, listed) {
		t.Fatalf("after a restart = %v, want %v", got, listed)
	}
}

func TestCompanionStatusEvictedCompanionReturnsBeforeItsRemovalWasSaved(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.fillAccount()
	installFailAuditTrigger(t, h.storeDir)
	h.mustPost("mac-1", companionNamed("new-00"))
	h.mustPost("mac-1", companionNamed("old-00"))
	removeFailAuditTrigger(t, h.storeDir)
	h.mustPost("mac-1", companionNamed("old-00"))
	h.mustPost("mac-1", companionNamed("new-00"))
	stored := h.storedIDs()
	if len(stored) != maxCompanionsPerAccount || !slices.Contains(stored, "old-00") || !slices.Contains(stored, "new-00") || slices.Contains(stored, "old-01") {
		t.Fatalf("stored = %v, want old-00 and new-00 kept and old-01 removed", stored)
	}
}

func TestCompanionStatusEvictingAnUnsavedCompanionStillRemovesTheStoredOne(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.fillAccount()
	installFailAuditTrigger(t, h.storeDir)
	h.mustPost("mac-1", companionNamed("new-00"))
	h.advance(companionStatusNotReporting)
	for i := 1; i < maxCompanionsPerAccount; i++ {
		h.mustPost("mac-1", companionNamed(fmt.Sprintf("old-%02d", i)))
	}
	h.mustPost("mac-1", companionNamed("new-01"))
	removeFailAuditTrigger(t, h.storeDir)
	h.mustPost("mac-1", companionNamed("new-01"))
	stored := h.storedIDs()
	if len(stored) != maxCompanionsPerAccount || !slices.Contains(stored, "new-01") || slices.Contains(stored, "old-00") {
		t.Fatalf("stored = %v, want new-01 in place of old-00", stored)
	}
}

func TestCompanionStatusEvictedAgainAfterReturningLeavesNoExtraRow(t *testing.T) {
	for name, between := range map[string][]string{
		"displaced companion returns":       {"new-00", "old-00"},
		"it displaces the one that took it": {"new-00"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCompanionStatusHarness(t)
			h.fillAccount()
			others := func() {
				h.advance(companionStatusNotReporting)
				for i := 1; i < maxCompanionsPerAccount; i++ {
					h.mustPost("mac-1", companionNamed(fmt.Sprintf("old-%02d", i)))
				}
			}
			installFailAuditTrigger(t, h.storeDir)
			for _, id := range between {
				h.mustPost("mac-1", companionNamed(id))
			}
			others()
			h.mustPost("mac-1", companionNamed("old-00"))
			others()
			h.mustPost("mac-1", companionNamed("new-01"))
			removeFailAuditTrigger(t, h.storeDir)
			for _, id := range h.listedIDs() {
				h.mustPost("mac-1", companionNamed(id))
			}
			listed := h.listedIDs()
			if stored := h.storedIDs(); len(stored) != maxCompanionsPerAccount || !slices.Equal(stored, listed) {
				t.Fatalf("stored %d rows %v, listed %v", len(stored), stored, listed)
			}
		})
	}
}

func TestCompanionStatusStoredRowsNeverExceedTheLimit(t *testing.T) {
	for seed := range uint64(20) {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			h := newCompanionStatusHarness(t)
			rng := rand.New(rand.NewPCG(seed, 0))
			failing := false
			for step := range 150 {
				if rng.IntN(20) == 0 {
					if failing = !failing; failing {
						installFailAuditTrigger(t, h.storeDir)
					} else {
						removeFailAuditTrigger(t, h.storeDir)
					}
				}
				h.advance(time.Duration(rng.IntN(3000)) * time.Millisecond)
				status, body := h.post("mac-1", companionNamed(fmt.Sprintf("c-%02d", rng.IntN(24))))
				if status != http.StatusOK && status != http.StatusConflict {
					t.Fatalf("step %d: status = %d; body: %s", step, status, body)
				}
				if stored := h.storedIDs(); len(stored) > maxCompanionsPerAccount {
					t.Fatalf("step %d: %d rows stored: %v", step, len(stored), stored)
				}
			}
			if failing {
				removeFailAuditTrigger(t, h.storeDir)
			}
			for _, id := range h.listedIDs() {
				h.mustPost("mac-1", companionNamed(id))
			}
			listed := h.listedIDs()
			if stored := h.storedIDs(); !slices.Equal(stored, listed) {
				t.Fatalf("after saves recover: stored %v, listed %v", stored, listed)
			}
			h.restart()
			if got := h.listedIDs(); !slices.Equal(got, listed) {
				t.Fatalf("after a restart = %v, want %v", got, listed)
			}
		})
	}
}

func TestCompanionStatusRetriesAFailedSaveOfAStoredCompanion(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.mustPost("mac-1", companionStatusBody())
	exec := func(statement string) {
		t.Helper()
		raw, err := sql.Open("sqlite", "file:"+filepath.Join(h.storeDir, "showmesh.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = raw.Close() }()
		if _, err := raw.ExecContext(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	savedAt := func() time.Duration {
		t.Helper()
		recs, err := h.st.ListCompanionStatuses(context.Background())
		if err != nil || len(recs) != 1 {
			t.Fatalf("stored = %+v err %v", recs, err)
		}
		return recs[0].LastReportAt.Sub(testNow)
	}
	exec(`CREATE TRIGGER fail_status BEFORE INSERT ON companion_status BEGIN SELECT RAISE(ABORT, 'injected'); END`)
	changed := strings.Replace(companionStatusBody(), `"armed":true`, `"armed":false`, 1)
	h.advance(5 * time.Second)
	h.mustPost("mac-1", changed)
	if got := savedAt(); got != 0 {
		t.Fatalf("saved at %s although saving failed", got)
	}
	exec(`DROP TRIGGER fail_status`)
	h.advance(5 * time.Second)
	h.mustPost("mac-1", changed)
	if got := savedAt(); got != 10*time.Second {
		t.Fatalf("saved at %s, want the next unchanged report to save", got)
	}
}

func TestDeletingAnAccountRemovesItsCompanions(t *testing.T) {
	h := newCompanionStatusHarness(t)
	sub := func() *subscriber { _, s := h.api.Hub.subscribe(false, nil); return s }()
	ctx := context.Background()
	lastFrame := func() *v1.CompanionStatusChangedEvent {
		h.api.Hub.render(ctx)
		var last *v1.CompanionStatusChangedEvent
		for {
			select {
			case pf := <-sub.frames:
				if pf.event == "companionStatus.changed" {
					last = pf.companionStatus
				}
			default:
				return last
			}
		}
	}
	h.mustPost("mac-1", companionStatusBody())
	if ev := lastFrame(); ev == nil || len(ev.Companions) != 1 {
		t.Fatalf("frame before the delete = %+v", ev)
	}
	select {
	case <-h.api.Hub.notifyCh:
	default:
	}
	if status, body := deletePrincipalRequest(t, h.api.Handler, h.ids["mac-1"], `{"confirm":true}`, h.auth["admin-1"]); status != http.StatusNoContent {
		t.Fatalf("delete status = %d; body: %s", status, body)
	}
	if got := h.listedIDs(); len(got) != 0 {
		t.Fatalf("listed after the delete = %v", got)
	}
	select {
	case <-h.api.Hub.notifyCh:
	default:
		t.Error("the stream was not told about the delete")
	}
	if ev := lastFrame(); ev == nil || len(ev.Companions) != 0 {
		t.Fatalf("frame after the delete = %+v, want an empty list", ev)
	}
	if ev := lastFrame(); ev != nil {
		t.Fatalf("the empty list was sent twice: %+v", ev)
	}
	if _, err := h.api.Hub.companionStatus.record(ctx, store.CompanionStatusRecord{PrincipalID: h.ids["mac-1"], CompanionID: "booth", LastReportAt: h.now()},
		v1.CompanionFacts{}, nil); !errors.Is(err, errCompanionAccountDeleted) {
		t.Errorf("a report already past sign-in: err = %v, want errCompanionAccountDeleted", err)
	}
	h.restart()
	if got := h.listedIDs(); len(got) != 0 {
		t.Fatalf("listed after a restart = %v", got)
	}
}

func TestCompanionStatusRateComparison(t *testing.T) {
	cases := map[string]struct{ show, state, rate, age, want string }{
		"match":                     {"30", "locked", `"30"`, "40", "match"},
		"29.97 non-drop matches":    {"29.97", "locked", `"29.97-ndf"`, "40", "match"},
		"mismatch":                  {"30", "locked", `"25"`, "40", "mismatch"},
		"29.97 drop-frame differs":  {"29.97", "locked", `"29.97-df"`, "40", "mismatch"},
		"frame at the limit":        {"30", "locked", `"25"`, "1000", "mismatch"},
		"old frame":                 {"30", "locked", `"25"`, "1001", "not_comparable"},
		"very old frame":            {"30", "locked", `"25"`, "9223372036854775807", "not_comparable"},
		"no frame":                  {"30", "locked", `"25"`, "null", "not_comparable"},
		"negative age":              {"30", "locked", `"25"`, "-1", "not_comparable"},
		"no timecode":               {"30", "no-lock", `"25"`, "40", "not_comparable"},
		"unknown timecode state":    {"30", "dreaming", `"25"`, "40", "not_comparable"},
		"no rate detected":          {"30", "locked", `null`, "40", "not_comparable"},
		"rate this API cannot name": {"30", "locked", `"60"`, "40", "not_comparable"},
		"no show rate":              {"", "locked", `"25"`, "40", "not_comparable"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newCompanionStatusHarness(t)
			if tc.show != "" {
				h.setShowRate(tc.show)
			}
			answer := h.mustPost("mac-1", companionTimecodeBody(tc.state, tc.rate, tc.age, ""))
			if tc.show != "" && (answer.ShowTimecode.State != "set" || *answer.ShowTimecode.FrameRate != tc.show) {
				t.Errorf("answer's show rate = %+v, want %s", answer.ShowTimecode, tc.show)
			}
			got := h.only().RateComparison
			if got.Result != tc.want || got.Message == "" {
				t.Errorf("comparison = %+v, want %s", got, tc.want)
			}
		})
	}
	unreadable := compareCompanionRate(true, &v1.CompanionFacts{}, v1.CompanionShowTimecode{State: showTimecodeUnreadable})
	if unreadable.Result != "not_comparable" || !strings.Contains(unreadable.Message, "could not be read") {
		t.Errorf("unreadable show rate = %+v", unreadable)
	}
}

func TestCompanionStatusAcceptsWhatItDoesNotKnow(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.mustPost("mac-1", `{"schemaVersion":1,"companionId":"booth","name":"Booth","weather":{"wet":true},
		"capabilities":[{"id":"sleep","version":1,"extra":1}],
		"resolumeSupervision":{"state":"napping","mood":"calm"},"timecode":{"state":"dreaming","detectedFrameRate":"60"}}`)
	f := h.only().Current
	if f.Arming.State != "unknown" || f.Resolume.State != "unknown" || f.Resolume.ReportedState != "napping" ||
		f.Timecode.State != "unknown" || f.Timecode.ReportedState != "dreaming" || *f.Timecode.DetectedFrameRate != "unknown" {
		t.Errorf("facts = %+v", f)
	}
	h.mustPost("mac-1", `{"schemaVersion":1,"companionId":"booth","name":"Booth"}`)
	if f = h.only().Current; f.Arming.State != "unknown" || f.Resolume.State != "unknown" || f.Timecode.State != "unknown" {
		t.Errorf("a bare report = %+v, want everything unknown", f)
	}
}

func TestCompanionStatusBoundsEveryText(t *testing.T) {
	long := strings.Repeat("é", 2000)
	f := companionFactsFromReport(v1.CompanionStatusReportRequest{
		Version: long, Capabilities: []v1.CompanionCapability{{ID: long}},
		Arming:   &v1.CompanionArmingReportRequest{Reason: "line\nbreak " + long},
		Resolume: &v1.CompanionResolumeReportRequest{State: long, Reason: long},
		Timecode: &v1.CompanionTimecodeReportRequest{State: long, Reason: long, DetectedFrameRate: &long},
	})
	for name, got := range map[string]struct {
		text string
		want int
	}{
		"version": {f.Version, 64}, "capability": {f.Capabilities[0].ID, 64}, "arming reason": {f.Arming.Reason, 512},
		"resolume word": {f.Resolume.ReportedState, 64}, "resolume reason": {f.Resolume.Reason, 512},
		"timecode word": {f.Timecode.ReportedState, 64}, "timecode reason": {f.Timecode.Reason, 512},
		"rate": {*f.Timecode.DetectedFrameRate, len("unknown")},
	} {
		if len([]rune(got.text)) != got.want || strings.Contains(got.text, "\n") {
			t.Errorf("%s is %d characters, want %d on one line", name, len([]rune(got.text)), got.want)
		}
	}
}

func TestCompanionStatusRefusesBadInput(t *testing.T) {
	h := newCompanionStatusHarness(t)
	replace := func(from, to string) string { return strings.Replace(companionStatusBody(), from, to, 1) }
	capabilities := func(n int) string {
		return replace(`[{"id":"process.supervise","version":1}]`, "["+strings.TrimSuffix(strings.Repeat("{},", n), ",")+"]")
	}
	cases := map[string]struct {
		body string
		want int
	}{
		"33 capabilities": {capabilities(33), http.StatusBadRequest},
		"fractional age":  {replace(`"lastFrameAgeMs":40`, `"lastFrameAgeMs":40.5`), http.StatusBadRequest},
		"numeric rate":    {replace(`"detectedFrameRate":"30"`, `"detectedFrameRate":30`), http.StatusBadRequest},
		"not json":        {"{", http.StatusBadRequest},
		"trailing json":   {companionStatusBody() + "{}", http.StatusBadRequest},
		"other schema":    {replace(`"schemaVersion":1`, `"schemaVersion":2`), http.StatusBadRequest},
		"bad id":          {replace(`"booth"`, `"booth mac"`), http.StatusBadRequest},
		"blank name":      {replace(`"Booth Mac"`, `" \n "`), http.StatusBadRequest},
		"long name":       {replace(`"Booth Mac"`, `"`+strings.Repeat("a", 129)+`"`), http.StatusBadRequest},
		"too large":       {replace("0.3.0", strings.Repeat("a", maxCompanionStatusRequestBodyBytes)), http.StatusRequestEntityTooLarge},
	}
	for name, tc := range cases {
		if status, body := h.post("mac-1", tc.body); status != tc.want {
			t.Errorf("%s: status = %d, want %d; body: %s", name, status, tc.want, body)
		}
	}
	if got := h.list().Companions; len(got) != 0 {
		t.Errorf("a refused report was kept: %+v", got)
	}
	h.mustPost("mac-1", capabilities(32))
}

func TestCompanionStatusKeepsTwoAccountsWithOneNameApart(t *testing.T) {
	h := newCompanionStatusHarness(t)
	h.mustPost("mac-1", companionStatusBody())
	h.mustPost("mac-2", strings.Replace(companionStatusBody(), `"armed":true`, `"armed":false`, 1))
	got := h.list().Companions
	if len(got) != 2 || got[0].NameConflict == nil || got[1].NameConflict == nil {
		t.Fatalf("companions = %+v, want two that each name the conflict", got)
	}
	arming := map[string]string{}
	for _, c := range got {
		arming[c.PrincipalName] = c.Current.Arming.State
	}
	if arming["mac-1"] != "armed" || arming["mac-2"] != "disarmed" {
		t.Fatalf("arming by account = %v", arming)
	}
}

func TestCompanionStatusLimitsCompanionsPerAccount(t *testing.T) {
	h := newCompanionStatusHarness(t)
	named := func(i int) string {
		return strings.Replace(companionStatusBody(), `"booth"`, fmt.Sprintf(`"booth-%02d"`, i), 1)
	}
	for i := range maxCompanionsPerAccount {
		h.mustPost("mac-1", named(i))
	}
	if status, body := h.post("mac-1", named(99)); status != http.StatusConflict {
		t.Fatalf("one too many status = %d, want 409; body: %s", status, body)
	}
	h.advance(companionStatusNotReporting)
	for i := 1; i < maxCompanionsPerAccount; i++ {
		h.mustPost("mac-1", named(i))
	}
	h.mustPost("mac-1", named(99))
	h.restart()
	got := h.list().Companions
	if len(got) != maxCompanionsPerAccount || got[0].CompanionID != "booth-01" {
		t.Fatalf("%d companions starting with %s, want the silent booth-00 replaced", len(got), got[0].CompanionID)
	}
}

func TestCompanionStatusRequiresCompanionScope(t *testing.T) {
	h := newCompanionStatusHarness(t)
	if status, body := h.post("operator-1", companionStatusBody()); status != http.StatusForbidden {
		t.Errorf("operator status = %d, want 403; body: %s", status, body)
	}
	if status, body := h.post("nobody", companionStatusBody()); status != http.StatusUnauthorized {
		t.Errorf("anonymous status = %d, want 401; body: %s", status, body)
	}
}

func TestCompanionStatusReadNeedsObservationReadWhenReadsAreClosed(t *testing.T) {
	h := newCompanionStatusHarness(t)
	deps := assetsTestDeps(t, h.svc, h.st)
	deps.CompanionStatus = h.st
	h.api = New(deps, Options{Clock: h.now, Logger: testLogger(), CloseReads: true})
	for account, want := range map[string]int{"operator-1": http.StatusOK, "mac-1": http.StatusForbidden, "nobody": http.StatusUnauthorized} {
		resp, body := doRawRequest(t, h.api.Handler, newJSONRequest(t, http.MethodGet, companionStatusPath, "", h.auth[account]))
		if resp.StatusCode != want {
			t.Errorf("%s status = %d, want %d; body: %s", account, resp.StatusCode, want, body)
		}
	}
}

// Every write in the public contract is tried with a companion's token.
func TestCompanionRoleIsRefusedOnEveryOtherWrite(t *testing.T) {
	h := newCompanionStatusHarness(t)
	raw, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	// The companion's own reports, and the writes that need no scope.
	open := map[string]bool{
		"POST /companion-status": true, "POST /companion-reports": true,
		"POST /session": true, "DELETE /session": true, "POST /bootstrap": true,
		"POST /node-enrollments/redeem": true, "POST /integrations/fpp/pairing/claim": true,
	}
	param := regexp.MustCompile(`\{[^}]+\}`)
	tried := 0
	for path, methods := range doc.Paths {
		for method := range methods {
			method = strings.ToUpper(method)
			switch method {
			case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
			default:
				continue
			}
			if open[method+" "+path] {
				continue
			}
			tried++
			url := "/api/v1" + param.ReplaceAllString(path, "x")
			resp, body := doRawRequest(t, h.api.Handler, newJSONRequest(t, method, url, "{}", h.auth["mac-1"]))
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s = %d, want 403; body: %.200s", method, path, resp.StatusCode, body)
			}
		}
	}
	if tried < 50 {
		t.Fatalf("only %d writes were tried", tried)
	}
}

func TestCompanionStatusLeavesNightReadinessUnchanged(t *testing.T) {
	advance, now := mutableClock(testNow)
	svc, st, _ := newTestIdentityServiceWithStore(t, now)
	adminToken := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	opToken := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "operator-1", identity.RoleOperator).ID)
	macToken := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "mac-1", identity.RoleCompanion).ID)
	deps, _ := nightControlTestDeps(svc, st)
	deps.FPP = nightWireFPPForReadiness(t)
	deps.AssetBackend = nightTestAssetBackend(t)
	deps.CompanionStatus = st
	api := New(deps, Options{Clock: now, Logger: testLogger(), NightReadinessMaxAge: time.Hour})
	mustPutShow(t, api, adminToken, "halloween-2026", `{"name":"halloween-2026"}`)
	mustPutShowAction(t, api, adminToken, "lighting-fade-out", validShowActionFPPBody)
	mustCreateNightSessionFSEQAsset(t, st, deps.AssetBackend, "halloween-2026", "resting-loop", "player-01")
	mustPutNightSession(t, api, adminToken, "halloween-main", validNightSessionBody)
	mustActivateNightSession(t, api, adminToken, "halloween-main")
	mustNightCommand(t, api, opToken, "prepare-site")

	readiness := func() v1.NightReadiness {
		r := mustNightCommand(t, api, opToken, "run-readiness").Session.Readiness
		r.EpochID, r.CompletedAt = "", ""
		return r
	}
	without := readiness()
	if without.Outcome == "" || len(without.Checks) == 0 {
		t.Fatalf("readiness without a companion = %+v, want a real result", without)
	}
	resp, body := doRawRequest(t, api.Handler, newJSONRequest(t, http.MethodPost, companionStatusPath, companionStatusBody(),
		map[string]string{"Authorization": "Bearer " + macToken}))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST status = %d; body: %s", resp.StatusCode, body)
	}
	advance(companionStatusNotReporting)
	if stopped := readiness(); !reflect.DeepEqual(without, stopped) {
		t.Fatalf("readiness changed with a stopped companion:\n%+v\n%+v", without, stopped)
	}
}

func TestOpenAPICompanionStatusResponsesMatchRealResponses(t *testing.T) {
	c := newOpenAPICompiler(t)
	h := newCompanionStatusHarness(t)
	check := func() {
		t.Helper()
		_, body := doRawRequest(t, h.api.Handler, newJSONRequest(t, http.MethodGet, companionStatusPath, "", nil))
		assertMatchesSchema(t, c, "CompanionStatusListResponse", body)
	}
	check()
	assertMatchesSchema(t, c, "CompanionStatusReportRequest", []byte(companionStatusBody()))
	_, body := h.post("mac-1", companionStatusBody())
	assertMatchesSchema(t, c, "CompanionStatusReportResponse", []byte(body))
	h.setShowRate("25")
	h.mustPost("mac-2", companionStatusBody())
	check()
	h.advance(time.Minute)
	check()
}

func TestStreamSendsCompanionStatusOnlyOnARealChange(t *testing.T) {
	c := newOpenAPICompiler(t)
	h := newCompanionStatusHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub := func() *subscriber { _, s := h.api.Hub.subscribe(false, nil); return s }()
	frames := func() []v1.CompanionStatusChangedEvent {
		t.Helper()
		h.api.Hub.render(ctx)
		var out []v1.CompanionStatusChangedEvent
		for {
			select {
			case pf := <-sub.frames:
				if pf.event == "companionStatus.changed" {
					_, payload := pf.materialize(1)
					raw, err := json.Marshal(payload)
					if err != nil {
						t.Fatal(err)
					}
					assertMatchesSchema(t, c, "CompanionStatusChangedEvent", raw)
					out = append(out, payload.(v1.CompanionStatusChangedEvent))
				}
			default:
				return out
			}
		}
	}
	noLock := func(level, age string) string {
		return companionTimecodeBody("no-lock", "null", age, "Observed level: "+level+".")
	}
	if got := frames(); len(got) != 0 {
		t.Fatalf("frames with no companion = %+v", got)
	}
	h.mustPost("mac-1", noLock("0.41", "300"))
	if got := frames(); len(got) != 1 {
		t.Fatalf("%d frames for the first report, want 1", len(got))
	}
	h.advance(5 * time.Second)
	h.mustPost("mac-1", noLock("0.97", "5300"))
	if got := frames(); len(got) != 0 {
		t.Fatalf("a repeated report sent %+v", got)
	}
	h.mustPost("mac-1", companionStatusBody())
	if got := frames(); len(got) != 1 || got[0].Companions[0].Current.Timecode.State != "locked" {
		t.Fatalf("frames for a change = %+v", got)
	}
	h.advance(companionStatusNotReporting)
	if got := frames(); len(got) != 1 || got[0].Companions[0].Reporting || got[0].Companions[0].Current != nil {
		t.Fatalf("frames for silence = %+v", got)
	}
	h.setShowRate("25")
	if got := frames(); len(got) != 1 || got[0].ShowTimecode.State != "set" {
		t.Fatalf("frames for a new show rate = %+v", got)
	}
}

func TestStreamCompanionStatusReachesAConnectedClient(t *testing.T) {
	h := newCompanionStatusHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.api.Hub.Run(ctx)
	srv := httptest.NewServer(h.api.Handler)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	r := bufio.NewReader(resp.Body)
	if event, _ := readEventWithTimeout(t, r, 5*time.Second); event != "stream.start" {
		t.Fatalf("first event = %q", event)
	}
	h.mustPost("mac-1", companionStatusBody())
	for range 10 {
		if event, _ := readEventWithTimeout(t, r, 5*time.Second); event == "companionStatus.changed" {
			return
		}
	}
	t.Fatal("no companionStatus.changed frame arrived")
}
