import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type {
  CreatePasskeyInputBody,
  PasskeyOptionsOutputBody,
  PasskeysOutputBody,
  PasskeyView,
  ProvidersOutputBody,
  SsoStartOutputBody,
} from '@/api/gen/types.gen';
import { browser } from '@/features/entry/auth';
import { renderApp } from '@/features/shell/testing';
import { stubPasskeys } from '@/test/passkeys';
import { problem, recordRequests } from '@/test/requests';
import { account, passkeyPrompt, serveMe } from '@/test/session';
import { server } from '@/test/setup';

const PASSKEYS = '/api/v1/me/passkeys';
const REAUTH = '/api/v1/auth/reauth';

const passkey = (name: string): PasskeyView => ({
  id: `${name}-id`,
  name,
  created_at: '2026-01-01T00:00:00Z',
});

/** The entry of a Passkey in 两步验证. */
const passkeyItem = (name: string) =>
  screen.queryByRole('button', { name: `解绑 Passkey ${name}` })?.closest('li') ?? null;

/** Serves the user's Passkeys, which can be added and removed. */
function servePasskeys(...bound: PasskeyView[]) {
  let passkeys = bound;
  server.use(
    http.get(PASSKEYS, () => HttpResponse.json<PasskeysOutputBody>({ passkeys })),
    http.post(`${PASSKEYS}/start`, () =>
      HttpResponse.json<PasskeyOptionsOutputBody>({
        options: {
          rp: { name: 'EnvArk', id: 'localhost' },
          user: { id: 'YWxpY2U', name: 'alice', displayName: 'alice' },
          challenge: 'Y2hhbGxlbmdl',
          pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
          timeout: 300_000,
          excludeCredentials: [],
          attestation: 'none',
        },
      }),
    ),
    http.post<never, CreatePasskeyInputBody>(PASSKEYS, async ({ request }) => {
      const added = passkey((await request.json()).name);
      passkeys = [...passkeys, added];
      return HttpResponse.json<PasskeyView>(added, { status: 201 });
    }),
    http.delete(`${PASSKEYS}/:id`, ({ params }) => {
      passkeys = passkeys.filter((p) => p.id !== params.id);
      return new HttpResponse(null, { status: 204 });
    }),
  );
}

