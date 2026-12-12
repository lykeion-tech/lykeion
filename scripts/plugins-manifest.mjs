// Rules for packages/plugins/apps/<slug>.json and catalog.json. Used by scripts/sync-plugins-catalog.mjs.
export const KINDS = ['native', 'oauth', 'key', 'local', 'cli-guided'];
export const CATEGORIES = {
  'writing-references': 'Writing & References',
  'lab-data': 'Lab & Data',
  storage: 'Storage',
  productivity: 'Productivity',
  'code-comms': 'Code & Comms',
};
const SLUG = /^[a-z0-9][a-z0-9-]{0,40}$/;
const HEADER = /^[A-Za-z0-9-]+$/;
const SECRET_NAME = /(KEY|SECRET|TOKEN|PASSWORD)/i;

function exact(value, allowed, path, errors) {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    errors.push(path + ' must be an object');
    return false;
  }
  for (const key of Object.keys(value)) if (!allowed.includes(key)) errors.push(path + ' has unknown key "' + key + '"');
  return true;
}
function text(value, min, max, path, errors) {
  if (typeof value !== 'string' || value.length < min || value.length > max) errors.push(path + ' must be ' + min + '-' + max + ' characters');
}
function list(value, min, max, path, errors, each) {
  if (!Array.isArray(value) || value.length < min || value.length > max) {
    errors.push(path + ' must have ' + min + '-' + max + ' items');
    return;
  }
  value.forEach((item, i) => each(item, path + '[' + i + ']'));
}
function publicHttps(value, path, errors, allowTenant = false) {
  if (!allowTenant && String(value).includes('{tenant}')) {
    errors.push(path + ' must not contain {tenant}');
    return;
  }
  let url;
  try {
    url = new URL(String(value).replace('{tenant}', 'tenant'));
  } catch {
    errors.push(path + ' is not a URL');
    return;
  }
  const host = url.hostname;
  if (url.protocol !== 'https:') errors.push(path + ' must be https');
  if (host === 'localhost' || /^[0-9.]+$/.test(host) || host.includes(':') || !host.includes('.')) errors.push(path + ' must use a public DNS name');
  if (url.username || url.password) errors.push(path + ' must not carry credentials');
}
function tenantPlacement(url, path, errors) {
  const count = url.split('{tenant}').length - 1;
  if (count > 1) errors.push(path + ' may contain {tenant} once');
  const host = url.split('/')[2] || '';
  if (count === 1 && !host.split('.')[0].includes('{tenant}')) errors.push(path + ' may use {tenant} only in the host\'s leftmost label');
  return count;
}

function connection(c, errors) {
  const p = 'connection';
  if (c === null || typeof c !== 'object' || !KINDS.includes(c.kind)) {
    errors.push(p + '.kind must be one of ' + KINDS.join(', '));
    return;
  }
  const strings = (v, path) => text(v, 1, 200, path, errors);
  if (c.kind === 'native') {
    if (exact(c, ['kind', 'settingsTab'], p, errors) && !['communication', 'code'].includes(c.settingsTab)) errors.push(p + '.settingsTab must be communication or code');
  } else if (c.kind === 'oauth') {
    if (!exact(c, ['kind', 'url', 'client', 'tenant', 'requirements'], p, errors)) return;
    publicHttps(c.url, p + '.url', errors, true);
    const tokens = typeof c.url === 'string' ? tenantPlacement(c.url, p + '.url', errors) : 0;
    if (!['dynamic', 'google'].includes(c.client)) errors.push(p + '.client must be dynamic or google');
    if (tokens === 1 && !c.tenant) errors.push(p + '.tenant is required when url contains {tenant}');
    if (tokens === 0 && c.tenant) errors.push(p + '.tenant is only allowed when url contains {tenant}');
    if (c.tenant && exact(c.tenant, ['label', 'hint'], p + '.tenant', errors)) {
      strings(c.tenant.label, p + '.tenant.label');
      strings(c.tenant.hint, p + '.tenant.hint');
    }
    if (c.requirements !== undefined) list(c.requirements, 1, 4, p + '.requirements', errors, strings);
  } else if (c.kind === 'key') {
    if (!exact(c, ['kind', 'url', 'fields'], p, errors)) return;
    publicHttps(c.url, p + '.url', errors);
    list(c.fields, 1, 2, p + '.fields', errors, (f, path) => {
      if (!exact(f, ['id', 'label', 'header', 'prefix', 'hint', 'docsUrl', 'optional'], path, errors)) return;
      if (!/^[A-Za-z][A-Za-z0-9]{0,30}$/.test(f.id || '')) errors.push(path + '.id is invalid');
      strings(f.label, path + '.label');
      if (!HEADER.test(f.header || '')) errors.push(path + '.header is not an HTTP header name');
      if (typeof f.prefix !== 'string') errors.push(path + '.prefix must be a string');
      strings(f.hint, path + '.hint');
      publicHttps(f.docsUrl, path + '.docsUrl', errors);
      if (f.optional !== undefined && typeof f.optional !== 'boolean') errors.push(path + '.optional must be a boolean');
    });
  } else if (c.kind === 'local') {
    if (!exact(c, ['kind', 'command', 'args', 'env', 'secretFields', 'requirements'], p, errors)) return;
    strings(c.command, p + '.command');
    list(c.args, 0, 8, p + '.args', errors, (a, path) => {
      strings(a, path);
      if (/@latest$/.test(a) || a === 'latest') errors.push(path + ' must pin a version, not latest');
    });
    const env = c.env || {};
    for (const [k, v] of Object.entries(env)) {
      if (SECRET_NAME.test(k)) errors.push(p + '.env.' + k + ' looks like a secret; use secretFields');
      if (typeof v !== 'string') errors.push(p + '.env.' + k + ' must be a string');
    }
    list(c.secretFields, 0, 3, p + '.secretFields', errors, (f, path) => {
      if (!exact(f, ['id', 'label', 'env', 'hint', 'docsUrl'], path, errors)) return;
      if (!/^[A-Z][A-Z0-9_]{0,60}$/.test(f.env || '')) errors.push(path + '.env is invalid');
      if (f.env in env) errors.push(path + '.env overlaps the fixed env');
      strings(f.id, path + '.id');
      strings(f.label, path + '.label');
      strings(f.hint, path + '.hint');
      publicHttps(f.docsUrl, path + '.docsUrl', errors);
    });
    list(c.requirements, 1, 4, p + '.requirements', errors, strings);
  } else if (c.kind === 'cli-guided') {
    if (!exact(c, ['kind', 'url', 'supportedClients', 'steps'], p, errors)) return;
    publicHttps(c.url, p + '.url', errors);
    list(c.supportedClients, 1, 12, p + '.supportedClients', errors, strings);
    list(c.steps, 2, 5, p + '.steps', errors, strings);
  }
}

