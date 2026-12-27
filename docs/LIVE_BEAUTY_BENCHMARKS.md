# PE-5.3 live retouch: measurements

What was measured for the live skin retouch ([PE5_3_LIVE_BEAUTY.md](PE5_3_LIVE_BEAUTY.md)), how, and what was **not**.

**Read first.** Every number here comes from one of three places: a 16-logical-CPU Linux development computer with synthetic
pictures and a fake face model; hosted GitHub Windows runners with the real bundled models and **licensed photographs moved
across a picture by a program**; or simulated cameras. None comes from a Canon EOS R100, a webcam, the WebView2 window, a
touchscreen, a printer or the Intel N100 booth computer, and none says anything about how guests look or feel. The
frame-rate, delay and cost targets (720p at about 24 fps, frame age p95 under 100 ms, retouch p95 under 15 ms, tracking
p95 under 5 ms) are **engineering targets, not claims**: the N100 is not claimed to meet them.

## Choosing the smoothing filter

The choice was made by measurement, not by default (reproduce:
`go test ./internal/enhancement/live -run TestSmoothingAlternatives -v`). A 216×288 face in a 1280×720 frame, skin with
pore-scale noise (standard deviation 3.98 levels) and one shadow edge (a step of 18.8 levels). Each method works on the
face window only, so the comparison is fair. Pore noise after smoothing is lower the more it smooths; the shadow step
should stay near 18.8; overshoot is the largest value above the input's range.

| Method | Radius | Time | Pore noise left | Shadow step kept | Difference from A (RMSE, levels) |
| --- | --- | --- | --- | --- | --- |
| A. per-pixel bilateral (the still-photo pass) | 2 | 12.0 ms | 0.76 | 18.3 | 0 |
| B. separable bilateral | 2 | 5.0 ms | 0.75 | 18.2 | 0.19 |
| B′. separable bilateral, table weights | 2 | 1.57 ms | 0.75 | 18.2 | 0.19 |
| **C. guided filter (chosen)** | 2 | **1.0 ms** | 0.52 | 18.4 | 0.81 |
| A | 5 | 58.8 ms | 0.35 | n/a | |
| B′ | 5 | 4.1 ms | 0.32 | n/a | |
| C | 5 | 0.99 ms | 0.25 | 17.3 | 1.57 |

Overshoot was zero for all of them. The guided filter costs the same at every radius, which matters because the radius
grows with the face's size on screen; it smooths more strongly than the still pass at the same setting and softens edges
slightly at radius 5. A variant that worked at half resolution and upsampled the correction was tried and was **slower**
(720p close-up 13.7 ms against 13.2 ms; typical 2.5 against 2.1), so it was dropped in favour of a `lite` stage that skips
the chroma work. An earlier comparison on the whole frame made the guided filter look slower; it compared unlike things
and is not the figure to cite.

## Cost of the retouch

`go test ./internal/enhancement/live -bench BenchmarkRetouch`, one face, synthetic skin, the Linux development computer,
all cores free. "Close" is a face filling much of the frame (the worst case), "typical" a face 40 % of the frame's height.

| Case | Time |
| --- | --- |
| 480p, close | 4.3 ms |
| 480p, typical | 0.93 ms |
| 720p, close | 13.2 ms |
| 720p, close, `lite` (luma only) | 8.4 ms |
| 720p, typical | 2.2 ms |
| 720p, typical, `lite` | 1.4 ms |
| 1080p, typical | 4.9 ms |

With real models on a hosted Windows runner the **whole** retouch stage (mask check, window setup, retouch, with up to two
faces) was measured too; see the next section. The N100 is a much slower processor than either machine and has not been
measured.

## Mask safety, by test

All run on every push (Linux and Windows, no models needed unless said).

- **A mask is used only for the frame it describes.** One test per rejection reason in the table of
  PE5_3_LIVE_BEAUTY.md (camera stream, analysis revision, frame, picture size and orientation, paused analysis, every hold
  reason, no mask, tentative track, low confidence, a mask 501 ms old, a mask from the future, a region outside the picture,
  an empty region). The age limit is asserted to be exactly 500 ms.
- **Rotation.** The tracker's rotation estimate is measured on a face turned 14°: it reports 14.1°. Angle wrap-around, and
  the truth table for "tilted" (a turn beyond 8°, or an eye-line change beyond 12°).
- **Appearance change.** A hand over a quarter of the face removes those cells of the mask and no others.
- **Late frames** do not move the tracker.
- **Stable choice of faces.** Two nearly equal faces never alternate over 40 frames; a face 1.5× larger takes over; with one
  slot the larger is chosen; one face losing its mask does not stop the other.
