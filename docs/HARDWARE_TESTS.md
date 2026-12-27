# Hardware acceptance tests (require a Windows PC + camera)

CI cannot run these. Record the result of each step in the table at the bottom. Until a step is ticked by a
person with the hardware, treat it as **unverified**.

Prerequisites: Windows 10/11 x64, Canon EOS R50 + USB cable, Canon EDSDK x64 DLLs in place (docs/CAMERAS.md),
EOS Utility closed. Download the `ApexVoidPhotobooth-windows-x64` artifact from the CI run and unzip it.

## A. Canon EOS R50 via EDSDK (Phase C acceptance)
Run the automated script first, then the manual rows it cannot cover. **Nothing below has been run on real hardware
by the project: every result is UNVERIFIED until a person records it in the table at the end.**

```powershell
Start-Process -Wait .\ApexVoidPhotobooth.exe -ArgumentList '--canon-validate','C:\temp\canon.json','--interactive'
```
It uses a throw-away library (your media is not touched), prints one line per scenario and writes the JSON report and
the evidence files (live-view frames, the first photo, the strip). `PASS` = the automated criterion held;
`UNVERIFIED` = not run or needs a person; scenarios marked *review* still need you to look at the evidence.

| # | Scenario | How it is checked | Result |
|---|---|---|---|
| 1 | Camera detected | script step 1 (SDK folder check, then discovery); Studio → Camera → *Canon camera setup* | UNVERIFIED |
| 2 | Camera connected | step 2 | UNVERIFIED |
| 3 | Live view shows the physical camera feed | step 3 counts frames and saves two; **review** the image | UNVERIFIED |
| 4 | Shutter command captures an actual photograph | step 4; **review**: shutter sound, scene visible | UNVERIFIED |
| 5 | Full-resolution JPEG transfers | step 5: decodes, ≥ 1920 px long edge, written byte-identical; compare with the camera's JPEG size (R50 L = 6000×4000) | UNVERIFIED |
| 6 | EXIF and dimensions preserved | step 6 finds the Canon EXIF block in the original; compare with the card copy | UNVERIFIED |
| 7 | Four-photo session completes | step 7: 4 distinct originals (no late transfer attached to the wrong slot) | UNVERIFIED |
| 8 | One photo can be retaken | step 8: only slot 2 changes | UNVERIFIED |
| 9 | Strip produced with the selected frame | step 9; **review** `strip.jpg` | UNVERIFIED |
| 10 | USB disconnect and reconnect recover | step 10 (`--interactive`: unplug, replug); also unplug *during the countdown* of a session — the session must wait, then continue with the same frame and photos | UNVERIFIED |
| 11 | Closing ApexVoid releases the camera for EOS Utility | step 11 (`--interactive`: start EOS Utility, answer y/n) | UNVERIFIED |
| 12 | Repeated sessions: no leak, camera never busy | step 12 (`--sessions N`): goroutines and OS handle count stay flat | UNVERIFIED |

Manual rows (not in the script):
| # | Step | Expected | Result |
|---|---|---|---|
| A0 | Run `EDSDK_HEADERS=<Canon Header folder> go test ./internal/camera/edsdk -run Headers -v`; confirm the SDK release notes list the R50. | No constant mismatch; R50 listed. | UNVERIFIED |
| A1 | Open EOS Utility first, then connect in the app. | Error `device_busy` naming EOS Utility, with an action (the setup panel says "busy"). | UNVERIFIED |
| A2 | Remove `EdsImage.dll`, restart; then use the 32-bit DLL. | Setup panel says *incomplete* / *wrong architecture* with the action; webcams still work. | UNVERIFIED |
| A3 | Set image quality to RAW only. | Capture reports "only a RAW file"; RAW+JPEG works and the JPEG is used. | UNVERIFIED |
| A4 | Take 20 shots quickly (retakes included); watch for a wrong or repeated image. | Every slot holds the photo taken for it. | UNVERIFIED |
| A5 | Settings → *Mirror the live preview*. | Preview mirrored; the saved photo and strip are not. | UNVERIFIED |
| A6 | (Investigation, not implemented) Movie start/stop and movie transfer through EDSDK. | Document the finding; capability stays unverified. | UNVERIFIED |

## B. R50 (or webcam) via UVC
| # | Step | Expected |
|---|---|---|
| B1 | Set R50 USB mode to streaming; place `ffmpeg.exe` beside the app. Camera → Refresh. | Device listed under `uvc`. |
| B2 | Connect + live view. | Smooth preview; Video page lists modes and microphones. |
| B3 | Record 20 s with a microphone, stop. | MP4 in gallery, plays with sound; lip-sync correct (clap test); duration ≈ 20 s. |
| B4 | Record, unplug USB mid-recording. | Recording saved as **partial**, playable. |
| B5 | Kill the app process during recording; restart. | Recording recovered as partial. |

