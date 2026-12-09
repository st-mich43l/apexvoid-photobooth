# Live face tracking benchmarks (PE-5.2)

What the live facial analysis costs and how well it follows moving faces. Design: [PE5_2_LIVE_FACIAL_ANALYSIS.md](PE5_2_LIVE_FACIAL_ANALYSIS.md).
Earlier measurements of the colour preview: [LIVE_ENHANCEMENT_BENCHMARKS.md](LIVE_ENHANCEMENT_BENCHMARKS.md).

## What these numbers are and are not

- **One laptop, not the booth computer.** AMD Ryzen 7 PRO 7840U (8 cores, 16 logical CPUs), Windows 11 (10.0.26200), run
  from a Windows executable of the same code that ships. The target booth computer (an Intel N100, 4 cores) is slower; none
  of this is N100 evidence. Runs "on two CPUs" pin the process to two logical CPUs of this laptop; they are not an N100 either.
- **Simulated cameras.** The camera is a driver that plays JPEG frames at 30 fps. No real camera, lens, sensor noise, motion
  blur or auto-exposure was involved, and no real web view or desktop window.
- **Few, licensed pictures.** Animations of eight Creative-Commons photographs and seven short Creative-Commons clips
  (Wikimedia Commons "Wikipedia 20" videos, CC BY-SA 3.0, transcoded to 854×480 at 25 fps) were used. They are fetched at test
  time into a temporary folder and never committed (`scripts/prepare-pe2-portrait-fixtures.ps1`, `scripts/prepare-pe3-eval-set.ps1`).
  They cover little skin-tone, age, lighting, glasses, headwear or camera diversity and say **nothing about production accuracy**.
- **Animations of photographs have exact positions but are not people moving.** They measure the machinery. Real clips have no
  ground truth; there the still-photo analysis of the same frame, given all the time it wants, is the *reference*, and that
  reference is itself imperfect.
- The tests are hand-run and gated by environment variables, apart from a short real-model test that runs in CI.

## Before: the colour preview alone

Re-measured on this laptop from the unmodified PE-5.1 code (`LIVE_BENCH=1`), simulated camera: 720p balanced 24.0 fps,
processing p95 28 ms (published 32 ms); 1080p balanced 24.0 fps, p95 63 ms with one viewer and 44 ms with three (published
55 ms); 1080p quality 30.0 fps, p95 63 ms (published 28.9 fps, 83 ms); capture p95 about 151 ms for a 150 ms simulated
shutter. The 1080p JPEG decode is 12–15 ms.

## Choices that were measured

**Detector input size** (BlazeFace short range on 8 licensed photographs with 14 faces; the second figure adds up to three
60 % tiles; false faces in brackets):

| Whole frame at | One pass | With tiles | Whole-frame pass |
|---|---|---|---|
| 320 px (long side) | 10 / 14 (0) | 13 / 14 (0) | about 5 ms |
| 480 px | 9 / 14 (1) | 12 / 14 (3) | about 6 ms |
| 640 px | 9 / 14 (1) | 13 / 14 (2) | about 6.5 ms |
| 1280 px | 8 / 14 (2) | 11 / 14 (3) | – |

A larger frame did not find more faces and found more false ones, so the search runs on 320 px with extra regions and a
rotating tile for small faces (tile-only faces need a score of 0.65).

**Segmenter** (Selfie Multiclass through LiteRT, one crop): without acceleration one invoke took 375 / 297 / 266 ms on 1 / 2 / 4
threads; with the XNNPACK delegate 84 / 55 / 38 ms (p50), and the skin confidence it produced differed from the plain kernels
by at most 0.0000. A whole skin call (crop, invoke, refinement) takes 112 / 76 / 52 ms at the median on 1 / 2 / 4 threads.
Without the delegate masks could not be refreshed often enough to be useful, so the live analyser uses it; the still pipeline
does not.

## Evaluation on moving pictures

