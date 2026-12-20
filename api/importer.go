package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// importContent copies the photos and posts that were baked into the site
// build (src/pages/shell/*.json) into the database. It only fills a table
// that is empty, so pressing it twice never duplicates anything.
func (a *Admin) importContent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	result := map[string]int{"photos": 0, "posts": 0}

	existing, err := a.store.ListPhotos(ctx)
	if err != nil {
		adminError(w, r, err)
		return
	}
	if len(existing) == 0 {
		var photos []struct {
			Src, Alt, Caption, Desc, Note string
			Tilt                          float64
		}
		if readBuildJSON(a.staticDir, "photos.json", &photos) {
			// New photos go to the front, so add the last one first.
			for i := len(photos) - 1; i >= 0; i-- {
				p := photos[i]
				data, err := os.ReadFile(filepath.Join(a.staticDir, filepath.Clean("/"+p.Src)))
				if err != nil {
					continue
				}
				id, err := a.media.Save(ctx, data)
				if err != nil {
					continue
				}
				if _, err := a.store.AddPhoto(ctx, Photo{File: id, Caption: p.Caption, Alt: p.Alt, Desc: p.Desc, Note: p.Note, Tilt: p.Tilt}); err != nil {
					a.media.Remove(id)
					adminError(w, r, err)
					return
				}
				result["photos"]++
			}
		}
	}

	posts, err := a.store.ListPosts(ctx, true, 1)
	if err != nil {
		adminError(w, r, err)
		return
	}
	if len(posts) == 0 {
		var in []struct {
			Slug, Title, Summary, Markdown string
			Date                           time.Time
			Draft                          bool
		}
		if readBuildJSON(a.staticDir, "posts.json", &in) {
			for _, p := range in {
				html, err := renderMarkdown(p.Markdown)
				if err != nil {
					continue
				}
				status := "published"
				if p.Draft {
					status = "draft"
				}
				date := p.Date
				_, err = a.store.SavePost(ctx, Post{Slug: slugify(p.Slug), Title: p.Title, Summary: p.Summary, Markdown: p.Markdown, HTML: html, Status: status, PublishedAt: &date})
				if err != nil {
					adminError(w, r, err)
					return
				}
				result["posts"]++
			}
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func readBuildJSON(staticDir, name string, v any) bool {
	b, err := os.ReadFile(filepath.Join(staticDir, "shell", name))
	return err == nil && json.Unmarshal(b, v) == nil
}
