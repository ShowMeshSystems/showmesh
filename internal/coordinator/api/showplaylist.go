package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// HTTP surface for the "show.playlist" config kind (TRACK-H-H1-SPEC.md
// section 3, internal/coordinator/config/showplaylist.go). Follows
// showcue.go exactly. config.DecodeShowPlaylistPayload's resolveCue
// callback is h.cueLookup (showcue.go) — the store lookup lives here,
// never in the config package, which must never import api or store
// (importgraph_test.go enforces it).

// listShowPlaylistSummaries lists every "show.playlist" config object
// with an active revision, optionally narrowed to those whose "show"
// field equals showFilter (empty means no filter).
func (h *handlers) listShowPlaylistSummaries(ctx context.Context, showFilter string) ([]v1.ConfigObjectSummary, error) {
	objs, err := h.deps.Config.ListConfigObjects(ctx, config.ShowPlaylistConfigKind)
	if err != nil {
		return nil, fmt.Errorf("list show.playlist config objects: %w", err)
	}
	out := make([]v1.ConfigObjectSummary, 0, len(objs))
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := h.deps.Config.GetConfigRevision(ctx, config.ShowPlaylistConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return nil, fmt.Errorf("get active show.playlist config revision for %q: %w", obj.ID, err)
		}
		var head struct {
			Show string `json:"show"`
			Name string `json:"name"`
		}
		if err := jsonUnmarshalStrict(rev.PayloadJSON, &head); err != nil {
			return nil, fmt.Errorf("decode show.playlist config payload head for %q: %w", obj.ID, err)
		}
		if showFilter != "" && head.Show != showFilter {
			continue
		}
		out = append(out, v1.ConfigObjectSummary{
			ID: obj.ID, Label: head.Name, Show: head.Show,
			CurrentRevision: obj.CurrentRevision, UpdatedAt: formatTime(obj.UpdatedAt),
		})
	}
	return out, nil
}

func (h *handlers) handleListShowPlaylists(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	if r.URL.Query().Has("node") {
		writeProblem(w, h.logger, now, unsupportedNodeFilterProblem(config.ShowPlaylistConfigKind))
		return
	}
	objs, err := h.listShowPlaylistSummaries(r.Context(), r.URL.Query().Get("show"))
	if err != nil {
		h.writeInternalError(w, now, "list show.playlist config objects", err)
		return
	}
	jsonWrite(w, v1.ConfigObjectsListResponse{ServerTime: formatTime(now), Kind: config.ShowPlaylistConfigKind, Objects: objs})
}

func (h *handlers) handleGetShowPlaylist(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	id := r.PathValue("id")
	rev, obj, problem, err := h.getActiveShowConfigRevision(r.Context(), config.ShowPlaylistConfigKind, id)
	if err != nil {
		h.writeInternalError(w, now, "get active show.playlist config revision", err)
		return
	}
	if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}
	var payload config.ShowPlaylistPayload
	if err := jsonUnmarshalStrict(rev.PayloadJSON, &payload); err != nil {
		h.writeInternalError(w, now, "decode show.playlist config payload", err)
		return
	}
	jsonWrite(w, mapShowPlaylistConfigResponse(now, rev, obj, payload))
}

