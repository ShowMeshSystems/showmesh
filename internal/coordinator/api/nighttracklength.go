package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/showmeshsystems/showmesh/internal/coordinator/assetsync"
	"github.com/showmeshsystems/showmesh/internal/coordinator/broker"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	pkgaudio "github.com/showmeshsystems/showmesh/pkg/audio"
	"github.com/showmeshsystems/showmesh/pkg/mqttproto"
)

const nightTrackLengthCheckPrefix = "resting:background-audio-track-length:"

const (
	// nightTrackLengthWait is how long one readiness pass waits for all
	// nodes together. showmeshctl's readiness timeout must exceed it.
	nightTrackLengthWait = 4 * time.Second

	// nightTrackLengthCollect is how long a late answer is still accepted,
	// for the next readiness pass to use.
	nightTrackLengthCollect = 90 * time.Second

	nightTrackLengthAnswerMaxAge = 12 * time.Hour

	// nightTrackLengthLateMaxAge is how long Run readiness accepts a late
	// answer, other than a known length, before it asks the node again.
	nightTrackLengthLateMaxAge = 5 * time.Minute

	// nightTrackLengthAskMaxAge bounds how long an unanswered question is
	// repeated under its own command id, which the node runs only once.
	nightTrackLengthAskMaxAge = 10 * time.Minute
)

// nightTrackLengthSource says whether a readiness pass may ask the nodes.
type nightTrackLengthSource bool

const (
	nightTrackLengthAsk nightTrackLengthSource = true

	// nightTrackLengthReuse sends nothing and waits for nothing, so Start
	// night is never delayed by a node reading files.
	nightTrackLengthReuse nightTrackLengthSource = false
)

type nightTrackLengthVerdict int

const (
	nightTrackLengthNoAnswer nightTrackLengthVerdict = iota
	nightTrackLengthKnown
	nightTrackLengthUnreadable
	nightTrackLengthNotHeld
	nightTrackLengthNotPlayable
	nightTrackLengthNoTools
	nightTrackLengthNotSupported
)

// nightTrackFile is one audio file exactly as a node holds it.
type nightTrackFile struct {
	assetID, contentHash, filename string
	sizeBytes                      int64
}

type nightTrackLengthKey struct{ nodeID, contentHash, filename string }

type nightTrackLengthAnswer struct {
	verdict nightTrackLengthVerdict
	at      time.Time
	// used is set once a readiness result has shown this answer.
	used bool
}

type nightTrackLengthQuestion struct {
	commandID, files string
	at               time.Time
}

// nightTrackLengths holds what each node last said about each file. It is in
// memory only: a restart asks again on the next Run readiness.
type nightTrackLengths struct {
	mu      sync.Mutex
	answers map[nightTrackLengthKey]nightTrackLengthAnswer
	asked   map[string]nightTrackLengthQuestion
	// wait replaces nightTrackLengthWait in tests.
	wait time.Duration
}

func (f nightTrackFile) key(nodeID string) nightTrackLengthKey {
	return nightTrackLengthKey{nodeID: nodeID, contentHash: f.contentHash, filename: f.filename}
}

// toAsk returns the files that need a new answer from nodeID, and forgets what
// it held for them. A known length stands, and so does a recent late answer no
// result has shown yet. Anything else is asked again, so a repair is seen.
func (l *nightTrackLengths) toAsk(now time.Time, nodeID string, files []nightTrackFile) []nightTrackFile {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, answer := range l.answers {
		if now.Sub(answer.at) > nightTrackLengthAnswerMaxAge {
			delete(l.answers, key)
		}
	}
	var ask []nightTrackFile
	for _, f := range files {
		answer, held := l.answers[f.key(nodeID)]
		late := !answer.used && now.Sub(answer.at) <= nightTrackLengthLateMaxAge
		if held && (answer.verdict == nightTrackLengthKnown || late) {
			continue
		}
		delete(l.answers, f.key(nodeID))
		ask = append(ask, f)
	}
	return ask
}

