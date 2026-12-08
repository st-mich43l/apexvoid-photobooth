package app

import (
	"bytes"
	"fmt"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/camera"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
)

// newStreamApp is the real application with the simulated stream camera
// connected and its live view on.
func newStreamApp(t testing.TB, d *streamDriver) *Service {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "settings.json")
	sm, _ := settings.Load(cfg)
	st := sm.Get()
	st.MediaDir, st.CountdownSeconds, st.Shots = t.TempDir(), 1, 1
	if err := sm.Save(st); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Version: "test", ConfigPath: cfg, Tick: 5 * time.Millisecond, SkipRestore: true, ExtraDrivers: []camera.Driver{d},
		DisableDriver: map[string]bool{"canon-edsdk": true, "uvc": true, "mock": true}, PrintDriver: newFakePrinter()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.ServiceShutdown() })
	s.mgr.ReconnectInterval = 100 * time.Millisecond
	if err := s.tpl.SetEnabled("plain.p57", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListCameras(); err != nil {
		t.Fatal(err)
	}
	if err := s.ConnectCamera("streamsim-0"); err != nil {
		t.Fatal(err)
	}
	if err := s.StartLiveView(); err != nil {
		t.Fatal(err)
	}
	return s
}

func quantiles(d []time.Duration) (p50, p95 float64) {
	if len(d) == 0 {
		return 0, 0
	}
	d = slices.Clone(d)
	slices.Sort(d)
	at := func(p float64) float64 { return float64(d[int(p*float64(len(d)-1)+0.5)].Microseconds()) / 1000 }
	return at(0.5), at(0.95)
}

func until(t testing.TB, what string, f func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !f() {
		if time.Since(start) > 30*time.Second {
			t.Fatalf("timeout: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
	return time.Since(start)
}

func envSeconds(name string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(name)); err == nil {
		return d
	}
	return def
}

var liveSizes = []struct{ w, h int }{{640, 480}, {1280, 720}, {1920, 1080}}

// TestLivePreviewBaseline measures the preview as the camera delivers it, with
// no processing. Run with LIVE_BENCH=1. The camera is simulated and the client
// is this process, so CPU and memory include reading the streams; it is not
// camera or web view evidence.
func TestLivePreviewBaseline(t *testing.T) {
	if os.Getenv("LIVE_BENCH") == "" {
		t.Skip("set LIVE_BENCH=1")
	}
	window := envSeconds("LIVE_BENCH_WINDOW", 8*time.Second)
	t.Logf("%s/%s, %d logical CPUs, %v per measurement, source 30 fps (SIMULATED)", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), window)
	for _, size := range liveSizes {
		d := newStreamDriver(t, size.w, size.h, 30)
		s := newStreamApp(t, d)
		// timed in bulk: the Windows clock is too coarse for one small frame
		start := time.Now()
		for i := 0; i < 60; i++ {
			if _, err := jpeg.Decode(bytes.NewReader(d.frames[i%len(d.frames)])); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("%dx%d: frame %d KB, Go JPEG decode mean %.1f ms", size.w, size.h, len(d.frames[0])>>10, float64(time.Since(start).Microseconds())/60000)
		for _, n := range []int{1, 3} {
			var subs []*subscriber
			for i := 0; i < n; i++ {
				subs = append(subs, subscribe(t, s.httpd.base+"/preview.mjpg?t="+s.httpd.token))
			}
			until(t, "first frame", func() bool { return subs[0].count() > 0 })
			cpu0, _, _, _ := processUsage()
			pub0, start := d.published.Load(), time.Now()
			got0 := make([]int, n)
			for i, u := range subs {
				got0[i] = u.count()
			}
			time.Sleep(window)
			el := time.Since(start).Seconds()
			cpu1, ws, peak, _ := processUsage()
			var line string
			var ages []time.Duration
			for i, u := range subs {
				line += fmt.Sprintf(" %.1f", float64(u.count()-got0[i])/el)
				u.mu.Lock()
				ages = append(ages, u.ages...)
				u.mu.Unlock()
				u.close()
			}
			a50, a95 := quantiles(ages)
			t.Logf("  %d subscriber(s): input %.1f fps, delivered%s fps, frame age p50 %.2f ms p95 %.2f ms, CPU %.0f%% of one core, working set %d MB (peak %d MB)",
				n, float64(d.published.Load()-pub0)/el, line, a50, a95, 100*(cpu1-cpu0).Seconds()/el, ws>>20, peak>>20)
		}
		// capture cadence with a preview open
		u := subscribe(t, s.httpd.base+"/preview.mjpg?t="+s.httpd.token)
		var shots []time.Duration
		for i := 0; i < 8; i++ {
			start := time.Now()
			if _, err := s.mgr.Capture(t.Context()); err != nil {
				t.Fatal(err)
			}
			shots = append(shots, time.Since(start))
		}
		c50, c95 := quantiles(shots)
		t.Logf("  capture (150 ms simulated shutter) p50 %.0f ms p95 %.0f ms", c50, c95)
		u.close()
		// recovery: unplug, replug, and the first frame of a new request
		d.setPresent(false)
		until(t, "disconnect", func() bool { return s.CameraStatus().Reconnecting })
		d.setPresent(true)
		start = time.Now()
		until(t, "reconnect", func() bool { st := s.CameraStatus(); return !st.Reconnecting && st.LiveView })
		u = subscribe(t, s.httpd.base+"/preview.mjpg?t="+s.httpd.token)
		until(t, "frame after reconnect", func() bool { return u.count() > 0 })
		t.Logf("  recovery: preview frames again %d ms after replug (reconnect interval 100 ms here, 2 s in the product)", time.Since(start).Milliseconds())
		u.close()
		_ = s.ServiceShutdown()
	}
}
