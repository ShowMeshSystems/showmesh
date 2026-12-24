package resolume

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/showmeshsystems/showmesh/pkg/resolumecomp"
)

// Layer group actions over REST. Arena's only single-request group column route
// is positional, and this package addresses objects by id only, so each action
// is one request per layer or clip in the group.

// groupSlot is what a group column launch does to one layer: connect clipID,
// or clear the layer when the column has no clip there (clipID nil).
type groupSlot struct {
	layerID ObjectID
	label   string
	clipID  *ObjectID
}

func (s groupSlot) satisfied(clip Clip, layer Layer) bool {
	if s.clipID == nil {
		return layerActiveClipAbsent(layer)
	}
	return clipIsConnected(clip) && layerActiveClipIs(layer, *s.clipID)
}

// groupLayers returns the group's 1-based number and its layers, or number 0
// when the composition has no such group.
func groupLayers(tc *TrackedComposition, groupID ObjectID) (number int, layers []TrackedLayer) {
	for i, g := range tc.LayerGroups() {
		if g.ID == groupID {
			number = i + 1
		}
	}
	for _, l := range tc.Layers() {
		if l.LayerGroupID != nil && *l.LayerGroupID == groupID {
			layers = append(layers, l)
		}
	}
	return number, layers
}

// slotFor finds the clip column holds on layer. A persistent clip fills its
// slot on every deck.
func slotFor(tc *TrackedComposition, column TrackedColumn, layer TrackedLayer) groupSlot {
	label, _ := resolumecomp.LayerLabel(layer.Index, layer.Name)
	slot := groupSlot{layerID: layer.ID, label: label}
	for _, c := range tc.ClipsOnDeck(column.DeckID) {
		if c.ColumnIndex == column.Index && c.LayerID != nil && *c.LayerID == layer.ID {
			id := c.ID
			slot.clipID = &id
			return slot
		}
	}
	for _, c := range tc.PersistentClips() {
		if c.ColumnIndex == column.Index && c.LayerID != nil && *c.LayerID == layer.ID {
			id := c.ID
			slot.clipID = &id
			return slot
		}
	}
	return slot
}

// readSlot reads the layer, and the clip when the slot has one. at is the
// earlier of the two read times.
func (d *ActionDispatcher) readSlot(ctx context.Context, s groupSlot) (clip Clip, layer Layer, at time.Time, err error) {
	if s.clipID != nil {
		if clip, at, err = d.readClip(ctx, *s.clipID); err != nil {
			return clip, layer, at, err
		}
	}
	layer, layerAt, err := d.readLayer(ctx, s.layerID)
	if s.clipID == nil {
		at = layerAt
	}
	return clip, layer, at, err
}

// writeSlots sends every slot's request in one pass, continuing past a failure.
// bad is non-nil when any request failed or the identity gate refused.
func (d *ActionDispatcher) writeSlots(ctx context.Context, w dispatchWindow, name ActionName, what string, slots []groupSlot) (time.Time, *ActionOutcome) {
	var failures []string
	onlyTimeouts := true
	dispatchedAt, bad := d.writePhase(ctx, w, name, what, func(c context.Context) error {
		var firstErr error
		for i, s := range slots {
			if err := d.writeSlot(c, s, len(slots)-i); err != nil {
				failures = append(failures, fmt.Sprintf("%q: %s", s.label, ClassifyError(err)))
				onlyTimeouts = onlyTimeouts && errors.Is(err, context.DeadlineExceeded)
				if firstErr == nil {
					firstErr = err
				}
			}
		}
		if len(failures) == len(slots) {
			return firstErr
		}
		return nil
	})
	if len(failures) == 0 {
		return dispatchedAt, bad
	}
	out := failedOutcome(name, dispatchedAt, fmt.Sprintf(
		"%s failed on %d of %d layers. %s Check Arena, then retry.", what, len(failures), len(slots), strings.Join(failures, " ")))
	if onlyTimeouts {
		// A timed-out request may still have reached Arena.
		out.State = ActionUnconfirmed
		out.Reason = fmt.Sprintf("%s got no answer for %d of %d layers, so it may not have reached them. %s",
			what, len(failures), len(slots), strings.Join(failures, " "))
	}
	return dispatchedAt, &out
}

