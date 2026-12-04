package enhancement

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
)

func solid(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

// ramp is a horizontal grey ramp 0..255 (one column per value).
func ramp() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 256; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(x), uint8(x), 255})
		}
	}
	return img
}

func run(t *testing.T, src image.Image, c Config) *image.NRGBA {
	t.Helper()
	out, err := New(Options{}).Process(context.Background(), src, c)
	if err != nil {
		t.Fatal(err)
	}
	n, ok := out.(*image.NRGBA)
	if !ok {
		t.Fatalf("expected a new NRGBA image, got %T", out)
	}
	return n
}

func px(img *image.NRGBA, x, y int) color.NRGBA { return img.NRGBAAt(x, y) }

func full(a Adjustments) Config { return Config{Adjustments: a, Intensity: 1} }

func TestIdentityConfigurationsAreAnExactBypass(t *testing.T) {
	src := ramp()
	e := New(Options{})
	for name, c := range map[string]Config{
		"zero intensity":  {Adjustments: Adjustments{Exposure: 1}, Intensity: 0},
		"neutral recipe":  {Intensity: 1},
		"lut at 0 amount": {Intensity: 1, LUT: &LUTRef{SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Amount: 0}},
	} {
		out, err := e.Process(context.Background(), src, c)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out != image.Image(src) {
			t.Fatalf("%s: an identity must return the input itself (no copy, no re-encode)", name)
		}
	}
}

func TestBeautyProfilesAndValidation(t *testing.T) {
	for _, id := range []string{"off", "natural", "soft", "studio"} {
		profile, ok := BeautyProfile(id)
		if !ok {
			t.Fatalf("missing beauty profile %q", id)
		}
		if err := profile.Validate(); err != nil {
			t.Fatalf("profile %q invalid: %v", id, err)
		}
	}
	if _, ok := BeautyProfile("unknown"); ok {
		t.Fatal("unknown profile accepted")
	}
	if err := (BeautyConfig{Enabled: true, Smoothing: 1.1}).Validate(); err == nil {
		t.Fatal("out of range smoothing accepted")
	}
}

