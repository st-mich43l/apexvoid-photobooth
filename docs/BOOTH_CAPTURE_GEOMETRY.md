# Capture geometry: what the guest sees is what gets printed

CG-1 (frame-aware capture geometry), replacing the BOOTH-01 guide. Everything here was developed and tested with
**simulated cameras**. Physical alignment with a Canon body or a webcam is **UNVERIFIED**; the procedure is in
[HARDWARE_TESTS.md](HARDWARE_TESTS.md) section O.

## 1. Findings of the audit

| # | Before CG-1 |
|---|---|
| R1 | The compositor's crop itself (`templates.CoverCrop`) was already right and is unchanged |
| R2 | The guide was computed a second time in TypeScript, from the frame **library**, not from the session's frozen frame: editing a frame or changing the output DPI mid-session changed the guide but not the print |
| R3 | The guide assumed the live picture and the photograph have the same shape and view; nothing ever checked |
| R4 | The booth froze the live picture's shape after the preview and positioned the stream with `object-fit: fill`: a stream that came back in another shape was stretched. The picture was zoomed to the guide instead of showing what would be cut |
| R5 | Windows with nothing in common showed no guide and no explanation; there was no limit for "almost nothing in common" |
| R6 | The photos to choose from showed no indication of what each window keeps |
| R7 | In sessions without a guest choice of look, a changed frame was saved without the guest seeing the new composition |
| R8 | A portrait-mounted camera gives upright photographs (EXIF) but a sideways live picture, with no way to turn it |
| R9 | The Canon live picture was assumed to match the JPEG and never reported as unverified |
| R10 | The simulated camera had no grid or boundary markers, so alignment could not be seen or tested |
| R11 | Print placement **Fill** crops the approved picture without saying so |

## 2. One calculation

```
session frame snapshot ──► Template.SlotCrops (the crop Compose itself uses)
                              │
                              ▼
             Template.CaptureArea(photo size)      internal/templates/shooting.go
             per window: crop in pixels and fractions; the shared safe area
                              │
                              ▼
             LiveView.OnPreview(area)              field of view, then mirror
                              │
                              ▼
             Service.ShootingArea(frame, variant)  internal/app/shooting_api.go
                              │
                              ▼
             the UI draws the fractions it is given (no crop rules in TypeScript)
```

* The geometry comes from the **frame snapshot** of the session on screen (before a session: the chosen frame as it would
  be frozen now). Paper size labels, photo counts and capture indices are not inputs, so the guide is the same for every
  candidate.
* **Shared safe area.** Candidates may end up in any window, so frames with windows of different shapes show the area
  every window keeps. If that is empty, or less than half of the tightest window (`templates.MinSafeShare`), no guide is
  drawn: the guest is told to stay in the middle and the operator is warned (Frames, the builder and Shooting Area).
* **Photos to choose from** darken what the frame will cut: the shared area while a photo is not chosen, and the exact
  window once it is.
* **Orientation.** `media.Decode` applies EXIF orientation before any crop (all eight values tested). The live picture can
  be turned by 90°, 180° or 270° per camera, and is mirrored after turning. Turning, mirroring and calibration change
  only what is on screen; originals are never turned or cropped.
* **Never stretched.** The live picture is shown whole in a box of its own shape. Outside the area is darkened; the
  darkening and the outline are screen overlays and are not part of any photograph.
* **No wrong guide.** If the live picture and the photographs have shapes more than 2 % apart (and the camera has not been
  calibrated), no guide is drawn and the operator is told why. An answer for a differently shaped stream than the one on
  screen is ignored until a new one arrives.
* **After a frame change** during review, the crops are recomputed from the preserved originals and the guest sees the new
  composition before approving it, with or without a choice of look.
* **Enhancement and DPI** do not add a crop: enhanced photos are shrunk by whole factors before composing, and the same
  fractions are kept at 300 and 600 DPI (tested to within 1.2 % of the window on rendered pixels).
* **Print.** Placement **Fit** (the default) prints the whole composition. **Fill** can cut its edges; the Shooting Area
  page warns about it.

## 3. Built-in layouts (Plain design, 300 DPI)

"Kept" is the part of a 3:2 photograph (6000×4000), width × height. Decorated designs draw a border of 0.01–0.09 in
inside the window, which changes these figures slightly.

| Layout | Paper | Windows / photos | Window (in) | Window (px) | Ratio | Kept |
|---|---|---|---|---|---|---|
| `strip4` | 2×6 | 4 / 4 | 1.700 × 1.200 | 510 × 360 | 1.4167 | 94.4 % × 100 % |
| `strip3` | 2×6 | 3 / 3 | 1.700 × 1.550 | 510 × 465 | 1.0968 | 73.1 % × 100 % |
| `strip2` | 2×6 | 2 / 2 | 1.700 × 2.400 | 510 × 720 | 0.7083 | 47.2 % × 100 % |
| `twoup4` | 4×6 | 8 / 4 | 1.700 × 1.200 | 510 × 360 | 1.4167 | 94.4 % × 100 % |
| `sheet6` | 4×6 | 6 / 6 | 1.800 × 1.733 | 540 × 520 | 1.0385 | 69.2 % × 100 % |
| `sheet4` | 4×6 | 4 / 4 | 1.800 × 2.500 | 540 × 750 | 0.7200 | 48.0 % × 100 % |
| `sheet2` | 4×6 | 2 / 2 | 3.700 × 2.550 | 1110 × 765 | 1.4510 | 96.7 % × 100 % |
| `p57` | 5×7 | 4 / 4 | 2.240 × 2.890 | 672 × 867 | 0.7751 | 51.7 % × 100 % |
| `single` | 4×6 | 1 / 1 | 3.700 × 5.200 | 1110 × 1560 | 0.7115 | 47.4 % × 100 % |

