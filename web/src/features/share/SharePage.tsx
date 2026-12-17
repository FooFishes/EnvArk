import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { ApiError } from '@/api/client';
import { openShare } from '@/api/gen/sdk.gen';
import { EntryPage, entryStyles } from '@/features/entry/EntryLayout';
import { saveFile } from '@/features/project/SecretValue';
import { errorMessage } from '@/lib/errors';
import { bytes, EMPTY } from '@/lib/format';
import { Button, layout, useToast } from '@/ui';
import styles from './share.module.css';

/**
 * 一次性分享: opens a share link without a login. Opening uses the link up, so
 * the request goes out once per page, even when React mounts the page twice.
 */
export function SharePage({ token }: { token: string }) {
  const toast = useToast();
  const [copyError, setCopyError] = useState<string>();
  const { data, error, isPending } = useQuery({
    queryKey: ['share', token],
    queryFn: async () => (await openShare({ path: { token } })).data,
    retry: false,
    staleTime: Number.POSITIVE_INFINITY,
    gcTime: Number.POSITIVE_INFINITY,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  });

  if (isPending) {
    return (
      <EntryPage>
        <div className={entryStyles.heading}>
          <h1 className={entryStyles.title}>一次性分享</h1>
          <span className={entryStyles.subtitle}>正在打开</span>
        </div>
      </EntryPage>
    );
  }
  if (error || !data) {
    const gone = error instanceof ApiError && error.status === 404;
    return (
      <EntryPage>
        <div className={entryStyles.heading}>
          <h1 className={entryStyles.title}>{gone ? '链接已失效' : '无法打开链接'}</h1>
          {!gone && <span className={entryStyles.subtitle}>{errorMessage(error)}</span>}
        </div>
      </EntryPage>
    );
  }

  const copy = async () => {
    setCopyError(undefined);
    try {
      await navigator.clipboard.writeText(data.value ?? '');
      toast('已复制');
    } catch {
      setCopyError('无法写入剪贴板');
    }
  };
  const isFile = data.value_type === 'file';
  return (
    <EntryPage wide>
      <div className={entryStyles.heading}>
        <h1 className={entryStyles.title}>
          <span className={entryStyles.mono}>{data.key}</span>
        </h1>
        <span className={entryStyles.subtitle}>{`${data.shared_by} 分享，关闭页面后无法再次打开`}</span>
      </div>
      <div className={styles.value}>
        {isFile ? (
          <span className={styles.file}>
            <span>{data.file_name ?? EMPTY}</span>
            <span className={layout.muted}>{bytes(atob(data.file ?? '').length)}</span>
          </span>
        ) : (
          <pre className={styles.text}>{data.value || EMPTY}</pre>
        )}
        <span className={styles.actions}>
          {isFile ? (
            <Button size="sm" onClick={() => saveFile(data.file ?? '', data.file_name ?? data.key)}>
              下载
            </Button>
          ) : (
            <Button size="sm" onClick={() => void copy()}>
              复制
            </Button>
          )}
        </span>
      </div>
      {copyError && (
        <p role="alert" className={layout.errorText}>
          {copyError}
        </p>
      )}
    </EntryPage>
  );
}
