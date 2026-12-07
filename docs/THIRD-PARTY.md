# Third-party software

ApexVoid Photobooth itself is MIT-licensed (`LICENSE`). The components below are not covered by that licence; each
keeps its own terms.

## FFmpeg (single-file build only)
The single-file CI artifact `ApexVoidPhotobooth-windows-x64` contains an **unmodified FFmpeg n8.1.3 (LGPL build)** by the
BtbN FFmpeg-Builds project (`ffmpeg-n8.1.3-1018-g945159fc5b-win64-lgpl-8.1`), stored gzip-compressed inside the executable.

* It is **not linked** into the application. At first use it is unpacked to
  `%LOCALAPPDATA%\ApexVoidPhotobooth\bin\ffmpeg-<hash>.exe` and started as a **separate process**.
* You can replace it: put your own `ffmpeg.exe` next to the application, or set its path in Settings — both take
  precedence over the built-in copy. Delete the `bin` folder to remove the unpacked copy.
* Licence: GNU LGPL v3 (the embedded build’s `LICENSE.txt` is extracted alongside FFmpeg and included in the `--notices` output). This build has
  no GPL parts (no libx264); H.264 video uses the Windows Media Foundation encoder (`h264_mf`) or a hardware encoder.
* Source: commit `945159fc5ba05803b630b64bfe62ace6d50b85ad` of https://github.com/FFmpeg/FFmpeg (branch
  `release/8.1`), also available from https://ffmpeg.org/; the build scripts and configuration are from
  https://github.com/BtbN/FFmpeg-Builds (release tag `autobuild-2026-11-30-12-45`).
  FFmpeg is a trademark of Fabrice Bellard.

A local `go build` without `-tags embedffmpeg` contains no third-party binary.

### FFmpeg provenance and recovery

`scripts/release/ffmpeg.json` is the only pin: build name, size, SHA-256, download URLs, release page and source
commit. Every build path runs `scripts/release/fetch_ffmpeg.py`, which caches the archive, retries transient failures,
moves to the next URL if a file is gone, and **stops on a checksum mismatch**. A build never continues without FFmpeg.

Pin **the last build of a month**. BtbN keeps those for two years, but deletes daily builds after 14 days; a pinned
daily build is why CI run 47761466785 failed with "Not Found". The current pin is expected to remain until about
November 2028.

If the download fails:

1. *Not Found:* the upstream file was removed. Add a URL serving the **same bytes** to `urls` (the checksum proves it),
   or re-pin to a newer month-end build: update `ffmpeg.json`, this section and the licence text check, then run CI.
2. *Checksum mismatch:* do not update the checksum to match. Find out why the bytes changed first.

There is no ApexVoid-hosted mirror yet. The LGPL allows one if it is published together with the licence text and the
corresponding source; it would go first in `urls`.

## Canon EDSDK
Trusted master CI builds one portable executable with the Canon EDSDK DLLs embedded. The EDSDK is proprietary to Canon and is redistributed with the application under Canon's authorization; it is not covered by the MIT License. The app extracts those DLLs to the user cache when the Canon driver is used. Pull-request jobs do not receive the SDK vault password or publish the portable artifact. See docs/CAMERAS.md.

## PE-2 local vision models and runtime

The experimental PE-2 Windows build uses the LiteRT/TensorFlow Lite C API DLL
and MediaPipe custom operator from the Apache-2.0 `google-ai-edge/flutter_litert`
source revision documented in `SKIN_ENHANCEMENT_MODELS.md`. It packages the
MediaPipe Selfie Multiclass 256×256 float32 v1 model (SHA-256
`c6748b1253a99067ef71f7e26ca71096cd449baefa8f101900ea23016507e0e0`) and
BlazeFace Short Range float16 v1 (SHA-256
`b4578f35940bf5a1a655214a1cce5cab13eba73c1297cd78e1a04c2380b0152f`). Both
model cards state Apache License 2.0. The model-card links, runtime checksum,
custom-op source, and build verification are in
[`SKIN_ENHANCEMENT_MODELS.md`](SKIN_ENHANCEMENT_MODELS.md). The Windows
packaging workflow verifies the downloaded bytes and includes Apache license
and attribution text in the executable's `--notices` output. No model is
downloaded by the application at runtime. This experimental feature is not
release-ready.

## Noto Sans

The frame renderer embeds Noto Sans Regular as a fallback for text that its selected Go font cannot render, including Vietnamese characters. Copyright 2018 The Noto Project Authors; distributed under the SIL Open Font License 1.1. The font and full license are included in `internal/templates/fonts/` and the executable’s `--notices` output. Source: https://github.com/notofonts/noto-fonts/tree/main/hinted/ttf/NotoSans. Embedded file SHA-256: `b85c38ecea8a7cfb39c24e395a4007474fa5a4fc864f6ee33309eb4948d232d5`.
