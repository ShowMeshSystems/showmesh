package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/showmeshsystems/showmesh/pkg/fseq"
)

// This file is FC3: it turns a held, bound file (FC2's fppconnectheld.go)
// into a dispatchable asset by registering it through the coordinator's
// existing POST /api/v1/assets, with targetKind=node and this node as the
// target (ADR-028 decision 8, docs/build/TRACK-E-FPP-CONNECT.md's FC3
// paragraph). Supersession, rollback, hashing and audit all come from that
// existing path; this seam contributes nothing to that model, only an
// ingestion route into it.

// fppConnectRegistrationSkipped, fppConnectRegistrationPending,
// fppConnectRegistrationRegistered and fppConnectRegistrationFailed are
// [fppConnectHeldRecord.RegistrationState]'s values; see that field's own
// doc comment.
const (
	fppConnectRegistrationSkipped    = "skipped"
	fppConnectRegistrationPending    = "pending"
	fppConnectRegistrationRegistered = "registered"
	fppConnectRegistrationFailed     = "failed"
)

// fppConnectRegisterInitialBackoff and fppConnectRegisterMaxBackoff are the
// registration retry loop's capped exponential backoff: 10s, doubling, up
// to 5 minutes, for as long as the agent runs.
const (
	fppConnectRegisterInitialBackoff = 10 * time.Second
	fppConnectRegisterMaxBackoff     = 5 * time.Minute
)

// fppConnectRegisterTimeout bounds one registration HTTP attempt.
// Generous: a held FSEQ can run to hundreds of megabytes, and this is a
// compatibility shim for one node talking to its own coordinator on a show
// network, not a public endpoint that needs a tight bound.
const fppConnectRegisterTimeout = 30 * time.Minute

// fppConnectRegisterHTTPClient is the HTTP client registration attempts
// use. A package-level var, matching assets.go's assetHTTPClient, so a
// test can point it at an httptest.Server without touching
// http.DefaultClient.
var fppConnectRegisterHTTPClient = &http.Client{}

// fppConnectPairingGrace is how long a song with no known sequence waits
// for one before registering under its own file name. xLights sends a
// song before the sequence it belongs to.
const fppConnectPairingGrace = 2 * time.Minute

// fppConnectMediaTypeForDir maps FC2's upload directory to the assets
// API's mediaType. "sequences" and "music" register; "videos" is held but
// never reaches POST /api/v1/assets from here.
func fppConnectMediaTypeForDir(dir string) (mediaType string, registrable bool) {
	switch dir {
	case "sequences":
		return "fseq", true
	case fppConnectMusicDir:
		return "audio", true
	}
	return "", false
}

// fppConnectRegisterOutcome is one registration attempt's result.
type fppConnectRegisterOutcome struct {
	// kind is one of the fppConnectRegistration* constants (never "";
	// fppConnectRegistrationSkipped's absence is not meaningful either,
	// since a skip is decided before any attempt is made, see
	// attemptRegister).
	kind string

	assetID     string
	rolledBack  bool
	reason      string
	problemType string

	// note is what a registered record's reason says; "" for a sequence.
	note string
}

// fppConnectRegistrar is FC3's whole state: it watches
// fppConnectHeldStore.SetOnHeld for newly bound files, walks the held
// backlog at boot, and drives one retry loop goroutine per file currently
// awaiting registration.
type fppConnectRegistrar struct {
	ctx    context.Context
	held   *fppConnectHeldStore
	state  *fppConnectState
	nodeID string
	token  string
	now    func() time.Time
	logger *slog.Logger

	// The registerLoop backoff bounds, fixed after construction. They are fields so
	// a test can use a millisecond-scale schedule.
	initialBackoff time.Duration
	maxBackoff     time.Duration

	// pairingGrace is fppConnectPairingGrace, a field so a test can shorten it.
	pairingGrace time.Duration

	// triggerInventory signals the asset inventory to republish out of
	// cadence after a successful registration, so the coordinator's own
	// evidence of this node's held bytes post-dates the registration that
	// made them dispatchable. Matches command.go's assetFetchTrigger
	// non-blocking-send discipline exactly (this IS that same channel).
	triggerInventory func()

	mu       sync.Mutex
	wake     chan struct{}
	inFlight map[string]bool // dir/name of every (dir, name) a registerLoop goroutine is currently running for

	// identityOwner maps each asset identity to the dir/name that owns it, so two
	// files never register as one asset. Use it only through claimIdentity, which
	// drops an owner that no longer contests the identity.
	identityOwner map[string]string

	// wg counts running registerLoop goroutines so clean shutdown can join them.
	wg sync.WaitGroup

	// closed is set under mu by Wait before wg.Wait. startLoop checks it in the same
	// critical section as wg.Add, so Add can never follow a returned Wait. A ctx
	// check cannot do that: a configure push can call OnHeld during shutdown.
	closed bool
}

