import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { MetaOutputBody, ProvidersOutputBody, RecoveryKitOutputBody } from '@/api/gen/types.gen';
import { routeTree } from '@/routeTree.gen';
import { problem, recordRequests } from '@/test/requests';
import { session } from '@/test/session';
import { server } from '@/test/setup';
import { ToastProvider } from '@/ui';

function renderAt(path: string) {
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

/** Serves an instance nobody has set up yet; setting it up initializes it. */
function serveFreshInstance(capabilities = ['secrets', 'audit', 'backup']) {
  let initialized = false;
  server.use(
    http.get('/api/v1/meta', () =>
      HttpResponse.json<MetaOutputBody>({
        version: 'dev',
        api_version: 1,
        initialized,
        sealed: false,
        registration: false,
        mcp: false,
        capabilities,
      }),
    ),
    http.post('/api/v1/setup/recovery-kit', () =>
      HttpResponse.json<RecoveryKitOutputBody>({
        setup_id: 'setup-1',
        fingerprint: 'SHA256:9c41 7ad2 03fe 6b18',
        file_name: 'envark-recovery-kit.txt',
        content: 'recovery kit',
      }),
    ),
    http.post('/api/v1/setup', () => {
      initialized = true;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return recordRequests('post', '/api/v1/setup');
}

const freshWithoutBackup = () => serveFreshInstance(['secrets', 'audit']);

const pathname = (router: ReturnType<typeof renderAt>['router']) => router.state.location.pathname;

/** The first slot of the verification code; typing moves on to the next slots. */
async function firstCodeSlot() {
  const group = await screen.findByRole('group', { name: '6 位验证码' });
  const [first] = within(group).getAllByRole('textbox');
  if (!first) throw new Error('no code slot');
  return first;
}

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  vi.restoreAllMocks();
});

describe('login', () => {
  it('logs in and opens the overview of the user’s organizations', async () => {
    const { router, user } = renderAt('/login');
    await user.type(await screen.findByLabelText('用户名或邮箱'), 'alice');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(pathname(router)).toBe('/'));
  });

  it('returns to the page in the redirect param', async () => {
    const target = '/profile';
    const { router, user } = renderAt(`/login?redirect=${encodeURIComponent(target)}`);
    await user.type(await screen.findByLabelText('用户名或邮箱'), 'alice');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(pathname(router)).toBe(target));
  });

  it('ignores a redirect to another site', async () => {
    const { router, user } = renderAt(`/login?redirect=${encodeURIComponent('//evil.example/x')}`);
    await user.type(await screen.findByLabelText('用户名或邮箱'), 'alice');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(pathname(router)).toBe('/'));
  });

  it('says the account or password is wrong without saying which', async () => {
    const { router, user } = renderAt('/login');
    await user.type(await screen.findByLabelText('用户名或邮箱'), 'alice');
    await user.type(screen.getByLabelText('密码'), 'wrong-password');
    await user.click(screen.getByRole('button', { name: '登录' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '账号或密码不正确');
    expect(pathname(router)).toBe('/login');
    expect(screen.getByLabelText('密码')).toHaveProperty('value', 'wrong-password');
  });

  it('requires both fields before sending', async () => {
    const { user } = renderAt('/login');
    await user.click(await screen.findByRole('button', { name: '登录' }));
    expect(await screen.findByText('用户名或邮箱不能为空')).toBeTruthy();
    expect(screen.getByText('密码不能为空')).toBeTruthy();
  });

  it('shows no divider while a password is the only way', async () => {
    server.use(
      http.get('/api/v1/auth/providers', () =>
        HttpResponse.json<ProvidersOutputBody>({
          password: true,
          passkey: true,
          passkey_login: false,
          email_link: false,
          providers: [],
        }),
      ),
    );
    renderAt('/login');
    await screen.findByRole('button', { name: '登录' });
    expect(screen.queryByText('或')).toBeNull();
  });

  it('sends an uninitialized instance to setup', async () => {
    serveFreshInstance();
    const { router } = renderAt('/login');
    await waitFor(() => expect(pathname(router)).toBe('/setup'));
  });
});

describe('two-step verification', () => {
  it('asks for the code, rejects a wrong one, then logs in', async () => {
    const target = '/profile';
    const { router, user } = renderAt(`/login?redirect=${encodeURIComponent(target)}`);
    await user.type(await screen.findByLabelText('用户名或邮箱'), 'carol');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));

    await waitFor(() => expect(pathname(router)).toBe('/login/verify'));
    expect(router.state.location.search).toEqual({ redirect: target });
    expect(await screen.findByRole('heading', { name: '两步验证' })).toBeTruthy();
    expect(screen.getByText('carol')).toBeTruthy();

    // A complete code submits without pressing 验证.
    await user.click(await firstCodeSlot());
    await user.keyboard('000000');
    expect(await screen.findByText('验证码错误')).toBeTruthy();
    expect(pathname(router)).toBe('/login/verify');

    await user.click(await firstCodeSlot());
    await user.keyboard('123456');
    await waitFor(() => expect(pathname(router)).toBe(target));
  });

  it('ends the login at the wrong code that reaches the limit', async () => {
    const { router, user } = renderAt('/login');
    await user.type(await screen.findByLabelText('用户名或邮箱'), 'carol');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(pathname(router)).toBe('/login/verify'));
    server.use(
      http.post('/api/v1/auth/login/totp', () => {
        session.end();
        return problem(429, 'account_locked');
      }),
    );
    await user.click(await firstCodeSlot());
    await user.keyboard('000000');
    await waitFor(() => expect(pathname(router)).toBe('/login'));
    expect(await screen.findByText('验证失败次数过多，已退出登录，15 分钟内不能登录')).toBeTruthy();
  });

  it('goes back to login when the password step was not done', async () => {
    const { router, user } = renderAt('/login/verify');
    await user.click(await firstCodeSlot());
    await user.keyboard('123456');
    await waitFor(() => expect(pathname(router)).toBe('/login'));
  });
});

