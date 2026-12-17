import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { routeTree } from '@/routeTree.gen';
import { ToastProvider } from '@/ui';

const ORG = 'k7m2xq9p';
const slow = { timeout: 4000 };

let client: QueryClient | undefined;

afterEach(async () => {
  if (client) await waitFor(() => expect(client?.isFetching()).toBe(0), slow);
  cleanup();
  localStorage.removeItem('envark.mock.session');
});

function renderAt(path: string, user?: string) {
  if (user) localStorage.setItem('envark.mock.session', user);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 15_000 } } });
  client = queryClient;
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [path] }),
    context: { queryClient },
  });
  render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return router;
}

describe('one-time share', () => {
  it('makes a link from the key table that opens once without a login', async () => {
    const user = userEvent.setup();
    renderAt(`/o/${ORG}/projects/payment-api/e/dev`, 'alice');
    await user.click(await screen.findByRole('button', { name: '分享 LOG_LEVEL' }, slow));
    const dialog = await screen.findByRole('dialog', { name: '一次性分享' });
    const link = await within(dialog).findByText(/\/share\/[0-9a-f]+$/, undefined, slow);
    expect(within(dialog).getByText(/打开一次后失效/)).toBeTruthy();
    const path = new URL(link.textContent ?? '').pathname;
    cleanup();

    // Whoever receives the link opens it without logging in.
    localStorage.removeItem('envark.mock.session');
    renderAt(path);
    expect(await screen.findByRole('heading', { name: 'LOG_LEVEL' }, slow)).toBeTruthy();
    expect(screen.getByRole('button', { name: '复制' })).toBeTruthy();
    cleanup();

    // A second visit finds the link used up.
    renderAt(path);
    expect(await screen.findByRole('heading', { name: '链接已失效' }, slow)).toBeTruthy();
  });

  it('says a link that never existed has expired', async () => {
    renderAt('/share/nope');
    expect(await screen.findByRole('heading', { name: '链接已失效' }, slow)).toBeTruthy();
  });
});
