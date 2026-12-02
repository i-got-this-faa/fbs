import assert from 'node:assert/strict';
import { test } from 'node:test';
import { renderDocMarkdown } from './docsMarkdown';

test('keeps literal entities in code snippets and their copy text', async () => {
  const markdown = ['```text', '&lt;section&gt; & "example"', '```'].join('\n');
  const { html } = await renderDocMarkdown(markdown);

  assert.ok(html.includes('data-copy-text="&amp;lt;section&amp;gt; &amp; &quot;example&quot;"'));
  assert.ok(html.includes('&amp;lt;section&amp;gt;'));
});

test('renders heading content and creates plain, unique navigation labels', async () => {
  const markdown = [
    '# Title',
    '## **See [the guide](guide.md)** and <em>notes</em>',
    '### See the guide and notes'
  ].join('\n');
  const { html, headings } = await renderDocMarkdown(markdown);

  assert.deepEqual(headings, [
    { depth: 2, text: 'See the guide and notes', id: 'see-the-guide-and-notes' },
    { depth: 3, text: 'See the guide and notes', id: 'see-the-guide-and-notes-2' }
  ]);
  assert.ok(html.includes(
    '<h2 id="see-the-guide-and-notes"><strong>See <a href="guide.md">the guide</a></strong> and <em>notes</em></h2>'
  ));
  assert.ok(html.includes('<h3 id="see-the-guide-and-notes-2">'));
});
