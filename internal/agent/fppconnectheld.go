package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// This file is FC2's held-file store (Track E phase 2, ADR-044 decisions 8
// and 9): the node's memory of every file a chunked xLights upload has
// completed, its content hash, and its show binding, persisted so a
// restart does not lose it. fppconnectupload.go's HTTP handlers are its
// only writer; fppconnecthttp.go's GET /api/playlist/{name} handler,
// internal/agent/renderreport.go (the only place ADR-044 decision 8's
// unbound-held-file evidence reaches an operator), and FC3's registration
// seam (via SetOnHeld/Held) are its readers.
//
// Layout under <AssetDir>/fppConnectUploadStateSubdir:
//
//	staging/<dir>/<Upload-Name>.partial  in-progress bytes
//	held/<dir>/<Upload-Name>             assembled, hashed bytes
//	index.json                           every held record, every pending
//	                                      binding, and the bounded evidence
//	                                      log
//
// staging/ is swept at boot (sweepFPPConnectUploadStaging, mirroring
// assets.go's sweepAssetStaging): a partial file left behind by an
// interrupted process is never a partially-usable asset. held/ and
// index.json are never touched by that sweep.
//
// An in-progress upload's offset, running content hash, and asset-
// directory-cap reservation live only in memory (s.inFlight), not on disk:
// a restart already discards every partial file at boot regardless (the
// sweep above), so persisting that bookkeeping to disk would only add I/O
// per chunk for state a restart throws away anyway.

// fppConnectUploadStateSubdir roots FC2's own durable state under the
// agent's asset directory, matching internal/agent/heldcatalog.stateSubdir
// and fppConnectStateSubdir's identical convention of no second configured
// directory. Distinct from both of those, and from assets.go's ".staging",
// so none of this package's several staging areas can collide.
const fppConnectUploadStateSubdir = "fppconnect-uploads"

const fppConnectIndexFileName = "index.json"

// fppConnectAllowedDirs is ADR-044 decision 4's directory allowlist: only
// these three names are ever accepted as the {dir} path segment of
// PATCH/POST /api/file/{dir}. Not "effects" (xLights' own effects
// directory): this seam never receives .eseq files, and RES-003 section
// 9.4 lists it only as one of real FPP's four accepted directories, never
// as one ShowMesh accepts.
var fppConnectAllowedDirs = map[string]bool{
	"sequences": true,
	"music":     true,
	"videos":    true,
}

// fppConnectHeldRecord is one file this node has fully received: its
// identity on disk (Dir, Name), its content (SizeBytes, ContentHash), when
// assembly completed (ReceivedAt), and its current show binding. Bound is
// false for a held-but-unbound file (ADR-044 decision 8's "kept,
// registered nowhere, reported as an unbound held file"); UnboundReason
// then names which unresolved case produced that (see completeLocked),
// distinguishing the states ADR-039 decision 5 requires stay distinct.
type fppConnectHeldRecord struct {
	Dir         string    `json:"dir"`
	Name        string    `json:"name"`
	SizeBytes   int64     `json:"sizeBytes"`
	ContentHash string    `json:"contentHash"`
	ReceivedAt  time.Time `json:"receivedAt"`

	Bound bool   `json:"bound"`
	Show  string `json:"show,omitempty"`

	// ShowID is Show's resolved config object id (FC3, ADR-028 decision
	// 8), set whenever Bound is true: xLights and FC2's own binding speak
	// only Show's display name, but POST /api/v1/assets' `show` field
	// requires the id, which the coordinator's own showExists validates
	// against, not the name. Resolved once, at bind time, from the
	// coordinator's pushed "shows" id/name list (fppConnectView.ShowID),
	// alongside Show rather than computed again by the registrar, so the
	// two can never drift apart from each other.
	ShowID          string `json:"showId,omitempty"`
	LogicalSequence string `json:"logicalSequence,omitempty"`
	UnboundReason   string `json:"unboundReason,omitempty"`

	// PairedSequence is the sequence file a music file was uploaded with,
	// and what its audio asset is named after. Empty for every other file.
	PairedSequence string `json:"pairedSequence,omitempty"`

	// RegistrationState is FC3's addition (ADR-028 decision 8): "" for a
	// bound file this lane has not yet attempted to register, one of
	// [fppConnectRegistrationSkipped] (a videos file: this lane registers
	// sequences and music only), [fppConnectRegistrationPending] (an
	// attempt failed retryably and another is scheduled),
	// [fppConnectRegistrationRegistered] (the coordinator accepted it), or
	// [fppConnectRegistrationFailed] (a non-retryable coordinator refusal,
	// or a local content-hash mismatch against the coordinator's
	// response). Always "" for an unbound record: ADR-030 decision 5's
	// "interrupted upload registers nothing" extends to "unresolvable
	// binding registers nothing," and this state must never read as
	// "pending" for a file that was never a registration candidate at all.
	RegistrationState string `json:"registrationState,omitempty"`

	// RegistrationAssetID is the coordinator-assigned asset id, set only
	// when RegistrationState is "registered".
	RegistrationAssetID string `json:"registrationAssetId,omitempty"`

	// RegistrationRolledBack mirrors the coordinator's own rolledBack flag
	// (ADR-028 decision 10) from the registration that produced
	// RegistrationAssetID.
	RegistrationRolledBack bool `json:"registrationRolledBack,omitempty"`

	// RegistrationReason is operator-readable evidence for RegistrationState. It
	// is empty for "" and "registered", except that a song keeps its asset name and
	// a rebind of a registered file keeps the superseded asset id.
	RegistrationReason string `json:"registrationReason,omitempty"`

	// RegistrationProblemType is the coordinator's RFC 9457 problem `type`
	// for a non-retryable refusal, set only when RegistrationState is
	// "failed" and the failure came from the coordinator's own response
	// (empty for a locally-detected failure, e.g. a content-hash
	// mismatch).
	RegistrationProblemType string `json:"registrationProblemType,omitempty"`

	// RegistrationNextRetryAt is when the retry loop will next attempt
	// registration, set only when RegistrationState is "pending".
	RegistrationNextRetryAt time.Time `json:"registrationNextRetryAt,omitempty"`
}

// fppConnectEvent is evidence not (necessarily) tied to any one held
// file's current state: a POST /api/playlist/{name} whose name matched no
// show or matched more than one ("unknown"/"ambiguous", ADR-044 decision
// 8), or a refused upload chunk ("too-large", "dir-full", "disk-full",
// "gap", "bad-name", "bad-dir", ADR-044 decision 4). Kept as a small
// bounded log (fppConnectMaxEvents) alongside the held records rather than
// invented as a second store, since both exist for the same reason: an
// operator must be able to see what happened without reading logs, and
// xLights never inspects any of these calls' response status.
type fppConnectEvent struct {
	Kind string    `json:"kind"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`

	// Dir and Reason are set for a refused-upload event; Entries,
	// EntriesTruncated and MatchCount are set for an "unknown"/"ambiguous"
	// playlist event. The two families never populate each other's
	// fields.
	Dir    string `json:"dir,omitempty"`
	Reason string `json:"reason,omitempty"`

	// Entries is capped at fppConnectMaxEventEntries because one playlist body can
	// name thousands of files and every report would carry them. EntriesTruncated
	// counts what was cut, so capping is never silent.
	Entries          []string `json:"entries,omitempty"`
	EntriesTruncated int      `json:"entriesTruncated,omitempty"`
	MatchCount       int      `json:"matchCount,omitempty"`
}

// fppConnectMaxEvents bounds fppConnectHeldStore.events: the oldest event
// is dropped once this many are held, so a misbehaving or merely curious
// client posting many unknown playlist names, or triggering many refused
// uploads, cannot grow this file without bound.
const fppConnectMaxEvents = 50

// fppConnectMaxEventEntries bounds fppConnectEvent.Entries; see that
// field's own doc comment.
const fppConnectMaxEventEntries = 32

// fppConnectMaxEventStringBytes bounds an event's Name, Dir, Reason and each
// entry. Any one of them unbounded could push a single event past the MQTT
// envelope limit, however few entries it carries.
const fppConnectMaxEventStringBytes = 256

// fppConnectEventStringTruncatedSuffix marks a string this store bounded
// at record time, matching mqttproto.RenderStderrTruncatedSuffix's own
// "truncation is visible, never silent" rule one field over.
const fppConnectEventStringTruncatedSuffix = "...[truncated]"

