//go:build windows && amd64 && embedvision

package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/st-mich43l/apexvoid-photobooth/internal/camera"
	"github.com/st-mich43l/apexvoid-photobooth/internal/camera/mock"
	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/printing"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// PE-4 integration journeys: the real service, capture engine, compositor and
// bundled skin runtime, driven through the same calls the booth makes. The
// camera is the simulated one handing out licensed public portraits, and the
// printer is a stand-in: nothing here is camera or printer hardware evidence.

var journeyFixtures = []string{"portrait-cc-by-2.0.jpg", "two-faces-cc-by-sa-4.0.jpg", "portrait-woman-cc-by-2.0.jpg", "bearded-man-cc-by-sa-4.0.jpg"}

type portraitDriver struct {
	*mock.Driver
	photos [][]byte
	n      atomic.Int64
	fail   atomic.Bool // the next capture reports a lost camera
}

func (*portraitDriver) Name() string { return "portraits" }
func portraitInfo() camera.DeviceInfo {
	return camera.DeviceInfo{ID: "portraits-0", Name: "SIMULATED portrait camera", Driver: "portraits", Simulated: true, Kind: camera.KindSimulated}
}
func (*portraitDriver) Discover(context.Context) ([]camera.DeviceInfo, error) {
	return []camera.DeviceInfo{portraitInfo()}, nil
}
func (d *portraitDriver) Open(camera.DeviceInfo) (camera.Camera, error) {
	c, err := d.Driver.Open(portraitInfo())
	if err != nil {
		return nil, err
	}
	return &portraitCamera{Camera: c, d: d}, nil
}

type portraitCamera struct {
	camera.Camera
	d *portraitDriver
}

func (*portraitCamera) Info() camera.DeviceInfo { return portraitInfo() }
func (c *portraitCamera) Capture(ctx context.Context) (camera.Photo, error) {
	if c.d.fail.CompareAndSwap(true, false) {
		return camera.Photo{}, camera.Errf(camera.CodeDisconnected, "", nil, "simulated USB loss")
	}
	p, err := c.Camera.Capture(ctx)
	if err != nil {
		return p, err
	}
	p.Data = c.d.photos[int(c.d.n.Add(1)-1)%len(c.d.photos)]
	return p, nil
}

type journey struct {
	t       *testing.T
	s       *Service
	cam     *portraitDriver
	printer *fakePrinter
}

func newJourney(t *testing.T) *journey {
	t.Helper()
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the ephemeral licensed-fixture directory")
	}
	cam := &portraitDriver{Driver: mock.NewDriver()}
	for _, name := range journeyFixtures {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		cam.photos = append(cam.photos, data)
	}
	dir := t.TempDir()
	cfg := filepath.Join(t.TempDir(), "settings.json")
	sm, _ := settings.Load(cfg)
	st := sm.Get()
	st.MediaDir, st.CountdownSeconds, st.Shots, st.PrinterName, st.PrintPaper = dir, 1, 8, "Lab", "4x6 in"
	if err := sm.Save(st); err != nil {
		t.Fatal(err)
	}
	pr := newFakePrinter()
	s, err := New(Options{Version: "test", ConfigPath: cfg, Tick: 150 * time.Millisecond, SkipRestore: true, PrintDriver: pr,
		DisableDriver: map[string]bool{"canon-edsdk": true, "uvc": true, "mock": true}, ExtraDrivers: []camera.Driver{cam}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.ServiceShutdown() })
	if err := s.ConnectCamera("portraits-0"); err != nil {
		t.Fatal(err)
	}
	if st := s.SkinEnhancementStatus(); st.State != "ready" {
		t.Fatalf("the bundled skin runtime must load: %+v", st)
	}
	for _, id := range []string{"plain.strip4", "plain.sheet4"} {
		if err := s.tpl.SetEnabled(id, true); err != nil {
			t.Fatal(err)
		}
	}
	return &journey{t: t, s: s, cam: cam, printer: pr}
}

