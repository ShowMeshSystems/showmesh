package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	v1 "github.com/showmeshsystems/showmesh/internal/coordinator/api/v1"
	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
	"github.com/showmeshsystems/showmesh/pkg/weatherdelay"
)

// Each rule that refuses a night command is one function here or beside its
// command. The command and withheldCommands both call it, so their texts agree.

// nightRuleReader is what the rules read. *store.Tx satisfies it.
type nightRuleReader interface {
	nightConfigReader
	GetLatestNightReadiness(ctx context.Context, sessionID string) (store.NightReadinessRecord, error)
}

// nightDepsReader is nightRuleReader outside a transaction.
type nightDepsReader struct {
	nightConfigReader
	sessions NightSessionStore
}

func (r nightDepsReader) GetLatestNightReadiness(ctx context.Context, sessionID string) (store.NightReadinessRecord, error) {
	return r.sessions.GetLatestNightReadiness(ctx, sessionID)
}

// nightCommandsHeldByWeatherDelay are the commands that start output (ADR-053 decision 3).
var nightCommandsHeldByWeatherDelay = map[string]bool{
	nightCommandStartPreshow: true,
	nightCommandStartNight:   true,
	nightCommandResumeShow:   true,
}

func nightWeatherDelayRefusal(rec store.WeatherDelayStateRecord) *v1.Problem {
	if !rec.Active {
		return nil
	}
	detail := "A weather delay is active. Press Resume on the weather delay banner to end it."
	if rec.Kind == weatherdelay.KindCancelNight {
		detail = "Tonight's show was cancelled for weather. Clear the cancellation to start a show."
	}
	p := weatherDelayActiveProblem(detail)
	return &p
}

func nightDegradedRefusal(current *store.NightSessionRecord) *v1.Problem {
	if current == nil || !current.Degraded || current.State == nightStateStopped {
		return nil
	}
	p := nightAmbiguousProblem(nightDegradedDetail(current.DegradedReason))
	return &p
}

func nightPrepareSiteStateRefusal(current *store.NightSessionRecord) *v1.Problem {
	if current == nil || current.State != nightStateFadingOut {
		return nil
	}
	p := nightStateRejectedProblem("The night is ending, so the site cannot be prepared yet. Run End session first.")
	return &p
}

func nightStartPreshowStateRefusal(current *store.NightSessionRecord) *v1.Problem {
	if current != nil {
		switch current.State {
		case nightStatePreparing, nightStatePreshow, nightStateTransitionToShow, nightStateLive,
			nightStateTransitionToResting, nightStateRestingIntershow, nightStateEndOfNightResting:
			return nil
		}
	}
	p := nightStateRejectedProblem("Prepare site has not run since the last preshow. Run Prepare site first.")
	return &p
}

func nightStartNightStateRefusal(current *store.NightSessionRecord) *v1.Problem {
	var p v1.Problem
	if current == nil {
		p = nightNotReadyProblem("The night is not prepared. Run Prepare site, Run readiness and Start preshow first.")
		return &p
	}
	switch current.State {
	case nightStatePreshow, nightStateTransitionToShow, nightStateLive, nightStateTransitionToResting, nightStateRestingIntershow:
		return nil
	case nightStateEndOfNightResting:
		p = nightStateRejectedProblem("The night is ending, so no new show starts. Run End session, then Prepare site for the next night.")
	case nightStateFadingOut, nightStateStopped:
		p = nightStateRejectedProblem("This night has closed. Run Prepare site, Run readiness and Start preshow again.")
	default: // preparing
		p = nightNotReadyProblem("The night is not ready to start. Run readiness, then Start preshow.")
	}
	return &p
}

