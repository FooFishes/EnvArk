import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { DatabaseBackup, FileWarning, Stamp } from 'lucide-react';
import type { ReactNode } from 'react';
import type { ApprovalRequestView, CertSummary } from '@/api/gen/types.gen';
import { targetLabel } from '@/features/approvals/labels';
import { failureText } from '@/features/instance/backup/BackupFailureNotice';
import { day } from '@/features/instance/backup/labels';
import { tr } from '@/i18n';
import { relativeTime } from '@/lib/format';
import styles from './Inbox.module.css';
import type { InboxItem } from './notifications';

/** The dial is full at this many days, the earliest reminder of an instance left as it is. */
const FULL_DAYS = 30;
const RADIUS = 18;

/** The days a certificate has left: a ring that runs out, around the number. */
function ExpiryDial({ cert, urgent }: { cert: CertSummary; urgent: boolean }) {
  const left = Math.min(cert.days_left / FULL_DAYS, 1);
  return (
    <span className={clsx(styles.dial, urgent && styles.urgent)} aria-hidden>
      <svg viewBox="0 0 40 40" className={styles.ring} aria-hidden>
        <circle cx="20" cy="20" r={RADIUS} pathLength={1} className={styles.track} />
        <circle
          cx="20"
          cy="20"
          r={RADIUS}
          pathLength={1}
          className={styles.arc}
          strokeDasharray={`${left} 1`}
        />
      </svg>
      {cert.days_left}
    </span>
  );
}

interface Content {
  icon: ReactNode;
  title: string;
  /** Where it is: a project or project/environment. */
  place?: string;
  text?: string;
  when?: string;
}

function requestTitle({ kind, submitter: { name } }: ApprovalRequestView): string {
  switch (kind) {
    case 'secret_change':
      return tr('{name} 请求变更密钥', { name });
    case 'secret_rollback':
      return tr('{name} 请求回滚密钥', { name });
    case 'environment_rollback':
      return tr('{name} 请求回滚环境', { name });
    case 'kms_sign':
      return tr('{name} 请求签名', { name });
  }
}

function contentOf(n: InboxItem): Content {
  switch (n.kind) {
    case 'certificate':
      return {
        icon:
          n.cert.status === 'expired' ? (
            <span className={clsx(styles.glyph, styles.urgent)}>
              <FileWarning size={18} strokeWidth={1.8} aria-hidden />
            </span>
          ) : (
            <ExpiryDial cert={n.cert} urgent={n.urgent} />
          ),
        title:
          n.cert.status === 'expired'
            ? tr('证书 {name} 已过期', { name: n.cert.name })
            : tr('证书 {name} {days} 天后到期', { name: n.cert.name, days: n.cert.days_left }),
        place: n.cert.project,
        text: n.cert.not_after && day(n.cert.not_after),
      };
    case 'approval':
      return {
        icon: (
          <span className={styles.glyph}>
            <Stamp size={18} strokeWidth={1.8} aria-hidden />
          </span>
        ),
        title: requestTitle(n.request),
        place: targetLabel(n.request),
        text: n.request.note,
        when: relativeTime(n.request.submitted_at),
      };
    case 'backup':
      return {
        icon: (
          <span className={clsx(styles.glyph, styles.urgent)}>
            <DatabaseBackup size={18} strokeWidth={1.8} aria-hidden />
          </span>
        ),
        title: tr('最近一次快照失败'),
        text: failureText(n.failures),
      };
  }
}

/** One notification, which opens what it is about and counts as read from then on. */
export function NotificationRow({ org, item, onOpen }: { org: string; item: InboxItem; onOpen: () => void }) {
  const c = contentOf(item);
  const inner = (
    <>
      {c.icon}
      <span className={styles.body}>
        <span className={styles.title}>{c.title}</span>
        <span className={styles.meta}>
          {c.place && <span className={styles.place}>{c.place}</span>}
          {c.text && <span className={styles.text}>{c.text}</span>}
        </span>
      </span>
      {c.when && <span className={styles.when}>{c.when}</span>}
      <span className={styles.dot} aria-hidden />
      {item.unread && <span className="sr-only">{tr('，未读')}</span>}
    </>
  );
  const shared = { className: styles.row, 'data-unread': item.unread || undefined, onClick: onOpen };
  if (item.kind === 'certificate')
    return (
      <Link
        to="/o/$org/certs/$project/$cert"
        params={{ org, project: item.cert.project, cert: item.cert.name }}
        {...shared}
      >
        {inner}
      </Link>
    );
  if (item.kind === 'approval')
    return (
      <Link to="/o/$org/approvals/$number" params={{ org, number: String(item.request.number) }} {...shared}>
        {inner}
      </Link>
    );
  return (
    <Link to="/o/$org/instance/backup" params={{ org }} {...shared}>
      {inner}
    </Link>
  );
}
