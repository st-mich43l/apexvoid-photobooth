package app

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// These run the real service, camera manager, capture engine and preview server
// against a SIMULATED stream camera.

func liveApp(t *testing.T) (*Service, *streamDriver) {
	t.Helper()
	d := newStreamDriver(t, 640, 480, 30)
	return newStreamApp(t, d), d
}

func patchEnhancement(t *testing.T, s *Service, patch map[string]any) {
	t.Helper()
	if _, err := s.PatchSettings(map[string]any{"enhancement": patch}); err != nil {
		t.Fatal(err)
	}
}

func liveOn(t *testing.T, s *Service, preset string) {
	t.Helper()
	patchEnhancement(t, s, map[string]any{"enabled": true, "defaultPresetId": preset, "defaultIntensity": 1, "live": map[string]any{"enabled": true}})
}

func liveURL(s *Service) string { return s.httpd.base + "/live.mjpg?t=" + s.httpd.token }

// monochrome reports whether the frame has (almost) no colour, as Noir does.
func monochrome(t *testing.T, b []byte) bool {
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	y := img.(*image.YCbCr)
	sum := 0
	for i := range y.Cb {
		d, e := int(y.Cb[i])-128, int(y.Cr[i])-128
		sum += max(d, -d) + max(e, -e)
	}
	return float64(sum)/float64(len(y.Cb)) < 8
}

// showsLook waits for the stream to show (or not show) the monochrome look.
func showsLook(t *testing.T, u *subscriber, mono bool) []byte {
	t.Helper()
	until(t, map[bool]string{true: "monochrome frames", false: "colour frames"}[mono], func() bool {
		b := u.frame()
		return b != nil && monochrome(t, b) == mono
	})
	return u.frame()
}

func streamStatus(t *testing.T, url string) int {
	t.Helper()
	u := subscribe(t, url)
	defer u.close()
	return u.status
}

func TestLivePreviewIsOffByDefaultAndPassesTheCameraThrough(t *testing.T) {
	s, _ := liveApp(t)
	if s.GetSettings().Enhancement.Live != (settings.LivePreview{Mode: "color", Quality: "balanced", AdaptiveQuality: true, Beauty: settings.LiveBeauty{MaxFaces: 2}}) {
		t.Fatalf("%+v", s.GetSettings().Enhancement.Live)
	}
	// an enabled photo style alone changes nothing on screen
	patchEnhancement(t, s, map[string]any{"enabled": true, "defaultPresetId": "noir-glam"})
	u := subscribe(t, liveURL(s))
	defer u.close()
	until(t, "frames", func() bool { return u.count() > 5 })
	if _, ok := stampOf(u.frame()); !ok {
		t.Fatal("the camera's own bytes were not passed through")
	}
	if st := s.LivePreviewStatus(); st.Enabled || st.Processing || st.Look != "" {
		t.Fatalf("%+v", st)
	}
}

func TestLivePreviewShowsTheOperatorsStyleAndChangesWithoutRestartingTheCamera(t *testing.T) {
	s, _ := liveApp(t)
	liveOn(t, s, "noir-glam")
	gen, _ := s.mgr.Stream()
	u := subscribe(t, liveURL(s))
	defer u.close()
	frame := showsLook(t, u, true)
	if img, err := jpeg.DecodeConfig(bytes.NewReader(frame)); err != nil || img.Width != 640 || img.Height != 480 {
		t.Fatal(img, err)
	}
	if st := s.LivePreviewStatus(); !st.Processing || st.Look != "noir-glam" || st.Metrics == nil || st.Metrics.Processed == 0 {
		t.Fatalf("%+v %+v", st, st.Metrics)
	}
	// the raw preview is untouched beside it
	raw := subscribe(t, s.httpd.base+"/preview.mjpg?t="+s.httpd.token)
	defer raw.close()
	until(t, "raw frames", func() bool { return raw.count() > 0 })
	if monochrome(t, raw.frame()) {
		t.Fatal("the raw preview was processed")
	}
	patchEnhancement(t, s, map[string]any{"defaultPresetId": "golden-film"})
	showsLook(t, u, false)
	patchEnhancement(t, s, map[string]any{"defaultIntensity": 0})
	until(t, "pass-through at zero intensity", func() bool { _, ok := stampOf(u.frame()); return ok })
	patchEnhancement(t, s, map[string]any{"defaultIntensity": 1, "defaultPresetId": "original"})
	until(t, "pass-through for Original", func() bool { _, ok := stampOf(u.frame()); return ok })
	if after, _ := s.mgr.Stream(); after != gen {
		t.Fatal("changing the look restarted the camera stream")
	}
}

