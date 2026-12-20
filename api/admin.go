package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

//go:embed admin.html
var adminPage []byte

const (
	sessionCookie = "admin_session"
	sessionTTL    = 14 * 24 * time.Hour
	maxMarkdown   = 300 << 10
	maxJSON       = 1 << 20
)

// Admin is the editing side of the site. It is served by its own listener
// (ADMIN_ADDR), which is only reachable over Tailscale, so the public tunnel
// can never see it. The password is a second lock on top of that.
type Admin struct {
	store    contentStore
	media    *Media
	password string
	key      []byte
	now      func() time.Time
	// staticDir is the Astro build, where the one-time import reads from.
	staticDir string

	mu       sync.Mutex
	failures []time.Time
}

func NewAdmin(store contentStore, media *Media, password string) *Admin {
	key := sha256.Sum256([]byte("portfolio-admin-session:" + password))
	return &Admin{store: store, media: media, password: password, key: key[:], now: time.Now}
}

func (a *Admin) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer, middleware.GetHead, noStore)
	r.Get("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		w.Write(adminPage)
	})
	r.Handle("/media/*", a.media.Handler())
	r.Route("/api", func(r chi.Router) {
		r.Use(middleware.Timeout(60 * time.Second))
		r.Post("/login", a.login)
		r.Group(func(r chi.Router) {
			r.Use(a.requireSession)
			r.Get("/me", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) })
			r.Post("/logout", a.logout)
			r.Post("/upload", a.upload)
			r.Get("/photos", a.listPhotos)
			r.Post("/photos", a.addPhoto)
			r.Put("/photos/order", a.reorderPhotos)
			r.Patch("/photos/{id}", a.updatePhoto)
			r.Delete("/photos/{id}", a.deletePhoto)
			r.Get("/posts", a.listPosts)
			r.Post("/posts", a.savePost)
			r.Get("/posts/{id}", a.getPost)
			r.Put("/posts/{id}", a.savePost)
			r.Delete("/posts/{id}", a.deletePost)
			r.Post("/preview", a.preview)
			r.Post("/import", a.importContent)
		})
	})
	return r
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Robots-Tag", "noindex")
		next.ServeHTTP(w, r)
	})
}

// --- sessions: "<expiry unix>.<hmac>" in an HttpOnly, SameSite=Strict cookie ---

func (a *Admin) sign(expiry int64) string {
	msg := strconv.FormatInt(expiry, 10)
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(msg))
	return msg + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *Admin) valid(token string) bool {
	exp, _, ok := strings.Cut(token, ".")
	n, err := strconv.ParseInt(exp, 10, 64)
	if !ok || err != nil || a.now().Unix() > n {
		return false
	}
	return hmac.Equal([]byte(token), []byte(a.sign(n)))
}

func (a *Admin) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || !a.valid(c.Value) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
			return
		}
		// A cross-site form cannot set this header, so it also blocks CSRF.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Requested-With") != "admin" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing X-Requested-With header"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// tooManyFailures allows 5 wrong passwords a minute, for everyone together.
func (a *Admin) tooManyFailures(record bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cut := a.now().Add(-time.Minute)
	kept := a.failures[:0]
	for _, t := range a.failures {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	a.failures = kept
	if record {
		a.failures = append(a.failures, a.now())
	}
	return len(a.failures) >= 5
}

func (a *Admin) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Requested-With") != "admin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing X-Requested-With header"})
		return
	}
	if a.tooManyFailures(false) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many tries, wait a minute"})
		return
	}
	var in struct{ Password string }
	if !readJSON(w, r, &in) {
		return
	}
	// Hash both sides so the comparison time does not depend on the length.
	got, want := sha256.Sum256([]byte(in.Password)), sha256.Sum256([]byte(a.password))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		a.tooManyFailures(true)
		slog.Warn("admin login failed")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "wrong password"})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: a.sign(a.now().Add(sessionTTL).Unix()), Path: "/",
		MaxAge: int(sessionTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *Admin) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- helpers ---

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSON+maxMarkdown)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that request was not valid JSON"})
		return false
	}
	return true
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func adminError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, errSlugTaken):
		fail(w, http.StatusConflict, err.Error())
	default:
		slog.Error("admin request failed", "path", r.URL.Path, "err", err)
		fail(w, http.StatusInternalServerError, "something went wrong, check the server log")
	}
}

func idParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, true
}

// uploaded reads the "image" part of a multipart request and stores it.
func (a *Admin) uploaded(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "that upload is too large (25 MB at most)")
		return "", false
	}
	f, _, err := r.FormFile("image")
	if err != nil {
		fail(w, http.StatusBadRequest, "attach the image as the \"image\" field")
		return "", false
	}
	defer f.Close()
	data := make([]byte, 0, 1<<20)
	buf := make([]byte, 64<<10)
	for {
		n, err := f.Read(buf)
		data = append(data, buf[:n]...)
		if err != nil {
			break
		}
	}
	id, err := a.media.Save(r.Context(), data)
	switch {
	case errors.Is(err, errUnsupported), errors.Is(err, errTooLarge):
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return "", false
	case err != nil:
		adminError(w, r, err)
		return "", false
	}
	return id, true
}

func (a *Admin) upload(w http.ResponseWriter, r *http.Request) {
	id, ok := a.uploaded(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"file": id, "src": mediaURL(id, 2000), "thumb": mediaURL(id, 600)})
}

// --- photos ---

