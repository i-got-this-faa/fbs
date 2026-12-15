import assert from 'node:assert/strict';
import { test } from 'node:test';
import { buildLlmsTxt, buildSitemapXml, canonicalUrl } from './seo';

const SITE = 'https://fbs.faaa.me';

test('canonical URLs use the site host and a trailing slash for pages', () => {
  assert.equal(canonicalUrl('/', SITE), 'https://fbs.faaa.me/');
  assert.equal(canonicalUrl('/docs/quickstart', SITE), 'https://fbs.faaa.me/docs/quickstart/');
  assert.equal(canonicalUrl('/docs/quickstart/', SITE), 'https://fbs.faaa.me/docs/quickstart/');
});

test('canonical URLs keep file paths and drop query strings and fragments', () => {
  assert.equal(canonicalUrl('/llms.txt', SITE), 'https://fbs.faaa.me/llms.txt');
  assert.equal(canonicalUrl('/docs/?ref=x#top', SITE), 'https://fbs.faaa.me/docs/');
});

test('sitemap lists every page as an absolute, escaped URL', () => {
  const xml = buildSitemapXml(
    [
      { path: '/', title: 'Home', description: '' },
      { path: '/docs/a&b/', title: 'A', description: '' }
    ],
    SITE
  );

  assert.ok(xml.startsWith('<?xml version="1.0" encoding="UTF-8"?>'));
  assert.ok(xml.includes('<loc>https://fbs.faaa.me/</loc>'));
  assert.ok(xml.includes('<loc>https://fbs.faaa.me/docs/a&amp;b/</loc>'));
});

test('llms.txt has a title, summary, and linked doc sections', () => {
  const text = buildLlmsTxt(
    {
      name: 'FBS',
      summary: 'Object storage.',
      details: ['Details.', 'More details.'],
      docs: [{ path: '/docs/', title: 'Overview', description: 'Start here.' }],
      optional: [{ path: '/terms/', title: 'Terms', description: '' }]
    },
    SITE
  );

  assert.ok(text.startsWith('# FBS\n\n> Object storage.\n\nDetails.\n\nMore details.\n'));
  assert.ok(text.includes('## Docs\n\n- [Overview](https://fbs.faaa.me/docs/): Start here.\n'));
  assert.ok(text.includes('## Optional\n\n- [Terms](https://fbs.faaa.me/terms/)\n'));
});
