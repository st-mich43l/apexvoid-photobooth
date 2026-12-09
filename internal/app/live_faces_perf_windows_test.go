//go:build windows && amd64 && embedvision

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/live"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/livescene"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
)

// PE-5.2 cost of the live facial analysis on the whole application: real
// bundled models, a SIMULATED camera that shows licensed portraits swaying in
// front of a background, real streams. Opt in with LIVE_BENCH=1 (performance)
// or LIVE_ENDURANCE=1 (endurance); both need PE2_PORTRAIT_FIXTURE_DIR.
//
// These are animations of still photographs on a laptop. They say how much the
// analysis costs, not how well it sees people, and they are not N100 evidence.

func peopleFrames(t testing.TB, w, h, people int) [][]byte {
	t.Helper()
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the licensed fixtures")
	}
	frames, err := livescene.PeopleFrames(root, w, h, people)
	if err != nil {
		t.Fatal(err)
	}
	return frames
}

func peopleApp(t *testing.T, w, h, people int) (*Service, *streamDriver) {
	t.Helper()
	d := newStreamDriver(t, w, h, 30)
	d.frames = peopleFrames(t, w, h, people)
	return newStreamApp(t, d), d
}

// TestLiveFacesPerformance runs the styled preview with and without the
// analysis on the same camera feed.
func TestLiveFacesPerformance(t *testing.T) {
	if os.Getenv("LIVE_BENCH") == "" {
		t.Skip("set LIVE_BENCH=1")
	}
	window := envSeconds("LIVE_BENCH_WINDOW", 15*time.Second)
	t.Logf("%s/%s, %d logical CPUs, GOMAXPROCS %d, %v per measurement, source 30 fps (SIMULATED, licensed portraits swaying), style apexvoid-signature, balanced",
		runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.GOMAXPROCS(0), window)
	for _, size := range []struct{ w, h int }{{1280, 720}, {1920, 1080}} {
		for _, people := range []int{1, 3} {
			for _, faces := range []bool{false, true} {
				measureFaces(t, size.w, size.h, people, faces, window)
			}
		}
	}
}

func measureFaces(t *testing.T, w, h, people int, analyse bool, window time.Duration) {
	t.Helper()
	s, d := peopleApp(t, w, h, people)
	defer func() { _ = s.ServiceShutdown() }()
	if _, err := s.PatchSettings(map[string]any{"enhancement": map[string]any{"enabled": true, "defaultPresetId": "apexvoid-signature", "defaultIntensity": 1,
		"live": map[string]any{"enabled": true, "quality": "balanced"}}}); err != nil {
		t.Fatal(err)
	}
	lv := subscribe(t, liveURL(s))
	defer lv.close()
	until(t, "first frame", func() bool { return lv.count() > 0 })
	var fv *subscriber
	if analyse {
		fv = subscribe(t, facesURL(s))
		defer fv.close()
		until(t, "first diagnostic frame", func() bool { return fv.count() > 0 })
	}
	time.Sleep(3 * time.Second) // models load, level settles
	before := s.live.engine.Status()
	cpu0, _, _, _ := processUsage()
	pub0, got0, start := d.published.Load(), lv.count(), time.Now()
	gotF := 0
	if fv != nil {
		gotF = fv.count()
	}
	// how many of the faces had a skin region, averaged over the window
	var seen, tracked, masked int
	for time.Since(start) < window {
		time.Sleep(100 * time.Millisecond)
		if analyse {
			f := faceStatus(t, s)
			seen++
			tracked += f.Tracked
			masked += f.Masked
		}
	}
	el := time.Since(start).Seconds()
	cpu1, ws, peak, _ := processUsage()
	st := s.live.engine.Status()
	line := fmt.Sprintf("%dx%d %d person(s), analysis %-3s: in %.1f out %.1f fps at %dx%d (level %s) | process p50 %.0f p95 %.0f ms | age p50 %.0f p95 %.0f ms | late %d fallbacks %d | CPU %.0f%% of one core, working set %d MB (peak %d), goroutines %d",
		w, h, people, map[bool]string{true: "on", false: "off"}[analyse], float64(d.published.Load()-pub0)/el, float64(lv.count()-got0)/el, st.Width, st.Height, st.Level.Name,
		st.ProcessP50, st.ProcessP95, st.AgeP50, st.AgeP95, st.Late-before.Late, st.Fallbacks-before.Fallbacks,
		100*(cpu1-cpu0).Seconds()/el, ws>>20, peak>>20, runtime.NumGoroutine())
	t.Log(line)
	if analyse {
		f := faceStatus(t, s)
		var ages []float64
		for _, tr := range f.Tracks {
			if tr.MaskAgeMS >= 0 {
				ages = append(ages, float64(tr.MaskAgeMS))
			}
		}
		t.Logf("    on average %.2f faces tracked, %.2f with a skin region (of %d people)", float64(tracked)/float64(max(1, seen)), float64(masked)/float64(max(1, seen)), people)
		t.Logf("    analysis %s: diagnostic stream %.1f fps | tracked %d masked %d | searches %.1f/s p50 %.0f p95 %.0f ms | skin %.1f/s p50 %.0f p95 %.0f ms | following p50 %.1f p95 %.1f ms | lost %d recovered %d stale %d errors %d | mask ages now %v",
			f.State, float64(fv.count()-gotF)/el, f.Tracked, f.Masked, f.DetectHz, f.DetectP50, f.DetectP95, f.SegmentHz, f.SegmentP50, f.SegmentP95, f.FollowP50, f.FollowP95, f.Lost, f.Recovered, f.Stale, f.Errors, ages)
	}
	var shots []time.Duration
	for i := 0; i < 8; i++ {
		begin := time.Now()
		if _, err := s.mgr.Capture(t.Context()); err != nil {
			t.Fatal(err)
		}
		shots = append(shots, time.Since(begin))
	}
	c50, c95 := quantiles(shots)
	t.Logf("    capture p50 %.0f p95 %.0f ms (150 ms simulated shutter)", c50, c95)
}