Played in real time through the engine (frames in at 30 fps for animations and 25 fps for clips; about 24 are shown), every
output recorded, then compared afterwards, so scoring does not slow the engine. The **tuning set** is the animations made from
`portrait-cc-by-2.0` and `portrait-woman` on two backdrops, and the clips *felix* and *darya-and-avner*; the **held-out set**
is the animations made from two other photographs (*africa-melane* and *bearded-man*) and the other five clips. The engine's
limits (mask age, movement, scale, likeness, overlap) were set from design reasoning and unit tests before any evaluation;
the evaluation made one change: the age limit went from 600 to 500 ms, the top of the range suggested for this work, because
ages of 530 ms were seen when frames were dropped around a cut. The held-out figures were not used to choose anything.

How the columns are defined:

- **Face-frames**: shown frames in which a face should be tracked. Animations: the face is at least 70 % inside the picture and
  not covered. Clips: the still analysis finds a face at least 6 % of the picture wide, every third shown frame.
- **Tracked**: a track in the *tracked* state within half a face width of that face. **With a mask**: tracked and carrying a skin region.
- **False tracks / tracked at no face**: tracked boxes with no face under them, either in the animation's truth or in the still
  analysis. The animation backdrops are photographs with real, blurred people in them, which the still analysis does not see
  but the live detector sometimes does; the *cut* row is mostly those (the track and mask are on a real face). In clips this is an
  upper bound, since small real faces the reference also missed count here.
- **Spill**: the share of a carried mask's weight that lands where the reference sees no skin (the reference is widened by 0.5 % of
  the picture width). **Misplaced**: a mask with more than a third of its weight off skin. **IoU**: overlap of the carried mask and
  the best-matching reference mask (both thresholded at 50 %); even a mask carried for zero frames scores only 0.8–0.9, because the
  reference is a different crop of the same pixels.
- **Held still**: the same masks left where they were first shown, as if nothing followed the face. This is what following has to beat.
- **Centre error**: distance from the true face centre, in face widths. **Lag**: how far behind the truth, in pixels, along the direction of motion.
  **Recovery**: from a hand leaving the face until the mask is back.

### Animated photographs, held-out set (exact positions)

| Sequence | Face-frames | Tracked | With a mask | False tracks | Misplaced masks | Spill | IoU | Held-still: misplaced, spill, IoU | Centre error p50 / p95 | Lag (px) | Recovery (ms) | Track changes |
|---|---:|---:|---:|---:|---:|---:|---:|---|---|---:|---:|---:|
| still | 120 | 120 | 120 | 0 | 0 of 120 | 1.1 % | 0.82 | 0, 1.1 %, 0.82 | 2.2 % / 2.4 % | 0.0 | – | 0 |
| sway | 120 | 120 | 116 | 0 | 0 of 116 | 1.0 % | 0.76 | 34, 21.7 %, 0.38 | 5.1 % / 6.9 % | 3.1 | – | 0 |
| fast | 120 | 103 | 63 | 0 | 0 of 63 | 1.1 % | 0.74 | 15, 19.8 %, 0.44 | 7.4 % / 15.8 % | 8.6 | – | 1 |
| approach | 120 | 120 | 120 | 0 | 0 of 120 | 0.8 % | 0.77 | 0, 0.8 %, 0.75 | 4.6 % / 8.4 % | 0.0 | – | 0 |
| tilt | 120 | 120 | 76 | 0 | 0 of 76 | 1.7 % | 0.63 | 0, 1.9 %, 0.64 | 4.3 % / 8.4 % | 0.0 | – | 0 |
| leave | 103 | 97 | 85 | 0 | 0 of 85 | 1.0 % | 0.82 | 5, 4.7 %, 0.77 | 2.3 % / 6.2 % | 6.6 | – | 1 |
| pan | 120 | 120 | 120 | 0 | 0 of 120 | 1.1 % | 0.76 | 29, 19.4 %, 0.39 | 3.6 % / 7.2 % | 3.4 | – | 0 |
| light | 120 | 120 | 120 | 0 | 0 of 120 | 1.3 % | 0.74 | 0, 6.9 %, 0.52 | 4.4 % / 7.6 % | 4.6 | – | 0 |
| hand | 129 | 122 | 119 | 9 | 1 of 121 | 2.1 % | 0.81 | 1, 2.1 %, 0.82 | 2.2 % / 2.7 % | 0.0 | 467 | 1 |
| crossing | 256 | 238 | 231 | 0 | 2 of 240 | 1.7 % | 0.77 | 2, 7.3 %, 0.58 | 6.5 % / 8.7 % | 4.0 | – | 1 |
| cut | 120 | 113 | 111 | 53 | 0 of 156 | 0.9 % | 0.82 | 0, 0.9 %, 0.83 | 8.7 % / 9.0 % | 0.0 | – | 1 |

