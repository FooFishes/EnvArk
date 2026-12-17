import { screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';

const PAGE = `/o/${ORG}/ca`;

beforeEach(() => {
  sessionStorage.clear();
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:ca');
  vi.spyOn(URL, 'revokeObjectURL').mockReturnValue(undefined);
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
});
afterEach(() => vi.restoreAllMocks());

const frame = () => screen.findByRole('region', { name: '私有 CA' });

describe('private CA list', () => {
  it('lists each root with the CAs below it and switches tabs', async () => {
    const { user, router } = renderApp(PAGE);
    const region = await frame();
    const tabs = within(region).getByRole('navigation', { name: '证书' });
    expect(within(tabs).getByRole('link', { name: '私有 CA' }).getAttribute('aria-current')).toBe('page');
    const table = await within(region).findByRole('table');
    const names = within(table)
      .getAllByRole('rowheader')
      .map((c) => c.textContent);
    expect(names).toEqual(['acme-root', 'dev-https', 'local-https', 'services', 'mtls']);
    const tpl = within(table).getByRole('link', { name: 'mtls' }).closest('tr') as HTMLElement;
    expect(within(tpl).getByText('签发模板')).toBeTruthy();
    expect(within(tpl).getByText('项目 payment-api')).toBeTruthy();
    const root = within(table).getByRole('link', { name: 'acme-root' }).closest('tr') as HTMLElement;
    expect(within(root).getByText('根 CA')).toBeTruthy();
    expect(within(root).getByText('CN=Acme Internal Root CA, O=Acme')).toBeTruthy();
    // The 证书 menu entry stays current on the CA pages.
    expect(screen.getByRole('link', { name: '证书' }).getAttribute('aria-current')).toBe('page');

    await user.click(within(tabs).getByRole('link', { name: '托管证书' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/certs`));
  });

  it('creates a root CA and opens it', async () => {
    const { user, router } = renderApp(PAGE);
    const region = await frame();
    await user.click(await within(region).findByRole('button', { name: '新建 CA' }));
    const dialog = await screen.findByRole('dialog', { name: '新建 CA' });
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(within(dialog).getByText('仅限小写字母、数字与连字符（-），以字母或数字开头')).toBeTruthy();
    expect(within(dialog).getByText('填写通用名称')).toBeTruthy();

    await user.type(within(dialog).getByLabelText('名称'), 'lab-root');
    await user.type(within(dialog).getByLabelText('通用名称（CN）'), 'Lab Root CA');
    await user.click(within(dialog).getByRole('radio', { name: 'RSA 4096' }));
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${PAGE}/lab-root`));
    const page = await screen.findByRole('region', { name: 'lab-root' });
    expect(within(page).getByText('根 CA')).toBeTruthy();
    expect(within(page).getAllByText('CN=Lab Root CA')).toHaveLength(2);
    expect(screen.getByRole('complementary', { name: 'CA 概况' }).textContent).toContain('RSA 4096');
  });

  it('shows the list read-only without edit', async () => {
    renderApp(PAGE, 'carol');
    const region = await frame();
    expect(await within(region).findByRole('table')).toBeTruthy();
    expect(within(region).queryByRole('button', { name: '新建 CA' })).toBeNull();
  });

  it('offers members without 私有 CA the CA certificates to download, and nothing else', async () => {
    const { user } = renderApp(PAGE, 'bob');
    const region = await frame();
    const table = await within(region).findByRole('table');
    // Names and kinds only: no subject, no expiry, no link into a CA.
    expect(
      within(table)
        .getAllByRole('columnheader')
        .map((c) => c.textContent),
    ).toEqual(['名称', '类型', '操作']);
    expect(within(table).queryAllByRole('link')).toHaveLength(0);
    expect(within(table).queryByText('mtls')).toBeNull();
    const services = within(table).getByRole('rowheader', { name: 'services' }).closest('tr') as HTMLElement;
    expect(within(services).getByText('中间 CA')).toBeTruthy();
    await user.click(within(services).getByRole('button', { name: '下载 services 的证书链' }));
    await waitFor(() => expect(URL.createObjectURL).toHaveBeenCalledTimes(1));
    const root = within(table).getByRole('rowheader', { name: 'acme-root' }).closest('tr') as HTMLElement;
    expect(within(root).queryByRole('button', { name: /证书链$/ })).toBeNull();
    expect(within(region).queryByRole('button', { name: '新建 CA' })).toBeNull();
  });

  it('forbids members without 私有 CA to open a CA', async () => {
    renderApp(`${PAGE}/services`, 'bob');
    expect(await screen.findByText('无权访问')).toBeTruthy();
  });
});

describe('private CA detail', () => {
  it('shows the chain and creates an intermediate CA within the parent validity', async () => {
    const { user, router } = renderApp(`${PAGE}/services`);
    const page = await screen.findByRole('region', { name: 'services' });
    expect(within(page).getByText('中间 CA')).toBeTruthy();
    const aside = screen.getByRole('complementary', { name: 'CA 概况' });
    expect(within(aside).getByRole('link', { name: 'acme-root' })).toBeTruthy();

    await user.click(within(page).getByRole('button', { name: '新建中间 CA' }));
    const dialog = await screen.findByRole('dialog', { name: '新建 CA' });
    expect((within(dialog).getByLabelText('上级 CA') as HTMLSelectElement).value).toBe('services');
    await user.type(within(dialog).getByLabelText('名称'), 'payments');
    await user.type(within(dialog).getByLabelText('通用名称（CN）'), 'Acme Payments CA');
    await user.type(within(dialog).getByLabelText('有效期（天）'), '5000');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('有效期不能超过上级 CA 的到期时间')).toBeTruthy();

    await user.clear(within(dialog).getByLabelText('有效期（天）'));
    await user.type(within(dialog).getByLabelText('有效期（天）'), '365');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${PAGE}/payments`));
    const chain = within(await screen.findByRole('complementary', { name: 'CA 概况' }));
    expect(chain.getByRole('link', { name: 'services' })).toBeTruthy();
    expect(chain.getByRole('link', { name: 'acme-root' })).toBeTruthy();
  });

  it('downloads the certificate and the chain', async () => {
    const { user } = renderApp(`${PAGE}/services`, 'carol');
    const page = await screen.findByRole('region', { name: 'services' });
    expect(within(page).queryByRole('button', { name: '删除' })).toBeNull();
    const blob = vi.mocked(URL.createObjectURL);
    await user.click(within(page).getByRole('button', { name: '下载证书链' }));
    await waitFor(() => expect(blob).toHaveBeenCalledTimes(1));
    const [saved] = blob.mock.calls[0] ?? [];
    const text = await (saved as Blob).text();
    expect(text.match(/BEGIN CERTIFICATE/g)).toHaveLength(2);
  });

  it('keeps a CA with CAs below it and deletes a leaf CA after typing its name', async () => {
    const { user, router } = renderApp(`${PAGE}/acme-root`);
    let page = await screen.findByRole('region', { name: 'acme-root' });
    await user.click(within(page).getByRole('button', { name: '删除' }));
    let dialog = await screen.findByRole('alertdialog', { name: '删除 CA acme-root？' });
    expect(within(dialog).getByText('先删除下级 CA：dev-https、services。')).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: '删除' }) as HTMLButtonElement).disabled).toBe(true);
    await user.keyboard('{Escape}');

    await user.click(within(page).getByRole('link', { name: 'dev-https' }));
    page = await screen.findByRole('region', { name: 'dev-https' });
    // Its template goes first.
    await user.click(within(page).getByRole('button', { name: '删除 local-https' }));
    const tplDialog = await screen.findByRole('alertdialog', { name: '删除签发模板 local-https？' });
    await user.click(within(tplDialog).getByRole('button', { name: '删除' }));
    expect(await screen.findByText('已删除签发模板 local-https')).toBeTruthy();
    await user.click(within(page).getByRole('button', { name: '删除' }));
    dialog = await screen.findByRole('alertdialog', { name: '删除 CA dev-https？' });
    await user.type(within(dialog).getByRole('textbox'), 'dev-https');
    await user.click(within(dialog).getByRole('button', { name: '删除' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已删除 CA dev-https')).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).toBe(PAGE));
    const table = await within(await frame()).findByRole('table');
    await waitFor(() => expect(within(table).queryByRole('link', { name: 'dev-https' })).toBeNull());
  });

  it('revokes an intermediate CA, which its parent then lists', async () => {
    const { user } = renderApp(`${PAGE}/dev-https`);
    const page = await screen.findByRole('region', { name: 'dev-https' });
    await user.click(within(page).getByRole('button', { name: '吊销' }));
    const dialog = await screen.findByRole('alertdialog', { name: '吊销 CA dev-https？' });
    await user.selectOptions(within(dialog).getByLabelText('吊销原因'), 'key_compromise');
    const confirm = within(dialog).getByRole('button', { name: '吊销' }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText('输入 dev-https 以确认'), 'dev-https');
    await user.click(confirm);
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已吊销 CA dev-https')).toBeTruthy();
    expect(within(page).getByText('已吊销')).toBeTruthy();
    expect(within(page).queryByRole('button', { name: '吊销' })).toBeNull();
    expect(within(page).queryByRole('button', { name: '新建中间 CA' })).toBeNull();
    const facts = screen.getByRole('complementary', { name: 'CA 概况' });
    expect(within(facts).getByText('私钥泄露')).toBeTruthy();

    await user.click(within(facts).getByRole('link', { name: 'acme-root' }));
    const root = await screen.findByRole('region', { name: 'acme-root' });
    const crl = within(root).getByRole('region', { name: '吊销列表' });
    expect(within(crl).getByRole('rowheader', { name: 'dev-https' })).toBeTruthy();
    expect(within(crl).getByText('私钥泄露')).toBeTruthy();
    expect(within(crl).getByRole('link', { name: '下载 CRL' }).getAttribute('href')).toMatch(
      /^\/api\/v1\/crl\//,
    );
    // Root CAs have no issuer to revoke them.
    expect(within(root).queryByRole('button', { name: '吊销' })).toBeNull();
  });

  it('creates and edits a template of an intermediate CA', async () => {
    const { user } = renderApp(`${PAGE}/services`);
    const page = await screen.findByRole('region', { name: 'services' });
    const templates = within(page).getByRole('region', { name: '签发模板' });
    expect(within(templates).getByRole('rowheader', { name: 'mtls' })).toBeTruthy();

    await user.click(within(templates).getByRole('button', { name: '新建模板' }));
    let dialog = await screen.findByRole('dialog', { name: '新建签发模板' });
    await user.type(within(dialog).getByLabelText('名称'), 'edge');
    await user.type(within(dialog).getByLabelText('允许的域名'), 'edge.internal{enter}*');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('第 2 行：域名格式不正确')).toBeTruthy();
    await user.clear(within(dialog).getByLabelText('允许的域名'));
    await user.type(within(dialog).getByLabelText('允许的域名'), 'edge.internal');
    await user.click(within(dialog).getByRole('radio', { name: '客户端' }));
    await user.clear(within(dialog).getByLabelText('最长有效期（天）'));
    await user.type(within(dialog).getByLabelText('最长有效期（天）'), '30');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await screen.findByText('已新建签发模板 edge')).toBeTruthy();
    const row = (await within(templates).findByRole('rowheader', { name: 'edge' })).closest(
      'tr',
    ) as HTMLElement;
    expect(within(row).getByText('客户端')).toBeTruthy();
    expect(within(row).getByText('30 天')).toBeTruthy();

    await user.click(within(row).getByRole('button', { name: '编辑 edge' }));
    dialog = await screen.findByRole('dialog', { name: '编辑签发模板 edge' });
    expect(within(dialog).queryByLabelText('名称')).toBeNull();
    await user.type(within(dialog).getByLabelText('允许的 IP 段'), '10.1.0.0/24');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存签发模板 edge')).toBeTruthy();
    await waitFor(() => expect(within(row).getByText('edge.internal、10.1.0.0/24')).toBeTruthy());
  });

  it('revokes an issued certificate, which the CRL then lists', async () => {
    const { user } = renderApp(`${PAGE}/services`);
    const page = await screen.findByRole('region', { name: 'services' });
    const list = within(page).getByRole('region', { name: '已签发证书' });
    await user.click(within(list).getByRole('button', { name: '吊销 billing.svc.internal' }));
    const dialog = await screen.findByRole('alertdialog', { name: '吊销证书 billing.svc.internal？' });
    await user.selectOptions(within(dialog).getByLabelText('吊销原因'), 'superseded');
    await user.click(within(dialog).getByRole('button', { name: '吊销' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已吊销证书 billing.svc.internal')).toBeTruthy();
    const row = within(list)
      .getByRole('rowheader', { name: 'billing.svc.internal' })
      .closest('tr') as HTMLElement;
    await waitFor(() => expect(within(row).getByText('已吊销')).toBeTruthy());
    const crl = within(page).getByRole('region', { name: '吊销列表' });
    expect(within(crl).getByText('已被替换')).toBeTruthy();
  });

  it('searches the issued certificates and keeps the text in the address', async () => {
    const { user, router } = renderApp(`${PAGE}/services`);
    const page = await screen.findByRole('region', { name: 'services' });
    const list = within(page).getByRole('region', { name: '已签发证书' });
    expect(within(list).getByRole('rowheader', { name: 'orders.svc.internal' })).toBeTruthy();
    await user.type(within(list).getByLabelText('搜索已签发证书'), 'billing');
    await waitFor(() =>
      expect(within(list).queryByRole('rowheader', { name: 'orders.svc.internal' })).toBeNull(),
    );
    expect(within(list).getByRole('rowheader', { name: 'billing.svc.internal' })).toBeTruthy();
    expect(router.state.location.search).toMatchObject({ issued_q: 'billing' });
    await user.type(within(list).getByLabelText('搜索已签发证书'), 'zzz');
    expect(await within(list).findByText('没有匹配的证书')).toBeTruthy();
  });

  it('shows templates and issued certificates read-only without edit', async () => {
    renderApp(`${PAGE}/services`, 'carol');
    const page = await screen.findByRole('region', { name: 'services' });
    expect(within(page).getByRole('rowheader', { name: 'orders.svc.internal' })).toBeTruthy();
    expect(within(page).queryByRole('button', { name: '新建模板' })).toBeNull();
    expect(within(page).queryByRole('button', { name: /^吊销/ })).toBeNull();
  });
});

describe('template policies', () => {
  it('grants issuing within a template with a path policy', async () => {
    const { user } = renderApp(`/o/${ORG}/members/policies/new?project=payment-api`);
    const scope = await screen.findByRole('textbox', { name: '授权范围' }, { timeout: 3000 });
    await user.type(scope, 'tpl:nope');
    expect(await screen.findByText('payment-api 中没有签发模板 nope')).toBeTruthy();
    await user.clear(scope);
    await user.type(scope, 'tpl:*');
    expect(await screen.findByText('全部签发模板（1）')).toBeTruthy();
    expect(screen.getByRole('checkbox', { name: /申请证书/ })).toBeTruthy();
    expect(screen.queryByRole('checkbox', { name: /查看证书/ })).toBeNull();
  });
});
