package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fppConnectRegisterRequest is one recorded POST /api/v1/assets request:
// every field part, in the order it arrived, plus the file part's name and
// bytes and the Authorization header.
type fppConnectRegisterRequest struct {
	fieldOrder []string
	fields     map[string]string
	fileName   string
	fileBytes  []byte
	auth       string
}

// newFPPConnectRegisterFake builds an httptest.Server standing in for the
// coordinator's POST /api/v1/assets, recording every request it receives
// and answering however respond decides. The file part is read directly
// from the multipart stream (never buffered by net/http's own form-parsing,
// which would defeat the point of asserting streaming behavior).
func newFPPConnectRegisterFake(t *testing.T, respond func(req fppConnectRegisterRequest) (status int, body string)) (*httptest.Server, func() []fppConnectRegisterRequest) {
	t.Helper()
	var mu sync.Mutex
	var received []fppConnectRegisterRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/assets" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("fake assets API: request is not multipart: %v", err)
			http.Error(w, "not multipart", http.StatusBadRequest)
			return
		}
		rec := fppConnectRegisterRequest{fields: map[string]string{}, auth: r.Header.Get("Authorization")}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("fake assets API: reading a part: %v", err)
				http.Error(w, "bad multipart body", http.StatusBadRequest)
				return
			}
			name := part.FormName()
			data, err := io.ReadAll(part)
			if err != nil {
				t.Errorf("fake assets API: reading part %q: %v", name, err)
				http.Error(w, "bad multipart part", http.StatusBadRequest)
				return
			}
			if name == "file" {
				rec.fileName = part.FileName()
				rec.fileBytes = data
				continue
			}
			rec.fieldOrder = append(rec.fieldOrder, name)
			rec.fields[name] = string(data)
		}

		mu.Lock()
		received = append(received, rec)
		mu.Unlock()

		status, body := respond(rec)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))

	return srv, func() []fppConnectRegisterRequest {
		mu.Lock()
		defer mu.Unlock()
		out := make([]fppConnectRegisterRequest, len(received))
		copy(out, received)
		return out
	}
}

// assetResponseBody builds a minimal POST /api/v1/assets 200 body
// (api/openapi.yaml's AssetResponse/Asset schemas), narrowed to the fields
// this seam reads.
func assetResponseBody(t *testing.T, id, contentHash string, rolledBack bool) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"serverTime": time.Now().UTC().Format(time.RFC3339),
		"asset": map[string]any{
			"id":          id,
			"contentHash": contentHash,
		},
		"rolledBack": rolledBack,
	})
	if err != nil {
		t.Fatalf("encoding a fake AssetResponse: %v", err)
	}
	return string(body)
}

// problemBody builds a minimal RFC 9457 application/problem+json body
// (api/openapi.yaml's Problem schema), narrowed to the fields this seam
// records verbatim.
func problemBody(t *testing.T, problemType, detail string) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"type":       problemType,
		"detail":     detail,
		"serverTime": time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("encoding a fake Problem: %v", err)
	}
	return string(body)
}

// Millisecond-scale stand-ins for the real 10s initial / 5m max backoff, set on
// one registrar's initialBackoff/maxBackoff so other tests' retry loops stay
// quiet. fppConnectWaitPastBackoff sleeps past several of these intervals.
const (
	fppConnectTestBackoff    = 10 * time.Millisecond
	fppConnectTestMaxBackoff = 100 * time.Millisecond
)

func fppConnectWaitPastBackoff() { time.Sleep(250 * time.Millisecond) }

// Retry loops are canceled at test cleanup, and the push callback mirrors
// agent.go (RebindPendingShowIDs, then Wake). Backoff is the production one;
// set reg.initialBackoff/reg.maxBackoff right after this call for the fast one.
func newTestFPPConnectRegistrar(t *testing.T, held *fppConnectHeldStore, coordinatorBaseURL, token string) (*fppConnectRegistrar, *fppConnectState, chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	state := newFPPConnectState()
	state.SetCoordinatorBaseURL(coordinatorBaseURL)

	trigger := make(chan struct{}, 1)
	reg := newFPPConnectRegistrar(ctx, held, state, "node-1", token, func() {
		select {
		case trigger <- struct{}{}:
		default:
		}
	}, time.Now, discardLogger())
	held.SetOnHeld(reg.OnHeld)
	state.SetOnPush(func() {
		held.RebindPendingShowIDs(state.ShowID)
		reg.Wake()
	})
	return reg, state, trigger
}

// uploadAndBind uploads data as a single chunk to dir/name against a fresh
// xLights-facing test listener over held, with an already-known active
// show so the file binds on completion (FC2's own established pattern,
// see TestFPPConnectUploadActiveShowFallback).
func uploadAndBind(t *testing.T, held *fppConnectHeldStore, dir, name string, data []byte) fppConnectHeldRecord {
	t.Helper()
	view := fakeFPPConnectView{
		enabled: true, activeShowName: "Halloween", activeShowKnown: true, activeShowEver: true,
		shows: []fppConnectShowIDName{{ID: "halloween-2026", Name: "Halloween"}},
	}
	srv := startFPPConnectTestServer(t, view, "node-1", held)
	defer srv.Close()

	if resp, body := patchChunk(t, srv, dir, name, 0, int64(len(data)), data); resp.StatusCode != http.StatusOK {
		t.Fatalf("upload: status = %d, body=%s", resp.StatusCode, body)
	}
	rec, ok := findHeldRecord(t, held, dir, name)
	if !ok {
		t.Fatalf("no held record for %s/%s after upload", dir, name)
	}
	if !rec.Bound {
		t.Fatalf("held record for %s/%s is not bound: %+v", dir, name, rec)
	}
	return rec
}

