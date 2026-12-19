package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrReauthorize means Spotify rejected the refresh token. Spotify expires them
// after six months, and only logging in again gets a new one.
var ErrReauthorize = errors.New("spotify refresh token expired or revoked: authorize again and update SPOTIFY_REFRESH_TOKEN")

const historyFor = 5 * time.Minute

// RateLimitError is a 429 from Spotify.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("spotify rate limit, retry after %s", e.RetryAfter)
}

type NowPlaying struct {
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	URL      string `json:"url"`
	Cover    string `json:"cover"`
	Playing  bool   `json:"playing"`
	PlayedAt string `json:"playedAt,omitempty"` // RFC 3339, only when not playing

	remaining time.Duration // until the current song ends
}

type Album struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	URL    string `json:"url"`
	Cover  string `json:"cover"`
}

// Spotify is a small client for the account that owns the refresh token. The
// music poller and the playlist share it, so every public method holds mu.
type Spotify struct {
	mu sync.Mutex

	clientID, clientSecret, refreshToken string
	tokenURL, apiURL                     string
	http                                 *http.Client
	now                                  func() time.Time

	accessToken string
	expires     time.Time

	lastPlayed   *NowPlaying // cached, nil once something plays
	lastPlayedAt time.Time   // when it was fetched
}

func NewSpotify(clientID, clientSecret, refreshToken string) *Spotify {
	return &Spotify{
		clientID:     clientID,
		clientSecret: clientSecret,
		refreshToken: refreshToken,
		tokenURL:     "https://accounts.spotify.com/api/token",
		apiURL:       "https://api.spotify.com/v1",
		http:         &http.Client{Timeout: 10 * time.Second},
		now:          time.Now,
	}
}

type link struct {
	Spotify string `json:"spotify"`
}

type artist struct {
	Name string `json:"name"`
}

