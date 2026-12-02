// Package presets is the catalogue of enhancement styles ("vibes"): the
// built-in ApexVoid presets plus custom presets made from imported 3D LUTs.
// Imported LUTs are stored once, content-addressed, inside the library
// (<library>/enhancement/luts/<sha256>.cube) so sessions that used them stay
// reproducible after the operator's source file is moved or deleted.
package presets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"

	e "github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/lut"
)

// Preset is one style.
type Preset struct {
	ID               string        `json:"id"`
	Version          int           `json:"version"`
	NameKey          string        `json:"nameKey,omitempty"`        // UI translation key (built-ins)
	DescriptionKey   string        `json:"descriptionKey,omitempty"` // UI translation key (built-ins)
	Name             string        `json:"name,omitempty"`           // operator-given name (custom presets; never translated)
	Category         string        `json:"category"`
	Builtin          bool          `json:"builtin"`
	DefaultIntensity float64       `json:"defaultIntensity"`
	ColorProfile     string        `json:"colorProfile"` // "srgb": display-referred photographs only
	Adjustments      e.Adjustments `json:"adjustments"`
	LUT              *e.LUTRef     `json:"lut,omitempty"`
}

var (
	ErrBuiltin     = errors.New("built-in styles cannot be changed or removed")
	ErrNotFound    = errors.New("that style does not exist")
	ErrLogLUT      = errors.New("this LUT is meant for log-encoded camera footage (C-Log, S-Log, V-Log …), not for photographs")
	ErrTooManyLUTs = errors.New("too many custom styles; remove one first")
	idRe           = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	shaRe          = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const (
	maxCustom      = 50
	maxNameRunes   = 60
	maxCachedLUTs  = 8
	indexFile      = "presets.json"
	indexSchema    = 1
	customIDPrefix = "lut-"
)

// Validate checks a preset definition.
func (p Preset) Validate() error {
	if !idRe.MatchString(p.ID) {
		return fmt.Errorf("invalid style id %q", p.ID)
	}
	if p.Version < 1 {
		return errors.New("style version must be at least 1")
	}
	if p.ColorProfile != "srgb" {
		return errors.New("only sRGB styles are supported")
	}
	c := e.Config{Adjustments: p.Adjustments, Intensity: p.DefaultIntensity, LUT: p.LUT}
	if c.LUT != nil {
		c.LUTTable = &lut.Table{} // presence only; the content is checked when the style is resolved
	}
	return c.Validate()
}

// Registry is safe for concurrent use.
type Registry struct {
	dir     string // <library>/enhancement ("" = built-ins only)
	mu      sync.Mutex
	builtin []Preset
	custom  []Preset
	cache   map[string]*lut.Table
	order   []string // LRU order of cache keys
}

type index struct {
	Schema  int      `json:"schema"`
	Presets []Preset `json:"presets"`
}

// New loads the catalogue. Invalid custom entries are skipped (and reported in
// the returned warnings) rather than blocking start-up.
func New(dir string) (*Registry, []string, error) {
	r := &Registry{dir: dir, cache: map[string]*lut.Table{}}
	for _, p := range builtins() {
		p.Builtin, p.ColorProfile = true, "srgb"
		if err := p.Validate(); err != nil {
			return nil, nil, fmt.Errorf("built-in style %s: %w", p.ID, err)
		}
		r.builtin = append(r.builtin, p)
	}
	if dir == "" {
		return r, nil, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, indexFile))
	if errors.Is(err, os.ErrNotExist) {
		return r, nil, nil
	}
	if err != nil {
		return r, []string{"custom styles could not be read: " + err.Error()}, nil
	}
	var ix index
	if err := json.Unmarshal(b, &ix); err != nil || ix.Schema < 1 || ix.Schema > indexSchema {
		_ = os.Rename(filepath.Join(dir, indexFile), filepath.Join(dir, indexFile+".corrupt"))
		return r, []string{"the custom style list was unreadable and was set aside"}, nil
	}
	var warn []string
	seen := map[string]bool{}
	for _, p := range ix.Presets {
		p.Builtin = false
		if err := p.Validate(); err != nil || r.isBuiltin(p.ID) || seen[p.ID] {
			warn = append(warn, fmt.Sprintf("custom style %q skipped", p.ID))
			continue
		}
		seen[p.ID] = true
		r.custom = append(r.custom, p)
	}
	r.sortCustom()
	return r, warn, nil
}

