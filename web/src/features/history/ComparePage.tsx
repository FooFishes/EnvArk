import { useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { Check, KeyRound, Layers, SearchX } from 'lucide-react';
import { compareEnvironmentsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { keyPath } from '@/lib/format';
import { Button, EmptyState, EnvChip, FilterChip, layout, SearchInput } from '@/ui';
import c from './ComparePage.module.css';
import { FolderSelect } from './FolderSelect';
import { matches } from './format';
import s from './shared.module.css';

/** Rows per page; longer lists are paged. */
export const PAGE_SIZE = 50;

export interface CompareSearch {
  q?: string;
  folder?: string;
  /** Only keys missing from at least one environment. */
  missing?: boolean;
  page?: number;
}

interface ComparePageProps {
  org: string;
  project: string;
  search: CompareSearch;
  onSearch: (next: CompareSearch) => void;
}

/** Key names of every environment side by side; a key missing from an environment is highlighted. */
export function ComparePage({ org, project, search, onSearch }: ComparePageProps) {
  const navigate = useNavigate();
  const { data, error, isError } = useQuery(compareEnvironmentsOptions({ path: { org, project } }));

  const envs = data?.environments ?? [];
  const all = data?.rows ?? [];
  const folders = [...new Set(all.map((r) => r.folder))].sort();
  const inScope = all.filter((r) => matches(r.folder, r.key, search));
  const isMissing = (present: string[]) => envs.some((e) => !present.includes(e.name));
  const withMissing = inScope.filter((r) => isMissing(r.present));
  const shown = search.missing ? withMissing : inScope;
  const pages = Math.max(1, Math.ceil(shown.length / PAGE_SIZE));
  const page = Math.min(search.page ?? 1, pages);
  const rows = shown.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE);
  // Filters start again from the first page.
  const filter = (next: CompareSearch) => onSearch({ ...search, ...next, page: undefined });

  let body = null;
  if (isError) {
    body = <p className={layout.errorText}>{errorMessage(error)}</p>;
  } else if (data && envs.length === 0) {
    body = <EmptyState icon={<Layers size={22} strokeWidth={2} />} title={tr('暂无环境')} />;
  } else if (data && all.length === 0) {
    body = <EmptyState icon={<KeyRound size={22} strokeWidth={2} />} title={tr('暂无密钥')} />;
  } else if (data && rows.length === 0) {
    body = <EmptyState icon={<SearchX size={22} strokeWidth={2} />} title={tr('暂无匹配的键名')} />;
  } else if (data) {
    body = (
      <div className={s.scroll}>
        <table className={clsx(layout.table, c.table)}>
          <colgroup>
            <col className={c.colKey} />
            {envs.map((e) => (
              <col key={e.name} />
            ))}
          </colgroup>
          <thead>
            <tr>
              <th scope="col">{tr('键名')}</th>
              {envs.map((e) => {
                const lacking = inScope.filter((r) => !r.present.includes(e.name)).length;
                return (
                  <th key={e.name} scope="col">
                    <span className={c.envHead}>
                      <EnvChip pill name={e.name} color={e.color} protectedEnv={e.protected} />
                      {lacking > 0 && (
                        <span className={c.lacking}>{tr('缺少 {lacking} 项', { lacking })}</span>
                      )}
                    </span>
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => {
              const p = keyPath(r.folder, r.key);
              return (
                <tr key={p}>
                  <th scope="row" className={s.key} title={p}>
                    {p}
                  </th>
                  {envs.map((e) =>
                    r.present.includes(e.name) ? (
                      <td key={e.name}>
                        <Check
                          size={16}
                          strokeWidth={2.4}
                          className={c.present}
                          role="img"
                          aria-label={tr('有')}
                        />
                      </td>
                    ) : (
                      <td key={e.name} data-missing="">
                        <span className={c.missing}>{tr('缺少')}</span>
                      </td>
                    ),
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    );
  }

  return (
    <section className={clsx(layout.island, s.panel)} aria-label={tr('对比环境')} data-surface>
      <div className={s.toolbar}>
        <FolderSelect folders={folders} value={search.folder} onChange={(folder) => filter({ folder })} />
        <label className="sr-only" htmlFor="compare-q">
          {tr('筛选键名')}
        </label>
        <SearchInput
          id="compare-q"
          className={s.filter}
          placeholder={tr('筛选键名')}
          autoComplete="off"
          value={search.q ?? ''}
          onChange={(e) => filter({ q: e.target.value })}
        />
        {data && (
          <>
            <FilterChip pressed={!search.missing} onClick={() => filter({ missing: undefined })}>
              {tr('全部（{count}）', { count: inScope.length })}
            </FilterChip>
            <FilterChip pressed={Boolean(search.missing)} onClick={() => filter({ missing: true })}>
              {tr('有缺失（{count}）', { count: withMissing.length })}
            </FilterChip>
          </>
        )}
        <span className={layout.spacer} />
        <Button
          variant="secondary"
          onClick={() => navigate({ to: '/o/$org/projects/$project', params: { org, project } })}
        >
          {tr('返回项目')}
        </Button>
      </div>
      {body}
      {data && pages > 1 && (
        <div className={s.foot}>
          <span className={s.pageInfo}>{tr('第 {page} 页，共 {pages} 页', { page, pages })}</span>
          <Button size="sm" disabled={page <= 1} onClick={() => onSearch({ ...search, page: page - 1 })}>
            {tr('上一页')}
          </Button>
          <Button
            variant="secondary"
            size="sm"
            disabled={page >= pages}
            onClick={() => onSearch({ ...search, page: page + 1 })}
          >
            {tr('下一页')}
          </Button>
        </div>
      )}
    </section>
  );
}