func TestLivePreviewNeedsTheTokenAndACamera(t *testing.T) {
	s, _ := liveApp(t)
	for _, url := range []string{s.httpd.base + "/live.mjpg", s.httpd.base + "/live.mjpg?t=nope"} {
		if code := streamStatus(t, url); code != http.StatusForbidden {
			t.Fatal(url, code)
		}
	}
	if err := s.DisconnectCamera(); err != nil {
		t.Fatal(err)
	}
	if code := streamStatus(t, liveURL(s)); code != http.StatusServiceUnavailable {
		t.Fatal(code)
	}
}

func TestLivePreviewFollowsAReconnectedCameraWithoutOldFrames(t *testing.T) {
	s, d := liveApp(t)
	liveOn(t, s, "noir-glam")
	u := subscribe(t, liveURL(s))
	defer u.close()
	showsLook(t, u, true)
	first := s.live.engine.Status().Generation
	for i := 0; i < 3; i++ {
		d.setPresent(false)
		until(t, "disconnect", func() bool { return s.CameraStatus().Reconnecting })
		time.Sleep(50 * time.Millisecond)
		quiet := u.count()
		time.Sleep(150 * time.Millisecond)
		if u.count() != quiet {
			t.Fatal("frames arrived from a camera that is gone")
		}
		d.setPresent(true)
		until(t, "frames again", func() bool { return u.count() > quiet+3 })
	}
	if st := s.live.engine.Status(); st.Generation <= first || st.Subscribers != 1 {
		t.Fatalf("%+v", st)
	}
	if err := s.StopLiveView(); err == nil {
		time.Sleep(100 * time.Millisecond)
		n := u.count()
		time.Sleep(150 * time.Millisecond)
		if u.count() != n {
			t.Fatal("frames after live view was stopped")
		}
	}
}

func guestPolicyOn(t *testing.T, s *Service, mode string) {
	t.Helper()
	liveOn(t, s, "golden-film")
	patchEnhancement(t, s, map[string]any{"guest": map[string]any{
		"mode": mode, "allowOriginal": true, "defaultLookId": "warm", "looks": []any{
			map[string]any{"id": "warm", "presetId": "golden-film", "intensity": 1, "beauty": "off"},
			map[string]any{"id": "bw", "presetId": "noir-glam", "intensity": 1, "beauty": "off"},
		}}})
}

func TestGuestLookIsShownBeforeTheSessionAndFrozenForIt(t *testing.T) {
	s, _ := liveApp(t)
	guestPolicyOn(t, s, enhancement.GuestFlexible)
	saved := s.settings.Get().Enhancement
	s.EnterBooth()
	u := subscribe(t, liveURL(s))
	defer u.close()
	showsLook(t, u, false) // the default look

	if err := s.SetLiveLook("bw"); err != nil {
		t.Fatal(err)
	}
	showsLook(t, u, true)
	if err := s.SetLiveLook("not-offered"); err == nil {
		t.Fatal("a look the operator does not offer was accepted")
	}
	if got := s.settings.Get().Enhancement; got.DefaultPresetID != saved.DefaultPresetID || got.Guest.DefaultLookID != saved.Guest.DefaultLookID {
		t.Fatalf("a guest's choice changed the settings: %+v", got)
	}

	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartGuestShooting("plain.strip4", "", "", "bw"); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Review)
	if err := s.SetLiveLook("warm"); err == nil {
		t.Fatal("the pre-session choice changed a running session")
	}
	showsLook(t, u, true)
	sid := s.ShootState().SessionID
	view, err := s.SessionEnhancement(sid)
	if err != nil {
		t.Fatal(err)
	}
	// the operator's settings change under the session: its look stays
	s.access.booth.Store(false)
	patchEnhancement(t, s, map[string]any{"defaultPresetId": "tokyo-cool"})
	s.access.booth.Store(true)
	s.applyLive()
	time.Sleep(150 * time.Millisecond)
	showsLook(t, u, true)
	// flexible: the guest may change it during review, and the preview follows
	if _, err := s.SetSessionLook(sid, "warm", view.Revision); err != nil {
		t.Fatal(err)
	}
	showsLook(t, u, false)
	if st := s.LivePreviewStatus(); st.Metrics != nil || st.CPUPercent != 0 || st.PeakMB != 0 {
		t.Fatalf("diagnostics in Booth Mode: %+v", st)
	}
	if err := s.CancelShooting(); err != nil {
		t.Fatal(err)
	}
	// the next guest starts from the default, not from the previous choice
	showsLook(t, u, false)
	s.live.mu.Lock()
	pick := s.live.pick
	s.live.mu.Unlock()
	if pick != "" {
		t.Fatal("the choice outlived its session")
	}
}