func TestBeautyRequiresMaskAndPreservesPixelsOutsideIt(t *testing.T) {
	src := solid(9, 9, color.NRGBA{190, 125, 100, 255})
	mask := image.NewGray(src.Bounds())
	for y := 3; y < 6; y++ {
		for x := 3; x < 6; x++ {
			mask.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	cfg := BeautyConfig{Enabled: true, Smoothing: 1, ToneBalance: .5, Illumination: .5, TexturePreservation: .1, RednessCorrection: .5}
	e := New(Options{})
	if _, err := e.Process(context.Background(), src, Config{Intensity: 0, Beauty: cfg}); !errors.Is(err, ErrSkinMaskMissing) {
		t.Fatalf("missing mask error = %v", err)
	}
	out, err := e.ProcessWithSkin(context.Background(), src, Config{Intensity: 0, Beauty: cfg}, mask)
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 9; y++ {
		for x := 0; x < 9; x++ {
			if mask.GrayAt(x, y).Y == 0 && out.(*image.NRGBA).NRGBAAt(x, y) != src.NRGBAAt(x, y) {
				t.Fatalf("pixel outside mask changed at %d,%d", x, y)
			}
		}
	}
}

func TestBeautyZeroIntensityColorStillRunsBeauty(t *testing.T) {
	src := solid(9, 9, color.NRGBA{70, 65, 60, 255})
	mask := image.NewGray(src.Bounds())
	for y := 2; y < 7; y++ {
		for x := 2; x < 7; x++ {
			mask.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	cfg := Config{Intensity: 0, Beauty: BeautyConfig{Enabled: true, Illumination: 1}}
	out, err := New(Options{}).ProcessWithSkin(context.Background(), src, cfg, mask)
	if err != nil {
		t.Fatal(err)
	}
	if out.(*image.NRGBA).NRGBAAt(4, 4) == src.NRGBAAt(4, 4) {
		t.Fatal("beauty did not run when color intensity was zero")
	}
}


func TestBeautyWithNeutralColorRecipePreservesPixelsOutsideMask(t *testing.T) {
	src := solid(9, 9, color.NRGBA{190, 125, 100, 255})
	mask := image.NewGray(src.Bounds())
	for y := 3; y < 6; y++ {
		for x := 3; x < 6; x++ {
			mask.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	profile, _ := BeautyProfile("natural")
	out, err := New(Options{}).ProcessWithSkin(context.Background(), src, Config{Intensity: 1, Beauty: profile}, mask)
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 9; y++ {
		for x := 0; x < 9; x++ {
			if mask.GrayAt(x, y).Y == 0 && out.(*image.NRGBA).NRGBAAt(x, y) != src.NRGBAAt(x, y) {
				t.Fatalf("neutral color recipe changed pixel outside beauty mask at %d,%d", x, y)
			}
		}
	}
}

func TestBeautySkinProtectionUsesDetectedMaskAndPreservesMonochrome(t *testing.T) {
	src := solid(8, 8, color.NRGBA{220, 150, 100, 255})
	mask := image.NewGray(src.Bounds())
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			mask.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	beauty := BeautyConfig{Enabled: true, ProtectSkinColors: true}
	grade := Config{Adjustments: Adjustments{Saturation: -1}, Intensity: 1}
	plain := run(t, src, grade)
	protectedImg, err := New(Options{}).ProcessWithSkin(context.Background(), src, Config{Adjustments: grade.Adjustments, Intensity: 1, Beauty: beauty}, mask)
	if err != nil {
		t.Fatal(err)
	}
	protected := protectedImg.(*image.NRGBA).NRGBAAt(4, 4)
	if int(protected.R)-int(protected.B) <= int(plain.NRGBAAt(4, 4).R)-int(plain.NRGBAAt(4, 4).B) {
		t.Fatal("the detected skin mask did not protect complexion from the grade")
	}
	mono := grade
	mono.Adjustments.Mono = Monochrome{Enabled: true, Red: .36, Green: .52, Blue: .12}
	plainMono := run(t, src, mono)
	protectedMono, err := New(Options{}).ProcessWithSkin(context.Background(), src, Config{Adjustments: mono.Adjustments, Intensity: 1, Beauty: beauty}, mask)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := protectedMono.(*image.NRGBA).NRGBAAt(4, 4), plainMono.NRGBAAt(4, 4); got != want {
		t.Fatalf("skin protection changed monochrome preset output: got %v want %v", got, want)
	}
}

func TestInputIsNeverModified(t *testing.T) {
	src := ramp()
	before := append([]uint8(nil), src.Pix...)
	_ = run(t, src, full(Adjustments{Exposure: 1.5, Contrast: 0.5, Saturation: -1, Fade: 0.5}))
	if !bytes.Equal(before, src.Pix) {
		t.Fatal("the source pixels changed")
	}
}

func TestIntensityBlendsTheWholeTransform(t *testing.T) {
	src := solid(8, 8, color.NRGBA{120, 90, 70, 255})
	a := Adjustments{Exposure: 1, Saturation: -0.6, Contrast: 0.4, Split: SplitTone{ShadowHue: 260, ShadowAmount: 1}, Curves: Curves{Master: []Point{{0, 0.1}, {1, 0.9}}}}
	f := px(run(t, src, Config{Adjustments: a, Intensity: 1}), 3, 3)
	h := px(run(t, src, Config{Adjustments: a, Intensity: 0.5}), 3, 3)
	s := src.NRGBAAt(3, 3)
	for i, pair := range [][3]uint8{{s.R, f.R, h.R}, {s.G, f.G, h.G}, {s.B, f.B, h.B}} {
		want := (float64(pair[0]) + float64(pair[1])) / 2
		if math.Abs(float64(pair[2])-want) > 1.5 {
			t.Fatalf("channel %d: half intensity %d, want about %.1f (src %d, full %d)", i, pair[2], want, pair[0], pair[1])
		}
	}
}

func TestExposureIsLinearLight(t *testing.T) {
	out := run(t, solid(4, 4, color.NRGBA{128, 128, 128, 255}), full(Adjustments{Exposure: 1}))
	// sRGB 128 → linear 0.2158 → ×2 = 0.4317 → sRGB 0.690 → 176
	if v := px(out, 1, 1).R; math.Abs(float64(v)-176) > 1 {
		t.Fatalf("+1 EV on mid grey = %d, want 176", v)
	}
	// strong exposure never folds tones over and white stays white
	r := run(t, ramp(), full(Adjustments{Exposure: 2}))
	for x := 1; x < 256; x++ {
		if int(px(r, x, 0).R)+1 < int(px(r, x-1, 0).R) {
			t.Fatalf("tones reversed at %d", x)
		}
	}
	if px(r, 255, 0).R != 255 || px(r, 200, 0).R >= 255 && px(r, 150, 0).R >= 255 {
		t.Fatalf("white must stay white and highlights must roll off, got %d / %d / %d", px(r, 255, 0).R, px(r, 200, 0).R, px(r, 150, 0).R)
	}
}

func TestHighlightShoulderIsSmooth(t *testing.T) {
	prev := 0.0
	for i := 0; i <= 400; i++ {
		x := float64(i) / 200 // 0..2
		y := Shoulder(x, 0.75, 2)
		if y < prev-1e-12 || y > 1 {
			t.Fatalf("shoulder not monotone/bounded at %v: %v", x, y)
		}
		prev = y
	}
	if Shoulder(0.5, 0.75, 2) != 0.5 || Shoulder(2, 0.75, 2) != 1 || Shoulder(0.9, 0.75, 1) != 0.9 {
		t.Fatal("the shoulder must leave values below the knee alone and reach exactly 1 at the top")
	}
}

func TestSaturationAndVibrance(t *testing.T) {
	src := solid(2, 2, color.NRGBA{200, 80, 60, 255})
	g := px(run(t, src, full(Adjustments{Saturation: -1})), 0, 0)
	if absd(g.R, g.G) > 1 || absd(g.G, g.B) > 1 {
		t.Fatalf("saturation -1 must give grey, got %v", g)
	}
	// vibrance lifts a muted colour more than a saturated one
	muted := solid(2, 2, color.NRGBA{120, 130, 150, 255})
	vivid := solid(2, 2, color.NRGBA{40, 90, 230, 255})
	chroma := func(c color.NRGBA) float64 {
		return float64(max(c.R, c.G, c.B)) - float64(min(c.R, c.G, c.B))
	}
	gain := func(src *image.NRGBA) float64 {
		return chroma(px(run(t, src, full(Adjustments{Vibrance: 1})), 0, 0)) / chroma(src.NRGBAAt(0, 0))
	}
	if gm, gv := gain(muted), gain(vivid); gm <= gv {
		t.Fatalf("vibrance gain muted %.2f must exceed vivid %.2f", gm, gv)
	}
	// vibrance is gentler on skin than on a non-skin colour of similar chroma
	skin := solid(2, 2, color.NRGBA{200, 150, 125, 255})
	teal := solid(2, 2, color.NRGBA{125, 175, 200, 255})
	if gs, gt := gain(skin), gain(teal); gs >= gt {
		t.Fatalf("vibrance on skin %.2f must be below teal %.2f", gs, gt)
	}
}

func TestWhiteBalanceKeepsNeutralLuminance(t *testing.T) {
	grey := solid(2, 2, color.NRGBA{128, 128, 128, 255})
	w := px(run(t, grey, full(Adjustments{Temperature: 0.8})), 0, 0)
	c := px(run(t, grey, full(Adjustments{Temperature: -0.8})), 0, 0)
	m := px(run(t, grey, full(Adjustments{Tint: 0.8})), 0, 0)
	if !(w.R > w.B) || !(c.B > c.R) || !(m.G < m.R && m.G < m.B) {
		t.Fatalf("warm %v cool %v magenta %v", w, c, m)
	}
	for _, p := range []color.NRGBA{w, c, m} {
		y := Luma(float64(p.R), float64(p.G), float64(p.B))
		if math.Abs(y-128) > 4 {
			t.Fatalf("white balance must not change grey luminance much: %v (luma %.1f)", p, y)
		}
	}
}

func TestToneControlsKeepBlackWhiteAndOrder(t *testing.T) {
	for name, a := range map[string]Adjustments{
		"contrast+": {Contrast: 1}, "contrast-": {Contrast: -1}, "shadows+": {Shadows: 1}, "shadows-": {Shadows: -1},
		"highlights-": {Highlights: -1}, "highlights+": {Highlights: 1}, "whites": {Whites: 1}, "blacks": {Blacks: -1},
		"midtones": {Midtones: 1}, "brightness": {Brightness: -1}, "whiteLevel": {WhiteLevel: 0.2},
	} {
		out := run(t, ramp(), full(a))
		if px(out, 0, 0).R > 1 || px(out, 255, 0).R < 254 {
			t.Errorf("%s: black/white moved to %d/%d", name, px(out, 0, 0).R, px(out, 255, 0).R)
		}
		for x := 1; x < 256; x++ {
			if int(px(out, x, 0).R)+1 < int(px(out, x-1, 0).R) {
				t.Errorf("%s: tones reversed at %d", name, x)
				break
			}
		}
	}
	// the effects go the right way
	mid := func(a Adjustments, x int) int { return int(px(run(t, ramp(), full(a)), x, 0).R) }
	if mid(Adjustments{Shadows: 1}, 50) <= 52 || mid(Adjustments{Highlights: -1}, 210) >= 208 || mid(Adjustments{Contrast: 1}, 64) >= 62 || mid(Adjustments{Contrast: 1}, 192) <= 194 {
		t.Fatal("shadows lift, highlights compress and contrast spreads the tones")
	}
	// black point and fade change the ends on purpose
	if mid(Adjustments{BlackPoint: 0.1}, 20) != 0 {
		t.Fatal("black point must deepen the darkest tones to black")
	}
	if v := mid(Adjustments{Fade: 1}, 0); v < 38 || v > 44 {
		t.Fatalf("fade 1 lifts black to about 41, got %d", v)
	}
}

func TestCurves(t *testing.T) {
	id, err := NewCurve([]Point{{0, 0}, {1, 1}}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []float64{0, 0.1, 0.5, 0.77, 1} {
		if math.Abs(id.Eval(x)-x) > 1e-12 {
			t.Fatalf("identity curve at %v = %v", x, id.Eval(x))
		}
	}
	s, _ := NewCurve([]Point{{0, 0}, {0.25, 0.18}, {0.75, 0.84}, {1, 1}}, true)
	prev := -1.0
	for i := 0; i <= 1000; i++ {
		v := s.Eval(float64(i) / 1000)
		if v < prev-1e-12 || v < 0 || v > 1 {
			t.Fatalf("monotone points gave a non-monotone curve at %d", i)
		}
		prev = v
	}
	if math.Abs(s.Eval(0.25)-0.18) > 1e-12 || math.Abs(s.Eval(0.75)-0.84) > 1e-12 {
		t.Fatal("the curve must pass through its points")
	}
	// endpoints: flat outside the first and last point
	e, _ := NewCurve([]Point{{0.1, 0.2}, {0.9, 0.8}}, true)
	if e.Eval(0) != 0.2 || e.Eval(1) != 0.8 {
		t.Fatalf("endpoints %v %v", e.Eval(0), e.Eval(1))
	}
	for name, pts := range map[string][]Point{
		"one point":  {{0.5, 0.5}},
		"x repeats":  {{0, 0}, {0, 1}},
		"x decrease": {{0.5, 0}, {0.2, 1}},
		"outside":    {{0, 0}, {1, 1.2}},
		"NaN":        {{0, math.NaN()}, {1, 1}},
	} {
		if _, err := NewCurve(pts, false); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
	if _, err := NewCurve([]Point{{0, 0}, {0.5, 0.6}, {1, 0.4}}, true); err == nil {
		t.Error("a decreasing master curve must be rejected")
	}
	if _, err := NewCurve([]Point{{0, 1}, {1, 0}}, false); err != nil {
		t.Error("a channel curve may invert")
	}
	// channel curve applied through the engine: red only
	out := px(run(t, solid(2, 2, color.NRGBA{100, 100, 100, 255}), full(Adjustments{Curves: Curves{Red: []Point{{0, 0}, {1, 0.5}}}})), 0, 0)
	if absd(out.R, 50) > 1 || absd(out.G, 100) > 1 {
		t.Fatalf("red curve result %v", out)
	}
}

func TestMonochromeMixAndToning(t *testing.T) {
	red := solid(2, 2, color.NRGBA{200, 40, 40, 255})
	r := px(run(t, red, full(Adjustments{Mono: Monochrome{Enabled: true, Red: 0.8, Green: 0.15, Blue: 0.05}})), 0, 0)
	b := px(run(t, red, full(Adjustments{Mono: Monochrome{Enabled: true, Red: 0.05, Green: 0.15, Blue: 0.8}})), 0, 0)
	if absd(r.R, r.G) > 1 || absd(r.G, r.B) > 1 {
		t.Fatalf("monochrome must be neutral without toning: %v", r)
	}
	if int(r.R)-int(b.R) < 80 {
		t.Fatalf("the channel mix must matter (not an RGB average): red-weighted %d vs blue-weighted %d", r.R, b.R)
	}
	toned := px(run(t, solid(2, 2, color.NRGBA{60, 60, 60, 255}), full(Adjustments{Mono: Monochrome{Enabled: true, Red: 1, Green: 1, Blue: 1}, Split: SplitTone{ShadowHue: 30, ShadowAmount: 1}})), 0, 0)
	if !(toned.R > toned.B) {
		t.Fatalf("warm shadow toning expected, got %v", toned)
	}
}

func TestLUTProcessing(t *testing.T) {
	id := lut.Identity(33)
	id.SHA256 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	src := ramp()
	out := run(t, src, Config{Intensity: 1, LUT: &LUTRef{SHA256: id.SHA256, Amount: 1}, LUTTable: id})
	for x := 0; x < 256; x++ {
		if absd(px(out, x, 0).R, uint8(x)) > 1 {
			t.Fatalf("identity LUT changed %d to %d", x, px(out, x, 0).R)
		}
	}
	inv := lut.Generate("invert", 17, func(r, g, b float64) (float64, float64, float64) { return 1 - r, 1 - g, 1 - b })
	inv.SHA256 = id.SHA256
	half := run(t, solid(2, 2, color.NRGBA{40, 40, 40, 255}), Config{Intensity: 1, LUT: &LUTRef{SHA256: id.SHA256, Amount: 0.5}, LUTTable: inv})
	if v := px(half, 0, 0).R; absd(v, 128) > 1 {
		t.Fatalf("an invert LUT at amount 0.5 must give middle grey, got %d", v)
	}
	if _, err := New(Options{}).Process(context.Background(), src, Config{Intensity: 1, LUT: &LUTRef{SHA256: id.SHA256, Amount: 1}}); !errors.Is(err, ErrLUTMissing) {
		t.Fatalf("an unresolved LUT must be an error, got %v", err)
	}
}

func TestDeterministicAcrossRunsAndWorkerCounts(t *testing.T) {
	src := testScene(320, 200)
	c := Config{Adjustments: Adjustments{Contrast: 0.3, Grain: Grain{Amount: 0.6}, Split: SplitTone{ShadowHue: 220, ShadowAmount: 0.5}}, Intensity: 0.8, Seed: 42}
	a, _ := New(Options{Workers: 1}).Process(context.Background(), src, c)
	b, _ := New(Options{Workers: 4}).Process(context.Background(), src, c)
	d, _ := New(Options{Workers: 3}).Process(context.Background(), src, c)
	if !bytes.Equal(a.(*image.NRGBA).Pix, b.(*image.NRGBA).Pix) || !bytes.Equal(a.(*image.NRGBA).Pix, d.(*image.NRGBA).Pix) {
		t.Fatal("output must not depend on scheduling")
	}
	c.Seed = 43
	e, _ := New(Options{}).Process(context.Background(), src, c)
	if bytes.Equal(a.(*image.NRGBA).Pix, e.(*image.NRGBA).Pix) {
		t.Fatal("another photograph identity must give other grain")
	}
}

func TestGrainIsSubtleLuminanceNoise(t *testing.T) {
	src := solid(256, 256, color.NRGBA{128, 128, 128, 255})
	out := run(t, src, Config{Adjustments: Adjustments{Grain: Grain{Amount: 1}}, Intensity: 1, Seed: 7})
	var sum, sq float64
	chromatic := 0
	for i := 0; i < len(out.Pix); i += 4 {
		v := float64(out.Pix[i+1]) - 128
		sum += v
		sq += v * v
		if absd(out.Pix[i], out.Pix[i+2]) > 2 {
			chromatic++
		}
	}
	n := float64(len(out.Pix) / 4)
	mean, sd := sum/n, math.Sqrt(sq/n)
	if math.Abs(mean) > 0.5 || sd < 3 || sd > 14 || chromatic > 0 {
		t.Fatalf("grain mean %.2f sd %.2f chromatic pixels %d", mean, sd, chromatic)
	}
}

func TestCancellationAndLimits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(Options{}).Process(ctx, ramp(), full(Adjustments{Contrast: 0.2})); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled request must fail with context.Canceled, got %v", err)
	}
	e := New(Options{MaxPixels: 100})
	if _, err := e.Process(context.Background(), solid(20, 20, color.NRGBA{A: 255}), full(Adjustments{Contrast: 0.2})); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over the pixel limit: %v", err)
	}
	if _, err := e.Process(context.Background(), image.NewNRGBA(image.Rect(0, 0, 0, 5)), full(Adjustments{Contrast: 0.2})); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("empty image: %v", err)
	}
	if _, err := e.Process(context.Background(), nil, full(Adjustments{})); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("nil image: %v", err)
	}
}

func TestInvalidConfigurationsAreRejected(t *testing.T) {
	for name, c := range map[string]Config{
		"intensity > 1": {Intensity: 1.5},
		"NaN exposure":  {Intensity: 1, Adjustments: Adjustments{Exposure: math.NaN()}},
		"inf contrast":  {Intensity: 1, Adjustments: Adjustments{Contrast: math.Inf(1)}},
		"exposure 9":    {Intensity: 1, Adjustments: Adjustments{Exposure: 9}},
		"mono zero mix": {Intensity: 1, Adjustments: Adjustments{Mono: Monochrome{Enabled: true}}},
		"bad lut ref":   {Intensity: 1, LUT: &LUTRef{SHA256: "../../etc/passwd", Amount: 1}},
		"bad curve":     {Intensity: 1, Adjustments: Adjustments{Curves: Curves{Master: []Point{{0, 1}, {1, 0}}}}},
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestHashIdentifiesOutputAffectingConfiguration(t *testing.T) {
	a := Config{Adjustments: Adjustments{Contrast: 0.2}, Intensity: 0.8, LUT: &LUTRef{SHA256: "cc", Title: "x", Amount: 1}}
	b := a
	b.LUT = &LUTRef{SHA256: "cc", Title: "renamed", Size: 33, Amount: 1}
	b.Seed = 99
	if a.Hash() != b.Hash() {
		t.Fatal("title, size and seed do not change pixels and must not change the hash")
	}
	c := a
	c.Intensity = 0.7
	if a.Hash() == c.Hash() {
		t.Fatal("intensity must change the hash")
	}
}

func TestJPEGInputMatchesNRGBAInput(t *testing.T) {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, testScene(64, 48), &jpeg.Options{Quality: 95})
	ycc, _ := jpeg.Decode(bytes.NewReader(buf.Bytes()))
	nrgba := image.NewNRGBA(ycc.Bounds())
	draw.Draw(nrgba, nrgba.Bounds(), ycc, ycc.Bounds().Min, draw.Src)
	c := full(Adjustments{Contrast: 0.4, Vibrance: 0.3})
	a, b := run(t, ycc, c), run(t, nrgba, c)
	for i := range a.Pix {
		if absd(a.Pix[i], b.Pix[i]) > 1 {
			t.Fatalf("YCbCr fast path differs from the generic path at byte %d: %d vs %d", i, a.Pix[i], b.Pix[i])
		}
	}
}

func absd(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func testScene(w, h int) *image.NRGBA { return sample.Scene(w, h) }