// newFPPConnectRegistrar constructs a registrar. ctx bounds every retry
// loop this registrar ever starts (matching every other long-lived
// goroutine in agent.go, all keyed off sigCtx): a registration attempt in
// flight when ctx ends is abandoned, never left to complete after the rest
// of the agent has begun shutting down.
func newFPPConnectRegistrar(ctx context.Context, held *fppConnectHeldStore, state *fppConnectState, nodeID, token string, triggerInventory func(), now func() time.Time, logger *slog.Logger) *fppConnectRegistrar {
	return &fppConnectRegistrar{
		ctx: ctx, held: held, state: state, nodeID: nodeID, token: token,
		triggerInventory: triggerInventory, now: now, logger: logger,
		initialBackoff: fppConnectRegisterInitialBackoff,
		maxBackoff:     fppConnectRegisterMaxBackoff,
		pairingGrace:   fppConnectPairingGrace,
		wake:           make(chan struct{}),
		inFlight:       map[string]bool{},
		identityOwner:  map[string]string{},
	}
}

// Wait closes the registrar and joins every registerLoop. Call it inline at
// shutdown, after the listener stops and ctx is canceled; a Wait started earlier
// can see a zero count and join nothing.
func (r *fppConnectRegistrar) Wait() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.wg.Wait()
}

// wakeChan returns the channel a waiting retry loop should select on
// alongside its backoff timer.
func (r *fppConnectRegistrar) wakeChan() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.wake
}

// Wake broadcasts to every retry loop currently waiting out a backoff:
// try again now. Called after every applied "fppconnect.configure" push
// (fppConnectState.notifyPush, wired in agent.go), since the operator may
// have just fixed the coordinator base URL or coordinator reachability.
func (r *fppConnectRegistrar) Wake() {
	r.mu.Lock()
	close(r.wake)
	r.wake = make(chan struct{})
	r.mu.Unlock()
}

// fppConnectRegistrationTerminal reports whether state is a state
// registerLoop never attempts again: registered (done), skipped (this
// lane never registers this mediaType), or failed (a non-retryable
// refusal that will not change on its own).
func fppConnectRegistrationTerminal(state string) bool {
	switch state {
	case fppConnectRegistrationRegistered, fppConnectRegistrationSkipped, fppConnectRegistrationFailed:
		return true
	default:
		return false
	}
}

// OnHeld is FC2's SetOnHeld callback (fppconnectheld.go): invoked
// synchronously under the held store's own lock whenever a record is
// created or its binding changes. It must return quickly and must never
// call back into the held store, so it does no I/O itself: it only decides
// whether rec is a registration candidate and, if so, starts a retry loop
// goroutine for it.
func (r *fppConnectRegistrar) OnHeld(rec fppConnectHeldRecord) {
	if !rec.Bound {
		// ADR-030 decision 5 extended: an unresolved binding registers
		// nothing, and must never be reported as pending registration.
		return
	}
	if rec.Dir == "sequences" || rec.Dir == fppConnectMusicDir {
		// A song may be waiting on this sequence, or on its own new pairing.
		r.Wake()
	}
	if fppConnectRegistrationTerminal(rec.RegistrationState) {
		// xLights posts a playlist up to twice per target (RES-003 section 10.6), which
		// re-fires OnHeld for records already finished.
		return
	}
	r.startLoop(rec)
}

// BootWalk registers (or resumes retrying) every currently held record
// that is bound but not yet registered, once, after FC2's own startup
// sweep. A registered, skipped, or failed record is left alone; an
// unbound one stays unbound (never even considered here).
func (r *fppConnectRegistrar) BootWalk() {
	for _, rec := range r.held.Held() {
		if !rec.Bound {
			continue
		}
		if fppConnectRegistrationTerminal(rec.RegistrationState) {
			continue
		}
		r.startLoop(rec)
	}
}

