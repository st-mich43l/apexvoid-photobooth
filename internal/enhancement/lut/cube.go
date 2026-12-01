// Package lut parses and applies 3D colour look-up tables in the Adobe/Resolve
// ".cube" text format. Only 3D tables are supported: 1D and combined 1D+3D files
// are rejected with ErrUnsupported1D rather than being partly interpreted.
//
// Supported keywords: TITLE, LUT_3D_SIZE, DOMAIN_MIN, DOMAIN_MAX and the
// Resolve-style LUT_3D_INPUT_RANGE (an equivalent of a uniform domain).
// Comment lines start with '#'. Data rows hold three numbers (scientific
// notation allowed) with the red index changing fastest, then green, then blue.
//
// Every imported file is untrusted: sizes, counts and every number are
// validated and anything malformed is an error. Nothing is clamped silently at
// parse time.
package lut

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Limits for imported files (documented in docs/PHOTO_ENHANCEMENT.md).
const (
	MaxFileBytes = 16 << 20 // a 65³ table is ~8 MB of text
	MinSize      = 2
	MaxSize      = 65
	// MaxOutput bounds table output values. Photographic LUTs stay within 0..1
	// with small excursions; anything far outside is treated as invalid data.
	MaxOutput = 2.0
	MinOutput = -1.0
	// MaxDomain bounds DOMAIN_MIN/DOMAIN_MAX.
	MaxDomain   = 4.0
	maxLineLen  = 4096
	maxTitleLen = 200
)

var (
	ErrTooLarge      = errors.New("the LUT file is larger than 16 MB")
	ErrUnsupported1D = errors.New("1D and combined 1D/3D LUTs are not supported; use a 3D .cube LUT")
	ErrNoSize        = errors.New("LUT_3D_SIZE is missing")
)

// ParseError points at the offending line.
type ParseError struct {
	Line int
	Msg  string
}

func (e *ParseError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// Table is a parsed 3D LUT. Data holds Size³ RGB triples, red fastest.
type Table struct {
	Title     string
	Size      int
	DomainMin [3]float32
	DomainMax [3]float32
	Data      []float32
	SHA256    string // of the file bytes as imported (content identity)
}

// Parse reads a .cube file.
func Parse(data []byte) (*Table, error) {
	if len(data) > MaxFileBytes {
		return nil, ErrTooLarge
	}
	sum := sha256.Sum256(data)
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	t := &Table{DomainMax: [3]float32{1, 1, 1}, SHA256: hex.EncodeToString(sum[:])}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 1024), maxLineLen)
	seen := map[string]bool{}
	want, n, lineNo := 0, 0, 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		first := line[0]
		if (first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z') || first == '_' {
			if n > 0 {
				return nil, &ParseError{lineNo, "keywords must come before the table data"}
			}
			if err := t.keyword(line, lineNo, seen); err != nil {
				return nil, err
			}
			if t.Size > 0 && want == 0 {
				want = t.Size * t.Size * t.Size
				t.Data = make([]float32, 0, want*3)
			}
			continue
		}
		if want == 0 {
			return nil, &ParseError{lineNo, "table data before LUT_3D_SIZE"}
		}
		if n >= want {
			return nil, &ParseError{lineNo, fmt.Sprintf("more than %d data rows for LUT_3D_SIZE %d", want, t.Size)}
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, &ParseError{lineNo, "a data row must hold exactly three numbers"}
		}
		for _, s := range f {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, &ParseError{lineNo, fmt.Sprintf("%q is not a number", s)}
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, &ParseError{lineNo, "NaN and infinite values are not allowed"}
			}
			if v < MinOutput || v > MaxOutput {
				return nil, &ParseError{lineNo, fmt.Sprintf("value %g is outside %g..%g", v, MinOutput, MaxOutput)}
			}
			t.Data = append(t.Data, float32(v))
		}
		n++
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, &ParseError{lineNo + 1, "line is too long"}
		}
		return nil, err
	}
	if t.Size == 0 {
		return nil, ErrNoSize
	}
	if err := t.checkDomain(); err != nil {
		return nil, err
	}
	if n != want {
		return nil, fmt.Errorf("LUT_3D_SIZE %d needs %d data rows, found %d", t.Size, want, n)
	}
	return t, nil
}