// --- endurance ---

func studioPhotos(t *testing.T, s *Service) []string {
	t.Helper()
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	var ids []string
	for _, n := range []string{"portrait-cc-by-2.0.jpg", "two-faces-cc-by-sa-4.0.jpg"} {
		data, err := os.ReadFile(filepath.Join(root, n))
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
		ids = append(ids, m.ID)
	}
	return ids
}

// TestLiveFacesEnduranceStream: three people in a styled stream, the analysis
// on, two more viewers, the camera unplugged now and then, and the operator
// running Studio analysis meanwhile.
func TestLiveFacesEnduranceStream(t *testing.T) {
	if os.Getenv("LIVE_ENDURANCE") == "" {
		t.Skip("set LIVE_ENDURANCE=1")
	}
	total := envSeconds("LIVE_ENDURANCE_STREAM", 30*time.Minute)
	s, d := peopleApp(t, 1280, 720, 3)
	liveOn(t, s, "golden-film")
	u := subscribe(t, liveURL(s))
	defer u.close()
	showsLook(t, u, false)
	more := []*subscriber{subscribe(t, liveURL(s)), subscribe(t, liveURL(s))}
	defer func() {
		for _, m := range more {
			m.close()
		}
	}()
	fv := subscribe(t, facesURL(s))
	until(t, "first diagnostic frame", func() bool { return fv.count() > 0 })
	t.Logf("%s/%s, %d logical CPUs, 1280x720 at 30 fps (SIMULATED), three people, analysis on, 3 live viewers + diagnostic stream, %v", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), total)
	time.Sleep(5 * time.Second)

	begin := time.Now()
	start, startHandles := sampleResources(), processHandles()
	last, lastAt, lastCount, lastFaces := start, begin, u.count(), fv.count()
	every := min(time.Minute, total/3)
	nextSample, nextReplug, nextStudio, nextViewers := begin.Add(every), begin.Add(5*time.Minute), begin.Add(3*time.Minute), begin.Add(2*time.Minute)
	replugs, studio, studioFail, viewers, recoverMax := 0, 0, 0, 0, time.Duration(0)
	var studioTimes []time.Duration
	var peakTracked, peakMasked int
	for time.Since(begin) < total {
		time.Sleep(200 * time.Millisecond)
		f := faceStatus(t, s)
		peakTracked, peakMasked = max(peakTracked, f.Tracked), max(peakMasked, f.Masked)
		now := time.Now()
		if now.After(nextViewers) {
			viewers++
			a, b := subscribe(t, facesURL(s)), subscribe(t, liveURL(s))
			until(t, "extra viewers", func() bool { return a.count() > 0 && b.count() > 0 })
			a.close()
			b.close()
			nextViewers = now.Add(2 * time.Minute)
		}
		if now.After(nextStudio) {
			studio++
			ids := studioPhotos(t, s)
			at := time.Now()
			for _, id := range ids {
				if a, err := s.AnalyzeStudioSource(id); err != nil || len(a.Faces) == 0 {
					studioFail++
					t.Errorf("studio analysis during live analysis: %v %+v", err, a)
				}
			}
			studioTimes = append(studioTimes, time.Since(at))
			nextStudio = time.Now().Add(3 * time.Minute)
		}
		if now.After(nextReplug) {
			replugs++
			d.setPresent(false)
			until(t, "disconnect", func() bool { return s.CameraStatus().Reconnecting })
			d.setPresent(true)
			at := time.Now()
			until(t, "reconnect", func() bool { st := s.CameraStatus(); return !st.Reconnecting && st.LiveView })
			n := fv.count()
			// the diagnostic stream follows the new camera: faces again, from track 1
			until(t, "faces after replug", func() bool { f := faceStatus(t, s); return fv.count() > n && f.Tracked > 0 })
			recoverMax = max(recoverMax, time.Since(at))
			nextReplug = time.Now().Add(5 * time.Minute)
		}
		if now.After(nextSample) {
			r, n, nf, st := sampleResources(), u.count(), fv.count(), s.live.engine.Status()
			el := now.Sub(lastAt).Seconds()
			t.Logf("%5.1f min | out %.2f fps, diagnostic %.1f fps | process p95 %.0f ms age p95 %.0f ms level %s errors %d fallbacks %d | faces: tracked %d masked %d, searches %.1f/s skin %.1f/s, following p95 %.1f ms, search p95 %.0f skin p95 %.0f ms, lost %d stale %d errors %d | goroutines %d handles %d heap %.1f MB working set %.0f MB (peak %.0f) CPU %.0f%% of one core",
				now.Sub(begin).Minutes(), float64(n-lastCount)/el, float64(nf-lastFaces)/el, st.ProcessP95, st.AgeP95, st.Level.Name, st.Errors, st.Fallbacks,
				f.Tracked, f.Masked, f.DetectHz, f.SegmentHz, f.FollowP95, f.DetectP95, f.SegmentP95, f.Lost, f.Stale, f.Errors,
				r.goroutines, processHandles(), r.heapMB, r.wsMB, r.peakMB, 100*(r.cpu-last.cpu).Seconds()/el)
			last, lastAt, lastCount, lastFaces, nextSample = r, now, n, nf, now.Add(every)
		}
	}
	q50, q95 := quantiles(studioTimes)
	t.Logf("%d replugs (slowest back with faces after %v), %d extra viewer rounds, %d Studio analyses (%d failures, p50 %.0f p95 %.0f ms for two photos while analysing live), most faces tracked at once %d, masked %d",
		replugs, recoverMax.Round(time.Millisecond), viewers, studio, studioFail, q50, q95, peakTracked, peakMasked)

	// everything released, nothing remembered
	fv.close()
	for _, m := range more {
		m.close()
	}
	u.close()
	until(t, "viewers released", func() bool { return s.live.engine.Status().Subscribers == 0 })
	time.Sleep(3 * time.Second)
	end := sampleResources()
	f := faceStatus(t, s)
	t.Logf("end, no viewer: analysis %s, tracks %d, goroutines %d (start %d), handles %d (start %d), heap %.1f MB, working set %.0f MB", f.State, len(f.Tracks), end.goroutines, start.goroutines, processHandles(), startHandles, end.heapMB, end.wsMB)
	if f.State != live.FacesOff || len(f.Tracks) != 0 {
		t.Errorf("analysis left state behind: %s, %d tracks", f.State, len(f.Tracks))
	}
}

