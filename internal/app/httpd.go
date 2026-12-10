package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/presets"
)

// mediaServer is a loopback-only HTTP server for the two things the web view
// cannot get through bound calls: the endless MJPEG live preview and large
// media files with Range support (video playback). It listens on 127.0.0.1 on
// a random port and requires a per-run random token, so no other program or
// web page can read photos. It uses no network.
type mediaServer struct {
	s       *Service
	srv     *http.Server
	base    string
	token   string
	streams atomic.Int64
	open    openStreams
}

// maxCameraStreams bounds the camera streams served at once. A web view opens only six connections to one server and the
// photographs come from the same one, so streams a page failed to close must never be able to take them all. The most a
// screen shows together is three (Studio: camera, styled preview and face analysis).
const maxCameraStreams = 4

type openStreams struct {
	mu   sync.Mutex
	stop []*context.CancelFunc // oldest first
}

// camera serves one endless camera stream, ending the oldest one when there are too many.
func (m *mediaServer) camera(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		o := &m.open
		o.mu.Lock()
		o.stop = append(o.stop, &cancel)
		if len(o.stop) > maxCameraStreams {
			(*o.stop[0])()
			o.stop = o.stop[1:]
			m.s.log.Warn("camera stream closed to keep connections free for photographs", "limit", maxCameraStreams)
		}
		o.mu.Unlock()
		defer func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.stop = slices.DeleteFunc(o.stop, func(c *context.CancelFunc) bool { return c == &cancel })
		}()
		h(w, r.WithContext(ctx))
	}
}

func startMediaServer(s *Service) (*mediaServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	tok := make([]byte, 16)
	_, _ = rand.Read(tok)
	m := &mediaServer{s: s, token: hex.EncodeToString(tok), base: "http://" + ln.Addr().String()}
	mux := http.NewServeMux()
	mux.HandleFunc("/preview.mjpg", m.auth(m.camera(m.preview)))
	mux.HandleFunc("/live.mjpg", m.auth(m.camera(m.liveStream)))
	mux.HandleFunc("/faces.mjpg", m.auth(m.operator(m.camera(m.facesStream))))
	mux.HandleFunc("/snapshot.jpg", m.auth(m.snapshot))
	mux.HandleFunc("/media/", m.auth(m.file))
	mux.HandleFunc("/frame/", m.auth(m.frame))
	mux.HandleFunc("/enhance/preview", m.auth(m.operator(m.enhancePreview)))
	mux.HandleFunc("/guest/card", m.auth(m.guestCard))
	mux.HandleFunc("/guest/photo", m.auth(m.guestPhoto))
	mux.HandleFunc("/guest/composition", m.auth(m.guestComposition))
	mux.HandleFunc("/enhance/result", m.auth(m.operator(m.studioResult)))
	mux.HandleFunc("/enhance/overlay", m.auth(m.operator(m.studioOverlay)))
	m.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = m.srv.Serve(ln) }()
	return m, nil
}

func (m *mediaServer) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = m.srv.Shutdown(ctx)
	_ = m.srv.Close()
}

func (m *mediaServer) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		sw := &mediaResponseWriter{ResponseWriter: w, status: http.StatusOK}
		if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("t")), []byte(m.token)) != 1 {
			sw.Header().Set("Cache-Control", "no-store")
			http.Error(sw, "forbidden", http.StatusForbidden)
			m.logRequest(r, sw.status, started, "auth")
			return
		}
		// only the app's own web view may embed these (no cross-site reads)
		sw.Header().Set("Cache-Control", "no-store")
		h(sw, r)
		m.logRequest(r, sw.status, started, "")
	}
}

