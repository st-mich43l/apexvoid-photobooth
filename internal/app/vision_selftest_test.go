package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSkinRuntimeSelfTestReportsMissingBundledAssets(t *testing.T) {
	reportPath := filepath.Join(t.TempDir(), "vision.json")
	if code := SkinRuntimeSelfTest([]string{reportPath}); code == 0 {
		t.Fatal("a build without embedded PE-2 assets reported a passing runtime test")
	}
	b, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	var report visionSelfTestReport
	if err := json.Unmarshal(b, &report); err != nil {
		t.Fatal(err)
	}
	if report.OK || report.Failure == "" || !report.SyntheticInput {
		t.Fatalf("unexpected unavailable runtime report: %+v", report)
	}
}