## 4. How far each camera is verified

| Camera | Mapping shown | What is known |
|---|---|---|
| Simulated | `simulated` | Proves the software only |
| Webcam (UVC) | `same_stream` | A photograph is a frame of the live stream, so the view is the same by construction. Not tried on a physical webcam for CG-1 |
| Canon (EDSDK) | `unverified` | The live picture is assumed to show the same view as the JPEG. **Not guaranteed by Canon and not measured** |
| Canon, after calibration | `operator_calibrated` | The operator's own measurement on that computer |

What was checked for Canon: the driver sets only `Evf_OutputDevice` and `Evf_Mode`. The SDK header also declares
`Evf_Zoom`, `Evf_ZoomRect`, `Evf_ImagePosition`, `Evf_CoordinateSystem`, `Evf_ImageClipRect`, `Evf_VisibleRect` and
`Aspect`, which could describe the mapping at run time. **None of them is read**: doing so touches the capture path and
could not be tested without a camera. Consequences:

* Zooming the live view on the camera body is not detected; the guide is then wrong. Do not zoom while the booth runs.
* A camera aspect setting (16:9, 4:3, 1:1) changes the JPEG's shape. A live picture of another shape hides the guide; a
  live picture of the same shape with black bars is **not** detected and needs calibration.
* The size of the photograph is learned from captured files and kept in memory. Until the first photo after start-up it is
  assumed to have the live picture's shape (the Shooting Area page says "assumed").

### Calibrating (Studio → Shooting Area)

1. Download the calibration target and show it on a screen or print it. Photograph it so it fills the picture.
2. Switch **Mirror** off. Turn the live picture upright if needed.
3. Compare the live picture with the photograph. Enter which part of the photograph the live picture shows: left edge, top
   edge, width and height in percent. Negative values or more than 100 describe black bars in the live picture.
4. Save, switch Mirror back on, and check the guide against a new photograph.

The values are stored per camera in the settings (`cameraViews`).

## 5. Selection (unchanged from BOOTH-01 apart from the darkened crop)

### Choosing photos (`photoSelection.ts`, `guest/PhotoSelectGrid.tsx`)
* Every candidate is one large touch target: tap to select, tap to unselect, numbered badge, clear border. Eight shots are a
  4×2 grid on landscape and 2×4 on portrait (`selectGridShape` handles other counts). The whole photograph stays visible; what the frame will cut off is darkened.
* Starts empty for each session; never more than the frame needs, never a duplicate; Continue only when exactly the
  required count is selected; selection order is frame order; unselecting renumbers; an accidental double tap on one
  photo (< 320 ms) is ignored; Continue submits once.
* Selections are keyed by the capture's media id, so a retaken (Studio only) or vanished photo drops out instead of being
  submitted stale. A frame change keeps the valid choices (trimmed to the new count) and asks for the rest.
* No frame-slot buttons, no per-photo assignment, no automatic initial selection, no retake and no Start over on the guest
  review (Home still asks first, as UX-1 requires). Studio uses the same grid and keeps retake as an operator-only action.
* Selecting never calls the camera or the session API.
* With guest choice on (PE-4), the grid shows each candidate with the chosen look and Continue opens a final preview
  before anything is accepted; confirming it calls `AcceptSelected` with the same slots. Geometry, order and pruning are
  as below. See [GUEST_ENHANCEMENT.md](GUEST_ENHANCEMENT.md).

### Backend acceptance
`AcceptSelected` validates the exact count and distinct captures of this session (unchanged), and now:
* checks and enters SAVING in **one step** under the engine lock (before, two quick submits could both pass the check and
  compose twice; the same race let a retake start while saving);
* records the choice in **one transaction** (`Store.SelectPhotos`): selected captures become photos 0..n-1 in selection
  order, the others are marked `discarded`; **nothing is deleted yet**;
* deletes the unselected photos (`PruneDiscardedPhotos`, repeatable) only **after** the finished image was saved;
* if composition fails, restores them (`RestoreDiscardedPhotos`) so no photograph is lost;
* a crash between choosing and deleting is recovered at start-up (`Verify` gives discarded photos of unfinished sessions back).
Before, unselected originals were permanently deleted *before* composition, one by one, outside the reordering transaction.
Changing the frame during review now also changes the number of photos to choose (`Engine.SetFramePhotos`); before, the
interface asked for the new count while the engine still demanded the old one. Any frame that needs no more photos than
were captured is accepted without the old "use the first N" step.

## 6. Tests

| What | Where |
|---|---|
| Rendered pixels show exactly the computed area: 9 layouts × 4 photo shapes × 300 and 600 DPI; decorated frames; mixed and repeated windows | `internal/templates/shooting_test.go` |
| All eight EXIF orientations, landscape and portrait | `internal/templates/shooting_test.go` |
| Crop pinned for representative frames (`slotcrops.json`; regenerate with `UPDATE_GOLDEN=1 go test ./internal/templates -run SlotCropGolden`) | `internal/templates/crop_golden_test.go` |
| Session snapshot frozen through frame edits, reconnection and the next guest; shape mismatch; turned camera; no common area; print Fill; enhancement; preview before approval | `internal/app/shooting_test.go` |
| One guide for all captures, no stretching, turned and mirrored stream, stale answers, tiles, journey, inspector in English and Vietnamese | `frontend/src/features/booth/`, `frontend/src/features/shooting/` |
| Screens with the grid camera (browser harness, **not** the Wails window) | `docs/img/cg1/`, `frontend/harness/shooting-shots.mjs` |
