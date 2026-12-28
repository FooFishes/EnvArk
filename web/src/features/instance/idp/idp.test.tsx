import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { IdentityProvider, IdentityProvidersOutputBody, ProviderUser } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { problem, recordRequests } from '@/test/requests';
import { server } from '@/test/setup';

const page = `/o/${ORG}/instance/idp`;
const ENDPOINT = '/api/v1/instance/idps';

function provider(name: string, issuer: string, users: ProviderUser[] = []): IdentityProvider {
  return {
    id: `${name.toLowerCase()}-id`,
    name,
    protocol: 'oidc',
    issuer,
    client_id: 'envark',
    user_count: users.length,
    users,
    updated_at: '2026-01-01T00:00:00Z',
    updated_by: 'alice',
    version: 'v1',
  };
}

const authentik = provider('Authentik', 'https://auth.example.com/application/o/envark/');
const keycloak = (...users: ProviderUser[]) =>
  provider('Keycloak', 'https://sso.example.com/realms/main', users);
const corp = provider('Corp', 'https://corp.example.com/realms/corp');

const org = { slug: ORG, name: 'Acme' };
const bob: ProviderUser = { username: 'bob', display_name: 'Bob Li', org, other_login: false };
const carol: ProviderUser = { username: 'carol', display_name: 'Carol Wang', org, other_login: false };
/** alice logs in with a password as well. */
const alice: ProviderUser = { username: 'alice', display_name: 'Alice', org, other_login: true };

/** Answers the provider list with what `current` returns at the time of each request. */
function serveProviders(current: () => IdentityProvider[]) {
  server.use(
    http.get(ENDPOINT, () =>
      HttpResponse.json<IdentityProvidersOutputBody>({
        providers: current(),
        callback_url: 'https://envark.example.com/auth/oidc/callback',
      }),
    ),
  );
}

