# PE-5.2: live facial analysis, tracking and temporary skin masks

Status: **experimental, operator-only diagnostic, off by default.** The analysis shows nothing to guests, and the saved
photographs and prints never use it. Since PE-5.3 its masks are also the input of an experimental live skin retouch
([PE5_3_LIVE_BEAUTY.md](PE5_3_LIVE_BEAUTY.md)), which is off by default too. Measurements:
[LIVE_FACE_TRACKING_BENCHMARKS.md](LIVE_FACE_TRACKING_BENCHMARKS.md). Checks on real hardware:
[HARDWARE_TESTS.md section N](HARDWARE_TESTS.md#n-pe-52-experimental-facial-analysis-real-camera-and-desktop-window)
(none run).

![Operator diagnostics on the harness's synthetic illustration](img/pe52/faces-synthetic-scene.png)

*Studio → Live preview → Experimental facial analysis, from a headless browser driving the real service with a simulated camera that shows the
harness's drawn illustration (not a photograph, not the desktop window). The detector finds the three drawn faces and follows them; the skin
model finds no skin in a drawing, so no face has a mask and the table says "No skin found". Pictures with real people are not committed: the
live-portrait evidence below is attached to CI runs for a few days.*

## What it does

For the camera frames that an operator is watching, it keeps a list of the faces in the picture:

- where each face is and how sure the detector was,
- six landmarks from the detector (eyes, nose, mouth, ears; no dense landmarks are invented),
- a temporary track number, so the same face keeps its box from frame to frame,
- a soft **skin mask** for the largest faces: how much of each pixel is the face's skin, with eyes, brows, lips and
  nostrils held out (the same protected features the still pipeline uses),
- how old the mask is, and why a face has no mask (`hold`: waiting, tentative, lost, overlapping another face, too old,
  moved too far, no longer looks the same, near the edge, no skin found).

It never changes a pixel of the preview. The only consumer today is the diagnostic picture in Studio.

## What it does not do

Face recognition, identity matching, persistent identifiers, embeddings, age, gender or ethnicity estimates, and any
cloud processing are not implemented and not planned. Track numbers are small integers that start at 1 for each camera
stream; nothing links one stream or session to the next. Landmarks, boxes and masks live in memory and are discarded when
the viewer leaves, the camera restarts or changes, the preview stops, or the booth is entered. They are not written to
SQLite, to the log, to media files or metadata, and no image content or media token is logged (tests check this).

## Design

```
camera frame (JPEG) ──► decode (once, shared with colour) ──► Engine
                                                               │
        every watched frame, in the frame's own worker:        │
          reduce to a 320 px luma image ──► Tracker.advance ───┤  ≈ 3–6 ms
          (pyramidal Lucas–Kanade, forward–backward checked)   │
                                                               ▼
                              latest-analysis mailbox (≤ 1 waiting) ──► one worker goroutine
                                                                         owns the models:
                                                                         BlazeFace search, then
                                                                         skin segmentation
                                                               │
        results come back, are checked against the current ◄───┘
        generation / revision, and corrected into the track
        history (late results are replayed through the frames
        kept since they were taken)
```

**One pipeline.** There is no second camera path. The analysis is a stage of the live engine from PE-5.1: it uses the same
latest-frame mailbox, the same camera stream generation, the same configuration revisions, the same quality adaptation and
the same authorisation. When nobody watches `/faces.mjpg`, no tracking and no inference runs and no state is kept.

**Where the cost goes.**

| Stage | Where | How often | Notes |
| --- | --- | --- | --- |
| Tracking | in the frame's worker | every frame | 320 px luma, 3-level Lucas–Kanade on a 7×7 grid around each face; Median Flow rejects points that do not return to where they started; estimates movement and scale |
| Face search | model goroutine | every 125 ms at best (at least 1.5× its own cost, never slower than every 333 ms) | the whole frame at 320 px, then up to three extra regions around faces it missed and a rotating tile for small faces; a tile-only face needs a higher score (0.65) |
| Skin mask | model goroutine | per face about every 250 ms, one or two per cycle | the crop around the face; at most the four largest faces |

Only one request is ever waiting. A request that is stale when a worker reaches it (another camera, another
configuration, the viewer left) is dropped, and the model call is cancelled where the runtime allows it.

**Models.** The pinned BlazeFace short-range detector and the Selfie Multiclass segmenter of PE-2/PE-3 through the same
embedded LiteRT runtime; no new model or runtime. The live analyser holds its own detector instance (1 thread) and a
segmenter built **with the XNNPACK delegate** (one or two threads). Measured on the laptop used for
this work the delegate makes the segmenter several times faster with identical output (skin confidence difference 0.0000);
the still-photo pipeline keeps its plain kernels and is unchanged. If the delegate cannot be created the plain kernels
are used. Models are opened once for the life of the engine and used by a single goroutine, so an interpreter is never
touched concurrently.

**Priority.** `Engine.Yield` (used by Studio analysis, composition and captures) pauses the model goroutine and cancels
what it is doing; camera operations, original transfer and approved composition never wait for it. Under load the
analysis is the first thing the quality controller gives up (before it lowers the colour level), for 30 seconds at a
time. Three failures in a row switch it off for five seconds; missing models are retried once a minute. The preview keeps
running in every case; without analysis it shows the picture with colour only, and without colour it shows the raw frame.

## Geometry

All geometry in a `Faces` record is **upright and normalised**: x and y from 0 to 1 over the picture as the guest would see
the camera, before mirroring. Mirroring is applied once, by the consumer, if the preview is mirrored; the diagnostic
picture is drawn on the unmirrored frame so that it cannot be applied twice. EXIF orientations 1, 3, 6 and 8 are handled
when frames are reduced and when `SkinAlpha` writes a mask back into a stored-orientation image; tests check every
orientation round trip. Every record carries what it describes:

| Field | Meaning |
| --- | --- |
| `Generation`, `Frame` | the camera stream and the frame sequence the faces are valid for |
| `CapturedAt` | when the frame arrived; each mask also has `CapturedAt` and `ComputedAt` |
| `SourceWidth`, `SourceHeight`, `Orientation` | the frame the geometry is in |
| `Model`, `Recipe`, `Revision` | the models, the analysis recipe version and the configuration revision it was made under |

A mask is described by the frame it was computed from. It is shown on a later frame by moving and scaling it with the
face, and **only while that is a fair description**: not older than 500 ms, the face has not moved more than 0.8 face
sizes or changed size by more than 1.25×, it still looks like the face the mask was computed from (patch correlation ≥
0.6), it is not overlapped by another face (IoU ≥ 0.12), and the track is not ambiguous. Otherwise the face is reported
without a mask and the reason is in `hold`. Other things that discard everything: a camera or stream change, a scene cut
(more than three fifths of the blocks of a coarse thumbnail change by over 28 grey levels at once), a changed configuration revision.

## Tracking and association

Positions only. A detection joins a track when its box overlaps and sits near enough, with a similar size; when two tracks
could both claim a detection and neither is clearly better, **neither does** and both are lost. Tracks cannot be matched
back to a face after they are lost: a face that comes back is a new track with a new number. A first sighting below 0.8 confidence
waits for a second one before the face counts as tracked. A face with no mask is still reported, so the
operator can see what the analysis does and does not trust.

Smoothing is a One-Euro filter on the centre and size: a low cutoff at rest (1.5 Hz) so a still face does not shake, and a
cutoff that rises with speed so a moving face does not lag.

## Operator view

Studio → Live preview → **Experimental facial analysis** (collapsed). **Analyse faces now** is not remembered; it starts a
`/faces.mjpg` stream, which is what makes the analysis run. Layers: boxes, landmarks, track numbers (solid = tracked, dashed
= tentative or lost), skin mask, protected features. Figures update twice a second: faces detected and tracked, face
searches and skin masks per second, tracking, search and skin latency (p50 / p95), mask age per face and why it has none,
losses and recoveries, scene cuts, stale results dropped, errors. English and Vietnamese. The overlays are drawn on the
same JPEG that the viewer is shown, so they match the displayed frame; there is no separate coordinate path in the browser.

## Access

- `/faces.mjpg` and `FacialAnalysisStatus` are operator-only: refused to guests, refused while Booth Mode is on, listed in
  [BOOTH_SECURITY.md](BOOTH_SECURITY.md) and covered by the reflection test that classifies every bound method.
- `EnterBooth` closes every analysis viewer.
- Nothing in a guest-facing response (preview stream, status, session, media) contains a box, landmark, mask or track.
- The stream needs the per-run media token like every other media route.
- The log records only that a stream opened and closed, and for how long.

## Failure behaviour

| Failure | What happens |
| --- | --- |
| Models missing or the runtime cannot start | State `unavailable`; colour preview unaffected; retried after a minute |
| A model call fails or times out (3 s) | Counted; after three in a row off for 5 s; faces keep their last boxes only until they expire |
| The preview cannot keep up | Analysis shed for 30 s before colour is reduced |
| Camera unplugged, replaced, live view restarted | Everything forgotten; new track numbers |
| Viewer closes the stream | Analysis stops; nothing retained |
| A result arrives after the stream, configuration or camera changed | Discarded (`stale` counter) |
| A panic in a model call | Recovered, counted as a failure |

## What PE-5.3 does with it

PE-5.3 (live skin retouch, [PE5_3_LIVE_BEAUTY.md](PE5_3_LIVE_BEAUTY.md)) consumes this analysis. This section records how the
PE-5.2 hand-over was used, and what changed.

- **Input.** `Faces` for the frame being rendered. The retouch uses a face only if the camera stream, analysis revision, frame,
  picture size and orientation all match, the analysis is running, the track is confirmed, the confidence is at least 0.5, the mask
  is at most 500 ms old and the region lies inside the picture. The 500 ms limit was **not** raised.
- **Mask.** `Faces.SkinAlpha` and the per-face `Skin` (alpha, place, the face's own median skin colour and a table of cells that no
  longer look like the face). The retouch writes only inside the mask and only where the face's skin-colour test passes.
- **Recipe.** `Recipe.Beauty` is now set by the application for a retouch mode; a beauty-only recipe goes through the same
  renderer, authorisation, quality control and fallback as colour. The cache key adds the face count only when a retouch is
  asked for, so colour-only keys do not change.
- **Order.** Retouch, then colour look; the mask is an input to the retouch only.
- **When the mask is missing,** the face is left as the camera shows it. **Changed from the PE-5.2 suggestion:** the effect is
  *not* faded out over a few frames. A fade keeps an effect on pixels the mask no longer describes, so the retouch stops on that
  face in that very frame and returns when the face is valid again (eased in over 300 ms since PE-5.4).
- **New in PE-5.3.** The tracker measures rotation, so a mask made before the head turned more than 8° (or the eye line more than
  12°) is put on hold as `tilted`; the mask's patch is compared with the current frame over a 4×4 grid, and a cell that no longer
  looks the same is cut out; a late frame cannot move the tracker. These apply to the diagnostic picture too (it shows `tilted`
  as a hold reason and cuts out changed cells).
- **Several consumers.** The diagnostic view and the retouch share the one analysis. Closing the diagnostic view no longer stops the
  analysis if a retouch needs it; the last viewer leaving still stops it and clears everything.
- **No new models.** No new beauty model, face reshaping or generative step was added.

## Known limits

See the benchmarks document for numbers. In short: small, distant, profile and partly hidden faces are found less reliably
than booth-distance frontal faces; crowds are tracked but few get masks; a mask is not rotated for a head tilt: past 8° it is dropped (`tilted`) until the next skin pass; all
measurements were made on a laptop with simulated cameras, not on the N100 booth computer or a real camera; and the
accuracy numbers come from a handful of licensed clips and animations of licensed photographs, which describe the
machinery and give no claim about production accuracy.
