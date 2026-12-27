package live

import (
	"context"
	"image"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// Facial analysis of the moving preview (PE-5.2).
//
// The models are far slower than the camera, so they run beside the preview: one
// request at a time, always of a recent frame, never queued. Every frame in
// between is followed in the picture itself (motion.go), and a skin mask is
// carried along only while that following can be trusted (temporal_mask.go).
// When it cannot, there is no mask: an unenhanced face is better than an effect
// in the wrong place.
//
// Nothing here identifies anybody. A track number says "the same patch of the
// moving picture as in the previous frame", starts again with every camera
// stream, and is never stored or logged. Boxes, landmarks and masks live in
// memory for as long as they are current.
//
// See docs/PE5_2_LIVE_FACIAL_ANALYSIS.md.

// FaceModel finds faces and the skin of one face. *vision.LiveModel is one.
// It is only ever called from one goroutine.
type FaceModel interface {
	Faces(ctx context.Context, img *image.NRGBA, region image.Rectangle) ([]vision.Face, error)
	Skin(ctx context.Context, img *image.NRGBA, face vision.Face) (vision.SkinRegion, error)
	Close() error
}

// Analysis states.
const (
	FacesOff         = "off"         // nobody asked for facial analysis
	FacesStarting    = "starting"    // the models are being opened
	FacesRunning     = "running"     //
	FacesPaused      = "paused"      // capture, composition or a still analysis has priority
	FacesOverloaded  = "overloaded"  // switched off for a while because the preview fell behind
	FacesUnavailable = "unavailable" // the models cannot be opened on this machine
	FacesFailing     = "failing"     // inference keeps failing; retried later
	FacesUnsupported = "unsupported" // the camera's frames cannot be analysed
)

// Face track states.
const (
	TrackTentative = "tentative" // seen once; not yet trusted
	TrackTracked   = "tracked"
	TrackLost      = "lost" // the picture no longer supports where it was
)

// Reasons a face has no usable skin region.
const (
	HoldNone      = ""          // it has one
	HoldNoMask    = "waiting"   // not segmented yet
	HoldTentative = "tentative" //
	HoldLost      = "lost"      //
	HoldOverlap   = "overlap"   // two faces cover each other: no telling which is which
	HoldAge       = "expired"   // the mask is too old
	HoldMoved     = "moved"     // moved or changed size beyond what was validated
	HoldChanged   = "changed"   // it no longer looks like the face that was segmented (a hand, a turn)
	HoldEdge      = "edge"      // mostly out of the picture
	HoldNotSkin   = "not_skin"  // the segmenter does not see a face's skin there
	HoldTilt      = "tilted"    // the head turned towards a shoulder since the mask was computed
)

// Faces is what is known about the faces in one preview frame. It is immutable.
type Faces struct {
	Generation   uint64    // camera stream
	Frame        uint64    // Seq of the camera frame this describes
	CapturedAt   time.Time // when the camera delivered it
	SourceWidth  int       // stored size of the camera frame
	SourceHeight int
	Orientation  int    // EXIF; geometry below is already upright
	Model        string // pinned models
	Recipe       string // preprocessing and mask rules
	Revision     uint64 // grows when the analysis is reset
	State        string
	Late         bool // a newer frame was followed first: List says nothing about this one
	List         []Face
}

// Face is one tracked face. Geometry is upright and normalised (geometry.go).
type Face struct {
	Track      int // temporary, only within this camera stream
	State      string
	Box        Box
	Landmarks  [6]Point // eyes, nose, mouth, ear tragions: what the detector gives, no more
	Confidence float64  // 0..1: detector score reduced by doubtful following
	Skin       *Skin    // nil when there is no region that can be trusted now
	Hold       string   // why Skin is nil
}

// Skin is a soft skin alpha placed on the current frame.
type Skin struct {
	Alpha      *image.Gray // read only
	Place      Box         // where Alpha belongs in this frame, upright and normalised
	Source     uint64      // Seq of the frame it was computed from
	CapturedAt time.Time   // of that frame
	ComputedAt time.Time   // when the segmentation finished
	Age        time.Duration
	Tone       vision.SkinTone // the face's own skin colour then
	// Keep is a 4×4 grid over KeepBox (upright, normalised) of the parts of the
	// face that still look as they did when the mask was computed: 0 is a part
	// that changed, which has no skin now. KeepBox.W == 0: all of them are fine.
	Keep    [16]uint8
	KeepBox Box
}

// Skinned counts the faces with a usable region.
func (f *Faces) Skinned() int {
	n := 0
	if f != nil {
		for _, face := range f.List {
			if face.Skin != nil {
				n++
			}
		}
	}
	return n
}

// SkinAlpha writes the union of the usable skin regions into dst, which is the
// frame in stored orientation at whatever size it is processed.
func (f *Faces) SkinAlpha(dst *image.Gray) {
	clear(dst.Pix)
	if f == nil {
		return
	}
	for _, face := range f.List {
		f.writeSkin(dst, face.Skin)
	}
}

// writeSkin adds one region to dst (the larger alpha wins where regions meet).
func (f *Faces) writeSkin(dst *image.Gray, s *Skin) {
	if s == nil || s.Place.W <= 0 || s.Place.H <= 0 || s.Alpha == nil {
		return
	}
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	// the region's rectangle in dst pixels
	a := storedFromUpright(f.Orientation, Point{s.Place.X, s.Place.Y})
	b := storedFromUpright(f.Orientation, Point{s.Place.X + s.Place.W, s.Place.Y + s.Place.H})
	x0, x1 := max(0, int(min(a.X, b.X)*float64(w))), min(w, int(max(a.X, b.X)*float64(w))+1)
	y0, y1 := max(0, int(min(a.Y, b.Y)*float64(h))), min(h, int(max(a.Y, b.Y)*float64(h))+1)
	mw, mh := s.Alpha.Rect.Dx(), s.Alpha.Rect.Dy()
	src := gray{s.Alpha.Pix, mw, mh}
	if s.Alpha.Stride != mw {
		return
	}
	for y := y0; y < y1; y++ {
		row := dst.Pix[y*dst.Stride:]
		for x := x0; x < x1; x++ {
			p := uprightFromStored(f.Orientation, Point{(float64(x) + 0.5) / float64(w), (float64(y) + 0.5) / float64(h)})
			u := (p.X-s.Place.X)/s.Place.W*float64(mw) - 0.5
			v := (p.Y-s.Place.Y)/s.Place.H*float64(mh) - 0.5
			if u < -0.5 || v < -0.5 || u > float64(mw)-0.5 || v > float64(mh)-0.5 {
				continue
			}
			if s.KeepBox.W > 0 {
				cu, cv := (p.X-s.KeepBox.X)/s.KeepBox.W*cellsPerSide, (p.Y-s.KeepBox.Y)/s.KeepBox.H*cellsPerSide
				if cu >= 0 && cv >= 0 && cu < cellsPerSide && cv < cellsPerSide && s.Keep[int(cv)*cellsPerSide+int(cu)] == 0 {
					continue
				}
			}
			if a := uint8(src.at(float32(u), float32(v)) + 0.5); a > row[x] {
				row[x] = a
			}
		}
	}
}
