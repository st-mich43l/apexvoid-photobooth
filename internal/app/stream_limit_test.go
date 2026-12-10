package app

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"
)

// A web view opens six connections to the media server. Camera streams a page never closed must not use them all,
// or the photographs to choose from never load.
func TestLeftOverCameraStreamsCannotTakeEveryConnection(t *testing.T) {
	s, _, _ := newTestApp(t)
	connectMock(t, s)
	if err := s.StartPreview(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan int, 16)
	for i := range maxCameraStreams + 2 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.httpd.base+"/preview.mjpg?t="+s.httpd.token, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req) // returns once the stream has sent its first frame
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("stream %d: %v %v", i, resp, err)
		}
		go func() {
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body) // keeps reading, like a left-over <img>
			if ctx.Err() == nil {
				ended <- i
			}
		}()
	}
	got := map[int]bool{}
	for len(got) < 2 {
		select {
		case i := <-ended:
			got[i] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("only %v of the oldest streams were ended", got)
		}
	}
	if !got[0] || !got[1] {
		t.Fatalf("the oldest streams must go first, ended %v", got)
	}
	select {
	case i := <-ended:
		t.Fatalf("stream %d was ended too: %d may stay open", i, maxCameraStreams)
	case <-time.After(500 * time.Millisecond):
	}
}