// fppConnectBoundEventString truncates s to fppConnectMaxEventStringBytes
// bytes, appending fppConnectEventStringTruncatedSuffix when truncation
// actually happens. Pure and side-effect-free so it can be exercised
// directly in a test.
func fppConnectBoundEventString(s string) string {
	if len(s) <= fppConnectMaxEventStringBytes {
		return s
	}
	cut := fppConnectMaxEventStringBytes - len(fppConnectEventStringTruncatedSuffix)
	if cut < 0 {
		cut = 0
	}
	return s[:cut] + fppConnectEventStringTruncatedSuffix
}

// capEventEntries caps both the number of entries and the length of each one,
// since a count cap alone does not stop one oversized entry. It reports how
// many entries were cut.
func capEventEntries(entries []string) (capped []string, truncated int) {
	if len(entries) > fppConnectMaxEventEntries {
		truncated = len(entries) - fppConnectMaxEventEntries
		entries = entries[:fppConnectMaxEventEntries]
	}
	capped = make([]string, len(entries))
	for i, e := range entries {
		capped[i] = fppConnectBoundEventString(e)
	}
	return capped, truncated
}

// fppConnectMaxPending bounds fppConnectHeldStore.pending the same way
// fppConnectMaxEvents bounds events: oldest entries are evicted first once
// this many are held. RES-003 section 10.6's playlist body has no size
// limit of its own beyond fppConnectMaxPlaylistBodyBytes (1 MiB), which
// alone could carry tens of thousands of distinct sequenceName/mediaName
// entries, so an unbounded pending map would grow (and be persisted)
// without bound from a single POST.
const fppConnectMaxPending = 500

// fppConnectPendingBinding is the show a playlist post named for a file not yet
// held. ShowID is empty when the name is known but its id has not been pushed;
// RebindPendingShowIDs fills it in later.
type fppConnectPendingBinding struct {
	ShowName string `json:"showName"`
	ShowID   string `json:"showId"`

	// PairedSequence is the sequence file the playlist post paired this
	// media file with, when it named one.
	PairedSequence string `json:"pairedSequence,omitempty"`
}

// fppConnectUnboundReasonShowIDNotPushed marks a show name that resolves but
// whose id has not been pushed yet. It is not ambiguity: a later push resolves
// it with no operator action.
const fppConnectUnboundReasonShowIDNotPushed = "show id not yet pushed"

// fppConnectIndex is the whole of fppConnectHeldStore's durable state, and
// exactly what persistLocked/load read and write as one JSON document,
// matching internal/agent/heldcatalog.FileStore's identical "one atomic
// file holds the one durable record" discipline, generalized here to a
// small collection rather than a single record.
type fppConnectIndex struct {
	Records map[string]fppConnectHeldRecord     `json:"records"`
	Pending map[string]fppConnectPendingBinding `json:"pending"`
	// PendingOrder is Pending's insertion order, oldest first, so
	// fppConnectMaxPending's eviction survives a restart correctly rather
	// than reverting to Go's unspecified map iteration order.
	PendingOrder []string          `json:"pendingOrder"`
	Events       []fppConnectEvent `json:"events"`
}

// fppConnectChunkWriter is the seam a test substitutes to inject a disk-
// full outcome (ADR-044 decision 4's fourth bound) without actually
// filling a disk. The production implementation, osFPPConnectChunkWriter,
// writes through the real filesystem.
type fppConnectChunkWriter interface {
	// WriteChunk copies up to n bytes from r into path at offset. With truncate set,
	// path holds only the bytes of this call, so no tail of an earlier attempt can
	// survive even if removing the stale file failed.
	WriteChunk(path string, offset int64, r io.Reader, n int64, truncate bool) (written int64, err error)
}

// fppConnectChunkFile is the *os.File subset the chunk writer needs. Close can
// report a full disk, so its error is never discarded.
type fppConnectChunkFile interface {
	io.WriterAt
	io.Closer
}

// fppConnectOpenChunkFile opens path for osFPPConnectChunkWriter.WriteChunk,
// a package-level var matching fppConnectRegisterHTTPClient's identical
// swap-for-tests convention: a test substitutes a fppConnectChunkFile whose
// Close deliberately fails, standing in for a real filesystem condition
// (ENOSPC under delayed allocation, a network mount) a sandboxed test
// cannot reliably reproduce, while still exercising osFPPConnectChunkWriter's
// own real Close-handling logic unchanged.
var fppConnectOpenChunkFile = func(path string, flags int, perm os.FileMode) (fppConnectChunkFile, error) {
	return os.OpenFile(path, flags, perm)
}

// osFPPConnectChunkWriter is fppConnectChunkWriter's real implementation:
// open (creating or truncating as directed), then a single positioned
// streaming copy. Offset is always exactly the file's current size by the
// time this is called for a non-truncating write (WriteChunk's gap check
// enforces that), so this never leaves a hole.
type osFPPConnectChunkWriter struct{}

func (osFPPConnectChunkWriter) WriteChunk(path string, offset int64, r io.Reader, n int64, truncate bool) (int64, error) {
	flags := os.O_CREATE | os.O_WRONLY
	if truncate {
		flags |= os.O_TRUNC
	}
	f, err := fppConnectOpenChunkFile(path, flags, 0o644)
	if err != nil {
		return 0, err
	}
	written, copyErr := io.Copy(io.NewOffsetWriter(f, offset), io.LimitReader(r, n))
	closeErr := f.Close()
	if copyErr != nil {
		return written, copyErr
	}
	// Close can report a full disk or another write failure (delayed allocation,
	// network mounts), so its error is checked. Otherwise bytes never committed to
	// disk would be hashed and recorded as received.
	return written, closeErr
}

// fppConnectIsDiskFull reports whether err is the ENOSPC outcome ADR-044
// decision 4's fourth bound requires be classified distinctly from a
// generic write failure. errors.Is unwinds through the *fs.PathError (or
// similar) net/http's and os's own write paths wrap a raw syscall.Errno
// in, which is exactly what a fake fppConnectChunkWriter in a test, or a
// real ENOSPC from the kernel, both produce.
func fppConnectIsDiskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC)
}

// fppConnectChunkOutcome is WriteChunk's result: exactly one of these per
// call, each mapped to one HTTP status by fppconnectupload.go's
// handleFilePatch.
type fppConnectChunkOutcome int

const (
	// fppConnectChunkAccepted: the chunk landed; more are expected before
	// this upload completes.
	fppConnectChunkAccepted fppConnectChunkOutcome = iota
	// fppConnectChunkCompleted: this chunk completed the upload; rec is
	// the resulting held record, already resolved (bound or unbound).
	fppConnectChunkCompleted
	// fppConnectChunkGap: offset did not match bytes already received;
	// the fragment was discarded.
	fppConnectChunkGap
	// fppConnectChunkTooLarge: the per-file cap, or the declared
	// Upload-Length, was or would be exceeded; the fragment was
	// discarded (or, at offset 0, nothing was ever written).
	fppConnectChunkTooLarge
	// fppConnectChunkDirFull: the total asset-directory cap would be
	// exceeded; nothing was written.
	fppConnectChunkDirFull
	// fppConnectChunkDiskFull: the filesystem returned ENOSPC while
	// writing; the fragment was discarded.
	fppConnectChunkDiskFull
	// fppConnectChunkWriteFailed: any other I/O failure (creating a
	// directory, writing, or renaming into place); the fragment was
	// discarded and nothing was registered.
	fppConnectChunkWriteFailed
)

// fppConnectInFlight is one upload's memory-only state: a running hash (so
// completion never re-reads the file) and a reservation: uploadLength minus
// bytesReceived counts against the directory cap for concurrent uploads.
type fppConnectInFlight struct {
	hash          hash.Hash
	bytesReceived int64
	uploadLength  int64

	// writing is true while a goroutine copies a chunk with the mutex released. Any
	// other locked section must check it, and refuse, before changing or deleting
	// this entry.
	writing bool

	// lastChunkAt is stamped on creation and on each reconciled chunk. The idle
	// sweep uses it to release an abandoned upload's reservation.
	lastChunkAt time.Time
}

