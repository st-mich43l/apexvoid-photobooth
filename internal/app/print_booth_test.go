package app

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/printing"
)

// PR #79 (booth device reliability) shipped without tests. These cover its print
// behaviour: the paper chosen for a finished frame, and the difference between a
// definite print failure and a spooler outcome that is genuinely unknown.

var boothPapers = []printing.Paper{
	{ID: 119, Name: "4x6 in", WidthIn: 4, HeightIn: 6},
	{ID: 120, Name: "5x7 in", WidthIn: 5, HeightIn: 7},
	{ID: 121, Name: "6x8 in", WidthIn: 6, HeightIn: 8},
}

func TestBoothPaperChoosesAPaperThatHoldsTheFinishedFrame(t *testing.T) {
	for _, tc := range []struct {
		name      string
		papers    []printing.Paper
		preferred string
		w, h      float64
		want      string
	}{
		{"saved size fits: kept even when a smaller one would also fit", boothPapers, "5x7 in", 4, 6, "5x7 in"},
		{"saved size fits in the other orientation", boothPapers, "4x6 in", 6, 4, "4x6 in"},
		{"saved size too small: smallest paper that fits", boothPapers, "4x6 in", 5, 7, "5x7 in"},
		{"saved size unknown to this printer: smallest that fits", boothPapers, "3.5x5 in", 2, 6, "4x6 in"},
		{"nothing fits: the largest, so the fit mode scales down", boothPapers, "4x6 in", 8, 10, "6x8 in"},
		{"paper list in any order", []printing.Paper{boothPapers[2], boothPapers[0], boothPapers[1]}, "", 4.5, 6.5, "5x7 in"},
		{"two-up strip pair (4x6) fits 4x6", boothPapers, "5x7 in", 4, 6, "5x7 in"},
		{"zero-size entries are ignored", []printing.Paper{{Name: "broken"}, boothPapers[0]}, "broken", 2, 6, "4x6 in"},
		{"no papers reported: the configured name stays", nil, "4x6 in", 2, 6, "4x6 in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := boothPaper(tc.papers, tc.preferred, tc.w, tc.h); got != tc.want {
				t.Fatalf("boothPaper = %q, want %q", got, tc.want)
			}
		})
	}
}

func boothPrint(t *testing.T, frame, savedPaper, twoUp string) (*Service, *fakePrinter, string) {
	t.Helper()
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	shootWith(t, s, frame, "", "")
	done := finish(t, s)
	cfg := s.settings.Get()
	cfg.PrinterName, cfg.PrintPaper, cfg.PrintTwoUp = "Lab", savedPaper, twoUp
	if err := s.settings.Save(cfg); err != nil {
		t.Fatal(err)
	}
	return s, printerOf(t, s), done.ResultID
}

func TestPrintResultCorrectsAStaleSavedPaperToTheFinishedFrame(t *testing.T) {
	// 2x6 strip, saved paper this printer does not offer, two-up off -> smallest that holds it
	s, fp, id := boothPrint(t, "plain.strip4", "3.5x5 in", "off")
	if _, err := s.PrintResult(id, "tap"); err != nil {
		t.Fatal(err)
	}
	if fp.n() != 1 || fp.submits[0].Paper.Name != "4x6 in" {
		t.Fatalf("submitted %d jobs, paper %+v", fp.n(), fp.submits)
	}
}

func TestPrintResultKeepsAPaperThatAlreadyFits(t *testing.T) {
	s, fp, id := boothPrint(t, "plain.sheet4", "5x7 in", "off")
	if _, err := s.PrintResult(id, "tap"); err != nil {
		t.Fatal(err)
	}
	if fp.n() != 1 || fp.submits[0].Paper.Name != "5x7 in" {
		t.Fatalf("a 4x6 sheet on the saved 5x7 paper must stay on 5x7: %+v", fp.submits)
	}
}