// writeSlot gives this request an equal share of the time left, so one that
// hangs cannot stop the requests after it from being sent.
func (d *ActionDispatcher) writeSlot(ctx context.Context, s groupSlot, remaining int) error {
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
		defer cancel()
	}
	if s.clipID != nil {
		return d.collector.client.ConnectClip(ctx, *s.clipID)
	}
	return d.collector.client.ClearLayer(ctx, s.layerID)
}

// confirmSlots polls until every slot is satisfied by reads made after the send.
func (d *ActionDispatcher) confirmSlots(ctx context.Context, w dispatchWindow, name ActionName, dispatchedAt time.Time, deadline time.Duration, slots []groupSlot, done string) ActionOutcome {
	return d.pollUntilConfirmedOrDeadline(ctx, w, name, dispatchedAt, deadline, func(s confirmScope) (bool, time.Time, string) {
		var latest time.Time
		for _, slot := range slots {
			if s.expired() {
				return false, time.Time{}, fmt.Sprintf("checking the layers did not finish in time. It stopped at layer %q.", slot.label)
			}
			clip, layer, at, err := d.readSlot(s.ctx, slot)
			if err != nil {
				return false, time.Time{}, fmt.Sprintf("checking layer %q failed: %s", slot.label, ClassifyError(err))
			}
			if !evidenceIsPostDispatch(at, dispatchedAt) {
				return false, time.Time{}, "this has not been checked again since the command was sent"
			}
			if !slot.satisfied(clip, layer) {
				if slot.clipID == nil {
					return false, time.Time{}, fmt.Sprintf("layer %q is not reported clear yet", slot.label)
				}
				return false, time.Time{}, fmt.Sprintf("layer %q does not report its clip in this column as playing yet", slot.label)
			}
			if now := d.now(); now.After(latest) {
				latest = now
			}
		}
		return true, latest, fmt.Sprintf("%s (confirmed %s)", done, latest.Format(time.RFC3339))
	})
}

// slotsClearDeadline is the longest [deriveClearDeadline] over the layers the
// action has to clear, or zero when there are none.
func slotsClearDeadline(slots []groupSlot, layers []Layer) time.Duration {
	var longest time.Duration
	for i, s := range slots {
		if s.clipID != nil || layerActiveClipAbsent(layers[i]) {
			continue
		}
		longest = max(longest, deriveClearDeadline(layers[i]))
	}
	return longest
}

// --- launchGroupColumn --------------------------------------------------

func (d *ActionDispatcher) dispatchLaunchGroupColumn(ctx context.Context, w dispatchWindow, params ActionParams) ActionOutcome {
	name := ActionLaunchGroupColumn

	snap := d.collector.LastSurveySnapshot()
	if reason, refuse := d.identityGate(name, snap); refuse {
		return refusedOutcome(name, reason)
	}
	tc, err := d.collector.compositionStore.Current()
	if err != nil {
		return refusedOutcome(name, "no composition has been uploaded to this coordinator yet")
	}
	number, members := groupLayers(tc, params.GroupID)
	if number == 0 {
		return refusedOutcome(name, "This layer group is not in the uploaded composition, so nothing was sent. Upload the composition again.")
	}
	column, ok := tc.ColumnByID(params.ColumnID)
	if !ok {
		return refusedOutcome(name, "This column is not in the uploaded composition, so nothing was sent. Upload the composition again.")
	}
	if len(members) == 0 {
		return refusedOutcome(name, fmt.Sprintf("Layer group %d has no layers in the uploaded composition, so nothing was sent.", number))
	}

	baseline := w.beginBaseline(ctx)
	defer baseline.close()

	// Clip ids resolve only while their deck is selected. Selecting it here
	// would change what every other layer's controls act on, so refuse instead.
	var deck Deck
	var deckAt time.Time
	if !baseline.read(func(bctx context.Context) (err error) {
		deck, deckAt, err = d.readDeck(bctx, column.DeckID)
		return
	}) {
		return refusedOutcome(name, fmt.Sprintf("could not read whether this column's deck is selected: %s", baseline.failure()))
	}
	if reason, refuse := deckSelectionRefusalFor("this column", tc, column.DeckID, deck, deckAt, snap); refuse {
		return refusedOutcome(name, reason)
	}

	var slots []groupSlot
	var layers []Layer
	var ignored []string
	alreadySatisfied := true
	for _, m := range members {
		slot := slotFor(tc, column, m)
		var clip Clip
		var layer Layer
		if !baseline.read(func(bctx context.Context) (err error) { clip, layer, _, err = d.readSlot(bctx, slot); return }) {
			return refusedOutcome(name, fmt.Sprintf("could not read layer %q before launching, so nothing was sent: %s", slot.label, baseline.failure()))
		}
		// Arena's own column launch leaves a layer with this setting alone.
		if ignore, ok := layer.IgnoreColumnTrigger.Bool(); ok && ignore {
			ignored = append(ignored, fmt.Sprintf("%q", slot.label))
			continue
		}
		slots = append(slots, slot)
		layers = append(layers, layer)
		alreadySatisfied = alreadySatisfied && slot.satisfied(clip, layer)
	}
	if len(slots) == 0 {
		return refusedOutcome(name, fmt.Sprintf(
			"Every layer in layer group %d is set to ignore column triggers in Arena, so nothing was sent. Turn that setting off in Arena, or launch the clips one at a time.", number))
	}

	dispatchedAt, bad := d.writeSlots(ctx, w, name, "The group column launch", slots)
	if bad != nil {
		return *bad
	}
	if alreadySatisfied {
		return unconfirmableOutcome(name, dispatchedAt, "The command was sent but its result could not be confirmed.")
	}

	done := fmt.Sprintf("every launched layer in layer group %d shows this column", number)
	if len(ignored) > 0 {
		done += fmt.Sprintf("; %s ignores column triggers and was left alone", strings.Join(ignored, ", "))
	}
	deadline := max(DefaultActionConfirmDeadline, slotsClearDeadline(slots, layers))
	outcome := d.confirmSlots(ctx, w, name, dispatchedAt, deadline, slots, done)
	if outcome.State == ActionConfirmed {
		d.collector.recoverySetSlots(slots, outcome.ConfirmedAt)
	}
	return outcome
}

