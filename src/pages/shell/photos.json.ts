// Read once by the admin page's "Import existing photos" button, then unused.
import { getImage } from 'astro:assets';
import type { ImageMetadata } from 'astro';
import { getCollection } from 'astro:content';

export async function GET() {
  const files = import.meta.glob<{ default: ImageMetadata }>('../../assets/photos/*.{jpg,jpeg,png,webp,avif}', { eager: true });
  const byName = new Map(Object.entries(files).map(([path, mod]) => [path.split('/').pop()!, mod.default]));
  const entries = (await getCollection('photos')).sort((a, b) => parseInt(a.id.slice(1)) - parseInt(b.id.slice(1)));
  const out = [];
  for (const e of entries) {
    const img = e.data.file ? byName.get(e.data.file) : undefined;
    if (!img) continue;
    const big = await getImage({ src: img, width: Math.min(img.width, 2000), format: 'webp' });
    out.push({ src: big.src, alt: e.data.alt ?? e.data.caption, caption: e.data.caption, desc: e.data.desc ?? '', note: e.data.note ?? '', tilt: e.data.tilt });
  }
  return new Response(JSON.stringify(out), { headers: { 'Content-Type': 'application/json' } });
}
