package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	maxName      = 40
	maxNote      = 140
	maxBody      = 4 << 10
	notesPerPage = 6
	notesPerHour = 3 // per visitor
)

var stickers = []string{"dot", "square", "tri", "star"}

type Note struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	From      string    `json:"from"`
	Note      string    `json:"note"`
	Sticker   string    `json:"sticker"`
	CreatedAt time.Time `json:"createdAt"`
}

type noteStore interface {
	Add(context.Context, Note) (Note, error)
	// List returns notes newest first, older than the before ID unless it is 0.
	List(ctx context.Context, before int64, limit int) ([]Note, error)
}

type pgStore struct{ db *pgxpool.Pool }

func (s pgStore) Add(ctx context.Context, n Note) (Note, error) {
	err := s.db.QueryRow(ctx,
		`INSERT INTO guestbook_notes (name, city, note, sticker) VALUES ($1, $2, $3, $4) RETURNING id, created_at`,
		n.Name, n.From, n.Note, n.Sticker).Scan(&n.ID, &n.CreatedAt)
	return n, err
}

func (s pgStore) List(ctx context.Context, before int64, limit int) ([]Note, error) {
	rows, err := s.db.Query(ctx,
		`SELECT id, name, city, note, sticker, created_at FROM guestbook_notes
		 WHERE $1 = 0 OR id < $1 ORDER BY id DESC LIMIT $2`, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Note])
}

// Guestbook serves the notes. Nobody reviews them, so everything a visitor
// sends goes through sanitize and validate before it is stored.
type Guestbook struct {
	store noteStore // nil when there is no database
	now   func() time.Time

	mu     sync.Mutex
	posted map[string][]time.Time // by visitor IP, in memory only
}

func NewGuestbook(store noteStore) *Guestbook {
	return &Guestbook{store: store, now: time.Now, posted: map[string][]time.Time{}}
}

func (g *Guestbook) list(w http.ResponseWriter, r *http.Request) {
	if g.store == nil {
		writeError(w, http.StatusServiceUnavailable, "The guestbook is offline.")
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
	// One extra row tells whether there is another page.
	notes, err := g.store.List(r.Context(), before, notesPerPage+1)
	if err != nil {
		serverError(w, "list notes", err)
		return
	}
	var next int64
	if len(notes) > notesPerPage {
		notes = notes[:notesPerPage]
		next = notes[notesPerPage-1].ID
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"notes": notes, "next": next})
}

func (g *Guestbook) post(w http.ResponseWriter, r *http.Request) {
	if g.store == nil {
		writeError(w, http.StatusServiceUnavailable, "The guestbook is offline.")
		return
	}
	// Requiring JSON also stops plain HTML forms on other sites from posting.
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Send JSON.")
		return
	}
	var in struct{ Name, From, Note, Sticker string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "That note could not be read.")
		return
	}
	n := Note{Name: sanitize(in.Name), From: sanitize(in.From), Note: sanitize(in.Note), Sticker: in.Sticker}
	if err := validate(n); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if !g.allow(visitorIP(r)) {
		writeError(w, http.StatusTooManyRequests, "That's a lot of notes. Try again in an hour.")
		return
	}
	n, err := g.store.Add(r.Context(), n)
	if err != nil {
		serverError(w, "add note", err)
		return
	}
	writeJSON(w, http.StatusCreated, n)
}

// htmlTag matches things a browser would read as a tag, and not "<3" or "2 < 3".
var (
	htmlTag = regexp.MustCompile(`</?[a-zA-Z!?][^<>]*>`)
	webLink = regexp.MustCompile(`(?i)[a-z]+://|\bwww\.`)
)

const zeroWidthJoiner = '\u200d' // holds emoji such as 👩‍💻 together

// sanitize reduces visitor input to one line of plain text: valid UTF-8 with no
// HTML tags, control or invisible characters, or piles of accents. What is left
// is still untrusted text, so queries use parameters and the page uses textContent.
func sanitize(s string) string {
	marks := 0
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			if marks++; marks > 3 {
				return -1
			}
			return r
		}
		marks = 0
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != zeroWidthJoiner {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))

	// Removing a tag can join the text around it into a new one.
	for {
		clean := htmlTag.ReplaceAllString(s, "")
		if clean == s {
			break
		}
		s = clean
	}
	return strings.Join(strings.Fields(s), " ")
}

func validate(n Note) error {
	blank := func(s string) bool { return strings.Trim(s, string(zeroWidthJoiner)+" ") == "" }
	switch {
	case blank(n.Name):
		return errors.New("Add your name.")
	case blank(n.Note):
		return errors.New("Write a note first.")
	case utf8.RuneCountInString(n.Name) > maxName, utf8.RuneCountInString(n.From) > maxName:
		return errors.New("Keep the name and place under 40 characters.")
	case utf8.RuneCountInString(n.Note) > maxNote:
		return errors.New("Keep the note under 140 characters.")
	case webLink.MatchString(n.Name + " " + n.From + " " + n.Note):
		return errors.New("Links aren't allowed on the wall.")
	case !slices.Contains(stickers, n.Sticker):
		return errors.New("Pick one of the stickers.")
	}
	return nil
}

// allow counts a note against the visitor's hourly limit.
func (g *Guestbook) allow(ip string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	cutoff := g.now().Add(-time.Hour)
	for k, times := range g.posted {
		times = slices.DeleteFunc(times, func(t time.Time) bool { return t.Before(cutoff) })
		if len(times) == 0 {
			delete(g.posted, k)
		} else {
			g.posted[k] = times
		}
	}
	if len(g.posted[ip]) >= notesPerHour {
		return false
	}
	g.posted[ip] = append(g.posted[ip], g.now())
	return true
}

// visitorIP trusts Cloudflare's header, because the app is only reachable
// through the tunnel and nginx.
func visitorIP(r *http.Request) string {
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func serverError(w http.ResponseWriter, doing string, err error) {
	slog.Error(doing, "err", err)
	writeError(w, http.StatusInternalServerError, "Something broke on my side. Try again later.")
}
