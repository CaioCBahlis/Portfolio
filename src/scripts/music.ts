// Replaces the build-time music snapshot with live data. The server pushes changes
// over Server-Sent Events. If the API is down, the snapshot stays.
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

let lastPlayed: string | undefined;

function showAgo() {
  if (lastPlayed) section!.querySelector('[data-live]')!.textContent = `LAST PLAYED · ${ago(lastPlayed)}`;
}

function show(music: Music) {
  const np = music.nowPlaying;
  if (np) {
    const box = section!.querySelector<HTMLElement>('[data-np]')!;
    fill(box, np);
    box.querySelector('[data-live]')!.textContent = np.playing ? 'NOW PLAYING · SPOTIFY' : 'LAST PLAYED · SPOTIFY';
    box.querySelector<HTMLElement>('[data-eq]')!.hidden = !np.playing;
    lastPlayed = np.playing ? undefined : np.playedAt;
    showAgo();
  }
  if (music.topAlbums.length > 0) {
    section!.querySelectorAll<HTMLElement>('[data-album]').forEach((li, i) => {
      const album = music.topAlbums[i];
      li.hidden = !album;
      if (album) fill(li, album);
    });
  }
}

let stream: EventSource | undefined;
let retry: number | undefined;

function disconnect() {
  clearTimeout(retry);
  stream?.close();
  stream = undefined;
}

// The server sends the current state on connect, then every change.
function connect() {
  disconnect();
  stream = new EventSource('/api/music/stream');
  stream.onmessage = (e) => show(JSON.parse(e.data));
  stream.onerror = async () => {
    // The browser reconnects by itself unless the server answered with an error.
    if (stream?.readyState !== EventSource.CLOSED) return;
    retry = window.setTimeout(connect, 30_000);
    const res = await fetch('/api/music').catch(() => null);
    if (res?.ok) show(await res.json());
  };
}

if (section) {
  // Hidden tabs hold no connection. Coming back reconnects and catches up.
  const sync = () => (document.hidden ? disconnect() : connect());
  sync();
  document.addEventListener('visibilitychange', sync);
  setInterval(showAgo, 60_000);
}

export {}; // a module, so its names stay out of the global scope