func cleanPhoto(p *Photo) string {
	p.Caption, p.Alt, p.Desc, p.Note = strings.TrimSpace(p.Caption), strings.TrimSpace(p.Alt), strings.TrimSpace(p.Desc), strings.TrimSpace(p.Note)
	switch {
	case p.Caption == "":
		return "give the photo a caption"
	case utf8.RuneCountInString(p.Caption) > 80, utf8.RuneCountInString(p.Alt) > 200,
		utf8.RuneCountInString(p.Desc) > 400, utf8.RuneCountInString(p.Note) > 300:
		return "one of the text fields is too long"
	case p.Tilt < -10 || p.Tilt > 10:
		return "tilt must be between -10 and 10 degrees"
	}
	return ""
}

func (a *Admin) listPhotos(w http.ResponseWriter, r *http.Request) {
	photos, err := a.store.ListPhotos(r.Context())
	if err != nil {
		adminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, photos)
}

func (a *Admin) addPhoto(w http.ResponseWriter, r *http.Request) {
	// The text fields come in the same multipart request as the file.
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "that upload is too large (25 MB at most)")
		return
	}
	tilt, _ := strconv.ParseFloat(r.FormValue("tilt"), 64)
	p := Photo{Caption: r.FormValue("caption"), Alt: r.FormValue("alt"), Desc: r.FormValue("desc"), Note: r.FormValue("note"), Tilt: tilt}
	if msg := cleanPhoto(&p); msg != "" {
		fail(w, http.StatusBadRequest, msg)
		return
	}
	id, ok := a.uploaded(w, r)
	if !ok {
		return
	}
	p.File = id
	if p.Alt == "" {
		p.Alt = p.Caption
	}
	saved, err := a.store.AddPhoto(r.Context(), p)
	if err != nil {
		a.media.Remove(id)
		adminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (a *Admin) updatePhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	p := Photo{ID: id}
	if !readJSON(w, r, &p) {
		return
	}
	p.ID = id
	if msg := cleanPhoto(&p); msg != "" {
		fail(w, http.StatusBadRequest, msg)
		return
	}
	if err := a.store.UpdatePhoto(r.Context(), p); err != nil {
		adminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *Admin) deletePhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	file, err := a.store.DeletePhoto(r.Context(), id)
	if err != nil {
		adminError(w, r, err)
		return
	}
	a.media.Remove(file)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *Admin) reorderPhotos(w http.ResponseWriter, r *http.Request) {
	var in struct{ IDs []int64 }
	if !readJSON(w, r, &in) {
		return
	}
	if err := a.store.ReorderPhotos(r.Context(), in.IDs); err != nil {
		adminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- posts ---

func (a *Admin) listPosts(w http.ResponseWriter, r *http.Request) {
	posts, err := a.store.ListPosts(r.Context(), true, 500)
	if err != nil {
		adminError(w, r, err)
		return
	}
	for i := range posts { // the list does not need the bodies
		posts[i].Markdown, posts[i].HTML = "", ""
	}
	writeJSON(w, http.StatusOK, posts)
}

func (a *Admin) getPost(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	p, err := a.store.PostByID(r.Context(), id)
	if err != nil {
		adminError(w, r, err)
		return
	}
	p.HTML = ""
	writeJSON(w, http.StatusOK, p)
}

func (a *Admin) savePost(w http.ResponseWriter, r *http.Request) {
	var p Post
	if r.Method == http.MethodPut {
		id, ok := idParam(w, r)
		if !ok {
			return
		}
		p.ID = id
	}
	in := struct {
		Slug, Title, Summary, Markdown, Cover, Status string
	}{}
	if !readJSON(w, r, &in) {
		return
	}
	p.Title, p.Summary, p.Markdown, p.Cover, p.Status = strings.TrimSpace(in.Title), strings.TrimSpace(in.Summary), in.Markdown, in.Cover, in.Status
	p.Slug = slugify(cmpOr(in.Slug, p.Title))
	if p.Slug == "" {
		// Drafts may be untitled while Caio is still typing.
		p.Slug = "untitled-" + strconv.FormatInt(a.now().Unix(), 36)
	}
	msg := ""
	switch {
	case p.Status != "draft" && p.Status != "published":
		msg = "status must be draft or published"
	case p.Title == "" && p.Status == "published":
		msg = "a published post needs a title"
	case utf8.RuneCountInString(p.Title) > 140, utf8.RuneCountInString(p.Summary) > 300, len(p.Markdown) > maxMarkdown:
		msg = "the title, summary or text is too long"
	case p.Cover != "" && !fileIDRE.MatchString(p.Cover):
		msg = "bad cover image"
	}
	if msg != "" {
		fail(w, http.StatusBadRequest, msg)
		return
	}
	html, err := renderMarkdown(p.Markdown)
	if err != nil {
		adminError(w, r, err)
		return
	}
	p.HTML = html
	saved, err := a.store.SavePost(r.Context(), p)
	if err != nil {
		adminError(w, r, err)
		return
	}
	saved.HTML = ""
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
}

func (a *Admin) deletePost(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	if err := a.store.DeletePost(r.Context(), id); err != nil {
		adminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *Admin) preview(w http.ResponseWriter, r *http.Request) {
	var in struct{ Markdown string }
	if !readJSON(w, r, &in) {
		return
	}
	html, err := renderMarkdown(in.Markdown)
	if err != nil {
		adminError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"html": html})
}

func cmpOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