// fppConnectHeldStore is the whole of FC2's server-side state: in-flight
// chunk bookkeeping (fppConnectInFlight) lives only in memory, but every
// completed file's record, every pending (not-yet-held) binding, and the
// bounded evidence log live here, guarded by one mutex and persisted as
// one atomic JSON document (fppConnectIndex) on every mutation.
//
// One mutex serializes every upload chunk and every playlist POST across
// every directory and every file: a deliberate simplification, not an
// oversight. ADR-044's client is one xLights instance talking to one node,
// and correctness (never miscounting the asset-directory cap under a race,
// never losing a gap detection to a concurrent write) is worth more here
// than concurrent throughput a single compatibility client will not
// exercise.
type fppConnectHeldStore struct {
	mu       sync.Mutex
	assetDir string
	writer   fppConnectChunkWriter
	logger   *slog.Logger

	records map[string]fppConnectHeldRecord     // key: dir + "/" + name
	pending map[string]fppConnectPendingBinding // file name -> show name/id
	// pendingOrder is pending's insertion order, oldest first; see
	// fppConnectMaxPending.
	pendingOrder []string
	events       []fppConnectEvent

	inFlight map[string]*fppConnectInFlight // key: dir + "/" + name

	onHeld func(fppConnectHeldRecord)
}

// newFPPConnectHeldStore constructs a store rooted at assetDir, backed by
// the real filesystem, loading any persisted index from a previous run. A
// load failure (missing file is not a failure; a corrupt one is) is
// logged and treated as an empty store, matching agent.go's own "a corrupt
// held-catalog file is exactly as untrustworthy as no catalog at all"
// precedent for heldcatalog.FileStore.Load: losing this seam's memory of
// prior bindings must never crash the agent or block it from accepting a
// fresh upload.
func newFPPConnectHeldStore(assetDir string, logger *slog.Logger) *fppConnectHeldStore {
	return newFPPConnectHeldStoreWithWriter(assetDir, osFPPConnectChunkWriter{}, logger)
}

// newFPPConnectHeldStoreWithWriter is newFPPConnectHeldStore's fuller
// form, taking an explicit fppConnectChunkWriter so a test can inject a
// disk-full (or otherwise failing) writer without touching a real
// filesystem's free space.
func newFPPConnectHeldStoreWithWriter(assetDir string, writer fppConnectChunkWriter, logger *slog.Logger) *fppConnectHeldStore {
	s := &fppConnectHeldStore{
		assetDir: assetDir,
		writer:   writer,
		logger:   logger,
		records:  map[string]fppConnectHeldRecord{},
		pending:  map[string]fppConnectPendingBinding{},
		inFlight: map[string]*fppConnectInFlight{},
	}
	if err := s.load(); err != nil {
		logger.Warn("fppconnect: failed to load held upload index; starting with an empty catalog", "error", err)
	}
	return s
}

// SetOnHeld registers the callback invoked, synchronously and still under
// this store's lock, every time a held record is created or its binding
// changes: on upload completion (bound or not) and on every successful
// POST /api/playlist/{name} bind. This is FC3's hook: the registration
// seam listens here to learn when a file is ready to register with the
// coordinator's asset store. nil (the default; nothing calls SetOnHeld
// before FC3 exists) means no callback runs. Because this runs under the
// store's lock, an implementation must return quickly and must never call
// back into this store.
func (s *fppConnectHeldStore) SetOnHeld(fn func(fppConnectHeldRecord)) {
	s.mu.Lock()
	s.onHeld = fn
	s.mu.Unlock()
}

// Held returns every held record, sorted by dir then name for a stable,
// readable listing. This is FC3's second hook: a registration seam that
// starts after this node already holds files (a restart, for instance)
// reads its backlog here rather than waiting on SetOnHeld alone. It is
// also what internal/agent/renderreport.go reads to publish ADR-044
// decision 8's unbound-held-file evidence.
func (s *fppConnectHeldStore) Held() []fppConnectHeldRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]fppConnectHeldRecord, 0, len(s.records))
	for _, rec := range s.records {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir < out[j].Dir
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Events returns a copy of the bounded evidence log (unknown/ambiguous
// playlist posts and refused uploads), oldest first.
func (s *fppConnectHeldStore) Events() []fppConnectEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]fppConnectEvent, len(s.events))
	copy(out, s.events)
	return out
}

// HeldFilePath returns the on-disk path of the completed, held file for
// (dir, name), for FC3's registrar to open and stream as the registration
// request's file part. Exported (unlike the identical unexported
// heldFilePath below) because the registrar lives in a different file
// within this same package but has no other need to reach into this
// store's internal layout.
func (s *fppConnectHeldStore) HeldFilePath(dir, name string) string {
	return s.heldFilePath(dir, name)
}

// RecordFor returns the current record for (dir, name), if any. The register
// loop reads it on every iteration because the copy it was started with can be
// stale after a rebind or a new upload.
func (s *fppConnectHeldStore) RecordFor(dir, name string) (fppConnectHeldRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[dir+"/"+name]
	return rec, ok
}

// CollidingRecords returns every other record in dir with the same identity:
// bound to showID, or awaiting the id of showName, with logicalSequence. All are
// returned because the strongest one may not be the first found.
func (s *fppConnectHeldStore) CollidingRecords(dir, name, showID, showName, logicalSequence string) []fppConnectHeldRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []fppConnectHeldRecord
	for _, rec := range s.records {
		if rec.Dir != dir || rec.Name == name || rec.LogicalSequence != logicalSequence {
			continue
		}
		if rec.Bound && rec.ShowID == showID {
			out = append(out, rec)
			continue
		}
		if !rec.Bound && rec.UnboundReason == fppConnectUnboundReasonShowIDNotPushed && rec.Show == showName {
			out = append(out, rec)
		}
	}
	return out
}

// setRegistrationLocked applies one registration transition and persists it.
// It returns false if the record is gone or its hash, ShowID or LogicalSequence
// changed, so a stale attempt never overwrites newer state. s.mu held.
func (s *fppConnectHeldStore) setRegistrationLocked(dir, name, wantHash, wantShowID, wantLogicalSequence string, apply func(*fppConnectHeldRecord)) bool {
	key := dir + "/" + name
	rec, exists := s.records[key]
	if !exists || rec.ContentHash != wantHash || rec.ShowID != wantShowID || rec.LogicalSequence != wantLogicalSequence {
		return false
	}
	apply(&rec)
	s.records[key] = rec
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after a registration state change", "dir", dir, "name", name, "error", err)
	}
	return true
}

// SetRegistrationSkipped records that (dir, name), whose content hash and
// resolved identity must still equal wantHash/wantShowID/
// wantLogicalSequence, is held but will never be registered in this lane
// (a music or videos upload: FC3 registers FSEQ content only). reason
// names why, for the render report's evidence. Returns false (a no-op)
// when wantHash, wantShowID, or wantLogicalSequence no longer matches the
// current record.
func (s *fppConnectHeldStore) SetRegistrationSkipped(dir, name, wantHash, wantShowID, wantLogicalSequence, reason string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setRegistrationLocked(dir, name, wantHash, wantShowID, wantLogicalSequence, func(rec *fppConnectHeldRecord) {
		rec.RegistrationState = fppConnectRegistrationSkipped
		rec.RegistrationReason = reason
		rec.RegistrationProblemType = ""
		rec.RegistrationNextRetryAt = time.Time{}
	})
}

// SetRegistrationPending records that a registration attempt for (dir,
// name) failed retryably: reason is the transport error, the coordinator's
// problem detail, or "coordinator base URL not configured"; nextRetryAt is
// when the retry loop will try again. Returns false (a no-op) when
// wantHash, wantShowID, or wantLogicalSequence no longer matches the
// current record.
func (s *fppConnectHeldStore) SetRegistrationPending(dir, name, wantHash, wantShowID, wantLogicalSequence, reason string, nextRetryAt time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setRegistrationLocked(dir, name, wantHash, wantShowID, wantLogicalSequence, func(rec *fppConnectHeldRecord) {
		rec.RegistrationState = fppConnectRegistrationPending
		rec.RegistrationReason = reason
		rec.RegistrationProblemType = ""
		rec.RegistrationNextRetryAt = nextRetryAt
	})
}