// commandFor returns the command id to ask nodeID about files under. An
// unanswered question keeps its id, so a node still reading does not start over.
func (l *nightTrackLengths) commandFor(now time.Time, nodeID string, files []nightTrackFile) string {
	signature := ""
	for _, f := range files {
		signature += f.contentHash + "|" + f.filename + "\n"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if q, ok := l.asked[nodeID]; ok && q.files == signature && now.Sub(q.at) <= nightTrackLengthAskMaxAge {
		return q.commandID
	}
	if l.asked == nil {
		l.asked = map[string]nightTrackLengthQuestion{}
	}
	q := nightTrackLengthQuestion{commandID: uuid.NewString(), files: signature, at: now}
	l.asked[nodeID] = q
	return q.commandID
}

func (l *nightTrackLengths) record(now time.Time, nodeID, commandID string, files []nightTrackFile, verdicts []nightTrackLengthVerdict) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.asked[nodeID].commandID != commandID {
		return
	}
	delete(l.asked, nodeID)
	if l.answers == nil {
		l.answers = map[nightTrackLengthKey]nightTrackLengthAnswer{}
	}
	for i, f := range files {
		if verdicts[i] != nightTrackLengthNoAnswer {
			l.answers[f.key(nodeID)] = nightTrackLengthAnswer{verdict: verdicts[i], at: now}
		}
	}
}

func (l *nightTrackLengths) use(now time.Time, nodeID string, f nightTrackFile) nightTrackLengthVerdict {
	l.mu.Lock()
	defer l.mu.Unlock()
	answer, ok := l.answers[f.key(nodeID)]
	if !ok || now.Sub(answer.at) > nightTrackLengthAnswerMaxAge {
		return nightTrackLengthNoAnswer
	}
	answer.used = true
	l.answers[f.key(nodeID)] = answer
	return answer.verdict
}

// nightCheckBackgroundAudioTrackLengths warns about each node that cannot play
// a track or read its length. It never fails readiness. It must run
// outside any store transaction, because it can wait for nodes.
func (h *handlers) nightCheckBackgroundAudioTrackLengths(ctx context.Context, show string, ba *config.NightSessionBackgroundAudio, nodeIDs, showAudioNodes []string, source nightTrackLengthSource) []nightReadinessCheck {
	if h.deps.AssetManifests == nil {
		return nil
	}
	files := make(map[string][]nightTrackFile, len(nodeIDs))
	unread := make(map[string]error)
	for _, nodeID := range nodeIDs {
		items := ba.ResolvedPlaybackItemsFor(nodeID, showAudioNodes)
		if len(items) < 2 {
			continue
		}
		nodeFiles, err := h.nightTrackFilesFor(ctx, show, nodeID, nodeIDs, items)
		if err != nil {
			unread[nodeID] = err
			continue
		}
		files[nodeID] = nodeFiles
	}
	if source == nightTrackLengthAsk {
		h.nightAskTrackLengths(ctx, files)
	}

	var checks []nightReadinessCheck
	for _, nodeID := range nodeIDs {
		if err, ok := unread[nodeID]; ok {
			checks = append(checks, nightReadinessCheck{
				name: nightTrackLengthCheckPrefix + nodeID, health: nightCheckStateNotVerifiable, cause: err,
				reason: fmt.Sprintf("The coordinator could not read which tracks node %s plays. Run readiness again.", nodeID),
			})
			continue
		}
		if len(files[nodeID]) > 0 {
			checks = append(checks, h.nightTrackLengthCheck(nodeID, files[nodeID]))
		}
	}
	return checks
}

// nightTrackFilesFor lists the files nodeID holds for items, each once. An item
// with no upload is left out, because the file checks report it.
func (h *handlers) nightTrackFilesFor(ctx context.Context, show, nodeID string, targets []string, items []config.NightSessionBackgroundAudioItem) ([]nightTrackFile, error) {
	var files []nightTrackFile
	seen := map[nightTrackLengthKey]bool{}
	for _, item := range items {
		rec, ok, err := assetsync.BedAudioCopyFor(ctx, h.deps.Assets, show, item.Asset.Sequence, nodeID, targets)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		media, err := assetsync.ResolveAudioMedia(ctx, h.deps.AssetManifests, rec.ID, rec.ContentHash, rec.RuntimeFilename, rec.SizeBytes)
		if err != nil {
			return nil, err
		}
		f := nightTrackFile{assetID: rec.ID, contentHash: media.ContentHash, filename: media.Filename, sizeBytes: media.SizeBytes}
		if !seen[f.key(nodeID)] {
			seen[f.key(nodeID)] = true
			files = append(files, f)
		}
	}
	return files, nil
}