## B2. Windows webcam (first real-device test — no Canon needed)
Run `ApexVoidPhotobooth.exe --probe-cameras report.json` from PowerShell first (`Start-Process -Wait`), then the UI steps.
| # | Step | Expected |
|---|---|---|
| W1 | Camera → Refresh with the integrated and an external webcam. | Both listed with backend, kind, USB id; resolutions listed when FFmpeg is present; listed (with an FFmpeg note) when it is not. |
| W2 | Connect each in turn; Start preview; change resolution/fps. | Preview runs; switching releases the previous camera (the camera LED of the old one turns off); mode applies. |
| W3 | Photo → 1 shot. | JPEG in `<Documents>\apexvoid-studio\sessions\<id>\originals`; gallery says "UVC frame grab W×H"; never "original". |
| W4 | Video → choose a microphone, record 20 s, clap once. | MP4 with sound; A/V in sync; plays in the gallery. |
| W5 | Pull the USB cable during preview, replug after 5 s. | Banner "reconnecting"; preview resumes on the same source. |
| W6 | Same during a recording. | Partial recording saved and playable. |
| W7 | Set a different Photo and Video camera; restart the app. | Preferences restored; a missing one produces a note and a confirmation, never a silent switch. |
| W8 | Plug a Canon R50 in streaming mode while the SDK source exists. | UVC entry marked duplicate, not connectable. |
| W9 | Close the app during preview/recording. | LEDs off; no `ffmpeg.exe` left in Task Manager. |
| W10 | `--probe-cameras` report. | `liveView`, `still`, `video` steps `ok:true`, `releasedCleanly:true`; any `attempted:false` stays unverified. |

## C. Booth Mode (must be run in the real Wails/WebView2 window — CI only tests the logic with jsdom)
| # | Step | Expected |
|---|---|---|
| C1 | Studio → Open Booth Mode. | Window goes fullscreen; **Exit Booth** visible top-right. |
| C2 | Click Exit Booth → "Stay in Booth". | Dialog closes, still fullscreen. |
| C3 | Press Esc. Press Esc again. | Dialog opens; second Esc closes it. |
| C4 | Hold the top-left corner 3 s (mouse and touch). | Same dialog (not a direct exit). |
| C5 | Exit Booth → "Exit Booth". | Normal desktop window restored (not fullscreen, title bar back); repeat enter/exit 10×. |
| C6 | Repeat C5 from the Photo screen mid-countdown, in REVIEW, and after unplugging the camera (error). | Exits; photos already taken are in the gallery; camera not left busy. |
| C7 | Repeat from the Video screen while recording. | Dialog says the recording will be stopped and saved; after exit the MP4 plays in the gallery. |
| C8 | Set a PIN (Settings), open Booth, exit with a wrong then the right PIN; 5 wrong PINs. | Wrong PIN refused; lock for 30 s after 5; right PIN exits. |
| C9 | Portrait and landscape touchscreen: Photo and Video flows, targets large enough. | OK. |

## C2. Documents library (Windows)
| # | Step | Expected |
|---|---|---|
| L1 | Fresh machine/user: start the app, shoot (simulated or real). | Files appear under `<Documents>\apexvoid-studio` (check the real Documents path, incl. OneDrive-redirected). |
| L2 | Settings → Media library. | Shows that path; **Open Library Folder** opens Explorer there. |
| L3 | Upgrade test: place a Phase-1 library in `%LOCALAPPDATA%\ApexVoidPhotobooth`, start the new build. | Existing media visible; migration prompt appears; nothing copied yet. |
| L4 | Accept the copy; watch progress; restart. | New library has all media, plays videos; old folder untouched with `MIGRATED_TO.txt`; capturing paused until restart. |
| L5 | Kill the app mid-copy; restart and accept again. | Resumes; no duplicates; verified. |
| L6 | User name with non-ASCII characters; Documents on OneDrive; read-only Documents. | Works / clear warning + fallback. |

## D. Printing (Windows; physical output must be judged by a person)
Prepare: install the printer driver, set the paper in the printer, Printer page → Refresh.
| # | Step | Expected |
|---|---|---|
| D1 | Printer page. | Installed printers listed with ready/offline/error, the Windows default marked; paper sizes of the selected printer listed. |
| D2 | Switch the printer off / unplug it / set "Use printer offline". | Shown as offline with an explanation; Print disabled. |
| D3 | Test print on 4×6. Measure the grid with a ruler. | Grid squares are 10 mm ±0.5; the 25 mm corner squares are complete unless the printer has an unprintable border (then the cut matches the border shown in the preview). |
| D4 | Print a 4-photo strip as **2×6 on 4×6** (fit) and as **two strips on 4×6**. | Correct size (2×6 in = 50.8×152.4 mm), centred, nothing cut off; the 2-up sheet cuts into two identical strips. |
| D5 | Print a single edited photo (rotate/brightness) on 4×6 and 5×7, fit and fill. | The **edited** picture is printed (not the original); orientation correct; "fill" crops as the preview showed. |
| D6 | Click Print twice quickly; click Print, wait 5 s, click again. | One job; the second says "identical print was just submitted"; Reprint needs confirmation. |
| D7 | Watch the queue while printing; pull the paper tray / unplug mid-job. | queued → printing → "Left the queue" (or **failed** with the reason, e.g. out of paper). |
| D8 | Close the app while a job is printing, reopen. | The job is tracked again (or "unknown" with instructions); history is still there. |
Record the printer model, driver, paper and result in the table below; any step not run stays **unverified**.

