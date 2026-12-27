import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { History, SearchX } from 'lucide-react';
import { type ReactNode, useState } from 'react';
import {
  getEnvironmentHistoryInfiniteOptions,
  getEnvironmentOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { HistoryEntry, HistoryItem } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { actorName, dateTimeSeconds, EMPTY, keyPath } from '@/lib/format';
import { Button, EmptyState, EnvChip, layout, SearchInput } from '@/ui';
import { FolderSelect } from './FolderSelect';
import { matches, opLabels, pointInTime } from './format';
import h from './HistoryPage.module.css';
import { RollbackDialog } from './RollbackDialog';
import s from './shared.module.css';

export interface HistorySearch {
  q?: string;
  folder?: string;
}

interface HistoryPageProps {
  org: string;
  project: string;
  env: string;
  search: HistorySearch;
  onSearch: (next: HistorySearch) => void;
}

/** Changes to one environment, newest first, with rollback to any point in time. */
export function HistoryPage({ org, project, env, search, onSearch }: HistoryPageProps) {
  const path = { org, project, env };
  const navigate = useNavigate();
  const { data: view } = useQuery(getEnvironmentOptions({ path }));
  const history = useInfiniteQuery({
    ...getEnvironmentHistoryInfiniteOptions({ path }),
    initialPageParam: { path },
    getNextPageParam: (last) => (last.more ? last.entries.at(-1)?.at : undefined),
  });
  const [point, setPoint] = useState<string | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);

  const entries = history.data?.pages.flatMap((p) => p.entries) ?? [];
  const filtering = Boolean(search.q || search.folder);
  const batches = entries
    .map((entry) => ({ entry, items: entry.items.filter((i) => matches(i.folder, i.key, search)) }))
    .filter((b) => !filtering || b.items.length > 0);
  const folders = [
    ...new Set([
      ...(view?.folders.map((f) => f.path) ?? []),
      ...entries.flatMap((e) => e.items.map((i) => i.folder)),
    ]),
  ].sort();
  // Rolling back to the newest point changes nothing, so it has no button.
  const latest = entries[0]?.id;
  const canRollback = view?.can.rollback ?? false;

  let body: ReactNode = null;
  if (history.isError) {
    body = <p className={layout.errorText}>{errorMessage(history.error)}</p>;
  } else if (history.isSuccess && entries.length === 0) {
    body = <EmptyState icon={<History size={22} strokeWidth={2} />} title={tr('暂无改动')} />;
  } else if (history.isSuccess && batches.length === 0) {
    body = <EmptyState icon={<SearchX size={22} strokeWidth={2} />} title={tr('暂无匹配的改动')} />;
  } else if (history.isSuccess) {
    body = (
      <div className={s.scroll}>
        <table className={clsx(layout.table, h.table)}>
          <colgroup>
            <col className={h.colTime} />
            <col className={h.colBy} />
            <col className={h.colKey} />
            <col className={h.colOp} />
            <col className={h.colVersion} />
            <col className={h.colAction} />
          </colgroup>
          <thead>
            <tr>
              <th scope="col">{tr('时间')}</th>
              <th scope="col">{tr('修改人')}</th>
              <th scope="col">{tr('键名')}</th>
              <th scope="col">{tr('改动')}</th>
              <th scope="col">{tr('版本')}</th>
              <th scope="col">
                <span className="sr-only">{tr('操作')}</span>
              </th>
            </tr>
          </thead>
          {batches.map(({ entry, items }) => (
            <Batch
              key={entry.id}
              entry={entry}
              items={items}
              hidden={filtering ? 0 : entry.hidden}
              onRollback={
                canRollback && entry.id !== latest
                  ? () => {
                      setPoint(entry.at);
                      setConfirmOpen(true);
                    }
                  : undefined
              }
            />
          ))}
        </table>
      </div>
    );
  }

  return (
    <section className={clsx(layout.island, s.panel)} aria-label={tr('环境历史')} data-surface>
      <div className={s.toolbar}>
        {view && (
          <EnvChip
            name={view.environment.name}
            color={view.environment.color}
            protectedEnv={view.environment.protected}
          />
        )}
        <FolderSelect
          folders={folders}
          value={search.folder}
          onChange={(folder) => onSearch({ ...search, folder })}
        />
        <label className="sr-only" htmlFor="history-q">
          {tr('筛选键名')}
        </label>
        <SearchInput
          id="history-q"
          className={s.filter}
          placeholder={tr('筛选键名')}
          autoComplete="off"
          value={search.q ?? ''}
          onChange={(e) => onSearch({ ...search, q: e.target.value })}
        />
        <span className={layout.spacer} />
        <Button
          variant="secondary"
          onClick={() => navigate({ to: '/o/$org/projects/$project/e/$env', params: path })}
        >
          {tr('返回项目')}
        </Button>
      </div>
      {body}
      {history.hasNextPage && (
        <div className={s.foot}>
          <Button
            variant="secondary"
            size="sm"
            pending={history.isFetchingNextPage}
            onClick={() => void history.fetchNextPage()}
          >
            {tr('加载更多')}
          </Button>
        </div>
      )}
      <RollbackDialog
        org={org}
        project={project}
        env={env}
        at={point}
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        review={view?.environment.protected}
      />
    </section>
  );
}

type Line = { item: HistoryItem } | { hidden: number } | { empty: true };

/** One change batch: the time and actor once, then a row per key. */
function Batch({
  entry,
  items,
  hidden,
  onRollback,
}: {
  entry: HistoryEntry;
  items: HistoryItem[];
  hidden: number;
  onRollback?: () => void;
}) {
  const lines: Line[] = items.map((item) => ({ item }));
  if (hidden > 0) lines.push({ hidden });
  if (lines.length === 0) lines.push({ empty: true });
  return (
    <tbody className={h.batch}>
      {lines.map((line, i) => {
        const first = i === 0;
        const id =
          'item' in line
            ? `${line.item.secret_id}-${line.item.version}`
            : 'hidden' in line
              ? 'hidden'
              : 'empty';
        return (
          <tr key={id}>
            <td className={h.when}>{first && <When entry={entry} />}</td>
            <td className={h.by}>{first && actorName(entry.by)}</td>
            {'item' in line ? (
              <>
                <td className={s.key} title={keyPath(line.item.folder, line.item.key)}>
                  {keyPath(line.item.folder, line.item.key)}
                </td>
                <td>{opLabels[line.item.op]}</td>
                <td className={h.version}>v{line.item.version}</td>
              </>
            ) : (
              <td colSpan={3} className={layout.muted}>
                {'hidden' in line ? tr('另有 {hidden} 项无权查看', { hidden: line.hidden }) : EMPTY}
              </td>
            )}
            <td className={h.action}>
              {first && onRollback && (
                <Button variant="secondary" size="sm" className={h.reveal} onClick={onRollback}>
                  {tr('回滚到此时间点')}
                </Button>
              )}
            </td>
          </tr>
        );
      })}
    </tbody>
  );
}

/** The time of a batch; an environment rollback also names the point it restored. */
function When({ entry }: { entry: HistoryEntry }) {
  return (
    <span className={h.whenInner}>
      <time dateTime={entry.at} title={dateTimeSeconds(entry.at)}>
        {pointInTime(entry.at)}
      </time>
      {entry.kind === 'rollback' && entry.rollback_to && (
        <span className={h.restored}>
          {tr('回滚到 {rollbackTo}', { rollbackTo: pointInTime(entry.rollback_to) })}
        </span>
      )}
    </span>
  );
}
