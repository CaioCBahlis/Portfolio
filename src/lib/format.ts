/** "MAY 2026 – AUG 2026". It can only wrap after the dash, never inside a date. */
export function years(e: { start: string; end?: string | undefined }): string {
  const keep = (date: string) => date.replaceAll(' ', '\u00a0');
  if (!e.end) return keep(e.start);
  return `${keep(e.start)}\u00a0– ${e.end.toLowerCase() === 'now' ? 'NOW' : keep(e.end)}`;
}

export const pad2 = (n: number) => String(n).padStart(2, '0');
export const pad3 = (n: number) => String(n).padStart(3, '0');

/** True for a real link; false for empty strings and [placeholders]. */
export const isLink = (s: string | undefined): s is string => Boolean(s && !s.startsWith('['));

export function postDate(d: Date): string {
  return d.toLocaleDateString('en-US', { month: 'short', day: '2-digit', year: 'numeric', timeZone: 'UTC' }).toUpperCase();
}
