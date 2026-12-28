import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it } from 'vitest';
import { getProjectQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import type { Project } from '@/api/gen/types.gen';
import { routeTree } from '@/routeTree.gen';
import { problem, recordRequests } from '@/test/requests';
import { session } from '@/test/session';
import { server } from '@/test/setup';
import { ToastProvider } from '@/ui';

const ORG = 'k7m2xq9p';
const PROJECT = '/api/v1/orgs/:org/projects/:project';
const CHANGES = `${PROJECT}/environments/:env/changes`;
const PAYMENT_API = `/api/v1/orgs/${ORG}/projects/payment-api`;
const slow = { timeout: 4000 };

let client: QueryClient | undefined;

afterEach(async () => {
  // Let refetches finish so that no request is cut off by the cleanup.
  if (client) await waitFor(() => expect(client?.isFetching()).toBe(0), slow);
  cleanup();
});
function renderAt(path: string, user = 'alice') {
  session.start(user);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 15_000 } } });
  client = queryClient;
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [path] }),
    context: { queryClient },
  });
  render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return router;
}

describe('project page', () => {
  it('submits changes to a protected environment for approval', async () => {
    const sent = recordRequests('post', CHANGES);
    const user = userEvent.setup();
    renderAt(`/o/${ORG}/projects/payment-api/e/prod`);
    // APP_ENV already has a change waiting: request #3.
    expect(await screen.findByRole('link', { name: '待审批，请求 #3' }, slow)).toBeTruthy();

    await user.click(await screen.findByRole('button', { name: '修改 LOG_LEVEL 的值' }, slow));
    await user.type(screen.getByRole('textbox', { name: 'LOG_LEVEL 的值' }), 'warn');
    await user.click(screen.getByRole('button', { name: '提交审批' }));
    const dialog = await screen.findByRole('alertdialog', { name: '提交 prod 的 1 项改动？' });
    const confirm = within(dialog).getByRole('button', { name: '提交审批' });
    expect(confirm.hasAttribute('disabled')).toBe(true);
    await user.type(within(dialog).getByLabelText('变更说明'), '降低日志级别');
    await user.click(confirm);

    expect(await screen.findByText('已提交审批 #5', undefined, slow)).toBeTruthy();
    expect(screen.getByRole('link', { name: '查看请求 #5' })).toBeTruthy();
    expect(await screen.findByRole('link', { name: '待审批，请求 #5' }, slow)).toBeTruthy();
    expect(sent).toEqual([
      {
        method: 'POST',
        path: `${PAYMENT_API}/environments/prod/changes`,
        body: {
          changes: [
            {
              op: 'update',
              secret_id: expect.any(String),
              expected_version: expect.any(Number),
              value_type: 'text',
              value: 'warn',
            },
          ],
          note: '降低日志级别',
        },
      },
    ]);
  });

  it('shows 密钥 above the project in the path', async () => {
    const router = renderAt(`/o/${ORG}/projects/payment-api/e/dev`);
    const userE = userEvent.setup();
    await screen.findByRole('button', { name: '修改 LOG_LEVEL 的值' }, slow);
    const heading = screen.getByRole('heading', { level: 1 });
    await userE.click(within(heading).getByRole('link', { name: '密钥' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/projects`));
  });

  it('changes the project name and description from the project menu', async () => {
    const sent = recordRequests('patch', PROJECT);
    const user = userEvent.setup();
    renderAt(`/o/${ORG}/projects/payment-api/e/dev`);
    await screen.findByRole('button', { name: '修改 LOG_LEVEL 的值' }, slow);
    await user.click(
      within(screen.getByRole('heading', { level: 1 })).getByRole('button', { name: /payment-api/ }),
    );
    await user.click(await screen.findByRole('menuitem', { name: '修改名称与说明' }));
    const dialog = await screen.findByRole('dialog', { name: '修改名称与说明' });
    const title = within(dialog).getByLabelText('项目名称');
    expect((title as HTMLInputElement).value).toBe('支付网关');
    await user.clear(title);
    await user.type(title, '支付 & 对账');
    const field = within(dialog).getByLabelText('说明');
    await user.clear(field);
    await user.type(field, '支付服务');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存', undefined, slow)).toBeTruthy();
    expect(sent).toEqual([
      {
        method: 'PATCH',
        path: PAYMENT_API,
        body: { display_name: '支付 & 对账', description: '支付服务', version: expect.any(String) },
      },
    ]);
    // The top bar shows the new name, the identifier beside it.
    const heading = screen.getByRole('heading', { level: 1 });
    expect(await within(heading).findByText('支付 & 对账', undefined, slow)).toBeTruthy();
    expect(within(heading).getByText('payment-api')).toBeTruthy();
  });

  it('refuses to overwrite a description someone else changed while the form was open', async () => {
    const user = userEvent.setup();
    renderAt(`/o/${ORG}/projects/payment-api/e/dev`);
    await screen.findByRole('button', { name: '修改 LOG_LEVEL 的值' }, slow);
    await user.click(
      within(screen.getByRole('heading', { level: 1 })).getByRole('button', { name: /payment-api/ }),
    );
    await user.click(await screen.findByRole('menuitem', { name: '修改名称与说明' }));
    const dialog = await screen.findByRole('dialog', { name: '修改名称与说明' });
    const loaded = client?.getQueryData<Project>(
      getProjectQueryKey({ path: { org: ORG, project: 'payment-api' } }),
    );
    if (!loaded) throw new Error('no project');
    server.use(
      http.get(PROJECT, () =>
        HttpResponse.json<Project>({ ...loaded, description: '另一位成员写的说明', version: 'theirs' }),
      ),
      http.patch(PROJECT, () => problem(409, 'stale')),
    );
    const sent = recordRequests('patch', PROJECT);
    const field = within(dialog).getByLabelText('说明');
    await user.clear(field);
    await user.type(field, '支付服务');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('内容已被其他用户修改', undefined, slow)).toBeTruthy();
    // The page loads again behind the form; the form keeps what was typed.
    await client?.refetchQueries({ type: 'active' });
    expect(within(dialog).getByText('内容已被其他用户修改')).toBeTruthy();
    expect((field as HTMLTextAreaElement).value).toBe('支付服务');
    // Saving again still names the version the form opened with, so nothing is overwritten.
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    await waitFor(() => expect(sent).toHaveLength(2));
    for (const { body } of sent) expect(body).toMatchObject({ version: loaded.version });
  });

  it('keeps the key filter after a reload', async () => {
    renderAt(`/o/${ORG}/projects/payment-api/e/dev?q=LOG_`);
    expect(await screen.findByRole('button', { name: '修改 LOG_LEVEL 的值' }, slow)).toBeTruthy();
    expect((screen.getByLabelText('筛选键名') as HTMLInputElement).value).toBe('LOG_');
    expect(screen.queryByRole('button', { name: '修改 DATABASE_URL 的值' })).toBeNull();
  });

  it('edits a value, saves after confirming and shows a toast', async () => {
    const sent = recordRequests('post', CHANGES);
    const user = userEvent.setup();
    renderAt(`/o/${ORG}/projects/payment-api/e/dev`);

    await user.click(await screen.findByRole('button', { name: '修改 LOG_LEVEL 的值' }, slow));
    await user.type(screen.getByRole('textbox', { name: 'LOG_LEVEL 的值' }), 'warn');

    expect(screen.getByText('已修改')).toBeTruthy();
    expect(screen.getByRole('status').textContent).toContain('1 项未保存的改动');

    await user.click(screen.getByRole('button', { name: '保存' }));
    const dialog = await screen.findByRole('alertdialog', { name: '保存 dev 的 1 项改动？' });
    expect(within(dialog).getByText('/LOG_LEVEL')).toBeTruthy();
    expect(within(dialog).getByText('修改')).toBeTruthy();
    expect(dialog.textContent).not.toContain('warn');

    await user.click(within(dialog).getByRole('button', { name: '确认' }));
    expect(await screen.findByText('已保存 1 项改动', undefined, slow)).toBeTruthy();

    expect(sent).toEqual([
      {
        method: 'POST',
        path: `${PAYMENT_API}/environments/dev/changes`,
        body: {
          changes: [
            {
              op: 'update',
              secret_id: expect.any(String),
              expected_version: 1,
              value_type: 'text',
              value: 'warn',
            },
          ],
        },
      },
    ]);
    await waitFor(() => expect(screen.queryByText('1 项未保存的改动')).toBeNull());
  });

  it('names the missing part of a reference that cannot be saved', async () => {
    const user = userEvent.setup();
    renderAt(`/o/${ORG}/projects/payment-api/e/dev`);
    await user.click(await screen.findByRole('button', { name: '修改 LOG_LEVEL 的值' }, slow));
    const box = screen.getByRole('textbox', { name: 'LOG_LEVEL 的值' });
    await user.clear(box);
    // biome-ignore lint/suspicious/noTemplateCurlyInString: a reference value, typed with { escaped
    await user.type(box, '${{nowhere.prod.LOG_LEVEL}');
    await user.click(screen.getByRole('button', { name: '保存' }));
    const dialog = await screen.findByRole('alertdialog', { name: '保存 dev 的 1 项改动？' });
    await user.click(within(dialog).getByRole('button', { name: '确认' }));
    expect(await screen.findByText('/LOG_LEVEL：来源项目不存在', undefined, slow)).toBeTruthy();
  });

  it('adds a key, flags a name that already exists, and stages a deletion', async () => {
    const sent = recordRequests('post', CHANGES);
    const user = userEvent.setup();
    renderAt(`/o/${ORG}/projects/payment-api/e/dev?folder=%2Fdb`);

    await user.click(await screen.findByRole('button', { name: '添加密钥' }, slow));
    const name = screen.getByRole('textbox', { name: '新密钥的键名' });
    // The empty row is flagged only after the member leaves the key field.
    expect(screen.queryByText('键名为空')).toBeNull();
    expect((screen.getByRole('button', { name: '保存' }) as HTMLButtonElement).disabled).toBe(true);
    await user.tab();
    expect(screen.getByText('键名为空')).toBeTruthy();
    await user.click(name);
    await user.type(name, 'DATABASE_URL');
    expect(screen.getByText('键名已存在')).toBeTruthy();
    expect((screen.getByRole('button', { name: '保存' }) as HTMLButtonElement).disabled).toBe(true);

    await user.clear(name);
    await user.type(name, 'PG_SSL_MODE');
    expect(screen.queryByText('键名已存在')).toBeNull();
    expect((screen.getByRole('button', { name: '保存' }) as HTMLButtonElement).disabled).toBe(false);

    // Delete an existing key from the inspector: it waits as 待删除.
    await user.click(screen.getByRole('button', { name: 'DATABASE_POOL_SIZE' }));
    const inspector = await screen.findByRole('complementary', { name: '密钥详情' });
    await user.click(within(inspector).getByRole('button', { name: '删除' }));
    const confirm = await screen.findByRole('alertdialog', { name: '删除密钥 DATABASE_POOL_SIZE？' });
    await user.click(within(confirm).getByRole('button', { name: '删除密钥' }));
    expect(await screen.findByText('待删除')).toBeTruthy();
    expect(screen.getByRole('status').textContent).toContain('2 项未保存的改动');
    expect(sent).toEqual([]);
  });

  it('hides editing for members with read access only', async () => {
    renderAt(`/o/${ORG}/projects/shared/e/prod`, 'bob');
    expect(await screen.findByText('SMTP_PASSWORD', undefined, slow)).toBeTruthy();
    expect(screen.queryByRole('button', { name: '添加密钥' })).toBeNull();
    expect(screen.queryByRole('button', { name: '导入' })).toBeNull();
    expect(screen.queryByRole('button', { name: '引用' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^修改 / })).toBeNull();
  });
});