// TestLiveFacesEnduranceSessions: booth sessions one after another with the
// operator's diagnostic stream reopened after each, the camera unplugged and
// viewers coming and going.
func TestLiveFacesEnduranceSessions(t *testing.T) {
	if os.Getenv("LIVE_ENDURANCE") == "" {
		t.Skip("set LIVE_ENDURANCE=1")
	}
	sessionsN := envInt("LIVE_ENDURANCE_SESSIONS", 100)
	s, d := peopleApp(t, 1280, 720, 3)
	guestPolicyOn(t, s, enhancement.GuestSelection)
	u := subscribe(t, liveURL(s))
	showsLook(t, u, false)
	fv := subscribe(t, facesURL(s))
	until(t, "first diagnostic frame", func() bool { return fv.count() > 0 })
	until(t, "faces", func() bool { return faceStatus(t, s).Tracked > 0 })
	time.Sleep(2 * time.Second)
	start := sampleResources()
	t.Logf("%s/%s, %d logical CPUs, %d sessions, three people, analysis on whenever the operator is out of Booth", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), sessionsN)
	startHandles := processHandles()
	t.Logf("start: goroutines %d, handles %d, heap %.1f MB, working set %.0f MB", start.goroutines, startHandles, start.heapMB, start.wsMB)

	begin, replugs, boothAnalysed, reopened, studio := time.Now(), 0, 0, 0, 0
	for i := 1; i <= sessionsN; i++ {
		s.EnterBooth()
		// Booth ends every analysis viewer, and no analysis runs for a guest
		until(t, "analysis ends in Booth", func() bool { return s.live.engine.FaceStatus().State == live.FacesOff })
		if _, err := s.FacialAnalysisStatus(); err == nil {
			boothAnalysed++
		}
		look := []string{"warm", "bw"}[i%2]
		if err := s.SetLiveLook(look); err != nil {
			t.Fatal(i, err)
		}
		showsLook(t, u, look == "bw")
		startBoothSession(t, s, look)
		if err := s.AcceptSelectedPhotos([]int{0, 1, 2, 3}); err != nil {
			t.Fatal(i, err)
		}
		waitShoot(t, s, capture.Completed)
		if err := s.ResetShooting(); err != nil {
			t.Fatal(i, err)
		}
		if v := s.LeaveBooth(""); !v.OK {
			t.Fatal(i, v)
		}
		if err := s.StartLiveView(); err != nil {
			t.Fatal(i, err)
		}
		// the operator looks at the analysis again: a new stream, new track numbers
		fv.close()
		fv = subscribe(t, facesURL(s))
		until(t, "diagnostic frame", func() bool { return fv.count() > 0 })
		until(t, "faces tracked again", func() bool { return faceStatus(t, s).Tracked > 0 })
		reopened++
		if i%10 == 0 {
			replugs++
			d.setPresent(false)
			until(t, "disconnect", func() bool { return s.CameraStatus().Reconnecting })
			d.setPresent(true)
			until(t, "reconnect", func() bool { st := s.CameraStatus(); return !st.Reconnecting && st.Device != nil })
			n := fv.count()
			until(t, "diagnostic frames after replug", func() bool { return fv.count() > n })
		}
		if i%25 == 0 && os.Getenv("LIVE_ENDURANCE_NOSTUDIO") == "" {
			studio++
			for _, id := range studioPhotos(t, s)[:1] {
				if a, err := s.AnalyzeStudioSource(id); err != nil || len(a.Faces) == 0 {
					t.Errorf("studio analysis: %v %+v", err, a)
				}
			}
		}
		if i%20 == 0 || i == sessionsN {
			r, st := sampleResources(), s.live.engine.Status()
			f := faceStatus(t, s)
			t.Logf("after %3d: goroutines %d, handles %d, heap %.1f MB, working set %.0f MB (peak %.0f), subscribers %d, errors %d | faces: %s tracked %d masked %d",
				i, r.goroutines, processHandles(), r.heapMB, r.wsMB, r.peakMB, st.Subscribers, st.Errors, f.State, f.Tracked, f.Masked)
		}
	}
	elapsed := time.Since(begin)
	fv.close()
	u.close()
	until(t, "viewers released", func() bool { return s.live.engine.Status().Subscribers == 0 })
	time.Sleep(2 * time.Second)
	end := sampleResources()
	f := faceStatus(t, s)
	t.Logf("%d sessions in %v: %d replugs, %d diagnostic streams reopened, %d Studio analyses; facial status answered to a guest in Booth %d times (must be 0)",
		sessionsN, elapsed.Round(time.Second), replugs, reopened, studio, boothAnalysed)
	t.Logf("end, no viewer: analysis %s, tracks %d, goroutines %d (start %d), handles %d (start %d), heap %.1f MB (start %.1f), working set %.0f MB, CPU %.0f%% of one core on average",
		f.State, len(f.Tracks), end.goroutines, start.goroutines, processHandles(), startHandles, end.heapMB, start.heapMB, end.wsMB, 100*(end.cpu-start.cpu).Seconds()/elapsed.Seconds())
	if boothAnalysed != 0 || f.State != live.FacesOff || len(f.Tracks) != 0 {
		t.Errorf("analysis state: answered in Booth %d times, %s, %d tracks", boothAnalysed, f.State, len(f.Tracks))
	}
	if end.goroutines > start.goroutines+10 {
		t.Errorf("goroutines grew from %d to %d", start.goroutines, end.goroutines)
	}
}
