# Skin enhancement benchmarks and quality evidence

## Status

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
| Windows x64 LiteRT segmenter and detector inference, [CI run 47071137016](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47071137016) | Passed | Both pinned models load and return expected output sizes in the CGO-free Windows runtime. |
| Four licensed portraits, Natural/Soft/Studio processing, same run | Passed | Each profile changed pixels within the inferred mask and exactly preserved pixels outside it. This does not establish mask accuracy, complexion quality, or feature protection. |
| Production frame-resolution path, same run | Passed on all four fixtures | Analysis runs on each source, then `renderSource`, mask/face scaling, and beauty processing follow the application path. |
| Standalone one-file extraction and inference, same run | Passed | Fresh-cache embedded runtime/model extraction and inference work without adjacent developer DLLs. |
| Portable Windows executable and startup/session self-tests, same run | Passed | Single-file packaging starts and completes the app self-test without a neighboring FFmpeg or model directory. |
| Notices, camera enumeration, Windows spooler/GDI file-port test, same run | Passed | Native packaging and OS-level checks pass. No physical camera or paper output was tested. |
| Facial-analysis cache concurrency and cancellation | Passed in Go CI | Tests cover single-flight requests, cancellation, caller-owned copies, and invalidation. |
| Real portrait visual review | [Artifact pending human review](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47071137016) | No photographic quality conclusion is supported. Artifact expires 2026-12-06 09:09 UTC. |
| Target hardware at 640×480, 1920×1080, and 6000×4000 | Not measured | The N100 latency, p50/p95, CPU, and memory targets remain unverified. |

The four fixture detection counts were 1, 2, 2, and 3. The last two exceed the
apparent single-subject fixture intent and require review against the detector
overlays before claiming reliable localization. The two-face source is a
composite, not a natural group photograph.

## Hosted Windows production-path timings

These are timings from a GitHub-hosted Windows runner, not deployment hardware.
The test analyzes the original source and processes the same render resolution
used by the production frame path.

| Source → render | Faces | Analysis | Natural processing |
| --- | ---: | ---: | ---: |
| 1304×1692 → 652×846 | 1 | 382 ms | 19 ms |
| 2015×1035 → 2015×1035 | 2 | 384 ms | 793 ms |
| 3177×3971 → 636×795 | 2 | 587 ms | 86 ms |
| 2976×1984 → 1488×992 | 3 | 506 ms | 1.068 s |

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
