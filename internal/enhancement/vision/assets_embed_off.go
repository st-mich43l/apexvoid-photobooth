//go:build !embedvision || !windows || !amd64

package vision

func embeddedRuntimeAssets() (runtimeAssetBytes, bool) { return runtimeAssetBytes{}, false }
