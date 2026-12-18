// The guestbook wall and form. Notes are visitor input: only ever put them on the
// page with textContent.
interface Note { id: number; name: string; from: string; note: string; sticker: string; createdAt: string }

const find = <T extends HTMLElement>(name: string) => document.querySelector<T>(`[data-gb-${name}]`)!;
const form = find<HTMLFormElement>('form');
const status = find('status');
const wall = find('wall');
const empty = find('empty');
const older = find<HTMLButtonElement>('older');
const template = document.querySelector<HTMLTemplateElement>('template[data-gb-note]')!;
const fields = form.querySelector('fieldset')!;
const STICKERS = ['dot', 'square', 'tri', 'star'];
let cursor = 0;

function card(n: Note): DocumentFragment {
  const el = template.content.cloneNode(true) as DocumentFragment;
  if (STICKERS.includes(n.sticker)) el.querySelector('[data-sticker]')!.classList.add(n.sticker);
  el.querySelector('[data-note]')!.textContent = n.note;
  el.querySelector('[data-by]')!.textContent = `— ${n.name}${n.from ? `, ${n.from}` : ''}`;
  const time = el.querySelector('time')!;
  time.dateTime = n.createdAt;
  time.textContent = new Date(n.createdAt).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' });
  return el;
}

function say(message: string, error = false) {
  status.toggleAttribute('data-error', error);
  status.textContent = message;
}

async function load() {
  older.disabled = true;
  const res = await fetch(`/api/guestbook${cursor ? `?cursor=${cursor}` : ''}`).catch(() => null);
  older.disabled = false;
  if (!res?.ok) {
    empty.hidden = false;
    empty.textContent = 'The wall is offline right now. Try again later.';
    return;
  }
  const page: { notes: Note[]; next: number } = await res.json();
  wall.append(...page.notes.map(card));
  cursor = page.next;
  older.hidden = !cursor;
  empty.hidden = wall.childElementCount > 0;
  empty.textContent = 'No signatures yet. Be the first.';
}

form.addEventListener('submit', async (e) => {
  e.preventDefault();
  const body = JSON.stringify(Object.fromEntries(new FormData(form)));
  fields.disabled = true;
  say('Sending…');
  const res = await fetch('/api/guestbook', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body }).catch(() => null);
  const reply = await res?.json().catch(() => null);
  fields.disabled = false;
  if (!res?.ok || !reply) {
    say(reply?.error ?? 'Could not reach the homelab. Try again later.', true);
    return;
  }
  wall.prepend(card(reply));
  empty.hidden = true;
  form.reset();
  say("Thanks! It's on the wall.");
});

older.addEventListener('click', load);
fields.disabled = false;
load();

export {}; // a module, so its names stay out of the global scope
