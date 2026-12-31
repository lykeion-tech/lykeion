// Comment positions are UTF-16 offsets into the document, as CodeMirror counts
// them. The stored `line` is where the passage was when the comment was made;
// later edits above it move the passage, so the line is read from the live text.
export function commentLine(text: string, from: number, stored: number): number {
  if (!Number.isInteger(from) || from < 0 || from > text.length) return stored;
  let line = 1;
  for (let i = 0; i < from; i++) {
    const c = text.charCodeAt(i);
    if (c === 13) {
      line++;
      if (text.charCodeAt(i + 1) === 10 && i + 1 < from) i++;
    } else if (c === 10) line++;
  }
  return line;
}

const escapeHtml = (s: string) =>
  s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

// Marks each "@Name" of a mentioned member in rendered, sanitized comment HTML.
// Only text outside tags, links and code is touched.
export function highlightMentions(html: string, names: string[]): string {
  const wanted = [...new Set(names.map((n) => escapeHtml(n.trim())).filter(Boolean))].sort(
    (a, b) => b.length - a.length,
  );
  if (!wanted.length) return html;
  const pattern = new RegExp(
    `(^|[^\\p{L}\\p{N}_@])(@(?:${wanted.map(escapeRegExp).join('|')}))(?![\\p{L}\\p{N}_])`,
    'gu',
  );
  let skip = 0;
  return html
    .split(/(<[^>]*>)/)
    .map((part) => {
      if (part.startsWith('<')) {
        const tag = /^<\/?\s*([a-z0-9]+)/i.exec(part)?.[1]?.toLowerCase();
        if (tag && ['a', 'code', 'pre'].includes(tag)) skip += part.startsWith('</') ? -1 : 1;
        skip = Math.max(0, skip);
        return part;
      }
      if (skip > 0) return part;
      return part.replace(
        pattern,
        (_m, before: string, mention: string) =>
          `${before}<span class="ms-comment-mention">${mention}</span>`,
      );
    })
    .join('');
}