### Animated photographs, tuning set

| Sequence | Face-frames | Tracked | With a mask | False tracks | Misplaced masks | Spill | IoU | Held-still: misplaced, spill, IoU | Centre error p50 / p95 | Lag (px) | Recovery (ms) | Track changes |
|---|---:|---:|---:|---:|---:|---:|---:|---|---|---:|---:|---:|
| still | 120 | 120 | 120 | 0 | 0 of 120 | 0.4 % | 0.91 | 0, 0.4 %, 0.91 | 4.3 % / 4.5 % | 0.0 | – | 0 |
| sway | 120 | 120 | 119 | 0 | 0 of 119 | 1.2 % | 0.76 | 61, 34.0 %, 0.38 | 3.6 % / 7.0 % | 4.1 | – | 0 |
| fast | 120 | 120 | 67 | 0 | 0 of 67 | 1.7 % | 0.73 | 29, 35.5 %, 0.38 | 6.0 % / 11.2 % | 7.1 | – | 0 |
| approach | 120 | 120 | 95 | 0 | 0 of 95 | 1.0 % | 0.82 | 0, 0.9 %, 0.82 | 3.2 % / 23.3 % | 0.0 | – | 0 |
| tilt | 120 | 120 | 120 | 0 | 0 of 120 | 6.2 % | 0.60 | 0, 6.0 %, 0.60 | 3.2 % / 4.0 % | 0.0 | – | 0 |
| leave | 103 | 97 | 92 | 0 | 0 of 92 | 0.5 % | 0.87 | 11, 9.3 %, 0.78 | 4.1 % / 5.1 % | 3.9 | – | 1 |
| pan | 120 | 120 | 120 | 0 | 0 of 120 | 1.1 % | 0.78 | 57, 31.9 %, 0.38 | 4.4 % / 7.3 % | 3.6 | – | 0 |
| light | 120 | 120 | 120 | 0 | 0 of 120 | 0.9 % | 0.79 | 10, 10.1 %, 0.57 | 3.6 % / 6.5 % | 4.5 | – | 0 |
| hand | 129 | 125 | 123 | 6 | 2 of 125 | 2.3 % | 0.86 | 2, 2.3 %, 0.87 | 4.2 % / 4.5 % | 0.0 | 267 | 1 |
| crossing | 256 | 238 | 230 | 0 | 0 of 243 | 0.8 % | 0.85 | 13, 9.0 %, 0.66 | 4.3 % / 5.9 % | 5.5 | – | 1 |
| cut | 120 | 113 | 98 | 53 | 0 of 136 | 0.6 % | 0.84 | 0, 0.6 %, 0.85 | 4.6 % / 4.9 % | 0.0 | – | 1 |

Of 1,448 face-frames in each set, 1,413 (tuning) and 1,393 (held-out) were tracked; 2 of 1,357 and 3 of 1,337 masks were misplaced.

Reading the animations:

