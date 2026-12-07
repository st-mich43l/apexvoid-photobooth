# Skin enhancement model and runtime evaluation

Status: experimental. A Windows x64 CPU runtime, pinned segmentation and
detection models, and face-mask composition pass inference on licensed real
photographs. PE-3.0 corrected the detector's anchor decoding, added multi-scale
detection and feature protection, and evaluated detection against hand-drawn
ground truth (see [PE-3.0](PE3_0_STABILIZATION.md)). Results have been reviewed
only by the engineer who wrote them; this is not photographic acceptance.

## Candidate analysis stack

The current candidate is a two-model stack from Google MediaPipe:

1. **Selfie Multiclass 256×256** classifies pixels as background, hair, body
   skin, face skin, clothes, and other/accessory regions. The pinned raw TFLite
   tensor contains finite model scores, not calibrated probabilities; the
   MediaPipe task applies post-processing to produce its documented probability
   masks. PE-2 must implement and test equivalent normalization before using a
   score as mask confidence. The model card says it supports multiple people.
   Its output can provide the semantic face-skin region and help preserve hair,
   clothes, and accessories.
2. **BlazeFace Short Range float16 v1** supplies multi-face boxes and six sparse
   keypoints. It is smaller and uses the same LiteRT runtime as the segmenter.
   Six points are not dense landmarks and cannot protect eyebrows, eyelashes,
   teeth, facial hair, glasses or makeup by themselves. PE-3.0 therefore
   protects those features from the image itself (a per-face skin model, see
   [PE3_0_STABILIZATION.md](PE3_0_STABILIZATION.md#4-facial-feature-protection))
   and keeps the keypoints only as a soft secondary safeguard. No third model
   and no other inference engine was added; the evidence did not call for one.

Both model cards state Apache License 2.0. The source versions are pinned to the
official Google Cloud Storage paths below. CI downloads the exact artifacts,
verifies SHA-256, preserves model cards and attribution, and runs CPU inference.

| Asset | Pinned source | SHA-256 | License evidence |
| --- | --- | --- | --- |
| Selfie Multiclass 256×256 float32 v1 | <https://storage.googleapis.com/mediapipe-models/image_segmenter/selfie_multiclass_256x256/float32/1/selfie_multiclass_256x256.tflite> | `c6748b1253a99067ef71f7e26ca71096cd449baefa8f101900ea23016507e0e0` | [Google model card](https://storage.googleapis.com/mediapipe-assets/Model%20Card%20Multiclass%20Segmentation.pdf); [artifact checksum and provenance](https://huggingface.co/litert-community/MediaPipe-ImageSegmenter-Selfie-Multiclass) |
| BlazeFace Short Range float16 v1 | <https://storage.googleapis.com/mediapipe-models/face_detector/blaze_face_short_range/float16/1/blaze_face_short_range.tflite> | `b4578f35940bf5a1a655214a1cce5cab13eba73c1297cd78e1a04c2380b0152f` | [Google BlazeFace Short Range model card](https://storage.googleapis.com/mediapipe-assets/MediaPipe%20BlazeFace%20Model%20Card%20%28Short%20Range%29.pdf); [official MediaPipe face detector graph](https://github.com/google-ai-edge/mediapipe/blob/6c5e473160a803e724cf461c0192978ad40bef9e/mediapipe/modules/face_detection/face_detection_short_range.pbtxt) |

## Ephemeral real-photo inference fixtures

Windows CI downloads four real photographs to the runner's temporary folder,
checks the Commons-reported sizes and SHA-1 digests, then runs the actual bundled
face detector and skin segmenter. The input files remain ephemeral and are not
committed or uploaded. CI creates four-panel Original/Natural/Soft/Studio
comparisons, matching face-detail crops, skin mask overlays, and separate
detector overlays. A text manifest records each detection's confidence and
normalized box/landmark coordinates. These are available for review in an
attributed artifact retained for three days; the artifact includes the
applicable CC attribution and share-alike terms.

| Fixture | License and attribution | Pinned source identity |
| --- | --- | --- |
| [Face portrait (50242061457).jpg](https://commons.wikimedia.org/wiki/File:Face_portrait_(50242061457).jpg) | CC BY 2.0; Sabine Mondestin; [license](https://creativecommons.org/licenses/by/2.0/) | 318,215 bytes; SHA-1 `4d3b649c49b879482af58c8634a6bd14a86fdf65` |
| [Human faces.jpg](https://commons.wikimedia.org/wiki/File:Human_faces.jpg) | CC BY-SA 4.0; Autisticeditor 20; composite sourced from two credited face photographs; [license](https://creativecommons.org/licenses/by-sa/4.0/) | 308,325 bytes; SHA-1 `e4b4d738f03ef89788a6a18922e6e140d139f494` |
| [Portrait-of-a-woman.jpg](https://commons.wikimedia.org/wiki/File:Portrait-of-a-woman.jpg) | CC BY 2.0; Mark Sherman; [license](https://creativecommons.org/licenses/by/2.0/) | 857,573 bytes; SHA-1 `f0fa4a68a171fafe466306fd9ecf00badbe5257d` |
| [Bearded Man.jpg](https://commons.wikimedia.org/wiki/File:Bearded_Man.jpg) | CC BY-SA 4.0; Jlesly; [license](https://creativecommons.org/licenses/by-sa/4.0/) | 3,144,649 bytes; SHA-1 `30c7813a37f1e28c0877e1028205007f87b91889` |

The two-face fixture checks whether two separated faces survive detector
post-processing; it is a composite, not a natural group photograph. The other
fixtures add portrait and facial-hair cases. CI run
[47259887788](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47259887788)
passed all four inferences and verified mask-confined Natural, Soft, and Studio
processing with the bundled Windows models. Results: original portrait
1304×1692, one face, 145,411 mask pixels; composite 2015×1035, two faces,
457,162 mask pixels; Mark Sherman portrait 3177×3971, two faces, 3,125,415
mask pixels; Jlesly bearded portrait 2976×1984, three faces, 2,375,005 mask
pixels. Each profile changed pixels inside its inferred mask and preserved
pixels exactly outside it. The last two detection counts (2 and 3) were a
detector defect, not extra people: the anchor table was laid out layer by layer
instead of in MediaPipe's cell-by-cell order, which translated detections into
ghost faces. With the corrected table the same raw outputs give 1, 2, 1 and 1,
matching what is in the photographs. The face counts above are the PE-2 numbers
and are kept as the record of the defect.
These are real-image execution and mask-confinement results, not ground-truth
mask accuracy, demographic coverage, retouch quality, subject release evidence,
or a professional-photo quality claim. Visual evaluation still requires a
broader consented/licensed suite and a reviewer.

The same CI run exercised the app's production frame-resolution route: analysis
ran at source resolution, then `renderSource` reduced each photo to the
selected frame window before mask/face-region scaling and Natural processing.
Hosted Windows runner timings (not target-device measurements): 1304×1692 to
652×846, one face, analysis 364 ms and processing 20 ms; 2015×1035 to
2015×1035, two faces, 331 ms and 715 ms; 3177×3971 to 636×795, two faces,
487 ms and 86 ms; 2976×1984 to 1488×992, three faces, 459 ms and 914 ms.
These four individual samples do not provide p50/p95, memory, CPU, or N100
performance evidence. The run also passed standalone executable inference,
fresh-cache runtime extraction, app startup/session tests, notices, camera
enumeration, and Windows spooler/GDI file-port printing.

The BlazeFace detector is configured for 128×128 letterboxed RGB input,
896 anchors, sigmoid confidence, and weighted NMS. The anchors are generated the
way MediaPipe's SSD anchor calculator does for this model (strides 8, 16, 16,
16; same-stride layers merged; cell-major order): 16×16×2 = 512 anchors, then
8×8×6 = 384. Because the model sees only 128×128 pixels, faces that are a few
percent of a photograph's width are missed in a single pass, so the detector is
also run over overlapping square tiles; a tile-only face is accepted only when it
is repeated and confident, and every accepted face must also look like skin on
its own crop. Its six sparse points are used only as a soft safeguard around the
eyes, nose, mouth and tragion areas. No face identity, expression, or biometric
data is inferred or retained.

## Quality and intended-use limits

The multiclass model's `face`/`face skin` class is a semantic region, not a
pixel-accurate parser for every facial feature. The Face Mesh model card says
the model is optimized for front-facing smartphone video and is sensitive to
face scale, position, rotation, and image quality. Those limits must be tested
on DSLR portraits, group photos, moderately rotated faces, and partial
occlusions before relying on its landmarks for mask protection.

The combination is a candidate, not a quality claim. The mask now composes the
segmenter's face-skin confidence with a per-face skin model and soft keypoint
safeguards. Protection of eyes, lashes, brows, lips, teeth, beards and glasses
frames was seen working on the PE-3.0 evaluation photographs, with known
weaknesses (shadowed skin and pale beards are partly left unretouched). Before
operators rely on it, independent visual review must confirm skin coverage and
protection across diverse skin tones, makeup and lighting, and on paper. A low-confidence or malformed
result must fail closed to the existing PE-1 color-only path.

## Runtime and portable packaging gate

The application currently builds as a CGO-free Windows x64 executable. Google
documents the LiteRT/TensorFlow Lite C API shared library as a source build
from the LiteRT repository. A candidate Windows x64 build is bundled by the
Apache-2.0 `flutter_litert` project, which documents a static-CRT interpreter
DLL and MediaPipe custom-op support. The app already depends on `purego`, which
may allow a CGO-free Go binding to its C API. The selected route is pinned and
the binary notices are generated into the application. The project's [runtime and custom-op notes](https://github.com/google-ai-edge/flutter_litert#custom-ops)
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
pinned models. Windows CI runs
[46842633178](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/46842633178),
[46845605780](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/46845605780),
and [47025633068](https://github.com/st-mich43l/apexvoid-photobooth/actions/runs/47025633068)
passed model and custom-op hash verification, Windows portable-package tests,
actual CPU inference for both models, the single-file Windows build, and a
fresh-cache self-test from that executable without adjacent developer DLLs.
The latest run also passed the licensed real-photo inference checks above.
That run also passed the app's production session path for all four portraits: original-media decode, `sessionPhotos()`, mask confinement with the Original color style, final strip composition, applied-model metadata, and source-byte preservation. The same run passed frontend, Go/race, Windows portable executable, fresh-cache standalone inference, startup/session, notices, and spooler/GDI file-port checks. These checks establish integration and packaging, not visual-quality acceptance or target-device performance.
The checks asserted segmenter output size (393,216 values) and detector output
size (15,232 values). The standalone synthetic-input self-test in run 46850015868
measured segmenter initialization at 269 ms, cold inference at 298 ms, and
warm inference at 261 ms on a GitHub-hosted Windows Server 2025 runner. Those
timings are not target-hardware benchmarks. Synthetic inputs establish runtime
loading, packaging, and tensor contracts only. Real-photo detection and mask
construction now run in CI, but neither inference counts nor mask pixel totals
establish mask accuracy or retouch quality.

The segmentation model must also be checked for custom operators. Google
MediaPipe models can use `Convolution2DTransposeBias`; the candidate bundled
runtime documents a registration implementation for this custom op. The
runtime proof must establish the exact DLL, operator registration, transitive
DLL set, licenses, checksums, and clean Windows loading behavior. No
unverified DLL or model conversion is accepted as a shortcut.

The first Windows inference attempt confirmed that the raw model output
includes values outside `[0,1]`. The runtime now rejects non-finite or
implausibly large scores; a stable softmax extracts the face-skin class for
mask construction. Segmenter input and confidence-map scaling use bilinear
resampling (preprocessing identity `selfie-bilinear-square-v2`) to avoid
nearest-neighbour mask stair-stepping. Real fixtures now exercise inference,
face detection, and nonempty mask construction; no photographic mask has
passed visual review.

Remaining proof before production PE-2:

- Review real face detections, landmarks, segmentation masks, and retouched
  output. The new fixtures validate inference and nonempty masks, not mask
  accuracy or retouch quality.
- Acquire and review licensed real portrait fixtures spanning individuals,
  couples, groups, face scales, skin tones, lighting, rotation, glasses,
  facial hair, and occlusion.
- Add a dense feature parser or demonstrate that the current semantic mask and
  sparse protection are safe enough for the required cases. Do not infer safety
  from synthetic charts or model output dimensions.
- Continue validating tensor names, dimensions, preprocessing, output classes,
  coordinate transforms, and numerical stability across a broader real portrait
  suite.
- Confirm CPU-only operation, cancellation, bounded threads, deterministic
  post-processing, and resource cleanup.
- Repeat runtime build/fetch, checksums, notices, DLL dependency checks, and
  standalone extraction in CI for every release candidate.

Until these gates pass, skin enhancement ships only as an **Experimental**
feature, off by default; PE-1 colour styles remain the only supported
enhancement path.
