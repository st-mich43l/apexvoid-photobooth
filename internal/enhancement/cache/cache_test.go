package cache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeyIsStableAndSeparatesParts(t *testing.T) {
	if Key("a", "b") != Key("a", "b") {
		t.Fatal("keys must be deterministic")
	}
	if Key("ab", "c") == Key("a", "bc") {
		t.Fatal("part boundaries must matter")
	}
	if Key("src", "seoul-soft@1", "cfg", "", "pe1.1", "640") == Key("src", "seoul-soft@2", "cfg", "", "pe1.1", "640") {
		t.Fatal("a preset version change must invalidate the key")
	}
}

func TestBoundedLRU(t *testing.T) {
	c := New(10)
	ctx := context.Background()
	put := func(k string, n int) { _, _, _ = c.Do(ctx, k, func() ([]byte, error) { return make([]byte, n), nil }) }
	put("a", 4)
	put("b", 4)
	if _, ok := c.Get("a"); !ok { // a becomes most recent
		t.Fatal("a must be cached")
	}
	put("c", 4) // evicts b, the least recently used
	if _, ok := c.Get("b"); ok {
		t.Fatal("b must have been evicted")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a must survive")
	}
	if s := c.Stats(); s.Bytes > 10 || s.Evictions != 1 {
		t.Fatalf("stats %+v", s)
	}
	put("huge", 50) // larger than the whole cache: computed, returned, not stored
	if _, ok := c.Get("huge"); ok || c.Stats().Bytes > 10 {
		t.Fatal("an oversized value must not be stored")
	}
	c.Purge()
	if s := c.Stats(); s.Entries != 0 || s.Bytes != 0 {
		t.Fatal("purge must empty the cache")
	}
}

func TestConcurrentIdenticalRequestsRunOnce(t *testing.T) {
	c := New(1 << 20)
	var runs atomic.Int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	results := make([][]byte, 16)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _, _ = c.Do(context.Background(), "k", func() ([]byte, error) {
				runs.Add(1)
				<-release
				return []byte("done"), nil
			})
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if runs.Load() != 1 {
		t.Fatalf("identical requests ran %d times", runs.Load())
	}
	for _, r := range results {
		if string(r) != "done" {
			t.Fatal("every caller must get the result")
		}
	}
	if _, hit, _ := c.Do(context.Background(), "k", func() ([]byte, error) { t.Fatal("must be cached"); return nil, nil }); !hit {
		t.Fatal("the next request must be a hit")
	}
}

func TestErrorsAreNotCachedAndWaitersCanLeave(t *testing.T) {
	c := New(1 << 20)
	boom := errors.New("boom")
	if _, _, err := c.Do(context.Background(), "k", func() ([]byte, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, ok := c.Get("k"); ok {
		t.Fatal("a failure must not be cached")
	}
	release := make(chan struct{})
	go func() {
		_, _, _ = c.Do(context.Background(), "slow", func() ([]byte, error) { <-release; return []byte("x"), nil })
	}()
	time.Sleep(20 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.Do(ctx, "slow", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled waiter must return at once, got %v", err)
	}
	close(release)
}

// A caller that abandons its request must not fail another one waiting for the
// same value.
func TestAbandonedProducerDoesNotFailWaiters(t *testing.T) {
	c := New(1 << 10)
	entered, release := make(chan struct{}), make(chan struct{})
	go func() {
		_, _, _ = c.Do(context.Background(), "k", func() ([]byte, error) {
			close(entered)
			<-release
			return nil, context.Canceled
		})
	}()
	<-entered
	got := make(chan error, 1)
	go func() {
		data, _, err := c.Do(context.Background(), "k", func() ([]byte, error) { return []byte("ok"), nil })
		if err == nil && string(data) != "ok" {
			err = errors.New("wrong value")
		}
		got <- err
	}()
	for c.Stats().Shared == 0 {
		time.Sleep(time.Millisecond)
	}
	close(release)
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}
