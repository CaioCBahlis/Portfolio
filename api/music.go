package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

const (
	pollEvery   = 10 * time.Second
	albumsEvery = 24 * time.Hour
	staleAfter  = 5 * time.Minute
	albumCount  = 3
)

// Music is the body of GET /api/music.
type Music struct {
	NowPlaying *NowPlaying `json:"nowPlaying"`
	TopAlbums  []Album     `json:"topAlbums"`
}

type musicSource interface {
	NowPlaying(context.Context) (*NowPlaying, error)
	TopAlbums(context.Context, int) ([]Album, error)
}

// MusicCache polls Spotify in the background, so visitors never wait on it.
type MusicCache struct {
	src musicSource
	now func() time.Time

	mu       sync.RWMutex
	music    Music
	polledAt time.Time     // last successful now-playing poll
	albumsAt time.Time     // last successful top-albums poll
	update   chan struct{} // closed and replaced after each poll

	closed    chan struct{}
	closeOnce sync.Once
}

func NewMusicCache(src musicSource) *MusicCache {
	return &MusicCache{src: src, now: time.Now, music: Music{TopAlbums: []Album{}},
		update: make(chan struct{}), closed: make(chan struct{})}
}

// Get returns the cached music, and false until the first successful poll.
func (c *MusicCache) Get() (Music, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m := c.music
	if m.NowPlaying != nil && m.NowPlaying.Playing && c.now().Sub(c.polledAt) > staleAfter {
		np := *m.NowPlaying
		np.Playing = false
		np.PlayedAt = c.polledAt.UTC().Format(time.RFC3339)
		m.NowPlaying = &np
	}
	return m, !c.polledAt.IsZero()
}

// notify wakes the open streams.
func (c *MusicCache) notify() {
	c.mu.Lock()
	defer c.mu.Unlock()
	close(c.update)
	c.update = make(chan struct{})
}

// updated returns a channel that closes after the next poll.
func (c *MusicCache) updated() <-chan struct{} {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.update
}

// Close ends the open streams, so the server can shut down.
func (c *MusicCache) Close() { c.closeOnce.Do(func() { close(c.closed) }) }

// Run polls until ctx is done.
func (c *MusicCache) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.refresh(ctx)):
		}
	}
}

// refresh polls once, keeps the old data on failure, and returns how long to
// wait before the next poll.
func (c *MusicCache) refresh(ctx context.Context) time.Duration {
	defer c.notify()
	np, err := c.src.NowPlaying(ctx)
	if err != nil {
		return backoff(err)
	}
	c.mu.Lock()
	c.music.NowPlaying, c.polledAt = np, c.now()
	albumsDue := c.now().Sub(c.albumsAt) >= albumsEvery
	c.mu.Unlock()

	if albumsDue {
		albums, err := c.src.TopAlbums(ctx, albumCount)
		if err != nil {
			return backoff(err)
		}
		c.mu.Lock()
		c.music.TopAlbums, c.albumsAt = append([]Album{}, albums...), c.now()
		c.mu.Unlock()
	}
	return pollEvery
}

func backoff(err error) time.Duration {
	slog.Warn("spotify poll failed", "err", err)
	var limited *RateLimitError
	switch {
	case errors.Is(err, ErrReauthorize):
		return time.Hour
	case errors.As(err, &limited):
		return max(pollEvery, limited.RetryAfter)
	}
	return pollEvery
}