func (j *journey) policy(mode string) {
	j.t.Helper()
	st := j.s.settings.Get()
	st.Enhancement.Guest = settings.GuestPolicy{Mode: mode, AllowOriginal: true, ShowEnhancedThumbnails: true, DefaultLookID: "glow",
		Looks: []settings.GuestLook{
			{ID: "warm", PresetID: "seoul-soft", Intensity: 0.8, Beauty: "off"},
			{ID: "glow", PresetID: "seoul-soft", Intensity: 0.8, Beauty: "natural"},
			{ID: "skin", PresetID: "original", Intensity: 1, Beauty: "soft"},
			{ID: "noir", PresetID: "noir-glam", Intensity: 1, Beauty: "studio"},
		}}
	if err := j.s.settings.Save(st); err != nil {
		j.t.Fatal(err)
	}
}

func (j *journey) wait(want capture.State) capture.Snapshot {
	j.t.Helper()
	for i := 0; i < 24000; i++ {
		if sn := j.s.ShootState(); sn.State == want {
			return sn
		}
		time.Sleep(5 * time.Millisecond)
	}
	j.t.Fatalf("timeout waiting for %s: %+v", want, j.s.ShootState())
	return capture.Snapshot{}
}

func (j *journey) shoot(frame, look string) capture.Snapshot {
	j.t.Helper()
	_ = j.s.StartPreview()
	var err error
	if look == "" {
		err = j.s.StartShooting(frame, "", "")
	} else {
		err = j.s.StartGuestShooting(frame, "", "", look)
	}
	if err != nil {
		j.t.Fatal(err)
	}
	rv := j.wait(capture.Review)
	if len(rv.Taken) != 8 {
		j.t.Fatalf("8 candidates expected: %d", len(rv.Taken))
	}
	return rv
}

func (j *journey) approve(sessionID string, revision int, slots []int, wantStatus string) (capture.Snapshot, []byte) {
	j.t.Helper()
	p, err := j.s.GenerateCompositionPreview(sessionID, revision, slots)
	if err != nil || p.Status != wantStatus {
		j.t.Fatalf("preview: %+v %v (want %s)", p, err, wantStatus)
	}
	shown, err := j.s.compositionDraft(sessionID, p.Key)
	if err != nil {
		j.t.Fatal(err)
	}
	if err := j.s.ConfirmComposition(sessionID, revision, p.Key); err != nil {
		j.t.Fatal(err)
	}
	done := j.wait(capture.Completed)
	if done.ResultID == "" || done.Warning != "" {
		j.t.Fatalf("%+v", done)
	}
	if !bytes.Equal(fileBytes(j.t, j.s, done.ResultID, "original"), shown) {
		j.t.Fatal("saved composition differs from the approved preview")
	}
	j.evidence(done.ResultID)
	return done, shown
}

// evidence keeps composition samples for visual review when asked to.
func (j *journey) evidence(resultID string) {
	dir := os.Getenv("PE4_EVIDENCE_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		j.t.Fatal(err)
	}
	name := strings.NewReplacer("/", "-", " ", "-").Replace(strings.TrimPrefix(j.t.Name(), "TestGuestJourneys/"))
	if err := os.WriteFile(filepath.Join(dir, name+"-"+resultID[:6]+".jpg"), fileBytes(j.t, j.s, resultID, "original"), 0o600); err != nil {
		j.t.Fatal(err)
	}
}

func (j *journey) done() {
	j.t.Helper()
	if err := j.s.ResetShooting(); err != nil {
		j.t.Fatal(err)
	}
}

