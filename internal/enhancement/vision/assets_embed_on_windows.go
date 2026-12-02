//go:build embedvision && windows && amd64

package vision

import (
	_ "embed"
	"encoding/json"
)

// These assets are fetched from pinned upstreams and compressed by the
// Windows CI job. They are data in the portable executable, never downloaded
// by the application at startup.
//
//go:embed assets/libtensorflowlite_c-win.dll.gz
var bundledRuntimeGzip []byte

//go:embed assets/tflite_custom_ops.dll.gz
var bundledCustomOpsGzip []byte

//go:embed assets/selfie_multiclass_256x256.tflite.gz
var bundledSegmenterModelGzip []byte

//go:embed assets/blaze_face_short_range.tflite.gz
var bundledDetectorModelGzip []byte

//go:embed assets/manifest.json
var bundledAssetManifest []byte

type assetManifest struct {
	CustomOpsSHA256 string `json:"customOpsSha256"`
	RuntimeSHA256   string `json:"runtimeSha256"`
	ModelSHA256     string `json:"modelSha256"`
	DetectorSHA256  string `json:"detectorSha256"`
}

func embeddedRuntimeAssets() (runtimeAssetBytes, bool) {
	if len(bundledRuntimeGzip) == 0 || len(bundledCustomOpsGzip) == 0 || len(bundledSegmenterModelGzip) == 0 || len(bundledDetectorModelGzip) == 0 {
		return runtimeAssetBytes{}, false
	}
	var manifest assetManifest
	if err := json.Unmarshal(bundledAssetManifest, &manifest); err != nil ||
		manifest.CustomOpsSHA256 == "" || manifest.RuntimeSHA256 != liteRTDLLSHA256 ||
		manifest.ModelSHA256 != segmenterSHA256 || manifest.DetectorSHA256 != detectorSHA256 {
		return runtimeAssetBytes{}, false
	}
	return runtimeAssetBytes{
		runtimeGzip:  bundledRuntimeGzip,
		customGzip:   bundledCustomOpsGzip,
		modelGzip:    bundledSegmenterModelGzip,
		detectorGzip: bundledDetectorModelGzip,
		customSHA:    manifest.CustomOpsSHA256,
	}, true
}
