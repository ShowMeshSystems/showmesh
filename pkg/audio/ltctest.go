package audio

import (
	"fmt"
	"time"
)

// LTCTestLimit is how long a node sends test timecode before it stops by
// itself: time to walk to the receiving equipment and check its lock, and
// short enough that a forgotten test is gone well before a show.
const LTCTestLimit = 10 * time.Minute

// LTCTestNoOutputReason is the refusal for a node with no timecode channel,
// the same whether the node or the coordinator finds it.
const LTCTestNoOutputReason = "This node has no timecode output. Choose a timecode channel in its audio settings, then try again."

// The params and result keys of the two timecode test operations.
const (
	LTCTestStartTimecode    = "startTimecode"
	LTCTestFrameRate        = "frameRate"
	LTCTestTimeLimitSeconds = "timeLimitSeconds"
)

// LTCStartProblem says why a run cannot start at start and rate, as one line
// an operator reads. It is empty when it can.
func LTCStartProblem(start LTCTimecode, rate LTCFrameRate) string {
	if rate.Validate() != nil {
		return fmt.Sprintf("Frame rate %s is not supported. Use %s, %s, %s or %s.", string(rate),
			LTCFrameRate24, LTCFrameRate25, LTCFrameRate2997, LTCFrameRate30)
	}
	if start.Validate() != nil {
		return fmt.Sprintf("Start time %s is not a valid timecode. Use HH:MM:SS:FF, such as 01:00:00:00.", string(start))
	}
	if _, err := start.FrameCount(rate); err != nil {
		return fmt.Sprintf("Start time %s has a frame number that is too high for frame rate %s. Use a frame from 00 to %02d.", start, rate, rate.Nominal()-1)
	}
	return ""
}
