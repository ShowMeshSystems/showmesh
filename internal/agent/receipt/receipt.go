// Package receipt carries when this node received the command or packet being
// handled, so a stop can win over a start that was received before it.
package receipt

import (
	"context"
	"time"
)

type key struct{}

// With returns ctx carrying at, a reading of this node's own clock.
func With(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, key{}, at)
}

// At is when the work under ctx was received. ok is false for work this node
// began by itself, which no stop blocks.
func At(ctx context.Context) (at time.Time, ok bool) {
	at, ok = ctx.Value(key{}).(time.Time)
	return at, ok
}

// StoppedReason is what an operator reads when a stop won over a start.
const StoppedReason = "The show was stopped before this node started the cue. Start the cue again if it is still wanted."

// WeatherDelayReason is what an operator reads when a weather delay won over
// a start.
const WeatherDelayReason = "A weather delay started before this node started the cue. Start the cue again after the delay if it is still wanted."