- A still face is held to about 0.3 pixels of jitter in a 960 px picture and is followed with a centre error of 2–4 % of its width.
- When the head moves, following keeps masks on the face (spill 1–2 %) where the same masks left alone fall off it: in sway, pan and
  fast movement they leave 19–36 % of the mask's weight on the background and 15–61 masks per sequence (of 63–120) are misplaced. Lag is
  3–9 pixels at peak speeds of 13 pixels a frame (sway) and 35 (fast) in a 960-pixel picture.
- **Fast movement is mostly refused, not followed**: in *fast* only 63 of 103 tracked frames carried a mask, because the face moved
  more than the carried mask may be moved. This is intended: no mask beats a misplaced one. It is also the least repeatable row: the
  face peaks at 35 pixels a frame, at the edge of what the tracker can follow, and frames are played in real time, so five repeat
  runs of the held-out *fast* sequence tracked 76–106 of 120 face-frames and masked 36–63 (track changes 1–7), the tuning one 120 of 120
  and 65–71. No mask was misplaced in any run.
- A hand or another face crossing in front removes the mask while it covers the face; the mask is back 270–470 ms after the face is
  clear. While the hand passes, a box sometimes spans face and hand (the *hand* row, 9 false-track frames) but carries no mask.
- **Large head tilts lower IoU (0.63)**: the carried mask is moved and scaled but not rotated until the next skin pass, so tilt is
  where it is least accurate. No mask was misplaced.
- When two faces cross, each track keeps its face. A "track change" is a face that was lost (left the picture, was covered, overlapped,
  cut away or moved too fast) and was found again as a **new** track: nothing is matched across a loss, by design. The overlapped faces
  carry no mask.

### Real clips (reference = the still analysis of the same frame)

| Clip | Faces sampled | Tracked | With a mask | Tracked at no face | Masks | Misplaced | Spill | IoU | Held-still: misplaced, spill, IoU | Centre error p50 / p95 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---|---|
| darya-and-avner | 129 | 77 | 36 | 28 | 38 | 2 | 13.0 % | 0.44 | 2, 12.6 %, 0.43 | 10.2 % / 39.7 % |
| emily | 27 | 23 | 21 | 4 | 21 | 0 | 3.1 % | 0.67 | 0, 3.4 %, 0.66 | 5.1 % / 10.9 % |
| emna | 26 | 23 | 23 | 6 | 23 | 0 | 5.5 % | 0.58 | 0, 5.7 %, 0.59 | 3.3 % / 7.5 % |
| felix | 138 | 75 | 57 | 21 | 66 | 7 | 12.1 % | 0.66 | 7, 12.6 %, 0.65 | 4.0 % / 19.3 % |
| jimmy | 69 | 32 | 24 | 19 | 28 | 5 | 22.1 % | 0.44 | 5, 21.9 %, 0.45 | 7.4 % / 18.3 % |
| katherine | 51 | 19 | 16 | 3 | 19 | 3 | 18.4 % | 0.53 | 3, 18.0 %, 0.54 | 8.0 % / 10.9 % |
| sherry | 42 | 22 | 18 | 6 | 18 | 0 | 2.2 % | 0.74 | 0, 2.4 %, 0.74 | 3.7 % / 5.0 % |

Reading the clips:

- The clips begin with a webcam picture of one or two people and then cut through a montage of crowds, protests, a wedding and landscapes.
  Where there is mostly one face at a time (*emily*, *emna*) 23 of 27 and 23 of 26 sampled faces were tracked and carry masks that agree with
  the reference (spill 3–6 %); *sherry* has the same low spill (2 %) but only 22 of 42 faces tracked.
- **In the montages recall is poor: 35–60 % of sampled faces were tracked.** Faces are small, in crowds, cut off by edits within a
  second or two, and a face must be found, confirmed and segmented before it carries a mask. Many faces are tracked but have no mask.
