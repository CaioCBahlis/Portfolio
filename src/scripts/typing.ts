// Types and erases the hero commands. The part not typed yet stays in the line,
// invisible, so a long command wraps where it will end up and never jumps.
const line = document.querySelector<HTMLElement>('[data-typing]');

if (line && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
  const commands: string[] = JSON.parse(line.dataset.typing!);
  const typed = line.querySelector('[data-typed]')!;
  const rest = line.querySelector('[data-rest]')!;
  const wait = (ms: number) => new Promise((done) => setTimeout(done, ms));
  const show = (chars: string[], n: number) => {
    typed.textContent = chars.slice(0, n).join('');
    rest.textContent = chars.slice(n).join('');
  };

  (async () => {
    show([], 0);
    await wait(2400); // after the lines above have appeared
    for (let i = 0; ; i = (i + 1) % commands.length) {
      const chars = Array.from(commands[i]!);
      for (let n = 1; n <= chars.length; n++) {
        show(chars, n);
        await wait(55);
      }
      await wait(1900);
      for (let n = chars.length; n >= 0; n--) {
        show(chars, n);
        await wait(18);
      }
      await wait(300);
    }
  })();
}

export {}; // a module, so its names stay out of the global scope
