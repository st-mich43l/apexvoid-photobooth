//go:build windows && amd64 && embedvision

package live

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"testing"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// The live retouch (PE-5.3) on licensed photographs moving across a picture, with
// the bundled models. Three engines see the same frames: the colour look, the
// retouch alone, and both. What the retouch changed is the difference to the same
// frame made without it: the colour look for the colour engines, and for the
// retouch alone the renderer's own plain pass (decode, resize, encode, no grade),
// which is what it would have sent had it found nothing to retouch. It is
// measured against what the full still analysis of that very frame says about
// skin and protected features. The camera's own JPEG is no baseline: it would
// count the second JPEG generation as retouch, and a colour grade that does
// nothing is not one either (it still changes the chroma of sharp edges).
//
//	PE2_PORTRAIT_FIXTURE_DIR  the licensed fixtures (as for PE-5.2)
//	PE53_EVIDENCE_DIR         where the contact sheets and the report go
//
// The first two fixtures are the tuning material; the other two were not looked
// at when the tilt, appearance and stage limits were chosen. All four are played in
// every run, so it is no blind test of anything changed after seeing these numbers. This is evidence about the machinery on
// hosted-runner CPUs. It says nothing about people, cameras or the N100.

// changeLevel is the largest difference that is not counted as a change. Both
// pictures of a pair go through the same pipeline, so what is left above it is the
// retouch (and the few JPEG blocks it touches); the retouch itself is gentle and
// a higher level would not see it on a face this small.
const changeLevel = 3

type liveFixture struct {
	file string
	set  string // "tune" or "held-out"
}

var liveFixtures = []liveFixture{
	{"portrait-cc-by-2.0.jpg", "tune"},
	{"portrait-woman-cc-by-2.0.jpg", "tune"},
	{"bearded-man-cc-by-sa-4.0.jpg", "held-out"},
	{"two-faces-cc-by-sa-4.0.jpg", "held-out"},
}

type liveScene struct {
	name  string
	frame func(t float64) (to Point, scale float64)
}

var liveScenes = []liveScene{
	{"sway", func(t float64) (Point, float64) {
		return Point{evalW/2 + 140*math.Sin(2*math.Pi*t/3), evalH/2 + 20*math.Sin(2*math.Pi*t/2)}, 1 + 0.12*math.Sin(2*math.Pi*t/4)
	}},
	{"fast", func(t float64) (Point, float64) {
		return Point{evalW/2 + 200*math.Sin(2*math.Pi*t/1.2), evalH/2 + 40*math.Sin(2*math.Pi*t/0.8)}, 1
	}},
}

// scene makes the frames: the photograph, reduced so that a face is about 200 px
// wide (or all faces fit), carried over a flat backdrop.
func liveFrames(t *testing.T, model *vision.LiveModel, path string, sc liveScene, n int) (jpgs [][]byte, decoded []*image.NRGBA) {
	t.Helper()
	photo := toNRGBA(loadImage(t, path))
	found, err := model.Faces(context.Background(), photo, photo.Rect)
	if err != nil || len(found) == 0 {
		t.Fatalf("%s: no face: %v", path, err)
	}
	union := found[0].Bounds
	for _, f := range found[1:] {
		union = union.Union(f.Bounds)
	}
	// one scale for all: a face about 200 px wide, or every face inside 560 px
	k := math.Min(200/float64(found[0].Bounds.Dx()), 560/float64(union.Dx()))
	small, _ := reducedTo(photo, found[0].Bounds, k*float64(found[0].Bounds.Dx()))
	s := float64(small.Rect.Dx()) / float64(photo.Rect.Dx())
	centre := Box{float64(union.Min.X), float64(union.Min.Y), float64(union.Dx()), float64(union.Dy())}.scaled(s, s).Center()
	for i := 0; i < n; i++ {
		to, scale := sc.frame(float64(i) / 30)
		img := image.NewNRGBA(image.Rect(0, 0, evalW, evalH))
		draw.Draw(img, img.Rect, image.NewUniform(small.At(5, 5)), image.Point{}, draw.Src)
		place(img, small, centre, to, scale, 0)
		decoded = append(decoded, img)
	}
	return encodeAll(t, decoded), decoded
}

type shown struct {
	jpeg []byte
	raw  bool
}

