package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type stubSource struct {
	np        *NowPlaying
	albums    []Album
	err       error
	npHits    atomic.Int32
	albumHits int
}

func (s *stubSource) NowPlaying(context.Context) (*NowPlaying, error) {
	s.npHits.Add(1)
	return s.np, s.err
}
func (s *stubSource) TopAlbums(context.Context, int) ([]Album, error) {
	s.albumHits++
	return s.albums, s.err
}

func TestMusicIsNotReadyBeforeFirstRefresh(t *testing.T) {
	if _, ok := NewMusicCache(nil, &stubSource{}).Get(); ok {
		t.Fatal("ready before any refresh")
	}
}

func TestMusicKeepsLastGoodDataWhenSpotifyFails(t *testing.T) {
	src := &stubSource{np: &NowPlaying{Title: "Song", Playing: true}, albums: []Album{{Title: "Album"}}}
	c := NewMusicCache(nil, src)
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
	c := NewMusicCache(nil, src)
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
	c := NewMusicCache(nil, src)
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
	c := NewMusicCache(nil, &stubSource{err: &RateLimitError{RetryAfter: 5 * time.Minute}})
	if got := c.refresh(context.Background()); got != 5*time.Minute {
		t.Fatalf("next refresh in %v, want 5m", got)
	}
	c = NewMusicCache(nil, &stubSource{err: ErrReauthorize})
	if got := c.refresh(context.Background()); got != time.Hour {
		t.Fatalf("next refresh in %v, want 1h", got)
	}
	c = NewMusicCache(nil, &stubSource{})
	if got := c.refresh(context.Background()); got != 30*time.Second {
		t.Fatalf("next refresh in %v, want 30s", got)
	}
}

func TestRefreshFollowsTheEndOfTheSong(t *testing.T) {
	c := NewMusicCache(nil, &stubSource{np: &NowPlaying{Title: "Song", Playing: true, remaining: 8 * time.Second}})
	if got := c.refresh(context.Background()); got != 10*time.Second {
		t.Fatalf("next refresh in %v, want 10s", got)
	}
}

func TestSpotifyIsOnlyPolledWhileSomeoneIsLooking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &stubSource{np: &NowPlaying{Title: "Song"}}
		c := NewMusicCache(nil, src)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go c.Run(ctx)
		time.Sleep(10 * time.Hour)
		if n := src.npHits.Load(); n != 1 {
			t.Fatalf("polled %d times with nobody looking, want 1", n)
		}
		leave := c.join()
		synctest.Wait()
		if n := src.npHits.Load(); n != 2 {
			t.Fatalf("a new visitor gets %d polls, want an immediate second one", n)
		}
		time.Sleep(61 * time.Second)
		if n := src.npHits.Load(); n != 4 {
			t.Fatalf("%d polls after a minute of watching, want 4", n)
		}
		leave()
		time.Sleep(10 * time.Hour)
		if n := src.npHits.Load(); n > 5 {
			t.Fatalf("%d polls after the visitor left", n)
		}
	})
}

type memState struct{ state *musicState }

func (m *memState) LoadMusic(context.Context) (*musicState, error) { return m.state, nil }
func (m *memState) SaveMusic(_ context.Context, s musicState) error {
	m.state = &s
	return nil
}

func TestRestartKeepsTheMusicAndTheRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &memState{}
		src := &stubSource{np: &NowPlaying{Title: "Song"}, albums: []Album{{Title: "Album"}}}
		before := NewMusicCache(store, src)
		before.refresh(t.Context())
		src.err = &RateLimitError{RetryAfter: 14 * time.Hour}
		before.refresh(t.Context())

		src.err = nil
		hits := src.npHits.Load()
		after := NewMusicCache(store, src)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go after.Run(ctx)
		defer after.join()()
		time.Sleep(13 * time.Hour)
		m, ok := after.Get()
		if !ok || m.NowPlaying.Title != "Song" || len(m.TopAlbums) != 1 {
			t.Fatalf("got %+v, %v", m, ok)
		}
		if n := src.npHits.Load() - hits; n != 0 {
			t.Fatalf("asked Spotify %d times during the rate limit", n)
		}
		time.Sleep(2 * time.Hour)
		if src.npHits.Load() == hits {
			t.Fatal("never asked Spotify again")
		}
	})
}
