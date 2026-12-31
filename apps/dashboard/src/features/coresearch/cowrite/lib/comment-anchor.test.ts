import { expect, it } from 'vitest';
import { commentLine, highlightMentions } from './comment-anchor';

it('reads a comment line from its live UTF-16 position', () => {
  const text = '\\documentclass{article}\n\\begin{document}\nA 😀 line\nTarget passage\n';
  const from = text.indexOf('Target');
  expect(commentLine(text, from, 1)).toBe(4);
  // Lines inserted above move the passage down; the stored line stays behind.
  const moved = 'new\nnew\n' + text;
  expect(commentLine(moved, from + 8, 4)).toBe(6);
  // CRLF counts as one break, as in CodeMirror.
  expect(commentLine('a\r\nb\r\nc', 6, 1)).toBe(3);
  expect(commentLine('abc', 99, 2)).toBe(2);
});

it('marks @mentions of mentioned members in rendered comment HTML', () => {
  expect(
    highlightMentions('<p>Please @Diego Marono (PI) and @Maya Lin check</p>\n', [
      'Diego Marono (PI)',
      'Maya Lin',
    ]),
  ).toBe(
    '<p>Please <span class="ms-comment-mention">@Diego Marono (PI)</span> and <span class="ms-comment-mention">@Maya Lin</span> check</p>\n',
  );
  // Names that are not mentioned, code and links stay as they are.
  expect(highlightMentions('<p>@Someone else <code>@Maya Lin</code></p>', ['Maya Lin'])).toBe(
    '<p>@Someone else <code>@Maya Lin</code></p>',
  );
  expect(highlightMentions('<p>mail a@Maya Lin</p>', ['Maya Lin'])).toBe('<p>mail a@Maya Lin</p>');
  expect(highlightMentions('<p>@A&amp;B</p>', ['A&B'])).toBe(
    '<p><span class="ms-comment-mention">@A&amp;B</span></p>',
  );
});
