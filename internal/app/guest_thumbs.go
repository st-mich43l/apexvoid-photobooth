package app

import (
	"context"
	"sync"
)

// thumbWorker prepares guest thumbnails in the background, one at a time, so the
// selection screen finds them ready. It only fills the preview cache: if it is
// behind, busy or cancelled, the screen's own request renders the same picture.
// Adding never blocks, so the capture loop cannot be delayed by it.
type thumbWorker struct {
	jobs   chan thumbJob
	ctx    context.Context
	stop   context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	scope  context.Context // cancelled when the session on screen changes
	cancel context.CancelFunc
	sid    string
	last   string // newest photo queued by the capture events
}

type thumbJob struct {
	ctx                context.Context
	sessionID, mediaID string
}

func newThumbWorker(run func(ctx context.Context, sessionID, mediaID string)) *thumbWorker {
	w := &thumbWorker{jobs: make(chan thumbJob, 24), done: make(chan struct{})}
	w.ctx, w.stop = context.WithCancel(context.Background())
	w.scope, w.cancel = context.WithCancel(w.ctx)
	go func() {
		defer close(w.done)
		for {
			select {
			case <-w.ctx.Done():
				return
			case j := <-w.jobs:
				if j.ctx.Err() == nil {
					run(j.ctx, j.sessionID, j.mediaID)
				}
			}
		}
	}()
	return w
}

// add queues one photo; a full queue drops it.
func (w *thumbWorker) add(sessionID, mediaID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sid != sessionID {
		w.switchLocked(sessionID)
	}
	select {
	case w.jobs <- thumbJob{ctx: w.scope, sessionID: sessionID, mediaID: mediaID}:
	default:
	}
}

// fresh reports a photo not seen yet, and remembers it. Countdown events repeat
// the same list of photos many times.
func (w *thumbWorker) fresh(mediaID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.last == mediaID {
		return false
	}
	w.last = mediaID
	return true
}

// keep cancels the work of every session but this one ("" = all).
func (w *thumbWorker) keep(sessionID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sid != sessionID {
		w.switchLocked(sessionID)
	}
}

func (w *thumbWorker) switchLocked(sessionID string) {
	w.cancel()
	w.scope, w.cancel = context.WithCancel(w.ctx)
	w.sid = sessionID
}

func (w *thumbWorker) close() {
	w.stop()
	<-w.done
}

// prepareThumb renders one candidate with its session's look, if it has one.
func (s *Service) prepareThumb(ctx context.Context, sessionID, mediaID string) {
	snap, err := s.sessionSnapshot(sessionID)
	if err != nil || snap.Guest == nil || !snap.Guest.Thumbnails || !snap.Active() {
		return
	}
	if _, err := s.guestPhotoPreview(ctx, sessionID, mediaID, snap.Guest.Revision, guestThumbW); err != nil && ctx.Err() == nil {
		s.log.Debug("guest thumbnail not prepared", "media_id", mediaID, "error", err.Error())
	}
}
