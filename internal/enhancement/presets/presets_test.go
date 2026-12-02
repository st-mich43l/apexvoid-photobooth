package presets

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	e "github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
)

var update = flag.Bool("update", false, "rewrite the built-in LUT assets and the visual regression goldens")

func registry(t *testing.T) *Registry {
	t.Helper()
	r, warn, err := New(t.TempDir())
	if err != nil || len(warn) > 0 {
		t.Fatal(err, warn)
	}
	return r
}

// render grades img with a style at an intensity (default intensity when < 0).
func render(t *testing.T, r *Registry, id string, intensity float64, img image.Image) *image.NRGBA {
	t.Helper()
	p, ok := r.Get(id)
	if !ok {
		t.Fatalf("no style %s", id)
	}
	if intensity < 0 {
		intensity = p.DefaultIntensity
	}
	c, err := r.Config(r.Snapshot(true, id, intensity), 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.New(e.Options{}).Process(context.Background(), img, c)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := out.(*image.NRGBA); ok {
		return n
	}
	n := image.NewNRGBA(out.Bounds())
	for y := 0; y < n.Bounds().Dy(); y++ {
		for x := 0; x < n.Bounds().Dx(); x++ {
			n.Set(x, y, out.At(x, y))
		}
	}
	return n
}

func renderNoGrain(t *testing.T, r *Registry, id string, intensity float64, img image.Image) *image.NRGBA {
	t.Helper()
	s := r.Snapshot(true, id, intensity)
	if s.Adjustments != nil {
		a := *s.Adjustments
		a.Grain = e.Grain{}
		s.Adjustments = &a
	}
	c, err := r.Config(s, 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.New(e.Options{}).Process(context.Background(), img, c)
	if err != nil {
		t.Fatal(err)
	}
	return out.(*image.NRGBA)
}

func TestBuiltinLUTAssetsAreReproducible(t *testing.T) {
	for name := range builtinLUTs {
		want := GenerateBuiltinLUT(name).Encode()
		path := filepath.Join("assets", name+".cube")
		if *update {
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("assets/%s.cube is not the generator's output; run go test ./internal/enhancement/presets -run TestBuiltinLUTAssetsAreReproducible -update", name)
		}
		if _, err := lut.Parse(got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestCatalogue(t *testing.T) {
	r := registry(t)
	list := r.List()
	want := []string{"original", "seoul-soft", "studio-clean", "rose-bloom", "golden-film", "tokyo-cool", "retro-90s", "noir-glam", "apexvoid-signature"}
	if len(list) != len(want) {
		t.Fatalf("%d styles, want %d", len(list), len(want))
	}
	i18n, err := os.ReadFile("../../../frontend/src/shared/i18n.ts")
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range list {
		if p.ID != want[i] || !p.Builtin || p.Version < 1 || p.ColorProfile != "srgb" {
			t.Fatalf("style %d = %+v", i, p)
		}
		if p.DefaultIntensity <= 0 || p.DefaultIntensity > 1 {
			t.Fatalf("%s default intensity %v", p.ID, p.DefaultIntensity)
		}
		for _, k := range []string{p.NameKey, p.DescriptionKey} {
			if c := regexp.MustCompile(`\b`+k+`:`).FindAll(i18n, -1); len(c) != 2 {
				t.Fatalf("%s: translation key %q must exist once in English and once in Vietnamese (found %d)", p.ID, k, len(c))
			}
		}
		if p.LUT != nil {
			if _, err := r.Table(p.LUT.SHA256); err != nil {
				t.Fatalf("%s: built-in LUT: %v", p.ID, err)
			}
		}
	}
	// deterministic order on every load
	again := registry(t).List()
	for i := range list {
		if list[i].ID != again[i].ID {
			t.Fatal("order must be stable")
		}
	}
	if !r.Snapshot(true, OriginalID, 1).Config(0, nil).IsIdentity() {
		t.Fatal("Original must be an exact bypass")
	}
	if err := r.Remove("seoul-soft"); !errors.Is(err, ErrBuiltin) {
		t.Fatalf("built-ins are protected, got %v", err)
	}
	// List returns copies: changing them does not change the catalogue
	l := r.List()
	l[1].Adjustments.Exposure = 3
	if p, _ := r.Get("seoul-soft"); p.Adjustments.Exposure == 3 {
		t.Fatal("the catalogue must not be mutable through List")
	}
}

func TestSnapshotsFreezeTheRecipeAndFallBackSafely(t *testing.T) {
	r := registry(t)
	if s := r.Snapshot(false, "seoul-soft", 0.8); s.Enabled || s.Active() {
		t.Fatal("disabled must snapshot as disabled")
	}
	s := r.Snapshot(true, "golden-film", 0.7)
	if !s.Active() || s.PresetID != "golden-film" || s.PresetVersion != 1 || s.Engine != e.ProcessingVersion || s.Adjustments == nil || s.LUT == nil {
		t.Fatalf("snapshot %+v", s)
	}
	back, err := e.ParseSnapshot(s.String())
	if err != nil || back.String() != s.String() {
		t.Fatalf("snapshot must round-trip: %v", err)
	}
	f := r.Snapshot(true, "deleted-style", 0.8)
	if f.PresetID != OriginalID || f.Fallback != "preset_unavailable" || f.Active() {
		t.Fatalf("unknown style must fall back to Original, got %+v", f)
	}
	if c := r.Snapshot(true, "studio-clean", math.NaN()); c.Intensity != 0 {
		t.Fatal("NaN intensity must clamp to 0")
	}
	if c := r.Snapshot(true, "studio-clean", 7); c.Intensity != 1 {
		t.Fatal("intensity above 1 must clamp to 1")
	}
	if d, _ := e.ParseSnapshot(""); d.Enabled {
		t.Fatal("sessions without a snapshot are not enhanced")
	}
}

// ---- photographic quality guards ----

func ramp() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 2))
	for x := 0; x < 256; x++ {
		img.SetNRGBA(x, 0, color.NRGBA{uint8(x), uint8(x), uint8(x), 255})
		img.SetNRGBA(x, 1, color.NRGBA{uint8(x), uint8(x), uint8(x), 255})
	}
	return img
}

func TestEveryStyleKeepsTonesInOrderAndDetailAtBothEnds(t *testing.T) {
	r := registry(t)
	for _, p := range r.List()[1:] {
		out := renderNoGrain(t, r, p.ID, 1, ramp()) // grain is noise by design; it has its own tests
		lum := func(x int) float64 { c := out.NRGBAAt(x, 0); return e.Luma(float64(c.R), float64(c.G), float64(c.B)) }
		for x := 1; x < 256; x++ {
			if lum(x) < lum(x-1)-1.5 {
				t.Errorf("%s: tones reversed at %d", p.ID, x)
				break
			}
		}
		distinct := func(a, b int) int {
			seen := map[int]bool{}
			for x := a; x <= b; x++ {
				seen[int(math.Round(lum(x)))] = true
			}
			return len(seen)
		}
		if n := distinct(0, 50); n < 18 {
			t.Errorf("%s: crushed blacks, only %d distinct shadow levels", p.ID, n)
		}
		if n := distinct(205, 255); n < 18 {
			t.Errorf("%s: blown highlights, only %d distinct highlight levels", p.ID, n)
		}
		if lum(255) < 225 || lum(0) > 45 {
			t.Errorf("%s: white %.0f / black %.0f", p.ID, lum(255), lum(0))
		}
	}
}

func hsv(c color.NRGBA) (h, s, v float64) {
	return toHSV(float64(c.R)/255, float64(c.G)/255, float64(c.B)/255)
}

func TestSkinStaysNatural(t *testing.T) {
	r := registry(t)
	for _, p := range r.List()[1:] {
		if p.Adjustments.Mono.Enabled {
			continue
		}
		for i, tone := range sample.SkinTones {
			src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
			for j := 0; j < len(src.Pix); j += 4 {
				src.Pix[j], src.Pix[j+1], src.Pix[j+2], src.Pix[j+3] = tone.R, tone.G, tone.B, 255
			}
			out := render(t, r, p.ID, -1, src).NRGBAAt(1, 1)
			h0, s0, _ := hsv(tone)
			h1, s1, _ := hsv(out)
			dh := math.Abs(math.Mod(h1-h0+540, 360) - 180)
			if dh > 10 {
				t.Errorf("%s: skin tone %d hue moved %.1f° (%v → %v)", p.ID, i, dh, tone, out)
			}
			if s1 < s0*0.55 || s1 > s0*1.3 {
				t.Errorf("%s: skin tone %d saturation %.2f → %.2f", p.ID, i, s0, s1)
			}
			// no artificial whitening: brightness may lift, but not wash out
			if l0, l1 := e.Luma(float64(tone.R), float64(tone.G), float64(tone.B)), e.Luma(float64(out.R), float64(out.G), float64(out.B)); l1 > l0+28 {
				t.Errorf("%s: skin tone %d brightened by %.0f levels", p.ID, i, l1-l0)
			}
		}
	}
}

func TestStudioCleanIsNeutralAndNoirIsMonochrome(t *testing.T) {
	r := registry(t)
	out := render(t, r, "studio-clean", 1, ramp())
	for x := 0; x < 256; x += 15 {
		c := out.NRGBAAt(x, 0)
		if max(c.R, c.G, c.B)-min(c.R, c.G, c.B) > 2 {
			t.Fatalf("Studio Clean must keep neutrals neutral, got %v at %d", c, x)
		}
	}
	// bright skin keeps facial detail in monochrome (no white-out)
	for i, tone := range sample.SkinTones[:3] {
		src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for j := 0; j < len(src.Pix); j += 4 {
			src.Pix[j], src.Pix[j+1], src.Pix[j+2], src.Pix[j+3] = tone.R, tone.G, tone.B, 255
		}
		if v := render(t, r, "noir-glam", -1, src).NRGBAAt(0, 0).G; v > 232 {
			t.Errorf("Noir Glam: skin tone %d becomes %d (facial detail lost)", i, v)
		}
	}
	scene := sample.Scene(120, 80)
	noir := render(t, r, "noir-glam", -1, scene)
	for i := 0; i < len(noir.Pix); i += 4 {
		if d := int(max(noir.Pix[i], noir.Pix[i+1], noir.Pix[i+2])) - int(min(noir.Pix[i], noir.Pix[i+1], noir.Pix[i+2])); d > 8 {
			t.Fatalf("Noir Glam must be monochrome with at most faint toning, channel spread %d", d)
		}
	}
}

func TestStylesAreRecognisablyDifferent(t *testing.T) {
	r := registry(t)
	scene := sample.Scene(150, 100)
	list := r.List()
	outs := map[string]*image.NRGBA{}
	for _, p := range list {
		outs[p.ID] = render(t, r, p.ID, -1, scene)
	}
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			a, b := outs[list[i].ID], outs[list[j].ID]
			var sum float64
			for k := range a.Pix {
				sum += math.Abs(float64(a.Pix[k]) - float64(b.Pix[k]))
			}
			if mean := sum / float64(len(a.Pix)*3/4); mean < 3.5 {
				t.Errorf("%s and %s are nearly identical (mean difference %.2f levels)", list[i].ID, list[j].ID, mean)
			}
		}
	}
}

