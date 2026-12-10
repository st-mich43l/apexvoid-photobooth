package media

import (
	"image"
	"image/color"
	"image/draw"
	"strconv"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// CalibrationGrid draws the target used to check a shooting area: lines every tenth of the picture with the percentage
// written on them, a red outer border, a differently coloured square in each corner (so a turned or mirrored picture is
// recognisable) and a centre cross. Every position is a fraction of w×h, so the same target can be drawn at any size.
func CalibrationGrid(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	fillRect := func(r image.Rectangle, c color.NRGBA) {
		draw.Draw(img, r.Intersect(img.Rect), image.NewUniform(c), image.Point{}, draw.Src)
	}
	fillRect(img.Rect, color.NRGBA{245, 245, 245, 255})
	line := max(1, min(w, h)/300)
	grid, axis := color.NRGBA{150, 150, 160, 255}, color.NRGBA{40, 40, 60, 255}
	for i := 1; i < 10; i++ {
		c, t := grid, line
		if i == 5 {
			c, t = axis, 2*line
		}
		x, y := i*w/10, i*h/10
		fillRect(image.Rect(x-t/2, 0, x-t/2+t, h), c)
		fillRect(image.Rect(0, y-t/2, w, y-t/2+t), c)
	}
	// labels: percent of the width along the top, of the height down the left
	scale := max(1, min(w, h)/260)
	label := func(text string, x, y int) {
		small := image.NewNRGBA(image.Rect(0, 0, 7*len(text)+2, 13))
		draw.Draw(small, small.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
		d := &font.Drawer{Dst: small, Src: image.NewUniform(color.Black), Face: basicfont.Face7x13, Dot: fixed.P(1, 11)}
		d.DrawString(text)
		for sy := 0; sy < 13*scale; sy++ {
			for sx := 0; sx < small.Rect.Dx()*scale; sx++ {
				if p := image.Pt(x+sx, y+sy); p.In(img.Rect) {
					img.SetNRGBA(p.X, p.Y, small.NRGBAAt(sx/scale, sy/scale))
				}
			}
		}
	}
	for i := 1; i < 10; i++ {
		label(strconv.Itoa(i*10), i*w/10+2*line, h/20)
		label(strconv.Itoa(i*10), w/20, i*h/10+2*line)
	}
	s := min(w, h) / 12
	fillRect(image.Rect(0, 0, s, s), color.NRGBA{220, 30, 30, 255})      // top left: red
	fillRect(image.Rect(w-s, 0, w, s), color.NRGBA{30, 160, 60, 255})    // top right: green
	fillRect(image.Rect(0, h-s, s, h), color.NRGBA{30, 70, 220, 255})    // bottom left: blue
	fillRect(image.Rect(w-s, h-s, w, h), color.NRGBA{230, 190, 20, 255}) // bottom right: yellow
	border, red := 2*line, color.NRGBA{200, 0, 90, 255}
	fillRect(image.Rect(0, 0, w, border), red)
	fillRect(image.Rect(0, h-border, w, h), red)
	fillRect(image.Rect(0, 0, border, h), red)
	fillRect(image.Rect(w-border, 0, w, h), red)
	return img
}
