package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Pages serves the photo wall and the blog straight from the database, so
// publishing never needs a rebuild. The Astro build leaves @@TOKEN@@ markers
// in the HTML it renders (see src/pages/_shell and the Photos and Blog
// components); this fills them in. That keeps all markup and scoped styles in
// Astro and all data in Postgres.
//
//	@@NAME@@               replaced by a value (HTML-escaped unless noted)
//	@@IF:NAME@@ … @@/IF:NAME@@   kept only when NAME is non-empty
//	@@LIST@@ … @@/LIST@@   one copy per item, each filled with that item's values
type Pages struct {
	dir   string // the Astro build
	store contentStore
	site  string // SITE_URL, for absolute links in RSS and the sitemap
}

func NewPages(dir string, store contentStore, site string) *Pages {
	return &Pages{dir: dir, store: store, site: strings.TrimRight(site, "/")}
}

var tokenRE = regexp.MustCompile(`@@([A-Z0-9_]+)@@`)

// cut splits s around the first @@name@@ … @@/name@@ region.
func cut(s, name string) (before, inner, after string, ok bool) {
	start, end := "@@"+name+"@@", "@@/"+name+"@@"
	i := strings.Index(s, start)
	if i < 0 {
		return s, "", "", false
	}
	j := strings.Index(s[i+len(start):], end)
	if j < 0 {
		return s, "", "", false
	}
	j += i + len(start)
	return s[:i], s[i+len(start) : j], s[j+len(end):], true
}

func fill(tpl string, vals map[string]string) string {
	for k := range vals {
		for {
			b, in, a, ok := cut(tpl, "IF:"+k)
			if !ok {
				break
			}
			if vals[k] != "" {
				tpl = b + in + a
			} else {
				tpl = b + a
			}
		}
	}
	// One pass, so text inside a value is never read as a token.
	return tokenRE.ReplaceAllStringFunc(tpl, func(m string) string { return vals[m[2:len(m)-2]] })
}

func renderPage(tpl string, vals map[string]string, lists map[string][]map[string]string) string {
	inner := map[string]string{}
	for name := range lists {
		if b, in, a, ok := cut(tpl, name); ok {
			inner[name] = in
			tpl = b + "\x00" + name + "\x00" + a
		}
	}
	out := fill(tpl, vals)
	for name, items := range lists {
		var sb strings.Builder
		for _, it := range items {
			sb.WriteString(fill(inner[name], it))
		}
		out = strings.Replace(out, "\x00"+name+"\x00", sb.String(), 1)
	}
	return out
}

func esc(s string) string { return html.EscapeString(s) }

func b2s(b bool) string {
	if b {
		return "1"
	}
	return ""
}

func postDate(t *time.Time, fallback time.Time) time.Time {
	if t != nil {
		return *t
	}
	return fallback
}

func displayDate(t time.Time) string { return strings.ToUpper(t.UTC().Format("Jan 02, 2006")) }

func postCard(p Post) map[string]string {
	cover := `<span>Post photo</span>`
	if p.Cover != "" {
		cover = `<img src="` + esc(p.CoverThumb) + `" alt="" loading="lazy">`
	}
	return map[string]string{
		"HREF": "/blog/" + esc(p.Slug) + "/", "TITLE": esc(p.Title), "COVER": cover,
		"DATE": displayDate(postDate(p.PublishedAt, p.UpdatedAt)),
	}
}

var tapes = []int{6, -4, 3, -6}

func photoItems(photos []Photo) []map[string]string {
	items := make([]map[string]string, len(photos))
	for i, p := range photos {
		items[i] = map[string]string{
			"ID": strconv.FormatInt(p.ID, 10), "THUMB": esc(p.Thumb), "SRC": esc(p.Src),
			"ALT": esc(cmpOr(p.Alt, p.Caption)), "CAPTION": esc(p.Caption), "DESC": esc(p.Desc), "NOTE": esc(p.Note),
			"TILT": strconv.FormatFloat(p.Tilt, 'f', -1, 64), "TAPE": strconv.Itoa(tapes[i%len(tapes)]),
		}
	}
	return items
}

const homePhotos = 12

func (p *Pages) shell(w http.ResponseWriter, r *http.Request, rel string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(p.dir, filepath.FromSlash(rel)))
	if err != nil {
		http.NotFound(w, r)
		return "", false
	}
	return string(b), true
}

func (p *Pages) send(w http.ResponseWriter, page string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write([]byte(page))
}

func (p *Pages) fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("page failed", "path", r.URL.Path, "err", err)
	http.Error(w, "the site is having trouble, try again in a moment", http.StatusServiceUnavailable)
}

func (p *Pages) photos(ctx context.Context) ([]Photo, error) {
	if p.store == nil {
		return nil, nil
	}
	return p.store.ListPhotos(ctx)
}

func (p *Pages) posts(ctx context.Context, limit int) ([]Post, error) {
	if p.store == nil {
		return nil, nil
	}
	return p.store.ListPosts(ctx, false, limit)
}

func cards(posts []Post) []map[string]string {
	out := make([]map[string]string, len(posts))
	for i, post := range posts {
		out[i] = postCard(post)
	}
	return out
}

func (p *Pages) Home(w http.ResponseWriter, r *http.Request) {
	tpl, ok := p.shell(w, r, "index.html")
	if !ok {
		return
	}
	photos, err := p.photos(r.Context())
	if err != nil {
		p.fail(w, r, err)
		return
	}
	posts, err := p.posts(r.Context(), 3)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	shown := photos[:min(len(photos), homePhotos)]
	items := photoItems(shown)
	p.send(w, renderPage(tpl, map[string]string{
		"COUNT": strconv.Itoa(len(photos)), "HASPHOTOS": b2s(len(photos) > 0), "HASPOSTS": b2s(len(posts) > 0), "NOPOSTS": b2s(len(posts) == 0),
	}, map[string][]map[string]string{"PHOTOS": items, "DIALOGS": items, "POSTS": cards(posts)}))
}

