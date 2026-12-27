package live

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// PE-5.5, step 1: what happens to the masks of a moving face. diagnose turns what a
// maskTrace recorded into numbers a person can read; the Windows evaluation prints
// them for every scene. Nothing here decides anything.

type spread struct {
	N             int
	P50, P90, Max float64
}

func spreadOf(v []float64) spread {
	if len(v) == 0 {
		return spread{}
	}
	s := slices.Clone(v)
	slices.Sort(s)
	at := func(q float64) float64 { return s[min(len(s)-1, int(q*float64(len(s))))] }
	return spread{N: len(s), P50: at(.5), P90: at(.9), Max: s[len(s)-1]}
}

func (s spread) String() string {
	if s.N == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.0f/%.0f/%.0f (n %d)", s.P50, s.P90, s.Max, s.N)
}

// measures are the medians of the guards' measures in the frames refused for one reason.
type measures struct {
	N                                      int
	AgeMS, Shift, Scale, Like, Tilt, Speed float64
}

type maskDiag struct {
	Fixture, Scene, Recipe string
	FaceFrames             int            // faces judged, over all frames
	Used                   int            // of them with a retouch
	Reasons                map[string]int // faces refused, by reason
	StrengthMean           float64        // of the used
	Full                   int            // used at full strength
	Runs                   spread         // ms of an unbroken run of used frames, per face
	RunsUnderEase          int            // runs shorter than the ease-in
	RunEnd                 map[string]int // why each run ended
	Gaps                   spread         // ms from a run ending to the next one starting
	AgeUsed                spread         // ms, the mask's age in used frames
	Queue, Detect, Between spread         // ms: asked → taken, detector, detector done → this mask's segmentation began
	Segment, Total         spread         // ms: one segmentation; captured frame → mask usable
	Refresh                spread         // ms between the frames two masks of a face were computed from
	Holes                  spread         // ms a face had no mask within the age limit, between two masks
	HolesN, MaskN          int
	At                     map[string]measures // guards' measures by reason ("used" for the used)
	DetectP50, DetectP95   float64             // the analysis' own count, ms
	SegmentP50, SegmentP95 float64
}

