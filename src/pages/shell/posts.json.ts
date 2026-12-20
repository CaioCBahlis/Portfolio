// Read once by the admin page's "Import existing posts" button, then unused.
import { getCollection } from 'astro:content';

export async function GET() {
  const posts = await getCollection('blog');
  const out = posts.map((p) => ({ slug: p.id, title: p.data.title, summary: p.data.summary, markdown: p.body ?? '', date: p.data.date, draft: p.data.draft }));
  return new Response(JSON.stringify(out), { headers: { 'Content-Type': 'application/json' } });
}
