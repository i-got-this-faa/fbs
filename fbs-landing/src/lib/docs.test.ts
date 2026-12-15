import assert from 'node:assert/strict';
import { test } from 'node:test';
import { getDocNav, getDocPage, getDocSitePages, navLabelForDoc } from './docs';

test('the MinIO alternatives page is listed in the docs navigation with a short label', () => {
  const item = getDocNav().find((doc) => doc.slug === 'minio-alternatives');

  assert.ok(item);
  assert.equal(navLabelForDoc(item), 'MinIO Alternatives');
  assert.ok(item.title.includes('Garage, SeaweedFS And RustFS'));
});

test('docs without a nav label fall back to their title', () => {
  const item = getDocNav().find((doc) => doc.slug === 'quickstart');

  assert.ok(item);
  assert.equal(navLabelForDoc(item), 'Quickstart');
});

test('doc site pages use public docs URLs', () => {
  const paths = getDocSitePages().map((page) => page.path);

  assert.ok(paths.includes('/docs/'));
  assert.ok(paths.includes('/docs/minio-alternatives/'));
});

test('the MinIO alternatives page links to other docs with site URLs', async () => {
  const page = await getDocPage('minio-alternatives');

  assert.ok(page.html.includes('href="/docs/quickstart/"'));
  assert.ok(page.html.includes('href="/docs/storage-and-metadata/#object-writes"'));
});
