// The visitors' playlist: search Spotify through the API as visitors type, add
// a song, see what others added. Song details and names are visitor-chosen:
// only ever put them on the page with textContent.
interface Song { id?: number; trackId: string; title: string; artist: string; url: string; cover: string; addedBy?: string; createdAt?: string }
interface Page { songs: Song[]; next: number; total: number; link: string }

const isLink = (url: string) => url.startsWith('https://open.spotify.com/');
const json = async (res: Response | null) => (res ? await res.json().catch(() => null) : null);

function ago(iso?: string): string {
  if (!iso) return '';
  const mins = Math.max(0, Math.floor((Date.now() - Date.parse(iso)) / 60_000));
  if (mins < 1) return 'just now';
  if (mins < 60) return `${mins}m ago`;
  if (mins < 60 * 24) return `${Math.floor(mins / 60)}h ago`;
  return `${Math.floor(mins / (60 * 24))}d ago`;
}

function setup(root: HTMLElement) {
  const find = <T extends HTMLElement>(name: string) => root.querySelector<T>(`[data-pl-${name}]`);
  const form = find<HTMLFormElement>('search')!;
  const input = form.querySelector<HTMLInputElement>('input[name="q"]')!;
  const by = find<HTMLInputElement>('by')!;
  const results = find('results')!;
  const status = find('status')!;
  const list = find('songs')!;
  const empty = find('empty')!;
  const older = find<HTMLButtonElement>('older')!;
  const link = find<HTMLAnchorElement>('link')!;
  const count = find('count');
  const template = root.querySelector<HTMLTemplateElement>('template[data-pl-song]')!;
  const variant = root.dataset.plVariant;
  const addLabel = root.dataset.add ?? 'ADD +';
  const doneLabel = root.dataset.done ?? 'ADDED ✓';
  let cursor = 0;
  let total = 0;

  const say = (message: string, error = false) => {
    status.toggleAttribute('data-error', error);
    status.textContent = message;
  };

  const row = (s: Song): HTMLLIElement => {
    const li = (template.content.cloneNode(true) as DocumentFragment).firstElementChild as HTMLLIElement;
    const title = li.querySelector<HTMLAnchorElement>('[data-title]')!;
    title.textContent = s.title;
    if (isLink(s.url)) title.href = s.url;
    li.querySelector('[data-artist]')!.textContent = s.artist;
    li.querySelector('[data-who]')!.textContent = s.addedBy ?? '';
    li.querySelector('[data-when]')!.textContent = ago(s.createdAt);
    const cover = li.querySelector<HTMLElement>('[data-cover]')!;
    if (s.cover.startsWith('https://')) {
      cover.style.backgroundImage = `url(${JSON.stringify(s.cover)})`;
      (cover.firstElementChild as HTMLElement).hidden = true;
    }
    return li;
  };

  // Each design numbers the list its own way: 01 02 03 for the tracklist, the
  // tape's track number counting down from the newest, jukebox codes A1 A2 B1 B2.
  function renumber() {
    list.querySelectorAll<HTMLElement>('[data-n]').forEach((n, i) => {
      if (variant === 'p2') n.textContent = `${Math.max(1, total - i)}.`;
      else if (variant === 'p4') n.textContent = `${String.fromCharCode(65 + (Math.floor(i / 2) % 26))}${(i % 2) + 1}`;
      else n.textContent = String(i + 1).padStart(2, '0');
    });
    if (count) count.textContent = `${total} ${total === 1 ? 'song' : 'songs'}`;
  }

  async function load() {
    older.disabled = true;
    const res = await fetch(`/api/playlist${cursor ? `?cursor=${cursor}` : ''}`).catch(() => null);
    older.disabled = false;
    const page: Page | null = res?.ok ? await json(res) : null;
    if (!page) {
      empty.hidden = false;
      empty.textContent = 'The playlist is offline right now. Try again later.';
      input.disabled = true;
      return;
    }
    list.append(...page.songs.map(row));
    cursor = page.next;
    total = page.total ?? list.childElementCount;
    older.hidden = !cursor;
    if (isLink(page.link)) {
      link.href = page.link;
      link.target = '_blank';
      link.rel = 'noopener';
      link.hidden = false;
    }
    empty.hidden = list.childElementCount > 0;
    empty.textContent = variant === 'p2' ? 'Blank tape. Record the first song.' : 'Nothing yet. Add the first song.';
    renumber();
  }

  async function add(song: Song, button: HTMLButtonElement) {
    button.disabled = true;
    say('Adding…');
    const res = await fetch('/api/playlist', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ trackId: song.trackId, addedBy: by.value }),
    }).catch(() => null);
    const reply = await json(res);
    if (res?.status === 409) {
      button.textContent = 'ALREADY ON ✓';
      button.setAttribute('data-done', '');
      say(`Someone already added “${song.title}”. Good taste.`);
      return;
    }
    if (!res?.ok || !reply) {
      button.disabled = false;
      say(reply?.error ?? 'Could not reach the homelab. Try again later.', true);
      return;
    }
    button.textContent = doneLabel;
    button.setAttribute('data-done', '');
    document.dispatchEvent(new CustomEvent<Song>('pl:added', { detail: reply }));
    root.setAttribute('data-playing', '');
    window.setTimeout(() => root.removeAttribute('data-playing'), 2400);
    say(`“${song.title}” is on the playlist. It shows up on Spotify within a minute.`);
  }

  // Every design on the page lists a new song, whichever one it was added from.
  document.addEventListener('pl:added', (e) => {
    list.querySelectorAll('[data-new]').forEach((el) => el.removeAttribute('data-new'));
    const li = row((e as CustomEvent<Song>).detail);
    li.setAttribute('data-new', '');
    list.prepend(li);
    total++;
    renumber();
    empty.hidden = true;
  });

  // Results show up while typing. Waiting for a pause, skipping one-letter
  // queries, cancelling stale requests and remembering answers keeps this to a
  // few calls a search; the server caches and caps the Spotify side too.
  const answers = new Map<string, Song[]>();
  let pending: AbortController | undefined;
  let timer: number | undefined;
  let shown = '';

  function showResults(songs: Song[]) {
    results.replaceChildren();
    for (const song of songs) {
      const li = row(song);
      const pick = document.createElement('button');
      pick.type = 'button';
      pick.textContent = addLabel;
      pick.setAttribute('aria-label', `Add ${song.title} by ${song.artist}`);
      pick.addEventListener('click', () => add(song, pick));
      li.append(pick);
      results.append(li);
    }
  }

  async function search(q: string) {
    const key = q.toLowerCase();
    if (key === shown) return;
    pending?.abort();
    const cached = answers.get(key);
    if (cached) {
      shown = key;
      showResults(cached);
      say(cached.length ? '' : 'No songs found. Try other words.');
      return;
    }
    const mine = (pending = new AbortController());
    root.setAttribute('data-searching', '');
    const res = await fetch(`/api/playlist/search?q=${encodeURIComponent(q)}`, { signal: mine.signal }).catch(() => null);
    if (mine.signal.aborted) return; // a newer search took over
    root.removeAttribute('data-searching');
    const reply = await json(res);
    if (!res?.ok || !reply) {
      // Keep whatever results are showing; just say why these didn't come.
      say(reply?.error ?? 'Could not reach the homelab. Try again later.', true);
      return;
    }
    const songs: Song[] = reply.songs;
    answers.set(key, songs);
    shown = key;
    showResults(songs);
    say(songs.length ? '' : 'No songs found. Try other words.');
  }

  input.addEventListener('input', () => {
    clearTimeout(timer);
    const q = input.value.trim();
    if (q.length < 2) {
      pending?.abort();
      root.removeAttribute('data-searching');
      results.replaceChildren();
      shown = '';
      say('');
      return;
    }
    timer = window.setTimeout(() => search(q), 400);
  });

  // Enter searches right away.
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    clearTimeout(timer);
    const q = input.value.trim();
    if (q.length >= 2) search(q);
  });

  older.addEventListener('click', load);
  load();
}

// Only designs on show run (?pv= hides the others).
document.querySelectorAll<HTMLElement>('[data-pl]').forEach((root) => {
  if (!root.hidden) setup(root);
});

export {}; // a module, so its names stay out of the global scope
