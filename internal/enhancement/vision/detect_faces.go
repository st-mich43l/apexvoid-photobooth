package vision

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"sort"
)

// faceRunner is the part of the BlazeFace detector the multi-scale search needs.
type faceRunner interface {
	Run(ctx context.Context, input []float32) (boxes, scores []float32, err error)
}

// BlazeFace Short Range sees a 128x128 frame and is tuned for faces that fill a
// good part of it. In a full frame a face that is ~5 % of the width is ~6 px
// of model input and is missed (a woman in sunglasses and three school girls
// in the PE-3.0 evaluation set returned zero faces). The search therefore also
// scans overlapping square tiles, but tile detections are *not* trusted like
// full-frame ones: enlarged texture produces confident-looking false faces at
// scores of 0.50-0.58 that real faces do not share (real small faces scored
// 0.68-0.82 and were found by several overlapping tiles). A tile-only face is
// accepted only when its cluster is both confident and repeated.
const (
	// tileFractions are tile side lengths as fractions of the short image side.
	// Each is scanned with 50 % overlap.
	tileMinShortSide = 360 // below this the full frame already shows the faces at usable size
	// tileEdgeMargin: a box that touches a tile border that is not an image border
	// is a face cut in half by the tile and is dropped.
	tileEdgeMargin = 0.04
	// A tile-only face needs a repeated detection (tileClusterMinHits tiles agree)
	// whose best score reaches tileClusterMinConfidence. Measured on the PE-3.0
	// set: false tile faces peaked at 0.58, real small faces at 0.68 or more.
	// A lone detection must reach tileSingleHitConfidence.
	tileClusterMinConfidence = 0.65
	tileClusterMinHits       = 2
	tileSingleHitConfidence  = 0.85
	// duplicate suppression between sources
	mergeIoU = 0.3
	mergeIoM = 0.6 // intersection over the smaller box: a box inside another is the same face
)

var tileFractions = []float64{0.6, 0.4}

// DetectFaces finds faces in a photograph with the pinned detector: one pass over
// the full frame plus a bounded set of tile passes for small faces.
func DetectFaces(ctx context.Context, run faceRunner, src image.Image) ([]Face, error) {
	if run == nil || src == nil || src.Bounds().Empty() {
		return nil, errors.New("vision: face detection is not ready")
	}
	img := asNRGBA(src)
	bounds := img.Bounds()
	full, err := detectIn(ctx, run, img, bounds)
	if err != nil {
		return nil, err
	}
	short := min(bounds.Dx(), bounds.Dy())
	if short < tileMinShortSide {
		return full, nil
	}
	var tiles []Face
	for _, fraction := range tileFractions {
		side := int(float64(short) * fraction)
		for _, r := range tileGrid(bounds, side) {
			found, err := detectIn(ctx, run, img, r)
			if err != nil {
				return nil, err
			}
			margin := int(float64(side) * tileEdgeMargin)
			for _, f := range found {
				if !clippedByTile(f.Bounds, r, bounds, margin) {
					tiles = append(tiles, f)
				}
			}
		}
	}
	return mergeFaces(full, acceptTileClusters(tiles)), nil
}

// tileGrid returns square tiles of the given side covering bounds with 50 %
// overlap; the last tile on each axis is shifted back so it ends on the border.
func tileGrid(bounds image.Rectangle, side int) []image.Rectangle {
	side = max(1, min(side, min(bounds.Dx(), bounds.Dy())))
	step := max(1, side/2)
	var out []image.Rectangle
	for y := bounds.Min.Y; ; y += step {
		top := min(y, bounds.Max.Y-side)
		for x := bounds.Min.X; ; x += step {
			left := min(x, bounds.Max.X-side)
			out = append(out, image.Rect(left, top, left+side, top+side))
			if left+side >= bounds.Max.X {
				break
			}
		}
		if top+side >= bounds.Max.Y {
			break
		}
	}
	return out
}

func clippedByTile(box, tile, frame image.Rectangle, margin int) bool {
	return (tile.Min.X > frame.Min.X && box.Min.X <= tile.Min.X+margin) ||
		(tile.Max.X < frame.Max.X && box.Max.X >= tile.Max.X-margin) ||
		(tile.Min.Y > frame.Min.Y && box.Min.Y <= tile.Min.Y+margin) ||
		(tile.Max.Y < frame.Max.Y && box.Max.Y >= tile.Max.Y-margin)
}

func detectIn(ctx context.Context, run faceRunner, img *image.NRGBA, r image.Rectangle) ([]Face, error) {
	view := img.SubImage(r)
	input, scale, padX, padY, err := LetterboxRGB(view)
	if err != nil {
		return nil, err
	}
	boxes, scores, err := run.Run(ctx, input)
	if err != nil {
		return nil, err
	}
	return DecodeFaces(boxes, scores, r, scale, padX, padY)
}

func asNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok {
		return n
	}
	b := src.Bounds()
	n := image.NewNRGBA(b)
	draw.Draw(n, b, src, b.Min, draw.Src)
	return n
}

// tileCandidate is one face found by the tile passes; Hits counts the
// overlapping tile detections that agreed on it and Face.Confidence is their mean.
type tileCandidate struct {
	Face
	Hits int
	Max  float32
}

// clusterTileFaces groups tile detections of the same face (they repeat across
// overlapping tiles and scales). The representative is the most confident member,
// not a blend, so a face is never averaged with a neighbour.
func clusterTileFaces(tiles []Face) []tileCandidate {
	sort.SliceStable(tiles, func(i, j int) bool { return tiles[i].Confidence > tiles[j].Confidence })
	var clusters []*tileCandidate
	var sums []float64
	for _, f := range tiles {
		placed := false
		for i, c := range clusters {
			if sameFace(f.Bounds, c.Bounds) {
				c.Hits++
				sums[i] += float64(f.Confidence)
				placed = true
				break
			}
		}
		if !placed {
			clusters = append(clusters, &tileCandidate{Face: f, Hits: 1, Max: f.Confidence})
			sums = append(sums, float64(f.Confidence))
		}
	}
	out := make([]tileCandidate, len(clusters))
	for i, c := range clusters {
		c.Confidence = float32(sums[i] / float64(c.Hits))
		out[i] = *c
	}
	return out
}

// acceptTileClusters keeps the tile-only faces that are confident and repeated.
func acceptTileClusters(tiles []Face) []Face {
	var out []Face
	for _, c := range clusterTileFaces(tiles) {
		if (c.Hits >= tileClusterMinHits && float64(c.Max) >= tileClusterMinConfidence) || float64(c.Max) >= tileSingleHitConfidence {
			out = append(out, c.Face)
		}
	}
	return out
}

// mergeFaces combines the full-frame faces with the accepted tile faces, most
// confident first, dropping a box that duplicates one already kept.
func mergeFaces(full, tiles []Face) []Face {
	all := append(append([]Face(nil), full...), tiles...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Confidence > all[j].Confidence })
	kept := make([]Face, 0, len(all))
	for _, f := range all {
		dup := false
		for _, k := range kept {
			if sameFace(f.Bounds, k.Bounds) {
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, f)
		}
	}
	return kept
}

func sameFace(a, b image.Rectangle) bool {
	inter := a.Intersect(b)
	if inter.Empty() {
		return false
	}
	ia := float64(inter.Dx() * inter.Dy())
	aa, ba := float64(a.Dx()*a.Dy()), float64(b.Dx()*b.Dy())
	return ia/(aa+ba-ia) > mergeIoU || ia/min(aa, ba) > mergeIoM
}
