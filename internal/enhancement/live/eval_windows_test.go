//go:build windows && amd64 && embedvision

package live

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	xdraw "golang.org/x/image/draw"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// Evaluation of the live facial analysis on moving pictures (PE-5.2 §20). Run by
// hand:
//
//	LIVE_EVAL_OUT     where reports and diagnostic pictures go
//	LIVE_EVAL_CLIPS   directory of directories of numbered JPEG frames (25 fps)
//	LIVE_EVAL_PHOTOS  directory with the licensed photographs the animations use
//	LIVE_EVAL_ONLY    optional comma-separated sequence names
//
// Two kinds of truth. Animations of still photographs have exact positions; they
// measure the machinery and are no claim about people moving. Real clips have no
// positions: there the still-photo analysis of the very same frame, given all the
// time it wants, is the reference for where a mask should have been.

type truthFace struct {
	box     Box // pixels
	covered bool
}

type sequenceData struct {
	name   string
	fps    float64
	frames []*image.NRGBA
	truth  [][]truthFace       // nil for real clips
	load   func(*sequenceData) // frames are made one sequence at a time
}

// --- animations ---

type cutout struct {
	img  *image.NRGBA // head and shoulders, fading out at the edges
	face Box          // the model's face box in img
}

func cutoutOf(t *testing.T, model *vision.LiveModel, path string, pick int) cutout {
	t.Helper()
	photo := toNRGBA(loadImage(t, path))
	small := photo
	if long := max(photo.Rect.Dx(), photo.Rect.Dy()); long > 1600 {
		s := 1600 / float64(long)
		small = image.NewNRGBA(image.Rect(0, 0, int(float64(photo.Rect.Dx())*s), int(float64(photo.Rect.Dy())*s)))
		xdraw.CatmullRom.Scale(small, small.Rect, photo, photo.Rect, xdraw.Src, nil)
	}
	detector, err := vision.NewBundledDetector(1)
	if err != nil {
		t.Fatal(err)
	}
	defer detector.Close()
	faces, err := vision.DetectFaces(context.Background(), detector, small)
	if err != nil || len(faces) <= pick {
		t.Fatalf("%s: %d faces, %v", path, len(faces), err)
	}
	slices.SortFunc(faces, func(a, b vision.Face) int { return a.Bounds.Min.X - b.Bounds.Min.X })
	reduced, face := reducedTo(small, faces[pick].Bounds, 180)
	c := face.Center()
	region := image.Rect(int(c.X-face.W*0.95), int(c.Y-face.H*1.1), int(c.X+face.W*0.95), int(c.Y+face.H*1.3))
	out := image.NewNRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
	draw.Draw(out, out.Rect, reduced, region.Min, draw.Src)
	for y := 0; y < out.Rect.Dy(); y++ {
		for x := 0; x < out.Rect.Dx(); x++ {
			dx := (float64(x) - float64(out.Rect.Dx())/2) / (float64(out.Rect.Dx()) / 2)
			dy := (float64(y) - float64(out.Rect.Dy())/2) / (float64(out.Rect.Dy()) / 2)
			a := max(0, min(1, (1-math.Hypot(dx, dy))/0.15))
			i := out.PixOffset(x, y)
			out.Pix[i+3] = uint8(a * float64(out.Pix[i+3]))
		}
	}
	return cutout{out, Box{face.X - float64(region.Min.X), face.Y - float64(region.Min.Y), face.W, face.H}}
}

const evalW, evalH = 960, 540

// backdrop is a larger textured picture so that the camera can pan over it.
func backdrop(t *testing.T, path string) *image.NRGBA {
	src := loadImage(t, path)
	b := src.Bounds()
	soft := image.NewNRGBA(image.Rect(0, 0, 240, 135))
	xdraw.ApproxBiLinear.Scale(soft, soft.Rect, src, image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+b.Dy()/3), xdraw.Src, nil)
	out := image.NewNRGBA(image.Rect(0, 0, evalW+400, evalH))
	xdraw.BiLinear.Scale(out, out.Rect, soft, soft.Rect, xdraw.Src, nil)
	return out
}

type actor struct {
	c      cutout
	to     Point
	scale  float64
	turn   float64
	hidden bool
}

