import { Link } from '@tanstack/react-router';
import type { ReactNode } from 'react';
import { tr } from '@/i18n';
import { useGlide } from '@/lib/glide';
import { useSyncTabs } from './access';
import styles from './Sync.module.css';

export type SyncTab = 'targets' | 'databases' | 'rotations' | 'credentials' | 'gateways';

const paths = {
  targets: '/o/$org/sync',
  databases: '/o/$org/sync/databases',
  rotations: '/o/$org/sync/rotations',
  credentials: '/o/$org/sync/credentials',
  gateways: '/o/$org/sync/gateways',
} as const;

function Tab({
  tab,
  org,
  current,
  projects,
  children,
}: {
  tab: SyncTab;
  org: string;
  current: boolean;
  projects?: string[];
  children: ReactNode;
}) {
  const ref = useGlide<HTMLAnchorElement>(current, 'sync-tabs');
  return (
    <Link
      ref={ref}
      to={paths[tab]}
      params={{ org }}
      search={
        tab === 'targets' || tab === 'gateways' ? {} : { projects: projects?.length ? projects : undefined }
      }
      className={styles.tab}
      // 同步目标 is the parent path of the other tabs: without exact, the
      // router marks it as the current page on theirs too.
      activeOptions={{ exact: true, includeSearch: false }}
      aria-current={current ? 'page' : undefined}
    >
      {children}
    </Link>
  );
}

/**
 * The tab row of 同步与轮换, each tab when the caller can open it. The
 * projects chosen on one of 数据库, 自动轮换 and 动态凭据 carry to the others.
 */
export function SyncTabs({ org, current, projects }: { org: string; current: SyncTab; projects?: string[] }) {
  const tabs = useSyncTabs(org);
  const db = tabs.databases || ['databases', 'rotations', 'credentials'].includes(current);
  return (
    <nav className={styles.tabs} aria-label={tr('同步与轮换')}>
      {(tabs.targets || current === 'targets') && (
        <Tab tab="targets" org={org} current={current === 'targets'}>
          {tr('同步目标')}
        </Tab>
      )}
      {db && (
        <>
          <Tab tab="databases" org={org} current={current === 'databases'} projects={projects}>
            {tr('数据库')}
          </Tab>
          <Tab tab="rotations" org={org} current={current === 'rotations'} projects={projects}>
            {tr('自动轮换||tab')}
          </Tab>
          <Tab tab="credentials" org={org} current={current === 'credentials'} projects={projects}>
            {tr('动态凭据')}
          </Tab>
        </>
      )}
      {(tabs.gateways || current === 'gateways') && (
        <Tab tab="gateways" org={org} current={current === 'gateways'}>
          {tr('内网网关')}
        </Tab>
      )}
    </nav>
  );
}
