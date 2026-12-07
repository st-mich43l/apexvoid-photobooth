//go:build windows && amd64 && embedvision

package app

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
)

// The Enhancement Studio's calls with the real bundled models on licensed
// portraits, with timings. The numbers describe the machine that ran it only.
func TestLicensedPortraitStudio(t *testing.T) {
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the ephemeral licensed-fixture directory")
	}
	s, _, _ := newTestApp(t)
	started := time.Now()
	if _, err := s.skinAnalyzer(); err != nil {
		t.Fatalf("initialize bundled analyzer: %v", err)
	}
	defer s.visionAnalyzer.Close()
	t.Logf("studio runtime start: %v", time.Since(started).Round(time.Millisecond))

	var seq int64
	timed := func(source string, look StudioLook, width int) (StudioPreview, time.Duration) {
		seq++
		at := time.Now()
		p := render(t, s, source, look, width, seq)
		return p, time.Since(at)
	}
	var cold, drag, settled, full []time.Duration
	skinOnly := lookWith(true, "original", 1, "natural")
	var last string
	var peak uint64
	for _, name := range []string{"portrait-cc-by-2.0.jpg", "two-faces-cc-by-sa-4.0.jpg", "portrait-woman-cc-by-2.0.jpg", "bearded-man-cc-by-sa-4.0.jpg"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		sess, err := s.store.Create("photo", 1, "", false)
		if err != nil {
			t.Fatal(err)
		}
		m, err := s.store.AddPhoto(sess.ID, sessions.PhotoInput{Data: data, Source: "licensed test fixture"})
		if err != nil {
			t.Fatal(err)
		}
		last = m.ID

		p, d := timed(m.ID, skinOnly, 1280)
		cold = append(cold, d)
		if !p.Beauty.Applied || p.Faces < 1 || p.Color.Applied {
			t.Fatalf("%s: %+v faces=%d", name, p.Beauty, p.Faces)
		}
		change := meanDiff(nrgba(t, result(t, s, p.BeforeKey)), nrgba(t, result(t, s, p.AfterKey)))
		if change <= 0 {
			t.Fatalf("%s: skin enhancement changed nothing", name)
		}
		a, err := s.AnalyzeStudioSource(m.ID)
		if err != nil || !a.Cached || len(a.Faces) != p.Faces || a.SkinCoverage <= 0 {
			t.Fatalf("%s: inspector %+v %v", name, a, err)
		}
		for i := 1; i <= 8; i++ {
			look := lookWith(true, "seoul-soft", 0.8, "natural")
			look.Beauty.Smoothing = 0.2 + float64(i)/50
			p, d := timed(m.ID, look, 480)
			drag = append(drag, d)
			if p.AnalysisMs > 50 {
				t.Errorf("%s: a slider change analysed again (%d ms)", name, p.AnalysisMs)
			}
			_, d = timed(m.ID, look, 1280)
			settled = append(settled, d)
		}
		p, d = timed(m.ID, lookWith(true, "seoul-soft", 0.8, "natural"), 0)
		full = append(full, d)
		if !p.FullResolution || p.Width != m.Width || p.Height != m.Height || !p.Beauty.Applied {
			t.Fatalf("%s: full resolution %+v", name, p)
		}
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		peak = max(peak, mem.HeapSys)
		t.Logf("studio %s: %dx%d faces=%d skin=%.1f%% mean change=%.3f full=%v", name, m.Width, m.Height, p.Faces, a.SkinCoverage*100, change, d.Round(time.Millisecond))
	}

	// a full-resolution render that is replaced stops early
	old := make(chan time.Duration, 1)
	seq++
	oldSeq := seq
	go func() {
		p, err := s.RenderStudioPreview(StudioPreviewRequest{Source: last, Look: lookWith(true, "noir-glam", 1, "studio"), Width: 0, Seq: oldSeq})
		if err != nil || !p.Superseded {
			t.Errorf("replaced request: superseded=%v err=%v", p.Superseded, err)
		}
		old <- 0
	}()
	time.Sleep(30 * time.Millisecond)
	at := time.Now()
	timed(last, lookWith(true, "golden-film", 0.8, "off"), 480)
	newer := time.Since(at)
	<-old
	t.Logf("studio replace: newer preview %v, replaced request returned %v after it was replaced", newer.Round(time.Millisecond), time.Since(at).Round(time.Millisecond))

	report := func(name string, d []time.Duration) {
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		t.Logf("studio %s: n=%d p50=%v p95=%v", name, len(d), d[len(d)/2].Round(time.Millisecond), d[min(len(d)-1, len(d)*95/100)].Round(time.Millisecond))
	}
	report("first preview with analysis (1280)", cold)
	report("while dragging (480)", drag)
	report("after release (1280)", settled)
	report("full resolution", full)
	t.Logf("studio peak heap reserved: %d MB, on %d threads", peak>>20, runtime.NumCPU())
}
