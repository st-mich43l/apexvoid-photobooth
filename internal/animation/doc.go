// Package animation makes the boomerang GIF of a session (GIF-1).
//
// While a countdown runs, the Recorder keeps the camera's own live-view frames of
// its last 1.6 seconds; when the shutter starts it freezes them as the clip of
// that photograph. After the session is completed, Encode turns the clip of the
// guest's first chosen photo into a looping GIF in the look the guest approved.
//
// What the package does not do: it never touches a photo, a frame, a print or the
// capture state machine (the Recorder only watches the snapshots the engine
// already publishes), it never writes raw frames anywhere (they live in memory
// and are dropped when the GIF is made or the session ends), and it never waits
// for anything a guest or the camera is waiting for.
package animation
