import { getDocSitePages } from './docs';
import type { LlmsTxtInput } from './seo';
import { SITE_NAME, STATIC_PAGES, type SitePage } from './site';

const homePage = STATIC_PAGES.filter((page) => page.path === '/');
const policyPages = STATIC_PAGES.filter((page) => page.path !== '/');

export function getSitemapPages(): SitePage[] {
  return [...homePage, ...getDocSitePages(), ...policyPages];
}

export function getLlmsTxtInput(): LlmsTxtInput {
  return {
    name: `${SITE_NAME} (FBS)`,
    summary:
      'Fast Blob Storage (FBS) is a self-hosted, single-node, S3-compatible object storage server written in Go, for homelabs and small-to-medium deployments.',
    details: [
      'Object bytes are stored on the local filesystem (with optional verified Linux NAS mounts and AWS S3 Glacier Flexible Retrieval archive transitions) and metadata lives in SQLite. Writes are staged to a temporary file, synced, and renamed into place before the SQLite metadata commit, so an interrupted upload never becomes a visible object.',
      'FBS does not replicate data between servers and does not implement bucket versioning, ACL operations, or bucket policies through S3 routes.',
      'Source code: https://github.com/i-got-this-faa/fbs'
    ],
    docs: [...homePage, ...getDocSitePages()],
    optional: policyPages
  };
}
