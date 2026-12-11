import { describe, expect, it } from 'vitest';
import type { Secret } from '@/api/gen/types.gen';
import {
  buildChanges,
  changedDrafts,
  emptyStaged,
  markOf,
  parseLocation,
  planImport,
  type Staged,
  type StagedAction,
  stagedReducer,
  validate,
} from './staged';

function secret(id: string, folder: string, key: string, extra: Partial<Secret> = {}): Secret {
  return {
    id,
    folder,
    key,
    version: 3,
    value_type: 'text',
    file_name: null,
    size: 10,
    referrer_count: 0,
    updated: { at: '2026-12-01T00:00:00Z', by: 'bob' },
    can: { read: true, write: true, delete: true, rollback: true },
    ...extra,
  };
}

const secrets = [
  secret('s1', '/db', 'DATABASE_URL'),
  secret('s2', '/db', 'DATABASE_POOL_SIZE', { version: 7 }),
  secret('s3', '/', 'LOG_LEVEL'),
];
const byId = new Map(secrets.map((s) => [s.id, s]));

const run = (...actions: StagedAction[]) => actions.reduce<Staged>(stagedReducer, emptyStaged);

describe('stagedReducer', () => {
  it('adds an empty row and edits it', () => {
    let st = run({ type: 'add', folder: '/db' });
    const id = Object.keys(st.drafts)[0] ?? '';
    st = stagedReducer(st, {
      type: 'edit',
      id,
      key: 'PG_SSL',
      value: { kind: 'text', type: 'text', value: 'on' },
    });
    const d = st.drafts[id];
    expect(d).toMatchObject({ folder: '/db', key: 'PG_SSL', value: { value: 'on' } });
    expect(markOf(d, undefined)).toBe('added');
  });

  it('marks a modified key and keeps the version editing started from', () => {
    const s1 = secrets[0] as Secret;
    const st = run({ type: 'edit', id: 's1', secret: s1, value: { kind: 'text', type: 'text', value: 'x' } });
    expect(st.drafts.s1).toMatchObject({ secretId: 's1', baseVersion: 3, key: 'DATABASE_URL' });
    expect(markOf(st.drafts.s1, s1)).toBe('modified');
  });

  it('treats an edit that changes nothing as no change', () => {
    const s1 = secrets[0] as Secret;
    let st = run({ type: 'edit', id: 's1', secret: s1, value: { kind: 'text', type: 'text', value: 'x' } });
    st = stagedReducer(st, { type: 'edit', id: 's1', value: null });
    expect(markOf(st.drafts.s1, s1)).toBeNull();
    expect(changedDrafts(st, byId)).toEqual([]);
  });

  it('stages a deletion and reverts it', () => {
    const s3 = secrets[2] as Secret;
    let st = run({ type: 'delete', secret: s3 });
    expect(markOf(st.drafts.s3, s3)).toBe('removed');
    st = stagedReducer(st, { type: 'revert', id: 's3' });
    expect(st.drafts.s3).toBeUndefined();
  });

  it('takes back a deletion but keeps the other changes of the row', () => {
    const s1 = secrets[0] as Secret;
    let st = run(
      { type: 'edit', id: 's1', secret: s1, key: 'PG_URL' },
      { type: 'delete', secret: s1 },
      { type: 'undelete', id: 's1', secret: s1 },
    );
    expect(st.drafts.s1).toMatchObject({ key: 'PG_URL', deleted: false });
    expect(markOf(st.drafts.s1, s1)).toBe('modified');

    st = run({ type: 'delete', secret: s1 }, { type: 'undelete', id: 's1', secret: s1 });
    expect(st.drafts.s1).toBeUndefined();
  });

  it('discards every change', () => {
    const st = run(
      { type: 'add', folder: '/' },
      { type: 'delete', secret: secrets[0] as Secret },
      { type: 'discard' },
    );
    expect(st.drafts).toEqual({});
  });

  it('imports lines as updates of existing names and new keys', () => {
    const entries = [
      { key: 'LOG_LEVEL', value: 'warn' },
      { key: 'NEW_ONE', value: 'a\nb' },
    ];
    expect(planImport(emptyStaged, secrets, '/', entries).map((p) => p.op)).toEqual(['update', 'create']);
    const st = run({ type: 'import', folder: '/', entries, secrets });
    expect(st.drafts.s3?.value).toEqual({ kind: 'text', type: 'text', value: 'warn' });
    const added = Object.values(st.drafts).find((d) => !d.secretId);
    expect(added).toMatchObject({ key: 'NEW_ONE', folder: '/', value: { type: 'multiline', value: 'a\nb' } });
  });
});