// waitForRegistrationState polls held for dir/name's record until its
// RegistrationState equals want or a short deadline passes.
func waitForRegistrationState(t *testing.T, held *fppConnectHeldStore, dir, name, want string) fppConnectHeldRecord {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var last fppConnectHeldRecord
	var lastOK bool
	for time.Now().Before(deadline) {
		rec, ok := findHeldRecord(t, held, dir, name)
		last, lastOK = rec, ok
		if ok && rec.RegistrationState == want {
			return rec
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s/%s RegistrationState = %q; last observed = %+v (found=%v)", dir, name, want, last, lastOK)
	return fppConnectHeldRecord{}
}

// waitForInventoryTrigger blocks on trigger for waitForRegistrationState's
// own 3 second deadline (failing t with notFiredMsg on timeout), then
// drains it for a short quiet window to confirm it fires only once.
func waitForInventoryTrigger(t *testing.T, trigger chan struct{}, notFiredMsg string) {
	t.Helper()
	select {
	case <-trigger:
	case <-time.After(3 * time.Second):
		t.Fatal(notFiredMsg)
	}
	select {
	case <-trigger:
		t.Fatal("inventory trigger fired more than once")
	case <-time.After(100 * time.Millisecond):
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestFPPConnectRegisterCompletedBoundFileRegisters is this seam's headline
// test: a completed, bound upload produces exactly one POST
// /api/v1/assets with the required field order, the bearer token, and a
// file part matching the held bytes; on 200 the record carries the asset
// id and the inventory trigger fires exactly once.
func TestFPPConnectRegisterCompletedBoundFileRegisters(t *testing.T) {
	held, _ := newTestHeldStore(t)

	data := bytes.Repeat([]byte("F"), 40)
	wantHash := sha256Hex(data)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		return http.StatusOK, assetResponseBody(t, "asset-1", wantHash, false)
	})
	defer fakeSrv.Close()

	_, _, trigger := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "test-token")

	uploadAndBind(t, held, "sequences", "Test.fseq", data)

	rec := waitForRegistrationState(t, held, "sequences", "Test.fseq", fppConnectRegistrationRegistered)
	if rec.RegistrationAssetID != "asset-1" {
		t.Fatalf("RegistrationAssetID = %q, want asset-1", rec.RegistrationAssetID)
	}

	reqs := requests()
	if len(reqs) != 1 {
		t.Fatalf("registration requests = %d, want exactly 1: %+v", len(reqs), reqs)
	}
	req := reqs[0]
	wantOrder := []string{"show", "sequence", "mediaType", "targetKind", "target"}
	if !equalStringSlices(req.fieldOrder, wantOrder) {
		t.Fatalf("field order = %v, want %v", req.fieldOrder, wantOrder)
	}
	if req.fields["show"] != "halloween-2026" || req.fields["sequence"] != "test" ||
		req.fields["mediaType"] != "fseq" || req.fields["targetKind"] != "node" || req.fields["target"] != "node-1" {
		t.Fatalf("fields = %+v, want show=halloween-2026 sequence=test mediaType=fseq targetKind=node target=node-1", req.fields)
	}
	if req.auth != "Bearer test-token" {
		t.Fatalf("Authorization = %q, want %q", req.auth, "Bearer test-token")
	}
	if !bytes.Equal(req.fileBytes, data) {
		t.Fatal("file part bytes do not match the held file")
	}

	waitForInventoryTrigger(t, trigger, "inventory trigger did not fire after a successful registration")
}

// TestFPPConnectRegisterUnboundFileProducesNoRequest proves an unbound held
// file (no active show ever pushed) never reaches the registration
// endpoint at all, and its RegistrationState stays empty rather than
// "pending" (ADR-030 decision 5 extended: an unresolved binding registers
// nothing and must never read as awaiting registration).
func TestFPPConnectRegisterUnboundFileProducesNoRequest(t *testing.T) {
	held, _ := newTestHeldStore(t)

	var requestCount int32
	fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		atomic.AddInt32(&requestCount, 1)
		return http.StatusOK, "{}"
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	view := fakeFPPConnectView{enabled: true} // never pushed an active show
	srv := startFPPConnectTestServer(t, view, "node-1", held)
	defer srv.Close()
	if resp, body := patchChunk(t, srv, "sequences", "Orphan.fseq", 0, 3, []byte("abc")); resp.StatusCode != http.StatusOK {
		t.Fatalf("upload: status = %d, body=%s", resp.StatusCode, body)
	}
	rec, ok := findHeldRecord(t, held, "sequences", "Orphan.fseq")
	if !ok || rec.Bound {
		t.Fatalf("expected an unbound held record, got %+v (found=%v)", rec, ok)
	}

	time.Sleep(100 * time.Millisecond)
	if rec, ok = findHeldRecord(t, held, "sequences", "Orphan.fseq"); !ok || rec.RegistrationState != "" {
		t.Fatalf("RegistrationState = %q, want empty for an unbound file", rec.RegistrationState)
	}
	if got := atomic.LoadInt32(&requestCount); got != 0 {
		t.Fatalf("registration requests = %d, want 0 for an unbound file", got)
	}
}

// TestFPPConnectRegisterPartialUploadProducesNoRequest proves an
// interrupted upload (FC2's own case, ADR-030 decision 5) produces no held
// record at all, so nothing ever reaches the registration endpoint.
func TestFPPConnectRegisterPartialUploadProducesNoRequest(t *testing.T) {
	held, _ := newTestHeldStore(t)

	var requestCount int32
	fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		atomic.AddInt32(&requestCount, 1)
		return http.StatusOK, "{}"
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	view := fakeFPPConnectView{enabled: true, activeShowName: "Halloween", activeShowKnown: true, activeShowEver: true}
	srv := startFPPConnectTestServer(t, view, "node-1", held)
	defer srv.Close()

	data := bytes.Repeat([]byte("X"), 30)
	if resp, body := patchChunk(t, srv, "sequences", "Partial.fseq", 0, 30, data[0:10]); resp.StatusCode != http.StatusOK {
		t.Fatalf("chunk 1: status = %d, body=%s", resp.StatusCode, body)
	}
	// Chunk 2 and 3 are never sent: the upload stops here.

	if _, ok := findHeldRecord(t, held, "sequences", "Partial.fseq"); ok {
		t.Fatal("a held record exists for an interrupted upload, want none")
	}
	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt32(&requestCount); got != 0 {
		t.Fatalf("registration requests = %d, want 0 for a partial upload", got)
	}
}

// TestFPPConnectRegisterRetriesAfterCoordinatorComesUp proves a coordinator
// that is unreachable at upload time leaves the record pending (never
// deleting the held file), and that the retry loop, woken explicitly
// rather than waiting out its backoff, registers successfully once the
// coordinator comes up on the same address.
func TestFPPConnectRegisterRetriesAfterCoordinatorComesUp(t *testing.T) {
	held, _ := newTestHeldStore(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserving an address: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("releasing the reserved address: %v", err)
	}
	baseURL := "http://" + addr

	reg, _, _ := newTestFPPConnectRegistrar(t, held, baseURL, "")

	data := bytes.Repeat([]byte("D"), 20)
	uploadAndBind(t, held, "sequences", "Down.fseq", data)

	pending := waitForRegistrationState(t, held, "sequences", "Down.fseq", fppConnectRegistrationPending)
	if pending.RegistrationReason == "" {
		t.Fatal("RegistrationReason is empty while pending, want the transport error")
	}
	if _, err := os.Stat(held.HeldFilePath("sequences", "Down.fseq")); err != nil {
		t.Fatalf("held file missing while pending: %v", err)
	}

	wantHash := pending.ContentHash
	ln2, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("re-binding the reserved address: %v", err)
	}
	fakeSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(assetResponseBody(t, "asset-down", wantHash, false)))
	})}
	go func() { _ = fakeSrv.Serve(ln2) }()
	t.Cleanup(func() { _ = fakeSrv.Close() })

	reg.Wake()
	waitForRegistrationState(t, held, "sequences", "Down.fseq", fppConnectRegistrationRegistered)
}

// TestFPPConnectRegisterEmptyBaseURLPendingUntilConfigured proves an empty
// coordinatorBaseUrl (never pushed, or pushed empty) leaves the record
// pending with a "not configured" reason and sends no request at all, and
// that a fresh "fppconnect.configure" push carrying a real URL (simulated
// here exactly as fppconnectops.go's configure operation does it:
// SetCoordinatorBaseURL then notifyPush) wakes the retry loop immediately.
func TestFPPConnectRegisterEmptyBaseURLPendingUntilConfigured(t *testing.T) {
	held, _ := newTestHeldStore(t)

	data := bytes.Repeat([]byte("E"), 12)
	wantHash := sha256Hex(data)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		return http.StatusOK, assetResponseBody(t, "asset-2", wantHash, false)
	})
	defer fakeSrv.Close()

	_, state, _ := newTestFPPConnectRegistrar(t, held, "", "") // no coordinatorBaseUrl yet

	uploadAndBind(t, held, "sequences", "NoURL.fseq", data)

	pending := waitForRegistrationState(t, held, "sequences", "NoURL.fseq", fppConnectRegistrationPending)
	if !strings.Contains(pending.RegistrationReason, "not configured") {
		t.Fatalf("RegistrationReason = %q, want it to say the coordinator base URL is not configured", pending.RegistrationReason)
	}
	if got := len(requests()); got != 0 {
		t.Fatalf("registration requests = %d, want 0 while no coordinator base URL is configured", got)
	}

	state.SetCoordinatorBaseURL(fakeSrv.URL)
	state.notifyPush()

	waitForRegistrationState(t, held, "sequences", "NoURL.fseq", fppConnectRegistrationRegistered)
}

// A 400, 403, 405, or 413 is recorded verbatim as a failure and never retried;
// 401 is retryable. The fast backoff is required: with the real 10s initial
// delay, "never retried" passes whether or not the status is terminal.
func TestFPPConnectRegisterTerminalStatusesAreNeverRetried(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		problemType string
		detail      string
	}{
		{"400", http.StatusBadRequest, "invalid-parameter", "sequence is required"},
		{"403", http.StatusForbidden, "forbidden", "missing asset:write"},
		{"405", http.StatusMethodNotAllowed, "method-not-allowed", "POST not accepted here"},
		{"413", http.StatusRequestEntityTooLarge, "payload-too-large", "exceeds the coordinator's upload size bound"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held, _ := newTestHeldStore(t)

			var requestCount int32
			fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
				atomic.AddInt32(&requestCount, 1)
				return tc.status, problemBody(t, tc.problemType, tc.detail)
			})
			defer fakeSrv.Close()

			reg, _, _ := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")
			reg.initialBackoff = fppConnectTestBackoff
			reg.maxBackoff = fppConnectTestMaxBackoff

			uploadAndBind(t, held, "sequences", "Bad.fseq", []byte("payload"))

			failed := waitForRegistrationState(t, held, "sequences", "Bad.fseq", fppConnectRegistrationFailed)
			if failed.RegistrationProblemType != tc.problemType || failed.RegistrationReason != tc.detail {
				t.Fatalf("failure = type=%q reason=%q, want type=%q reason=%q",
					failed.RegistrationProblemType, failed.RegistrationReason, tc.problemType, tc.detail)
			}

			fppConnectWaitPastBackoff()
			if got := atomic.LoadInt32(&requestCount); got != 1 {
				t.Fatalf("registration requests = %d, want exactly 1 (a %d must never be retried)", got, tc.status)
			}
		})
	}
}