// startLoop runs one registerLoop per (dir, name), so a repeat OnHeld cannot
// dispatch twice. The ctx check is only a fast path: r.closed, read under r.mu
// with wg.Add, is what keeps a late call from racing Wait.
func (r *fppConnectRegistrar) startLoop(rec fppConnectHeldRecord) {
	if r.ctx.Err() != nil {
		return
	}

	key := rec.Dir + "/" + rec.Name
	r.mu.Lock()
	if r.closed || r.inFlight[key] {
		r.mu.Unlock()
		return
	}
	r.inFlight[key] = true
	r.wg.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.wg.Done()
		defer func() {
			r.mu.Lock()
			delete(r.inFlight, key)
			r.mu.Unlock()
		}()
		r.registerLoop(rec)
	}()
}

// registerLoop retries with capped backoff until the record is terminal or ctx
// ends, re-reading it each time. If a newer upload or rebind refuses its write,
// it must continue: no other loop can run for this key.
func (r *fppConnectRegistrar) registerLoop(rec fppConnectHeldRecord) {
	backoff := r.initialBackoff
	for {
		if r.ctx.Err() != nil {
			return
		}

		current, ok := r.held.RecordFor(rec.Dir, rec.Name)
		if !ok || fppConnectRegistrationTerminal(current.RegistrationState) {
			return
		}
		rec = current

		// Captured BEFORE the attempt runs, not after: a Wake() call that
		// lands anytime from here through the end of this iteration's
		// backoff wait still reaches this iteration, because closing a
		// channel is a permanent, order-independent signal to a select
		// already holding a reference to it. Capturing it after a failed
		// attempt instead would leave a real window where a Wake() landing
		// between "the attempt just failed" and "the wait started" closes
		// a channel this iteration never subscribed to, silently swallowed
		// until the next Wake() or the full backoff elapses.
		wake := r.wakeChan()

		if r.pairSong(rec) {
			continue
		}

		outcome := r.attemptRegister(rec)

		// A false setter result means a new upload or rebind superseded this attempt.
		// Continue with fresh backoff, since no other loop will pick up the new record,
		// and pause first so repeated supersessions cannot spin this goroutine.
		switch outcome.kind {
		case fppConnectRegistrationSkipped:
			if !r.held.SetRegistrationSkipped(rec.Dir, rec.Name, rec.ContentHash, rec.ShowID, rec.LogicalSequence, outcome.reason) {
				if !r.waitBeforeRetry(wake) {
					return
				}
				backoff = r.initialBackoff
				continue
			}
			return
		case fppConnectRegistrationRegistered:
			if !r.held.SetRegistrationRegistered(rec.Dir, rec.Name, rec.ContentHash, rec.ShowID, rec.LogicalSequence, outcome.assetID, outcome.rolledBack, outcome.note) {
				if !r.waitBeforeRetry(wake) {
					return
				}
				backoff = r.initialBackoff
				continue
			}
			r.triggerInventory()
			return
		case fppConnectRegistrationFailed:
			if !r.held.SetRegistrationFailed(rec.Dir, rec.Name, rec.ContentHash, rec.ShowID, rec.LogicalSequence, outcome.problemType, outcome.reason) {
				if !r.waitBeforeRetry(wake) {
					return
				}
				backoff = r.initialBackoff
				continue
			}
			return
		default: // fppConnectRegistrationPending: retryable
			nextRetryAt := r.now().Add(backoff)
			if !r.held.SetRegistrationPending(rec.Dir, rec.Name, rec.ContentHash, rec.ShowID, rec.LogicalSequence, outcome.reason, nextRetryAt) {
				if !r.waitBeforeRetry(wake) {
					return
				}
				backoff = r.initialBackoff
				continue
			}
			select {
			case <-r.ctx.Done():
				return
			case <-time.After(backoff):
			case <-wake:
			}
			backoff *= 2
			if backoff > r.maxBackoff {
				backoff = r.maxBackoff
			}
		}
	}
}

// fppConnectSupersededPause stops a supersession loop from spinning. It is fixed
// and separate from the backoff, which tests shrink to milliseconds.
const fppConnectSupersededPause = 250 * time.Millisecond