- **Nothing outside the mask changes.** With a mask, the luma outside it is bit-identical to the source and the chroma
  outside it differs only in the eroded edge; source planes are never written; two overlapping regions never stack.
- **The engine.** Output differs from the colour-only output inside the face's box (±18 px for the fake model's box-shaped
  mask) and nowhere else.
- **Geometry (CG-1).** For EXIF orientations 1, 3, 6 and 8 the output size equals the camera frame's, the EXIF segment is
  byte-identical, and the retouched area is centred on the face in stored coordinates.
- **Features where they are now.** The retouch clears its alpha around each tracked landmark of the current frame with the
  still mask's ellipses; for orientations 1, 3, 6 and 8 the centre of every feature is untouched, the corners and cheeks are
  not, and the protected share of the picture is the same in every orientation.

### JPEG chroma spill (spec §6)

A retouch must not change pixels outside its mask, but the encoder can: JPEG works in 8×8 blocks (16×16 for 4:2:0
chroma), so one changed pixel changes its whole block after quantisation. Measured (`TestRetouchDoesNotSpillOutsideTheSkinAfterEncoding`) on a synthetic 480×640 face at JPEG quality 85, the
retouch at full strength against the same frame without it, counting only pixels **more than 2 pixels from any mask
pixel** (201,988 of them): **before encoding, none had changed** (luma, Cb and Cr all within 2 levels of the source);
**after encoding and decoding with the browser-style bilinear chroma upsampling, 983 (0.49 %) differed from the colour-only
JPEG by more than 2 levels in luma or chroma.** The test fails above 1 %. The erosion of the chroma weight and the limit of
the chroma write window were chosen to keep the bleed to the blocks the mask touches, not to remove it:
**JPEG block bleed beside the face is real and is not zero.** A frame of real skin, real chroma noise and the real mask
has not been measured this way; the Windows evaluation below counts changed pixels outside the widened skin region on the
real pipeline's output instead.

## Evaluation with the bundled models on licensed photographs

`TestLiveBeautyOnLicensedPortraits` and `TestLiveBeautySoak`, in the Windows job of CI. Four licensed portraits
(attributions in the evidence artifact), two used to choose the limits (**tuning**) and two not looked at while choosing
(**held out**), each reduced to booth size and carried across a 960×540 picture in two ways: swaying and approaching,
and fast (±200 px in 1.2 s). Three engines see the same frames (30 a second): the colour look, the retouch alone and both.
Each retouched frame is compared with the same frame made without the retouch (for the retouch alone, the renderer's plain
decode-resize-encode pass; for both, the colour look), and the difference is read against the **full still analysis of that
very frame** (the multi-scale detector and the segmenter, given all the time they want): a widened skin region, and the
protected feature ellipses. Every sixth frame is analysed. A pixel counts as changed when any colour channel differs by more
than 3 levels.

### What was measured, and the first runs

- **Run 1** compared the retouch with the synthetic frame before JPEG, so it counted the second JPEG generation as
  retouch (40 to 90 % "spill"), and it counted changes above 8 levels, which hid a gentle retouch entirely (0 to 6 % of
  frames "retouched" with colour). Both were faults of the measurement, not of the retouch, and were fixed.
- **Run 2** used a near-identity colour grade as the baseline for the retouch alone. A grade that does nothing still changes
  the chroma of sharp edges (measured on a synthetic frame: up to 46 levels on 1.65 % of the pixels), which again read as
  spill (27 to 80 %). The baseline is now the renderer's own plain pass.
- **Run 2 also showed 125 to 230 pixels per frame changed on the protected feature ellipses** on average. The mask's holes
  are where the eyes, nose tip, mouth and ears were when it was made; after motion they are a few pixels off. The retouch now
  also clears its alpha around the tracked landmarks of the current frame (the mask's own ellipses and edge), and the
  figures below are from after that change. **This was a change made because of a measurement over all four fixtures:
  every run played all four, so the "held-out" pair informed it too. The held-out set was not looked at when the tilt,
  appearance and stage limits were first chosen (from synthetic scenes and the simulator), but it is not a clean hold-out
  for this change, and nothing here should be read as a blind test.**

### Results (runs 3 and 4, current retouch code)

Hosted GitHub Windows x64 runners (run 3 and, a repeat of the same retouch code a short time later, run 4, which landed on
a faster machine; the per-scene table is run 3), real bundled models, 90 frames per scene at 30 a second, 8 scenes (4 fixtures × 2
motions), every sixth frame analysed. **Spill** is the share of changed pixels outside the full analysis' skin region
widened by a few pixels; **protected** is changed pixels on the full analysis' protected feature ellipses (eyes,
brows, nose tip, lips, ears) in an analysed frame, mean and worst; **effect** is the mean absolute luma change over the
face boxes in levels of 255; **flicker** is how much that effect changes from one analysed frame to the next relative to its
own mean; **transitions** counts frames where the retouch crossed a threshold of 150 changed pixels, on or off, so it
overstates visible blinking for a gentle effect; **cost** is the retouch stage's p50 / p95 in ms from the engine's own
status (guard, window set-up and retouch, for up to two faces).

