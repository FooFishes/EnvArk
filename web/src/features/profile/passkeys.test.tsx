import { screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { browser } from '@/features/entry/auth';
import { ORG, renderApp } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { addPasskey, setLoginIdp, ssoState } from '@/mocks/sso';
import { stubPasskeys } from '@/test/passkeys';

const userNamed = (name: string) => {
  const u = db.users.find((x) => x.username === name);
  if (!u) throw new Error(`no user ${name}`);
  return u;
};

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('Passkeys in personal settings', () => {
  it('adds a named Passkey', async () => {
    const key = stubPasskeys();
    const { user } = renderApp(`/o/${ORG}/profile`);
    await user.click(await screen.findByRole('button', { name: '添加 Passkey' }));
    const dialog = await screen.findByRole('dialog', { name: '添加 Passkey' });

    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('名称不能为空')).toBeTruthy();
    expect(key.create).not.toHaveBeenCalled();

    await user.type(within(dialog).getByLabelText('名称'), 'MacBook Pro');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加 Passkey')).toBeTruthy();
    expect(await screen.findByRole('rowheader', { name: 'Passkey MacBook Pro' })).toBeTruthy();
    expect(key.create).toHaveBeenCalledTimes(1);
    expect(db.audit[0]).toMatchObject({ action: 'passkey.create', actor: 'alice' });
  });

  it('keeps the dialog open when the browser prompt is dismissed', async () => {
    const key = stubPasskeys();
    key.cancelNext();
    const { user } = renderApp(`/o/${ORG}/profile`);
    await user.click(await screen.findByRole('button', { name: '添加 Passkey' }));
    const dialog = await screen.findByRole('dialog', { name: '添加 Passkey' });
    await user.type(within(dialog).getByLabelText('名称'), 'YubiKey');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByRole('alert')).toHaveProperty(
      'textContent',
      'Passkey 验证已取消或超时',
    );
    expect(screen.queryByRole('rowheader', { name: 'Passkey YubiKey' })).toBeNull();
  });

  it('hides Passkeys when the server has not enabled them', async () => {
    ssoState().passkey = false;
    renderApp(`/o/${ORG}/profile`);
    expect(await screen.findByRole('heading', { name: '两步验证' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '添加 Passkey' })).toBeNull();
  });

  it('confirms the identity with a Passkey before removing one', async () => {
    const key = stubPasskeys();
    const alice = userNamed('alice');
    addPasskey(alice.id, key.register(), 'MacBook Pro');
    addPasskey(alice.id, key.register(), 'YubiKey 5C');
    const { user } = renderApp(`/o/${ORG}/profile`);

    await user.click(await screen.findByRole('button', { name: '解绑 Passkey YubiKey 5C' }));
    const confirm = await screen.findByRole('alertdialog', { name: '解绑 Passkey YubiKey 5C？' });
    await user.click(within(confirm).getByRole('button', { name: '解绑' }));

    // The last verification is older than 10 minutes.
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(within(reauth).getByLabelText('密码')).toBeTruthy();
    await user.click(within(reauth).getByRole('button', { name: '使用 Passkey 验证' }));

    expect(await screen.findByText('已解绑 Passkey')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('rowheader', { name: 'Passkey YubiKey 5C' })).toBeNull());
    expect(screen.getByRole('rowheader', { name: 'Passkey MacBook Pro' })).toBeTruthy();
    expect(key.get).toHaveBeenCalledTimes(1);
    expect(db.audit[0]).toMatchObject({ action: 'passkey.delete', actor: 'alice' });
  });

  it('lets a user of an identity provider confirm through the provider', async () => {
    const assign = vi.spyOn(browser, 'assign').mockImplementation(() => {});
    const bob = userNamed('bob');
    bob.password = '';
    setLoginIdp(bob.id, ssoState().idps[0]?.id ?? '');
    const key = stubPasskeys();
    addPasskey(bob.id, key.register(), 'iPhone');
    const { user } = renderApp(`/o/${ORG}/profile`, 'bob');

    await user.click(await screen.findByRole('button', { name: '解绑 Passkey iPhone' }));
    const confirm = await screen.findByRole('alertdialog', { name: '解绑 Passkey iPhone？' });
    await user.click(within(confirm).getByRole('button', { name: '解绑' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    // No password and no authenticator app: only a Passkey or the provider.
    expect(within(reauth).queryByLabelText('密码')).toBeNull();
    await user.click(within(reauth).getByRole('button', { name: '通过 Authentik 验证' }));
    await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
    expect(assign.mock.calls[0]?.[0]).toMatch(/^\/auth\/oidc\/callback\?state=/);
  });
});
