package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	_ "golang.org/x/image/webp"
)

const (
	maxUpload    = 25 << 20
	maxPixels    = 80_000_000 // refuse decompression bombs
	fullSize     = "2000x2000>"
	thumbSize    = "600x600>"
	mediaCacheCC = "public, max-age=31536000, immutable"
)

var (
	errUnsupported = errors.New("that file is not a JPEG, PNG, GIF or WebP image")
	errTooLarge    = errors.New("that image is too large")
	mediaFileRE    = regexp.MustCompile(`^[0-9a-f]{16}-(2000|600)\.webp$`)
	fileIDRE       = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

// Media turns uploads into two metadata-free WebP files (full and thumbnail)
// in one directory, using libvips' vipsthumbnail. vipsthumbnail applies the
// EXIF orientation first and strip drops every tag (GPS, camera, and so on).
type Media struct {
	Dir string
	// run is the thumbnailer; tests replace it.
	run func(ctx context.Context, in, out, size string) error
}

func NewMedia(dir string) *Media { return &Media{Dir: dir, run: vipsThumbnail} }

func vipsThumbnail(ctx context.Context, in, out, size string) error {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "vipsthumbnail", in, "--size", size, "-o", out+"[Q=82,strip]")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("vipsthumbnail: %w: %s", err, bytes.TrimSpace(b))
	}
	return nil
}

// Save validates and converts one upload and returns the new file id.
func (m *Media) Save(ctx context.Context, data []byte) (string, error) {
	if len(data) > maxUpload {
		return "", errTooLarge
	}
	switch http.DetectContentType(data) {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
	default:
		return "", errUnsupported
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", errUnsupported
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return "", errTooLarge
	}
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return "", err
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b[:])

	// The temp file has no extension the client chose, so nothing it says matters.
	tmp, err := os.CreateTemp(m.Dir, ".upload-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	full, thumb := m.path(id, 2000), m.path(id, 600)
	if err := m.run(ctx, tmp.Name(), full, fullSize); err != nil {
		os.Remove(full)
		return "", err
	}
	if err := m.run(ctx, tmp.Name(), thumb, thumbSize); err != nil {
		os.Remove(full)
		os.Remove(thumb)
		return "", err
	}
	return id, nil
}

// Remove deletes both sizes of a file id; missing files are fine.
func (m *Media) Remove(id string) {
	if !fileIDRE.MatchString(id) {
		return
	}
	os.Remove(m.path(id, 2000))
	os.Remove(m.path(id, 600))
}

func (m *Media) path(id string, size int) string {
	return filepath.Join(m.Dir, fmt.Sprintf("%s-%d.webp", id, size))
}

// Handler serves /media/<id>-<size>.webp. Names are random, so files never
// change and browsers can keep them forever.
func (m *Media) Handler() http.Handler {
	files := http.FileServer(http.Dir(m.Dir))
	return http.StripPrefix("/media/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !mediaFileRE.MatchString(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", mediaCacheCC)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	}))
}

func mediaURL(id string, size int) string { return fmt.Sprintf("/media/%s-%d.webp", id, size) }
