# PE-5: live colour preview

The camera preview can show the colour style the photographs will get. It is
**off by default** and has been tested with simulated cameras only: no physical
camera, touchscreen, WebView2 window or booth computer. Hardware checks are in
[HARDWARE_TESTS.md](HARDWARE_TESTS.md) section M.

| Camera | Live preview, Golden Film |
| --- | --- |
| ![Studio comparison](img/pe5/studio-live.png) | ![Booth live view](img/pe5/guest-live-landscape.png) |

The pictures in `img/pe5/` come from a headless browser driving the real Go
service with a simulated camera and a drawn test scene. They are not the desktop
window and not photographs.

## Setting it up

**Studio → Enhance** or **Prepare Booth**, under **Live preview**:

| Control | Effect |
| --- | --- |
| Show the style on the camera preview | Switches the feature on |
| Preview quality | Performance (up to 480p), Balanced (up to 720p, 24 fps), Quality (up to 1080p) |
| Lower the quality automatically | Steps down when the computer cannot keep up |
| Compare with the camera | Raw and styled preview side by side |
| Diagnostics (closed by default) | Frame sizes, frame rates, timings, skipped frames, CPU and memory |

Settings are `enhancement.live`:
`{"enabled": false, "mode": "color", "quality": "balanced", "adaptiveQuality": true}`.
`color` is the only mode.

## Which style is shown

The backend decides. A request cannot choose.

| Situation | Preview shows |
| --- | --- |
| A session is counting down, capturing, in review or saving | The style frozen for that session |
| Booth with guest choice, before a session | The look the guest has picked, else the default look |
| Booth with a locked style, and Studio | The operator's current style |
| Original, enhancement off, or live preview off | The camera's own frames, untouched |

A guest's pick changes no setting and is forgotten when the session ends, on
Home, and on entering or leaving Booth. In flexible mode, changing the look in
review changes the preview too.

## What is and is not shown

The preview, the review pictures and the finished picture are made from the same
recipe. They are **not pixel-identical**:

- **Not shown live:** skin enhancement and film grain.
- **Different source:** live view is a separate, smaller stream. It can differ
  from the still in exposure, white balance and framing, and it never shows
  flash.
- **Colour accuracy:** the style is applied through a 52×52×52 table. Against the
  photo pipeline on 40,000 random colours the mean difference is at most 0.01 of
  an 8-bit level and the maximum 0.81. On a whole 640×480 frame the difference
  from the processed photo (mean 0.9–1.6 levels) is the same size as what saving
  that photo as JPEG changes.

![Camera, live preview and saved photo from one frame](img/pe5/same-frame-comparison.png)

*Columns: camera frame, live preview, photo pipeline. Rows: ApexVoid Signature,
Golden Film, Tokyo Cool, Noir Glam.*

## Architecture

```
camera driver -> FrameBuffer (latest frame) -> /preview.mjpg   (unchanged)
                       |
                       v
          live.Engine: dispatch -> one-slot mailbox -> workers -> latest result
                                                                      |
                                                         /live.mjpg (every viewer)
```

| Piece | Role |
| --- | --- |
| `internal/enhancement/live` | Engine, scheduler, renderer, adaptive controller. Imports neither the camera, the application nor HTTP (a test enforces it). |
| `internal/app/live_api.go` | Chooses the style, serves `/live.mjpg`, reports status |
| `internal/camera` | `Manager.Stream()` names the current camera stream |

The camera never waits for processing. The engine only reads the frame buffer,
and capture, storage, composition and printing never read the engine. Original
bytes are not modified.

### Scheduling

- One engine, shared by all viewers. It runs only while someone is watching.
- At most **one frame waits**. A newer frame replaces it, so delay cannot build up.
- Workers: half the logical CPUs, at most two.
- Every result carries its camera stream, style revision and frame number. A
  result that is older than what is on screen, or belongs to a previous camera or
  style, is discarded.
- No frame is sent twice. The reported frame rate counts distinct frames.
- During a capture, saving, composition and video recording the preview slows to
  8 fps on one worker.

### Camera lifecycle

Connecting, losing, reconnecting, disconnecting and starting or stopping live
view each start a new stream identity. Anything computed for the old one is
dropped, including a frame left in the buffer. A browser's connection to
`/live.mjpg` stays open across a reconnect. Ending a session stops live view, as
before.

### Adaptive quality