func (t *Table) keyword(line string, lineNo int, seen map[string]bool) error {
	var key, rest string
	if i := strings.IndexAny(line, " \t"); i >= 0 {
		key, rest = line[:i], strings.TrimSpace(line[i+1:])
	} else {
		key, rest = line, ""
	}
	if seen[key] {
		return &ParseError{lineNo, key + " appears more than once"}
	}
	seen[key] = true
	switch key {
	case "TITLE":
		title := strings.TrimSpace(rest)
		if len(title) >= 2 && title[0] == '"' && title[len(title)-1] == '"' {
			title = title[1 : len(title)-1]
		}
		if len(title) > maxTitleLen {
			return &ParseError{lineNo, "TITLE is too long"}
		}
		t.Title = title
	case "LUT_3D_SIZE":
		v, err := strconv.Atoi(strings.TrimSpace(rest))
		if err != nil || v < MinSize || v > MaxSize {
			return &ParseError{lineNo, fmt.Sprintf("LUT_3D_SIZE must be a whole number from %d to %d", MinSize, MaxSize)}
		}
		t.Size = v
	case "LUT_1D_SIZE", "LUT_1D_INPUT_RANGE":
		return ErrUnsupported1D
	case "DOMAIN_MIN", "DOMAIN_MAX":
		v, err := triple(rest)
		if err != nil {
			return &ParseError{lineNo, key + ": " + err.Error()}
		}
		if seen["LUT_3D_INPUT_RANGE"] {
			return &ParseError{lineNo, "use either DOMAIN_MIN/DOMAIN_MAX or LUT_3D_INPUT_RANGE, not both"}
		}
		if key == "DOMAIN_MIN" {
			t.DomainMin = v
		} else {
			t.DomainMax = v
		}
	case "LUT_3D_INPUT_RANGE":
		f := strings.Fields(rest)
		if len(f) != 2 {
			return &ParseError{lineNo, "LUT_3D_INPUT_RANGE needs two numbers"}
		}
		lo, err1 := parseFinite(f[0])
		hi, err2 := parseFinite(f[1])
		if err1 != nil || err2 != nil {
			return &ParseError{lineNo, "LUT_3D_INPUT_RANGE needs two finite numbers"}
		}
		if seen["DOMAIN_MIN"] || seen["DOMAIN_MAX"] {
			return &ParseError{lineNo, "use either DOMAIN_MIN/DOMAIN_MAX or LUT_3D_INPUT_RANGE, not both"}
		}
		t.DomainMin = [3]float32{float32(lo), float32(lo), float32(lo)}
		t.DomainMax = [3]float32{float32(hi), float32(hi), float32(hi)}
	default:
		return &ParseError{lineNo, fmt.Sprintf("unsupported keyword %q", key)}
	}
	return nil
}

func (t *Table) checkDomain() error {
	for c := 0; c < 3; c++ {
		lo, hi := t.DomainMin[c], t.DomainMax[c]
		if lo < -MaxDomain || hi > MaxDomain || lo > MaxDomain || hi < -MaxDomain {
			return fmt.Errorf("the LUT domain must stay within ±%g", MaxDomain)
		}
		if hi-lo < 1e-6 {
			return errors.New("DOMAIN_MAX must be greater than DOMAIN_MIN for every channel")
		}
	}
	return nil
}

func triple(s string) ([3]float32, error) {
	f := strings.Fields(s)
	if len(f) != 3 {
		return [3]float32{}, errors.New("needs three numbers")
	}
	var v [3]float32
	for i, x := range f {
		n, err := parseFinite(x)
		if err != nil {
			return v, err
		}
		v[i] = float32(n)
	}
	return v, nil
}

func parseFinite(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("NaN and infinite values are not allowed")
	}
	return v, nil
}

// Identity returns an n³ table that maps every colour to itself (tests and
// calibration).
func Identity(n int) *Table {
	t := &Table{Title: "identity", Size: n, DomainMax: [3]float32{1, 1, 1}, Data: make([]float32, 0, n*n*n*3)}
	for b := 0; b < n; b++ {
		for g := 0; g < n; g++ {
			for r := 0; r < n; r++ {
				d := float32(n - 1)
				t.Data = append(t.Data, float32(r)/d, float32(g)/d, float32(b)/d)
			}
		}
	}
	return t
}

