//go:build windows && amd64 && embedvision

package vision

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	xdraw "golang.org/x/image/draw"
)

// PE-3.0 detector evaluation against hand-annotated ground truth
// (testdata/eval-manifest.json). The photographs are public Commons files that
// are fetched by SHA-1 and never committed; set PE3_EVAL_DIR to the directory that
// holds them and optionally PE3_EVAL_OUT for overlays and a JSON report.

type evalImage struct {
	File  string       `json:"file"`
	Title string       `json:"title"`
	Tags  []string     `json:"tags"`
	Faces [][4]float64 `json:"faces"`
}

type evalManifest struct {
	Images []evalImage `json:"images"`
}

type evalResult struct {
	File       string   `json:"file"`
	Tags       []string `json:"tags"`
	Width      int      `json:"width"`
	Height     int      `json:"height"`
	Expected   int      `json:"expectedFaces"`
	Detected   int      `json:"detectedFaces"`
	TruePos    int      `json:"truePositives"`
	FalsePos   int      `json:"falsePositives"`
	FalseNeg   int      `json:"falseNegatives"`
	MeanIoU    float64  `json:"meanIoU"`
	Confidence []string `json:"confidences,omitempty"`
	Millis     int64    `json:"detectMillis"`
}

func evalCanonical(src image.Image) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 1280 && h <= 1280 {
		n := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(n, n.Bounds(), src, b.Min, draw.Src)
		return n
	}
	s := 1280 / float64(max(w, h))
	dst := image.NewNRGBA(image.Rect(0, 0, max(1, int(float64(w)*s+0.5)), max(1, int(float64(h)*s+0.5))))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	return dst
}

func iou(a, b image.Rectangle) float64 {
	i := a.Intersect(b)
	if i.Empty() {
		return 0
	}
	ia := float64(i.Dx() * i.Dy())
	return ia / (float64(a.Dx()*a.Dy()) + float64(b.Dx()*b.Dy()) - ia)
}

// matchFaces pairs detections with ground truth one-to-one, best IoU first. A
// pair needs IoU >= 0.3 (the annotation is a hand-drawn box, not pixel truth).
func matchFaces(gt, det []image.Rectangle) (tp int, sumIoU float64) {
	usedG, usedD := make([]bool, len(gt)), make([]bool, len(det))
	for {
		best, bg, bd := 0.3, -1, -1
		for gi, g := range gt {
			for di, d := range det {
				if usedG[gi] || usedD[di] {
					continue
				}
				if v := iou(g, d); v >= best {
					best, bg, bd = v, gi, di
				}
			}
		}
		if bg < 0 {
			return
		}
		usedG[bg], usedD[bd] = true, true
		tp++
		sumIoU += best
	}
}

func drawBox(img *image.NRGBA, r image.Rectangle, c color.NRGBA, width int) {
	for i := 0; i < width; i++ {
		rr := r.Inset(-i)
		for x := rr.Min.X; x < rr.Max.X; x++ {
			for _, y := range []int{rr.Min.Y, rr.Max.Y - 1} {
				if image.Pt(x, y).In(img.Bounds()) {
					img.SetNRGBA(x, y, c)
				}
			}
		}
		for y := rr.Min.Y; y < rr.Max.Y; y++ {
			for _, x := range []int{rr.Min.X, rr.Max.X - 1} {
				if image.Pt(x, y).In(img.Bounds()) {
					img.SetNRGBA(x, y, c)
				}
			}
		}
	}
}

type evalVariant struct {
	name string
	run  func(det *Detector, seg *Segmenter, img *image.NRGBA) ([]Face, error)
}