/** The answer when the server could not log in at the provider; nothing is saved. */
const checkFailed = (field: string, code: string, value?: unknown) =>
  problem(422, 'idp_check_failed', { location: `body.${field}`, code, value });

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
    let providers = [authentik, keycloak()];
    serveProviders(() => providers);
    server.use(
      http.post(ENDPOINT, () => checkFailed('issuer', 'discovery_unreachable'), { once: true }),
      http.post(ENDPOINT, () => checkFailed('issuer', 'discovery_status', 404), { once: true }),
      http.post(ENDPOINT, () => {
        providers = [...providers, corp];
        return HttpResponse.json(corp, { status: 201 });
      }),
    );
    const sent = recordRequests('post', ENDPOINT);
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
    const post = (issuer: string) => ({
      method: 'POST',
      path: ENDPOINT,
      body: { name: 'Corp', issuer, client_id: 'envark', client_secret: 'corp-secret' },
    });
    expect(sent).toEqual([
      post('https://sso.invalid/realms/corp'),
      post('https://missing.example.com/realms/corp'),
      post('https://corp.example.com/realms/corp'),
    ]);
  });

  it('checks the form before sending it', async () => {
    const sent = recordRequests('post', ENDPOINT);
    const { user, dialog } = await openNew();
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('名称不能为空')).toBeTruthy();
    expect(within(dialog).getByText('Issuer URL 不能为空')).toBeTruthy();
    expect(within(dialog).getByText('Client ID 不能为空')).toBeTruthy();
    expect(within(dialog).getByText('Client Secret 不能为空')).toBeTruthy();

    await user.type(within(dialog).getByLabelText('Issuer URL'), 'http://auth.example.com');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('Issuer URL 需为 https 地址')).toBeTruthy();
    expect(sent).toEqual([]);
  });

  it('refuses a wrong client secret and a taken name', async () => {
    server.use(
      http.post(ENDPOINT, () => checkFailed('client_secret', 'invalid_client'), { once: true }),
      http.post(ENDPOINT, () => problem(409, 'name_taken', { location: 'body.name', code: 'name_taken' })),
    );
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
    let current = authentik;
    serveProviders(() => [current]);
    server.use(
      http.put(`${ENDPOINT}/:id`, () => {
        current = { ...authentik, name: 'Authentik SSO', version: 'v2' };
        return HttpResponse.json(current);
      }),
    );
    const sent = recordRequests('put', `${ENDPOINT}/:id`);
    const { user } = renderApp(page);
    await user.click(await screen.findByRole('button', { name: '修改 Authentik' }));
    const dialog = await screen.findByRole('dialog', { name: '修改身份提供方 Authentik' });
    expect(within(dialog).getByText('留空则不修改')).toBeTruthy();
    const name = within(dialog).getByLabelText('名称');
    await user.clear(name);
    await user.type(name, 'Authentik SSO');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已修改身份提供方 Authentik SSO')).toBeTruthy();
    expect(await screen.findByRole('rowheader', { name: /Authentik SSO/ })).toBeTruthy();
    // Without client_secret the server keeps the stored one.
    expect(sent).toEqual([
      {
        method: 'PUT',
        path: `${ENDPOINT}/${authentik.id}`,
        body: {
          name: 'Authentik SSO',
          issuer: authentik.issuer,
          client_id: authentik.client_id,
          version: 'v1',
        },
      },
    ]);
  });

  it('removes a provider after the name is typed and the identity confirmed', async () => {
    let providers = [authentik, keycloak(bob)];
    serveProviders(() => providers);
    server.use(
      http.delete(`${ENDPOINT}/:id`, () => problem(403, 'reauth_required'), { once: true }),
      http.delete(`${ENDPOINT}/:id`, () => {
        providers = [authentik];
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const sent = recordRequests('delete', `${ENDPOINT}/:id`);
    const verified = recordRequests('post', '/api/v1/auth/reauth');
    const { user } = renderApp(page);

    await user.click(await screen.findByRole('button', { name: '移除 Keycloak' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Keycloak？' });
    expect(within(confirm).getByText('1 名用户只能通过 Keycloak 登录，移除后将无法登录。')).toBeTruthy();
    const remove = within(confirm).getByRole('button', { name: '移除' });
    expect(remove).toHaveProperty('disabled', true);
    await user.type(within(confirm).getByLabelText('输入 Keycloak 以确认'), 'Keycloak');
    await user.click(remove);

    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));

    expect(await screen.findByText('已移除身份提供方 Keycloak')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('rowheader', { name: /Keycloak/ })).toBeNull());
    expect(verified.map((r) => r.body)).toEqual([{ password: 'envark-demo' }]);
    // The refused request, then the same one again.
    const removal = { method: 'DELETE', path: `${ENDPOINT}/keycloak-id`, body: undefined };
    expect(sent).toEqual([removal, removal]);
  });

  it('keeps a provider whose removal would leave an organization without an administrator', async () => {
    server.use(http.delete(`${ENDPOINT}/:id`, () => problem(409, 'last_org_admin')));
    const { user } = renderApp(page);
    await user.click(await screen.findByRole('button', { name: '移除 Keycloak' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Keycloak？' });
    await user.type(within(confirm).getByLabelText('输入 Keycloak 以确认'), 'Keycloak');
    await user.click(within(confirm).getByRole('button', { name: '移除' }));
    expect(
      await within(confirm).findByText('移除后组织中将没有可登录的组织管理员，先为这些用户设置密码'),
    ).toBeTruthy();
    expect(screen.getByRole('rowheader', { name: /Keycloak/, hidden: true })).toBeTruthy();
  });

  it('lists the users who would be locked out before removing a provider, each linked to their detail page', async () => {
    serveProviders(() => [provider('Authentik', authentik.issuer, [alice]), keycloak(alice, bob, carol)]);
    const { user, queryClient } = renderApp(page);

    // Everyone at Authentik has another way in: nothing to list.
    await user.click(await screen.findByRole('button', { name: '移除 Authentik' }));
    let confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Authentik？' });
    expect(within(confirm).queryByRole('region')).toBeNull();
    await user.click(within(confirm).getByRole('button', { name: '取消' }));
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());

    await user.click(screen.getByRole('button', { name: '移除 Keycloak' }));
    confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Keycloak？' });
    expect(within(confirm).getByText(/2 名用户只能通过 Keycloak 登录/)).toBeTruthy();
    const users = within(confirm).getByRole('region', { name: '先在用户详情页为这些用户设置密码' });
    const links = within(users).getAllByRole('link');
    expect(links.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['bob', `/o/${ORG}/members/users/bob`],
      ['carol', `/o/${ORG}/members/users/carol`],
    ]);
    expect(within(users).getByText('Bob Li')).toBeTruthy();

    await user.click(links[0] as HTMLElement);
    expect(await screen.findByRole('button', { name: '重设密码' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.queryByRole('alertdialog')).toBeNull();
    // The detail page's requests finish before the mock handlers reset.
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
  });

  it('is forbidden to users outside the instance administrators', async () => {
    renderApp(page, 'bob');
    expect(await screen.findByText('无权访问')).toBeTruthy();
  });

  it('shows an empty list', async () => {
    serveProviders(() => []);
    renderApp(page);
    expect(await screen.findByRole('heading', { name: '暂无身份提供方' })).toBeTruthy();
  });
});
