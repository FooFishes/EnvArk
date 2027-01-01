import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import type {
  CheckRegistrationResponse,
  LinkInvitationOutputBody,
  MetaOutputBody,
  MyInvitationsOutputBody,
  OrgRef,
  RegistrationSettingsOutputBody,
  UpdateRegistrationSettingsInputBody,
} from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { routeTree } from '@/routeTree.gen';
import { problem, recordRequests } from '@/test/requests';
import { account, serveMe, session } from '@/test/session';
import { server } from '@/test/setup';
import { ToastProvider } from '@/ui';

const slow = { timeout: 3000 };

function renderAt(path: string, username?: string) {
  if (username) session.start(username);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { router, user: userEvent.setup() };
}

beforeEach(() => {
  cleanup();
  session.end();
});

const noContent = () => new HttpResponse(null, { status: 204 });

/** iris and judy create their account in the test, so the server has nothing waiting for them. */
function serveNewcomer(username: string, email: string) {
  serveMe(account(username, { email }));
  server.use(
    http.get('/api/v1/me/invitations', () => HttpResponse.json<MyInvitationsOutputBody>({ invitations: [] })),
  );
}

describe('invitation link', () => {
  const OPEN = '/api/v1/invitations/open';

  const invitation: LinkInvitationOutputBody = {
    org_name: 'South Pier',
    email: 'iris@partner.example',
    has_account: false,
    roles: [{ id: 'auditor', name: 'auditor', builtin: true }],
    groups: [],
    invited_by: 'heidi',
    expires_at: new Date(Date.now() + 7 * 86_400_000).toISOString(),
  };
  const southPier: OrgRef = { slug: 's0uthp1r', name: 'South Pier' };

  const serveInvitation = (over: Partial<LinkInvitationOutputBody> = {}) =>
    server.use(
      http.post(OPEN, () => HttpResponse.json<LinkInvitationOutputBody>({ ...invitation, ...over })),
    );

  it('creates an account for the invited address and joins', async () => {
    serveInvitation();
    serveNewcomer('iris', 'iris@partner.example');
    server.use(
      http.post('/api/v1/invitations/register', () => {
        session.start('iris');
        return HttpResponse.json<OrgRef>(southPier);
      }),
    );
    const opened = recordRequests('post', OPEN);
    const sent = recordRequests('post', '/api/v1/invitations/register');
    const { router, user } = renderAt('/invite/t1');
    expect(await screen.findByRole('heading', { name: '加入 South Pier' }, slow)).toBeTruthy();
    expect(opened.map((r) => r.body)).toEqual([{ token: 't1' }]);
    expect(screen.getByLabelText('邮箱')).toHaveProperty('value', 'iris@partner.example');
    // The username is suggested from the address.
    expect(screen.getByLabelText('账号')).toHaveProperty('value', 'iris');
    const submit = screen.getByRole('button', { name: '创建账号并加入' });
    await user.type(screen.getByLabelText('密码'), 'short');
    await user.click(submit);
    expect(await screen.findByText('密码至少 10 位')).toBeTruthy();
    expect(sent).toEqual([]);
    await user.type(screen.getByLabelText('密码'), '-but-longer');
    await user.click(submit);

    await waitFor(() => expect(router.state.location.pathname).toBe('/'), slow);
    expect(await screen.findByText('已加入 South Pier')).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([
      { token: 't1', username: 'iris', password: 'short-but-longer' },
    ]);
  });

  it('joins with the account that is logged in, whatever its email', async () => {
    serveInvitation({ has_account: true });
    const orgs: OrgRef[] = [];
    serveMe(account('alice'), orgs);
    server.use(
      http.post('/api/v1/invitations/join', () => {
        orgs.push(southPier);
        return HttpResponse.json<OrgRef>(southPier);
      }),
    );
    const sent = recordRequests('post', '/api/v1/invitations/join');
    const { router, user } = renderAt('/invite/t1', 'alice');
    await user.click(await screen.findByRole('button', { name: '以 alice 的账号加入' }, slow));
    await waitFor(() => expect(router.state.location.pathname).toBe('/'), slow);
    expect(await screen.findByText('已加入 South Pier')).toBeTruthy();
    expect(await screen.findByRole('heading', { name: 'South Pier' })).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ token: 't1' }]);
  });

  it('sends someone with an account to the login and back', async () => {
    serveInvitation({ has_account: true });
    const { router, user } = renderAt('/invite/t1');
    await user.click(await screen.findByRole('button', { name: '登录后加入' }, slow));
    await user.type(await screen.findByLabelText('用户名或邮箱', undefined, slow), 'alice');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/invite/t1'), slow);
    expect(await screen.findByRole('button', { name: '以 alice 的账号加入' })).toBeTruthy();
  });

  it('declines without an account', async () => {
    serveInvitation();
    server.use(http.post('/api/v1/invitations/decline', noContent));
    const sent = recordRequests('post', '/api/v1/invitations/decline');
    const { user } = renderAt('/invite/t1');
    await user.click(await screen.findByRole('button', { name: '拒绝邀请' }, slow));
    const confirm = await screen.findByRole('alertdialog');
    expect(sent).toEqual([]);
    await user.click(within(confirm).getByRole('button', { name: '拒绝' }));
    expect(await screen.findByRole('heading', { name: '已拒绝邀请' })).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ token: 't1' }]);
  });

  it('says that a used link no longer works', async () => {
    server.use(http.post(OPEN, () => problem(404, 'not_found')));
    renderAt('/invite/t1');
    expect(await screen.findByRole('heading', { name: '邀请已失效' }, slow)).toBeTruthy();
  });
});