export function validateApp(app, fileSlug) {
  const errors = [];
  if (!exact(app, ['slug', 'name', 'tagline', 'description', 'category', 'creator', 'icon', 'examplePrompts', 'capabilities', 'boundaries', 'policyLinks', 'connection'], 'app', errors)) return errors;
  if (!SLUG.test(app.slug || '')) errors.push('slug is invalid');
  if (app.slug !== fileSlug) errors.push('slug must equal the file name "' + fileSlug + '"');
  text(app.name, 1, 40, 'name', errors);
  text(app.tagline, 1, 60, 'tagline', errors);
  text(app.description, 80, 600, 'description', errors);
  if (/https?:\/\//.test(app.description || '')) errors.push('description must not contain links');
  if (!Object.hasOwn(CATEGORIES, app.category)) errors.push('category must be one of ' + Object.keys(CATEGORIES).join(', '));
  if (exact(app.creator, ['name', 'url'], 'creator', errors)) {
    text(app.creator.name, 1, 40, 'creator.name', errors);
    publicHttps(app.creator.url, 'creator.url', errors);
  }
  if (app.icon !== '/plugins/icons/' + app.slug + '.svg') errors.push('icon must be /plugins/icons/' + app.slug + '.svg');
  list(app.examplePrompts, 3, 3, 'examplePrompts', errors, (s, path) => text(s, 20, 200, path, errors));
  list(app.capabilities, 2, 6, 'capabilities', errors, (s, path) => text(s, 1, 90, path, errors));
  list(app.boundaries, 2, 6, 'boundaries', errors, (s, path) => text(s, 1, 90, path, errors));
  if (exact(app.policyLinks, ['website', 'privacy', 'terms', 'docs'], 'policyLinks', errors)) {
    for (const k of ['website', 'privacy', 'terms', 'docs']) publicHttps(app.policyLinks[k], 'policyLinks.' + k, errors);
  }
  connection(app.connection, errors);
  return errors;
}

export function validateCatalog(catalog, appSlugs, known) {
  const errors = [];
  if (!exact(catalog, ['schemaVersion', 'updatedAt', 'order', 'featured'], 'catalog', errors)) return errors;
  if (catalog.schemaVersion !== 1) errors.push('schemaVersion must be 1');
  if (!/^\d{4}-\d{2}-\d{2}$/.test(catalog.updatedAt || '')) errors.push('updatedAt must be YYYY-MM-DD');
  const order = catalog.order || [];
  for (const slug of appSlugs) if (order.filter((s) => s === slug).length !== 1) errors.push('order must list "' + slug + '" exactly once');
  for (const slug of order) if (!appSlugs.includes(slug)) errors.push('order lists unknown app "' + slug + '"');
  if (exact(catalog.featured, ['teams', 'skills', 'connectors', 'apps'], 'featured', errors)) {
    for (const tab of ['teams', 'skills', 'connectors', 'apps']) {
      const ids = catalog.featured[tab];
      if (!Array.isArray(ids) || ids.length !== 3) errors.push('featured.' + tab + ' must list exactly 3 slugs');
      else for (const id of ids) if (!known[tab].includes(id)) errors.push('featured.' + tab + ' lists unknown slug "' + id + '"');
    }
  }
  return errors;
}
