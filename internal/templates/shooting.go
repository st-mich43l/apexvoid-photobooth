package templates

import "math"

// Shooting-area geometry: which part of a photograph ends up in a frame, and where that part is on the live picture.
//
// It adds no crop rules of its own. Every rectangle here comes from SlotCrops, the same function the compositor draws
// with, and is only expressed as fractions of the photograph so that a screen of any size can show it. Nothing here
// depends on which capture is being taken: candidate photographs are interchangeable.

// NormRect is a rectangle as fractions (0..1) of a picture.
type NormRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// FullRect is the whole picture.
var FullRect = NormRect{W: 1, H: 1}

const rectEps = 1e-9

// Empty reports whether the rectangle covers nothing.
func (r NormRect) Empty() bool { return r.W <= rectEps || r.H <= rectEps }

// Intersect is the part both rectangles cover (the zero rectangle when they share nothing).
func (r NormRect) Intersect(o NormRect) NormRect {
	x0, y0 := math.Max(r.X, o.X), math.Max(r.Y, o.Y)
	x1, y1 := math.Min(r.X+r.W, o.X+o.W), math.Min(r.Y+r.H, o.Y+o.H)
	if x1-x0 <= rectEps || y1-y0 <= rectEps {
		return NormRect{}
	}
	return NormRect{x0, y0, x1 - x0, y1 - y0}
}

func (r NormRect) same(o NormRect) bool {
	const eps = 1e-3 // a pixel of rounding on a photograph of a thousand pixels
	return math.Abs(r.X-o.X) < eps && math.Abs(r.Y-o.Y) < eps && math.Abs(r.W-o.W) < eps && math.Abs(r.H-o.H) < eps
}

// SlotArea is one photo window of a frame and what of a photograph it keeps.
type SlotArea struct {
	Index    int      `json:"index"` // position in Template.Slots
	Photo    int      `json:"photo"` // which chosen photograph fills it (0 = the first choice)
	WidthIn  float64  `json:"widthIn"`
	HeightIn float64  `json:"heightIn"`
	Window   PxRect   `json:"window"` // canvas pixels, after the photo border
	Aspect   float64  `json:"aspect"` // window width / height
	FocusX   float64  `json:"focusX"`
	FocusY   float64  `json:"focusY"`
	Crop     PxRect   `json:"crop"` // source pixels, exactly what the compositor reads
	Area     NormRect `json:"area"` // Crop as fractions of the photograph
}

// Common-area modes.
const (
	AreaSingle = "single" // every window keeps the same part
	AreaCommon = "common" // windows differ; Safe is what all of them keep
	AreaNone   = "none"   // the windows have no part in common
)

// MinSafeShare is how much of the tightest window's crop the common area has to cover to be a usable shooting area.
// Below it, asking people to stay inside the common area would waste most of at least one window.
const MinSafeShare = 0.5

// CaptureArea is a frame's shooting area on a photograph of a given size.
type CaptureArea struct {
	SourceW    int        `json:"sourceW"`
	SourceH    int        `json:"sourceH"`
	Slots      []SlotArea `json:"slots"`
	Safe       NormRect   `json:"safe"` // kept by every window
	Mode       string     `json:"mode"`
	Share      float64    `json:"share"` // area of Safe / area of the smallest window crop
	Meaningful bool       `json:"meaningful"`
}

// CaptureArea computes the shooting area for photographs of srcW×srcH pixels (as displayed: after EXIF orientation).
func (t Template) CaptureArea(srcW, srcH int) CaptureArea {
	a := CaptureArea{SourceW: srcW, SourceH: srcH, Slots: []SlotArea{}, Mode: AreaNone}
	if srcW <= 0 || srcH <= 0 {
		return a
	}
	smallest := math.Inf(1)
	safe := FullRect
	first := NormRect{}
	for _, c := range t.SlotCrops(srcW, srcH) {
		s := t.Slots[c.Slot]
		fx, fy := slotFocus(s)
		area := NormRect{float64(c.Crop.Min.X) / float64(srcW), float64(c.Crop.Min.Y) / float64(srcH),
			float64(c.Crop.Dx()) / float64(srcW), float64(c.Crop.Dy()) / float64(srcH)}
		a.Slots = append(a.Slots, SlotArea{
			Index: c.Slot, Photo: c.Photo, WidthIn: s.W, HeightIn: s.H,
			Window: PxRect{c.Window.Min.X, c.Window.Min.Y, c.Window.Dx(), c.Window.Dy()},
			Aspect: float64(c.Window.Dx()) / float64(c.Window.Dy()), FocusX: fx, FocusY: fy,
			Crop: PxRect{c.Crop.Min.X, c.Crop.Min.Y, c.Crop.Dx(), c.Crop.Dy()}, Area: area,
		})
		if len(a.Slots) == 1 {
			first, a.Mode = area, AreaSingle
		} else if !area.same(first) {
			a.Mode = AreaCommon
		}
		safe = safe.Intersect(area)
		smallest = math.Min(smallest, area.W*area.H)
	}
	if len(a.Slots) == 0 {
		return a
	}
	if safe.Empty() {
		a.Mode = AreaNone
		return a
	}
	a.Safe = safe
	a.Share = math.Min(1, safe.W*safe.H/smallest)
	a.Meaningful = a.Share >= MinSafeShare
	return a
}

// PhotoArea is the part of the nth chosen photograph that stays visible: what all the windows showing that photograph
// keep. ok is false when no window shows it, or its windows have nothing in common.
func (a CaptureArea) PhotoArea(photo int) (NormRect, bool) {
	out, seen := FullRect, false
	for _, s := range a.Slots {
		if s.Photo == photo {
			out, seen = out.Intersect(s.Area), true
		}
	}
	return out, seen && !out.Empty()
}

// LiveView says how the live picture relates to the photograph.
type LiveView struct {
	Mirror bool     // the preview is flipped on screen like a mirror; photographs never are
	FOV    NormRect // the part of the photograph the upright live picture shows (fractions of the photograph)
}

// OnPreview maps a rectangle of the photograph onto the live picture as it is displayed (upright, then mirrored).
// clipped is true when part of it lies outside what the live picture shows.
func (v LiveView) OnPreview(r NormRect) (out NormRect, clipped bool) {
	fov := v.FOV
	if fov.Empty() {
		fov = FullRect
	}
	m := NormRect{(r.X - fov.X) / fov.W, (r.Y - fov.Y) / fov.H, r.W / fov.W, r.H / fov.H}
	out = m.Intersect(FullRect)
	clipped = math.Abs(out.X-m.X) > 1e-6 || math.Abs(out.Y-m.Y) > 1e-6 || math.Abs(out.W-m.W) > 1e-6 || math.Abs(out.H-m.H) > 1e-6
	if v.Mirror && !out.Empty() {
		out.X = 1 - out.X - out.W
	}
	return out, clipped
}
