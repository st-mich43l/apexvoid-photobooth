package enhancement

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
)

// ProcessingVersion identifies the pixel algorithm. It is stored with every
// session snapshot and is part of every cache key; it must change whenever the
// output for an unchanged configuration changes.
const ProcessingVersion = "pe2.4"

// Point is a tone-curve control point; both coordinates are 0..1 in the
// display (sRGB-encoded) working space.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Curves are applied after the colour stage. Master is applied first, then
// the per-channel curve. Empty curves are the identity.
type Curves struct {
	Master []Point `json:"master,omitempty"`
	Red    []Point `json:"red,omitempty"`
	Green  []Point `json:"green,omitempty"`
	Blue   []Point `json:"blue,omitempty"`
}

// SplitTone tints shadows and highlights with luminance-neutral colour.
type SplitTone struct {
	ShadowHue       float64 `json:"shadowHue"`       // degrees 0..360
	ShadowAmount    float64 `json:"shadowAmount"`    // 0..1
	HighlightHue    float64 `json:"highlightHue"`    // degrees 0..360
	HighlightAmount float64 `json:"highlightAmount"` // 0..1
	Balance         float64 `json:"balance"`         // -1 (favour shadows) .. 1 (favour highlights)
}

// Monochrome replaces colour by a weighted channel mix.
type Monochrome struct {
	Enabled  bool    `json:"enabled"`
	Red      float64 `json:"red"`   // channel mix weights, -2..2; normalised to sum 1
	Green    float64 `json:"green"` //
	Blue     float64 `json:"blue"`  //
	Contrast float64 `json:"contrast"`
}

// Grain is optional luminance film grain.
type Grain struct {
	Amount float64 `json:"amount"` // 0..1
	Size   float64 `json:"size"`   // 0 = 1; 0.5..3 relative to a 1600 px short side
}

// Adjustments is the photographic recipe. Its zero value changes nothing.
type Adjustments struct {
	Exposure    float64    `json:"exposure,omitempty"`    // EV, -3..3 (linear light)
	Temperature float64    `json:"temperature,omitempty"` // -1 cool .. 1 warm, relative to the decoded image
	Tint        float64    `json:"tint,omitempty"`        // -1 green .. 1 magenta
	WhiteLevel  float64    `json:"whiteLevel,omitempty"`  // 0..0.25 moves the white point down (brighter whites, soft shoulder)
	BlackPoint  float64    `json:"blackPoint,omitempty"`  // 0..0.15 input black level (deeper blacks)
	Midtones    float64    `json:"midtones,omitempty"`    // -1..1 gamma: positive brightens midtones
	Contrast    float64    `json:"contrast,omitempty"`    // -1..1 S-curve around the middle grey of the display encoding
	Whites      float64    `json:"whites,omitempty"`      // -1..1 bright tones
	Blacks      float64    `json:"blacks,omitempty"`      // -1..1 dark tones
	Highlights  float64    `json:"highlights,omitempty"`  // -1 (compress) .. 1, luminance based
	Shadows     float64    `json:"shadows,omitempty"`     // -1 .. 1 (lift), luminance based
	Brightness  float64    `json:"brightness,omitempty"`  // -1..1 luminance midtone lift
	Fade        float64    `json:"fade,omitempty"`        // 0..1 matte: lifts the black output level
	Saturation  float64    `json:"saturation,omitempty"`  // -1..1
	Vibrance    float64    `json:"vibrance,omitempty"`    // -1..1, protects saturated colours and skin
	Split       SplitTone  `json:"split,omitzero"`
	Curves      Curves     `json:"curves,omitzero"`
	Mono        Monochrome `json:"mono,omitzero"`
	Grain       Grain      `json:"grain,omitzero"`
}

// LUTRef names a 3D LUT by content.
type LUTRef struct {
	SHA256 string  `json:"sha256"`
	Title  string  `json:"title,omitempty"`
	Size   int     `json:"size,omitempty"`
	Amount float64 `json:"amount"` // 0..1 mix of the LUT within the recipe
}

