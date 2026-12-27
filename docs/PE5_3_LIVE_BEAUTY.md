# PE-5.3: live skin retouch

Status: **experimental, off by default, operator-controlled.** The live preview can smooth skin, even out tone and light,
and calm redness on up to two faces, in the picture guests see on the booth screen. Nothing is retouched unless an operator
chooses a retouch mode in Studio, and a guest booth shows it only if the operator also ticks **Allow in Booth Mode**.
Nothing else changes: the photographs that are taken, the prints and the video recordings are exactly as before.

Measurements: [LIVE_BEAUTY_BENCHMARKS.md](LIVE_BEAUTY_BENCHMARKS.md). Checks on real hardware:
[HARDWARE_TESTS.md section P](HARDWARE_TESTS.md#p-pe-53-experimental-live-skin-retouch-real-camera-and-desktop-window)
(**none run**). What the face analysis underneath does: [PE5_2_LIVE_FACIAL_ANALYSIS.md](PE5_2_LIVE_FACIAL_ANALYSIS.md). The colour
preview it extends: [PE5_LIVE_ENHANCEMENT.md](PE5_LIVE_ENHANCEMENT.md).

**What this is not.** It is not a claim that guests will like the result, that it looks natural on any particular skin, or
that it runs on the Intel N100 booth computer. All results here come from a laptop, from hosted Windows runners, from
simulated cameras and from a handful of licensed photographs that were moved across a picture by a program. Production use
by guests needs an independent look at the pictures and the hardware checks in section P. Until then this stays experimental.

## Using it

Studio → **Live preview** → **Mode**:

| Mode | The preview shows |
| --- | --- |
| Original | The camera's own frames, byte for byte (the live preview switched off) |
| Colour style | The colour look only (PE-5.1, unchanged) |
| Skin retouch | The retouch only |
| Colour and skin retouch | The retouch first, then the colour look |

There is no second switch: the mode **is** whether the retouch is on. Settings saved before this release are read as
**Colour style**, so nobody gets a retouch by upgrading. The strengths are the Studio's existing skin-enhancement controls
(**Natural**, **Soft**, **Studio** or custom); the live preview applies what is applied and saved there. If no skin profile is
applied, the retouch has nothing to do and Studio says so.

Other settings: **Faces** (1 or 2; default 2) and **Allow in Booth Mode** (default off). In Booth Mode a look the guest picks
keeps the strengths it had when the session started; changing the operator's mode during a session does not change it, and
choosing **Original** in the guest's choice turns the live retouch off for that session.

Diagnostics (Studio → Live preview → **Skin retouch**, collapsed) shows the requested and the effective mode, whether the
models are available, how many faces were retouched, the retouch cost, the stage the booth is at, the masks that were not
used and why, and the reason the retouch is not running, if it is not.

## How a frame is made

```
camera frame (JPEG) → decode once → follow the faces (optical flow, every frame)
   → check each carried mask against this very frame
   → resize → retouch the skin of the faces that passed → colour look (52³ LUT) → JPEG → the existing /live.mjpg
```

- One pipeline and one stream. The retouch is a stage of the PE-5.1 renderer, not a second renderer; it uses the same decoded
  frame, the same one-slot mailbox (the newest frame wins), the same pacer and the same stream as the colour look. Opening
  the retouch opens no extra stream, no extra model run and no extra goroutine for viewers.
- Source buffers are never written. The retouch works on copies of the planes, so a frame that is also being shown raw, or
  analysed, is never altered.
- The camera's own frame is never changed; only what is sent to the preview. Captured photographs come from the camera's
  capture path, not from this one.
- Orientation, crop and field of view are applied once, as in CG-1: the retouch sees the frame in the camera's stored
  orientation and writes the same size and the same EXIF back.

### What the retouch does

All of it inside skin only, and no pixel outside the mask is written. The skin is the intersection of the model's soft mask,
a skin-colour test against that face's own median skin colour, and the protected feature areas (eyes, brows, nose tip, lips,
ears).

