// Comment positions are UTF-16 offsets into the document, as CodeMirror counts
// them. The stored `line` is where the passage was when the comment was made;
// later edits above it move the passage, so the line is read from the live text.
export interface LineIndex {
  length: number;
  starts: number[];
}

export function indexLines(text: string): LineIndex {
  const starts = [0];
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c === 13 || c === 10) {
      starts.push(i + 1);
      if (c === 13 && text.charCodeAt(i + 1) === 10) i++;
    }
  }
  return { length: text.length, starts };
}

export function commentLine(index: LineIndex, from: number, stored: number): number {
  if (!Number.isInteger(from) || from < 0 || from > index.length) return stored;
  let lo = 0,
    hi = index.starts.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >>> 1;
    if (index.starts[mid]! <= from) lo = mid;
    else hi = mid - 1;
  }
  return lo + 1;
}

const escapeHtml = (s: string) =>
  s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

const mentionPattern = (names: string[]) =>
  new RegExp(
    `(^|[^\\p{L}\\p{N}_@])(@(?:${names.map(escapeRegExp).join('|')}))(?![\\p{L}\\p{N}_])`,
    'gu',
  );

// Whole names only: "@Adam" does not write a mention of "@Ada".
export function hasMention(body: string, name: string): boolean {
  const trimmed = name.trim();
  return !!trimmed && mentionPattern([trimmed]).test(body);
}

// Marks each "@Name" of a mentioned member in rendered, sanitized comment HTML.
// Only text outside tags, links and code is touched.
export function highlightMentions(html: string, names: string[]): string {
  const wanted = [...new Set(names.map((n) => escapeHtml(n.trim())).filter(Boolean))].sort(
    (a, b) => b.length - a.length,
  );
  if (!wanted.length) return html;
  const pattern = mentionPattern(wanted);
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
