package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type memSongs struct {
	mu     sync.Mutex
	songs  []Song
	synced map[int64]bool
}

func (m *memSongs) AddSong(_ context.Context, s Song) (Song, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, old := range m.songs {
		if old.TrackID == s.TrackID {
			return s, ErrDuplicate
		}
	}
	s.ID, s.CreatedAt = int64(len(m.songs)+1), time.Now()
	m.songs = append(m.songs, s)
	return s, nil
}

func (m *memSongs) ListSongs(_ context.Context, before int64, limit int) ([]Song, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Song{}
	for i := len(m.songs) - 1; i >= 0 && len(out) < limit; i-- {
		if before == 0 || m.songs[i].ID < before {
			out = append(out, m.songs[i])
		}
	}
	return out, nil
}

func (m *memSongs) CountSongs(context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.songs), nil
}

func (m *memSongs) Unsynced(_ context.Context, limit int) ([]Song, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Song{}
	for _, s := range m.songs {
		if !m.synced[s.ID] && len(out) < limit {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memSongs) MarkSynced(_ context.Context, ids []int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.synced == nil {
		m.synced = map[int64]bool{}
	}
	for _, id := range ids {
		m.synced[id] = true
	}
	return nil
}

type fakeTracks struct {
	mu       sync.Mutex
	searches int
	lookups  int
	added    [][]string
	err      error
}

func id22(n int) string { return fmt.Sprintf("%022d", n) }

func (f *fakeTracks) SearchTracks(_ context.Context, q string, n int) ([]Song, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches++
	if f.err != nil {
		return nil, f.err
	}
	return []Song{{TrackID: id22(1), Title: "Black " + q, Artist: "Pearl Jam", URL: "https://open.spotify.com/track/1"}}, nil
}

func (f *fakeTracks) Track(_ context.Context, id string) (Song, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	return Song{TrackID: id, Title: "Looked up", Artist: "Someone"}, f.err
}

func (f *fakeTracks) AddToPlaylist(_ context.Context, _ string, ids []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.added = append(f.added, ids)
	return nil
}

func playlistRouter(p *Playlist) http.Handler {
	return newRouter(NewMusicCache(nil, &stubSource{}), NewGuestbook(nil), p, "")
}

func call(h http.Handler, method, target, ip, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("CF-Connecting-IP", ip)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func search(h http.Handler, ip, q string) *httptest.ResponseRecorder {
	return call(h, "GET", "/api/playlist/search?q="+url.QueryEscape(q), ip, "")
}

func TestSearchIsCachedAndCaseInsensitive(t *testing.T) {
	src := &fakeTracks{}
	h := playlistRouter(NewPlaylist(&memSongs{}, src, "pl"))
	for _, q := range []string{"Alive", "alive ", " ALIVE"} {
		if w := search(h, "1.1.1.1", q); w.Code != 200 || !strings.Contains(w.Body.String(), "Pearl Jam") {
			t.Fatalf("%q: %d %s", q, w.Code, w.Body)
		}
	}
	if src.searches != 1 {
		t.Fatalf("asked Spotify %d times, want 1", src.searches)
	}
}

func TestCachedSearchesAreFreeButSpotifySearchesAreCapped(t *testing.T) {
	src := &fakeTracks{}
	p := NewPlaylist(&memSongs{}, src, "pl")
	h := playlistRouter(p)
	for range 100 {
		if w := search(h, "1.1.1.1", "same"); w.Code != 200 {
			t.Fatalf("cached search: %d", w.Code)
		}
	}
	for i := range searchesPerMin - 1 {
		if w := search(h, fmt.Sprint(i), fmt.Sprint("q", i)); w.Code != 200 {
			t.Fatalf("search %d: %d", i, w.Code)
		}
	}
	if w := search(h, "9.9.9.9", "one too many"); w.Code != 503 {
		t.Fatalf("over the global cap: %d", w.Code)
	}
	if src.searches != searchesPerMin {
		t.Fatalf("asked Spotify %d times", src.searches)
	}
	if w := search(h, "1.1.1.1", "a"); w.Code != 400 {
		t.Fatalf("one letter: %d", w.Code)
	}
}

func TestAddedSongUsesSpotifyDetailsAndListsNewestFirst(t *testing.T) {
	src, store := &fakeTracks{}, &memSongs{}
	h := playlistRouter(NewPlaylist(store, src, "pl"))
	search(h, "1.1.1.1", "alive")
	w := call(h, "POST", "/api/playlist", "1.1.1.1",
		`{"trackId":"`+id22(1)+`","title":"<b>fake</b>","addedBy":" <i>Ana</i> "}`)
	if w.Code != 201 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if s := store.songs[0]; s.Title != "Black alive" || s.AddedBy != "Ana" {
		t.Fatalf("stored %+v", s)
	}
	if src.lookups != 0 {
		t.Fatal("looked the track up again after a search")
	}
	call(h, "POST", "/api/playlist", "1.1.1.1", `{"trackId":"`+id22(2)+`"}`)
	if src.lookups != 1 {
		t.Fatal("an unknown track was not looked up")
	}

	w = call(h, "GET", "/api/playlist", "1.1.1.1", "")
	var page struct {
		Songs []Song
		Total int
		Link  string
	}
	json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Songs) != 2 || page.Songs[0].Title != "Looked up" || page.Total != 2 || page.Link != "https://open.spotify.com/playlist/pl" {
		t.Fatalf("list %d: %s", w.Code, w.Body)
	}
}

func TestDuplicateSongIsRejected(t *testing.T) {
	h := playlistRouter(NewPlaylist(&memSongs{}, &fakeTracks{}, "pl"))
	body := `{"trackId":"` + id22(3) + `"}`
	call(h, "POST", "/api/playlist", "1.1.1.1", body)
	if w := call(h, "POST", "/api/playlist", "2.2.2.2", body); w.Code != 409 {
		t.Fatalf("status %d", w.Code)
	}
}

func TestInvalidAddsAreRejected(t *testing.T) {
	for name, body := range map[string]string{
		"no track":     `{}`,
		"short id":     `{"trackId":"abc"}`,
		"path in id":   `{"trackId":"../../me/player/pause/xx"}`,
		"link as name": `{"trackId":"` + id22(1) + `","addedBy":"www.spam.example"}`,
		"long name":    `{"trackId":"` + id22(1) + `","addedBy":"` + strings.Repeat("a", 41) + `"}`,
		"not json":     `hello`,
	} {
		t.Run(name, func(t *testing.T) {
			store := &memSongs{}
			w := call(playlistRouter(NewPlaylist(store, &fakeTracks{}, "pl")), "POST", "/api/playlist", "1.1.1.1", body)
			if w.Code < 400 || w.Code >= 500 || len(store.songs) != 0 {
				t.Fatalf("status %d, stored %v", w.Code, store.songs)
			}
		})
	}
}

func TestFiveSongsPerVisitorPerHour(t *testing.T) {
	p := NewPlaylist(&memSongs{}, &fakeTracks{}, "pl")
	now := time.Now()
	p.now = func() time.Time { return now }
	h := playlistRouter(p)
	for i := range songsPerHour {
		if w := call(h, "POST", "/api/playlist", "1.1.1.1", `{"trackId":"`+id22(10+i)+`"}`); w.Code != 201 {
			t.Fatalf("song %d: %d", i+1, w.Code)
		}
	}
	if w := call(h, "POST", "/api/playlist", "1.1.1.1", `{"trackId":"`+id22(99)+`"}`); w.Code != 429 {
		t.Fatalf("sixth: %d", w.Code)
	}
	now = now.Add(time.Hour + time.Second)
	if w := call(h, "POST", "/api/playlist", "1.1.1.1", `{"trackId":"`+id22(99)+`"}`); w.Code != 201 {
		t.Fatalf("after an hour: %d", w.Code)
	}
}

func TestRateLimitPausesSpotifyCalls(t *testing.T) {
	src := &fakeTracks{err: &RateLimitError{RetryAfter: 10 * time.Minute}}
	h := playlistRouter(NewPlaylist(&memSongs{}, src, "pl"))
	if w := search(h, "1.1.1.1", "aa"); w.Code != 503 {
		t.Fatalf("status %d", w.Code)
	}
	src.err = nil
	if w := search(h, "1.1.1.1", "bb"); w.Code != 503 || src.searches != 1 {
		t.Fatalf("status %d after %d searches", w.Code, src.searches)
	}
}

func TestOfflineWithoutDatabaseOrPlaylist(t *testing.T) {
	for _, p := range []*Playlist{NewPlaylist(nil, &fakeTracks{}, "pl"), NewPlaylist(&memSongs{}, &fakeTracks{}, "")} {
		if w := call(playlistRouter(p), "GET", "/api/playlist", "1.1.1.1", ""); w.Code != 503 {
			t.Fatalf("status %d", w.Code)
		}
	}
}

func TestSyncSendsNewSongsInOneBatch(t *testing.T) {
	src, store := &fakeTracks{}, &memSongs{}
	p := NewPlaylist(store, src, "pl")
	h := playlistRouter(p)
	for i := range 3 {
		call(h, "POST", "/api/playlist", fmt.Sprint(i), `{"trackId":"`+id22(i)+`"}`)
	}
	p.sync(context.Background())
	if len(src.added) != 1 || len(src.added[0]) != 3 || src.added[0][0] != id22(0) {
		t.Fatalf("added %v", src.added)
	}
	p.sync(context.Background())
	if len(src.added) != 1 {
		t.Fatal("synced songs were sent again")
	}
}

func TestSyncKeepsSongsWhenSpotifyFails(t *testing.T) {
	src, store := &fakeTracks{}, &memSongs{}
	p := NewPlaylist(store, src, "pl")
	call(playlistRouter(p), "POST", "/api/playlist", "1", `{"trackId":"`+id22(1)+`"}`)
	src.err = fmt.Errorf("boom")
	p.sync(context.Background())
	src.err = nil
	p.sync(context.Background())
	if len(src.added) != 1 {
		t.Fatalf("added %v", src.added)
	}
}

func TestSpotifyPlaylistRequests(t *testing.T) {
	var got struct{ URIs []string }
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/token", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("POST /playlists/pl/items", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(201)
		fmt.Fprint(w, `{"snapshot_id":"x"}`)
	})
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("market") { // from_token needs user-read-private, which the token lacks
			http.Error(w, "Insufficient client scope", 403)
			return
		}
		if r.URL.Query().Get("type") != "track" || r.URL.Query().Get("limit") != "6" {
			http.Error(w, "bad query", 400)
			return
		}
		fmt.Fprint(w, `{"tracks":{"items":[{"id":"`+id22(5)+`",`+trackJSON[1:]+`]}}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := NewSpotify("id", "secret", "refresh")
	s.tokenURL, s.apiURL = srv.URL+"/api/token", srv.URL

	songs, err := s.SearchTracks(context.Background(), "song", 6)
	if err != nil || len(songs) != 1 || songs[0].TrackID != id22(5) || songs[0].Artist != "A, B" || songs[0].Cover != "https://img/300" {
		t.Fatalf("search %+v %v", songs, err)
	}
	if err := s.AddToPlaylist(context.Background(), "pl", []string{id22(5)}); err != nil {
		t.Fatal(err)
	}
	if len(got.URIs) != 1 || got.URIs[0] != "spotify:track:"+id22(5) {
		t.Fatalf("sent %v", got.URIs)
	}
}
