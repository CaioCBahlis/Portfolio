package main

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// openStream returns a function that waits for the next data event.
func openStream(t *testing.T, c *MusicCache) (*http.Response, func() string) {
	t.Helper()
	srv := httptest.NewServer(newRouter(c, NewGuestbook(nil), NewPlaylist(nil, nil, ""), ""))
	res, err := http.Get(srv.URL + "/api/music/stream")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close(); srv.Close() })
	events := make(chan string)
	go func() {
		defer close(events)
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				events <- data
			}
		}
	}()
	return res, func() string {
		select {
		case e, ok := <-events:
			if !ok {
				return "closed"
			}
			return e
		case <-time.After(300 * time.Millisecond):
			return "nothing"
		}
	}
}

func TestStreamPushesOnlyChanges(t *testing.T) {
	src := &stubSource{np: &NowPlaying{Title: "One", Playing: true}}
	c := NewMusicCache(nil, src)
	c.refresh(context.Background())
	res, next := openStream(t, c)
	if res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers %v", res.Header)
	}
	if e := next(); !strings.Contains(e, `"One"`) {
		t.Fatalf("on connect: %s", e)
	}
	c.refresh(context.Background())
	if e := next(); e != "nothing" {
		t.Fatalf("same song: %s", e)
	}
	src.np = &NowPlaying{Title: "Two", Playing: true}
	c.refresh(context.Background())
	if e := next(); !strings.Contains(e, `"Two"`) {
		t.Fatalf("new song: %s", e)
	}
}

func TestStreamEndsOnShutdown(t *testing.T) {
	c := NewMusicCache(nil, &stubSource{np: &NowPlaying{Title: "One"}})
	c.refresh(context.Background())
	_, next := openStream(t, c)
	next()
	c.Close()
	if e := next(); e != "closed" {
		t.Fatalf("got %s", e)
	}
}