// waitBeforeRetry pauses for fppConnectSupersededPause, or until r.ctx is
// done or a Wake() call lands, whichever comes first. Returns false when
// r.ctx ended first, so the caller can return immediately rather than loop
// back into a canceled context.
func (r *fppConnectRegistrar) waitBeforeRetry(wake <-chan struct{}) bool {
	select {
	case <-r.ctx.Done():
		return false
	case <-time.After(fppConnectSupersededPause):
		return true
	case <-wake:
		return true
	}
}

// fppConnectBaseName is path's last element, for either separator: an
// FSEQ names its media by the full path on the machine that made it.
func fppConnectBaseName(path string) string {
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

// sequenceForSong finds the held sequence file a song belongs to: the one
// whose FSEQ names the song as its media, else the one sharing its file
// name. The most recently received match wins.
func (r *fppConnectRegistrar) sequenceForSong(song fppConnectHeldRecord) (string, bool) {
	var byMedia, byName *fppConnectHeldRecord
	for _, cand := range r.held.Held() {
		if cand.Dir != "sequences" || !cand.Bound || cand.ShowID != song.ShowID {
			continue
		}
		if strings.EqualFold(fppConnectSequenceMediaName(r.held.HeldFilePath(cand.Dir, cand.Name)), song.Name) {
			if byMedia == nil || cand.ReceivedAt.After(byMedia.ReceivedAt) {
				byMedia = &cand
			}
		}
		if fppConnectLogicalSequenceSlug(cand.Name) == fppConnectLogicalSequenceSlug(song.Name) {
			if byName == nil || cand.ReceivedAt.After(byName.ReceivedAt) {
				byName = &cand
			}
		}
	}
	switch {
	case byMedia != nil:
		return byMedia.Name, true
	case byName != nil:
		return byName.Name, true
	}
	return "", false
}

// fppConnectSequenceMediaName is the media file name the FSEQ at path
// names, or "" when it names none or cannot be read.
func fppConnectSequenceMediaName(path string) string {
	f, err := fseq.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	return fppConnectBaseName(f.MediaFilename())
}

// pairSong binds an unpaired song to the sequence it belongs to, when one
// is held. True means the record changed and must be read again.
func (r *fppConnectRegistrar) pairSong(rec fppConnectHeldRecord) bool {
	if rec.Dir != fppConnectMusicDir || rec.PairedSequence != "" {
		return false
	}
	sequenceName, ok := r.sequenceForSong(rec)
	if !ok {
		return false
	}
	return r.held.SetPairedSequence(rec.Dir, rec.Name, rec.ContentHash, rec.ShowID, sequenceName)
}

// fppConnectSongNote is the reason a registered song's record carries.
func fppConnectSongNote(rec fppConnectHeldRecord) string {
	if rec.PairedSequence == "" {
		return fmt.Sprintf("No sequence came with this song. Registered as %q.", rec.LogicalSequence)
	}
	return fmt.Sprintf("Registered as %q.", rec.LogicalSequence)
}

// fppConnectIdentityKey is the assets API's own identity, as far as this
// registrar's collision detection is concerned: the directory (which
// pins mediaType), the show, and the sequence id. Two records sharing all
// three would register as the identical (show, sequence, targetKind,
// target) asset.
func fppConnectIdentityKey(dir, showID, logicalSequence string) string {
	return dir + "\x00" + showID + "\x00" + logicalSequence
}

// claimIdentity decides in one locked step who may register identityKey: a cached
// owner that is key or otherKey, else a registered or in-flight competitor, else
// the earlier ReceivedAt. Any other cached owner is stale and dropped.
func (r *fppConnectRegistrar) claimIdentity(key, identityKey string, receivedAt time.Time, otherKnown bool, otherKey string, otherReceivedAt time.Time, otherRegistered bool) (won bool, ownerKey string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if owner, ok := r.identityOwner[identityKey]; ok {
		switch {
		case owner == key:
			return true, key
		case otherKnown && owner == otherKey:
			return false, owner
		default:
			delete(r.identityOwner, identityKey)
		}
	}
	if !otherKnown {
		r.identityOwner[identityKey] = key
		return true, key
	}
	if otherRegistered || r.inFlight[otherKey] {
		r.identityOwner[identityKey] = otherKey
		return false, otherKey
	}
	if receivedAt.Before(otherReceivedAt) {
		r.identityOwner[identityKey] = key
		return true, key
	}
	r.identityOwner[identityKey] = otherKey
	return false, otherKey
}

// isInFlight reports whether a registerLoop goroutine currently owns
// key's (dir/name) in-flight slot.
func (r *fppConnectRegistrar) isInFlight(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inFlight[key]
}

// fppConnectCompetitorTier ranks rec for strongestCompetitor's own sort: 2
// for a registered record (never displaced by anything), 1 for one
// currently in flight, 0 for anything else. Higher wins.
func (r *fppConnectRegistrar) fppConnectCompetitorTier(rec fppConnectHeldRecord) int {
	switch {
	case rec.RegistrationState == fppConnectRegistrationRegistered:
		return 2
	case r.isInFlight(rec.Dir + "/" + rec.Name):
		return 1
	default:
		return 0
	}
}

// strongestCompetitor picks the competitor from all colliding records, skipping
// failed ones and waiting ones whose show id already resolves. Order is tier,
// ReceivedAt, then Name, so the choice is deterministic.
func (r *fppConnectRegistrar) strongestCompetitor(colliding []fppConnectHeldRecord) (strongest fppConnectHeldRecord, known, awaitingShowID bool) {
	var candidates []fppConnectHeldRecord
	for _, cand := range colliding {
		if cand.RegistrationState == fppConnectRegistrationFailed {
			// A competitor that failed non-retryably will never attempt
			// again (ADR-030 decision 5): it no longer contests this
			// identity, the same way a competitor CollidingRecords never
			// returned in the first place would not.
			continue
		}
		if !cand.Bound {
			if _, ok := r.state.ShowID(cand.Show); ok {
				// Its own show id is already confirmed resolvable but it
				// still has not bound: whatever is stopping
				// RebindPendingShowIDs from converging it is not this
				// attempt's problem to wait on.
				continue
			}
		}
		candidates = append(candidates, cand)
	}
	if len(candidates) == 0 {
		return fppConnectHeldRecord{}, false, false
	}

	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if ta, tb := r.fppConnectCompetitorTier(a), r.fppConnectCompetitorTier(b); ta != tb {
			return ta > tb
		}
		if !a.ReceivedAt.Equal(b.ReceivedAt) {
			return a.ReceivedAt.Before(b.ReceivedAt)
		}
		return a.Name < b.Name
	})

	strongest = candidates[0]
	return strongest, true, !strongest.Bound
}

