import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { ShieldCheck } from 'lucide-react';
import { type CSSProperties, type MouseEvent, useState } from 'react';
import { getMetaOptions, getOrgAccessOptions, listCasOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { Ca, TemplateRef } from '@/api/gen/types.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import { Button, EmptyState, ListSkeleton, layout, Tag } from '@/ui';
import { canViewCA } from './access';
import { CACertificates } from './CACertificates';
import { shortDate } from './CertList';
import styles from './Certs.module.css';
import { CertsTabs } from './CertsTabs';
import { ExpiryMark } from './ExpiryMark';
import { caAlgorithmLabel, caExpiry, caKindLabels } from './labels';
import { NewCADialog } from './NewCADialog';

export type TreeRow =
  | { ca: Ca; depth: number; template?: undefined }
  | { template: TemplateRef; depth: number };

/**
 * The CAs as a tree: each root, then below each CA its templates and the CAs
 * it signed, by name.
 */
export function caTree(cas: Ca[], templates: TemplateRef[] = []): TreeRow[] {
  const out: TreeRow[] = [];
  const names = new Set(cas.map((c) => c.name));
  const walk = (parent: string | undefined, depth: number) => {
    for (const ca of cas) {
      const p = ca.parent && names.has(ca.parent) ? ca.parent : undefined;
      if (p !== parent) continue;
      out.push({ ca, depth });
      for (const t of templates) if (t.ca === ca.name) out.push({ template: t, depth: depth + 1 });
      walk(ca.name, depth + 1);
    }
  };
  walk(undefined, 0);
  return out;
}

/** 证书 / 私有 CA: the CAs for holders of view, else the CA certificates to download. */
export function CAList({ org }: { org: string }) {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  if (!access) return null;
  return canViewCA(meta, access) ? <CATree org={org} /> : <CACertificates org={org} />;
}

/** The root CAs and the intermediate CAs below them. */
function CATree({ org }: { org: string }) {
  const navigate = useNavigate();
  const { data, isPending } = useQuery(listCasOptions({ path: { org } }));
  const [creating, setCreating] = useState(false);
  const cas = data?.cas ?? [];
  const tree = caTree(cas, data?.templates);
  const list = useList(tree, (row) => [row.template ? row.template.name : row.ca.name]);

  const open = (ca: string) => navigate({ to: '/o/$org/ca/$ca', params: { org, ca } });
  const onRowClick = (e: MouseEvent, ca: string) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void open(ca);
  };

  const create = data?.manage && (
    <Button variant="primary" onClick={() => setCreating(true)}>
      {tr('新建 CA')}
    </Button>
  );

  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tr('私有 CA')} data-surface>
      <div className={styles.frameHead}>
        <CertsTabs org={org} current="ca" />
        <span className={layout.spacer} />
        {cas.length > 0 && (
          <ListSearch inline label={tr('搜索 CA')} value={list.q} onChange={list.setQuery} />
        )}
        {create}
      </div>
      {isPending ? (
        <ListSkeleton />
      ) : cas.length === 0 ? (
        <EmptyState
          icon={<ShieldCheck size={22} strokeWidth={1.6} />}
          title={tr('暂无 CA')}
          text={tr('新建根 CA，再在根 CA 下新建中间 CA 签发内部服务的证书')}
          action={create || undefined}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                <th scope="col" className={styles.w22}>
                  {tr('名称')}
                </th>
                <th scope="col" className={styles.w20}>
                  {tr('类型')}
                </th>
                <th scope="col" className={styles.w30}>
                  {tr('主题')}
                </th>
                <th scope="col" className={styles.w14}>
                  {tr('到期时间')}
                </th>
                <th scope="col" className={styles.w16}>
                  {tr('到期标记')}
                </th>
              </tr>
            </thead>
            <tbody>
              {list.rows.map((row) => {
                if (row.template) {
                  const t = row.template;
                  return (
                    <tr
                      key={`tpl:${t.project}/${t.name}`}
                      className={layout.rowLink}
                      onClick={(ev) => onRowClick(ev, t.ca)}
                    >
                      <th scope="row">
                        <span className={styles.treeName} style={{ '--depth': row.depth } as CSSProperties}>
                          <Link
                            to="/o/$org/ca/$ca"
                            params={{ org, ca: t.ca }}
                            className={clsx(styles.link, styles.name)}
                          >
                            {t.name}
                          </Link>
                        </span>
                      </th>
                      <td>{tr('签发模板||one')}</td>
                      <td>{tr('项目 {project}', { project: t.project })}</td>
                      <td className={styles.none}>{EMPTY}</td>
                      <td className={styles.none}>{EMPTY}</td>
                    </tr>
                  );
                }
                const { ca, depth } = row;
                const e = caExpiry(ca.not_after);
                return (
                  <tr key={ca.name} className={layout.rowLink} onClick={(ev) => onRowClick(ev, ca.name)}>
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
                        <Tag variant="danger">{tr('已吊销')}</Tag>
                      ) : (
                        <ExpiryMark status={e.status} daysLeft={e.days} />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          <ListPager page={list.current} pages={list.pages} onPage={list.setPage} />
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
