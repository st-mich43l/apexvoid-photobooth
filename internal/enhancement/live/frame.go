// Package live grades a camera's preview frames in real time (PE-5.1).
//
// It makes a display derivative only. It reads the JPEG a camera published,
// never modifies those bytes, and produces its own. Captured photographs do not
// pass through here: they keep going through the still-photo pipeline.
//
// The rule of the package is that a late frame is worth nothing. One frame may
// wait to be processed and a newer one replaces it; results that belong to an
// older camera stream or an older look are thrown away; a subscriber that is
// slow misses frames instead of queueing them.
//
// See docs/PE5_LIVE_ENHANCEMENT.md.
package live

import (
	"context"
	"time"
)

// Frame is one JPEG preview frame as the camera delivered it.
type Frame struct {
	Seq  uint64
	At   time.Time // when the camera delivered it
	JPEG []byte    // read only
}

// Source is the camera stream, without the engine knowing about cameras.
type Source interface {
	// Generation identifies the current camera stream. changed is closed when a
	// different stream replaces it (another camera, a reconnect, live view
	// restarted or stopped).
	Generation() (generation uint64, changed <-chan struct{})
	// Wait blocks for a frame of the current stream with Seq above after.
	Wait(ctx context.Context, after uint64) (Frame, error)
}

// Output is one frame to show.
type Output struct {
	ID          uint64 // grows with every published frame
	Generation  uint64 // camera stream the frame came from
	Revision    uint64 // look it was made with
	Source      uint64 // Seq of the camera frame
	CapturedAt  time.Time
	ProcessedAt time.Time
	JPEG        []byte // read only
	Raw         bool   // the camera's own frame, unprocessed
	// Faces describes this very frame; nil unless facial analysis was asked for.
	Faces *Faces
}
