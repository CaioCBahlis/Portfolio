package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeContent is an in-memory contentStore.
type fakeContent struct {
	mu     sync.Mutex
	photos []Photo
	posts  []Post
	next   int64
}

func (m *fakeContent) id() int64 { m.next++; return m.next }

func (m *fakeContent) ListPhotos(context.Context) ([]Photo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.photos), nil
}
func (m *fakeContent) AddPhoto(_ context.Context, p Photo) (Photo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.ID = m.id()
	p.fill()
	m.photos = append([]Photo{p}, m.photos...)
	return p, nil
}
func (m *fakeContent) UpdatePhoto(_ context.Context, p Photo) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.photos {
		if m.photos[i].ID == p.ID {
			m.photos[i].Caption = p.Caption
			return nil
		}
	}
	return errNotFound
}
func (m *fakeContent) DeletePhoto(_ context.Context, id int64) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, p := range m.photos {
		if p.ID == id {
			m.photos = slices.Delete(m.photos, i, i+1)
			return p.File, nil
		}
	}
	return "", errNotFound
}
func (m *fakeContent) ReorderPhotos(context.Context, []int64) error { return nil }
func (m *fakeContent) ListPosts(_ context.Context, all bool, limit int) ([]Post, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Post
	for _, p := range m.posts {
		if all || p.Status == "published" {
			out = append([]Post{p}, out...)
		}
	}
	return out, nil
}
func (m *fakeContent) PostBySlug(_ context.Context, slug string, pub bool) (Post, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.posts {
		if p.Slug == slug && (!pub || p.Status == "published") {
			return p, nil
		}
	}
	return Post{}, errNotFound
}
func (m *fakeContent) PostByID(_ context.Context, id int64) (Post, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.posts {
		if p.ID == id {
			return p, nil
		}
	}
	return Post{}, errNotFound
}
func (m *fakeContent) SavePost(_ context.Context, p Post) (Post, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.posts {
		if o.Slug == p.Slug && o.ID != p.ID {
			return Post{}, errSlugTaken
		}
	}
	now := time.Now()
	p.UpdatedAt = now
	if p.Status == "published" && p.PublishedAt == nil {
		p.PublishedAt = &now
	}
	if p.ID == 0 {
		p.ID = m.id()
		m.posts = append(m.posts, p)
		return p, nil
	}
	for i := range m.posts {
		if m.posts[i].ID == p.ID {
			m.posts[i] = p
		}
	}
	return p, nil
}
func (m *fakeContent) DeletePost(context.Context, int64) error { return nil }

type adminEnv struct {
	t      *testing.T
	h      http.Handler
	store  *fakeContent
	media  *Media
	cookie *http.Cookie
}

func newAdminEnv(t *testing.T) *adminEnv {
	store := &fakeContent{}
	media := NewMedia(t.TempDir())
	// Stand-in for libvips so these tests run anywhere; a real one is tested below.
	media.run = func(_ context.Context, in, out, _ string) error {
		b, err := os.ReadFile(in)
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	}
	return &adminEnv{t: t, h: NewAdmin(store, media, "hunter2").Router(), store: store, media: media}
}

