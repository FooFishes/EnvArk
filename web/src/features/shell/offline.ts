import { type QueryClient, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { ApiError } from '@/api/client';
import { getMetaOptions } from '@/api/gen/@tanstack/react-query.gen';

const unreachable = (err: unknown) => err instanceof ApiError && err.status === 0;

/** Whether the newest answer in the query cache is a failure to connect. */
function offlineInCache(qc: QueryClient): boolean {
  let failed = 0;
  let succeeded = 0;
  for (const q of qc.getQueryCache().getAll()) {
    if (unreachable(q.state.error)) failed = Math.max(failed, q.state.errorUpdatedAt);
    succeeded = Math.max(succeeded, q.state.dataUpdatedAt);
  }
  return failed > succeeded;
}

/**
 * Whether the browser cannot reach the server. Set by any request that fails
 * to connect, cleared by the next request that succeeds; while set, the server
 * is polled so that the state clears on its own. Every page draws its own top
 * bar, so the starting state is read from the cache.
 */
export function useOffline(): boolean {
  const qc = useQueryClient();
  const [offline, setOffline] = useState(
    () => (typeof navigator !== 'undefined' && navigator.onLine === false) || offlineInCache(qc),
  );

  useEffect(() => {
    const seen = (action: { type: string; error?: unknown }) => {
      if (action.type === 'error' && unreachable(action.error)) setOffline(true);
      if (action.type === 'success') setOffline(false);
    };
    const offQueries = qc.getQueryCache().subscribe((e) => {
      if (e.type === 'updated') seen(e.action);
    });
    const offMutations = qc.getMutationCache().subscribe((e) => {
      if (e.type === 'updated') seen(e.action);
    });
    const goOffline = () => setOffline(true);
    window.addEventListener('offline', goOffline);
    return () => {
      offQueries();
      offMutations();
      window.removeEventListener('offline', goOffline);
    };
  }, [qc]);

  useQuery({ ...getMetaOptions(), enabled: offline, refetchInterval: 5_000, retry: false });
  return offline;
}