func TestPrintResultTwoUpOnlyAppliesToStripsAndNeverToASheet(t *testing.T) {
	s, fp, id := boothPrint(t, "plain.sheet4", "4x6 in", "on")
	if _, err := s.PrintResult(id, "tap"); err != nil {
		t.Fatal(err)
	}
	if img := decodeJPEG(t, fp.files[0]); img.Bounds().Dx() == 2*1200 || img.Bounds().Dx() > 1300 {
		t.Fatalf("a 4x6 sheet must not be doubled, got %v", img.Bounds())
	}
}

func TestPrintResultReportsADefiniteFailureAsNotSent(t *testing.T) {
	s, fp, id := boothPrint(t, "plain.strip4", "4x6 in", "off")
	fp.failWith = errors.New("driver rejected the page size")
	_, err := s.PrintResult(id, "tap")
	if err == nil {
		t.Fatal("a rejected submission must be an error")
	}
	if strings.Contains(strings.ToLower(err.Error()), "status is unknown") {
		t.Fatalf("a job the spooler never accepted must not be reported as possibly printing: %v", err)
	}
	if fp.n() != 0 {
		t.Fatalf("nothing should have been recorded as printed, got %d", fp.n())
	}
}

func TestPrintResultReportsAnUncertainSpoolerOutcomeAsUnknown(t *testing.T) {
	s, fp, id := boothPrint(t, "plain.strip4", "4x6 in", "off")
	fp.failWith, fp.failNative = errors.New("connection to the spooler dropped"), "77"
	_, err := s.PrintResult(id, "tap")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "print submission status is unknown") {
		t.Fatalf("the frontend recognises this phrase to avoid inviting a blind retry: %v", err)
	}
	// an uncertain job must not be silently re-sent by the same guest action
	fp.failWith, fp.failNative = nil, ""
	if _, err := s.PrintResult(id, "another-tap"); err == nil || fp.n() != 0 {
		t.Fatalf("a second guest action after an uncertain outcome must not print: err=%v n=%d", err, fp.n())
	}
}

// PR #79 moved the review grid to thumbnails. When a thumbnail is missing or
// empty the server must fall back to the preview and then to the original, so a
// card never stays blank because a derivative was not written.
func TestThumbnailFallsBackToPreviewThenOriginalThenNotFound(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	_ = s.StartPreview()
	_ = s.StartShooting(frameFor(1), "", "")
	sn := waitShoot(t, s, capture.Review)
	id := sn.Taken[0].MediaID
	base, tok := s.httpd.base, s.httpd.token
	fetch := func(kind string) (int, []byte) {
		resp, err := http.Get(base + "/media/" + id + "/" + kind + "?t=" + tok)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	path := func(kind string) string {
		p, err := s.store.FilePath(id, kind)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	status, thumb := fetch("thumb")
	if status != 200 || len(thumb) == 0 {
		t.Fatalf("thumbnail: %d, %d bytes", status, len(thumb))
	}
	_, preview := fetch("preview")
	_, original := fetch("original")
	if len(thumb) >= len(original) {
		t.Fatalf("the thumbnail (%d bytes) should be much smaller than the original (%d)", len(thumb), len(original))
	}
	// an empty thumbnail falls back to the preview
	if err := os.WriteFile(path("thumb"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if status, got := fetch("thumb"); status != 200 || !bytes.Equal(got, preview) {
		t.Fatalf("empty thumbnail should serve the preview: %d, %d bytes", status, len(got))
	}
	// a missing thumbnail and an empty preview fall back to the original
	_ = os.Remove(path("thumb"))
	if err := os.WriteFile(path("preview"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if status, got := fetch("thumb"); status != 200 || !bytes.Equal(got, original) {
		t.Fatalf("no thumbnail and no preview should serve the original: %d, %d bytes", status, len(got))
	}
	// nothing at all is a clean 404, never a blank 200
	_ = os.Remove(path("original"))
	if status, _ := fetch("thumb"); status != http.StatusNotFound {
		t.Fatalf("a photo with no files must be 404, got %d", status)
	}
}
