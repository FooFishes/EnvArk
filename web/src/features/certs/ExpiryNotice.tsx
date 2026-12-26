import { useQuery } from '@tanstack/react-query';
import { Link, useRouterState } from '@tanstack/react-router';
import { X } from 'lucide-react';
import { useState } from 'react';
import { listCertificatesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { IconButton, Reveal } from '@/ui';
import { useCertsVisible } from './access';
import styles from './Certs.module.css';

const key = (org: string) => `envark.certNotice.${org}`;

/**
 * 「N 张证书即将到期」 at the top of every page, for whoever may see certificates.
 * Closing it hides it until the next login in this tab; the 证书 pages show the list instead.
 */
export function ExpiryNotice({ org }: { org: string }) {
  const visible = useCertsVisible(org);
  // The page on screen, not the one loading: the notice leaves with the page transition.
  const path = useRouterState({ select: (s) => (s.resolvedLocation ?? s.location).pathname });
  const onCerts = path === `/o/${org}/certs` || path.startsWith(`/o/${org}/certs/`);
  const [closed, setClosed] = useState(() => globalThis.sessionStorage?.getItem(key(org)) === '1');
  const [closing, setClosing] = useState(false);
  const { data } = useQuery({ ...listCertificatesOptions({ path: { org } }), enabled: visible && !closed });
  if (!visible || closed || onCerts || !data) return null;
  const n = data.certificates.filter((c) => c.status === 'expiring').length;
  if (n === 0) return null;
  return (
    <Reveal show={!closing} onClosed={() => setClosed(true)}>
      <section
        className={styles.notice}
        style={{ viewTransitionName: 'expiry' }}
        aria-label={tr('证书到期提醒')}
      >
        <Link to="/o/$org/certs" params={{ org }} search={{ filter: 'expiring' }}>
          {tr('{n} 张证书即将到期', { n })}
        </Link>
        <span style={{ flex: 1 }} />
        <IconButton
          label={tr('关闭提醒')}
          size="sm"
          onClick={() => {
            globalThis.sessionStorage?.setItem(key(org), '1');
            setClosing(true);
          }}
        >
          <X size={14} strokeWidth={2.2} aria-hidden />
        </IconButton>
      </section>
    </Reveal>
  );
}