func (h *handlers) nightTrackLengthCheck(nodeID string, files []nightTrackFile) nightReadinessCheck {
	var warnings, unchecked []string
	now := h.now()
	for _, f := range files {
		switch h.nightTrackLengths.use(now, nodeID, f) {
		case nightTrackLengthKnown:
		case nightTrackLengthUnreadable:
			warnings = append(warnings, fmt.Sprintf(
				"Node %s cannot read the length of %s. Upload the file again as a 16-bit WAV.", nodeID, f.filename))
		case nightTrackLengthNotHeld:
			unchecked = append(unchecked, fmt.Sprintf(
				"Track lengths on node %s could not all be checked, because its files are not in sync.", nodeID))
		case nightTrackLengthNotPlayable:
			warnings = append(warnings, fmt.Sprintf(
				"Node %s cannot play %s. Upload the file again as a 16-bit WAV.", nodeID, f.filename))
		case nightTrackLengthNoTools:
			unchecked = append(unchecked, fmt.Sprintf(
				"Track lengths on node %s could not be checked without GStreamer. Install GStreamer on the node.", nodeID))
		case nightTrackLengthNotSupported:
			unchecked = append(unchecked, fmt.Sprintf(
				"Track lengths could not be checked, because node %s is too old. Update ShowMesh on the node.", nodeID))
		default:
			unchecked = append(unchecked, fmt.Sprintf(
				"Node %s has not finished reading its tracks. Wait a minute, then run readiness again, and check the node if this repeats.", nodeID))
		}
	}
	check := nightReadinessCheck{name: nightTrackLengthCheckPrefix + nodeID, health: nightHealthHealthy()}
	switch {
	case len(warnings) > 0:
		check.health = nightHealthDegraded()
	case len(unchecked) > 0:
		check.health = nightCheckStateNotVerifiable
	}
	check.reasons = append(warnings, nightUnique(unchecked)...)
	return check
}

