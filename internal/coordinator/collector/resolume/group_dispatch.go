package resolume

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/showmeshsystems/showmesh/pkg/resolumecomp"
)

// Layer group actions over REST. Arena's only documented group column route is
// positional, and this package addresses objects by id only, so a launch is one
// request per layer. A clear is one request for the group where Arena has it.

// groupSlot is what a group action does to one layer: connect clipID, or clear
// the layer when clipID is nil.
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

func groupNumber(tc *TrackedComposition, groupID ObjectID) (int, bool) {
	for i, g := range tc.LayerGroups() {
		if g.ID == groupID {
			return i + 1, true
		}
	}
	return 0, false
}

func quotedLayerLabel(l TrackedLayer) string {
	label, _ := resolumecomp.LayerLabel(l.Index, l.Name)
	return fmt.Sprintf("%q", label)
}

// uploadedSlot lists the clip ids the uploaded composition has in column on
// layer. There can be two, because a persistent clip fills its slot on every
// deck, and either can be an empty slot that Arena saved a setting for.
func uploadedSlot(tc *TrackedComposition, column TrackedColumn, layerID ObjectID) (ids []ObjectID) {
	for _, c := range tc.ClipsOnDeck(column.DeckID) {
		if c.ColumnIndex == column.Index && c.LayerID != nil && *c.LayerID == layerID {
			ids = append(ids, c.ID)
		}
	}
	for _, c := range tc.PersistentClips() {
		if c.ColumnIndex == column.Index && c.LayerID != nil && *c.LayerID == layerID {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// planSlot decides what a column launch does to one layer. skip leaves the
// layer alone; refusal stops the whole action. That Arena leaves an ignoring
// layer or clip alone, and clears a layer whose slot is empty, is unmeasured.
// The slot's position is only ever used to refuse, never to address anything.
func planSlot(tc *TrackedComposition, column TrackedColumn, l TrackedLayer, live launchLayer) (slot groupSlot, skip bool, refusal string) {
	label := quotedLayerLabel(l)
	slot = groupSlot{layerID: l.ID, label: label}
	if !live.IgnoreColumnTrigger.known {
		return slot, false, fmt.Sprintf("ShowMesh could not tell whether layer %s ignores column triggers, so nothing was sent. Launch the clips one at a time.", label)
	}
	if live.IgnoreColumnTrigger.ignore {
		return slot, true, ""
	}
	if column.Index < 0 || column.Index >= len(live.Clips) {
		return slot, false, fmt.Sprintf("Arena did not report this column on layer %s, so nothing was sent. Upload the composition again.", label)
	}
	at := live.Clips[column.Index]
	if at.IgnoreColumnTrigger.ignore {
		return slot, true, ""
	}
	state, ok := at.Connected.String()
	if !ok {
		return slot, false, fmt.Sprintf("ShowMesh could not tell whether layer %s has a clip in this column, so nothing was sent. Retry.", label)
	}
	empty := state == "Empty"
	uploaded := uploadedSlot(tc, column, l.ID)
	if !slices.Contains(uploaded, at.ID) && (!empty || len(uploaded) > 0) {
		return slot, false, fmt.Sprintf("This column on layer %s is different in Arena from the uploaded composition, so nothing was sent. Upload the composition again.", label)
	}
	if !at.IgnoreColumnTrigger.known {
		return slot, false, fmt.Sprintf("ShowMesh could not tell whether this column on layer %s ignores column triggers, so nothing was sent. Launch the clips one at a time.", label)
	}
	if !empty {
		slot.clipID = &at.ID
	}
	return slot, false, ""
}

// uploadedMembers returns the uploaded composition's layers in groupID, and
// whether they are exactly the layers Arena reports in it now.
func uploadedMembers(tc *TrackedComposition, groupID ObjectID, live liveGroup) (members []TrackedLayer, match bool) {
	inArena := make(map[ObjectID]bool, len(live.Layers))
	for _, l := range live.Layers {
		inArena[l.ID] = true
	}
	match = live.Layers != nil
	for _, l := range tc.Layers() {
		if l.LayerGroupID != nil && *l.LayerGroupID == groupID {
			members = append(members, l)
			match = match && inArena[l.ID]
		}
	}
	return members, match && len(members) == len(inArena)
}

// clearSlots is one clear per layer Arena reports in the group now. ok is false
// when Arena did not report the layers or left out an id.
func clearSlots(tc *TrackedComposition, live liveGroup) (slots []groupSlot, ok bool) {
	for i, l := range live.Layers {
		if l.ID == 0 {
			return nil, false
		}
		label := fmt.Sprintf("%d of the group", i+1)
		if known, found := tc.LayerByID(l.ID); found {
			label = quotedLayerLabel(known)
		} else if name, named := l.Name.String(); named && name != "" {
			label = fmt.Sprintf("%q", name)
		}
		slots = append(slots, groupSlot{layerID: l.ID, label: label})
	}
	return slots, live.Layers != nil
}

func isTimeout(err error) bool { return errors.Is(err, context.DeadlineExceeded) }

// notSentReason words a read failure that stopped a group action before its send.
func (b *baselineReader) notSentReason(what string) string {
	if b.spent || isTimeout(b.err) {
		return "Resolume did not answer in time, so nothing was sent. Check that Arena is running."
	}
	if errors.Is(b.err, errResponseTooLarge) {
		return fmt.Sprintf("Arena's answer for %s was too large to read, so nothing was sent. Launch the clips one at a time.", strings.ToLower(what[:1])+what[1:])
	}
	return fmt.Sprintf("%s could not be read, so nothing was sent. %s", what, withAdvice(b.failure()))
}

// withAdvice adds a next step to a [ClassifyError] sentence that has none.
func withAdvice(reason string) string {
	if strings.Contains(reason, " Check ") {
		return reason
	}
	return reason + " Check Arena, then retry."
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

// writeSlots sends every slot's request in one pass, continuing past a failure,
// and first drops what the recovery record holds for those layers. unanswered
// is non-empty when the only problem was requests that got no answer in time;
// bad is non-nil when a request was rejected or nothing was sent.
func (d *ActionDispatcher) writeSlots(ctx context.Context, w dispatchWindow, name ActionName, what string, slots []groupSlot, alreadySatisfied bool) (dispatchedAt time.Time, unanswered string, bad *ActionOutcome) {
	var rejected, timedOut []string
	var reasons []string
	layersByReason := map[string][]string{}
	dispatchedAt, bad = d.writePhase(ctx, w, name, what, func(c context.Context) error {
		d.collector.recoveryForgetSlots(slots, alreadySatisfied, d.now())
		var firstErr error
		for i, s := range slots {
			err := d.writeSlot(c, s, len(slots)-i)
			if err == nil {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			if isTimeout(err) {
				timedOut = append(timedOut, s.label)
			} else {
				rejected = append(rejected, s.label)
			}
			// The advice comes once, at the end of the whole message.
			reason, _, _ := strings.Cut(ClassifyError(err), " Check ")
			if layersByReason[reason] == nil {
				reasons = append(reasons, reason)
			}
			layersByReason[reason] = append(layersByReason[reason], s.label)
		}
		if len(rejected) > 0 && len(rejected)+len(timedOut) == len(slots) {
			return firstErr
		}
		return nil
	})
	failures := len(rejected) + len(timedOut)
	if failures == 0 {
		return dispatchedAt, "", bad
	}
	if len(rejected) == 0 {
		return dispatchedAt, fmt.Sprintf("Resolume did not answer in time for layer %s, so %s may not have reached it.",
			strings.Join(timedOut, ", "), strings.ToLower(what[:1])+what[1:]), nil
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%s failed on %d of %d layers.", what, failures, len(slots))
	for _, reason := range reasons {
		fmt.Fprintf(&text, " Layer %s: %s", strings.Join(layersByReason[reason], ", "), reason)
	}
	if failures < len(slots) {
		text.WriteString(" The other layers were sent.")
	}
	text.WriteString(" Check Arena, then retry.")
	out := failedOutcome(name, dispatchedAt, text.String())
	return dispatchedAt, "", &out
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

// confirmSlots polls until every slot is satisfied by reads made after the
// send, and records the layers for recovery when it is. deadline counts from
// the end of the sends, which can themselves take most of a write budget.
func (d *ActionDispatcher) confirmSlots(ctx context.Context, w dispatchWindow, name ActionName, dispatchedAt time.Time, deadline time.Duration, slots []groupSlot, unanswered, done string) ActionOutcome {
	deadline += d.now().Sub(dispatchedAt).Round(100 * time.Millisecond)
	outcome := d.pollUntilConfirmedOrDeadline(ctx, w, name, dispatchedAt, deadline, func(s confirmScope) (bool, time.Time, string) {
		var latest time.Time
		for _, slot := range slots {
			if s.expired() {
				return false, time.Time{}, fmt.Sprintf("checking the layers did not finish in time. It stopped at layer %s.", slot.label)
			}
			clip, layer, at, err := d.readSlot(s.ctx, slot)
			if err != nil {
				return false, time.Time{}, fmt.Sprintf("checking layer %s failed: %s", slot.label, ClassifyError(err))
			}
			if !evidenceIsPostDispatch(at, dispatchedAt) {
				return false, time.Time{}, "this has not been checked again since the command was sent"
			}
			if !slot.satisfied(clip, layer) {
				if slot.clipID == nil {
					return false, time.Time{}, fmt.Sprintf("layer %s is not reported clear yet", slot.label)
				}
				return false, time.Time{}, fmt.Sprintf("layer %s does not report its clip in this column as playing yet", slot.label)
			}
			if now := d.now(); now.After(latest) {
				latest = now
			}
		}
		return true, latest, fmt.Sprintf("%s (confirmed %s)", done, latest.Format(time.RFC3339))
	})
	if outcome.State == ActionConfirmed {
		d.collector.recoverySetSlots(slots, outcome.ConfirmedAt)
	} else if unanswered != "" {
		outcome.Reason = unanswered + " Last check: " + outcome.Reason
	}
	return outcome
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

// alreadySatisfiedReason explains a result that was true before the send.
func alreadySatisfiedReason(unanswered string) string {
	if unanswered != "" {
		return unanswered + " The layers already looked this way before it was sent."
	}
	return "The command was sent but its result could not be confirmed."
}

// --- launchGroupColumn --------------------------------------------------

func (d *ActionDispatcher) dispatchLaunchGroupColumn(ctx context.Context, w dispatchWindow, params ActionParams) ActionOutcome {
	name := ActionLaunchGroupColumn

	if reason, refuse := d.identityGate(name, d.collector.LastSurveySnapshot()); refuse {
		return refusedOutcome(name, reason)
	}
	tc, err := d.collector.compositionStore.Current()
	if err != nil {
		return refusedOutcome(name, "no composition has been uploaded to this coordinator yet")
	}
	number, ok := groupNumber(tc, params.GroupID)
	if !ok {
		return refusedOutcome(name, "This layer group is not in the uploaded composition, so nothing was sent. Upload the composition again.")
	}
	column, ok := tc.ColumnByID(params.ColumnID)
	if !ok {
		return refusedOutcome(name, "This column is not in the uploaded composition, so nothing was sent. Upload the composition again.")
	}

	baseline := w.beginBaseline(ctx)
	defer baseline.close()

	if refusal := d.columnDeckRefusal(baseline, tc, column.DeckID); refusal != "" {
		return refusedOutcome(name, refusal)
	}

	var live liveGroup
	if !baseline.read(func(bctx context.Context) (err error) {
		live, err = d.collector.client.liveGroup(bctx, params.GroupID)
		return
	}) {
		return refusedOutcome(name, baseline.notSentReason(fmt.Sprintf("Layer group %d", number)))
	}
	members, match := uploadedMembers(tc, params.GroupID, live)
	switch {
	case !match:
		return refusedOutcome(name, fmt.Sprintf("The layers in layer group %d are different in Arena from the uploaded composition, so nothing was sent. Upload the composition again.", number))
	case len(members) == 0:
		return refusedOutcome(name, fmt.Sprintf("Layer group %d has no layers, so nothing was sent. Add layers to it in Arena and upload the composition again, or choose another group.", number))
	}

	var slots []groupSlot
	var layers []Layer
	var ignored []string
	alreadySatisfied := true
	for _, m := range members {
		var layer launchLayer
		if !baseline.read(func(bctx context.Context) (err error) {
			layer, err = d.collector.client.launchLayer(bctx, m.ID)
			return
		}) {
			return refusedOutcome(name, baseline.notSentReason("Layer "+quotedLayerLabel(m)))
		}
		slot, skip, refusal := planSlot(tc, column, m, layer)
		if refusal != "" {
			return refusedOutcome(name, refusal)
		}
		if skip {
			ignored = append(ignored, slot.label)
			continue
		}
		var clip Clip
		if slot.clipID != nil && !baseline.read(func(bctx context.Context) (err error) { clip, _, err = d.readClip(bctx, *slot.clipID); return }) {
			return refusedOutcome(name, baseline.notSentReason("The clip on layer "+slot.label))
		}
		slots = append(slots, slot)
		layers = append(layers, layer.Layer)
		alreadySatisfied = alreadySatisfied && slot.satisfied(clip, layer.Layer)
	}
	if len(slots) == 0 {
		return refusedOutcome(name, fmt.Sprintf(
			"Every layer in layer group %d is set to ignore column triggers here, so nothing was sent. Turn that setting off in Arena, or launch the clips one at a time.", number))
	}
	// The slots just read belong to whichever deck was selected at the time.
	if refusal := d.columnDeckRefusal(baseline, tc, column.DeckID); refusal != "" {
		return refusedOutcome(name, refusal)
	}

	dispatchedAt, unanswered, bad := d.writeSlots(ctx, w, name, "The group column launch", slots, alreadySatisfied)
	if bad != nil {
		return *bad
	}
	if alreadySatisfied {
		return unconfirmableOutcome(name, dispatchedAt, alreadySatisfiedReason(unanswered))
	}

	done := fmt.Sprintf("every launched layer in layer group %d shows this column", number)
	if len(ignored) > 0 {
		done += fmt.Sprintf("; left alone because column triggers are ignored there: %s", strings.Join(ignored, ", "))
	}
	return d.confirmSlots(ctx, w, name, dispatchedAt, max(DefaultActionConfirmDeadline, slotsClearDeadline(slots, layers)), slots, unanswered, done)
}

// columnDeckRefusal refuses unless the column's deck is selected: clip ids
// resolve only then, and selecting it here would affect more than this group.
func (d *ActionDispatcher) columnDeckRefusal(baseline *baselineReader, tc *TrackedComposition, deckID ObjectID) string {
	label, _ := deckLabelForID(tc, deckID)
	var deck Deck
	if !baseline.read(func(bctx context.Context) (err error) { deck, _, err = d.readDeck(bctx, deckID); return }) {
		return baseline.notSentReason(fmt.Sprintf("Deck %q", label))
	}
	selected, ok := deck.Selected.Bool()
	if !ok {
		return fmt.Sprintf("ShowMesh could not tell whether deck %q is selected, so nothing was sent. Retry.", label)
	}
	if !selected {
		return fmt.Sprintf("This column is on deck %q, which is not selected, so nothing was sent. Select that deck, then retry.", label)
	}
	return ""
}

// --- clearGroup ---------------------------------------------------------

// writeGroupClear clears the group with one request. missing means this Arena
// does not have that route, so nothing was cleared. Otherwise the recovery
// record of the affected layers is dropped, and unanswered and bad are as in
// [ActionDispatcher.writeSlots].
func (d *ActionDispatcher) writeGroupClear(ctx context.Context, w dispatchWindow, name ActionName, groupID ObjectID, affected []groupSlot, alreadySatisfied bool) (dispatchedAt time.Time, unanswered string, missing bool, bad *ActionOutcome) {
	var err error
	dispatchedAt, bad = d.writePhase(ctx, w, name, "The layer group clear", func(c context.Context) error {
		err = d.collector.client.clearLayerGroup(c, groupID)
		if isRouteMissing(err) {
			return err
		}
		d.collector.recoveryForgetSlots(affected, alreadySatisfied, d.now())
		if isTimeout(err) {
			return nil
		}
		return err
	})
	switch {
	case err == nil:
		return dispatchedAt, "", false, bad
	case isRouteMissing(err):
		return dispatchedAt, "", true, nil
	case isTimeout(err):
		return dispatchedAt, "Resolume did not answer in time, so the layer group clear may not have reached it.", false, nil
	}
	out := failedOutcome(name, dispatchedAt, "The layer group clear failed. "+withAdvice(ClassifyError(err)))
	return dispatchedAt, "", false, &out
}

func (d *ActionDispatcher) dispatchClearGroup(ctx context.Context, w dispatchWindow, params ActionParams) ActionOutcome {
	name := ActionClearGroup

	if reason, refuse := d.identityGate(name, d.collector.LastSurveySnapshot()); refuse {
		return refusedOutcome(name, reason)
	}
	tc, err := d.collector.compositionStore.Current()
	if err != nil {
		return refusedOutcome(name, "no composition has been uploaded to this coordinator yet")
	}
	number, ok := groupNumber(tc, params.GroupID)
	if !ok {
		return refusedOutcome(name, "This layer group is not in the uploaded composition, so nothing was sent. Upload the composition again.")
	}

	baseline := w.beginBaseline(ctx)
	defer baseline.close()

	// These reads only decide what can be confirmed. A failure never stops the
	// clear, because this is a stop action.
	var live liveGroup
	baseline.read(func(bctx context.Context) (err error) {
		live, err = d.collector.client.liveGroup(bctx, params.GroupID)
		return
	})
	slots, membersKnown := clearSlots(tc, live)
	if membersKnown && len(slots) == 0 {
		return refusedOutcome(name, fmt.Sprintf("Layer group %d has no layers in Arena, so there was nothing to clear. Check that this is the right group.", number))
	}

	layers := make([]Layer, len(slots))
	alreadySatisfied := membersKnown
	for i, s := range slots {
		if !baseline.read(func(bctx context.Context) (err error) { layers[i], _, err = d.readLayer(bctx, s.layerID); return }) {
			alreadySatisfied = false
			break
		}
		alreadySatisfied = alreadySatisfied && layerActiveClipAbsent(layers[i])
	}

	affected := slots
	if !membersKnown {
		// Any layer may have been in the group, so recovery trusts none of them.
		for _, l := range tc.Layers() {
			affected = append(affected, groupSlot{layerID: l.ID})
		}
	}
	dispatchedAt, unanswered, missing, bad := d.writeGroupClear(ctx, w, name, params.GroupID, affected, alreadySatisfied)
	if missing {
		if !membersKnown {
			return failedOutcome(name, dispatchedAt, fmt.Sprintf(
				"Layer group %d was not cleared, because this Arena could not clear it as a group and its layers could not be read. Clear the layers one at a time.", number))
		}
		dispatchedAt, unanswered, bad = d.writeSlots(ctx, w, name, "The layer group clear", slots, alreadySatisfied)
	}
	if bad != nil {
		return *bad
	}
	if !membersKnown || baseline.failure() != "" {
		return unconfirmableOutcome(name, dispatchedAt, strings.TrimSpace(
			"The layer group clear was sent. It could not be confirmed because the layers could not be read first. Check Arena. "+unanswered))
	}
	if alreadySatisfied {
		return unconfirmableOutcome(name, dispatchedAt, alreadySatisfiedReason(unanswered))
	}
	return d.confirmSlots(ctx, w, name, dispatchedAt, slotsClearDeadline(slots, layers), slots, unanswered,
		fmt.Sprintf("every layer in layer group %d reports no active clip", number))
}
