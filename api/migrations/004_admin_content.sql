-- Photos and blog posts managed from the admin page. Images live on disk in
-- MEDIA_DIR; these rows only point at them.
CREATE TABLE photos (
    id         bigserial PRIMARY KEY,
    file       text        NOT NULL UNIQUE, -- base name; files are <file>-2000.webp and <file>-600.webp
    caption    text        NOT NULL,
    alt        text        NOT NULL DEFAULT '',
    descr      text        NOT NULL DEFAULT '',
    note       text        NOT NULL DEFAULT '',
    tilt       real        NOT NULL DEFAULT 0,
    position   integer     NOT NULL DEFAULT 0, -- lower shows first
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE posts (
    id           bigserial PRIMARY KEY,
    slug         text        NOT NULL UNIQUE,
    title        text        NOT NULL,
    summary      text        NOT NULL DEFAULT '',
    markdown     text        NOT NULL DEFAULT '',
    html         text        NOT NULL DEFAULT '', -- sanitized, rendered on every save
    cover_file   text        NOT NULL DEFAULT '', -- a photo file name, or ''
    status       text        NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published')),
    published_at timestamptz,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX posts_published ON posts (published_at DESC) WHERE status = 'published';
