import { Link } from '@tanstack/react-router';
import type { ReactNode } from 'react';
import { tr } from '@/i18n';
import { useGlide } from '@/lib/glide';
import { useCertTabs } from './access';
import styles from './Certs.module.css';

function Tab({
  to,
  org,
  current,
  children,
}: {
  to: '/o/$org/certs' | '/o/$org/ca';
  org: string;
  current: boolean;
  children: ReactNode;
}) {
  const ref = useGlide<HTMLAnchorElement>(current, 'certs-tabs');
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

/** The tab row of 证书: 托管证书 and 私有 CA, each when the caller can open it. */
export function CertsTabs({ org, current }: { org: string; current: 'hosted' | 'ca' }) {
  const tabs = useCertTabs(org);
  return (
    <nav className={styles.tabs} aria-label={tr('证书')}>
      {(tabs.hosted || current === 'hosted') && (
        <Tab to="/o/$org/certs" org={org} current={current === 'hosted'}>
          {tr('托管证书')}
        </Tab>
      )}
      {(tabs.ca || current === 'ca') && (
        <Tab to="/o/$org/ca" org={org} current={current === 'ca'}>
          {tr('私有 CA')}
        </Tab>
      )}
    </nav>
  );
}
