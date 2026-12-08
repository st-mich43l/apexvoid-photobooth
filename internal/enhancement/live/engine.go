package live

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"sync"
	"sync/atomic"
	"time"
)

// ErrClosed is returned once the engine or the subscription is closed.
var ErrClosed = errors.New("live: closed")

// look is one revision of the recipe and its baked table.
type look struct {
	revision uint64
	recipe   Recipe
	key      string
	bypass   bool

	once   sync.Once
	cube   *cube
	err    error
	baking atomic.Int64 // nanoseconds
}

func (l *look) table() (*cube, error) {
	l.once.Do(func() {
		start := time.Now()
		l.cube, l.err = bake(l.recipe.Config)
		l.baking.Store(int64(time.Since(start)))
	})
	return l.cube, l.err
}

// Engine is the one processor of a camera stream, shared by every viewer. It
// runs only while someone is subscribed.
type Engine struct {
	src  Source
	opts Options

	mu     sync.Mutex
	closed bool
	subs   int
	cancel context.CancelFunc // of the running pipeline; nil when idle
	wg     sync.WaitGroup

	look   *look
	yield  int
	ctl    controller
	box    *mailbox
	pace   pacer
	busy   int
	failed int // consecutive processing failures

	latest    *Output
	published chan struct{} // closed and replaced on every change of latest
	outID     uint64
	lastGen   uint64 // of the last published frame
	lastSeq   uint64
	gen       uint64

	received, processed, paced, replaced, late, errs, fallbacks uint64
	size                                                        timings // of the latest processed frame
	in, out                                                     times
	recent                                                      ring
	changedAt                                                   time.Time // measurements before this describe another setup
}

// New makes an idle engine: nothing runs until the first Subscribe.
func New(src Source, o Options) *Engine {
	o.defaults()
	now := o.now()
	return &Engine{
		src: src, opts: o, box: newMailbox(), published: make(chan struct{}),
		look: &look{key: "raw", bypass: true}, ctl: newController(Balanced, true, now), changedAt: now,
	}
}

// SetRecipe changes the look. Frames made with the previous one are never shown
// after this returns.
func (e *Engine) SetRecipe(r Recipe) {
	key := r.key()
	e.mu.Lock()
	defer e.mu.Unlock()
	if key == e.look.key {
		e.look.recipe.Name = r.Name
		return
	}
	e.look = &look{revision: e.look.revision + 1, recipe: r, key: key, bypass: r.bypass()}
	e.failed = 0
	e.ctl.rawUntil = time.Time{}
	e.restartMeasurements()
	e.clearLatest()
}

// SetQuality changes the configured ceiling and whether to adapt below it.
func (e *Engine) SetQuality(quality string, adaptive bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if levelIndex(quality) == e.ctl.ceiling && adaptive == e.ctl.adaptive {
		return
	}
	e.ctl = newController(quality, adaptive, e.opts.now())
	e.restartMeasurements()
}

// Yield slows processing to a trickle until the returned function is called:
// capture, composition and recording come first. Calls nest.
func (e *Engine) Yield() (resume func()) {
	e.mu.Lock()
	e.yield++
	e.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Lock()
			e.yield--
			if e.yield == 0 {
				e.restartMeasurements() // the throttled period says nothing about the machine
			}
			e.mu.Unlock()
		})
	}
}

func (e *Engine) restartMeasurements() {
	now := e.opts.now()
	e.recent.reset()
	e.changedAt = now
	if e.ctl.since.Before(now) {
		e.ctl.since = now
	}
}

func (e *Engine) clearLatest() {
	e.latest = nil
	close(e.published)
	e.published = make(chan struct{})
}

// Subscription is one viewer.
type Subscription struct {
	e      *Engine
	last   uint64
	closed chan struct{}
	once   sync.Once
}

// Subscribe adds a viewer and starts processing if it is the first.
func (e *Engine) Subscribe() (*Subscription, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, ErrClosed
	}
	e.subs++
	if e.subs == 1 {
		e.start()
	}
	return &Subscription{e: e, closed: make(chan struct{})}, nil
}

// Close removes the viewer. The last one to leave stops the processing.
func (s *Subscription) Close() {
	s.once.Do(func() {
		close(s.closed)
		e := s.e
		e.mu.Lock()
		defer e.mu.Unlock()
		e.subs--
		if e.subs == 0 {
			e.stop()
		}
	})
}

