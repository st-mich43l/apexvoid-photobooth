# GIF-1: the boomerang GIF (0.8.0)

After a photo session the guest can also get a short, endlessly looping GIF of the moment before a photo, in the look the guest
chose. It is **off by default**, needs **no extra step from the guest**, and can never delay, change or lose a photo, a frame or a print.

**Status: tested with the simulated camera, a local FFmpeg and hosted Windows runners only. Nobody has made a GIF with a real
Canon camera, a webcam or on the booth computer, and nobody has looked at one on a real screen.** The rows to run are in
[HARDWARE_TESTS.md](HARDWARE_TESTS.md), section Q (all UNVERIFIED).

## What the guest sees

* The finished picture stays the main thing on the "All done" screen. When the GIF is ready it appears below or beside the text
  (portrait and landscape) as a small card. While it is being made there is one quiet line, "Making your GIF…".
* If anything goes wrong the guest sees **nothing**: no error, no empty box. The reason is written to the log.
* With the system setting *reduce motion* (`prefers-reduced-motion`) the card shows the still picture with a play button; the
  GIF only moves when the guest taps it.
* Finish, Home and the next session never wait for the GIF. If the guest leaves early the GIF is still saved to the session.
* Nothing is shared, uploaded or sent: no QR code, no network call. The GIF is a file in the session (see *Storage*).

## What the operator sees

* **Studio → Prepare Booth → Quick settings → Boomerang GIF after each session** (`animation.enabled`, default off), with a plain
  explanation. It is disabled, with the reason, when FFmpeg cannot be found (the same FFmpeg the app uses for webcams and video;
  the release build has one built in). Photos and prints are not affected either way.
* **Diagnostics** has a *GIF encoder* line: whether this FFmpeg has the `gif` encoder and the `palettegen` and `paletteuse`
  filters. A missing piece is information, never a problem for photos.
* **Gallery**: each session shows its GIF in a GIFs group with a thumbnail; the viewer plays it and offers *Export original*,
  *Show in folder* and *Delete*. There is **no print button, no editor and no "change frame"** for a GIF.

## How it is made

| Topic | Behaviour |
|---|---|
| Source | The camera's live-view frames from the last 1.6 s of each countdown. Not the still photographs. |
| Which clip | The clip of the photo the guest selected first. If it is unusable (fewer than 8 frames), the next selected photo's clip. |
| Frames | Up to 20 frames, 80 ms apart, resampled by timestamp. Played forward then backward without repeating either end frame: 38 frames, about 3 s, looping forever. |
| Gaps | A gap of more than 250 ms, or a new camera stream (reconnect), cuts the clip; the longest unbroken run is used. Frames are never repeated across a gap and never invented. |
| Too few | Fewer than 8 usable frames: no GIF for that clip. A 0-second countdown records nothing. |
| Size | Short side at most 480 px, never enlarged. If the GIF is over 5 MB it is encoded once more at 360 px and that one is kept. |
| Look | The session's **final** frozen look, colour part only. No skin retouch and no film grain. A look changed during review or by a new design is used. |
| Mirror | Not mirrored. The preview mirror setting is for the display only, as for photos. |
| Colour | Done in Go with the same colour transform the photos use; FFmpeg only builds the palette (`palettegen`, `paletteuse`) and writes the GIF. |
| Encoder | One job at a time, one encoder thread, below-normal priority on Windows, 20 s limit. No temporary file: raw frames are piped in and the GIF is read from the pipe. |

### When the GIF starts

Only after the session is COMPLETED and the finished picture is saved. The recorder and the encoder never touch the capture
state machine: the app follows the engine's snapshots (state changes) and its "photo stored" hook, and holds no capture or
camera lock. A new design after completion does not make a second GIF; the store refuses a second GIF for a session.

### What is recorded and when

* The recorder runs only in COUNTDOWN, only with the setting on, and reads the **camera manager**, not the live-preview engine,
  so it sees frames exactly as the camera made them. Frames older than the current stream (`StreamSince`) are discarded.
* It freezes the clip when capture starts, and binds it to the photo's media ID when the photo is saved.
  A successful retake replaces that slot's clip; a failed retake keeps the old one. A camera lost mid-shot repeats the same slot's
  countdown, which starts a new recording for that slot.
* The guest's photo choice renumbers the slots; clips are therefore kept by photo ID, not by slot.

## Limits and what is never done