func (p *Pages) Gallery(w http.ResponseWriter, r *http.Request) {
	tpl, ok := p.shell(w, r, "photos/index.html")
	if !ok {
		return
	}
	photos, err := p.photos(r.Context())
	if err != nil {
		p.fail(w, r, err)
		return
	}
	items := photoItems(photos)
	p.send(w, renderPage(tpl, map[string]string{"COUNT": strconv.Itoa(len(photos)), "HASPHOTOS": b2s(len(photos) > 0)},
		map[string][]map[string]string{"PHOTOS": items, "DIALOGS": items}))
}

func (p *Pages) BlogIndex(w http.ResponseWriter, r *http.Request) {
	tpl, ok := p.shell(w, r, "blog/index.html")
	if !ok {
		return
	}
	posts, err := p.posts(r.Context(), 500)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.send(w, renderPage(tpl, map[string]string{"HASPOSTS": b2s(len(posts) > 0), "NOPOSTS": b2s(len(posts) == 0)},
		map[string][]map[string]string{"POSTS": cards(posts)}))
}

func (p *Pages) BlogPost(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if p.store == nil {
		http.NotFound(w, r)
		return
	}
	post, err := p.store.PostBySlug(r.Context(), slug, true)
	if err != nil {
		if err == errNotFound {
			p.notFound(w, r)
		} else {
			p.fail(w, r, err)
		}
		return
	}
	tpl, ok := p.shell(w, r, "shell/post/index.html")
	if !ok {
		return
	}
	all, err := p.posts(r.Context(), 500)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	vals := map[string]string{
		"SLUG": esc(post.Slug), "TITLE": esc(post.Title), "DESC": esc(cmpOr(post.Summary, post.Title)), "BODY": post.HTML,
		"DATE": displayDate(postDate(post.PublishedAt, post.UpdatedAt)), "ISODATE": postDate(post.PublishedAt, post.UpdatedAt).UTC().Format(time.RFC3339),
		"MINUTES": strconv.Itoa(readMinutes(post.Markdown)), "OGIMG": "og.png", "HERO": `<span>Header image</span>`,
		"NOOLDER": "1", "NONEWER": "1",
	}
	if post.Cover != "" {
		vals["OGIMG"] = strings.TrimPrefix(post.CoverSrc, "/")
		vals["HERO"] = `<img src="` + esc(post.CoverSrc) + `" alt="" loading="eager">`
	}
	for i, o := range all { // newest first, so the next index is older
		if o.ID != post.ID {
			continue
		}
		if i+1 < len(all) {
			vals["OLDER"], vals["OLDER_SLUG"], vals["OLDER_TITLE"], vals["NOOLDER"] = "1", esc(all[i+1].Slug), esc(all[i+1].Title), ""
		}
		if i > 0 {
			vals["NEWER"], vals["NEWER_SLUG"], vals["NEWER_TITLE"], vals["NONEWER"] = "1", esc(all[i-1].Slug), esc(all[i-1].Title), ""
		}
	}
	p.send(w, renderPage(tpl, vals, nil))
}

func (p *Pages) notFound(w http.ResponseWriter, r *http.Request) {
	if b, err := os.ReadFile(filepath.Join(p.dir, "404.html")); err == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		w.Write(b)
		return
	}
	http.NotFound(w, r)
}

func (p *Pages) base(r *http.Request) string {
	if p.site != "" {
		return p.site
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (p *Pages) RSS(w http.ResponseWriter, r *http.Request) {
	posts, err := p.posts(r.Context(), 50)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	base := p.base(r)
	type item struct {
		Title   string `xml:"title"`
		Link    string `xml:"link"`
		GUID    string `xml:"guid"`
		PubDate string `xml:"pubDate"`
		Desc    string `xml:"description"`
	}
	feed := struct {
		XMLName xml.Name `xml:"rss"`
		Version string   `xml:"version,attr"`
		Title   string   `xml:"channel>title"`
		Link    string   `xml:"channel>link"`
		Desc    string   `xml:"channel>description"`
		Items   []item   `xml:"channel>item"`
	}{Version: "2.0", Title: "Caio's blog", Link: base + "/", Desc: "Notes on what Caio is building."}
	for _, post := range posts {
		link := fmt.Sprintf("%s/blog/%s/", base, post.Slug)
		feed.Items = append(feed.Items, item{post.Title, link, link, postDate(post.PublishedAt, post.UpdatedAt).UTC().Format(time.RFC1123Z), post.Summary})
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write([]byte(xml.Header))
	xml.NewEncoder(w).Encode(feed)
}

// SitemapPosts lists blog pages; the Astro sitemap only knows the static ones.
func (p *Pages) SitemapPosts(w http.ResponseWriter, r *http.Request) {
	posts, err := p.posts(r.Context(), 500)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	base := p.base(r)
	var sb strings.Builder
	sb.WriteString(xml.Header + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	sb.WriteString("<url><loc>" + esc(base+"/blog/") + "</loc></url>\n")
	for _, post := range posts {
		fmt.Fprintf(&sb, "<url><loc>%s</loc><lastmod>%s</lastmod></url>\n", esc(base+"/blog/"+post.Slug+"/"), post.UpdatedAt.UTC().Format("2006-01-02"))
	}
	sb.WriteString("</urlset>\n")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write([]byte(sb.String()))
}