// A 401 leaves the record "pending" and a later run with a valid token registers
// it without re-upload. The token is read once at start, so the test restarts
// the registrar rather than mutate its field and race the retry loop.
func TestFPPConnectRegister401IsRetryableAndRecovers(t *testing.T) {
	held, _ := newTestHeldStore(t)

	data := bytes.Repeat([]byte("A"), 12)
	wantHash := sha256Hex(data)

	var requestCount int32
	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		atomic.AddInt32(&requestCount, 1)
		if req.auth == "" {
			return http.StatusUnauthorized, problemBody(t, "unauthorized", "this endpoint requires authentication")
		}
		return http.StatusOK, assetResponseBody(t, "asset-401-fixed", wantHash, false)
	})
	defer fakeSrv.Close()

	// First "process": no token provisioned, matching the shipped install
	// flow's gap.
	ctx1, cancel1 := context.WithCancel(context.Background())
	state1 := newFPPConnectState()
	state1.SetCoordinatorBaseURL(fakeSrv.URL)
	reg1 := newFPPConnectRegistrar(ctx1, held, state1, "node-1", "", func() {}, time.Now, discardLogger())
	reg1.initialBackoff = fppConnectTestBackoff
	reg1.maxBackoff = fppConnectTestMaxBackoff
	held.SetOnHeld(reg1.OnHeld)

	uploadAndBind(t, held, "sequences", "NoToken.fseq", data)

	pending := waitForRegistrationState(t, held, "sequences", "NoToken.fseq", fppConnectRegistrationPending)
	if !strings.Contains(pending.RegistrationReason, "authentication") {
		t.Fatalf("RegistrationReason = %q, want it to mention the missing authentication", pending.RegistrationReason)
	}
	if pending.RegistrationNextRetryAt.IsZero() {
		t.Fatalf("RegistrationNextRetryAt is zero for a pending 401; a corrected credential could never be noticed by this loop's own retry schedule")
	}
	if before := atomic.LoadInt32(&requestCount); before < 1 {
		t.Fatalf("registration requests = %d, want at least 1", before)
	}

	// Operator action: fix agent.env, restart the agent.
	cancel1()
	reg1.Wait()

	reg2, _, _ := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "corrected-token")
	reg2.initialBackoff = fppConnectTestBackoff
	reg2.maxBackoff = fppConnectTestMaxBackoff
	reg2.BootWalk()

	registered := waitForRegistrationState(t, held, "sequences", "NoToken.fseq", fppConnectRegistrationRegistered)
	if registered.RegistrationAssetID != "asset-401-fixed" {
		t.Fatalf("RegistrationAssetID = %q, want %q", registered.RegistrationAssetID, "asset-401-fixed")
	}

	reqs := requests()
	if len(reqs) < 2 {
		t.Fatalf("registration requests = %d, want at least 2 (the original 401 plus a retry that succeeded)", len(reqs))
	}
	if got := reqs[len(reqs)-1].auth; got != "Bearer corrected-token" {
		t.Fatalf("final request Authorization = %q, want %q", got, "Bearer corrected-token")
	}
}

// TestFPPConnectRegister5xxAndStorageFullAreRetried proves a 5xx and a 507
// are both retryable: the first attempt fails, the record goes pending,
// and a woken retry succeeds.
func TestFPPConnectRegister5xxAndStorageFullAreRetried(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusInternalServerError, http.StatusInsufficientStorage} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			held, _ := newTestHeldStore(t)

			data := []byte("retry-me")
			wantHash := sha256Hex(data)

			var attempt int32
			fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
				if atomic.AddInt32(&attempt, 1) == 1 {
					return status, ""
				}
				return http.StatusOK, assetResponseBody(t, "asset-3", wantHash, false)
			})
			defer fakeSrv.Close()

			reg, _, _ := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

			uploadAndBind(t, held, "sequences", "Flaky.fseq", data)

			waitForRegistrationState(t, held, "sequences", "Flaky.fseq", fppConnectRegistrationPending)
			reg.Wake()
			waitForRegistrationState(t, held, "sequences", "Flaky.fseq", fppConnectRegistrationRegistered)

			if got := atomic.LoadInt32(&attempt); got != 2 {
				t.Fatalf("attempts = %d, want 2 (one %d, one success after Wake)", got, status)
			}
		})
	}
}

// The sent "sequence" field, also visible on the held record, is the slugified
// stem, not the raw file name with its spaces, underscores, and uppercase.
func TestFPPConnectRegisterSequenceFieldIsSlugified(t *testing.T) {
	held, _ := newTestHeldStore(t)
	data := []byte("slug-me")
	wantHash := sha256Hex(data)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		return http.StatusOK, assetResponseBody(t, "asset-slug", wantHash, false)
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "sequences", "Halloween Spooky_Scene.fseq", data)

	rec := waitForRegistrationState(t, held, "sequences", "Halloween Spooky_Scene.fseq", fppConnectRegistrationRegistered)
	if rec.LogicalSequence != "halloween-spooky-scene" {
		t.Fatalf("held record LogicalSequence = %q, want halloween-spooky-scene", rec.LogicalSequence)
	}

	reqs := requests()
	if len(reqs) != 1 {
		t.Fatalf("registration requests = %d, want exactly 1", len(reqs))
	}
	if got := reqs[0].fields["sequence"]; got != "halloween-spooky-scene" {
		t.Fatalf("sequence field = %q, want halloween-spooky-scene", got)
	}
}

// A name whose stem slugifies to "" is recorded as a failure with no request
// sent: no retry could ever make an empty sequence valid.
func TestFPPConnectRegisterEmptySlugFailsWithoutRequest(t *testing.T) {
	held, _ := newTestHeldStore(t)

	var requestCount int32
	fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		atomic.AddInt32(&requestCount, 1)
		return http.StatusOK, "{}"
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "sequences", "???.fseq", []byte("data"))

	failed := waitForRegistrationState(t, held, "sequences", "???.fseq", fppConnectRegistrationFailed)
	if !strings.Contains(failed.RegistrationReason, "sequence ID") {
		t.Fatalf("RegistrationReason = %q, want it to mention the missing sequence id", failed.RegistrationReason)
	}
	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt32(&requestCount); got != 0 {
		t.Fatalf("registration requests = %d, want 0 for a name with no valid sequence characters", got)
	}
}

// xLights fires POST /api/playlist/{name} up to twice per target, so binding the
// same file twice must produce exactly one registration request and one
// inventory trigger.
func TestFPPConnectRegisterDoublePlaylistPostRegistersOnce(t *testing.T) {
	held, _ := newTestHeldStore(t)
	data := []byte("bind-twice")
	wantHash := sha256Hex(data)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		return http.StatusOK, assetResponseBody(t, "asset-twice", wantHash, false)
	})
	defer fakeSrv.Close()

	_, _, trigger := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	view := fakeFPPConnectView{enabled: true, showNames: []string{"Halloween"}, shows: []fppConnectShowIDName{{ID: "halloween-2026", Name: "Halloween"}}}
	srv := startFPPConnectTestServer(t, view, "node-1", held)
	defer srv.Close()

	if resp, body := patchChunk(t, srv, "sequences", "Twice.fseq", 0, int64(len(data)), data); resp.StatusCode != http.StatusOK {
		t.Fatalf("upload: status = %d, body=%s", resp.StatusCode, body)
	}

	postBody := []byte(`{"mainPlaylist":[{"sequenceName":"Twice.fseq"}]}`)
	// xLights' own "up to twice per target" playlist POST, fired back to
	// back with no delay: the second call re-fires OnHeld for a record
	// the first call's own registerLoop may still be mid-attempt on.
	for i := 0; i < 2; i++ {
		if resp, body := postPlaylist(t, srv, "Halloween", postBody); resp.StatusCode != http.StatusOK {
			t.Fatalf("POST %d: status = %d, body=%s", i, resp.StatusCode, body)
		}
	}

	waitForRegistrationState(t, held, "sequences", "Twice.fseq", fppConnectRegistrationRegistered)
	// Give any wrongly-started second goroutine a chance to also fire its
	// own request before asserting the count.
	time.Sleep(100 * time.Millisecond)

	reqs := requests()
	if len(reqs) != 1 {
		t.Fatalf("registration requests = %d, want exactly 1", len(reqs))
	}

	waitForInventoryTrigger(t, trigger, "inventory trigger did not fire")
}

