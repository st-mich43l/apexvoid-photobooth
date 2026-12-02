# Skin enhancement model and runtime evaluation

Status: runtime proof in progress; PE-2 is not yet an application feature. The
Windows build can now bundle a pinned segmentation model and LiteRT runtime,
but face detection, facial-feature protection, retouching, UI integration and
real-photo quality validation remain unimplemented.

## Candidate analysis stack

The leading candidate is a two-model stack from Google MediaPipe:

1. **Selfie Multiclass 256×256** classifies pixels as background, hair, body
   skin, face skin, clothes, and other/accessory regions. The pinned raw TFLite
   tensor contains finite model scores, not calibrated probabilities; the
   MediaPipe task applies post-processing to produce its documented probability
   masks. PE-2 must implement and test equivalent normalization before using a
   score as mask confidence. The model card says it supports multiple people.
   Its output can provide the semantic face-skin region and help preserve hair,
   clothes, and accessories.
2. **Face Landmarker float16/1** detects multiple faces and returns dense facial
   landmarks. These landmarks can constrain the semantic mask and protect eyes,
   eyebrows, lips, and teeth. They are not a face parser and cannot by themselves
   identify facial hair or makeup.

Both model cards state Apache License 2.0. The source versions are pinned to the
official Google Cloud Storage paths below. Before packaging, CI must download
the exact artifacts, verify SHA-256, preserve the model cards and attribution,
and run an actual CPU inference test. The hashes below are recorded from
artifacts whose provenance identifies the corresponding official Google URL;
the CI fetch must independently verify the bytes before they are trusted.

| Asset | Pinned source | SHA-256 | License evidence |
| --- | --- | --- | --- |
| Selfie Multiclass 256×256 float32 v1 | <https://storage.googleapis.com/mediapipe-models/image_segmenter/selfie_multiclass_256x256/float32/1/selfie_multiclass_256x256.tflite> | `c6748b1253a99067ef71f7e26ca71096cd449baefa8f101900ea23016507e0e0` | [Google model card](https://storage.googleapis.com/mediapipe-assets/Model%20Card%20Multiclass%20Segmentation.pdf); [artifact checksum and provenance](https://huggingface.co/litert-community/MediaPipe-ImageSegmenter-Selfie-Multiclass) |
| Face Landmarker float16 v1 | <https://storage.googleapis.com/mediapipe-models/face_landmarker/face_landmarker/float16/1/face_landmarker.task> | `64184e229b263107bc2b804c6625db1341ff2bb731874b0bcc2fe6544e0bc9ff` | [Google Face Mesh V2 model card](https://storage.googleapis.com/mediapipe-assets/Model%20Card%20MediaPipe%20Face%20Mesh%20V2.pdf), [Google BlazeFace short-range model card](https://storage.googleapis.com/mediapipe-assets/MediaPipe%20BlazeFace%20Model%20Card%20%28Short%20Range%29.pdf), [Google Blendshape V2 model card](https://storage.googleapis.com/mediapipe-assets/Model%20Card%20Blendshape%20V2.pdf), and [artifact checksum and provenance](https://huggingface.co/litert-community/MediaPipe-FaceLandmarker) |

The Face Landmarker task bundles the face detector and dense landmarker. The
blendshape head is not required for retouching and must remain disabled through
the task API's `outputFaceBlendshapes` option. No face identity, expression,
or biometric data is needed.

## Quality and intended-use limits

The multiclass model's `face`/`face skin` class is a semantic region, not a
pixel-accurate parser for every facial feature. The Face Mesh model card says
the model is optimized for front-facing smartphone video and is sensitive to
face scale, position, rotation, and image quality. Those limits must be tested
on DSLR portraits, group photos, moderately rotated faces, and partial
occlusions before relying on its landmarks for mask protection.

