package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// newRouter serves the API under /api and, when staticDir is set, the Astro
// build everywhere else.
//
// Pages and media (optional) serve the content managed from the admin page
// and take priority over the static files.
func newRouter(music *MusicCache, guestbook *Guestbook, playlist *Playlist, staticDir string, content ...*Content) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer, middleware.GetHead)

	r.Get("/api/music/stream", music.stream) // long-lived, so no timeout
	r.Route("/api", func(r chi.Router) {
		r.Use(middleware.Timeout(15 * time.Second))
		r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		})
		r.Get("/music", func(w http.ResponseWriter, _ *http.Request) {
			music.poke()
			m, ok := music.Get()
			if !ok {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "music is not available yet"})
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=15")
			writeJSON(w, http.StatusOK, m)
		})
		r.Get("/guestbook", guestbook.list)
		r.Post("/guestbook", guestbook.post)
		r.Get("/playlist", playlist.list)
		r.Get("/playlist/search", playlist.search)
		r.Post("/playlist", playlist.add)
	})

	if len(content) > 0 && content[0] != nil {
		c := content[0]
		r.Handle("/media/*", c.Media.Handler())
		r.Get("/rss.xml", c.Pages.RSS)
		r.Get("/sitemap-posts.xml", c.Pages.SitemapPosts)
		r.Get("/blog", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/blog/", http.StatusMovedPermanently)
		})
		r.Get("/blog/", c.Pages.BlogIndex)
		r.Get("/blog/{slug}/", c.Pages.BlogPost)
		r.Get("/photos", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/photos/", http.StatusMovedPermanently)
		})
		r.Get("/photos/", c.Pages.Gallery)
		r.Get("/", c.Pages.Home)
		r.Get("/shell/*", http.NotFound) // build scaffolding, not pages
	}
	if staticDir != "" {
		r.Get("/*", static(staticDir))
	}
	return r
}

// static lets browsers keep Astro's hashed assets forever and revalidate the rest.
func static(dir string) http.HandlerFunc {
	files := http.FileServer(http.Dir(dir))
	return func(w http.ResponseWriter, r *http.Request) {
		cache := "no-cache"
		if strings.HasPrefix(r.URL.Path, "/_astro/") {
			if _, err := os.Stat(filepath.Join(dir, filepath.Clean(r.URL.Path))); err == nil {
				cache = "public, max-age=31536000, immutable"
			}
		}
		w.Header().Set("Cache-Control", cache)
		files.ServeHTTP(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

// Content is what the admin page manages: live pages plus the image files.
type Content struct {
	Pages *Pages
	Media *Media
}
