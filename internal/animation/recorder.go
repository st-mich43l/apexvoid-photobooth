package animation

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/camera"
	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
)

// Source is the camera as the Recorder reads it: the camera manager itself, not
// the live preview, which may drop, resize, retouch or recolour frames.
type Source interface {
	Stream() (generation uint64, changed <-chan struct{})
	StreamSince() time.Time
	WaitFrame(ctx context.Context, after uint64) (camera.Frame, error)
}

// DefaultMemoryCap is how much one session's recording may hold at most.
const DefaultMemoryCap = 48 << 20

// Options configure a Recorder.
type Options struct {
	// Enabled is asked at every state change; false drops everything held. Nil means always enabled (tests).
	Enabled func() bool
	// MemoryCap in bytes (0 = DefaultMemoryCap).
	MemoryCap int64
	Log       *slog.Logger
	// Now is the clock for the end of a recording and for frames that arrive without a time.
	Now func() time.Time
}

// Clip is the frozen last second and a half of one countdown.
type Clip struct {
	SessionID string
	Slot      int
	PhotoID   string // the photograph the clip belongs to ("" until it is stored)
	Frames    []Frame
	bytes     int64
}

// Bytes is the memory the clip holds.
func (c *Clip) Bytes() int64 { return c.bytes }

// Release drops the frames. It is safe to call twice.
func (c *Clip) Release() {
	if c != nil {
		c.Frames, c.bytes = nil, 0
	}
}

// Recorder keeps the live-view frames of each countdown of the session on
// screen. It is driven by the snapshots of the capture engine (Follow) and the
// photographs it stores (Stored); it needs nothing else from the engine, and
// everything it does is quick: Follow and Stored never wait for a frame.
type Recorder struct {
	src Source
	o   Options

	mu      sync.Mutex
	session string
	rec     *recording
	pending *Clip            // frozen at the shutter, waiting for its photograph
	clips   map[string]*Clip // by photograph id
	held    int64            // bytes of the recording, the pending clip and all clips
	skipped int              // clips skipped because of the memory cap, this session
	closed  bool
	wg      sync.WaitGroup
}

type recording struct {
	slot   int
	cancel context.CancelFunc
	frames []Frame // under Recorder.mu
	bytes  int64
	last   time.Time
	closed bool
}

// New creates a Recorder over a camera source.
func New(src Source, o Options) *Recorder {
	if o.MemoryCap <= 0 {
		o.MemoryCap = DefaultMemoryCap
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Recorder{src: src, o: o, clips: map[string]*Clip{}}
}

func (r *Recorder) enabled() bool { return r.o.Enabled == nil || r.o.Enabled() }

// Held is the memory the Recorder holds now.
func (r *Recorder) Held() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held
}

// Skipped is how many clips of the current session the memory cap kept out.
func (r *Recorder) Skipped() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.skipped
}

// Follow takes one snapshot of the capture engine.
//
//	COUNTDOWN (a second or more left) starts recording the frames of that slot
//	CAPTURING                          freezes the recording as the clip of the slot
//	REVIEW                             drops a clip whose photograph never arrived (a failed retake)
//	SAVING, COMPLETED                  keep what is held: the job takes it
//	anything else                      the session is over: everything is dropped
func (r *Recorder) Follow(sn capture.Snapshot) {
	if !r.enabled() {
		r.Drop()
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if sn.SessionID != r.session {
		r.dropLocked()
		r.session = sn.SessionID
	}
	switch sn.State {
	case capture.Countdown:
		if sn.Remaining < 1 { // no countdown: no clip, rather than a clip of the preview
			return
		}
		if r.rec != nil && r.rec.slot == sn.Slot {
			return
		}
		r.stopRecordingLocked()
		r.discardPendingLocked()
		r.startLocked(sn.Slot)
	case capture.Capturing:
		r.freezeLocked(r.o.Now())
	case capture.Review:
		r.stopRecordingLocked()
		r.discardPendingLocked()
	case capture.Saving, capture.Completed:
		r.stopRecordingLocked()
	default: // idle, preview, error, cancelled
		r.dropLocked()
		r.session = ""
	}
}

// Stored binds the frozen clip to the photograph that was just saved. A photograph of a slot
// makes every older clip of that slot obsolete (a retake); a retake that failed never gets here,
// so the clip of the photograph that was kept stays.
func (r *Recorder) Stored(m sessions.Media) {
	if m.Kind != "photo" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || m.SessionID != r.session {
		return
	}
	for id, c := range r.clips {
		if c.Slot == m.Slot && id != m.ID {
			r.freeLocked(c)
			delete(r.clips, id)
		}
	}
	if p := r.pending; p != nil && p.Slot == m.Slot {
		r.pending = nil
		p.PhotoID = m.ID
		r.clips[m.ID] = p
	}
}

// Take hands over the clips of the session's chosen photographs, in the order they were chosen, and
// drops everything else the session recorded. The caller owns the frames and must Release them.
func (r *Recorder) Take(sessionID string, photoIDs []string) []*Clip {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sessionID != r.session {
		return nil
	}
	var out []*Clip
	for _, id := range photoIDs {
		if c, ok := r.clips[id]; ok {
			delete(r.clips, id)
			r.held -= c.bytes // the caller holds them now
			out = append(out, c)
		}
	}
	r.dropLocked()
	r.session = ""
	return out
}

// Drop frees everything held.
func (r *Recorder) Drop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropLocked()
	r.session = ""
}

