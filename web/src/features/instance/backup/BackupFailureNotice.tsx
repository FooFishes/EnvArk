import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { CircleAlert } from 'lucide-react';
import {
  getBackupStatusOptions,
  getMetaOptions,
  getOrgAccessOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Failure } from '@/api/gen/types.gen';
import { hasCapability, permission } from '@/features/session/session';
import { tr } from '@/i18n';
import { messageFor } from '@/lib/errors';
import { Reveal } from '@/ui';
import styles from './Backup.module.css';
import { snapshotTime } from './labels';

/** Failures that happen before anything is pushed, so no target is to blame. */
const beforePush = new Set(['snapshot_failed', 'interrupted']);

/** What went wrong at which target, grouped by cause: 推送到 a、b 失败，无法连接存储目标. */
export function failureText(failures: Failure[]): string {
  const first = failures[0];
  if (!first) return '';
  const time = snapshotTime(first.started_at);
  if (failures.every((f) => beforePush.has(f.error_code)))
    return tr('{time}，{errorCode}', { time, errorCode: messageFor(first.error_code) });
  const byCause = new Map<string, string[]>();
  for (const f of failures) byCause.set(f.error_code, [...(byCause.get(f.error_code) ?? []), f.target_name]);
  const parts = [...byCause].map(([code, names]) =>
    tr('推送到 {names} 失败，{code}', { names: names.join(tr('、')), code: messageFor(code) }),
  );
  return `${time} ${parts.join(tr('；'))}`;
}

/** Above every page, for whoever may see 备份与恢复: the latest snapshot failed. */
export function BackupFailureNotice({ org }: { org: string }) {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const enabled = hasCapability(meta, 'backup') && permission(access, 'instance.backup') !== 'none';
  const { data } = useQuery({
    ...getBackupStatusOptions({ path: { org } }),
    enabled,
    refetchInterval: 5 * 60_000,
  });
  return (
    <Reveal show={Boolean(enabled && data?.failed)}>
      <div role="alert" className={styles.notice}>
        <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
        <span className={styles.noticeText}>
          <strong>{tr('最近一次快照失败：')}</strong>
          {failureText(data?.failures ?? [])}
        </span>
        <Link to="/o/$org/instance/backup" params={{ org }} className={styles.noticeLink}>
          {tr('查看备份')}
        </Link>
      </div>
    </Reveal>
  );
}