- **Smoothing.** A *guided filter* with a mask-weighted window gives the edge-preserving base; pores and fine noise go into
  the detail layer, a 3×3 weighted part of which is added back (the texture control), so skin is softened and not waxed.
  The filter keeps shadow edges (an 18.8-level step stays 18.4), does not overshoot, and costs about the same at every radius.
  See [the measured comparison](LIVE_BEAUTY_BENCHMARKS.md#choosing-the-smoothing-filter).
- **Tone.** Skin colour is moved toward the face's local mean by at most 8 levels in Cb/Cr.
- **Redness.** Only chroma more than 4.5 levels above the local mean, by at most 8 levels.
- **Light.** Shadowed skin (luma below 0.48) is lifted by at most 30 levels.
- **Strength.** Every term is scaled by the profile's strength and the mask's alpha; zero strength is an exact copy.
- **Not done:** reshaping, slimming, eye or teeth work, sharpening, grain or any generative step. There is no new model.

Differences from the still-photo retouch ([SKIN_ENHANCEMENT.md](SKIN_ENHANCEMENT.md)): the live one uses the guided filter
(the still one a per-pixel bilateral filter that is about 12 to 60 times slower at this size, 12 ms against 1 ms for one face in a 720p frame at radius 2 and 59 ms at radius 5), reads the mask from a tracker and
not from a full analysis of the frame, and cannot see the whole photograph, so it is more cautious about where it acts. It
smooths somewhat more strongly than the still pass at the same setting, and a still photograph will not be identical to what
the guest saw live.

## Where a mask may be used

A mask describes one face at one moment. The retouch uses it only when **all** of these hold for the frame being rendered,
and counts the reason when one does not:

| Check | Reason counter |
| --- | --- |
| Same camera stream (generation) | `generation` |
| Same analysis revision (not reset since) | `revision` |
| Same frame as the faces were attached to | `frame` |
| Same picture size and orientation | `geometry` |
| Analysis is running (not paused for capture or Studio) | `analysis_<state>` |
| The tracker has not put the face on hold | `hold_waiting`, `hold_tentative`, `hold_lost`, `hold_overlap`, `hold_expired`, `hold_moved`, `hold_changed`, `hold_edge`, `hold_not_skin`, `hold_tilted` |
| There is a mask | `no_skin` |
| The track is confirmed, not tentative | `track_<state>` |
| Face confidence ≥ 0.5 | `confidence` |
| The mask is at most **500 ms** old | `age` |
| The region lies inside the picture | `geometry` |

The age limit is **unchanged from PE-5.2** (500 ms); it was not raised to make the retouch look steadier. PE-5.3 added two
conservative checks to the tracker, so that a mask is not carried across something it was not made for:

- **Tilt.** The tracker measures rotation from the face's tracked points (a least-squares rotation over the better half of
  the point pairs) and from the eye line. A mask is dropped (`hold_tilted`) when the head has turned more than 8° since the
  mask was made, or the eye line more than 12°.
- **Appearance change.** The mask's 16×16 skin patch is compared with the same patch of the current frame over a 4×4 grid
  of cells; a cell that differs by more than 0.12 (normalised squared distance) is cut out of the mask. A hand over a
  quarter of the face removes those cells and nothing else. If every cell passes, the mask is untouched.
- **Late frames.** A frame older than one already tracked cannot move the tracker, and is not shown (PE-5.4).
- **Rotation of a face found again** (PE-5.4). It continues from the detector's frame. In 0.7.0 it restarted at zero, so a face that
  had turned before it was lost could be held as `tilted` without having moved.

### Invalid masks are removed at once, not faded

**This replaces a suggestion in the PE-5.2 hand-over**, which said to fade the retouch out over a few frames when a mask goes
on hold. A fade keeps the effect on pixels the mask no longer describes, which is exactly the misplaced retouch the checks
exist to prevent (a smoothed patch on a background, or skin softened on a hand). So when a face fails a check the retouch
leaves that face as the camera shows it **in that very frame**; when it passes again the retouch returns. A face that loses
its mask therefore blinks off, never smears. Faces are judged independently: one face losing its mask does not stop the other.

### Valid masks are eased in (PE-5.4)

In 0.7.0 the retouch started at full strength on the first valid frame, so every mask that returned was a visible step. Now a
face's retouch starts at an eighth of its strength and reaches all of it 300 ms after its mask became valid (`easeIn`,
`easeFirst`). Only frames with a valid mask are eased, so no rule above is weaker: the frame in which a mask fails still gets
nothing. When the face returns it has lost as much as the gap was long: after a frame or two it carries on nearly where it
was, after 300 ms or more it starts again. Each face is eased on its own; a mask that is merely renewed, or a new
look, does not restart it. The 300 ms were chosen by reasoning (about seven frames at 24 fps), **not by looking at people**.

### Frames that finish out of order (PE-5.4)

Two workers can hand frames to the tracker in the wrong order. The tracker only moves forward, so nothing is known about the
faces of the older frame. In 0.7.0 that frame could still be shown, without a retouch, just before the newer one: a one-frame
blink. It is now dropped and counted under `late`. The licensed-photograph evaluation analyses every sixth frame, so it is not a
reliable way to see blinks of one frame.

## Several people

Up to two faces are retouched (setting **Faces**, never more than 2). The faces are chosen largest first, with a sticky
choice: two similar faces never alternate from frame to frame; a clearly larger one (1.5×) takes over. Each face passes or
fails alone. Where two masks overlap (IoU above 0.12) the tracker blanks both (`hold_overlap`); the retouch is computed from
the untouched source for each region, so effects never stack on a shared area. No face is recognised, matched across
sessions or given an identity; track numbers are small integers local to one camera stream.

