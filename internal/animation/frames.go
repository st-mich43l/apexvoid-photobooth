package animation

import (
	"sort"
	"time"
)

// What a clip is made of. These are decisions of the product, not tuning knobs.
const (
	// Window is how much of the countdown is kept: its last 1.6 seconds.
	Window = 1600 * time.Millisecond
	// Step is the time between two frames of the GIF.
	Step = 80 * time.Millisecond
	// MaxFrames is the most frames played forward (20 × 80 ms = 1.52 s).
	MaxFrames = 20
	// MinFrames is the fewest frames a clip may have. Below it there is no GIF; frames are never padded or invented.
	MinFrames = 8
	// MaxGap is the longest gap between two camera frames that is bridged by showing a frame for longer.
	// A longer gap ends a run: it is never hidden.
	MaxGap = 250 * time.Millisecond
	// MinSpacing thins what is kept while recording: a 60 fps webcam does not need three frames per 80 ms step.
	MinSpacing = 40 * time.Millisecond
)

// Frame is one live-view JPEG of the camera, exactly as the camera delivered it.
type Frame struct {
	At   time.Time
	Gen  uint64 // the camera stream it came from
	JPEG []byte
}

// Pick chooses the frames of a clip from the frames recorded during one countdown.
//
// Only frames of the last Window before end count. They are split into runs at
// every gap longer than MaxGap and at every change of camera stream (a
// reconnected camera); the longest run is used. Its frames are resampled to one
// every Step by timestamp, the last one being the run's last frame, at most
// MaxFrames of them. A frame may be shown twice in a row when the camera was
// slower than the steps (never across a gap). Fewer than MinFrames, no clip.
func Pick(frames []Frame, end time.Time) []Frame {
	in := make([]Frame, 0, len(frames))
	for _, f := range frames {
		if len(f.JPEG) > 0 && !f.At.After(end) && end.Sub(f.At) <= Window {
			in = append(in, f)
		}
	}
	sort.SliceStable(in, func(i, j int) bool { return in[i].At.Before(in[j].At) })
	if len(in) == 0 {
		return nil
	}
	best, from := runOf(in, 0), 0
	for i := best; i < len(in); {
		j := runOf(in, i)
		// the later run wins a tie: it is closer to the photograph
		if in[j-1].At.Sub(in[i].At) >= in[best-1].At.Sub(in[from].At) {
			best, from = j, i
		}
		i = j
	}
	run := in[from:best]
	last := run[len(run)-1].At
	n := min(MaxFrames, int(last.Sub(run[0].At)/Step)+1)
	if n < MinFrames {
		return nil
	}
	out := make([]Frame, 0, n)
	k := 0
	for i := 0; i < n; i++ {
		target := last.Add(-time.Duration(n-1-i) * Step)
		for k+1 < len(run) && absDur(run[k+1].At.Sub(target)) <= absDur(run[k].At.Sub(target)) {
			k++
		}
		out = append(out, run[k])
	}
	return out
}

// runOf returns the end (exclusive) of the run that starts at from.
func runOf(f []Frame, from int) int {
	i := from + 1
	for i < len(f) && f[i].Gen == f[i-1].Gen && f[i].At.Sub(f[i-1].At) <= MaxGap {
		i++
	}
	return i
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// Sequence is the order in which the picked frames are shown: forward, then
// backward without repeating either end frame (a b c d → a b c d c b), so the
// loop has no stall where it turns.
func Sequence(n int) []int {
	if n <= 0 {
		return nil
	}
	out := make([]int, 0, 2*n-2+1)
	for i := 0; i < n; i++ {
		out = append(out, i)
	}
	for i := n - 2; i >= 1; i-- {
		out = append(out, i)
	}
	return out
}