// compose draws one animation frame and returns the true face boxes.
func compose(bg *image.NRGBA, pan float64, r *rand.Rand, light float64, actors ...actor) (*image.NRGBA, []truthFace) {
	img := image.NewNRGBA(image.Rect(0, 0, evalW, evalH))
	draw.Draw(img, img.Rect, bg, image.Pt(int(200+pan), 0), draw.Src)
	var truth []truthFace
	for _, a := range actors {
		if a.hidden {
			continue
		}
		fc := a.c.face.Center()
		place(img, a.c.img, fc, a.to, a.scale, a.turn)
		truth = append(truth, truthFace{box: centred(a.to, a.c.face.W*a.scale, a.c.face.H*a.scale)})
	}
	for i := 0; i < len(img.Pix); i += 4 {
		n := r.NormFloat64() * 2.5
		for k := 0; k < 3; k++ {
			img.Pix[i+k] = uint8(max(0, min(255, float64(img.Pix[i+k])*light+n)))
		}
	}
	return img, truth
}

// hand is something skin coloured passing in front of a face.
func hand(c cutout) *image.NRGBA {
	// the forehead and cheek of another person, as an oval
	f := c.face
	region := image.Rect(int(f.X+f.W*0.15), int(f.Y+f.H*0.55), int(f.X+f.W*0.55), int(f.Y+f.H*0.95))
	out := image.NewNRGBA(image.Rect(0, 0, 220, 280))
	xdraw.BiLinear.Scale(out, out.Rect, c.img, region, xdraw.Src, nil)
	for y := 0; y < 280; y++ {
		for x := 0; x < 220; x++ {
			d := math.Hypot((float64(x)-110)/110, (float64(y)-140)/140)
			out.Pix[out.PixOffset(x, y)+3] = uint8(255 * max(0, min(1, (1-d)/0.08)))
		}
	}
	return out
}

