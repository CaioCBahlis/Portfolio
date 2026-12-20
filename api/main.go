// Command api is the portfolio backend: the JSON API and, in production, the
// static site.
package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		slog.Error("exiting", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var notes noteStore
	var saved musicStore
	var songs songStore
	var content contentStore
	if url := databaseURL(); url == "" {
		slog.Warn("POSTGRES_PASSWORD not set, /api/guestbook will return 503")
	} else {
		db, err := openDB(ctx, url)
		if err != nil {
			return err
		}
		defer db.Close()
		notes, saved, songs, content = pgStore{db}, pgStore{db}, pgStore{db}, pgStore{db}
	}

	id, secret, refresh := os.Getenv("SPOTIFY_CLIENT_ID"), os.Getenv("SPOTIFY_CLIENT_SECRET"), os.Getenv("SPOTIFY_REFRESH_TOKEN")
	spotify := NewSpotify(id, secret, refresh)
	music := NewMusicCache(saved, spotify)
	playlistID := os.Getenv("SPOTIFY_PLAYLIST_ID")
	if id == "" || secret == "" || refresh == "" {
		slog.Warn("SPOTIFY_* not set, /api/music and /api/playlist will return 503")
		playlistID = ""
	} else {
		go music.Run(ctx)
	}
	if playlistID == "" {
		slog.Warn("SPOTIFY_PLAYLIST_ID not set, /api/playlist will return 503")
	}
	playlist := NewPlaylist(songs, spotify, playlistID)
	go playlist.Run(ctx)

	media := NewMedia(cmp.Or(os.Getenv("MEDIA_DIR"), "media"))
	var site *Content
	if content != nil {
		site = &Content{Pages: NewPages(os.Getenv("STATIC_DIR"), content, os.Getenv("SITE_URL")), Media: media}
	}
	var admin *http.Server
	if pw := os.Getenv("ADMIN_PASSWORD"); pw != "" && content != nil {
		a := NewAdmin(content, media, pw)
		a.staticDir = os.Getenv("STATIC_DIR")
		admin = &http.Server{Addr: cmp.Or(os.Getenv("ADMIN_ADDR"), ":8081"), Handler: a.Router(), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := admin.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("admin listener stopped", "err", err)
			}
		}()
		slog.Info("admin listening", "addr", admin.Addr)
	} else {
		slog.Warn("ADMIN_PASSWORD or the database is not set, the admin page is off")
	}

	srv := &http.Server{
		Addr:              ":" + cmp.Or(os.Getenv("PORT"), "8080"),
		Handler:           newRouter(music, NewGuestbook(notes), playlist, os.Getenv("STATIC_DIR"), site),
		ReadHeaderTimeout: 5 * time.Second,
	}
	srv.RegisterOnShutdown(music.Close)
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("listening", "addr", srv.Addr)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if admin != nil {
		admin.Shutdown(shutdown)
	}
	return srv.Shutdown(shutdown)
}
