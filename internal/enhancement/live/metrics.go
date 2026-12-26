package live

import (
	"slices"
	"time"
)

// Status is a snapshot of the engine for the operator. It holds counts and
// durations only: no image data, names of files or addresses.
type Status struct {
	// Running: someone is watching the enhanced preview.
	Running     bool   `json:"running"`
	Subscribers int    `json:"subscribers"`
	Processing  bool   `json:"processing"` // frames are being graded (not passed through)
	Look        string `json:"look,omitempty"`
	// Fallback says why the camera's own frames are shown although a look is on:
	// "" | "overload" | "error".
	Fallback   string `json:"fallback,omitempty"`
	Quality    string `json:"quality"` // configured
	Level      Level  `json:"level"`   // in use
	Adaptive   bool   `json:"adaptive"`
	Yielding   bool   `json:"yielding"` // slowed for capture, composition or recording
	Workers    int    `json:"workers"`
	Busy       int    `json:"busy"`
	Generation uint64 `json:"generation"`
	Revision   uint64 `json:"revision"`

	InputFPS  float64 `json:"inputFps"`
	OutputFPS float64 `json:"outputFps"` // distinct frames delivered; nothing is repeated

	// over the most recent frames, milliseconds
	ProcessP50 float64 `json:"processP50"`
	ProcessP95 float64 `json:"processP95"`
	AgeP50     float64 `json:"ageP50"` // camera delivery to ready to send
	AgeP95     float64 `json:"ageP95"`
	DecodeMS   float64 `json:"decodeMs"`
	ScaleMS    float64 `json:"scaleMs"`
	GradeMS    float64 `json:"gradeMs"`
	EncodeMS   float64 `json:"encodeMs"`
	BakeMS     float64 `json:"bakeMs"` // preparing the current look

	// size of the latest processed frame, as it came and as it is shown
	SourceWidth  int `json:"sourceWidth"`
	SourceHeight int `json:"sourceHeight"`
	Width        int `json:"width"`
	Height       int `json:"height"`

	// totals since the application started
	Received  uint64 `json:"received"`
	Processed uint64 `json:"processed"`
	Dropped   uint64 `json:"dropped"`  // the three below together
	Paced     uint64 `json:"paced"`    // above the target rate: never attempted
	Replaced  uint64 `json:"replaced"` // a newer frame arrived before a worker was free
	Late      uint64 `json:"late"`     // finished after a newer one, or for an old look or camera
	Errors    uint64 `json:"errors"`
	Fallbacks uint64 `json:"fallbacks"` // times the preview fell back to raw

	Beauty BeautyStatus `json:"beauty"`
}

const (
	window    = 3 * time.Second // frame rates
	maxEvents = 256
)

// times keeps recent event times for a rate.
type times struct{ at []time.Time }

func (t *times) add(now time.Time) {
	if len(t.at) >= maxEvents {
		t.at = append(t.at[:0], t.at[len(t.at)-maxEvents/2:]...)
	}
	t.at = append(t.at, now)
}

// rate is events per second over the last window, or since from if that is
// shorter.
func (t *times) rate(now, from time.Time) float64 {
	if lo := now.Add(-window); from.Before(lo) {
		from = lo
	}
	n := 0
	for i := len(t.at) - 1; i >= 0 && t.at[i].After(from); i-- {
		n++
	}
	if d := now.Sub(from); d > 200*time.Millisecond {
		return float64(n) / d.Seconds()
	}
	return 0
}

type frameSample struct {
	total, age time.Duration
	timings
}

// ring is the most recent processed frames.
type ring struct {
	s    [maxEvents]frameSample
	n, i int
}

func (r *ring) add(s frameSample) {
	r.s[r.i] = s
	r.i = (r.i + 1) % len(r.s)
	r.n = min(r.n+1, len(r.s))
}

func (r *ring) reset() { r.n, r.i = 0, 0 }

func percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	return d[int(p*float64(len(d)-1)+0.5)]
}

func (r *ring) totals() []time.Duration {
	d := make([]time.Duration, r.n)
	for i := range d {
		d[i] = r.s[i].total
	}
	slices.Sort(d)
	return d
}

// beautyP95 is the 95th percentile of the retouch over the recent frames that had
// one, and how many there were.
func (r *ring) beautyP95() (time.Duration, int) {
	d := r.beautyDurations()
	return percentile(d, .95), len(d)
}

func (r *ring) beautyPercentiles() (p50, p95 float64) {
	d := r.beautyDurations()
	return ms(percentile(d, .5)), ms(percentile(d, .95))
}

func (r *ring) beautyDurations() []time.Duration {
	var d []time.Duration
	for i := 0; i < r.n; i++ {
		if r.s[i].enhanced > 0 {
			d = append(d, r.s[i].beauty)
		}
	}
	slices.Sort(d)
	return d
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func (r *ring) fill(st *Status) {
	if r.n == 0 {
		return
	}
	total := r.totals()
	age := make([]time.Duration, r.n)
	var sum timings
	for i := 0; i < r.n; i++ {
		age[i] = r.s[i].age
		sum.decode += r.s[i].decode
		sum.scale += r.s[i].scale
		sum.grade += r.s[i].grade
		sum.encode += r.s[i].encode
	}
	slices.Sort(age)
	n := time.Duration(r.n)
	st.ProcessP50, st.ProcessP95 = ms(percentile(total, .5)), ms(percentile(total, .95))
	st.AgeP50, st.AgeP95 = ms(percentile(age, .5)), ms(percentile(age, .95))
	st.DecodeMS, st.ScaleMS, st.GradeMS, st.EncodeMS = ms(sum.decode/n), ms(sum.scale/n), ms(sum.grade/n), ms(sum.encode/n)
}
