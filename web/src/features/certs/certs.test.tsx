import { screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { st } from '@/mocks/membersDb';

/** Takes 证书托管 out of every custom role, so bob is a member without certificates. */
const withoutHosted = () => {
  for (const r of st().roles) delete r.permissions.items['certificates.hosted'];
};

const file = (name: string, content: string) =>
  new File([content], name, { type: 'application/octet-stream' });

beforeEach(() => {
  sessionStorage.clear();
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:cert');
  vi.spyOn(URL, 'revokeObjectURL').mockReturnValue(undefined);
  // Following the download link would move the test document to the blob address.
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
});
afterEach(() => vi.restoreAllMocks());

describe('certificate list', () => {
  it('lists certificates with expiry marks, filters and opens one', async () => {
    const { user, router } = renderApp(`/o/${ORG}/certs`);
    const table = await screen.findByRole('table');
    // Sorted by expiry, nearest first; the key without expiry goes last.
    const names = within(table)
      .getAllByRole('rowheader')
      .map((c) => c.textContent);
    expect(names[0]).toBe('legacy-admin');
    expect(names.at(-1)).toBe('apns-auth-key');
    expect(screen.getByRole('button', { name: '全部（8）' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '即将到期（2）' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '已过期（1）' })).toBeTruthy();
    const api = within(table).getByRole('link', { name: 'api-example-com' }).closest('tr') as HTMLElement;
    expect(within(api).getByText('即将到期')).toBeTruthy();
    expect(within(api).getByText('7 天后到期')).toBeTruthy();
    const key = within(table).getByRole('link', { name: 'apns-auth-key' }).closest('tr') as HTMLElement;
    expect(within(key).getByText('无到期时间')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '即将到期（2）' }));
    await waitFor(() => expect(within(table).getAllByRole('rowheader')).toHaveLength(2));
    expect(router.state.location.search).toEqual({ filter: 'expiring' });

    await user.type(screen.getByLabelText('筛选证书'), 'wechat');
    await waitFor(() => expect(within(table).getAllByRole('rowheader')).toHaveLength(1));
    await user.click(within(table).getByRole('link', { name: 'wechat-pay-merchant' }));
    expect(await screen.findByRole('heading', { name: '解析项' })).toBeTruthy();
    expect(router.state.location.pathname).toBe(`/o/${ORG}/certs/payment-api/wechat-pay-merchant`);
  });

  it('spans every project and narrows to some', async () => {
    const { user } = renderApp(`/o/${ORG}/certs`);
    const table = await screen.findByRole('table');
    expect(within(table).getByRole('columnheader', { name: '项目' })).toBeTruthy();
    const api = within(table).getByRole('link', { name: 'api-example-com' }).closest('tr') as HTMLElement;
    expect(within(api).getByText('payment-api')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: /^项目：全部项目/ }));
    await user.click(await screen.findByRole('menuitemcheckbox', { name: '全选' }));
    await user.click(screen.getByRole('menuitemcheckbox', { name: 'web-app' }));
    expect(screen.getByRole('button', { name: /^项目：已选 \d+ 项$/ })).toBeTruthy();
    await waitFor(() => expect(within(table).queryByRole('link', { name: 'shop-example-com' })).toBeNull());
  });

  it('opens one project from a link', async () => {
    renderApp(`/o/${ORG}/certs?projects=web-app`);
    const table = await screen.findByRole('table');
    await waitFor(() =>
      expect(
        within(table)
          .getAllByRole('rowheader')
          .map((c) => c.textContent),
      ).toEqual(['legacy-admin', 'shop-example-com', 'www-example-com']),
    );
    expect(within(table).queryByRole('columnheader', { name: '项目' })).toBeNull();
  });

  it('is read-only for auditors', async () => {
    renderApp(`/o/${ORG}/certs`, 'carol');
    expect(await screen.findByRole('table')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '上传证书' })).toBeNull();
  });

  it('sends members without the certificate group to the CA certificates', async () => {
    withoutHosted();
    const { router } = renderApp(`/o/${ORG}/certs`, 'bob');
    const region = await screen.findByRole('region', { name: '私有 CA' });
    expect(router.state.location.pathname).toBe(`/o/${ORG}/ca`);
    expect(within(region).queryByRole('link', { name: '托管证书' })).toBeNull();
    expect(screen.getByRole('link', { name: '证书' })).toBeTruthy();
  });
});

