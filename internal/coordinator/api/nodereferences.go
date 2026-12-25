package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/enrollment"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// nodeDeclarationObjectKind names the declaration in a delete plan. It is
// not a stored configuration kind.
const nodeDeclarationObjectKind = "node"

// nodeEnrollmentObjectKind names an enrollment code in a delete plan. It is
// always kept.
const nodeEnrollmentObjectKind = "node-enrollment"

// nodeDeleteSource is what a plan reads, from the store for a preview and
// from the delete's own transaction for a delete.
type nodeDeleteSource struct {
	config interface {
		configRevisionReader
		assetsync.AudioNodeReader
	}
	assets       assetsync.AssetLister
	declarations func(ctx context.Context) ([]store.NodeDeclarationRecord, error)
	// enrollments are the node's own enrollment codes that still work.
	enrollments []enrollment.Code
}

// nodeDeleteEntry is one object of a plan and the write that carries it out.
type nodeDeleteEntry struct {
	object   v1.NodeDeleteObject
	revision int64
	// payload is the new payload of a changed object.
	payload string
}

// nodeDeletePlan is everything one delete does. The preview shows it and the
// delete writes it, so the two cannot differ.
type nodeDeletePlan struct {
	node    string
	entries []nodeDeleteEntry
	shows   []v1.NodeDeleteShow
}

// changesConfig reports whether the plan touches more than the declaration.
func (p nodeDeletePlan) changesConfig() bool {
	return slices.ContainsFunc(p.entries, func(e nodeDeleteEntry) bool {
		return e.object.Kind != nodeDeclarationObjectKind && e.object.Outcome != v1.NodeDeleteOutcomeKept
	})
}

func (p nodeDeletePlan) changesShow() bool {
	return slices.ContainsFunc(p.entries, func(e nodeDeleteEntry) bool {
		return e.object.Kind == config.ShowConfigKind
	})
}

func (p nodeDeletePlan) fingerprint() string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, e := range p.entries {
		_ = enc.Encode([]any{e.object, e.revision, e.payload})
	}
	_ = enc.Encode(p.shows)
	return hex.EncodeToString(h.Sum(nil))
}

// errNodeDeleteUnsaveable stops a delete that would leave an object its own
// validation refuses.
type errNodeDeleteUnsaveable struct {
	name string
	verr *config.ValidationError
}

func (e *errNodeDeleteUnsaveable) Error() string {
	return "node delete leaves " + e.name + " invalid: " + e.verr.Detail
}

// nodeDeleteView is the configuration as it reads once the plan so far has
// been carried out. It never writes.
type nodeDeleteView struct {
	noConfigStore
	base     configRevisionReader
	deleted  map[string]bool
	payloads map[string]string
}

func viewKey(kind, id string) string { return kind + "/" + id }

func (v *nodeDeleteView) GetConfigObject(ctx context.Context, kind, id string) (store.ConfigObjectRecord, error) {
	if v.deleted[viewKey(kind, id)] {
		return store.ConfigObjectRecord{}, store.ErrConfigObjectNotFound
	}
	return v.base.GetConfigObject(ctx, kind, id)
}

func (v *nodeDeleteView) GetConfigRevision(ctx context.Context, kind, id string, revision int64) (store.ConfigRevisionRecord, error) {
	rec, err := v.base.GetConfigRevision(ctx, kind, id, revision)
	if payload, ok := v.payloads[viewKey(kind, id)]; ok && err == nil {
		rec.PayloadJSON = payload
	}
	return rec, err
}

func (v *nodeDeleteView) ListConfigObjects(ctx context.Context, kind string) ([]store.ConfigObjectRecord, error) {
	objs, err := v.base.ListConfigObjects(ctx, kind)
	return slices.DeleteFunc(objs, func(o store.ConfigObjectRecord) bool { return v.deleted[viewKey(kind, o.ID)] }), err
}

// nodeDeleteAssets lends a plan's asset reads to the night session checks.
type nodeDeleteAssets struct {
	noAssetStore
	lister assetsync.AssetLister
}

func (a nodeDeleteAssets) ListAssets(ctx context.Context, filter store.AssetFilter) ([]store.AssetRecord, error) {
	return a.lister.ListAssets(ctx, filter)
}