// SetRegistrationFailed records a non-retryable registration failure for
// (dir, name): problemType is the coordinator's RFC 9457 problem `type`
// (empty for a locally-detected failure, e.g. a content-hash mismatch),
// and reason is its detail, verbatim. Returns false (a no-op) when
// wantHash, wantShowID, or wantLogicalSequence no longer matches the
// current record.
func (s *fppConnectHeldStore) SetRegistrationFailed(dir, name, wantHash, wantShowID, wantLogicalSequence, problemType, reason string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setRegistrationLocked(dir, name, wantHash, wantShowID, wantLogicalSequence, func(rec *fppConnectHeldRecord) {
		rec.RegistrationState = fppConnectRegistrationFailed
		rec.RegistrationReason = reason
		rec.RegistrationProblemType = problemType
		rec.RegistrationNextRetryAt = time.Time{}
	})
}

// SetRegistrationRegistered records that (dir, name) is now registered
// with the coordinator's asset store: assetID and rolledBack are the
// coordinator's own response fields (ADR-028 decision 10). Returns false
// (a no-op) when wantHash, wantShowID, or wantLogicalSequence no longer
// matches the current record.
func (s *fppConnectHeldStore) SetRegistrationRegistered(dir, name, wantHash, wantShowID, wantLogicalSequence, assetID string, rolledBack bool, note string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setRegistrationLocked(dir, name, wantHash, wantShowID, wantLogicalSequence, func(rec *fppConnectHeldRecord) {
		rec.RegistrationState = fppConnectRegistrationRegistered
		rec.RegistrationAssetID = assetID
		rec.RegistrationRolledBack = rolledBack
		rec.RegistrationReason = note
		rec.RegistrationProblemType = ""
		rec.RegistrationNextRetryAt = time.Time{}
	})
}

// SetPairedSequence records that the held music file (dir, name) came with
// sequenceName and renames its asset to match. Returns false (a no-op) when
// wantHash or wantShowID no longer matches the current record.
func (s *fppConnectHeldStore) SetPairedSequence(dir, name, wantHash, wantShowID, sequenceName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := dir + "/" + name
	rec, exists := s.records[key]
	if !exists || rec.ContentHash != wantHash || rec.ShowID != wantShowID {
		return false
	}
	rec.PairedSequence = fppConnectPairedSequenceFor(dir, name, rec.PairedSequence, map[string]string{name: sequenceName})
	rec.LogicalSequence = fppConnectSequenceIDFor(dir, name, rec.PairedSequence)
	s.records[key] = rec
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after pairing a song with its sequence", "dir", dir, "name", name, "error", err)
	}
	return true
}

// MainPlaylistFor returns one fppConnectPlaylistEntry per held record
// currently bound to showName, sorted by file name, for GET
// /api/playlist/{name}. Returns nil (never a non-nil empty slice) when
// nothing is bound; the HTTP handler is what turns that into a JSON "[]"
// rather than "null".
//
// Every entry uses RES-003 section 10.6's "without media" shape
// regardless of which directory the underlying file came from: a held
// music/ or videos/ file bound to a show is emitted here as a
// sequenceName entry too, not the "with media" shape RES-003 documents
// for a paired sequence+media row. That is a real divergence from the
// documented shape, not an oversight; see
// docs/build/TRACK-E-FPP-CONNECT.md's "Listener surface" section for the
// reasoning (this store binds a sequence file and a media file as two
// independent held records sharing one show, never as one paired entry,
// so there is no mediaName to attach to any single entry it constructs),
// and for why it does not break xLights' read-modify-write round trip.
func (s *fppConnectHeldStore) MainPlaylistFor(showName string) []fppConnectPlaylistEntry {
	s.mu.Lock()
	defer s.mu.Unlock()

	var names []string
	for _, rec := range s.records {
		if rec.Bound && rec.Show == showName {
			names = append(names, rec.Name)
		}
	}
	if names == nil {
		return nil
	}
	sort.Strings(names)

	out := make([]fppConnectPlaylistEntry, 0, len(names))
	for _, n := range names {
		out = append(out, fppConnectPlaylistEntry{
			Type:         "sequence",
			Enabled:      1,
			PlayOnce:     0,
			SequenceName: n,
			Duration:     0,
		})
	}
	return out
}

// fppConnectStem returns name's file name stem (RES-003 section 10.6's
// "logical sequence"): name with its final extension removed. A name with
// no extension is its own stem.
func fppConnectStem(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name))
}

// fppConnectLogicalSequenceSlug derives the value the assets API's
// identity requires for POST /api/v1/assets' `sequence` field (FC3,
// ADR-028 decision 8) from name's file name stem: the same slug rule
// every other Track E object id uses (config.ValidateShowObjectID,
// 1 to 64 characters of [a-z0-9-], never starting or ending with a
// hyphen). The stem is lowercased, every run of characters outside
// [a-z0-9] (spaces, underscores, punctuation, and any hyphen already
// present) collapses to one hyphen, leading and trailing hyphens are
// trimmed, and the result is truncated to 64 characters (trimming a
// trailing hyphen the truncation itself could newly expose). "" when the
// stem contains no [a-z0-9] character at all, e.g. a name of only
// punctuation: the caller stores that empty result as-is, and FC3's
// registrar refuses to register it (a request built from an empty
// sequence would only 400 forever) rather than silently sending an
// invalid value.
func fppConnectLogicalSequenceSlug(name string) string {
	stem := strings.ToLower(fppConnectStem(name))
	var b strings.Builder
	pendingHyphen := false // suppresses a hyphen until a real character has been written, so the result never starts with one
	for _, r := range stem {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingHyphen = false
			b.WriteRune(r)
			continue
		}
		pendingHyphen = true
	}
	slug := b.String()
	if len(slug) > 64 {
		slug = strings.TrimSuffix(slug[:64], "-")
	}
	return slug
}

// fppConnectMusicDir is the upload directory whose files register as audio.
const fppConnectMusicDir = "music"

// fppConnectAudioSequenceSuffix keeps a song's asset name apart from the
// sequence it plays with.
const fppConnectAudioSequenceSuffix = "-audio"

// fppConnectSequenceIDFor is the asset name a held file registers under. A
// music file is named after its paired sequence, or after itself when it
// has none, plus fppConnectAudioSequenceSuffix.
func fppConnectSequenceIDFor(dir, name, pairedSequence string) string {
	if dir != fppConnectMusicDir {
		return fppConnectLogicalSequenceSlug(name)
	}
	base := name
	if pairedSequence != "" {
		base = pairedSequence
	}
	slug := fppConnectLogicalSequenceSlug(base)
	if slug == "" {
		return ""
	}
	if room := 64 - len(fppConnectAudioSequenceSuffix); len(slug) > room {
		slug = strings.TrimRight(slug[:room], "-")
	}
	return slug + fppConnectAudioSequenceSuffix
}

// fppConnectPairedSequenceFor returns the sequence file pairs names for a
// music file, or current when pairs has none.
func fppConnectPairedSequenceFor(dir, name, current string, pairs map[string]string) string {
	if dir != fppConnectMusicDir {
		return ""
	}
	if seq := pairs[name]; seq != "" {
		return fppConnectBoundEventString(seq)
	}
	return current
}

// stagingDir, stagingFilePath, heldFileDir, heldFilePath and indexPath are
// this store's own path layout, all rooted at s.assetDir; see this file's
// package doc comment for the full tree.
func (s *fppConnectHeldStore) stagingDir(dir string) string {
	return filepath.Join(s.assetDir, fppConnectUploadStateSubdir, "staging", dir)
}

func (s *fppConnectHeldStore) stagingFilePath(dir, name string) string {
	return filepath.Join(s.stagingDir(dir), name+".partial")
}

func (s *fppConnectHeldStore) heldFileDir(dir string) string {
	return filepath.Join(s.assetDir, fppConnectUploadStateSubdir, "held", dir)
}

func (s *fppConnectHeldStore) heldFilePath(dir, name string) string {
	return filepath.Join(s.heldFileDir(dir), name)
}

func (s *fppConnectHeldStore) indexPath() string {
	return filepath.Join(s.assetDir, fppConnectUploadStateSubdir, fppConnectIndexFileName)
}

// fppConnectInFlightTTL bounds how long an abandoned upload keeps its directory
// cap reservation. It is several read deadlines, so a slow upload is never
// swept, only a stopped one.
const fppConnectInFlightTTL = 3 * fppConnectFileReadDeadline

// fppConnectStuckWritingTTL reclaims an entry still marked writing whose owner
// must be gone without resetting the flag. It is well beyond the longest
// legitimate chunk transfer.
const fppConnectStuckWritingTTL = 3 * fppConnectInFlightTTL // 90 minutes

