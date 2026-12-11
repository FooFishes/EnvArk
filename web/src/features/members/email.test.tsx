import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { setLoginIdp, ssoState } from '@/mocks/sso';
import { renderMembers, serveMembers } from './testing';

serveMembers();

const USERS = `/o/${ORG}/members/users`;

const userNamed = (name: string) => {
  const u = db.users.find((x) => x.username === name);
  if (!u) throw new Error(`no user ${name}`);
  return u;
};

/** The email the detail page shows. */
async function shownEmail() {
  const label = await screen.findByText('邮箱', { selector: 'dt' }, { timeout: 3000 });
  return label.nextElementSibling?.firstElementChild?.textContent;
}

async function openChange(username: string) {
  const view = renderMembers(`${USERS}/${username}`);
  await view.user.click(await screen.findByRole('button', { name: '修改邮箱' }, { timeout: 3000 }));
  const dialog = await screen.findByRole('dialog', { name: /修改邮箱/ });
  return { ...view, dialog };
}

describe('changing the email of a user', () => {
  it('changes the email on the user detail page', async () => {
    const { user, dialog } = await openChange('bob');
    const input = within(dialog).getByLabelText('邮箱');
    expect(input).toHaveProperty('value', 'bob@acme.example');

    await user.clear(input);
    await user.type(input, 'bob@');
    await user.type(input, ' new.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('邮箱格式不正确')).toBeTruthy();

    await user.clear(input);
    await user.type(input, 'bob@new.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已将 bob 的邮箱改为 bob@new.example')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /修改邮箱/ })).toBeNull());
    await waitFor(async () => expect(await shownEmail()).toBe('bob@new.example'));
    expect(userNamed('bob').email).toBe('bob@new.example');
    expect(db.audit[0]).toMatchObject({
      action: 'member.email_change',
      actor: 'alice',
      resource: 'bob',
      detail: { from_email: 'bob@acme.example', to_email: 'bob@new.example' },
    });
  });

  it('removes the email of a local account', async () => {
    const { user, dialog } = await openChange('bob');
    expect(within(dialog).getByText('留空则移除邮箱')).toBeTruthy();
    await user.clear(within(dialog).getByLabelText('邮箱'));
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已移除邮箱')).toBeTruthy();
    await waitFor(async () => expect(await shownEmail()).toBe('—'));
    expect(userNamed('bob').email).toBeNull();
  });

  it('keeps an email for a user of an identity provider, and no two waiting with it', async () => {
    const authentik = ssoState().idps.find((p) => p.name === 'Authentik');
    if (!authentik) throw new Error('no provider');
    setLoginIdp(userNamed('bob').id, authentik.id);
    setLoginIdp(userNamed('carol').id, authentik.id);
    const { user, dialog } = await openChange('bob');
    const input = within(dialog).getByLabelText('邮箱');

    await user.clear(input);
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('单点登录用户需填写邮箱')).toBeTruthy();

    // A typo is fixed here, but not into the email another user waits with.
    await user.type(input, 'Carol@acme.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('已有用户以此邮箱等待通过该身份提供方首次登录')).toBeTruthy();
    expect(userNamed('bob').email).toBe('bob@acme.example');

    await user.clear(input);
    await user.type(input, 'bob@acme.com');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已将 bob 的邮箱改为 bob@acme.com')).toBeTruthy();
  });

  it('offers no change of the own email', async () => {
    renderMembers(`${USERS}/alice`);
    expect(await shownEmail()).toBe('alice@acme.example');
    expect(screen.queryByRole('button', { name: '修改邮箱' })).toBeNull();
  });

  it('shows the email read-only to an auditor', async () => {
    renderMembers(`${USERS}/bob`, 'carol');
    expect(await shownEmail()).toBe('bob@acme.example');
    expect(screen.queryByRole('button', { name: '修改邮箱' })).toBeNull();
  });
});