- Spill is 12–22 % in the four clips that contain close-ups with hands, pens and beards (*darya-and-avner*, *felix*, *jimmy*,
  *katherine*), and 17 of 213 masks (8 %) were misplaced. **Holding the mask still scores the same here** (spill 12.6 / 12.6 / 21.9 / 18.0 %
  against 13.0 / 12.1 / 22.1 / 18.4 %), so these errors come from the mask itself (a different crop, a hand, a moment earlier), not from carrying it;
  and it also means these clips do not show that following helps: faces in them move little between mask refreshes (about 250 ms).
  The cause was not investigated further.
- Mask ages are 200–240 ms at the median and 320–400 ms at p95, within the 500 ms limit.

## Cost on the whole application

Real bundled models, a simulated 30 fps camera showing licensed portraits swaying in front of the sample scene (one person, or
three), colour preview on (apexvoid-signature, balanced), the analysis either off or on with the operator's diagnostic stream open.
Frame age is camera publication to a frame ready to send. 20 s per row. *The sample scene contains two shapes the detector takes
for faces, so "tracked" is about two higher than the number of people; they never get a skin region.*

### Unrestricted (16 logical CPUs)

| Frame | People | Analysis | Preview out (fps) | Level / size | Frame age p50 / p95 (ms) | CPU (cores) | Working set (peak) | Capture p50 / p95 (ms) |
|---|---:|---|---:|---|---|---:|---|---|
| 1280×720 | 1 | off | 24.0 | balanced 1280x720 | 31 / 41 | 0.78 | 101 MB (477) | 150 / 151 |
| 1280×720 | 1 | on | 24.0 | balanced 1280x720 | 34 / 42 | 2.09 | 255 MB (511) | 150 / 151 |
| 1280×720 | 3 | off | 24.0 | balanced 1280x720 | 30 / 35 | 0.80 | 164 MB (610) | 151 / 152 |
| 1280×720 | 3 | on | 24.0 | balanced 1280x720 | 36 / 44 | 2.19 | 314 MB (635) | 150 / 152 |
| 1920×1080 | 1 | off | 24.0 | balanced 1280x720 | 48 / 57 | 1.25 | 272 MB (635) | 151 / 152 |
| 1920×1080 | 1 | on | 24.0 | balanced 1280x720 | 58 / 71 | 2.68 | 445 MB (653) | 150 / 151 |
| 1920×1080 | 3 | off | 24.0 | balanced 1280x720 | 49 / 57 | 1.26 | 383 MB (751) | 150 / 151 |
| 1920×1080 | 3 | on | 24.0 | balanced 1280x720 | 62 / 76 | 2.73 | 561 MB (751) | 150 / 151 |

| Frame | People | Faces tracked (avg) | With a skin region (avg) | Searches /s (p50 / p95 ms) | Skin masks /s (p50 / p95 ms) | Following p50 / p95 (ms) | Losses / recovered | Diagnostic stream (fps) |
|---|---:|---:|---:|---|---|---|---|---:|
| 1280×720 | 1 | 3.00 | 0.98 | 3.0 (24 / 34) | 6.0 (84 / 101) | 1.6 / 3.5 | 0 / 0 | 9.0 |
| 1280×720 | 3 | 3.37 | 1.98 | 3.3 (16 / 25) | 6.7 (83 / 98) | 2.0 / 5.9 | 11 / 8 | 8.9 |
| 1920×1080 | 1 | 3.00 | 0.97 | 3.3 (26 / 37) | 6.3 (76 / 102) | 1.6 / 4.0 | 0 / 0 | 9.1 |
| 1920×1080 | 3 | 3.22 | 2.00 | 4.3 (14 / 22) | 7.7 (78 / 101) | 2.0 / 4.0 | 6 / 4 | 8.8 |

- Output stays at 24 fps in every row; analysis adds 3–13 ms to the median frame age (up to 19 ms at p95; the larger figures at 1080p), about
  1.3–1.5 cores of CPU and 150–180 MB of memory (the two models and their buffers). Capture is unchanged.
- The tracking stage runs on every frame at 1.6–2.0 ms (p50), p95 3.5–5.9 ms (target under 5 ms: missed once, with three people at 720p; on two CPUs
  p95 is 4.6–8.0 ms).
