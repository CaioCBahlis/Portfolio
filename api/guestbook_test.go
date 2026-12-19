package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"  hi \n\t there  ":                 "hi there",
		"<script>alert(1)</script>hello":    "alert(1)hello",
		"<scr<b>ipt>x</scr</b>ipt>":         "x",
		"<\x00script>x":                     "x",
		"<img src=x onerror=alert(1)>hey":   "hey",
		"I <3 you, 2 > 1 & it's \"fine\"":   "I <3 you, 2 > 1 & it's \"fine\"",
		"abc\u202edef\u200b\ufeff":          "abcdef",
		"bad\xffutf8":                       "badutf8",
		"olá 日本 👩\u200d💻":                   "olá 日本 👩\u200d💻",
		"z" + strings.Repeat("\u0301", 20):  "z" + strings.Repeat("\u0301", 3),
		"'; DROP TABLE guestbook_notes; --": "'; DROP TABLE guestbook_notes; --",
	} {
		if got := sanitize(in); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

type memStore struct {
	notes []Note
	err   error
}

func (m *memStore) Add(_ context.Context, n Note) (Note, error) {
	n.ID = int64(len(m.notes) + 1)
	if m.err == nil {
		m.notes = append(m.notes, n)
	}
	return n, m.err
}

func (m *memStore) List(_ context.Context, before int64, limit int) ([]Note, error) {
	out := []Note{}
	for i := len(m.notes) - 1; i >= 0 && len(out) < limit; i-- {
		if before == 0 || m.notes[i].ID < before {
			out = append(out, m.notes[i])
		}
	}
	return out, m.err
}

func guestbookRouter(store noteStore) http.Handler {
	return newRouter(NewMusicCache(nil, &stubSource{}), NewGuestbook(store), NewPlaylist(nil, nil, ""), "")
}

func post(h http.Handler, ip, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/guestbook", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("CF-Connecting-IP", ip)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPostedNoteIsSanitizedAndGoesStraightToTheWall(t *testing.T) {
	store := &memStore{}
	h := guestbookRouter(store)
	w := post(h, "1.1.1.1", `{"name":" <b>Ana</b> ","from":"Tampa\u0000","note":"hello <script>there</script>","sticker":"star"}`)
	if w.Code != 201 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if n := store.notes[0]; n.Name != "Ana" || n.From != "Tampa" || n.Note != "hello there" || n.Sticker != "star" {
		t.Fatalf("stored %+v", n)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/guestbook", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"note":"hello there"`) {
		t.Fatalf("list %d: %s", w.Code, w.Body)
	}
}

func TestInvalidNotesAreRejected(t *testing.T) {
	for name, body := range map[string]string{
		"no name":         `{"note":"hi","sticker":"dot"}`,
		"only markup":     `{"name":"A","note":"<b></b>","sticker":"dot"}`,
		"only joiners":    `{"name":"\u200d","note":"hi","sticker":"dot"}`,
		"too long":        `{"name":"A","note":"` + strings.Repeat("é", 141) + `","sticker":"dot"}`,
		"link":            `{"name":"A","note":"buy at HTTPS://spam.example","sticker":"dot"}`,
		"link in name":    `{"name":"www.spam.example","note":"hi","sticker":"dot"}`,
		"unknown sticker": `{"name":"A","note":"hi","sticker":"x\" onclick="}`,
		"not json":        `hello`,
		"huge":            `{"name":"A","note":"` + strings.Repeat("a", 10_000) + `","sticker":"dot"}`,
	} {
		t.Run(name, func(t *testing.T) {
			store := &memStore{}
			w := post(guestbookRouter(store), "1.1.1.1", body)
			if w.Code < 400 || w.Code >= 500 || len(store.notes) != 0 {
				t.Fatalf("status %d, stored %v", w.Code, store.notes)
			}
		})
	}
}

func TestOnlyJSONPostsAreAccepted(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/guestbook", strings.NewReader(`{"name":"A","note":"hi","sticker":"dot"}`))
	r.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	guestbookRouter(&memStore{}).ServeHTTP(w, r)
	if w.Code != 415 {
		t.Fatalf("status %d", w.Code)
	}
}

func TestThreeNotesPerVisitorPerHour(t *testing.T) {
	g := NewGuestbook(&memStore{})
	now := time.Now()
	g.now = func() time.Time { return now }
	h := newRouter(NewMusicCache(nil, &stubSource{}), g, NewPlaylist(nil, nil, ""), "")
	body := `{"name":"A","note":"hi","sticker":"dot"}`
	post(h, "1.1.1.1", `{"name":""}`) // a rejected note does not count
	for i := range 3 {
		if w := post(h, "1.1.1.1", body); w.Code != 201 {
			t.Fatalf("note %d: %d", i+1, w.Code)
		}
	}
	if w := post(h, "1.1.1.1", body); w.Code != 429 {
		t.Fatalf("fourth: %d", w.Code)
	}
	if w := post(h, "2.2.2.2", body); w.Code != 201 {
		t.Fatalf("other visitor: %d", w.Code)
	}
	now = now.Add(time.Hour + time.Second)
	if w := post(h, "1.1.1.1", body); w.Code != 201 {
		t.Fatalf("an hour later: %d", w.Code)
	}
}

func TestListPagesNewestFirst(t *testing.T) {
	store := &memStore{}
	for i := range 8 {
		store.Add(context.Background(), Note{Name: fmt.Sprint(i + 1)})
	}
	h := guestbookRouter(store)
	page := func(path string) (ids []int64, next int64) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		var body struct {
			Notes []Note
			Next  int64
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, n := range body.Notes {
			ids = append(ids, n.ID)
		}
		return ids, body.Next
	}
	ids, next := page("/api/guestbook")
	if fmt.Sprint(ids) != "[8 7 6 5 4 3]" || next != 3 {
		t.Fatalf("first page %v next %d", ids, next)
	}
	ids, next = page("/api/guestbook?cursor=3")
	if fmt.Sprint(ids) != "[2 1]" || next != 0 {
		t.Fatalf("second page %v next %d", ids, next)
	}
}

func TestDatabaseErrorsAreNotLeaked(t *testing.T) {
	w := post(guestbookRouter(&memStore{err: errors.New("secret detail")}), "1.1.1.1", `{"name":"A","note":"hi","sticker":"dot"}`)
	if w.Code != 500 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestGuestbookWithoutADatabaseIs503(t *testing.T) {
	w := httptest.NewRecorder()
	guestbookRouter(nil).ServeHTTP(w, httptest.NewRequest("GET", "/api/guestbook", nil))
	if w.Code != 503 {
		t.Fatalf("status %d", w.Code)
	}
}

// Runs against a real, disposable database: TEST_DATABASE_URL=... go test
func TestPostgresStore(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	for range 2 { // the second open must not run migrations again
		db, err := openDB(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		s := pgStore{db}
		nasty := `'); DROP TABLE guestbook_notes; --`
		a, err := s.Add(ctx, Note{Name: "A", From: "", Note: nasty, Sticker: "dot"})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := s.Add(ctx, Note{Name: "B", Note: "second", Sticker: "tri"})
		got, err := s.List(ctx, 0, 2)
		if err != nil || len(got) != 2 || got[0].ID != b.ID || got[1].Note != nasty || got[0].CreatedAt.IsZero() {
			t.Fatalf("%+v %v", got, err)
		}
		if got, _ := s.List(ctx, b.ID, 1); len(got) != 1 || got[0].ID != a.ID {
			t.Fatalf("cursor: %+v", got)
		}
		want := musicState{Music: Music{NowPlaying: &NowPlaying{Title: "Song"}}, RetryAt: time.Unix(1e9, 0).UTC()}
		for range 2 { // insert, then update
			if err := s.SaveMusic(ctx, want); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := s.LoadMusic(ctx); err != nil || got.Music.NowPlaying.Title != "Song" || !got.RetryAt.Equal(want.RetryAt) {
			t.Fatalf("music state: %+v %v", got, err)
		}
	}
}
