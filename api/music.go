package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	pollEvery   = 30 * time.Second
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

// musicState is what survives a restart.
type musicState struct {
	Music    Music
	PolledAt time.Time // last successful now-playing poll
	AlbumsAt time.Time // last successful top-albums poll
	RetryAt  time.Time // when a Spotify rate limit ends
}

type musicStore interface {
	LoadMusic(context.Context) (*musicState, error) // nil when nothing is saved
	SaveMusic(context.Context, musicState) error
}

// MusicCache polls Spotify in the background, so visitors never wait on it. It
// only polls while someone has the site open: Spotify limits how often an app
// may ask, and polling around the clock got this one blocked for 14 hours.
type MusicCache struct {
	store musicStore // nil when there is no database
	src   musicSource
	now   func() time.Time

	mu     sync.RWMutex
	state  musicState
	update chan struct{} // closed and replaced after each poll

	viewers atomic.Int32
	arrived chan struct{} // holds a token when someone has asked for music

	closed    chan struct{}
	closeOnce sync.Once
}

func NewMusicCache(store musicStore, src musicSource) *MusicCache {
	return &MusicCache{
		store:   store,
		src:     src,
		now:     time.Now,
		state:   musicState{Music: Music{TopAlbums: []Album{}}},
		update:  make(chan struct{}),
		arrived: make(chan struct{}, 1),
		closed:  make(chan struct{}),
	}
}

// Get returns the cached music, and false until there is any.
func (c *MusicCache) Get() (Music, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m, polledAt := c.state.Music, c.state.PolledAt
	if m.NowPlaying != nil && m.NowPlaying.Playing && c.now().Sub(polledAt) > staleAfter {
		np := *m.NowPlaying
		np.Playing = false
		np.PlayedAt = polledAt.UTC().Format(time.RFC3339)
		m.NowPlaying = &np
	}
	return m, !polledAt.IsZero()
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

// join marks a visitor as watching until the returned function is called.
func (c *MusicCache) join() (leave func()) {
	c.viewers.Add(1)
	c.poke()
	return func() { c.viewers.Add(-1) }
}

// poke asks for a fresh poll as soon as one is allowed.
func (c *MusicCache) poke() {
	select {
	case c.arrived <- struct{}{}:
	default:
	}
}

// Run restores the saved state and then polls until ctx is done.
func (c *MusicCache) Run(ctx context.Context) {
	wait := c.restore(ctx)
	for first := true; ; first = false {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		// The first poll fills the cache. After that, wait for a visitor.
		if !first && c.viewers.Load() == 0 {
			select {
			case <-ctx.Done():
				return
			case <-c.arrived:
			}
		}
		wait = c.refresh(ctx)
	}
}

// restore loads the saved state and returns how long a rate limit still lasts.
func (c *MusicCache) restore(ctx context.Context) time.Duration {
	if c.store == nil {
		return 0
	}
	saved, err := c.store.LoadMusic(ctx)
	if err != nil {
		slog.Error("load music", "err", err)
	}
	if err != nil || saved == nil {
		return 0
	}
	c.mu.Lock()
	c.state = *saved
	c.mu.Unlock()
	c.notify()
	return saved.RetryAt.Sub(c.now())
}

// refresh polls once, keeps the old data on failure, and returns how long to
// wait before the next poll.
func (c *MusicCache) refresh(ctx context.Context) time.Duration {
	defer c.notify()
	defer c.save(ctx)
	np, err := c.src.NowPlaying(ctx)
	if err != nil {
		return c.backoff(err)
	}
	c.mu.Lock()
	c.state.Music.NowPlaying, c.state.PolledAt = np, c.now()
	albumsDue := c.now().Sub(c.state.AlbumsAt) >= albumsEvery
	c.mu.Unlock()

	if albumsDue {
		albums, err := c.src.TopAlbums(ctx, albumCount)
		if err != nil {
			return c.backoff(err)
		}
		c.mu.Lock()
		c.state.Music.TopAlbums, c.state.AlbumsAt = append([]Album{}, albums...), c.now()
		c.mu.Unlock()
	}
	if np != nil && np.Playing && np.remaining > 0 {
		return min(pollEvery, np.remaining+2*time.Second) // catch the next song
	}
	return pollEvery
}

func (c *MusicCache) save(ctx context.Context) {
	if c.store == nil || ctx.Err() != nil {
		return
	}
	c.mu.RLock()
	state := c.state
	c.mu.RUnlock()
	if err := c.store.SaveMusic(ctx, state); err != nil {
		slog.Error("save music", "err", err)
	}
}

func (c *MusicCache) backoff(err error) time.Duration {
	slog.Warn("spotify poll failed", "err", err)
	var limited *RateLimitError
	switch {
	case errors.Is(err, ErrReauthorize):
		return time.Hour
	case errors.As(err, &limited):
		wait := max(pollEvery, limited.RetryAfter)
		c.mu.Lock()
		c.state.RetryAt = c.now().Add(wait)
		c.mu.Unlock()
		return wait
	}
	return pollEvery
}