// Config is one processing request.
type Config struct {
	Adjustments Adjustments `json:"adjustments"`
	// Intensity blends the complete transform with the input: 0 = original, 1 = full effect.
	Intensity float64 `json:"intensity"`
	LUT       *LUTRef `json:"lut,omitempty"`
	// LUTTable is the parsed table for LUT (resolved by the caller, never serialised).
	LUTTable *lut.Table `json:"-"`
	// Seed makes film grain deterministic for one photograph (derive it from media identity).
	Seed   uint64       `json:"-"`
	Beauty BeautyConfig `json:"beauty,omitzero"`
}

// BeautyConfig is independent of the PE-1 colour recipe. Values are in 0..1.
// An absent or disabled beauty configuration preserves the PE-1 path exactly.
type BeautyConfig struct {
	Enabled             bool    `json:"enabled"`
	ProtectSkinColors   bool    `json:"protectSkinColors"`
	Profile             string  `json:"profile,omitempty"`
	Smoothing           float64 `json:"smoothing"`
	ToneBalance         float64 `json:"toneBalance"`
	Illumination        float64 `json:"illumination"`
	TexturePreservation float64 `json:"texturePreservation"`
	RednessCorrection   float64 `json:"rednessCorrection"`
}

func BeautyProfile(id string) (BeautyConfig, bool) {
	switch id {
	case "off":
		return BeautyConfig{Profile: "off"}, true
	case "natural":
		return BeautyConfig{Enabled: true, ProtectSkinColors: true, Profile: "natural", Smoothing: .25, ToneBalance: .20, Illumination: .10, TexturePreservation: .85, RednessCorrection: .15}, true
	case "soft":
		return BeautyConfig{Enabled: true, ProtectSkinColors: true, Profile: "soft", Smoothing: .40, ToneBalance: .30, Illumination: .15, TexturePreservation: .75, RednessCorrection: .20}, true
	case "studio":
		return BeautyConfig{Enabled: true, ProtectSkinColors: true, Profile: "studio", Smoothing: .15, ToneBalance: .25, Illumination: .20, TexturePreservation: .95, RednessCorrection: .15}, true
	default:
		return BeautyConfig{}, false
	}
}

func (b BeautyConfig) Validate() error {
	if b.Profile != "" {
		if _, ok := BeautyProfile(b.Profile); !ok {
			return fmt.Errorf("beauty.profile is not supported")
		}
	}
	for name, value := range map[string]float64{"beauty.smoothing": b.Smoothing, "beauty.toneBalance": b.ToneBalance, "beauty.illumination": b.Illumination, "beauty.texturePreservation": b.TexturePreservation, "beauty.rednessCorrection": b.RednessCorrection} {
		if err := finiteIn(name, value, 0, 1); err != nil {
			return err
		}
	}
	return nil
}

func (b BeautyConfig) IsIdentity() bool {
	// Skin-color protection modifies the PE-1 grade in the color pipeline; it
	// does not make a beauty-only request active by itself. A neutral PE-1
	// request with zero retouch controls is still an exact bypass.
	return !b.Enabled || (b.Smoothing == 0 && b.ToneBalance == 0 && b.Illumination == 0 && b.RednessCorrection == 0)
}

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// IsIdentity reports whether processing would leave the image unchanged; such
// requests are bypassed without touching pixels.
func (c Config) IsIdentity() bool {
	return c.Beauty.IsIdentity() && (!(c.Intensity > 0) || (c.Adjustments.IsZero() && (c.LUT == nil || c.LUT.Amount <= 0)))
}

// IsZero reports a neutral recipe.
func (a Adjustments) IsZero() bool {
	z, _ := json.Marshal(a)
	n, _ := json.Marshal(Adjustments{})
	return string(z) == string(n)
}

// Validate rejects out-of-range or non-finite values.
func (c Config) Validate() error {
	if err := c.Beauty.Validate(); err != nil {
		return err
	}
	if err := finiteIn("intensity", c.Intensity, 0, 1); err != nil {
		return err
	}
	if err := c.Adjustments.Validate(); err != nil {
		return err
	}
	if c.LUT != nil {
		if !sha256Re.MatchString(c.LUT.SHA256) {
			return errors.New("lut: invalid checksum")
		}
		if err := finiteIn("lut amount", c.LUT.Amount, 0, 1); err != nil {
			return err
		}
		if c.LUT.Amount > 0 && c.LUTTable == nil {
			return ErrLUTMissing
		}
		if c.LUTTable != nil && c.LUTTable.SHA256 != "" && c.LUTTable.SHA256 != c.LUT.SHA256 {
			return errors.New("lut: table does not match its reference")
		}
	}
	return nil
}