// Generate builds an n³ table from a colour function (built-in asset generation and tests).
func Generate(title string, n int, f func(r, g, b float64) (float64, float64, float64)) *Table {
	t := &Table{Title: title, Size: n, DomainMax: [3]float32{1, 1, 1}, Data: make([]float32, 0, n*n*n*3)}
	d := float64(n - 1)
	for b := 0; b < n; b++ {
		for g := 0; g < n; g++ {
			for r := 0; r < n; r++ {
				x, y, z := f(float64(r)/d, float64(g)/d, float64(b)/d)
				t.Data = append(t.Data, float32(x), float32(y), float32(z))
			}
		}
	}
	return t
}

// Encode writes the table as a .cube file (six decimals, red fastest).
func (t *Table) Encode() []byte {
	var b bytes.Buffer
	if t.Title != "" {
		fmt.Fprintf(&b, "TITLE \"%s\"\n", strings.ReplaceAll(t.Title, "\"", "'"))
	}
	fmt.Fprintf(&b, "LUT_3D_SIZE %d\n", t.Size)
	if t.DomainMin != [3]float32{} || t.DomainMax != [3]float32{1, 1, 1} {
		fmt.Fprintf(&b, "DOMAIN_MIN %g %g %g\nDOMAIN_MAX %g %g %g\n", t.DomainMin[0], t.DomainMin[1], t.DomainMin[2], t.DomainMax[0], t.DomainMax[1], t.DomainMax[2])
	}
	for i := 0; i+2 < len(t.Data); i += 3 {
		fmt.Fprintf(&b, "%.6f %.6f %.6f\n", t.Data[i], t.Data[i+1], t.Data[i+2])
	}
	return b.Bytes()
}

// Sample maps an RGB value (in the table's input encoding, normally display
// sRGB 0..1) through the table with trilinear interpolation. Inputs outside the
// domain are clamped to its edge.
func (t *Table) Sample(r, g, b float32) (float32, float32, float32) {
	n := t.Size
	m := float32(n - 1)
	idx := func(v float32, c int) (int, float32) {
		x := (v - t.DomainMin[c]) / (t.DomainMax[c] - t.DomainMin[c]) * m
		if !(x > 0) { // also catches NaN
			return 0, 0
		}
		if x >= m {
			return n - 2, 1
		}
		i := int(x)
		return i, x - float32(i)
	}
	ri, rf := idx(r, 0)
	gi, gf := idx(g, 1)
	bi, bf := idx(b, 2)
	d := t.Data
	stride1, stride2 := n*3, n*n*3
	base := bi*stride2 + gi*stride1 + ri*3
	var out [3]float32
	for c := 0; c < 3; c++ {
		p := base + c
		c000, c100 := d[p], d[p+3]
		c010, c110 := d[p+stride1], d[p+stride1+3]
		c001, c101 := d[p+stride2], d[p+stride2+3]
		c011, c111 := d[p+stride2+stride1], d[p+stride2+stride1+3]
		x00 := c000 + (c100-c000)*rf
		x10 := c010 + (c110-c010)*rf
		x01 := c001 + (c101-c001)*rf
		x11 := c011 + (c111-c011)*rf
		y0 := x00 + (x10-x00)*gf
		y1 := x01 + (x11-x01)*gf
		out[c] = y0 + (y1-y0)*bf
	}
	return out[0], out[1], out[2]
}

// LogWorkflow reports whether a LUT's title or file name says it is meant for a
// log-encoded camera workflow (C-Log, S-Log, V-Log, LogC, F-Log, N-Log …). Such
// LUTs expect log footage and must not be applied to display-referred JPEGs.
func LogWorkflow(names ...string) bool {
	for _, n := range names {
		s := strings.ToLower(n)
		s = strings.NewReplacer("-", "", "_", "", " ", "", ".", "").Replace(s)
		for _, k := range []string{"clog", "slog", "vlog", "logc", "flog", "nlog", "dlog", "hlg", "logtorec709", "log2rec709", "logtorec", "arrilog", "redlog", "log3g10", "bmdfilm", "cineon"} {
			if strings.Contains(s, k) {
				return true
			}
		}
	}
	return false
}
