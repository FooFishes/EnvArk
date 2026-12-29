import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach } from 'vitest';
import { followTrail } from '@/lib/trail';
import { routeTree } from '@/routeTree.gen';
import { ToastProvider } from '@/ui';

// Vitest runs without globals, so Testing Library cannot unmount on its own.
afterEach(() => cleanup());

/** The mock organization. */
export const ORG = 'k7m2xq9p';

/**
 * Renders the whole console at a path, logged in as a mock user (alice is
 * organization admin, bob a member, carol an auditor), or as nobody. For component tests.
 */
export function renderApp(path: string, user: 'alice' | 'bob' | 'carol' | 'dave' | '' = 'alice') {
  localStorage.setItem('envark.mock.session', user);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 15_000 }, mutations: { retry: false } },
  });
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  followTrail(router.history);
  const view = render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { ...view, router, queryClient, user: userEvent.setup() };
}
