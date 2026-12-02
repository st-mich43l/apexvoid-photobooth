package vision

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/draw"
	"sync"
)

const analysisPreprocessVersion = "blazeface-letterbox-v1+selfie-square-v1"

// AnalysisCache is a bounded, in-memory LRU for ephemeral detector and mask
// results. Callers provide a source identity that changes whenever the decoded
// source changes; model checksums, preprocessing version, orientation and size
// are incorporated here. Reads return private copies so callers cannot mutate
// cached masks or landmarks.
type AnalysisCache struct {
	mu       sync.Mutex
	maxBytes int
	used     int
	items    map[string]*list.Element
	lru      list.List
}

type analysisCacheEntry struct {
	key      string
	analysis Analysis
	bytes    int
}

// NewAnalysisCache creates a cache with a strict memory bound. A non-positive
// bound disables storage while preserving the same safe API.
func NewAnalysisCache(maxBytes int) *AnalysisCache {
	return &AnalysisCache{maxBytes: maxBytes, items: make(map[string]*list.Element)}
}

// AnalysisCacheKey identifies all inputs that affect inference and geometry.
// Images passed to this analyzer are already decoded and EXIF-oriented, so
// orientation is recorded as that canonical post-orientation state.
func AnalysisCacheKey(sourceIdentity string, bounds image.Rectangle) string {
	identity := fmt.Sprintf("%s\x00oriented\x00%dx%d\x00%s\x00%s\x00%s",
		sourceIdentity, bounds.Dx(), bounds.Dy(), segmenterSHA256, detectorSHA256, analysisPreprocessVersion)
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])
}

// Get returns an independent copy of a cached analysis.
func (c *AnalysisCache) Get(key string) (Analysis, bool) {
	if c == nil || key == "" {
		return Analysis{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok {
		return Analysis{}, false
	}
	c.lru.MoveToFront(e)
	return cloneAnalysis(e.Value.(*analysisCacheEntry).analysis), true
}

// Put copies a result into the cache and evicts least-recently-used entries
// until the configured memory bound is met. Entries larger than the whole
// cache are ignored.
func (c *AnalysisCache) Put(key string, analysis Analysis) {
	if c == nil || key == "" || c.maxBytes <= 0 {
		return
	}
	copy := cloneAnalysis(analysis)
	size := analysisSize(copy)
	if size > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.items[key]; ok {
		c.used -= old.Value.(*analysisCacheEntry).bytes
		c.lru.Remove(old)
		delete(c.items, key)
	}
	for c.used+size > c.maxBytes {
		old := c.lru.Back()
		if old == nil {
			break
		}
		entry := old.Value.(*analysisCacheEntry)
		c.used -= entry.bytes
		delete(c.items, entry.key)
		c.lru.Remove(old)
	}
	entry := &analysisCacheEntry{key: key, analysis: copy, bytes: size}
	c.items[key] = c.lru.PushFront(entry)
	c.used += size
}

func (c *AnalysisCache) Bytes() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used
}

func analysisSize(a Analysis) int {
	// Include fixed bookkeeping overhead so cached no-face results are bounded
	// even though they do not carry a pixel mask.
	n := 64
	if a.SkinMask != nil {
		n += len(a.SkinMask.Pix)
	}
	for _, face := range a.Faces {
		n += 32 + len(face.Landmarks)*16
	}
	return n
}

func cloneAnalysis(a Analysis) Analysis {
	copy := Analysis{Faces: make([]Face, len(a.Faces))}
	for i, face := range a.Faces {
		copy.Faces[i] = face
		copy.Faces[i].Landmarks = append([]Landmark(nil), face.Landmarks...)
	}
	if a.SkinMask != nil {
		copy.SkinMask = image.NewGray(a.SkinMask.Bounds())
		draw.Draw(copy.SkinMask, copy.SkinMask.Bounds(), a.SkinMask, a.SkinMask.Bounds().Min, draw.Src)
	}
	return copy
}
