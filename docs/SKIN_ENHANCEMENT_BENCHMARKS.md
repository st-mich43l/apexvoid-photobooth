# Skin enhancement benchmarks and quality evidence

## Status

PE-3.0 results (detector ground truth, 13-photograph evidence set, development-PC
timings) are in [PE3_0_STABILIZATION.md](PE3_0_STABILIZATION.md). That report is
the current record; the PE-2 text below is kept as history. Still true after
PE-3.0: no image-quality acceptance benchmark has been completed, no
target-hardware measurement exists, and nothing has been judged on paper.

No PE-2 image-quality acceptance benchmark has been completed. Four licensed
real-photo fixtures pass local face detection, semantic mask inference, and
mask-confined Natural, Soft, and Studio processing in Windows CI. CI generates
four-panel Original/Natural/Soft/Studio comparisons and matching face-detail
crops, plus mask and detector overlays. Human visual review and deployment
hardware measurements remain outstanding; passing inference and pixel-boundary
tests do not establish photographic quality.

## Runtime and integration evidence

| Check | Result | What it establishes |
| --- | --- | --- |
| Windows x64 LiteRT segmenter and detector inference, [CI run 47259887788](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47259887788) | Passed | Both pinned models load and return expected output sizes in the CGO-free Windows runtime. |
| Four licensed portraits, Natural/Soft/Studio processing, same run | Passed | Each profile changed pixels within the inferred mask and exactly preserved pixels outside it. This does not establish mask accuracy, complexion quality, or feature protection. |
| Production frame-resolution and session composition path, same run | Passed on all four fixtures | Analysis runs on the source, then `renderSource`, mask/face scaling, `sessionPhotos()`, and final strip composition follow the application path. The test verifies applied metadata and source-byte integrity; the added layout test applies the same four portraits to both a 2×6 strip and a 4×6 sheet. |
| Mask confinement with the Original color style, same run | Passed on all four fixtures | A regression check verifies that a neutral PE-1 pass does not introduce changes outside the beauty mask. |
| Standalone one-file extraction and inference, same run | Passed | Fresh-cache embedded runtime/model extraction and inference work without adjacent developer DLLs. |
| Portable Windows executable and startup/session self-tests, same run | Passed | Single-file packaging starts and completes the app self-test without a neighboring FFmpeg or model directory. |
| Notices, camera enumeration, Windows spooler/GDI file-port test, same run | Passed | Native packaging and OS-level checks pass. No physical camera or paper output was tested. |
| Facial-analysis cache concurrency and cancellation | Passed in Go CI | Tests cover single-flight requests, cancellation, caller-owned copies, and invalidation. |
| Real portrait visual review | [Artifact pending human review](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47259887788) | No photographic quality conclusion is supported. Artifact ID 15806406984 expires 2026-12-07 03:45 UTC. |
| Target hardware at 640×480, 1920×1080, and 6000×4000 | Not measured | The N100 latency, p50/p95, CPU, and memory targets remain unverified. |

The four fixture detection counts were 1, 2, 2, and 3. PE-3.0 found the cause:
the BlazeFace anchor table was in the wrong order and translated detections into
ghost faces. With the corrected table the counts are 1, 2, 1 and 1, which match
the photographs. The two-face source is a composite, not a natural group
photograph; PE-3.0 added natural group and couple photographs.

## Hosted Windows production-path timings

These are timings from a GitHub-hosted Windows runner, not deployment hardware.
The test analyzes the original source and processes the same render resolution
used by the production frame path.

| Source → render | Faces | Analysis | Natural processing |
| --- | ---: | ---: | ---: |
| 1304×1692 → 652×846 | 1 | 364 ms | 20 ms |
| 2015×1035 → 2015×1035 | 2 | 331 ms | 715 ms |
| 3177×3971 → 636×795 | 2 | 487 ms | 86 ms |
| 2976×1984 → 1488×992 | 3 | 459 ms | 914 ms |

These four samples are not p50/p95 measurements and do not include peak memory
or CPU utilization. They do not satisfy the requested benchmark targets.

## Required benchmark matrix

Run licensed or consented portraits through Original, Natural, Soft, Studio,
PE-1-only, and combined PE-1/PE-2 styles. Include single people, couples,
natural groups, multiple complexions and undertones, makeup, facial hair,
glasses, rotated and occluded faces, and under/overexposure. Export full images,
face-detail crops, and mask visualizations. Record license/consent, dimensions,
profile values, target hardware, latency, peak memory, CPU use, and reviewer
findings. Never include private portraits in CI logs or support uploads.

Acceptance requires intact eyes, lips, teeth, hair, clothing, and background;
smooth mask edges without halos; preserved texture; natural complexion; stable
results across people; and matching preview-to-print behavior. Synthetic charts
and unreviewed public fixtures cannot substitute for this review.
