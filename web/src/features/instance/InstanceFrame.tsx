import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import type { ReactNode } from 'react';
import { getMetaOptions, getOrgAccessOptions } from '@/api/gen/@tanstack/react-query.gen';
import { layout } from '@/ui';
import { type InstanceTabKey, instanceTabs, visibleInstanceTabs } from './access';
import styles from './Instance.module.css';

/** One island holding a page of 实例设置: the page row, the main action on the right, then the content. */
export function InstanceFrame({
  org,
  current,
  action,
  children,
}: {
  org: string;
  current: InstanceTabKey;
  action?: ReactNode;
  children?: ReactNode;
}) {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const tabs = visibleInstanceTabs(meta, access);
  const label = instanceTabs.find((t) => t.key === current)?.label;
  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={label}>
      <div className={styles.frameHead}>
        <nav className={styles.tabs} aria-label="实例设置" data-tabs>
          {tabs.map((t) => (
            <Link
              key={t.key}
              to={t.to}
              params={{ org }}
              className={styles.tab}
              aria-current={t.key === current ? 'page' : undefined}
            >
              {t.label}
            </Link>
          ))}
        </nav>
        <span className={layout.spacer} />
        {action}
      </div>
      <div className={styles.frameBody} data-tab-content>
        {children}
      </div>
    </section>
  );
}
