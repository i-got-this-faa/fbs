import type { SitePage } from './site';

export type LlmsTxtInput = {
  name: string;
  summary: string;
  details: string[];
  docs: SitePage[];
  optional: SitePage[];
};

export function canonicalUrl(pathname: string, siteUrl: string): string {
  const url = new URL(pathname, siteUrl);
  const lastSegment = url.pathname.split('/').pop() ?? '';
  if (!url.pathname.endsWith('/') && !lastSegment.includes('.')) {
    url.pathname = `${url.pathname}/`;
  }
  url.search = '';
  url.hash = '';
  return url.toString();
}

export function buildSitemapXml(pages: SitePage[], siteUrl: string): string {
  const entries = pages.map((page) => `  <url><loc>${escapeXml(canonicalUrl(page.path, siteUrl))}</loc></url>`);

  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">',
    ...entries,
    '</urlset>',
    ''
  ].join('\n');
}

export function buildLlmsTxt(input: LlmsTxtInput, siteUrl: string): string {
  return [
    `# ${input.name}`,
    '',
    `> ${input.summary}`,
    '',
    ...input.details.flatMap((paragraph, index) => (index === 0 ? [paragraph] : ['', paragraph])),
    '',
    '## Docs',
    '',
    ...input.docs.map((page) => formatLlmsLink(page, siteUrl)),
    '',
    '## Optional',
    '',
    ...input.optional.map((page) => formatLlmsLink(page, siteUrl)),
    ''
  ].join('\n');
}

function formatLlmsLink(page: SitePage, siteUrl: string): string {
  const link = `- [${page.title}](${canonicalUrl(page.path, siteUrl)})`;
  return page.description ? `${link}: ${page.description}` : link;
}

function escapeXml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&apos;');
}