func (r *Registry) isBuiltin(id string) bool {
	for _, p := range r.builtin {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (r *Registry) sortCustom() {
	sort.SliceStable(r.custom, func(i, j int) bool {
		a, b := strings.ToLower(r.custom[i].Name), strings.ToLower(r.custom[j].Name)
		if a != b {
			return a < b
		}
		return r.custom[i].ID < r.custom[j].ID
	})
}

// List returns built-ins in their fixed order, then custom styles by name.
func (r *Registry) List() []Preset {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append(append([]Preset(nil), r.builtin...), r.custom...)
	return out
}

// Get returns one style.
func (r *Registry) Get(id string) (Preset, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range append(r.builtin, r.custom...) {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

// SanitizeName makes an operator-supplied name safe to store and display.
func SanitizeName(name string) string {
	var b strings.Builder
	n := 0
	for _, c := range strings.TrimSpace(name) {
		if unicode.IsControl(c) || c == '/' || c == '\\' {
			continue
		}
		if n == maxNameRunes {
			break
		}
		b.WriteRune(c)
		n++
	}
	s := strings.TrimSpace(b.String())
	s = strings.TrimSuffix(s, ".cube")
	s = strings.TrimSuffix(s, ".CUBE")
	return strings.Trim(s, ". ")
}

// ImportLUT validates a .cube file, stores it content-addressed and adds a
// custom style using it. Importing the same content again returns the
// existing style.
func (r *Registry) ImportLUT(name string, data []byte) (Preset, error) {
	if r.dir == "" {
		return Preset{}, errors.New("custom styles need a library folder")
	}
	t, err := lut.Parse(data)
	if err != nil {
		return Preset{}, err
	}
	name = SanitizeName(name)
	if lut.LogWorkflow(name, t.Title) {
		return Preset{}, ErrLogLUT
	}
	if name == "" {
		name = SanitizeName(t.Title)
	}
	if name == "" {
		name = "Custom LUT"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id := customIDPrefix + t.SHA256[:12]
	for _, p := range r.custom {
		if p.ID == id {
			return p, nil
		}
	}
	if len(r.custom) >= maxCustom {
		return Preset{}, ErrTooManyLUTs
	}
	path := r.lutPath(t.SHA256)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := writeAtomic(path, data); err != nil {
			return Preset{}, fmt.Errorf("store LUT: %w", err)
		}
	}
	p := Preset{ID: id, Version: 1, Name: name, Category: "custom", DefaultIntensity: 1, ColorProfile: "srgb",
		LUT: &e.LUTRef{SHA256: t.SHA256, Title: t.Title, Size: t.Size, Amount: 1}}
	next := append(append([]Preset(nil), r.custom...), p)
	if err := r.save(next); err != nil {
		return Preset{}, err
	}
	r.custom = next
	r.sortCustom()
	r.remember(t.SHA256, t)
	return p, nil
}

// Remove deletes a custom style. Its LUT file stays in the library because
// existing sessions may still render with it.
func (r *Registry) Remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isBuiltin(id) {
		return ErrBuiltin
	}
	next := make([]Preset, 0, len(r.custom))
	for _, p := range r.custom {
		if p.ID != id {
			next = append(next, p)
		}
	}
	if len(next) == len(r.custom) {
		return ErrNotFound
	}
	if err := r.save(next); err != nil {
		return err
	}
	r.custom = next
	return nil
}

func (r *Registry) save(list []Preset) error {
	b, err := json.MarshalIndent(index{Schema: indexSchema, Presets: list}, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(r.dir, indexFile), b)
}

// writeAtomic publishes a complete file: write a temporary file in the same
// folder, sync it, then rename it over the target. A crash never leaves a
// half-written LUT or index.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func (r *Registry) lutPath(sha string) string { return filepath.Join(r.dir, "luts", sha+".cube") }

// Table returns the parsed LUT with this content checksum: a built-in asset or
// an imported file whose bytes still match their name.
func (r *Registry) Table(sha string) (*lut.Table, error) {
	if !shaRe.MatchString(sha) {
		return nil, errors.New("invalid LUT checksum")
	}
	r.mu.Lock()
	if t := r.cache[sha]; t != nil {
		r.touch(sha)
		r.mu.Unlock()
		return t, nil
	}
	r.mu.Unlock()
	data, err := r.builtinAsset(sha)
	if err != nil {
		return nil, err
	}
	if data == nil {
		if r.dir == "" {
			return nil, e.ErrLUTMissing
		}
		data, err = os.ReadFile(r.lutPath(sha))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", e.ErrLUTMissing, err)
		}
	}
	t, err := lut.Parse(data)
	if err != nil {
		return nil, err
	}
	if t.SHA256 != sha {
		return nil, fmt.Errorf("%w: stored LUT content changed", e.ErrLUTMissing)
	}
	r.mu.Lock()
	r.remember(sha, t)
	r.mu.Unlock()
	return t, nil
}

func (r *Registry) builtinAsset(sha string) ([]byte, error) {
	if name, ok := builtinAssetBySHA[sha]; ok {
		return assets.ReadFile("assets/" + name + ".cube")
	}
	return nil, nil
}

func (r *Registry) remember(sha string, t *lut.Table) {
	if _, ok := r.cache[sha]; !ok {
		r.order = append(r.order, sha)
	}
	r.cache[sha] = t
	r.touch(sha)
	for len(r.order) > maxCachedLUTs {
		delete(r.cache, r.order[0])
		r.order = r.order[1:]
	}
}

func (r *Registry) touch(sha string) {
	for i, k := range r.order {
		if k == sha {
			r.order = append(append(r.order[:i:i], r.order[i+1:]...), sha)
			return
		}
	}
}

// Snapshot freezes the style a session will use. An unknown style falls back
// to Original (no surprise look) and says so in Fallback. intensity is clamped
// to 0..1.
func (r *Registry) Snapshot(enabled bool, id string, intensity float64) e.Snapshot {
	if !enabled {
		return e.Disabled()
	}
	if !(intensity >= 0) {
		intensity = 0
	}
	intensity = min(intensity, 1)
	p, ok := r.Get(id)
	s := e.Snapshot{Schema: e.SnapshotSchema, Enabled: true, Intensity: intensity, Engine: e.ProcessingVersion}
	if !ok {
		p, _ = r.Get(OriginalID)
		s.Fallback = "preset_unavailable"
	}
	s.PresetID, s.PresetVersion = p.ID, p.Version
	if !p.Adjustments.IsZero() {
		a := p.Adjustments
		s.Adjustments = &a
	}
	if p.LUT != nil {
		l := *p.LUT
		s.LUT = &l
	}
	return s
}

// SnapshotWithBeauty freezes the independent PE-2 profile and controls along
// with the PE-1 color style for a new session.
func (r *Registry) SnapshotWithBeauty(enabled bool, id string, intensity float64, beauty e.BeautyConfig) e.Snapshot {
	s := r.Snapshot(enabled, id, intensity)
	if !enabled && beauty.Enabled {
		s = e.Snapshot{Schema: e.SnapshotSchema, Enabled: true, Intensity: 0, Engine: e.ProcessingVersion}
	}
	s.Beauty = beauty
	return s
}

// Config resolves a snapshot into a processing request (loading its LUT).
func (r *Registry) Config(s e.Snapshot, seed uint64) (e.Config, error) {
	var t *lut.Table
	if s.Enabled && s.LUT != nil && s.LUT.Amount > 0 {
		var err error
		if t, err = r.Table(s.LUT.SHA256); err != nil {
			return e.Config{}, err
		}
	}
	c := s.Config(seed, t)
	return c, c.Validate()
}