// nightStartNightReadiness returns the readiness result start-night may use, or
// the refusal when there is none it may use.
func (h *handlers) nightStartNightReadiness(ctx context.Context, r nightRuleReader, current store.NightSessionRecord, now time.Time) (store.NightReadinessRecord, *v1.Problem, error) {
	readiness, err := r.GetLatestNightReadiness(ctx, current.ID)
	if errors.Is(err, store.ErrNightReadinessNotFound) {
		p := nightNotReadyProblem(nightReadinessNotRunReason)
		return readiness, &p, nil
	}
	if err != nil {
		return readiness, nil, err
	}
	if readiness.EpochID != current.ID {
		p := nightNotReadyProblem("Readiness ran before the site was last prepared. Run readiness again, then Start night.")
		return readiness, &p, nil
	}
	// A clock stepped backwards makes the age negative. Refusing is the safe answer.
	if age := now.Sub(readiness.CompletedAt); age < 0 || age > h.nightReadinessMaxAge {
		p := nightNotReadyProblem("The readiness result is too old to start on. Run readiness again, then Start night.")
		return readiness, &p, nil
	}
	return readiness, nil, nil
}

// nightStartNightRerunsReadiness reports a result start-night replaces with a
// fresh check of its own instead of refusing.
func (h *handlers) nightStartNightRerunsReadiness(readiness store.NightReadinessRecord, current store.NightSessionRecord, now time.Time) bool {
	age := now.Sub(readiness.CompletedAt)
	return readiness.EpochID == current.ID && age > 0 && age > h.nightReadinessMaxAge
}

func nightStartNightGate(payload config.NightSessionPayload, readiness store.NightReadinessRecord, now time.Time, overrides []nightInterlockOverrideRequest, callerHasOverrideScope bool) nightPhaseInterlockGate {
	var stored []v1.NightReadinessCheck
	_ = json.Unmarshal([]byte(readiness.ChecksJSON), &stored)
	return nightEvaluatePhaseInterlockGate(payload, config.NightInterlockPhaseStartNight, nightDecodeWireChecks(stored), now.Sub(readiness.CompletedAt), overrides, callerHasOverrideScope)
}

func nightFinalShowStateRefusal(current *store.NightSessionRecord) *v1.Problem {
	if current != nil {
		switch current.State {
		case nightStateLive, nightStateRestingIntershow, nightStatePreshow, nightStateTransitionToShow, nightStateTransitionToResting,
			nightStateEndOfNightResting, nightStateFadingOut, nightStateStopped:
			return nil
		}
	}
	p := nightStateRejectedProblem("No night is prepared or running, so there is no final show to request. Run Prepare site.")
	return &p
}

func nightResumeShowRefusal(current *store.NightSessionRecord) *v1.Problem {
	var p v1.Problem
	if current == nil || !nightStopHoldStands(*current) {
		p = nightStateRejectedProblem(nightResumeShowNoHoldDetail)
		return &p
	}
	if degraded := nightDegradedRefusal(current); degraded != nil {
		return degraded
	}
	switch current.State {
	case nightStateRestingIntershow, nightStateTransitionToShow, nightStateLive, nightStateTransitionToResting:
		return nil
	case nightStatePreshow:
		p = nightStateRejectedProblem(nightResumeShowPreshowDetail)
	case nightStateEndOfNightResting:
		p = nightStateRejectedProblem("The last show of the night has played, so there is no show to resume. Run Fade out night or End session.")
	case nightStateFadingOut:
		p = nightStateRejectedProblem("The night is shutting down, so there is no show to resume. Run End session to finish.")
	default:
		p = nightNotReadyProblem("The night has not started yet, so there is no show to resume. Run Start preshow first.")
	}
	return &p
}

// nightFixedGateRefusal is the refusal for a gate no override can open, or nil.
// An overridable check is left out because the override form follows its refusal.
func nightFixedGateRefusal(phase string, gate nightPhaseInterlockGate) *v1.Problem {
	for _, w := range gate.Withheld {
		if w.Rule.OverridePolicy != config.NightInterlockOverridePolicyAuthorizedOperator {
			p := nightInterlockRefusal(phase, gate.Withheld)
			return &p
		}
	}
	return nil
}

// nightRefusableCommands are the commands withheldCommands can name, in the
// order a night runs them. The commands that end a night never refuse by state.
var nightRefusableCommands = []string{
	nightCommandPrepareSite, nightCommandRunReadiness, nightCommandStartPreshow,
	nightCommandStartNight, nightCommandRequestFinalShow, nightCommandResumeShow,
}