describe('registration', () => {
  const CHECK = '/api/v1/auth/register/check';
  const SETTINGS = '/api/v1/instance/registration';

  /** Serves an instance where anyone may register, or nobody. */
  const serveRegistration = (registration: boolean) =>
    server.use(
      http.get('/api/v1/meta', () =>
        HttpResponse.json<MetaOutputBody>({
          version: 'dev',
          api_version: 1,
          initialized: true,
          sealed: false,
          registration,
          mcp: false,
          capabilities: ['secrets', 'audit', 'orgs', 'members', 'mail'],
        }),
      ),
    );

  it('is closed at first: no way in from the login page', async () => {
    serveRegistration(false);
    renderAt('/login');
    await screen.findByLabelText('用户名或邮箱', undefined, slow);
    expect(screen.queryByRole('button', { name: '注册账号' })).toBeNull();
    cleanup();
    renderAt('/register');
    expect(await screen.findByRole('heading', { name: '未开放注册' }, slow)).toBeTruthy();
  });

  it('mails a link to the address given on the way from the login page', async () => {
    serveRegistration(true);
    server.use(http.post('/api/v1/auth/register', noContent));
    const sent = recordRequests('post', '/api/v1/auth/register');
    const { user } = renderAt('/login');
    await user.click(await screen.findByRole('button', { name: '注册账号' }, slow));
    await user.type(await screen.findByLabelText('邮箱', undefined, slow), 'judy@home.example');
    await user.click(screen.getByRole('button', { name: '发送注册链接' }));
    expect(await screen.findByRole('heading', { name: '查看邮箱' })).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ email: 'judy@home.example' }]);
  });

  it('goes from the mailed link to an account without organizations', async () => {
    serveRegistration(true);
    serveNewcomer('judy', 'judy@home.example');
    server.use(
      http.post(CHECK, () => HttpResponse.json<CheckRegistrationResponse>({ email: 'judy@home.example' })),
      http.post('/api/v1/auth/register/complete', () => {
        session.start('judy');
        return noContent();
      }),
    );
    const checked = recordRequests('post', CHECK);
    const sent = recordRequests('post', '/api/v1/auth/register/complete');
    const { router, user } = renderAt('/register/t1');
    const password = await screen.findByLabelText('密码', undefined, slow);
    expect(checked.map((r) => r.body)).toEqual([{ token: 't1' }]);
    const submit = screen.getByRole('button', { name: '创建账号' });
    await user.type(password, 'short');
    await user.click(submit);
    expect(await screen.findByText('密码至少 10 位')).toBeTruthy();
    expect(sent).toEqual([]);
    await user.type(password, '-but-longer');
    await user.click(submit);
    await waitFor(() => expect(router.state.location.pathname).toBe('/'), slow);
    expect(await screen.findByText('暂无组织')).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([
      { token: 't1', username: 'judy', password: 'short-but-longer' },
    ]);
  });

  it('says that a used registration link no longer works', async () => {
    serveRegistration(true);
    server.use(http.post(CHECK, () => problem(404, 'not_found')));
    renderAt('/register/t1');
    expect(await screen.findByRole('heading', { name: '链接已失效' }, slow)).toBeTruthy();
  });

  it('is opened in the instance settings', async () => {
    let settings: RegistrationSettingsOutputBody = { open: false, version: 'v1' };
    server.use(
      http.get(SETTINGS, () => HttpResponse.json<RegistrationSettingsOutputBody>(settings)),
      http.put<never, UpdateRegistrationSettingsInputBody>(SETTINGS, async ({ request }) => {
        settings = { open: (await request.json()).open, version: 'v2' };
        return HttpResponse.json<RegistrationSettingsOutputBody>(settings);
      }),
    );
    const sent = recordRequests('put', SETTINGS);
    const { user } = renderAt(`/o/${ORG}/instance/login`, 'alice');
    const box = await screen.findByRole('switch', { name: '开放注册' }, slow);
    expect(box.getAttribute('aria-checked')).toBe('false');
    await user.click(box);
    expect(await screen.findByText('已开放注册')).toBeTruthy();
    expect(box.getAttribute('aria-checked')).toBe('true');
    expect(sent).toEqual([{ method: 'PUT', path: SETTINGS, body: { open: true, version: 'v1' } }]);
  });

  it('cannot be opened without a mail server', async () => {
    server.use(
      http.get(SETTINGS, () =>
        HttpResponse.json<RegistrationSettingsOutputBody>({
          open: false,
          missing: 'mail_not_configured',
          version: 'v1',
        }),
      ),
    );
    const sent = recordRequests('put', SETTINGS);
    const { user } = renderAt(`/o/${ORG}/instance/login`, 'alice');
    const box = await screen.findByRole('switch', { name: '开放注册' }, slow);
    expect(box.getAttribute('aria-disabled')).toBe('true');
    await user.click(box);
    expect(screen.getAllByRole('link', { name: '配置邮件发信' }).length).toBeGreaterThan(0);
    expect(sent).toEqual([]);
  });
});
