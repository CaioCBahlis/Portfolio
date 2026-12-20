package main

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	errNotFound  = errors.New("not found")
	errSlugTaken = errors.New("that slug is already used by another post")
)

type Photo struct {
	ID        int64     `json:"id"`
	File      string    `json:"file"`
	Src       string    `json:"src"`
	Thumb     string    `json:"thumb"`
	Caption   string    `json:"caption"`
	Alt       string    `json:"alt"`
	Desc      string    `json:"desc"`
	Note      string    `json:"note"`
	Tilt      float64   `json:"tilt"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"createdAt"`
}

func (p *Photo) fill() { p.Src, p.Thumb = mediaURL(p.File, 2000), mediaURL(p.File, 600) }

type Post struct {
	ID          int64      `json:"id"`
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Summary     string     `json:"summary"`
	Markdown    string     `json:"markdown,omitempty"`
	HTML        string     `json:"html,omitempty"`
	Cover       string     `json:"cover"` // a media file id, or ""
	CoverSrc    string     `json:"coverSrc,omitempty"`
	CoverThumb  string     `json:"coverThumb,omitempty"`
	Status      string     `json:"status"`
	PublishedAt *time.Time `json:"publishedAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func (p *Post) fill() {
	if p.Cover != "" {
		p.CoverSrc, p.CoverThumb = mediaURL(p.Cover, 2000), mediaURL(p.Cover, 600)
	}
}

// contentStore is what the admin page edits and the public site reads.
type contentStore interface {
	ListPhotos(ctx context.Context) ([]Photo, error)
	AddPhoto(ctx context.Context, p Photo) (Photo, error)
	UpdatePhoto(ctx context.Context, p Photo) error
	// DeletePhoto returns the file id so the caller can remove the files.
	DeletePhoto(ctx context.Context, id int64) (string, error)
	ReorderPhotos(ctx context.Context, ids []int64) error

	// ListPosts returns newest first; unless all is set, only published ones.
	ListPosts(ctx context.Context, all bool, limit int) ([]Post, error)
	PostBySlug(ctx context.Context, slug string, publishedOnly bool) (Post, error)
	PostByID(ctx context.Context, id int64) (Post, error)
	// SavePost inserts when ID is 0. It stamps PublishedAt the first time a post is published.
	SavePost(ctx context.Context, p Post) (Post, error)
	DeletePost(ctx context.Context, id int64) error
}

const photoCols = `id, file, caption, alt, descr, note, tilt, position, created_at`

func scanPhoto(row pgx.Row) (Photo, error) {
	var p Photo
	err := row.Scan(&p.ID, &p.File, &p.Caption, &p.Alt, &p.Desc, &p.Note, &p.Tilt, &p.Position, &p.CreatedAt)
	p.fill()
	return p, err
}

func (s pgStore) ListPhotos(ctx context.Context) ([]Photo, error) {
	rows, err := s.db.Query(ctx, `SELECT `+photoCols+` FROM photos ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Photo{}
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s pgStore) AddPhoto(ctx context.Context, p Photo) (Photo, error) {
	// New photos go first, so a fresh upload is the first thing on the wall.
	return scanPhoto(s.db.QueryRow(ctx,
		`INSERT INTO photos (file, caption, alt, descr, note, tilt, position)
		 VALUES ($1, $2, $3, $4, $5, $6, COALESCE((SELECT MIN(position) - 1 FROM photos), 0))
		 RETURNING `+photoCols,
		p.File, p.Caption, p.Alt, p.Desc, p.Note, p.Tilt))
}

func (s pgStore) UpdatePhoto(ctx context.Context, p Photo) error {
	tag, err := s.db.Exec(ctx,
		`UPDATE photos SET caption=$2, alt=$3, descr=$4, note=$5, tilt=$6 WHERE id=$1`,
		p.ID, p.Caption, p.Alt, p.Desc, p.Note, p.Tilt)
	if err == nil && tag.RowsAffected() == 0 {
		err = errNotFound
	}
	return err
}

func (s pgStore) DeletePhoto(ctx context.Context, id int64) (string, error) {
	var file string
	err := s.db.QueryRow(ctx, `DELETE FROM photos WHERE id=$1 RETURNING file`, id).Scan(&file)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	return file, err
}

func (s pgStore) ReorderPhotos(ctx context.Context, ids []int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		for i, id := range ids {
			if _, err := tx.Exec(ctx, `UPDATE photos SET position=$2 WHERE id=$1`, id, i); err != nil {
				return err
			}
		}
		return nil
	})
}

const postCols = `id, slug, title, summary, markdown, html, cover_file, status, published_at, updated_at`

func scanPost(row pgx.Row) (Post, error) {
	var p Post
	err := row.Scan(&p.ID, &p.Slug, &p.Title, &p.Summary, &p.Markdown, &p.HTML, &p.Cover, &p.Status, &p.PublishedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	p.fill()
	return p, err
}

func (s pgStore) ListPosts(ctx context.Context, all bool, limit int) ([]Post, error) {
	rows, err := s.db.Query(ctx,
		`SELECT `+postCols+` FROM posts WHERE $1 OR status='published'
		 ORDER BY COALESCE(published_at, updated_at) DESC, id DESC LIMIT $2`, all, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Post{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s pgStore) PostBySlug(ctx context.Context, slug string, publishedOnly bool) (Post, error) {
	return scanPost(s.db.QueryRow(ctx,
		`SELECT `+postCols+` FROM posts WHERE slug=$1 AND (NOT $2 OR status='published')`, slug, publishedOnly))
}

func (s pgStore) PostByID(ctx context.Context, id int64) (Post, error) {
	return scanPost(s.db.QueryRow(ctx, `SELECT `+postCols+` FROM posts WHERE id=$1`, id))
}

func (s pgStore) SavePost(ctx context.Context, p Post) (Post, error) {
	var row pgx.Row
	if p.ID == 0 {
		row = s.db.QueryRow(ctx,
			`INSERT INTO posts (slug, title, summary, markdown, html, cover_file, status, published_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7, CASE WHEN $7='published' THEN COALESCE($8, now()) END)
			 RETURNING `+postCols,
			p.Slug, p.Title, p.Summary, p.Markdown, p.HTML, p.Cover, p.Status, p.PublishedAt)
	} else {
		row = s.db.QueryRow(ctx,
			`UPDATE posts SET slug=$2, title=$3, summary=$4, markdown=$5, html=$6, cover_file=$7, status=$8,
			   published_at = CASE WHEN $8='published' THEN COALESCE(published_at, now()) ELSE published_at END,
			   updated_at = now()
			 WHERE id=$1 RETURNING `+postCols,
			p.ID, p.Slug, p.Title, p.Summary, p.Markdown, p.HTML, p.Cover, p.Status)
	}
	saved, err := scanPost(row)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		err = errSlugTaken
	}
	return saved, err
}

func (s pgStore) DeletePost(ctx context.Context, id int64) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM posts WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		err = errNotFound
	}
	return err
}
