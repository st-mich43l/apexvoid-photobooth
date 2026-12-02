# Skin enhancement model and runtime evaluation

Status: evaluation in progress. No model or inference runtime is enabled in the
application yet. This document records candidates and the proof required before
any model is packaged or PE-2 is advertised as available.

## Candidate analysis stack

The leading candidate is a two-model stack from Google MediaPipe:

1. **Selfie Multiclass 256×256** estimates per-pixel probabilities for
   background, hair, body skin, face skin, clothes, and other/accessory regions.
   The model card says it supports multiple people. Its output can provide the
   semantic face-skin region and help preserve hair, clothes, and accessories.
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
documents a LiteRT/TensorFlow Lite C API shared library that is built from the
LiteRT source with Bazel; the repository does not document a versioned
standalone Windows C API archive. The app already depends on `purego`, which may
allow a CGO-free Go binding to that C API, but this is not yet validated.

The segmentation model must also be checked for custom operators. Google
MediaPipe models can use `Convolution2DTransposeBias`; the LiteRT runtime has a
specific implementation for this custom op, so a generic C API DLL must not be
assumed to run the model. The runtime proof must establish the exact DLL,
operator registration, transitive DLL set, licenses, checksums, and clean
Windows loading behavior. No arbitrary third-party DLL or model conversion is
accepted as a shortcut.

Required proof before integration:

- Build or obtain a pinned, reproducible Windows x64 CPU runtime and document
  its source revision, build command, license, and SHA-256.
- Run both pinned models with the selected custom-op implementation from the
  portable app process with `CGO_ENABLED=0` and no developer tools installed.
- Verify tensor names, dimensions, preprocessing, output classes, coordinate
  transforms, and numerical stability on real portrait fixtures.
- Confirm CPU-only operation, cancellation, bounded threads, deterministic
  post-processing, and resource cleanup.
- Repeat the runtime build or fetch in CI and verify every shipped asset before
  producing a Windows portable executable.

Until these gates pass, PE-2 remains unavailable and PE-1 behavior remains the
only supported enhancement path.