func TestIntensityZeroAndFull(t *testing.T) {
	r := registry(t)
	scene := sample.Scene(60, 40)
	for _, p := range r.List()[1:] {
		c, err := r.Config(r.Snapshot(true, p.ID, 0), 1)
		if err != nil {
			t.Fatal(err)
		}
		if out, _ := e.New(e.Options{}).Process(context.Background(), scene, c); out != image.Image(scene) {
			t.Fatalf("%s at intensity 0 must be the original image", p.ID)
		}
	}
}

// ---- visual regression ----

func TestVisualRegressionGoldens(t *testing.T) {
	r := registry(t)
	scene := sample.Scene(96, 64)
	for _, p := range r.List() {
		out := render(t, r, p.ID, -1, scene)
		path := filepath.Join("testdata", "golden", p.ID+".png")
		if *update {
			_ = os.MkdirAll(filepath.Dir(path), 0o755)
			var buf bytes.Buffer
			_ = png.Encode(&buf, out)
			if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("%s: %v (run with -update to create goldens)", p.ID, err)
		}
		g, err := png.Decode(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		worst, total := 0, 0
		for y := 0; y < 64; y++ {
			for x := 0; x < 96; x++ {
				a := out.NRGBAAt(x, y)
				b := color.NRGBAModel.Convert(g.At(x, y)).(color.NRGBA)
				for _, d := range []int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
					if d < 0 {
						d = -d
					}
					worst, total = max(worst, d), total+d
				}
			}
		}
		if worst > 3 || float64(total)/(96*64*3) > 0.5 {
			t.Errorf("%s drifted from its golden (worst %d, mean %.2f); if intended, bump the style version and run -update", p.ID, worst, float64(total)/(96*64*3))
		}
	}
}

