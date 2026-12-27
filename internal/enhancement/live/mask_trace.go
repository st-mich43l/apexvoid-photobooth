package live

import (
	"math"
	"sync"
	"time"
)

// maskTrace records what happens to the masks of the live retouch: how each mask
// came to be (the time it took to be usable), and for every frame and face why its
// retouch was used or refused, with how far each guard's measure was from its limit.
// It exists for the evaluation tests (PE-5.5). The product never makes one: every
// method does nothing on a nil *maskTrace, and nothing here changes a decision.
type maskTrace struct {
	mu      sync.Mutex
	trials  map[trialKey]trial
	seen    map[int]sighted
	verdict []verdict
	masks   []maskEvent
}

type trialKey struct {
	track int
	at    time.Time
}

// trial is how the guards' measures stood for one face in one frame, whether or
// not any of them was over its limit.
type trial struct {
	age      time.Duration // of the mask: since the frame it was computed from
	shift    float64       // centre moved since the mask, of the face's size (limit 0.8)
	scale    float64       // size now / size then (limit 1.25 either way)
	like     float64       // likeness to the segmented face (least 0.6)
	tilt     float64       // degrees turned since the mask (limit 8)
	roll     float64       // degrees of the eye line since the mask, or -1 (limit 12)
	cells    int           // of 16, no longer like the mask's
	speed    float64       // the face's centre, of its size per second, between two frames
	hasMask  bool
	hasSpeed bool
}

type sighted struct {
	at   time.Time
	c    Point
	size float64
}

// verdict is one face in one frame: why it was refused, or "" when its retouch was used.
type verdict struct {
	seq      uint64
	at       time.Time
	track    int
	why      string
	strength float64
	trial    trial
}

// maskEvent is one mask being made: the request's life from the frame it was taken
// from to the moment the mask could be used.
type maskEvent struct {
	track                                                int
	captured, submitted, began, detected, segStart, done time.Time
	hasAlpha                                             bool
}

// observe measures every tracked face against its mask in the frame at at. The
// caller holds the analysis lock.
func (m *maskTrace) observe(at time.Time, tracks []*track, l MaskLimits) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trials == nil {
		m.trials, m.seen = map[trialKey]trial{}, map[int]sighted{}
	}
	for _, tr := range tracks {
		var x trial
		c, size := tr.box.Center(), tr.box.Size()
		if s, ok := m.seen[tr.id]; ok && at.After(s.at) && size > 0 {
			x.speed, x.hasSpeed = math.Hypot(c.X-s.c.X, c.Y-s.c.Y)/size/at.Sub(s.at).Seconds(), true
		}
		m.seen[tr.id] = sighted{at, c, size}
		if mk := tr.mask; mk != nil && mk.alpha != nil && tr.state == TrackTracked {
			from := mk.face.Center()
			x.hasMask = true
			x.age = max(0, at.Sub(mk.capturedAt))
			x.shift = math.Hypot(c.X-from.X, c.Y-from.Y) / mk.face.Size()
			x.scale = size / mk.face.Size()
			x.like = likeness(&mk.look, &tr.look)
			x.tilt = math.Abs(tr.rot-mk.rot) * 180 / math.Pi
			x.roll = -1
			if now, ok := rollOf(tr.box, tr.marks); ok && mk.rolled {
				x.roll = math.Abs(angleDiff(now, mk.roll)) * 180 / math.Pi
			}
			cells, _ := mk.keep(&tr.look, Box{}, l)
			for _, c := range cells {
				if c == 0 {
					x.cells++
				}
			}
		}
		m.trials[trialKey{tr.id, at}] = x
	}
	if len(m.trials) > 4096 { // a long run keeps the recent
		clear(m.trials)
	}
}

// frame records the guard's verdict on every face of a frame. whole is why every
// face of it was refused at once ("" when they were judged one by one), why is the
// reason of each refused face, and used the faces that got a retouch.
func (m *maskTrace) frame(fr frameFacts, f *Faces, whole string, why map[int]string, used []pickedFace) {
	if m == nil || f == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, face := range f.List {
		v := verdict{seq: fr.seq, at: fr.at, track: face.Track, trial: m.trials[trialKey{face.Track, fr.at}]}
		switch {
		case whole != "":
			v.why = whole
		default:
			for _, p := range used {
				if p.Track == face.Track {
					v.strength = p.strength
				}
			}
			if v.strength == 0 {
				if v.why = why[face.Track]; v.why == "" {
					v.why = "not_picked"
				}
			}
		}
		m.verdict = append(m.verdict, v)
	}
}

func (m *maskTrace) mask(e maskEvent) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.masks = append(m.masks, e)
	m.mu.Unlock()
}

// snapshot copies what was recorded.
func (m *maskTrace) snapshot() ([]verdict, []maskEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]verdict(nil), m.verdict...), append([]maskEvent(nil), m.masks...)
}