func TestLockedBoothShowsTheOperatorsLookAndOffersNoChoice(t *testing.T) {
	s, _ := liveApp(t)
	liveOn(t, s, "noir-glam")
	s.EnterBooth()
	u := subscribe(t, liveURL(s))
	defer u.close()
	showsLook(t, u, true)
	if err := s.SetLiveLook("bw"); err == nil {
		t.Fatal("a locked booth accepted a look")
	}
	if _, err := s.PatchSettings(map[string]any{"enhancement": map[string]any{"live": map[string]any{"enabled": false}}}); !errors.Is(err, ErrBoothRestricted) {
		t.Fatal("a guest changed the live setting:", err)
	}
}

// The photographs must be the camera's, not the preview's, and the finished
// picture must be what it is without a live preview.
func TestLivePreviewTouchesNeitherPhotographsNorTheFinishedPicture(t *testing.T) {
	s, d := liveApp(t)
	liveOn(t, s, "golden-film")
	u := subscribe(t, liveURL(s))
	until(t, "processed frames", func() bool { return s.live.engine.Status().Processed > 3 })
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartShooting("plain.p57", "", ""); err != nil {
		t.Fatal(err)
	}
	sn := waitShoot(t, s, capture.Review)
	if err := s.AcceptSelectedPhotos([]int{0, 1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	read := func(id string) []byte {
		t.Helper()
		path, err := s.store.FilePath(id, "original")
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, shot := range sn.Taken {
		if !bytes.Equal(read(shot.MediaID), d.still) {
			t.Fatal("a stored original is not what the camera delivered")
		}
	}
	withPreview := read(done.ResultID)
	u.close()
	patchEnhancement(t, s, map[string]any{"live": map[string]any{"enabled": false}})
	again, err := s.ComposeSession(sn.SessionID, "plain.p57", "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(withPreview, read(again.ID)) {
		t.Fatal("the finished picture depends on the live preview")
	}
}

func TestLivePreviewYieldsToCaptureAndResumes(t *testing.T) {
	s, _ := liveApp(t)
	liveOn(t, s, "noir-glam")
	s.live.hold("capture", true)
	s.live.hold("recording", true)
	s.live.hold("capture", false)
	if !s.live.engine.Status().Yielding {
		t.Fatal("one reason ended the other")
	}
	s.live.hold("recording", false)
	if s.live.engine.Status().Yielding {
		t.Fatal("still yielding")
	}
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartShooting("plain.p57", "", ""); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Review)
	until(t, "resumed after the capture", func() bool { return !s.live.engine.Status().Yielding })
}

func TestShutdownReleasesLiveViewers(t *testing.T) {
	s, _ := liveApp(t)
	liveOn(t, s, "noir-glam")
	a, b := subscribe(t, liveURL(s)), subscribe(t, liveURL(s))
	showsLook(t, a, true)
	showsLook(t, b, true)
	if st := s.live.engine.Status(); st.Subscribers != 2 {
		t.Fatalf("%+v", st)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = s.ServiceShutdown() }()
	for _, ch := range []chan struct{}{done, a.done, b.done} {
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("shutdown hangs on a viewer")
		}
	}
}

func TestLiveLogCarriesNoTokenOrImageData(t *testing.T) {
	s, _ := liveApp(t)
	liveOn(t, s, "noir-glam")
	u := subscribe(t, liveURL(s))
	showsLook(t, u, true)
	s.logLive()
	u.close()
	until(t, "stream closed in the log", func() bool { return strings.Contains(readLogs(t, s), "live stream closed") })
	log := readLogs(t, s)
	if !strings.Contains(log, "live preview") || strings.Contains(log, s.httpd.token) {
		t.Fatal(log)
	}
}

func readLogs(t *testing.T, s *Service) string {
	t.Helper()
	var out strings.Builder
	entries, err := os.ReadDir(s.db.Layout.LogsDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, _ := os.ReadFile(s.db.Layout.LogsDir() + string(os.PathSeparator) + e.Name())
		out.Write(b)
	}
	return out.String()
}