## Results
| Step | Date | Tester | Camera/firmware/SDK | Pass/Fail | Notes |
|---|---|---|---|---|---|


## Frames (Phase 3) — to be done on the real Windows machine

| # | Step | Expected | Result |
|---|---|---|---|
| F1 | Booth → Photo | Frame selection appears **before** the camera starts (no live view, no shutter sound) | ☐ |
| F2 | Pick a 4-photo Korean frame, choose a colour, Continue | Camera prepares, live view shows with the frame thumbnail beside it, button says "4 photos" | ☐ |
| F3 | Shoot four real photos, retake one, accept | Strip is composed in the chosen frame; file is under `Documents\apexvoid-studio\sessions\<id>\exports` | ☐ |
| F4 | On the review/result screen choose *Change design* with a different 4-photo frame | New design appears without retaking; earlier image stays in the Gallery | ☐ |
| F5 | Choose a 3-photo frame after taking 4 | The app explains and offers "Use the first 3 photos" — it never switches silently | ☐ |
| F6 | Studio → Frames → Create frame, import a transparent PNG overlay (600×1800), move the 4 photo slots, Save, enable | Frame appears in Booth; overlay sits over the photos, transparent windows show them | ☐ |
| F7 | Print the strip on a 4×6 printer (Printer page / Booth *Print*) | Preview shows two strips on a 4×6 sheet; the paper has two identical strips, cuttable in half, correct size and margins | ☐ |
| F8 | Edit then delete the frame used for a finished session, reprint | The reprint is identical to the first print | ☐ |
| F9 | Touch the builder with a finger (drag a slot, resize with a handle) | Works; note any problem | ☐ |
| F10 | Settings → Print resolution 600 dpi, shoot, print the strip on the real printer (driver set to its highest quality) | File is 1200×3600 px; paper is 2×6 in with sharp detail; compare with a 300 dpi print | ☐ |
| F11 | Studio → Frames → *Import PNG as frame…* with your real frame PNG | Builder opens with a photo slot under each transparent window and a note saying how many were found; Save, offer, shoot: photos appear exactly in the windows | ☐ |


## G. UX-1 — session safety and readiness (run in the real WebView2 window on the booth machine)
Automated tests cover the logic with jsdom and the simulated camera. These rows need the real window, touch and a camera.
Every row is **UNVERIFIED** until a person fills it in.

| # | Step | Expected | Result |
|---|---|---|---|
| G1 | Booth → Take photos → frame → Continue, then do **not touch** the screen for 3 minutes in each state: live preview *after* the first shot starts, during the countdown, in review | The session is never reset. Review stays until the guest acts. | ☐ |
| G2 | Same, but stop before the first shot (live preview only) | After 90 s the booth returns to Welcome and the camera light goes off | ☐ |
| G3 | Finish a session, leave the result screen for 2 minutes | Returns to Welcome by itself; the strip is in the gallery | ☐ |
| G4 | Tap **Home** during the countdown and in review | A dialog explains the effect; "Keep going" changes nothing; "Leave" returns to Welcome and the originals are in the gallery | ☐ |
| G5 | Tap **Home** repeatedly while a photo is being taken | Nothing happens until the photo is saved; no half photo | ☐ |
| G6 | Operator **Exit** (button, Esc, corner hold, with and without PIN) during the countdown, the shot and review | Waits for the shot, closes the session, restores the window; photos taken are in the gallery | ☐ |
| G7 | Tap **Finish** 5× quickly, then **Take photos** immediately, 10 times in a row | One reset each time; "One moment…" appears briefly at most; never a stuck screen; the camera opens every time | ☐ |
| G8 | Pull the camera USB cable *before* tapping Take photos | Welcome says the booth is not ready (calm text, no technical words); Studio Dashboard says Setup required / Reconnecting and what to do | ☐ |
| G9 | Pull the cable *during* the countdown, then during review, then replug | Calm "Reconnecting…" card; photos are kept; the shot is repeated after reconnection (see CAMERAS.md); Retake/Start disabled meanwhile | ☐ |
| G10 | Make the media folder unwritable (read-only) or nearly full | Welcome blocks guests; Dashboard names the folder and the fix; nothing is lost | ☐ |
| G11 | Select a printer, then switch it off / remove it | Dashboard shows a warning within ~10 s; Booth still takes digital photos; guests see no printer error | ☐ |
| G12 | Set a preferred photo camera, unplug it, plug a different camera | Dashboard says the preferred camera is missing; Booth does not silently use the other one | ☐ |
| G13 | Portrait and landscape kiosk displays, 100 %, 125 %, 150 % and 200 % Windows scaling, touch only | Primary buttons ≥ 56×56 CSS px and comfortable; nothing overlaps or clips; **Open Booth Mode** reachable in Studio in both orientations; countdown number readable from 1.5 m | ☐ |
| G14 | Tab through a dialog with a keyboard; press Escape | Focus stays inside; Escape closes only that dialog; focus returns to the opener | ☐ |
| G15 | Change a setting on Settings, then (before saving) choose a camera or preselect a frame on another page, then Save | The camera/frame choice is still there afterwards | ☐ |

