package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const heartbeat = 25 * time.Second // keeps nginx and Cloudflare from closing idle streams

// stream is a Server-Sent Events feed of the same body as GET /api/music: once
// on connect, then whenever it changes.
func (c *MusicCache) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // tells nginx not to buffer
	defer c.join()()
	rc := http.NewResponseController(w)
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()

	var sent []byte
	for {
		updated := c.updated() // before Get, so no update is missed
		message := []byte(": ping\n\n")
		if m, ok := c.Get(); ok {
			if body, err := json.Marshal(m); err == nil && !bytes.Equal(body, sent) {
				sent, message = body, fmt.Appendf(nil, "data: %s\n\n", body)
			}
		}
		rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := w.Write(message); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-c.closed:
			return
		case <-updated:
		case <-ticker.C:
		}
	}
}
