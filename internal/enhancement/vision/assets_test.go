package vision

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecompressAssetEnforcesFormatAndLimit(t *testing.T) {
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	if _, err := w.Write([]byte("portrait model")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := decompressAsset("fixture", compressed.Bytes(), 64)
	if err != nil || string(got) != "portrait model" {
		t.Fatalf("decompressAsset = %q, %v", got, err)
	}
	if _, err := decompressAsset("fixture", compressed.Bytes(), 4); err == nil {
		t.Fatal("accepted content over the configured size limit")
	}
	if _, err := decompressAsset("fixture", []byte("not gzip"), 64); err == nil {
		t.Fatal("accepted corrupt compressed content")
	}
}

func TestWriteVerifiedAssetRepairsCorruptCacheEntry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "asset.bin")
	if err := os.WriteFile(path, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	data := []byte("verified content")
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	got, err := writeVerifiedAsset(dir, "asset.bin", data, want)
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("path = %q, want %q", got, path)
	}
	contents, err := os.ReadFile(got)
	if err != nil || !bytes.Equal(contents, data) {
		t.Fatalf("repaired cache entry = %q, %v", contents, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := writeVerifiedAsset(dir, "asset.bin", []byte("wrong"), want); err == nil {
		t.Fatal("accepted unverified asset bytes")
	}
}

func TestVerifyLocalAssetChecksContentsAndRegularFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "asset.bin")
	contents := []byte("pinned model fixture")
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(contents)
	want := hex.EncodeToString(sum[:])
	if err := verifyLocalAsset("fixture", path, want); err != nil {
		t.Fatalf("valid asset rejected: %v", err)
	}
	if err := verifyLocalAsset("fixture", path, strings.Repeat("0", 64)); err == nil {
		t.Fatal("asset with a different checksum was accepted")
	}
	if err := verifyLocalAsset("fixture", dir, want); err == nil {
		t.Fatal("directory was accepted as an asset")
	}
}

func TestVerifyLocalAssetRejectsInvalidDigestAndMissingFiles(t *testing.T) {
	if err := verifyLocalAsset("fixture", "missing.bin", "not-a-digest"); err == nil {
		t.Fatal("invalid digest was accepted")
	}
	path := filepath.Join(t.TempDir(), "missing.bin")
	if err := verifyLocalAsset("fixture", path, strings.Repeat("a", 64)); err == nil {
		t.Fatal("missing file was accepted")
	}
}
