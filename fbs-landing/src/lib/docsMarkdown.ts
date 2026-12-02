import { Marked, TextRenderer, type Token } from 'marked';
import { codeToHtml } from 'shiki';

export type DocHeading = {
  depth: number;
  text: string;
  id: string;
};

export async function renderDocMarkdown(markdown: string) {
  const headings: DocHeading[] = [];
  const usedIds = new Map<string, number>();
  const codeBlocks = new WeakMap<Token, string>();

  const parser = new Marked({
    async: true,
    gfm: true,
    async walkTokens(token) {
      if (token.type === 'code' && typeof token.text === 'string') {
        const language = typeof token.lang === 'string' ? token.lang.trim().split(/\s+/, 1)[0] : undefined;
        codeBlocks.set(token, await highlightCodeBlock(token.text, language));
      }
    },
    renderer: {
      code(token) {
        return codeBlocks.get(token) ?? false;
      },
      heading({ tokens, depth }) {
        if (depth !== 2 && depth !== 3) return false;

        const textRenderer = new TextRenderer();
        textRenderer.html = () => '';
        textRenderer.image = () => '';
        const nestedText = ({ tokens }: { tokens: Token[] }) =>
          this.parser.parseInline(tokens, textRenderer);
        textRenderer.strong = nestedText;
        textRenderer.em = nestedText;
        textRenderer.del = nestedText;
        textRenderer.link = nestedText;

        const text = this.parser.parseInline(tokens, textRenderer).trim();
        const baseId = slugify(text);
        const count = usedIds.get(baseId) ?? 0;
        const id = count === 0 ? baseId : `${baseId}-${count + 1}`;
        usedIds.set(baseId, count + 1);
        headings.push({ depth, text, id });

        return `<h${depth} id="${id}">${this.parser.parseInline(tokens)}</h${depth}>\n`;
      }
    }
  });

  const html = await parser.parse(markdown, { async: true });
  return { html, headings };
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

function escapeHtmlAttribute(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function slugify(value: string): string {
  return value
    .toLowerCase()
    .replace(/`/g, '')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}
