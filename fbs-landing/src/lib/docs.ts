import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { basename, join, resolve } from 'node:path';
import { marked } from 'marked';
import { codeToHtml } from 'shiki';

export type DocNavItem = {
  slug: string;
  title: string;
  description: string;
};

export type DocHeading = {
  depth: number;
  text: string;
  id: string;
};

export type DocPage = DocNavItem & {
  html: string;
  headings: DocHeading[];
};

export type DocNeighbors = {
  prev: DocNavItem | null;
  next: DocNavItem | null;
};

export type DocNavSection = {
  title: string;
  items: DocNavItem[];
};

const REPO_BLOB_BASE = 'https://github.com/i-got-this-faa/fbs-core/blob/main';
const docsDirectory = resolveDocsDirectory();

const docMeta: Record<string, Omit<DocNavItem, 'slug'>> = {
  README: {
    title: 'Overview',
    description: 'Start here for the fbs-core storage engine, API surfaces, and document map.'
  },
  architecture: {
    title: 'Architecture',
    description: 'Runtime components, request routing, persistence, and consistency boundaries.'
  },
  quickstart: {
    title: 'Quickstart',
    description: 'Run fbs-core, bootstrap the first admin, and make the first S3-compatible requests.'
  },
  configuration: {
    title: 'Configuration',
    description: 'Command-line flags, environment variables, defaults, and validation rules.'
  },
  'setup-and-authentication': {
    title: 'Setup And Authentication',
    description: 'Bootstrap flow, bearer tokens, SigV4 credentials, roles, and development auth.'
  },
  's3-api': {
    title: 'S3 API',
    description: 'Supported S3-compatible endpoints, request behavior, and unsupported operations.'
  },
  'management-api': {
    title: 'Management API',
    description: 'Admin JSON endpoints for metrics, buckets, objects, keys, grants, activity, and public URLs.'
  },
  'storage-and-metadata': {
    title: 'Storage And Metadata',
    description: 'SQLite metadata, disk layout, reconciliation, cache behavior, and multipart internals.'
  },
  operations: {
    title: 'Operations',
    description: 'Startup, backup, cleanup, CORS, public reads, deployment, and troubleshooting.'
  },
  development: {
    title: 'Development',
    description: 'Repository layout, test strategy, local workflows, and implementation conventions.'
  }
};

const navSections: { title: string; slugs: string[] }[] = [
  {
    title: 'Getting Started',
    slugs: ['README', 'quickstart', 'configuration', 'setup-and-authentication']
  },
  {
    title: 'API Reference',
    slugs: ['s3-api', 'management-api']
  },
  {
    title: 'Internals & Operations',
    slugs: ['architecture', 'storage-and-metadata', 'operations', 'development']
  }
];

const navOrder = navSections.flatMap((section) => section.slugs);

marked.setOptions({
  gfm: true,
  breaks: false
});

export function hrefForDoc(slug: string): string {
  return slug === 'README' ? '/docs/' : `/docs/${slug}/`;
}

export function getDocNav(): DocNavItem[] {
  const available = new Set(getDocSlugs());

  return navOrder
    .filter((slug) => available.has(slug))
    .map((slug) => ({
      slug,
      ...(docMeta[slug] ?? {
        title: titleFromSlug(slug),
        description: ''
      })
    }));
}

export function getDocSections(nav: DocNavItem[]): DocNavSection[] {
  const bySlug = new Map(nav.map((item) => [item.slug, item]));

  return navSections
    .map((section) => ({
      title: section.title,
      items: section.slugs
        .map((slug) => bySlug.get(slug))
        .filter((item): item is DocNavItem => item !== undefined)
    }))
    .filter((section) => section.items.length > 0);
}

export function getDocNeighbors(nav: DocNavItem[], currentSlug: string): DocNeighbors {
  const index = nav.findIndex((item) => item.slug === currentSlug);
  if (index === -1) {
    return { prev: null, next: null };
  }

  return {
    prev: index > 0 ? (nav[index - 1] ?? null) : null,
    next: index < nav.length - 1 ? (nav[index + 1] ?? null) : null
  };
}

export function getDocSlugs(): string[] {
  return readdirSync(docsDirectory)
    .filter((file) => file.endsWith('.md'))
    .map((file) => basename(file, '.md'));
}

export async function getDocPage(slug: string): Promise<DocPage> {
  const normalizedSlug = slug === '' || slug === 'index' ? 'README' : slug;
  const markdown = readFileSync(join(docsDirectory, `${normalizedSlug}.md`), 'utf8');
  const rendered = await marked.parse(markdown);
  const highlighted = await highlightCodeBlocks(rendered);
  const publicSlugs = new Set(getDocNav().map((item) => item.slug));
  const linked = normalizeDocLinks(highlighted, publicSlugs);
  const { html, headings } = addHeadingIds(linked);
  const meta = docMeta[normalizedSlug] ?? {
    title: titleFromMarkdown(markdown) ?? titleFromSlug(normalizedSlug),
    description: ''
  };

  return {
    slug: normalizedSlug,
    ...meta,
    html,
    headings
  };
}

