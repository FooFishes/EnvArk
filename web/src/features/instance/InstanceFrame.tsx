import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import type { ReactNode } from 'react';
import { getMetaOptions, getOrgAccessOptions } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { useGlide } from '@/lib/glide';
import { layout } from '@/ui';
import { type InstanceTabKey, instanceTabs, visibleInstanceTabs } from './access';
import styles from './Instance.module.css';

function Tab({
  org,
  to,
  current,
  children,
}: {
  org: string;
  to: (typeof instanceTabs)[number]['to'];
  current: boolean;
  children: ReactNode;
}) {
  // Every tab is its own page: the pill glides over from the tab on the last page.
  const ref = useGlide<HTMLAnchorElement>(current, 'instance-tabs');
  return (
    <Link
      ref={ref}
      to={to}
      params={{ org }}
      className={styles.tab}
      aria-current={current ? 'page' : undefined}
    >
      {children}
    </Link>
  );
}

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
    <section className={clsx(layout.island, styles.frame)} aria-label={label} data-surface>
      <div className={styles.frameHead}>
        <nav className={styles.tabs} aria-label={tr('实例设置')} data-tabs>
          {tabs.map((t) => (
            <Tab key={t.key} org={org} to={t.to} current={t.key === current}>
              {t.label}
            </Tab>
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
