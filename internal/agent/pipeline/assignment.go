package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// assignmentStateDir is the subdirectory (relative to the node's asset
// directory — config.Config.AssetDir) that holds the persisted set of
// applied surface assignments, mirroring the ".staging" convention
// internal/agent/assets.go already uses for its own reserved subdirectory.
const assignmentStateDir = ".render-state"

// assignmentFileName is the single file every applied assignment is stored
// in, as a JSON array. One file rather than one file per surface: with
// ADR-026's N surfaces per node, a caller re-reading state at boot needs
// "everything that was applied," and one atomically-replaced file is
// simpler to keep consistent than N files that could disagree about which
// ones exist.
const assignmentFileName = "assignments.json"

// Assignment is one surface's last-applied render.surface.apply params,
// persisted verbatim (see RawParams) so a node that restarts with no
// coordinator reachable can resume rendering without needing the
// coordinator to resend anything (build contract ruling 4).
type Assignment struct {
	SurfaceID string          `json:"surfaceId"`
	RawParams json.RawMessage `json:"rawParams"`
	AppliedAt time.Time       `json:"appliedAt"`

	// Auth is the authorization tuple (TRACK-H-H3-SPEC.md section 5's
	// Show/Generation/CatalogRevision, restricted to the three fields a
	// boot-time resume decision needs) this assignment was applied under,
	// or nil when the params that produced it carried none. nil is NOT
	// the same as an authorized-under-nothing tuple: TRACK-H-H3-SPEC.md
	// section 7 requires an assignment persisted before this field
	// existed to be treated as unauthorized at boot (cleared, never
	// grandfathered in), and a caller distinguishing "no tuple" from "a
	// tuple that happens to be the zero value" needs the pointer, not an
	// empty struct, to tell the two apart.
	Auth *AssignmentAuth `json:"auth,omitempty"`

	// CueID is the Cue whose activation applied this assignment
	// (cueactivation.Activation.CueID), or "" when this assignment was
	// applied directly by render.surface.apply with no cue activation
	// involved. Informational only, never compared by the boot-time
	// resume decision: AssignmentAuth's own doc comment is deliberate
	// that a render assignment is scoped to a surface, not a Cue, and
	// this field does not change that: it exists solely so a periodic
	// render report can state which Cue is the node's own evidence for
	// the file it opened.
	CueID string `json:"cueId,omitempty"`

	// IdleAuth authorizes resuming this surface at boot without its sequence,
	// when a deployed catalog no longer lists what it plays. Auth still names
	// what authorized the sequence itself.
	IdleAuth *AssignmentAuth `json:"idleAuth,omitempty"`
}

// AssignmentAuth is the subset of TRACK-H-H3-SPEC.md section 5's
// authorization tuple a boot-time resume decision compares against the
// node's currently held Cue catalog (section 7: "a resumed assignment
// whose authorization tuple does not match the node's current authorized
// Show, generation, and catalog revision is discarded rather than
// applied"). It deliberately carries no Cue identity: a render assignment
// is scoped to a surface, not a Cue, so only the three fields that gate
// whether the Show/generation/catalog it was authorized under is still
// current belong here.
type AssignmentAuth struct {
	Show            string `json:"show"`
	Generation      int64  `json:"generation"`
	CatalogRevision string `json:"catalogRevision"`
}

// AssignmentStore persists and reloads the set of currently-applied surface
// assignments under dir (the node's asset directory).
type AssignmentStore struct {
	dir string
	mu  sync.Mutex
}

// NewAssignmentStore builds a store rooted at assetDir.
func NewAssignmentStore(assetDir string) *AssignmentStore {
	return &AssignmentStore{dir: assetDir}
}

func (a *AssignmentStore) path() string {
	return filepath.Join(a.dir, assignmentStateDir, assignmentFileName)
}

// Load reads every persisted assignment, or returns an empty (non-nil)
// slice if the file does not exist yet (a fresh node, or one that has never
// received a render.surface.apply). Any other read or decode error is
// returned — a corrupt state file is reported, never silently treated as
// "no assignments," so an operator can tell "genuinely nothing assigned"
// apart from "the state file is broken."
func (a *AssignmentStore) Load() ([]Assignment, error) {
	raw, err := os.ReadFile(a.path())
	if err != nil {
		if os.IsNotExist(err) {
			return []Assignment{}, nil
		}
		return nil, fmt.Errorf("pipeline: reading assignment state: %w", err)
	}
	var out []Assignment
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("pipeline: decoding assignment state: %w", err)
	}
	return out, nil
}

// Save replaces the entire persisted assignment set with assignments,
// atomically (temp file + rename, matching internal/agent/assets.go's
// stage-then-rename discipline) so a crash mid-write never leaves a
// truncated or partially-written state file behind.
func (a *AssignmentStore) Save(assignments []Assignment) error {
	stateDir := filepath.Join(a.dir, assignmentStateDir)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return fmt.Errorf("pipeline: creating assignment state directory: %w", err)
	}

	// Stable ordering makes the on-disk file (and every test asserting
	// against it) deterministic regardless of map iteration order upstream.
	sorted := make([]Assignment, len(assignments))
	copy(sorted, assignments)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].SurfaceID < sorted[j].SurfaceID })

	raw, err := json.MarshalIndent(sorted, "", "  ")
	if err != nil {
		return fmt.Errorf("pipeline: encoding assignment state: %w", err)
	}

	tmp, err := os.CreateTemp(stateDir, assignmentFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("pipeline: creating temp assignment state file: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("pipeline: writing temp assignment state file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("pipeline: closing temp assignment state file: %w", err)
	}
	if err := os.Rename(tmpPath, a.path()); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("pipeline: renaming assignment state file into place: %w", err)
	}
	return nil
}

// Upsert loads the current set, replaces (or adds) surfaceID's entry, and
// saves the result — the single read-modify-write render.surface.apply
// needs.
func (a *AssignmentStore) Upsert(entry Assignment) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	existing, err := a.Load()
	if err != nil {
		return err
	}
	out := make([]Assignment, 0, len(existing)+1)
	replaced := false
	for _, e := range existing {
		if e.SurfaceID == entry.SurfaceID {
			out = append(out, entry)
			replaced = true
			continue
		}
		out = append(out, e)
	}
	if !replaced {
		out = append(out, entry)
	}
	return a.Save(out)
}

// Remove deletes surfaceID's entry, if present, and saves the result — used
// by render.surface.clear so a cleared surface does not resume rendering on
// the next boot.
func (a *AssignmentStore) Remove(surfaceID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	existing, err := a.Load()
	if err != nil {
		return err
	}
	out := make([]Assignment, 0, len(existing))
	for _, e := range existing {
		if e.SurfaceID != surfaceID {
			out = append(out, e)
		}
	}
	return a.Save(out)
}

// Update replaces each persisted assignment with fn's result and saves once,
// only when fn reports a change.
func (a *AssignmentStore) Update(fn func(Assignment) (updated Assignment, changed bool)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	existing, err := a.Load()
	if err != nil {
		return err
	}
	dirty := false
	for i, e := range existing {
		if updated, changed := fn(e); changed {
			existing[i] = updated
			dirty = true
		}
	}
	if !dirty {
		return nil
	}
	return a.Save(existing)
}
