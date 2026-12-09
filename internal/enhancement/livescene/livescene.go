// Package livescene draws a moving-portrait camera feed from licensed
// photographs, for the live-analysis benchmarks and the UX harness. It is a
// stand-in for a camera and says nothing about how real people move. Nothing in
// the application imports it.
package livescene

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"slices"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// Portraits are the fixture photographs the feeds are made from, in order.
var Portraits = []string{"portrait-woman-cc-by-2.0.jpg", "bearded-man-cc-by-sa-4.0.jpg", "portrait-cc-by-2.0.jpg"}

// HeadAndShoulders is the head and shoulders of the largest face of a
// photograph, scaled so that the face is faceW pixels wide, fading out at the
// edges, and where the face centre is in the result.
func HeadAndShoulders(path string, faceW float64) (*image.NRGBA, image.Point, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, image.Point{}, err
	}
	defer f.Close()
	src, err := jpeg.Decode(f)
	if err != nil {
		return nil, image.Point{}, err
	}
	photo := image.NewNRGBA(src.Bounds())
	draw.Draw(photo, photo.Rect, src, src.Bounds().Min, draw.Src)
	if long := max(photo.Rect.Dx(), photo.Rect.Dy()); long > 1600 {
		s := 1600 / float64(long)
		small := image.NewNRGBA(image.Rect(0, 0, int(float64(photo.Rect.Dx())*s), int(float64(photo.Rect.Dy())*s)))
		xdraw.CatmullRom.Scale(small, small.Rect, photo, photo.Rect, xdraw.Src, nil)
		photo = small
	}
	det, err := vision.NewBundledDetector(1)
	if err != nil {
		return nil, image.Point{}, err
	}
	defer det.Close()
	faces, err := vision.DetectFaces(context.Background(), det, photo)
	if err != nil {
		return nil, image.Point{}, err
	}
	if len(faces) == 0 {
		return nil, image.Point{}, fmt.Errorf("no face found in %s", filepath.Base(path))
	}
	slices.SortFunc(faces, func(a, b vision.Face) int { return b.Bounds.Dx() - a.Bounds.Dx() })
	face := faces[0].Bounds
	s := faceW / float64(face.Dx())
	red := image.NewNRGBA(image.Rect(0, 0, int(float64(photo.Rect.Dx())*s), int(float64(photo.Rect.Dy())*s)))
	xdraw.CatmullRom.Scale(red, red.Rect, photo, photo.Rect, xdraw.Src, nil)
	cx, cy := float64(face.Min.X+face.Max.X)/2*s, float64(face.Min.Y+face.Max.Y)/2*s
	w, h := faceW*1.9, faceW*2.4
	region := image.Rect(int(cx-w/2), int(cy-h*0.46), int(cx+w/2), int(cy+h*0.54))
	out := image.NewNRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
	draw.Draw(out, out.Rect, red, region.Min, draw.Src)
	for y := 0; y < out.Rect.Dy(); y++ {
		for x := 0; x < out.Rect.Dx(); x++ {
			dx := (float64(x) - float64(out.Rect.Dx())/2) / (float64(out.Rect.Dx()) / 2)
			dy := (float64(y) - float64(out.Rect.Dy())/2) / (float64(out.Rect.Dy()) / 2)
			out.Pix[out.PixOffset(x, y)+3] = uint8(255 * max(0, min(1, (1-math.Hypot(dx, dy))/0.15)))
		}
	}
	return out, image.Pt(int(cx)-region.Min.X, int(cy)-region.Min.Y), nil
}

// PeopleFrames is a loop of three seconds at 30 fps of up to three people
// swaying and turning their heads a little in front of the sample scene, as
// JPEG frames of w×h. dir holds the Portraits.
func PeopleFrames(dir string, w, h, people int) ([][]byte, error) {
	if dir == "" {
		return nil, fmt.Errorf("the licensed fixture directory is not set")
	}
	faceW := float64(h) * 0.24
	if people > 1 {
		faceW = float64(h) * 0.2
	}
	type actor struct {
		img *image.NRGBA
		at  image.Point
	}
	var actors []actor
	for i := 0; i < people; i++ {
		img, at, err := HeadAndShoulders(filepath.Join(dir, Portraits[i%len(Portraits)]), faceW)
		if err != nil {
			return nil, err
		}
		actors = append(actors, actor{img, at})
	}
	bg := sample.Scene(w, h)
	var frames [][]byte
	for n := 0; n < 90; n++ {
		tt := float64(n) / 30
		frame := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(frame, frame.Rect, bg, image.Point{}, draw.Src)
		for i, a := range actors {
			ph := 2 * math.Pi * (tt/3 + float64(i)/float64(people))
			cx := float64(w) * (0.5 + (float64(i)-float64(people-1)/2)*0.27) // spread over the width
			x := cx + float64(w)*0.04*math.Sin(ph)
			y := float64(h)*0.5 + float64(h)*0.02*math.Sin(2*ph)
			turn := 0.18 * math.Sin(ph+1)
			sin, cos := math.Sincos(turn)
			m := f64.Aff3{
				cos, -sin, x - (cos*float64(a.at.X) - sin*float64(a.at.Y)),
				sin, cos, y - (sin*float64(a.at.X) + cos*float64(a.at.Y)),
			}
			xdraw.BiLinear.Transform(frame, m, a.img, a.img.Bounds(), xdraw.Over, nil)
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, frame, &jpeg.Options{Quality: 85}); err != nil {
			return nil, err
		}
		frames = append(frames, buf.Bytes())
	}
	return frames, nil
}
