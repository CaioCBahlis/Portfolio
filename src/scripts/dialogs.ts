/**
 * Booklets and notebooks are real <dialog>s with their own URL hash
 * (/#exp-rockstar-games, /#proj-k2m). The browser gives focus trapping and Esc;
 * this adds hash routing, the Back button, next/prev, and focus return.
 */

const dialogs = new Map<string, HTMLDialogElement>();
document.querySelectorAll<HTMLDialogElement>('dialog[data-hash]').forEach((d) => dialogs.set(d.id, d));

let lastOpener: HTMLElement | null = null;
/** True when we pushed the current history entry ourselves, so closing can go Back. */
let pushed = false;

function current(): HTMLDialogElement | undefined {
  for (const d of dialogs.values()) if (d.open) return d;
}

/** Tell a booklet's record how far it is from the middle of the dialog, where its opening animation starts. */
function aimRecord(dialog: HTMLDialogElement) {
  const record = dialog.querySelector<HTMLElement>('.brec');
  if (!record) return;
  // Offsets, not getBoundingClientRect: the record is already being transformed by the animation.
  let x = record.offsetWidth / 2;
  let y = record.offsetHeight / 2;
  for (let el: HTMLElement | null = record; el && el !== dialog; el = el.offsetParent as HTMLElement | null) {
    x += el.offsetLeft;
    y += el.offsetTop;
  }
  record.style.setProperty('--fly-x', `${dialog.clientWidth / 2 - x}px`);
  record.style.setProperty('--fly-y', `${dialog.clientHeight / 2 - y}px`);
}

function show(id: string) {
  const next = dialogs.get(id);
  const open = current();
  if (open && open !== next) open.close();
  if (next && !next.open) {
    next.showModal();
    document.documentElement.classList.add('modal-open');
    next.scrollTop = 0;
    aimRecord(next);
  }
}

function sync() {
  const id = decodeURIComponent(location.hash.slice(1));
  if (dialogs.has(id)) show(id);
  else current()?.close();
}

function closeCurrent() {
  if (!current()) return;
  if (pushed) {
    history.back(); // popstate closes it
  } else {
    history.replaceState(null, '', location.pathname + location.search);
    current()?.close();
  }
}

document.addEventListener('click', (e) => {
  const target = e.target as Element;
  const opener = target.closest<HTMLElement>('[data-open]');
  if (opener) {
    e.preventDefault();
    const id = opener.dataset.open!;
    lastOpener = opener;
    if (location.hash !== `#${id}`) {
      history.pushState({ dialog: id }, '', `#${id}`);
      pushed = true;
    }
    show(id);
    return;
  }
  const goto = target.closest<HTMLElement>('[data-goto]');
  if (goto) {
    e.preventDefault();
    const id = goto.dataset.goto!;
    history.replaceState({ dialog: id }, '', `#${id}`);
    // Return focus to the opener of the record we land on.
    lastOpener = document.querySelector<HTMLElement>(`[data-open="${CSS.escape(id)}"]`);
    show(id);
    return;
  }
  if (target.closest('[data-close]')) {
    e.preventDefault();
    closeCurrent();
    return;
  }
  // A click on the backdrop lands on the <dialog> itself.
  if (target instanceof HTMLDialogElement && dialogs.has(target.id)) closeCurrent();
});

for (const d of dialogs.values()) {
  d.addEventListener('cancel', (e) => {
    e.preventDefault(); // Esc: route through history so Back stays consistent
    closeCurrent();
  });
  d.addEventListener('close', () => {
    if (current()) return; // switched to another dialog
    document.documentElement.classList.remove('modal-open');
    const back = lastOpener ?? document.querySelector<HTMLElement>(`[data-open="${CSS.escape(d.id)}"]`);
    back?.focus({ preventScroll: true });
    lastOpener = null;
  });
}

window.addEventListener('popstate', () => {
  pushed = Boolean(history.state?.dialog);
  sync();
});

// Deep link: /#proj-k2m opens that notebook on load.
sync();
