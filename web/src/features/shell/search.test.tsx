import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { recentProjects } from '@/features/project/recent';
import { ORG, renderApp } from './testing';

const slow = { timeout: 4000 };

afterEach(() => cleanup());

describe('search', () => {
  it('finds keys by name and opens the key in its folder', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: /搜索/ }, slow));
    const dialog = await screen.findByRole('dialog', { name: '搜索' });
    await user.type(within(dialog).getByLabelText('搜索'), 'stripe_webhook');
    const list = await within(dialog).findByRole('listbox', { name: '搜索结果' });
    const options = await within(list).findAllByRole('option', { name: /STRIPE_WEBHOOK_SECRET/ }, slow);
    expect(within(list).getByText('密钥')).toBeTruthy();
    const first = options[0];
    if (!first) throw new Error('no option');
    await user.click(first);
    await waitFor(() =>
      expect(router.state.location.pathname).toMatch(/\/projects\/payment-api\/e\/[a-z]+$/),
    );
    expect(router.state.location.search).toMatchObject({ folder: '/stripe' });
    expect(router.state.location.search.key).toBeTruthy();
  });

  it('finds a project by its name and opens it', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: /搜索/ }, slow));
    const dialog = await screen.findByRole('dialog', { name: '搜索' });
    await user.type(within(dialog).getByLabelText('搜索'), '支付');
    const list = await within(dialog).findByRole('listbox', { name: '搜索结果' });
    // The name, with the identifier after it.
    const option = await within(list).findByRole('option', { name: /支付网关\s*payment-api/ }, slow);
    await user.click(option);
    await waitFor(() => expect(router.state.location.pathname).toMatch(/\/projects\/payment-api/));
  });

  it('opens nothing on Enter until the results for what is typed are there', async () => {
    recentProjects.push(ORG, 'shared');
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: /搜索/ }, slow));
    const dialog = await screen.findByRole('dialog', { name: '搜索' });
    const box = within(dialog).getByLabelText('搜索');
    // The project opened last is listed, and stays until the first answer.
    await within(dialog).findByRole('option', { name: /共享凭据/ }, slow);
    await user.type(box, '支付{Enter}');
    expect(screen.getByRole('dialog', { name: '搜索' })).toBeTruthy();
    // The same while an earlier answer is still listed.
    await within(dialog).findByRole('option', { name: /支付网关/ }, slow);
    await user.clear(box);
    await user.type(box, '官网{Enter}');
    expect(screen.getByRole('dialog', { name: '搜索' })).toBeTruthy();
    expect(router.state.location.pathname).toBe(`/o/${ORG}/projects`);
    await within(dialog).findByRole('option', { name: /官网/ }, slow);
    await user.keyboard('{Enter}');
    await waitFor(() => expect(router.state.location.pathname).toMatch(/\/projects\/web-app/));
  });

  it('groups projects and folders and says when nothing matches', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: /搜索/ }, slow));
    const dialog = await screen.findByRole('dialog', { name: '搜索' });
    const box = within(dialog).getByLabelText('搜索');
    await user.type(box, 'stripe');
    const list = await within(dialog).findByRole('listbox', { name: '搜索结果' });
    expect(await within(list).findByText('文件夹', undefined, slow)).toBeTruthy();
    await user.clear(box);
    await user.type(box, 'zzz-nothing');
    expect(await within(dialog).findByText('没有匹配的结果', undefined, slow)).toBeTruthy();
  });
});
