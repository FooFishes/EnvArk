import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';

const PAGE = `/o/${ORG}/kms`;

const list = () => screen.findByRole('region', { name: 'KMS 密钥' });
const rowNames = (region: HTMLElement) =>
  within(region)
    .queryAllByRole('rowheader')
    .map((r) => r.textContent);

describe('KMS', () => {
  it('opens from the menu with the keys of every project', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('link', { name: 'KMS' }));
    const region = await list();
    await waitFor(() => expect(within(region).getByText('firmware')).toBeTruthy());
    expect(within(region).getByText('config-encryption')).toBeTruthy();
    expect(within(region).getByRole('columnheader', { name: '项目' })).toBeTruthy();
    expect(within(region).getByRole('button', { name: '项目：全部项目（6）' })).toBeTruthy();
  });

  it('marks protected keys and opens a key from anywhere in its row', async () => {
    const { user, router } = renderApp(PAGE);
    const region = await list();
    const row = (await within(region).findByText('android-release')).closest('tr') as HTMLElement;
    expect(within(region).getByRole('columnheader', { name: '审批保护' })).toBeTruthy();
    expect(within(row).getByText('受保护')).toBeTruthy();
    await user.click(within(row).getByText('RSA 4096'));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${PAGE}/payment-api/android-release`));
  });

  it('searches by name and keeps the search text in the address', async () => {
    const { user, router } = renderApp(PAGE);
    const region = await list();
    await within(region).findByText('firmware');
    await user.type(within(region).getByLabelText('搜索 KMS 密钥'), 'firm');
    await waitFor(() => expect(within(region).queryByText('config-encryption')).toBeNull());
    expect(within(region).getByText('firmware')).toBeTruthy();
    expect(router.state.location.search).toMatchObject({ q: 'firm' });
  });

  it('opens with the search text of the address', async () => {
    renderApp(`${PAGE}?q=firm`);
    const region = await list();
    await within(region).findByText('firmware');
    expect(within(region).queryByText('config-encryption')).toBeNull();
    expect((within(region).getByLabelText('搜索 KMS 密钥') as HTMLInputElement).value).toBe('firm');
  });

  it('narrows to one project or several', async () => {
    const { user } = renderApp(`${PAGE}?projects=payment-api`);
    const region = await list();
    await waitFor(() => expect(rowNames(region)).toEqual(['android-releaseGoogle Play 发版签名', 'cosign']));
    expect(within(region).getByText('RSA 4096')).toBeTruthy();
    // One project: no project column.
    expect(within(region).queryByRole('columnheader', { name: '项目' })).toBeNull();

    await user.click(within(region).getByRole('button', { name: '项目：payment-api' }));
    await user.click(await screen.findByRole('menuitemcheckbox', { name: 'shared' }));
    await waitFor(() => expect(within(region).getByText('config-encryption')).toBeTruthy());
    expect(within(region).getByRole('columnheader', { name: '项目' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '项目：已选 2 项' })).toBeTruthy();

    await user.click(screen.getByRole('menuitemcheckbox', { name: '全选' }));
    await waitFor(() => expect(within(region).getByText('firmware')).toBeTruthy());
    expect(screen.getByRole('button', { name: /^项目：/ }).getAttribute('aria-label')).toBe(
      '项目：全部项目（6）',
    );
  });

  it('creates a signing key and opens it', async () => {
    const { user } = renderApp(`${PAGE}?projects=payment-api`);
    const region = await list();
    await user.click(await within(region).findByRole('button', { name: '新建密钥' }));
    const dialog = await screen.findByRole('dialog', { name: '新建 KMS 密钥' });
    await user.type(within(dialog).getByLabelText('名称'), 'Release Key');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('仅限小写字母、数字与连字符（-），以字母或数字开头')).toBeTruthy();

    await user.clear(within(dialog).getByLabelText('名称'));
    await user.type(within(dialog).getByLabelText('名称'), 'cosign');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('名称已被占用')).toBeTruthy();

    await user.clear(within(dialog).getByLabelText('名称'));
    await user.type(within(dialog).getByLabelText('名称'), 'ios-release');
    await user.click(within(dialog).getByRole('radio', { name: 'RSA 3072' }));
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await screen.findByText('已新建 KMS 密钥 ios-release')).toBeTruthy();
    const page = await screen.findByRole('region', { name: 'ios-release' });
    expect(within(page).getByText(/BEGIN PUBLIC KEY/)).toBeTruthy();
  });

  it('shows the public key and who signed what', async () => {
    renderApp(`${PAGE}/payment-api/android-release`);
    const page = await screen.findByRole('region', { name: 'android-release' });
    expect(within(page).getByRole('button', { name: '复制' })).toBeTruthy();
    expect(within(page).getByRole('button', { name: '下载' })).toBeTruthy();
    expect(within(page).getAllByText('release-ci')).toHaveLength(6);
    expect(within(page).getAllByText('机器身份')).toHaveLength(6);
    // Every signature with this key waits for approval.
    expect(within(page).getByText('受保护')).toBeTruthy();
    const facts = screen.getByRole('complementary', { name: '密钥概况' });
    expect(within(facts).getByText('RSA 4096')).toBeTruthy();
    // The private key never leaves the server.
    expect(within(facts).getByText('私钥').nextElementSibling?.textContent).toBe('不可导出');
  });

  it('deletes a key after typing its name', async () => {
    const { user } = renderApp(`${PAGE}/payment-api/cosign`);
    const page = await screen.findByRole('region', { name: 'cosign' });
    await user.click(within(page).getByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('alertdialog', { name: '删除 KMS 密钥 cosign？' });
    await user.type(within(dialog).getByRole('textbox'), 'cosign');
    await user.click(within(dialog).getByRole('button', { name: '删除' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已删除 KMS 密钥 cosign')).toBeTruthy();
    const region = await list();
    await waitFor(() => expect(within(region).getByText('firmware')).toBeTruthy());
    expect(within(region).queryByText('cosign')).toBeNull();
  });

  it('lets a member with read access see keys without managing them', async () => {
    renderApp(`${PAGE}/shared/config-encryption`, 'bob');
    const page = await screen.findByRole('region', { name: 'config-encryption' });
    expect(within(page).queryByRole('button', { name: '删除' })).toBeNull();
  });

  it('shows the projects a member sees', async () => {
    const { user } = renderApp(PAGE, 'bob');
    const region = await list();
    await waitFor(() => expect(within(region).getByText('config-encryption')).toBeTruthy());
    await user.click(within(region).getByRole('button', { name: '项目：全部项目（3）' }));
    expect(await screen.findByRole('menuitemcheckbox', { name: 'shared' })).toBeTruthy();
    expect(screen.queryByRole('menuitemcheckbox', { name: 'mobile-app' })).toBeNull();
  });

  it('grants signing on a KMS key with a path policy', async () => {
    const { user } = renderApp(`/o/${ORG}/members/policies/new?project=payment-api`);
    const scope = await screen.findByRole('textbox', { name: '授权范围' }, { timeout: 3000 });
    await user.type(scope, 'kms:nope');
    expect(await screen.findByText('payment-api 中没有 KMS 密钥 nope')).toBeTruthy();
    await user.clear(scope);
    await user.type(scope, 'kms:cosign');
    expect(await screen.findByText('匹配 1 把 KMS 密钥')).toBeTruthy();
    expect(screen.getByRole('checkbox', { name: /签名/ })).toBeTruthy();
    expect(screen.queryByRole('checkbox', { name: /读取值/ })).toBeNull();
  });
});
