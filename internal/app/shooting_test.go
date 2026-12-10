package app

import (
	"errors"
	"image"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/printing"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
	"github.com/st-mich43l/apexvoid-photobooth/internal/templates"
)

// shootingApp is an app with the simulated camera showing the calibration grid at the given sizes, live view on.
func shootingApp(t *testing.T, still, live [2]int) *Service {
	t.Helper()
	s, _, _ := newTestApp(t)
	s.mock.Grid = true
	s.mock.Width, s.mock.Height, s.mock.LiveWidth, s.mock.LiveHeight = still[0], still[1], live[0], live[1]
	connectMock(t, s)
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	until(t, "a live frame", func() bool { w, _ := s.liveSize(s.mgr.Status()); return w == live[0] })
	return s
}

// shoot takes the session's photographs from the preview shootingApp already started.
func shootNow(t *testing.T, s *Service, frame string) capture.Snapshot {
	t.Helper()
	if err := s.StartShooting(frame, "", ""); err != nil {
		t.Fatal(err)
	}
	return waitShoot(t, s, capture.Review)
}

func area(t *testing.T, s *Service, frame string) ShootingArea {
	t.Helper()
	a, err := s.ShootingArea(frame, "")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func nearRect(a, b templates.NormRect) bool {
	return math.Abs(a.X-b.X) < 2e-3 && math.Abs(a.Y-b.Y) < 2e-3 && math.Abs(a.W-b.W) < 2e-3 && math.Abs(a.H-b.H) < 2e-3
}

func has(a ShootingArea, code string) bool {
	return strings.Contains(" "+strings.Join(a.Warnings, " ")+" ", " "+code+" ")
}

func TestShootingAreaFollowsTheCameraAndTheFrame(t *testing.T) {
	s := shootingApp(t, [2]int{1500, 1000}, [2]int{600, 400})
	a := area(t, s, "plain.strip2")
	if a.FromSession || a.Camera.Mapping != mappingSimulated || a.Camera.StillSource != stillAssumed || a.Camera.StillWidth != 600 {
		t.Fatalf("%+v", a.Camera)
	}
	if a.Guide == nil || a.Guide.Clipped || !nearRect(a.Guide.Rect, a.Area.Safe) || math.Abs(a.LiveAspect-1.5) > 1e-9 || len(a.Warnings) != 0 {
		t.Fatalf("%+v %v", a.Guide, a.Warnings)
	}
	// two-photo strip windows are portrait: about 47 % of the width of a 3:2 picture
	if math.Abs(a.Area.Safe.W-0.472) > 0.003 || a.Area.Safe.H != 1 {
		t.Fatalf("%+v", a.Area.Safe)
	}
	// choosing another frame before shooting changes the area
	if b := area(t, s, "plain.strip4"); math.Abs(b.Area.Safe.W-0.944) > 0.003 {
		t.Fatalf("%+v", b.Area.Safe)
	}
	if _, err := s.ShootingArea("no-such-frame", ""); err == nil {
		t.Fatal("an unknown frame has no area")
	}
	if _, err := s.ShootingArea("white-minimal.strip3", ""); err == nil {
		t.Fatal("a frame that is not offered has no area for guests")
	}
}

func TestTheSessionFrameIsFrozenAndOutlivesEditsAndRecovery(t *testing.T) {
	s := shootingApp(t, [2]int{1500, 1000}, [2]int{600, 400})
	st := s.settings.Get()
	st.Shots, st.CountdownSeconds = 8, 1
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	before := area(t, s, "plain.single")
	if err := s.StartShooting("plain.single", "", ""); err != nil {
		t.Fatal(err)
	}
	// eight candidates for one window: the area never depends on which one is being taken
	seen := map[int]templates.NormRect{}
	for s.ShootState().State != capture.Review {
		sn := s.ShootState()
		a := area(t, s, "plain.strip4") // a different frame is ignored while a session is on screen
		if now := s.ShootState(); now.Slot == sn.Slot && sn.SessionID != "" && a.FromSession {
			seen[sn.Slot] = a.Guide.Rect
		}
		time.Sleep(time.Millisecond)
	}
	if len(seen) < 6 {
		t.Fatalf("looked during only %d captures", len(seen))
	}
	for slot, r := range seen {
		if !nearRect(r, before.Guide.Rect) {
			t.Fatalf("capture %d: %+v, want %+v", slot, r, before.Guide.Rect)
		}
	}
	// the operator disables the frame and changes the resolution: the session keeps its own
	if err := s.SetFrameEnabled("plain.single", false); err != nil {
		t.Fatal(err)
	}
	st = s.settings.Get()
	st.OutputDPI = 600
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	a := area(t, s, "anything")
	if !a.FromSession || a.FrameID != "plain.single" || a.DPI != 300 || a.Camera.StillSource != stillCaptured || a.Camera.StillWidth != 1500 {
		t.Fatalf("%+v", a)
	}
	// the camera is unplugged and plugged in again during review
	s.mock.SetPresent(false)
	s.mock.Last().Unplug()
	until(t, "the loss", func() bool { return s.mgr.Status().Reconnecting })
	if a = area(t, s, ""); !a.FromSession || a.Guide != nil && a.FrameID != "plain.single" {
		t.Fatalf("%+v", a)
	}
	s.mock.SetPresent(true)
	until(t, "a live frame again", func() bool { return area(t, s, "").Guide != nil })
	if a = area(t, s, ""); !nearRect(a.Guide.Rect, before.Guide.Rect) {
		t.Fatalf("%+v after reconnecting, %+v before", a.Guide.Rect, before.Guide.Rect)
	}
	// the next guest gets their own frame
	if err := s.CancelShooting(); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetShooting(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	until(t, "preview", func() bool { return area(t, s, "plain.strip4").Guide != nil })
	if b := area(t, s, "plain.strip4"); b.FromSession || b.FrameID != "plain.strip4" || b.DPI != 600 {
		t.Fatalf("%+v", b)
	}
}

func TestShapesThatDoNotMatchDrawNothingUntilMeasured(t *testing.T) {
	// photographs 4:3, live picture 3:2: which part of one the other shows is not knowable from the sizes
	s := shootingApp(t, [2]int{1200, 900}, [2]int{600, 400})
	if a := area(t, s, "plain.strip4"); a.Camera.StillSource != stillAssumed || a.Guide == nil {
		t.Fatalf("before a photograph exists the live shape is all there is: %+v", a.Camera)
	}
	shootNow(t, s, "plain.strip4")
	a := area(t, s, "")
	if a.Camera.StillSource != stillCaptured || !has(a, warnShapeMismatch) || has(a, warnRotation) || a.Guide != nil {
		t.Fatalf("%+v %v", a.Camera, a.Warnings)
	}
	// the operator measures: the live picture shows the full width and the middle 8/9 of the height
	view := settings.CameraView{Calibrated: true, FOVX: 0, FOVY: 1.0 / 18, FOVW: 1, FOVH: 8.0 / 9}
	if err := s.SetCameraView(a.Camera.ID, view); err != nil {
		t.Fatal(err)
	}
	b := area(t, s, "")
	if b.Camera.Mapping != mappingCalibrated || b.Guide == nil || has(b, warnShapeMismatch) {
		t.Fatalf("%+v %v", b.Camera, b.Warnings)
	}
	want, _ := templates.LiveView{FOV: templates.NormRect{Y: 1.0 / 18, W: 1, H: 8.0 / 9}}.OnPreview(b.Area.Safe)
	if !nearRect(b.Guide.Rect, want) || !b.Guide.Clipped {
		t.Fatalf("%+v want %+v", b.Guide, want)
	}
	// and removes the measurement again
	if err := s.SetCameraView(a.Camera.ID, settings.CameraView{}); err != nil {
		t.Fatal(err)
	}
	if c := area(t, s, ""); c.Guide != nil || len(s.settings.Get().CameraViews) != 0 {
		t.Fatalf("%+v", c.Camera)
	}
}

func TestAPortraitCameraNeedsItsLivePictureTurned(t *testing.T) {
	s := shootingApp(t, [2]int{1000, 1500}, [2]int{600, 400})
	shootNow(t, s, "plain.strip4")
	a := area(t, s, "")
	if !has(a, warnShapeMismatch) || !has(a, warnRotation) || a.Guide != nil {
		t.Fatalf("%+v %v", a.Camera, a.Warnings)
	}
	if err := s.SetCameraView(a.Camera.ID, settings.CameraView{Rotate: 90}); err != nil {
		t.Fatal(err)
	}
	st := s.settings.Get()
	st.PreviewMirror = true
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	b := area(t, s, "")
	if b.Camera.Rotate != 90 || math.Abs(b.LiveAspect-2.0/3) > 1e-9 || b.Guide == nil || !b.Camera.Mirrored {
		t.Fatalf("%+v %v %v", b.Camera, b.Warnings, b.LiveAspect)
	}
	if !nearRect(b.Guide.Rect, templates.NormRect{X: 1 - b.Area.Safe.X - b.Area.Safe.W, Y: b.Area.Safe.Y, W: b.Area.Safe.W, H: b.Area.Safe.H}) {
		t.Fatalf("mirrored: %+v of %+v", b.Guide.Rect, b.Area.Safe)
	}
	// a value that is not a quarter turn is repaired, not saved
	if err := s.SetCameraView(a.Camera.ID, settings.CameraView{Rotate: 45}); err != nil {
		t.Fatal(err)
	}
	if got := s.settings.Get().CameraViews[a.Camera.ID].Rotate; got != 0 {
		t.Fatalf("rotate = %d", got)
	}
}

// saveMixed stores a custom frame whose two windows share nothing.
func saveMixed(t *testing.T, s *Service) FrameView {
	t.Helper()
	d, err := s.NewFrameDraft("plain.strip2", "Apart")
	if err != nil {
		t.Fatal(err)
	}
	d.Enabled = true
	d.Slots = []templates.Slot{{X: 0, Y: 0, W: 2, H: 0.4, Photo: 0, FocusY: 0.001}, {X: 0, Y: 1, W: 2, H: 0.4, Photo: 1, FocusY: 1}}
	v, err := s.SaveFrame(d)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAFrameWithNoCommonAreaSaysSo(t *testing.T) {
	s := shootingApp(t, [2]int{1500, 1000}, [2]int{600, 400})
	v := saveMixed(t, s)
	if len(v.Warnings) != 1 || v.Warnings[0] != warnNoCommonArea {
		t.Fatalf("the builder must be told: %v", v.Warnings)
	}
	for _, f := range s.ListFrames(false).Frames {
		if f.Builtin && len(f.Warnings) != 0 {
			t.Errorf("%s: %v", f.ID, f.Warnings)
		}
	}
	if a := area(t, s, v.ID); a.Guide != nil || !has(a, warnNoCommonArea) || a.Area.Mode != templates.AreaNone {
		t.Fatalf("%+v %v", a.Guide, a.Warnings)
	}
}

func TestPrintPlacementIsNotAHiddenSecondCrop(t *testing.T) {
	s := shootingApp(t, [2]int{1500, 1000}, [2]int{600, 400})
	for _, layout := range []string{"strip2", "strip3", "strip4", "twoup4", "sheet2", "sheet4", "sheet6", "p57", "single"} {
		f := s.tpl.Get("plain." + layout)
		w, h := f.PixelSize()
		g := printing.GeometryFor(printing.Paper{Name: "x", WidthIn: f.WidthIn, HeightIn: f.HeightIn}, printing.Portrait, 300, 0)
		if p := printing.PlanPage(w, h, 300, g, printing.FitPrintable); p.CroppedPct != 0 || p.Src.Dx() != w || p.Src.Dy() != h {
			t.Errorf("%s: the default placement prints the whole composition: %+v", layout, p)
		}
	}
	if has(area(t, s, "plain.strip4"), warnPrintFill) {
		t.Fatal("fit does not crop")
	}
	st := s.settings.Get()
	st.PrintFit = "fill"
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	if !has(area(t, s, "plain.strip4"), warnPrintFill) {
		t.Fatal("fill can cut the composition and must be said")
	}
}

// Enhancement shrinks large captures before the compositor sees them; the window must still show the same part.
func TestEnhancementShrinkingDoesNotMoveTheCrop(t *testing.T) {
	grid := media.CalibrationGrid(4001, 2667) // sizes that do not divide evenly
	for _, f := range templates.Builtin() {
		if f.Design != "plain" {
			continue
		}
		small := renderSource(f, grid)
		if small.Bounds().Dx() >= 4001 {
			continue // this frame needs the full resolution: nothing to compare
		}
		a, b := compose(t, f, grid), compose(t, f, small)
		differ := 0
		for i := 0; i < len(a.Pix); i += 4 {
			if d := int(a.Pix[i]) - int(b.Pix[i]); d > 96 || d < -96 {
				differ++
			}
		}
		// resampling softens the grid lines; a moved crop would shift every line and flip far more pixels
		if share := float64(differ) / float64(len(a.Pix)/4); share > 0.004 {
			t.Errorf("%s: %.2f %% of the canvas differs after shrinking", f.ID, 100*share)
		}
	}
}

func compose(t *testing.T, f templates.Template, photo image.Image) *image.NRGBA {
	t.Helper()
	photos := make([]image.Image, f.Photos())
	for i := range photos {
		photos[i] = photo
	}
	img, err := templates.Compose(f, photos, nil, templates.RenderContext{})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// A session without a guest choice of look can see the new composition before approving it.
func TestAChangedFrameCanBeApprovedBeforeItIsSaved(t *testing.T) {
	s := shootingApp(t, [2]int{1500, 1000}, [2]int{600, 400})
	st := s.settings.Get()
	st.Shots = 4
	if err := s.settings.Save(st); err != nil {
		t.Fatal(err)
	}
	s.EnterBooth()
	sn := shootNow(t, s, "plain.strip3")
	if _, err := s.GenerateCompositionPreview(sn.SessionID, 0, []int{0, 1, 2}); err == nil {
		t.Fatal("with the frame unchanged and no choice of look there is nothing to preview")
	}
	if err := s.SetSessionFrame(sn.SessionID, "plain.strip2", "", "", false); err != nil {
		t.Fatal(err)
	}
	if a := area(t, s, "plain.strip3"); a.FrameID != "plain.strip2" || math.Abs(a.Area.Safe.W-0.472) > 0.003 {
		t.Fatalf("the new frame's area: %+v", a.Area.Safe)
	}
	if _, err := s.GenerateCompositionPreview(sn.SessionID, 1, []int{0, 1}); err == nil {
		t.Fatal("a revision that does not exist must be refused")
	}
	p, err := s.GenerateCompositionPreview(sn.SessionID, 0, []int{2, 0})
	if err != nil || p.LookID != "" || p.Width != 600 || p.Height != 1800 {
		t.Fatalf("%+v %v", p, err)
	}
	if got, err := s.countPhotos(sn.SessionID); err != nil || got != 4 {
		t.Fatalf("a preview selects and discards nothing: %d photos %v", got, err)
	}
	shown, err := s.compositionDraft(sn.SessionID, p.Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmComposition(sn.SessionID, 0, p.Key); err != nil {
		t.Fatal(err)
	}
	done := waitShoot(t, s, capture.Completed)
	if got := stored(t, s, done.ResultID); string(got) != string(shown) {
		t.Fatal("the saved picture must be the one that was shown")
	}
	if _, err := s.InspectShootingArea("plain.strip2"); !errors.Is(err, ErrBoothRestricted) {
		t.Fatalf("the inspector is the operator's: %v", err)
	}
}

func stored(t *testing.T, s *Service, mediaID string) []byte {
	t.Helper()
	path, err := s.store.FilePath(mediaID, "original")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
