package vision

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/draw"
	"sync"
)

const analysisPreprocessVersion = "blazeface-tiled-skin-validated-v2+selfie-face-crop-v3+feature-protect-v1"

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
	flights  map[string]*analysisFlight
}

type analysisCacheEntry struct {
	key      string
	analysis Analysis
	bytes    int
}

type analysisFlight struct {
	done          chan struct{}
	analysis      Analysis
	err           error
	waiters       int
	ownerCanceled bool
	cached        bool
}

// NewAnalysisCache creates a cache with a strict memory bound. A non-positive
// bound disables storage while preserving the same safe API.
func NewAnalysisCache(maxBytes int) *AnalysisCache {
	return &AnalysisCache{
		maxBytes: maxBytes,
		items:    make(map[string]*list.Element),
		flights:  make(map[string]*analysisFlight),
	}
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
	return c.getLocked(key)
}

// GetOrAnalyze returns a cached analysis or joins an in-flight calculation for
// the same key. The analysis function runs outside the cache lock. Each caller
// receives its own copy, and a canceled waiter leaves the shared calculation
// running for other callers. A failure is shared only with current waiters and
// is never cached.
func (c *AnalysisCache) GetOrAnalyze(ctx context.Context, key string, analyze func(context.Context) (Analysis, error)) (Analysis, error) {
	if analyze == nil {
		return Analysis{}, fmt.Errorf("vision: nil analysis function")
	}
	if err := ctx.Err(); err != nil {
		return Analysis{}, err
	}
	if c == nil || key == "" {
		return invokeAnalysis(ctx, analyze)
	}
	for {
		if err := ctx.Err(); err != nil {
			return Analysis{}, err
		}
		if analysis, ok := c.Get(key); ok {
			return analysis, nil
		}

		c.mu.Lock()
		if analysis, ok := c.getLocked(key); ok {
			c.mu.Unlock()
			return analysis, nil
		}
		if flight := c.flights[key]; flight != nil {
			flight.waiters++
			c.mu.Unlock()
			select {
			case <-flight.done:
				c.mu.Lock()
				flight.waiters--
				ownerCanceled := flight.ownerCanceled
				analysis, ok := Analysis{}, false
				if flight.cached {
					analysis, ok = c.getLocked(key)
				} else if flight.err == nil {
					analysis, ok = cloneAnalysis(flight.analysis), true
				}
				err := flight.err
				c.mu.Unlock()
				if err := ctx.Err(); err != nil {
					return Analysis{}, err
				}
				// The caller that led the flight may have canceled its preview
				// while this caller still needs the same source analysis. Retry
				// ownership instead of propagating another request's cancellation.
				if ownerCanceled {
					continue
				}
				if err == nil && !ok {
					continue
				}
				return analysis, err
			case <-ctx.Done():
				c.mu.Lock()
				flight.waiters--
				c.mu.Unlock()
				return Analysis{}, ctx.Err()
			}
		}
		flight := &analysisFlight{done: make(chan struct{})}
		c.flights[key] = flight
		c.mu.Unlock()

		analysis, err := invokeAnalysis(ctx, analyze)
		ownerCanceled := ctx.Err() != nil
		cached := err == nil && c.maxBytes > 0 && analysisSize(analysis) <= c.maxBytes
		if cached {
			c.Put(key, analysis)
		}
		c.mu.Lock()
		if !cached && err == nil {
			flight.analysis = cloneAnalysis(analysis)
		}
		flight.err = err
		flight.ownerCanceled = ownerCanceled
		flight.cached = cached
		delete(c.flights, key)
		close(flight.done)
		c.mu.Unlock()
		return analysis, err
	}
}

func invokeAnalysis(ctx context.Context, analyze func(context.Context) (Analysis, error)) (analysis Analysis, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			analysis = Analysis{}
			err = fmt.Errorf("vision: analysis panicked: %v", recovered)
		}
	}()
	return analyze(ctx)
}

// Purge drops every cached analysis. A calculation in flight still completes for
// those waiting on it.
func (c *AnalysisCache) Purge() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lru.Init()
	c.items = make(map[string]*list.Element)
	c.used = 0
}

// getLocked returns an independent copy and updates the LRU. c.mu must be held.
func (c *AnalysisCache) getLocked(key string) (Analysis, bool) {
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
