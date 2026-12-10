package app

import (
	"context"
	"encoding/base64"
	"image"
	"io/fs"
	"math"
	"sync"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/camera"
	"github.com/st-mich43l/apexvoid-photobooth/internal/camera/mock"
	"github.com/st-mich43l/apexvoid-photobooth/internal/camera/uvc"
	"github.com/st-mich43l/apexvoid-photobooth/internal/capture"
	"github.com/st-mich43l/apexvoid-photobooth/internal/media"
	"github.com/st-mich43l/apexvoid-photobooth/internal/sessions"
	"github.com/st-mich43l/apexvoid-photobooth/internal/settings"
	"github.com/st-mich43l/apexvoid-photobooth/internal/templates"
)

// How the live picture is known to correspond to the photograph.
const (
	mappingSimulated  = "simulated"           // the test camera draws both from one description; says nothing about hardware
	mappingSameStream = "same_stream"         // a webcam photograph is a frame of the live stream itself
	mappingCalibrated = "operator_calibrated" // measured on this machine and entered by the operator
	mappingUnverified = "unverified"          // assumed: both show the same field of view; nobody has checked
)

// Where the photograph size used for the geometry comes from.
const (
	stillCaptured = "captured" // a photograph this camera actually delivered
	stillStream   = "stream"   // the live stream, which is also what is captured
	stillAssumed  = "assumed"  // no photograph seen yet: taken to have the live picture's shape
)

// Warning codes; the UI words them.
const (
	warnNoCommonArea    = "no_common_area"     // the frame's windows have nothing in common
	warnSmallCommonArea = "small_common_area"  // what they share is too little to shoot for
	warnShapeMismatch   = "shape_mismatch"     // live picture and photographs have different shapes: no crop can be drawn honestly
	warnRotation        = "rotation_suspected" // …and turning the live picture by 90° would match them
	warnUnverified      = "mapping_unverified"
	warnPrintFill       = "print_fill_crops" // the print setting cuts the composition further
)

// aspectTolerance is how far apart two shapes may be and still be the same shape (sensor and preview sizes round).
const aspectTolerance = 0.02

// ShootingCamera is the camera side of a shooting area.
type ShootingCamera struct {
	Present     bool               `json:"present"`
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Driver      string             `json:"driver"`
	Simulated   bool               `json:"simulated"`
	LiveWidth   int                `json:"liveWidth"` // as delivered, before rotation
	LiveHeight  int                `json:"liveHeight"`
	StillWidth  int                `json:"stillWidth"` // as displayed, after EXIF orientation
	StillHeight int                `json:"stillHeight"`
	StillSource string             `json:"stillSource"`
	Mapping     string             `json:"mapping"`
	Rotate      int                `json:"rotate"`
	Mirrored    bool               `json:"mirrored"`
	FOV         templates.NormRect `json:"fov"`
	// Adjustable is false when the photograph is the stream itself, so there is nothing to turn or calibrate.
	Adjustable bool `json:"adjustable"`
}

// PreviewGuide is the shooting area on the live picture as it is displayed.
type PreviewGuide struct {
	Rect    templates.NormRect `json:"rect"`
	Clipped bool               `json:"clipped"` // part of the area lies outside what the live picture shows
}

// ShootingArea is everything a screen needs to show where to stand. It is computed here, from the frame the session
// will really be composed with, so that no screen has crop rules of its own.
type ShootingArea struct {
	FrameID     string                `json:"frameId"`
	FrameName   string                `json:"frameName"`
	VariantID   string                `json:"variantId"`
	Revision    int                   `json:"revision"`
	DPI         int                   `json:"dpi"`
	FromSession bool                  `json:"fromSession"` // the frozen frame of the session on screen
	Camera      ShootingCamera        `json:"camera"`
	Area        templates.CaptureArea `json:"area"`
	// PhotoAreas is what each chosen photograph keeps, by selection order (the zero rectangle: nothing in common).
	PhotoAreas []templates.NormRect `json:"photoAreas"`
	// LiveAspect is the displayed (rotated) width/height of the live picture; 0 when no live picture is known.
	LiveAspect float64       `json:"liveAspect"`
	Guide      *PreviewGuide `json:"guide"` // null: show the whole picture (see warnings)
	Warnings   []string      `json:"warnings"`
}

// captureSizes remembers the photograph size each camera really delivered since the application started.
type captureSizes struct {
	mu   sync.Mutex
	byID map[string][2]int
}

func (c *captureSizes) set(id string, w, h int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byID == nil {
		c.byID = map[string][2]int{}
	}
	c.byID[id] = [2]int{w, h}
}

func (c *captureSizes) get(id string) (int, int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.byID[id]
	return v[0], v[1], ok
}

// shootStore is the capture engine's repository: it also notes the size of what the camera delivered.
type shootStore struct {
	*sessions.Store
	s *Service
}

