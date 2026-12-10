package gstengine

import "errors"

// ErrCloseIncomplete is what [Engine.Close] returns when its teardown timed
// out, so the output device may still be held by the old pipeline.
var ErrCloseIncomplete = errors.New("gstengine: Close's teardown did not fully complete before its timeout; some elements or the output device itself may still be live")
