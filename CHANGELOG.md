# Changelog

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versions up to 0.7.0 are described in
[docs/releases](docs/releases).

## [Unreleased]

## [0.7.1]

### Changed

- Live skin retouch (experimental, off by default): a face's retouch is eased in over 300 ms when its mask becomes valid. A mask
  that stops being valid is still removed in that very frame. In fast movement it blinks less but also shows less often.

### Fixed

- Live skin retouch: a frame that finished out of order could be shown without its retouch, a one-frame blink.
- Live preview: after an overload the retouch came back before the colour quality and then kept the picture at its reduced size.
  Colour quality now returns first, and also recovers while a retouch is on.
- Live skin retouch: a face that was lost and found again could be held as "tilted" without having moved.