// ---- imported LUTs ----

func TestImportLUTIsValidatedStoredAndReproducible(t *testing.T) {
	dir := t.TempDir()
	r, _, _ := New(dir)
	warm := lut.Generate("Warm Test", 9, func(rr, g, b float64) (float64, float64, float64) { return math.Min(1, rr*1.05), g, b * 0.95 })
	data := warm.Encode()
	p, err := r.ImportLUT("../../evil\x00name.cube", data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.ID, "lut-") || p.Builtin || p.Category != "custom" {
		t.Fatalf("custom style %+v", p)
	}
	if strings.ContainsAny(p.Name, "/\\\x00") {
		t.Fatalf("names must be sanitised: %q", p.Name)
	}
	stored := filepath.Join(dir, "luts", p.LUT.SHA256+".cube")
	if b, err := os.ReadFile(stored); err != nil || !bytes.Equal(b, data) {
		t.Fatalf("LUT must be stored content-addressed at %s: %v", stored, err)
	}
	if again, err := r.ImportLUT("Another name", data); err != nil || again.ID != p.ID {
		t.Fatalf("importing the same content again must return the same style: %v %v", again.ID, err)
	}
	// survives a restart
	r2, warn, _ := New(dir)
	if _, ok := r2.Get(p.ID); !ok || len(warn) > 0 {
		t.Fatalf("custom style must persist: %v", warn)
	}
	snap := r2.Snapshot(true, p.ID, 1)
	// the operator removes the style: sessions that used it still render
	if err := r2.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := r2.Get(p.ID); ok {
		t.Fatal("removed style still listed")
	}
	r3, _, _ := New(dir)
	if _, err := r3.Config(snap, 1); err != nil {
		t.Fatalf("a session snapshot must still resolve its LUT after the style was removed: %v", err)
	}
	// tampered storage is detected, never used silently
	if err := os.WriteFile(stored, lut.Identity(9).Encode(), 0o644); err != nil {
		t.Fatal(err)
	}
	r4, _, _ := New(dir)
	if _, err := r4.Config(snap, 1); !errors.Is(err, e.ErrLUTMissing) {
		t.Fatalf("changed LUT content must not be used, got %v", err)
	}
}

