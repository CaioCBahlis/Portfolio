// Replaces the build-time music snapshot with live data from the API. If the API
// is down, the snapshot stays.
interface Item { title: string; artist: string; url: string; cover: string }
interface Music {
  nowPlaying: (Item & { playing: boolean; playedAt?: string }) | null;
  topAlbums: Item[];
}

const section = document.querySelector<HTMLElement>('[data-music]');

function fill(root: HTMLElement, item: Item) {
  root.querySelector('[data-title]')!.textContent = item.title;
  root.querySelector('[data-artist]')!.textContent = item.artist;
  const link = root.querySelector('a')!;
  if (item.url) link.href = item.url;
  else link.removeAttribute('href');
  const cover = root.querySelector<HTMLElement>('[data-cover]')!;
  cover.style.backgroundImage = item.cover ? `url(${JSON.stringify(item.cover)})` : '';
  (cover.firstElementChild as HTMLElement).hidden = Boolean(item.cover);
}

function ago(iso: string): string {
  const mins = Math.max(0, Math.floor((Date.now() - Date.parse(iso)) / 60_000));
  if (mins < 1) return 'just now';
  if (mins < 60) return `${mins}m ago`;
  if (mins < 60 * 24) return `${Math.floor(mins / 60)}h ago`;
  return `${Math.floor(mins / (60 * 24))}d ago`;
}

async function update() {
  if (!section || document.hidden) return;
  const res = await fetch('/api/music').catch(() => null);
  if (!res?.ok) return;
  const music: Music = await res.json();

  const np = music.nowPlaying;
  if (np) {
    const box = section.querySelector<HTMLElement>('[data-np]')!;
    fill(box, np);
    box.querySelector('[data-live]')!.textContent = np.playing
      ? 'NOW PLAYING · SPOTIFY'
      : `LAST PLAYED · ${np.playedAt ? ago(np.playedAt) : 'SPOTIFY'}`;
    box.querySelector<HTMLElement>('[data-eq]')!.hidden = !np.playing;
  }
  if (music.topAlbums.length > 0) {
    section.querySelectorAll<HTMLElement>('[data-album]').forEach((li, i) => {
      const album = music.topAlbums[i];
      li.hidden = !album;
      if (album) fill(li, album);
    });
  }
}

update();
setInterval(update, 30_000);
document.addEventListener('visibilitychange', update);