## Language acceptance

Repeat the desktop and kiosk flows above in English and Vietnamese, switching the operator language with unsaved settings and selecting the guest language separately. Confirm language persistence after restart, reset between guests, keyboard/touch operation, unclipped Vietnamese diacritics and labels, and all three resolutions and scaling levels. Record actual results on the target machine; these scenarios remain UNVERIFIED until performed on physical hardware. The existing software-printer CI result is not evidence of physical paper delivery.


## H. BOOTH-01 — capture guide and photo choice (Canon EOS R100 and a webcam; real WebView2 window)

Status of every row: **UNVERIFIED** until a person runs it on the booth machine and writes the result here. The software
side (geometry against the Go compositor, selection rules, backend acceptance) is tested in CI; nothing below has been run
on a physical camera by the project. The guide and field-of-view checks that were H1–H4 and H10 are now in section O. Background and the calibration method: [BOOTH_CAPTURE_GEOMETRY.md](BOOTH_CAPTURE_GEOMETRY.md).

| # | Step | Expected | Result |
|---|------|----------|--------|
| H5 | Review: 8 photos on screen (4×2 landscape, 2×4 portrait), none selected, Continue disabled | As described | UNVERIFIED |
| H6 | Select 2, 4, 1, 7 (2×6) then Continue | The strip's windows hold photos 2, 4, 1, 7 in that order; unselected originals are not left in the library | UNVERIFIED |
| H7 | Double-tap a photo; double-tap Continue | One tap's effect only; one strip | UNVERIFIED |
| H8 | Unplug the camera between photos 4 and 5, replug | Calm reconnect, the shot repeats, 8 candidates at the end | UNVERIFIED |
| H9 | Touchscreen at 100 %, 125 % and 150 % scaling, English and Vietnamese | Tiles are comfortable to tap, nothing clipped, no horizontal scroll | UNVERIFIED |


## I. PE-3.0 Canon EOS R100 and DNP booth acceptance

Status of every row: **UNVERIFIED**. PE-3.0 changed software only and was tested with a mock camera, a fake printer and
public photographs. Nothing below has been run on a physical Canon R100 or a DNP printer by the project; do not record
hardware acceptance until a person has done it and written the result here. Software coverage and findings:
[PE3_0_STABILIZATION.md](PE3_0_STABILIZATION.md). Run in the real WebView2 window on the booth machine.

Record: machine, Windows version, camera firmware, DNP model and driver, paper, app version, who ran it, date.

| # | Step | Expected | Result |
|---|------|----------|--------|
| I1 | Booth, frame chosen, preview live. Cover the lens or freeze the view, then tap **Try again** beside Start | Preview stops and restarts; Start works afterwards; the button is disabled during a capture sequence and while reconnecting | UNVERIFIED |
| I2 | Unplug the R100 between photos 4 and 5, replug | Calm reconnect, the shot repeats, eight candidates at the end, no duplicate | UNVERIFIED |
| I3 | Review screen with eight candidates, landscape and portrait display | All eight thumbnails load promptly (no long "Loading…"); a deliberately unreadable thumbnail shows Retry for that tile only | UNVERIFIED |
| I4 | Select and unselect photos, reach the required count, try to select one more | Pick order shown; the extra tap is refused with the "already chose N" message | UNVERIFIED |
| I5 | 2×6 strip, DNP loaded with 4×6, two-up on / auto / off | Strip is the right size, centred, nothing cut; two-up gives two identical strips | UNVERIFIED |
| I6 | 4×6 sheet frame with the saved paper set to 2×6 (a stale setting) | Prints on 4×6 without the guest touching a setting | UNVERIFIED |
| I7 | Switch the DNP off or open it, then tap Print | Clear "printer needs attention" message that does **not** say a job may be printing; no job is left silently queued | UNVERIFIED |
| I8 | Pull the USB cable while a job is spooling | Message says the status is unknown and tells the guest to ask the operator; the button stays locked; Windows queue is checked by the operator before any reprint | UNVERIFIED |
| I9 | Tap Print twice quickly; tap again after the job completes | One job; the second guest action does not print and refers to the operator | UNVERIFIED |
| I10 | Beauty **Natural**, **Soft** and **Studio** on a real guest photo, printed | Compare with beauty off on the same photo, on paper: eyes, lashes, brows, lips, teeth, beard and glasses frames intact; no visible halo or flat patch; skin looks like the same person | UNVERIFIED |
| I11 | Beauty on a two- or three-person group, printed | Every face retouched consistently; nobody missed or smeared | UNVERIFIED |
| I12 | Time a full session on the booth machine: shutter to finished strip with beauty on, and the Studio preview slider feel | Write the numbers in the PE-3.0 benchmark table; compare with the targets, do not assume the development-PC figures hold | UNVERIFIED |

## J. PE-4 guest choice acceptance

Status of every row: **UNVERIFIED**. PE-4 was tested with simulated and fixture cameras, a fake printer and a headless
browser; none of it has run on booth hardware. Use the portable executable in the real WebView2 window. Setup:
[GUEST_ENHANCEMENT.md](GUEST_ENHANCEMENT.md).

