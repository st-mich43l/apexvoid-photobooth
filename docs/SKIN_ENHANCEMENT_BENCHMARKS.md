# Skin enhancement benchmarks and quality evidence

## Status

No PE-2 image-quality benchmark has been completed. Four licensed real-photo
fixtures now pass local face detection and mask inference in Windows CI. CI
creates source/retouch comparisons, face-detail crops, and mask overlays for
review, but no human quality review or target-hardware latency or peak-memory
measurement has been completed. Synthetic tensors and unreviewed masks do not
meet the visual acceptance criteria.

## Runtime evidence

| Check | Result | What it establishes |
| --- | --- | --- |
| Windows x64 LiteRT segmenter and detector inference, CI run [47027558467](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47027558467) | Passed | Both pinned models load and return expected output sizes in the CGO-free Windows runtime. |
| Licensed portrait inference and Natural processing, same run | Passed: 1304×1692; 1 face; 145,411 mask pixels; 134,928 changed pixels | Confirms local processing and exact preservation outside the inferred mask; not mask accuracy or retouch quality. |
| Licensed two-face composite inference and Natural processing, same run | Passed: 2015×1035; 2 faces; 457,162 mask pixels; 340,844 changed pixels | Confirms two detections and mask-confined processing on a composite, not a natural group; no group quality conclusion. |
| Standalone one-file extraction and inference, same run | Passed | Fresh-cache embedded runtime/model extraction and inference work without adjacent developer DLLs. |
| Facial-analysis cache concurrency and cancellation, same run | Passed | Single-flight tests cover duplicate requests, canceled leaders/waiters, uncached large results, independent copies, and edit/dimension invalidation. |
| GitHub-hosted Windows synthetic segmenter timing, CI run 46850015868 | Init 269 ms; cold 298 ms; warm 261 ms | Segmenter only; hosted runner, not the N100 target; not a photo-processing benchmark. |
| Real portrait visual review and retouch comparisons | Artifact pending human review | No photographic quality conclusion is supported. |
| Face-size-adaptive smoothing behavior | Unit tested, not visually evaluated | Radius scales from 1 to 5 pixels according to rendered face height; the semantic mask remains the pixel-change boundary. This does not establish pleasing smoothing. |
| Independent fine-detail restoration | Synthetic unit test passed on the PE-2.4 code; no portrait visual review | An edge-aware 3×3 luminance residual is controlled separately from wider bilateral smoothing. Natural texture and noise behavior remain unverified. |
| Processing at 640×480, 1920×1080, and 6000×4000 | Not measured | Performance targets remain unverified. |
| Target device, cold/warm latency, p50/p95, memory, CPU | Not measured | No deployment performance claim is made. |

Current four-fixture Windows run
[47054816463](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47054816463)
passed on commit `8070a13d77edc9ddc2c4f5a6c7e0e78b898c6f6a`. The integration
test ran the Natural profile and verified exact pixel preservation outside
each inferred mask:

| Fixture | Dimensions | Detector faces | Mask pixels | Changed pixels |
| --- | ---: | ---: | ---: | ---: |
| Sabine Mondestin portrait | 1304×1692 | 1 | 145,411 | 135,253 |
| Autisticeditor 20 two-face composite | 2015×1035 | 2 | 457,162 | 343,816 |
| Mark Sherman portrait | 3177×3971 | 2 | 3,125,415 | 2,854,943 |
| Jlesly bearded portrait | 2976×1984 | 3 | 2,375,005 | 1,802,925 |

The last two detector counts exceed the apparent single-subject fixture intent.
They must be checked against the attributed detection and mask overlays before
claiming reliable single- and multi-face localization. Pixel and face counts
only show that inference ran; they do not establish mask precision or photo
quality. This run's synthetic-input measurements were segmenter init 264 ms,
cold 426 ms, warm 395 ms, and standalone-executable init 356 ms, cold 318 ms,
warm 300 ms. These are GitHub-hosted Windows runner measurements, not source
photo processing or target hardware benchmarks.

## Required benchmark matrix

Run the same licensed or consented portraits through Original, Natural, Soft,
Studio, PE-1-only, and combined PE-1/PE-2 styles. Include single people,
couples, groups, multiple natural complexions and undertones, makeup, facial
hair, glasses, rotated and occluded faces, and under/overexposure. Export both
full images and face-detail crops plus mask visualizations. Record the source
license/consent, source dimensions, target hardware, profile values, measured
time, peak memory, and reviewer findings. Never include personal portraits in
CI logs or support uploads.

Acceptance requires intact eyes/lips/teeth/hair/clothing/background, smooth mask
edges without halos, preserved texture, natural complexion, stable group
results, and matching preview-to-print behavior. A synthetic chart is useful
for deterministic code tests but cannot substitute for this review.
