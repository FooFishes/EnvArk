import { MutationCache, QueryCache, QueryClient } from '@tanstack/react-query';
import { ApiError } from './client';

type Listener = (err: ApiError) => void;
const sessionListeners = new Set<Listener>();

/** Subscribes to "the session ended" signals from any request. */
export function onSessionExpired(fn: Listener): () => void {
  sessionListeners.add(fn);
  return () => sessionListeners.delete(fn);
}

const sealedListeners = new Set<Listener>();

/** Subscribes to "the server is sealed" signals from any request. */
export function onSealed(fn: Listener): () => void {
  sealedListeners.add(fn);
  return () => sealedListeners.delete(fn);
}

function notify(err: unknown) {
  if (err instanceof ApiError && err.status === 401 && err.code === 'unauthenticated') {
    for (const fn of sessionListeners) fn(err);
  }
  if (err instanceof ApiError && err.status === 503 && err.code === 'sealed') {
    for (const fn of sealedListeners) fn(err);
  }
}

/**
 * A save refused because someone else changed the resource meanwhile: the
 * form keeps what the user typed and says so, and every query loads again,
 * so the form opened again shows the latest content.
 */
function reloadAfterStale(err: unknown) {
  notify(err);
  if (err instanceof ApiError && err.status === 409 && err.code === 'stale')
    void queryClient.invalidateQueries();
}

export const queryClient = new QueryClient({
  queryCache: new QueryCache({ onError: notify }),
  mutationCache: new MutationCache({ onError: reloadAfterStale }),
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      refetchOnWindowFocus: false,
      retry: (count, err) =>
        err instanceof ApiError &&
        (err.status === 0 || err.status >= 500) &&
        err.code !== 'sealed' &&
        count < 2,
    },
    mutations: { retry: false },
  },
});
