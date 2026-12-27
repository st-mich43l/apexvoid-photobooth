package app

import (
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

// boothCalls are the bound methods that answer in Booth Mode. Anything not named
// here must refuse. A new method fails TestEveryBoundMethodIsClassifiedForBooth
// until it is either guarded or added here (and to docs/BOOTH_SECURITY.md).
var boothCalls = []string{
	// the mode itself and the PIN
	"EnterBooth", "LeaveBooth", "VerifyKioskPin", "VerifyKioskPinDetailed",
	// state the screen needs; folder paths are removed
	"Bootstrap", "GetSettings", "LibraryStatus", "BoothReadiness", "CameraStatus", "ShootState", "VideoState",
	// choosing and shooting
	"ListFrames", "ShootingArea", "GuestEnhancementOptions", "EnhancementPresets", "PrepareMode", "StartPreview", "StopLiveView",
	"StartShooting", "StartGuestShooting", "AcceptSelectedPhotos", "CancelShooting", "ResetShooting", "RecoverShooting",
	"StopRecording",
	// the live preview: a look the operator offers; status without diagnostics
	"SetLiveLook", "LivePreviewStatus",
	// the session on screen only
	"SessionEnhancement", "SetSessionLook", "GenerateCompositionPreview", "ConfirmComposition",
	"SetSessionFrame", "ComposeSession", "GetMedia", "PrintResult", "AnimationStatus",
}

func TestEveryBoundMethodIsClassifiedForBooth(t *testing.T) {
	s, _, _ := newTestApp(t)
	before := s.settings.Get()
	s.EnterBooth()
	v := reflect.ValueOf(s)
	errType := reflect.TypeOf((*error)(nil)).Elem()
	seen := map[string]bool{}
	for i := 0; i < v.NumMethod(); i++ {
		name := v.Type().Method(i).Name
		seen[name] = true
		if name == "ServiceShutdown" || slices.Contains(boothCalls, name) {
			continue // ServiceShutdown is never bound by Wails
		}
		m := v.Method(i)
		args := make([]reflect.Value, m.Type().NumIn())
		for j := range args {
			args[j] = reflect.Zero(m.Type().In(j))
		}
		out := m.Call(args)
		if n := len(out); n > 0 && m.Type().Out(n-1).Implements(errType) {
			if err, _ := out[n-1].Interface().(error); !errors.Is(err, ErrBoothRestricted) {
				t.Errorf("%s answered in Booth Mode: %v", name, err)
			}
			out = out[:n-1]
		}
		for _, o := range out {
			if p, ok := o.Interface().(PinVerification); ok {
				if p.OK {
					t.Errorf("%s succeeded in Booth Mode", name)
				}
				continue
			}
			if !o.IsZero() {
				t.Errorf("%s returned data in Booth Mode: %v", name, o.Interface())
			}
		}
	}
	for _, name := range boothCalls {
		if !seen[name] {
			t.Errorf("%s is listed for Booth Mode but does not exist", name)
		}
	}
	if seen["Shutdown"] {
		t.Error("an exported Shutdown would be callable from the web view")
	}
	if after := s.settings.Get(); !reflect.DeepEqual(before, after) {
		t.Errorf("settings changed in Booth Mode: %+v", after)
	}
}

func TestBoothNeedsThePINToBeLeftAndRemovesPaths(t *testing.T) {
	s, root, ev := newTestApp(t)
	if err := s.SetKioskPin("", "4321"); err != nil {
		t.Fatal(err)
	}
	s.EnterBooth()
	s.EnterBooth() // the screen calls it again after a reload

	b := s.Bootstrap()
	if !b.Booth || b.DataDir != "" || b.Settings.MediaDir != "" || b.Location.Path != "" || b.Location.ConfigPath != "" || b.Library.Sessions != 0 {
		t.Fatalf("bootstrap in Booth: %+v", b)
	}
	if f := s.ListFrames(true); f.Dir != "" || slices.ContainsFunc(f.Frames, func(v FrameView) bool { return !v.Enabled }) {
		t.Fatal("guests see only the switched-on frames and no folder")
	}
	for _, it := range s.BoothReadiness().Items {
		if strings.Contains(it.Detail+it.Action, root) || it.Detail != "" {
			t.Fatalf("readiness text in Booth: %+v", it)
		}
	}
	if _, err := s.PatchSettings(map[string]any{"enhancement": map[string]any{"guest": map[string]any{"mode": "guest_flexible"}}}); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("guest policy changed: %v", err)
	}
	if v := s.LeaveBooth("0000"); v.OK || v.Code != "pin_wrong" || !s.inBooth() {
		t.Fatalf("wrong PIN: %+v", v)
	}
	if v := s.LeaveBooth(""); v.OK || !s.inBooth() {
		t.Fatalf("no PIN: %+v", v)
	}
	before := ev.count("settings:changed")
	if v := s.LeaveBooth("4321"); !v.OK || s.inBooth() {
		t.Fatalf("right PIN: %+v", v)
	}
	if ev.count("settings:changed") != before+1 || s.GetSettings().MediaDir != root || s.Bootstrap().DataDir != root {
		t.Fatal("operator access and the full settings must come back")
	}
	if _, err := s.ListSessions(10, 0); err != nil {
		t.Fatal(err)
	}
}