func TestGuestJourneys(t *testing.T) {
	for _, layout := range []struct{ name, frame string }{{"locked 2x6", "plain.strip4"}, {"locked 4x6", "plain.sheet4"}} {
		t.Run(layout.name, func(t *testing.T) {
			j := newJourney(t)
			st := j.s.settings.Get()
			natural, _ := enhancement.BeautyProfile("natural")
			st.Enhancement.Enabled, st.Enhancement.Beauty = true, natural
			if err := j.s.settings.Save(st); err != nil {
				t.Fatal(err)
			}
			if o := j.s.GuestEnhancementOptions(); o.Mode != enhancement.GuestLocked {
				t.Fatalf("%+v", o)
			}
			j.shoot(layout.frame, "")
			if err := j.s.AcceptSelectedPhotos([]int{0, 1, 2, 3}); err != nil {
				t.Fatal(err)
			}
			done := j.wait(capture.Completed)
			if r := record(t, j.s, done.ResultID); !r.Applied || !r.BeautyApplied || r.BeautyFallback != "" {
				t.Fatalf("%+v", r)
			}
			j.evidence(done.ResultID)
		})
	}
	t.Run("selection colour only", func(t *testing.T) {
		j := newJourney(t)
		j.policy(enhancement.GuestSelection)
		rv := j.shoot("plain.strip4", "warm")
		done, _ := j.approve(rv.SessionID, 1, []int{1, 0, 3, 2}, "applied")
		if r := record(t, j.s, done.ResultID); !r.Applied || r.BeautyApplied || r.PresetID != "seoul-soft" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("selection beauty only", func(t *testing.T) {
		j := newJourney(t)
		j.policy(enhancement.GuestSelection)
		rv := j.shoot("plain.sheet4", "skin")
		done, _ := j.approve(rv.SessionID, 1, []int{0, 1, 2, 3}, "applied")
		if r := record(t, j.s, done.ResultID); !r.BeautyApplied || r.BeautyProfile != "soft" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("flexible change after capture", func(t *testing.T) {
		j := newJourney(t)
		j.policy(enhancement.GuestFlexible)
		rv := j.shoot("plain.strip4", "warm")
		v, err := j.s.SetSessionLook(rv.SessionID, "noir", 1)
		if err != nil {
			t.Fatal(err)
		}
		done, _ := j.approve(rv.SessionID, v.Revision, []int{4, 5, 6, 7}, "applied")
		if r := record(t, j.s, done.ResultID); r.PresetID != "noir-glam" || !r.BeautyApplied {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("flexible change after final preview", func(t *testing.T) {
		j := newJourney(t)
		j.policy(enhancement.GuestFlexible)
		rv := j.shoot("plain.sheet4", "glow")
		slots := []int{3, 2, 1, 0}
		first, err := j.s.GenerateCompositionPreview(rv.SessionID, 1, slots)
		if err != nil {
			t.Fatal(err)
		}
		before, _ := j.s.compositionDraft(rv.SessionID, first.Key)
		v, err := j.s.SetSessionLook(rv.SessionID, "warm", 1)
		if err != nil {
			t.Fatal(err)
		}
		_, after := j.approve(rv.SessionID, v.Revision, slots, "applied")
		if bytes.Equal(before, after) {
			t.Fatal("the picture must follow the new look")
		}
	})
	t.Run("skin runtime pinned to other assets falls back to colour", func(t *testing.T) {
		j := newJourney(t)
		j.policy(enhancement.GuestSelection)
		rv := j.shoot("plain.strip4", "glow")
		snap, err := j.s.sessionSnapshot(rv.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		model := *snap.BeautyModel
		model.DetectorSHA256 = strings.Repeat("0", 64)
		snap.BeautyModel = &model
		if err := j.s.store.SetEnhancement(rv.SessionID, snap.String()); err != nil {
			t.Fatal(err)
		}
		done, _ := j.approve(rv.SessionID, 1, []int{0, 1, 2, 3}, "color_only")
		if r := record(t, j.s, done.ResultID); r.BeautyApplied || r.BeautyFallback != "beauty_model_unavailable" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("camera recovery keeps the look", func(t *testing.T) {
		j := newJourney(t)
		j.policy(enhancement.GuestSelection)
		_ = j.s.StartPreview()
		j.cam.fail.Store(true)
		if err := j.s.StartGuestShooting("plain.strip4", "", "", "glow"); err != nil {
			t.Fatal(err)
		}
		rv := j.wait(capture.Review)
		if len(rv.Taken) != 8 {
			t.Fatalf("%+v", rv)
		}
		if v, err := j.s.SessionEnhancement(rv.SessionID); err != nil || v.LookID != "glow" {
			t.Fatalf("%+v %v", v, err)
		}
		j.approve(rv.SessionID, 1, []int{0, 1, 2, 3}, "applied")
	})
	t.Run("printer refusal then print of the approved picture", func(t *testing.T) {
		j := newJourney(t)
		j.policy(enhancement.GuestSelection)
		rv := j.shoot("plain.sheet4", "glow")
		done, shown := j.approve(rv.SessionID, 1, []int{0, 1, 2, 3}, "applied")
		if len(j.printer.submits) != 0 {
			t.Fatal("approving must not print")
		}
		st := j.s.settings.Get()
		st.PrinterName = "Missing printer"
		if err := j.s.settings.Save(st); err != nil {
			t.Fatal(err)
		}
		if job, err := j.s.PrintResult(done.ResultID, "req-refused-0001"); err == nil && job.Status != printing.StatusFailed {
			t.Fatalf("%+v", job)
		}
		if len(j.printer.submits) != 0 {
			t.Fatal("a refused job must not reach the printer")
		}
		st.PrinterName = "Lab"
		if err := j.s.settings.Save(st); err != nil {
			t.Fatal(err)
		}
		// the operator changes the looks; the stored picture is printed, not re-made
		st.Enhancement.Guest.Looks = nil
		if err := j.s.settings.Save(st); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := j.s.PrintResult(done.ResultID, "req-approved-0001"); err != nil {
				t.Fatal(err)
			}
		}
		if len(j.printer.submits) != 1 {
			t.Fatalf("one tap, one print: %d", len(j.printer.submits))
		}
		if !bytes.Equal(fileBytes(t, j.s, done.ResultID, "original"), shown) {
			t.Fatal("printing changed the stored picture")
		}
	})
	t.Run("consecutive guests", func(t *testing.T) {
		j := newJourney(t)
		j.policy(enhancement.GuestFlexible)
		var previous string
		for guest, look := range []string{"noir", "", "skin", ""} {
			_ = j.s.StartPreview()
			if err := j.s.StartGuestShooting("plain.strip4", "", "", look); err != nil {
				t.Fatal(err)
			}
			rv := j.wait(capture.Review)
			v, err := j.s.SessionEnhancement(rv.SessionID)
			if err != nil || v.Revision != 1 || (look == "" && v.LookID != "glow") {
				t.Fatalf("guest %d: %+v %v", guest, v, err)
			}
			if previous != "" {
				if _, err := j.s.SessionEnhancement(previous); err == nil {
					t.Fatalf("guest %d can see the previous session", guest)
				}
			}
			j.approve(rv.SessionID, 1, []int{0, 1, 2, 3}, "applied")
			previous = rv.SessionID
			j.done()
		}
	})
}

// ---- measurements --------------------------------------------------------

type processMemoryCounters struct {
	cb, pageFaults                                                 uint32
	peakWorkingSet, workingSet, qppp, qpp, qpnpp, qnpp, pf, peakPF uintptr
}

func processStats(t *testing.T) (peakMB float64, cpu time.Duration) {
	t.Helper()
	var m processMemoryCounters
	m.cb = uint32(unsafe.Sizeof(m))
	proc := windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	if r, _, err := proc.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&m)), uintptr(m.cb)); r == 0 {
		t.Fatal(err)
	}
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &c, &e, &k, &u); err != nil {
		t.Fatal(err)
	}
	ticks := func(f windows.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return float64(m.peakWorkingSet) / (1 << 20), time.Duration((ticks(k) + ticks(u)) * 100)
}

func percentiles(d []time.Duration) string {
	if len(d) == 0 {
		return "no samples"
	}
	slices.Sort(d)
	at := func(p float64) float64 { return float64(d[int(p*float64(len(d)-1)+0.5)].Microseconds()) / 1000 }
	return fmt.Sprintf("n=%d p50=%.0fms p95=%.0fms max=%.0fms", len(d), at(0.5), at(0.95), at(1))
}

// TestGuestPerformance reports timings on this computer; it asserts no budget.
func TestGuestPerformance(t *testing.T) {
	j := newJourney(t)
	j.policy(enhancement.GuestFlexible)
	ctx := context.Background()
	timed := func(f func() error) time.Duration {
		start := time.Now()
		if err := f(); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	var coldCard, warmCard []time.Duration
	for _, pass := range []*[]time.Duration{&coldCard, &warmCard} {
		for _, l := range j.s.GuestEnhancementOptions().Looks {
			*pass = append(*pass, timed(func() error { _, err := j.s.guestCard(ctx, "", l.ID, 480); return err }))
		}
	}
	t.Logf("look card, first render:  %s", percentiles(coldCard))
	t.Logf("look card, cached:        %s", percentiles(warmCard))

	// capture cadence with and without background thumbnails
	cadence := func(thumbs bool) time.Duration {
		st := j.s.settings.Get()
		st.Enhancement.Guest.ShowEnhancedThumbnails = thumbs
		if err := j.s.settings.Save(st); err != nil {
			t.Fatal(err)
		}
		_ = j.s.StartPreview()
		start := time.Now()
		if err := j.s.StartGuestShooting("plain.strip4", "", "", "glow"); err != nil {
			t.Fatal(err)
		}
		j.wait(capture.Review)
		d := time.Since(start)
		if err := j.s.CancelShooting(); err != nil {
			t.Fatal(err)
		}
		j.done()
		return d
	}
	var with, without []time.Duration
	for range 3 {
		without = append(without, cadence(false))
		with = append(with, cadence(true))
	}
	t.Logf("8 shots, no thumbnails:   %s", percentiles(without))
	t.Logf("8 shots, with thumbnails: %s", percentiles(with))

	var cold, warm, switched, compose []time.Duration
	peakBefore, cpuBefore := processStats(t)
	begin := time.Now()
	for range 5 {
		// thumbnails off here, so the first request really is the first render
		st := j.s.settings.Get()
		st.Enhancement.Guest.ShowEnhancedThumbnails = false
		if err := j.s.settings.Save(st); err != nil {
			t.Fatal(err)
		}
		rv := j.shoot("plain.strip4", "glow")
		thumb := func(revision int, into *[]time.Duration) {
			for _, shot := range rv.Taken {
				*into = append(*into, timed(func() error {
					_, err := j.s.guestPhotoPreview(ctx, rv.SessionID, shot.MediaID, revision, guestThumbW)
					return err
				}))
			}
		}
		thumb(1, &cold)
		thumb(1, &warm)
		v, err := j.s.SetSessionLook(rv.SessionID, "noir", 1)
		if err != nil {
			t.Fatal(err)
		}
		thumb(v.Revision, &switched) // analysis is reused, only the pixels change
		compose = append(compose, timed(func() error {
			_, err := j.s.GenerateCompositionPreview(rv.SessionID, v.Revision, []int{0, 1, 2, 3})
			return err
		}))
		if err := j.s.CancelShooting(); err != nil {
			t.Fatal(err)
		}
		j.done()
	}
	peak, cpu := processStats(t)
	t.Logf("thumbnail, new photo:     %s", percentiles(cold))
	t.Logf("thumbnail, cached:        %s", percentiles(warm))
	t.Logf("thumbnail, vibe switched: %s", percentiles(switched))
	t.Logf("4-photo composition:      %s", percentiles(compose))
	t.Logf("5 sessions: wall %.1fs, process CPU %.1fs, peak working set %.0f MB (before %.0f MB)", time.Since(begin).Seconds(), (cpu - cpuBefore).Seconds(), peak, peakBefore)
}