// operator refuses a route while Booth Mode is on. The token only says the
// request comes from this application, not that the operator is using it.
func (m *mediaServer) operator(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if m.s.inBooth() {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

type mediaResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *mediaResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *mediaResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *mediaResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (m *mediaServer) logRequest(r *http.Request, status int, started time.Time, failure string) {
	if !strings.HasPrefix(r.URL.Path, "/media/") && r.URL.Path != "/preview.mjpg" {
		return
	}
	attrs := []any{"media_type", "preview", "http_status", status, "duration_ms", time.Since(started).Milliseconds()}
	if strings.HasPrefix(r.URL.Path, "/media/") {
		parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/media/"), "/"), "/")
		if len(parts) == 2 {
			attrs[1] = parts[1]
			attrs = append(attrs, "media_id", parts[0])
		}
	}
	if failure != "" {
		attrs = append(attrs, "failure", failure)
	}
	m.s.log.Info("media http request", attrs...)
}

func (m *mediaServer) preview(w http.ResponseWriter, r *http.Request) {
	const boundary = "frame"
	active := m.streams.Add(1)
	started := time.Now()
	defer func() {
		m.streams.Add(-1)
		m.s.log.Info("mjpeg stream closed", "active", m.streams.Load(), "duration_ms", time.Since(started).Milliseconds())
	}()
	m.s.log.Info("mjpeg stream opened", "active", active)
	f, err := m.s.mgr.WaitFrame(r.Context(), 0)
	if err != nil {
		http.Error(w, "no live view: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	fl, _ := w.(http.Flusher)
	seq := uint64(0)
	for {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && err != http.ErrNotSupported {
			return
		}
		if _, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(f.JPEG)); err != nil {
			return
		}
		if _, err := w.Write(f.JPEG); err != nil {
			return
		}
		if _, err := w.Write([]byte("\r\n")); err != nil {
			return
		}
		if fl != nil {
			fl.Flush()
		}
		seq = f.Seq
		f, err = m.s.mgr.WaitFrame(r.Context(), seq)
		if err != nil {
			return // camera gone or client left; the UI reconnects the <img> on status change
		}
	}
}

func (m *mediaServer) snapshot(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	f, err := m.s.mgr.WaitFrame(ctx, 0)
	if err != nil {
		http.Error(w, "no live view", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(f.JPEG)
}

// file serves /media/<id>/<kind> where kind is original|edited|preview|thumb.
// Files are addressed by database id only, never by path.
func (m *mediaServer) file(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/media/"), "/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	kind := parts[1]
	booth := m.s.inBooth()
	if booth {
		// Guests see the session on screen, in screen-sized renditions only.
		if _, err := m.s.guestMedia(parts[0]); err != nil || (kind != "preview" && kind != "thumb") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
	p, err := m.s.store.FilePath(parts[0], kind)
	var info os.FileInfo
	if err == nil {
		info, err = os.Stat(p)
	}
	if (err != nil || info.Size() == 0) && (kind == "preview" || kind == "thumb") {
		fallbackKinds := []string{"preview", "original"}
		if kind == "preview" {
			fallbackKinds = []string{"original"}
		}
		for _, fallback := range fallbackKinds {
			fallbackPath, pathErr := m.s.store.FilePath(parts[0], fallback)
			if pathErr != nil {
				continue
			}
			fallbackInfo, statErr := os.Stat(fallbackPath)
			if statErr == nil && fallbackInfo.Size() > 0 {
				m.s.log.Warn("media derivative fallback", "media_id", parts[0], "media_type", kind, "fallback_type", fallback)
				p, info, err = fallbackPath, fallbackInfo, nil
				break
			}
		}
	}
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		m.s.log.Warn("media file unavailable", "media_id", parts[0], "media_type", parts[1], "reason", errorClass(err))
		http.NotFound(w, r)
		return
	}
	if info.Size() == 0 {
		w.Header().Set("Cache-Control", "no-store")
		m.s.log.Warn("media file empty", "media_id", parts[0], "media_type", parts[1])
		http.Error(w, "empty media", http.StatusInternalServerError)
		return
	}
	m.s.log.Debug("media file available", "media_id", parts[0], "media_type", parts[1], "size_bytes", info.Size())
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(p))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if !booth { // a guest's picture is never kept by the web view
		w.Header().Set("Cache-Control", "private, max-age=60")
	}
	http.ServeFile(w, r, p) // handles Range for <video>
}

func errorClass(err error) string {
	switch {
	case os.IsNotExist(err):
		return "not_found"
	case os.IsPermission(err):
		return "permission_denied"
	default:
		return "io_or_database_error"
	}
}

// frame serves /frame/<id>/<variant>?w=<px>&caption=<text>: a preview of a
// frame rendered with sample photos. Use "-" for no colour variant.
func (m *mediaServer) frame(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/frame/"), "/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	variant := parts[1]
	if variant == "-" {
		variant = ""
	}
	b, err := m.s.frameJPEG(parts[0], variant, r.URL.Query().Get("caption"), atoi(r.URL.Query().Get("w"), 300))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(b)
}

// enhancePreview serves /enhance/preview?preset=…&intensity=0..1&w=…&src=sample|latest|<mediaID>.
func (m *mediaServer) enhancePreview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	intensity, err := strconv.ParseFloat(q.Get("intensity"), 64)
	if err != nil {
		intensity = 1
	}
	beauty := enhancement.BeautyConfig{
		Enabled: q.Get("be") == "1", ProtectSkinColors: q.Get("bp") == "1", Profile: q.Get("beauty"),
		Smoothing: queryFloat(q.Get("bs")), ToneBalance: queryFloat(q.Get("bt")), Illumination: queryFloat(q.Get("bi")),
		TexturePreservation: queryFloat(q.Get("bx")), RednessCorrection: queryFloat(q.Get("br")),
	}
	b, err := m.s.enhancementPreviewWithBeauty(r.Context(), q.Get("src"), q.Get("preset"), intensity, atoi(q.Get("w"), 640), beauty)
	if err != nil {
		status, reason := previewErrorStatus(err)
		w.Header().Set("X-Preview-Error", reason)
		http.Error(w, reason, status)
		return
	}
	// no-store (set by auth): the URL does not name the photo's content, so a
	// browser copy would survive an edit. The renderer has its own cache.
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(b)
}

// studioResult serves /enhance/result?key=…: one image of a studio comparison,
// by the key RenderStudioPreview returned.
func (m *mediaServer) studioResult(w http.ResponseWriter, r *http.Request) {
	b, ok := m.s.enhCache.Get(r.URL.Query().Get("key"))
	if !ok {
		http.Error(w, "gone", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(b)
}

// studioOverlay serves /enhance/overlay?src=…&layer=mask|protected.
func (m *mediaServer) studioOverlay(w http.ResponseWriter, r *http.Request) {
	b, err := m.s.studioOverlay(r.Context(), r.URL.Query().Get("src"), r.URL.Query().Get("layer"))
	if err != nil {
		status, reason := previewErrorStatus(err)
		http.Error(w, reason, status)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(b)
}

// guestCard serves /guest/card?look=…&w=…[&session=…]: the sample with a look.
func (m *mediaServer) guestCard(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	b, err := m.s.guestCard(r.Context(), q.Get("session"), q.Get("look"), atoi(q.Get("w"), 360))
	writeGuestImage(w, b, err)
}

// guestPhoto serves /guest/photo?session=…&media=…&rev=…&w=…: one candidate of
// the session on screen with its current look.
func (m *mediaServer) guestPhoto(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	b, err := m.s.guestPhotoPreview(r.Context(), q.Get("session"), q.Get("media"), atoi(q.Get("rev"), -1), atoi(q.Get("w"), guestThumbW))
	writeGuestImage(w, b, err)
}

// guestComposition serves /guest/composition?session=…&key=…: the pending preview.
func (m *mediaServer) guestComposition(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	b, err := m.s.compositionDraft(q.Get("session"), q.Get("key"))
	writeGuestImage(w, b, err)
}

// writeGuestImage never lets the web view keep a guest picture on disk.
func writeGuestImage(w http.ResponseWriter, b []byte, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		status, reason := previewErrorStatus(err)
		w.Header().Set("X-Preview-Error", reason)
		http.Error(w, reason, status)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(b)
}

// previewErrorStatus separates "the request is wrong", "the photo is gone", "the
// beauty runtime is unavailable", "too slow" and "a genuine failure", so the UI
// can offer the right recovery instead of treating everything as a missing image.
func previewErrorStatus(err error) (int, string) {
	switch {
	case errors.Is(err, ErrGuestForbidden):
		return http.StatusForbidden, "forbidden"
	case errors.Is(err, ErrGuestStale):
		return http.StatusConflict, "stale"
	case errors.Is(err, ErrPreviewBadRequest), errors.Is(err, presets.ErrNotFound):
		return http.StatusBadRequest, "bad_request"
	case errors.Is(err, ErrPreviewSourceNotFound):
		return http.StatusNotFound, "source_not_found"
	case errors.Is(err, ErrPreviewUnavailable):
		return http.StatusServiceUnavailable, "beauty_unavailable"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "timeout"
	case errors.Is(err, context.Canceled):
		return 499, "cancelled"
	}
	return http.StatusInternalServerError, "preview_failed"
}

func queryFloat(value string) float64 {
	v, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return v
}