func TestDetectorEvaluationAgainstGroundTruth(t *testing.T) {
	root := os.Getenv("PE3_EVAL_DIR")
	if root == "" {
		t.Skip("PE3_EVAL_DIR is not set")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "eval-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man evalManifest
	if err := json.Unmarshal(raw, &man); err != nil {
		t.Fatal(err)
	}
	det, err := NewBundledDetector(2)
	if err != nil {
		t.Fatal(err)
	}
	defer det.Close()
	seg, err := NewBundledSegmenter(2)
	if err != nil {
		t.Fatal(err)
	}
	defer seg.Close()

	fullFrame := func(anchors []faceAnchor) func(*Detector, *Segmenter, *image.NRGBA) ([]Face, error) {
		return func(d *Detector, _ *Segmenter, img *image.NRGBA) ([]Face, error) {
			in, scale, px, py, err := LetterboxRGB(img)
			if err != nil {
				return nil, err
			}
			boxes, scores, err := d.Run(t.Context(), in)
			if err != nil {
				return nil, err
			}
			return decodeFacesWithAnchors(anchors, boxes, scores, img.Bounds(), scale, px, py)
		}
	}
	variants := []evalVariant{
		{"pe2-legacy-anchors-full-frame", fullFrame(legacyLayerMajorAnchors())},
		{"pe3-fixed-anchors-full-frame", fullFrame(blazeFaceAnchors())},
		{"pe3-fixed-anchors-tiled-unvalidated", func(d *Detector, _ *Segmenter, img *image.NRGBA) ([]Face, error) {
			return DetectFaces(t.Context(), d, img)
		}},
		{"pe3-shipped-tiled-skin-validated", func(d *Detector, s *Segmenter, img *image.NRGBA) ([]Face, error) {
			a, err := analyzeWith(t.Context(), img, d, s)
			return a.Faces, err
		}},
	}
	out := os.Getenv("PE3_EVAL_OUT")
	if out != "" {
		_ = os.MkdirAll(out, 0o755)
	}
	report := map[string][]evalResult{}
	for _, v := range variants {
		var tp, fp, fn, expected int
		for _, im := range man.Images {
			f, err := os.Open(filepath.Join(root, im.File))
			if err != nil {
				t.Fatalf("%s: %v", im.File, err)
			}
			src, _, err := image.Decode(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			canon := evalCanonical(src)
			b := canon.Bounds()
			start := time.Now()
			faces, err := v.run(det, seg, canon)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s/%s: %v", v.name, im.File, err)
			}
			var gt, got []image.Rectangle
			for _, g := range im.Faces {
				gt = append(gt, image.Rect(int(g[0]*float64(b.Dx())), int(g[1]*float64(b.Dy())), int(g[2]*float64(b.Dx())), int(g[3]*float64(b.Dy()))))
			}
			res := evalResult{File: im.File, Tags: im.Tags, Width: b.Dx(), Height: b.Dy(), Expected: len(gt), Detected: len(faces), Millis: elapsed.Milliseconds()}
			for _, fc := range faces {
				got = append(got, fc.Bounds)
				res.Confidence = append(res.Confidence, fmt.Sprintf("%.2f", fc.Confidence))
			}
			matched, sum := matchFaces(gt, got)
			res.TruePos, res.FalsePos, res.FalseNeg = matched, len(got)-matched, len(gt)-matched
			if matched > 0 {
				res.MeanIoU = sum / float64(matched)
			}
			tp, fp, fn, expected = tp+res.TruePos, fp+res.FalsePos, fn+res.FalseNeg, expected+res.Expected
			report[v.name] = append(report[v.name], res)
			if out != "" && (v.name == "pe3-shipped-tiled-skin-validated" || v.name == "pe2-legacy-anchors-full-frame") {
				ov := image.NewNRGBA(b)
				draw.Draw(ov, b, canon, b.Min, draw.Src)
				for _, g := range gt {
					drawBox(ov, g, color.NRGBA{0, 220, 0, 255}, 3)
				}
				for _, g := range got {
					drawBox(ov, g, color.NRGBA{255, 40, 40, 255}, 3)
				}
				if err := saveJPEG(filepath.Join(out, strings.TrimSuffix(im.File, ".jpg")+"-"+v.name+".jpg"), ov); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("%-30s %-46s expected=%d detected=%d TP=%d FP=%d FN=%d %v", v.name, im.File, res.Expected, res.Detected, res.TruePos, res.FalsePos, res.FalseNeg, elapsed.Round(time.Millisecond))
		}
		precision, recall := float64(tp)/float64(max(1, tp+fp)), float64(tp)/float64(max(1, expected))
		t.Logf("SUMMARY %-30s images=%d faces=%d TP=%d FP=%d FN=%d precision=%.3f recall=%.3f", v.name, len(man.Images), expected, tp, fp, fn, precision, recall)
	}
	if out != "" {
		b, _ := json.MarshalIndent(report, "", " ")
		if err := os.WriteFile(filepath.Join(out, "detector-evaluation.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Gate on the shipped configuration only. The one documented miss is a
	// monochrome portrait with a cap and deep shadow that BlazeFace Short Range does
	// not detect (it fails safe: no face, no retouch). Anything else, any false
	// positive, or an unexpected recovery of the known miss fails the test so the
	// documentation cannot drift from the evidence.
	knownMisses := map[string]bool{"old-man-imagicity-967.jpg": true}
	for _, r := range report["pe3-shipped-tiled-skin-validated"] {
		if r.FalsePos != 0 {
			t.Errorf("%s: %d false positive(s) in the shipped configuration", r.File, r.FalsePos)
		}
		switch {
		case r.FalseNeg != 0 && !knownMisses[r.File]:
			t.Errorf("%s: missed %d face(s) in the shipped configuration", r.File, r.FalseNeg)
		case r.FalseNeg == 0 && knownMisses[r.File]:
			t.Errorf("%s is now detected: remove it from the documented misses", r.File)
		}
	}
}
