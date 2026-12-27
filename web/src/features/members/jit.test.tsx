import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import type { MetaOutputBody } from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { server } from '@/test/setup';
import { renderMembers, serveMembers } from './testing';

serveMembers();

const JIT = `/o/${ORG}/members/jit`;
const POLICIES = `/o/${ORG}/members/policies`;

beforeEach(() => {
  server.use(
    http.get('/api/v1/meta', () =>
      HttpResponse.json<MetaOutputBody>({
        version: 'dev (mock)',
        api_version: 1,
        initialized: db.initialized,
        sealed: false,
        registration: false,
        capabilities: ['secrets', 'secret_references', 'audit', 'org_settings', 'members', 'jit'],
      }),
    ),
  );
});

const rowOf = async (text: string) => {
  const cell = await screen.findByText(text, {}, { timeout: 3000 });
  const row = cell.closest('tr');
  if (!row) throw new Error(`no row ${text}`);
  return row;
};

describe('临时授权', () => {
  it('lists temporary grants, soonest first, with when they are taken back', async () => {
    renderMembers(JIT);
    const group = (
      await screen.findByText(/^4 小时后到期，单次有效，已使用 1 \/ \d+$/, {}, { timeout: 3000 })
    ).closest('tr');
    if (!group) throw new Error('no row');
    expect(within(group).getByText('运维组')).toBeTruthy();
    const bob = await rowOf('2 天后到期');
    expect(within(bob).getByText('bob')).toBeTruthy();
    expect(within(bob).getByText('alice')).toBeTruthy();
    const rows = within(screen.getByRole('table')).getAllByRole('row');
    expect(rows).toHaveLength(3);
    expect(rows[1]?.textContent).toContain('运维组');
  });

  it('takes a grant back early', async () => {
    const { user } = renderMembers(JIT);
    await user.click(
      await screen.findByRole('button', { name: '提前收回 bob 的临时授权' }, { timeout: 3000 }),
    );
    const dialog = await screen.findByRole('alertdialog', { name: '提前收回 bob 的临时授权？' });
    expect(dialog.textContent).toContain('bob 将立即失去 payment-api 中 prod:/stripe/* 的');
    await user.click(within(dialog).getByRole('button', { name: '收回' }));
    expect(await screen.findByText('已收回 bob 的临时授权')).toBeTruthy();
    await waitFor(() => expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(2));
  });

  it('is read-only for an auditor', async () => {
    renderMembers(JIT, 'carol');
    await rowOf('2 天后到期');
    expect(screen.getByText('只读')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /提前收回/ })).toBeNull();
  });

  it('grants a policy for one day, each key once', async () => {
    const posted: { expires_at?: string; single_use?: boolean }[] = [];
    server.use(
      http.post('/api/v1/orgs/:org/policies', async ({ request }) => {
        posted.push((await request.clone().json()) as (typeof posted)[number]);
        return undefined;
      }),
    );
    const { user, router } = renderMembers(`${POLICIES}/new?subject_type=user&project=payment-api`);
    const subject = await screen.findByRole('combobox', { name: '授权对象' }, { timeout: 3000 });
    await user.click(subject);
    await user.click(await screen.findByRole('option', { name: 'dave' }));
    await user.type(screen.getByRole('textbox', { name: '授权范围' }), 'prod:/db/*');

    await user.click(screen.getByRole('button', { name: '指定时间' }));
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('未填写到期时间')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '1 天' }));
    await user.click(screen.getByRole('checkbox', { name: /^单次有效/ }));
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已新建临时授权')).toBeTruthy();
    const hours = (Date.parse(posted[0]?.expires_at ?? '') - Date.now()) / 3_600_000;
    expect(hours).toBeGreaterThan(23.9);
    expect(hours).toBeLessThanOrEqual(24);
    expect(posted[0]?.single_use).toBe(true);
    await waitFor(() => expect(router.state.location.pathname).toBe(POLICIES));
  });
});

describe('单次有效', () => {
  it('cannot manage', async () => {
    server.use(http.get('/api/v1/orgs/:org/kms/keys', () => HttpResponse.json({ keys: [] })));
    const { user } = renderMembers(`${POLICIES}/new?subject_type=user&project=payment-api`);
    const subject = await screen.findByRole('combobox', { name: '授权对象' }, { timeout: 3000 });
    await user.click(subject);
    await user.click(await screen.findByRole('option', { name: 'dave' }));
    await user.type(screen.getByRole('textbox', { name: '授权范围' }), 'kms:*');
    await user.click(await screen.findByRole('checkbox', { name: /^管理密钥/ }));
    await user.click(screen.getByRole('checkbox', { name: /^单次有效/ }));
    expect(await screen.findByText('单次有效的授权不能包含管理权限')).toBeTruthy();
  });
});