describe('setup', () => {
  it('offers only a new instance while backup is not delivered', async () => {
    freshWithoutBackup();
    renderAt('/setup');
    expect(await screen.findByRole('link', { name: /新建实例/ })).toBeTruthy();
    expect(screen.queryByText('从快照恢复')).toBeNull();
  });

  it('keeps restore closed while backup is not delivered', async () => {
    freshWithoutBackup();
    const { router } = renderAt('/setup/restore');
    await waitFor(() => expect(pathname(router)).toBe('/setup'));
  });

  it('cannot open once the instance is initialized', async () => {
    const { router } = renderAt('/setup/new');
    await waitFor(() => expect(pathname(router)).not.toMatch(/^\/setup/));
  });

  it('enables 完成 only after the recovery kit is downloaded', async () => {
    const sent = serveFreshInstance();
    const saved: { name: string; href: string }[] = [];
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:recovery-kit');
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      saved.push({ name: this.download, href: this.href });
    });

    const { router, user } = renderAt('/setup/new');

    // Step 1: administrator
    await user.type(await screen.findByLabelText('账号'), 'root');
    await user.type(screen.getByLabelText('密码'), 'short');
    await user.click(screen.getByRole('button', { name: '下一步' }));
    expect(await screen.findByText('密码至少 10 位')).toBeTruthy();
    await user.clear(screen.getByLabelText('密码'));
    await user.type(screen.getByLabelText('密码'), 'correct-horse');
    await user.click(screen.getByRole('button', { name: '下一步' }));

    // Step 2: first organization
    await user.type(await screen.findByLabelText('组织名称'), '示例组织');
    await user.click(screen.getByRole('button', { name: '下一步' }));

    // Step 3: recovery kit
    expect(await screen.findByText('SHA256:9c41 7ad2 03fe 6b18')).toBeTruthy();
    const finish = screen.getByRole('button', { name: '完成' });
    expect(finish).toHaveProperty('disabled', true);
    expect(screen.getByText('需先下载急救恢复卡')).toBeTruthy();
    expect(screen.getByText('未下载')).toBeTruthy();
    expect(screen.getByText('root')).toBeTruthy();
    expect(screen.getByText('示例组织')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '下载急救恢复卡' }));
    expect(saved).toEqual([{ name: 'envark-recovery-kit.txt', href: 'blob:recovery-kit' }]);
    expect(screen.getByText('已下载')).toBeTruthy();
    expect(screen.queryByText('需先下载急救恢复卡')).toBeNull();
    expect(finish).toHaveProperty('disabled', false);

    await user.click(finish);
    await waitFor(() => expect(pathname(router)).toBe('/login'));
    expect(sent).toEqual([
      {
        method: 'POST',
        path: '/api/v1/setup',
        body: {
          setup_id: 'setup-1',
          admin: { username: 'root', password: 'correct-horse' },
          org_name: '示例组织',
        },
      },
    ]);
  });

  it('takes an optional email for the administrator', async () => {
    const sent = serveFreshInstance();
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:recovery-kit');
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    const { router, user } = renderAt('/setup/new');

    await user.type(await screen.findByLabelText('账号'), 'root');
    await user.type(screen.getByLabelText('密码'), 'correct-horse');
    expect(screen.getByText('选填')).toBeTruthy();
    await user.type(screen.getByLabelText('邮箱'), 'root at example.com');
    await user.click(screen.getByRole('button', { name: '下一步' }));
    expect(await screen.findByText('邮箱格式不正确')).toBeTruthy();
    await user.clear(screen.getByLabelText('邮箱'));
    await user.type(screen.getByLabelText('邮箱'), ' root@example.com ');
    await user.click(screen.getByRole('button', { name: '下一步' }));

    await user.type(await screen.findByLabelText('组织名称'), '示例组织');
    await user.click(screen.getByRole('button', { name: '下一步' }));
    expect(await screen.findByText('SHA256:9c41 7ad2 03fe 6b18')).toBeTruthy();
    expect(screen.getByText('root@example.com')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '下载急救恢复卡' }));
    await user.click(screen.getByRole('button', { name: '完成' }));
    await waitFor(() => expect(pathname(router)).toBe('/login'));
    expect(sent.map((r) => r.body)).toEqual([
      {
        setup_id: 'setup-1',
        admin: { username: 'root', password: 'correct-horse', email: 'root@example.com' },
        org_name: '示例组织',
      },
    ]);
  });
});