type nodeDeletePlanner struct {
	ctx  context.Context
	src  nodeDeleteSource
	node string
	// full is true when the whole node goes, not only its audio settings.
	full bool

	view          *nodeDeleteView
	before, after *handlers
	declarations  []store.NodeDeclarationRecord
	// defaultsBefore and defaults are where audio that names no node plays
	// before and after the delete.
	defaultsBefore, defaults []string
	// timecodeNodes are the nodes whose audio settings have an LTC output.
	timecodeNodes map[string]bool
	// silent holds the sequences an item is left naming with no audio file.
	silent      map[string]bool
	audioNodes  []string
	showsBefore map[string][]string
	showsAfter  map[string][]string
	plan        nodeDeletePlan
}

// planNodeDelete computes what deleting node does. With full false only its
// audio settings go, and surfaces, clock and declaration are left alone.
func planNodeDelete(ctx context.Context, src nodeDeleteSource, node string, full bool) (nodeDeletePlan, error) {
	assets := nodeDeleteAssets{lister: src.assets}
	unchanged := &nodeDeleteView{base: src.config}
	view := &nodeDeleteView{base: src.config, deleted: map[string]bool{}, payloads: map[string]string{}}
	p := &nodeDeletePlanner{
		ctx: ctx, src: src, node: node, full: full, view: view,
		before:      &handlers{deps: Dependencies{Config: unchanged, Assets: assets}},
		after:       &handlers{deps: Dependencies{Config: view, Assets: assets}},
		showsBefore: map[string][]string{}, showsAfter: map[string][]string{},
		silent: map[string]bool{},
		plan:   nodeDeletePlan{node: node},
	}
	steps := []func() error{p.settings, p.showObjects, p.cues, p.actions, p.beds, p.weatherDelay}
	for _, step := range steps {
		if err := step(); err != nil {
			return nodeDeletePlan{}, err
		}
	}
	return p.plan, nil
}

type storedPayload[P any] struct {
	id, raw  string
	revision int64
	payload  P
}