func (h *handlers) handlePutShowPlaylist(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	ac := authFromContext(r.Context())
	id := r.PathValue("id")
	if verr := config.ValidateShowObjectID("playlist id", id); verr != nil {
		writeProblem(w, h.logger, now, mapValidationError(verr))
		return
	}
	precondition, precondProblem := parseRevisionPrecondition(r)
	if precondProblem != nil {
		writeProblem(w, h.logger, now, *precondProblem)
		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxShowConfigRequestBodyBytes+1))
	if err != nil {
		h.writeInternalError(w, now, "read show.playlist request body", err)
		return
	}
	if len(raw) > maxShowConfigRequestBodyBytes {
		writeProblem(w, h.logger, now, invalidParameterProblem("request body exceeds the maximum accepted size"))
		return
	}

	resolveCue, cueLookupErr := h.cueLookup(r.Context())
	payload, verr := config.DecodeShowPlaylistPayload(string(raw), h.showExists(r.Context()), resolveCue)
	if verr != nil {
		// A store failure inside resolveCue collapses to "cue not found"
		// (cueLookup's own doc comment): that is a 400 telling the operator
		// their reference is wrong when the real cause is a store failure.
		// Distinguish it here, after decoding, rather than changing
		// resolveCue's (string, bool) signature.
		if *cueLookupErr != nil {
			h.writeInternalError(w, now, "resolve cue reference for show.playlist validation", *cueLookupErr)
			return
		}
		writeProblem(w, h.logger, now, mapValidationError(verr))
		return
	}

	if problem, err := h.refuseShowChange(r.Context(), config.ShowPlaylistConfigKind, id, payload.Show); err != nil {
		h.writeInternalError(w, now, "check stored show.playlist show before write", err)
		return
	} else if problem != nil {
		writeProblem(w, h.logger, now, *problem)
		return
	}

	// Early only so these refusals keep their order; the same checks inside
	// the write transaction below are the authority.
	if err := checkPlaylistClaims(r.Context(), h.deps.Config, id, payload); err != nil {
		if problem := showScopedSaveProblem(err); problem != nil {
			writeProblem(w, h.logger, now, *problem)
			return
		}
		h.writeInternalError(w, now, "check playlist claims for show.playlist write", err)
		return
	}

	payloadJSON, err := config.EncodeShowPlaylistPayload(payload)
	if err != nil {
		h.writeInternalError(w, now, "encode show.playlist config payload", err)
		return
	}

	check := func(ctx context.Context, tx *store.Tx) error {
		if err := checkShowUnchanged(ctx, tx, config.ShowPlaylistConfigKind, id, payload.Show); err != nil {
			return err
		}
		return checkPlaylistClaims(ctx, tx, id, payload)
	}
	activated, nextRevisionNo, writeErr := h.writeShowConfigRevisionChecked(r, now, ac, config.ShowPlaylistConfigKind, id, payloadJSON, precondition,
		map[string]any{"show": payload.Show, "name": payload.Name, "runner": payload.Runner, "entryCount": len(payload.Entries)}, check)
	if writeErr != nil {
		if problem := showScopedSaveProblem(writeErr); problem != nil {
			writeProblem(w, h.logger, now, *problem)
			return
		}
		h.writeInternalError(w, now, "write show.playlist config revision", writeErr)
		return
	}

	// TRACK-H-cues-and-playlists.md section H5 build item 8's trigger-hole
	// fix: a cue-catalog deploy is a SOUND authorization gate, but it is
	// not the only thing that must re-apply this Playlist. Changing
	// showmeshAudio.repeat or reordering entries over the same Cue set
	// changes THIS playlist's own revision without changing any Cue's own
	// outputs, so [cuecatalog.ComputeRevision] (derived from Cue entries,
	// never playlist structure) does not change and no catalog deploy is
	// ever triggered by this write. Re-apply here too, best-effort, for
	// every node this Show's showmesh-audio Playlist could run on — the
	// identical background-only best-effort posture
	// applyShowmeshAudioPlaylistIfAny's own doc comment already states for
	// its catalog-deploy trigger.
	if payload.Runner == config.ShowPlaylistRunnerShowmeshAudio {
		h.reapplyShowmeshAudioPlaylistIfActive(r.Context(), h.now(), payload.Show, id, nextRevisionNo)
	}

	jsonWrite(w, mapShowPlaylistConfigResponse(now, activated, store.ConfigObjectRecord{
		Kind: config.ShowPlaylistConfigKind, ID: id, CurrentRevision: nextRevisionNo, UpdatedAt: now,
	}, payload))
}

// reapplyShowmeshAudioPlaylistIfActive is [handlers.handlePutShowPlaylist]'s
// own trigger for a showmesh-audio playlist edit that does not change the
// active Show's Cue catalog revision (see that call site's own doc
// comment). Best-effort and silent-on-error like every other autonomous
// follow-on dispatch in this package (applyShowmeshAudioPlaylistIfAny's own
// doc comment): the write itself already succeeded regardless of whether
// this re-apply does.
//
// playlistID and playlistRevision identify THIS write as its own attempt
// (see showmeshAudioAttempt's own doc comment): revision is this Playlist
// config object's own new revision number, fixed for the write that just
// committed and distinct from whatever revision number an earlier or
// later write to the SAME playlist object lands on, so two genuinely
// separate writes of byte-identical playlist content still each dispatch
// rather than one being refused as a stale replay of the other.
func (h *handlers) reapplyShowmeshAudioPlaylistIfActive(ctx context.Context, now time.Time, showID, playlistID string, playlistRevision int64) {
	if h.deps.AssetManifests == nil || h.deps.Nodes == nil {
		return
	}
	active, err := assetsync.ResolveActiveShow(ctx, h.deps.AssetManifests)
	if err != nil {
		h.logWarn("showmesh-audio: resolve active show for playlist re-apply failed", "show", showID, "error", err)
		return
	}
	if !active.Configured || active.ShowID != showID {
		// Not the active Show: nothing authorized to re-apply to (H0.7).
		return
	}
	if !h.nightWantsShowmeshAudioBed(ctx, now) {
		// An edit reaches nodes only while the night is playing the bed.
		return
	}
	views, err := h.deps.Nodes.Snapshot(ctx, now)
	if err != nil {
		h.logWarn("showmesh-audio: list nodes for playlist re-apply failed", "show", showID, "error", err)
		return
	}
	attempt := showmeshAudioAttempt{ID: fmt.Sprintf("show.playlist-write-%s-%d", playlistID, playlistRevision), At: now}
	for _, v := range views {
		h.applyShowmeshAudioPlaylistIfAny(ctx, now, v.NodeID, active, attempt)
	}
}

