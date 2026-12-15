// The page's address names the work it shows, as #work=<id>, so a work can
// open in a tab of its own and a reload or a restored tab comes back to it.
// #w=<id>, the older form, still opens the work. A link from another device
// (the Mac app's Open on Phone) names it in the query, ?work=<id>, which
// survives the sign-in redirect.

// The work a location hash names, or '' for none.
export function workFromHash(hash: string): string {
  const p = new URLSearchParams(hash.replace(/^#/, ''));
  return p.get('work') || p.get('w') || '';
}

// The hash that names a work; '' for none.
export function workHash(id: string): string {
  return id ? '#work=' + encodeURIComponent(id) : '';
}

// The work the page's address names: its hash first, then ?work=.
export function workFromLocation(search: string, hash: string): string {
  return workFromHash(hash) || new URLSearchParams(search).get('work') || '';
}

// The address to show after signing in: the root, keeping only the work a
// link named (?work=), so a link from another device still opens it once
// the token is pasted.
export function keepWork(search: string, hash: string): string {
  const id = workFromLocation(search, hash);
  return '/' + (id ? '?work=' + encodeURIComponent(id) : '');
}