func animations(t *testing.T, model *vision.LiveModel, dir string, set string) []sequenceData {
	t.Helper()
	// tuning material chose the limits; evaluation material was not looked at while choosing
	a := cutoutOf(t, model, filepath.Join(dir, "portrait-cc-by-2.0.jpg"), 0)
	b := cutoutOf(t, model, filepath.Join(dir, "portrait-woman-cc-by-2.0.jpg"), 0)
	if set == "eval" {
		a = cutoutOf(t, model, filepath.Join(dir, "africa-melane-cape-talk-702-presenter.jpg"), 0)
		b = cutoutOf(t, model, filepath.Join(dir, "bearded-man-cc-by-sa-4.0.jpg"), 0)
	}
	bg := backdrop(t, filepath.Join(dir, "japanese-junior-high-school-girls-posing.jpg"))
	bg2 := backdrop(t, filepath.Join(dir, "gay-couple-carbonnyc-and-friend-in-the-w.jpg"))
	mid := Point{evalW / 2, evalH / 2}
	wave := func(t, period float64) float64 { return math.Sin(2 * math.Pi * t / period) }
	build := func(name string, n int, at func(i int, t float64, r *rand.Rand) (*image.NRGBA, []truthFace)) sequenceData {
		return sequenceData{name: set + "-" + name, fps: 30, load: func(s *sequenceData) {
			r := rand.New(rand.NewSource(11))
			for i := 0; i < n; i++ {
				img, truth := at(i, float64(i)/30, r)
				s.frames, s.truth = append(s.frames, img), append(s.truth, truth)
			}
		}}
	}
	one := func(name string, n int, move func(t float64) actor) sequenceData {
		return build(name, n, func(_ int, t float64, r *rand.Rand) (*image.NRGBA, []truthFace) {
			return compose(bg, 0, r, 1, move(t))
		})
	}
	h := hand(b)
	return []sequenceData{
		one("still", 150, func(float64) actor { return actor{c: a, to: mid, scale: 1} }),
		one("sway", 150, func(t float64) actor { return actor{c: a, to: Point{mid.X + 150*wave(t, 2.5), mid.Y}, scale: 1} }),
		one("fast", 150, func(t float64) actor {
			return actor{c: a, to: Point{mid.X + 200*wave(t, 1.2), mid.Y + 40*wave(t, 0.8)}, scale: 1}
		}),
		one("approach", 150, func(t float64) actor { return actor{c: a, to: mid, scale: 0.6 + 0.2*t} }),
		one("tilt", 150, func(t float64) actor { return actor{c: a, to: mid, scale: 1, turn: 0.45 * wave(t, 2.5)} }),
		one("leave", 180, func(t float64) actor {
			x := mid.X
			if t > 1.5 && t < 4.5 {
				x += 700 * math.Sin(math.Pi*(t-1.5)/3)
			}
			return actor{c: a, to: Point{x, mid.Y}, scale: 1}
		}),
		build("pan", 150, func(_ int, t float64, r *rand.Rand) (*image.NRGBA, []truthFace) {
			pan := 150 * wave(t, 3)
			return compose(bg, pan, r, 1, actor{c: a, to: Point{mid.X - pan, mid.Y}, scale: 1})
		}),
		build("light", 150, func(_ int, t float64, r *rand.Rand) (*image.NRGBA, []truthFace) {
			return compose(bg, 0, r, 0.85+0.45*wave(t, 3), actor{c: a, to: Point{mid.X + 60*wave(t, 3), mid.Y}, scale: 1})
		}),
		build("hand", 180, func(_ int, t float64, r *rand.Rand) (*image.NRGBA, []truthFace) {
			img, truth := compose(bg, 0, r, 1, actor{c: a, to: mid, scale: 1})
			if t > 2 && t < 4 {
				x := mid.X - 420 + 840*(t-2)/2
				place(img, h, Point{110, 140}, Point{x, mid.Y + 10}, 1, 0)
				truth[0].covered = math.Abs(x-mid.X) < 130
			}
			return img, truth
		}),
		build("crossing", 180, func(_ int, t float64, r *rand.Rand) (*image.NRGBA, []truthFace) {
			p := -270 + 540*max(0, min(1, (t-1)/4))
			img, truth := compose(bg, 0, r, 1, actor{c: a, to: Point{mid.X + p, mid.Y - 10}, scale: 1}, actor{c: b, to: Point{mid.X - p, mid.Y + 10}, scale: 1})
			truth[0].covered = math.Abs(p) < 90 // the second passes in front
			return img, truth
		}),
		build("cut", 150, func(i int, t float64, r *rand.Rand) (*image.NRGBA, []truthFace) {
			if i < 75 {
				return compose(bg, 0, r, 1, actor{c: a, to: Point{mid.X - 200, mid.Y}, scale: 1})
			}
			return compose(bg2, 0, r, 0.8, actor{c: b, to: Point{mid.X + 220, mid.Y + 30}, scale: 0.85})
		}),
	}
}

// --- the reference for a frame ---

type reference struct {
	faces []image.Rectangle
	alpha []*image.Gray // per face, full frame
	skin  []uint8       // union, widened a little to forgive soft edges
}

type oracle struct {
	detector *vision.Detector
	model    *vision.LiveModel
}

func (o oracle) of(t *testing.T, img *image.NRGBA) reference {
	t.Helper()
	ctx := context.Background()
	found, err := vision.DetectFaces(ctx, o.detector, img)
	if err != nil {
		t.Fatal(err)
	}
	var r reference
	union := image.NewGray(img.Rect)
	for _, f := range found {
		region, err := o.model.Skin(ctx, img, f)
		if err != nil {
			t.Fatal(err)
		}
		if region.Alpha == nil {
			continue
		}
		full := image.NewGray(img.Rect)
		draw.Draw(full, region.Alpha.Rect, region.Alpha, region.Alpha.Rect.Min, draw.Src)
		r.faces, r.alpha = append(r.faces, f.Bounds), append(r.alpha, full)
		for i, v := range full.Pix {
			union.Pix[i] = max(union.Pix[i], v)
		}
	}
	w, h, k := img.Rect.Dx(), img.Rect.Dy(), max(2, img.Rect.Dx()/200)
	r.skin = make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if union.Pix[y*w+x] >= 26 {
				for dy := max(0, y-k); dy <= min(h-1, y+k); dy++ {
					for dx := max(0, x-k); dx <= min(w-1, x+k); dx++ {
						r.skin[dy*w+dx] = 1
					}
				}
			}
		}
	}
	return r
}

