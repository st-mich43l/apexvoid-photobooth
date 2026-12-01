package lut

import (
	"errors"
	"math"
	"strings"
	"testing"
)

const tiny = `# comment
TITLE "tiny test"
LUT_3D_SIZE 2
DOMAIN_MIN 0 0 0
DOMAIN_MAX 1 1 1

0 0 0
1 0 0
0 1 0
1 1 0
0 0 1
1 0 1
0 1 1
1 1 1
`

func TestParseValidCubeAndOrdering(t *testing.T) {
	tb, err := Parse([]byte(tiny))
	if err != nil {
		t.Fatal(err)
	}
	if tb.Title != "tiny test" || tb.Size != 2 || len(tb.Data) != 24 || len(tb.SHA256) != 64 {
		t.Fatalf("unexpected table %+v", tb)
	}
	// red changes fastest: row 1 is (r=1,g=0,b=0)
	if tb.Data[3] != 1 || tb.Data[4] != 0 || tb.Data[5] != 0 {
		t.Fatalf("red must change fastest, row 1 = %v", tb.Data[3:6])
	}
	r, g, b := tb.Sample(0.25, 0.5, 0.75)
	if !near(r, 0.25) || !near(g, 0.5) || !near(b, 0.75) {
		t.Fatalf("identity sample = %v %v %v", r, g, b)
	}
}

func TestRGBOrderingIsObservable(t *testing.T) {
	// a table that swaps red and blue: an ordering mistake turns it into the identity or something else
	sw := Generate("swap", 5, func(r, g, b float64) (float64, float64, float64) { return b, g, r })
	p, err := Parse(sw.Encode())
	if err != nil {
		t.Fatal(err)
	}
	r, g, b := p.Sample(0.9, 0.5, 0.1)
	if !near(r, 0.1) || !near(g, 0.5) || !near(b, 0.9) {
		t.Fatalf("swap LUT sample = %v %v %v", r, g, b)
	}
}

func TestScientificNotationCRLFAndBOM(t *testing.T) {
	src := "\xef\xbb\xbfLUT_3D_SIZE 2\r\n" + strings.Repeat("1e-1 2.5E-1 0.5e0\r\n", 8)
	tb, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if !near(tb.Data[0], 0.1) || !near(tb.Data[1], 0.25) || !near(tb.Data[2], 0.5) {
		t.Fatalf("data %v", tb.Data[:3])
	}
}