describe('certificate upload', () => {
  it('names the cause under the field and saves once the file opens', async () => {
    const { user, router } = renderApp(`/o/${ORG}/certs`);
    await user.click(await screen.findByRole('button', { name: '上传证书' }));
    const dialog = await screen.findByRole('dialog');
    await user.selectOptions(within(dialog).getByLabelText('项目'), 'payment-api');
    const input = within(dialog).getByLabelText('文件');

    await user.upload(input, file('broken.pem', 'garbage'));
    expect(await within(dialog).findByText('无法识别文件内容')).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: '保存' }).hasAttribute('disabled')).toBe(true);

    await user.upload(input, file('shop-api.p12', 'binary'));
    expect(await within(dialog).findByText('文件已加密，需要文件密码')).toBeTruthy();
    expect(within(dialog).getByText('已加密')).toBeTruthy();

    await user.type(within(dialog).getByLabelText('文件密码'), 'wrong');
    expect(await within(dialog).findByText('文件密码不正确')).toBeTruthy();

    await user.clear(within(dialog).getByLabelText('文件密码'));
    await user.type(within(dialog).getByLabelText('文件密码'), 'changeit');
    expect(await within(dialog).findByText('证书链完整（2 张）')).toBeTruthy();
    expect(within(dialog).getByText('已包含（ECDSA P-256），不显示内容')).toBeTruthy();
    expect((within(dialog).getByLabelText('名称') as HTMLInputElement).value).toBe('shop-api');

    await user.clear(within(dialog).getByLabelText('名称'));
    await user.type(within(dialog).getByLabelText('名称'), 'api-example-com');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('名称已被占用')).toBeTruthy();

    await user.clear(within(dialog).getByLabelText('名称'));
    await user.type(within(dialog).getByLabelText('名称'), 'shop-api');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/certs/payment-api/shop-api`));
    expect(await screen.findByText('已上传证书 shop-api')).toBeTruthy();
  });
});

describe('certificate detail', () => {
  it('shows the parsed items, the missing intermediate and the reminders', async () => {
    renderApp(`/o/${ORG}/certs/payment-api/api-example-com`);
    expect(await screen.findByText('证书链不完整')).toBeTruthy();
    expect(screen.getAllByText('缺失').length).toBeGreaterThan(0);
    expect(screen.getByText('DNS api-internal.example.com')).toBeTruthy();
    expect(screen.getByText('不是 CA；路径长度限制 —')).toBeTruthy();
    expect(screen.getByText('证书透明度 SCT（2 条）')).toBeTruthy();
    expect(screen.getByText('已保存，不显示')).toBeTruthy();
    expect(screen.getByText('距到期 30 天')).toBeTruthy();
    expect(screen.getAllByRole('row')).toHaveLength(4); // the header and three versions
  });

  it('opens the parsed items of every certificate in a complete chain', async () => {
    const { user } = renderApp(`/o/${ORG}/certs/web-app/shop-example-com`);
    const facts = await screen.findByRole('complementary', { name: '证书概况' });
    expect(within(facts).getByText('证书链完整')).toBeTruthy();
    expect(screen.queryByText('证书链不完整')).toBeNull();
    expect(screen.getByRole('heading', { name: '解析项' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: '其他扩展' })).toBeTruthy();

    const second = within(facts).getByRole('button', { name: /^查看第 2 张的解析项/ });
    expect(second.getAttribute('aria-pressed')).toBe('false');
    await user.click(second);
    expect(second.getAttribute('aria-pressed')).toBe('true');
    expect(await screen.findByRole('heading', { name: '解析项（中间证书 2）' })).toBeTruthy();
    expect(screen.getByText('是 CA；路径长度限制 0')).toBeTruthy();
    expect(screen.getByText('RSA 2048')).toBeTruthy();
    // The intermediate carries no other extension.
    expect(screen.queryByRole('heading', { name: '其他扩展' })).toBeNull();

    await user.click(within(facts).getByRole('button', { name: /^查看第 1 张的解析项/ }));
    expect(await screen.findByRole('heading', { name: '解析项' })).toBeTruthy();
  });

  it('requires an export password for PKCS#12 and JKS', async () => {
    const { user } = renderApp(`/o/${ORG}/certs/web-app/shop-example-com`);
    await user.click(await screen.findByRole('button', { name: '下载' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText('私钥')).toBeTruthy();

    await user.click(within(dialog).getByRole('radio', { name: /PKCS#12/ }));
    await user.click(within(dialog).getByRole('button', { name: '下载' }));
    expect(within(dialog).getByText('PKCS#12 与 JKS 格式必须设置导出密码')).toBeTruthy();
    expect(URL.createObjectURL).not.toHaveBeenCalled();

    await user.type(within(dialog).getByLabelText('导出密码'), 'abc');
    await user.click(within(dialog).getByRole('button', { name: '下载' }));
    expect(within(dialog).getByText('导出密码至少 6 位')).toBeTruthy();

    await user.type(within(dialog).getByLabelText('导出密码'), 'def');
    await user.click(within(dialog).getByRole('button', { name: '下载' }));
    expect(await screen.findByText('已下载 shop-example-com.p12')).toBeTruthy();
    expect(URL.createObjectURL).toHaveBeenCalledTimes(1);
    const { db } = await import('@/mocks/handlers');
    expect(db.audit[0]).toMatchObject({ action: 'cert.export', detail: { private_key: true } });
  });

  it('downloads without the private key for viewers and hides changes', async () => {
    const { user } = renderApp(`/o/${ORG}/certs/web-app/shop-example-com`, 'carol');
    await user.click(await screen.findByRole('button', { name: '下载' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText('不含私钥')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '上传新版本' })).toBeNull();
    expect(screen.queryByRole('button', { name: '删除' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: '下载' }));
    expect(await screen.findByText('已下载 shop-example-com.pem')).toBeTruthy();
    const { db } = await import('@/mocks/handlers');
    expect(db.audit[0]).toMatchObject({ action: 'cert.export', detail: { private_key: false } });
  });

  it('uploads a new version after comparing it', async () => {
    const { user } = renderApp(`/o/${ORG}/certs/web-app/shop-example-com`);
    await user.click(await screen.findByRole('button', { name: '上传新版本' }));
    const dialog = await screen.findByRole('dialog');
    await user.upload(
      within(dialog).getByLabelText('文件'),
      file('shop.example.com.pem', '-----BEGIN CERTIFICATE-----\n-----BEGIN CERTIFICATE-----\nPRIVATE KEY'),
    );
    expect(await within(dialog).findByText('当前版本 v1')).toBeTruthy();
    expect(within(dialog).getByText('新版本 v2')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已上传 v2')).toBeTruthy();
    expect(await screen.findByRole('button', { name: '下载 v1' })).toBeTruthy();
  });

  it('deletes after confirming', async () => {
    const { user, router } = renderApp(`/o/${ORG}/certs/payment-api/api-example-com`);
    await user.click(await screen.findByRole('button', { name: '删除' }));
    const confirm = await screen.findByRole('alertdialog');
    expect(within(confirm).getByText('删除证书 api-example-com？')).toBeTruthy();
    expect(within(confirm).getByText('将同时删除 3 个版本与保存的私钥，删除后不可恢复。')).toBeTruthy();
    await user.click(within(confirm).getByRole('button', { name: '删除证书' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/certs`));
    expect(await screen.findByRole('button', { name: '全部（7）' })).toBeTruthy();
  });
});