// TestFPPConnectRegisterBootWalkRetriesUnregistered proves the startup
// walk resumes a bound-but-unregistered record left over from a previous
// run (the coordinator was unreachable before this node last stopped),
// sends exactly one registration request, and the coordinator's own
// idempotent 200 leaves exactly one held record, now registered. A
// further boot walk against an already-registered record sends no further
// request: this seam's own boot rule leaves a registered record alone.
func TestFPPConnectRegisterBootWalkRetriesUnregistered(t *testing.T) {
	held, dir := newTestHeldStore(t)

	data := bytes.Repeat([]byte("R"), 16)
	wantHash := sha256Hex(data)

	var requestCount int32
	fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		atomic.AddInt32(&requestCount, 1)
		return http.StatusOK, assetResponseBody(t, "asset-4", wantHash, false)
	})
	defer fakeSrv.Close()

	// First "run": the coordinator base URL is not yet configured, so the
	// upload completes bound but stays unregistered.
	newTestFPPConnectRegistrar(t, held, "", "")
	uploadAndBind(t, held, "sequences", "Restarted.fseq", data)
	waitForRegistrationState(t, held, "sequences", "Restarted.fseq", fppConnectRegistrationPending)

	// "Restart": a fresh held store rooted at the same directory (loading
	// the persisted, still-unregistered record from disk), with the
	// coordinator now reachable.
	held2 := newFPPConnectHeldStore(dir, discardLogger())
	reg2, _, _ := newTestFPPConnectRegistrar(t, held2, fakeSrv.URL, "")
	reg2.BootWalk()

	waitForRegistrationState(t, held2, "sequences", "Restarted.fseq", fppConnectRegistrationRegistered)
	if got := atomic.LoadInt32(&requestCount); got != 1 {
		t.Fatalf("registration requests = %d, want exactly 1", got)
	}
	matches := 0
	for _, r := range held2.Held() {
		if r.Dir == "sequences" && r.Name == "Restarted.fseq" {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("held records for Restarted.fseq = %d, want exactly 1", matches)
	}

	// A second restart's boot walk leaves an already-registered record
	// alone: no further request.
	held3 := newFPPConnectHeldStore(dir, discardLogger())
	reg3, _, _ := newTestFPPConnectRegistrar(t, held3, fakeSrv.URL, "")
	reg3.BootWalk()

	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt32(&requestCount); got != 1 {
		t.Fatalf("registration requests after a second boot walk over an already-registered record = %d, want still 1", got)
	}
}

// TestFPPConnectRegisterContentHashMismatchIsFailure proves a coordinator
// response whose content hash does not match FC2's own is recorded as a
// failure, never trusted as a registration.
func TestFPPConnectRegisterContentHashMismatchIsFailure(t *testing.T) {
	held, _ := newTestHeldStore(t)

	fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		return http.StatusOK, assetResponseBody(t, "asset-5", "sha256:0000000000000000000000000000000000000000000000000000000000000000", false)
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "sequences", "Mismatch.fseq", []byte("original-bytes"))

	failed := waitForRegistrationState(t, held, "sequences", "Mismatch.fseq", fppConnectRegistrationFailed)
	if !strings.Contains(failed.RegistrationReason, "content hash") {
		t.Fatalf("RegistrationReason = %q, want it to mention the content hash mismatch", failed.RegistrationReason)
	}
	if failed.RegistrationProblemType != "" {
		t.Fatalf("RegistrationProblemType = %q, want empty for a locally-detected mismatch", failed.RegistrationProblemType)
	}
}

// TestFPPConnectRegisterVideoFileIsSkipped proves a bound videos upload
// never reaches the registration endpoint, and the record says so.
func TestFPPConnectRegisterVideoFileIsSkipped(t *testing.T) {
	held, _ := newTestHeldStore(t)

	var requestCount int32
	fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		atomic.AddInt32(&requestCount, 1)
		return http.StatusOK, "{}"
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "videos", "Clip.mp4", []byte("video-bytes"))

	skipped := waitForRegistrationState(t, held, "videos", "Clip.mp4", fppConnectRegistrationSkipped)
	if want := `videos files are kept on this node and not registered.`; skipped.RegistrationReason != want {
		t.Fatalf("RegistrationReason = %q, want %q", skipped.RegistrationReason, want)
	}
	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt32(&requestCount); got != 0 {
		t.Fatalf("registration requests = %d, want 0 for a videos upload", got)
	}
}

// Shutdown's Wait, called after a registerLoop has started, must block until its
// context is canceled. Wait closes its registrar to later startLoop calls, so
// the nothing-registered case, which returns at once, uses a second registrar.
func TestFPPConnectRegistrarWaitJoinsRegisterLoops(t *testing.T) {
	emptyHeld, _ := newTestHeldStore(t)
	earlyCtx, earlyCancel := context.WithCancel(context.Background())
	t.Cleanup(earlyCancel)
	earlyReg := newFPPConnectRegistrar(earlyCtx, emptyHeld, newFPPConnectState(), "node-1", "", func() {}, time.Now, discardLogger())

	earlyDone := make(chan struct{})
	go func() {
		earlyReg.Wait()
		close(earlyDone)
	}()
	select {
	case <-earlyDone:
	case <-time.After(2 * time.Second):
		t.Fatal("a Wait with nothing registered did not return promptly")
	}

	held, _ := newTestHeldStore(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserving an address: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("releasing the reserved address: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	state := newFPPConnectState()
	state.SetCoordinatorBaseURL("http://" + addr)
	reg := newFPPConnectRegistrar(ctx, held, state, "node-1", "", func() {}, time.Now, discardLogger())
	held.SetOnHeld(reg.OnHeld)

	uploadAndBind(t, held, "sequences", "NeverUp.fseq", []byte("data"))
	waitForRegistrationState(t, held, "sequences", "NeverUp.fseq", fppConnectRegistrationPending)

	// This is agent.go's own shutdown-path call, made after the loop
	// above has already started: it must block on that loop, not return
	// immediately the way the buggy early goroutine's call did.
	waitDone := make(chan struct{})
	go func() {
		reg.Wait()
		close(waitDone)
	}()

	select {
	case <-waitDone:
		t.Fatal("Wait returned before the context was canceled, want it still blocked on the running retry loop")
	case <-time.After(50 * time.Millisecond):
	}

	cancel()

	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Wait did not return within 2s of the context being canceled")
	}
}

// Wait sets closed under the lock startLoop shares, before wg.Wait, so a late
// OnHeld starts no registerLoop and never calls wg.Add after Wait returned,
// which would be sync.WaitGroup misuse. The test drives that state directly.
func TestFPPConnectRegistrarStartLoopRefusesAfterWaitStarted(t *testing.T) {
	held, _ := newTestHeldStore(t)

	var requestCount int32
	fakeSrv, _ := newFPPConnectRegisterFake(t, func(fppConnectRegisterRequest) (int, string) {
		atomic.AddInt32(&requestCount, 1)
		return http.StatusOK, "{}"
	})
	defer fakeSrv.Close()

	reg, _, _ := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	reg.mu.Lock()
	reg.closed = true
	reg.mu.Unlock()

	// held.SetOnHeld(reg.OnHeld) is already wired by newTestFPPConnectRegistrar:
	// this upload's own completeLocked call fires OnHeld the same way a
	// late "fppconnect.configure" push's own call path would, after Wait
	// has already started.
	uploadAndBind(t, held, "sequences", "TooLate.fseq", []byte("late"))

	fppConnectWaitPastBackoff()
	if got := atomic.LoadInt32(&requestCount); got != 0 {
		t.Fatalf("registration requests = %d, want 0: a late OnHeld after Wait started must never register anything", got)
	}
	reg.mu.Lock()
	inFlight := len(reg.inFlight)
	reg.mu.Unlock()
	if inFlight != 0 {
		t.Fatalf("inFlight entries = %d after a late OnHeld post-Wait, want 0", inFlight)
	}

	// wg.Wait must return immediately: nothing was ever Add'ed for the
	// late record, so there is nothing left to join.
	done := make(chan struct{})
	go func() { reg.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("wg.Wait() did not return promptly; a late OnHeld must never call wg.Add")
	}
}

// waitBeforeRetry must pause before a superseded record is retried, or repeated
// supersession spins the retry goroutine hot. Wake() ends the pause early, as it
// does the normal backoff wait.
func TestFPPConnectRegistrarWaitBeforeRetryPausesOnSupersession(t *testing.T) {
	held, _ := newTestHeldStore(t)
	reg, _, _ := newTestFPPConnectRegistrar(t, held, "", "")

	start := time.Now()
	if !reg.waitBeforeRetry(reg.wakeChan()) {
		t.Fatal("waitBeforeRetry returned false with ctx still alive")
	}
	if elapsed := time.Since(start); elapsed < fppConnectSupersededPause {
		t.Fatalf("waitBeforeRetry returned after %v, want at least %v (no hot spin on the superseded continue path)", elapsed, fppConnectSupersededPause)
	}

	wakeStart := time.Now()
	done := make(chan bool, 1)
	go func() { done <- reg.waitBeforeRetry(reg.wakeChan()) }()
	time.Sleep(10 * time.Millisecond)
	reg.Wake()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("waitBeforeRetry returned false after a Wake(), want true")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waitBeforeRetry did not return after Wake()")
	}
	if woke := time.Since(wakeStart); woke >= fppConnectSupersededPause {
		t.Fatalf("waitBeforeRetry took %v after Wake(), want well under fppConnectSupersededPause (%v)", woke, fppConnectSupersededPause)
	}
}