// Next blocks until there is a frame this viewer has not had. A viewer that
// reads slowly gets the newest one and misses those in between.
func (s *Subscription) Next(ctx context.Context) (Output, error) {
	e := s.e
	for {
		e.mu.Lock()
		if e.closed {
			e.mu.Unlock()
			return Output{}, ErrClosed
		}
		out, wake := e.latest, e.published
		e.mu.Unlock()
		if out != nil && out.ID > s.last {
			// the camera may have changed since this was published
			if gen, _ := e.src.Generation(); gen == out.Generation {
				s.last = out.ID
				return *out, nil
			}
		}
		select {
		case <-ctx.Done():
			return Output{}, ctx.Err()
		case <-s.closed:
			return Output{}, ErrClosed
		case <-wake:
		}
	}
}

// start runs the pipeline; the caller holds the lock.
func (e *Engine) start() {
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.box = newMailbox()
	e.pace = pacer{}
	e.in, e.out = times{}, times{}
	e.restartMeasurements()
	box := e.box
	e.wg.Add(2 + e.opts.Workers)
	go e.dispatch(ctx, box)
	go e.supervise(ctx)
	for i := 0; i < e.opts.Workers; i++ {
		go e.work(ctx, box, i)
	}
}

// stop ends the pipeline without waiting; the caller holds the lock.
func (e *Engine) stop() {
	if e.cancel == nil {
		return
	}
	e.cancel()
	e.cancel = nil
	e.box = newMailbox()
	e.clearLatest()
}

// Close stops everything and waits for the goroutines to end.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	e.stop()
	e.clearLatest()
	e.mu.Unlock()
	e.wg.Wait()
}

// dispatch follows the camera: it moves frames to the mailbox, or straight out
// when there is nothing to do to them.
func (e *Engine) dispatch(ctx context.Context, box *mailbox) {
	defer e.wg.Done()
	for ctx.Err() == nil {
		gen, changed := e.src.Generation()
		e.mu.Lock()
		if e.gen != gen {
			e.gen = gen
			box.take()
			e.pace = pacer{}
			e.failed = 0
			e.restartMeasurements()
			e.clearLatest()
		}
		e.mu.Unlock()
		sctx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-changed:
				cancel()
			case <-sctx.Done():
			}
		}()
		var seq uint64
		for sctx.Err() == nil {
			f, err := e.src.Wait(sctx, seq)
			if err != nil {
				// no camera or no live view: look again shortly, or when the stream changes
				select {
				case <-sctx.Done():
				case <-time.After(100 * time.Millisecond):
				}
				continue
			}
			seq = f.Seq
			e.offer(box, job{frame: f, generation: gen})
		}
		cancel()
	}
}

// offer takes one camera frame in.
func (e *Engine) offer(box *mailbox, j job) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if box != e.box {
		return // a stopped pipeline
	}
	now := e.opts.now()
	if j.frame.At.IsZero() {
		j.frame.At = now
	}
	e.received++
	e.in.add(now)
	if e.look.bypass || now.Before(e.ctl.rawUntil) {
		e.publish(j, e.look.revision, j.frame.JPEG, true, now)
		return
	}
	fps := ladder[e.ctl.level].MaxFPS
	if e.yield > 0 {
		fps = min(fps, e.opts.YieldFPS)
	}
	if !e.pace.admit(j.frame.At, fps) {
		e.paced++
		return
	}
	if box.put(j) {
		e.replaced++
	}
}

// publish makes a frame the current one unless something newer already is, or
// it belongs to an old camera or look. The caller holds the lock.
func (e *Engine) publish(j job, revision uint64, jpg []byte, raw bool, now time.Time) bool {
	gen, _ := e.src.Generation()
	if j.generation != gen || revision != e.look.revision || (j.generation == e.lastGen && j.frame.Seq <= e.lastSeq && e.latest != nil) {
		return false
	}
	e.outID++
	e.lastGen, e.lastSeq = j.generation, j.frame.Seq
	e.latest = &Output{ID: e.outID, Generation: j.generation, Revision: revision, Source: j.frame.Seq,
		CapturedAt: j.frame.At, ProcessedAt: now, JPEG: jpg, Raw: raw}
	e.out.add(now)
	close(e.published)
	e.published = make(chan struct{})
	return true
}