// fppConnectRegisterFields is the field order POST /assets requires before the
// file part. show is rec.ShowID: the API rejects a display name. A song is
// show-wide, so every audio node gets it and it has no target.
func fppConnectRegisterFields(rec fppConnectHeldRecord, mediaType, nodeID string) [][2]string {
	if mediaType == "audio" {
		return [][2]string{
			{"show", rec.ShowID},
			{"sequence", rec.LogicalSequence},
			{"mediaType", mediaType},
			{"targetKind", "show"},
		}
	}
	return [][2]string{
		{"show", rec.ShowID},
		{"sequence", rec.LogicalSequence},
		{"mediaType", mediaType},
		{"targetKind", "node"},
		{"target", nodeID},
	}
}

// These statuses never change on a retry of the same bytes. 401 is excluded so
// the record stays pending until an operator fixes the token and restarts the
// agent (the token is read once); 500 and 507 can recover, so they retry too.
var fppConnectRegisterTerminalStatuses = map[int]bool{
	http.StatusBadRequest:            true,
	http.StatusForbidden:             true,
	http.StatusMethodNotAllowed:      true,
	http.StatusRequestEntityTooLarge: true,
}

// attemptRegister makes at most one attempt and classifies it: a 200 matching the
// content hash is registered, fppConnectRegisterTerminalStatuses are failed, and
// other 4xx, 5xx and transport errors are pending.
func (r *fppConnectRegistrar) attemptRegister(rec fppConnectHeldRecord) fppConnectRegisterOutcome {
	mediaType, registrable := fppConnectMediaTypeForDir(rec.Dir)
	if !registrable {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationSkipped,
			reason: fmt.Sprintf("%s files are kept on this node and not registered.", rec.Dir),
		}
	}

	// An empty sequence slug can never become valid, so fail it before looking at
	// the coordinator or the file.
	if rec.LogicalSequence == "" {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationFailed,
			reason: fmt.Sprintf("Cannot derive a sequence ID from filename %q: no [a-z0-9] character.", rec.Name),
		}
	}

	// An empty ShowID can still be resolved, so this is pending, never failed.
	// Sending show="" would only earn a terminal refusal.
	if rec.ShowID == "" {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationPending,
			reason: fmt.Sprintf("Show ID unresolved for uploaded file %q.", rec.Name),
		}
	}

	if rec.Dir == fppConnectMusicDir && rec.PairedSequence == "" && r.now().Sub(rec.ReceivedAt) < r.pairingGrace {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationPending,
			reason: "Waiting for the sequence paired with this audio file.",
		}
	}

	// Two names can slug to one sequence id and would silently supersede each other
	// at the API. claimIdentity picks one winner from the strongest of all the
	// competitors.
	identityKey := fppConnectIdentityKey(rec.Dir, rec.ShowID, rec.LogicalSequence)
	myKey := rec.Dir + "/" + rec.Name
	colliding := r.held.CollidingRecords(rec.Dir, rec.Name, rec.ShowID, rec.Show, rec.LogicalSequence)
	other, otherKnown, otherAwaitingShowID := r.strongestCompetitor(colliding)
	otherKey, otherReceivedAt, otherRegistered := "", time.Time{}, false
	if otherKnown {
		otherKey = other.Dir + "/" + other.Name
		otherReceivedAt = other.ReceivedAt
		otherRegistered = other.RegistrationState == fppConnectRegistrationRegistered
	}
	if won, ownerKey := r.claimIdentity(myKey, identityKey, rec.ReceivedAt, otherKnown, otherKey, otherReceivedAt, otherRegistered); !won {
		ownerName := ownerKey
		if otherKnown && otherKey == ownerKey {
			// other.Name comes from a request header. Bound it here because
			// RegistrationReason is persisted to disk as well as reported.
			ownerName = fppConnectBoundEventString(other.Name)
		}
		if otherAwaitingShowID {
			return fppConnectRegisterOutcome{
				kind: fppConnectRegistrationPending,
				reason: fmt.Sprintf(
					"Sequence name collision check pending for %s. Retrying.", ownerName),
			}
		}
		// A collision loss is pending, not failed: if the winner is removed, rebound or
		// fails, a later retry can win without a new upload.
		return fppConnectRegisterOutcome{
			kind: fppConnectRegistrationPending,
			reason: fmt.Sprintf(
				"This file and %s map to sequence ID %s. Rename one file and upload it again.", ownerName, rec.LogicalSequence),
		}
	}

	baseURL := r.state.CoordinatorBaseURL()
	if baseURL == "" {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationPending,
			reason: "Coordinator base URL not configured.",
		}
	}

	path := r.held.HeldFilePath(rec.Dir, rec.Name)
	f, err := os.Open(path)
	if err != nil {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationPending,
			reason: fmt.Sprintf("Cannot open uploaded file %q: %v", path, err),
		}
	}
	defer func() { _ = f.Close() }()

	ctx, cancel := context.WithTimeout(r.ctx, fppConnectRegisterTimeout)
	defer cancel()

	// Build the request before starting the writer goroutine, or a build error would
	// leave it blocked forever. Closing pr also unblocks the writer on every early
	// return.
	url := strings.TrimRight(baseURL, "/") + "/api/v1/assets"
	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, pr)
	if err != nil {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationPending,
			reason: fmt.Sprintf("Cannot build asset registration request: %v", err),
		}
	}

	mw := multipart.NewWriter(pw)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}

	go fppConnectWriteRegisterBody(mw, pw, f, rec, mediaType, r.nodeID)

	resp, err := fppConnectRegisterHTTPClient.Do(req)
	if err != nil {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationPending,
			reason: fmt.Sprintf("Asset registration request failed: %v", err),
		}
	}
	defer func() { _ = resp.Body.Close() }()

	// A problem+json body, and the 200 response body, are both small JSON
	// documents (never the uploaded bytes): capped generously, not
	// unbounded, against a misbehaving coordinator.
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode == http.StatusOK {
		outcome := fppConnectClassifyRegisterSuccess(body, rec.ContentHash)
		if rec.Dir == fppConnectMusicDir {
			outcome.note = fppConnectSongNote(rec)
		}
		return outcome
	}

	problemType, detail := fppConnectDecodeProblem(body)
	if fppConnectRegisterTerminalStatuses[resp.StatusCode] {
		if detail == "" {
			detail = fmt.Sprintf("Asset registration refused: HTTP %d.", resp.StatusCode)
		}
		return fppConnectRegisterOutcome{kind: fppConnectRegistrationFailed, problemType: problemType, reason: detail}
	}

	reason := detail
	if reason == "" {
		reason = fmt.Sprintf("Asset registration failed: unexpected HTTP %d.", resp.StatusCode)
	}
	return fppConnectRegisterOutcome{kind: fppConnectRegistrationPending, reason: reason}
}

