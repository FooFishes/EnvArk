import { createEvent, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { ProjectListBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';
import { sortEnvironments } from './envOrder';

const ENDPOINT = '/api/v1/orgs/:org/projects';

/** Answers the project list with no projects, as for an organization without any the caller sees. */
function serveNoProjects(can_create: boolean) {
  server.use(http.get(ENDPOINT, () => HttpResponse.json<ProjectListBody>({ projects: [], can_create })));
}

describe('project list', () => {
  it('lists projects and filters them by name', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    const table = await screen.findByRole('table');
    // A project shows its name, its identifier beside it; one without a name shows the identifier.
    const pay = within(table).getByRole('link', { name: /支付网关/ });
    expect(within(pay).getByText('payment-api')).toBeTruthy();
    expect(within(table).getByRole('link', { name: /^internal-tools/ })).toBeTruthy();
    expect(screen.getByText('6 个项目')).toBeTruthy();
    // 「被引用」 with the number of projects that reference it.
    expect(within(table).getByText(/^被引用（\d+）$/)).toBeTruthy();

    await user.type(screen.getByLabelText('筛选项目'), 'pay');
    await waitFor(() => expect(within(table).queryByRole('link', { name: /web-app/ })).toBeNull());
    expect(within(table).getByRole('link', { name: /payment-api/ })).toBeTruthy();
    expect(screen.getByText('1 个项目')).toBeTruthy();
    expect(router.state.location.search).toMatchObject({ q: 'pay' });

    // The filter matches names in any characters too.
    await user.clear(screen.getByLabelText('筛选项目'));
    await user.type(screen.getByLabelText('筛选项目'), '官网');
    await waitFor(() => expect(within(table).queryByRole('link', { name: /payment-api/ })).toBeNull());
    expect(within(table).getByRole('link', { name: /web-app/ })).toBeTruthy();

    await user.type(screen.getByLabelText('筛选项目'), 'zzz');
    expect(await within(table).findByText('没有匹配的项目')).toBeTruthy();
    expect(within(table).queryAllByRole('link')).toHaveLength(0);
  });

  it('creates a project and opens it', async () => {
    const sent = recordRequests('post', ENDPOINT);
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: '新建项目' }));
    const dialog = await screen.findByRole('dialog', { name: '新建项目' });

    // A name in plain ASCII suggests the identifier.
    const title = within(dialog).getByLabelText('项目名称');
    const name = within(dialog).getByLabelText('项目标识符') as HTMLInputElement;
    await user.type(title, 'Billing Worker');
    expect(name.value).toBe('billing-worker');

    // Identifiers follow the server's rule; one that breaks it is not sent.
    await user.clear(name);
    await user.type(name, 'Billing');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    await waitFor(() => expect(name.getAttribute('aria-invalid')).toBe('true'));
    expect(within(dialog).getByText('仅限小写字母、数字与连字符（-）')).toBeTruthy();
    expect(sent).toEqual([]);

    // A taken identifier comes back from the server under the field.
    await user.clear(name);
    await user.type(name, 'payment-api');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('标识符已被占用')).toBeTruthy();

    // Once typed in, the identifier no longer follows the name.
    await user.clear(name);
    await user.type(name, 'billing-worker');
    await user.clear(title);
    await user.type(title, '账单 & 催缴');
    expect(name.value).toBe('billing-worker');
    await user.type(within(dialog).getByLabelText('说明'), '账单生成与催缴');
    await user.click(within(dialog).getByRole('button', { name: '移除 staging' }));
    // The add chip is itself the field: typing goes straight in.
    await user.type(within(dialog).getByLabelText('环境名称'), 'test{Enter}');
    // Escape drops what is typed, and leaves the dialog open.
    await user.type(within(dialog).getByLabelText('环境名称'), 'qa{Escape}');
    expect(within(dialog).queryByRole('button', { name: '移除 qa' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: '新建' }));

    await waitFor(() =>
      expect(router.state.location.pathname).toMatch(new RegExp(`^/o/${ORG}/projects/billing-worker`)),
    );
    const path = `/api/v1/orgs/${ORG}/projects`;
    expect(sent).toEqual([
      { method: 'POST', path, body: expect.objectContaining({ name: 'payment-api' }) },
      {
        method: 'POST',
        path,
        body: {
          name: 'billing-worker',
          display_name: '账单 & 催缴',
          description: '账单生成与催缴',
          environments: [
            { name: 'dev', color: 'celadon' },
            { name: 'prod', color: 'indigo' },
            { name: 'test', color: 'clay' },
          ],
        },
      },
    ]);
  });

  it('leaves Enter and Escape to an input method that is composing', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: '新建项目' }));
    const dialog = await screen.findByRole('dialog', { name: '新建项目' });
    const box = within(dialog).getByLabelText('环境名称') as HTMLInputElement;
    await user.type(box, 'uat');
    // Safari marks the key only by its code, 229.
    for (const mark of [{ isComposing: true }, { keyCode: 229 }]) {
      for (const key of ['Enter', 'Escape']) {
        const event = createEvent.keyDown(box, { key, ...mark });
        for (const [name, value] of Object.entries(mark)) Object.defineProperty(event, name, { value });
        fireEvent(box, event);
        expect(within(dialog).queryByRole('button', { name: '移除 uat' })).toBeNull();
        expect(box.value).toBe('uat');
        expect(screen.getByRole('dialog', { name: '新建项目' })).toBeTruthy();
      }
    }
    await user.keyboard('{Enter}');
    expect(await within(dialog).findByRole('button', { name: '移除 uat' })).toBeTruthy();
  });

  it('asks before closing a dialog with unsaved content', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: '新建项目' }));
    let dialog = await screen.findByRole('dialog', { name: '新建项目' });
    // Untouched: closes at once.
    await new Promise((r) => setTimeout(r, 50));
    await user.click(within(dialog).getByRole('button', { name: '取消' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '新建项目' })).toBeNull());

    await user.click(screen.getByRole('button', { name: '新建项目' }));
    dialog = await screen.findByRole('dialog', { name: '新建项目' });
    await new Promise((r) => setTimeout(r, 50));
    await user.type(within(dialog).getByLabelText('项目名称'), 'draft');
    await user.click(within(dialog).getByRole('button', { name: '取消' }));
    const ask = await screen.findByRole('alertdialog', { name: '放弃未保存的内容？' });
    await user.click(within(ask).getByRole('button', { name: '取消' }));
    expect(screen.getByRole('dialog', { name: '新建项目' })).toBeTruthy();
    await user.keyboard('{Escape}');
    await user.click(
      within(await screen.findByRole('alertdialog', { name: '放弃未保存的内容？' })).getByRole('button', {
        name: '放弃',
      }),
    );
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '新建项目' })).toBeNull());
  });

  it('shows the empty state when the organization has no projects', async () => {
    serveNoProjects(true);
    renderApp(`/o/${ORG}/projects`);
    expect(await screen.findByText('暂无项目')).toBeTruthy();
    expect(screen.getByText('创建后可导入 .env 文件')).toBeTruthy();
    // The toolbar keeps its button; the empty state repeats it in place of the list.
    expect(screen.getAllByRole('button', { name: '新建项目' })).toHaveLength(2);
  });

  it('forbids members given no project', async () => {
    // The list itself answers: the page is forbidden for want of a project and of 项目 in the settings.
    serveNoProjects(false);
    renderApp(`/o/${ORG}/projects`, 'bob');
    expect(await screen.findByText('无权访问')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('hides 新建项目 from members', async () => {
    renderApp(`/o/${ORG}/projects`, 'bob');
    await screen.findByRole('table');
    expect(screen.queryByRole('button', { name: '新建项目' })).toBeNull();
  });
});

describe('sortEnvironments', () => {
  it('puts dev, test, staging, prod first and keeps the rest in order', () => {
    const names = ['prod', 'qa', 'staging', 'dev', 'demo', 'test'].map((name) => ({ name }));
    expect(sortEnvironments(names).map((e) => e.name)).toEqual([
      'dev',
      'test',
      'staging',
      'prod',
      'qa',
      'demo',
    ]);
  });
});
