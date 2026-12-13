/**
 * Path policy scopes: 环境:路径. Mirrors the server's parser so the form can
 * reject a malformed scope before asking for a preview.
 *
 *   prod:/*          every key in prod
 *   prod:/ai/*       keys in /ai and its subfolders
 *   *:/ai/*          the same in every environment
 *   prod:/ai/OPENAI  one key
 */
export interface Scope {
  /** Environment name, or "*". */
  env: string;
  /** Folder the pattern starts at, "/" for the root. */
  folder: string;
  /** A single key; empty when the pattern covers a subtree. */
  key: string;
}

const namePattern = /^[a-z0-9][a-z0-9-]{0,62}$/;
const keyPattern = /^[A-Za-z_][A-Za-z0-9_]{0,254}$/;

export function validFolder(path: string): boolean {
  if (path === '/') return true;
  if (!path.startsWith('/') || path.endsWith('/') || path.length > 255) return false;
  return path
    .slice(1)
    .split('/')
    .every((seg) => namePattern.test(seg));
}

/** Parses a scope, or returns null when it is malformed. */
export function parseScope(text: string): Scope | null {
  const s = text.trim();
  const i = s.indexOf(':');
  if (i <= 0) return null;
  const env = s.slice(0, i);
  const path = s.slice(i + 1);
  if (!path.startsWith('/')) return null;
  if (env !== '*' && !namePattern.test(env)) return null;
  if (path === '/*') return { env, folder: '/', key: '' };
  if (path.endsWith('/*')) {
    const folder = path.slice(0, -2);
    return validFolder(folder) ? { env, folder, key: '' } : null;
  }
  const j = path.lastIndexOf('/');
  const folder = path.slice(0, j) || '/';
  const key = path.slice(j + 1);
  return validFolder(folder) && keyPattern.test(key) ? { env, folder, key } : null;
}

export function scopeString(s: Scope): string {
  if (s.key) return s.folder === '/' ? `${s.env}:/${s.key}` : `${s.env}:${s.folder}/${s.key}`;
  return s.folder === '/' ? `${s.env}:/*` : `${s.env}:${s.folder}/*`;
}

/** Whether folder is base or one of its descendants. */
export function isWithin(folder: string, base: string): boolean {
  return base === '/' || folder === base || folder.startsWith(`${base}/`);
}

/** Whether a key in env/folder is in scope. */
export function scopeMatches(s: Scope, env: string, folder: string, key: string): boolean {
  if (s.env !== '*' && s.env !== env) return false;
  if (s.key) return s.folder === folder && s.key === key;
  return isWithin(folder, s.folder);
}

/** Named project resources a policy may cover besides secret paths. */
export type ResourceKind = 'kms' | 'cert' | 'tpl' | 'db';

/**
 * The kind of resource a scope names (kms:* or kms:<key name>, cert:* or
 * cert:<certificate name>, tpl:* or tpl:<template name>, db:* or
 * db:<connection name>), or null for a
 * secret path scope.
 */
export function resourceKind(text: string): ResourceKind | null {
  const s = text.trim();
  if (s.includes('/')) return null;
  if (s.startsWith('kms:')) return 'kms';
  if (s.startsWith('cert:')) return 'cert';
  if (s.startsWith('tpl:')) return 'tpl';
  if (s.startsWith('db:')) return 'db';
  return null;
}

/** The kind and name a resource scope names, the name "*" for every one, or null when malformed. */
export function parseResourceScope(text: string): { kind: ResourceKind; name: string } | null {
  const s = text.trim();
  const kind = resourceKind(s);
  if (!kind) return null;
  const name = s.slice(kind.length + 1);
  return name === '*' || namePattern.test(name) ? { kind, name } : null;
}

/** Splits a stored scope for display: the environment and the path after it. */
export function splitScope(scope: string): { env: string; path: string } {
  const i = scope.indexOf(':');
  return i < 0 ? { env: '', path: scope } : { env: scope.slice(0, i), path: scope.slice(i + 1) };
}