// When http.NewRequestWithContext fails, the multipart writer goroutine must
// never start, or it blocks forever on a pipe nothing reads.
func TestFPPConnectRegisterMalformedBaseURLDoesNotLeakTheWriterGoroutine(t *testing.T) {
	held, _ := newTestHeldStore(t)
	newTestFPPConnectRegistrar(t, held, "http://exa\nmple.com", "")

	baseline := runtime.NumGoroutine()

	uploadAndBind(t, held, "sequences", "Malformed.fseq", []byte("data"))

	pending := waitForRegistrationState(t, held, "sequences", "Malformed.fseq", fppConnectRegistrationPending)
	if !strings.Contains(pending.RegistrationReason, "Cannot build asset registration request") {
		t.Fatalf("RegistrationReason = %q, want it to name the request-build failure", pending.RegistrationReason)
	}

	// baseline was captured before OnHeld started this record's own
	// long-lived retry loop goroutine (which stays alive, backed off,
	// until this test's registrar ctx is canceled at cleanup): +1 accounts
	// for exactly that one expected goroutine. A leaked writer goroutine
	// would show up as a second, unaccounted-for one.
	deadline := time.After(2 * time.Second)
	for {
		if runtime.NumGoroutine() <= baseline+1 {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("goroutine count = %d after a malformed base URL, want close to baseline+1 %d (writer goroutine leak)", runtime.NumGoroutine(), baseline+1)
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// A second upload of (dir, name) completing during the first's registration must
// still register. startLoop allows one loop per key, so that loop treats the
// setter's false return as "pick up the new record", not "give up".
func TestFPPConnectRegisterSupersedingUploadDuringInFlightAttemptStillRegisters(t *testing.T) {
	held, _ := newTestHeldStore(t)

	v1Data := []byte("version-one")
	v2Data := []byte("version-two-is-longer")
	v1Hash := sha256Hex(v1Data)
	v2Hash := sha256Hex(v2Data)

	v1RequestReceived := make(chan struct{})
	v2Bound := make(chan struct{})

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		gotHash := sha256Hex(req.fileBytes)
		switch gotHash {
		case v1Hash:
			close(v1RequestReceived)
			<-v2Bound // hold this response until v2 has already superseded the record
			return http.StatusOK, assetResponseBody(t, "asset-v1", v1Hash, false)
		case v2Hash:
			return http.StatusOK, assetResponseBody(t, "asset-v2", v2Hash, false)
		default:
			t.Errorf("unexpected file bytes hash %q in a registration request", gotHash)
			return http.StatusInternalServerError, ""
		}
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "sequences", "Race.fseq", v1Data)
	select {
	case <-v1RequestReceived:
	case <-time.After(2 * time.Second):
		t.Fatal("v1's registration request never reached the fake coordinator")
	}

	// v2 completes (and binds) while v1's own request is still blocked
	// server-side. startLoop's in-flight guard means this does NOT start
	// a second registerLoop for "sequences/Race.fseq": v1's own loop is
	// the only thing that can ever register these bytes now.
	uploadAndBind(t, held, "sequences", "Race.fseq", v2Data)
	close(v2Bound)

	rec := waitForRegistrationState(t, held, "sequences", "Race.fseq", fppConnectRegistrationRegistered)
	if rec.ContentHash != v2Hash || rec.RegistrationAssetID != "asset-v2" {
		t.Fatalf("record = %+v, want it registered as v2 (hash %q, asset asset-v2)", rec, v2Hash)
	}

	reqs := requests()
	if len(reqs) != 2 {
		t.Fatalf("registration requests = %d, want exactly 2 (v1's superseded attempt, then v2's)", len(reqs))
	}
}

// A BindShow during an in-flight attempt keeps the ContentHash, so the setters
// also check (ShowID, LogicalSequence). The stale write is refused and
// registerLoop attempts again under the new identity.
func TestFPPConnectRegisterRebindDuringInFlightAttemptRegistersUnderNewIdentity(t *testing.T) {
	held, _ := newTestHeldStore(t)

	aRequestReceived := make(chan struct{})
	rebindDone := make(chan struct{})

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		hash := sha256Hex(req.fileBytes)
		if req.fields["show"] == "halloween-2026" {
			close(aRequestReceived)
			<-rebindDone // hold this response until the rebind has landed
		}
		return http.StatusOK, assetResponseBody(t, "asset-"+req.fields["show"], hash, false)
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "sequences", "Rebind.fseq", []byte("rebind-me")) // binds to Halloween/halloween-2026

	select {
	case <-aRequestReceived:
	case <-time.After(2 * time.Second):
		t.Fatal("the in-flight request for show A never reached the fake coordinator")
	}

	// A rebind to a different show lands while the attempt above is still
	// in flight, waiting on the fake coordinator's response.
	held.BindShow("Christmas", "christmas-2026", []string{"Rebind.fseq"}, nil, time.Now())
	close(rebindDone)

	registered := waitForRegistrationState(t, held, "sequences", "Rebind.fseq", fppConnectRegistrationRegistered)
	if registered.ShowID != "christmas-2026" || registered.RegistrationAssetID != "asset-christmas-2026" {
		t.Fatalf("record = %+v, want registered under christmas-2026", registered)
	}

	reqs := requests()
	if len(reqs) != 2 {
		t.Fatalf("registration requests = %d, want exactly 2 (the in-flight attempt for A, then B's)", len(reqs))
	}
	if reqs[0].fields["show"] != "halloween-2026" || reqs[1].fields["show"] != "christmas-2026" {
		t.Fatalf("request shows = %q, %q, want halloween-2026 then christmas-2026", reqs[0].fields["show"], reqs[1].fields["show"])
	}
}

// Two stems with the same slug under one show must never both register: the
// earlier-received one does, and the later stays pending, naming it, with no
// request sent. It is not failed, so it can recover without a re-upload.
func TestFPPConnectRegisterCollidingSlugsStayPendingBehindTheEarlierOne(t *testing.T) {
	held, _ := newTestHeldStore(t)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		hash := sha256Hex(req.fileBytes)
		return http.StatusOK, assetResponseBody(t, "asset-"+req.fields["sequence"], hash, false)
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	firstData := []byte("first-file")
	uploadAndBind(t, held, "sequences", "My Show.fseq", firstData)

	// A later, distinct ReceivedAt for the second (colliding) file.
	time.Sleep(5 * time.Millisecond)
	secondData := []byte("second-file-is-longer")
	uploadAndBind(t, held, "sequences", "my_show.fseq", secondData)

	registered := waitForRegistrationState(t, held, "sequences", "My Show.fseq", fppConnectRegistrationRegistered)
	pending := waitForRegistrationState(t, held, "sequences", "my_show.fseq", fppConnectRegistrationPending)

	if registered.LogicalSequence != "my-show" || pending.LogicalSequence != "my-show" {
		t.Fatalf("LogicalSequence = %q / %q, want both my-show", registered.LogicalSequence, pending.LogicalSequence)
	}
	if !strings.Contains(pending.RegistrationReason, "My Show.fseq") {
		t.Fatalf("RegistrationReason = %q, want it to name the colliding file My Show.fseq", pending.RegistrationReason)
	}
	if pending.RegistrationProblemType != "" {
		t.Fatalf("RegistrationProblemType = %q, want empty for a locally-detected collision", pending.RegistrationProblemType)
	}

	reqs := requests()
	if len(reqs) != 1 {
		t.Fatalf("registration requests = %d, want exactly 1 (the colliding file must never even attempt)", len(reqs))
	}
}

// With three or more files sharing one identity, both losers must always name
// the registered owner, never each other, and the owner is never displaced
// whatever order the held records are iterated in.
func TestFPPConnectRegisterThreeCollidingSlugsNeverDisplaceTheRegisteredOwner(t *testing.T) {
	held, _ := newTestHeldStore(t)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		hash := sha256Hex(req.fileBytes)
		return http.StatusOK, assetResponseBody(t, "asset-owner", hash, false)
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "sequences", "My Show.fseq", []byte("owner-file"))
	registered := waitForRegistrationState(t, held, "sequences", "My Show.fseq", fppConnectRegistrationRegistered)
	if registered.RegistrationAssetID != "asset-owner" {
		t.Fatalf("owner = %+v, want registered as asset-owner", registered)
	}

	time.Sleep(5 * time.Millisecond)
	uploadAndBind(t, held, "sequences", "my_show.fseq", []byte("second-loser"))
	time.Sleep(5 * time.Millisecond)
	uploadAndBind(t, held, "sequences", "My-Show.fseq", []byte("third-loser-longer"))

	loser2 := waitForRegistrationState(t, held, "sequences", "my_show.fseq", fppConnectRegistrationPending)
	loser3 := waitForRegistrationState(t, held, "sequences", "My-Show.fseq", fppConnectRegistrationPending)

	if !strings.Contains(loser2.RegistrationReason, "My Show.fseq") {
		t.Fatalf("loser2 RegistrationReason = %q, want it to name the registered owner My Show.fseq", loser2.RegistrationReason)
	}
	if !strings.Contains(loser3.RegistrationReason, "My Show.fseq") {
		t.Fatalf("loser3 RegistrationReason = %q, want it to name the registered owner My Show.fseq", loser3.RegistrationReason)
	}

	// The owner must remain registered, unchanged: neither loser may ever
	// have superseded it, however many times a colliding attempt runs.
	final, ok := findHeldRecord(t, held, "sequences", "My Show.fseq")
	if !ok || final.RegistrationState != fppConnectRegistrationRegistered || final.RegistrationAssetID != "asset-owner" {
		t.Fatalf("owner after two colliding uploads = %+v (ok=%v), want unchanged, still registered as asset-owner", final, ok)
	}

	reqs := requests()
	if len(reqs) != 1 {
		t.Fatalf("registration requests = %d, want exactly 1 (only the owner ever attempts)", len(reqs))
	}
}

