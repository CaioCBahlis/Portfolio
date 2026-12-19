package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func get(t *testing.T, c *MusicCache, static, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	newRouter(c, NewGuestbook(nil), NewPlaylist(nil, nil, ""), static).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestHealth(t *testing.T) {
	if w := get(t, NewMusicCache(nil, &stubSource{}), "", "/api/health"); w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
}

func TestMusicEndpoint(t *testing.T) {
	c := NewMusicCache(nil, &stubSource{np: &NowPlaying{Title: "Song"}})
	if w := get(t, c, "", "/api/music"); w.Code != 503 {
		t.Fatalf("before first refresh: status %d, want 503", w.Code)
	}
	c.refresh(context.Background())
	w := get(t, c, "", "/api/music")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, type %q", w.Code, w.Header().Get("Content-Type"))
	}
	if b := w.Body.String(); !strings.Contains(b, `"title":"Song"`) || !strings.Contains(b, `"topAlbums":[]`) {
		t.Fatalf("body %s", b)
	}
}

func TestStaticSite(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "_astro"), 0o755)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("home"), 0o644)
	os.WriteFile(filepath.Join(dir, "_astro", "a.css"), []byte("css"), 0o644)
	c := NewMusicCache(nil, &stubSource{})
	if w := get(t, c, dir, "/"); w.Body.String() != "home" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("home: %q %q", w.Body, w.Header().Get("Cache-Control"))
	}
	if w := get(t, c, dir, "/_astro/a.css"); !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset cache: %q", w.Header().Get("Cache-Control"))
	}
	if w := get(t, c, dir, "/_astro/gone.css"); w.Code != 404 || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("missing asset: %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	if w := get(t, c, dir, "/api/nope"); w.Code != 404 {
		t.Fatalf("unknown api route: %d", w.Code)
	}
}
