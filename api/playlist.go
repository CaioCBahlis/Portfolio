package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	songsPerPage    = 8
	songsPerHour    = 5  // added, per visitor
	searchesPerHour = 60 // Spotify searches per visitor; cached answers are free
	searchesPerMin  = 30 // Spotify searches from everyone together
	minQuery        = 2
	searchResults   = 6  // Spotify allows at most 10
	maxQuery        = 80
	searchFor       = time.Hour // how long a search answer is kept
	maxCached       = 500       // search answers kept at once
	syncEvery       = 10 * time.Minute
	syncBatch       = 100 // Spotify's most tracks per request
	gatherFor       = 20 * time.Second
)

var trackID = regexp.MustCompile(`^[0-9A-Za-z]{22}$`)

// ErrDuplicate means the song is on the playlist already.
var ErrDuplicate = errors.New("song already suggested")

type Song struct {
	ID        int64     `json:"id,omitempty"`
	TrackID   string    `json:"trackId"`
	Title     string    `json:"title"`
	Artist    string    `json:"artist"`
	URL       string    `json:"url"`
	Cover     string    `json:"cover"`
	AddedBy   string    `json:"addedBy,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
}

type songStore interface {
	AddSong(context.Context, Song) (Song, error) // ErrDuplicate when the track is there
	// ListSongs returns songs newest first, older than the before ID unless it is 0.
	ListSongs(ctx context.Context, before int64, limit int) ([]Song, error)
	CountSongs(context.Context) (int, error)
	Unsynced(ctx context.Context, limit int) ([]Song, error) // oldest first
	MarkSynced(ctx context.Context, ids []int64) error
}

type trackSource interface {
	SearchTracks(ctx context.Context, query string, n int) ([]Song, error)
	Track(ctx context.Context, id string) (Song, error)
	AddToPlaylist(ctx context.Context, playlistID string, trackIDs []string) error
}

func (s pgStore) AddSong(ctx context.Context, song Song) (Song, error) {
	err := s.db.QueryRow(ctx,
		`INSERT INTO song_suggestions (track_id, title, artist, url, cover, added_by)
		 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, created_at`,
		song.TrackID, song.Title, song.Artist, song.URL, song.Cover, song.AddedBy).Scan(&song.ID, &song.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return song, ErrDuplicate
	}
	return song, err
}

const songColumns = `id, track_id, title, artist, url, cover, added_by, created_at`

func (s pgStore) ListSongs(ctx context.Context, before int64, limit int) ([]Song, error) {
	rows, err := s.db.Query(ctx, `SELECT `+songColumns+` FROM song_suggestions
		 WHERE $1 = 0 OR id < $1 ORDER BY id DESC LIMIT $2`, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Song])
}

func (s pgStore) CountSongs(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM song_suggestions`).Scan(&n)
	return n, err
}