func (h *handlers) handleGetShowPlaylistRevisions(w http.ResponseWriter, r *http.Request) {
	h.handleGetShowConfigRevisions(w, r, config.ShowPlaylistConfigKind)
}

// handleDeleteShowPlaylist serves DELETE /api/v1/config/show.playlist/{id}:
// a tombstone. Nothing in this codebase's reference graph names a
// show.playlist id from another configuration object, so there is no
// dangling reference to consider on this side.
func (h *handlers) handleDeleteShowPlaylist(w http.ResponseWriter, r *http.Request) {
	h.handleDeleteShowConfigObject(w, r, config.ShowPlaylistConfigKind, nil)
}

// sequenceFilenameClaimShape is the minimal shape checkSequenceFilenameClaims
// needs to read another, already-stored-and-validated show.playlist
// revision's own filename claims, without re-running
// config.DecodeShowPlaylistPayload's full validation (which needs
// showExists/resolveCue callbacks this check has no reason to build a
// second time for a row that was already valid when written) — the same
// "read only the head" posture listShowPlaylistSummaries above already
// takes for the identical reason.
type sequenceFilenameClaimShape struct {
	Show    string `json:"show"`
	Runner  string `json:"runner"`
	Entries []struct {
		Cue string `json:"cue"`
		FPP *struct {
			ExpectedSequenceFilename string `json:"expectedSequenceFilename"`
		} `json:"fpp"`
	} `json:"entries"`
}

// playlistClaimError carries a refused playlist claim out of the write
// transaction with the problem the handler answers.
type playlistClaimError struct{ problem v1.Problem }

func (e *playlistClaimError) Error() string { return e.problem.Detail }

// checkPlaylistClaims returns a [*playlistClaimError] when playlist id would
// claim what another playlist in its show already holds.
func checkPlaylistClaims(ctx context.Context, reader configRevisionReader, id string, payload config.ShowPlaylistPayload) error {
	if err := checkSequenceFilenameClaims(ctx, reader, id, payload); err != nil {
		return err
	}
	return checkOnlyShowmeshAudioPlaylist(ctx, reader, id, payload)
}

// checkOnlyShowmeshAudioPlaylist refuses a second showmesh-audio playlist in
// one show: a node runs one background audio session, so which playlist
// plays must never be picked for the operator.
func checkOnlyShowmeshAudioPlaylist(ctx context.Context, reader configRevisionReader, id string, payload config.ShowPlaylistPayload) error {
	if payload.Runner != config.ShowPlaylistRunnerShowmeshAudio {
		return nil
	}
	existing, _, err := assetsync.ListShowmeshAudioPlaylists(ctx, reader, payload.Show)
	if err != nil {
		return err
	}
	for _, obj := range existing {
		if obj.ID != id {
			return &playlistClaimError{problem: showmeshAudioPlaylistConflictProblem(obj.ID, id)}
		}
	}
	return nil
}