// strongestCompetitor sorts by (tier, ReceivedAt, Name), so candidates tying on
// tier and ReceivedAt give the same competitor and awaitingShowID in either
// order, despite randomized map iteration.
func TestFPPConnectStrongestCompetitorTieBreaksDeterministically(t *testing.T) {
	held, _ := newTestHeldStore(t)
	reg, _, _ := newTestFPPConnectRegistrar(t, held, "", "")

	at := time.Now()
	bound := fppConnectHeldRecord{
		Dir: "sequences", Name: "Bravo.fseq", Bound: true,
		Show: "Halloween", ShowID: "halloween-2026", LogicalSequence: "same-slug", ReceivedAt: at,
	}
	awaiting := fppConnectHeldRecord{
		Dir: "sequences", Name: "Alpha.fseq", Bound: false,
		Show: "Halloween", UnboundReason: fppConnectUnboundReasonShowIDNotPushed, LogicalSequence: "same-slug", ReceivedAt: at,
	}

	strongestAB, knownAB, awaitingAB := reg.strongestCompetitor([]fppConnectHeldRecord{awaiting, bound})
	strongestBA, knownBA, awaitingBA := reg.strongestCompetitor([]fppConnectHeldRecord{bound, awaiting})

	if !knownAB || !knownBA {
		t.Fatalf("known = %v, %v, want both true", knownAB, knownBA)
	}
	if strongestAB.Name != strongestBA.Name {
		t.Fatalf("strongest competitor depends on input order: %q vs %q, want the identical choice regardless of order", strongestAB.Name, strongestBA.Name)
	}
	if awaitingAB != awaitingBA {
		t.Fatalf("awaitingShowID depends on input order: %v vs %v, want the identical value regardless of order", awaitingAB, awaitingBA)
	}
	// Name is the final deterministic tie-break: "Alpha.fseq" sorts
	// before "Bravo.fseq".
	if strongestAB.Name != "Alpha.fseq" {
		t.Fatalf("strongest = %q, want Alpha.fseq (the Name tie-break, since both share the identical tier and ReceivedAt)", strongestAB.Name)
	}
	if !awaitingAB {
		t.Fatal("awaitingShowID = false, want true: the chosen strongest (Alpha.fseq) is the awaiting-show-id record")
	}
}

// A file uploaded first but bound later must not supersede a colliding file
// already registered. Binding order, not upload order, decides when an attempt
// starts, so ReceivedAt alone cannot decide.
func TestFPPConnectRegisterLateBindingNeverSupersedesAlreadyRegistered(t *testing.T) {
	held, _ := newTestHeldStore(t)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		hash := sha256Hex(req.fileBytes)
		return http.StatusOK, assetResponseBody(t, "asset-"+req.fields["sequence"], hash, false)
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	view := fakeFPPConnectView{
		enabled:   true,
		showNames: []string{"Halloween"},
		shows:     []fppConnectShowIDName{{ID: "halloween-2026", Name: "Halloween"}},
	}
	srv := startFPPConnectTestServer(t, view, "node-1", held)
	defer srv.Close()

	// A uploads FIRST (the earlier ReceivedAt) with no active show known
	// yet, so it completes unbound and never attempts registration.
	aData := []byte("a-file")
	if resp, body := patchChunk(t, srv, "sequences", "Same_Show.fseq", 0, int64(len(aData)), aData); resp.StatusCode != http.StatusOK {
		t.Fatalf("upload A: status = %d, body=%s", resp.StatusCode, body)
	}
	recA, ok := findHeldRecord(t, held, "sequences", "Same_Show.fseq")
	if !ok || recA.Bound {
		t.Fatalf("A = %+v (ok=%v), want held and unbound", recA, ok)
	}

	// B uploads and binds SECOND (a strictly later ReceivedAt), to the
	// same show, with a name that slugifies to the identical sequence id,
	// and registers successfully before A is ever bound.
	time.Sleep(5 * time.Millisecond)
	bData := []byte("b-file-is-longer-than-a")
	registeredB := uploadAndBind(t, held, "sequences", "Same-Show.fseq", bData)
	if registeredB.LogicalSequence != "same-show" {
		t.Fatalf("B LogicalSequence = %q, want same-show", registeredB.LogicalSequence)
	}
	registeredB = waitForRegistrationState(t, held, "sequences", "Same-Show.fseq", fppConnectRegistrationRegistered)

	// Only now does a playlist POST bind A, to the identical show: this is
	// A's own FIRST registration attempt, even though A's upload finished
	// before B's.
	postBody := []byte(`{"mainPlaylist":[{"sequenceName":"Same_Show.fseq"}]}`)
	if resp, body := postPlaylist(t, srv, "Halloween", postBody); resp.StatusCode != http.StatusOK {
		t.Fatalf("POST playlist: status = %d, body=%s", resp.StatusCode, body)
	}

	pendingA := waitForRegistrationState(t, held, "sequences", "Same_Show.fseq", fppConnectRegistrationPending)
	if !strings.Contains(pendingA.RegistrationReason, "Same-Show.fseq") {
		t.Fatalf("A's RegistrationReason = %q, want it to name the already-registered file Same-Show.fseq", pendingA.RegistrationReason)
	}

	// B must remain registered, unchanged: A's later attempt must never
	// have superseded it.
	finalB, ok := findHeldRecord(t, held, "sequences", "Same-Show.fseq")
	if !ok || finalB.RegistrationState != fppConnectRegistrationRegistered || finalB.RegistrationAssetID != registeredB.RegistrationAssetID {
		t.Fatalf("B = %+v (ok=%v), want unchanged, still registered as %q", finalB, ok, registeredB.RegistrationAssetID)
	}

	reqs := requests()
	if len(reqs) != 1 {
		t.Fatalf("registration requests = %d, want exactly 1 (A must never attempt once B already owns the identity)", len(reqs))
	}
}

