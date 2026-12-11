import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { setLoginIdp, ssoState } from '@/mocks/sso';

const userNamed = (name: string) => {
  const u = db.users.find((x) => x.username === name);
  if (!u) throw new Error(`no user ${name}`);
  return u;
};

describe('邮箱 in personal settings', () => {
  it('changes the email after the identity is confirmed', async () => {
    const { user } = renderApp(`/o/${ORG}/profile`, 'bob');
    expect(await screen.findByText('bob@acme.example')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '修改邮箱' }));
    const dialog = await screen.findByRole('dialog', { name: '修改邮箱' });
    const input = within(dialog).getByLabelText('邮箱');
    expect(input).toHaveProperty('value', 'bob@acme.example');

    await user.clear(input);
    await user.type(input, 'bob at new.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('邮箱格式不正确')).toBeTruthy();

    await user.clear(input);
    await user.type(input, ' bob@new.example ');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(within(reauth).getByText('距上次验证已超过 10 分钟，修改邮箱前需重新验证')).toBeTruthy();
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));

    expect(await screen.findByText('已修改邮箱')).toBeTruthy();
    expect(await screen.findByText('bob@new.example')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重新验证身份' })).toBeNull());
    expect(screen.queryByRole('dialog', { name: '修改邮箱' })).toBeNull();
    expect(userNamed('bob').email).toBe('bob@new.example');
    expect(db.audit[0]).toMatchObject({
      action: 'member.email_change',
      actor: 'bob',
      detail: { from_email: 'bob@acme.example', to_email: 'bob@new.example' },
    });
  });

  it('fills in a missing email and removes it again', async () => {
    const { user } = renderApp(`/o/${ORG}/profile`, 'dave');
    await user.click(await screen.findByRole('button', { name: '填写邮箱' }));
    let dialog = await screen.findByRole('dialog', { name: '填写邮箱' });
    await user.type(within(dialog).getByLabelText('邮箱'), 'dave@acme.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('dave@acme.example')).toBeTruthy();

    // Verified just now: no second verification.
    await user.click(screen.getByRole('button', { name: '修改邮箱' }));
    dialog = await screen.findByRole('dialog', { name: '修改邮箱' });
    expect(within(dialog).getByText('留空则移除邮箱')).toBeTruthy();
    await user.clear(within(dialog).getByLabelText('邮箱'));
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已移除邮箱')).toBeTruthy();
    expect(await screen.findByRole('button', { name: '填写邮箱' })).toBeTruthy();
    expect(userNamed('dave').email).toBeNull();
  });

  it('shows the email of an identity provider user without a way to change it', async () => {
    const carol = userNamed('carol');
    const idp = ssoState().idps[0];
    if (!idp) throw new Error('no provider');
    carol.password = '';
    setLoginIdp(carol.id, idp.id);
    renderApp(`/o/${ORG}/profile`, 'carol');
    expect(await screen.findByText('carol@acme.example')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '修改邮箱' })).toBeNull();
  });
});
