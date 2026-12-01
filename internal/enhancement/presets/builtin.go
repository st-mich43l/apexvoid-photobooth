package presets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"

	e "github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

//go:embed assets/*.cube
var assets embed.FS

// OriginalID is the exact bypass.
const OriginalID = "original"

// DefaultID is the default style when enhancement is switched on.
const DefaultID = "seoul-soft"

// builtinAssetBySHA maps the content checksum of each embedded LUT to its file name.
var builtinAssetBySHA = map[string]string{}

// builtinLUT references an embedded asset by content.
func builtinLUT(name string, amount float64) *e.LUTRef {
	b, err := assets.ReadFile("assets/" + name + ".cube")
	if err != nil {
		panic("missing built-in LUT asset " + name)
	}
	s := sha256.Sum256(b)
	sum := hex.EncodeToString(s[:])
	builtinAssetBySHA[sum] = name
	return &e.LUTRef{SHA256: sum, Title: "ApexVoid " + name, Size: builtinLUTSize, Amount: amount}
}

func pts(v ...float64) []e.Point {
	out := make([]e.Point, 0, len(v)/2)
	for i := 0; i+1 < len(v); i += 2 {
		out = append(out, e.Point{X: v[i], Y: v[i+1]})
	}
	return out
}

// builtins is the fixed, ordered catalogue. Changing a recipe REQUIRES bumping
// its Version (sessions keep the recipe they started with either way).
func builtins() []Preset {
	return []Preset{
		{ID: OriginalID, Version: 1, NameKey: "enhPresetOriginal", DescriptionKey: "enhPresetOriginalDesc", Category: "original", DefaultIntensity: 1},

		// Signature Korean photobooth look: airy, soft roll-off, gentle lift,
		// muted colour, creamy (not white-washed) highlights, natural skin.
		{ID: "seoul-soft", Version: 1, NameKey: "enhPresetSeoulSoft", DescriptionKey: "enhPresetSeoulSoftDesc", Category: "portrait", DefaultIntensity: 0.8,
			Adjustments: e.Adjustments{
				Exposure: 0.15, Contrast: -0.22, Highlights: -0.5, Shadows: 0.3, Whites: -0.15, Fade: 0.05,
				Saturation: -0.14, Vibrance: 0.06, Temperature: 0.04, Tint: 0.02,
				Split:  e.SplitTone{HighlightHue: 40, HighlightAmount: 0.18, ShadowHue: 215, ShadowAmount: 0.05},
				Curves: e.Curves{Master: pts(0, 0.03, 0.25, 0.28, 0.75, 0.78, 1, 0.98)},
			}},

		// Professional studio portrait: neutral, accurate, moderate contrast,
		// controlled highlights, clean blacks. No grain, no tint.
		{ID: "studio-clean", Version: 1, NameKey: "enhPresetStudioClean", DescriptionKey: "enhPresetStudioCleanDesc", Category: "portrait", DefaultIntensity: 0.8,
			Adjustments: e.Adjustments{
				Contrast: 0.14, Highlights: -0.25, Shadows: 0.08, Whites: 0.12, Blacks: -0.12, Vibrance: 0.12,
			}},

		// Romantic pastel: soft contrast, muted colour, rose in the highlights
		// and a hint in the shadows; skin is protected from magenta casts.
		{ID: "rose-bloom", Version: 1, NameKey: "enhPresetRoseBloom", DescriptionKey: "enhPresetRoseBloomDesc", Category: "pastel", DefaultIntensity: 0.75,
			Adjustments: e.Adjustments{
				Exposure: 0.1, Contrast: -0.16, Highlights: -0.35, Shadows: 0.2, Fade: 0.08, Saturation: -0.18, Tint: 0.04,
				Split:  e.SplitTone{HighlightHue: 345, HighlightAmount: 0.26, ShadowHue: 320, ShadowAmount: 0.12, Balance: 0.2},
				Curves: e.Curves{Red: pts(0, 0.01, 0.5, 0.515, 1, 1)},
			}},

		// Warm analogue film: warm highlights, softened blacks, olive greens,
		// capped yellow/orange (generated LUT), optional fine grain.
		{ID: "golden-film", Version: 1, NameKey: "enhPresetGoldenFilm", DescriptionKey: "enhPresetGoldenFilmDesc", Category: "film", DefaultIntensity: 0.8,
			LUT: builtinLUT("golden-film", 0.85),
			Adjustments: e.Adjustments{
				Temperature: 0.22, Contrast: 0.1, Highlights: -0.3, Fade: 0.1, Saturation: -0.06,
				Split:  e.SplitTone{HighlightHue: 42, HighlightAmount: 0.22, ShadowHue: 25, ShadowAmount: 0.08},
				Curves: e.Curves{Master: pts(0, 0.03, 0.3, 0.28, 0.7, 0.73, 1, 0.97), Blue: pts(0, 0.025, 1, 0.95)},
				Grain:  e.Grain{Amount: 0.25, Size: 1},
			}},

		// Modern editorial: cool shadows, neutral clean whites, muted blues;
		// skin warmth is kept (cooling is modest and vibrance skin-aware).
		{ID: "tokyo-cool", Version: 1, NameKey: "enhPresetTokyoCool", DescriptionKey: "enhPresetTokyoCoolDesc", Category: "editorial", DefaultIntensity: 0.8,
			Adjustments: e.Adjustments{
				Temperature: -0.12, Contrast: 0.1, Highlights: -0.15, Whites: 0.14, Blacks: -0.06, Saturation: -0.22, Vibrance: 0.08,
				Split:  e.SplitTone{ShadowHue: 212, ShadowAmount: 0.3, HighlightHue: 195, HighlightAmount: 0.04, Balance: -0.3},
				Curves: e.Curves{Blue: pts(0, 0.02, 0.5, 0.505, 1, 1)},
			}},

		// Vintage 90s photobooth print: lifted blacks, faded colour, gentle
		// teal/amber split, restrained hue drift (generated LUT), analogue grain.
		{ID: "retro-90s", Version: 1, NameKey: "enhPresetRetro90s", DescriptionKey: "enhPresetRetro90sDesc", Category: "film", DefaultIntensity: 0.75,
			LUT: builtinLUT("retro-90s", 0.8),
			Adjustments: e.Adjustments{
				Fade: 0.22, Contrast: -0.06, Highlights: -0.22, Saturation: -0.2, Temperature: 0.07, Tint: 0.03,
				Split:  e.SplitTone{ShadowHue: 175, ShadowAmount: 0.16, HighlightHue: 45, HighlightAmount: 0.16},
				Curves: e.Curves{Green: pts(0, 0.02, 0.5, 0.5, 1, 0.97)},
				Grain:  e.Grain{Amount: 0.35, Size: 1.3},
			}},

		// Luxury monochrome: red-leaning channel mix flatters skin, deep but
		// not crushed blacks, luminous highlights, faint silver toning.
		{ID: "noir-glam", Version: 1, NameKey: "enhPresetNoirGlam", DescriptionKey: "enhPresetNoirGlamDesc", Category: "monochrome", DefaultIntensity: 1,
			Adjustments: e.Adjustments{
				Mono:   e.Monochrome{Enabled: true, Red: 0.36, Green: 0.52, Blue: 0.12, Contrast: 0.22},
				Blacks: -0.25, Whites: 0.04, Highlights: -0.45, Shadows: 0.08, Contrast: 0.04,
				Split: e.SplitTone{ShadowHue: 230, ShadowAmount: 0.05, HighlightHue: 40, HighlightAmount: 0.05},
			}},

		// ApexVoid brand look: cinematic contrast, muted violet shadows, rose
		// accents in the highlights, rich depth; skin contamination limited.
		{ID: "apexvoid-signature", Version: 1, NameKey: "enhPresetSignature", DescriptionKey: "enhPresetSignatureDesc", Category: "signature", DefaultIntensity: 0.8,
			Adjustments: e.Adjustments{
				Contrast: 0.24, Highlights: -0.32, Shadows: 0.06, Blacks: -0.1, Fade: 0.05, Saturation: -0.12, Vibrance: 0.12, Temperature: 0.02,
				Split:  e.SplitTone{ShadowHue: 265, ShadowAmount: 0.44, HighlightHue: 340, HighlightAmount: 0.24, Balance: -0.1},
				Curves: e.Curves{Master: pts(0, 0.02, 0.25, 0.21, 0.75, 0.81, 1, 0.98)},
			}},
	}
}