func ms64(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func diagnose(v []verdict, masks []maskEvent, limit time.Duration) maskDiag {
	d := maskDiag{Reasons: map[string]int{}, RunEnd: map[string]int{}, At: map[string]measures{}}
	sort.SliceStable(v, func(i, j int) bool { return v[i].seq < v[j].seq })
	byTrack := map[int][]verdict{}
	for _, x := range v {
		byTrack[x.track] = append(byTrack[x.track], x)
		d.FaceFrames++
		if x.why == "" {
			d.Used++
			d.StrengthMean += x.strength
			if x.strength >= 1 {
				d.Full++
			}
		} else {
			d.Reasons[x.why]++
		}
	}
	if d.Used > 0 {
		d.StrengthMean /= float64(d.Used)
	}

	var runs, gaps, ages []float64
	trials := map[string][]trial{}
	for _, list := range byTrack {
		frame := frameInterval(list)
		var first, last time.Time
		var ended time.Time // when the current gap began
		inRun := false
		for _, x := range list {
			key := "used"
			if x.why != "" {
				key = x.why
			}
			if x.trial.hasMask {
				trials[key] = append(trials[key], x.trial)
			}
			if x.why == "" {
				ages = append(ages, ms64(x.trial.age))
				if !inRun {
					if !ended.IsZero() {
						gaps = append(gaps, ms64(x.at.Sub(ended)))
					}
					first, inRun = x.at, true
				}
				last = x.at
				continue
			}
			if inRun {
				run := last.Sub(first) + frame
				runs = append(runs, ms64(run))
				if run < easeIn {
					d.RunsUnderEase++
				}
				d.RunEnd[x.why]++
				ended, inRun = x.at, false
			}
		}
		if inRun {
			runs = append(runs, ms64(last.Sub(first)+frame))
			if last.Sub(first)+frame < easeIn {
				d.RunsUnderEase++
			}
		}
	}
	d.Runs, d.Gaps, d.AgeUsed = spreadOf(runs), spreadOf(gaps), spreadOf(ages)

	for key, list := range trials {
		var m measures
		pick := func(f func(trial) float64) float64 {
			xs := make([]float64, 0, len(list))
			for _, x := range list {
				xs = append(xs, f(x))
			}
			return spreadOf(xs).P50
		}
		m.N = len(list)
		m.AgeMS = pick(func(x trial) float64 { return ms64(x.age) })
		m.Shift, m.Scale = pick(func(x trial) float64 { return x.shift }), pick(func(x trial) float64 { return x.scale })
		m.Like, m.Tilt = pick(func(x trial) float64 { return x.like }), pick(func(x trial) float64 { return x.tilt })
		m.Speed = pick(func(x trial) float64 { return x.speed })
		d.At[key] = m
	}

	var queue, detect, between, segment, total, refresh, holes []float64
	byFace := map[int][]maskEvent{}
	for _, e := range masks {
		d.MaskN++
		queue = append(queue, ms64(e.began.Sub(e.submitted)))
		detect = append(detect, ms64(e.detected.Sub(e.began)))
		between = append(between, ms64(e.segStart.Sub(e.detected)))
		segment = append(segment, ms64(e.done.Sub(e.segStart)))
		total = append(total, ms64(e.done.Sub(e.captured)))
		byFace[e.track] = append(byFace[e.track], e)
	}
	for _, list := range byFace {
		sort.SliceStable(list, func(i, j int) bool { return list[i].done.Before(list[j].done) })
		for i := 1; i < len(list); i++ {
			refresh = append(refresh, ms64(list[i].captured.Sub(list[i-1].captured)))
			// the mask before is usable until limit after the frame it came from
			if hole := list[i].done.Sub(list[i-1].captured.Add(limit)); hole > 0 {
				holes = append(holes, ms64(hole))
				d.HolesN++
			}
		}
	}
	d.Queue, d.Detect, d.Between = spreadOf(queue), spreadOf(detect), spreadOf(between)
	d.Segment, d.Total, d.Refresh, d.Holes = spreadOf(segment), spreadOf(total), spreadOf(refresh), spreadOf(holes)
	return d
}

// frameInterval is the usual time between two frames of a face.
func frameInterval(list []verdict) time.Duration {
	var gaps []float64
	for i := 1; i < len(list); i++ {
		gaps = append(gaps, ms64(list[i].at.Sub(list[i-1].at)))
	}
	if len(gaps) == 0 {
		return 33 * time.Millisecond
	}
	return time.Duration(spreadOf(gaps).P50 * float64(time.Millisecond))
}

// Lines is the text of the diagnosis, one fact to a line, ready for a log.
func (d maskDiag) Lines() []string {
	var out []string
	add := func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) }
	add("faces judged %d, retouched %d (strength mean %.2f, full %d)", d.FaceFrames, d.Used, d.StrengthMean, d.Full)
	add("refused by reason: %s", counts(d.Reasons))
	add("runs of used frames, ms p50/p90/max: %s; %d shorter than the ease-in", d.Runs, d.RunsUnderEase)
	add("what ended a run: %s", counts(d.RunEnd))
	add("gaps between runs, ms: %s", d.Gaps)
	add("mask age in used frames, ms: %s", d.AgeUsed)
	add("a mask took, ms p50/p90/max: captured→usable %s | waited for a worker %s | detector %s | detector done→its segmentation began %s | segmentation %s",
		d.Total, d.Queue, d.Detect, d.Between, d.Segment)
	add("masks made %d; between the frames two masks come from, ms: %s; times a face was without a mask within the age limit %d, for ms: %s",
		d.MaskN, d.Refresh, d.HolesN, d.Holes)
	add("analysis' own detector p50/p95 %.0f/%.0f ms, segmentation %.0f/%.0f ms", d.DetectP50, d.DetectP95, d.SegmentP50, d.SegmentP95)
	keys := make([]string, 0, len(d.At))
	for k := range d.At {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m := d.At[k]
		add("guard measures when %-14s n %4d: age %4.0f ms (limit 500), shift %.2f (0.8), scale %.2f (1.25), likeness %.2f (0.6), tilt %.1f° (8), face speed %.1f sizes/s",
			k, m.N, m.AgeMS, m.Shift, m.Scale, m.Like, m.Tilt, m.Speed)
	}
	return out
}

func counts(m map[string]int) string {
	if len(m) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]] > m[keys[j]] || m[keys[i]] == m[keys[j]] && keys[i] < keys[j] })
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, m[k])
	}
	return strings.Join(parts, ", ")
}

// ---- tests of the diagnosis itself

