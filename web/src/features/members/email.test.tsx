import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { MemberDetailOutputBody, MemberSummary } from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { recordRequests, validationFailed } from '@/test/requests';
import { server } from '@/test/setup';
import { renderMembers, serveMembers } from './testing';

serveMembers();

const USERS = `/o/${ORG}/members/users`;

const EMAIL_ENDPOINT = '/api/v1/orgs/:org/members/:user/email';
const BOB_EMAIL = `/api/v1/orgs/${ORG}/members/bob/email`;

/** bob as a user who logs in through an identity provider. */
const ssoBob: MemberSummary = {
  id: 'bob-id',
  username: 'bob',
  display_name: 'Bob',
  email: 'bob@acme.example',
  roles: [{ role: { id: 'member', name: 'member', builtin: true } }],
  groups: [],
  mfa: [],
  login_method: 'sso',
  idp: { id: 'authentik-id', name: 'Authentik' },
  disabled: false,
  shared: false,
  joined_at: '2026-01-01T00:00:00Z',
  version: 'v1',
};
const ssoDetail: MemberDetailOutputBody = {
  member: ssoBob,
  groups: [],
  policies: [],
  permissions: {},
  is_self: false,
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
    const sent = recordRequests('put', EMAIL_ENDPOINT);
    const { user, dialog } = await openChange('bob');
    const input = within(dialog).getByLabelText('邮箱');
    expect(input).toHaveProperty('value', 'bob@acme.example');

    await user.clear(input);
    await user.type(input, 'bob@');
    await user.type(input, ' new.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('邮箱格式不正确')).toBeTruthy();
    expect(sent).toEqual([]);

    await user.clear(input);
    await user.type(input, 'bob@new.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已将 bob 的邮箱改为 bob@new.example')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /修改邮箱/ })).toBeNull());
    await waitFor(async () => expect(await shownEmail()).toBe('bob@new.example'));
    expect(sent).toEqual([
      { method: 'PUT', path: BOB_EMAIL, body: { email: 'bob@new.example', version: expect.any(String) } },
    ]);
  });

  it('removes the email of a local account', async () => {
    const sent = recordRequests('put', EMAIL_ENDPOINT);
    const { user, dialog } = await openChange('bob');
    expect(within(dialog).getByText('留空则移除邮箱')).toBeTruthy();
    await user.clear(within(dialog).getByLabelText('邮箱'));
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已移除邮箱')).toBeTruthy();
    await waitFor(async () => expect(await shownEmail()).toBe('—'));
    expect(sent).toEqual([
      { method: 'PUT', path: BOB_EMAIL, body: { email: '', version: expect.any(String) } },
    ]);
  });

  it('keeps an email for a user of an identity provider, and no two waiting with it', async () => {
    server.use(
      http.get('/api/v1/orgs/:org/members/:user', () => HttpResponse.json(ssoDetail)),
      http.put(
        EMAIL_ENDPOINT,
        () =>
          validationFailed({
            location: 'body.email',
            code: 'email_taken',
            message: 'another user of this provider waits for this email',
          }),
        { once: true },
      ),
      http.put(EMAIL_ENDPOINT, () => HttpResponse.json({ ...ssoBob, email: 'bob@acme.com', version: 'v2' })),
    );
    const sent = recordRequests('put', EMAIL_ENDPOINT);
    const { user, dialog } = await openChange('bob');
    const input = within(dialog).getByLabelText('邮箱');
    expect(within(dialog).queryByText('留空则移除邮箱')).toBeNull();

    await user.clear(input);
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('单点登录用户需填写邮箱')).toBeTruthy();
    expect(sent).toEqual([]);

    // A typo is fixed here, but not into the email another user waits with.
    await user.type(input, 'Carol@acme.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('已有用户以此邮箱等待通过该身份提供方首次登录')).toBeTruthy();
    expect(input).toHaveProperty('value', 'Carol@acme.example');

    await user.clear(input);
    await user.type(input, 'bob@acme.com');
    expect(within(dialog).queryByText('已有用户以此邮箱等待通过该身份提供方首次登录')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已将 bob 的邮箱改为 bob@acme.com')).toBeTruthy();
    expect(sent).toEqual([
      { method: 'PUT', path: BOB_EMAIL, body: { email: 'Carol@acme.example', version: 'v1' } },
      { method: 'PUT', path: BOB_EMAIL, body: { email: 'bob@acme.com', version: 'v1' } },
    ]);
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