The combination is a candidate, not a quality claim. Before enabling it, visual
review must confirm skin coverage and protection for eyes, lips, teeth, hair,
glasses, facial hair, and clothing across diverse skin tones and lighting. A
low-confidence or malformed result must fail closed to the existing PE-1
color-only path.

## Runtime and portable packaging gate

The application currently builds as a CGO-free Windows x64 executable. Google
documents the LiteRT/TensorFlow Lite C API shared library as a source build
from the LiteRT repository. A candidate Windows x64 build is bundled by the
Apache-2.0 `flutter_litert` project, which documents a static-CRT interpreter
DLL and MediaPipe custom-op support. The app already depends on `purego`, which
may allow a CGO-free Go binding to its C API. The selected route is pinned and
the binary notices are generated into the application; its Windows inference
proof is still pending. The project's [runtime and custom-op notes](https://github.com/google-ai-edge/flutter_litert#custom-ops)
and [source license](https://github.com/google-ai-edge/flutter_litert/blob/main/LICENSE)
are the starting point for that review. Google's [LiteRT C API build notes](https://github.com/google-ai-edge/LiteRT/blob/main/tflite/c/README.md)
remain the primary reference for a direct source build.

The runtime proof pins the TensorFlow Lite C API DLL to
`google-ai-edge/flutter_litert` commit
[`f31048612092d3eceaad4a034d88248a6c909678`](https://github.com/google-ai-edge/flutter_litert/tree/f31048612092d3eceaad4a034d88248a6c909678).
The DLL is 4,883,968 bytes with SHA-256
`44d5d07fef8a4d5b7c58b8e8b283ec1e900081eb60464ee7ed96a18b662c1476`.
That repository's build workflow identifies TensorFlow Lite v2.21.0 as the
runtime source and verifies the built DLL on Windows. Its custom-op C source is
Apache-2.0 and is vendored under `internal/enhancement/vision/vendor/` with
the original license headers. The codebase now contains the CGO-free C API
binding, checksum-checked asset extraction path, and a Windows CI script to
build the custom-op DLL with `/MT`, inspect DLL dependencies, and run the
pinned segmentation model. The runtime proof is not passed until that workflow
succeeds on Windows and records its measured initialization and inference
times. CI also invokes `--skin-runtime-selftest` from the built portable
executable after clearing the user's runtime cache, exercising embedded asset
extraction and inference without adjacent developer DLLs. Both checks use a
deterministic synthetic tensor and prove packaging/inference only, not image
quality.

The segmentation model must also be checked for custom operators. Google
MediaPipe models can use `Convolution2DTransposeBias`; the candidate bundled
runtime documents a registration implementation for this custom op. The
runtime proof must establish the exact DLL, operator registration, transitive
DLL set, licenses, checksums, and clean Windows loading behavior. No
unverified DLL or model conversion is accepted as a shortcut.

The first Windows inference attempt confirmed that the raw model output at
least includes values outside `[0,1]`. The runtime now rejects non-finite or
implausibly large scores and reports the observed score range in CI. It does
not yet apply the MediaPipe softmax/post-processing or generate a photographic
mask.

Required proof before PE-2 integration:

- Pin and reproduce the Windows x64 CPU runtime and custom-op binary, then
  document their source revision, build command, license, and SHA-256.
- The Windows CI runtime test is configured to run only the Selfie Multiclass
  model from a `CGO_ENABLED=0` Go test process. It does not run Face Landmarker
  or the full application yet. Select and verify a multi-face detector and
  dense landmarks before implementing feature-protected facial masks.
- Verify tensor names, dimensions, preprocessing, output classes, coordinate
  transforms, and numerical stability on real portrait fixtures.
- Confirm CPU-only operation, cancellation, bounded threads, deterministic
  post-processing, and resource cleanup.
- Repeat the runtime build or fetch in CI and verify every shipped asset before
  producing a Windows portable executable.

Until these gates pass, PE-2 remains unavailable and PE-1 behavior remains the
only supported enhancement path.
