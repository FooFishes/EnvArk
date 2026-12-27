import { useMutation } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { shareSecretMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { Secret } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTime } from '@/lib/format';
import { Button, CopyButton, copyText, Dialog, layout } from '@/ui';
import styles from './dialogs.module.css';

/** The address a share link opens, on this console. */
export function shareUrl(token: string): string {
  return `${window.location.origin}/share/${token}`;
}

/** 分享: makes a one-time link as it opens and shows it with its expiry. */
export function ShareDialog({
  org,
  secret,
  onClose,
}: {
  org: string;
  secret: Secret | null;
  onClose: () => void;
}) {
  const [copyError, setCopyError] = useState<string>();
  const share = useMutation(shareSecretMutation());
  const { mutate, reset } = share;
  const id = secret?.id;

  useEffect(() => {
    setCopyError(undefined);
    if (id) mutate({ path: { org, secret: id } });
    else reset();
  }, [org, id, mutate, reset]);

  const link = share.data ? shareUrl(share.data.token) : '';
  const copy = async () => {
    const ok = await copyText(link);
    setCopyError(ok ? undefined : tr('无法写入剪贴板'));
    return ok;
  };

  return (
    <Dialog
      open={secret !== null}
      onOpenChange={(o) => !o && onClose()}
      title={tr('一次性分享')}
      meta={secret && <span className={styles.inlineMono}>{secret.key}</span>}
      width={560}
      actions={
        <Button variant="primary" size="lg" onClick={onClose}>
          {tr('完成')}
        </Button>
      }
    >
      <div className={styles.share}>
        {share.isError ? (
          <p role="alert" className={layout.errorText}>
            {errorMessage(share.error)}
          </p>
        ) : (
          <>
            <div className={styles.shareLink}>
              <span className={styles.shareUrl}>{share.data ? link : tr('正在生成链接')}</span>
              <CopyButton size="sm" disabled={!share.data} onCopy={copy} />
            </div>
            {share.data && (
              <p className={layout.muted}>
                {tr('打开一次后失效，{expiresAt} 前没有打开也失效', {
                  expiresAt: dateTime(share.data.expires_at),
                })}
              </p>
            )}
            {copyError && (
              <p role="alert" className={layout.errorText}>
                {copyError}
              </p>
            )}
          </>
        )}
      </div>
    </Dialog>
  );
}