describe('validate', () => {
  it('finds names that already exist in the folder', () => {
    let st = run({ type: 'add', folder: '/db', key: 'DATABASE_URL' });
    const id = Object.keys(st.drafts)[0] ?? '';
    expect(validate(st, secrets)[id]).toEqual({ field: 'key', message: '键名已存在' });

    // The same name in another folder is fine.
    st = stagedReducer(st, { type: 'edit', id, key: 'LOG_LEVEL' });
    expect(validate(st, secrets)[id]).toBeUndefined();

    // A name freed by a deletion can be reused.
    st = run(
      { type: 'delete', secret: secrets[0] as Secret },
      { type: 'add', folder: '/db', key: 'DATABASE_URL' },
    );
    expect(Object.keys(validate(st, secrets))).toEqual([]);
  });

  it('flags renames onto another key, duplicate new rows and bad names', () => {
    const st = run(
      { type: 'edit', id: 's2', secret: secrets[1] as Secret, key: 'DATABASE_URL' },
      { type: 'add', folder: '/', key: 'DUP' },
      { type: 'add', folder: '/', key: 'DUP' },
      { type: 'add', folder: '/', key: '1BAD' },
      { type: 'add', folder: '/', key: '' },
    );
    const issues = validate(st, secrets);
    expect(issues.s2?.message).toBe('键名已存在');
    const fresh = Object.values(st.drafts).filter((d) => !d.secretId);
    expect(fresh.map((d) => issues[d.id]?.message)).toEqual([
      '键名已存在',
      '键名已存在',
      '仅限字母、数字与下划线，不能以数字开头',
      '键名为空',
    ]);
  });
});

describe('buildChanges', () => {
  it('builds the request body with one change per row', () => {
    const st = run(
      {
        type: 'edit',
        id: 's1',
        secret: secrets[0] as Secret,
        value: { kind: 'text', type: 'text', value: 'pg://' },
      },
      { type: 'edit', id: 's2', secret: secrets[1] as Secret, key: 'POOL_SIZE' },
      { type: 'delete', secret: secrets[2] as Secret },
      {
        type: 'add',
        folder: '/db',
        key: 'CERT',
        value: { kind: 'file', data: 'YWJj', name: 'ca.pem', size: 3 },
      },
      {
        type: 'add',
        folder: '/db',
        key: 'OPENAI_API_KEY',
        value: {
          kind: 'ref',
          source: {
            secretId: 'src',
            project: 'shared',
            environment: 'prod',
            folder: '/ai',
            key: 'OPENAI_API_KEY',
          },
        },
      },
    );
    const { changes, rows } = buildChanges(st, secrets);
    expect(changes).toEqual([
      { op: 'update', secret_id: 's1', expected_version: 3, value_type: 'text', value: 'pg://' },
      { op: 'update', secret_id: 's2', expected_version: 7, key: 'POOL_SIZE' },
      { op: 'delete', secret_id: 's3', expected_version: 3 },
      { op: 'create', folder: '/db', key: 'CERT', value_type: 'file', file: 'YWJj', file_name: 'ca.pem' },
      { op: 'create', folder: '/db', key: 'OPENAI_API_KEY', value_type: 'text', ref_secret_id: 'src' },
    ]);
    expect(rows.slice(0, 3)).toEqual(['s1', 's2', 's3']);
  });

  it('turns a reference into a local value', () => {
    const ref = secret('r1', '/', 'SHARED', {
      ref: {
        broken: false,
        environment: 'prod',
        folder: '/ai',
        key: 'K',
        label: 'shared.prod.K',
        project: 'shared',
        secret_id: 'src',
      },
    });
    const st = run({ type: 'edit', id: 'r1', secret: ref, value: { kind: 'localize' } });
    expect(buildChanges(st, [ref]).changes).toEqual([
      { op: 'update', secret_id: 'r1', expected_version: 3, localize: true },
    ]);
  });

  it('reads error locations', () => {
    expect(parseLocation('body.changes[2].key')).toEqual({ index: 2, field: 'key' });
    expect(parseLocation('body.changes[0]')).toEqual({ index: 0, field: '' });
    expect(parseLocation('body.name')).toBeNull();
  });
});