func TestWrongPINsLockTheBoothExit(t *testing.T) {
	s, _, _ := newTestApp(t)
	if err := s.SetKioskPin("", "4321"); err != nil {
		t.Fatal(err)
	}
	s.EnterBooth()
	for i := 0; i < pinMaxFails; i++ {
		s.LeaveBooth("1111")
	}
	if v := s.LeaveBooth("4321"); v.OK || v.Code != "pin_locked" || !s.inBooth() {
		t.Fatalf("locked: %+v", v)
	}
}

func TestSubstituteCameraNeedsThePINInBooth(t *testing.T) {
	s, _, _ := newTestApp(t)
	devs, err := s.ListCameras()
	if err != nil || len(devs) != 1 {
		t.Fatalf("%v %v", devs, err)
	}
	if err := s.SetKioskPin("", "4321"); err != nil {
		t.Fatal(err)
	}
	s.EnterBooth()
	if _, err := s.PrepareMode(ModeVideo, ""); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("video in Booth: %v", err)
	}
	if _, err := s.PrepareMode(ModePhoto, devs[0].ID); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("substitute without PIN: %v", err)
	}
	if err := s.VerifyKioskPin("4321"); err != nil {
		t.Fatal(err)
	}
	if r, err := s.PrepareMode(ModePhoto, devs[0].ID); err != nil || !r.Ready {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := s.PrepareMode(ModePhoto, devs[0].ID); !errors.Is(err, ErrBoothRestricted) {
		t.Fatal("one PIN entry approves one switch")
	}
}

func getStatus(t *testing.T, s *Service, path string, q url.Values) (int, string) {
	t.Helper()
	b := s.Bootstrap()
	if q == nil {
		q = url.Values{}
	}
	q.Set("t", b.MediaToken)
	res, err := http.Get(b.MediaBase + path + "?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode, res.Header.Get("Cache-Control")
}

// finishSession shoots one photo with a one-photo frame and accepts it.
func finishSession(t *testing.T, s *Service) capture.Snapshot {
	t.Helper()
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartShooting(frameFor(1), "", ""); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Review)
	if err := s.AcceptSelectedPhotos([]int{0}); err != nil {
		t.Fatal(err)
	}
	return waitShoot(t, s, capture.Completed)
}