// fppConnectWriteRegisterBody streams rec's multipart registration body
// into pw: every field part in fppConnectRegisterFields' required order,
// then the file part last, copied directly from f without ever buffering
// the whole file in memory. Always closes pw (with the first error
// encountered, if any) so the reading side of the pipe observes either a
// clean EOF or that error, never a hang.
func fppConnectWriteRegisterBody(mw *multipart.Writer, pw *io.PipeWriter, f *os.File, rec fppConnectHeldRecord, mediaType, nodeID string) {
	err := func() error {
		for _, kv := range fppConnectRegisterFields(rec, mediaType, nodeID) {
			if err := mw.WriteField(kv[0], kv[1]); err != nil {
				return err
			}
		}
		part, err := mw.CreateFormFile("file", rec.Name)
		if err != nil {
			return err
		}
		if _, err := io.Copy(part, f); err != nil {
			return err
		}
		return mw.Close()
	}()
	if err != nil {
		_ = pw.CloseWithError(err)
		return
	}
	_ = pw.Close()
}

// fppConnectAssetResponse is POST /api/v1/assets' 200 body shape
// (api/openapi.yaml's AssetResponse/Asset schemas), narrowed to the three
// fields this seam reads.
type fppConnectAssetResponse struct {
	Asset struct {
		ID          string `json:"id"`
		ContentHash string `json:"contentHash"`
	} `json:"asset"`
	RolledBack bool `json:"rolledBack"`
}