Levels, most expensive first: quality (1080p, 30 fps), balanced (720p, 24 fps),
performance (480p, 24 fps), reduced (480p, 15 fps; only reached by adapting).
Frames are never enlarged and the camera is never asked for more.

- **Down** one level after at least 2 s if the 95th-percentile processing time is
  over 100 ms, or output is under 75 % of what the source and level allow.
- **Up** one level after at least 10 s under 45 ms and at 90 % of the target. A
  step up that has to be undone doubles the next wait, up to 2 minutes.
- With adapting off, the level stays where it was set.

### When it cannot keep up or fails

| Cause | What happens |
| --- | --- |
| Too slow at the lowest level (over 250 ms, or under 8 fps) | The camera's own frames for 15 s, then another try |
| One unreadable frame | Skipped |
| Three failures in a row | The camera's own frames until processing works again |
| The stream itself fails in the browser | The page switches to `/preview.mjpg` |

The guest sees at most a small note that the preview is without the style, and
only before the countdown. Shooting is never interrupted.

## Access

The preview follows the [Booth Mode boundary](BOOTH_SECURITY.md):

- `/live.mjpg` needs the per-run token and takes no other parameter.
- `SetLiveLook` accepts only a look the operator offers, and only before a
  session starts.
- `LivePreviewStatus` returns no diagnostics in Booth Mode.
- Live settings can only be changed from Studio.
- Logs hold one summary line per minute with counts and timings: no image data
  and no token.

## Transport

MJPEG over the existing local server. Measured raw delivery adds about 1 ms at
the 95th percentile, so there is no measured reason for WebSocket or WebRTC.

## PE-5.2: facial analysis (built, experimental) and PE-5.3: live beauty (design only)

**PE-5.2** now exists: an operator-only, off-by-default analysis that finds and tracks faces in the live camera frames and keeps
temporary skin masks. It changes nothing on screen except a diagnostic picture in Studio. See
[PE5_2_LIVE_FACIAL_ANALYSIS.md](PE5_2_LIVE_FACIAL_ANALYSIS.md) and
[LIVE_FACE_TRACKING_BENCHMARKS.md](LIVE_FACE_TRACKING_BENCHMARKS.md).

**PE-5.3, live beauty, is not built.** Skin enhancement stays **Experimental** and is not shown live. What PE-5.2 settled for it:

- **Runtime:** the embedded LiteRT, with the XNNPACK delegate for the live segmenter. No new runtime.
- **Detection input:** a 320 px copy of the frame, searched every 125–333 ms; the multi-scale still detector does not run per frame.
- **Frequency:** optical-flow tracking on every frame (about 1–2 ms for a few faces); skin masks about every 250 ms per face.
- **Identity:** every result carries the camera stream, frame, configuration revision and model it came from.
- **Stability:** masks are carried only while recent (500 ms), the face has not moved or resized much and still looks the same; otherwise
  no mask. Showing no retouch is better than retouching the wrong place.
- **Several faces:** positions only; at most four masks, the largest faces first. No recognition, nothing stored.
- **Sharing:** one thread uses the models; Studio and composition pause it.
- **Gate:** an extra, separately switched mode above `color`, and a measured budget on the booth computer before it is offered. The contract
  PE-5.3 would use is in the PE-5.2 document.

## Roadmap status

| Phase | State |
| --- | --- |
| PE-1 colour grading | Released |
| PE-2 skin enhancement | Experimental |
| PE-3.0 stabilisation | Released; independent skin-quality acceptance not done |
| PE-3.1 Enhancement Studio | Released; desktop window checks not done |
| PE-3.2, PE-3.3 | Not done |
| PE-4 guest choice | Released; booth hardware checks not done |
| PE-5.0, PE-5.1 live colour | Implemented, tested with simulated cameras |
| PE-5.2 live facial analysis | Implemented as an experimental operator diagnostic; tested with simulated cameras and licensed clips |
| PE-5.3 live beauty | Design above only |

Also not done: Canon EOS R100 acceptance, DNP print acceptance, WebView2
touchscreen acceptance, any Intel N100 measurement, and video recording
acceptance with the updated FFmpeg.

## Known limits

- The Camera page and the video screen show the camera without a style. Recorded
  video is never styled.
- The figures in [LIVE_ENHANCEMENT_BENCHMARKS.md](LIVE_ENHANCEMENT_BENCHMARKS.md)
  stop when a frame is ready to send. The web view's decoding and painting are
  not measured.
- Frames larger than 4096 px on a side or 12.6 megapixels are not processed.
