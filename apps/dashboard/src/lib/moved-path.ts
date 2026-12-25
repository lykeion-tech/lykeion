// Autoresearch moved into Settings. Router redirects cover links; paths saved in
// this browser are rewritten when read, because their readers compare them with
// the address they land on.
export const movedPath = (path: string) =>
  path.replace(/^\/autoresearch(?=[/?#]|$)/, '/settings/autoresearch');
