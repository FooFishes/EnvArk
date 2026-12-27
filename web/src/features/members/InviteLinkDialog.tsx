import { useState } from 'react';
import { tr } from '@/i18n';
import { Button, CopyButton, copyText, Dialog, layout } from '@/ui';
import styles from './Members.module.css';

/** An email invitation whose mail was not sent. */
export interface InviteLink {
  email: string;
  token: string;
}

/** Shows the link of an invitation that could not be mailed, for the administrator to hand over. */
export function InviteLinkDialog({ link, onClose }: { link: InviteLink | undefined; onClose: () => void }) {
  const [copyError, setCopyError] = useState<string>();
  const url = link ? `${window.location.origin}/invite/${link.token}` : '';
  const copy = async () => {
    const ok = await copyText(url);
    setCopyError(ok ? undefined : tr('无法写入剪贴板'));
    return ok;
  };
  return (
    <Dialog
      open={link !== undefined}
      onOpenChange={(o) => !o && onClose()}
      title={tr('邀请邮件没有发出')}
      width={560}
      actions={
        <Button variant="primary" size="lg" onClick={onClose}>
          {tr('完成')}
        </Button>
      }
    >
      <div className={styles.dialogBody}>
        <p>
          {tr('邀请已经生成。邮件发信没有配置或发送失败，把链接发给 {email} 即可加入', {
            email: link?.email ?? '',
          })}
        </p>
        <div className={styles.inviteLink}>
          <span className={styles.inviteUrl}>{url}</span>
          <CopyButton size="sm" onCopy={copy} />
        </div>
        <p className={layout.muted}>{tr('拿到链接的人都可以加入，关闭后不再显示')}</p>
        {copyError && (
          <p role="alert" className={layout.errorText}>
            {copyError}
          </p>
        )}
      </div>
    </Dialog>
  );
}
