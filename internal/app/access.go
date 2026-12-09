package app

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// The Booth boundary.
//
// Booth Mode and Studio share one web view and one media token, so what a guest
// may do is decided here, not by which screen is showing. EnterBooth turns the
// restriction on; only LeaveBooth (with the kiosk PIN, when one is set) turns it
// off. While it is on:
//
//   - every bound method is refused unless it is listed in docs/BOOTH_SECURITY.md,
//     and access_test.go fails when a new method is not classified;
//   - methods that name a session or a photo answer only for the session on screen;
//   - settings, library and readiness answers carry no folder paths;
//   - the media server serves only that session's pictures and no operator routes.

// ErrBoothRestricted is returned for operator work while Booth Mode is on.
var ErrBoothRestricted = &UserError{Msg: "Not available in Booth Mode.", Action: "Exit Booth Mode first."}

// operatorApproval is how long a correct PIN lets the booth screen switch to a
// substitute camera. It is used once.
const operatorApproval = time.Minute

type accessState struct {
	booth  atomic.Bool
	mu     sync.Mutex
	hidden string    // a session that was open before Booth Mode: never shown to guests
	pinOK  time.Time // a correct PIN was entered; valid until this moment
}

func (s *Service) inBooth() bool { return s.access.booth.Load() }

// operatorOnly refuses the call while Booth Mode is on.
func (s *Service) operatorOnly() error {
	if s.inBooth() {
		return ErrBoothRestricted
	}
	return nil
}

// EnterBooth restricts the application to what a guest may do. It is idempotent,
// so the booth screen can call it again after a reload.
func (s *Service) EnterBooth() {
	s.access.mu.Lock()
	entering := !s.access.booth.Load()
	if entering {
		s.access.hidden = s.eng.Snapshot().SessionID
		s.access.pinOK = time.Time{}
		s.access.booth.Store(true)
		s.log.Info("booth mode on")
	}
	s.access.mu.Unlock()
	if entering {
		s.live.engine.DropFaceViewers() // facial diagnostics are the operator's
		s.live.setPick("")
		s.applyLive()
	}
}

// LeaveBooth restores operator access. With a kiosk PIN set it needs the PIN,
// with the same lockout as every other PIN check.
func (s *Service) LeaveBooth(pin string) PinVerification {
	if s.inBooth() {
		if s.settings.Get().KioskPin != "" {
			if v := s.VerifyKioskPinDetailed(pin); !v.OK {
				return v
			}
		}
		s.access.mu.Lock()
		s.access.booth.Store(false)
		s.access.pinOK = time.Time{}
		s.access.mu.Unlock()
		s.log.Info("booth mode off")
		s.live.setPick("")
		s.applyLive()
		// The screen may hold the redacted copies.
		s.emit("settings:changed", s.publicSettings())
		s.emit("library:changed", s.LibraryStatus())
	}
	return PinVerification{OK: true}
}

func (s *Service) notePin() {
	s.access.mu.Lock()
	s.access.pinOK = time.Now().Add(operatorApproval)
	s.access.mu.Unlock()
}

// takeApproval consumes a recent correct PIN.
func (s *Service) takeApproval() bool {
	s.access.mu.Lock()
	defer s.access.mu.Unlock()
	ok := time.Now().Before(s.access.pinOK)
	s.access.pinOK = time.Time{}
	return ok
}

// boothSession is the session a guest is looking at ("" = none).
func (s *Service) boothSession() string {
	sn := s.eng.Snapshot()
	switch sn.State {
	case capture.Idle, capture.Preview:
		return ""
	}
	s.access.mu.Lock()
	defer s.access.mu.Unlock()
	if sn.SessionID == s.access.hidden {
		return ""
	}
	return sn.SessionID
}

// guestSessionOnly refuses, in Booth Mode, any session but the one on screen.
func (s *Service) guestSessionOnly(sessionID string) error {
	if s.inBooth() && (sessionID == "" || sessionID != s.boothSession()) {
		return ErrBoothRestricted
	}
	return nil
}

// guestMedia returns a record only if it belongs to the session on screen.
func (s *Service) guestMedia(mediaID string) (sessions.Media, error) {
	sid := s.boothSession()
	if sid == "" {
		return sessions.Media{}, ErrBoothRestricted
	}
	m, err := s.store.Media(mediaID)
	if err != nil || m.SessionID != sid {
		return sessions.Media{}, ErrBoothRestricted // the same answer for "unknown" and "someone else's"
	}
	return m, nil
}

// guestView of a media record: no file locations or content hashes.
func redactedMedia(m sessions.Media) sessions.Media {
	m.RelPath, m.ThumbRel, m.PreviewRel, m.EditedRel, m.FrameDir, m.SHA256 = "", "", "", "", "", ""
	return m
}

// redactedSettings keeps what the booth screen reads and drops folder paths.
func redactedSettings(c settings.Settings) settings.Settings {
	c.MediaDir, c.FFmpegPath, c.CanonSDKDir = "", "", ""
	return c
}
