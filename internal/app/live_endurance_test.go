package app

import (
	"net/http"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/live"
)

// Opt-in endurance runs against a SIMULATED camera. They say nothing about a
// physical camera or any particular computer.
//
//	LIVE_ENDURANCE=1 LIVE_ENDURANCE_STREAM=30m LIVE_ENDURANCE_SESSIONS=100 \
//	  go test ./internal/app/ -run LiveEndurance -v -timeout 90m
//
// With LIVE_ENDURANCE_BEAUTY=1 the live skin retouch is on for both runs (PE-5.3):
// the stream also changes between colour, retouch and both every 10 s, the
// sessions also change the mode and open and close the facial diagnostics, and
// every session's photo is loaded. Where the face models are not built in, the
// retouch stays unavailable and this exercises the mode and demand handling
// only; on Windows with the models it also runs them.

// beautyOn switches the live retouch on for an endurance run.
func beautyOn(t *testing.T, s *Service) {
	t.Helper()
	patchEnhancement(t, s, map[string]any{
		"beauty": map[string]any{"enabled": true, "profile": "soft", "protectSkinColors": true, "smoothing": 0.4, "toneBalance": 0.3, "illumination": 0.15, "texturePreservation": 0.75, "rednessCorrection": 0.2},
		"live":   map[string]any{"mode": "both", "beauty": map[string]any{"allowInBooth": true}},
	})
}

type resources struct {
	goroutines   int
	heapMB, wsMB float64
	peakMB       float64
	cpu          time.Duration
}

func sampleResources() resources {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	cpu, ws, peak, _ := processUsage()
	return resources{runtime.NumGoroutine(), float64(m.HeapAlloc) / (1 << 20), float64(ws) / (1 << 20), float64(peak) / (1 << 20), cpu}
}

// A continuous colour-enhanced stream with the style changed every 10 s.
func TestLiveEnduranceStream(t *testing.T) {
	if os.Getenv("LIVE_ENDURANCE") == "" {
		t.Skip("set LIVE_ENDURANCE=1")
	}
	total := envSeconds("LIVE_ENDURANCE_STREAM", 30*time.Minute)
	d := newStreamDriver(t, 1280, 720, 30)
	s := newStreamApp(t, d)
	liveOn(t, s, "golden-film")
	withBeauty := os.Getenv("LIVE_ENDURANCE_BEAUTY") != ""
	if withBeauty {
		beautyOn(t, s)
	}
	u := subscribe(t, liveURL(s))
	defer u.close()
	showsLook(t, u, false)
	t.Logf("%s/%s, %d logical CPUs, 1280x720 at 30 fps (SIMULATED), %v, live retouch %v", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), total, withBeauty)

	begin := time.Now()
	last, lastAt, lastCount := sampleResources(), begin, u.count()
	mono, switches, slowest := false, 0, time.Duration(0)
	every := min(time.Minute, total/3)
	nextSwitch, nextSample := begin.Add(10*time.Second), begin.Add(every)
	for time.Since(begin) < total {
		time.Sleep(200 * time.Millisecond)
		if time.Now().After(nextSwitch) {
			mono = !mono
			at := time.Now()
			patchEnhancement(t, s, map[string]any{"defaultPresetId": map[bool]string{true: "noir-glam", false: "golden-film"}[mono]})
			if withBeauty {
				modes := []string{"both", "beauty", "color"}
				patchEnhancement(t, s, map[string]any{"live": map[string]any{"mode": modes[switches%3]}})
			}
			if !withBeauty || switches%3 != 1 { // in retouch-only mode the colour is not shown
				showsLook(t, u, mono)
			}
			slowest = max(slowest, time.Since(at))
			switches++
			nextSwitch = at.Add(10 * time.Second)
		}
		if time.Now().After(nextSample) {
			r, now, n, st := sampleResources(), time.Now(), u.count(), s.live.engine.Status()
			el := now.Sub(lastAt).Seconds()
			t.Logf("%5.1f min | out %.2f fps | process p95 %.0f ms | age p95 %.0f ms | level %s | errors %d fallbacks %d late %d | beauty stage %d faces %d p95 %.1f ms rejected %d (%s) | goroutines %d | heap %.1f MB | working set %.0f MB (peak %.0f) | CPU %.0f%% of one core",
				now.Sub(begin).Minutes(), float64(n-lastCount)/el, st.ProcessP95, st.AgeP95, st.Level.Name, st.Errors, st.Fallbacks, st.Late,
				st.Beauty.Stage, st.Beauty.Faces, st.Beauty.P95, st.Beauty.Rejected, st.Beauty.Reason,
				r.goroutines, r.heapMB, r.wsMB, r.peakMB, 100*(r.cpu-last.cpu).Seconds()/el)
			last, lastAt, lastCount, nextSample = r, now, n, now.Add(every)
		}
	}
	t.Logf("%d style changes, slowest took %v to appear; %d frames delivered", switches, slowest.Round(time.Millisecond), u.count())
}