function resolveDocsDirectory(): string {
  const candidates = [resolve(process.cwd(), 'docs'), resolve(process.cwd(), '..', 'docs')];
  for (const directory of candidates) {
    if (existsSync(directory)) {
      return directory;
    }
  }

  throw new Error('Unable to find docs directory.');
}

function addHeadingIds(html: string): { html: string; headings: DocHeading[] } {
  const headings: DocHeading[] = [];
  const usedIds = new Map<string, number>();

  const withIds = html.replace(/<h([23])>(.*?)<\/h\1>/g, (_match, depth: string, content: string) => {
    const text = content.replace(/<[^>]+>/g, '').trim();
    const baseId = slugify(text);
    const count = usedIds.get(baseId) ?? 0;
    const id = count === 0 ? baseId : `${baseId}-${count + 1}`;
    usedIds.set(baseId, count + 1);
    headings.push({ depth: Number(depth), text, id });

    return `<h${depth} id="${id}">${content}</h${depth}>`;
  });

  return { html: withIds, headings };
}

function normalizeDocLinks(html: string, availableSlugs: Set<string>): string {
  return html.replace(/href="(\.\.\/|\.\/)?([^"#]+)\.md(#[^"]*)?"/g, (match, prefix: string | undefined, target: string, hash = '') => {
    // Leave absolute HTTP/HTTPS links untouched
    if (/^https?:\/\//i.test(target)) {
      return match;
    }

    if (prefix === '../') {
      return `href="${REPO_BLOB_BASE}/${target}.md${hash}" target="_blank" rel="noreferrer"`;
    }

    if (availableSlugs.has(target)) {
      return `href="${hrefForDoc(target)}${hash}"`;
    }

    return `href="${REPO_BLOB_BASE}/docs/${target}.md${hash}" target="_blank" rel="noreferrer"`;
  });
}

async function highlightCodeBlocks(html: string): Promise<string> {
  const codeBlockPattern = /<pre><code(?: class="language-([^"]+)")?>([\s\S]*?)<\/code><\/pre>/g;
  const parts: string[] = [];
  let lastIndex = 0;

  for (const match of html.matchAll(codeBlockPattern)) {
    const [block, language, encodedCode] = match;
    const index = match.index ?? 0;
    parts.push(html.slice(lastIndex, index));
    parts.push(await highlightCodeBlock(decodeCodeHtml(encodedCode), language));
    lastIndex = index + block.length;
  }

  parts.push(html.slice(lastIndex));
  return parts.join('');
}

async function highlightCodeBlock(code: string, language?: string): Promise<string> {
  const lang = normalizeCodeLanguage(language);
  const trimmedCode = code.replace(/\n$/, '');

  let highlightedHtml: string;
  try {
    highlightedHtml = await codeToHtml(trimmedCode, {
      lang,
      theme: 'github-dark-default'
    });
  } catch {
    highlightedHtml = await codeToHtml(trimmedCode, {
      lang: 'text',
      theme: 'github-dark-default'
    });
  }

  const label = escapeHtmlAttribute(lang);
  const copyPayload = escapeHtmlAttribute(trimmedCode);

  return [
    '<div class="doc-code-block">',
    '<div class="doc-code-header">',
    `<span>${label}</span>`,
    `<button type="button" class="doc-code-copy" data-copy-text="${copyPayload}" aria-label="Copy ${label} code">`,
    '<span data-copy-icon class="inline-flex"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" class="size-3.5" aria-hidden="true"><rect x="9" y="9" width="11" height="11"/><path d="M5 15H4V4h11v1"/></svg></span>',
    '<span data-check-icon hidden class="inline-flex"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" class="size-3.5" aria-hidden="true"><polyline points="4 12.5 9.5 18 20 6"/></svg></span>',
    '<span data-copy-label>Copy</span>',
    '</button>',
    '</div>',
    highlightedHtml,
    '</div>'
  ].join('');
}

function normalizeCodeLanguage(language?: string): string {
  if (!language) {
    return 'text';
  }

  const aliases: Record<string, string> = {
    compose: 'yaml',
    plaintext: 'text',
    sh: 'bash',
    shell: 'bash',
    yml: 'yaml'
  };

  return aliases[language] ?? language;
}

function decodeCodeHtml(value: string): string {
  return value
    .replace(/&amp;/g, '&')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'");
}

function escapeHtmlAttribute(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function titleFromMarkdown(markdown: string): string | null {
  const match = markdown.match(/^#\s+(.+)$/m);
  return match?.[1] ?? null;
}

function titleFromSlug(slug: string): string {
  return slug
    .split('-')
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(' ');
}

function slugify(value: string): string {
  return value
    .toLowerCase()
    .replace(/`/g, '')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}
