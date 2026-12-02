package vision

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const maxRuntimeAssetBytes = 64 << 20

//go:embed vendor/APACHE-2.0.txt
var apacheLicense string

// ThirdPartyNotices returns the license text for the LiteRT runtime, model,
// and MediaPipe custom operator included in PE-2 portable builds.
func ThirdPartyNotices() string {
	if _, ok := embeddedRuntimeAssets(); !ok {
		return ""
	}
	return "LiteRT / TensorFlow Lite, MediaPipe models and MediaPipe custom operator\n" +
		"Copyright Google LLC, The TensorFlow Authors, The MediaPipe Authors, and flutter_litert contributors.\n" +
		"Runtime source: https://github.com/google-ai-edge/flutter_litert/tree/f31048612092d3eceaad4a034d88248a6c909678\n" +
		"MediaPipe Selfie Multiclass 256x256 float32 v1 model SHA-256: " + segmenterSHA256 + "\n" +
		"Model card: MediaPipe Model Card Multiclass Segmentation\n" +
		"https://storage.googleapis.com/mediapipe-assets/Model%20Card%20Multiclass%20Segmentation.pdf\n" +
		"MediaPipe BlazeFace Short Range float16 v1 model SHA-256: " + detectorSHA256 + "\n" +
		"Model card: MediaPipe BlazeFace Model Card (Short Range)\n" +
		"https://storage.googleapis.com/mediapipe-assets/MediaPipe%20BlazeFace%20Model%20Card%20%28Short%20Range%29.pdf\n" +
		"\n\n" + apacheLicense
}

func verifyLocalAsset(label, path, expected string) error {
	if path == "" || expected == "" || len(expected) != 64 {
		return fmt.Errorf("vision: %s path or expected SHA-256 is missing", label)
	}
	for _, c := range expected {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return fmt.Errorf("vision: %s expected SHA-256 is invalid", label)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("vision: %s asset unavailable: %w", label, err)
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxRuntimeAssetBytes {
		return fmt.Errorf("vision: %s asset has invalid type or size", label)
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("vision: open %s: %w", label, err)
	}
	h := sha256.New()
	_, copyErr := io.Copy(h, io.LimitReader(f, maxRuntimeAssetBytes+1))
	closeErr := f.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return fmt.Errorf("vision: hash %s: %w", label, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != expected {
		return fmt.Errorf("vision: %s SHA-256 mismatch", label)
	}
	return nil
}

func verifyBytes(label string, data []byte, expected string) error {
	if len(data) == 0 || len(data) > maxRuntimeAssetBytes {
		return fmt.Errorf("vision: %s has invalid size", label)
	}
	if len(expected) != 64 {
		return fmt.Errorf("vision: %s expected SHA-256 is invalid", label)
	}
	for _, c := range expected {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return fmt.Errorf("vision: %s expected SHA-256 is invalid", label)
		}
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != expected {
		return fmt.Errorf("vision: %s SHA-256 mismatch", label)
	}
	return nil
}