func TestBoothReadsOnlyTheSessionOnScreen(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	earlier := finishSession(t, s)
	old, oldPhoto := earlier.ResultID, earlier.Taken[0].MediaID
	if code, _ := getStatus(t, s, "/media/"+oldPhoto+"/original", nil); code != 200 {
		t.Fatalf("Studio reads the library: %d", code)
	}
	// the operator's finished session is still the engine's when Booth starts
	s.EnterBooth()
	for _, id := range []string{old, oldPhoto} {
		if code, _ := getStatus(t, s, "/media/"+id+"/preview", nil); code != 403 {
			t.Fatalf("a photo from before Booth Mode: %d", code)
		}
		if _, err := s.GetMedia(id); !errors.Is(err, ErrBoothRestricted) {
			t.Fatalf("record from before Booth Mode: %v", err)
		}
	}
	if err := s.ResetShooting(); err != nil {
		t.Fatal(err)
	}

	guest := finishSession(t, s)
	if code, cc := getStatus(t, s, "/media/"+guest.ResultID+"/preview", nil); code != 200 || cc != "no-store" {
		t.Fatalf("the guest's own picture: %d %q", code, cc)
	}
	if m, err := s.GetMedia(guest.ResultID); err != nil || m.RelPath != "" || m.SHA256 != "" {
		t.Fatalf("%+v %v", m, err)
	}
	for _, kind := range []string{"original", "edited", "basepreview"} {
		if code, _ := getStatus(t, s, "/media/"+guest.ResultID+"/"+kind, nil); code != 403 {
			t.Fatalf("%s in Booth: %d", kind, code)
		}
	}
	if _, err := s.PrintResult(old, "r-old"); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("printing an earlier guest's picture: %v", err)
	}
	if _, err := s.PrintResult(guest.Taken[0].MediaID, "r-photo"); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("only the finished picture is printed: %v", err)
	}
	if _, err := s.ComposeSession(earlier.SessionID, frameFor(1), "", "", false); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("recomposing an earlier session: %v", err)
	}
	if err := s.SetSessionFrame(earlier.SessionID, frameFor(1), "", "", false); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("changing an earlier session: %v", err)
	}
	if m, err := s.ComposeSession(guest.SessionID, frameFor(1), "", "again", false); err != nil || m.RelPath != "" {
		t.Fatalf("the guest may change the design of their own session: %+v %v", m, err)
	}

	for _, route := range []string{"/enhance/preview", "/enhance/result", "/enhance/overlay"} {
		if code, _ := getStatus(t, s, route, url.Values{"src": {"sample"}, "preset": {"original"}, "layer": {"mask"}, "key": {"x"}}); code != 403 {
			t.Fatalf("%s in Booth: %d", route, code)
		}
	}
	// once the guest leaves, their pictures are gone for the next one
	if err := s.RecoverShooting(); err != nil {
		t.Fatal(err)
	}
	if code, _ := getStatus(t, s, "/media/"+guest.ResultID+"/preview", nil); code != 403 {
		t.Fatalf("after the session: %d", code)
	}
	if v := s.LeaveBooth(""); !v.OK {
		t.Fatalf("no PIN set: %+v", v)
	}
	if code, _ := getStatus(t, s, "/media/"+old+"/original", nil); code != 200 {
		t.Fatalf("Studio access restored: %d", code)
	}
}

// What a guest needs keeps working: the whole guest-choice journey in Booth Mode.
func TestGuestJourneyWorksInsideTheBoundary(t *testing.T) {
	s := guestApp(t, enhancement.GuestFlexible)
	s.EnterBooth()
	if o := s.GuestEnhancementOptions(); o.Mode != enhancement.GuestFlexible || len(o.Looks) == 0 {
		t.Fatalf("%+v", o)
	}
	rv := guestReview(t, s, "warm")
	v, err := s.SessionEnhancement(rv.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSessionLook(rv.SessionID, "noir", v.Revision); err != nil {
		t.Fatal(err)
	}
	p, err := s.GenerateCompositionPreview(rv.SessionID, v.Revision+1, []int{0, 1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmComposition(rv.SessionID, v.Revision+1, p.Key); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	st := s.settings.Get()
	st.PrinterName = "Lab"
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		_, err = s.PrintResult(done.ResultID, "guest-print")
		if err == nil || i > 20 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("the guest's print was refused by the boundary: %v", err)
	}
	if err := s.RecoverShooting(); err != nil {
		t.Fatal(err)
	}
}