// A cached identity owner is cleared once the held store no longer reports it
// for that identity, so a loser can register after the winner fails terminally
// for an unrelated reason.
func TestFPPConnectRegisterLoserRetriesAfterWinnerFailsTerminally(t *testing.T) {
	held, _ := newTestHeldStore(t)

	var attempt int32
	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		if atomic.AddInt32(&attempt, 1) == 1 {
			// A's own first (and only) attempt: a non-retryable refusal
			// unrelated to the collision.
			return http.StatusBadRequest, problemBody(t, "invalid-parameter", "synthetic failure")
		}
		hash := sha256Hex(req.fileBytes)
		return http.StatusOK, assetResponseBody(t, "asset-b", hash, false)
	})
	defer fakeSrv.Close()

	newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "sequences", "My Show.fseq", []byte("first-file"))
	failedA := waitForRegistrationState(t, held, "sequences", "My Show.fseq", fppConnectRegistrationFailed)
	if failedA.RegistrationProblemType != "invalid-parameter" {
		t.Fatalf("A's failure = %+v, want the synthetic 400 refusal, not a collision failure", failedA)
	}

	// Only now, with A confirmed terminally failed, does B (the colliding
	// slug) upload and bind.
	time.Sleep(5 * time.Millisecond)
	uploadAndBind(t, held, "sequences", "my_show.fseq", []byte("second-file-is-longer"))

	registeredB := waitForRegistrationState(t, held, "sequences", "my_show.fseq", fppConnectRegistrationRegistered)
	if registeredB.RegistrationAssetID != "asset-b" {
		t.Fatalf("B's record = %+v, want it to register once A's terminal failure released the identity", registeredB)
	}

	reqs := requests()
	if len(reqs) != 2 {
		t.Fatalf("registration requests = %d, want exactly 2 (A's own failed attempt, then B's)", len(reqs))
	}
}

// A ready, bound file that collides with a competitor only awaiting its show id
// must not be marked failed, or the sequence may never register. It wins once
// that show id is resolvable and the competitor has still not bound.
func TestFPPConnectRegisterReadyFileStaysPendingBehindAwaitingCompetitor(t *testing.T) {
	held, _ := newTestHeldStore(t)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		hash := sha256Hex(req.fileBytes)
		return http.StatusOK, assetResponseBody(t, "asset-ready", hash, false)
	})
	defer fakeSrv.Close()

	reg, state, _ := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")
	reg.initialBackoff = fppConnectTestBackoff
	reg.maxBackoff = fppConnectTestMaxBackoff

	// The competitor uploads (an EARLIER ReceivedAt than the ready file
	// below) and lands held, then is put directly into the awaiting-id
	// state BindPendingShowID itself produces, with the show's id not yet
	// resolvable through state at all.
	competitorSrv := startFPPConnectTestServer(t, fakeFPPConnectView{enabled: true}, "node-1", held)
	if resp, body := patchChunk(t, competitorSrv, "sequences", "My Show.fseq", 0, 3, []byte("abc")); resp.StatusCode != http.StatusOK {
		competitorSrv.Close()
		t.Fatalf("upload competitor: status = %d, body=%s", resp.StatusCode, body)
	}
	competitorSrv.Close()
	held.BindPendingShowID("Halloween", []string{"My Show.fseq"}, nil, time.Now())
	competitor, ok := findHeldRecord(t, held, "sequences", "My Show.fseq")
	if !ok || competitor.Bound || competitor.UnboundReason != fppConnectUnboundReasonShowIDNotPushed {
		t.Fatalf("competitor = %+v (ok=%v), want held, unbound, awaiting the show id", competitor, ok)
	}

	// The ready file is bound directly, to the identical show (a manually
	// supplied ShowID, decoupled from state, which has not resolved
	// "Halloween" at all yet) and a colliding slug, uploaded after the
	// competitor so it would lose any ReceivedAt tie-break.
	time.Sleep(5 * time.Millisecond)
	readySrv := startFPPConnectTestServer(t, fakeFPPConnectView{enabled: true}, "node-1", held)
	if resp, body := patchChunk(t, readySrv, "sequences", "my_show.fseq", 0, 4, []byte("late")); resp.StatusCode != http.StatusOK {
		readySrv.Close()
		t.Fatalf("upload ready file: status = %d, body=%s", resp.StatusCode, body)
	}
	readySrv.Close()
	held.BindShow("Halloween", "halloween-2026", []string{"my_show.fseq"}, nil, time.Now())

	pending := waitForRegistrationState(t, held, "sequences", "my_show.fseq", fppConnectRegistrationPending)
	if !strings.Contains(pending.RegistrationReason, "My Show.fseq") {
		t.Fatalf("RegistrationReason = %q, want it to name the still-awaiting competitor My Show.fseq", pending.RegistrationReason)
	}
	if got := len(requests()); got != 0 {
		t.Fatalf("registration requests = %d, want 0 while genuinely blocked on an unresolvable competitor", got)
	}

	// The show's id becomes resolvable, but nothing walks the
	// competitor's own record to actually bind it (notifyPush, the only
	// thing that would trigger RebindPendingShowIDs, is never called):
	// the ready file must win outright rather than wait on it forever.
	state.SetShows([]fppConnectShowIDName{{ID: "halloween-2026", Name: "Halloween"}})
	reg.Wake()

	registered := waitForRegistrationState(t, held, "sequences", "my_show.fseq", fppConnectRegistrationRegistered)
	if registered.RegistrationAssetID != "asset-ready" {
		t.Fatalf("record = %+v, want it registered once the competitor's id was confirmed resolvable but still unbound", registered)
	}

	if got := len(requests()); got != 1 {
		t.Fatalf("registration requests = %d, want exactly 1", got)
	}
}

// A collision loss is pending, not terminal: the loser registers on its next
// wake after the winner fails with a 400, with no re-upload.
func TestFPPConnectRegisterLoserRegistersOnNextWakeAfterWinnerFailsTerminally(t *testing.T) {
	held, _ := newTestHeldStore(t)

	aData := []byte("first-file")
	aHash := sha256Hex(aData)
	var aAttempts int32

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		hash := sha256Hex(req.fileBytes)
		if hash == aHash {
			if atomic.AddInt32(&aAttempts, 1) == 1 {
				// A's first attempt: a retryable failure, so A is a
				// genuine, still-live competitor (in flight) when B first
				// attempts below, not yet terminally failed.
				return http.StatusInternalServerError, ""
			}
			// A's second attempt: a non-retryable refusal unrelated to
			// the collision.
			return http.StatusBadRequest, problemBody(t, "invalid-parameter", "synthetic failure")
		}
		// B's request, once it ever sends one.
		return http.StatusOK, assetResponseBody(t, "asset-b", hash, false)
	})
	defer fakeSrv.Close()

	// The registrar's real production backoff (10s) is deliberately kept
	// here, not the fast test one: A must stay parked in its own backoff
	// wait, genuinely in flight, until this test explicitly wakes it, so
	// B's own first attempt below is guaranteed to see A as merely
	// pending rather than racing A's own natural retry timer.
	reg, _, _ := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	uploadAndBind(t, held, "sequences", "My Show.fseq", aData)
	waitForRegistrationState(t, held, "sequences", "My Show.fseq", fppConnectRegistrationPending)

	// B binds while A is still in flight (backed off, not yet terminal):
	// B loses the collision and stays pending, naming A, rather than
	// failing outright.
	time.Sleep(5 * time.Millisecond)
	uploadAndBind(t, held, "sequences", "my_show.fseq", []byte("second-file-is-longer"))
	pendingB := waitForRegistrationState(t, held, "sequences", "my_show.fseq", fppConnectRegistrationPending)
	if !strings.Contains(pendingB.RegistrationReason, "My Show.fseq") {
		t.Fatalf("B's RegistrationReason = %q, want it to name the colliding file My Show.fseq", pendingB.RegistrationReason)
	}

	// Wakes A's own retry loop into its second, terminal attempt.
	reg.Wake()
	waitForRegistrationState(t, held, "sequences", "My Show.fseq", fppConnectRegistrationFailed)

	// B's retry loop may not have been waiting at the first Wake, so wake again now
	// that A is terminally failed. B then registers with no re-upload.
	reg.Wake()
	registeredB := waitForRegistrationState(t, held, "sequences", "my_show.fseq", fppConnectRegistrationRegistered)
	if registeredB.RegistrationAssetID != "asset-b" {
		t.Fatalf("B's record = %+v, want it registered as asset-b once A's terminal failure released the identity", registeredB)
	}

	reqs := requests()
	if len(reqs) != 3 {
		t.Fatalf("registration requests = %d, want exactly 3 (A's two attempts, then B's one)", len(reqs))
	}
}

