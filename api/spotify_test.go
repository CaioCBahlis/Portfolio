package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeSpotify serves canned bodies by path. An empty body means 204 No Content.
func fakeSpotify(t *testing.T, bodies map[string]string) (*Spotify, *int) {
	t.Helper()
	tokenCalls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/token", func(w http.ResponseWriter, r *http.Request) {
		tokenCalls++
		id, secret, _ := r.BasicAuth()
		if id != "id" || secret != "secret" || r.FormValue("refresh_token") != "refresh" || r.FormValue("grant_type") != "refresh_token" {
			http.Error(w, "bad credentials", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	for path, body := range bodies {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok" {
				http.Error(w, "no token", http.StatusUnauthorized)
				return
			}
			if body == "" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			fmt.Fprint(w, body)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s := NewSpotify("id", "secret", "refresh")
	s.tokenURL, s.apiURL = srv.URL+"/api/token", srv.URL
	return s, &tokenCalls
}

const trackJSON = `{"name":"Song","artists":[{"name":"A"},{"name":"B"}],
	"external_urls":{"spotify":"https://open.spotify.com/track/1"},
	"album":{"id":"x","name":"Album","album_type":"album","artists":[{"name":"A"}],
		"external_urls":{"spotify":"https://open.spotify.com/album/x"},
		"images":[{"url":"https://img/640","width":640},{"url":"https://img/300","width":300},{"url":"https://img/64","width":64}]}}`

func TestNowPlayingReturnsCurrentTrack(t *testing.T) {
	s, _ := fakeSpotify(t, map[string]string{
		"/me/player/currently-playing": `{"is_playing":true,"item":` + trackJSON + `}`,
	})
	got, err := s.NowPlaying(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := NowPlaying{Title: "Song", Artist: "A, B", URL: "https://open.spotify.com/track/1", Cover: "https://img/300", Playing: true}
	if got == nil || *got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestNowPlayingFallsBackToLastPlayed(t *testing.T) {
	for name, current := range map[string]string{
		"nothing on": "",
		"paused":     `{"is_playing":false,"item":` + trackJSON + `}`,
		"podcast":    `{"is_playing":true,"currently_playing_type":"episode","item":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := fakeSpotify(t, map[string]string{
				"/me/player/currently-playing": current,
				"/me/player/recently-played":   `{"items":[{"played_at":"2026-12-18T10:00:00.5Z","track":` + trackJSON + `}]}`,
			})
			got, err := s.NowPlaying(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || got.Playing || got.Title != "Song" || got.PlayedAt != "2026-12-18T10:00:00.5Z" {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestNowPlayingWithNoHistoryIsNil(t *testing.T) {
	s, _ := fakeSpotify(t, map[string]string{
		"/me/player/currently-playing": "",
		"/me/player/recently-played":   `{"items":[]}`,
	})
	got, err := s.NowPlaying(context.Background())
	if err != nil || got != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func topTrack(id, kind string) string {
	return fmt.Sprintf(`{"name":"t","album":{"id":%q,"name":%q,"album_type":%q,"artists":[{"name":"X"}],"external_urls":{"spotify":"u/%s"}}}`, id, id, kind, id)
}

func TestTopAlbumsRanksByTrackCountThenPosition(t *testing.T) {
	s, _ := fakeSpotify(t, map[string]string{
		"/me/top/tracks": `{"items":[` +
			topTrack("hit-single", "single") + `,` + topTrack("one", "album") + `,` + topTrack("two", "album") + `,` +
			topTrack("three", "album") + `,` + topTrack("two", "album") + `,` + topTrack("four", "album") + `]}`,
	})
	got, err := s.TopAlbums(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range got {
		names = append(names, a.Title)
	}
	if fmt.Sprint(names) != "[two one three]" {
		t.Fatalf("got %v", names)
	}
	if got[0].Artist != "X" || got[0].URL != "u/two" {
		t.Fatalf("got %+v", got[0])
	}
}

func TestTopAlbumsFillsWithSinglesWhenShort(t *testing.T) {
	s, _ := fakeSpotify(t, map[string]string{
		"/me/top/tracks": `{"items":[` + topTrack("single", "single") + `,` + topTrack("album", "album") + `]}`,
	})
	got, err := s.TopAlbums(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title != "album" || got[1].Title != "single" {
		t.Fatalf("got %+v", got)
	}
}

func TestAccessTokenIsReusedUntilItExpires(t *testing.T) {
	s, calls := fakeSpotify(t, map[string]string{"/me/top/tracks": `{"items":[]}`})
	now := time.Now()
	s.now = func() time.Time { return now }
	for range 2 {
		if _, err := s.TopAlbums(context.Background(), 3); err != nil {
			t.Fatal(err)
		}
	}
	if *calls != 1 {
		t.Fatalf("token calls = %d, want 1", *calls)
	}
	now = now.Add(time.Hour)
	if _, err := s.TopAlbums(context.Background(), 3); err != nil {
		t.Fatal(err)
	}
	if *calls != 2 {
		t.Fatalf("token calls after expiry = %d, want 2", *calls)
	}
}

func TestRateLimitCarriesRetryAfter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	s := NewSpotify("id", "secret", "refresh")
	s.tokenURL, s.apiURL = srv.URL, srv.URL
	_, err := s.NowPlaying(context.Background())
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter != 2*time.Minute {
		t.Fatalf("got %v", err)
	}
}

func TestExpiredRefreshTokenIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Refresh token expired"}`)
	}))
	defer srv.Close()
	s := NewSpotify("id", "secret", "refresh")
	s.tokenURL = srv.URL
	if _, err := s.NowPlaying(context.Background()); !errors.Is(err, ErrReauthorize) {
		t.Fatalf("got %v", err)
	}
}

func TestHistoryIsNotAskedForOnEveryPoll(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"tok","expires_in":36000}`)
		case "/me/player/currently-playing":
			w.WriteHeader(http.StatusNoContent)
		default:
			hits++
			fmt.Fprint(w, `{"items":[{"played_at":"2026-12-18T10:00:00Z","track":`+trackJSON+`}]}`)
		}
	}))
	defer srv.Close()
	s := NewSpotify("id", "secret", "refresh")
	s.tokenURL, s.apiURL = srv.URL+"/token", srv.URL
	now := time.Now()
	s.now = func() time.Time { return now }
	for range 5 {
		if np, err := s.NowPlaying(context.Background()); err != nil || np.Title != "Song" {
			t.Fatalf("%+v %v", np, err)
		}
		now = now.Add(30 * time.Second)
	}
	if hits != 1 {
		t.Fatalf("asked for history %d times, want 1", hits)
	}
	now = now.Add(10 * time.Minute)
	s.NowPlaying(context.Background())
	if hits != 2 {
		t.Fatalf("after a long gap: %d, want 2", hits)
	}
}
