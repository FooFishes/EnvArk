import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { ArrowDown, ArrowUp, FileBadge, ListFilter, X } from 'lucide-react';
import { type MouseEvent, useState } from 'react';
import { listCertificatesOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { CertSummary } from '@/api/gen/types.gen';
import { matchesFilter, Pager, paginate } from '@/features/members/ui';
import {
  ProjectChoices,
  projectsParam,
  type Selection,
  selectionLabel,
  selectionOf,
} from '@/features/project/ProjectPicker';
import { tr } from '@/i18n';
import { useFlipRows } from '@/lib/flip';
import { EMPTY } from '@/lib/format';
import { morphPath, morphSource } from '@/lib/morph';
import {
  Button,
  EmptyState,
  ListSkeleton,
  layout,
  Menu,
  MenuItem,
  MenuSeparator,
  MenuSub,
  SearchInput,
} from '@/ui';
import { useCertProjects } from './access';
import styles from './Certs.module.css';
import { CertsTabs } from './CertsTabs';
import { ExpiryMark } from './ExpiryMark';
import { categoryLabels } from './labels';
import { UploadDialog } from './UploadDialog';

export type CertFilter = 'expiring' | 'expired';
export type CertSort = 'expiry' | 'name' | 'project' | 'category';

export interface CertListSearch {
  /** Projects to list; absent lists every project. */
  projects?: string[];
  q?: string;
  filter?: CertFilter;
  /** The column the list is sorted by; absent means 到期时间. */
  sort?: CertSort;
  /** From the last to the first. */
  desc?: boolean;
  page?: number;
}

/** Certificates without expiry go last, whichever way the list is sorted by expiry. */
function compare(sort: CertSort, desc: boolean) {
  const way = desc ? -1 : 1;
  const byName = (a: CertSummary, b: CertSummary) => a.name.localeCompare(b.name);
  return (a: CertSummary, b: CertSummary) => {
    if (sort === 'name') return way * byName(a, b);
    if (sort === 'project') return way * a.project.localeCompare(b.project) || byName(a, b);
    if (sort === 'category')
      return way * categoryLabels[a.category].localeCompare(categoryLabels[b.category]) || byName(a, b);
    if (!a.not_after || !b.not_after) return Number(!a.not_after) - Number(!b.not_after) || byName(a, b);
    return way * (Date.parse(a.not_after) - Date.parse(b.not_after)) || byName(a, b);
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
  const body = useFlipRows<HTMLTableSectionElement>(Number.POSITIVE_INFINITY);
  const sort = search.sort ?? 'expiry';
  const desc = search.desc ?? false;
  const column = (key: CertSort, label: string, width: string | undefined) => (
    <SortHeader
      label={label}
      className={width}
      sorted={key !== sort ? undefined : desc ? 'descending' : 'ascending'}
      onSort={() =>
        onSearchChange({
          sort: key === 'expiry' ? undefined : key,
          // The column already sorted by turns around.
          desc: (key === sort && !desc) || undefined,
          page: undefined,
        })
      }
    />
  );

  const matched = data.certificates.filter((c) =>
    matchesFilter(text, c.name, c.subject, categoryLabels[c.category]),
  );
  const expiring = matched.filter((c) => c.status === 'expiring');
  const expired = matched.filter((c) => c.status === 'expired');
  const shown = (search.filter === 'expiring' ? expiring : search.filter === 'expired' ? expired : matched)
    .slice()
    .sort(compare(sort, desc));
  const { rows, pages, current } = paginate(shown, search.page ?? 1);

  const open = (project: string, cert: string) =>
    navigate({ to: '/o/$org/certs/$project/$cert', params: { org, project, cert } });
  const onRowClick = (e: MouseEvent, c: CertSummary) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void open(c.project, c.name);
  };

  const statuses: { filter?: CertFilter; label: string }[] = [
    { label: tr('全部（{count}）', { count: matched.length }) },
    { filter: 'expiring', label: tr('即将到期（{count}）', { count: expiring.length }) },
    { filter: 'expired', label: tr('已过期（{count}）', { count: expired.length }) },
  ];
  const pick = (next: Selection) => onSearchChange({ projects: projectsParam(next), page: undefined });
  // What narrows the list now, each with a way to drop it.
  const active: { label: string; clear: () => void }[] = [];
  if (search.filter)
    active.push({
      label: search.filter === 'expiring' ? tr('即将到期') : tr('已过期'),
      clear: () => onSearchChange({ filter: undefined, page: undefined }),
    });
  if (!selection.all)
    active.push({
      label:
        names.length === 1
          ? selectionLabel(projects.visible, selection)
          : tr('{count} 个项目', { count: names.length }),
      clear: () => pick({ all: true }),
    });

  const upload = projects.upload.length > 0 && (
    <Button variant="primary" onClick={() => setUploading(true)}>
      {tr('上传证书')}
    </Button>
  );

  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tr('托管证书')} data-surface>
      <div className={styles.frameHead}>
        <CertsTabs org={org} current="hosted" />
        <span className={layout.spacer} />
        {active.length > 0 && (
          <div className={styles.active}>
            {active.map((a) => (
              <button
                key={a.label}
                type="button"
                className={styles.activeItem}
                aria-label={tr('去掉筛选：{label}', { label: a.label })}
                onClick={a.clear}
              >
                <span>{a.label}</span>
                <X size={13} strokeWidth={2.2} aria-hidden />
              </button>
            ))}
          </div>
        )}
        {(data.certificates.length > 0 || !selection.all) && (
          <>
            <SearchInput
              className={styles.filter}
              aria-label={tr('筛选证书')}
              placeholder={tr('筛选证书')}
              autoComplete="off"
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                onSearchChange({ q: e.target.value || undefined, page: undefined });
              }}
            />
            <Menu
              align="end"
              trigger={
                <Button icon={<ListFilter size={15} strokeWidth={2.2} aria-hidden />}>{tr('筛选')}</Button>
              }
            >
              {statuses.map((s) => (
                <MenuItem
                  key={s.label}
                  current={search.filter === s.filter}
                  onClick={() => onSearchChange({ filter: s.filter, page: undefined })}
                >
                  {s.label}
                </MenuItem>
              ))}
              <MenuSeparator />
              <MenuSub label={tr('项目')} value={selectionLabel(projects.visible, selection)}>
                <ProjectChoices projects={projects.visible} value={selection} onChange={pick} />
              </MenuSub>
            </Menu>
          </>
        )}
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
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  {many && column('project', tr('项目'), styles.w16)}
                  {column('name', tr('名称'), styles.w30)}
                  {column('category', tr('证书类别'), styles.w16)}
                  {column('expiry', tr('到期时间'), styles.w16)}
                  <th scope="col" className={styles.w22}>
                    {tr('到期标记')}
                  </th>
                </tr>
              </thead>
              <tbody ref={body}>
                {rows.map((c) => (
                  <tr
                    key={c.id}
                    data-flip={c.id}
                    className={layout.rowLink}
                    onClick={(e) => onRowClick(e, c)}
                  >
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
                    <td colSpan={many ? 5 : 4} className={styles.none}>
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

/** A column's name that sorts the list by it; an arrow says which way it is sorted now. */
function SortHeader({
  label,
  className,
  sorted,
  onSort,
}: {
  label: string;
  className?: string;
  sorted?: 'ascending' | 'descending';
  onSort: () => void;
}) {
  const Arrow = sorted === 'descending' ? ArrowDown : ArrowUp;
  return (
    <th scope="col" className={className} aria-sort={sorted}>
      <button type="button" className={styles.sort} onClick={onSort}>
        {label}
        <Arrow size={13} strokeWidth={2.2} aria-hidden />
      </button>
    </th>
  );
}

/** 2027-03-14. */
export function shortDate(iso: string): string {
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}