// checkSequenceFilenameClaims refuses payload's write when it would make
// two different Cues in payload.Show claim the identical FPP sequence
// filename (ADR-051 decision 2: "Two Cues in one show may not claim the
// same filename"), as [cuecatalog.Entry.Triggers]' playlist-derived half.
// excludeID is the object id being written: the claims already held by
// its OWN previously-stored revision are superseded by payload, not
// compared against it, matching [checkOnlyShowmeshAudioPlaylist].
//
// Only fpp-runner playlists carry an entries[].fpp.expectedSequenceFilename
// at all (decodeShowPlaylistEntryFPP's own required-iff-fpp-runner rule),
// so a showmesh-audio playlist can neither claim a filename nor collide
// with one; this check still runs for every payload (rather than being
// skipped for a non-fpp runner) so a filename claim held by an EXISTING
// fpp-runner playlist is still checked against.
func checkSequenceFilenameClaims(ctx context.Context, reader configRevisionReader, excludeID string, payload config.ShowPlaylistPayload) error {
	objs, err := reader.ListConfigObjects(ctx, config.ShowPlaylistConfigKind)
	if err != nil {
		return fmt.Errorf("list show.playlist config objects: %w", err)
	}

	claims := make(map[string]string, len(payload.Entries))
	for _, obj := range objs {
		if obj.ID == excludeID || obj.CurrentRevision == 0 {
			continue
		}
		rev, err := reader.GetConfigRevision(ctx, config.ShowPlaylistConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return fmt.Errorf("get show.playlist config revision for %q: %w", obj.ID, err)
		}
		var shape sequenceFilenameClaimShape
		if err := jsonUnmarshalStrict(rev.PayloadJSON, &shape); err != nil {
			return fmt.Errorf("decode show.playlist config payload for %q: %w", obj.ID, err)
		}
		if shape.Show != payload.Show || shape.Runner != config.ShowPlaylistRunnerFPP {
			continue
		}
		for _, e := range shape.Entries {
			if e.FPP == nil || e.FPP.ExpectedSequenceFilename == "" {
				continue
			}
			claims[e.FPP.ExpectedSequenceFilename] = e.Cue
		}
	}

	for _, e := range payload.Entries {
		if e.FPP == nil || e.FPP.ExpectedSequenceFilename == "" {
			continue
		}
		filename := e.FPP.ExpectedSequenceFilename
		if holder, held := claims[filename]; held && holder != e.Cue {
			cueA, cueB := holder, e.Cue
			if cueB < cueA {
				cueA, cueB = cueB, cueA
			}
			return &playlistClaimError{problem: sequenceFilenameClaimConflictProblem(cueA, cueB, filename)}
		}
		claims[filename] = e.Cue
	}
	return nil
}

func mapConfigShowPlaylistEntries(entries []config.ShowPlaylistEntry) []v1.ConfigShowPlaylistEntry {
	out := make([]v1.ConfigShowPlaylistEntry, 0, len(entries))
	for _, e := range entries {
		entry := v1.ConfigShowPlaylistEntry{ID: e.ID, Cue: e.Cue}
		if e.FPP != nil {
			entry.FPP = &v1.ConfigShowPlaylistEntryFPP{
				Section: e.FPP.Section, Position: e.FPP.Position,
				ExpectedSequenceFilename: e.FPP.ExpectedSequenceFilename,
				ExpectedMediaFilename:    e.FPP.ExpectedMediaFilename,
			}
		}
		out = append(out, entry)
	}
	return out
}

func mapConfigShowPlaylist(p config.ShowPlaylistPayload) v1.ConfigShowPlaylist {
	out := v1.ConfigShowPlaylist{
		Show: p.Show, Name: p.Name, Runner: p.Runner,
		MismatchPolicy: p.MismatchPolicy, SafeCueRef: p.SafeCueRef,
		Entries: mapConfigShowPlaylistEntries(p.Entries),
	}
	if p.FPP != nil {
		out.FPP = &v1.ConfigShowPlaylistFPPBinding{
			InstanceUUID: p.FPP.InstanceUUID, PlaylistName: p.FPP.PlaylistName, PlaylistHash: p.FPP.PlaylistHash,
		}
	}
	if p.ShowmeshAudio != nil {
		out.ShowmeshAudio = &v1.ConfigShowPlaylistShowmeshAudio{Repeat: p.ShowmeshAudio.Repeat}
	}
	return out
}

func mapShowPlaylistConfigResponse(now time.Time, rev store.ConfigRevisionRecord, obj store.ConfigObjectRecord, p config.ShowPlaylistPayload) v1.ShowPlaylistConfigResponse {
	return v1.ShowPlaylistConfigResponse{
		ServerTime: formatTime(now), Kind: config.ShowPlaylistConfigKind, ID: obj.ID, Revision: rev.Revision,
		Payload:                mapConfigShowPlaylist(p),
		UpdatedAt:              formatTime(obj.UpdatedAt),
		CreatedByPrincipalID:   nonEmptyStrPtr(rev.CreatedByPrincipalID),
		CreatedByPrincipalName: nonEmptyStrPtr(rev.CreatedByPrincipalName),
		Source:                 rev.Source,
	}
}
