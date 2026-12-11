import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { render, waitFor } from '@testing-library/react';
import { routeTree } from '@/routeTree.gen';
import { ToastProvider } from '@/ui';

/** Renders the app at a URL, logged in as alice (organization admin). */
export function renderAt(url: string) {
  localStorage.setItem('envark.mock.session', 'alice');
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [url] }),
  });
  render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return {
    router,
    queryClient,
    /** Waits until no request is in flight, so none is cut off when the test ends. */
    settled: () =>
      waitFor(() => {
        if (queryClient.isFetching()) throw new Error('requests in flight');
      }),
  };
}