- The models are used 3–4 times a second for the whole picture and 6–8 times a second for skin, so with three people each face gets
  a new mask about every 450 ms on two threads, and masks hit the 500 ms age limit now and then: about **two of three** faces have a mask
  at any moment. With one person the mask is present 97–98 % of the time.

### Restricted to two logical CPUs

| Frame | People | Analysis | Preview out (fps) | Level / size | Frame age p50 / p95 (ms) | CPU (cores) | Working set (peak) | Capture p50 / p95 (ms) |
|---|---:|---|---:|---|---|---:|---|---|
| 1280×720 | 1 | off | 24.0 | balanced 1280x720 | 29 / 32 | 0.76 | 272 MB (476) | 150 / 152 |
| 1280×720 | 1 | on | 18.7 | balanced 1280x720 | 69 / 102 | 1.85 | 418 MB (572) | 159 / 166 |
| 1280×720 | 3 | off | 24.0 | balanced 1280x720 | 31 / 35 | 0.79 | 382 MB (593) | 151 / 153 |
| 1280×720 | 3 | on | 23.5 | performance 853x480 | 41 / 74 | 1.78 | 544 MB (705) | 153 / 161 |
| 1920×1080 | 1 | off | 21.9 | performance 853x480 | 32 / 64 | 0.91 | 369 MB (705) | 151 / 152 |
| 1920×1080 | 1 | on | 16.1 | reduced 853x480 | 48 / 67 | 1.65 | 521 MB (705) | 151 / 154 |
| 1920×1080 | 3 | off | 20.8 | performance 853x480 | 44 / 65 | 0.99 | 539 MB (787) | 151 / 151 |
| 1920×1080 | 3 | on | 21.0 | performance 853x480 | 38 / 49 | 1.15 | 546 MB (787) | 151 / 157 |

| Frame | People | Faces tracked (avg) | With a skin region (avg) | Searches /s (p50 / p95 ms) | Skin masks /s (p50 / p95 ms) | Following p50 / p95 (ms) | Losses / recovered | Diagnostic stream (fps) |
|---|---:|---:|---:|---|---|---|---|---:|
| 1280×720 | 1 | 2.99 | 0.61 | 3.0 (30 / 42) | 5.7 (133 / 155) | 2.5 / 6.1 | 0 / 0 | 7.9 |
| 1280×720 | 3 | 3.58 | 1.31 | 3.0 (20 / 33) | 5.7 (129 / 151) | 2.6 / 8.0 | 17 / 10 | 8.5 |
| 1920×1080 | 1 | 2.98 | 0.70 | 2.7 (31 / 50) | 5.7 (124 / 142) | 2.0 / 4.6 | 0 / 0 | 7.8 |
| 1920×1080 | 3 | 0.00 | 0.00 | 0.0 (19 / 21) | 0.0 (125 / 133) | 3.0 / 7.7 | 0 / 0 | 9.1 |

- On two CPUs the analysis competes with the preview. With one person at 720p the preview drops to 18.7 fps (above the 15 fps floor) with a p95
  frame age of 102 ms, and capture takes up to 14 ms longer. With three people the quality controller moves the preview down to 853×480
  to keep 23.5 fps. At 1080p with three people the analysis is **shed** ("overloaded", no faces) and the preview keeps its 21 fps, as designed.
- The preview without analysis is already at its performance level at 1080p here (21.9 fps), as in PE-5.1.

### The tracking stage by itself

`go test -bench Follow` (960×540 frames, faces moving 6 pixels a frame, a search result every fourth frame; one core, idle):

| Faces | Before (ms) | After (ms) |
|---|---:|---:|
| 1 | 1.9 | 0.9 |
| 3 | 4.1 | 1.6 |
| 6 | 7.3 | 2.4 |

The "before" cost was dominated by sampling the picture five times per pixel for each optical-flow patch; one patch now shares one set of
weights. The first measurement in the engine (3.3–3.8 ms p50 for three tracks) matched this benchmark.

