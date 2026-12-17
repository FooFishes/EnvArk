import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { setLoginIdp, ssoState } from '@/mocks/sso';
import { server } from '@/test/setup';

const page = `/o/${ORG}/instance/idp`;

async function openNew() {
  const view = renderApp(page);
  await view.user.click(await screen.findByRole('button', { name: '新增身份提供方' }));
  const dialog = await screen.findByRole('dialog', { name: '新增身份提供方' });
  return { ...view, dialog };
}

describe('身份提供方', () => {
  it('lists the providers and filters them', async () => {
    const { user } = renderApp(page);
    expect(await screen.findByRole('rowheader', { name: /Authentik/ })).toBeTruthy();
    expect(screen.getByRole('rowheader', { name: /Keycloak/ })).toBeTruthy();
    expect(screen.getByText('2 个身份提供方')).toBeTruthy();
    expect(screen.getByText('https://auth.example.com/application/o/envark/')).toBeTruthy();

    await user.type(screen.getByLabelText('筛选身份提供方'), 'realms');
    expect(screen.getByText('1 个身份提供方')).toBeTruthy();
    expect(screen.queryByRole('rowheader', { name: /Authentik/ })).toBeNull();
  });

  it('keeps the search text after a reload', async () => {
    renderApp(`${page}?q=realms`);
    expect(await screen.findByRole('rowheader', { name: /Keycloak/ })).toBeTruthy();
    expect(screen.queryByRole('rowheader', { name: /Authentik/ })).toBeNull();
    expect((screen.getByLabelText('筛选身份提供方') as HTMLInputElement).value).toBe('realms');
  });

  it('does not save a provider it cannot reach, and says why', async () => {
    const { user, dialog } = await openNew();
    expect(within(dialog).getByText('OIDC')).toBeTruthy();
    expect(within(dialog).getByDisplayValue(/\/auth\/oidc\/callback$/)).toBeTruthy();

    await user.type(within(dialog).getByLabelText('名称'), 'Corp');
    expect(within(dialog).getByText('登录页面显示为「使用 Corp 登录」')).toBeTruthy();
    await user.type(within(dialog).getByLabelText('Issuer URL'), 'https://sso.invalid/realms/corp');
    await user.type(within(dialog).getByLabelText('Client ID'), 'envark');
    await user.type(within(dialog).getByLabelText('Client Secret'), 'corp-secret');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));

    const alert = await within(dialog).findByRole('alert');
    expect(alert.textContent).toContain('无法连接身份提供方，未保存');
    expect(alert.textContent).toContain('无法连接 Issuer URL');
    expect(ssoState().idps).toHaveLength(2);

    const issuer = within(dialog).getByLabelText('Issuer URL');
    await user.clear(issuer);
    await user.type(issuer, 'https://missing.example.com/realms/corp');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(
      await within(dialog).findByText('Issuer URL 下的 /.well-known/openid-configuration 返回 404'),
    ).toBeTruthy();

    await user.clear(issuer);
    await user.type(issuer, 'https://corp.example.com/realms/corp');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已新增身份提供方 Corp')).toBeTruthy();
    expect(await screen.findByRole('rowheader', { name: /Corp/ })).toBeTruthy();
    expect(db.audit[0]).toMatchObject({ action: 'idp.create', resource: 'Corp' });
  });

  it('checks the form before sending it', async () => {
    const { user, dialog } = await openNew();
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('名称不能为空')).toBeTruthy();
    expect(within(dialog).getByText('Issuer URL 不能为空')).toBeTruthy();
    expect(within(dialog).getByText('Client ID 不能为空')).toBeTruthy();
    expect(within(dialog).getByText('Client Secret 不能为空')).toBeTruthy();

    await user.type(within(dialog).getByLabelText('Issuer URL'), 'http://auth.example.com');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('Issuer URL 需为 https 地址')).toBeTruthy();
  });

  it('refuses a wrong client secret and a taken name', async () => {
    const { user, dialog } = await openNew();
    await user.type(within(dialog).getByLabelText('名称'), 'keycloak');
    await user.type(within(dialog).getByLabelText('Issuer URL'), 'https://corp.example.com');
    await user.type(within(dialog).getByLabelText('Client ID'), 'envark');
    await user.type(within(dialog).getByLabelText('Client Secret'), 'wrong-secret');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('Client ID 或 Client Secret 不正确')).toBeTruthy();

    const secret = within(dialog).getByLabelText('Client Secret');
    await user.clear(secret);
    await user.type(secret, 'right-secret');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('名称已被占用')).toBeTruthy();
  });

  it('changes a provider and keeps its secret when left empty', async () => {
    const { user } = renderApp(page);
    await user.click(await screen.findByRole('button', { name: '修改 Authentik' }));
    const dialog = await screen.findByRole('dialog', { name: '修改身份提供方 Authentik' });
    expect(within(dialog).getByText('留空则不修改')).toBeTruthy();
    const name = within(dialog).getByLabelText('名称');
    await user.clear(name);
    await user.type(name, 'Authentik SSO');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已修改身份提供方 Authentik SSO')).toBeTruthy();
    expect(ssoState().idps.find((p) => p.name === 'Authentik SSO')?.clientSecret).toBe('authentik-secret');
  });

  it('removes a provider after the name is typed and the identity confirmed', async () => {
    const keycloak = ssoState().idps.find((p) => p.name === 'Keycloak');
    const bob = db.users.find((u) => u.username === 'bob');
    if (!keycloak || !bob) throw new Error('missing fixture');
    setLoginIdp(bob.id, keycloak.id);
    const { user } = renderApp(page);

    await user.click(await screen.findByRole('button', { name: '移除 Keycloak' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Keycloak？' });
    expect(
      within(confirm).getByText(
        '通过 Keycloak 登录的 1 名用户将无法登录，登录页面不再显示「使用 Keycloak 登录」。',
      ),
    ).toBeTruthy();
    const remove = within(confirm).getByRole('button', { name: '移除' });
    expect(remove).toHaveProperty('disabled', true);
    await user.type(within(confirm).getByLabelText('输入 Keycloak 以确认'), 'Keycloak');
    await user.click(remove);

    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));

    expect(await screen.findByText('已移除身份提供方 Keycloak')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('rowheader', { name: /Keycloak/ })).toBeNull());
    expect(ssoState().logins[bob.id]).toBeUndefined();
    expect(db.audit[0]).toMatchObject({ action: 'idp.delete', resource: 'Keycloak' });
  });

  it('keeps a provider whose removal would leave an organization without an administrator', async () => {
    server.use(
      http.delete('/api/v1/instance/idps/:id', () =>
        HttpResponse.json({ status: 409, code: 'last_org_admin', title: 'Conflict' }, { status: 409 }),
      ),
    );
    const { user } = renderApp(page);
    await user.click(await screen.findByRole('button', { name: '移除 Keycloak' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Keycloak？' });
    await user.type(within(confirm).getByLabelText('输入 Keycloak 以确认'), 'Keycloak');
    await user.click(within(confirm).getByRole('button', { name: '移除' }));
    expect(
      await within(confirm).findByText('移除后组织中将没有可登录的组织管理员，先为这些用户更换登录方式'),
    ).toBeTruthy();
    expect(screen.getByRole('rowheader', { name: /Keycloak/, hidden: true })).toBeTruthy();
  });

  it('lists the users of a provider before removing it, each linked to their detail page', async () => {
    const keycloak = ssoState().idps.find((p) => p.name === 'Keycloak');
    const bob = db.users.find((u) => u.username === 'bob');
    const carol = db.users.find((u) => u.username === 'carol');
    if (!keycloak || !bob || !carol) throw new Error('missing fixture');
    setLoginIdp(carol.id, keycloak.id);
    setLoginIdp(bob.id, keycloak.id);
    const { user, queryClient } = renderApp(page);

    // Nobody logs in through Authentik: nothing to list.
    await user.click(await screen.findByRole('button', { name: '移除 Authentik' }));
    let confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Authentik？' });
    expect(within(confirm).queryByRole('region')).toBeNull();
    await user.click(within(confirm).getByRole('button', { name: '取消' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());

    await user.click(screen.getByRole('button', { name: '移除 Keycloak' }));
    confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Keycloak？' });
    expect(within(confirm).getByText(/通过 Keycloak 登录的 2 名用户将无法登录/)).toBeTruthy();
    const users = within(confirm).getByRole('region', { name: '先在用户详情页更换这些用户的登录方式' });
    const links = within(users).getAllByRole('link');
    expect(links.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['bob', `/o/${ORG}/members/users/bob`],
      ['carol', `/o/${ORG}/members/users/carol`],
    ]);
    expect(within(users).getByText('Bob Li')).toBeTruthy();

    await user.click(links[0] as HTMLElement);
    expect(await screen.findByRole('button', { name: '更换登录方式' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    // The detail page's requests finish before the mock handlers reset.
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
  });

  it('is forbidden to users outside the instance administrators', async () => {
    renderApp(page, 'bob');
    expect(await screen.findByText('无权访问')).toBeTruthy();
  });

  it('shows an empty list', async () => {
    ssoState().idps = [];
    renderApp(page);
    expect(await screen.findByRole('heading', { name: '暂无身份提供方' })).toBeTruthy();
  });
});