// playRecipe feeds the frames at 30 a second to an engine showing the look, and
// returns each frame it published, by index.
func playRecipe(t *testing.T, model *vision.LiveModel, r Recipe, jpgs [][]byte, tr *maskTrace) (map[int]shown, Status, FaceStatus) {
	t.Helper()
	src := newFakeSource()
	e := New(src, Options{trace: tr, Faces: func() (FaceModel, error) { return borrowed{model}, nil }})
	defer e.Close()
	e.SetRecipe(r)
	s, err := e.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const fps = 30.0
	for i := 0; i < int(fps); i++ { // open the models and settle before the sequence starts
		src.pushNow(jpgs[0])
		time.Sleep(time.Second / time.Duration(fps))
	}
	before := src.latest.Seq
	got := map[int]shown{}
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(done)
		for {
			o, err := s.Next(ctx)
			if err != nil {
				return
			}
			if o.Source > before {
				got[int(o.Source-before-1)] = shown{o.JPEG, o.Raw}
			}
		}
	}()
	start := time.Now()
	for i, f := range jpgs {
		time.Sleep(time.Until(start.Add(time.Duration(float64(i) / fps * float64(time.Second)))))
		src.pushNow(f)
	}
	time.Sleep(300 * time.Millisecond)
	st, fst := e.Status(), e.FaceStatus()
	cancel()
	<-done
	return got, st, fst
}

func decodeNRGBA(t *testing.T, b []byte) *image.NRGBA {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return toNRGBA(img)
}

// change is what the retouch did to one frame, against a baseline of the same
// frame without it.
type change struct {
	changed   int     // pixels that differ by more than changeLevel
	outside   int     // of those, outside the widened skin of the full analysis
	protected int     // of those, on a protected feature
	effect    float64 // mean absolute luma change over the face boxes
	skin      int
	area      int
}

func lumaOf(p []uint8) float64 {
	return 0.299*float64(p[0]) + 0.587*float64(p[1]) + 0.114*float64(p[2])
}

func compare(base, enh *image.NRGBA, ref reference, protect *image.Gray) change {
	var c change
	w, h := base.Rect.Dx(), base.Rect.Dy()
	var boxes []image.Rectangle
	for _, f := range ref.faces {
		boxes = append(boxes, f.Inset(-f.Dx()/4).Intersect(base.Rect))
	}
	var sum float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*base.Stride + x*4
			d := 0
			for k := 0; k < 3; k++ {
				d = max(d, int(math.Abs(float64(base.Pix[i+k])-float64(enh.Pix[i+k]))))
			}
			if ref.skin[y*w+x] != 0 {
				c.skin++
			}
			if d > changeLevel {
				c.changed++
				if ref.skin[y*w+x] == 0 {
					c.outside++
				}
				if protect.Pix[y*protect.Stride+x] >= 128 {
					c.protected++
				}
			}
			for _, b := range boxes {
				if image.Pt(x, y).In(b) {
					sum += math.Abs(lumaOf(base.Pix[i:i+3]) - lumaOf(enh.Pix[i:i+3]))
					c.area++
					break
				}
			}
		}
	}
	if c.area > 0 {
		c.effect = sum / float64(c.area)
	}
	return c
}

// stat is one recipe over one scene.
type liveStat struct {
	Fixture, Set, Scene, Recipe string
	Frames                      int     `json:"frames"`      // frames shown by both recipes
	Retouched                   int     `json:"retouched"`   // of those, with the retouch visible
	ChangedMean                 float64 `json:"changedMean"` // pixels changed per retouched frame
	OutsideShare                float64 `json:"outsideShare"`
	OutsideWorst                int     `json:"outsideWorstPixels"`
	ProtectedWorst              int     `json:"protectedWorstPixels"`
	ProtectedMean               float64 `json:"protectedMean"`
	EffectMean                  float64 `json:"effectMean"`  // mean absolute luma change over the face boxes, levels of 255
	Flicker                     float64 `json:"flicker"`     // frame-to-frame change of the effect, relative to its mean
	Transitions                 int     `json:"transitions"` // retouch on <-> off
	Beauty                      BeautyStatus
	Level                       string  `json:"level"`
	TotalP95                    float64 `json:"frameP95Ms"`
}

