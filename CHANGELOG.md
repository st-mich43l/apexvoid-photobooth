# Changelog

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versions up to 0.7.0 are described in
[docs/releases](docs/releases).

## [Unreleased]

## [0.8.0]

### Added

- Boomerang GIF (GIF-1, off by default; Studio → Prepare Booth → Quick settings). After a session a short looping GIF of the
  moment before the guest's first chosen photo is made in the background from the camera's live view, in the session's final
  colour look (no skin retouch, no grain, not mirrored), at most 480 px on the short side (360 px if over 5 MB). It is saved
  with the session (`exports/GIF_<id>.gif`, kind `animation`), shown quietly on the booth result screen (still picture with a
  play button under reduced motion), and listed in the Gallery with playback and export but no print or edit.
  Raw frames stay in memory (at most 48 MB per session) and are never written to disk. See [docs/GIF1_BOOMERANG.md](docs/GIF1_BOOMERANG.md).
- Diagnostics: a "GIF encoder" line (the `gif` encoder and the `palettegen` and `paletteuse` filters in FFmpeg).
- Windows CI: the GIF is made with the FFmpeg built into the release, and encode time, GIF size, memory and live-view frame rate
  are written to the job summary (hosted runner, simulated camera; not booth evidence).
- `docs/HARDWARE_TESTS.md` section Q (all UNVERIFIED).

### Changed

- A GIF can never be printed, edited, reframed or used as an enhancement source. It is its own group in the Gallery and its own
  `animations/` folder in the session ZIP, and it is the session's cover only when there is nothing else.

## [0.7.1]

### Changed

- Live skin retouch (experimental, off by default): a face's retouch is eased in over 300 ms when its mask becomes valid. A mask
  that stops being valid is still removed in that very frame. In fast movement it blinks less but also shows less often.

### Fixed

- Live skin retouch: a frame that finished out of order could be shown without its retouch, a one-frame blink.
- Live preview: after an overload the retouch came back before the colour quality and then kept the picture at its reduced size.
  Colour quality now returns first, and also recovers while a retouch is on.
- Live skin retouch: a face that was lost and found again could be held as "tilted" without having moved.
