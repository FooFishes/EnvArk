import { Link } from '@tanstack/react-router';
import { useEffect, useState } from 'react';
import type { AppRole } from '@/api/gen/types.gen';
import { Dots } from '@/features/project/bits';
import { EMPTY } from '@/lib/format';
import { Button, buttonClass, Dialog, layout, useToast } from '@/ui';
import { useMembersAccess } from '../access';
import { longDate } from '../ui';
import styles from './Machines.module.css';

/** A shown Secret goes back to dots after this long, and when the tab is hidden. */
const SHOW_FOR = 30_000;

function useCopy() {
  const toast = useToast();
  const [error, setError] = useState<string>();
  const copy = async (text: string) => {
    setError(undefined);
    try {
      await navigator.clipboard.writeText(text);
      toast('已复制');
    } catch {
      setError('无法写入剪贴板');
    }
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
    const timer = setTimeout(() => setShown(false), SHOW_FOR);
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
              新建路径策略
            </Link>
          )}
          <Button variant="primary" size="lg" onClick={onClose}>
            关闭
          </Button>
        </>
      }
    >
      <div className={styles.credentials}>
        <div className={styles.credential}>
          <span className={styles.credentialLabel}>Client ID</span>
          <span className={styles.credentialValue}>{approle.client_id}</span>
          <span className={styles.credentialActions}>
            <Button size="sm" aria-label="复制 Client ID" onClick={() => void copy(approle.client_id)}>
              复制
            </Button>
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
            <Button
              size="sm"
              aria-label={shown ? '隐藏 Secret' : '显示 Secret'}
              onClick={() => setShown(!shown)}
            >
              {shown ? '隐藏' : '显示'}
            </Button>
            <Button size="sm" aria-label="复制 Secret" onClick={() => void copy(secret)}>
              复制
            </Button>
          </span>
        </div>
        <p className={styles.once}>关闭后无法再次查看 Secret</p>
        {error && (
          <p role="alert" className={layout.errorText}>
            {error}
          </p>
        )}
      </div>
      <dl className={styles.attrs}>
        <dt>IP 白名单</dt>
        <dd className={styles.mono}>{approle.ip_allowlist.join('、')}</dd>
        <dt>有效期至</dt>
        <dd>{longDate(approle.expires_at)}</dd>
        <dt>最大续期次数</dt>
        <dd>{approle.max_renewals} 次</dd>
        <dt>路径策略</dt>
        <dd>{approle.policy_count > 0 ? `${approle.policy_count} 条` : EMPTY}</dd>
      </dl>
    </Dialog>
  );
}
