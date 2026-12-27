import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { FileBadge } from 'lucide-react';
import { type MouseEvent, useId, useState } from 'react';
import { listCertificatesOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { CertSummary } from '@/api/gen/types.gen';
import { matchesFilter, Pager, paginate } from '@/features/members/ui';
import { ProjectPicker, type Selection, selectionOf } from '@/features/project/ProjectPicker';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import { morphPath, morphSource } from '@/lib/morph';
import { Button, EmptyState, FilterChip, ListSkeleton, layout, NativeSelect, SearchInput } from '@/ui';
import { useCertProjects } from './access';
import styles from './Certs.module.css';
import { CertsTabs } from './CertsTabs';
import { ExpiryMark } from './ExpiryMark';
import { categoryLabels } from './labels';
import { UploadDialog } from './UploadDialog';

export type CertFilter = 'expiring' | 'expired';
export type CertSort = 'expiry' | 'name' | 'updated';

export interface CertListSearch {
  /** Projects to list; absent lists every project. */
  projects?: string[];
  q?: string;
  filter?: CertFilter;
  sort?: CertSort;
  page?: number;
}

const sorts: { key: CertSort; label: string }[] = [
  { key: 'expiry', label: tr('按到期时间从近到远') },
  { key: 'name', label: tr('按名称') },
  { key: 'updated', label: tr('按最近更新') },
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

/** 证书 / 托管证书: the certificates of the selected projects, every project by default. */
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
  const projects = useCertProjects(org);
  const selection: Selection = selectionOf(search.projects);
  const names = search.projects ?? [];
  const { data: listed, isPending } = useQuery({
    ...listCertificatesOptions({ path: { org }, query: { project: names } }),
    placeholderData: keepPreviousData,
  });
  const data = listed ?? { certificates: [], reminder_days: [] };
  const many = selection.all || names.length > 1;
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

  const open = (project: string, cert: string) =>
    navigate({ to: '/o/$org/certs/$project/$cert', params: { org, project, cert } });
  const onRowClick = (e: MouseEvent, c: CertSummary) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void open(c.project, c.name);
  };

  const upload = projects.upload.length > 0 && (
    <Button variant="primary" onClick={() => setUploading(true)}>
      {tr('上传证书')}
    </Button>
  );

  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tr('托管证书')} data-surface>
      <div className={styles.frameHead}>
        <CertsTabs org={org} current="hosted" />
        <ProjectPicker
          projects={projects.visible}
          value={selection}
          onChange={(next) =>
            onSearchChange({ projects: next.all ? undefined : next.projects, page: undefined })
          }
        />
        <span className={layout.spacer} />
        {upload}
      </div>
      {isPending ? (
        <ListSkeleton />
      ) : data.certificates.length === 0 ? (
        <EmptyState
          icon={<FileBadge size={22} strokeWidth={1.6} />}
          title={tr('暂无证书')}
          action={upload || undefined}
        />
      ) : (
        <>
          <div className={styles.toolbar}>
            <label className="sr-only" htmlFor={filterId}>
              {tr('筛选证书')}
            </label>
            <SearchInput
              id={filterId}
              className={styles.filter}
              placeholder={tr('筛选证书')}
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
              {tr('全部（{count}）', { count: matched.length })}
            </FilterChip>
            <FilterChip
              pressed={search.filter === 'expiring'}
              onClick={() => onSearchChange({ filter: 'expiring', page: undefined })}
            >
              {tr('即将到期（{count}）', { count: expiring.length })}
            </FilterChip>
            <FilterChip
              pressed={search.filter === 'expired'}
              onClick={() => onSearchChange({ filter: 'expired', page: undefined })}
            >
              {tr('已过期（{count}）', { count: expired.length })}
            </FilterChip>
            <span className={layout.spacer} />
            <label className="sr-only" htmlFor={sortId}>
              {tr('排序')}
            </label>
            <NativeSelect
              id={sortId}
              fit="md"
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
            </NativeSelect>
          </div>
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  {many && (
                    <th scope="col" className={styles.w14}>
                      {tr('项目')}
                    </th>
                  )}
                  <th scope="col" className={styles.w24}>
                    {tr('名称')}
                  </th>
                  <th scope="col" className={styles.w14}>
                    {tr('证书类别')}
                  </th>
                  <th scope="col" className={styles.w30}>
                    {tr('主题')}
                  </th>
                  <th scope="col" className={styles.w14}>
                    {tr('到期时间')}
                  </th>
                  <th scope="col" className={styles.w22}>
                    {tr('到期标记')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {rows.map((c) => (
                  <tr key={c.id} className={layout.rowLink} onClick={(e) => onRowClick(e, c)}>
                    {many && <td className={styles.project}>{c.project}</td>}
                    <th scope="row">
                      <Link
                        to="/o/$org/certs/$project/$cert"
                        params={{ org, project: c.project, cert: c.name }}
                        className={clsx(styles.link, styles.name)}
                        {...morphSource(morphPath(org, 'certs', c.project, c.name))}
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
                    <td colSpan={many ? 6 : 5} className={styles.none}>
                      {tr('没有匹配的证书')}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <Pager page={current} pages={pages} onPage={(page) => onSearchChange({ page })} />
        </>
      )}
      {projects.upload.length > 0 && (
        <UploadDialog
          org={org}
          open={uploading}
          projects={projects.upload}
          defaultProject={names.find((p) => projects.upload.includes(p)) ?? projects.upload[0]}
          onOpenChange={setUploading}
          onCreated={(project, name) => void open(project, name)}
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