Record: machine, Windows version and display scaling, camera and firmware, printer and driver, paper, app version, who
ran it, date.

| # | Step | Expected | Result |
|---|------|----------|--------|
| J1 | Start the portable exe with an existing library and settings; open Booth | Starts; guest choice is off; the booth behaves as before | UNVERIFIED |
| J2 | Turn guest choice on with four looks including a skin profile; import a consented sample portrait | Cards show the portrait with each look; skin looks differ visibly from Original | UNVERIFIED |
| J3 | Canon R100: choose a look, take 8 shots | Countdown and capture feel as without guest choice; all 8 candidates show the look | UNVERIFIED |
| J4 | Same with a webcam | Same | UNVERIFIED |
| J5 | Flexible mode: change the look on the photo screen and on the final preview | Thumbnails and preview update; chosen photos and their order stay | UNVERIFIED |
| J6 | Confirm, then print a 2×6 strip and a 4×6 sheet on the DNP | The print matches the approved screen picture in content, crop and colour (allowing for the printer's own colour) | UNVERIFIED |
| J7 | Compare skin profiles on paper for a real guest and a group | Natural-looking; features intact; same on every face | UNVERIFIED |
| J8 | Two guests back to back; tap Home during review for the first | The second guest never sees the first one's photos, thumbnails or preview | UNVERIFIED |
| J9 | Landscape and portrait touchscreen at 100 %, 125 % and 150 % scaling | Large touch targets, nothing overlapped or clipped | UNVERIFIED |
| J10 | Time a full session on the booth machine (N100 class if that is the target) | Record new-thumbnail and final-preview times against the targets in ENHANCEMENT_BENCHMARKS.md | UNVERIFIED |

## K. PE-3.1 Enhancement Studio (real desktop window)

Status of every row: **UNVERIFIED**. The studio was tested with automated tests and in a headless browser against the
real Go service. It has not been opened by the project in the Wails/WebView2 window, on a touchscreen or on the booth
machine.

Record: machine, Windows version, display size and scaling, app version, who ran it, date.

| # | Step | Expected | Result |
|---|------|----------|--------|
| K1 | Studio → **Enhance**, and Prepare Booth → **Open Enhancement Studio** | The workspace opens on the latest photo | UNVERIFIED |
| K2 | Take a new photo elsewhere, come back without choosing | Nothing changes until **Latest photo** is pressed | UNVERIFIED |
| K3 | Split divider, pinch zoom and drag on the touchscreen | Smooth, both sides stay aligned, the page does not scroll | UNVERIFIED |
| K4 | **Face detail** and **1:1** on a group photo | Each face is framed; 1:1 says "Full resolution" and is sharp | UNVERIFIED |
| K5 | Drag the intensity and smoothing sliders on the booth machine | The preview follows; note the felt delay | UNVERIFIED |
| K6 | **Apply to Booth**, then run a guest session and print | The print matches the studio's After | UNVERIFIED |
| K7 | Change something, then press another page and **Open Booth Mode** | Asked to stay, discard or apply | UNVERIFIED |
| K8 | Landscape and portrait, 100 %, 125 % and 150 % scaling, English and Vietnamese | Nothing clipped, no horizontal scroll, Apply always reachable | UNVERIFIED |
| K9 | Live view or Booth running while the studio renders at full resolution | The camera preview does not stall | UNVERIFIED |

## L. Booth Mode boundary (real desktop window)

Needs the shipped (`production`) executable on the booth machine with a kiosk PIN set. None of this has been run.

| # | Check | Pass when |
|---|---|---|
| L1 | Right-click, and long-press on the touchscreen, anywhere in Booth and Studio | no browser menu appears |
| L2 | F12, Ctrl+Shift+I, Ctrl+R, F5, Ctrl+O in Booth | nothing happens |
| L3 | Copy and paste in a Studio text field (Ctrl+C, Ctrl+V) | still works |
| L4 | Enter Booth, take a session, print, finish, start another | no refusal message appears; the second guest sees nothing of the first |
| L5 | Exit with a wrong PIN, then the right one | wrong stays in Booth; right opens Studio with Gallery, Settings and Camera working |
| L6 | Unplug the preferred camera, start in Booth, approve the substitute with the PIN | switches and shoots |

## M. PE-5 live colour preview (real camera and desktop window)

Status of every row: **UNVERIFIED**. The live preview was tested with simulated cameras and a headless browser only. Use
the portable executable on the booth machine. Setup: [PE5_LIVE_ENHANCEMENT.md](PE5_LIVE_ENHANCEMENT.md).

Record: machine and CPU, Windows version, display size and scaling, camera, firmware and connection, app version, who ran
it, date.

| # | Step | Expected | Result |
|---|------|----------|--------|
| M1 | Fresh settings, open Booth | Live preview is off; the booth behaves as before | UNVERIFIED |
| M2 | Canon R100: switch it on with a strong style, compare in Studio | The styled picture follows the camera without visible lag; note the felt delay | UNVERIFIED |
| M3 | Same with a webcam at 720p and 1080p | Same | UNVERIFIED |
| M4 | Open Diagnostics for ten minutes on the booth machine | Record fps, processing p95, level, fallbacks, CPU and memory; target 720p at 24 fps, p95 under 100 ms | UNVERIFIED |
| M5 | Guest session with guest choice: pick a look and shoot 8 photos | The picked look is on screen through the countdown; capture is as fast as with the preview off | UNVERIFIED |
| M6 | Compare the live picture, the review picture and the print | Same style; note differences in exposure, white balance, framing and flash | UNVERIFIED |
| M7 | Unplug and replug the camera during preview and during a countdown | The preview recovers; no old picture appears | UNVERIFIED |
| M8 | Mirrored preview, capture guide, portrait and landscape touchscreen, English and Vietnamese | Guides and countdown line up with the picture; nothing clipped | UNVERIFIED |
| M9 | Run the booth for two hours | No growing delay or memory, no stuck picture | UNVERIFIED |
| M10 | Record a video with the preview on | The file has no style and no dropped frames beyond what it has with the preview off | UNVERIFIED |


## N. PE-5.2 experimental facial analysis (real camera and desktop window)

Status of every row: **UNVERIFIED**. The analysis was tested with licensed video clips, animated photographs and
simulated cameras only. Use the portable executable on the booth machine, in Studio: **Live preview → Experimental facial
analysis → Analyse faces now**. Setup: [PE5_2_LIVE_FACIAL_ANALYSIS.md](PE5_2_LIVE_FACIAL_ANALYSIS.md). Ask the people
in front of the camera first, and do not keep screenshots of their faces without their consent.

Record: machine and CPU, camera and connection, lens and distance, lighting, app version, who ran it, date.

| # | Step | Expected | Result |
|---|------|----------|--------|
| N1 | One person at booth distance, standing still for a minute | One box, one skin region on the face; eyes, brows and lips stay clear when **Protected features** is on; note visible shaking | UNVERIFIED |
| N2 | The same person moving the head slowly, then quickly | The region stays on the face or disappears; it is never left behind on the background | UNVERIFIED |
| N3 | Step towards the camera, step back, walk out and back in | The region follows the size; after leaving, nothing remains; it returns within about a second | UNVERIFIED |
| N4 | Two people, then four to six, changing places in front of each other | Each region stays on one face; while faces overlap there is no region; note any swap | UNVERIFIED |
| N5 | Hand or prop in front of the face | No region on the hand or prop; note how often one appears | UNVERIFIED |
| N6 | Glasses, facial hair, and a range of skin tones, with consent | Record who gets no region or a poor one | UNVERIFIED |
| N7 | Dim light, strong back light, studio flash modelling lamp | Record where faces are missed | UNVERIFIED |
| N8 | Leave it on for ten minutes on the booth machine | Record the figures shown: searches and skin masks per second, tracking p95, mask age, losses; the preview keeps its frame rate | UNVERIFIED |
| N9 | With the analysis on, take a session and print | Capture is as fast as without it; the saved photograph and the print are unchanged | UNVERIFIED |
| N10 | Switch **Analyse faces now** off, then open Booth Mode | No boxes anywhere in Booth; leaving Booth, the analysis is off until switched on again | UNVERIFIED |

## O. CG-1 shooting area against the physical camera (real desktop window)

Status of every row: **UNVERIFIED**. CG-1 was tested with simulated cameras only, which prove nothing about a physical
camera's alignment. Record each row as **PASS**, **FAIL** or **UNVERIFIED**, with machine, Windows version, camera model
and firmware, lens, camera aspect setting, app version, who ran it and the date. This section replaces H1–H4 and H10.

| # | Step | Expected | Result |
|---|------|----------|--------|
| O1 | For each camera (EOS R100; EOS R50 if available; a webcam): Studio → Shooting Area. Record the live size, the photograph size and the mapping shown, before and after the first photo | Sizes match the files; Canon says *not verified*, a webcam says *same stream* | UNVERIFIED |
| O2 | Fix the camera on a tripod. Fill the picture with the calibration target. With Mirror off, compare the live picture's edges with the same photograph | Same view within 1 % of the width on every edge. If not, record both and calibrate (BOOTH_CAPTURE_GEOMETRY.md §4) | UNVERIFIED |
| O3 | For **each built-in layout** (`strip2`, `strip3`, `strip4`, `twoup4`, `sheet2`, `sheet4`, `sheet6`, `p57`, `single`): Booth, note the grid numbers on the guide's four edges, take the photos, print | The same numbers lie on the window edges in the final picture and on paper, within 1 % | UNVERIFIED |
| O4 | A custom frame with a wide window and a tall window | The guide shows only what both keep; each printed window contains the guide's content | UNVERIFIED |
| O5 | A custom frame whose windows share almost nothing | No guide, the keep-to-the-middle note, a crop warning in Studio | UNVERIFIED |
| O6 | Repeat O3 for one layout with the live view mirrored, then not mirrored | The subject is on the same side of the guide as in the finished window; saved originals are never mirrored | UNVERIFIED |
| O7 | Camera mounted in portrait: set the live picture rotation | Live picture upright; guide matches the print | UNVERIFIED |
| O8 | Canon aspect setting 16:9, then 1:1 | Either the guide still matches, or no guide is drawn and Studio says why | UNVERIFIED |
| O9 | Two sessions in a row with different frames; unplug and replug the camera during the second | Each session shows its own frame's guide; the guide is right after reconnecting | UNVERIFIED |
| O10 | Change the design after the photos are taken | The new composition is shown before approval and matches what is printed | UNVERIFIED |
| O11 | Touchscreen, landscape and portrait, 100 % and 150 % scaling, English and Vietnamese | Guide stays on the picture at every size; nothing stretched or jumping during the countdown | UNVERIFIED |
| O12 | Without restarting the app, run six Booth sessions in a row, then one Studio session | Every choose-your-photos screen loads all photos; the log shows each preview stream closed when its screen is left | UNVERIFIED |

## P. PE-5.3 experimental live skin retouch (real camera and desktop window)

Status of every row: **UNVERIFIED**. The live retouch was tested with simulated cameras, a headless browser, a laptop and
hosted Windows runners (moving licensed photographs) only. Use the portable executable on the booth machine, in Studio:
**Live preview → Mode → Skin retouch** (or **Colour and skin retouch**) with a skin profile applied. Setup:
[PE5_3_LIVE_BEAUTY.md](PE5_3_LIVE_BEAUTY.md). Ask the people in front of the camera first, and do not keep pictures of their
faces without their consent. Record each row as **PASS**, **FAIL** or **UNVERIFIED**, with machine and CPU, Windows version,
camera and firmware, lens and distance, lighting, display and scaling, app version, who ran it and the date. A step that was
not run stays **UNVERIFIED**; the simulator is not a substitute.

| # | Step | Expected | Result |
|---|------|----------|--------|
| P1 | Upgrade from a settings file written by 0.6.1 | Mode is **Colour style**; no retouch anywhere until chosen | UNVERIFIED |
| P2 | One person at booth distance, Mode **Skin retouch**, compare with **Original** (Studio's before/after) | Skin is smoother and more even, pores and lashes are not erased, no wax, no halo at the jaw, hairline or glasses; eyes, brows, lips, teeth and nostrils are untouched | UNVERIFIED |
| P3 | The same with **Colour and skin retouch** | The retouch is under the colour look, not on top of it; no colour bleed beyond the skin | UNVERIFIED |
| P4 | Move the head slowly, then quickly; tilt it; turn it to a profile; look down | The effect stays on the face or goes off; it is never left on the background or the hair | UNVERIFIED |
| P5 | Step towards the camera, back, out of the picture and in again | The effect follows the size; none remains after leaving; it comes back within about a second | UNVERIFIED |
| P6 | Two people, then three, passing in front of each other | At most two faces are retouched; each effect stays on one face; none where faces overlap; no swaps or flicker between similar faces | UNVERIFIED |
| P7 | A hand, a phone or a prop in front of the face | No smoothing on the hand or prop | UNVERIFIED |
| P8 | Glasses, facial hair, a range of skin tones and ages (with consent) | Record who gets no effect, a weak one or a bad one | UNVERIFIED |
| P9 | Dim light, strong back light, a modelling lamp | Record where the effect disappears or looks wrong | UNVERIFIED |
| P10 | Ten minutes on the booth machine: record Diagnostics → Skin retouch (stage, faces, p50 and p95, rejected and the top reasons), the preview frame rate and frame age p95, CPU and memory | Engineering targets, not claims: about 24 fps at 720p, frame age p95 under 100 ms, retouch p95 under 15 ms. Record what is true | UNVERIFIED |
| P11 | The same on the Intel N100 booth computer (not claimed by anyone until this row is run) | Record the stage the booth settles at; the colour look is kept if the retouch is given up | UNVERIFIED |
| P12 | Take a photograph with the retouch on; compare the saved file, the review picture and the print with a photograph taken with the preview off | The saved file and the print are exactly as before: live retouch never changes captured bytes | UNVERIFIED |
| P13 | Take photographs while the retouch is on, repeatedly | Capture is as fast as with the retouch off; the preview resumes afterwards | UNVERIFIED |
| P14 | Booth Mode with **Allow in Booth Mode** off, then on | Off: no retouch for guests whatever the mode; on: the guest's preview is retouched; a guest who picks **Original** gets none | UNVERIFIED |
| P15 | Change the mode in Studio during a Booth session | The session keeps the look it started with | UNVERIFIED |
| P16 | Open Diagnostics (faces) during a retouch, then close it; then enter Booth | The retouch continues when Diagnostics closes; Booth shows no boxes or counters anywhere | UNVERIFIED |
| P17 | Unplug and replug the camera, with the retouch on, during the preview and during a countdown | The preview recovers; no old frame, no old mask | UNVERIFIED |
| P18 | Six Booth sessions in a row with the retouch on, loading the photos each time | Every choose-your-photos screen loads all photos (the 0.6.1 stream fix still holds) | UNVERIFIED |
| P19 | Two hours with the retouch on | No growing delay or memory, no stuck picture; the log shows streams closed | UNVERIFIED |
| P20 | WebView2 window: touchscreen, portrait and landscape, mirrored and not, English and Vietnamese | The mode, faces and booth controls are reachable by touch and nothing is clipped; the guide and countdown line up with the picture | UNVERIFIED |
| P21 | Canon EOS R100 and a webcam, mounted in portrait and landscape | The retouch is on the face in each; geometry matches CG-1 (O) | UNVERIFIED |
| P22 | Independent look at the pictures of P2–P9 by someone who is not the developer | Written verdict. Without a favourable verdict and P10/P11, the retouch stays experimental and off for guests | UNVERIFIED |
| P23 | Turn away and back, pass a hand over the face, take a photograph, step out and in; watch the skin at the moment the retouch returns (PE-5.4) | It comes in softly within about a third of a second, with no visible step and no single-frame blink; record whether 300 ms feels too slow or too quick | UNVERIFIED |

## Q. GIF-1 boomerang GIF (real cameras, the booth computer and a real screen)

Status of every row: **UNVERIFIED**. The GIF was tested with the simulated camera, a local FFmpeg and hosted Windows runners
(encoder and timings with the FFmpeg built into the release) only. Use the portable executable. Switch on **Studio → Prepare
Booth → Quick settings → Boomerang GIF after each session**; Diagnostics → *GIF encoder* should say the encoder and the palette
filters were found. Behaviour and limits: [GIF1_BOOMERANG.md](GIF1_BOOMERANG.md). Ask the people in front of the camera first
and do not keep GIFs of their faces without consent. Record each row as **PASS**, **FAIL** or **UNVERIFIED** with machine and
CPU, Windows version, camera and firmware, app version, who ran it and the date. A step not run stays **UNVERIFIED**.

Machines: a Canon EOS camera (R50 or R100), a webcam, and the Intel N100 booth computer. Run Q1–Q12 on each camera; Q13–Q17 on
the booth computer.

| # | Step | Expected | Result |
|---|------|----------|--------|
| Q1 | Canon: a Booth session of 4 photos with the setting on, watch the "All done" screen | The picture is the main thing; "Making your GIF…" appears quietly, then a small GIF card below or beside it. Finish works at any moment, also while it says "Making" | UNVERIFIED |
| Q2 | Canon: does live view keep running until the shutter fires, in the last 1.6 s of a countdown? (the spec's stop condition) | Frames arrive up to the shutter. If live view stops well before it, tell the developer: the GIF would be short or missing | UNVERIFIED |
| Q3 | Webcam: the same session | Same as Q1; the GIF is about 3 s, smooth, plays forward then backward, loops without a jump | UNVERIFIED |
| Q4 | Pick a different photo first in the choice screen; pick the second photo only | The GIF is of the moment before the **first chosen** photo | UNVERIFIED |
| Q5 | Retake a photo (operator) and finish | The GIF belongs to the retaken photo, not the old one; a failed retake keeps the old clip | UNVERIFIED |
| Q6 | Choose a strong colour look (and "Original"); then change the design after the result screen | The GIF has the final look's colour. No skin retouch, no grain, not mirrored even if the preview is mirrored. No second GIF after a new design | UNVERIFIED |
| Q7 | Reduce motion in Windows (Settings → Accessibility → Visual effects → Animation effects off); finish a session | A still picture with a play button; the GIF moves only after a tap | UNVERIFIED |
| Q8 | Portrait and landscape screens | The card fits, never covers the picture, buttons or the Finish button | UNVERIFIED |
| Q9 | Unplug and replug the camera during a countdown | The photo is taken; the GIF is made from the frames after the reconnect or is missing; nothing hangs, no error is shown to the guest | UNVERIFIED |
| Q10 | Remove FFmpeg (rename the built-in copy or point Settings to a wrong path) with the setting on | Studio's switch is disabled with the reason; photos, frames and prints work exactly as before; guests see nothing about it | UNVERIFIED |
| Q11 | Open the session in the Gallery | GIF thumbnail in the GIFs group; the viewer plays it; Export original works; no Print, Edit or Change frame; the session ZIP has `animations/` | UNVERIFIED |
| Q12 | Trash and restore the session; empty the trash; Verify the library | The GIF follows the session; Verify is clean | UNVERIFIED |
| Q13 | The booth computer: time from "All done" to the GIF card, for 5 sessions | Record it. Engineering target: well under the time guests stay on the result screen. Not a promise | UNVERIFIED |
| Q14 | The booth computer: finish and start the next session at once; watch the live preview while the GIF is made | The preview stays smooth enough for the guest. Record frame rate with and without the GIF | UNVERIFIED |
| Q15 | The booth computer: Task Manager during a GIF (the app and FFmpeg) | Record memory and CPU. The recorder keeps at most 48 MB per session | UNVERIFIED |
| Q16 | Thirty sessions in a row | No growing memory or delay; no FFmpeg left in Task Manager; no temp files in the system temp folder | UNVERIFIED |
| Q17 | Fill the disk nearly to the end, then finish a session | Photos are saved; the GIF is missing; the log says why; the next session starts | UNVERIFIED |
| Q18 | Booth Mode: look for any way to reach the GIF of another session or its original | None | UNVERIFIED |
| Q19 | Photos with the setting on and off for the same scene | The saved photos, the finished picture and the print look the same | UNVERIFIED |
