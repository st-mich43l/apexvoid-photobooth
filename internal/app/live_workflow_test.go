package app

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

// Whole booth workflows with the live preview running, against a SIMULATED
// camera and printer.

func healthy(t *testing.T, s *Service) {
	t.Helper()
	if st := s.live.engine.Status(); st.Errors != 0 || st.Fallbacks != 0 {
		t.Fatalf("preview errors %d, fallbacks %d", st.Errors, st.Fallbacks)
	}
}

func startBoothSession(t *testing.T, s *Service, look string) capture.Snapshot {
	t.Helper()
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartGuestShooting("plain.strip4", "", "", look); err != nil {
		t.Fatal(err)
	}
	return waitShoot(t, s, capture.Review)
}

func TestBoothSessionPrintsTheFinishedPictureWhileThePreviewRuns(t *testing.T) {
	s, d := liveApp(t)
	guestPolicyOn(t, s, enhancement.GuestSelection)
	if _, err := s.PatchSettings(map[string]any{"printerName": "Lab", "printPaper": "4x6 in"}); err != nil {
		t.Fatal(err)
	}
	s.EnterBooth()
	u := subscribe(t, liveURL(s))
	defer u.close()
	if err := s.SetLiveLook("bw"); err != nil {
		t.Fatal(err)
	}
	showsLook(t, u, true)
	sn := startBoothSession(t, s, "bw")
	if err := s.AcceptSelectedPhotos([]int{0, 1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	if _, err := s.PrintResult(done.ResultID, "tap"); err != nil {
		t.Fatal(err)
	}
	fp := printerOf(t, s)
	path, err := s.store.FilePath(done.ResultID, "original")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// two-up printing may place the strip on a sheet, so only a plain strip
	// job is compared byte for byte
	if fp.n() != 1 {
		t.Fatal("not printed")
	}
	if fp.submits[0].File == path && !bytes.Equal(fp.files[0], stored) {
		t.Fatal("the printer received something else than the stored picture")
	}
	for _, shot := range sn.Taken {
		p, err := s.store.FilePath(shot.MediaID, "original")
		if err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, d.still) {
			t.Fatal("an original changed", err)
		}
	}
	showsLook(t, u, false) // a finished session's choice is not carried on
	healthy(t, s)
}

// A Canon body stops its EVF while it takes a still.
func TestCanonLikeStreamPausesForCaptureAndResumes(t *testing.T) {
	s, d := liveApp(t)
	d.pause = 900 * time.Millisecond
	guestPolicyOn(t, s, enhancement.GuestSelection)
	s.EnterBooth()
	u := subscribe(t, liveURL(s))
	defer u.close()
	if err := s.SetLiveLook("bw"); err != nil {
		t.Fatal(err)
	}
	showsLook(t, u, true)
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartGuestShooting("plain.strip4", "", "", "bw"); err != nil {
		t.Fatal(err)
	}
	waitShoot(t, s, capture.Capturing)
	time.Sleep(200 * time.Millisecond) // whatever was in flight arrives
	before := u.count()
	if !s.live.engine.Status().Yielding {
		t.Fatal("not yielding to the capture")
	}
	if err := s.SetLiveLook("warm"); err == nil {
		t.Fatal("the look of a running session was changed")
	}
	time.Sleep(300 * time.Millisecond)
	if got := u.count(); got != before {
		t.Fatalf("%d frames while the camera sent none", got-before)
	}
	waitShoot(t, s, capture.Review)
	until(t, "frames after the capture", func() bool { return u.count() > before+5 })
	showsLook(t, u, true)
	healthy(t, s)
}

func TestRapidLookChangesEndOnTheLastChoice(t *testing.T) {
	s, _ := liveApp(t)
	guestPolicyOn(t, s, enhancement.GuestFlexible)
	s.EnterBooth()
	u := subscribe(t, liveURL(s))
	defer u.close()
	showsLook(t, u, false)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // status polling alongside, as the operator screen does
		defer wg.Done()
		for i := 0; i < 100; i++ {
			s.LivePreviewStatus()
			time.Sleep(time.Millisecond)
		}
	}()
	for i := 0; i < 80; i++ {
		id := []string{"warm", "bw"}[i%2]
		if err := s.SetLiveLook(id); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	wg.Wait()
	showsLook(t, u, true)
	seen := u.count()
	until(t, "twenty more frames", func() bool {
		if b := u.frame(); b != nil && !monochrome(t, b) {
			t.Fatal("a frame of an earlier choice came after the last one")
		}
		return u.count() >= seen+20
	})
	healthy(t, s)
}

func TestStaleOrForeignRequestsLeaveThePreviewAlone(t *testing.T) {
	s, _ := liveApp(t)
	guestPolicyOn(t, s, enhancement.GuestFlexible)
	s.EnterBooth()
	u := subscribe(t, liveURL(s))
	defer u.close()
	if err := s.SetLiveLook("bw"); err != nil {
		t.Fatal(err)
	}
	startBoothSession(t, s, "bw")
	sid := s.ShootState().SessionID
	view, err := s.SessionEnhancement(sid)
	if err != nil {
		t.Fatal(err)
	}
	showsLook(t, u, true)
	if _, err := s.SetSessionLook(sid, "warm", view.Revision+5); err == nil {
		t.Fatal("a stale revision was accepted")
	}
	if _, err := s.SetSessionLook("20200101-000000-aaaa", "warm", view.Revision); err == nil {
		t.Fatal("a foreign session was accepted")
	}
	if _, err := s.SessionEnhancement("20200101-000000-aaaa"); err == nil {
		t.Fatal("a foreign session was readable")
	}
	time.Sleep(200 * time.Millisecond)
	showsLook(t, u, true)
	healthy(t, s)
}

func TestLeavingBoothRestoresTheOperatorsStyle(t *testing.T) {
	s, _ := liveApp(t)
	guestPolicyOn(t, s, enhancement.GuestSelection) // operator style: golden-film
	u := subscribe(t, liveURL(s))
	defer u.close()
	for i := 0; i < 5; i++ {
		s.EnterBooth()
		if err := s.SetLiveLook("bw"); err != nil {
			t.Fatal(err)
		}
		showsLook(t, u, true)
		if v := s.LeaveBooth(""); !v.OK {
			t.Fatalf("%+v", v)
		}
		showsLook(t, u, false)
		if err := s.SetLiveLook(""); err != nil {
			t.Fatal(err)
		}
	}
	if st := s.LivePreviewStatus(); st.Metrics == nil {
		t.Fatal("no diagnostics for the operator")
	}
	healthy(t, s)
}

// Guest thumbnails and the Studio render while the preview runs.
func TestPreviewRunsAlongsideThumbnailAndStudioRendering(t *testing.T) {
	s, _ := liveApp(t)
	guestPolicyOn(t, s, enhancement.GuestSelection)
	u := subscribe(t, liveURL(s))
	defer u.close()
	showsLook(t, u, false)
	before := u.count()
	options := s.GuestEnhancementOptions()
	var wg sync.WaitGroup
	for _, look := range options.Looks {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			res, err := http.Get(s.httpd.base + "/guest/card?t=" + s.httpd.token + "&w=480&look=" + id + "&s=" + options.Sample)
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			if b, _ := io.ReadAll(res.Body); res.StatusCode != 200 || len(b) == 0 {
				t.Errorf("card %s: %d, %d bytes", id, res.StatusCode, len(b))
			}
		}(look.ID)
	}
	for i := int64(1); i <= 4; i++ {
		out, err := s.RenderStudioPreview(StudioPreviewRequest{Source: "sample", Seq: i, Width: 960,
			Look: StudioLook{Enabled: true, DefaultPresetID: "noir-glam", DefaultIntensity: 1, Beauty: s.settings.Get().Enhancement.Beauty}})
		if err != nil || out.AfterKey == "" {
			t.Fatal("studio render", err, out)
		}
	}
	wg.Wait()
	until(t, "the preview kept going", func() bool { return u.count() > before+10 })
	showsLook(t, u, false) // a Studio draft does not change the booth preview
	healthy(t, s)
}

// Video is recorded by the camera driver from its own stream; the preview only
// makes room while it runs.
func TestRecordingKeepsThePreviewOnScreenOnly(t *testing.T) {
	s, _ := liveApp(t)
	liveOn(t, s, "noir-glam")
	u := subscribe(t, liveURL(s))
	defer u.close()
	showsLook(t, u, true)
	s.setVideo(func(v *VideoState) { v.State = "recording" })
	if !s.live.engine.Status().Yielding {
		t.Fatal("not yielding while recording")
	}
	n := u.count()
	until(t, "preview during the recording", func() bool { return u.count() > n+3 })
	raw := subscribe(t, s.httpd.base+"/preview.mjpg?t="+s.httpd.token)
	defer raw.close()
	until(t, "camera frames", func() bool { return raw.count() > 0 })
	if b := raw.frame(); monochrome(t, b) {
		t.Fatal("the camera's own stream was graded")
	} else if _, ok := stampOf(b); !ok {
		t.Fatal("the camera's own stream was re-encoded")
	}
	s.setVideo(func(v *VideoState) { v.State = "idle" })
	if s.live.engine.Status().Yielding {
		t.Fatal("still yielding")
	}
	healthy(t, s)
}