// --- clearGroup ---------------------------------------------------------

func (d *ActionDispatcher) dispatchClearGroup(ctx context.Context, w dispatchWindow, params ActionParams) ActionOutcome {
	name := ActionClearGroup

	if reason, refuse := d.identityGate(name, d.collector.LastSurveySnapshot()); refuse {
		return refusedOutcome(name, reason)
	}
	tc, err := d.collector.compositionStore.Current()
	if err != nil {
		return refusedOutcome(name, "no composition has been uploaded to this coordinator yet")
	}
	number, members := groupLayers(tc, params.GroupID)
	if number == 0 {
		return refusedOutcome(name, "This layer group is not in the uploaded composition, so nothing was sent. Upload the composition again.")
	}
	if len(members) == 0 {
		return refusedOutcome(name, fmt.Sprintf("Layer group %d has no layers in the uploaded composition, so nothing was sent.", number))
	}

	slots := make([]groupSlot, len(members))
	for i, m := range members {
		label, _ := resolumecomp.LayerLabel(m.Index, m.Name)
		slots[i] = groupSlot{layerID: m.ID, label: label}
	}

	baseline := w.beginBaseline(ctx)
	layers := make([]Layer, len(slots))
	alreadySatisfied := true
	for i, s := range slots {
		if !baseline.read(func(bctx context.Context) (err error) { layers[i], _, err = d.readLayer(bctx, s.layerID); return }) {
			break
		}
		alreadySatisfied = alreadySatisfied && layerActiveClipAbsent(layers[i])
	}
	baseline.close()

	dispatchedAt, bad := d.writeSlots(ctx, w, name, "The layer group clear", slots)
	if bad != nil {
		return *bad
	}
	if why := baseline.failure(); why != "" {
		return unconfirmableOutcome(name, dispatchedAt, fmt.Sprintf(
			"The layer group clear was sent. It could not be confirmed because the layers could not be read first: %s", why))
	}
	if alreadySatisfied {
		return unconfirmableOutcome(name, dispatchedAt, "The command was sent but its result could not be confirmed.")
	}

	outcome := d.confirmSlots(ctx, w, name, dispatchedAt, slotsClearDeadline(slots, layers), slots,
		fmt.Sprintf("every layer in layer group %d reports no active clip", number))
	if outcome.State == ActionConfirmed {
		d.collector.recoverySetSlots(slots, outcome.ConfirmedAt)
	}
	return outcome
}