func TestDomainMapping(t *testing.T) {
	// domain 0..2: an input of 1 sits in the middle of the table
	id := Generate("half", 3, func(r, g, b float64) (float64, float64, float64) { return r, g, b })
	id.DomainMax = [3]float32{2, 2, 2}
	p, err := Parse(id.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if p.DomainMax != [3]float32{2, 2, 2} {
		t.Fatalf("domain %v", p.DomainMax)
	}
	r, _, _ := p.Sample(1, 1, 1)
	if !near(r, 0.5) {
		t.Fatalf("input 1 in domain 0..2 must sample the middle, got %v", r)
	}
	// outside the domain clamps to its edge
	if r, _, _ := p.Sample(5, 5, 5); !near(r, 1) {
		t.Fatalf("above domain must clamp, got %v", r)
	}
	if r, _, _ := p.Sample(-1, 0, 0); !near(r, 0) {
		t.Fatalf("below domain must clamp, got %v", r)
	}
	ir, err := Parse([]byte("LUT_3D_INPUT_RANGE 0 2\nLUT_3D_SIZE 2\n" + strings.Repeat("0 0 0\n", 8)))
	if err != nil || ir.DomainMax != [3]float32{2, 2, 2} {
		t.Fatalf("LUT_3D_INPUT_RANGE: %v %v", err, ir)
	}
}

func TestKnownTrilinearResult(t *testing.T) {
	// out = (r², g, b): the trilinear estimate at r=0.5 on a 2-point axis is the chord value 0.5, on 3 points 0.25
	f := func(r, g, b float64) (float64, float64, float64) { return r * r, g, b }
	if r, _, _ := Generate("sq", 2, f).Sample(0.5, 0, 0); !near(r, 0.5) {
		t.Fatalf("2-point chord = %v", r)
	}
	if r, _, _ := Generate("sq", 3, f).Sample(0.5, 0, 0); !near(r, 0.25) {
		t.Fatalf("3-point grid value = %v", r)
	}
	if r, _, _ := Generate("sq", 3, f).Sample(0.75, 0, 0); !near(r, 0.625) {
		t.Fatalf("3-point interpolation = %v, want (0.25+1)/2", r)
	}
}

func TestIdentityTablesAtCommonSizes(t *testing.T) {
	for _, n := range []int{17, 33, 65} {
		p, err := Parse(Identity(n).Encode())
		if err != nil {
			t.Fatalf("%d: %v", n, err)
		}
		for _, v := range []float32{0, 0.1234, 0.5, 0.987, 1} {
			r, g, b := p.Sample(v, 1-v, v/2)
			if math.Abs(float64(r-v)) > 1e-5 || math.Abs(float64(g-(1-v))) > 1e-5 || math.Abs(float64(b-v/2)) > 1e-5 {
				t.Fatalf("%d³ identity at %v = %v %v %v", n, v, r, g, b)
			}
		}
	}
}

func TestMalformedFilesAreRejected(t *testing.T) {
	rows := func(n int, row string) string { return strings.Repeat(row+"\n", n) }
	cases := map[string]string{
		"1D LUT":              "LUT_1D_SIZE 4\n" + rows(4, "0 0 0"),
		"combined":            "LUT_3D_SIZE 2\nLUT_1D_SIZE 4\n" + rows(8, "0 0 0"),
		"missing size":        rows(8, "0 0 0"),
		"size too small":      "LUT_3D_SIZE 1\n0 0 0\n",
		"size too large":      "LUT_3D_SIZE 66\n",
		"size not a number":   "LUT_3D_SIZE abc\n",
		"too few rows":        "LUT_3D_SIZE 2\n" + rows(7, "0 0 0"),
		"too many rows":       "LUT_3D_SIZE 2\n" + rows(9, "0 0 0"),
		"two values":          "LUT_3D_SIZE 2\n" + rows(7, "0 0 0") + "0 0\n",
		"four values":         "LUT_3D_SIZE 2\n" + rows(7, "0 0 0") + "0 0 0 0\n",
		"NaN":                 "LUT_3D_SIZE 2\n" + rows(7, "0 0 0") + "NaN 0 0\n",
		"Inf":                 "LUT_3D_SIZE 2\n" + rows(7, "0 0 0") + "0 +Inf 0\n",
		"garbage number":      "LUT_3D_SIZE 2\n" + rows(7, "0 0 0") + "0 0x 0\n",
		"value out of range":  "LUT_3D_SIZE 2\n" + rows(7, "0 0 0") + "0 0 9\n",
		"inverted domain":     "DOMAIN_MIN 1 1 1\nDOMAIN_MAX 0 0 0\nLUT_3D_SIZE 2\n" + rows(8, "0 0 0"),
		"huge domain":         "DOMAIN_MAX 100 1 1\nLUT_3D_SIZE 2\n" + rows(8, "0 0 0"),
		"domain NaN":          "DOMAIN_MAX NaN 1 1\nLUT_3D_SIZE 2\n" + rows(8, "0 0 0"),
		"duplicate keyword":   "LUT_3D_SIZE 2\nLUT_3D_SIZE 2\n" + rows(8, "0 0 0"),
		"unknown keyword":     "FOO 1\nLUT_3D_SIZE 2\n" + rows(8, "0 0 0"),
		"keyword after data":  "LUT_3D_SIZE 2\n" + rows(8, "0 0 0") + "TITLE late\n",
		"data before size":    "0 0 0\nLUT_3D_SIZE 2\n",
		"both domain styles":  "LUT_3D_INPUT_RANGE 0 1\nDOMAIN_MAX 1 1 1\nLUT_3D_SIZE 2\n" + rows(8, "0 0 0"),
		"very long line":      "LUT_3D_SIZE 2\n" + strings.Repeat("0", 5000) + " 0 0\n",
		"empty":               "",
		"html is not a table": "<html><body>not a lut</body></html>\n",
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
	if _, err := Parse([]byte("LUT_1D_SIZE 4\n")); !errors.Is(err, ErrUnsupported1D) {
		t.Errorf("1D LUTs must report ErrUnsupported1D, got %v", err)
	}
	if _, err := Parse(make([]byte, MaxFileBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized file must report ErrTooLarge, got %v", err)
	}
}

func TestLogWorkflowNames(t *testing.T) {
	for _, n := range []string{"Canon C-Log2 to Rec709", "SLog3_SGamut3.Cine", "V-Log to V-709", "ARRI LogC", "my-flog.cube"} {
		if !LogWorkflow(n) {
			t.Errorf("%q must be recognised as a log workflow LUT", n)
		}
	}
	for _, n := range []string{"Warm Film", "Highlight Glow", "Teal Orange v2", "Seoul.cube"} {
		if LogWorkflow(n) {
			t.Errorf("%q is a normal photographic LUT", n)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(tiny))
	f.Add([]byte("LUT_3D_SIZE 2\n" + strings.Repeat("1e-3 0.5 1\n", 8)))
	f.Add([]byte("LUT_1D_SIZE 2\n0 0 0\n1 1 1\n"))
	f.Add([]byte("DOMAIN_MIN 0 0 0\nDOMAIN_MAX 2 2 2\nLUT_3D_SIZE 2\n" + strings.Repeat("0 0 0\n", 8)))
	f.Fuzz(func(t *testing.T, data []byte) {
		tb, err := Parse(data)
		if err != nil {
			return
		}
		if tb.Size < MinSize || tb.Size > MaxSize || len(tb.Data) != tb.Size*tb.Size*tb.Size*3 {
			t.Fatalf("accepted an inconsistent table: size %d, %d values", tb.Size, len(tb.Data))
		}
		for _, v := range tb.Data {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatal("accepted a non-finite value")
			}
		}
		// sampling never panics, even outside the domain or with NaN input
		_, _, _ = tb.Sample(-3, 0.5, 7)
		_, _, _ = tb.Sample(float32(math.NaN()), 1, 0)
	})
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }
