export function years(e: { start: string; end?: string | undefined }): string {
  if (!e.end) return e.start;
  return `${e.start} – ${e.end.toLowerCase() === 'now' ? 'NOW' : e.end}`;
}

export const pad2 = (n: number) => String(n).padStart(2, '0');
export const pad3 = (n: number) => String(n).padStart(3, '0');

/** True for a real link; false for empty strings and [placeholders]. */
export const isLink = (s: string | undefined): s is string => Boolean(s && !s.startsWith('['));

export function postDate(d: Date): string {
  return d.toLocaleDateString('en-US', { month: 'short', day: '2-digit', year: 'numeric', timeZone: 'UTC' }).toUpperCase();
}
