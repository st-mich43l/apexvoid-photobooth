package live

// FaceStatus is how the facial analysis is doing, for the operator. It holds
// counts and durations: no positions, landmarks or masks.
type FaceStatus struct {
	State   string `json:"state"`
	Problem string `json:"problem,omitempty"` // why the models cannot be opened

	Detected int `json:"detected"` // faces the latest detector pass found
	Tracked  int `json:"tracked"`  // followed right now
	Masked   int `json:"masked"`   // with a skin region that can be trusted now

	DetectHz   float64 `json:"detectHz"`
	SegmentHz  float64 `json:"segmentHz"`
	DetectP50  float64 `json:"detectP50"` // ms, all detector passes of one request
	DetectP95  float64 `json:"detectP95"`
	SegmentP50 float64 `json:"segmentP50"` // ms, one face
	SegmentP95 float64 `json:"segmentP95"`
	FollowP50  float64 `json:"followP50"` // ms per frame
	FollowP95  float64 `json:"followP95"`

	Lost      uint64 `json:"lost"`      // times following a face broke
	Recovered uint64 `json:"recovered"` // times it was picked up again
	Cuts      uint64 `json:"cuts"`      // scene changes that dropped everything
	Stale     uint64 `json:"stale"`     // results thrown away as out of date
	Errors    uint64 `json:"errors"`

	Tracks []TrackStatus `json:"tracks"`
}

// TrackStatus is one face's temporary number and condition.
type TrackStatus struct {
	Track      int     `json:"track"`
	State      string  `json:"state"`
	Confidence float64 `json:"confidence"`
	MaskAgeMS  int64   `json:"maskAgeMs"` // -1 without a usable mask
	Hold       string  `json:"hold,omitempty"`
}

func (a *analysis) status() FaceStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := FaceStatus{State: a.stateLocked(), Problem: a.absent, Tracks: []TrackStatus{},
		Lost: a.faces.lost, Recovered: a.faces.recovered, Cuts: a.faces.cuts, Stale: a.stale, Errors: a.errored}
	if !a.active {
		return st
	}
	now := a.now()
	st.Detected = a.detected
	st.DetectHz, st.SegmentHz = a.detects.rate(now, a.since), a.segments.rate(now, a.since)
	st.DetectP50, st.DetectP95 = a.detectCost.percentiles()
	st.SegmentP50, st.SegmentP95 = a.segmentCost.percentiles()
	st.FollowP50, st.FollowP95 = a.follow.percentiles()
	for _, f := range a.faces.faces(a.limits) {
		t := TrackStatus{Track: f.Track, State: f.State, Confidence: f.Confidence, MaskAgeMS: -1, Hold: f.Hold}
		if f.State == TrackTracked {
			st.Tracked++
		}
		if f.Skin != nil {
			st.Masked++
			t.MaskAgeMS = f.Skin.Age.Milliseconds()
		}
		st.Tracks = append(st.Tracks, t)
	}
	return st
}
