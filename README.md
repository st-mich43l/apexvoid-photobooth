# ApexVoid Photobooth

[![CI](https://github.com/st-mich43l/apexvoid-photobooth/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/st-mich43l/apexvoid-photobooth/actions/workflows/ci.yml)
[![Platform: Windows x64](https://img.shields.io/badge/platform-Windows%2010%2F11%20x64-0078D4?logo=windows&logoColor=white)](docs/INSTALL.md)
[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![Wails 3](https://img.shields.io/badge/Wails-3-DF0000)](https://v3.wails.io/)
[![React 19](https://img.shields.io/badge/React-19-149ECA?logo=react&logoColor=white)](frontend/package.json)
[![TypeScript 5.9](https://img.shields.io/badge/TypeScript-5.9-3178C6?logo=typescript&logoColor=white)](frontend/package.json)
[![Database: SQLite](https://img.shields.io/badge/database-SQLite-003B57?logo=sqlite&logoColor=white)](docs/ARCHITECTURE.md)
[![Local first](https://img.shields.io/badge/data-local%20first-6f42c1)](docs/INSTALL.md#back-up-and-restore-the-complete-library)

A local-first Windows photobooth for events: connect a camera, guide guests through a touchscreen photo session, compose a frame, manage the media library, and print or export the result. Studio gives the operator setup and recovery controls; Booth Mode provides the guest-facing experience.

![Booth Mode welcome screen](docs/img/ux2/01-welcome-landscape.png)

*Screenshot from the browser test harness with simulated content; it is not evidence of physical hardware or Windows WebView2 acceptance.*

## Features

- **Guest sessions:** frame selection, live preview, countdown, capture, capture of a pool of candidate photos, a tap-to-choose review (the guest picks the photos for the frame) and a fullscreen Booth Mode.
- **Cameras:** Canon EDSDK integration for compatible EOS cameras, Windows webcam capture through FFmpeg, and a clearly labelled simulated camera for testing.
- **Frames and printing:** built-in layouts, a frame builder, custom PNG frames, 300/600 DPI composition, Windows printer setup, print history and reprints.
- **Media library:** local SQLite metadata and files, paginated session browsing, search, editing, session ZIP export, recoverable trash and restoration.
- **Photo enhancement (optional, off by default):** a native colour-grading engine grades the selected photos before they are placed in the frame. It offers eight original ApexVoid styles plus Original, an intensity control, and safe import of 3D `.cube` LUTs; switch it on and choose the style in **Studio → Prepare Booth**, and Booth shows the style in use. Original photos are never changed, and each session keeps the style it was shot with.
- **Guest choice of look (optional, off by default):** the operator picks which looks Booth guests may choose; guests see the look on their photos, approve the finished picture and get exactly that. See [Guest choice](docs/GUEST_ENHANCEMENT.md).
- **Live colour preview (optional, off by default):** the camera preview shows the colour style the photos will get, including a Booth guest's pick. Tested with simulated cameras only. See [Live preview](docs/PE5_LIVE_ENHANCEMENT.md).
- **Live facial analysis (experimental, operator-only, off by default):** Studio can show faces being found and followed in the camera preview, with temporary skin regions, to prepare a later live skin enhancement. It never changes the picture, is refused to guests, and stores and recognises no one. Tested with simulated cameras and licensed clips only. See [Live facial analysis](docs/PE5_2_LIVE_FACIAL_ANALYSIS.md).
- **Boomerang GIF (optional, off by default):** after a session the guest also gets a short looping GIF of the moment before a photo, in the look they chose, saved with the session and shown quietly on the "All done" screen. It never delays or changes a photo, a frame or a print, and nothing is shared or uploaded. Needs FFmpeg (built into the release). Tested with simulated cameras and hosted runners only. See [Boomerang GIF](docs/GIF1_BOOMERANG.md).
- **Enhancement Studio:** an operator workspace (**Studio → Enhance**) to compare colour styles and the experimental skin enhancement on a real photo, inspect faces up close, and apply the result to future sessions.
- **Operator tools:** setup and readiness checks, a complete English/Vietnamese interface, an independent guest-language preference, offline support diagnostics, and library backup and recovery guidance.

## Download and run

Official releases, when published, are at **https://photobooth.apexvoid.net/download/** with their SHA-256 checksums,
release notes and third-party notices; see [Releasing](docs/RELEASING.md) for how a release is approved and published.
Development builds from CI are also available:

1. Open the latest **successful master** [CI run](https://github.com/st-mich43l/apexvoid-photobooth/actions/workflows/ci.yml?query=branch%3Amaster) and download **ApexVoidPhotobooth-windows-x64**. GitHub wraps the artifact in a ZIP; the ZIP contains one file: `ApexVoidPhotobooth.exe`.
2. Extract and run the executable on Windows 10 or 11 x64. The build is unsigned. Microsoft Edge WebView2 Evergreen Runtime must be installed; see [installation instructions](docs/INSTALL.md) for online and offline setup.
3. On first use, the app automatically extracts its embedded Canon EDSDK DLLs and FFmpeg into the current user's cache. No separate SDK or FFmpeg installation is required for this build. An explicitly configured or nearby SDK/FFmpeg can take precedence.
4. Connect a compatible camera and select it in **Studio → Camera**. To explore without hardware, enable **Simulated camera** in Settings and connect the simulated device.

The portable executable keeps photos, session metadata and settings outside the application file. The default media library is `Documents\apexvoid-studio`; settings are stored separately under `%APPDATA%\ApexVoidPhotobooth`. See [Install and recovery](docs/INSTALL.md) before moving or backing up a library.

## Verification and hardware status

CI runs Go tests and race checks, frontend type checking and tests, simulated session endurance, Windows builds, executable self-tests, and Windows spooler/GDI checks where a file-port printer is available. Trusted master builds also validate Canon SDK extraction and initialization on Windows. Pull requests do not receive the vault password and do not publish the Canon-enabled artifact.

The Canon EOS R50, real webcams, physical printer output, Windows touchscreen/WebView2 journey, and power-loss recovery require testing on the target hardware. Software tests and a software printer do not establish physical delivery or production readiness. See [Hardware tests](docs/HARDWARE_TESTS.md).

## Development

Prerequisites: Go 1.26, Node.js 22 and npm. FFmpeg is needed for local webcam/video tests; the ordinary `go build` below does not embed FFmpeg or Canon DLLs.

```sh
cd frontend
npm ci
npm run typecheck
npm test
npm run build
cd ..

go test ./internal/...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build \\
  -ldflags "-H windowsgui -s -w" \\
  -o ApexVoidPhotobooth.exe ./cmd/photobooth
```

The production-style CI build embeds both dependencies and Windows resources. Run `ApexVoidPhotobooth.exe --notices notices.txt` to export the bundled third-party license notices to a new file. See [local Canon build instructions](docs/INSTALL.md#local-portable-build-with-canon-edsdk) and [third-party notices](docs/THIRD-PARTY.md).

## Documentation

| Guide | Contents |
| --- | --- |
| [Install and recovery](docs/INSTALL.md) | Portable build, prerequisites, backup, restore and troubleshooting |
| [Cameras](docs/CAMERAS.md) | Canon and webcam setup, supported behavior and limitations |
| [Booth Mode boundary](docs/BOOTH_SECURITY.md) | What guests can reach, what the backend enforces, and what Windows must |
| [Printing](docs/PRINTING.md) | Printer setup, calibration, spooler status and reprints |
| [Frames](docs/FRAMES.md) | Frame layouts, the builder and custom artwork |
| [Photo enhancement](docs/PHOTO_ENHANCEMENT.md) | Colour-grading pipeline, LUT support, session snapshots, failure handling |
| [Skin enhancement (PE-2)](docs/SKIN_ENHANCEMENT.md) | Experimental, not release-ready; local vision models, profile controls, and current acceptance gaps |
| [Guest choice of look (PE-4)](docs/GUEST_ENHANCEMENT.md) | Booth look selection, approval, session isolation and limits; not yet accepted on hardware |
| [Enhancement Studio](docs/PE3_1_ENHANCEMENT_STUDIO.md) | The operator workspace: comparison, draft and apply, inspector, reproducibility |
| [Live colour preview (PE-5)](docs/PE5_LIVE_ENHANCEMENT.md) | The styled camera preview: setup, architecture, adapting, fallback, access and limits |
| [Live preview benchmarks](docs/LIVE_ENHANCEMENT_BENCHMARKS.md) | Simulated-camera measurements and endurance, and what is not measured |
| [Live facial analysis (PE-5.2)](docs/PE5_2_LIVE_FACIAL_ANALYSIS.md) | Experimental operator-only face tracking and temporary skin masks: design, privacy, failure behaviour and the contract the live retouch (PE-5.3) uses |
| [Face tracking benchmarks](docs/LIVE_FACE_TRACKING_BENCHMARKS.md) | Moving-subject evaluation, cost on the whole application, endurance, and what is not measured |
| [Live skin retouch (PE-5.3)](docs/PE5_3_LIVE_BEAUTY.md) | Experimental, off by default: the live retouch, mask safety, several faces, adapting to load, Booth rules, privacy and limits |
| [Boomerang GIF (GIF-1)](docs/GIF1_BOOMERANG.md) | Optional, off by default: how the GIF is made, limits, privacy (raw frames never reach the disk), what each media-kind branch does, what was and was not measured |
| [Live retouch benchmarks](docs/LIVE_BEAUTY_BENCHMARKS.md) | Filter choice, cost, pixel-spill measurements on licensed photographs, endurance, and what is not measured |
| [Enhancement presets](docs/ENHANCEMENT_PRESETS.md) | The built-in styles, quality guards and versioning |
| [Enhancement benchmarks](docs/ENHANCEMENT_BENCHMARKS.md) | Measured latency and memory, and what is not yet measured |
| [Hardware tests](docs/HARDWARE_TESTS.md) | Device, touchscreen, filesystem and endurance test procedures |
| [Architecture](docs/ARCHITECTURE.md) | Application components and design decisions |
| [Third-party notices](docs/THIRD-PARTY.md) | Embedded components and their notices |

### Interface languages

Studio and Booth support English and Vietnamese. The operator language persists independently from the configurable guest default; guests may choose a temporary language at the Booth welcome screen. Native Windows and hardware acceptance procedures are documented in [Hardware tests](docs/HARDWARE_TESTS.md).

## License

ApexVoid Photobooth is released under the [MIT License](LICENSE). The license covers the application's own code. The
built-in FFmpeg (LGPL v3), the Canon EDSDK (proprietary, Canon) and the Noto Sans font (SIL OFL 1.1) keep their own
licences; see [third-party notices](docs/THIRD-PARTY.md).
