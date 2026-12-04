package vision

import (
	"context"
	"errors"
	"image"
	"image/color"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAnalysisCacheCopiesDataAndHonorsMemoryBound(t *testing.T) {
	cache := NewAnalysisCache(128)
	first := image.NewGray(image.Rect(0, 0, 2, 2))
	first.SetGray(0, 0, color.Gray{Y: 128})
	cache.Put("first", Analysis{Faces: []Face{{Bounds: image.Rect(0, 0, 2, 2), Landmarks: []Landmark{{X: 1, Y: 1}}}}, SkinMask: first})
	first.SetGray(0, 0, color.Gray{Y: 0}) // cache owns a copy

	got, ok := cache.Get("first")
	if !ok || got.SkinMask.GrayAt(0, 0).Y != 128 {
		t.Fatal("cache did not preserve its private mask copy")
	}
	got.SkinMask.SetGray(0, 0, color.Gray{Y: 0}) // caller owns the returned copy
	again, ok := cache.Get("first")
	if !ok || again.SkinMask.GrayAt(0, 0).Y != 128 {
		t.Fatal("cache returned a mutable shared mask")
	}

	cache.Put("second", Analysis{SkinMask: image.NewGray(image.Rect(0, 0, 4, 4))})
	if cache.Bytes() > 128 {
		t.Fatalf("cache grew beyond its bound: %d bytes", cache.Bytes())
	}
	if _, ok := cache.Get("first"); ok {
		t.Fatal("least-recently-used entry was not evicted")
	}
}

func TestAnalysisCacheCoalescesConcurrentAnalysisAndCopiesResults(t *testing.T) {
	const callers = 8
	cache := NewAnalysisCache(1024)
	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once
	var calls atomic.Int32
	analyze := func(context.Context) (Analysis, error) {
		calls.Add(1)
		startOnce.Do(func() { close(started) })
		<-release
		mask := image.NewGray(image.Rect(0, 0, 2, 2))
		mask.SetGray(0, 0, color.Gray{Y: 128})
		return Analysis{SkinMask: mask}, nil
	}
	type result struct {
		analysis Analysis
		err      error
	}
	results := make(chan result, callers)
	go func() {
		a, err := cache.GetOrAnalyze(context.Background(), "same-source", analyze)
		results <- result{a, err}
	}()
	<-started
	for i := 1; i < callers; i++ {
		go func() {
			a, err := cache.GetOrAnalyze(context.Background(), "same-source", analyze)
			results <- result{a, err}
		}()
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		cache.mu.Lock()
		flight := cache.flights["same-source"]
		waiters := 0
		if flight != nil {
			waiters = flight.waiters
		}
		cache.mu.Unlock()
		if waiters == callers-1 {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			t.Fatalf("only %d of %d waiters joined the in-flight analysis", waiters, callers-1)
		}
		time.Sleep(time.Millisecond)
	}
	close(release)

	var copies []Analysis
	for i := 0; i < callers; i++ {
		select {
		case got := <-results:
			if got.err != nil {
				t.Fatalf("GetOrAnalyze failed: %v", got.err)
			}
			copies = append(copies, got.analysis)
		case <-time.After(2 * time.Second):
			t.Fatal("in-flight analysis caller did not return")
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("ran analyzer %d times for one source; want one", got)
	}
	copies[0].SkinMask.SetGray(0, 0, color.Gray{Y: 0})
	for i := 1; i < len(copies); i++ {
		if got := copies[i].SkinMask.GrayAt(0, 0).Y; got != 128 {
			t.Fatalf("caller %d shares a mutable mask copy: got %d", i, got)
		}
	}
}

func TestAnalysisCacheCoalescesResultsTooLargeToCache(t *testing.T) {
	cache := NewAnalysisCache(1)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	result := make(chan error, 2)
	analyze := func(context.Context) (Analysis, error) {
		calls.Add(1)
		close(started)
		<-release
		return Analysis{SkinMask: image.NewGray(image.Rect(0, 0, 2, 2))}, nil
	}
	for i := 0; i < 2; i++ {
		go func() {
			_, err := cache.GetOrAnalyze(context.Background(), "oversized", analyze)
			result <- err
		}()
		if i == 0 {
			<-started
		} else {
			deadline := time.Now().Add(2 * time.Second)
			for {
				cache.mu.Lock()
				flight := cache.flights["oversized"]
				joined := flight != nil && flight.waiters == 1
				cache.mu.Unlock()
				if joined {
					break
				}
				if time.Now().After(deadline) {
					close(release)
					t.Fatal("second caller did not join the uncached in-flight result")
				}
				time.Sleep(time.Millisecond)
			}
		}
	}
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case err := <-result:
			if err != nil {
				t.Fatalf("GetOrAnalyze returned %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("uncached in-flight result did not return")
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("ran analyzer %d times; want one", got)
	}
	if got := cache.Bytes(); got != 0 {
		t.Fatalf("oversized analysis occupied %d cache bytes", got)
	}
}

func TestAnalysisCacheCanceledWaiterDoesNotCancelSharedAnalysis(t *testing.T) {
	cache := NewAnalysisCache(1024)
	started := make(chan struct{})
	release := make(chan struct{})
	firstResult := make(chan error, 1)
	var calls atomic.Int32
	go func() {
		_, err := cache.GetOrAnalyze(context.Background(), "source", func(context.Context) (Analysis, error) {
			calls.Add(1)
			close(started)
			<-release
			return Analysis{Faces: []Face{{Bounds: image.Rect(0, 0, 1, 1)}}}, nil
		})
		firstResult <- err
	}()
	<-started
	waiterCtx, cancel := context.WithCancel(context.Background())
	waiterResult := make(chan error, 1)
	go func() {
		_, err := cache.GetOrAnalyze(waiterCtx, "source", func(context.Context) (Analysis, error) {
			t.Error("waiter unexpectedly ran a duplicate analysis")
			return Analysis{}, nil
		})
		waiterResult <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		cache.mu.Lock()
		flight := cache.flights["source"]
		joined := flight != nil && flight.waiters == 1
		cache.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			close(release)
			t.Fatal("waiter did not join the in-flight analysis")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-waiterResult; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter got %v; want context canceled", err)
	}
	close(release)
	if err := <-firstResult; err != nil {
		t.Fatalf("shared analysis was canceled with its waiter: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("ran analyzer %d times; want one", got)
	}
	if _, ok := cache.Get("source"); !ok {
		t.Fatal("successful shared analysis was not cached after waiter cancellation")
	}
}

func TestAnalysisCacheRetriesWhenCanceledLeaderHasActiveWaiters(t *testing.T) {
	cache := NewAnalysisCache(1024)
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderStarted := make(chan struct{})
	leaderResult := make(chan error, 1)
	go func() {
		_, err := cache.GetOrAnalyze(leaderCtx, "source", func(ctx context.Context) (Analysis, error) {
			close(leaderStarted)
			<-ctx.Done()
			return Analysis{}, ctx.Err()
		})
		leaderResult <- err
	}()
	<-leaderStarted
	waiterResult := make(chan error, 1)
	go func() {
		_, err := cache.GetOrAnalyze(context.Background(), "source", func(context.Context) (Analysis, error) {
			return Analysis{Faces: []Face{{Bounds: image.Rect(0, 0, 1, 1)}}}, nil
		})
		waiterResult <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		cache.mu.Lock()
		flight := cache.flights["source"]
		joined := flight != nil && flight.waiters == 1
		cache.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			cancelLeader()
			t.Fatal("waiter did not join the leader's flight")
		}
		time.Sleep(time.Millisecond)
	}
	cancelLeader()
	if err := <-leaderResult; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled leader got %v; want context canceled", err)
	}
	select {
	case err := <-waiterResult:
		if err != nil {
			t.Fatalf("active waiter inherited the leader cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("active waiter did not retry the analysis")
	}
	if _, ok := cache.Get("source"); !ok {
		t.Fatal("waiter retry did not populate the cache")
	}
}

func TestAnalysisCacheDoesNotCacheFailures(t *testing.T) {
	cache := NewAnalysisCache(1024)
	want := errors.New("inference failed")
	for i := 0; i < 2; i++ {
		_, err := cache.GetOrAnalyze(context.Background(), "source", func(context.Context) (Analysis, error) {
			return Analysis{}, want
		})
		if !errors.Is(err, want) {
			t.Fatalf("attempt %d error = %v; want %v", i+1, err, want)
		}
	}
}

func TestAnalysisCacheKeyTracksSourceShapeAndModelPipeline(t *testing.T) {
	base := AnalysisCacheKey("photo-sha", image.Rect(0, 0, 1920, 1080))
	if base == AnalysisCacheKey("other-photo", image.Rect(0, 0, 1920, 1080)) {
		t.Fatal("different source identities shared a cache key")
	}
	if base == AnalysisCacheKey("photo-sha", image.Rect(0, 0, 1080, 1920)) {
		t.Fatal("different oriented dimensions shared a cache key")
	}
}
