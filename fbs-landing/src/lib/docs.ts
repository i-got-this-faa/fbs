import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { basename, join, resolve } from 'node:path';
import { renderDocMarkdown, type DocHeading } from './docsMarkdown';
import type { SitePage } from './site';

export type { DocHeading } from './docsMarkdown';

export type DocNavItem = {
  slug: string;
  title: string;
  description: string;
  navLabel?: string;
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

const REPO_BLOB_BASE = 'https://github.com/i-got-this-faa/fbs/blob/main';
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
  'minio-alternatives': {
    title: 'MinIO Alternatives for a Single Server: FBS vs. Garage, SeaweedFS, and RustFS',
    navLabel: 'MinIO Alternatives',
    description:
      'Side-by-side comparison of Fast Blob Storage, Garage, SeaweedFS, and RustFS for replacing archived MinIO on a single server: licensing, footprint, S3 compatibility, replication, and web UIs.'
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
  'nas-storage': {
    title: 'NAS Storage',
    description: 'Routing S3 storage classes such as STANDARD_IA to verified Linux NAS mounts.'
  },
  'lifecycle-transitions': {
    title: 'Lifecycle Transitions',
    description: 'Online bucket lifecycle rules for transitioning objects to STANDARD_IA.'
  },
  'archive-restores': {
    title: 'Archive Restores',
    description: 'AWS S3 Glacier Flexible Retrieval lifecycle transitions and RestoreObject staging.'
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
    slugs: ['README', 'minio-alternatives', 'quickstart', 'configuration', 'setup-and-authentication']
  },
  {
    title: 'API Reference',
    slugs: ['s3-api', 'management-api']
  },
  {
    title: 'Internals & Operations',
    slugs: [
      'architecture',
      'storage-and-metadata',
      'nas-storage',
      'lifecycle-transitions',
      'archive-restores',
      'operations',
      'development'
    ]
  }
];

const navOrder = navSections.flatMap((section) => section.slugs);

export function navLabelForDoc(item: DocNavItem): string {
  return item.navLabel ?? item.title;
}

export function getDocSitePages(): SitePage[] {
  return getDocNav().map((item) => ({
    path: hrefForDoc(item.slug),
    title: item.title,
    description: item.description
  }));
}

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
  const { html, headings } = await renderDocMarkdown(markdown);
  const publicSlugs = new Set(getDocNav().map((item) => item.slug));
  const meta = docMeta[normalizedSlug] ?? {
    title: titleFromMarkdown(markdown) ?? titleFromSlug(normalizedSlug),
    description: ''
  };

  return {
    slug: normalizedSlug,
    ...meta,
    html: normalizeDocLinks(html, publicSlugs),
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