// Validate checks every adjustment range.
func (a Adjustments) Validate() error {
	checks := []struct {
		name     string
		v, lo, h float64
	}{
		{"exposure", a.Exposure, -3, 3}, {"temperature", a.Temperature, -1, 1}, {"tint", a.Tint, -1, 1},
		{"whiteLevel", a.WhiteLevel, 0, 0.25}, {"blackPoint", a.BlackPoint, 0, 0.15}, {"midtones", a.Midtones, -1, 1},
		{"contrast", a.Contrast, -1, 1}, {"whites", a.Whites, -1, 1}, {"blacks", a.Blacks, -1, 1},
		{"highlights", a.Highlights, -1, 1}, {"shadows", a.Shadows, -1, 1}, {"brightness", a.Brightness, -1, 1},
		{"fade", a.Fade, 0, 1}, {"saturation", a.Saturation, -1, 1}, {"vibrance", a.Vibrance, -1, 1},
		{"split.shadowHue", a.Split.ShadowHue, 0, 360}, {"split.shadowAmount", a.Split.ShadowAmount, 0, 1},
		{"split.highlightHue", a.Split.HighlightHue, 0, 360}, {"split.highlightAmount", a.Split.HighlightAmount, 0, 1},
		{"split.balance", a.Split.Balance, -1, 1},
		{"mono.red", a.Mono.Red, -2, 2}, {"mono.green", a.Mono.Green, -2, 2}, {"mono.blue", a.Mono.Blue, -2, 2},
		{"mono.contrast", a.Mono.Contrast, -1, 1},
		{"grain.amount", a.Grain.Amount, 0, 1}, {"grain.size", a.Grain.Size, 0, 3},
	}
	for _, c := range checks {
		if err := finiteIn(c.name, c.v, c.lo, c.h); err != nil {
			return err
		}
	}
	if a.Grain.Size != 0 && a.Grain.Size < 0.5 {
		return errors.New("grain.size must be 0 (default) or 0.5..3")
	}
	if a.Mono.Enabled && a.Mono.Red+a.Mono.Green+a.Mono.Blue < 0.1 {
		return errors.New("mono: the channel mix must add up to at least 0.1")
	}
	for name, pts := range map[string][]Point{"master": a.Curves.Master, "red": a.Curves.Red, "green": a.Curves.Green, "blue": a.Curves.Blue} {
		if _, err := NewCurve(pts, name == "master"); err != nil {
			return fmt.Errorf("curves.%s: %w", name, err)
		}
	}
	return nil
}

func finiteIn(name string, v, lo, hi float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < lo || v > hi {
		return fmt.Errorf("%s must be within %g..%g", name, lo, hi)
	}
	return nil
}

// Hash is a stable identity of everything that affects the output (cache keys,
// grain seeds). Seed and resolved tables are not part of it.
func (c Config) Hash() string {
	type canon struct {
		V string        `json:"v"`
		A Adjustments   `json:"a"`
		I float64       `json:"i"`
		L *LUTRef       `json:"l,omitempty"`
		B *BeautyConfig `json:"b,omitempty"`
	}
	l := c.LUT
	if l != nil {
		cp := LUTRef{SHA256: l.SHA256, Amount: l.Amount} // the title and size do not change pixels
		l = &cp
	}
	version := "pe1.1" // retain PE-1 grain seeds and pixel output byte-for-byte
	var beauty *BeautyConfig
	beautyChangesPixels := c.Beauty.Enabled && (!c.Beauty.IsIdentity() || (c.Beauty.ProtectSkinColors && !c.Adjustments.Mono.Enabled))
	if beautyChangesPixels {
		version = ProcessingVersion
		value := c.Beauty
		beauty = &value
	}
	b, _ := json.Marshal(canon{V: version, A: c.Adjustments, I: c.Intensity, L: l, B: beauty})
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