// sweepIdleInFlightLocked discards idle in-flight entries and their staging
// files. An entry being written is kept until fppConnectStuckWritingTTL.
// s.mu held.
func (s *fppConnectHeldStore) sweepIdleInFlightLocked(now time.Time) {
	for key, inf := range s.inFlight {
		if inf.writing {
			if now.Sub(inf.lastChunkAt) <= fppConnectStuckWritingTTL {
				continue
			}
		} else if now.Sub(inf.lastChunkAt) <= fppConnectInFlightTTL {
			continue
		}
		dir, name := fppConnectSplitKey(key)
		delete(s.inFlight, key)
		_ = os.Remove(s.stagingFilePath(dir, name))
	}
}

// fppConnectSplitKey reverses dir+"/"+name (fppConnectHeldStore's
// internal map key shape) back into its two parts. name itself is
// already validated elsewhere (fppConnectValidPlaylistName) to never
// contain "/", so splitting on the first occurrence is unambiguous even
// though dir theoretically could in principle; dir is always one of
// fppConnectAllowedDirs' three literal, slash-free names in practice.
func fppConnectSplitKey(key string) (dir, name string) {
	parts := strings.SplitN(key, "/", 2)
	if len(parts) != 2 {
		return "", key
	}
	return parts[0], parts[1]
}

// discardFragment removes a staging file and its in-memory entry. The remove
// error is ignored: truncating at offset 0, not this call, is what guarantees no
// stale tail survives a restart of the upload.
func (s *fppConnectHeldStore) discardFragment(dir, name string) {
	key := dir + "/" + name
	delete(s.inFlight, key)
	_ = os.Remove(s.stagingFilePath(dir, name))
}

// refuseLocked records a refusal as evidence, as ADR-044 decision 4 requires,
// and returns WriteChunk's result shape. s.mu held.
func (s *fppConnectHeldStore) refuseLocked(outcome fppConnectChunkOutcome, kind, dir, name, reason string, at time.Time) (fppConnectChunkOutcome, string, fppConnectHeldRecord) {
	s.appendEventLocked(fppConnectEvent{Kind: kind, Dir: dir, Name: name, Reason: reason, At: at})
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after a refusal", "kind", kind, "dir", dir, "name", name, "error", err)
	}
	return outcome, reason, fppConnectHeldRecord{}
}

// RecordRefusal records a refusal that happens before WriteChunk is ever
// called: the directory allowlist ("bad-dir") and Upload-Name safety
// ("bad-name") checks in fppconnectupload.go's HTTP handlers, ahead of any
// staging. Public (unlike refuseLocked) because those checks run outside
// this store's lock.
func (s *fppConnectHeldStore) RecordRefusal(kind, dir, name, reason string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendEventLocked(fppConnectEvent{Kind: kind, Dir: dir, Name: name, Reason: reason, At: at})
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after a refusal", "kind", kind, "dir", dir, "name", name, "error", err)
	}
}

// WriteChunk applies one PATCH chunk. The body is streamed and hashed, never
// buffered or read under the mutex, so a slow client cannot block other callers.
// dir and name must already be validated; a second writer for one key is refused.
func (s *fppConnectHeldStore) WriteChunk(dir, name string, offset, uploadLength int64, body io.Reader, n int64, maxFileBytes, maxAssetDirBytes int64, at time.Time, activeShow func() (name string, known bool, everSet bool), resolveShowID func(name string) (id string, ok bool), showNames func() []string) (outcome fppConnectChunkOutcome, reason string, rec fppConnectHeldRecord) {
	key := dir + "/" + name
	stagingPath := s.stagingFilePath(dir, name)

	inf, bytesReceived, prepOutcome, prepReason, ok := s.prepareChunkLocked(dir, name, key, stagingPath, offset, uploadLength, n, maxFileBytes, maxAssetDirBytes, at)
	if !ok {
		return prepOutcome, prepReason, fppConnectHeldRecord{}
	}

	// finishedNormally limits the deferred cleanup to the panic path; otherwise
	// finishChunkLocked does the reconciling.
	finishedNormally := false
	defer func() {
		if finishedNormally {
			return
		}
		// A panic leaves the hash ahead of bytesReceived, so discard the whole fragment
		// to force a restart at offset 0. Only discard if this attempt still owns key: a
		// newer entry must not be removed.
		s.mu.Lock()
		if s.inFlight[key] == inf {
			s.discardFragment(dir, name)
		}
		s.mu.Unlock()
	}()

	// Unlocked from here through the copy: see this function's own doc
	// comment. TeeReader hashes exactly the bytes the writer actually
	// reads from body, whether or not the write ultimately succeeds; a
	// failed write is discarded in finishChunkLocked, so a hash polluted
	// by an aborted write never survives to be used.
	teed := io.TeeReader(body, inf.hash)
	written, writeErr := s.writer.WriteChunk(stagingPath, offset, teed, n, offset == 0)

	outcome, reason, rec = s.finishChunkLocked(dir, name, key, stagingPath, inf, bytesReceived, n, uploadLength, written, writeErr, at, activeShow, resolveShowID, showNames)
	finishedNormally = true
	return outcome, reason, rec
}

// prepareChunkLocked validates one chunk and, on success, installs (or
// reuses) its in-flight entry with writing set true, all under s.mu,
// which it releases before returning either way. ok is false whenever the
// chunk is refused outright (outcome/reason already recorded as evidence
// where applicable); ok is true only when the caller must proceed to copy
// the chunk and call finishChunkLocked.
func (s *fppConnectHeldStore) prepareChunkLocked(dir, name, key, stagingPath string, offset, uploadLength, n, maxFileBytes, maxAssetDirBytes int64, at time.Time) (inf *fppConnectInFlight, bytesReceived int64, outcome fppConnectChunkOutcome, reason string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.sweepIdleInFlightLocked(at)

	existing, exists := s.inFlight[key]

	// Refuse a second request for a key whose chunk is still being copied, so two
	// goroutines never write one staging file.
	if exists && existing.writing {
		o, r, _ := s.refuseLocked(fppConnectChunkGap, "gap", dir, name, fmt.Sprintf(
			"another request for %q is already in progress; refused rather than racing it", name), at)
		return nil, 0, o, r, false
	}

	if offset == 0 {
		// Offset 0 always starts fresh: drop any in-memory tracking and
		// best-effort remove any stale fragment of the same name before
		// anything else (ADR-044 decision 9's "the first chunk" reasoning
		// starts here). The write below's truncate=true is the real
		// guarantee against a surviving stale tail; see discardFragment's
		// doc comment.
		s.discardFragment(dir, name)
		exists = false
	} else if !exists || offset != existing.bytesReceived {
		s.discardFragment(dir, name)
		o, r, _ := s.refuseLocked(fppConnectChunkGap, "gap", dir, name, fmt.Sprintf(
			"Part of %s arrived out of order and was discarded. Upload it again from xLights.", name), at)
		return nil, 0, o, r, false
	} else if uploadLength != existing.uploadLength {
		// A changed Upload-Length is refused: it would mis-size the held record and let
		// bytesReceived outgrow the reservation, creating false headroom under the
		// directory cap.
		s.discardFragment(dir, name)
		o, r, _ := s.refuseLocked(fppConnectChunkGap, "length-mismatch", dir, name, fmt.Sprintf(
			"The size of %s changed during the upload, so it was discarded. Upload it again.", name), at)
		return nil, 0, o, r, false
	}

	if exists {
		bytesReceived = existing.bytesReceived
	}

	if offset == 0 {
		if uploadLength > maxFileBytes {
			s.logger.Warn("fppconnect: refused an upload over the per-file cap", "dir", dir, "name", name, "upload_length_bytes", uploadLength, "max_file_bytes", maxFileBytes)
			o, r, _ := s.refuseLocked(fppConnectChunkTooLarge, "too-large", dir, name, fmt.Sprintf(
				"%s is larger than this node accepts. Raise the file size limit or upload a smaller file.", name), at)
			return nil, 0, o, r, false
		}
		existingOnDisk, err := fppConnectDirBytes(s.assetDir)
		if err != nil {
			s.logger.Warn("fppconnect: failed to measure asset directory size; refusing this upload rather than risk exceeding the cap silently", "error", err)
			o, r, _ := s.refuseLocked(fppConnectChunkDirFull, "dir-full", dir, name, fmt.Sprintf(
				"could not measure the asset directory's current size against the %d byte cap: %v", maxAssetDirBytes, err), at)
			return nil, 0, o, r, false
		}
		// Other uploads' undelivered bytes count against the cap, so concurrent uploads
		// cannot exceed it together. Each remainder is clamped at zero so none can add
		// headroom. This upload's full length is added below.
		var reserved int64
		for k, other := range s.inFlight {
			if k == key {
				continue
			}
			remainder := other.uploadLength - other.bytesReceived
			if remainder < 0 {
				remainder = 0
			}
			reserved += remainder
		}
		if existingOnDisk+reserved+uploadLength > maxAssetDirBytes {
			o, r, _ := s.refuseLocked(fppConnectChunkDirFull, "dir-full", dir, name, fmt.Sprintf(
				"No room for %s: %d bytes used and %d held for other uploads, of %d allowed. Remove unused files.",
				name, existingOnDisk, reserved, maxAssetDirBytes), at)
			return nil, 0, o, r, false
		}
	}

	newTotal := bytesReceived + n
	if newTotal > maxFileBytes {
		s.logger.Warn("fppconnect: upload grew past the per-file cap", "dir", dir, "name", name, "received_bytes", newTotal, "max_file_bytes", maxFileBytes)
		s.discardFragment(dir, name)
		o, r, _ := s.refuseLocked(fppConnectChunkTooLarge, "too-large", dir, name, fmt.Sprintf(
			"%s is larger than this node accepts. Raise the file size limit or upload a smaller file.", name), at)
		return nil, 0, o, r, false
	}
	if newTotal > uploadLength {
		s.logger.Warn("fppconnect: upload grew past its declared length", "dir", dir, "name", name, "received_bytes", newTotal, "upload_length_bytes", uploadLength)
		s.discardFragment(dir, name)
		o, r, _ := s.refuseLocked(fppConnectChunkTooLarge, "too-large", dir, name, fmt.Sprintf(
			"More of %s arrived than its size said. Upload it again from xLights.", name), at)
		return nil, 0, o, r, false
	}

	if err := os.MkdirAll(filepath.Dir(stagingPath), 0o755); err != nil {
		return nil, 0, fppConnectChunkWriteFailed, fmt.Sprintf("creating staging directory for %q: %v", name, err), false
	}

	if offset == 0 {
		existing = &fppConnectInFlight{hash: sha256.New(), uploadLength: uploadLength}
		s.inFlight[key] = existing
	}
	existing.lastChunkAt = at
	existing.writing = true

	return existing, bytesReceived, 0, "", true
}

