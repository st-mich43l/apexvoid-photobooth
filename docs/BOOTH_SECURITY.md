# Booth Mode boundary

What a guest at the touchscreen can and cannot do, and what enforces it.

## What is being protected

One Windows application with one web view. An operator uses Studio; guests use
Booth Mode on the same screen. There are no user accounts and no network
service. The things a guest must not reach: other guests' photos, the media
library, settings (including the kiosk PIN and guest choice), styles and frames,
printers, cameras, analysis diagnostics (still and live), and the file system.

The attacker considered is a person at the booth with the touchscreen and
possibly a keyboard, plus anything that can make the web view call the backend.
Someone with a Windows login on the machine, or who can read its memory or disk,
is out of scope: they can read the library files directly.

## How it is enforced

`EnterBooth` switches the backend to guest access. Only `LeaveBooth` switches it
back, and it checks the kiosk PIN itself when one is set (five wrong PINs lock
it for 30 seconds). The booth screen appears only after the backend confirms,
and a reload returns to Booth because the backend remembers.

While Booth Mode is on:

**Bound methods** are refused unless listed here.

| Answered | Methods |
| --- | --- |
| The mode and the PIN | `EnterBooth`, `LeaveBooth`, `VerifyKioskPin`, `VerifyKioskPinDetailed` |
| Screen state, without folder paths | `Bootstrap`, `GetSettings`, `LibraryStatus`, `BoothReadiness`, `CameraStatus`, `ShootState`, `VideoState` |
| Choosing and shooting | `ListFrames` (switched-on frames only), `GuestEnhancementOptions`, `EnhancementPresets`, `PrepareMode` (photo only), `StartPreview`, `StopLiveView`, `StartShooting`, `StartGuestShooting`, `AcceptSelectedPhotos`, `CancelShooting`, `ResetShooting`, `RecoverShooting`, `StopRecording` |
| The shooting area | `ShootingArea` (rectangles and camera shape; no paths, no photographs). The Studio inspector's `InspectShootingArea`, `ShootingGridPreview`, `CalibrationGrid` and `SetCameraView` are refused |
| The live preview | `SetLiveLook` (only a look the operator offers, only before a session), `LivePreviewStatus` (enabled, look name, processing and fallback only: no metrics, mode, retouch counters, reasons or geometry) |
| The session on screen only | `AnimationStatus` (the GIF state; the GIF itself is `preview`/`thumb`), `SessionEnhancement`, `SetSessionLook`, `GenerateCompositionPreview`, `ConfirmComposition`, `SetSessionFrame`, `ComposeSession`, `GetMedia` (no paths or hashes), `PrintResult` (the finished picture) |

`access_test.go` enumerates the service by reflection: a new method that is
neither guarded nor listed fails the build.

`FacialAnalysisStatus` (experimental live facial analysis: counts, timings and
temporary track numbers) is not listed, so it is refused. The operator's live
status carries the requested and effective mode and the retouch counters; the
booth's `LivePreviewStatus` carries none of them (a test checks the response for
metrics, retouch, mask, face, track, reason, mode and stage fields).

- With a PIN set, switching to a substitute camera from the booth screen needs a
  correct PIN entered in the last minute, used once.
- A session that was open before Booth Mode started is never shown in it.
- Shutting the service down is not callable from the web view at all.

**Media server.** The per-run token only proves a request comes from this
application, so the mode is checked as well.

| Route | In Booth Mode |
| --- | --- |
| `/media/<id>/preview`, `/thumb` | the session on screen only, `no-store` |
| `/media/<id>/original`, `/edited`, `/basepreview` | refused |
| `/enhance/*` (Studio previews, results, analysis overlays) | refused |
| `/faces.mjpg` (camera frames with face boxes, landmarks and skin regions drawn on them) | refused |
| `/guest/*` | as before: the session on screen and its frozen looks |
| `/frame/*`, `/preview.mjpg`, `/snapshot.jpg` | allowed: sample artwork and the live camera |
| `/live.mjpg` | allowed: the live camera with the look chosen by the backend. A request cannot name a look, a session or a photo |

**Live facial analysis** runs for the operator watching `/faces.mjpg`, and for the
live skin retouch (PE-5.3) while a viewer watches `/live.mjpg` and the look includes
a retouch. `EnterBooth` ends the diagnostic streams. In Booth Mode the retouch is
shown only if the operator ticked **Allow in Booth Mode** (off by default, and
experimental); a guest who picks the Original look gets no retouch, the settings of
a session are frozen when it starts, and a fallback never rewrites the stored look.
The last viewer leaving stops the analysis and clears its state. Positions and skin regions exist in memory only: they are not written
to the database, the log or the media library, are forgotten when the stream
ends or the camera restarts, and track numbers start again from 1. No one is
recognised or matched across sessions. See
[PE5_2_LIVE_FACIAL_ANALYSIS.md](PE5_2_LIVE_FACIAL_ANALYSIS.md).

**The window.** Shipped executables are built with Wails' `production` tag,
which turns WebView2 developer tools off, and the browser context menu is
disabled. Builds up to and including 0.4.0 were not built this way: right-click
or long-press could open developer tools.

## What this does not cover

- **No PIN, no lock.** Without a kiosk PIN anyone can leave Booth Mode.
- **Restarting the application starts in Studio.** Closing the window
  (Alt+F4) is not blocked. A public booth needs Windows to be locked down too
  (a restricted account or assigned access, no keyboard in reach).
- **Wails runtime functions** (window control, dialogs, clipboard, opening a
  URL) are not part of the application service and are not restricted. Using
  them needs script running inside the web view, which the product build gives
  no way to type.
- **Studio is unrestricted.** The boundary protects Booth Mode, not Studio from
  whoever is using it.
- The real window has not been checked for this: see
  [HARDWARE_TESTS.md section L](HARDWARE_TESTS.md#l-booth-mode-boundary-real-desktop-window).
