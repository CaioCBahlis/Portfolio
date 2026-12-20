# Caio's portfolio site

Astro static site built from the **v42** design ("site v1" on the design canvas) and the
**Portfolio site v1: implementation plan**. This branch is milestone **M0: scaffold**.

## Run it

```sh
npm install
npm run dev      # http://localhost:4321
npm run build    # astro check + static build into dist/
```

Set `SITE_URL` (for example `https://example.com`) before a production build so canonical
links, the sitemap, robots.txt and RSS use the real domain.

## Backend

`api/` is a small Go service (chi). It also serves the built site in the
container. Copy `.env.example` to `.env` first.

| Endpoint | What |
| --- | --- |
| `GET /api/health` | Liveness check |
| `GET /api/music` | Now playing and the top 3 albums, from a cache |
| `GET /api/music/stream` | The same as Server-Sent Events, pushed when it changes |
| `GET /api/guestbook?cursor=` | Notes, newest first, 6 per page |
| `POST /api/guestbook` | Add a note (JSON: `name`, `from`, `note`, `sticker`) |

The server polls Spotify every 30 s for now playing and daily for albums, and only while someone has
the site open. Spotify blocks apps that ask too often, for hours at a time. The last data is kept in
Postgres, so a restart does not lose it.

Guestbook notes go on the wall without a review. The server first strips HTML tags, control and
invisible characters, then rejects links, long text and more than 3 notes an hour from one
visitor. It tells visitors apart by Cloudflare's `CF-Connecting-IP` header, so nginx must pass it
on (it does by default). `just notes` lists notes and `just delete-note <id>` removes one.

The visitors' playlist under Music lets anyone search Spotify and add a song to one shared
playlist, also without a review. The song's title and artist come from Spotify, never from the
visitor; the optional "added by" name goes through the same cleanup as guestbook names. Each visitor
can add 5 songs and search 30 times an hour, the same song can't go on twice, and searches are cached
for an hour. Postgres is the record: a background job copies new songs to Spotify in one request
every ~20 s of activity, and retries later if Spotify fails. It needs `SPOTIFY_PLAYLIST_ID` and a
refresh token with the `playlist-modify-public` and `playlist-modify-private` scopes; without them
the section says it's offline. `just songs` lists songs and `just delete-song <id>` forgets one
(take it off the playlist in the Spotify app too).

```sh
just watch       # site + Go API with live reload, on http://localhost:4321
just all         # site + API + Postgres in containers, on http://localhost:8080
just down        # stop the containers
just test-api
just re-deploy   # send this folder to the homelab and restart the live site
just up          # what the server runs: same containers, no published ports
```

Spotify has no top-albums endpoint: the top 3 are the albums with the most songs in your top 50
tracks of the last four weeks. Spotify refresh tokens expire after six months. When that happens
the API logs "refresh token expired" and needs a new `SPOTIFY_REFRESH_TOKEN`.

`compose.yaml` publishes no ports. nginx joins the `portfolio_internal` network as an external
network and proxies to `portfolio:8080`. On the homelab, `compose.tunnel.yaml` also opens
`127.0.0.1:8080` for the `cloudflared` running on the host. Postgres is `db:5432`, and the API applies
`api/migrations/*.sql` when it starts. `POSTGRES_PASSWORD` only applies when the `pgdata` volume is first created.

## Admin page (photos and blog)

Photos and blog posts live in Postgres, and images in the `media` volume, so you can add or publish them without a rebuild or any downtime. The Go server fills the pages in on every request (`api/pages.go`); Astro only renders the markup with `@@TOKENS@@` in it (`Photos`, `Blog`, `PostCard`, `src/pages/shell/post.astro`). Experience, projects and everything else still come from files.

- **Where:** a second listener, port 8081, that is never on the Cloudflare tunnel. Locally it is http://localhost:8081 (`just all`). On the server it is bound to `127.0.0.1` and reached over Tailscale only:
  `sudo tailscale serve --bg --https=8443 http://127.0.0.1:8081`, then open `https://inyourhouseilongtobe.taile93bba.ts.net:8443`.
- **Login:** the `ADMIN_PASSWORD` in `.env` (empty turns the admin off). 5 wrong tries a minute, sessions last 14 days, and every change needs an `X-Requested-With` header on top of a SameSite=Strict cookie.
- **Photos:** upload JPEG, PNG, WebP or GIF up to 25 MB. `vipsthumbnail` applies the EXIF rotation, strips all metadata (GPS, camera) and writes a 2000px and a 600px WebP. Add, edit, reorder and delete from the grid.
- **Blog:** Markdown editor with live preview, paste or drop an image to upload it, drafts autosave, a cover image, publish and unpublish. HTML is sanitized on save, so raw HTML in a post is dropped.
- **First time:** open the Photos tab and press **Import existing photos and posts**. It copies what was in `photos.yaml` and `src/content/blog` into the database once. After that those files are only history.
- **Backups (not set up yet):** everything to save is the `pgdata` and `media` volumes. `docker compose exec db pg_dump` plus a tar of `media` is the whole job.
- **Dev:** `npm run dev` shows the raw `@@TOKENS@@`. Use `just all` to see the real pages.

## Where the words live

Everything you'd edit is content, not code:

| What | File |
| --- | --- |
| Name, hero lines, email, socials, About text | `src/content/site/site.yaml` |
| Record wall (experience) | `src/content/experience/*.md` (one per job, `order` sets position) |
| Bookshelf (projects) | `src/content/projects/*.mdx` (body is the notebook write-up) |
| Blog posts | `src/content/blog/*.md` (`draft: true` hides a post from builds) |
| Photo wall | `src/content/photos/photos.yaml` + images in `src/assets/photos/` |
| Now playing snapshot | `src/data/music.json` (shown when `/api/music` is unreachable) |

Anything in `[square brackets]` is a placeholder carried over from the design. Links that are
empty or still in brackets are not rendered as links.

## What's in M0

- Every v42 section: hero terminal, record wall with booklets, bookshelf with lab notebooks,
  blog, photos, music, about, guestbook, footer, plus `/blog/`, post pages, RSS, sitemap, robots.txt.
- Booklets and notebooks are real `<dialog>`s: Esc and Back close them, focus returns to the
  record or book, and each has a deep link (`/#exp-…`, `/#proj-…`).
- Phone layouts (one-column timeline, horizontal shelf), `prefers-reduced-motion`, visible focus
  rings, no CSS `zoom` (container-query scaling instead).
- About 1.4 KB of JavaScript on the home page.

## Not done yet

- **Guestbook** has no Turnstile check or word filter yet.
- **K2M exhibit** shows a recorded-session placeholder. The live REPL is post-launch.
- **OG image** (`public/og.png`) doesn't exist yet.
- Not checked in a real browser yet, and no Lighthouse run.
- Deploy (Cloudflare Pages) isn't set up.

## Open questions from the plan

- Domain.
- Whether the Rockstar logo and the "credited in GTA VI" plaque are fine under the NDA
  (see the comment in `src/content/experience/rockstar-games.md`).
- Spotify Premium for the now-playing API.
- Cloudflare Pages for the site plus the homelab API through a Cloudflare Tunnel.
