import { useQueryClient } from '@tanstack/react-query';
import { WifiOff } from 'lucide-react';
import { useEffect, useState } from 'react';
import { ApiError } from '@/api/client';
import styles from './ProjectPage.module.css';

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

/** The bar under the top bar while the server cannot be reached. */
export function OfflineBanner() {
  return (
    <div role="alert" className={styles.offline}>
      <WifiOff size={16} strokeWidth={2.2} aria-hidden />
      <strong>无法连接服务端</strong>
    </div>
  );
}
