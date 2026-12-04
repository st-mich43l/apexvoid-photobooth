# Skin enhancement (PE-2)

## Current state

This feature is being implemented on `feat/pe2-intelligent-skin-enhancement`.
It is not release-ready. The UI, settings, session snapshot, preview, and final
composition paths now carry an independent skin profile. The bundled Windows
runtime, detector, segmenter, and combined analyzer passed CI inference on four
licensed real-photo fixtures. Natural, Soft, and Studio each passed mask-confined
processing. CI publishes a short-lived, attributed artifact with
Original/Natural/Soft/Studio comparisons, matching face-detail crops, skin
masks, and annotated detector results. Human visual review and target-device
benchmarks remain pending; this document makes no professional-quality claim.

Latest verification: [Windows CI run 47254320608](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47254320608) passed the real app session path on all four fixtures, including production decoding, mask-confined processing, final strip composition, applied-model metadata, and original-byte preservation. It also passed fresh-cache inference from the one-file Windows executable. See [benchmark and quality evidence](SKIN_ENHANCEMENT_BENCHMARKS.md); these checks do not establish photographic quality.

## Processing path

The intended path is local and offline:

1. Decode and orient the selected original photo.
2. Run the bundled LiteRT face detector and semantic segmenter.
3. Build a soft face-skin mask from the model confidence, detected face boxes,
   and sparse protected-feature regions.
4. Apply the configured PE-2 pass only through that mask.
5. Run the existing PE-1 color grade once.
6. Compose the graded selected photos under the unchanged frame artwork.

The originals are read only. Analysis output and masks are ephemeral. The
current mask uses sparse BlazeFace keypoints and does not yet prove protection
for every feature in the PE-2 requirements. The current CPU retouch pass is a
prototype that needs real portrait review and quality work before release.
The fixed-size segmenter input and confidence map are bilinearly resampled;
this reduces blocky nearest-neighbour mask edges but does not add feature-level
segmentation or establish halo-free results.

The current pixel algorithm is versioned `pe2.4`. Bilateral low/mid-frequency
smoothing is controlled by Smoothing; a separate edge-aware 3×3 luminance
residual is restored according to Texture Preservation. This separation is
covered by synthetic unit tests, but the texture effect has not passed visual
portrait review and is not a quality claim.

Facial analysis is cached in memory with a 64 MiB LRU bound so beauty-slider
changes can reuse face geometry and masks. Cache keys include source identity,
post-EXIF-oriented dimensions, both pinned model checksums, and the preprocessing
version. Cached masks and landmarks are copied on read and are never written to
the session database or library. Concurrent requests for the same source join
one in-flight analysis. A canceled waiter does not cancel work needed by other
callers, and active waiters retry if the original leader cancels; failures are
not cached.

## Profiles and controls

Beauty profiles are separate from vibe styles:

| Profile | Smoothing | Tone balance | Face illumination | Texture preservation | Redness correction |
| --- | ---: | ---: | ---: | ---: | ---: |
| Off | 0% | 0% | 0% | N/A | 0% |
| Natural | 25% | 20% | 10% | 85% | 15% |
| Soft | 40% | 30% | 15% | 75% | 20% |
| Studio | 15% | 25% | 20% | 95% | 15% |

Studio offers independent controls and a skin-color protection switch. The
configuration is stored under `settings.enhancement.beauty` and copied into
new-session snapshot schema 3 with pinned runtime, detector and segmenter
identities/checksums and the preprocessing identity. Schema 1/2 snapshots
continue to load; schema 1 remains beauty-disabled. The composed-media record
stores the model identity only when beauty processing was actually applied.
Color intensity zero does not disable a separately enabled beauty pass.

## Failure behavior

No detected face or no non-empty skin mask skips skin processing. An inference
error causes the complete frame to be recomposed with PE-1 color grading only;
partially retouched and unretouched photos are never mixed. The final media
record reports the applied style, beauty profile, no-face count, or fallback.
When beauty is disabled, PE-1 uses its existing path and grain seed.

## Runtime and privacy

The Windows portable build embeds LiteRT, its registered MediaPipe custom op,
Selfie Multiclass 256, and BlazeFace Short Range as checksum-pinned compressed
assets. It extracts verified files to a per-user cache and loads DLLs by
absolute path. Startup makes no model download and no photo leaves the machine.
See [model/runtime provenance](SKIN_ENHANCEMENT_MODELS.md).

## Remaining acceptance work

- Expand real-photo detector and segmenter coverage beyond the four current CI
  fixtures; the existing pass proves inference and nonempty masks, not mask
  accuracy.
- Review licensed real portraits and mask diagnostics across faces, groups,
  complexions, lighting, face sizes, glasses, facial hair, and occlusions.
- Improve feature protection, edge-aware smoothing, texture restoration,
  complexion balancing, redness correction, and exposure behavior based on
  that review.
- Measure final-preview and print-resolution latency and memory on target
  hardware; synthetic runtime inference is not a photo benchmark.
- Validate single-flight behavior under broader service-level concurrency, and
  complete frontend/Booth applied-status regression coverage and product docs.

Until these gates pass, keep the pull request in draft and do not advertise PE-2
as a production capability.
