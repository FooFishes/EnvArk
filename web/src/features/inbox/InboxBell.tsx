import { Popover } from '@base-ui/react/popover';
import { Link } from '@tanstack/react-router';
import { Bell } from 'lucide-react';
import { useState } from 'react';
import { tr } from '@/i18n';
import { Button, Count } from '@/ui';
import styles from './Inbox.module.css';
import { NotificationRow } from './NotificationRow';
import { useInbox } from './notifications';

/** Rows in the panel; the page has them all. */
const SHOWN = 5;

/** The bell in the top bar, with the number of unread notifications; opens a panel of the first few. */
export function InboxBell({ org }: { org: string }) {
  const [open, setOpen] = useState(false);
  const { items, unread, loading, markRead, markAllRead } = useInbox(org);
  const urgent = items.some((n) => n.unread && n.urgent);
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        className={styles.bell}
        aria-label={unread > 0 ? tr('通知，{n} 条未读', { n: unread }) : tr('通知')}
      >
        <Bell size={17} strokeWidth={1.9} aria-hidden />
        {unread > 0 && (
          <span className={styles.badge} data-urgent={urgent || undefined} aria-hidden>
            {unread > 99 ? '99+' : <Count value={unread} />}
          </span>
        )}
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner sideOffset={8} align="end" collisionPadding={8} className={styles.positioner}>
          <Popover.Popup className={styles.panel}>
            <div className={styles.panelHead}>
              <Popover.Title className={styles.panelTitle}>{tr('通知')}</Popover.Title>
              {unread > 0 && (
                <Button size="sm" onClick={markAllRead}>
                  {tr('全部标为已读')}
                </Button>
              )}
            </div>
            {items.length > 0 ? (
              <ul className={styles.rows}>
                {items.slice(0, SHOWN).map((n) => (
                  <li key={n.id}>
                    <NotificationRow
                      org={org}
                      item={n}
                      onOpen={() => {
                        markRead(n.id);
                        setOpen(false);
                      }}
                    />
                  </li>
                ))}
              </ul>
            ) : (
              !loading && <p className={styles.none}>{tr('没有需要处理的通知')}</p>
            )}
            <Link to="/o/$org/inbox" params={{ org }} className={styles.all} onClick={() => setOpen(false)}>
              {tr('查看全部通知')}
            </Link>
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}