// Booth sessions one after another, with the camera unplugged, viewers coming
// and going, Booth entered and left and the live preview switched off and on.
func TestLiveEnduranceSessions(t *testing.T) {
	if os.Getenv("LIVE_ENDURANCE") == "" {
		t.Skip("set LIVE_ENDURANCE=1")
	}
	sessions := envInt("LIVE_ENDURANCE_SESSIONS", 100)
	d := newStreamDriver(t, 1280, 720, 30)
	s := newStreamApp(t, d)
	guestPolicyOn(t, s, enhancement.GuestSelection)
	withBeauty := os.Getenv("LIVE_ENDURANCE_BEAUTY") != ""
	if withBeauty {
		beautyOn(t, s)
	}
	u := subscribe(t, liveURL(s))
	showsLook(t, u, false)
	time.Sleep(2 * time.Second)
	start := sampleResources()
	t.Logf("%s/%s, %d logical CPUs, %d sessions, live retouch %v", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), sessions, withBeauty)
	t.Logf("start: goroutines %d, heap %.1f MB, working set %.0f MB", start.goroutines, start.heapMB, start.wsMB)

	flowing := func(v *subscriber, what string) bool {
		n, at := v.count(), time.Now()
		for v.count() == n {
			if time.Since(at) > 10*time.Second {
				t.Errorf("no frames: %s", what)
				return false
			}
			time.Sleep(5 * time.Millisecond)
		}
		return true
	}
	begin, replugs, failures, extra, toggles, diagnostics, photos, photoFailures := time.Now(), 0, 0, 0, 0, 0, 0, 0
	for i := 1; i <= sessions; i++ {
		s.EnterBooth()
		look := []string{"warm", "bw"}[i%2]
		if err := s.SetLiveLook(look); err != nil {
			t.Fatal(i, err)
		}
		showsLook(t, u, look == "bw")
		taken := startBoothSession(t, s, look)
		if withBeauty { // a photograph must load however many sessions the retouch has been through
			for _, p := range taken.Taken {
				photos++
				if code, _ := getStatus(t, s, "/media/"+p.MediaID+"/thumb", nil); code != 200 {
					photoFailures++
				}
			}
		}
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
		// ending a session stops live view; the next screen starts it again
		if err := s.StartLiveView(); err != nil {
			t.Fatal(i, err)
		}
		if i%10 == 0 {
			replugs++
			d.setPresent(false)
			until(t, "disconnect", func() bool { return s.CameraStatus().Reconnecting })
			d.setPresent(true)
			until(t, "reconnect", func() bool { st := s.CameraStatus(); return !st.Reconnecting && st.Device != nil })
			if !flowing(u, "after replug") {
				failures++
			}
		}
		if i%5 == 0 {
			var more []*subscriber
			for range 3 {
				more = append(more, subscribe(t, liveURL(s)))
			}
			for _, v := range more {
				flowing(v, "extra viewer")
				v.close()
				extra++
			}
		}
		if withBeauty && i%4 == 0 {
			// the operator opens the facial diagnostics and leaves them; the retouch goes on
			diagnostics++
			v := subscribe(t, facesURL(s))
			flowing(v, "diagnostics")
			v.close()
			if !flowing(u, "after the diagnostics closed") {
				failures++
			}
		}
		if withBeauty && i%3 == 1 {
			for _, mode := range []string{"beauty", "color", "both"} { // and back to the mode the sessions are shot in
				patchEnhancement(t, s, map[string]any{"live": map[string]any{"mode": mode}})
				flowing(u, "mode change")
			}
		}
		if i%3 == 0 {
			toggles++
			patchEnhancement(t, s, map[string]any{"live": map[string]any{"enabled": false}})
			flowing(u, "live off")
			patchEnhancement(t, s, map[string]any{"live": map[string]any{"enabled": true}})
			flowing(u, "live on")
		}
		if i%20 == 0 || i == sessions {
			r, st := sampleResources(), s.live.engine.Status()
			t.Logf("after %3d: goroutines %d, heap %.1f MB, working set %.0f MB (peak %.0f), subscribers %d, errors %d, fallbacks %d",
				i, r.goroutines, r.heapMB, r.wsMB, r.peakMB, st.Subscribers, st.Errors, st.Fallbacks)
		}
	}
	elapsed := time.Since(begin)
	u.close()
	until(t, "viewers released", func() bool { return s.live.engine.Status().Subscribers == 0 })
	http.DefaultClient.CloseIdleConnections()
	time.Sleep(2 * time.Second)
	end := sampleResources()
	st := s.live.engine.Status()
	t.Logf("%d sessions in %v: %d replugs, %d recovery failures, %d extra viewers, %d off/on cycles; errors %d, fallbacks %d",
		sessions, elapsed.Round(time.Second), replugs, failures, extra, toggles, st.Errors, st.Fallbacks)
	if withBeauty {
		t.Logf("retouch: %d diagnostics visits, %d photographs loaded, %d failed; frames retouched %d, masks not used %d %v", diagnostics, photos, photoFailures, st.Beauty.Frames, st.Beauty.Rejected, st.Beauty.Reasons)
		if photoFailures > 0 {
			t.Errorf("%d of %d photographs did not load", photoFailures, photos)
		}
		if st.Subscribers != 0 || s.live.engine.FaceStatus().State != live.FacesOff {
			t.Errorf("after everything closed: %d viewers, analysis %s", st.Subscribers, s.live.engine.FaceStatus().State)
		}
	}
	t.Logf("end, no viewer: goroutines %d (start %d), heap %.1f MB (start %.1f), working set %.0f MB, CPU %.0f%% of one core on average",
		end.goroutines, start.goroutines, end.heapMB, start.heapMB, end.wsMB, 100*(end.cpu-start.cpu).Seconds()/elapsed.Seconds())
	if end.goroutines > start.goroutines+10 {
		t.Errorf("goroutines grew from %d to %d", start.goroutines, end.goroutines)
	}
}

func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return n
	}
	return def
}
