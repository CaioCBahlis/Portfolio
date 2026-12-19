// The visitors' playlist: search Spotify through the API, add a song, see what
// others added. Song details and names are visitor-chosen: only ever put them on
// the page with textContent.
interface Song { id?: number; trackId: string; title: string; artist: string; url: string; cover: string; addedBy?: string }

const root = document.querySelector<HTMLElement>('[data-pl]');

if (root) {
  const find = <T extends HTMLElement>(name: string) => root.querySelector<T>(`[data-pl-${name}]`)!;
  const form = find<HTMLFormElement>('search');
  const by = find<HTMLInputElement>('by');
  const results = find('results');
  const status = find('status');
  const list = find('songs');
  const empty = find('empty');
  const older = find<HTMLButtonElement>('older');
  const link = find<HTMLAnchorElement>('link');
  const template = root.querySelector<HTMLTemplateElement>('template[data-pl-song]')!;
  const isLink = (url: string) => url.startsWith('https://open.spotify.com/');
  let cursor = 0;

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
    li.querySelector('[data-who]')!.textContent = s.addedBy ? `added by ${s.addedBy}` : '';
    const cover = li.querySelector<HTMLElement>('[data-cover]')!;
    if (s.cover.startsWith('https://')) {
      cover.style.backgroundImage = `url(${JSON.stringify(s.cover)})`;
      (cover.firstElementChild as HTMLElement).hidden = true;
    }
    return li;
  };

  const json = async (res: Response | null) => (res ? await res.json().catch(() => null) : null);

  async function load() {
    older.disabled = true;
    const res = await fetch(`/api/playlist${cursor ? `?cursor=${cursor}` : ''}`).catch(() => null);
    older.disabled = false;
    const page: { songs: Song[]; next: number; link: string } | null = res?.ok ? await json(res) : null;
    if (!page) {
      empty.hidden = false;
      empty.textContent = 'The playlist is offline right now. Try again later.';
      form.querySelector('fieldset, button')?.setAttribute('disabled', '');
      return;
    }
    list.append(...page.songs.map(row));
    cursor = page.next;
    older.hidden = !cursor;
    if (isLink(page.link)) {
      link.href = page.link;
      link.target = '_blank';
      link.rel = 'noopener';
      link.hidden = false;
    }
    empty.hidden = list.childElementCount > 0;
    empty.textContent = 'Nothing yet. Add the first song.';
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
    button.textContent = 'ADDED ✓';
    button.setAttribute('data-done', '');
    list.prepend(row(reply));
    empty.hidden = true;
    say(`“${song.title}” is on the playlist. It shows up on Spotify within a minute.`);
  }

  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const q = new FormData(form).get('q')?.toString().trim() ?? '';
    if (!q) return;
    const button = form.querySelector('button')!;
    button.disabled = true;
    say('Searching…');
    const res = await fetch(`/api/playlist/search?q=${encodeURIComponent(q)}`).catch(() => null);
    const reply = await json(res);
    button.disabled = false;
    results.replaceChildren();
    if (!res?.ok || !reply) {
      say(reply?.error ?? 'Could not reach the homelab. Try again later.', true);
      return;
    }
    const songs: Song[] = reply.songs;
    say(songs.length ? '' : 'No songs found. Try other words.');
    for (const song of songs) {
      const li = row(song);
      const pick = document.createElement('button');
      pick.type = 'button';
      pick.textContent = 'ADD +';
      pick.setAttribute('aria-label', `Add ${song.title} by ${song.artist}`);
      pick.addEventListener('click', () => add(song, pick));
      li.append(pick);
      results.append(li);
    }
  });

  older.addEventListener('click', load);
  load();
}

export {}; // a module, so its names stay out of the global scope