func (s pgStore) Unsynced(ctx context.Context, limit int) ([]Song, error) {
	rows, err := s.db.Query(ctx, `SELECT `+songColumns+` FROM song_suggestions
		 WHERE synced_at IS NULL ORDER BY id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Song])
}

func (s pgStore) MarkSynced(ctx context.Context, ids []int64) error {
	_, err := s.db.Exec(ctx, `UPDATE song_suggestions SET synced_at = now() WHERE id = ANY($1)`, ids)
	return err
}

type searchAnswer struct {
	songs []Song
	at    time.Time
}

// Playlist lets visitors search Spotify and add songs to one shared playlist.
// Nobody reviews the songs. Postgres keeps them, and one goroutine copies new
// ones to Spotify in batches, so a burst of visitors costs one Spotify call.
// Searches are cached because Spotify limits how often the app may ask.
type Playlist struct {
	store      songStore // nil when there is no database
	src        trackSource
	playlistID string // "" turns the feature off
	now        func() time.Time

	mu       sync.Mutex
	searches map[string]searchAnswer // by normalized query
	seen     map[string]Song         // tracks from recent searches, by ID
	added    map[string][]time.Time  // by visitor IP
	searched map[string][]time.Time  // by visitor IP
	recent   []time.Time             // Spotify searches in the last minute
	restAt   time.Time               // when a Spotify rate limit ends

	wake chan struct{}
}

func NewPlaylist(store songStore, src trackSource, playlistID string) *Playlist {
	return &Playlist{
		store: store, src: src, playlistID: playlistID, now: time.Now,
		searches: map[string]searchAnswer{}, seen: map[string]Song{},
		added: map[string][]time.Time{}, searched: map[string][]time.Time{},
		wake: make(chan struct{}, 1),
	}
}

func (p *Playlist) ready() bool { return p.store != nil && p.playlistID != "" }

// link is where visitors can open the playlist.
func (p *Playlist) link() string {
	if p.playlistID == "" {
		return ""
	}
	return "https://open.spotify.com/playlist/" + p.playlistID
}

func (p *Playlist) offline(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "The playlist is offline.")
}

func (p *Playlist) list(w http.ResponseWriter, r *http.Request) {
	if !p.ready() {
		p.offline(w)
		return
	}
	var before int64
	if c := r.URL.Query().Get("cursor"); c != "" {
		var err error
		if before, err = strconv.ParseInt(c, 10, 64); err != nil || before < 1 {
			writeError(w, http.StatusBadRequest, "Bad cursor.")
			return
		}
	}
	songs, err := p.store.ListSongs(r.Context(), before, songsPerPage+1)
	if err != nil {
		serverError(w, "list songs", err)
		return
	}
	total, err := p.store.CountSongs(r.Context())
	if err != nil {
		serverError(w, "count songs", err)
		return
	}
	var next int64
	if len(songs) > songsPerPage {
		songs = songs[:songsPerPage]
		next = songs[songsPerPage-1].ID
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"songs": songs, "next": next, "total": total, "link": p.link()})
}

func (p *Playlist) search(w http.ResponseWriter, r *http.Request) {
	if !p.ready() {
		p.offline(w)
		return
	}
	q := sanitize(r.URL.Query().Get("q"))
	switch {
	case utf8.RuneCountInString(q) < minQuery:
		writeError(w, http.StatusBadRequest, "Type a song or an artist.")
		return
	case utf8.RuneCountInString(q) > maxQuery:
		writeError(w, http.StatusBadRequest, "That search is too long.")
		return
	}
	// The site searches as visitors type, so only answers that cost a Spotify
	// call count against the limits.
	key := strings.ToLower(q)
	p.mu.Lock()
	cached, ok := p.searches[key]
	resting := p.now().Before(p.restAt)
	p.mu.Unlock()
	if !ok || p.now().Sub(cached.at) > searchFor {
		if resting {
			p.resting(w)
			return
		}
		if !p.allow(p.searched, visitorIP(r), searchesPerHour) {
			writeError(w, http.StatusTooManyRequests, "That's a lot of searches. Try again in a bit.")
			return
		}
		if !p.allowGlobal() {
			writeError(w, http.StatusServiceUnavailable, "Lots of people are searching. Try again in a few seconds.")
			return
		}
		songs, err := p.src.SearchTracks(r.Context(), q, searchResults)
		if err != nil {
			p.spotifyError(w, "search spotify", err)
			return
		}
		cached = searchAnswer{songs: songs, at: p.now()}
		p.remember(key, cached)
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{"songs": cached.songs})
}

// remember keeps a search answer, and its tracks for a later add.
func (p *Playlist) remember(key string, a searchAnswer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.searches) >= maxCached {
		for k, old := range p.searches {
			if p.now().Sub(old.at) > searchFor {
				delete(p.searches, k)
			}
		}
		if len(p.searches) >= maxCached {
			clear(p.searches)
			clear(p.seen)
		}
	}
	p.searches[key] = a
	for _, s := range a.songs {
		p.seen[s.TrackID] = s
	}
}

func (p *Playlist) add(w http.ResponseWriter, r *http.Request) {
	if !p.ready() {
		p.offline(w)
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Send JSON.")
		return
	}
	var in struct{ TrackID, AddedBy string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "That song could not be read.")
		return
	}
	by := sanitize(in.AddedBy)
	switch {
	case !trackID.MatchString(in.TrackID):
		writeError(w, http.StatusUnprocessableEntity, "Pick a song from the search.")
		return
	case utf8.RuneCountInString(by) > maxName:
		writeError(w, http.StatusUnprocessableEntity, "Keep your name under 40 characters.")
		return
	case webLink.MatchString(by):
		writeError(w, http.StatusUnprocessableEntity, "Links aren't allowed here.")
		return
	}
	if !p.allow(p.added, visitorIP(r), songsPerHour) {
		writeError(w, http.StatusTooManyRequests, "That's a lot of songs. Try again in an hour.")
		return
	}

	// The song's details come from Spotify, never from the visitor. Most adds
	// follow a search, so the track is usually known already.
	p.mu.Lock()
	song, known := p.seen[in.TrackID]
	resting := p.now().Before(p.restAt)
	p.mu.Unlock()
	if !known {
		if resting {
			p.resting(w)
			return
		}
		var err error
		if song, err = p.src.Track(r.Context(), in.TrackID); err != nil {
			p.spotifyError(w, "look up track", err)
			return
		}
	}
	song.AddedBy = by
	song, err := p.store.AddSong(r.Context(), song)
	if errors.Is(err, ErrDuplicate) {
		writeError(w, http.StatusConflict, "Someone already added that one.")
		return
	}
	if err != nil {
		serverError(w, "add song", err)
		return
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
	writeJSON(w, http.StatusCreated, song)
}

// allow counts a request against a visitor's hourly limit.
func (p *Playlist) allow(log map[string][]time.Time, ip string, limit int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	cutoff := p.now().Add(-time.Hour)
	for k, times := range log {
		kept := times[:0]
		for _, t := range times {
			if !t.Before(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(log, k)
		} else {
			log[k] = kept
		}
	}
	if len(log[ip]) >= limit {
		return false
	}
	log[ip] = append(log[ip], p.now())
	return true
}

// allowGlobal counts a Spotify search against the limit for everyone, so a
// crowd of visitors typing at once cannot get the app blocked.
func (p *Playlist) allowGlobal() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	cutoff := p.now().Add(-time.Minute)
	for len(p.recent) > 0 && p.recent[0].Before(cutoff) {
		p.recent = p.recent[1:]
	}
	if len(p.recent) >= searchesPerMin {
		return false
	}
	p.recent = append(p.recent, p.now())
	return true
}

// restLeft is how long a Spotify rate limit still lasts.
func (p *Playlist) restLeft() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.restAt.Sub(p.now())
}

func (p *Playlist) resting(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "Spotify asked me to slow down. Try again in a few minutes.")
}

func (p *Playlist) spotifyError(w http.ResponseWriter, doing string, err error) {
	var limited *RateLimitError
	if errors.As(err, &limited) {
		p.mu.Lock()
		p.restAt = p.now().Add(max(time.Minute, limited.RetryAfter))
		p.mu.Unlock()
		slog.Warn(doing, "err", err)
		p.resting(w)
		return
	}
	slog.Error(doing, "err", err)
	writeError(w, http.StatusBadGateway, "Spotify didn't answer. Try again later.")
}

// Run copies new songs to the Spotify playlist until ctx is done. It waits a
// little after the first new song, so songs added together go in one request,
// and retries every few minutes after a failure.
func (p *Playlist) Run(ctx context.Context) {
	if !p.ready() {
		return
	}
	for {
		wait := p.sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-p.wake:
			select {
			case <-ctx.Done():
				return
			case <-time.After(max(gatherFor, p.restLeft())):
			}
		}
	}
}

// sync sends every unsynced song and returns how long to wait before trying
// again when there is nothing to wake it.
func (p *Playlist) sync(ctx context.Context) time.Duration {
	for ctx.Err() == nil {
		songs, err := p.store.Unsynced(ctx, syncBatch)
		if err != nil {
			slog.Error("list unsynced songs", "err", err)
			return syncEvery
		}
		if len(songs) == 0 {
			return syncEvery
		}
		ids, tracks := make([]int64, len(songs)), make([]string, len(songs))
		for i, s := range songs {
			ids[i], tracks[i] = s.ID, s.TrackID
		}
		if err := p.src.AddToPlaylist(ctx, p.playlistID, tracks); err != nil {
			slog.Warn("add songs to spotify playlist", "err", err)
			var limited *RateLimitError
			if errors.As(err, &limited) {
				p.mu.Lock()
				p.restAt = p.now().Add(limited.RetryAfter)
				p.mu.Unlock()
				return max(syncEvery, limited.RetryAfter)
			}
			return syncEvery
		}
		if err := p.store.MarkSynced(ctx, ids); err != nil {
			slog.Error("mark songs synced", "err", err)
			return syncEvery
		}
	}
	return syncEvery
}
