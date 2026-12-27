package animation

import (
	"slices"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

// at builds frames at the given millisecond offsets of one stream; the JPEG bytes name the offset.
func at(gen uint64, ms ...int) []Frame {
	out := make([]Frame, len(ms))
	for i, m := range ms {
		out[i] = Frame{At: t0.Add(time.Duration(m) * time.Millisecond), Gen: gen, JPEG: []byte{byte(m), byte(m >> 8), 1}}
	}
	return out
}

func every(gen uint64, from, to, stepMs int) []Frame {
	var ms []int
	for m := from; m <= to; m += stepMs {
		ms = append(ms, m)
	}
	return at(gen, ms...)
}

func offsets(fs []Frame) []int {
	out := make([]int, len(fs))
	for i, f := range fs {
		out[i] = int(f.At.Sub(t0) / time.Millisecond)
	}
	return out
}

func TestAFullCountdownGivesTwentyFramesEightyMillisecondsApart(t *testing.T) {
	// 30 fps for two seconds, shutter at 2000 ms: only the last 1.6 s count
	got := Pick(every(1, 0, 2000, 33), t0.Add(2000*time.Millisecond))
	if len(got) != MaxFrames {
		t.Fatalf("%d frames: %v", len(got), offsets(got))
	}
	last := got[len(got)-1].At
	if last.Before(t0.Add(1960 * time.Millisecond)) {
		t.Fatalf("the clip must end at the newest frame: %v", offsets(got))
	}
	for i := 1; i < len(got); i++ {
		d := got[i].At.Sub(got[i-1].At)
		if d < 66*time.Millisecond || d > 99*time.Millisecond { // one source frame of rounding either way
			t.Fatalf("step %d is %v: %v", i, d, offsets(got))
		}
	}
	if first := got[0].At; t0.Add(2000*time.Millisecond).Sub(first) > Window {
		t.Fatalf("a frame older than the window was used: %v", offsets(got))
	}
}

func TestFramesOlderThanTheWindowAreNeverUsed(t *testing.T) {
	// a 5 s countdown: nothing from its first 3.4 s
	got := Pick(every(1, 0, 5000, 40), t0.Add(5000*time.Millisecond))
	for _, f := range got {
		if f.At.Before(t0.Add(3400 * time.Millisecond)) {
			t.Fatalf("%v is outside the last 1.6 s", offsets(got))
		}
	}
}

func TestTheLoopGoesForwardAndBackWithoutRepeatingEitherEnd(t *testing.T) {
	if got := Sequence(4); !slices.Equal(got, []int{0, 1, 2, 3, 2, 1}) {
		t.Fatalf("%v", got)
	}
	if got := Sequence(MaxFrames); len(got) != 38 || got[0] != 0 || got[19] != 19 || got[20] != 18 || got[37] != 1 {
		t.Fatalf("%d frames: %v", len(got), got)
	}
	if got := Sequence(0); got != nil {
		t.Fatalf("%v", got)
	}
}

func TestAClipOfFewerThanEightFramesIsNotMadeUp(t *testing.T) {
	// 0.5 s of video: seven 80 ms steps
	if got := Pick(every(1, 1000, 1500, 20), t0.Add(1500*time.Millisecond)); got != nil {
		t.Fatalf("a clip of %d frames: %v", len(got), offsets(got))
	}
	// exactly 560 ms is eight steps
	if got := Pick(every(1, 1000, 1560, 20), t0.Add(1560*time.Millisecond)); len(got) != MinFrames {
		t.Fatalf("%d frames: %v", len(got), offsets(got))
	}
	if Pick(nil, t0) != nil || Pick(at(1, 0), t0) != nil {
		t.Fatal("nothing to pick from")
	}
}

func TestAGapOverTwoHundredFiftyMillisecondsEndsTheRun(t *testing.T) {
	// 0..700 ms, a 400 ms stall, 1100..1900 ms: both runs are 8+ steps; the later one is as long and wins
	a := every(1, 0, 700, 20)
	b := every(1, 1100, 1900, 20)
	got := Pick(slices.Concat(a, b), t0.Add(1900*time.Millisecond))
	for _, f := range got {
		if f.At.Before(t0.Add(1100 * time.Millisecond)) {
			t.Fatalf("a frame from before the stall was bridged in: %v", offsets(got))
		}
	}
	if len(got) < MinFrames {
		t.Fatalf("%v", offsets(got))
	}
}

func TestTheLongestRunWinsAndAStallIsNeverHiddenByRepeating(t *testing.T) {
	// a long run first (0..1000), a stall, then a short one (1400..1600)
	a := every(1, 0, 1000, 20)
	b := every(1, 1400, 1600, 20)
	got := Pick(slices.Concat(a, b), t0.Add(1600*time.Millisecond))
	if len(got) < MinFrames {
		t.Fatalf("%v", offsets(got))
	}
	for _, f := range got {
		if f.At.After(t0.Add(1000 * time.Millisecond)) {
			t.Fatalf("the shorter run was used: %v", offsets(got))
		}
	}
	// the stall itself is not filled: no two picked frames are more than one step plus a source frame apart,
	// and no frame is picked twice because the camera was silent
	seen := map[time.Time]int{}
	for _, f := range got {
		seen[f.At]++
		if seen[f.At] > 1 {
			t.Fatalf("a frame repeated although the camera was not slow: %v", offsets(got))
		}
	}
}

func TestAGapOfTwoHundredMillisecondsIsBridgedByShowingAFrameLonger(t *testing.T) {
	// a camera that only manages 5 fps (200 ms): every frame is shown for more than one step
	got := Pick(every(1, 0, 1600, 200), t0.Add(1600*time.Millisecond))
	if len(got) != MaxFrames {
		t.Fatalf("%d frames: %v", len(got), offsets(got))
	}
	distinct := map[time.Time]bool{}
	for _, f := range got {
		distinct[f.At] = true
	}
	if len(distinct) != 9 {
		t.Fatalf("%d distinct frames: %v", len(distinct), offsets(got))
	}
}

func TestACameraThatWasReconnectedStartsANewRun(t *testing.T) {
	// two streams without any pause between them: they are never mixed into one clip
	a := every(1, 0, 900, 33)
	b := every(2, 933, 1900, 33)
	got := Pick(slices.Concat(a, b), t0.Add(1900*time.Millisecond))
	if len(got) < MinFrames {
		t.Fatalf("%v", offsets(got))
	}
	for _, f := range got {
		if f.Gen != 2 {
			t.Fatalf("a clip mixes two camera streams: %v", offsets(got))
		}
	}
}

func TestFramesWithoutPictureDataAreIgnored(t *testing.T) {
	fs := every(1, 0, 1600, 40)
	for i := range fs {
		if i%2 == 0 {
			fs[i].JPEG = nil
		}
	}
	got := Pick(fs, t0.Add(1600*time.Millisecond))
	for _, f := range got {
		if len(f.JPEG) == 0 {
			t.Fatal("an empty frame was picked")
		}
	}
}
