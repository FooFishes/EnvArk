import clsx from 'clsx';
import { Bell } from 'lucide-react';
import { useState } from 'react';
import { tr } from '@/i18n';
import { Button, EmptyState, FilterChip, layout } from '@/ui';
import styles from './Inbox.module.css';
import { NotificationRow } from './NotificationRow';
import { type InboxItem, useInbox } from './notifications';

/** 通知: everything that waits for the user, the urgent first. */
export function InboxPage({ org }: { org: string }) {
  const { items, unread, loading, markRead, markAllRead } = useInbox(org);
  const [unreadOnly, setUnreadOnly] = useState(false);
  const shown = unreadOnly ? items.filter((n) => n.unread) : items;
  const groups: { label: string; rows: InboxItem[] }[] = [
    { label: tr('尽快处理'), rows: shown.filter((n) => n.urgent) },
    { label: tr('稍后处理'), rows: shown.filter((n) => !n.urgent) },
  ];
  return (
    <section className={clsx(layout.island, styles.page)} aria-label={tr('通知')} data-surface>
      {items.length > 0 && (
        <div className={layout.toolbar}>
          <FilterChip pressed={!unreadOnly} onClick={() => setUnreadOnly(false)}>
            {tr('全部（{count}）', { count: items.length })}
          </FilterChip>
          <FilterChip pressed={unreadOnly} onClick={() => setUnreadOnly(true)}>
            {tr('未读（{count}）', { count: unread })}
          </FilterChip>
          <span className={layout.spacer} />
          <Button disabled={unread === 0} onClick={markAllRead}>
            {tr('全部标为已读')}
          </Button>
        </div>
      )}
      {groups.map(
        (g) =>
          g.rows.length > 0 && (
            <section key={g.label} className={styles.group} aria-label={g.label}>
              <h2 className={styles.groupLabel}>{g.label}</h2>
              <ul className={styles.rows}>
                {g.rows.map((n) => (
                  <li key={n.id}>
                    <NotificationRow org={org} item={n} onOpen={() => markRead(n.id)} />
                  </li>
                ))}
              </ul>
            </section>
          ),
      )}
      {shown.length === 0 && !loading && (
        <EmptyState
          icon={<Bell size={22} strokeWidth={1.6} />}
          title={items.length > 0 ? tr('没有未读的通知') : tr('没有需要处理的通知')}
          text={items.length > 0 ? undefined : tr('证书到期、待审批的请求与快照失败会显示在这里')}
        />
      )}
    </section>
  );
}