// nightWithheldCommands names each command the coordinator would refuse now for
// rec, the current session. It is advice: every command is checked again on arrival.
func nightWithheldCommands(ctx context.Context, deps Dependencies, rec store.NightSessionRecord, now time.Time, maxAge time.Duration) []v1.NightWithheldCommand {
	h := &handlers{deps: deps, nightReadinessMaxAge: maxAge}
	reader := nightDepsReader{nightConfigReader: deps.Config, sessions: deps.NightSessions}
	var current *store.NightSessionRecord
	if rec.ID != "" {
		current = &rec
	}
	delay, delayErr := deps.WeatherDelay.GetWeatherDelayState(ctx)

	out := []v1.NightWithheldCommand{}
	for _, cmd := range nightRefusableCommands {
		var p *v1.Problem
		var err error
		if nightCommandsHeldByWeatherDelay[cmd] {
			p, err = nightWeatherDelayRefusal(delay), delayErr
		}
		if err == nil && p == nil {
			p, err = h.nightKnownRefusal(ctx, reader, cmd, current, now)
		}
		if err != nil {
			slog.Default().Warn("night session: could not read whether a command would be refused", "session", rec.ID, "command", cmd, "error", err)
			continue
		}
		if p != nil {
			out = append(out, v1.NightWithheldCommand{Command: cmd, WithheldReason: p.Detail})
		}
	}
	return out
}

// nightKnownRefusal applies cmd's rules in the order the command applies them,
// leaving out the weather delay and every rule that needs a live signal.
func (h *handlers) nightKnownRefusal(ctx context.Context, r nightRuleReader, cmd string, current *store.NightSessionRecord, now time.Time) (*v1.Problem, error) {
	switch cmd {
	case nightCommandRequestFinalShow:
		return nightFinalShowStateRefusal(current), nil
	case nightCommandResumeShow:
		return nightResumeShowRefusal(current), nil
	case nightCommandRunReadiness:
		return nightValidateReadinessEpoch(current, current != nil), nil
	}

	if p := nightDegradedRefusal(current); p != nil {
		return p, nil
	}
	switch cmd {
	case nightCommandPrepareSite:
		if current != nil && current.State != nightStateStopped {
			return nightPrepareSiteStateRefusal(current), nil
		}
		if _, _, p, err := resolveActiveNightSessionConfig(ctx, r); err != nil || p != nil {
			return p, err
		}
		return nightNewNightShowRefusal(ctx, r)

	case nightCommandStartPreshow:
		if p := nightStartPreshowStateRefusal(current); p != nil || current.State != nightStatePreparing {
			return p, nil
		}
		if p, err := h.nightPinnedShowRefusal(ctx, r, *current); err != nil || p != nil {
			return p, err
		}
		gate, err := h.nightStoredPhaseGate(ctx, r, now, *current, config.NightInterlockPhaseStartPreshow, nil, false)
		if err != nil {
			return nil, err
		}
		return nightFixedGateRefusal(config.NightInterlockPhaseStartPreshow, gate), nil

	case nightCommandStartNight:
		if p := nightStartNightStateRefusal(current); p != nil || current.State != nightStatePreshow {
			return p, nil
		}
		if p, err := h.nightPinnedShowRefusal(ctx, r, *current); err != nil || p != nil {
			return p, err
		}
		readiness, p, err := h.nightStartNightReadiness(ctx, r, *current, now)
		if err != nil || h.nightStartNightRerunsReadiness(readiness, *current, now) {
			return nil, err
		}
		if p != nil {
			return p, nil
		}
		payload, err := h.getPinnedNightSessionPayloadTx(ctx, r, *current)
		if err != nil {
			return nil, err
		}
		return nightFixedGateRefusal(config.NightInterlockPhaseStartNight, nightStartNightGate(payload, readiness, now, nil, false)), nil
	}
	return nil, nil
}

// nightIsCurrentSession reports whether id is the current session. A failed read
// counts as no, so a past session never carries reasons.
func (h *handlers) nightIsCurrentSession(ctx context.Context, id string) bool {
	cur, ok, err := h.deps.NightSessions.GetCurrentNightSession(ctx)
	if err != nil {
		h.logWarn("night session: could not read the current session", "error", err)
		return false
	}
	return ok && cur.ID == id
}
