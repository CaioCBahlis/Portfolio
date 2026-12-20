import { defineCollection } from 'astro:content';
import { glob, file } from 'astro/loaders';
import { z } from 'astro/zod';

/**
 * Content model from the v1 plan: you edit these files, never the components.
 * Anything in [square brackets] is a placeholder from the v42 design.
 */

const link = z.string().optional();

const experience = defineCollection({
  loader: glob({ pattern: '**/*.md', base: './src/content/experience' }),
  schema: ({ image }) =>
    z.object({
      order: z.number(),
      company: z.string(),
      role: z.string(),
      start: z.string(),
      end: z.string().optional(), // "now", a year, or leave out for a single year
      logo: image().optional(),
      logoFit: z.enum(['contain', 'cover']).default('contain'),
      /** Short text on the record's centre label, one line per item. */
      label: z.array(z.string()).min(1).max(3),
      disc: z.enum(['gold', 'silver']).default('gold'),
      accent: z.enum(['ink', 'orange']).default('ink'),
      featured: z.boolean().default(false),
      plaque: z.object({ presentedTo: z.string(), line: z.string() }).optional(),
      tilt: z.number().default(0),
      oneLiner: z.string(),
      tags: z.array(z.string()).default([]),
      bullets: z.array(z.string()).max(6).default([]),
      numbers: z.array(z.object({ value: z.string(), label: z.string() })).max(4).default([]),
      photo: image().optional(),
      photoAlt: z.string().optional(),
      links: z.object({ company: link, resume: link }).default({}),
    }),
});

const projects = defineCollection({
  loader: glob({ pattern: '**/*.{md,mdx}', base: './src/content/projects' }),
  schema: ({ image }) =>
    z.object({
      order: z.number(),
      name: z.string(),
      oneLiner: z.string(),
      status: z.string(),
      year: z.string().optional(),
      /** How the book looks on the shelf. */
      cover: z.enum(['terminal', 'club', 'grid', 'oval', 'sun', 'notebook', 'soon']),
      tags: z.array(z.string()).default([]),
      links: z.object({ demo: link, code: link, writeup: link }).default({}),
      /** The part of the notebook that is different for every project. */
      exhibit: z.enum(['repl', 'site', 'rack', 'chat', 'tracklist', 'gallery', 'whiteboard']),
      /** Exhibit data. Only the fields for the chosen exhibit are used. */
      session: z.array(z.object({ in: z.string(), out: z.string() })).default([]),
      examples: z.array(z.string()).default([]),
      siteUrl: z.string().optional(),
      rack: z.array(z.object({ name: z.string(), detail: z.string() })).default([]),
      chat: z.array(z.object({ from: z.enum(['bot', 'you']), text: z.string() })).default([]),
      tracklist: z.array(z.object({ side: z.string(), title: z.string(), text: z.string() })).default([]),
      whiteboard: z.array(z.string()).default([]),
      gallery: z.array(image()).default([]),
      numbers: z.array(z.object({ value: z.string(), label: z.string() })).max(4).default([]),
    }),
});

const blog = defineCollection({
  loader: glob({ pattern: '**/*.{md,mdx}', base: './src/content/blog' }),
  schema: ({ image }) =>
    z.object({
      title: z.string(),
      date: z.coerce.date(),
      summary: z.string(),
      cover: image().optional(),
      coverAlt: z.string().optional(),
      draft: z.boolean().default(false),
    }),
});

const photos = defineCollection({
  loader: file('./src/content/photos/photos.yaml'),
  schema: z.object({
    file: z.string().optional(), // a file name in src/assets/photos/
    alt: z.string().optional(),
    caption: z.string(),
    desc: z.string().optional(), // a short description shown when the polaroid is opened
    note: z.string().optional(), // the handwritten note on the opened polaroid
    tilt: z.number().default(0),
  }),
});

const site = defineCollection({
  loader: glob({ pattern: '**/*.yaml', base: './src/content/site' }),
  schema: z.object({
    name: z.string(),
    title: z.string(),
    description: z.string(),
    currentlyBuilding: z.string(),
    heroCommands: z.array(z.string()).min(1).max(6),
    email: z.string(),
    socials: z.object({ linkedin: z.string(), github: z.string() }),
    resume: z.string(),
    about: z.object({
      facts: z.array(z.object({ label: z.string(), value: z.string() })),
      lead: z.string(),
      paragraphs: z.array(z.string()),
      interests: z.array(z.object({ name: z.string(), note: z.string() })),
      photoCaption: z.string(),
    }),
  }),
});

export const collections = { experience, projects, blog, photos, site };
