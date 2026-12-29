import './api/client';
import { QueryClientProvider } from '@tanstack/react-query';
import { createRouter, RouterProvider } from '@tanstack/react-router';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { queryClient } from './api/query';
import { markViewTransitionUpdates } from './lib/motion';
import { arrive, leave, pageTransitionTypes, stay } from './lib/pageTransition';
import { followTrail } from './lib/trail';
import { routeTree } from './routeTree.gen';
import { ToastProvider } from './ui';

// Moving to another page moves the page area in the direction of the new page
// (lib/pageTransition.ts, global.css); another menu entry takes effect at once. Filters and other search-only changes
// stay instant; so does everything under reduced motion. Browsers that cannot
// tell the kinds apart get no page transition at all.
markViewTransitionUpdates();
const pageTransition =
  globalThis.CSS?.supports?.('selector(:active-view-transition-type(a))') === true
    ? { types: pageTransitionTypes }
    : false;

const router = createRouter({
  routeTree,
  context: { queryClient },
  defaultPreload: 'intent',
  defaultPreloadStaleTime: 0,
  defaultViewTransition: pageTransition,
  scrollRestoration: true,
});

followTrail(router.history);
router.subscribe('onBeforeNavigate', leave);
router.subscribe('onRendered', arrive);
// A navigation that ends on the page it began on draws nothing new.
router.subscribe('onResolved', stay);

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router;
  }
}

/** Draws the console. The language is settled before this module loads (main.tsx). */
export async function start() {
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
