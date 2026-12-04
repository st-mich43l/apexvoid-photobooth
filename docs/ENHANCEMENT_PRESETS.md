# Enhancement presets ("vibes")

These are the built-in styles of [photo enhancement](PHOTO_ENHANCEMENT.md). All of them are original ApexVoid
recipes. No commercial LUT or third-party preset was copied or sampled. The two built-in LUTs are generated from
documented functions in `internal/enhancement/presets/lutgen.go`, and a test proves the committed `.cube` files equal
the generator's output.

![All styles on the same synthetic source at their default intensity](img/pe1/pe1-contact-sheet.jpg)

*The same synthetic source in every tile (three stylised portraits with light, medium and deep skin, a ColorChecker
chart, a skin-tone row, a neutral ramp and a hue sweep), each style at its default intensity.*

## Catalogue

The order is fixed and is the order shown in Settings. Intensity is the default when the style is chosen.

| ID | Name | Intent | Main ingredients | Intensity | LUT | Grain |
| --- | --- | --- | --- | --- | --- | --- |
| `original` | Original | No grading; exact bypass | — | — | — | — |
| `seoul-soft` | Seoul Soft | Airy Korean photobooth look: soft roll-off, gentle lift, muted colour, creamy (not whitened) highlights, natural skin | +0.15 EV, contrast −0.22, highlights −0.5, shadows +0.3, whites −0.15, fade 0.05, saturation −0.14, vibrance +0.06, slight warmth, warm-cream highlight split, soft master curve | 80 % | — | — |
| `studio-clean` | Studio Clean | Neutral studio portrait: accurate colour, moderate contrast, controlled highlights | contrast +0.14, highlights −0.25, shadows +0.08, whites +0.12, blacks −0.12, vibrance +0.12; no tint (neutrals verified neutral) | 80 % | — | — |
| `rose-bloom` | Rosé Bloom | Romantic pastel with rose undertones, no magenta skin | +0.1 EV, contrast −0.16, highlights −0.35, shadows +0.2, fade 0.08, saturation −0.18, tint +0.04, rose highlight / mauve shadow split (skin-protected), slight red-curve lift | 75 % | — | — |
| `golden-film` | Golden Film | Warm analogue film: warm highlights, softened blacks, controlled yellow/orange | warmth +0.22, contrast +0.1, highlights −0.3, fade 0.1, golden highlight split, film master curve, blue lifted in the blacks, **film LUT** (greens lean olive, blues lean teal, yellow/orange saturation capped) | 80 % | `golden-film` 17³, amount 0.85 | 0.25 |
| `tokyo-cool` | Tokyo Cool | Modern editorial: cool shadows, clean whites, muted blues; skin keeps its warmth | warmth −0.12, contrast +0.1, whites +0.14, saturation −0.22, vibrance +0.08, blue shadow split (skin-protected), small blue lift in the blacks | 80 % | — | — |
| `retro-90s` | Retro 90s | Vintage photobooth print: lifted blacks, faded colour, restrained drift | fade 0.22, contrast −0.06, highlights −0.22, saturation −0.2, slight warmth and tint, teal shadow / amber highlight split, **print LUT** (magentas fade towards red, greens and blues drift to cyan) | 75 % | `retro-90s` 17³, amount 0.8 | 0.35 (size 1.3) |
| `noir-glam` | Noir Glam | Luxury monochrome: deep but not crushed blacks, luminous highlights, facial detail kept | mono mix R 0.36 / G 0.52 / B 0.12, mono contrast +0.22, blacks −0.25, highlights −0.45, faint silver toning | 100 % | — | — |
| `apexvoid-signature` | ApexVoid Signature | Brand look: cinematic contrast, muted violet shadows, rose accents, rich depth | contrast +0.24, highlights −0.32, blacks −0.1, saturation −0.12, vibrance +0.12, violet shadow / rose highlight split (skin-protected), cinematic master curve | 80 % | — | — |

The recipes are code: `internal/enhancement/presets/builtin.go`. The UI names and descriptions are the translation
keys `enhPreset…` / `enhPreset…Desc` in English and Vietnamese. Style names are product names and stay the same in
both languages; "Original" is "Nguyên bản" in Vietnamese.

## Quality guards

Every built-in style is checked by tests in `internal/enhancement/presets`:

- **Tonal order:** no tone reversal on a grey ramp, with grain switched off (grain is intentional noise and has its
  own tests).
- **No crushed blacks or blown highlights:** at least 18 distinct output levels in input 0–50 and 205–255; white stays
  ≥ 225 and black ≤ 45.
- **Natural skin:** six complexions from light to deep. Hue moves ≤ 10°, saturation stays within ×0.55–×1.3, and
  brightness rises by at most 28 levels (no artificial whitening). The skin weighting protects deep complexions as
  much as light ones. Earlier tuning failed this on the deepest tone; that led to the hue-preserving tone stage and
  retuned Tokyo Cool and Signature.
- **Studio Clean** keeps neutrals neutral; **Noir Glam** is monochrome (at most faint toning) and keeps bright skin
  below white.
- **Distinctness:** every pair of styles differs by at least 3.5 levels on average over the test scene.
- **Golden images:** each style's render of the scene must stay within 3 levels (mean ≤ 0.5). An intentional change
  requires a version bump and `-update`.

![The same scene under, over, warm, cool and hard light through every style](img/pe1/pe1-lighting-matrix.jpg)

![ApexVoid Signature at 0, 25, 50, 75 and 100 % intensity](img/pe1/pe1-intensity.jpg)

## Versioning

- Each style has a `version`. **Any recipe change must bump it.** The golden-image test fails on a silent change.
- Sessions store the effective recipe, preset version and engine version (`pe1.1`), so a new version never changes
  an existing session. PE-1 sessions retain `pe1.1`; PE-2 beauty snapshots use
  schema 3, pin model/runtime checksums, and carry the `pe2.4` processing
  identity.
- IDs are stable and never reused for a different look.
- Built-in styles cannot be removed or shadowed by a custom style.

## Custom styles

Importing a 3D `.cube` LUT in Settings creates a custom style:

- ID: `lut-<first 12 hex of SHA-256>`.
- The operator's file name becomes the display name (never translated).
- The style uses the LUT at full amount with no other adjustments.

Importing the same content again returns the existing style. Removing a custom style keeps its LUT file in the
library, so sessions that used it still render. The current default style cannot be removed.

See [3D LUTs](PHOTO_ENHANCEMENT.md#3d-luts-cube) for accepted files and limits. The registry also accepts custom
presets with full recipes (`presets.json`, validated on load), but the PE-1 UI only creates LUT styles.
## Beauty profiles (PE-2, experimental)

Beauty profiles are independent of vibe styles. PE-2 defines Off, Natural,
Soft, and Studio presets with optional manual smoothing, tone, illumination,
texture, redness, and skin-color-protection values. Their current processing
implementation remains experimental pending licensed real-portrait review;
see [SKIN_ENHANCEMENT.md](SKIN_ENHANCEMENT.md).