// finishChunkLocked reconciles one chunk's copy result under s.mu,
// retaken here after prepareChunkLocked released it (see WriteChunk's own
// doc comment): a write failure discards the fragment, a completed
// upload finalizes the hash and renames into the held area and resolves
// its binding, and an accepted-but-incomplete chunk just clears the
// writing flag and updates bytesReceived/lastChunkAt for the next one.
func (s *fppConnectHeldStore) finishChunkLocked(dir, name, key, stagingPath string, inf *fppConnectInFlight, bytesReceived, n, uploadLength, written int64, writeErr error, at time.Time, activeShow func() (name string, known bool, everSet bool), resolveShowID func(name string) (id string, ok bool), showNames func() []string) (outcome fppConnectChunkOutcome, reason string, rec fppConnectHeldRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.inFlight[key] != inf {
		// This entry was swept while the copy ran unlocked. Whatever holds key now is a
		// newer attempt: do not clear its flag, discard its file or rename it.
		return fppConnectChunkGap, fmt.Sprintf("The upload of %s stalled and was dropped. Upload it again from xLights.", name), fppConnectHeldRecord{}
	}

	inf.writing = false

	if writeErr != nil {
		s.discardFragment(dir, name)
		if fppConnectIsDiskFull(writeErr) {
			return s.refuseLocked(fppConnectChunkDiskFull, "disk-full", dir, name, fmt.Sprintf("the disk is full while writing %q: %v", name, writeErr), at)
		}
		return fppConnectChunkWriteFailed, fmt.Sprintf("writing a chunk for %q: %v", name, writeErr), fppConnectHeldRecord{}
	}
	if written != n {
		// io.Copy stops cleanly (nil error) the moment its source
		// reports EOF, even mid-LimitReader, so a client that closes its
		// body early against a declared Content-Length it does not
		// honor produces a short written count here with no error at
		// all, not the error this code might otherwise be tempted to
		// rely on catching. Treat it the same as any other write failure
		// rather than accepting a truncated chunk as if it were the
		// whole one.
		s.discardFragment(dir, name)
		return fppConnectChunkWriteFailed, fmt.Sprintf("short write for %q: wrote %d of %d declared bytes", name, written, n), fppConnectHeldRecord{}
	}

	newTotal := bytesReceived + n
	inf.bytesReceived = newTotal
	inf.lastChunkAt = at

	if inf.bytesReceived < uploadLength {
		return fppConnectChunkAccepted, "", fppConnectHeldRecord{}
	}

	hashSum := "sha256:" + hex.EncodeToString(inf.hash.Sum(nil))
	delete(s.inFlight, key) // clear the reservation on completion

	heldPath := s.heldFilePath(dir, name)
	if err := os.MkdirAll(s.heldFileDir(dir), 0o755); err != nil {
		_ = os.Remove(stagingPath)
		return fppConnectChunkWriteFailed, fmt.Sprintf("creating held directory for %q: %v", name, err), fppConnectHeldRecord{}
	}
	if err := os.Rename(stagingPath, heldPath); err != nil {
		_ = os.Remove(stagingPath)
		return fppConnectChunkWriteFailed, fmt.Sprintf("finalizing held file %q: %v", name, err), fppConnectHeldRecord{}
	}

	rec = s.completeLocked(dir, name, uploadLength, hashSum, at, activeShow, resolveShowID, showNames)
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after completion", "dir", dir, "name", name, "error", err)
	}
	return fppConnectChunkCompleted, "", rec
}

// completeLocked binds a completed file: pending playlist binding, then the prior
// binding, then the active show. A known show with no pushed id stays unbound
// with Show set, so RebindPendingShowIDs can bind it later. s.mu held.
func (s *fppConnectHeldStore) completeLocked(dir, name string, sizeBytes int64, hash string, at time.Time, activeShow func() (name string, known bool, everSet bool), resolveShowID func(name string) (id string, ok bool), showNames func() []string) fppConnectHeldRecord {
	key := dir + "/" + name
	prev, hadPrev := s.records[key]

	rec := fppConnectHeldRecord{Dir: dir, Name: name, SizeBytes: sizeBytes, ContentHash: hash, ReceivedAt: at}

	bindTo := func(showName string) {
		id, ok := resolveShowID(showName)
		if ok {
			rec.Bound = true
			rec.Show = showName
			rec.ShowID = id
			rec.LogicalSequence = fppConnectSequenceIDFor(dir, name, "")
			return
		}
		if fppConnectContainsShow(showNames(), showName) {
			rec.Show = showName
			rec.LogicalSequence = fppConnectSequenceIDFor(dir, name, "")
			rec.UnboundReason = fppConnectUnboundReasonShowIDNotPushed
			return
		}
		rec.UnboundReason = fmt.Sprintf("show %q does not currently resolve to exactly one show id", showName)
	}

	if binding, ok := s.pending[fppConnectBoundEventString(name)]; ok {
		if dir == fppConnectMusicDir {
			rec.PairedSequence = binding.PairedSequence
		}
		if binding.ShowID == "" {
			// The playlist post named this show before its id was pushed: hold the file
			// unbound, with the reason RebindPendingShowIDs looks for.
			rec.Show = binding.ShowName
			rec.LogicalSequence = fppConnectSequenceIDFor(dir, name, rec.PairedSequence)
			rec.UnboundReason = fppConnectUnboundReasonShowIDNotPushed
		} else {
			rec.Bound = true
			rec.Show = binding.ShowName
			rec.ShowID = binding.ShowID
			rec.LogicalSequence = fppConnectSequenceIDFor(dir, name, rec.PairedSequence)
		}
		s.deletePendingLocked(name)
	} else if hadPrev && prev.Bound {
		rec.Bound = true
		rec.Show = prev.Show
		rec.ShowID = prev.ShowID
		rec.PairedSequence = prev.PairedSequence
		rec.LogicalSequence = fppConnectSequenceIDFor(dir, name, rec.PairedSequence)
	} else {
		showName, known, everSet := activeShow()
		switch {
		case known && showName != "":
			bindTo(showName)
		case known:
			// An empty name is not a show to bind to (ADR-044 decision 8).
			rec.UnboundReason = "active show was pushed as known but with an empty name"
		case everSet:
			rec.UnboundReason = "no active show: the coordinator explicitly pushed no active show (pushed null)"
		default:
			rec.UnboundReason = "no active show: this node has never been pushed an active show"
		}
	}

	s.records[key] = rec
	if s.onHeld != nil {
		s.onHeld(rec)
	}
	return rec
}

