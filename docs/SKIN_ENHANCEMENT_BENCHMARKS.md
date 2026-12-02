# Skin enhancement benchmarks and quality evidence

## Status

No PE-2 image-quality benchmark has been completed. The current implementation
has no reviewed licensed portrait fixture set, no photo comparison sheet, and
no target-hardware latency or peak-memory measurements. Synthetic tensors and
generated test scenes do not meet the visual acceptance criteria.

## Runtime evidence

| Check | Result | What it establishes |
| --- | --- | --- |
| Windows x64 LiteRT segmenter inference, CI run 46835056768 | Passed | Pinned segmentation model executes in the CGO-free Windows runtime. Synthetic tensor only. |
| Standalone portable extraction and segmenter inference, CI run 46835056768 | Passed | Embedded runtime/model can be extracted and loaded by the one-file executable. Synthetic tensor only. |
| Windows x64 detector inference | Not run | The BlazeFace runtime integration was added after those runs. |
| Real portrait detection and mask review | Not run | No photographic quality conclusion is supported. |
| Processing at 640×480, 1920×1080, and 6000×4000 | Not measured | Performance targets remain unverified. |
| Target device, cold/warm latency, p50/p95, memory, CPU | Not measured | No deployment performance claim is made. |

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