| Set | Fixture | Motion | Recipe | Analysed | Retouched | Spill (worst px) | Protected mean (worst) | Effect | Flicker | Transitions | Cost p50 / p95 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| tune | portrait | sway | beauty | 12 | 12 | 0.15 % (11) | 40 (100) | 0.16 | 0.11 | 0 | 6.0 / 9.8 |
| tune | portrait | sway | colour+beauty | 9 | 9 | 0.81 % (40) | 101 (262) | 0.16 | 0.08 | 0 | 6.0 / 9.8 |
| tune | portrait | fast | beauty | 13 | 7 | 0.51 % (20) | 41 (123) | 0.15 | 0.16 | 13 | 5.5 / 8.6 |
| tune | portrait | fast | colour+beauty | 12 | 5 | 0.65 % (26) | 97 (216) | 0.16 | 0.20 | 11 | 5.7 / 8.1 |
| tune | portrait-woman | sway | beauty | 12 | 12 | 0.20 % (25) | 46 (104) | 0.31 | 0.07 | 0 | 6.2 / 10.1 |
| tune | portrait-woman | sway | colour+beauty | 9 | 9 | 0.31 % (41) | 85 (143) | 0.31 | 0.07 | 2 | 6.8 / 10.8 |
| tune | portrait-woman | fast | beauty | 12 | 4 | 0.24 % (23) | 38 (76) | 0.29 | 0.06 | 8 | 5.7 / 8.7 |
| tune | portrait-woman | fast | colour+beauty | 12 | 5 | 0.72 % (41) | 103 (150) | 0.30 | 0.04 | 8 | 6.0 / 9.6 |
| held-out | bearded-man | sway | beauty | 12 | 12 | 0.10 % (8) | 27 (64) | 0.23 | 0.10 | 5 | 8.0 / 12.6 |
| held-out | bearded-man | sway | colour+beauty | 11 | 9 | 0.43 % (42) | 67 (141) | 0.23 | 0.11 | 4 | 8.0 / 12.5 |
| held-out | bearded-man | fast | beauty | 12 | 3 | 0.18 % (7) | 46 (95) | 0.21 | 0.04 | 11 | 6.0 / 9.9 |
| held-out | bearded-man | fast | colour+beauty | 11 | 1 | 0.17 % (3) | 27 (27) | 0.20 | 0.00 | 7 | 8.1 / 10.8 |
| held-out | two-faces | sway | beauty | 12 | 12 | 0.15 % (12) | 70 (135) | 0.21 | 0.19 | 10 | 7.0 / 10.9 |
| held-out | two-faces | sway | colour+beauty | 12 | 10 | 0.59 % (49) | 98 (143) | 0.20 | 0.22 | 12 | 6.7 / 10.6 |
| held-out | two-faces | fast | beauty | 12 | 3 | 0.35 % (8) | 30 (41) | 0.16 | 0.12 | 12 | 6.2 / 10.1 |
| held-out | two-faces | fast | colour+beauty | 12 | 3 | 0.96 % (74) | 81 (102) | 0.18 | 0.11 | 13 | 5.4 / 10.2 |

| Set | Recipe | Analysed frames | Retouched | Changed pixels outside the skin | Worst protected pixels in a frame |
| --- | --- | --- | --- | --- | --- |
| tuning | retouch alone | 49 | 35 (71 %) | 0.23 % | 123 |
| tuning | colour and retouch | 42 | 28 (67 %) | 0.54 % | 262 |
| held out | retouch alone | 48 | 30 (62 %) | 0.16 % | 135 |
| held out | colour and retouch | 46 | 23 (50 %) | 0.58 % | 143 |