// nightAskTrackLengths asks every node at the same time and returns when all
// have answered or the one shared wait is over. Later answers are still kept.
func (h *handlers) nightAskTrackLengths(ctx context.Context, files map[string][]nightTrackFile) {
	now := h.now()
	bgCtx := context.WithoutCancel(ctx)
	var pending sync.WaitGroup
	for nodeID, nodeFiles := range files {
		ask := h.nightTrackLengths.toAsk(now, nodeID, nodeFiles)
		if len(ask) == 0 {
			continue
		}
		commandID := h.nightTrackLengths.commandFor(now, nodeID, ask)
		pending.Add(1)
		go func() {
			defer pending.Done()
			verdicts, err := h.nightSendTrackLengthProbe(bgCtx, now, nodeID, commandID, ask)
			if err != nil {
				h.logWarn("night readiness: a node did not report its track lengths", "nodeId", nodeID, "error", err)
			}
			if verdicts == nil {
				return
			}
			h.nightTrackLengths.record(h.now(), nodeID, commandID, ask, verdicts)
		}()
	}
	done := make(chan struct{})
	go func() { pending.Wait(); close(done) }()

	wait := h.nightTrackLengths.wait
	if wait == 0 {
		wait = nightTrackLengthWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// nightSendTrackLengthProbe sends one read-only audio.media.probe and returns
// one verdict per file, or nil when the node never answered. It changes
// nothing, so it writes no command record.
func (h *handlers) nightSendTrackLengthProbe(ctx context.Context, now time.Time, nodeID, commandID string, files []nightTrackFile) ([]nightTrackLengthVerdict, error) {
	action := string(pkgaudio.OperationMediaProbe)
	items := make([]any, 0, len(files))
	for i, f := range files {
		item := map[string]any{"index": i, "assetId": f.assetID, "contentHash": f.contentHash, "filename": f.filename}
		if f.sizeBytes > 0 {
			item["sizeBytes"] = f.sizeBytes
		}
		items = append(items, item)
	}
	cmdTopic, err := mqttproto.CmdTopic(nodeID)
	if err != nil {
		return nil, fmt.Errorf("build cmd topic: %w", err)
	}
	resultTopic, err := mqttproto.ResultTopic(nodeID, commandID)
	if err != nil {
		return nil, fmt.Errorf("build result topic: %w", err)
	}
	env, err := mqttproto.NewCmdEnvelope(func() time.Time { return now }, nodeID, mqttproto.CmdPayload{
		CommandID: commandID, IdempotencyKey: commandID, Action: action,
		Target: mqttproto.CmdTarget{Kind: "node", ID: nodeID}, Params: map[string]any{"items": items},
		Issuer:             mqttproto.CmdIssuer{PrincipalID: "night-controller", PrincipalName: "night controller"},
		ConfirmationMethod: "evidence",
	})
	if err != nil {
		return nil, fmt.Errorf("build cmd envelope: %w", err)
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("marshal cmd envelope: %w", err)
	}
	msg, err := h.deps.AudioPublisher.AwaitResponse(ctx, broker.ResponseRequest{
		PublishTopic: cmdTopic, PublishPayload: rawEnv,
		PublishQoS: mqttproto.CmdDeliveryPolicy.QoS, PublishRetain: mqttproto.CmdDeliveryPolicy.Retain,
		ResponseTopic: resultTopic, ResponseQoS: mqttproto.ResultDeliveryPolicy.QoS,
		Deadline: nightTrackLengthCollect,
		Match: func(m broker.Message) bool {
			return audioResultCorrelates(m.Payload, nodeID, commandID, commandID, action)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("await result: %w", err)
	}
	noAnswer := make([]nightTrackLengthVerdict, len(files))
	resultEnv, err := mqttproto.DecodeEnvelope(msg.Payload)
	if err != nil {
		return noAnswer, fmt.Errorf("decode result envelope: %w", err)
	}
	res, err := mqttproto.DecodeResultPayload(resultEnv)
	if err != nil {
		return noAnswer, fmt.Errorf("decode result payload: %w", err)
	}
	return nightTrackLengthVerdicts(res, len(files))
}

// nightTrackLengthVerdicts reads a probe result. The state and fault words are
// internal/agent/audio's own, copied because this package never imports it.
func nightTrackLengthVerdicts(res mqttproto.ResultPayload, count int) ([]nightTrackLengthVerdict, error) {
	verdicts := make([]nightTrackLengthVerdict, count)
	if res.Outcome == mqttproto.OutcomeRefused {
		for i := range verdicts {
			verdicts[i] = nightTrackLengthNotSupported
		}
		return verdicts, nil
	}
	if res.Outcome == mqttproto.OutcomeFailed || res.Evidence == nil {
		return verdicts, errors.New("the node could not run the probe: " + res.Reason)
	}
	raw, err := json.Marshal(res.Evidence.Value)
	if err != nil {
		return verdicts, fmt.Errorf("encode probe evidence: %w", err)
	}
	var report struct {
		Items []struct {
			Index         int    `json:"index"`
			State         string `json:"state"`
			Fault         string `json:"fault"`
			DurationKnown bool   `json:"durationKnown"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		return verdicts, fmt.Errorf("decode probe evidence: %w", err)
	}
	for _, it := range report.Items {
		if it.Index < 0 || it.Index >= count {
			continue
		}
		switch {
		case it.State == "ready" && it.DurationKnown:
			verdicts[it.Index] = nightTrackLengthKnown
		case it.State == "ready", it.Fault == "duration_unknown":
			verdicts[it.Index] = nightTrackLengthUnreadable
		case it.Fault == "missing", it.Fault == "hash_mismatch":
			verdicts[it.Index] = nightTrackLengthNotHeld
		case it.State == "fault":
			verdicts[it.Index] = nightTrackLengthNotPlayable
		case it.State == "unknown":
			verdicts[it.Index] = nightTrackLengthNoTools
		}
	}
	return verdicts, nil
}
