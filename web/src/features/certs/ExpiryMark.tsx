import { tr } from '@/i18n';
import { Tag } from '@/ui';
import styles from './Certs.module.css';
import { type CertStatus, expiryText } from './labels';

/** 已过期 in red, 即将到期 in orange with the days left, otherwise the days left alone. */
export function ExpiryMark({ status, daysLeft }: { status: CertStatus; daysLeft: number }) {
  if (status === 'expired') return <Tag variant="danger">{tr('已过期')}</Tag>;
  if (status === 'none') return <span className={styles.none}>{tr('无到期时间')}</span>;
  const text = expiryText({ status, days_left: daysLeft });
  if (status === 'expiring')
    return (
      <span className={styles.mark}>
        <span className={styles.expiringTag}>
          <Tag>{tr('即将到期')}</Tag>
        </span>
        <span className={styles.days}>{text}</span>
      </span>
    );
  return <span>{text}</span>;
}
