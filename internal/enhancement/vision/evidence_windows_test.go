//go:build windows && amd64 && embedvision

package vision

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	_ "image/jpeg"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
)

// TestPhotographicEvidence renders every evaluation photograph through the shipped
// analysis and the Natural / Soft / Studio profiles, and writes same-source
// comparisons, face-detail crops, skin-mask and detector overlays and objective
// metrics for human review. It asserts only structural facts (exact preservation
// outside the mask); it does NOT claim that the results look good.
//
//	PE3_EVAL_DIR  directory with the photographs (see testdata/eval-manifest.json)
//	PE3_EVAL_OUT  output directory (the report goes to <out>/evidence)
type featureDelta struct {
	Pixels int     `json:"pixels"`
	Mean   float64 `json:"meanAbsLumaChange"`
}

type profileMetrics struct {
	Profile           string       `json:"profile"`
	MeanChangeInMask  float64      `json:"meanAbsChangeInsideMask"`
	ChangedOutside    int          `json:"pixelsChangedOutsideMask"`
	DarkFeatures      featureDelta `json:"darkFeaturesInFaceBox"`   // lashes, brows, beard, hair, glasses frames, pupils
	BrightFeatures    featureDelta `json:"brightFeaturesInFaceBox"` // teeth, specular highlights, glasses glare
	RedFeatures       featureDelta `json:"redFeaturesInFaceBox"`    // lips, blemish-free red makeup
	ProcessingMillis  int64        `json:"processingMillis"`
	ChangedMaskPixels int          `json:"changedMaskPixels"`
}

type evidenceEntry struct {
	File           string           `json:"file"`
	Tags           []string         `json:"tags"`
	Width          int              `json:"width"`
	Height         int              `json:"height"`
	ExpectedFaces  int              `json:"expectedFaces"`
	DetectedFaces  int              `json:"detectedFaces"`
	SkinSupport    []float32        `json:"skinSupport"`
	MaskCoverage   float64          `json:"maskCoveragePercent"`
	AnalysisMillis int64            `json:"analysisMillis"`
	Profiles       []profileMetrics `json:"profiles"`
}

func luma(c color.NRGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

func measureProfile(src, out *image.NRGBA, mask *image.Gray, faces []Face) profileMetrics {
	var m profileMetrics
	var sumIn float64
	var nIn int
	b := src.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a, c := src.NRGBAAt(x, y), out.NRGBAAt(x, y)
			d := math.Abs(float64(a.R)-float64(c.R)) + math.Abs(float64(a.G)-float64(c.G)) + math.Abs(float64(a.B)-float64(c.B))
			if mask.GrayAt(x, y).Y == 0 {
				if d != 0 {
					m.ChangedOutside++
				}
				continue
			}
			sumIn += d / 3
			nIn++
			if d != 0 {
				m.ChangedMaskPixels++
			}
		}
	}
	if nIn > 0 {
		m.MeanChangeInMask = sumIn / float64(nIn)
	}
	var dark, bright, red struct {
		n   int
		sum float64
	}
	for _, f := range faces {
		for y := f.Bounds.Min.Y; y < f.Bounds.Max.Y; y++ {
			for x := f.Bounds.Min.X; x < f.Bounds.Max.X; x++ {
				if !image.Pt(x, y).In(b) {
					continue
				}
				a, c := src.NRGBAAt(x, y), out.NRGBAAt(x, y)
				dl := math.Abs(luma(a) - luma(c))
				switch l := luma(a); {
				case l < 60:
					dark.n++
					dark.sum += dl
				case l > 225:
					bright.n++
					bright.sum += dl
				}
				if int(a.R) > int(a.G)+45 && int(a.R) > int(a.B)+30 && luma(a) < 170 {
					red.n++
					red.sum += dl
				}
			}
		}
	}
	mean := func(n int, s float64) float64 {
		if n == 0 {
			return 0
		}
		return s / float64(n)
	}
	m.DarkFeatures = featureDelta{dark.n, mean(dark.n, dark.sum)}
	m.BrightFeatures = featureDelta{bright.n, mean(bright.n, bright.sum)}
	m.RedFeatures = featureDelta{red.n, mean(red.n, red.sum)}
	return m
}

