import { useSuspenseQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { FileBadge } from 'lucide-react';
import { type MouseEvent, useId, useState } from 'react';
import { listCertificatesOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { CertSummary } from '@/api/gen/types.gen';
import { matchesFilter, Pager, paginate } from '@/features/members/ui';
import { EMPTY } from '@/lib/format';
import { morphPath, morphSource } from '@/lib/morph';
import { Button, EmptyState, FilterChip, Input, layout, Tag } from '@/ui';
import { useCertsLevel } from './access';
import styles from './Certs.module.css';
import { ExpiryMark } from './ExpiryMark';
import { categoryLabels } from './labels';
import { UploadDialog } from './UploadDialog';

export type CertFilter = 'expiring' | 'expired';
export type CertSort = 'expiry' | 'name' | 'updated';

export interface CertListSearch {
  q?: string;
  filter?: CertFilter;
  sort?: CertSort;
  page?: number;
}

const sorts: { key: CertSort; label: string }[] = [
  { key: 'expiry', label: '按到期时间从近到远' },
  { key: 'name', label: '按名称' },
  { key: 'updated', label: '按最近更新' },
];

/** Certificates without expiry go last when sorted by expiry. */
function compare(sort: CertSort) {
  return (a: CertSummary, b: CertSummary) => {
    if (sort === 'name') return a.name.localeCompare(b.name);
    if (sort === 'updated') return b.updated_at.localeCompare(a.updated_at);
    const x = a.not_after ? Date.parse(a.not_after) : Number.POSITIVE_INFINITY;
    const y = b.not_after ? Date.parse(b.not_after) : Number.POSITIVE_INFINITY;
    return x === y ? a.name.localeCompare(b.name) : x - y;
  };
}

/** 证书 / 托管证书: every hosted certificate with its expiry. */
export function CertList({
  org,
  search,
  onSearchChange,
}: {
  org: string;
  search: CertListSearch;
  onSearchChange: (next: Partial<CertListSearch>) => void;
}) {
  const navigate = useNavigate();
  const filterId = useId();
  const sortId = useId();
  const level = useCertsLevel(org);
  const { data } = useSuspenseQuery(listCertificatesOptions({ path: { org } }));
  const [text, setText] = useState(search.q ?? '');
  const [uploading, setUploading] = useState(false);
  const sort = search.sort ?? 'expiry';

  const matched = data.certificates.filter((c) =>
    matchesFilter(text, c.name, c.subject, categoryLabels[c.category]),
  );
  const expiring = matched.filter((c) => c.status === 'expiring');
  const expired = matched.filter((c) => c.status === 'expired');
  const shown = (search.filter === 'expiring' ? expiring : search.filter === 'expired' ? expired : matched)
    .slice()
    .sort(compare(sort));
  const { rows, pages, current } = paginate(shown, search.page ?? 1);

  const open = (cert: string) => navigate({ to: '/o/$org/certs/$cert', params: { org, cert } });
  const onRowClick = (e: MouseEvent, cert: string) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void open(cert);
  };

  const upload = level === 'edit' && (
    <Button variant="primary" onClick={() => setUploading(true)}>
      上传证书
    </Button>
  );

  return (
    <section className={clsx(layout.island, styles.frame)} aria-label="托管证书" data-surface>
      <div className={styles.frameHead}>
        <nav className={styles.tabs} aria-label="证书">
          <span className={styles.tab} aria-current="page">
            托管证书
          </span>
        </nav>
        {level === 'view' && <Tag variant="weak">只读</Tag>}
        <span className={layout.spacer} />
        {upload}
      </div>

      {data.certificates.length === 0 ? (
        <EmptyState
          icon={<FileBadge size={22} strokeWidth={1.6} />}
          title="暂无证书"
          text="上传 PEM、DER、PKCS#12、JKS 或 .p8 文件，到期前按组织设置的时间点提醒"
          action={upload || undefined}
        />
      ) : (
        <>
          <div className={styles.toolbar}>
            <label className="sr-only" htmlFor={filterId}>
              筛选证书
            </label>
            <Input
              id={filterId}
              className={styles.filter}
              placeholder="筛选证书"
              autoComplete="off"
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                onSearchChange({ q: e.target.value || undefined, page: undefined });
              }}
            />
            <FilterChip
              pressed={!search.filter}
              onClick={() => onSearchChange({ filter: undefined, page: undefined })}
            >
              全部（{matched.length}）
            </FilterChip>
            <FilterChip
              pressed={search.filter === 'expiring'}
              onClick={() => onSearchChange({ filter: 'expiring', page: undefined })}
            >
              即将到期（{expiring.length}）
            </FilterChip>
            <FilterChip
              pressed={search.filter === 'expired'}
              onClick={() => onSearchChange({ filter: 'expired', page: undefined })}
            >
              已过期（{expired.length}）
            </FilterChip>
            <span className={layout.spacer} />
            <label className="sr-only" htmlFor={sortId}>
              排序
            </label>
            <select
              id={sortId}
              className={styles.sort}
              value={sort}
              onChange={(e) =>
                onSearchChange({
                  sort: e.target.value === 'expiry' ? undefined : (e.target.value as CertSort),
                  page: undefined,
                })
              }
            >
              {sorts.map((s) => (
                <option key={s.key} value={s.key}>
                  {s.label}
                </option>
              ))}
            </select>
          </div>

          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w24}>
                    名称
                  </th>
                  <th scope="col" className={styles.w14}>
                    证书类别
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
                {rows.map((c) => (
                  <tr key={c.id} className={layout.rowLink} onClick={(e) => onRowClick(e, c.name)}>
                    <th scope="row">
                      <Link
                        to="/o/$org/certs/$cert"
                        params={{ org, cert: c.name }}
                        className={clsx(styles.link, styles.name)}
                        {...morphSource(morphPath(org, 'certs', c.name))}
                      >
                        {c.name}
                      </Link>
                    </th>
                    <td>{categoryLabels[c.category]}</td>
                    <td className={clsx(styles.ellipsis, !c.subject && styles.none)} title={c.subject}>
                      {c.subject || EMPTY}
                    </td>
                    <td className={c.not_after ? undefined : styles.none}>
                      {c.not_after ? shortDate(c.not_after) : EMPTY}
                    </td>
                    <td>
                      <ExpiryMark status={c.status} daysLeft={c.days_left} />
                    </td>
                  </tr>
                ))}
                {rows.length === 0 && (
                  <tr>
                    <td colSpan={5} className={styles.none}>
                      没有匹配的证书
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>

          <Pager page={current} pages={pages} onPage={(page) => onSearchChange({ page })} />
        </>
      )}

      {level === 'edit' && (
        <UploadDialog
          org={org}
          open={uploading}
          onOpenChange={setUploading}
          onCreated={(name) => void open(name)}
        />
      )}
    </section>
  );
}

/** 2027-03-14. */
export function shortDate(iso: string): string {
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}