type album struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"album_type"`
	Artists []artist `json:"artists"`
	Link    link     `json:"external_urls"`
	Images  []struct {
		URL   string `json:"url"`
		Width int    `json:"width"`
	} `json:"images"`
}

type track struct {
	ID       string   `json:"id"`
	URI      string   `json:"uri"`
	Name     string   `json:"name"`
	Artists  []artist `json:"artists"`
	Link     link     `json:"external_urls"`
	Album    album    `json:"album"`
	Duration int      `json:"duration_ms"`
}

func names(artists []artist) string {
	out := make([]string, len(artists))
	for i, a := range artists {
		out[i] = a.Name
	}
	return strings.Join(out, ", ")
}

// cover picks the smallest image that is still sharp at the size the site uses.
// Spotify lists images widest first.
func (a album) cover() string {
	best := ""
	for _, img := range a.Images {
		if best == "" || img.Width >= 200 {
			best = img.URL
		}
	}
	return best
}

func (t track) nowPlaying() *NowPlaying {
	return &NowPlaying{Title: t.Name, Artist: names(t.Artists), URL: t.Link.Spotify, Cover: t.Album.cover()}
}

// NowPlaying returns the current track, or the last one played when nothing is
// on. It returns nil when the account has no history.
func (s *Spotify) NowPlaying(ctx context.Context) (*NowPlaying, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var current struct {
		IsPlaying bool   `json:"is_playing"`
		Progress  int    `json:"progress_ms"`
		Item      *track `json:"item"`
	}
	if err := s.get(ctx, "/me/player/currently-playing", &current); err != nil {
		return nil, err
	}
	if current.IsPlaying && current.Item != nil {
		np := current.Item.nowPlaying()
		np.Playing = true
		np.remaining = time.Duration(current.Item.Duration-current.Progress) * time.Millisecond
		s.lastPlayed = nil
		return np, nil
	}
	// While nothing plays the history rarely changes, so do not ask every time.
	if s.lastPlayed != nil && s.now().Sub(s.lastPlayedAt) < historyFor {
		return s.lastPlayed, nil
	}

	var recent struct {
		Items []struct {
			PlayedAt string `json:"played_at"`
			Track    track  `json:"track"`
		} `json:"items"`
	}
	if err := s.get(ctx, "/me/player/recently-played?limit=1", &recent); err != nil {
		return nil, err
	}
	if len(recent.Items) == 0 {
		return nil, nil
	}
	np := recent.Items[0].Track.nowPlaying()
	np.PlayedAt = recent.Items[0].PlayedAt
	s.lastPlayed, s.lastPlayedAt = np, s.now()
	return np, nil
}

// TopAlbums ranks albums by how many of the top 50 tracks of the last four weeks
// they hold (Spotify has no top-albums endpoint). Ties go to the album with the
// higher placed track. Singles only fill in when there are too few albums.
func (s *Spotify) TopAlbums(ctx context.Context, n int) ([]Album, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var top struct {
		Items []track `json:"items"`
	}
	if err := s.get(ctx, "/me/top/tracks?time_range=short_term&limit=50", &top); err != nil {
		return nil, err
	}

	counts := map[string]int{}
	var found []album // in order of first appearance
	for _, t := range top.Items {
		if counts[t.Album.ID] == 0 {
			found = append(found, t.Album)
		}
		counts[t.Album.ID]++
	}
	single := func(a album) int {
		if a.Type == "single" {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(found, func(a, b album) int {
		return cmp.Or(cmp.Compare(single(a), single(b)), cmp.Compare(counts[b.ID], counts[a.ID]))
	})

	out := []Album{}
	for _, a := range found[:min(n, len(found))] {
		out = append(out, Album{Title: a.Name, Artist: names(a.Artists), URL: a.Link.Spotify, Cover: a.cover()})
	}
	return out, nil
}

func (t track) song() Song {
	return Song{TrackID: t.ID, Title: t.Name, Artist: names(t.Artists), URL: t.Link.Spotify, Cover: t.Album.cover()}
}

// SearchTracks returns up to n tracks for a query, in Spotify's order.
func (s *Spotify) SearchTracks(ctx context.Context, query string, n int) ([]Song, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found struct {
		Tracks struct {
			Items []track `json:"items"`
		} `json:"tracks"`
	}
	q := url.Values{"q": {query}, "type": {"track"}, "limit": {strconv.Itoa(n)}, "market": {"from_token"}}
	if err := s.get(ctx, "/search?"+q.Encode(), &found); err != nil {
		return nil, err
	}
	out := []Song{}
	for _, t := range found.Tracks.Items {
		if t.ID != "" {
			out = append(out, t.song())
		}
	}
	return out, nil
}

// Track looks up one track by its Spotify ID.
func (s *Spotify) Track(ctx context.Context, id string) (Song, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t track
	if err := s.get(ctx, "/tracks/"+url.PathEscape(id), &t); err != nil {
		return Song{}, err
	}
	if t.ID == "" {
		return Song{}, errors.New("spotify returned a track with no ID")
	}
	return t.song(), nil
}

// AddToPlaylist appends tracks, by ID, to the end of a playlist. Spotify takes
// at most 100 a request.
func (s *Spotify) AddToPlaylist(ctx context.Context, playlistID string, trackIDs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	uris := make([]string, len(trackIDs))
	for i, id := range trackIDs {
		uris[i] = "spotify:track:" + id
	}
	body, err := json.Marshal(map[string][]string{"uris": uris})
	if err != nil {
		return err
	}
	var snapshot struct{}
	return s.send(ctx, http.MethodPost, "/playlists/"+url.PathEscape(playlistID)+"/items", body, &snapshot)
}

// get decodes an API response into out, leaving it untouched on 204 No Content.
func (s *Spotify) get(ctx context.Context, path string, out any) error {
	return s.send(ctx, http.MethodGet, path, nil, out)
}

// send makes one API request with a JSON body, if any, and decodes the answer.
func (s *Spotify) send(ctx context.Context, method, path string, body []byte, out any) error {
	if err := s.authorize(ctx); err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.apiURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.accessToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusCreated:
		return json.NewDecoder(res.Body).Decode(out)
	case http.StatusNoContent:
		return nil
	case http.StatusUnauthorized:
		s.accessToken = "" // get a new one next time
	}
	return responseError(res)
}

// authorize makes sure there is an access token with at least a minute left.
func (s *Spotify) authorize(ctx context.Context) error {
	if s.accessToken != "" && s.now().Add(time.Minute).Before(s.expires) {
		return nil
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.refreshToken}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(s.clientID, s.clientSecret)
	res, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return responseError(res)
	}
	var token struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.NewDecoder(res.Body).Decode(&token); err != nil {
		return err
	}
	s.accessToken = token.AccessToken
	s.expires = s.now().Add(time.Duration(token.ExpiresIn) * time.Second)
	if token.RefreshToken != "" {
		s.refreshToken = token.RefreshToken
	}
	return nil
}

func responseError(res *http.Response) error {
	if res.StatusCode == http.StatusTooManyRequests {
		secs, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return &RateLimitError{RetryAfter: time.Duration(secs) * time.Second}
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
	if strings.Contains(string(body), "invalid_grant") {
		return ErrReauthorize
	}
	return fmt.Errorf("spotify %s: %s: %s", res.Request.URL.Path, res.Status, body)
}