// Close stops recording and frees everything. It waits for the frame readers to end.
func (r *Recorder) Close() {
	r.mu.Lock()
	r.closed = true
	r.dropLocked()
	r.mu.Unlock()
	r.wg.Wait()
}

// ---- under r.mu ----

func (r *Recorder) freeLocked(c *Clip) {
	r.held -= c.bytes
	c.Release()
}

func (r *Recorder) discardPendingLocked() {
	if r.pending != nil {
		r.freeLocked(r.pending)
		r.pending = nil
	}
}

func (r *Recorder) stopRecordingLocked() {
	if rec := r.rec; rec != nil {
		rec.closed = true
		rec.cancel()
		r.held -= rec.bytes
		rec.frames, rec.bytes = nil, 0
		r.rec = nil
	}
}

func (r *Recorder) dropLocked() {
	r.stopRecordingLocked()
	r.discardPendingLocked()
	for id, c := range r.clips {
		r.freeLocked(c)
		delete(r.clips, id)
	}
	r.held, r.skipped = 0, 0
}

func (r *Recorder) startLocked(slot int) {
	if r.held >= r.o.MemoryCap {
		r.skipped++
		r.o.Log.Warn("boomerang: clip skipped, the session's recording memory is full", "session_id", r.session, "slot", slot, "held_bytes", r.held, "cap_bytes", r.o.MemoryCap)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	rec := &recording{slot: slot, cancel: cancel}
	r.rec = rec
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.read(ctx, rec)
	}()
}

// freezeLocked ends the recording of the slot and keeps its best run as the pending clip.
func (r *Recorder) freezeLocked(end time.Time) {
	rec := r.rec
	if rec == nil {
		return
	}
	r.rec = nil
	rec.closed = true
	rec.cancel()
	r.held -= rec.bytes
	picked := Pick(rec.frames, end)
	rec.frames, rec.bytes = nil, 0
	if len(picked) == 0 {
		r.o.Log.Info("boomerang: no clip, too few usable live-view frames in the countdown", "session_id", r.session, "slot", rec.slot)
		return
	}
	var size int64
	for _, f := range picked {
		size += int64(len(f.JPEG))
	}
	if r.held+size > r.o.MemoryCap {
		r.skipped++
		r.o.Log.Warn("boomerang: clip skipped, the session's recording memory is full", "session_id", r.session, "slot", rec.slot, "held_bytes", r.held, "clip_bytes", size, "cap_bytes", r.o.MemoryCap)
		return
	}
	r.discardPendingLocked()
	r.pending = &Clip{SessionID: r.session, Slot: rec.slot, Frames: picked, bytes: size}
	r.held += size
}

// read follows the camera for the length of one recording. It holds no lock while it waits.
func (r *Recorder) read(ctx context.Context, rec *recording) {
	for ctx.Err() == nil {
		gen, changed := r.src.Stream()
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
			f, err := r.src.WaitFrame(sctx, seq)
			if err != nil { // no camera for the moment: look again shortly, or when the stream changes
				select {
				case <-sctx.Done():
				case <-time.After(50 * time.Millisecond):
				}
				continue
			}
			seq = f.Seq
			// a frame of an earlier stream is not the camera now
			if !f.At.IsZero() && f.At.Before(r.src.StreamSince()) {
				continue
			}
			r.add(rec, Frame{At: f.At, Gen: gen, JPEG: f.JPEG})
		}
		cancel()
	}
}

func (r *Recorder) add(rec *recording, f Frame) {
	if len(f.JPEG) == 0 {
		return
	}
	if f.At.IsZero() {
		f.At = r.o.Now()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec.closed || r.rec != rec {
		return
	}
	if !rec.last.IsZero() && f.At.After(rec.last) && f.At.Sub(rec.last) < MinSpacing {
		return
	}
	rec.last = f.At
	rec.frames = append(rec.frames, f)
	n := int64(len(f.JPEG))
	rec.bytes += n
	r.held += n
	// nothing older than the window (and a margin for the last gap) can be used
	cut := 0
	for cut < len(rec.frames)-1 && f.At.Sub(rec.frames[cut].At) > Window+MaxGap {
		sz := int64(len(rec.frames[cut].JPEG))
		rec.bytes -= sz
		r.held -= sz
		rec.frames[cut] = Frame{}
		cut++
	}
	rec.frames = rec.frames[cut:]
}