func (e *adminEnv) do(method, path string, body []byte, ctype string, csrf bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if csrf {
		req.Header.Set("X-Requested-With", "admin")
	}
	if e.cookie != nil {
		req.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

func (e *adminEnv) json(method, path string, v any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(v)
	return e.do(method, path, b, "application/json", true)
}

func (e *adminEnv) login() {
	w := e.json("POST", "/api/login", map[string]string{"password": "hunter2"})
	if w.Code != 200 {
		e.t.Fatalf("login = %d %s", w.Code, w.Body)
	}
	e.cookie = w.Result().Cookies()[0]
}

func pngBytes() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := 0; x < 40; x++ {
		img.Set(x, 5, color.RGBA{255, 0, 0, 255})
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func multipartBody(t *testing.T, fields map[string]string, file []byte) ([]byte, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if file != nil {
		fw, _ := mw.CreateFormFile("image", "x.png")
		fw.Write(file)
	}
	mw.Close()
	return b.Bytes(), mw.FormDataContentType()
}

func TestAdminRequiresLogin(t *testing.T) {
	e := newAdminEnv(t)
	for _, path := range []string{"/api/photos", "/api/posts", "/api/me"} {
		if w := e.do("GET", path, nil, "", false); w.Code != 401 {
			t.Errorf("GET %s = %d, want 401", path, w.Code)
		}
	}
	if w := e.json("POST", "/api/login", map[string]string{"password": "nope"}); w.Code != 401 {
		t.Errorf("wrong password = %d", w.Code)
	}
	e.login()
	if w := e.do("GET", "/api/me", nil, "", false); w.Code != 200 {
		t.Errorf("me after login = %d", w.Code)
	}
	// No custom header means a cross-site form could have sent it.
	if w := e.do("POST", "/api/preview", []byte(`{}`), "application/json", false); w.Code != 403 {
		t.Errorf("POST without header = %d, want 403", w.Code)
	}
}

func TestLoginRateLimitAndExpiry(t *testing.T) {
	e := newAdminEnv(t)
	for i := 0; i < 5; i++ {
		e.json("POST", "/api/login", map[string]string{"password": "bad"})
	}
	if w := e.json("POST", "/api/login", map[string]string{"password": "hunter2"}); w.Code != 429 {
		t.Errorf("after 5 failures = %d, want 429", w.Code)
	}
	a := NewAdmin(&fakeContent{}, NewMedia(t.TempDir()), "pw")
	tok := a.sign(time.Now().Add(-time.Hour).Unix())
	if a.valid(tok) {
		t.Error("expired token accepted")
	}
	if a.valid(a.sign(time.Now().Add(time.Hour).Unix()) + "x") {
		t.Error("tampered token accepted")
	}
}

func TestPhotoUploadAndDelete(t *testing.T) {
	e := newAdminEnv(t)
	e.login()
	body, ct := multipartBody(t, map[string]string{"caption": "Venice", "tilt": "2"}, pngBytes())
	w := e.do("POST", "/api/photos", body, ct, true)
	if w.Code != 201 {
		t.Fatalf("upload = %d %s", w.Code, w.Body)
	}
	var p Photo
	json.Unmarshal(w.Body.Bytes(), &p)
	if !mediaFileRE.MatchString(strings.TrimPrefix(p.Src, "/media/")) || p.Tilt != 2 {
		t.Errorf("photo = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(e.media.Dir, strings.TrimPrefix(p.Thumb, "/media/"))); err != nil {
		t.Error("thumbnail file missing:", err)
	}
	// Served with a long cache and nothing else from the directory.
	if w := e.do("GET", p.Src, nil, "", false); w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("media = %d %v", w.Code, w.Header())
	}
	if w := e.do("GET", "/media/../etc/passwd", nil, "", false); w.Code == 200 {
		t.Error("path traversal served a file")
	}
	if w := e.do("DELETE", "/api/photos/1", nil, "", true); w.Code != 200 {
		t.Errorf("delete = %d", w.Code)
	}
	if entries, _ := os.ReadDir(e.media.Dir); len(entries) != 0 {
		t.Errorf("files left after delete: %v", entries)
	}
}

func TestUploadRejectsNonImages(t *testing.T) {
	e := newAdminEnv(t)
	e.login()
	for name, data := range map[string][]byte{"html": []byte("<script>alert(1)</script>"), "svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), "empty": {}} {
		body, ct := multipartBody(t, map[string]string{"caption": "x"}, data)
		if w := e.do("POST", "/api/photos", body, ct, true); w.Code != 422 {
			t.Errorf("%s upload = %d, want 422", name, w.Code)
		}
	}
	body, ct := multipartBody(t, map[string]string{"caption": ""}, pngBytes())
	if w := e.do("POST", "/api/photos", body, ct, true); w.Code != 400 {
		t.Errorf("no caption = %d, want 400", w.Code)
	}
}

func TestPostLifecycleAndPages(t *testing.T) {
	e := newAdminEnv(t)
	e.login()
	w := e.json("POST", "/api/posts", map[string]string{"title": "Hello World", "markdown": "# Hi\n\n<script>alert(1)</script>\n\n[x](javascript:alert(1)) **bold**", "status": "draft"})
	if w.Code != 201 {
		t.Fatalf("create = %d %s", w.Code, w.Body)
	}
	var p Post
	json.Unmarshal(w.Body.Bytes(), &p)
	if p.Slug != "hello-world" || p.PublishedAt != nil {
		t.Errorf("draft = %+v", p)
	}
	stored, _ := e.store.PostByID(context.Background(), p.ID)
	if strings.Contains(stored.HTML, "<script") || strings.Contains(stored.HTML, "javascript:") || !strings.Contains(stored.HTML, "<strong>bold</strong>") {
		t.Errorf("html not sanitized: %s", stored.HTML)
	}

	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "shell/post"), 0o755)
	os.WriteFile(filepath.Join(dir, "shell/post/index.html"), []byte(`<title>@@TITLE@@</title><div>@@BODY@@</div>@@IF:OLDER@@old:@@OLDER_TITLE@@@@/IF:OLDER@@`), 0o644)
	r := newRouter(NewMusicCache(nil, &stubSource{}), NewGuestbook(nil), NewPlaylist(nil, nil, ""), dir, &Content{Pages: NewPages(dir, e.store, ""), Media: e.media})
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if w := get("/blog/hello-world/"); w.Code != 404 {
		t.Errorf("draft is public: %d", w.Code)
	}
	if w := e.json("PUT", "/api/posts/1", map[string]string{"title": "Hello <World>", "markdown": "text", "status": "published"}); w.Code != 200 {
		t.Fatalf("publish = %d %s", w.Code, w.Body)
	}
	page := get("/blog/hello-world/")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "<title>Hello &lt;World&gt;</title>") || !strings.Contains(page.Body.String(), "<p>text</p>") {
		t.Errorf("post page = %d %s", page.Code, page.Body)
	}
	if w := e.json("POST", "/api/posts", map[string]string{"title": "Hello World", "status": "draft"}); w.Code != 409 {
		t.Errorf("duplicate slug = %d, want 409", w.Code)
	}
	if feed := get("/rss.xml"); !strings.Contains(feed.Body.String(), "/blog/hello-world/") {
		t.Errorf("rss = %s", feed.Body)
	}
	if w := get("/shell/post/"); w.Code != 404 {
		t.Errorf("shell page public: %d", w.Code)
	}
}

