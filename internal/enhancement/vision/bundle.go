package vision

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const (
	liteRTDLLSHA256 = "1d524da2745e407697f28d5a6f31f16876e581bfbd1d2d134147727dc01ba790"
	segmenterSHA256 = "c6748b1253a99067ef71f7e26ca71096cd449baefa8f101900ea23016507e0e0"
)

type runtimeAssetBytes struct {
	runtimeGzip []byte
	customGzip  []byte
	modelGzip   []byte
	customSHA   string
}

var (
	extractOnce sync.Once
	extracted   RuntimeFiles
	extractErr  error
)

// NewBundledSegmenter opens the version-pinned runtime and model embedded by
// the release build. A local development build without PE-2 assets reports
// unavailable; it never attempts a download.
func NewBundledSegmenter(threads int) (*Segmenter, error) {
	assets, ok := embeddedRuntimeAssets()
	if !ok {
		return nil, ErrUnavailable
	}
	extractOnce.Do(func() { extracted, extractErr = extractRuntimeAssets(assets) })
	if extractErr != nil {
		return nil, extractErr
	}
	return NewSegmenter(extracted, threads)
}

func extractRuntimeAssets(assets runtimeAssetBytes) (RuntimeFiles, error) {
	runtimeData, err := decompressAsset("LiteRT runtime", assets.runtimeGzip, 32<<20)
	if err != nil {
		return RuntimeFiles{}, err
	}
	customData, err := decompressAsset("MediaPipe custom operator", assets.customGzip, 16<<20)
	if err != nil {
		return RuntimeFiles{}, err
	}
	modelData, err := decompressAsset("Selfie Multiclass model", assets.modelGzip, 32<<20)
	if err != nil {
		return RuntimeFiles{}, err
	}
	if err := verifyBytes("LiteRT runtime", runtimeData, liteRTDLLSHA256); err != nil {
		return RuntimeFiles{}, err
	}
	if err := verifyBytes("MediaPipe custom operator", customData, assets.customSHA); err != nil {
		return RuntimeFiles{}, err
	}
	if err := verifyBytes("Selfie Multiclass model", modelData, segmenterSHA256); err != nil {
		return RuntimeFiles{}, err
	}
	setHash := liteRTDLLSHA256[:12] + "-" + assets.customSHA[:12] + "-" + segmenterSHA256[:12]
	base, err := os.UserCacheDir()
	if err != nil {
		return RuntimeFiles{}, fmt.Errorf("vision: locate local runtime cache: %w", err)
	}
	dir := filepath.Join(base, "ApexVoidPhotobooth", "skin-runtime", setHash)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return RuntimeFiles{}, fmt.Errorf("vision: create runtime cache: %w", err)
	}
	runtimePath, err := writeVerifiedAsset(dir, "libtensorflowlite_c-win.dll", runtimeData, liteRTDLLSHA256)
	if err != nil {
		return RuntimeFiles{}, err
	}
	customPath, err := writeVerifiedAsset(dir, "tflite_custom_ops.dll", customData, assets.customSHA)
	if err != nil {
		return RuntimeFiles{}, err
	}
	modelPath, err := writeVerifiedAsset(dir, "selfie_multiclass_256x256.tflite", modelData, segmenterSHA256)
	if err != nil {
		return RuntimeFiles{}, err
	}
	return RuntimeFiles{
		LibraryPath: runtimePath, CustomOpsPath: customPath, ModelPath: modelPath,
		LibrarySHA256: liteRTDLLSHA256, CustomOpsSHA256: assets.customSHA, ModelSHA256: segmenterSHA256,
	}, nil
}

func decompressAsset(label string, compressed []byte, limit int64) ([]byte, error) {
	if len(compressed) == 0 {
		return nil, fmt.Errorf("vision: embedded %s is empty", label)
	}
	r, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("vision: embedded %s is corrupt: %w", label, err)
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("vision: unpack %s: %w", label, err)
	}
	if len(b) == 0 || int64(len(b)) > limit {
		return nil, fmt.Errorf("vision: embedded %s exceeds size limit", label)
	}
	return b, nil
}

func writeVerifiedAsset(dir, name string, data []byte, expected string) (string, error) {
	path := filepath.Join(dir, name)
	if err := verifyLocalAsset(name, path, expected); err == nil {
		return path, nil
	}
	if err := verifyBytes(name, data, expected); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".runtime-*")
	if err != nil {
		return "", fmt.Errorf("vision: create temporary %s: %w", name, err)
	}
	tmpPath := tmp.Name()
	_, writeErr := tmp.Write(data)
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("vision: write %s: %w", name, err)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	// Windows rename cannot replace a pre-existing file; only remove the
	// corrupt entry in the version-specific cache directory.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("vision: replace cached %s: %w", name, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("vision: install %s: %w", name, err)
	}
	return path, nil
}