func (st shootStore) AddPhoto(sessionID string, in sessions.PhotoInput) (sessions.Media, error) {
	m, err := st.Store.AddPhoto(sessionID, in)
	if err == nil && m.Width > 0 && m.Height > 0 {
		if d := st.s.mgr.Status().Device; d != nil {
			st.s.stillSizes.set(d.ID, m.Width, m.Height)
		}
	}
	return m, err
}

// liveSize is the size of the newest live frame, or of the active stream mode, as delivered.
func (s *Service) liveSize(st camera.Status) (int, int) {
	if st.LiveView {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		if f, err := s.mgr.WaitFrame(ctx, 0); err == nil {
			if w, h, err := media.Dimensions(f.JPEG); err == nil && w > 0 && h > 0 {
				return w, h
			}
		}
	}
	if st.Mode != nil && st.Mode.Width > 0 && st.Mode.Height > 0 {
		return st.Mode.Width, st.Mode.Height
	}
	return 0, 0
}

// shootingCamera describes the connected camera's two pictures.
func (s *Service) shootingCamera() ShootingCamera {
	cfg := s.settings.Get()
	c := ShootingCamera{StillSource: stillAssumed, Mapping: mappingUnverified, Mirrored: cfg.PreviewMirror, FOV: templates.FullRect}
	st := s.mgr.Status()
	if st.Device == nil {
		return c
	}
	d := st.Device
	c.Present, c.ID, c.Name, c.Driver, c.Simulated = true, d.ID, d.Name, d.Driver, d.Simulated
	c.LiveWidth, c.LiveHeight = s.liveSize(st)
	if d.Driver == uvc.DriverName {
		// the photograph is a frame of the stream: same pixels, so nothing to turn or calibrate
		c.Mapping, c.StillSource = mappingSameStream, stillStream
		c.StillWidth, c.StillHeight = c.LiveWidth, c.LiveHeight
		return c
	}
	c.Adjustable = true
	view := cfg.CameraViews[d.ID]
	c.Rotate = view.Rotate
	if d.Driver == mock.DriverName {
		c.Mapping = mappingSimulated
	}
	if view.Calibrated {
		c.Mapping = mappingCalibrated
		c.FOV = templates.NormRect{X: view.FOVX, Y: view.FOVY, W: view.FOVW, H: view.FOVH}
	}
	if w, h, ok := s.stillSizes.get(d.ID); ok {
		c.StillWidth, c.StillHeight, c.StillSource = w, h, stillCaptured
	} else {
		c.StillWidth, c.StillHeight = upright(c.LiveWidth, c.LiveHeight, c.Rotate)
	}
	return c
}

// upright is a size after turning by rotate degrees.
func upright(w, h, rotate int) (int, int) {
	if rotate == 90 || rotate == 270 {
		return h, w
	}
	return w, h
}

// shapeFor is the photograph shape assumed when no camera is known: the usual 3:2 stills camera.
const (
	defaultStillW = 6000
	defaultStillH = 4000
)

// shootingArea computes the area for frame t on the connected camera.
func (s *Service) shootingArea(t templates.Template) ShootingArea {
	cam := s.shootingCamera()
	out := ShootingArea{FrameID: t.ID, FrameName: t.Name, VariantID: t.VariantID, Revision: t.Revision, DPI: t.DPI, Camera: cam, Warnings: []string{}}
	sw, sh := cam.StillWidth, cam.StillHeight
	if sw <= 0 || sh <= 0 {
		sw, sh = defaultStillW, defaultStillH
	}
	out.Area = t.CaptureArea(sw, sh)
	out.PhotoAreas = make([]templates.NormRect, t.Photos())
	for i := range out.PhotoAreas {
		if r, ok := out.Area.PhotoArea(i); ok {
			out.PhotoAreas[i] = r
		}
	}
	switch {
	case out.Area.Mode == templates.AreaNone:
		out.Warnings = append(out.Warnings, warnNoCommonArea)
	case !out.Area.Meaningful:
		out.Warnings = append(out.Warnings, warnSmallCommonArea)
	}
	if cam.Present && cam.Mapping == mappingUnverified {
		out.Warnings = append(out.Warnings, warnUnverified)
	}
	if f := s.settings.Get().PrintFit; f == "fill" {
		out.Warnings = append(out.Warnings, warnPrintFill)
	}
	lw, lh := upright(cam.LiveWidth, cam.LiveHeight, cam.Rotate)
	if lw <= 0 || lh <= 0 {
		return out
	}
	out.LiveAspect = float64(lw) / float64(lh)
	// Different shapes mean different fields of view, and which part is which cannot be told from the sizes: it could be
	// a crop or black bars. Until someone has measured it, drawing nothing is the only honest answer.
	still := float64(sw) / float64(sh)
	if cam.Mapping != mappingCalibrated && math.Abs(out.LiveAspect/still-1) > aspectTolerance {
		out.Warnings = append(out.Warnings, warnShapeMismatch)
		if math.Abs(1/(out.LiveAspect*still)-1) <= aspectTolerance {
			out.Warnings = append(out.Warnings, warnRotation)
		}
		return out
	}
	if !out.Area.Meaningful {
		return out
	}
	rect, clipped := templates.LiveView{Mirror: cam.Mirrored, FOV: cam.FOV}.OnPreview(out.Area.Safe)
	if !rect.Empty() {
		out.Guide = &PreviewGuide{Rect: rect, Clipped: clipped}
	}
	return out
}

