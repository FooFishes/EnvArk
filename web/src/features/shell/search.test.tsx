import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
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
