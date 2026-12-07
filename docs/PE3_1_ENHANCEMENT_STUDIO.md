# PE-3.1: Enhancement Studio

The operator workspace for tuning the booth's look against a real photo. Open it
from **Enhance** in the Studio navigation, or **Open Enhancement Studio** on
Prepare Booth. Guests have no way into it.

Skin enhancement stays **Experimental**: the studio does not change any of the
open acceptance gates in [SKIN_ENHANCEMENT.md](SKIN_ENHANCEMENT.md#remaining-acceptance-work).

![Enhancement Studio, split comparison](img/pe3.1/studio-split-1920x1080.jpg)

## What the operator can do

| Task | How |
| --- | --- |
| Choose a photo | Sample scene, Latest photo, or a recent thumbnail (up to 60). The photo changes only when you choose; a new capture never replaces it. |
| Compare | Split (default), Side by side, Enhanced only, Original only. |
| Inspect | Zoom, drag, pinch or mouse wheel; both panes move together. **Face detail** frames each face in turn. **1:1** renders at full resolution first, then shows one photo pixel per screen pixel. |
| Adjust colour | On or off, any built-in or custom LUT style, intensity, back to the style's default. |
| Adjust skin | Off, Natural, Soft, Studio, five sliders and skin-colour protection, back to the profile's values. Independent of colour. |
| Keep or drop | **Apply to Booth** or **Revert**. Leaving with unsaved changes asks first. |

Keyboard: the divider moves with the arrow keys, Home and End; the canvas takes
`+`, `-`, `0` and the arrows.

Portrait and narrow screens stack the canvas above the adjustments, with the
apply bar always visible.

![Portrait layout](img/pe3.1/studio-portrait-1080x1920.jpg)

The images in `img/pe3.1/` are from a headless browser driving the real Go
service on the synthetic sample scene. They are not the Wails desktop window.

## Draft, saved, applied

- **Saved** is the booth settings. New sessions use it.
- **Draft** is what is on the controls. Moving a slider writes nothing.
- **Applied** is the row under the canvas. It comes from the render that produced
  the picture on screen, so a skin profile that could not run reads "not
  applied" with the reason. It changes only when the new images have loaded.

`ApplyStudioLook(base, next)` writes only the colour switch, style, intensity and
skin settings, and only if the saved look still equals `base`. If something else
changed it meanwhile, nothing is written and the operator chooses between the
saved settings and the draft. A failed save keeps the draft. A session already
running keeps its own snapshot.

With [guest choice](GUEST_ENHANCEMENT.md) on, booth guests pick one of the looks
set in Settings, so the look applied here reaches only sessions shot from the
Studio. The apply bar says so. Applying never changes the guest looks.

## Rendering

`RenderStudioPreview` returns a description plus two cache keys; the images are
fetched from `/enhance/result?key=`. Before and After come from the same decoded
source, and the description cannot belong to a different picture.

It uses what PE-3.0 built: the fixed source, content identity,
`effectiveSnapshot`, the canonical analysis (64 MiB cache) and the derivative
cache (48 MB). Changing a parameter does not analyse the photo again.

- While a slider is dragged: 480 px, one request at a time.
- On release and for other changes: 1280 px.
- Full resolution: only when asked, one at a time.
- Every request carries an increasing number. A newer one cancels the older, and
  an older answer is never shown.

A test renders one photo through the studio at full resolution and through the
print path and requires identical bytes.

## Inspector

Closed by default; nothing is analysed until it opens. It shows face boxes, the
skin mask, the protected areas around the detected keypoints, face count, skin
area, runtime state and timings. The overlays come from `/enhance/overlay`
(authenticated, loopback). Nothing is stored and nobody is identified.

## Runtime states

Initializing, Ready, Unavailable and Error, beside the Experimental label.
**Check again** retries a failed load. Off can always be chosen, and colour
styles keep working.

## Reproducibility

PE-3.0 changed face detection, the canonical analysis image and the mask while
the processing version stayed `pe2.4`.

- A finished composition is a stored file. Reprints use it; nothing re-renders it.
- Re-making a composition from an older session is a new render. Sessions whose
  pinned model preprocessing differs keep colour only and say so.
- New snapshots with skin enhancement also record `analysisRecipe`; a snapshot
  naming a recipe this build does not have keeps colour only.
- Records carry `compatibility` when the render cannot promise the original's
  pixels (`processing_version_differs`, `processing_version_unrecorded`,
  `analysis_recipe_unrecorded`). Gallery shows a note.
- Old snapshots are read as they are. None is rewritten, and no copy of the old
  runtime is kept: shipping two analysis pipelines would cost size and testing
  for a re-render that is already labelled.

## Tests

| Where | What |
| --- | --- |
| `internal/app/studio_test.go` | Real engine: source identity and edits, every colour/skin combination, studio/print equality, runtime failures, supersession, apply conflicts, running sessions, older snapshots, authenticated routes. |
| `internal/app/pe31_studio_windows_test.go` | Real bundled models on licensed portraits, with timings (Windows CI). |
| `frontend/src/features/enhancement/studio/studio.test.tsx` | Controls, draft and apply, ordering, dragging, comparison modes, zoom and pan, runtime states, inspector, Vietnamese. |

Timings are in [ENHANCEMENT_BENCHMARKS.md](ENHANCEMENT_BENCHMARKS.md#enhancement-studio-pe-31).
Checks still to do on the booth machine are in
[HARDWARE_TESTS.md section K](HARDWARE_TESTS.md#k-pe-31-enhancement-studio-real-desktop-window).

## Not included

Per-face adjustment, mask painting, new models or colour algorithms (PE-3.2),
reshaping or whitening, editing the guest looks (PE-4, in Settings), a light
theme (the application has none), and LUT import (still in Settings).