// score compares one carried mask with the reference: the part of the effect
// that would land where there is no skin, and the overlap with the best face.
func (r reference) score(mask *image.Gray) (spill, iou float64, ok bool) {
	var total, out float64
	for i, v := range mask.Pix {
		total += float64(v)
		if r.skin[i] == 0 {
			out += float64(v)
		}
	}
	if total == 0 {
		return 0, 0, false
	}
	for _, a := range r.alpha {
		inter, union := 0, 0
		for i, v := range mask.Pix {
			m, g := v >= 128, a.Pix[i] >= 128
			if m && g {
				inter++
			}
			if m || g {
				union++
			}
		}
		if union > 0 {
			iou = max(iou, float64(inter)/float64(union))
		}
	}
	return out / total, iou, true
}

// --- measuring ---

type result struct {
	Name          string  `json:"name"`
	Frames        int     `json:"frames"`
	Shown         int     `json:"shown"`
	FacesPresent  int     `json:"facesPresent"` // face-frames that should have a track
	FacesTracked  int     `json:"facesTracked"`
	FacesMasked   int     `json:"facesMasked"`
	FalseTracks   int     `json:"falseTracks"` // tracked boxes with no face there
	Masks         int     `json:"masks"`
	Misplaced     int     `json:"misplaced"` // masks with over a third of their weight off any skin
	SpillMean     float64 `json:"spillMean"`
	IoUMean       float64 `json:"iouMean"`
	HeldSpill     float64 `json:"heldSpillMean"` // the same masks left where first shown
	HeldIoU       float64 `json:"heldIouMean"`
	HeldMisplaced int     `json:"heldMisplaced"`
	ErrP50        float64 `json:"centreErrorP50"` // of a face width; animations only
	ErrP95        float64 `json:"centreErrorP95"`
	JitterPx      float64 `json:"jitterPx"`
	LagPx         float64 `json:"lagPx"`
	CoveredMasks  int     `json:"masksWhileCovered"`
	RecoveryMS    float64 `json:"recoveryMs"`
	IDChanges     int     `json:"trackChanges"`
	MaskAgeP50    float64 `json:"maskAgeP50"`
	MaskAgeP95    float64 `json:"maskAgeP95"`
	FollowP95     float64 `json:"followP95"`
	DetectP95     float64 `json:"detectP95"`
	SegmentP95    float64 `json:"segmentP95"`
	DetectHz      float64 `json:"detectHz"`
	SegmentHz     float64 `json:"segmentHz"`
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func quantile(v []float64, q float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	return s[int(q*float64(len(s)-1)+0.5)]
}

func measure(t *testing.T, o oracle, model *vision.LiveModel, s sequenceData, outDir string) result {
	t.Helper()
	jpgs := encodeAll(t, s.frames)
	out, st := play(t, model, jpgs, s.fps)
	w, h := float64(s.frames[0].Rect.Dx()), float64(s.frames[0].Rect.Dy())
	r := result{Name: s.name, Frames: len(s.frames), Shown: len(out), FollowP95: st.FollowP95, DetectP95: st.DetectP95,
		SegmentP95: st.SegmentP95, DetectHz: st.DetectHz, SegmentHz: st.SegmentHz}
	var spills, ious, heldSpills, heldIous, errs, ages, lags, xs, ys []float64
	held := map[[2]uint64]Box{}
	lastID := map[int]int{}
	coveredEnd := -1
	recovered := false
	dir := filepath.Join(outDir, s.name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for k, p := range out {
		if k%10 == 0 {
			picture, err := Annotate(jpgs[p.frame], p.faces, Layers{Boxes: true, Landmarks: true, Tracks: true, Skin: true}, 640)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d.jpg", p.frame+1)), picture, 0o644); err != nil {
				t.Fatal(err)
			}
			if s.truth != nil && p.faces != nil { // the same frame with every mask left where it was first shown
				still := *p.faces
				still.List = slices.Clone(p.faces.List)
				for i := range still.List {
					if sk := still.List[i].Skin; sk != nil {
						if place, ok := held[[2]uint64{uint64(still.List[i].Track), sk.Source}]; ok {
							kept := *sk
							kept.Place = place
							still.List[i].Skin = &kept
						}
					}
				}
				picture, err := Annotate(jpgs[p.frame], &still, Layers{Boxes: true, Tracks: true, Skin: true}, 640)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("held-%04d.jpg", p.frame+1)), picture, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		if s.truth == nil && k%3 != 0 { // the reference is slow: every third output of a real clip
			continue
		}
		img := s.frames[p.frame]
		var list []Face
		if p.faces != nil {
			list = p.faces.List
		}
		ref := o.of(t, img)
		used := make([]bool, len(list))
		// which faces are there
		var present []Box
		var covered []bool
		if s.truth != nil {
			for _, f := range s.truth[p.frame] {
				if f.box.visible(w, h) >= 0.7 {
					present, covered = append(present, f.box), append(covered, f.covered)
				}
			}
		} else {
			for _, f := range ref.faces {
				if float64(f.Dx()) >= 0.06*w {
					present = append(present, Box{float64(f.Min.X), float64(f.Min.Y), float64(f.Dx()), float64(f.Dy())})
					covered = append(covered, false)
				}
			}
		}
		for gi, g := range present {
			if covered[gi] {
				coveredEnd = p.frame
				recovered = false
			} else {
				r.FacesPresent++
			}
			best, dist := -1, 0.5
			for i, f := range list {
				c := f.Box.Center()
				if d := math.Hypot(c.X*w-g.Center().X, c.Y*h-g.Center().Y) / g.W; f.State == TrackTracked && d < dist && !used[i] {
					best, dist = i, d
				}
			}
			if best < 0 {
				continue
			}
			used[best] = true
			f := list[best]
			if covered[gi] {
				if f.Skin != nil {
					r.CoveredMasks++
				}
				continue
			}
			r.FacesTracked++
			errs = append(errs, dist)
			if f.Skin != nil {
				r.FacesMasked++
				if coveredEnd >= 0 && !recovered {
					r.RecoveryMS = float64(p.frame-coveredEnd) / s.fps * 1000
					recovered = true
				}
			}
			if s.truth != nil {
				if id, ok := lastID[gi]; ok && id != f.Track {
					r.IDChanges++
				}
				lastID[gi] = f.Track
				c := f.Box.Center()
				if strings.HasSuffix(s.name, "still") {
					xs, ys = append(xs, c.X*w), append(ys, c.Y*h)
				}
				if p.frame > 0 && len(s.truth[p.frame-1]) > gi {
					if v := g.Center().X - s.truth[p.frame-1][gi].box.Center().X; math.Abs(v) > 1 {
						lags = append(lags, -(c.X*w-g.Center().X)*math.Copysign(1, v))
					}
				}
			}
		}
		for i, f := range list {
			if used[i] || f.State != TrackTracked {
				continue
			}
			c := f.Box.Center()
			// a face the still analysis also finds counts, even when the animation
			// did not put it there: the backdrop photographs have people in them
			onSomething := slices.ContainsFunc(ref.faces, func(a image.Rectangle) bool {
				return image.Pt(int(c.X*w), int(c.Y*h)).In(a)
			})
			if s.truth != nil && !onSomething {
				onSomething = slices.ContainsFunc(s.truth[p.frame], func(a truthFace) bool {
					return math.Hypot(c.X*w-a.box.Center().X, c.Y*h-a.box.Center().Y) < a.box.W/2
				})
			}
			if !onSomething {
				r.FalseTracks++
			}
		}
		for _, f := range list {
			if f.Skin == nil {
				continue
			}
			mask := image.NewGray(img.Rect)
			one := Faces{Orientation: 1, List: []Face{f}}
			one.SkinAlpha(mask)
			spill, iou, ok := ref.score(mask)
			if !ok {
				continue
			}
			r.Masks++
			spills, ious = append(spills, spill), append(ious, iou)
			ages = append(ages, float64(f.Skin.Age.Milliseconds()))
			if spill > 1.0/3 {
				r.Misplaced++
			}
			// the same alpha left where it was first shown, as if nothing tracked it
			key := [2]uint64{uint64(f.Track), f.Skin.Source}
			if _, ok := held[key]; !ok {
				held[key] = f.Skin.Place
			}
			still := *f.Skin
			still.Place = held[key]
			one.List[0].Skin = &still
			one.SkinAlpha(mask)
			if spill, iou, ok := ref.score(mask); ok {
				heldSpills, heldIous = append(heldSpills, spill), append(heldIous, iou)
				if spill > 1.0/3 {
					r.HeldMisplaced++
				}
			}
		}
	}
	r.SpillMean, r.IoUMean, r.HeldSpill, r.HeldIoU = mean(spills), mean(ious), mean(heldSpills), mean(heldIous)
	r.ErrP50, r.ErrP95 = quantile(errs, 0.5), quantile(errs, 0.95)
	r.MaskAgeP50, r.MaskAgeP95 = quantile(ages, 0.5), quantile(ages, 0.95)
	r.LagPx = mean(lags)
	if len(xs) > 1 {
		mx, my := mean(xs), mean(ys)
		var v float64
		for i := range xs {
			v += (xs[i]-mx)*(xs[i]-mx) + (ys[i]-my)*(ys[i]-my)
		}
		r.JitterPx = math.Sqrt(v / float64(len(xs)))
	}
	return r
}

func clips(t *testing.T, dir string) []sequenceData {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []sequenceData
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(dir, e.Name(), "*.jpg"))
		slices.Sort(files)
		if len(files) == 0 {
			continue
		}
		out = append(out, sequenceData{name: e.Name(), fps: 25, load: func(s *sequenceData) {
			for _, f := range files {
				s.frames = append(s.frames, toNRGBA(loadImage(t, f)))
			}
		}})
	}
	return out
}

