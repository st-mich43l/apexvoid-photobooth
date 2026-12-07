// Package cache holds encoded enhancement derivatives (previews and
// thumbnails) in memory: a byte-bounded LRU with single-flight, so identical
// concurrent requests are processed once and a result is published only when
// it is complete. It never stores originals and never touches the library on
// disk, so a derivative cannot be mistaken for an original and a crash cannot
// leave a partial file behind.
package cache

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
)

// Key builds a cache identity from its parts, for example source content
// identity, preset version, configuration hash, LUT checksum, processing
// version and requested size.
func Key(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(h[:])
}

type entry struct {
	key  string
	data []byte
}

type call struct {
	done chan struct{}
	data []byte
	err  error
}

// Stats are counters for diagnostics.
type Stats struct {
	Hits, Misses, Shared, Evictions int64
	Bytes, Entries                  int
}

// Cache is safe for concurrent use.
type Cache struct {
	max      int
	mu       sync.Mutex
	lru      *list.List
	items    map[string]*list.Element
	bytes    int
	inflight map[string]*call
	st       Stats
}

// New makes a cache bounded to maxBytes of stored data.
func New(maxBytes int) *Cache {
	return &Cache{max: maxBytes, lru: list.New(), items: map[string]*list.Element{}, inflight: map[string]*call{}}
}

// Get returns a cached value.
func (c *Cache) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.lru.MoveToFront(el)
		c.st.Hits++
		return el.Value.(*entry).data, true
	}
	return nil, false
}

// Do returns the cached value for key, or runs fn once for all concurrent
// callers and caches a successful result. hit reports a cache hit. A caller
// whose ctx ends stops waiting; the computation continues for the others.
// Errors are never cached.
func (c *Cache) Do(ctx context.Context, key string, fn func() ([]byte, error)) (data []byte, hit bool, err error) {
	for {
		c.mu.Lock()
		if el, ok := c.items[key]; ok {
			c.lru.MoveToFront(el)
			c.st.Hits++
			c.mu.Unlock()
			return el.Value.(*entry).data, true, nil
		}
		cl, ok := c.inflight[key]
		if !ok {
			break // the lock is still held: this caller produces the value
		}
		c.st.Shared++
		c.mu.Unlock()
		select {
		case <-cl.done:
			// The caller that was producing it may have abandoned its own
			// request. That is not a failure for one still waiting.
			abandoned := errors.Is(cl.err, context.Canceled) || errors.Is(cl.err, context.DeadlineExceeded)
			if !abandoned || ctx.Err() != nil {
				return cl.data, false, cl.err
			}
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	cl := &call{done: make(chan struct{})}
	c.inflight[key] = cl
	c.st.Misses++
	c.mu.Unlock()

	cl.data, cl.err = fn()
	c.mu.Lock()
	delete(c.inflight, key)
	if cl.err == nil {
		c.put(key, cl.data)
	}
	c.mu.Unlock()
	close(cl.done)
	return cl.data, false, cl.err
}

func (c *Cache) put(key string, data []byte) {
	if len(data) > c.max {
		return // never let one value flush everything
	}
	if el, ok := c.items[key]; ok {
		c.bytes -= len(el.Value.(*entry).data)
		el.Value.(*entry).data = data
		c.bytes += len(data)
		c.lru.MoveToFront(el)
	} else {
		c.items[key] = c.lru.PushFront(&entry{key, data})
		c.bytes += len(data)
	}
	for c.bytes > c.max {
		el := c.lru.Back()
		e := el.Value.(*entry)
		c.lru.Remove(el)
		delete(c.items, e.key)
		c.bytes -= len(e.data)
		c.st.Evictions++
	}
}

// Purge drops every entry (for example when the library changes).
func (c *Cache) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lru.Init()
	c.items = map[string]*list.Element{}
	c.bytes = 0
}

// Stats returns a copy of the counters.
func (c *Cache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.st
	s.Bytes, s.Entries = c.bytes, len(c.items)
	return s
}