func TestTheDiagnosisCountsRunsGapsAndWhatEndedThem(t *testing.T) {
	at := func(i int) time.Time { return epoch.Add(time.Duration(i) * 40 * time.Millisecond) }
	// 40 ms frames: 5 used, 3 refused for age, 10 used, 2 refused as moved, 2 used
	pattern := "UUUUUaaaUUUUUUUUUUmmUU"
	var v []verdict
	for i, c := range pattern {
		x := verdict{seq: uint64(i + 1), at: at(i), track: 1, trial: trial{hasMask: true, age: 100 * time.Millisecond}}
		switch c {
		case 'a':
			x.why = "hold_expired"
		case 'm':
			x.why = "hold_moved"
		default:
			x.strength = 1
		}
		v = append(v, x)
	}
	d := diagnose(v, nil, 500*time.Millisecond)
	if d.FaceFrames != 22 || d.Used != 17 || d.Reasons["hold_expired"] != 3 || d.Reasons["hold_moved"] != 2 {
		t.Fatalf("counts: %+v", d)
	}
	if d.Runs.N != 3 || d.Runs.Max != 400 || d.RunsUnderEase != 2 { // 5 frames = 200 ms, 10 = 400 ms, 2 = 80 ms
		t.Errorf("runs: %+v, %d under the ease-in", d.Runs, d.RunsUnderEase)
	}
	if d.RunEnd["hold_expired"] != 1 || d.RunEnd["hold_moved"] != 1 {
		t.Errorf("what ended the runs: %v", d.RunEnd)
	}
	if d.Gaps.N != 2 || d.Gaps.Max != 120 {
		t.Errorf("gaps: %+v", d.Gaps)
	}
	if m := d.At["hold_moved"]; m.N != 2 || m.AgeMS != 100 {
		t.Errorf("measures: %+v", m)
	}
}

func TestTheDiagnosisFindsTheTimeWithoutAMask(t *testing.T) {
	c := epoch
	ev := func(captured, done time.Duration) maskEvent {
		return maskEvent{track: 1, captured: c.Add(captured), submitted: c.Add(captured), began: c.Add(captured + 10*time.Millisecond),
			detected: c.Add(captured + 50*time.Millisecond), segStart: c.Add(captured + 60*time.Millisecond), done: c.Add(done)}
	}
	// the first mask comes from a frame at 0 and is usable until 500 ms; the second, from 400 ms, only at 650 ms
	d := diagnose(nil, []maskEvent{ev(0, 100*time.Millisecond), ev(400*time.Millisecond, 650*time.Millisecond)}, 500*time.Millisecond)
	if d.HolesN != 1 || d.Holes.Max != 150 || d.Refresh.Max != 400 || d.Total.Max != 250 {
		t.Fatalf("%+v", d)
	}
	if d.Queue.Max != 10 || d.Detect.Max != 40 || d.Between.Max != 10 {
		t.Errorf("parts of a mask's making: %+v %+v %+v", d.Queue, d.Detect, d.Between)
	}
}

// The trace must see what the engine does and change nothing: a retouch is made with
// it and the masks are recorded.
func TestTheEngineRecordsMasksAndVerdictsWhenAskedTo(t *testing.T) {
	tr := &maskTrace{}
	src := newFakeSource()
	e := New(src, Options{keepFaces: true, trace: tr, Faces: func() (FaceModel, error) { return &colourModel{}, nil }})
	t.Cleanup(e.Close)
	e.SetRecipe(Recipe{Enabled: true, Beauty: softBeauty(t), Name: "beauty"})
	cam := newMovingDisc(t, src)
	s := watch(t, e)
	cam.run(t)
	until(t, s, "a retouched frame", func(Output) bool { return enhanced(e) })
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if v, m := tr.snapshot(); len(m) >= 3 && len(v) >= 30 {
			break
		}
		next(t, s)
	}
	v, m := tr.snapshot()
	if len(m) < 3 || len(v) < 30 {
		t.Fatalf("recorded %d verdicts and %d masks", len(v), len(m))
	}
	used := 0
	for _, x := range v {
		if x.why == "" {
			used++
			if x.strength <= 0 || !x.trial.hasMask || x.trial.age > 500*time.Millisecond {
				t.Fatalf("a used face with %+v", x)
			}
		}
	}
	if used == 0 {
		t.Fatalf("no used frame among %d", len(v))
	}
	for _, x := range m {
		if x.done.Before(x.captured) || x.segStart.Before(x.detected) || x.detected.Before(x.began) || x.began.Before(x.submitted) {
			t.Fatalf("a mask whose making ran backwards: %+v", x)
		}
	}
	d := diagnose(v, m, defaultMaskLimits.Age)
	if d.Used != used || d.Runs.N == 0 {
		t.Errorf("diagnosis: %+v", d)
	}
}