func TestLiveFacialEvaluation(t *testing.T) {
	outDir := os.Getenv("LIVE_EVAL_OUT")
	if outDir == "" {
		t.Skip("set LIVE_EVAL_OUT, LIVE_EVAL_CLIPS and LIVE_EVAL_PHOTOS")
	}
	model := openModels(t)
	detector, err := vision.NewBundledDetector(1)
	if err != nil {
		t.Fatal(err)
	}
	defer detector.Close()
	refModel, err := vision.NewBundledLiveModel(4)
	if err != nil {
		t.Fatal(err)
	}
	defer refModel.Close()
	o := oracle{detector, refModel}

	var sequences []func() []sequenceData
	if dir := os.Getenv("LIVE_EVAL_PHOTOS"); dir != "" {
		sequences = append(sequences,
			func() []sequenceData { return animations(t, model, dir, "tune") },
			func() []sequenceData { return animations(t, model, dir, "eval") })
	}
	if dir := os.Getenv("LIVE_EVAL_CLIPS"); dir != "" {
		sequences = append(sequences, func() []sequenceData { return clips(t, dir) })
	}
	only := strings.Split(os.Getenv("LIVE_EVAL_ONLY"), ",")
	var results []result
	for _, group := range sequences {
		for _, s := range group() {
			if only[0] != "" && !slices.ContainsFunc(only, func(p string) bool { return strings.HasPrefix(s.name, p) }) {
				continue
			}
			s.load(&s)
			r := measure(t, o, model, s, outDir)
			results = append(results, r)
			t.Logf("%-18s shown %3d/%3d | present %4d tracked %4d masked %4d false %3d | masks %4d misplaced %3d spill %.3f iou %.2f (held: %3d %.3f %.2f) | err p50 %.3f p95 %.3f jitter %.2f lag %.1f covered %d recovery %.0f ids %d | age %.0f/%.0f follow %.1f search %.0f skin %.0f %.1f/%.1f Hz",
				r.Name, r.Shown, r.Frames, r.FacesPresent, r.FacesTracked, r.FacesMasked, r.FalseTracks, r.Masks, r.Misplaced, r.SpillMean, r.IoUMean,
				r.HeldMisplaced, r.HeldSpill, r.HeldIoU, r.ErrP50, r.ErrP95, r.JitterPx, r.LagPx, r.CoveredMasks, r.RecoveryMS, r.IDChanges,
				r.MaskAgeP50, r.MaskAgeP95, r.FollowP95, r.DetectP95, r.SegmentP95, r.DetectHz, r.SegmentHz)
			b, _ := json.MarshalIndent(results, "", " ")
			if err := os.WriteFile(filepath.Join(outDir, "report.json"), b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