Run 4 (the same retouch code on another hosted runner; only comments and the soak's sampling had changed):

| Set | Recipe | Analysed frames | Retouched | Changed pixels outside the skin | Worst protected pixels in a frame | Retouch stage p50 / p95 over its 8 scenes |
| --- | --- | --- | --- | --- | --- | --- |
| tuning | retouch alone | 48 | 42 (88 %) | 0.18 % | 117 | 2.6–3.5 ms / 3.7–5.7 ms |
| tuning | colour and retouch | 45 | 39 (87 %) | 0.53 % | 157 | 2.4–3.4 ms / 4.0–5.0 ms |
| held out | retouch alone | 48 | 40 (83 %) | 0.17 % | 311 | 3.6–6.2 ms / 4.9–8.6 ms |
| held out | colour and retouch | 48 | 40 (83 %) | 0.62 % | 498 | 3.7–6.1 ms / 5.1–10.1 ms |

The two runs differ most in speed and in how often the retouch was on: the same code is on for 50–71 % of analysed frames
on the slower runner and 83–88 % on the faster, which is consistent with a slower machine delivering older masks that the guard
refuses, but that was not separated. **Hosted runners vary by a factor of two between runs; no figure here is a stable property of the code.** The two-faces
scene shows the largest feature-protection numbers (up to 498 changed pixels in one frame, mean 137–198 in the fast scene).

What this says, and what it does not:

- **Where the retouch lands.** Of the pixels it changed by more than 3 levels, 0.1 to 1.0 % per scene lay outside the
  widened skin region of the full analysis (a few tens of pixels in a 960×540 frame), on tuning and held-out portraits alike.
  That includes the JPEG block bleed measured separately above. The diagnostic pictures show the changes confined to the
  skin with clear holes at the eyes, nose tip and mouth, and none on a beard (the segmenter does not call a beard skin).
- **Feature protection is not exact.** Between 27 and 103 pixels per retouched frame on average (worst 262) were changed on
  a protected feature ellipse. That is a fraction of a percent of the ellipses' area; whether it comes from JPEG block bleed,
  from the carried mask's edge or from the face moving between the analysed frame and the shown one was **not separated**.
  It should be small enough not to be seen, and **no one has looked at it on a real face**.
- **The effect is gentle.** The mean luma change over a face box is 0.15 to 0.31 of 255 levels with the Soft profile on
  faces about 200 pixels wide: pore-scale smoothing on a small face changes little. Whether guests would see it, or want
  more, is not answered by these figures. Stronger settings, larger faces and higher resolutions change this.
- **The retouch is on for 50 to 88 % of analysed frames overall (depending on the runner), and for fewer in the fast scenes** (1 to 9 of 12),
  because the guard removes a face the moment its mask is not valid (`hold_expired`, `hold_waiting`, moved, changed). That is
  by design: a face that moves fast is shown as the camera saw it. The consequence is that fast movement blinks the retouch
  on and off; the transitions column is large for those scenes. A fade-in after a valid mask returns could soften that
  without weakening any rule, and was left out of 0.7.0. It was added in PE-5.4; its effect is measured
  [below](#pe-54-easing-in-the-same-evaluation-again). The figures in this section are 0.7.0's.
- **Cost.** 2.4 to 8.1 ms p50 and 3.7 to 12.6 ms p95 per frame for the stage across the two runs (the per-scene table above is the slower one), with one or two faces of
  about 200 px at 960×540 (face detection and tracking run on other threads and are not in this figure). That is inside the
  15 ms engineering target on this machine and says nothing about an Intel N100. On the slower runner the two-faces scene ended at stage 1 (one
  face) in three of its four engine runs: the adaptive stage works; it also shows that a runner can be not far from the budget. On the faster one every scene stayed at stage 0.
- Two of the three first-run bugs above were in the measurement, not the retouch. All three were found because the numbers
  looked wrong; there is no independent check of the evaluation itself, and it has not been reviewed by anyone else.

### PE-5.4: easing in, the same evaluation again

The same 16 engine runs (4 fixtures × 2 motions × 2 recipes) on hosted Windows runners. The four rows are from runners of
similar speed (soak frame age p95 49 ms in each). "Retouched" and "transitions" use the same threshold of 150 pixels changed by
more than 3 levels, so a retouch that is still coming in can count as absent.

| Code | Sway: retouched / analysed | Sway: transitions | Fast: retouched / analysed | Fast: transitions |
| --- | --- | --- | --- | --- |
| 0.7.0 | 81 / 83 | 28 | 30 / 89 | 84 |
| PE-5.4 first version (every gap starts again) | 76 / 89 | 42 | 9 / 90 | 40 |
| PE-5.4 as shipped (a gap costs its length), run 1 | 80 / 83 | 29 | 16 / 94 | 45 |
| PE-5.4 as shipped, run 2 | 85 / 90 | 33 | 10 / 86 | 32 |

- **In fast movement the retouch goes on and off about half as often, and is also visible in fewer frames** (12 to 17 % of
  analysed frames against 34 %) on these slower runners: masks there last too short a time to reach full strength. On faster
  machines, one run each: 0.7.0 51 of 91 with 109 transitions; the first version 31 of 91 with 70. Which of the two looks
  better is for people to judge (HARDWARE_TESTS P23).
- **For a swaying face nothing measurable changed.** The first version was worse there, which is why a short gap no longer
  starts the easing again.
- Changed pixels outside the skin stayed at 0.09 to 0.63 % and the retouch cost did not change (soak p95 median 10.2 to 10.3 ms, 0.7.0 10.3 ms).
- One 0.7.0 run on a runner of this speed, and evaluations that analyse every sixth frame: the direction is clear, the
  sizes are not.

### Soak with the real models (3 minutes, hosted Windows runners, two runs)

A swaying licensed portrait at 30 fps for 3 minutes, a new look every 5 seconds (colour and retouch, retouch alone, colour
alone, colour and retouch, Original), the diagnostic view opened 26 times for about 2 seconds, and shut down cleanly:

- Run 3: 4,468 frames shown, 24.8 per second; frame age (the camera frame's arrival to its publication) p50 27 ms, p95 49 ms;
  the longest gap between frames 91 ms. Run 4: 4,481 frames, 24.9 per second; frame age p50 17 ms, p95 24 ms; longest gap
  79 ms (engineering targets: about 24 fps, p95 under 100 ms).
- Retouch stage cost, sampled every second while the retouch was on (run 4): median p50 3.2 ms, median p95 4.5 ms, worst
  p95 6.7 ms over 110 samples.
- 36 look changes (22 with the retouch). 2,566 frames with the retouch in run 3 (53 faces rejected: `hold_waiting` 47, `hold_expired` 6) and 2,624 in run 4 (7 rejected,
  all `hold_waiting`); stage 0 and no stage steps at the end, no fallbacks, no errors, level `balanced` at the end.
- At the end: no viewers, the analysis off, the goroutine count the same as at the start (2 and 2).

Three minutes on a hosted runner is not 30 minutes on a booth computer. The 30-minute and 100-session runs are the
simulated ones below.


## Endurance

The simulated endurance runs of the live preview (`internal/app`, `LIVE_ENDURANCE=1 LIVE_ENDURANCE_BEAUTY=1`) were run on
the Linux development computer with a **simulated camera (1280×720, 30 fps)** and the retouch requested. **The face models
cannot be opened on Linux, so no frame was retouched in these runs**: they prove that the stream, the mode changes, the
diagnostic views, the photo loading and the shut-down behave over a long time with the retouch asked for, not that the
retouch itself is stable for that long. The real-model soak above covers the retouch for minutes only.

| Run | Result |
| --- | --- |
| 30 minutes of the stream, a mode change every 10 s (178 look changes) | passed: 46,705 frames delivered, 0 errors, 0 fallbacks, slowest look change 110 ms to appear, 20 goroutines throughout, heap 5.4 → 7.8 MB, working set 39 → 47 MB |
| 100 simulated Booth sessions, modes cycled, diagnostics opened every fourth session, each session's photos loaded | passed: 400 photographs loaded, 0 failed; 10 camera replugs, 0 recovery failures; 60 extra viewers, 33 off/on cycles; 25 diagnostic visits; 0 errors; goroutines 20 → 10 with no viewer, heap 6.4 → 4.1 MB, subscribers 1 during, none and the analysis off at the end |
| v0.6.1 stream-leak regression (`TestTheRetouchOpensNoStreamOfItsOwn`) | passed: the number of viewers is 2 or 3 across every mode switch and diagnostics visit; the analysis is off at the end |

The whole of `go test ./internal/...` passes on Linux (19 packages with tests; `internal/app` takes about 4 minutes) and
`GOOS=windows go vet -tags embedvision` is clean for the live package.

## What was not measured

- Anything on a real camera, real faces moving, real lighting or the booth screen.
- The Intel N100, and any machine with fewer than four cores.
- Whether the picture is good: no one independent has looked at the pictures, and the contact sheets are an engineer's
  check, not an acceptance.
- Faces smaller than about a fifth of the picture's height, profile faces, faces under heavy make-up, with glasses glare,
  or on skin tones beyond those of the four licensed portraits.
- More than two faces being retouched (the limit is two by design), and a crowd.
- A live retouch against the still retouch of the same photograph by anyone but the contact sheets' author.
- The effect of the retouch on the time to capture a photograph on real hardware (the pipeline yields to capture by design;
  not timed against a camera).