## Adapting to load

The retouch has a budget of its own and gives itself up before the colour look is touched. The order, hardest to pay for
first, is:

1. **Full:** every face asked for, full quality.
2. **One face:** only the largest face.
3. **Lite:** luma smoothing only (no chroma work; about 35% cheaper at 720p, close up).
4. **Economy:** the analysis runs less often (a face search every 333 ms, one mask at a time; masks only get older, never
   newer, and the 500 ms limit still holds) so the retouch loses faces sooner rather than later.
5. **Off:** no retouch; colour kept.
6. Then the colour ladder of PE-5.1: reduced colour quality, then the camera's raw frames.

A step down needs the retouch p95 over 15 ms or the total frame p95 over 100 ms for at least 2 s. A step up needs the
retouch p95 under 9 ms and the total under 45 ms for a dwell of 10 s, which doubles (up to 2 minutes) each time the booth
steps back down soon after, so it does not oscillate. From **Off** the retouch retries at **Economy** after the dwell.
A new look starts again at **Full**. Capture has priority: while a photograph is being taken the analysis and retouch yield
(the preview drops to 8 fps and the models pause) exactly as the PE-5.1 and PE-5.2 rules say, and resume afterwards.

Coming back runs in the opposite order (PE-5.4): colour quality first, then more of the retouch. No stage of the retouch is
taken back while the colour is reduced, and reduced colour recovers while a retouch is on. In 0.7.0 the retouch returned first
and then kept the colour at its reduced size for as long as it ran.

The numbers 15 ms, 100 ms, 24 fps and 5 ms are **engineering targets** to design against, not claims. On the Intel N100 booth
computer none of them has been measured.

## Who is analysing, and when

Face analysis runs when somebody needs it and for as long as somebody does:

- an operator watching **Analyse faces now** (a diagnostic picture, `/faces.mjpg`), or
- a viewer of `/live.mjpg` while the look includes a retouch, no capture is in progress and the retouch has not given itself up.

Both use one analysis and one set of models; there is never a second model run. Closing the diagnostic view does not stop the
retouch, and the **last** viewer leaving stops the analysis and clears all of its state. Entering Booth Mode closes the
diagnostic views. Everything the guest-facing endpoints return is the same shape as before.

## Privacy and what leaves the process

Everything runs on the booth computer. There is no network call, no biometric template, no identity, no stored mask and no
stored track. Positions, masks and skin colour exist in memory while a stream is watched and are forgotten when the last
viewer leaves, the camera changes or the application stops. Guests' status calls (`LivePreviewStatus` in Booth Mode, `/live.mjpg`)
carry whether the preview is on, its look name, whether it is processing and a fallback flag, **not** geometry, masks, track
numbers, retouch counters, reasons, the requested or effective mode or any model state. `/faces.mjpg` stays operator-only. See
[BOOTH_SECURITY.md](BOOTH_SECURITY.md).

## Limits and open questions

- **No real hardware.** No Canon EOS R100, no webcam, no WebView2 window, no touchscreen, no Intel N100, no printer and no
  photo-transfer check has been run for this feature. All rows of HARDWARE_TESTS section P are UNVERIFIED.
- **Thresholds come from synthetic and licensed-photograph tests.** The tilt limits, the appearance threshold and the
  stage thresholds were chosen to be conservative; they have not been tuned against real people moving in front of a real
  camera. Expect to adjust them after section P.
- **Quality.** Whether the smoothing looks good on a real face, under booth light, on skin of every tone, with glasses and
  facial hair, is a judgement for people looking at the pictures. The contact sheets in the evidence artifact
  are a start, not an acceptance. Independent review is a condition for guest use.
- **The retouch is stronger than the still one at the same setting** (see above) and does not match the still photograph
  exactly.
- A reduced stage stays reduced until the calm conditions hold; with no faces present for a long time it can take up to the
  dwell to return to full.
- Hosted-runner CPUs are not a booth computer. The cost table in the benchmarks is a laptop and a CI runner.

## Where the code is

| What | Where |
| --- | --- |
| The retouch | `internal/enhancement/live/retouch.go` |
| Mask guard, easing in, stages, status | `internal/enhancement/live/beauty.go`, `engine.go` |
| Tilt, appearance, late frames | `motion.go`, `tracker.go`, `temporal_mask.go`, `analysis_scheduler.go` |
| Skin colour for a face | `internal/enhancement/vision/feature_protect.go`, `live_analyzer.go` |
| Settings, recipe, booth rules | `internal/settings/settings.go`, `internal/app/live_api.go` |
| Studio | `frontend/src/features/enhancement/LivePreviewPanel.tsx` |
