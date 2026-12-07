# Skin enhancement (PE-2)

## Current state

PE-2 is merged but **experimental**: it is not production-ready and is labelled
Experimental in the UI. PE-3.0 ([stabilization report](PE3_0_STABILIZATION.md))
fixed the detector's anchor decoding, made preview and print use one analysis and
one effective configuration, improved feature protection and recorded what is and
is not yet proven. The UI, settings, session snapshot, preview, and final
composition paths now carry an independent skin profile. The bundled Windows
runtime, detector, segmenter, and combined analyzer passed CI inference on four
licensed real-photo fixtures. Natural, Soft, and Studio each passed mask-confined
processing. CI publishes a short-lived, attributed artifact with
Original/Natural/Soft/Studio comparisons, matching face-detail crops, skin
masks, and annotated detector results. Human visual review and target-device
benchmarks remain pending; this document makes no professional-quality claim.

PE-3.0 evidence (detector ground-truth evaluation, comparison images, mask
overlays and timings) is produced by the CI job "PE-3.0 detector evaluation" and
summarised in [PE3_0_STABILIZATION.md](PE3_0_STABILIZATION.md). Earlier PE-2
verification: [Windows CI run 47259887788](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47259887788) passed the real app session path on all four fixtures, including production decoding, mask-confined processing, final strip composition, applied-model metadata, and original-byte preservation. It also passed fresh-cache inference from the one-file Windows executable. See [benchmark and quality evidence](SKIN_ENHANCEMENT_BENCHMARKS.md); these checks do not establish photographic quality.

## Processing path

The intended path is local and offline:

1. Decode and orient the selected original photo.
2. Run the bundled LiteRT face detector and semantic segmenter.
3. Build a soft face-skin mask from the model confidence on each face's own crop,
   a per-face skin model that protects brows, lashes, beards, glasses frames,
   lips and teeth, and soft keypoint safeguards.
4. Apply the configured PE-2 pass only through that mask.
5. Run the existing PE-1 color grade once.
6. Compose the graded selected photos under the unchanged frame artwork.

The originals are read only. Analysis output and masks are ephemeral. Analysis
runs once per photo on a canonical image (long side at most 1280 px), identified
by the SHA-256 of the edited image, and the same analysis serves every preview
width and the print render, so preview and print cannot disagree about where the
faces are. The mask is resampled bilinearly to each target size. Feature
protection is measured from the image against the face's own skin tone; it has
been seen working on 13 public photographs and has known weaknesses (shadowed
skin and pale beards are partly left unretouched; see the report). The CPU
retouch pass still needs independent portrait review before release.

Faces are found with the pinned BlazeFace detector over the full frame plus
overlapping tiles for small faces; the eight largest accepted faces are analysed.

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

No detected face or no non-empty skin mask skips skin processing for that photo;
the colour style is still applied. (Before PE-4, a photo for which the analyser
returned no mask at all was treated as a runtime failure: the whole frame fell back
and previews of it failed.) An inference
error causes the complete frame to be recomposed with PE-1 color grading only;
partially retouched and unretouched photos are never mixed. The final media
record reports the applied style, beauty profile, no-face count, or fallback.
When beauty is disabled, PE-1 uses its existing path and grain seed.

PE-3.1 fixed two things here. A photo without a face now keeps its colour style
(before, it made the render fail, which also dropped the skin work on the other
photos of the frame). A runtime that failed to load can be retried with **Check
again** without restarting the application.

The skin pass runs on bounded worker threads; its pixels are unchanged (a test
pins a fingerprint recorded from the single-threaded code).

## Runtime and privacy

The Windows portable build embeds LiteRT, its registered MediaPipe custom op,
Selfie Multiclass 256, and BlazeFace Short Range as checksum-pinned compressed
assets. It extracts verified files to a per-user cache and loads DLLs by
absolute path. Startup makes no model download and no photo leaves the machine.
See [model/runtime provenance](SKIN_ENHANCEMENT_MODELS.md).

## Remaining acceptance work

- Independent visual review (someone other than the author) of the comparison
  images on a calibrated display, extended with makeup, reflective glasses, heavy
  beards and more complexions. The 13-photograph set and its single annotator
  are too small to stand in for this.
- Judge beauty output on printed paper (DNP).
- Run the Canon R100 and DNP checklist
  ([HARDWARE_TESTS.md section I](HARDWARE_TESTS.md#i-pe-30-canon-eos-r100-and-dnp-booth-acceptance)).
- Measure analysis, slider preview and a 4-photo strip on Intel N100-class
  hardware; the PE-3.0 numbers are from a development PC.
- Confirm detector recall on a larger, independently annotated set (one
  black-and-white portrait is a recorded miss).
- Improve shadow-side skin, pale-beard and texture handling based on that review.

Until these gates pass and the owner approves, do not advertise PE-2 as a
production capability or publish it as production-ready because CI is green.