func (s liveStat) String() string {
	return fmt.Sprintf("%-10s %-24s %-5s %-14s frames %3d retouched %3d  spill %5.1f%% (worst %5d px)  protected mean %6.1f worst %5d  effect %4.2f levels  flicker %4.2f transitions %2d  beauty p50 %4.1f p95 %4.1f ms  stage %d",
		s.Set, s.Fixture, s.Scene, s.Recipe, s.Frames, s.Retouched, 100*s.OutsideShare, s.OutsideWorst, s.ProtectedMean, s.ProtectedWorst, s.EffectMean, s.Flicker, s.Transitions, s.Beauty.P50, s.Beauty.P95, s.Beauty.Stage)
}

func TestLiveBeautyOnLicensedPortraits(t *testing.T) {
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the ephemeral licensed-fixture directory")
	}
	out := os.Getenv("PE53_EVIDENCE_DIR")
	if out != "" {
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	model := openModels(t)
	detector, err := vision.NewBundledDetector(1)
	if err != nil {
		t.Fatal(err)
	}
	defer detector.Close()
	or := oracle{detector: detector, model: model}
	still := enhancement.New(enhancement.Options{})
	soft, _ := enhancement.BeautyProfile("soft")
	colour := warm(1)
	both := warm(1)
	both.Beauty = soft
	beauty := Recipe{Enabled: true, Beauty: soft, Name: "beauty"}

	var stats []liveStat
	var diags []maskDiag
	const frames = 90
	for _, fx := range liveFixtures {
		for _, sc := range liveScenes {
			name := fx.file[:len(fx.file)-4]
			jpgs, decoded := liveFrames(t, model, filepath.Join(root, fx.file), sc, frames)
			played := map[string]map[int]shown{}
			status := map[string]Status{}
			for _, r := range []struct {
				name string
				r    Recipe
			}{{"colour", colour}, {"beauty", beauty}, {"colour+beauty", both}} {
				var tr *maskTrace
				if !r.r.Beauty.IsIdentity() { // the colour look alone makes no masks to follow
					tr = &maskTrace{}
				}
				var fst FaceStatus
				played[r.name], status[r.name], fst = playRecipe(t, model, r.r, jpgs, tr)
				if tr != nil {
					v, m := tr.snapshot()
					d := diagnose(v, m, defaultMaskLimits.Age)
					d.Fixture, d.Scene, d.Recipe = name, sc.name, r.name
					d.DetectP50, d.DetectP95, d.SegmentP50, d.SegmentP95 = fst.DetectP50, fst.DetectP95, fst.SegmentP50, fst.SegmentP95
					diags = append(diags, d)
					for _, l := range d.Lines() {
						t.Logf("DIAG %s %s %s: %s", name, sc.name, r.name, l)
					}
				}
			}
			// the full analysis of every sixth frame stands for the others
			refs := map[int]reference{}
			protects := map[int]*image.Gray{}
			for i := 0; i < frames; i += 6 {
				refs[i] = or.of(t, decoded[i])
				found, err := vision.DetectFaces(context.Background(), detector, decoded[i])
				if err != nil {
					t.Fatal(err)
				}
				protects[i] = vision.ProtectionMap(decoded[i].Rect, found)
			}
			plain := newRenderer()
			played["plain"] = map[int]shown{}
			for i, j := range jpgs {
				out, _, err := plain.render(renderJob{src: j, maxShort: ladder[1].MaxShort})
				if err != nil {
					t.Fatal(err)
				}
				played["plain"][i] = shown{jpeg: out}
			}
			for _, pair := range []struct{ recipe, base string }{{"beauty", "plain"}, {"colour+beauty", "colour"}} {
				st := liveStat{Fixture: name, Set: fx.set, Scene: sc.name, Recipe: pair.recipe, Beauty: status[pair.recipe].Beauty, Level: status[pair.recipe].Level.Name}
				var effects []float64
				var wasOn, haveWas bool
				for i := 0; i < frames; i++ {
					enh, ok := played[pair.recipe][i]
					if !ok {
						continue
					}
					var baseImg *image.NRGBA
					if b, ok := played[pair.base][i]; ok {
						baseImg = decodeNRGBA(t, b.jpeg)
					} else {
						continue
					}
					enhImg := decodeNRGBA(t, enh.jpeg)
					if enhImg.Rect != baseImg.Rect {
						continue // another size: the quality ladder moved
					}
					ref, ok := refs[i]
					if !ok { // between two analysed frames: only the cheap counts
						d := compare(baseImg, enhImg, reference{skin: make([]uint8, baseImg.Rect.Dx()*baseImg.Rect.Dy()), faces: nil}, image.NewGray(baseImg.Rect))
						on := d.changed > 150
						if haveWas && on != wasOn {
							st.Transitions++
						}
						wasOn, haveWas = on, true
						continue
					}
					c := compare(baseImg, enhImg, ref, protects[i])
					st.Frames++
					on := c.changed > 150
					if haveWas && on != wasOn {
						st.Transitions++
					}
					wasOn, haveWas = on, true
					if on {
						st.Retouched++
						st.ChangedMean += float64(c.changed)
						st.OutsideShare += float64(c.outside)
						st.ProtectedMean += float64(c.protected)
						st.OutsideWorst = max(st.OutsideWorst, c.outside)
						st.ProtectedWorst = max(st.ProtectedWorst, c.protected)
						effects = append(effects, c.effect)
					}
				}
				if st.Retouched > 0 {
					st.OutsideShare /= st.ChangedMean
					st.ChangedMean /= float64(st.Retouched)
					st.ProtectedMean /= float64(st.Retouched)
					var jump, m float64
					for _, e := range effects {
						st.EffectMean += e / float64(len(effects))
					}
					for k, e := range effects {
						m += e / float64(len(effects))
						if k > 0 {
							jump += math.Abs(e - effects[k-1])
						}
					}
					if m > 0 && len(effects) > 1 {
						st.Flicker = jump / float64(len(effects)-1) / m
					}
				}
				stats = append(stats, st)
				t.Log(st)
			}
			if out != "" {
				sheet(t, out, name+"-"+sc.name, jpgs, decoded, played, refs, still, soft)
			}
		}
	}
	// totals by set, and the report
	type total struct {
		frames, retouched int
		spill, changed    float64
		prot              int
	}
	byset := map[string]*total{}
	for _, s := range stats {
		k := s.Set + " " + s.Recipe
		if byset[k] == nil {
			byset[k] = &total{}
		}
		x := byset[k]
		x.frames += s.Frames
		x.retouched += s.Retouched
		x.spill += s.OutsideShare * s.ChangedMean * float64(s.Retouched)
		x.changed += s.ChangedMean * float64(s.Retouched)
		x.prot = max(x.prot, s.ProtectedWorst)
	}
	keys := make([]string, 0, len(byset))
	for k := range byset {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		x := byset[k]
		share := 0.0
		if x.changed > 0 {
			share = x.spill / x.changed
		}
		t.Logf("SUMMARY %-22s frames %4d retouched %4d (%.0f%%) pixels outside the skin %.2f%% worst protected-feature pixels %d", k, x.frames, x.retouched, 100*float64(x.retouched)/math.Max(1, float64(x.frames)), 100*share, x.prot)
	}
	if out != "" {
		b, _ := json.MarshalIndent(stats, "", "  ")
		if err := os.WriteFile(filepath.Join(out, "live-beauty-report.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		b, _ = json.MarshalIndent(diags, "", "  ")
		if err := os.WriteFile(filepath.Join(out, "live-beauty-mask-diagnosis.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Loose first: the numbers above are the evidence; these only catch a retouch that
	// does not run, or one that lands mostly off the face.
	for _, s := range stats {
		if s.Scene == "sway" && s.Retouched == 0 {
			t.Errorf("%s %s %s: the retouch never showed (%+v)", s.Fixture, s.Scene, s.Recipe, s.Beauty)
		}
		if s.Retouched > 0 && s.OutsideShare > 0.35 {
			t.Errorf("%s %s %s: %.0f%% of the changed pixels are outside the skin", s.Fixture, s.Scene, s.Recipe, 100*s.OutsideShare)
		}
	}
}

// sheet writes one contact sheet: the face of a frame in the camera's own picture,
// with the colour look, the retouch, both, the full still enhancement, and where
// the retouch changed the picture.
func sheet(t *testing.T, dir, name string, jpgs [][]byte, decoded []*image.NRGBA, played map[string]map[int]shown, refs map[int]reference, still *enhancement.Engine, soft enhancement.BeautyConfig) {
	t.Helper()
	for _, i := range []int{36, 60} {
		if _, ok := refs[i]; !ok || len(refs[i].faces) == 0 {
			continue
		}
		var panels []*image.NRGBA
		box := refs[i].faces[0]
		for _, f := range refs[i].faces[1:] {
			box = box.Union(f)
		}
		box = box.Inset(-box.Dx() / 3).Intersect(decoded[i].Rect)
		crop := func(img *image.NRGBA) *image.NRGBA {
			c := image.NewNRGBA(image.Rect(0, 0, box.Dx(), box.Dy()))
			draw.Draw(c, c.Rect, img, box.Min, draw.Src)
			return c
		}
		camera := decodeNRGBA(t, jpgs[i])
		get := func(k string) *image.NRGBA {
			if s, ok := played[k][i]; ok {
				return decodeNRGBA(t, s.jpeg)
			}
			return camera
		}
		var union *image.Gray = image.NewGray(decoded[i].Rect)
		for _, a := range refs[i].alpha {
			for p, v := range a.Pix {
				union.Pix[p] = max(union.Pix[p], v)
			}
		}
		cfg := warm(1).Config
		cfg.Beauty = soft
		full, err := still.ProcessWithSkinRegions(context.Background(), camera, cfg, union, refs[i].faces)
		if err != nil {
			t.Fatal(err)
		}
		beauty, plain := get("beauty"), get("plain")
		diff := image.NewNRGBA(decoded[i].Rect)
		for p := 0; p < len(diff.Pix); p += 4 {
			d := 0
			for k := 0; k < 3; k++ {
				d = max(d, int(math.Abs(float64(beauty.Pix[p+k])-float64(plain.Pix[p+k]))))
			}
			v := uint8(min(255, d*16))
			diff.Pix[p], diff.Pix[p+1], diff.Pix[p+2], diff.Pix[p+3] = v, v, v, 255
		}
		panels = append(panels, crop(camera), crop(get("colour")), crop(beauty), crop(get("colour+beauty")), crop(toNRGBA(full)), crop(diff))
		const gap = 4
		h := 360
		w := box.Dx() * h / box.Dy()
		sheet := image.NewNRGBA(image.Rect(0, 0, (w+gap)*len(panels)-gap, h))
		draw.Draw(sheet, sheet.Rect, image.NewUniform(image.White), image.Point{}, draw.Src)
		for k, p := range panels {
			r := image.Rect(k*(w+gap), 0, k*(w+gap)+w, h)
			xdraw.CatmullRom.Scale(sheet, r, p, p.Rect, xdraw.Src, nil)
		}
		var b bytes.Buffer
		if err := jpeg.Encode(&b, sheet, &jpeg.Options{Quality: 92}); err != nil {
			t.Fatal(err)
		}
		// Original | colour | retouch | colour + retouch | still enhancement | where the retouch changed it (x16)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-frame%02d.jpg", name, i)), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A soak with the real models: the retouch on a swaying portrait, the look
// changing every few seconds, the diagnostic view opening and closing, and at the
// end nothing left behind. It is minutes, not the half hour of the simulated
// endurance run (which cannot open the models); the figures say how the real
// pipeline behaves for that long on a hosted runner, nothing more.
func TestLiveBeautySoak(t *testing.T) {
	root := os.Getenv("PE2_PORTRAIT_FIXTURE_DIR")
	if root == "" {
		t.Fatal("PE2_PORTRAIT_FIXTURE_DIR must point at the ephemeral licensed-fixture directory")
	}
	total := 120 * time.Second
	if v := os.Getenv("PE53_SOAK_SECONDS"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
			total = time.Duration(n) * time.Second
		}
	}
	model := openModels(t)
	jpgs, _ := liveFrames(t, model, filepath.Join(root, "portrait-woman-cc-by-2.0.jpg"), liveScenes[0], 90)
	soft, _ := enhancement.BeautyProfile("soft")
	both := warm(1)
	both.Beauty = soft
	looks := []Recipe{both, {Enabled: true, Beauty: soft, Name: "beauty"}, warm(1), both, {}}

	goroutines := runtime.NumGoroutine()
	src := newFakeSource()
	e := New(src, Options{Faces: func() (FaceModel, error) { return borrowed{model}, nil }})
	e.SetRecipe(both)
	viewer, err := e.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	var frames, retouchedLooks int
	var ages []float64
	var gap, longest time.Duration
	var last time.Time
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			o, err := viewer.Next(ctx)
			if err != nil {
				return
			}
			now := time.Now()
			if !last.IsZero() {
				gap = now.Sub(last)
				longest = max(longest, gap)
			}
			last = now
			frames++
			ages = append(ages, float64(o.ProcessedAt.Sub(o.CapturedAt))/float64(time.Millisecond))
		}
	}()
	start := time.Now()
	var diag *Subscription
	var diagOpened, switches int
	var cost50, cost95 []float64 // sampled every second while the retouch is on
	for i := 0; time.Since(start) < total; i++ {
		src.pushNow(jpgs[i%len(jpgs)])
		time.Sleep(time.Until(start.Add(time.Duration(i+1) * time.Second / 30)))
		if i%30 == 29 {
			if b := e.Status().Beauty; b.Active && b.Faces > 0 && b.P95 > 0 {
				cost50, cost95 = append(cost50, b.P50), append(cost95, b.P95)
			}
		}
		if i%150 == 149 { // every five seconds
			switches++
			e.SetRecipe(looks[switches%len(looks)])
			if looks[switches%len(looks)].retouch() {
				retouchedLooks++
			}
		}
		if i%210 == 100 { // the diagnostic view for two seconds
			if diag, err = e.SubscribeFaces(); err != nil {
				t.Fatal(err)
			}
			diagOpened++
		}
		if i%210 == 160 && diag != nil {
			diag.Close()
			diag = nil
		}
	}
	e.SetRecipe(both)
	time.Sleep(2 * time.Second)
	st := e.Status()
	if diag != nil {
		diag.Close()
	}
	stop()
	<-done
	viewer.Close()
	time.Sleep(time.Second)
	faces := e.FaceStatus()
	after := e.Status()
	e.Close()
	time.Sleep(500 * time.Millisecond)
	slices.Sort(ages)
	p := func(q float64) float64 {
		if len(ages) == 0 {
			return 0
		}
		return ages[min(len(ages)-1, int(q*float64(len(ages))))]
	}
	t.Logf("SOAK %s: %d frames shown (%.1f per second), frame age p50 %.0f ms p95 %.0f ms, longest gap %v; %d looks changed, %d with the retouch, diagnostic view opened %d times",
		total, frames, float64(frames)/total.Seconds(), p(0.5), p(0.95), longest.Round(time.Millisecond), switches, retouchedLooks, diagOpened)
	slices.Sort(cost50)
	slices.Sort(cost95)
	at := func(v []float64, q float64) float64 {
		if len(v) == 0 {
			return 0
		}
		return v[min(len(v)-1, int(q*float64(len(v))))]
	}
	t.Logf("SOAK retouch: stage %d, steps %d, frames %d, faces enhanced %d, rejected %d %v; level %s, fallbacks %d, errors %d",
		st.Beauty.Stage, st.Beauty.Steps, st.Beauty.Frames, st.Beauty.FacesEnhanced, st.Beauty.Rejected, st.Beauty.Reasons, st.Level.Name, st.Fallbacks, st.Errors)
	t.Logf("SOAK retouch cost over %d one-second samples: p50 median %.1f ms, p95 median %.1f ms, worst p95 %.1f ms", len(cost95), at(cost50, 0.5), at(cost95, 0.5), at(cost95, 1))
	t.Logf("SOAK end: subscribers %d, analysis %q, goroutines %d at the start and %d after the engine closed", after.Subscribers, faces.State, goroutines, runtime.NumGoroutine())
	if st.Beauty.Frames == 0 {
		t.Errorf("the retouch never ran: %+v", st.Beauty)
	}
	if after.Subscribers != 0 || faces.State != FacesOff {
		t.Errorf("left running: %d viewers, analysis %q", after.Subscribers, faces.State)
	}
	if n := runtime.NumGoroutine(); n > goroutines+3 {
		t.Errorf("%d goroutines after, %d before", n, goroutines)
	}
	if longest > 3*time.Second {
		t.Errorf("the picture stood still for %v", longest)
	}
}
