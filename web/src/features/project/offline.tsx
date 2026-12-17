import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { ApiError } from '@/api/client';

const unreachable = (err: unknown) => err instanceof ApiError && err.status === 0;

/**
 * Whether the server cannot be reached: a request failed without an answer, or
 * the browser went offline. Clears with the next successful request.
 */
export function useOffline(): boolean {
  const qc = useQueryClient();
  const [offline, setOffline] = useState(
    () => typeof navigator !== 'undefined' && navigator.onLine === false,
  );

  useEffect(() => {
    const onAction = (action: { type: string; error?: unknown }) => {
      if (action.type === 'error' && unreachable(action.error)) setOffline(true);
      if (action.type === 'success') setOffline(false);
    };
    const offQueries = qc.getQueryCache().subscribe((e) => {
      if (e.type === 'updated') onAction(e.action as { type: string; error?: unknown });
    });
    const offMutations = qc.getMutationCache().subscribe((e) => {
      if (e.type === 'updated') onAction(e.action as { type: string; error?: unknown });
    });
    const online = () => void qc.refetchQueries({ type: 'active' });
    const offline = () => setOffline(true);
    window.addEventListener('online', online);
    window.addEventListener('offline', offline);
    return () => {
      offQueries();
      offMutations();
      window.removeEventListener('online', online);
      window.removeEventListener('offline', offline);
    };
  }, [qc]);

  return offline;
}
