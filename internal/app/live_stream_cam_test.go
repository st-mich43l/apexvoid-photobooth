package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/camera"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/sample"
)

// streamDriver is a SIMULATED camera that streams pre-encoded JPEG frames at a
// chosen size and rate, the way a UVC or EDSDK live view does. Each frame
// carries its publication time in a JPEG comment, so a client can tell how old
// a delivered frame is.
type streamDriver struct {
	w, h, fps int
	// pause stops the stream while a still is being taken, as a Canon body's
	// EVF does; 0 keeps streaming through a 150 ms capture.
	pause  time.Duration
	still  []byte
	frames [][]byte

	mu        sync.Mutex
	present   bool
	last      *streamCam
	published atomic.Int64
}

func newStreamDriver(t testing.TB, w, h, fps int) *streamDriver {
	t.Helper()
	d := &streamDriver{w: w, h: h, fps: fps, present: true}
	// A few different frames so that nothing can cache one result.
	base := sample.Scene(w, h)
	for i := 0; i < 6; i++ {
		img := image.NewRGBA(base.Bounds())
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, b, _ := base.At(x, y).RGBA()
				o := img.PixOffset(x, y)
				v := uint8(0)
				if (x+i*37)%211 < 12 {
					v = 40
				}
				img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = uint8(r>>8)|v, uint8(g>>8), uint8(b>>8), 255
			}
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
			t.Fatal(err)
		}
		d.frames = append(d.frames, buf.Bytes())
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, sample.Scene(2400, 1600), &jpeg.Options{Quality: 90})
	d.still = buf.Bytes()
	return d
}

const stampMagic = "AVTS"

// stamped inserts a comment segment after SOI.
func stamped(frame []byte, n uint64) []byte {
	out := make([]byte, 0, len(frame)+24)
	out = append(out, 0xff, 0xd8, 0xff, 0xfe, 0x00, 22)
	out = append(out, stampMagic...)
	out = binary.BigEndian.AppendUint64(out, uint64(time.Now().UnixNano()))
	out = binary.BigEndian.AppendUint64(out, n)
	return append(out, frame[2:]...)
}

// stampOf reads the publication time of a frame, if it still has one.
func stampOf(frame []byte) (time.Time, bool) {
	if len(frame) < 26 || string(frame[6:10]) != stampMagic {
		return time.Time{}, false
	}
	return time.Unix(0, int64(binary.BigEndian.Uint64(frame[10:18]))), true
}

func (d *streamDriver) Name() string     { return "streamsim" }
func (d *streamDriver) Available() error { return nil }
func (d *streamDriver) info() camera.DeviceInfo {
	return camera.DeviceInfo{ID: "streamsim-0", Name: fmt.Sprintf("SIMULATED stream %dx%d@%d", d.w, d.h, d.fps), Driver: "streamsim", Simulated: true, Kind: camera.KindSimulated}
}
func (d *streamDriver) Discover(context.Context) ([]camera.DeviceInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.present {
		return nil, nil
	}
	return []camera.DeviceInfo{d.info()}, nil
}
func (d *streamDriver) Open(camera.DeviceInfo) (camera.Camera, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.present {
		return nil, camera.Errf(camera.CodeNoDevice, "", nil, "unplugged")
	}
	c := &streamCam{d: d, buf: camera.NewFrameBuffer(), events: make(chan camera.Event, 2)}
	d.last = c
	return c, nil
}

func (d *streamDriver) setPresent(p bool) {
	d.mu.Lock()
	d.present = p
	c := d.last
	d.mu.Unlock()
	if !p && c != nil {
		c.stop()
		select {
		case c.events <- camera.Event{Kind: camera.EventDisconnected}:
		default:
		}
	}
}

type streamCam struct {
	d      *streamDriver
	buf    *camera.FrameBuffer
	events chan camera.Event

	mu        sync.Mutex
	cancel    context.CancelFunc
	closed    bool
	capturing atomic.Bool
}

func (c *streamCam) Info() camera.DeviceInfo { return c.d.info() }
func (c *streamCam) Capabilities() camera.Capabilities {
	return camera.Capabilities{LiveView: camera.Supported, StillCapture: camera.Supported, OriginalTransfer: camera.Supported}
}
func (c *streamCam) State() camera.State {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return camera.StateLiveView
	}
	return camera.StateConnected
}
func (c *streamCam) Events() <-chan camera.Event   { return c.events }
func (c *streamCam) Connect(context.Context) error { return nil }
func (c *streamCam) Disconnect() error {
	c.stop()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.events)
	}
	return nil
}
func (c *streamCam) StartLiveView(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	go func() {
		start := time.Now()
		for n := 0; ; n++ {
			// absolute schedule: a late tick does not lower the rate
			next := start.Add(time.Duration(n) * time.Second / time.Duration(c.d.fps))
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(next)):
			}
			if c.capturing.Load() {
				continue
			}
			c.buf.Publish(stamped(c.d.frames[n%len(c.d.frames)], uint64(n)))
			c.d.published.Add(1)
		}
	}()
	return nil
}
func (c *streamCam) stop() {
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
func (c *streamCam) StopLiveView() error { c.stop(); return nil }
func (c *streamCam) WaitFrame(ctx context.Context, after uint64) (camera.Frame, error) {
	return c.buf.Wait(ctx, after)
}
func (c *streamCam) Capture(ctx context.Context) (camera.Photo, error) {
	shutter := 150 * time.Millisecond
	if c.d.pause > 0 {
		shutter = c.d.pause
		c.capturing.Store(true)
		defer c.capturing.Store(false)
	}
	select {
	case <-ctx.Done():
		return camera.Photo{}, ctx.Err()
	case <-time.After(shutter):
	}
	return camera.Photo{Data: c.d.still, Simulated: true, Source: "SIMULATED still"}, nil
}

// subscriber reads one MJPEG stream and keeps what it saw.
type subscriber struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	n      int
	bytes  int64
	ages   []time.Duration
	last   []byte
	status int
}

func subscribe(t testing.TB, url string) *subscriber {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	u := &subscriber{cancel: cancel, done: make(chan struct{})}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	u.status = res.StatusCode
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		cancel()
		close(u.done)
		return u
	}
	go func() {
		defer close(u.done)
		defer res.Body.Close()
		mr := multipart.NewReader(bufio.NewReaderSize(res.Body, 1<<16), "frame")
		for {
			p, err := mr.NextRawPart()
			if err != nil {
				return
			}
			var n int
			fmt.Sscan(p.Header.Get("Content-Length"), &n)
			b := make([]byte, n) // read exactly the frame, without waiting for the next boundary
			if _, err := io.ReadFull(p, b); err != nil {
				return
			}
			now := time.Now()
			u.mu.Lock()
			u.n++
			u.bytes += int64(len(b))
			u.last = b
			if at, ok := stampOf(b); ok {
				u.ages = append(u.ages, now.Sub(at))
			}
			u.mu.Unlock()
		}
	}()
	return u
}

func (u *subscriber) count() int { u.mu.Lock(); defer u.mu.Unlock(); return u.n }

func (u *subscriber) frame() []byte { u.mu.Lock(); defer u.mu.Unlock(); return u.last }

func (u *subscriber) close() {
	u.cancel()
	<-u.done
}