func TestImportRejectsUnsupportedAndLogLUTs(t *testing.T) {
	r, _, _ := New(t.TempDir())
	if _, err := r.ImportLUT("x", []byte("LUT_1D_SIZE 2\n0 0 0\n1 1 1\n")); !errors.Is(err, lut.ErrUnsupported1D) {
		t.Fatalf("1D: %v", err)
	}
	if _, err := r.ImportLUT("bad", []byte("not a lut")); err == nil {
		t.Fatal("garbage must be rejected")
	}
	if _, err := r.ImportLUT("Canon C-Log3 to Rec709.cube", lut.Identity(5).Encode()); !errors.Is(err, ErrLogLUT) {
		t.Fatalf("log LUT by name: %v", err)
	}
	slog := lut.Identity(5)
	slog.Title = "S-Log3 SGamut3.Cine to 709"
	if _, err := r.ImportLUT("pretty.cube", slog.Encode()); !errors.Is(err, ErrLogLUT) {
		t.Fatalf("log LUT by title: %v", err)
	}
	if len(r.List()) != 9 {
		t.Fatal("rejected imports must not add styles")
	}
	if _, err := r.Table("../../etc/passwd"); err == nil {
		t.Fatal("a non-checksum LUT reference must be rejected")
	}
}

func TestCorruptCustomIndexIsSetAside(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "presets.json"), []byte("{oops"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, warn, err := New(dir)
	if err != nil || len(warn) != 1 || len(r.List()) != 9 {
		t.Fatalf("corrupt index: %v %v", err, warn)
	}
	if _, err := os.Stat(filepath.Join(dir, "presets.json.corrupt")); err != nil {
		t.Fatal("the unreadable file must be kept aside")
	}
	// an entry that tries to shadow a built-in is skipped
	bad := `{"schema":1,"presets":[{"id":"seoul-soft","version":1,"category":"custom","defaultIntensity":1,"colorProfile":"srgb","adjustments":{}}]}`
	_ = os.WriteFile(filepath.Join(dir, "presets.json"), []byte(bad), 0o644)
	if _, warn, _ := New(dir); len(warn) != 1 {
		t.Fatalf("shadowing entry must be skipped: %v", warn)
	}
}

func ExampleRegistry_Snapshot() {
	r, _, _ := New("")
	s := r.Snapshot(true, "seoul-soft", 0.8)
	fmt.Println(s.PresetID, s.PresetVersion, s.Intensity, s.Engine)
	// Output: seoul-soft 1 0.8 pe2.0
}
