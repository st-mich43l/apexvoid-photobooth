package live

import "time"

// job is a frame waiting to be processed.
type job struct {
	frame      Frame
	generation uint64
}

// mailbox holds at most one waiting frame. A newer frame replaces it, so the
// preview never falls further behind than one frame plus the processing time.
type mailbox struct {
	pending *job
	ready   chan struct{} // one token while pending != nil
}

func newMailbox() *mailbox { return &mailbox{ready: make(chan struct{}, 1)} }

// put stores j and reports whether it displaced an unprocessed frame.
// The caller holds the engine lock.
func (m *mailbox) put(j job) (replaced bool) {
	replaced = m.pending != nil
	m.pending = &j
	select {
	case m.ready <- struct{}{}:
	default:
	}
	return replaced
}

// take returns the waiting frame, if any. The caller holds the engine lock.
func (m *mailbox) take() (job, bool) {
	if m.pending == nil {
		return job{}, false
	}
	j := *m.pending
	m.pending = nil
	select {
	case <-m.ready:
	default:
	}
	return j, true
}

// pacer admits frames at no more than a given rate, averaging out the jitter of
// a source that is only slightly faster (30 fps in, 24 fps wanted).
type pacer struct{ due time.Time }

func (p *pacer) admit(at time.Time, fps float64) bool {
	if fps <= 0 {
		return true
	}
	interval := time.Duration(float64(time.Second) / fps)
	if p.due.Sub(at) > 2*interval { // the source's clock went back
		p.due = at
	}
	if at.Add(interval / 10).Before(p.due) {
		return false
	}
	if floor := at.Add(-interval); p.due.Before(floor) {
		p.due = floor
	}
	p.due = p.due.Add(interval)
	return true
}

// Adapting thresholds. A level is left downwards quickly and upwards slowly,
// and an upward step that had to be undone doubles the next wait.
const (
	budgetP95     = 100 * time.Millisecond // above this the level is too expensive
	comfortP95    = 45 * time.Millisecond  // below this a better level may be tried
	hopelessP95   = 250 * time.Millisecond // at the lowest level: give up for a while
	hopelessFPS   = 8.0
	minDwellDown  = 2 * time.Second
	minDwellUp    = 10 * time.Second
	maxDwellUp    = 2 * time.Minute
	rawCooldown   = 15 * time.Second
	minSamples    = 12
	maxQuickSteps = 15 * time.Second
)

// controller chooses the level from what processing actually costs.
type controller struct {
	ceiling  int // the configured level
	level    int
	adaptive bool
	since    time.Time // last change of level, or last interruption
	wentUp   bool
	upDwell  time.Duration
	rawUntil time.Time
}

func newController(quality string, adaptive bool, now time.Time) controller {
	i := levelIndex(quality)
	return controller{ceiling: i, level: i, adaptive: adaptive, since: now, upDwell: minDwellUp}
}

// observation is what happened since the last change of level.
type observation struct {
	samples int
	p95     time.Duration
	in, out float64 // frames per second
}

// decide moves at most one step and reports whether the measurements it used
// are now obsolete.
func (c *controller) decide(o observation, now time.Time) (changed bool) {
	if now.Before(c.rawUntil) || now.Sub(c.since) < minDwellDown || o.samples == 0 {
		return false
	}
	// A slow source must not look like slow processing.
	want := c.wanted(o)
	slow := (o.samples >= minSamples && o.p95 > budgetP95) || (want >= 10 && o.out < 0.75*want)
	hopeless := (o.samples >= minSamples && o.p95 > hopelessP95) || (o.in >= 12 && o.out < hopelessFPS)
	lowest := c.ceiling
	if c.adaptive {
		lowest = len(ladder) - 1
	}
	switch {
	case slow && c.level < lowest:
		if c.wentUp && now.Sub(c.since) < maxQuickSteps {
			c.upDwell = min(2*c.upDwell, maxDwellUp)
		}
		c.level, c.since, c.wentUp = c.level+1, now, false
		return true
	case hopeless && c.level >= lowest:
		c.rawUntil, c.since = now.Add(rawCooldown), now.Add(rawCooldown)
		return true
	}
	return c.raise(o, now)
}

// wanted is the frame rate the current level can be expected to deliver.
func (c *controller) wanted(o observation) float64 { return min(o.in, ladder[c.level].MaxFPS) }

// raise takes back one step when there is room for it, and never gives one up.
func (c *controller) raise(o observation, now time.Time) (changed bool) {
	if !c.adaptive || c.level <= c.ceiling || now.Before(c.rawUntil) || now.Sub(c.since) < c.upDwell ||
		o.samples < minSamples || o.p95 >= comfortP95 || o.out < 0.9*c.wanted(o) {
		return false
	}
	c.level, c.since, c.wentUp = c.level-1, now, true
	return true
}
