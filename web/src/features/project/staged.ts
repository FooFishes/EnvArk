import type { Change, Secret } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { messageFor } from '@/lib/errors';
import type { ChangeMark } from '@/ui';
import { keyPattern } from './dotenv';

/**
 * Unsaved changes to the keys of one environment. They stay in the page until
 * the member saves them (all at once) or discards them.
 */

export type TextType = 'text' | 'multiline';

/** The key a reference points at. */
export interface RefSource {
  secretId: string;
  project: string;
  environment: string;
  folder: string;
  key: string;
}

/** A new value for a key. */
export type ValueDraft =
  | { kind: 'text'; type: TextType; value: string }
  | { kind: 'file'; data: string; name: string; size: number }
  | { kind: 'ref'; source: RefSource }
  | { kind: 'localize' };

export interface Draft {
  /** Row id: the secret id, or `new:N` for a key that does not exist yet. */
  id: string;
  /** Set for keys that exist on the server. */
  secretId?: string;
  /** Version of the key when editing started; sent as expected_version. */
  baseVersion?: number;
  folder: string;
  /** Key name, possibly renamed. */
  key: string;
  /** The new value; absent keeps the current value. */
  value?: ValueDraft;
  deleted?: boolean;
  /** Order of creation; new rows show newest first. */
  seq: number;
}

export interface Staged {
  drafts: Record<string, Draft>;
  seq: number;
}

export const emptyStaged: Staged = { drafts: {}, seq: 0 };

export interface ImportEntry {
  key: string;
  value: string;
}

export type StagedAction =
  /** A new empty row, or a new key with a value (references). */
  | { type: 'add'; folder: string; key?: string; value?: ValueDraft }
  | { type: 'addMany'; items: { folder: string; key: string; value: ValueDraft }[] }
  /** Lines of a .env file: existing names are updated, others created. */
  | { type: 'import'; folder: string; entries: ImportEntry[]; secrets: Secret[] }
  /** Renames or sets the value of a row; value null keeps the current value. */
  | { type: 'edit'; id: string; secret?: Secret; key?: string; value?: ValueDraft | null }
  | { type: 'delete'; secret: Secret }
  /** Takes back a staged deletion and keeps the other changes of the row. */
  | { type: 'undelete'; id: string; secret: Secret }
  | { type: 'revert'; id: string }
  | { type: 'drop'; ids: string[] }
  | { type: 'discard' };

function draftFor(state: Staged, secret: Secret): Draft {
  return (
    state.drafts[secret.id] ?? {
      id: secret.id,
      secretId: secret.id,
      baseVersion: secret.version,
      folder: secret.folder,
      key: secret.key,
      seq: state.seq + 1,
    }
  );
}

function put(state: Staged, d: Draft): Staged {
  return { drafts: { ...state.drafts, [d.id]: d }, seq: Math.max(state.seq, d.seq) };
}

function newDraft(state: Staged, folder: string, key: string, value?: ValueDraft): Draft {
  return { id: `new:${state.seq + 1}`, folder, key, value, seq: state.seq + 1 };
}

/** What an import line will do: create a key or update one with that name. */
export function planImport(
  state: Staged,
  secrets: Secret[],
  folder: string,
  entries: ImportEntry[],
): { key: string; op: 'create' | 'update'; target?: string }[] {
  return entries.map((e) => {
    const existing = secrets.find((s) => {
      if (s.folder !== folder) return false;
      const d = state.drafts[s.id];
      return !d?.deleted && (d?.key ?? s.key) === e.key;
    });
    if (existing) return { key: e.key, op: 'update', target: existing.id };
    const added = Object.values(state.drafts).find(
      (d) => !d.secretId && d.folder === folder && d.key === e.key,
    );
    return { key: e.key, op: 'create', target: added?.id };
  });
}

export function stagedReducer(state: Staged, action: StagedAction): Staged {
  switch (action.type) {
    case 'add':
      return put(state, newDraft(state, action.folder, action.key ?? '', action.value));
    case 'addMany': {
      let next = state;
      for (const it of action.items) next = put(next, newDraft(next, it.folder, it.key, it.value));
      return next;
    }
    case 'import': {
      let next = state;
      const plan = planImport(state, action.secrets, action.folder, action.entries);
      action.entries.forEach((e, i) => {
        const p = plan[i];
        const multiline = e.value.includes('\n');
        if (p?.op === 'update' && p.target) {
          const s = action.secrets.find((x) => x.id === p.target);
          if (!s) return;
          const type: TextType = multiline || s.value_type === 'multiline' ? 'multiline' : 'text';
          next = put(next, { ...draftFor(next, s), value: { kind: 'text', type, value: e.value } });
          return;
        }
        const value: ValueDraft = { kind: 'text', type: multiline ? 'multiline' : 'text', value: e.value };
        const target = p?.target && next.drafts[p.target];
        next = put(next, target ? { ...target, value } : newDraft(next, action.folder, e.key, value));
      });
      return next;
    }
    case 'edit': {
      const base = state.drafts[action.id] ?? (action.secret ? draftFor(state, action.secret) : undefined);
      if (!base) return state;
      const d: Draft = { ...base };
      if (action.key !== undefined) d.key = action.key;
      if (action.value === null) delete d.value;
      else if (action.value !== undefined) d.value = action.value;
      return put(state, d);
    }
    case 'delete':
      return put(state, { ...draftFor(state, action.secret), deleted: true });
    case 'undelete': {
      const d = state.drafts[action.id];
      if (!d) return state;
      if (!d.value && d.key === action.secret.key) return stagedReducer(state, { type: 'revert', id: d.id });
      return put(state, { ...d, deleted: false });
    }
    case 'revert':
    case 'drop': {
      const ids = action.type === 'revert' ? [action.id] : action.ids;
      const drafts = { ...state.drafts };
      for (const id of ids) delete drafts[id];
      return { ...state, drafts };
    }
    case 'discard':
      return { drafts: {}, seq: state.seq };
  }
}