## Endurance

Same laptop, 1280×720 simulated camera at 30 fps, colour preview on (balanced), **analysis on** with three licensed portraits swaying
and turning in front of the sample scene. All runs passed; none had an error, a raw fallback or a level change except where stated.

### 30 minutes of continuous analysis

Three live viewers and the operator's diagnostic stream; the camera was unplugged every 5 minutes, an extra diagnostic and live viewer
joined every 2 minutes, and every 3 minutes the operator ran Studio skin analysis on two new photographs while the live analysis ran.
Sampled each minute.

| Measure | Result |
| --- | --- |
| Delivered frame rate | 23.92–24.02 fps in every sample but one (23.39 in the minute a Studio analysis paused the models) |
| Frame age p95 | 39–58 ms, no upward trend |
| Diagnostic stream | 8.8–9.1 fps |
| Searches, skin masks per second | 3.0–3.7 and 6.0–7.0 (about 1 and 0.7 while Studio analysis held the models) |
| Following p95 | 3.0–6.5 ms (above 5 ms in three samples: 5.1, 5.2, 6.5) |
| Faces tracked / with a mask at a sample | 3–4 / 1–3 (most at once: 5 tracked, 4 masked) |
| Tracks lost | about 50 a minute (three people sway across each other and in front of two scene shapes); 38 stale results dropped in 30 minutes |
| Camera replugs | 5; faces tracked again 392 ms after the camera was back at the slowest |
| Studio analyses meanwhile | 9 rounds of two photographs, 0 failures; 339 ms median, 2.6 s p95 per pair |
| Goroutines | 35 throughout, 10 after every viewer closed |
| Go heap after collection | 36 MB at the start, 62–76 MB from minute 3 on, then flat (the Studio analysis cache filling) |
| Working set | 230 MB at the start, then 348–502 MB in a sawtooth, peak 510 MB |
| CPU | 228–239 % of one core |
| After the last viewer left | analysis off, no tracks, no state |

### 100 booth sessions with the analysis on

Each session: enter Booth (which ends the operator's diagnostic stream), pick a look, shoot, compose, leave Booth, and the operator
opens the diagnostic stream again. The camera was unplugged every 10th session. Run with no Studio analysis (see below).

| Measure | Result |
| --- | --- |
| Duration | 4 min 50 s |
| Diagnostic streams reopened, replugs | 100, 10 |
| Times the facial status was answered while in Booth | 0 (it must be 0; the call is refused) |
| Analysis state in Booth | off every time, checked before each session |
| Goroutines | 25 after every 20th session, 10 when the viewers closed |
| OS handles | 626 at the start and at every checkpoint but one (627); 622 at the end |
| Go heap after collection | 34–37 MB throughout, 31 MB after |
| Working set | 450–568 MB at checkpoints, peak 633 MB (PE-5.1 without analysis: peak 528 MB); 341 MB after |
| After the last viewer left | analysis off, no tracks |

The first 100-session run also made four Studio analyses of full photographs and its Go heap crept from 38 to 72 MB (peak working set 772 MB).
The same run without the Studio analyses held 35–37 MB, so the growth is the Studio analysis cache (bounded, and flat at about 75 MB in the
30-minute run above), not the live analysis. The 30-minute run was repeated for 10 minutes with handle counting: 599 handles at the start,
627 after the viewers closed (idle connections of the test client were not separated from the application's own handles).

## Not measured

Real cameras, real web view or window, the N100, long runs on two CPUs, profile faces (only in-plane head rotation up to about 10° was
animated), several skin tones and lighting setups, glasses and facial hair beyond the few faces in the photographs, motion blur, rolling
shutter, flash, and the preview with colour grading and analysis at a booth distance with real guests. See
[HARDWARE_TESTS.md section N](HARDWARE_TESTS.md#n-pe-52-experimental-facial-analysis-real-camera-and-desktop-window).