describe('expiry notice', () => {
  it('links to the expiring certificates and can be closed', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    const link = await screen.findByRole('link', { name: '2 张证书即将到期' });
    await user.click(link);
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/certs`));
    expect(router.state.location.search).toEqual({ filter: 'expiring' });
    expect(screen.queryByRole('link', { name: '2 张证书即将到期' })).toBeNull();

    await user.click(screen.getByRole('link', { name: '密钥' }));
    await user.click(await screen.findByRole('button', { name: '关闭提醒' }));
    expect(screen.queryByRole('link', { name: '2 张证书即将到期' })).toBeNull();
  });

  it('is not shown to members who cannot see certificates', async () => {
    withoutHosted();
    renderApp(`/o/${ORG}/projects`, 'bob');
    expect(await screen.findByRole('navigation', { name: '菜单' })).toBeTruthy();
    expect(screen.queryByText(/张证书即将到期/)).toBeNull();
  });
});

describe('certificate policies', () => {
  it('grants a certificate with a path policy', async () => {
    const { user } = renderApp(`/o/${ORG}/members/policies/new?project=web-app`);
    const scope = await screen.findByRole('textbox', { name: '授权范围' }, { timeout: 3000 });
    await user.type(scope, 'cert:nope');
    expect(await screen.findByText('web-app 中没有证书 nope')).toBeTruthy();
    await user.clear(scope);
    await user.type(scope, 'cert:*');
    expect(await screen.findByText('全部证书（3）')).toBeTruthy();
    expect(screen.getByRole('checkbox', { name: /查看证书/ })).toBeTruthy();
    expect(screen.getByRole('checkbox', { name: /下载私钥/ })).toBeTruthy();
    expect(screen.getByRole('checkbox', { name: /管理证书/ })).toBeTruthy();
    expect(screen.queryByRole('checkbox', { name: /签名/ })).toBeNull();
  });
});