func TestPhotographicEvidence(t *testing.T) {
	root, out := os.Getenv("PE3_EVAL_DIR"), os.Getenv("PE3_EVAL_OUT")
	if root == "" || out == "" {
		t.Skip("PE3_EVAL_DIR and PE3_EVAL_OUT are not set")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "eval-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man evalManifest
	if err := json.Unmarshal(raw, &man); err != nil {
		t.Fatal(err)
	}
	analyzer, err := NewBundledAnalyzer(2)
	if err != nil {
		t.Fatal(err)
	}
	defer analyzer.Close()
	evidence := filepath.Join(out, "evidence")
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	engine := enhancement.New(enhancement.Options{Workers: 1, MaxConcurrent: 1})
	var report []evidenceEntry
	for _, im := range man.Images {
		f, err := os.Open(filepath.Join(root, im.File))
		if err != nil {
			t.Fatal(err)
		}
		decoded, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		canon := evalCanonical(decoded)
		b := canon.Bounds()
		start := time.Now()
		analysis, err := analyzer.Analyze(context.Background(), canon)
		if err != nil {
			t.Fatalf("%s: %v", im.File, err)
		}
		entry := evidenceEntry{File: im.File, Tags: im.Tags, Width: b.Dx(), Height: b.Dy(), ExpectedFaces: len(im.Faces), DetectedFaces: len(analysis.Faces), AnalysisMillis: time.Since(start).Milliseconds()}
		for _, fc := range analysis.Faces {
			entry.SkinSupport = append(entry.SkinSupport, fc.SkinSupport)
		}
		results := map[string]image.Image{"Original": canon}
		if analysis.SkinMask != nil {
			var on int
			for _, v := range analysis.SkinMask.Pix {
				if v != 0 {
					on++
				}
			}
			entry.MaskCoverage = 100 * float64(on) / float64(len(analysis.SkinMask.Pix))
			regions := make([]image.Rectangle, 0, len(analysis.Faces))
			for _, fc := range analysis.Faces {
				regions = append(regions, fc.Bounds)
			}
			for _, id := range []string{"natural", "soft", "studio"} {
				profile, _ := enhancement.BeautyProfile(id)
				t0 := time.Now()
				res, err := engine.ProcessWithSkinRegions(context.Background(), canon, enhancement.Config{Beauty: profile}, analysis.SkinMask, regions)
				if err != nil {
					t.Fatalf("%s/%s: %v", im.File, id, err)
				}
				outImg := asNRGBA(res)
				pm := measureProfile(canon, outImg, analysis.SkinMask, analysis.Faces)
				pm.Profile, pm.ProcessingMillis = id, time.Since(t0).Milliseconds()
				if pm.ChangedOutside != 0 {
					t.Errorf("%s/%s changed %d pixels outside the skin mask", im.File, id, pm.ChangedOutside)
				}
				entry.Profiles = append(entry.Profiles, pm)
				results[string(id[0]-32)+id[1:]] = outImg
			}
			if err := writePortraitEvidence(evidence, im.File, canon, results, analysis.SkinMask, analysis.Faces); err != nil {
				t.Fatal(err)
			}
		}
		report = append(report, entry)
		t.Logf("%-46s faces=%d/%d mask=%.1f%% analysis=%dms", im.File, entry.DetectedFaces, entry.ExpectedFaces, entry.MaskCoverage, entry.AnalysisMillis)
	}
	data, _ := json.MarshalIndent(report, "", " ")
	if err := os.WriteFile(filepath.Join(evidence, "evidence-metrics.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}
