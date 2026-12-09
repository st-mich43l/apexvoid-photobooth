package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"io/fs"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/live"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// centreModel is a stand-in for the live models: one face in the middle of
// whatever it is shown. It tests the application's use of the analysis, not what
// the models can find.
type centreModel struct{ calls, closed atomic.Int64 }

func (m *centreModel) Faces(_ context.Context, img *image.NRGBA, region image.Rectangle) ([]vision.Face, error) {
	m.calls.Add(1)
	if region != img.Rect {
		return nil, nil
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	f := vision.Face{Bounds: image.Rect(w*3/8, h/4, w*5/8, h*3/4), Confidence: 0.95}
	for range 6 {
		f.Landmarks = append(f.Landmarks, vision.Landmark{X: float32(w) / 2, Y: float32(h) / 2})
	}
	return []vision.Face{f}, nil
}

func (m *centreModel) Skin(_ context.Context, _ *image.NRGBA, f vision.Face) (vision.SkinRegion, error) {
	m.calls.Add(1)
	a := image.NewGray(f.Bounds)
	for i := range a.Pix {
		a.Pix[i] = 255
	}
	return vision.SkinRegion{Alpha: a, Support: 1}, nil
}

func (m *centreModel) Close() error { m.closed.Add(1); return nil }

// faceApp is a stream app whose camera shows a still, textured grey scene the
// tracker can follow.
func faceApp(t *testing.T) (*Service, *streamDriver, *centreModel) {
	t.Helper()
	d := newStreamDriver(t, 640, 480, 30)
	r := rand.New(rand.NewSource(3))
	img := image.NewGray(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y += 8 {
		for x := 0; x < 640; x += 8 {
			v := uint8(60 + r.Intn(130))
			for dy := 0; dy < 8; dy++ {
				for dx := 0; dx < 8; dx++ {
					img.Pix[(y+dy)*img.Stride+x+dx] = v
				}
			}
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	d.frames = [][]byte{b.Bytes()}
	s := newStreamApp(t, d)
	m := &centreModel{}
	s.faceOverride = func() (live.FaceModel, error) { return m, nil }
	return s, d, m
}

func facesURL(s *Service) string {
	return s.httpd.base + "/faces.mjpg?boxes=1&marks=1&tracks=1&skin=1&protected=1&t=" + s.httpd.token
}

func faceStatus(t *testing.T, s *Service) live.FaceStatus {
	t.Helper()
	st, err := s.FacialAnalysisStatus()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// tinted reports that the middle of a diagnostic picture carries the skin overlay.
func tinted(t *testing.T, b []byte) bool {
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	size := img.Bounds().Size()
	r, g, _, _ := img.At(size.X*7/16, size.Y*3/8).RGBA()
	return int(g>>8) > int(r>>8)+40
}

func masked(t *testing.T, s *Service, u *subscriber) {
	t.Helper()
	until(t, "a face with a skin region", func() bool {
		st := faceStatus(t, s)
		return st.Tracked == 1 && st.Masked == 1 && u.frame() != nil && tinted(t, u.frame())
	})
}

func TestFacialAnalysisRunsOnlyWhileTheOperatorWatches(t *testing.T) {
	s, _, m := faceApp(t)
	plain := subscribe(t, liveURL(s))
	defer plain.close()
	until(t, "preview", func() bool { return plain.count() > 5 })
	if st := faceStatus(t, s); st.State != live.FacesOff || m.calls.Load() != 0 {
		t.Fatalf("the ordinary preview started analysis: %s, %d calls", st.State, m.calls.Load())
	}

	view := subscribe(t, facesURL(s))
	masked(t, s, view)
	// the camera's preview is untouched: colour is off, so these are its own bytes
	n := plain.count()
	until(t, "preview goes on", func() bool { return plain.count() > n+10 })
	if _, ok := stampOf(plain.frame()); !ok {
		t.Error("the preview other screens show was re-encoded because the operator looked at faces")
	}

	view.close()
	until(t, "analysis stops with the view", func() bool { return faceStatus(t, s).State == live.FacesOff })
	// a call already running when the view closed may finish (the models cannot be
	// interrupted mid-inference); once it has, nothing new may start
	calls := m.calls.Load()
	for settled := 0; settled < 3; {
		time.Sleep(100 * time.Millisecond)
		if now := m.calls.Load(); now != calls {
			calls, settled = now, 0
		} else {
			settled++
		}
	}
	time.Sleep(400 * time.Millisecond)
	if got := faceStatus(t, s); m.calls.Load() != calls || len(got.Tracks) != 0 || got.Detected != 0 {
		t.Errorf("after closing: %d more model calls, %+v", m.calls.Load()-calls, got)
	}
}

func TestFacialDiagnosticsAreRefusedToGuests(t *testing.T) {
	s, _, m := faceApp(t)
	view := subscribe(t, facesURL(s))
	defer view.close()
	masked(t, s, view)

	s.EnterBooth()
	select {
	case <-view.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the diagnostic stream stayed open in Booth Mode")
	}
	if _, err := s.FacialAnalysisStatus(); !errors.Is(err, ErrBoothRestricted) {
		t.Errorf("status in Booth Mode: %v", err)
	}
	for _, url := range []string{facesURL(s), s.httpd.base + "/faces.mjpg?boxes=1"} {
		res, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64))
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%d for a guest", res.StatusCode)
		}
	}
	// the guest's own preview runs, and analyses nothing
	time.Sleep(200 * time.Millisecond)
	calls := m.calls.Load()
	guest := subscribe(t, liveURL(s))
	defer guest.close()
	until(t, "guest preview", func() bool { return guest.count() > 10 })
	if m.calls.Load() != calls {
		t.Error("faces were analysed for a guest")
	}
	if p := s.LeaveBooth(""); !p.OK {
		t.Fatal("could not leave")
	}
	if st := faceStatus(t, s); st.State != live.FacesOff || len(st.Tracks) != 0 {
		t.Errorf("facial state survived Booth Mode: %+v", st)
	}
}

func TestFacialStateDoesNotSurviveACameraRestart(t *testing.T) {
	s, d, _ := faceApp(t)
	view := subscribe(t, facesURL(s))
	defer view.close()
	masked(t, s, view)
	d.setPresent(false)
	until(t, "faces forgotten with the camera", func() bool { return len(faceStatus(t, s).Tracks) == 0 })
	d.setPresent(true)
	until(t, "camera back", func() bool { return s.mgr.Camera() != nil })
	if err := s.StartLiveView(); err != nil {
		t.Fatal(err)
	}
	masked(t, s, view)
	if got := faceStatus(t, s).Tracks[0].Track; got != 1 {
		t.Errorf("track numbers carried over to a new stream: %d", got)
	}
}

func TestUnavailableModelsLeaveThePreviewWorking(t *testing.T) {
	s, _, _ := faceApp(t)
	s.faceOverride = func() (live.FaceModel, error) { return nil, vision.ErrUnavailable }
	liveOn(t, s, "noir-glam")
	colour := subscribe(t, liveURL(s))
	defer colour.close()
	view := subscribe(t, facesURL(s))
	defer view.close()
	until(t, "unavailable", func() bool { return faceStatus(t, s).State == live.FacesUnavailable })
	showsLook(t, colour, true)
	n := view.count()
	until(t, "the diagnostic view still shows the camera", func() bool { return view.count() > n+5 })
	healthy(t, s)
}

func TestCaptureAndOriginalsAreUnaffectedByFacialAnalysis(t *testing.T) {
	s, d, _ := faceApp(t)
	if _, err := s.PatchSettings(map[string]any{"printerName": "Lab", "printPaper": "4x6 in", "printTwoUp": "off"}); err != nil {
		t.Fatal(err)
	}
	view := subscribe(t, facesURL(s))
	defer view.close()
	masked(t, s, view)
	if pictures := mediaFiles(t, s, ".jpg", ".jpeg", ".png"); len(pictures) != 0 {
		t.Fatalf("watching faces wrote pictures: %v", pictures)
	}

	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartShooting("plain.strip4", "", ""); err != nil {
		t.Fatal(err)
	}
	sn := waitShoot(t, s, capture.Review)
	if err := s.AcceptSelectedPhotos([]int{0, 1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	if _, err := s.PrintResult(done.ResultID, "tap"); err != nil {
		t.Fatal(err)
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
	path, err := s.store.FilePath(done.ResultID, "original")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if fp := printerOf(t, s); fp.n() != 1 || !bytes.Equal(fp.files[0], stored) {
		t.Fatal("the printer did not get the stored picture")
	}
	// nothing facial is written down: not in the log, the settings or the database
	for _, f := range mediaFiles(t, s, ".log", ".json", ".db", ".db-wal") {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"landmark", "Landmark", "skinMask", "skin_mask", "faceBox", "face_box", "trackId", "track_id"} {
			if bytes.Contains(b, []byte(word)) {
				t.Errorf("%s mentions %q", filepath.Base(f), word)
			}
		}
	}
	healthy(t, s)
}

// mediaFiles lists the files of the library with one of the extensions.
func mediaFiles(t *testing.T, s *Service, extensions ...string) []string {
	t.Helper()
	var out []string
	root := s.settings.Get().MediaDir
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() && slices.Contains(extensions, filepath.Ext(path)) {
			out = append(out, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
