import { cleanup, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it } from 'vitest';
import type {
  EnvironmentViewBody,
  HistoryEntry,
  HistoryOutputBody,
  RollbackEnvironmentOutputBody,
  RollbackPreviewOutputBody,
} from '@/api/gen/types.gen';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';
import { renderAt } from './renderAt';

const URL = '/o/k7m2xq9p/projects/payment-api/e/prod/history';
const ENVIRONMENT = '/api/v1/orgs/:org/projects/:project/environments/:env';
const ROLLBACK = `${ENVIRONMENT}/rollback`;
const ROLLBACK_PATH = '/api/v1/orgs/k7m2xq9p/projects/payment-api/environments/prod/rollback';

afterEach(() => cleanup());

describe('environment history', () => {
  it('lists change batches newest first', async () => {
    const { settled } = renderAt(URL);
    const keys = await screen.findAllByText('/db/DATABASE_URL', {}, { timeout: 3000 });
    // Created, then changed by alice a day ago: the change is the newest batch.
    expect(keys).toHaveLength(2);
    const newest = screen.getAllByRole('rowgroup')[1];
    if (!newest) throw new Error('no batches');
    expect(within(newest).getByText('/db/DATABASE_URL')).toBeTruthy();
    expect(within(newest).getByText('修改')).toBeTruthy();
    expect(within(newest).getByText('alice')).toBeTruthy();
    expect(within(newest).getByText('v2')).toBeTruthy();
    expect(screen.getAllByText('新增').length).toBeGreaterThan(5);
    // Every batch but the newest can be rolled back to.
    const buttons = await screen.findAllByRole('button', { name: '回滚到此时间点' });
    expect(buttons).toHaveLength(screen.getAllByRole('rowgroup').length - 2);
    expect(within(newest).queryByRole('button')).toBeNull();
    await settled();
  });

  it('previews the keys a rollback changes, then applies it', async () => {
    const batch = (over: Partial<HistoryEntry>, version: number): HistoryEntry => ({
      id: `batch-${version}`,
      at: `2026-12-0${version}T08:00:00Z`,
      by: 'alice',
      kind: 'edit',
      rollback_to: null,
      hidden: 0,
      items: [{ secret_id: 'db-id', folder: '/db', key: 'DATABASE_URL', op: 'update', version }],
      ...over,
    });
    const entries = [batch({}, 2), batch({}, 1)];
    const previewed: (string | null)[] = [];
    server.use(
      http.get(ENVIRONMENT, () =>
        HttpResponse.json<EnvironmentViewBody>({
          environment: { name: 'prod', color: 'clay', protected: false, key_count: 1 },
          can: { rollback: true, delete: true },
          file_size_limit: 1_048_576,
          folders: [],
          secrets: [],
        }),
      ),
      http.get(`${ENVIRONMENT}/history`, () =>
        HttpResponse.json<HistoryOutputBody>({ entries, more: false }),
      ),
      http.get(ROLLBACK, ({ request }) => {
        previewed.push(new globalThis.URL(request.url).searchParams.get('at'));
        return HttpResponse.json<RollbackPreviewOutputBody>({
          changes: [{ change: 'update', folder: '/db', key: 'DATABASE_URL', secret_id: 'db-id' }],
        });
      }),
      http.post(ROLLBACK, () => {
        entries.unshift(batch({ kind: 'rollback', rollback_to: '2026-12-01T08:00:00Z' }, 3));
        return HttpResponse.json<RollbackEnvironmentOutputBody>({ changed: 1, changeset_id: 'batch-3' });
      }),
    );
    const posted = recordRequests('post', ROLLBACK);
    const user = userEvent.setup();
    const { settled } = renderAt(URL);

    // The newest batch has no button; the next one restores the state before alice's change.
    const buttons = await screen.findAllByRole('button', { name: '回滚到此时间点' }, { timeout: 3000 });
    const target = buttons[0];
    if (!target) throw new Error('no rollback button');
    await user.click(target);

    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/^把 prod 回滚到 .+？$/)).toBeTruthy();
    const row = (await within(dialog).findByText('/db/DATABASE_URL')).closest('tr');
    expect(row && within(row).getByText('修改')).toBeTruthy();
    expect(dialog.textContent).not.toContain('postgres://');

    expect(previewed).toEqual(['2026-12-01T08:00:00Z']);
    await user.click(within(dialog).getByRole('button', { name: '回滚' }));
    expect(await screen.findByText('已回滚 1 项')).toBeTruthy();
    expect(posted).toEqual([{ method: 'POST', path: ROLLBACK_PATH, body: { at: '2026-12-01T08:00:00Z' } }]);
    // The history now starts with the rollback, naming the point it restored.
    expect(await screen.findByText(/^回滚到 /)).toBeTruthy();
    await settled();
  });

  it('submits the rollback of a protected environment for approval', async () => {
    const posted = recordRequests('post', ROLLBACK);
    const user = userEvent.setup();
    const { settled } = renderAt(URL);
    const buttons = await screen.findAllByRole('button', { name: '回滚到此时间点' }, { timeout: 3000 });
    const target = buttons[0];
    if (!target) throw new Error('no rollback button');
    await user.click(target);

    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByText('/db/DATABASE_URL');
    expect(within(dialog).getByText(/^prod 已开启审批保护/)).toBeTruthy();
    const submit = within(dialog).getByRole('button', { name: '提交审批' });
    expect(submit.hasAttribute('disabled')).toBe(true);
    await user.type(within(dialog).getByLabelText('变更说明'), '撤回错误的改动');
    await user.click(submit);
    expect(await screen.findByText('已提交审批 #5')).toBeTruthy();
    expect(posted).toEqual([
      {
        method: 'POST',
        path: ROLLBACK_PATH,
        body: { at: expect.any(String), note: '撤回错误的改动' },
      },
    ]);
    await settled();
  });

  it('disables the rollback when nothing would change', async () => {
    server.use(http.get(ROLLBACK, () => HttpResponse.json<RollbackPreviewOutputBody>({ changes: [] })));
    const user = userEvent.setup();
    const { settled } = renderAt(URL);
    const buttons = await screen.findAllByRole('button', { name: '回滚到此时间点' }, { timeout: 3000 });
    const target = buttons[0];
    if (!target) throw new Error('no rollback button');
    await user.click(target);
    const dialog = await screen.findByRole('dialog');
    expect(await within(dialog).findByText('当前内容与该时间点相同，没有需要回滚的键。')).toBeTruthy();
    // prod is protected: the button submits the rollback for approval.
    const confirm = within(dialog).getByRole('button', { name: '提交审批' }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await settled();
  });
});
