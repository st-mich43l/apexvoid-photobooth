# PE-3.0: enhancement engine stabilization and quality gate

Status: **software defects fixed; photographic and hardware acceptance still open.**
PE-2 being merged is not evidence that it is production-ready, and this document
does not change that. The skin enhancement engine stays **Experimental** (it is
labelled so in the UI) until the gates in [Release readiness](#9-release-readiness)
are met and the owner approves.

What each claim below rests on is stated next to it. Where a claim rests on one
engineer looking at images, it says so.

## 1. Defects found, root causes and fixes

| # | Defect | Root cause | Fix | Regression coverage |
| --- | --- | --- | --- | --- |
| 1 | Duplicate or "ghost" faces, translated boxes (CI fixtures counted 1, 2, 2, 3; truth 1, 2, 1, 1) | The BlazeFace anchor table was emitted layer by layer. MediaPipe merges same-stride layers and emits anchors cell by cell (16×16×2 = 512, then 8×8×6 = 384; 896 total). Decoding real output through the wrong table moved detections. | `blazeFaceAnchors()` rebuilt in MediaPipe order. The old table is kept only as a test fixture to prove it differs. | `detector_postprocess_test.go` (layout, stride-16 decode); exact face counts in the Windows inference test |
| 2 | Preview and print could show different retouching | The preview analysed the downscaled preview image; print analysed the full capture, under different cache identities and different config-building code | One canonical analysis image (long side ≤ 1280), keyed by SHA-256 of the edited bytes + recipe + model identity, shared by every preview width and the print render. One `effectiveSnapshot` builds the config for both. | `enhance_combos_test.go` (seven colour/beauty combinations, preview and print), analysis-sharing test |
| 3 | Original colour style and beauty were coupled in the UI | Beauty and the Original style were coupled in the preview state, so the After image and the gallery tiles did not reliably show skin enhancement over Original | Before is always the unenhanced photo; After is the real effective config, including skin enhancement over Original. Gallery tiles pass beauty too. | `enhancement.test.tsx`, `preview.test.tsx` |
| 4 | "latest photo" preview could switch photos between requests | `latest` was resolved on every request | Resolved once to a fixed media ID (`ResolveEnhancementSource`); only an explicit request re-resolves. `ListEnhancementSources` prepares the PE-3.1 selector. | `enhance_test.go` |
| 5 | A slow older preview response could mark a newer one ready or failed; two image-loading implementations existed | `PreviewImage` had its own lifecycle | `useImageLifecycle` extracted from `MediaImage`; both use it (layout-effect reset, already-complete check, request identity, bounded retries, timeout, zero-size rejection, cancellation, manual retry) | `useImageLifecycle.test.ts`, `MediaImage.test.tsx`, `preview.test.tsx` |
| 6 | Every preview failure looked like "404" | One status for every error | 400 / 404 / 503 / 504 / 500 by cause; the UI says which (photo gone, runtime unavailable, timeout) | `enhance_test.go`, `preview.test.tsx` |
| 7 | Small faces in group photos were missed (a three-person photo returned 0 faces) | BlazeFace Short Range sees a 128×128 frame; a face at ~5 % of the width is about 6 px | Multi-scale search: full frame plus overlapping square tiles. Tile-only faces are accepted only when repeated and confident, because enlarged texture produces confident-looking false faces. | `detect_faces_test.go`; ground-truth evaluation below |
| 8 | A hand scored as a face (0.87) | Detector false positive | Each face's skin support is measured on its own crop (≥ 0.5 required; real faces ≥ 0.64, non-skin false positives ≤ 0.37) | `face_crop` tests, evaluation |
| 9 | "invalid model score" aborted analysis of a dark tile | Output validation rejected large but finite values | Finite-only validation; a candidate with an absurd regression value is skipped, NaN/Inf still errors | `postprocess_test.go`, `detector_postprocess_test.go` |
| 10 | Mask clipped to the detector rectangle (flat seams), six binary discs, beards, glasses frames and brows retouched | Mask = segmenter class ∩ detector box, minus sparse keypoint holes | Per-face skin model and feature protection ([section 4](#4-facial-feature-protection)) | `feature_protect_test.go` |
| 11 | Changing one beauty slider could overwrite sibling settings | `PatchSettings` replaced nested objects | Field-wise merge (`mergeObjects`) | `settings_api` tests, `Settings.test.tsx` |
| 12 | Beauty-off was not reachable when the runtime was unavailable; customised profiles looked like presets; sliders hit the backend on every tick | State handling | Off is always selectable; status can be re-checked; moved sliders show "customised"; Settings sliders are debounced | `enhancement.test.tsx`, `Settings.test.tsx` |
| 13 | PR #79's booth "Try again" preview restart never appeared | It was added to the studio fall-through layout; the booth returns `GuestShoot` first | Control added to the guest preview actions; dead button removed | `guest.test.tsx`, `ShootFlow.test.tsx` |

Not changed on purpose: `enhancement.ProcessingVersion` stays `pe2.4`. Stored
session snapshots pin it and a mismatch refuses the print, so bumping it would
break reprints of earlier sessions. Cached analysis and previews are invalidated
by `canon2` and the analysis recipe string instead.

## 2. Regression results

Run on this branch:

| Suite | Result |
| --- | --- |
| `go test ./internal/...` (Linux) | all packages pass |
| `go vet` Windows cross-build with `-tags embedvision` | clean |
| Frontend `vitest run` | 38 files, 528 tests pass |
| Frontend `tsc --noEmit`, `npm run build` | clean |
| Real LiteRT models on Windows (local, dev machine) | detector evaluation, evidence, performance, fixture inference and segmenter tests pass |
| Real production session path on Windows (four fixtures, 2×6 and 4×6) | pass: pixels outside the skin mask exactly preserved |

The two PE-2 production-path tests had to change with finding 2: they built their
expected mask from a full-resolution analysis, while the application now analyses
the canonical image. They failed (a few thousand pixels "outside" their mask)
until they derived the mask the way the application does; with that, zero pixels
change outside it.

Hosted Windows CI for this PR is reported on the PR, not here.

## 3. Detector evaluation

Ground truth is in `internal/enhancement/vision/testdata/eval-manifest.json`:
13 public photographs (four from PE-2 plus nine added for groups, glasses,
facial hair, small faces and black-and-white), 20 faces, boxes drawn by one
annotator (the engineer who wrote the change; no adjudication). Photographs are
fetched by SHA-1 and never committed.

| Configuration | TP | FP | FN | Precision | Recall |
| --- | ---: | ---: | ---: | ---: | ---: |
| Corrected anchors, tiles, no validation | 19 | 2 | 1 | 0.905 | 0.950 |
| **Shipped**: corrected anchors, tiles, skin-validated | 19 | 0 | 1 | **1.000** | **0.950** |

Per image, shipped: every image matches the expected count except one. Three
schoolgirls at about 5 % of the image width: 3 of 3. Sunglasses: 1 of 1. Two
couples, one with glasses and a beard: 2 of 2 each. A black-and-white portrait
of an older man in a cap: **0 of 1, a documented miss**. The test fails if that
photo starts being detected without the documentation being updated, and fails
on any other miss or false positive.

Confidence thresholds were not simply raised. The tile gate (`Hits ≥ 2` and
`Max ≥ 0.65`, or a single hit ≥ 0.85) and the skin-support gate were chosen from
the measured score distributions listed above, and the miss they cost is
recorded rather than hidden.

Limits of this evidence: 20 faces, one annotator, thresholds set on the same
photographs they are scored on. It shows the detector is no longer obviously
broken. It does not show a recall figure that will hold on booth guests.

## 4. Facial-feature protection

`feature_protect.go` replaces the rectangular clip and six binary discs. It uses
only the models already bundled; no inference engine was added and none was
needed.

1. Region of interest: the detector box grown to include forehead (22 %), ears
   (10 % per side) and jaw (8 %), with a fade at any ROI edge that is not the
   edge of the segmented crop.
2. A per-face skin model: median luma and chroma of the pixels the segmenter is
   at least 85 % sure about in the central face.
3. Outlier protection relative to that face: much darker pixels (brows, lashes,
   beard, glasses frames, pupils), much brighter low-chroma pixels (teeth,
   glare, lens reflections), and pixels with chroma far from the skin's (lips,
   lipstick, eye shadow).
4. The six keypoint ellipses stay as a second safeguard, with a soft falloff.
5. Three-pass feathering so no seam or disc edge reaches the retouch.

Hair, jewellery and clothing are outside the segmenter's face-skin class and are
therefore untouched. Occlusion by a hand is handled only to the extent that the
hand is not face skin; a hand held against the face can be treated as skin.

Synthetic tests assert that eyebrows, beards, glasses frames, red makeup and
glare are protected, plain skin keeps full alpha, dark complexions are modelled
on their own tone, and the mask has no hard edge. **Those tests show the logic
works on synthetic images; they are not evidence of photographic quality.**

## 5. Photographic review

Setup: for each of the 13 photographs the evidence test writes the four-panel
Original / Natural / Soft / Studio comparison, face-detail crops, a skin-mask
overlay and a detector overlay, and objective numbers (mask coverage, pixels
changed outside the mask, which must be zero). CI publishes them as a
three-day artifact with attribution. Each profile is applied to the same
analysed image.

**Reviewer: the engineer who wrote the change, one person, looking at the
images on a monitor. This is not an independent review and not a print review.**

Observations, from the overlays and crops I examined (bearded man, woman in
glasses, couple with a glasses-and-beard man, Dhaka couple, school group strip):

- Eyes, lashes, eyebrows, lips and teeth are visibly intact in all four panels on
  the bearded man, the woman in glasses and the Dhaka portrait.
- Glasses frames are excluded from the mask; the lens area inside the frame is
  still retouched.
- No rectangular seam at the forehead or chin in the masks I looked at.
- The woman's freckles survive Natural and Soft; Studio smooths the broad
  cheeks slightly more. Differences between profiles are subtle at this view size.
- On the darker complexion the visible change is small. I could not tell from
  these images whether that is correct restraint or under-correction.
- The dense part of the beard is protected; the pale lower beard and the stubble
  near the chin are partly included in the mask (a pinkish patch on the overlay).
- On the couple photograph the shadowed side of the woman's face is treated as an
  outlier and left patchy: the mask covers lit skin and skips shade. This
  errs toward not retouching rather than damaging, but it is a visible
  inconsistency within one face.
- The ear landmark ellipses still cut two small round holes in the cheek mask on
  the bearded man. Harmless to the output, but visible on the overlay.
- Natural brightens and lowers contrast of the bearded man's forehead and cheeks
  noticeably compared with the original; whether that reads as natural was not
  judged by anyone but me.

Parameter changes made because of review: face ROI growth, the dark/bright/chroma
ramps in `feature_protect.go`, the ROI-edge fade, and the feather radius
(about 1/90 of the face width). They were tuned on this same set.

What this does **not** establish: acceptance across skin tones, ages, makeup,
lighting, heavy facial hair or glasses with reflections; the set has no
makeup-heavy photograph (the one I tried to add could not be downloaded);
nothing was judged on paper. **Photographic acceptance is not claimed.**

## 6. Performance

Measured with `TestPerformanceProfile` on a development PC (16 hardware
threads, Windows, local run), not the deployment mini-PC and not the GitHub
runner. Analysis is run once per photo on the 1280-px canonical image; the
processing figures use Natural with the analysis already warm.

| Step | n | p50 | p95 |
| --- | ---: | ---: | ---: |
| Cold start (runtime + both models) | 1 | 192 ms | n/a |
| First analysis after start | 1 | 846 ms | n/a |
| Analysis (per photo, content-cached afterwards) | 12 | 846 ms | 1232 ms |
| Preview 480 px (slider drag) | 12 | 4 ms | 19 ms |
| Preview 960 px (slider drag) | 12 | 32 ms | 112 ms |
| Preview 1280 px | 12 | 72 ms | 278 ms |
| Full resolution (print) | 12 | 348 ms | 5038 ms |

Notes:

- Beauty processing only touches pixels in the skin mask, so its cost scales with
  mask area, not image size; small faces in a big photo are cheap.
- The 5 s p95 is a 6048×4032 photograph processed at native size. The production
  print path renders at frame resolution, which is far smaller; on the four
  fixtures it took 10 to 549 ms to process after 0.66 to 1.21 s of analysis on
  the same development PC. A full-size 24 MP render has not been timed on the
  target.
- Peak heap in use was 2.2 GiB, but that figure is dominated by the test harness
  decoding 6000-px JPEGs and holding full-size copies with no cache. The
  application's own bounds are 64 MiB for analysis, 48 MB for rendered previews
  and four decoded sources. Three repeated rounds of 13 analyses left the heap at
  16.8 MiB before and after: no growth.
- CPU averaged 1.3 cores over the run (120 s CPU over 91 s wall).
- Not measured: 4-photo strip composition end to end, cache hit rates in a live
  session, and everything on Intel N100-class hardware. **The N100 targets remain
  unverified**; nothing here predicts what that hardware will do.
- CI now runs the same test on the hosted Windows runner and writes the figures
  to the job summary; those are runner timings, not booth timings.

## 7. PR #79 verification

PR #79 shipped no tests and its description says it was not built or tested. What
was verified here:

| Area | Verified by | Result |
| --- | --- | --- |
| Eight Booth candidates | `PhotoSelectGrid.test.tsx`, `photoSelection.test.tsx` (4×2 landscape, 2×4 portrait) | pass |
| Thumbnail loading | grid requests `thumb` for all eight, never `preview`; server falls back thumb → preview → original → 404 (`TestThumbnailFallsBackToPreviewThenOriginalThenNotFound`) | pass |
| Thumbnail failure and retry | one failing tile is retried automatically twice, then offers manual Retry, without affecting the other seven | pass |
| Select / unselect | grid toggles with pick order and refuses beyond the required count; locked while submitting | pass |
| Camera preview retry | **defect found and fixed**: the button was unreachable in the booth (finding 13); now disabled while busy or reconnecting and not shown during countdown/capture | pass |
| Disconnect / recovery (software) | existing camera/capture tests and reconnect UI tests; double-submit and reconnecting guards | pass; real camera not tested |
| 2×6 and 4×6 paper | `boothPaper` table, stale saved paper corrected to the smallest fitting size, saved size kept when it fits, two-up applies only to strips | pass |
| Print validation errors | frontend keeps the detail and does not say a job "may be printing" | pass |
| Uncertain spooler outcome | exact phrase from the backend produces the "status unknown" message and the button stays locked; a second guest action does not print | pass |
| Duplicate-print prevention | same request ID prints once; a different action needs operator reprint | pass |

Everything above uses a fake printer and a mock camera. **No physical Canon or
DNP device was used in PE-3.0.**

## 8. Hardware acceptance still owed

Not performed. The manual checklist is
[HARDWARE_TESTS.md section I](HARDWARE_TESTS.md#i-pe-30-canon-eos-r100-and-dnp-booth-acceptance):
Canon R100 preview/disconnect/recovery, eight-candidate review, DNP 2×6 and 4×6
output, unplugged/out-of-paper/queue-unknown states, duplicate tap, and beauty on
printed paper. Nothing in this PR should be read as hardware acceptance.

## 9. Release readiness

Do not publish this as production-ready. CI passing is necessary, not sufficient.

- No version bump in PE-3.0. `frontend/package.json` and `build/winres/winres.json`
  stay at 0.3.2; `release/publication.json` gates are untouched.
- The engine remains labelled Experimental in the UI and the release notes must say
  so.
- Preparing the next version (bump both version files, add
  `docs/releases/v<version>.md`, see [RELEASING.md](RELEASING.md)) happens only
  after the acceptance items below are signed off **and** the owner approves.
  Merging a version bump publishes.

Gates before it can be called production-ready:

1. Independent human review of the comparison images on a calibrated display, by
   someone other than the author, with makeup, glasses with reflections, heavy
   beards and a wider range of complexions added to the set.
2. Printed output judged on the DNP with beauty on.
3. Canon R100 + DNP checklist run and recorded.
4. Intel N100-class timings for analysis, slider preview and a 4-photo strip.
5. Detector recall confirmed on a larger, independently annotated set.
6. Owner approval.

## 10. Known limitations

- Shadowed skin and pale beards are handled conservatively (patchy, never
  destroyed).
- One recorded detector miss (black-and-white older man in a cap).
- Faces beyond the eight largest in a frame are not analysed or retouched.
- The smallest faces in the evaluation set were about 5 % of the image width (the three-person photo); smaller faces were not tested and may be missed.
- A hand held against a face can be treated as skin.
- Evaluation is small, single-annotator and tuned on itself.
- Public CC photographs, not booth photographs; no booth lighting, no printed
  output.

## 11. PE-3.1

The Enhancement Studio is designed in
[PE3_1_ENHANCEMENT_STUDIO.md](PE3_1_ENHANCEMENT_STUDIO.md). Only the pinned
source model (`ResolveEnhancementSource`, `ListEnhancementSources`) is
implemented here. The studio itself is not.
