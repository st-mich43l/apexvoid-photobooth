//go:build embedffmpeg

package app

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/video"
)

// TestBoomerangMeasurementsWithTheBuiltInFFmpeg is the GIF-1 measurement run (CI: Windows, FFmpeg built in).
// It makes one real GIF while the simulated camera keeps showing live view, and logs lines starting with "GIF1":
// encode time, GIF size, the Go memory high-water mark and the live-view frame rate before, during and after.
// They describe a CI runner with a simulated camera. They are not booth evidence and not a Canon or N100 measurement.
func TestBoomerangMeasurementsWithTheBuiltInFFmpeg(t *testing.T) {
	path, err := video.Locate("")
	if err != nil || !video.IsBuiltIn(path) {
		t.Fatalf("the built-in FFmpeg is required for this run: %q %v", path, err)
	}
	r := newBoomerangApp(t, true)
	// the size of a webcam preview and of a small camera photograph
	r.mock.Width, r.mock.Height, r.mock.LiveWidth, r.mock.LiveHeight = 1800, 1200, 1280, 960

	// count every live frame the camera publishes
	var frames atomic.Int64
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var seq uint64
		for ctx.Err() == nil {
			f, err := r.mgr.WaitFrame(ctx, seq)
			if err != nil {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			seq = f.Seq
			frames.Add(1)
		}
	}()
	defer func() { stop(); wg.Wait() }()
	rate := func(from time.Time, n0 int64) float64 {
		return float64(frames.Load()-n0) / time.Since(from).Seconds()
	}

	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	base := ms.HeapAlloc

	t0, n0 := time.Now(), frames.Load()
	time.Sleep(3 * time.Second)
	before := rate(t0, n0)

	sn := r.session(t, 2, 3, 1, 0) // the guest chooses photo 2 first: its clip becomes the GIF
	// a high-water mark of the Go heap, sampled while the GIF is made
	var peak atomic.Uint64
	sampling, endSampling := context.WithCancel(context.Background())
	var sw sync.WaitGroup
	sw.Add(1)
	go func() {
		defer sw.Done()
		for sampling.Err() == nil {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			for old := peak.Load(); m.HeapAlloc > old && !peak.CompareAndSwap(old, m.HeapAlloc); old = peak.Load() {
			}
			time.Sleep(25 * time.Millisecond)
		}
	}()
	making := time.Now()
	nDuring := frames.Load()
	// the guest leaves at once and the next session's live view starts while the GIF is still being made
	r.finish(t)
	st := r.ev.wait(t, sn.SessionID, "ready")
	took := time.Since(making)
	during := rate(making, nDuring)
	endSampling()
	sw.Wait()

	ms2 := runtime.MemStats{}
	runtime.ReadMemStats(&ms2)
	t1, n1 := time.Now(), frames.Load()
	time.Sleep(3 * time.Second)
	after := rate(t1, n1)

	gifs := r.animations(t, sn.SessionID)
	if len(gifs) != 1 {
		t.Fatalf("%d GIFs saved", len(gifs))
	}
	t.Logf("GIF1 completed to ready: %s (includes decoding, the look and the FFmpeg run)", took.Round(10*time.Millisecond))
	t.Logf("GIF1 GIF: %dx%d, %d ms, %.2f MB, state %s", st.Width, st.Height, st.DurationMs, float64(gifs[0].SizeBytes)/(1<<20), st.State)
	t.Logf("GIF1 Go heap: %.1f MB before, %.1f MB high-water mark while the GIF was made (FFmpeg's own memory is not included)", float64(base)/(1<<20), float64(peak.Load())/(1<<20))
	t.Logf("GIF1 live-view frames per second of the simulated camera: %.1f before, %.1f while the GIF was made, %.1f after", before, during, after)
	if during <= 0 {
		t.Fatal("no live-view frame was published while the GIF was made")
	}
}
