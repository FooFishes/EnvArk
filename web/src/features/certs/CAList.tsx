import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { ShieldCheck } from 'lucide-react';
import { type CSSProperties, type MouseEvent, useState } from 'react';
import { listCasOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { Ca } from '@/api/gen/types.gen';
import { Button, EmptyState, layout, Tag } from '@/ui';
import { shortDate } from './CertList';
import styles from './Certs.module.css';
import { CertsTabs } from './CertsTabs';
import { ExpiryMark } from './ExpiryMark';
import { caAlgorithmLabel, caExpiry, caKindLabels } from './labels';
import { NewCADialog } from './NewCADialog';

/** The CAs as a tree: each root, then the CAs it signed below it, by name. */
export function caTree(cas: Ca[]): { ca: Ca; depth: number }[] {
  const out: { ca: Ca; depth: number }[] = [];
  const names = new Set(cas.map((c) => c.name));
  const walk = (parent: string | undefined, depth: number) => {
    for (const ca of cas) {
      const p = ca.parent && names.has(ca.parent) ? ca.parent : undefined;
      if (p !== parent) continue;
      out.push({ ca, depth });
      walk(ca.name, depth + 1);
    }
  };
  walk(undefined, 0);
  return out;
}

/** 证书 / 私有 CA: the root CAs and the intermediate CAs below them. */
export function CAList({ org }: { org: string }) {
  const navigate = useNavigate();
  const { data, isPending } = useQuery(listCasOptions({ path: { org } }));
  const [creating, setCreating] = useState(false);
  const cas = data?.cas ?? [];
  const tree = caTree(cas);

  const open = (ca: string) => navigate({ to: '/o/$org/ca/$ca', params: { org, ca } });
  const onRowClick = (e: MouseEvent, ca: Ca) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void open(ca.name);
  };

  const create = data?.manage && (
    <Button variant="primary" onClick={() => setCreating(true)}>
      新建 CA
    </Button>
  );

  return (
    <section className={clsx(layout.island, styles.frame)} aria-label="私有 CA" data-surface>
      <div className={styles.frameHead}>
        <CertsTabs org={org} current="ca" />
        <span className={layout.spacer} />
        {create}
      </div>

      {isPending ? null : cas.length === 0 ? (
        <EmptyState
          icon={<ShieldCheck size={22} strokeWidth={1.6} />}
          title="暂无 CA"
          text="新建根 CA，再在根 CA 下新建中间 CA 签发内部服务的证书"
          action={create || undefined}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                <th scope="col" className={styles.w24}>
                  名称
                </th>
                <th scope="col" className={styles.w14}>
                  类型
                </th>
                <th scope="col" className={styles.w30}>
                  主题
                </th>
                <th scope="col" className={styles.w14}>
                  到期时间
                </th>
                <th scope="col" className={styles.w16}>
                  到期标记
                </th>
              </tr>
            </thead>
            <tbody>
              {tree.map(({ ca, depth }) => {
                const e = caExpiry(ca.not_after);
                return (
                  <tr key={ca.name} className={layout.rowLink} onClick={(ev) => onRowClick(ev, ca)}>
                    <th scope="row">
                      <span className={styles.treeName} style={{ '--depth': depth } as CSSProperties}>
                        <Link
                          to="/o/$org/ca/$ca"
                          params={{ org, ca: ca.name }}
                          className={clsx(styles.link, styles.name)}
                        >
                          {ca.name}
                        </Link>
                      </span>
                    </th>
                    <td>
                      {caKindLabels[ca.kind]}
                      <span className={styles.caption}> {caAlgorithmLabel(ca.algorithm)}</span>
                    </td>
                    <td className={styles.ellipsis} title={ca.subject}>
                      {ca.subject}
                    </td>
                    <td>{shortDate(ca.not_after)}</td>
                    <td>
                      {ca.revoked_at ? (
                        <Tag variant="danger">已吊销</Tag>
                      ) : (
                        <ExpiryMark status={e.status} daysLeft={e.days} />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      {data?.manage && (
        <NewCADialog
          org={org}
          cas={cas}
          open={creating}
          onOpenChange={setCreating}
          onCreated={(name) => void open(name)}
        />
      )}
    </section>
  );
}