func TestRenderPageIgnoresTokensInContent(t *testing.T) {
	tpl := `<h1>@@TITLE@@</h1>@@IF:X@@yes@@/IF:X@@@@IF:Y@@no@@/IF:Y@@@@L@@[@@N@@]@@/L@@`
	out := renderPage(tpl, map[string]string{"TITLE": "@@N@@ @@BODY@@", "X": "1", "Y": ""}, map[string][]map[string]string{"L": {{"N": "@@TITLE@@"}, {"N": "b"}}})
	if want := `<h1>@@N@@ @@BODY@@</h1>yes[@@TITLE@@][b]`; out != want {
		t.Errorf("got %q want %q", out, want)
	}
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{"Hello, World!": "hello-world", "  --  ": "", "Café au lait": "caf-au-lait", "a/b?c": "a-b-c"} {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestVipsStripsMetadata runs the real converter when libvips is installed.
func TestVipsConvertsAndStrips(t *testing.T) {
	if _, err := exec.LookPath("vipsthumbnail"); err != nil {
		t.Skip("vipsthumbnail not installed")
	}
	m := NewMedia(t.TempDir())
	id, err := m.Save(context.Background(), pngBytes())
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(m.path(id, 2000))
	if err != nil || !bytes.HasPrefix(b, []byte("RIFF")) || !bytes.Contains(b[:16], []byte("WEBP")) {
		t.Fatalf("not a WebP: %v %q", err, b[:min(len(b), 16)])
	}
	if bytes.Contains(b, []byte("Exif")) {
		t.Error("EXIF survived")
	}
	if entries, _ := os.ReadDir(m.Dir); len(entries) != 2 {
		t.Errorf("want 2 files, have %d (temp file left behind?)", len(entries))
	}
}