/** The last verification is older than 10 minutes: the first removal is refused. */
function refuseFirstRemoval() {
  server.use(http.delete(`${PASSKEYS}/:id`, () => problem(403, 'reauth_required'), { once: true }));
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('Passkeys in personal settings', () => {
  it('adds a named Passkey', async () => {
    const key = stubPasskeys();
    servePasskeys();
    const sent = recordRequests('post', PASSKEYS);
    const { user } = renderApp('/profile');
    await user.click(await screen.findByRole('button', { name: '添加 Passkey' }));
    const dialog = await screen.findByRole('dialog', { name: '添加 Passkey' });

    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('名称不能为空')).toBeTruthy();
    expect(key.create).not.toHaveBeenCalled();

    await user.type(within(dialog).getByLabelText('名称'), 'MacBook Pro');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加 Passkey')).toBeTruthy();
    await waitFor(() => expect(passkeyItem('MacBook Pro')?.textContent).toContain('MacBook Pro'));
    expect(key.create).toHaveBeenCalledTimes(1);
    const created = await key.create.mock.results[0]?.value;
    expect(sent).toEqual([
      {
        method: 'POST',
        path: PASSKEYS,
        body: { name: 'MacBook Pro', credential: expect.objectContaining({ id: created.id }) },
      },
    ]);
  });

  it('keeps the dialog open when the browser prompt is dismissed', async () => {
    stubPasskeys().cancelNext();
    servePasskeys();
    const sent = recordRequests('post', PASSKEYS);
    const { user } = renderApp('/profile');
    await user.click(await screen.findByRole('button', { name: '添加 Passkey' }));
    const dialog = await screen.findByRole('dialog', { name: '添加 Passkey' });
    await user.type(within(dialog).getByLabelText('名称'), 'YubiKey');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByRole('alert')).toHaveProperty(
      'textContent',
      'Passkey 验证已取消或超时',
    );
    expect(passkeyItem('YubiKey')).toBeNull();
    expect(sent).toEqual([]);
  });

  it('hides Passkeys when the server has not enabled them', async () => {
    server.use(
      http.get('/api/v1/auth/providers', () =>
        HttpResponse.json<ProvidersOutputBody>({
          password: true,
          passkey: false,
          passkey_login: false,
          email_link: false,
          providers: [],
        }),
      ),
    );
    const { queryClient } = renderApp('/profile');
    expect(await screen.findByRole('heading', { name: '两步验证' })).toBeTruthy();
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    expect(screen.queryByRole('button', { name: '添加 Passkey' })).toBeNull();
  });

  it('confirms the identity with a Passkey before removing one', async () => {
    const key = stubPasskeys();
    const id = key.register();
    serveMe(account('alice', { passkey_enabled: true }));
    servePasskeys(passkey('MacBook'), passkey('YubiKey'));
    refuseFirstRemoval();
    server.use(
      http.post(`${REAUTH}/passkey/start`, () => passkeyPrompt(id)),
      http.post(REAUTH, () => new HttpResponse(null, { status: 204 })),
    );
    const removals = recordRequests('delete', `${PASSKEYS}/:id`);
    const verifications = recordRequests('post', REAUTH);
    const { user } = renderApp('/profile');

    await user.click(await screen.findByRole('button', { name: '解绑 Passkey YubiKey' }));
    const confirm = await screen.findByRole('alertdialog', { name: '解绑 Passkey YubiKey？' });
    await user.click(within(confirm).getByRole('button', { name: '解绑' }));

    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(within(reauth).getByLabelText('密码')).toBeTruthy();
    expect(removals).toHaveLength(1);
    await user.click(within(reauth).getByRole('button', { name: '使用 Passkey 验证' }));

    expect(await screen.findByText('已解绑 Passkey')).toBeTruthy();
    await waitFor(() => expect(passkeyItem('YubiKey')).toBeNull());
    expect(passkeyItem('MacBook')).toBeTruthy();
    expect(key.get).toHaveBeenCalledTimes(1);
    expect(verifications.map((r) => r.body)).toEqual([{ passkey: expect.objectContaining({ id }) }]);
    const removal = { method: 'DELETE', path: `${PASSKEYS}/YubiKey-id`, body: undefined };
    expect(removals).toEqual([removal, removal]);
  });

  it('lets a user confirm through any provider they have bound', async () => {
    const assign = vi.spyOn(browser, 'assign').mockImplementation(() => {});
    const identities = ['Authentik', 'Keycloak'].map((name) => ({
      id: `${name.toLowerCase()}-id`,
      name,
      bound_at: '2026-01-01T00:00:00Z',
    }));
    const url = '/auth/oidc/callback?state=s1&code=c1';
    serveMe(account('bob', { has_password: false, passkey_enabled: true, identities }));
    servePasskeys(passkey('iPhone'));
    refuseFirstRemoval();
    server.use(
      http.post('/api/v1/auth/oidc/reauth', () =>
        HttpResponse.json<SsoStartOutputBody>({ authorization_url: url }),
      ),
    );
    const sent = recordRequests('post', '/api/v1/auth/oidc/reauth');
    const { user } = renderApp('/profile', 'bob');

    await user.click(await screen.findByRole('button', { name: '解绑 Passkey iPhone' }));
    const confirm = await screen.findByRole('alertdialog', { name: '解绑 Passkey iPhone？' });
    await user.click(within(confirm).getByRole('button', { name: '解绑' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    // No password and no authenticator app: only a Passkey or the provider.
    expect(within(reauth).queryByLabelText('密码')).toBeNull();
    await user.click(within(reauth).getByRole('button', { name: '通过 Keycloak 验证' }));
    await waitFor(() => expect(assign.mock.calls).toEqual([[url]]));
    expect(sent.map((r) => r.body)).toEqual([{ provider: 'keycloak-id', redirect: '/profile' }]);
  });
});