// ShootingArea returns where to stand for the frame the guest chose. While a session is on screen its own frozen frame
// is used and frameID is ignored: editing or disabling the frame meanwhile changes nothing.
func (s *Service) ShootingArea(frameID, variantID string) (ShootingArea, error) {
	sn := s.eng.Snapshot()
	if sn.SessionID != "" && sn.State != capture.Idle && sn.State != capture.Preview && (!s.inBooth() || sn.SessionID == s.boothSession()) {
		if t, _, _, _, err := s.sessionFrame(sn.SessionID); err == nil {
			out := s.shootingArea(t)
			out.FromSession = true
			return out, nil
		}
	}
	t, err := s.validateChoice(frameID, variantID)
	if err != nil {
		return ShootingArea{}, err
	}
	resolved, err := t.WithVariant(variantID)
	if err != nil {
		return ShootingArea{}, userErr(err)
	}
	return s.shootingArea(viewOf(resolved, s.settings.Get().OutputDPI).Template), nil
}

// InspectShootingArea is the operator's view of any frame, offered to guests or not.
func (s *Service) InspectShootingArea(frameID string) (ShootingArea, error) {
	if err := s.operatorOnly(); err != nil {
		return ShootingArea{}, err
	}
	t := s.tpl.Get(frameID)
	if t == nil {
		return ShootingArea{}, newUserErr("That frame is no longer available.", "Choose another frame.")
	}
	return s.shootingArea(viewOf(*t, s.settings.Get().OutputDPI).Template), nil
}

// ShootingGridPreview composes the calibration grid into the frame with the real compositor, so the operator sees
// exactly what each window keeps of a photograph with the camera's shape.
func (s *Service) ShootingGridPreview(frameID string) (string, error) {
	if err := s.operatorOnly(); err != nil {
		return "", err
	}
	t := s.tpl.Get(frameID)
	if t == nil {
		return "", newUserErr("That frame is no longer available.", "Choose another frame.")
	}
	cam := s.shootingCamera()
	b, err := gridPreviewJPEG(*t, s.tpl.Assets(frameID), cam.StillWidth, cam.StillHeight)
	if err != nil {
		return "", newUserErr(err.Error(), "")
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b), nil
}

// CalibrationGrid is the target to display or print and photograph when checking a camera.
func (s *Service) CalibrationGrid() (string, error) {
	if err := s.operatorOnly(); err != nil {
		return "", err
	}
	cam := s.shootingCamera()
	w, h := cam.StillWidth, cam.StillHeight
	if w <= 0 || h <= 0 {
		w, h = defaultStillW, defaultStillH
	}
	k := 1800 / float64(max(w, h))
	b, err := media.EncodeJPEG(media.CalibrationGrid(int(float64(w)*k), int(float64(h)*k)), 92)
	if err != nil {
		return "", userErr(err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b), nil
}

// SetCameraView stores how a camera's live picture is turned and, once measured, which part of the photograph it shows.
func (s *Service) SetCameraView(cameraID string, v settings.CameraView) error {
	if err := s.operatorOnly(); err != nil {
		return err
	}
	if err := s.guardWrite(); err != nil {
		return err
	}
	if cameraID == "" {
		return newUserErr("No camera is selected.", "Connect the camera first.")
	}
	s.patchMu.Lock()
	defer s.patchMu.Unlock()
	cfg := s.settings.Get()
	views := map[string]settings.CameraView{}
	for id, old := range cfg.CameraViews {
		views[id] = old
	}
	if v == (settings.CameraView{}) {
		delete(views, cameraID)
	} else {
		views[cameraID] = v
	}
	cfg.CameraViews = views
	if err := s.settings.Save(cfg); err != nil {
		return newUserErr(err.Error(), "")
	}
	s.emit("settings:changed", s.publicSettings())
	return nil
}

// gridPreviewJPEG composes the calibration grid, in the shape of a stillW×stillH photograph, into every window of t.
func gridPreviewJPEG(t templates.Template, assets fs.FS, stillW, stillH int) ([]byte, error) {
	if stillW <= 0 || stillH <= 0 {
		stillW, stillH = defaultStillW, defaultStillH
	}
	k := 1200 / float64(max(stillW, stillH))
	grid := media.CalibrationGrid(int(float64(stillW)*k), int(float64(stillH)*k))
	photos := make([]image.Image, t.Photos())
	for i := range photos {
		photos[i] = grid
	}
	if t.DPI > 150 { // enough for a screen, and the same layout at any resolution
		t.DPI = 150
	}
	img, err := templates.Compose(t, photos, assets, templates.RenderContext{})
	if err != nil {
		return nil, err
	}
	return media.EncodeJPEG(img, 90)
}
