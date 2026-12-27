import { Link } from '@tanstack/react-router';
import { useEffect, useState } from 'react';
import type { AppRole } from '@/api/gen/types.gen';
import { Dots } from '@/features/project/bits';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import { Button, buttonClass, CopyButton, copyText, Dialog, layout, REVEAL_FOR, RevealButton } from '@/ui';
import { useMembersAccess } from '../access';
import { longDate } from '../ui';
import styles from './Machines.module.css';

function useCopy() {
  const [error, setError] = useState<string>();
  const copy = async (text: string) => {
    const ok = await copyText(text);
    setError(ok ? undefined : tr('无法写入剪贴板'));
    return ok;
  };
  return { copy, error };
}

/**
 * The Client ID and Secret of an AppRole, right after the Secret was
 * generated. The Secret is not stored in plain text, so this is the only time
 * it can be seen.
 */
export function SecretDialog({
  org,
  title,
  approle,
  secret,
  onClose,
}: {
  org: string;
  /** AppRole 已创建, or Secret 已重新生成. */
  title: string;
  approle: AppRole;
  secret: string;
  onClose: () => void;
}) {
  const access = useMembersAccess(org);
  const { copy, error } = useCopy();
  const [shown, setShown] = useState(false);

  useEffect(() => {
    if (!shown) return;
    const timer = setTimeout(() => setShown(false), REVEAL_FOR);
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') setShown(false);
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [shown]);

  return (
    <Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      title={title}
      meta={<span className={styles.mono}>{approle.name}</span>}
      width={560}
      actions={
        <>
          {access.policies === 'edit' && (
            <Link
              to="/o/$org/members/policies/new"
              params={{ org }}
              search={{ subject_type: 'machine', subject: approle.id }}
              className={buttonClass({ variant: 'secondary', size: 'lg' })}
            >
              {tr('新建路径策略')}
            </Link>
          )}
          <Button variant="primary" size="lg" onClick={onClose}>
            {tr('关闭')}
          </Button>
        </>
      }
    >
      <div className={styles.credentials}>
        <div className={styles.credential}>
          <span className={styles.credentialLabel}>Client ID</span>
          <span className={styles.credentialValue}>{approle.client_id}</span>
          <span className={styles.credentialActions}>
            <CopyButton size="sm" aria-label={tr('复制 Client ID')} onCopy={() => copy(approle.client_id)} />
          </span>
        </div>
        <div className={styles.credential}>
          <span className={styles.credentialLabel}>Secret</span>
          {shown ? (
            <span className={styles.credentialValue}>{secret}</span>
          ) : (
            <Dots className={styles.credentialValue} />
          )}
          <span className={styles.credentialActions}>
            <RevealButton
              size="sm"
              shown={shown}
              aria-label={shown ? tr('隐藏 Secret') : tr('显示 Secret')}
              onClick={() => setShown(!shown)}
            />
            <CopyButton size="sm" aria-label={tr('复制 Secret')} onCopy={() => copy(secret)} />
          </span>
        </div>
        <p className={styles.once}>{tr('关闭后无法再次查看 Secret')}</p>
        {error && (
          <p role="alert" className={layout.errorText}>
            {error}
          </p>
        )}
      </div>
      <dl className={styles.attrs}>
        <dt>{tr('IP 白名单')}</dt>
        <dd className={styles.mono}>{approle.ip_allowlist.join(tr('、'))}</dd>
        <dt>{tr('有效期至')}</dt>
        <dd>{longDate(approle.expires_at)}</dd>
        <dt>{tr('最大续期次数')}</dt>
        <dd>{tr('{plain} 次', { plain: approle.max_renewals })}</dd>
        <dt>{tr('路径策略')}</dt>
        <dd>{approle.policy_count > 0 ? tr('{plain} 条', { plain: approle.policy_count }) : EMPTY}</dd>
      </dl>
    </Dialog>
  );
}