// loadStored reads every current object of kind. One that cannot be read
// stops the plan only when its stored text names node.
func loadStored[P any](p *nodeDeletePlanner, kind string) ([]storedPayload[P], error) {
	objs, err := p.src.config.ListConfigObjects(p.ctx, kind)
	if err != nil {
		return nil, err
	}
	var out []storedPayload[P]
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := p.src.config.GetConfigRevision(p.ctx, kind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return nil, err
		}
		s := storedPayload[P]{id: obj.ID, raw: rev.PayloadJSON, revision: obj.CurrentRevision}
		if err := json.Unmarshal([]byte(rev.PayloadJSON), &s.payload); err != nil {
			if strings.Contains(rev.PayloadJSON, strconv.Quote(p.node)) {
				return nil, &errStoredObjectUnreadable{name: storedObjectName(kind, obj.ID), err: err}
			}
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

// notes collects the sentences of one object.
type notes struct{ loses, after []string }

func (n *notes) lose(format string, args ...any) {
	n.loses = append(n.loses, fmt.Sprintf(format, args...))
}

func (n *notes) then(sentence string) { n.after = append(n.after, sentence) }

func (p *nodeDeletePlanner) add(kind, id, name, show, outcome string, revision int64, payload string, n notes) {
	p.plan.entries = append(p.plan.entries, nodeDeleteEntry{
		object: v1.NodeDeleteObject{
			Kind: kind, ID: id, Name: nameOr(name, id), Show: show, Outcome: outcome,
			Loses: append([]string{}, n.loses...), After: append([]string{}, n.after...),
		},
		revision: revision, payload: payload,
	})
}

func (p *nodeDeletePlanner) delete(kind, id, name, show string, revision int64, n notes) {
	p.view.deleted[viewKey(kind, id)] = true
	p.add(kind, id, name, show, v1.NodeDeleteOutcomeDeleted, revision, "", n)
}

// change records a new payload once validate accepts it. An object that was
// already refused before the change is not held against the delete.
func (p *nodeDeletePlanner) change(kind, id, name, show string, revision int64, raw, payload string, n notes, validate func(h *handlers, raw string) *config.ValidationError) error {
	if verr := validate(p.after, payload); verr != nil && validate(p.before, raw) == nil {
		return &errNodeDeleteUnsaveable{name: storedObjectName(kind, id), verr: verr}
	}
	p.view.payloads[viewKey(kind, id)] = payload
	p.add(kind, id, name, show, v1.NodeDeleteOutcomeChanged, revision, payload, n)
	return nil
}

// without returns ids less the node, nil when nothing is left.
func (p *nodeDeletePlanner) without(ids []string) ([]string, bool) {
	var out []string
	for _, id := range ids {
		if id != p.node {
			out = append(out, id)
		}
	}
	return out, len(out) < len(ids)
}

func nodeNames(ids []string) string {
	if len(ids) > maxUsersShown {
		ids = append(slices.Clone(ids[:maxUsersShown]), fmt.Sprintf("%d more", len(ids)-maxUsersShown))
	}
	return joinWithAnd(ids)
}

func playsOn(what string, nodes []string) string {
	if len(nodes) == 0 {
		return what + " has no node to play on."
	}
	return what + " plays on " + nodeNames(nodes) + "."
}

// settings covers the declaration, the audio and clock settings and the
// surfaces, and works out where audio that names no node goes afterward.
func (p *nodeDeletePlanner) settings() error {
	declarations, err := p.src.declarations(p.ctx)
	if err != nil {
		return err
	}
	p.declarations = declarations
	name := p.node
	declared := false
	for _, d := range declarations {
		if d.NodeID == p.node {
			name, declared = nameOr(d.Label, d.NodeID), true
		}
	}
	if p.full {
		if !declared {
			return store.ErrNodeDeclarationNotFound
		}
		p.add(nodeDeclarationObjectKind, p.node, name, "", v1.NodeDeleteOutcomeDeleted, 0, "", notes{
			loses: []string{"The node is no longer declared."},
			after: []string{"Files uploaded for it stay in ShowMesh."},
		})
		for _, code := range p.src.enrollments {
			p.add(nodeEnrollmentObjectKind, code.ID, "Enrollment code", "", v1.NodeDeleteOutcomeKept, 0, "", notes{
				after: []string{"This unused code can still add the node again until it expires. Cancel it if the node should stay out."},
			})
		}
	}

	audio, err := p.src.config.GetConfigObject(p.ctx, config.AudioNodeConfigKind, p.node)
	hasAudio := err == nil && audio.CurrentRevision > 0
	if err != nil && !errors.Is(err, store.ErrConfigObjectNotFound) {
		return err
	}
	if !hasAudio && !p.full {
		return store.ErrConfigObjectNotFound
	}
	// Unreadable settings on the node being deleted must not stop the delete.
	var beforeErr error
	p.defaultsBefore, beforeErr = assetsync.DefaultAudioNodes(p.ctx, p.src.config)
	if p.timecodeNodes, err = p.readTimecodeNodes(); err != nil {
		return err
	}
	if hasAudio {
		p.view.deleted[viewKey(config.AudioNodeConfigKind, p.node)] = true
	}
	if p.defaults, err = assetsync.DefaultAudioNodes(p.ctx, p.view); err != nil {
		return err
	}
	if p.audioNodes, err = p.after.declaredAudioNodeIDs(p.ctx); err != nil {
		return err
	}
	if hasAudio {
		n := notes{loses: []string{"The audio settings are deleted."}}
		n.then("The node is sent nothing new and keeps the settings it has now.")
		if !p.full {
			n.then("Files uploaded for it stay in ShowMesh.")
		}
		if beforeErr != nil || !slices.Equal(p.defaultsBefore, p.defaults) {
			n.then(playsOn("Audio that names no node", p.defaults))
		}
		p.delete(config.AudioNodeConfigKind, p.node, name, "", audio.CurrentRevision, n)
	}
	if !p.full {
		return nil
	}

	clock, err := p.src.config.GetConfigObject(p.ctx, config.NodeClockConfigKind, p.node)
	if err != nil && !errors.Is(err, store.ErrConfigObjectNotFound) {
		return err
	}
	if err == nil && clock.CurrentRevision > 0 {
		p.delete(config.NodeClockConfigKind, p.node, name, "", clock.CurrentRevision, notes{
			loses: []string{"The clock settings are deleted."},
			after: []string{"The node is sent nothing new and keeps the settings it has now."},
		})
	}
	surfaces, err := loadStored[config.ShowSurfacePayload](p, config.ShowSurfaceConfigKind)
	if err != nil {
		return err
	}
	for _, s := range surfaces {
		if s.payload.Node == p.node {
			p.delete(config.ShowSurfaceConfigKind, s.id, s.payload.Name, s.payload.Show, s.revision, notes{
				loses: []string{"The surface is deleted."},
				after: []string{"Nothing is drawn on it until you add it again on another node."},
			})
		}
	}
	return nil
}

func (p *nodeDeletePlanner) showObjects() error {
	shows, err := loadStored[config.ShowPayload](p, config.ShowConfigKind)
	if err != nil {
		return err
	}
	for _, s := range shows {
		left, changed := p.without(s.payload.AudioNodes)
		p.showsBefore[s.id], p.showsAfter[s.id] = s.payload.AudioNodes, left
		plays, _ := config.ResolveAudioNodes(nil, left, nil, p.defaults)
		played, _ := config.ResolveAudioNodes(nil, s.payload.AudioNodes, nil, p.defaultsBefore)
		if len(left) == 0 && (changed || len(plays) == 0 && len(played) > 0) {
			p.plan.shows = append(p.plan.shows, v1.NodeDeleteShow{
				ID: s.id, Name: nameOr(s.payload.Name, s.id),
				Summary: "This show is left with no audio node set. " + playsOn("Audio that names no node", plays),
			})
		}
		if !changed {
			continue
		}
		var n notes
		n.lose("The show's audio nodes no longer include %s.", p.node)
		n.then(playsOn("Audio that names no node", plays))
		s.payload.AudioNodes = left
		payload, err := config.EncodeShowPayload(s.payload)
		if err != nil {
			return err
		}
		if err := p.change(config.ShowConfigKind, s.id, s.payload.Name, s.id, s.revision, s.raw, payload, n,
			func(h *handlers, raw string) *config.ValidationError {
				_, verr := config.DecodeShowPayload(raw, h.audioNodeExists(p.ctx))
				return verr
			}); err != nil {
			return err
		}
	}
	return nil
}

func (p *nodeDeletePlanner) showChanged(show string) bool {
	return len(p.showsBefore[show]) != len(p.showsAfter[show])
}

// routing takes the node out of one output's own node list and its exclude
// list. An exclude list that would leave no node of the show is dropped,
// because it could not be saved.
func (p *nodeDeletePlanner) routing(what, show string, targets, excludes []string, n *notes) (newTargets, newExcludes []string, changed bool) {
	newTargets, fromTargets := p.without(targets)
	newExcludes, fromExcludes := p.without(excludes)
	if fromTargets {
		n.lose("%s no longer names %s.", what, p.node)
	}
	if fromExcludes {
		n.lose("%s no longer leaves out %s.", what, p.node)
	}
	changed = fromTargets || fromExcludes
	if len(newExcludes) > 0 && (changed || p.showChanged(show)) {
		if left, _ := config.ResolveAudioNodes(nil, p.showsAfter[show], newExcludes, nil); len(left) == 0 {
			n.lose("%s no longer leaves out %s, because the show has no other audio node.", what, nodeNames(newExcludes))
			newExcludes, changed = nil, true
		}
	}
	return newTargets, newExcludes, changed
}

// readTimecodeNodes skips settings it cannot read: only the deleted node's
// may be unreadable, and reading the default node refuses any other.
func (p *nodeDeletePlanner) readTimecodeNodes() (map[string]bool, error) {
	objs, err := p.src.config.ListConfigObjects(p.ctx, config.AudioNodeConfigKind)
	if err != nil {
		return nil, err
	}
	nodes := map[string]bool{}
	for _, obj := range objs {
		if obj.CurrentRevision == 0 {
			continue
		}
		rev, err := p.src.config.GetConfigRevision(p.ctx, config.AudioNodeConfigKind, obj.ID, obj.CurrentRevision)
		if err != nil {
			return nil, err
		}
		payload, verr := config.DecodeAudioNodePayload(rev.PayloadJSON)
		nodes[obj.ID] = verr == nil && payload.LTCRoute != ""
	}
	return nodes, nil
}

// timecodeGoesTo returns the node a cue's timecode is sent to, none when that
// node has no LTC output.
func (p *nodeDeletePlanner) timecodeGoesTo(target string, defaults []string) []string {
	var explicit []string
	if target != "" {
		explicit = []string{target}
	}
	nodes, _ := config.ResolveAudioNodes(explicit, nil, nil, defaults)
	return p.withTimecode(nodes)
}

func (p *nodeDeletePlanner) withTimecode(nodes []string) []string {
	return slices.DeleteFunc(slices.Clone(nodes), func(id string) bool { return !p.timecodeNodes[id] })
}

func sharesNode(a, b []string) bool {
	return slices.ContainsFunc(a, func(id string) bool { return slices.Contains(b, id) })
}

func (p *nodeDeletePlanner) cues() error {
	cues, err := loadStored[config.ShowCuePayload](p, config.ShowCueConfigKind)
	if err != nil {
		return err
	}
	for _, c := range cues {
		var n notes
		show, changed := c.payload.Show, false
		audioOn := func(shows map[string][]string, defaults []string) []string {
			o := c.payload.Outputs.Audio
			if o == nil {
				return nil
			}
			nodes, _ := config.ResolveAudioNodes(o.Targets, shows[show], o.ExcludeNodes, defaults)
			return nodes
		}
		audioBefore := audioOn(p.showsBefore, p.defaultsBefore)
		route := func(what string, targets, excludes *[]string) {
			newTargets, newExcludes, ok := p.routing(what, show, *targets, *excludes, &n)
			if !ok {
				return
			}
			*targets, *excludes, changed = newTargets, newExcludes, true
			nodes, _ := config.ResolveAudioNodes(newTargets, p.showsAfter[show], newExcludes, p.defaults)
			n.then(playsOn(what, nodes))
		}
		if o := c.payload.Outputs.Audio; o != nil {
			route("The audio", &o.Targets, &o.ExcludeNodes)
		}
		if o := c.payload.Outputs.Announcement; o != nil {
			route("The announcement", &o.Targets, &o.ExcludeNodes)
		}
		if o := c.payload.Outputs.LTC; o != nil {
			named := o.Target == p.node
			// Timecode runs inside the cue's audio. When the node it goes to
			// does not play that audio, it comes from the nodes that do, at
			// the default start offset.
			from := p.timecodeGoesTo(o.Target, p.defaultsBefore)
			if !sharesNode(from, audioBefore) {
				from = p.withTimecode(audioBefore)
			}
			played := slices.Contains(from, p.node)
			switch {
			case named:
				o.Target, changed = "", true
				n.lose("The timecode no longer names %s.", p.node)
			case played:
				n.lose("The timecode no longer plays on %s.", p.node)
			}
			if named || played {
				nodes, audio := p.timecodeGoesTo(o.Target, p.defaults), audioOn(p.showsAfter, p.defaults)
				byAudio := p.withTimecode(audio)
				switch {
				case sharesNode(nodes, audio):
					n.then(playsOn("The timecode", nodes))
				case len(byAudio) > 0:
					n.then(fmt.Sprintf("The timecode comes from %s at the default start offset, not the cue's own. Set the cue's LTC to %s.",
						nodeNames(byAudio), byAudio[0]))
				case len(nodes) > 0:
					n.then(fmt.Sprintf("The timecode goes to %s, which does not play the cue's audio, so none is sent. Add %s to the cue's audio, or remove the LTC from the cue.",
						nodes[0], nodes[0]))
				default:
					n.then(playsOn("The timecode", nil))
					n.then("Give another node an LTC output, or remove the timecode from the cue.")
				}
			}
		}
		if !changed {
			if len(n.loses) > 0 {
				p.add(config.ShowCueConfigKind, c.id, c.payload.Name, show, v1.NodeDeleteOutcomeKept, c.revision, "", n)
			}
			continue
		}
		payload, err := config.EncodeShowCuePayload(c.payload)
		if err != nil {
			return err
		}
		if err := p.change(config.ShowCueConfigKind, c.id, c.payload.Name, show, c.revision, c.raw, payload, n,
			func(h *handlers, raw string) *config.ValidationError {
				_, verr := config.DecodeShowCuePayload(raw, h.showExists(p.ctx), h.audioNodeExists(p.ctx), h.showAudioNodes(p.ctx))
				return verr
			}); err != nil {
			return err
		}
	}
	return nil
}

func (p *nodeDeletePlanner) actions() error {
	actions, err := loadStored[config.ShowActionPayload](p, config.ShowActionConfigKind)
	if err != nil {
		return err
	}
	for _, a := range actions {
		target := &a.payload.Target
		if target.Integration != config.ShowActionIntegrationAudio {
			continue
		}
		var n notes
		targets, excludes, changed := p.routing("The action", a.payload.Show, target.AudioNodeIDs, target.ExcludeNodes, &n)
		if !changed {
			continue
		}
		target.AudioNodeIDs, target.ExcludeNodes = targets, excludes
		nodes, _ := config.ResolveAudioNodes(targets, p.showsAfter[a.payload.Show], excludes, p.defaults)
		n.then(playsOn("The action", nodes))
		payload, err := config.EncodeShowActionPayload(a.payload)
		if err != nil {
			return err
		}
		if err := p.change(config.ShowActionConfigKind, a.id, a.payload.Label, a.payload.Show, a.revision, a.raw, payload, n,
			func(h *handlers, raw string) *config.ValidationError {
				_, verr := config.DecodeShowActionPayload(raw, nil, nil, nil, nil, h.showExists(p.ctx), h.showAudioNodes(p.ctx))
				return verr
			}); err != nil {
			return err
		}
	}
	return nil
}

// playsOwnItems reports whether bed gives each node only the items that name
// it, which is what happens when neither the bed nor the show lists nodes.
func playsOwnItems(targets, showNodes []string) bool {
	_, from := config.ResolveAudioNodes(targets, showNodes, nil, nil)
	return from == config.AudioNodeResolutionDefault
}

// beds covers media playlists and night sessions together, because what an
// item without a node does depends on the night that plays it.
func (p *nodeDeletePlanner) beds() error {
	playlists, err := loadStored[config.MediaPlaylistPayload](p, config.MediaPlaylistConfigKind)
	if err != nil {
		return err
	}
	nights, err := loadStored[config.NightSessionPayload](p, config.NightSessionConfigKind)
	if err != nil {
		return err
	}
	ownItemsAfter := func(night config.NightSessionPayload) bool {
		bed := night.Resting.BackgroundAudio
		targets, _ := p.without(bed.Targets)
		return playsOwnItems(bed.Targets, p.showsBefore[night.Show]) && playsOwnItems(targets, p.showsAfter[night.Show])
	}

	items := map[string][]config.NightSessionBackgroundAudioItem{}
	changedPlaylists := map[string]bool{}
	for _, m := range playlists {
		used, dropOwn := false, true
		for _, night := range nights {
			if bed := night.payload.Resting.BackgroundAudio; bed != nil && bed.MediaPlaylist == m.id {
				used, dropOwn = true, dropOwn && ownItemsAfter(night.payload)
			}
		}
		var n notes
		refs := make([]config.NightSessionAssetRef, len(m.payload.Items))
		for i, item := range m.payload.Items {
			refs[i] = item.Asset
		}
		keep, changed := p.itemFiles(refs, used && dropOwn, &n)
		left := make([]config.MediaPlaylistItem, 0, len(keep))
		for _, i := range keep {
			left = append(left, config.MediaPlaylistItem{Kind: m.payload.Items[i].Kind, Asset: refs[i]})
		}
		m.payload.Items = left
		items[m.id] = nightMediaPlaylistBackgroundAudio(m.id, m.payload, nil, nil).Items
		if !changed {
			continue
		}
		changedPlaylists[m.id] = true
		payload, err := config.EncodeMediaPlaylistPayload(m.payload)
		if err != nil {
			return err
		}
		if err := p.change(config.MediaPlaylistConfigKind, m.id, m.payload.Label, m.payload.Show, m.revision, m.raw, payload, n,
			func(h *handlers, raw string) *config.ValidationError {
				_, verr := config.DecodeMediaPlaylistPayload(raw, h.showExists(p.ctx), p.itemAssetCurrent(h))
				return verr
			}); err != nil {
			return err
		}
	}

	for _, night := range nights {
		var n notes
		changed, stranded := false, false
		if bed := night.payload.Resting.BackgroundAudio; bed != nil {
			playlist := bed.MediaPlaylist
			own := ownItemsAfter(night.payload)
			bed.Targets, bed.ExcludeNodes, changed = p.routing("Background audio", night.payload.Show, bed.Targets, bed.ExcludeNodes, &n)
			bedItems := items[playlist]
			if playlist == "" {
				refs := make([]config.NightSessionAssetRef, len(bed.Items))
				for i, item := range bed.Items {
					refs[i] = item.Asset
				}
				keep, itemsChanged := p.itemFiles(refs, own, &n)
				bedItems = make([]config.NightSessionBackgroundAudioItem, 0, len(keep))
				for _, i := range keep {
					bedItems = append(bedItems, config.NightSessionBackgroundAudioItem{ItemID: bed.Items[i].ItemID, Asset: refs[i]})
				}
				bed.Items = bedItems
				changed = changed || itemsChanged
			}
			if changed || changedPlaylists[playlist] || p.showChanged(night.payload.Show) {
				moved := false
				moved, stranded = p.placeUntargeted(bed, bedItems, night.payload.Show)
				changed = changed || moved
			}
			if changed {
				resolved := *bed
				resolved.Items = bedItems
				nodes, _ := resolved.ResolvedPlaybackNodeIDs(p.showsAfter[night.payload.Show])
				n.then(playsOn("Background audio", nodes))
			}
		}
		if p.full && night.payload.Resting.TimelineAsset.Target == p.node {
			moved, err := p.moveTimelineFile(&night.payload.Resting.TimelineAsset, &n)
			if err != nil {
				return err
			}
			if !moved && !changed {
				p.add(config.NightSessionConfigKind, night.id, night.payload.Label, night.payload.Show, v1.NodeDeleteOutcomeKept, night.revision, "", n)
				continue
			}
			changed = true
		}
		if !changed {
			continue
		}
		payload, err := config.EncodeNightSessionPayload(night.payload)
		if err != nil {
			return err
		}
		if err := p.change(config.NightSessionConfigKind, night.id, night.payload.Label, night.payload.Show, night.revision, night.raw, payload, n,
			p.validateNight(night.payload, stranded)); err != nil {
			return err
		}
	}
	return nil
}

// itemFiles handles background audio items that use the node's own copy of
// a file. An item that only the node played is dropped while others remain,
// and any other item uses the sequence's audio. It returns the kept indexes.
func (p *nodeDeletePlanner) itemFiles(refs []config.NightSessionAssetRef, ownItems bool, n *notes) (keep []int, changed bool) {
	named := func(ref config.NightSessionAssetRef) bool { return ref.Target == p.node }
	drop := ownItems && slices.ContainsFunc(refs, func(ref config.NightSessionAssetRef) bool {
		return ref.Target != "" && !named(ref)
	})
	count, silent := 0, 0
	for i := range refs {
		if !named(refs[i]) {
			keep = append(keep, i)
			continue
		}
		count++
		if !drop {
			refs[i].Target = ""
			keep = append(keep, i)
			if !p.after.nightSessionAssetCurrent(p.ctx)(refs[i].Show, refs[i].Sequence, "") {
				silent++
				p.silent[viewKey(refs[i].Show, refs[i].Sequence)] = true
			}
		}
	}
	switch {
	case count == 0:
		return keep, false
	case drop:
		n.lose("Items that played only on %s are removed: %d.", p.node, count)
		n.then("The other items stay as they are.")
	default:
		n.lose("Items that used the copy uploaded for %s no longer name it: %d.", p.node, count)
		if silent < count {
			n.then("Each of those items uses any uploaded copy of its sequence's audio.")
		}
		if silent > 0 {
			n.then(fmt.Sprintf("Items left without audio: %d. Upload audio for their sequences, or remove the items.", silent))
		}
	}
	return keep, true
}

// itemAssetCurrent accepts the items this delete leaves without audio, which
// the preview lists and readiness fails.
func (p *nodeDeletePlanner) itemAssetCurrent(h *handlers) config.AssetCurrent {
	current := h.nightSessionAssetCurrent(p.ctx)
	return func(show, sequence, target string) bool {
		return target == "" && p.silent[viewKey(show, sequence)] || current(show, sequence, target)
	}
}

// placeUntargeted gives a bed its own node list when an item names no node
// and neither the bed nor the show lists any: the other items' nodes, else
// the default node. With neither, the bed is stranded and readiness fails.
func (p *nodeDeletePlanner) placeUntargeted(bed *config.NightSessionBackgroundAudio, items []config.NightSessionBackgroundAudioItem, show string) (moved, stranded bool) {
	if !playsOwnItems(bed.Targets, p.showsAfter[show]) || !slices.ContainsFunc(items, func(i config.NightSessionBackgroundAudioItem) bool {
		return i.Asset.Target == ""
	}) {
		return false, false
	}
	var nodes []string
	for _, id := range (config.NightSessionBackgroundAudio{Items: items}).OutputNodeIDs() {
		if slices.Contains(p.audioNodes, id) {
			nodes = append(nodes, id)
		}
	}
	if len(nodes) == 0 {
		nodes = p.defaults
	}
	if len(nodes) == 0 {
		return false, true
	}
	bed.Targets, bed.ExcludeNodes = slices.Clone(nodes), nil
	return true, false
}

// moveTimelineFile points the required resting sequence file at another
// declared node's copy. With no other copy it stays, because the uploaded
// file stays and the night cannot be saved without one.
func (p *nodeDeletePlanner) moveTimelineFile(ref *config.NightSessionAssetRef, n *notes) (bool, error) {
	ids := make([]string, 0, len(p.declarations))
	for _, d := range p.declarations {
		if d.NodeID != p.node {
			ids = append(ids, d.NodeID)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		rec, ok, err := nightResolveCurrentAsset(p.ctx, p.src.assets, ref.Show, ref.Sequence, id)
		if err != nil {
			return false, err
		}
		if ok && rec.MediaType == "fseq" {
			n.lose("The resting sequence no longer uses the file uploaded for %s.", p.node)
			n.then("The resting sequence uses the file uploaded for " + id + ".")
			ref.Target = id
			return true, nil
		}
	}
	n.then("The resting sequence still uses the file uploaded for " + p.node + ". Upload it for another node, then choose that one.")
	return false, nil
}

// validateNight checks a night definition as its save does. FPP instances
// are taken as configured, because the delete does not change them.
func (p *nodeDeletePlanner) validateNight(night config.NightSessionPayload, stranded bool) func(*handlers, string) *config.ValidationError {
	endpoints := []config.FPPEndpoint{{ID: night.ShowPlaylist.FPPInstanceID}, {ID: night.Resting.FPPInstanceID}}
	return func(h *handlers, raw string) *config.ValidationError {
		showNodes := h.showAudioNodes(p.ctx)
		if stranded {
			showNodes = nil
		}
		_, verr := config.DecodeNightSessionPayload(raw, endpoints, p.itemAssetCurrent(h), h.nightSessionActionResolver(p.ctx),
			h.nightInterlockSignalResolver(p.ctx), h.nightSessionMediaPlaylistCurrent(p.ctx), h.audioNodeExists(p.ctx), showNodes)
		return verr
	}
}

func (p *nodeDeletePlanner) weatherDelay() error {
	stored, err := loadStored[config.WeatherDelayPayload](p, config.ShowWeatherDelayConfigKind)
	if err != nil {
		return err
	}
	for _, s := range stored {
		var n notes
		left, changed := p.without(s.payload.Alert.NodeIDs)
		if changed {
			s.payload.Alert.NodeIDs = left
			n.lose("The weather alert no longer names %s.", p.node)
			if len(left) == 0 {
				left = p.audioNodes
			}
			n.then(playsOn("The weather alert", left))
		}
		for i := range s.payload.PowerGroups {
			group := &s.payload.PowerGroups[i]
			left, named := p.without(group.RenderNodeIDs)
			if !p.full || !named {
				continue
			}
			changed = true
			group.RenderNodeIDs = append([]string{}, left...)
			name := nameOr(group.Label, group.ID)
			n.lose("Power group %s no longer includes %s.", name, p.node)
			if len(left) == 0 {
				n.then("Power group " + name + " has no render node.")
			} else {
				n.then("Power group " + name + " has " + nodeNames(left) + " as render nodes.")
			}
		}
		if !changed {
			continue
		}
		payload, err := config.EncodeWeatherDelayPayload(s.payload)
		if err != nil {
			return err
		}
		if err := p.change(config.ShowWeatherDelayConfigKind, s.id, "Weather delay", "", s.revision, s.raw, payload, n,
			func(_ *handlers, raw string) *config.ValidationError {
				_, verr := config.DecodeWeatherDelayPayload(raw)
				return verr
			}); err != nil {
			return err
		}
	}
	return nil
}
