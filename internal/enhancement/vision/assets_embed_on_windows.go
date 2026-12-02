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

//go:embed assets/manifest.json
var bundledAssetManifest []byte

type assetManifest struct {
	CustomOpsSHA256 string `json:"customOpsSha256"`
}

func embeddedRuntimeAssets() (runtimeAssetBytes, bool) {
	if len(bundledRuntimeGzip) == 0 || len(bundledCustomOpsGzip) == 0 || len(bundledSegmenterModelGzip) == 0 {
		return runtimeAssetBytes{}, false
	}
	var manifest assetManifest
	if err := json.Unmarshal(bundledAssetManifest, &manifest); err != nil || len(manifest.CustomOpsSHA256) != 64 {
		return runtimeAssetBytes{}, false
	}
	return runtimeAssetBytes{
		runtimeGzip: bundledRuntimeGzip,
		customGzip:  bundledCustomOpsGzip,
		modelGzip:   bundledSegmenterModelGzip,
		customSHA:   manifest.CustomOpsSHA256,
	}, true
}