/** The change mark of a row, or null when the draft changes nothing. */
export function markOf(d: Draft | undefined, s: Secret | undefined): ChangeMark | null {
  if (!d) return null;
  if (!d.secretId) return 'added';
  if (!s) return null;
  if (d.deleted) return 'removed';
  if (d.key !== s.key || d.value) return 'modified';
  return null;
}

/** Drafts that change something, oldest first. */
export function changedDrafts(state: Staged, secrets: Map<string, Secret>): Draft[] {
  return Object.values(state.drafts)
    .filter((d) => markOf(d, d.secretId ? secrets.get(d.secretId) : undefined))
    .sort((a, b) => a.seq - b.seq);
}

export interface RowIssue {
  field: 'key' | 'value';
  message: string;
}

/** Problems that keep the changes from being saved, by row id. */
export function validate(state: Staged, secrets: Secret[]): Record<string, RowIssue> {
  const byId = new Map(secrets.map((s) => [s.id, s]));
  const issues: Record<string, RowIssue> = {};
  const names = new Map<string, string[]>();
  const claim = (folder: string, key: string, id: string) => {
    const k = `${folder}\u0000${key}`;
    names.set(k, [...(names.get(k) ?? []), id]);
  };

  for (const s of secrets) {
    const d = state.drafts[s.id];
    if (d?.deleted) continue;
    claim(s.folder, d?.key ?? s.key, s.id);
  }
  for (const d of Object.values(state.drafts)) {
    if (d.secretId) continue;
    claim(d.folder, d.key, d.id);
  }

  for (const d of Object.values(state.drafts)) {
    const s = d.secretId ? byId.get(d.secretId) : undefined;
    if (d.deleted || !markOf(d, s)) continue;
    const renamed = !s || d.key !== s.key;
    if (renamed) {
      if (!d.key) issues[d.id] = { field: 'key', message: tr('键名为空') };
      else if (!keyPattern.test(d.key)) issues[d.id] = { field: 'key', message: messageFor('invalid_key') };
      else if ((names.get(`${d.folder}\u0000${d.key}`)?.length ?? 0) > 1)
        issues[d.id] = { field: 'key', message: tr('键名已存在') };
    }
    if (!issues[d.id] && d.value?.kind === 'file' && !d.value.name) {
      issues[d.id] = { field: 'value', message: tr('未选择文件') };
    }
  }
  return issues;
}

function valueFields(v: ValueDraft): Partial<Change> {
  switch (v.kind) {
    case 'text':
      return { value_type: v.type, value: v.value };
    case 'file':
      return { value_type: 'file', file: v.data, file_name: v.name };
    case 'ref':
      return { value_type: 'text', ref_secret_id: v.source.secretId };
    case 'localize':
      return { localize: true };
  }
}

/**
 * The request body for applyChanges, and the row id of each change so that
 * field errors (body.changes[2].key) can be shown on their row.
 */
export function buildChanges(state: Staged, secrets: Secret[]): { changes: Change[]; rows: string[] } {
  const byId = new Map(secrets.map((s) => [s.id, s]));
  const changes: Change[] = [];
  const rows: string[] = [];
  for (const d of changedDrafts(state, byId)) {
    const s = d.secretId ? byId.get(d.secretId) : undefined;
    if (!s) {
      changes.push({
        op: 'create',
        folder: d.folder,
        key: d.key,
        ...valueFields(d.value ?? { kind: 'text', type: 'text', value: '' }),
      });
    } else if (d.deleted) {
      changes.push({ op: 'delete', secret_id: s.id, expected_version: d.baseVersion ?? s.version });
    } else {
      changes.push({
        op: 'update',
        secret_id: s.id,
        expected_version: d.baseVersion ?? s.version,
        ...(d.key !== s.key ? { key: d.key } : {}),
        ...(d.value ? valueFields(d.value) : {}),
      });
    }
    rows.push(d.id);
  }
  return { changes, rows };
}

/** Index and field of an error location such as body.changes[2].key. */
export function parseLocation(location: string): { index: number; field: string } | null {
  const m = /^body\.changes\[(\d+)\](?:\.(\w+))?/.exec(location);
  if (!m) return null;
  return { index: Number(m[1]), field: m[2] ?? '' };
}