func (e *Engine) work(ctx context.Context, box *mailbox, id int) {
	defer e.wg.Done()
	r := newRenderer()
	render := e.opts.render
	if render == nil {
		render = r.render
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-box.ready:
		}
		e.mu.Lock()
		// While yielding, one worker is enough: leave the others' cores free.
		if e.yield > 0 && id > 0 {
			if box.pending != nil {
				select {
				case box.ready <- struct{}{}:
				default:
				}
			}
			e.mu.Unlock()
			time.Sleep(20 * time.Millisecond)
			continue
		}
		j, ok := box.take()
		if !ok {
			e.mu.Unlock()
			continue
		}
		current, level := e.look, ladder[e.ctl.level]
		e.busy++
		e.mu.Unlock()
		e.process(j, current, level, render)
	}
}

func (e *Engine) process(j job, l *look, level Level, render renderFunc) {
	start := e.opts.now()
	var jpg []byte
	var tm timings
	err := func() (err error) {
		defer func() {
			if p := recover(); p != nil { // a broken frame must not take the application down
				err = fmt.Errorf("live: %v", p)
			}
		}()
		c, err := l.table()
		if err != nil {
			return err
		}
		jpg, tm, err = render(j.frame.JPEG, c, level.MaxShort)
		return err
	}()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.busy--
	now := e.opts.now()
	if err != nil {
		e.errs++
		e.failed++
		// One bad frame is skipped. When processing keeps failing, the camera's
		// own frames are better than a frozen picture.
		if e.failed >= 3 && readable(j.frame.JPEG) {
			if e.failed == 3 {
				e.fallbacks++
			}
			e.publish(j, l.revision, j.frame.JPEG, true, now)
		}
		return
	}
	e.failed = 0
	if !e.publish(j, l.revision, jpg, false, now) {
		e.late++
		return
	}
	e.processed++
	e.size = tm
	if !start.Before(e.changedAt) && e.yield == 0 {
		e.recent.add(frameSample{total: now.Sub(start), age: now.Sub(j.frame.At), timings: tm})
	}
}

func readable(b []byte) bool {
	_, err := jpeg.DecodeConfig(bytes.NewReader(b))
	return err == nil
}

// supervise adjusts the level a few times a second.
func (e *Engine) supervise(ctx context.Context) {
	defer e.wg.Done()
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.adapt()
		}
	}
}

func (e *Engine) adapt() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.look.bypass || e.yield > 0 {
		return
	}
	now := e.opts.now()
	totals := e.recent.totals()
	// rates are only meaningful once the current setup has run for a moment
	if now.Sub(e.changedAt) < minDwellDown {
		return
	}
	o := observation{samples: len(totals), p95: percentile(totals, .95), in: e.in.rate(now, e.changedAt), out: e.out.rate(now, e.changedAt)}
	wasRaw := !e.ctl.rawUntil.IsZero()
	if e.ctl.decide(o, now) {
		if !wasRaw && now.Before(e.ctl.rawUntil) {
			e.fallbacks++
		}
		e.recent.reset()
		e.changedAt = now
	}
	if !e.ctl.rawUntil.IsZero() && !now.Before(e.ctl.rawUntil) {
		e.ctl.rawUntil = time.Time{} // try again
		e.restartMeasurements()
	}
}

// Status reports what the engine is doing.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.opts.now()
	st := Status{
		Running: e.cancel != nil, Subscribers: e.subs, Look: e.look.recipe.Name,
		Quality: ladder[e.ctl.ceiling].Name, Level: ladder[e.ctl.level], Adaptive: e.ctl.adaptive,
		Yielding: e.yield > 0, Workers: e.opts.Workers, Busy: e.busy, Generation: e.gen, Revision: e.look.revision,
		Received: e.received, Processed: e.processed, Paced: e.paced, Replaced: e.replaced, Late: e.late,
		Dropped: e.paced + e.replaced + e.late, Errors: e.errs, Fallbacks: e.fallbacks,
		SourceWidth: e.size.srcW, SourceHeight: e.size.srcH, Width: e.size.outW, Height: e.size.outH,
	}
	st.BakeMS = ms(time.Duration(e.look.baking.Load()))
	if st.Running {
		st.InputFPS, st.OutputFPS = e.in.rate(now, e.changedAt), e.out.rate(now, e.changedAt)
		e.recent.fill(&st)
	}
	if !e.look.bypass {
		switch {
		case now.Before(e.ctl.rawUntil):
			st.Fallback = "overload"
		case e.failed >= 3:
			st.Fallback = "error"
		default:
			st.Processing = st.Running
		}
	}
	return st
}