// An active show in ShowNames with no pushed config object id is held unbound
// with fppConnectUnboundReasonShowIDNotPushed and Show set, so a later push can
// rebind it and registration follows with no operator action.
func TestFPPConnectRegisterActiveShowKnownButIDNotPushedRebindsOnLaterPush(t *testing.T) {
	held, _ := newTestHeldStore(t)

	fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
		hash := sha256Hex(req.fileBytes)
		return http.StatusOK, assetResponseBody(t, "asset-late-show-id", hash, false)
	})
	defer fakeSrv.Close()

	_, state, _ := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")

	view := fakeFPPConnectView{
		enabled: true, activeShowName: "Halloween", activeShowKnown: true, activeShowEver: true,
		showNames: []string{"Halloween"},
	}
	srv := startFPPConnectTestServer(t, view, "node-1", held)
	defer srv.Close()

	data := []byte("late-show-id")
	if resp, body := patchChunk(t, srv, "sequences", "Late.fseq", 0, int64(len(data)), data); resp.StatusCode != http.StatusOK {
		t.Fatalf("upload: status = %d, body=%s", resp.StatusCode, body)
	}

	rec, ok := findHeldRecord(t, held, "sequences", "Late.fseq")
	if !ok {
		t.Fatal("no held record")
	}
	if rec.Bound {
		t.Fatalf("record = %+v, want held unbound: the show's id has not been pushed yet", rec)
	}
	if rec.Show != "Halloween" {
		t.Fatalf("Show = %q, want Halloween, so a later push can rebind it", rec.Show)
	}
	if rec.UnboundReason != fppConnectUnboundReasonShowIDNotPushed {
		t.Fatalf("UnboundReason = %q, want %q", rec.UnboundReason, fppConnectUnboundReasonShowIDNotPushed)
	}

	// A later push carries the show's id, exactly as fppconnectops.go's
	// configure operation applies one: Apply then notifyPush.
	snap := state.Snapshot()
	snap.ShowNames = []string{"Halloween"}
	snap.Shows = []fppConnectShowIDName{{ID: "halloween-2026", Name: "Halloween"}}
	state.Apply(snap)
	state.notifyPush()

	registered := waitForRegistrationState(t, held, "sequences", "Late.fseq", fppConnectRegistrationRegistered)
	if registered.ShowID != "halloween-2026" || registered.LogicalSequence != "late" {
		t.Fatalf("registered record = %+v, want ShowID halloween-2026 and LogicalSequence late", registered)
	}

	reqs := requests()
	if len(reqs) != 1 {
		t.Fatalf("registration requests = %d, want exactly 1", len(reqs))
	}
	if reqs[0].fields["show"] != "halloween-2026" {
		t.Fatalf("request show field = %q, want halloween-2026", reqs[0].fields["show"])
	}
}

// A record awaiting its show id keeps LogicalSequence, so CollidingRecord still
// finds it by show name. Once that id is resolvable, an attempting file must win
// over the still-unbound competitor, whichever has the earlier ReceivedAt.
func TestFPPConnectRegisterCollidingAwaitingShowIDCompetesFairly(t *testing.T) {
	// run uploads earlierFile then laterFile (in that order, so
	// earlierFile always has the earlier ReceivedAt), binds awaitingFile's
	// playlist POST first, while the show's id has not been pushed yet
	// (BindPendingShowID leaves it held, unbound, awaiting that id), THEN
	// makes the id resolvable and binds the OTHER file's playlist,
	// triggering ITS registration attempt against a competitor that is
	// still sitting in the awaiting-id state.
	run := func(t *testing.T, earlierFile, laterFile, awaitingFile string) {
		t.Helper()
		held, _ := newTestHeldStore(t)

		fakeSrv, requests := newFPPConnectRegisterFake(t, func(req fppConnectRegisterRequest) (int, string) {
			hash := sha256Hex(req.fileBytes)
			return http.StatusOK, assetResponseBody(t, "asset-"+req.fields["sequence"], hash, false)
		})
		defer fakeSrv.Close()

		_, state, _ := newTestFPPConnectRegistrar(t, held, fakeSrv.URL, "")
		srv := startFPPConnectTestServer(t, newFPPConnectStateView(state, newTestAssignmentStore(t)), "node-1", held)
		defer srv.Close()

		// The show's name is known, but not yet its config object id: a
		// playlist POST naming either file resolves to "known, id not
		// pushed" (fppConnectUnboundReasonShowIDNotPushed), never
		// "unknown" or "ambiguous".
		state.SetShowNames([]string{"Halloween"})

		if resp, body := patchChunk(t, srv, "sequences", earlierFile, 0, 5, []byte("early")); resp.StatusCode != http.StatusOK {
			t.Fatalf("upload %s: status = %d, body=%s", earlierFile, resp.StatusCode, body)
		}
		time.Sleep(5 * time.Millisecond)
		if resp, body := patchChunk(t, srv, "sequences", laterFile, 0, 4, []byte("late")); resp.StatusCode != http.StatusOK {
			t.Fatalf("upload %s: status = %d, body=%s", laterFile, resp.StatusCode, body)
		}

		attemptingFile := laterFile
		if awaitingFile == laterFile {
			attemptingFile = earlierFile
		}

		postAwaiting := []byte(`{"mainPlaylist":[{"sequenceName":"` + awaitingFile + `"}]}`)
		if resp, body := postPlaylist(t, srv, "Halloween", postAwaiting); resp.StatusCode != http.StatusOK {
			t.Fatalf("POST playlist (awaiting): status = %d, body=%s", resp.StatusCode, body)
		}
		awaiting, ok := findHeldRecord(t, held, "sequences", awaitingFile)
		if !ok || awaiting.Bound || awaiting.UnboundReason != fppConnectUnboundReasonShowIDNotPushed {
			t.Fatalf("%s = %+v (ok=%v), want held, unbound, awaiting the show id", awaitingFile, awaiting, ok)
		}
		if awaiting.Show != "Halloween" || awaiting.LogicalSequence != "my-show" {
			t.Fatalf("%s = %+v, want Show=Halloween and LogicalSequence=my-show preserved while awaiting the show id", awaitingFile, awaiting)
		}

		// The show id is now resolvable, but notifyPush is never called, so awaitingFile
		// is not rebound. A real push has the same window between its Apply and its
		// RebindPendingShowIDs sweep.
		state.SetShows([]fppConnectShowIDName{{ID: "halloween-2026", Name: "Halloween"}})

		postAttempting := []byte(`{"mainPlaylist":[{"sequenceName":"` + attemptingFile + `"}]}`)
		if resp, body := postPlaylist(t, srv, "Halloween", postAttempting); resp.StatusCode != http.StatusOK {
			t.Fatalf("POST playlist (attempting): status = %d, body=%s", resp.StatusCode, body)
		}

		// The competitor's show id is resolvable but it has not bound, so attemptingFile
		// must win regardless of ReceivedAt.
		registered := waitForRegistrationState(t, held, "sequences", attemptingFile, fppConnectRegistrationRegistered)
		if registered.LogicalSequence != "my-show" {
			t.Fatalf("%s registered = %+v, want LogicalSequence my-show", attemptingFile, registered)
		}

		if got := len(requests()); got != 1 {
			t.Fatalf("registration requests = %d, want exactly 1", got)
		}
	}

	t.Run("awaiting file received earlier does not block the attempting file forever", func(t *testing.T) {
		run(t, "My Show.fseq", "my_show.fseq", "My Show.fseq")
	})
	t.Run("awaiting file received later loses the identity outright", func(t *testing.T) {
		run(t, "My Show.fseq", "my_show.fseq", "my_show.fseq")
	})
}