// fppConnectClassifyRegisterSuccess decodes a 200 registration response
// and verifies its content hash against wantHash (this node's own
// FC2-computed hash): a mismatch is a failure this seam records, never a
// registration it trusts. See this seam's spec: "Verify the returned
// content hash equals the hash FC2 computed; a mismatch is recorded as a
// failure and the record stays unregistered."
func fppConnectClassifyRegisterSuccess(body []byte, wantHash string) fppConnectRegisterOutcome {
	var resp fppConnectAssetResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationPending,
			reason: fmt.Sprintf("Cannot read asset registration response: %v", err),
		}
	}
	if resp.Asset.ContentHash != wantHash {
		return fppConnectRegisterOutcome{
			kind:   fppConnectRegistrationFailed,
			reason: fmt.Sprintf("Asset registration content hash mismatch: received %q, expected %q", resp.Asset.ContentHash, wantHash),
		}
	}
	return fppConnectRegisterOutcome{
		kind:       fppConnectRegistrationRegistered,
		assetID:    resp.Asset.ID,
		rolledBack: resp.RolledBack,
	}
}

// fppConnectProblem is RFC 9457 application/problem+json's shape
// (api/openapi.yaml's Problem schema), narrowed to the two fields this
// seam records verbatim as failure evidence.
type fppConnectProblem struct {
	Type   string `json:"type"`
	Detail string `json:"detail"`
}

// fppConnectDecodeProblem best-effort decodes body as a Problem, returning
// ("", "") for a body that is not one (never an error: an unexpected
// non-JSON body from a broken coordinator is still classified by status
// code alone, one level up).
func fppConnectDecodeProblem(body []byte) (problemType, detail string) {
	var p fppConnectProblem
	if err := json.Unmarshal(body, &p); err != nil {
		return "", ""
	}
	return p.Type, p.Detail
}
