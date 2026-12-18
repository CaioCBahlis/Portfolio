package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

type stubSource struct {
	np        *NowPlaying
	albums    []Album
	err       error
	albumHits int
}

func (s *stubSource) NowPlaying(context.Context) (*NowPlaying, error) { return s.np, s.err }
func (s *stubSource) TopAlbums(context.Context, int) ([]Album, error) {
	s.albumHits++
	return s.albums, s.err
}

func TestMusicIsNotReadyBeforeFirstRefresh(t *testing.T) {
	if _, ok := NewMusicCache(&stubSource{}).Get(); ok {
		t.Fatal("ready before any refresh")
	}
}

func TestMusicKeepsLastGoodDataWhenSpotifyFails(t *testing.T) {
	src := &stubSource{np: &NowPlaying{Title: "Song", Playing: true}, albums: []Album{{Title: "Album"}}}
	c := NewMusicCache(src)
	c.refresh(context.Background())
	src.err = errors.New("down")
	src.np = nil
	c.refresh(context.Background())
	m, ok := c.Get()
	if !ok || m.NowPlaying == nil || m.NowPlaying.Title != "Song" || len(m.TopAlbums) != 1 {
		t.Fatalf("got %+v, %v", m, ok)
	}
}

func TestStalePlayingStopsClaimingToBeLive(t *testing.T) {
	src := &stubSource{np: &NowPlaying{Title: "Song", Playing: true}}
	c := NewMusicCache(src)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	c.refresh(context.Background())
	now = now.Add(10 * time.Minute)
	m, _ := c.Get()
	if m.NowPlaying.Playing || m.NowPlaying.PlayedAt != "2026-12-18T10:00:00Z" {
		t.Fatalf("got %+v", m.NowPlaying)
	}
}

func TestTopAlbumsRefreshOnceADay(t *testing.T) {
	src := &stubSource{albums: []Album{{Title: "Album"}}}
	c := NewMusicCache(src)
	now := time.Now()
	c.now = func() time.Time { return now }
	c.refresh(context.Background())
	c.refresh(context.Background())
	if src.albumHits != 1 {
		t.Fatalf("hits = %d, want 1", src.albumHits)
	}
	now = now.Add(24 * time.Hour)
	c.refresh(context.Background())
	if src.albumHits != 2 {
		t.Fatalf("hits = %d, want 2", src.albumHits)
	}
}

func TestRefreshBacksOff(t *testing.T) {
	c := NewMusicCache(&stubSource{err: &RateLimitError{RetryAfter: 5 * time.Minute}})
	if got := c.refresh(context.Background()); got != 5*time.Minute {
		t.Fatalf("next refresh in %v, want 5m", got)
	}
	c = NewMusicCache(&stubSource{err: ErrReauthorize})
	if got := c.refresh(context.Background()); got != time.Hour {
		t.Fatalf("next refresh in %v, want 1h", got)
	}
	c = NewMusicCache(&stubSource{})
	if got := c.refresh(context.Background()); got != 30*time.Second {
		t.Fatalf("next refresh in %v, want 30s", got)
	}
}
