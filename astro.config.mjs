// @ts-check
import { defineConfig } from 'astro/config';
import mdx from '@astrojs/mdx';
import sitemap from '@astrojs/sitemap';

// The domain is still an open question (see README). Set SITE_URL when deploying.
const site = process.env.SITE_URL ?? 'http://localhost:4321';

export default defineConfig({
  site,
  integrations: [mdx(), sitemap()],
  // `just api` runs the Go backend here; in production it serves the site itself.
  vite: { server: { proxy: { '/api': 'http://localhost:8080' } } },
  build: { inlineStylesheets: 'auto' },
});
