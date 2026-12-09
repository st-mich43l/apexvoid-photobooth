package live

import (
	"math"
	"slices"
)

// Detector results are matched to tracks by geometry alone: overlap, distance
// and size. A match that has a close rival is not made. Giving a face a new
// track costs a moment without enhancement; giving it another face's track
// would put an effect where it does not belong.

const (
	matchFloor   = 0.25 // affinity below this is not the same face
	rivalRatio   = 0.6  // a second candidate this close to the best makes it ambiguous
	matchMaxDist = 0.7  // of the face size
	matchSize    = 1.6  // largest ratio between the sizes
)

// affinity says how likely two boxes are one face seen once.
func affinity(a, b Box) float64 {
	if a.Size() <= 0 || b.Size() <= 0 {
		return 0
	}
	if r := a.Size() / b.Size(); r > matchSize || r < 1/matchSize {
		return 0
	}
	ca, cb := a.Center(), b.Center()
	dist := math.Hypot(ca.X-cb.X, ca.Y-cb.Y) / ((a.Size() + b.Size()) / 2)
	if dist > matchMaxDist {
		return 0
	}
	return (a.IoU(b) + (1 - dist/matchMaxDist)) / 2
}

type matching struct {
	pairs     map[int]int // detection -> track
	ambiguous []int       // tracks that must not be continued
}

// associate pairs detections with where the tracks were in the same frame.
func associate(tracks, detections []Box) matching {
	type candidate struct {
		d, t  int
		score float64
	}
	var all []candidate
	scores := make([][]float64, len(detections))
	for d, det := range detections {
		scores[d] = make([]float64, len(tracks))
		for t, tr := range tracks {
			if s := affinity(det, tr); s >= matchFloor {
				scores[d][t] = s
				all = append(all, candidate{d, t, s})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b candidate) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return 0
	})
	// a detection with two plausible tracks, or a track with two plausible
	// detections, says nothing reliable about which is which
	badTrack := make([]bool, len(tracks))
	badDet := make([]bool, len(detections))
	for _, c := range all {
		for t := range tracks {
			if t != c.t && scores[c.d][t] >= rivalRatio*c.score {
				badTrack[t], badTrack[c.t], badDet[c.d] = true, true, true
			}
		}
		for d := range detections {
			if d != c.d && scores[d][c.t] >= rivalRatio*c.score {
				badTrack[c.t], badDet[c.d], badDet[d] = true, true, true
			}
		}
	}
	m := matching{pairs: map[int]int{}}
	used := make([]bool, len(tracks))
	for _, c := range all {
		if _, done := m.pairs[c.d]; done || used[c.t] || badTrack[c.t] || badDet[c.d] {
			continue
		}
		m.pairs[c.d], used[c.t] = c.t, true
	}
	for t, bad := range badTrack {
		if bad {
			m.ambiguous = append(m.ambiguous, t)
		}
	}
	return m
}
