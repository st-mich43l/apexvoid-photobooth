package enhancement

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
)

// SnapshotSchema is the version of the Snapshot JSON layout.
const SnapshotSchema = 3

// BeautyModelIdentity pins the assets and preprocessing used by a session.
// It contains no per-image analysis output or biometric information.
type BeautyModelIdentity struct {
	Runtime          string `json:"runtime"`
	RuntimeSHA256    string `json:"runtimeSha256"`
	Detector         string `json:"detector"`
	DetectorVersion  string `json:"detectorVersion"`
	DetectorSHA256   string `json:"detectorSha256"`
	Segmenter        string `json:"segmenter"`
	SegmenterVersion string `json:"segmenterVersion"`
	SegmenterSHA256  string `json:"segmenterSha256"`
	Preprocessing    string `json:"preprocessing"`
}

// Snapshot is the enhancement a session was started with. It carries the
// effective recipe (not just a preset name), so changing global settings or a
// later preset revision never alters an existing session's output. LUTs are
// referenced by content checksum; their bytes live once in the library.
type Snapshot struct {
	Schema        int                  `json:"schema"`
	Enabled       bool                 `json:"enabled"`
	PresetID      string               `json:"presetId,omitempty"`
	PresetVersion int                  `json:"presetVersion,omitempty"`
	Intensity     float64              `json:"intensity"`
	Engine        string               `json:"engine,omitempty"`
	Adjustments   *Adjustments         `json:"adjustments,omitempty"`
	LUT           *LUTRef              `json:"lut,omitempty"`
	Beauty        BeautyConfig         `json:"beauty,omitempty"`
	BeautyModel   *BeautyModelIdentity `json:"beautyModel,omitempty"`
	// AnalysisRecipe pins how the picture is prepared for analysis (PE-3.1);
	// empty in older snapshots, whose BeautyModel.Preprocessing still pins the rest.
	AnalysisRecipe string `json:"analysisRecipe,omitempty"`
	// Fallback says why the configured style was replaced by Original when the
	// snapshot was taken (for example "preset_unavailable").
	Fallback string `json:"fallback,omitempty"`
	// Guest is present only for booth sessions where the guest chose a look (PE-4).
	Guest *GuestSession `json:"guest,omitempty"`
}

// Disabled is the snapshot of a session without enhancement.
func Disabled() Snapshot { return Snapshot{Schema: SnapshotSchema} }

// ParseSnapshot reads a stored snapshot; "" (sessions made before PE-1) is Disabled.
func ParseSnapshot(s string) (Snapshot, error) {
	if strings.TrimSpace(s) == "" {
		return Disabled(), nil
	}
	var x Snapshot
	if err := json.Unmarshal([]byte(s), &x); err != nil {
		return Disabled(), err
	}
	if x.Schema < 1 || x.Schema > SnapshotSchema {
		return Disabled(), errors.New("unsupported enhancement snapshot schema")
	}
	return x, nil
}

// String is the stored form.
func (s Snapshot) String() string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Active reports whether the snapshot changes pixels.
func (s Snapshot) Active() bool {
	return (s.Enabled || s.Beauty.Enabled) && !s.Config(0, nil).IsIdentity()
}

// Config is the processing request for one photograph. seed should come from
// the photograph's identity; table must be the parsed LUT named by s.LUT.
func (s Snapshot) Config(seed uint64, table *lut.Table) Config {
	c := Config{Intensity: s.Intensity, Seed: seed, LUTTable: table, Beauty: s.Beauty}
	if !s.Enabled {
		c.Intensity = 0
	}
	if s.Adjustments != nil {
		c.Adjustments = *s.Adjustments
	}
	if s.LUT != nil {
		l := *s.LUT
		c.LUT = &l
	}
	return c
}

// Seed derives a stable grain seed from a photograph's identity.
func Seed(identity ...string) uint64 {
	h := sha256.Sum256([]byte(strings.Join(identity, "\x00")))
	return binary.LittleEndian.Uint64(h[:8])
}