// BindShow idempotently binds held files to a show and remembers unmatched names
// as pending. A record whose ShowID or LogicalSequence changes has its
// registration reset, so it registers again under the new identity.
func (s *fppConnectHeldStore) BindShow(showName, showID string, fileNames []string, pairs map[string]string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, fname := range fileNames {
		if fname == "" {
			continue
		}
		matched := false
		for key, rec := range s.records {
			if rec.Name != fname {
				continue
			}
			paired := fppConnectPairedSequenceFor(rec.Dir, fname, rec.PairedSequence, pairs)
			newSeq := fppConnectSequenceIDFor(rec.Dir, fname, paired)
			if rec.RegistrationState != "" && (rec.ShowID != showID || rec.LogicalSequence != newSeq) {
				rec = resetRegistrationForRebindLocked(rec)
			}
			rec.Bound = true
			rec.Show = showName
			rec.ShowID = showID
			rec.PairedSequence = paired
			rec.LogicalSequence = newSeq
			rec.UnboundReason = ""
			s.records[key] = rec
			matched = true
			if s.onHeld != nil {
				s.onHeld(rec)
			}
		}
		if matched {
			s.deletePendingLocked(fname)
		} else {
			s.addPendingLocked(fname, showName, showID, pairs[fname])
		}
	}

	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after a playlist bind", "show", showName, "error", err)
	}
}

// resetRegistrationForRebindLocked clears registration progress so the registrar
// starts over. A registered file keeps its old asset and show ids in
// RegistrationReason.
func resetRegistrationForRebindLocked(rec fppConnectHeldRecord) fppConnectHeldRecord {
	reason := ""
	if rec.RegistrationState == fppConnectRegistrationRegistered {
		reason = fmt.Sprintf("This file moved to another show. It was asset %s in show %s.", rec.RegistrationAssetID, rec.ShowID)
	}
	rec.RegistrationState = ""
	rec.RegistrationAssetID = ""
	rec.RegistrationRolledBack = false
	rec.RegistrationReason = reason
	rec.RegistrationProblemType = ""
	rec.RegistrationNextRetryAt = time.Time{}
	return rec
}

// BindPendingShowID holds named files unbound until their show's id is pushed.
// It never unbinds a record that already has a ShowID, and it keeps
// LogicalSequence so CollidingRecords still counts a waiting file.
func (s *fppConnectHeldStore) BindPendingShowID(showName string, fileNames []string, pairs map[string]string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, fname := range fileNames {
		if fname == "" {
			continue
		}
		matched := false
		for key, rec := range s.records {
			if rec.Name != fname {
				continue
			}
			matched = true
			if rec.Bound && rec.ShowID != "" {
				continue
			}
			rec.Bound = false
			rec.Show = showName
			rec.ShowID = ""
			rec.PairedSequence = fppConnectPairedSequenceFor(rec.Dir, fname, rec.PairedSequence, pairs)
			rec.LogicalSequence = fppConnectSequenceIDFor(rec.Dir, fname, rec.PairedSequence)
			rec.UnboundReason = fppConnectUnboundReasonShowIDNotPushed
			s.records[key] = rec
			if s.onHeld != nil {
				s.onHeld(rec)
			}
		}
		if matched {
			s.deletePendingLocked(fname)
		} else {
			s.addPendingLocked(fname, showName, "", pairs[fname])
		}
	}

	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after a pending-show-id playlist bind", "show", showName, "error", err)
	}
}

// RebindPendingShowIDs binds records and pending entries waiting on a show id,
// with no operator action. It runs after every applied configure push.
func (s *fppConnectHeldStore) RebindPendingShowIDs(resolveShowID func(name string) (id string, ok bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	for key, rec := range s.records {
		if rec.UnboundReason != fppConnectUnboundReasonShowIDNotPushed || rec.Show == "" {
			continue
		}
		id, ok := resolveShowID(rec.Show)
		if !ok {
			continue
		}
		rec.Bound = true
		rec.ShowID = id
		rec.LogicalSequence = fppConnectSequenceIDFor(rec.Dir, rec.Name, rec.PairedSequence)
		rec.UnboundReason = ""
		s.records[key] = rec
		changed = true
		if s.onHeld != nil {
			s.onHeld(rec)
		}
	}

	for fname, binding := range s.pending {
		if binding.ShowID != "" {
			continue
		}
		id, ok := resolveShowID(binding.ShowName)
		if !ok {
			continue
		}
		s.pending[fname] = fppConnectPendingBinding{ShowName: binding.ShowName, ShowID: id, PairedSequence: binding.PairedSequence}
		changed = true
	}

	if !changed {
		return
	}
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after rebinding pending show ids", "error", err)
	}
}

// addPendingLocked records a pending binding, evicting the oldest past the cap;
// an update keeps its place. The client-supplied name is bounded before use as a
// key, and every lookup must bound it the same way. s.mu held.
func (s *fppConnectHeldStore) addPendingLocked(fname, showName, showID, pairedSequence string) {
	fname = fppConnectBoundEventString(fname)
	binding := fppConnectPendingBinding{ShowName: showName, ShowID: showID, PairedSequence: fppConnectBoundEventString(pairedSequence)}
	if _, exists := s.pending[fname]; exists {
		s.pending[fname] = binding
		return
	}
	if len(s.pending) >= fppConnectMaxPending {
		if len(s.pendingOrder) > 0 {
			oldest := s.pendingOrder[0]
			s.pendingOrder = s.pendingOrder[1:]
			delete(s.pending, oldest)
		} else {
			// Should be unreachable given load's own fallback below, but
			// never silently grow past the cap: drop one arbitrary entry
			// rather than skip eviction.
			for k := range s.pending {
				delete(s.pending, k)
				break
			}
		}
	}
	s.pending[fname] = binding
	s.pendingOrder = append(s.pendingOrder, fname)
}

// deletePendingLocked removes fname, bounded as addPendingLocked bounds it so a
// raw name still matches the stored key. s.mu held.
func (s *fppConnectHeldStore) deletePendingLocked(fname string) {
	fname = fppConnectBoundEventString(fname)
	if _, exists := s.pending[fname]; !exists {
		return
	}
	delete(s.pending, fname)
	for i, k := range s.pendingOrder {
		if k == fname {
			s.pendingOrder = append(s.pendingOrder[:i], s.pendingOrder[i+1:]...)
			break
		}
	}
}

// fppConnectBoundEvent applies every per-event bound, including to Dir, which can
// be a raw URL segment. EntriesTruncated only increases. Both new and loaded
// events pass through it.
func fppConnectBoundEvent(ev fppConnectEvent) fppConnectEvent {
	ev.Name = fppConnectBoundEventString(ev.Name)
	ev.Dir = fppConnectBoundEventString(ev.Dir)
	ev.Reason = fppConnectBoundEventString(ev.Reason)
	capped, truncated := capEventEntries(ev.Entries)
	ev.Entries = capped
	ev.EntriesTruncated += truncated
	return ev
}

// appendEventLocked is the one path for new events: it bounds ev, appends it and
// drops the oldest past fppConnectMaxEvents. s.mu held.
func (s *fppConnectHeldStore) appendEventLocked(ev fppConnectEvent) {
	s.events = append(s.events, fppConnectBoundEvent(ev))
	if len(s.events) > fppConnectMaxEvents {
		s.events = s.events[len(s.events)-fppConnectMaxEvents:]
	}
}

// RecordUnknownPlaylist records that a POST /api/playlist/{name} named a
// show this node does not know (ADR-044 decision 8's unknown case):
// nothing binds, and this is the evidence an operator reads in place of
// the log line xLights will never surface (it never inspects this
// request's status).
func (s *fppConnectHeldStore) RecordUnknownPlaylist(name string, entries []string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendEventLocked(fppConnectEvent{Kind: "unknown", Name: name, Entries: entries, At: at})
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after an unknown playlist post", "name", name, "error", err)
	}
}

// RecordAmbiguousPlaylist records that a POST /api/playlist/{name} named
// a show this node's ShowNames() lists more than once: two shows sharing
// one display name, unresolvable from this listener's view (ADR-044
// decision 8's ambiguous case). matchCount is how many times name occurred
// in ShowNames(); this interface carries no show id, so that count is the
// most specific evidence available for "naming both."
func (s *fppConnectHeldStore) RecordAmbiguousPlaylist(name string, matchCount int, entries []string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendEventLocked(fppConnectEvent{Kind: "ambiguous", Name: name, Entries: entries, MatchCount: matchCount, At: at})
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after an ambiguous playlist post", "name", name, "error", err)
	}
}

// RecordShowIDNotPushed records a post naming a show whose id has not been pushed
// yet. It is kept distinct from "ambiguous", which means two shows share the
// name.
func (s *fppConnectHeldStore) RecordShowIDNotPushed(name string, entries []string, at time.Time) {
	capped, truncated := capEventEntries(entries)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendEventLocked(fppConnectEvent{Kind: "show-id-not-pushed", Name: name, Entries: capped, EntriesTruncated: truncated, At: at})
	if err := s.persistLocked(); err != nil {
		s.logger.Warn("fppconnect: failed to persist held upload index after a show-id-not-pushed playlist post", "name", name, "error", err)
	}
}

// persistLocked writes the whole index as one file, temp-then-rename, s.mu
// already held. Matches internal/agent/heldcatalog.FileStore.Save's exact
// discipline.
func (s *fppConnectHeldStore) persistLocked() error {
	idx := fppConnectIndex{Records: s.records, Pending: s.pending, PendingOrder: s.pendingOrder, Events: s.events}
	data, err := json.Marshal(idx)
	if err != nil {
		return fmt.Errorf("fppconnect: encode held upload index: %w", err)
	}
	dir := filepath.Join(s.assetDir, fppConnectUploadStateSubdir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("fppconnect: create held upload state directory: %w", err)
	}
	target := s.indexPath()
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("fppconnect: write held upload index: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return fmt.Errorf("fppconnect: commit held upload index: %w", err)
	}
	return nil
}

// fppConnectIndexOnDisk leaves Pending raw so an index with the older
// name-only shape still loads. A strict decode would fail the whole document and
// lose Records too.
type fppConnectIndexOnDisk struct {
	Records      map[string]fppConnectHeldRecord `json:"records"`
	Pending      json.RawMessage                 `json:"pending"`
	PendingOrder []string                        `json:"pendingOrder"`
	Events       []fppConnectEvent               `json:"events"`
}

// decodePendingTolerant decodes raw as the current
// map[string]fppConnectPendingBinding shape, falling back to the pre-FC3
// map[string]string shape (a bare show display name, no id) on failure
// and converting its entries to the current shape with an empty ShowID:
// exactly fppConnectUnboundReasonShowIDNotPushed's own "not resolved yet"
// state, which RebindPendingShowIDs (or simply a fresh playlist POST for
// the same show) heals automatically rather than requiring a distinct
// migration step. Returns (nil, nil) for an absent or null Pending key,
// matching encoding/json's own treatment of an omitted map.
func decodePendingTolerant(raw json.RawMessage) (map[string]fppConnectPendingBinding, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var current map[string]fppConnectPendingBinding
	if err := json.Unmarshal(raw, &current); err == nil {
		return current, nil
	}
	var legacy map[string]string
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, err
	}
	out := make(map[string]fppConnectPendingBinding, len(legacy))
	for fname, showName := range legacy {
		out[fname] = fppConnectPendingBinding{ShowName: showName}
	}
	return out, nil
}

// load reads a previously persisted index, if any, matching
// internal/agent/heldcatalog.FileStore.Load's identical "missing is fine,
// corrupt is an error" contract. Called only from the constructor, before
// s is shared, so it does not take s.mu itself.
func (s *fppConnectHeldStore) load() error {
	data, err := os.ReadFile(s.indexPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("fppconnect: read held upload index: %w", err)
	}
	var idx fppConnectIndexOnDisk
	if err := json.Unmarshal(data, &idx); err != nil {
		return fmt.Errorf("fppconnect: decode held upload index: %w", err)
	}
	pending, err := decodePendingTolerant(idx.Pending)
	if err != nil {
		return fmt.Errorf("fppconnect: decode held upload index pending bindings: %w", err)
	}
	if idx.Records != nil {
		s.records = idx.Records
		for key, rec := range s.records {
			if !rec.Bound || rec.ShowID != "" {
				continue
			}
			// An older index can hold a bound record with no ShowID, which can never register
			// and is never rebound. Mark it as awaiting the id so RebindPendingShowIDs picks
			// it up, and recompute LogicalSequence.
			rec.Bound = false
			rec.LogicalSequence = fppConnectSequenceIDFor(rec.Dir, rec.Name, rec.PairedSequence)
			rec.UnboundReason = fppConnectUnboundReasonShowIDNotPushed
			s.records[key] = rec
		}
	}
	if pending != nil {
		s.pending = pending
	}
	if idx.PendingOrder != nil {
		s.pendingOrder = idx.PendingOrder
	} else if len(s.pending) > 0 {
		// An index can hold Pending with no PendingOrder. Rebuild one, in arbitrary
		// order, so eviction has an oldest entry.
		for k := range s.pending {
			s.pendingOrder = append(s.pendingOrder, k)
		}
	}
	// A loaded index may hold unbounded keys. Re-key them with the same bound
	// addPendingLocked uses, keeping pendingOrder's order; a later duplicate wins.
	if len(s.pending) > 0 {
		boundedPending := make(map[string]fppConnectPendingBinding, len(s.pending))
		boundedOrder := make([]string, 0, len(s.pendingOrder))
		seen := make(map[string]bool, len(s.pendingOrder))
		for _, k := range s.pendingOrder {
			binding, ok := s.pending[k]
			if !ok {
				continue
			}
			bk := fppConnectBoundEventString(k)
			if !seen[bk] {
				seen[bk] = true
				boundedOrder = append(boundedOrder, bk)
			}
			boundedPending[bk] = binding
		}
		s.pending = boundedPending
		s.pendingOrder = boundedOrder
	}
	// A loaded index can exceed either cap (older file, lowered cap, outside edit),
	// so trim on load.
	if len(s.pendingOrder) > fppConnectMaxPending {
		evicted := s.pendingOrder[:len(s.pendingOrder)-fppConnectMaxPending]
		s.pendingOrder = s.pendingOrder[len(s.pendingOrder)-fppConnectMaxPending:]
		for _, k := range evicted {
			delete(s.pending, k)
		}
	}

	s.events = idx.Events
	if len(s.events) > fppConnectMaxEvents {
		s.events = s.events[len(s.events)-fppConnectMaxEvents:]
	}
	// Loaded events need the per-event bounds too, for the same reason.
	for i, ev := range s.events {
		s.events[i] = fppConnectBoundEvent(ev)
	}
	return nil
}

// fppConnectDirBytes sums the size of every regular file under root,
// recursively: ADR-044 decision 4's third bound reads "the bytes already
// under AssetDir (assets, held files, staging)," which is the whole tree,
// not just this seam's own subdirectory.
func fppConnectDirBytes(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return total, nil
		}
		return 0, err
	}
	return total, nil
}

// sweepFPPConnectUploadStaging removes every entry under
// <AssetDir>/fppConnectUploadStateSubdir/staging at startup, mirroring
// assets.go's sweepAssetStaging: a partial upload left behind by a
// previous, interrupted process run is never a partially-usable asset and
// must never be resumed against a chunk sequence a fresh process has no
// memory of (this store never resumes across a restart at all: see this
// file's package doc comment). held/ and index.json, siblings of
// staging/, are untouched: this never removes an already-completed held
// file or its record. Missing dir or missing staging/ is not an error.
func sweepFPPConnectUploadStaging(assetDir string) error {
	stagingRoot := filepath.Join(assetDir, fppConnectUploadStateSubdir, "staging")
	entries, err := os.ReadDir(stagingRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(stagingRoot, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}
