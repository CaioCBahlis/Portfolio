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

## Where the words live

Everything you'd edit is content, not code:

| What | File |
| --- | --- |
| Name, hero lines, email, socials, About text | `src/content/site/site.yaml` |
| Record wall (experience) | `src/content/experience/*.md` (one per job, `order` sets position) |
| Bookshelf (projects) | `src/content/projects/*.mdx` (body is the notebook write-up) |
| Blog posts | `src/content/blog/*.md` (`draft: true` hides a post from builds) |
| Photo wall | `src/content/photos/photos.yaml` + images in `src/assets/photos/` |
| Now playing snapshot | `src/data/music.json` (fallback until the homelab `/music` endpoint exists) |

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

- **Guestbook** form is shown but disabled. It needs the homelab API (M2). No sample notes are
  on the wall, on purpose.
- **K2M exhibit** shows a recorded-session placeholder. The live REPL is post-launch.
- **Music** reads a static snapshot. Live data waits on the homelab `/music` endpoint.
- **OG image** (`public/og.png`) doesn't exist yet.
- Not checked in a real browser yet, and no Lighthouse run.
- Deploy (Cloudflare Pages) isn't set up.

## Open questions from the plan

- Domain.
- Whether the Rockstar logo and the "credited in GTA VI" plaque are fine under the NDA
  (see the comment in `src/content/experience/rockstar-games.md`).
- Spotify Premium for the now-playing API.
- Cloudflare Pages for the site plus the homelab API through a Cloudflare Tunnel.
