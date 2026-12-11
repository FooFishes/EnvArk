import './styles/global.css';
import './api/client';
import { QueryClientProvider } from '@tanstack/react-query';
import { createRouter, RouterProvider } from '@tanstack/react-router';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { queryClient } from './api/query';
import { routeTree } from './routeTree.gen';
import { ToastProvider } from './ui';

// Moving to another page cross-fades the page area (see global.css). Filters and
// other search-only changes stay instant; so does everything under reduced motion.
// Browsers that cannot tell the two apart get no page transition at all.
const pageTransition =
  globalThis.CSS?.supports?.('selector(:active-view-transition-type(a))') === true
    ? {
        types: ({ pathChanged }: { pathChanged: boolean }) =>
          pathChanged && !matchMedia('(prefers-reduced-motion: reduce)').matches ? ['page'] : false,
      }
    : false;

const router = createRouter({
  routeTree,
  context: { queryClient },
  defaultPreload: 'intent',
  defaultPreloadStaleTime: 0,
  defaultViewTransition: pageTransition,
  scrollRestoration: true,
});

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router;
  }
}

async function start() {
  if (import.meta.env.VITE_MOCK) {
    const { worker } = await import('./mocks/browser');
    await worker.start({ onUnhandledFrame: 'bypass', quiet: true });
  }
  const root = document.getElementById('root');
  if (!root) throw new Error('missing #root');
  createRoot(root).render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <ToastProvider>
          <RouterProvider router={router} />
        </ToastProvider>
      </QueryClientProvider>
    </StrictMode>,
  );
}

void start();
