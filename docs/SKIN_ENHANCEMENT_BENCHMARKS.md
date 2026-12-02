# Skin enhancement benchmarks and quality evidence

## Status

No PE-2 image-quality benchmark has been completed. The current implementation
has no reviewed licensed portrait fixture set, no photo comparison sheet, and
no target-hardware latency or peak-memory measurements. Synthetic tensors and
generated test scenes do not meet the visual acceptance criteria.

## Runtime evidence

| Check | Result | What it establishes |
| --- | --- | --- |
| Windows x64 LiteRT segmenter and detector inference, CI run 46845605780 | Passed | Both pinned models load and return expected output sizes in the CGO-free Windows runtime. Synthetic tensors only. |
| Standalone one-file extraction and inference, CI run 46845605780 | Passed | Fresh-cache embedded runtime/model extraction and inference work without adjacent developer DLLs. Synthetic tensors only. |
| GitHub-hosted Windows synthetic segmenter timing, CI run 46842633178 | Init 1,046 ms; cold 288 ms; warm 285 ms | Segmenter only; hosted runner, not the N100 target; not a photo-processing benchmark. |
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
