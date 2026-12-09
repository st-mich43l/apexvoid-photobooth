package app

import (
	"fmt"
	"net/http"
	"runtime"
	"time"

	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/live"
	"github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/vision"
)

// Experimental facial analysis (PE-5.2): the operator can watch faces being
// found and followed on the live preview, with the skin regions a later live
// retouch would use. It changes no setting, no photograph and no guest screen.
//
// It runs only while the diagnostic view is open, and only for an operator.
// Positions, landmarks and masks never leave the engine as data: the view is a
// picture with them drawn in, the status call returns counts and timings, and
// nothing about faces is logged or stored.

const (
	facesViewLong  = 640                   // longer side of the diagnostic picture
	facesViewEvery = 66 * time.Millisecond // at most about 15 a second
)

// openFaceModel opens the live models the first time analysis is asked for.
func (s *Service) openFaceModel() (live.FaceModel, error) {
	if s.faceOverride != nil {
		return s.faceOverride()
	}
	// one thread on a small PC, two on a larger one: the preview's own workers
	// and the capture path need the rest
	m, err := vision.NewBundledLiveModel(min(2, max(1, runtime.NumCPU()/4)))
	if err != nil {
		s.log.Warn("facial analysis unavailable", "error", err)
		return nil, err
	}
	return m, nil
}

// FacialAnalysisStatus reports the experimental facial analysis. Operator only.
func (s *Service) FacialAnalysisStatus() (live.FaceStatus, error) {
	if err := s.operatorOnly(); err != nil {
		return live.FaceStatus{}, err
	}
	return s.live.engine.FaceStatus(), nil
}

// facesStream serves /faces.mjpg?boxes=1&marks=1&tracks=1&skin=1&protected=1:
// the live preview with the analysis drawn on the frame it belongs to. Watching
// it is what switches the analysis on.
func (m *mediaServer) facesStream(w http.ResponseWriter, r *http.Request) {
	const boundary = "frame"
	if m.s.mgr.Camera() == nil {
		http.Error(w, "no live view", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	layers := live.Layers{Boxes: q.Get("boxes") == "1", Landmarks: q.Get("marks") == "1", Tracks: q.Get("tracks") == "1",
		Skin: q.Get("skin") == "1", Protected: q.Get("protected") == "1"}
	sub, err := m.s.live.engine.SubscribeFaces()
	if err != nil {
		http.Error(w, "closed", http.StatusServiceUnavailable)
		return
	}
	defer sub.Close()
	if m.s.inBooth() { // entered between the check and the subscription
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	m.s.applyLive()
	started := time.Now()
	m.s.log.Info("facial analysis view opened")
	defer func() {
		m.s.log.Info("facial analysis view closed", "duration_ms", time.Since(started).Milliseconds())
	}()
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	rc := http.NewResponseController(w)
	var sent time.Time
	for {
		out, err := sub.Next(r.Context())
		if err != nil || m.s.inBooth() {
			return
		}
		if time.Since(sent) < facesViewEvery {
			continue
		}
		picture, err := live.Annotate(out.JPEG, out.Faces, layers, facesViewLong)
		if err != nil {
			continue // a frame the camera sent broken
		}
		sent = time.Now()
		if err := rc.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && err != http.ErrNotSupported {
			return
		}
		if _, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(picture)); err != nil {
			return
		}
		if _, err := w.Write(picture); err != nil {
			return
		}
		if _, err := w.Write([]byte("\r\n")); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}