* **Memory:** raw frames are held in memory only, in a ring that keeps the last 1.85 s of a countdown. The recorder keeps at most
  **48 MB** per session; a clip that would pass the cap is skipped and logged, never waited for. Memory is freed when the GIF is
  done, cancelled, reset, failed or the app closes.
* **Privacy:** raw live-view frames **never reach the disk**. Only the finished GIF and its JPEG thumbnail are saved, as part of
  the session, like the photos.
* **With the setting off** no recorder runs, no memory is used and the guest's behaviour is the same as before. The photos and
  the finished picture are byte for byte the same with it on or off for the same inputs (a test checks this).
* **FFmpeg missing, killed, stalled or non-GIF output, a full disk, camera loss, cancel at every state and shutdown:** the GIF
  is skipped or stopped; photos, frames and prints are never lost and the next session never waits. No FFmpeg process or
  temporary file is left behind.

## Storage

* Media kind `animation`; file `exports/GIF_<id>.gif`; JPEG thumbnail; width, height, `duration_ms`, SHA-256, `simulated`.
* Written atomically (temporary file, fsync, rename); the database row is added only when the file is complete.
* No database migration: `kind` is free text. Trash, restore, empty trash, library move, Verify (including the deep checksum)
  and the session ZIP (folder `animations/`) handle it.
* `Verify` does not recover a GIF file that has no row (for example after a crash between the file and the row); such an orphan
  stays in `exports/`.

## What a new media kind touches (the decisions)

| Place | Decision |
|---|---|
| `printSource` (print) | Refuses a GIF: "A GIF cannot be printed." |
| `PrintResult` for guests | Only the finished strip; a GIF is refused. |
| `ExportSession` (ZIP) | Own `animations/` folder, not the composition folder. |
| `groupSessionMedia` (gallery) | Own `animations` group; never a photo, never a composition. |
| `SaveEdits` | Refuses a GIF: "a GIF cannot be edited". |
| Session cover (gallery thumbnail) | A GIF is the cover only if the session has nothing else. |
| `Verify` | Checks the checksum of a GIF as it does for photos. |
| Enhancement source, frame, compose | Photos only (`Kind == "photo"`); a GIF is never a source. |
| Library counts (`LibrarySummary`) | Photos and videos only; GIFs are not counted (not extended on purpose). |
| Booth guest access | May fetch only `preview` and `thumb`, only of media in the session on screen (unchanged). The GIF is served as `preview`. `original`, `edited` and `basepreview` are refused, and so is a GIF of another session. |
| `AnimationStatus(sessionId)` | Allowed in Booth Mode for the session on screen only. `AnimationSupport()` is operator-only. |

## How it was tested

* Unit and integration tests (`go test ./internal/...`, race detector on `internal/animation`): clip choice, resampling, forward
  and backward order, gaps, short countdowns, retakes, reconnects, the memory cap, the final look, each media-kind branch above,
  guest access to another session's GIF, late events, FFmpeg that fails, stalls or writes something that is not a GIF, a full
  disk, shutdown during an encode, and 30 simulated sessions in a row (goroutines and heap return to the starting level).
* The finished GIF is decoded in tests: frame count, 80 ms delays, endless loop, size.
* Front end: typecheck, tests (both languages, reduced motion, late events) and build.
* **Windows CI** runs the encoder against the FFmpeg built into the release executable and the whole path with the simulated
  camera, and writes encode time, GIF size, the Go heap high-water mark and the live-view frame rate before, during and after to
  the job summary. Those numbers describe a hosted CI runner and a simulated camera. **They are not booth evidence.** The
  numbers of the latest run are in the pull request.
* Measured on the author's Linux machine only (not CI, not the booth computer): 20 frames of 1280×960 become a 640×480 GIF of
  about 1.2 MB in about 2.8 s, of which FFmpeg is about 1.9 s.

## Not verified

* Real Canon EOS and webcam live view before the shutter (does live view stop well before the shutter? see Q-rows).
* The booth computer (Intel N100): time to encode, effect on the live preview of the next guest, memory.
* How the GIF looks on the real display, and whether guests understand the card.
* Real memory use of the FFmpeg process (the CI figure counts the Go heap only).

## Not in this change

QR codes or any sharing, upload or network call; MP4; stickers, text or frames on the GIF; live skin retouch in the GIF; a
separate boomerang mode; any change to the live preview, retouch or tracker.
