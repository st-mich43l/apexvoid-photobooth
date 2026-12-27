# Photo enhancement (PE-1: native colour grading)

PE-2 intelligent skin enhancement is under development on a separate feature
branch. The pinned Windows inference runtime passes feature-branch portable
build and local inference checks; PE-2 is not part of current release builds.
See
[the PE-2 model and runtime evaluation](SKIN_ENHANCEMENT_MODELS.md) for status
and remaining proof requirements.

PE-1 adds a photographic colour-grading engine. It grades the photos a guest selected before they are placed into
the frame. Phase 1 covers colour and tone only. It contains **no** skin smoothing, face detection, reshaping,
whitening, real-time camera filters or video enhancement. (Booth guests can choose a look since PE-4; see
[GUEST_ENHANCEMENT.md](GUEST_ENHANCEMENT.md).) See
[Future work](#future-work-pe-3-and-later).

Enhancement is **off by default**. Existing installations and every session made before PE-1 render exactly as
before.

- Styles and their recipes: [Enhancement presets](ENHANCEMENT_PRESETS.md)
- Measured performance: [Enhancement benchmarks](ENHANCEMENT_BENCHMARKS.md)

## Architecture

```text
internal/enhancement/          engine: Config, pipeline, stages, snapshot (pure Go, no app dependencies)
internal/enhancement/lut/      .cube parser, trilinear sampling, limits, log-workflow detection, fuzz target
internal/enhancement/presets/  built-in styles, generated LUT assets, custom LUT styles, snapshot resolution
internal/enhancement/cache/    in-memory derivative cache (byte-bounded LRU + single-flight)
internal/enhancement/sample/   deterministic synthetic test scene (tests, contact sheets, operator sample preview)
internal/app/enhance_api.go    session snapshot, finalize integration, fallback, operator API, preview route
```

The PE-1 `internal/enhancement` packages import nothing from Wails, SQLite,
storage, cameras, the frontend or the network. A test
(`internal/enhancement/deps_test.go`) enforces this boundary with
`go list -deps`. PE-1 remains CPU-only Go and unchanged. The experimental PE-2
`internal/enhancement/vision` package uses the existing `purego` dependency to
call a separately packaged LiteRT DLL only in builds that explicitly enable
the `embedvision` tag; see its status document before using that build tag.

The internal contract is:

```go
func (e *Engine) Process(ctx context.Context, src image.Image, cfg enhancement.Config) (image.Image, error)
```

`Process` never modifies `src`. It returns a new `*image.NRGBA`. When the configuration is an identity (Original,
intensity 0, or a neutral recipe), it returns `src` itself, with no pixel work, copy or re-encode.

### Where it runs

```text
capture originals ──► guest selects photos ──► finalize (Saving state)
                                                 │
       session start: settings → sessions.enhancement (frozen snapshot)
                                                 │
            for each selected photo, one at a time:
              read original (or its non-destructive edit) → decode (EXIF orientation applied once, in media.Decode)
              → reduce towards the frame window's resolution (integer box filter, never below what the window needs)
              → grade with the session's snapshot
                                                 │
            templates.Render (unchanged): background → artwork → photo windows → overlay → text
                                                 │
            composed JPEG + media.enhancement record → gallery / print / export
```

- **Frame artwork is never graded.** Photos are graded before they reach `templates.Render`, and the compositor
  draws overlays, decorations, logos, borders and text after the photos. A test checks this on a decorated 2×6 strip
  and a 4×6 sheet: every pixel outside the photo windows is identical with and without enhancement.
- **Change design** (`ComposeSession`) uses the same path and the session's own snapshot. Live settings are never
  consulted. Every render starts from the originals, so enhancement can never be applied twice. Re-rendering with
  the same frame reproduces the identical file.
- **Printing** a composition prints the stored composed JPEG, which is already graded. Printing a single photo from
  the gallery uses the original or its edit, as shown in the gallery; it is not graded in PE-1.
- **Session ZIP export** contains the untouched originals and the composed images.
- The capture state machine, selection rollback, unselected-photo pruning, frame snapshots, crop geometry, output DPI
  and print sizes are unchanged. Finalize still runs synchronously in the Saving state on the request goroutine, never
  on the camera SDK thread.

## Original photographs are never changed

| Item | Stored where | Notes |
| --- | --- | --- |
| Original capture | `sessions/<id>/originals/` | Only read. Its SHA-256 is verified in tests after enhanced sessions. |
| Non-destructive edit | `sessions/<id>/edited/` | Unchanged feature. Enhancement uses the edit when one exists. |
| Enhanced photo | memory only | Created during finalize and discarded after composition. No new permanent full-resolution copy. |
| Composed image | `sessions/<id>/exports/` | As before. It is the only file enhancement affects. |
| Session snapshot | `sessions.enhancement` (SQLite) | The style frozen at session start. |
| Applied record | `media.enhancement` (SQLite) | What was actually applied to that composed image. |
| Imported LUT | `enhancement/luts/<sha256>.cube` | Stored once, content-addressed. |
| Custom style list | `enhancement/presets.json` | Written atomically. |

Schema v6 adds the two `enhancement TEXT NOT NULL DEFAULT ''` columns. `''` means "no enhancement", so pre-PE-1
sessions behave as before. The library folder (including `enhancement/`) moves with the existing library migration.

## Working colour space and processing order

Go's JPEG decoder ignores embedded ICC profiles. Photobooth cameras deliver sRGB JPEGs, so decoded 8-bit values are
**treated as sRGB-encoded**. The engine does not convert other colour profiles; an Adobe RGB or Display P3 JPEG is
graded as if it were sRGB (see [Known limitations](#known-limitations)).

1. **Decode:** 8-bit sRGB → linear light (exact sRGB transfer function).
2. **Exposure and white balance** in linear light: EV gain and temperature/tint gains normalised so neutral grey
   keeps its luminance. Values pushed past white roll into a smooth shoulder (slope 1 at the knee, exactly 1 at the
   top) instead of clipping. This cannot recover detail the JPEG already clipped.
3. **Tone:**
   - White level: per channel, with a soft shoulder.
   - Black point, midtones (gamma), contrast (a monotone S-curve or its inverse around display mid-grey), whites and
     blacks, combined into one **hue-preserving** tone table. The brightest channel follows the table, the others
     scale by the same ratio, and a raised black level is added to all channels, so lifted blacks stay neutral.
     Applying curves to R, G and B separately would twist hue and saturation in shadows; the deep-skin tests catch
     that.
4. **Luminance tone:** shadows, highlights and brightness on Rec.709 luma, applied by ratio (additive near black).
   Then fade (matte output levels).
5. **Colour:** saturation and vibrance (vibrance favours muted colours and is reduced on skin), or the monochrome
   channel mix. Then split toning (luminance-neutral shadow and highlight tints, reduced on skin).
6. **Tone curves:** master (hue-preserving, must not decrease), then optional red, green and blue curves (monotone
   cubic interpolation).
7. **3D LUT** (trilinear), mixed by the style's LUT amount.
8. **Intensity:** the whole result is blended with the untouched input, in the encoded space.
9. **Film grain** (optional), then quantisation to 8 bits with ±1 LSB triangular dither against banding. Exact black
   and white are never dithered.

Internal precision is `float64`. Stages that depend on one 8-bit channel value are precomputed into 256-entry tables;
tone, curves and luma use 1024- or 4097-entry tables with linear interpolation.

"Skin" weighting is a colour heuristic: hues of roughly 10°–45° with some chroma. Its thresholds protect deep
complexions as much as light ones. It is **not** face or person detection, and nothing biometric is computed,
stored or logged.

### Intensity

The internal range is 0.0–1.0; the UI shows 0–100 %.

- 0.0 is the original (exact bypass).
- 1.0 is the full style.
- Values in between are a linear blend of the input and the **complete** transform (tone, colour, curves and LUT
  together), so 50 % is halfway everywhere.
- Grain amount scales with intensity.

### Tone curves

- Each curve has 2–16 points, with coordinates in 0..1 and strictly increasing x.
- The master curve must not decrease.
- Below the first point the curve holds the first point's y; above the last point it holds the last point's y.
- No points means the identity.

### Monochrome

Monochrome uses a weighted channel mix normalised to sum 1; weights are −2..2 and must sum to at least 0.1. It has
its own contrast, and split toning gives highlight and shadow toning. It is not an RGB average; a test checks that
the mix weights change the result.

### Film grain

Grain is zero-mean luminance noise. Every channel gets the same value, so there is no chromatic noise. It is
strongest in midtones and smallest in deep shadows and highlights.

- Cell size scales with the image's short side (1 px per 1600 px of short side at size 1), so grain looks the same at
  any resolution.
- The seed comes from the photo's identity (media ID and SHA-256) and the recipe hash. Repeated renders are
  identical, and the worker count does not matter.
- Grain is used only by Golden Film and Retro 90s.

## 3D LUTs (`.cube`)

**Supported:**

- 3D `.cube` files with `TITLE`, `LUT_3D_SIZE` (2–65), `DOMAIN_MIN`/`DOMAIN_MAX` or the Resolve-style
  `LUT_3D_INPUT_RANGE`.
- `#` comments, CRLF line endings, a UTF-8 BOM, and numbers in scientific notation.
- Data rows hold three numbers, with the red index changing fastest, then green, then blue.
- Inputs are mapped through the domain and clamped at its edges.
- Interpolation is trilinear. Tetrahedral interpolation was not added.
- Parsed tables are cached by checksum (up to 8).

**Refused** (never interpreted partly or silently):

| Case | Limit or rule |
| --- | --- |
| 1D and combined 1D/3D LUTs | `LUT_1D_SIZE`, `LUT_1D_INPUT_RANGE` |
| Missing or invalid `LUT_3D_SIZE` | must be 2–65 |
| Wrong number of data rows, or rows without exactly three numbers | must match `LUT_3D_SIZE`³ |
| NaN, ±Inf, unparsable numbers | — |
| Output values outside −1..2 | — |
| Domains that are inverted, empty or outside ±4 | — |
| Unknown or duplicate keywords; keywords after the data | — |
| Lines longer than 4 KB | — |
| Files larger than 16 MB | — |
| Log-workflow LUTs, detected by name or title (C-Log, S-Log, V-Log, LogC, F-Log, N-Log, D-Log, HLG, "log to Rec709", Cineon …) | These expect log footage and would wreck a display-referred JPEG. |

**Security:**

- Imported LUTs are untrusted input. The operator supplies the file *content* (base64); no path is ever opened.
- The stored file name is derived only from the SHA-256, and display names are sanitised (no control characters or
  slashes, at most 60 characters).
- When a stored LUT is loaded, its bytes must still hash to its name; changed content is refused, not used.
- The parser has a Go fuzz target (`FuzzParse`).

**Colour assumptions:** LUTs must map display-referred sRGB / Rec.709-display input to the same space. Styles carry
`colorProfile: "srgb"`, and other profiles are rejected.

## Sessions are reproducible

When a photo session starts (the same hook that freezes the frame), the current settings are resolved into a
snapshot stored in `sessions.enhancement`, for example:

```json
{"schema":1,"enabled":true,"presetId":"seoul-soft","presetVersion":1,"intensity":0.8,"engine":"pe1.1",
 "adjustments":{"exposure":0.15,"contrast":-0.22,"highlights":-0.5,"…":"…"},
 "lut":null}
```

- The snapshot contains the **effective recipe**, not just a name. A later change to the global settings, a new
  preset version or a removed custom style never changes an existing session's output.
- A LUT is referenced by checksum and stays in the library after its style is removed.
- `engine` records the processing version (`pe1.1`). Output is reproducible for the same engine version; a future
  algorithm change must bump this version (it is also part of every cache key).
- If the configured default style no longer exists, the session uses Original and records
  `"fallback":"preset_unavailable"`.
- A finished composition is a stored file and is never re-rendered. Re-making one from an older session is a new
  render; its record carries `compatibility` when this build cannot promise the original pixels
  ([details](PE3_1_ENHANCEMENT_STUDIO.md#reproducibility)).

## Previews and cache

`GET /enhance/preview?preset=<id>&intensity=0..1&w=64..1600&src=sample|latest|<mediaID>&t=<token>` on the loopback
media server returns a JPEG. Use `preset=original` for the "before" image. Sources:

- `sample`: the synthetic test scene.
- `latest`: the newest active photo in the library.
- `<mediaID>`: one specific photo.

Responses are not kept by the browser, so an edited photo is rendered again.

The Enhancement Studio uses two more routes with the same token: `/enhance/result?key=` serves an image that
`RenderStudioPreview` has just rendered into the cache below (404 once evicted), and
`/enhance/overlay?src=&layer=mask|protected` draws the inspector layers.

The derivative cache:

- Key: `hash(source identity, preset id@version, configuration hash, LUT checksum, processing version, width)`. Source
  identity is the media ID, SHA-256 and edit.
- 48 MB, in memory, byte-bounded LRU, with single-flight (identical concurrent requests are processed once).
- A value is published only when complete, and errors are never cached.
- It never touches the library, so a derivative cannot be mistaken for an original, a crash leaves no partial file,
  and content-based keys keep one session's previews out of another's.
- The finalize path does not use the cache; it always renders from originals.

## Concurrency and limits

- `Engine`: at most 2 images processed at once. Each uses `min(CPUs, 4)` goroutines over 16-row bands with an atomic
  counter, so there is no unbounded goroutine creation.
- Context cancellation is checked between bands and while waiting for a slot.
- Finalize has a 2-minute timeout per composition.
- Image limits: 64 MP and 16 384 px per side, checked before any allocation.
- Finalize keeps one full-resolution decode alive at a time and reduces it before grading. Measured peak memory for a
  4-photo 4×6 at 300 dpi is about 200 MB with enhancement, against about 475 MB for the unchanged path without it
  (see [benchmarks](ENHANCEMENT_BENCHMARKS.md)).

## Failure handling and diagnostics

Enhancement can never fail a session or touch originals.

- If any selected photo cannot be enhanced, **the whole frame** is rendered from unenhanced photos; enhanced and
  unenhanced photos are never mixed in one frame.
- The composed image's `media.enhancement` records `{"applied":false,"fallback":"<reason>",…}`, and the session
  completes normally.

Fallback reasons:

| Reason | Meaning |
| --- | --- |
| `lut_unavailable` | The style's LUT file is missing or its content changed. |
| `configuration_invalid` | The stored recipe is out of range or malformed. |
| `timeout` | The 2-minute finalize timeout was reached. |
| `cancelled` | Processing was cancelled. |
| `image_too_large` | The photo exceeds the pixel or side limits. |
| `invalid_image` | The image has no pixels. |
| `processing_failed` | Any other processing error. |
| `snapshot_unreadable` | The session's stored snapshot could not be parsed. |
| `preset_unavailable` | Recorded on the snapshot when the configured style was missing at session start. |

Structured log lines (no image content, no biometric data):

- `photo enhancement applied`: `session_id`, `preset_id`, `preset_version`, `intensity`, `engine`, `photos`,
  `input_size`, `output_size`, `duration_ms`.
- `photo enhancement not applied; the frame uses unenhanced photos`: as above, plus `fallback_reason` and `error`.
- `enhancement style unavailable; the session uses Original`; `enhancement LUT imported`;
  `enhancement preview` (debug: `cache_hit`, `duration_ms`).

## Configuration

`settings.json` (the existing settings file and save path):

```json
{
  "enhancement": {
    "enabled": false,
    "defaultPresetId": "seoul-soft",
    "defaultIntensity": 0.8,
    "guest": { "mode": "operator_locked", "looks": [], "allowOriginal": true, "showEnhancedThumbnails": true }
  }
}
```

- A missing object or missing fields load as the defaults above.
- Odd values are repaired rather than rejected: an invalid ID falls back to `seoul-soft`, and intensity is clamped to
  0..1. This matters because an invalid setting would otherwise make the whole settings file be set aside.
- `guest` is the booth guest-choice policy (PE-4), described in [GUEST_ENHANCEMENT.md](GUEST_ENHANCEMENT.md). It
  replaces the never-used `allowGuestSelection` field, which is ignored if present.

**Operator controls** (all save immediately through the existing `PatchSettings` path):

- **Studio → Prepare Booth → Photo enhancement** is the day-to-day control: the on/off switch, the active style and
  intensity, a before/after preview, and **Choose style…**, a gallery with one tile per style (every built-in and
  custom style) rendered from the same photo by the real engine. The Dashboard shows whether enhancement is on and
  which style new sessions will use.
- **Settings → Photo enhancement** has the advanced options: default style list, intensity, reset, `.cube` import and
  removal of a custom style. The current default style cannot be removed.
- The previews use the latest photo in the library when there is one, otherwise the synthetic sample scene.

**Saving.** The UI sends only the fields it changed (for example `{"enhancement":{"defaultIntensity":0.7}}`), and
`PatchSettings` merges the `enhancement` object field by field into the backend's current values. Overlapping saves
therefore cannot undo each other. (The first PE-1.1 build sent the whole object and a fast sequence of changes could
revert an earlier one; `enhancement` is the only object merged this way, so other nested settings such as
`cameraModes` keep replace semantics.)

**Visibility in Booth.**

- Before a session, the Booth welcome screen and the Studio *Photo* page name the style new sessions will use
  ("Photo style: Seoul Soft · 80%"), or say "Photo style: Original" when enhancement is off, set to Original or 0 %, or
  the saved style no longer exists.
- On the result screen (guest Booth and Studio), and in the Gallery composition details, the text comes from the
  composed image's persisted `media.enhancement` record, not from the current settings: "Style: Noir Glam · 100%" when
  it was applied, or "Original photos: the style could not be applied" (reason in the tooltip) after a fallback. An
  image with no record shows nothing.
- With guest choice off (the default) the guest capture and selection workflow is unchanged. With it on, guests pick a
  look and approve the composition, and their result screen names the style without its intensity; see
  [GUEST_ENHANCEMENT.md](GUEST_ENHANCEMENT.md).

**Errors are visible.** A failed style list or preview shows a message with *Try again*; a failed save shows the
error. Nothing is swallowed into an empty list.

Backend API: `EnhancementPresets`, `ImportEnhancementLUT`, `RemoveEnhancementPreset`, and the preview route above.

## Tests

`go test ./internal/enhancement/... ./internal/app/...`

| Area | What is covered |
| --- | --- |
| Engine | identity bypass; input immutability; intensity blend; linear-light exposure; highlight shoulder; saturation and vibrance (incl. skin); white balance; tone controls (order, black and white fixed); curves (interpolation, endpoints, validation); monochrome mix and toning; LUT identity, inversion and missing table; determinism across worker counts; grain statistics; cancellation; limits; validation; hashing; the YCbCr fast path |
| LUT | valid files; RGB ordering; domain mapping; known trilinear values; 17³/33³/65³ identity; 24 malformed cases; log names; fuzzing |
| Presets | catalogue (order, keys present in EN and VI, built-in LUTs resolve); snapshots and fallback; tonal order and detail at both ends; six skin tones (hue ≤ 10°, saturation and brightness bounds); neutral Studio Clean; monochrome Noir with facial detail; pairwise distinctness; golden images; imports (content addressing, persistence, tampering, removal keeping old sessions renderable) |
| Settings and storage | missing, partial and odd enhancement settings; schema upgrades v2→v6 and v5→v6 |
| App integration | off = byte-identical to the pre-PE-1 render; only selected photos graded and originals hash-verified; frame pixels outside windows identical (decorated 2×6, 4×6); snapshot stable after settings changes; deterministic re-compose; whole-frame fallback; no goroutine growth over repeated sessions; preview cache, latency and token |

Visual regression uses **synthetic** fixtures only: three stylised portraits (light, medium and deep skin), the
published ColorChecker reference values, a skin-tone row, smooth ramps and a hue sweep, plus under/over-exposed,
warm, cool and hard-light variants. No real photographs of people were added.
`go test ./internal/enhancement/presets -run TestContactSheets -args -contact docs/img/pe1` writes the comparison
sheets.

## Known limitations

- **ICC profiles** are ignored: every JPEG is treated as sRGB.
- **White balance** is relative to the decoded JPEG; it is not RAW white balance.
- **No tetrahedral LUT interpolation.**
- Imported LUTs are assumed to be display-referred sRGB. Log detection is by name and title only, so a log LUT with
  a neutral name would be accepted.
- **Skin protection** is a colour heuristic. It also treats skin-coloured objects (wood, sand) gently and cannot tell
  them apart.
- The enhanced path reduces photos with an integer box filter before the compositor's own resample. The disabled path
  is untouched and byte-identical to before, so a composition at 1 % intensity can differ very slightly in resampling
  from one with enhancement off.
- **Single-photo prints** from the gallery are not graded.
- **Performance targets are unverified on the target hardware** (Intel N100-class); see the benchmarks.
- **Visual review** used synthetic scenes; real-photo review on the booth hardware is still owed.

## Skin enhancement (PE-2)

PE-2 is merged and **experimental**. It adds independent beauty profiles, local
vision runtime packaging, session snapshots, preview and final composition hooks.
PE-3.0 stabilised it (correct face detection, one shared analysis for preview and
print, feature protection) but its results have not passed independent visual or
print review and it has not been measured on the booth hardware. It is not
production-ready. See [PE-3.0](PE3_0_STABILIZATION.md),
[skin enhancement](SKIN_ENHANCEMENT.md), [model provenance](SKIN_ENHANCEMENT_MODELS.md),
and [quality evidence](SKIN_ENHANCEMENT_BENCHMARKS.md). PE-1 remains the only
production-supported enhancement path until those gates pass.

## Future work (PE-3 and later)

- **PE-3.2**: further colour work, not done. The operator workspace itself is the
  [Enhancement Studio](PE3_1_ENHANCEMENT_STUDIO.md).
- **PE-5.0 and PE-5.1**: the same colour recipes on the camera preview, see
  [live preview](PE5_LIVE_ENHANCEMENT.md). It uses `NewColorTransform`, the
  pipeline's own per-pixel colour step, so there is one definition of each style.
  Grain and dithering are not applied live. An experimental live skin retouch,
  off by default, is described in [PE-5.3](PE5_3_LIVE_BEAUTY.md).
- `Engine.Process` is the single entry point, so GPU or tetrahedral implementations can be added behind it without
  changing callers.
