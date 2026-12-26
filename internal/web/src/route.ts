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

export type SettingsSection = 'workspace' | 'agents' | 'appearance' | 'voice' | 'connections';

// Read the names saved by older web settings and the current sections.
export function settingsSection(value: string): SettingsSection | '' {
  switch (value) {
    case 'use': case 'workspace': return 'workspace';
    case 'models': case 'agents': return 'agents';
    case 'web': case 'connections': return 'connections';
    case 'appearance': case 'voice': return value;
    default: return '';
  }
}

export function settingsFromLocation(search: string, hash: string): SettingsSection | 'machines' | '' {
  const value = new URLSearchParams(hash.replace(/^#/, '')).get('settings') || new URLSearchParams(search).get('settings') || '';
  return value === 'machines' ? value : settingsSection(value);
}

// The address to show after signing in, retaining only a named work or
// settings destination from the link.
export function keepDestination(search: string, hash: string): string {
  const query = new URLSearchParams();
  const id = workFromLocation(search, hash);
  const settings = settingsFromLocation(search, hash);
  if (id) query.set('work', id);
  if (settings) query.set('settings', settings);
  const params = query.toString().replace(/\+/g, '%20');
  return '/' + (params ? '?' + params : '');
}
