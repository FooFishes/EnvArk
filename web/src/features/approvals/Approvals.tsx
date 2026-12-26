import { useInfiniteQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { Stamp } from 'lucide-react';
import type { MouseEvent, ReactNode } from 'react';
import { listApprovalRequestsInfiniteOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { ApprovalRequestView } from '@/api/gen/types.gen';
import { ListSearch, matchesFilter, useListState } from '@/features/lists/list';
import { tr } from '@/i18n';
import { dateTime, EMPTY, relativeTime } from '@/lib/format';
import { useGlide } from '@/lib/glide';
import { Button, EmptyState, layout, Tag } from '@/ui';
import styles from './Approvals.module.css';
import { type ApprovalTab, approvalTabs, POLL_MS, tabLabels, useApprovalSummary } from './access';
import { kindLabels, statusLabels, statusVariants, targetLabel } from './labels';

function Tab({
  org,
  tab,
  current,
  children,
}: {
  org: string;
  tab: ApprovalTab;
  current: boolean;
  children: ReactNode;
}) {
  const ref = useGlide<HTMLAnchorElement>(current, 'approvals-tabs');
  return (
    <Link
      ref={ref}
      to="/o/$org/approvals"
      params={{ org }}
      search={{ view: tab }}
      className={styles.tab}
      aria-current={current ? 'page' : undefined}
    >
      {children}
    </Link>
  );
}

/** One island holding a tab of 审批: the tabs the caller can open, then the content. */
export function ApprovalsFrame({
  org,
  current,
  action,
  children,
}: {
  org: string;
  current: ApprovalTab;
  action?: ReactNode;
  children: ReactNode;
}) {
  const { data: summary } = useApprovalSummary(org);
  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tabLabels[current]} data-surface>
      <div className={styles.frameHead}>
        <nav className={styles.tabs} aria-label={tr('审批')}>
          {approvalTabs(summary).map((t) => (
            <Tab key={t} org={org} tab={t} current={t === current}>
              {t === 'pending' && summary?.pending
                ? tr('待审批（{pending}）', { pending: summary.pending })
                : tabLabels[t]}
            </Tab>
          ))}
        </nav>
        <span className={layout.spacer} />
        {action}
      </div>
      {children}
    </section>
  );
}

const empty: Record<'pending' | 'mine' | 'done', { title: string; text: string }> = {
  pending: { title: tr('没有待审批的请求'), text: tr('受审批保护的环境与签名密钥产生的请求显示在这里') },
  mine: { title: tr('没有提交过请求'), text: tr('修改受审批保护的环境后，提交的请求显示在这里') },
  done: { title: tr('没有已处理的请求'), text: tr('批准、拒绝、撤回与过期的请求显示在这里') },
};

/** 待审批, 我提交的 or 已处理: the requests, newest first. */
export function RequestList({ org, view }: { org: string; view: 'pending' | 'mine' | 'done' }) {
  const navigate = useNavigate();
  const list = useInfiniteQuery({
    ...listApprovalRequestsInfiniteOptions({ path: { org }, query: { view } }),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next_before,
    // New requests arrive without reloading the page.
    refetchInterval: view === 'pending' ? POLL_MS : false,
  });
  const loaded = list.data?.pages.flatMap((p) => p.requests) ?? [];
  const search = useListState();
  const rows = loaded.filter((r) =>
    matchesFilter(search.q, `#${r.number}`, r.project, r.environment, r.kms_key, r.note, r.submitter.name),
  );
  const onRowClick = (e: MouseEvent, r: ApprovalRequestView) => {
    if ((e.target as HTMLElement).closest('a, button')) return;
    void navigate({ to: '/o/$org/approvals/$number', params: { org, number: String(r.number) } });
  };

  if (list.isPending) return null;
  if (loaded.length === 0)
    return (
      <EmptyState
        icon={<Stamp size={22} strokeWidth={1.6} />}
        title={empty[view].title}
        text={empty[view].text}
      />
    );

  return (
    <>
      <ListSearch label={tr('搜索请求')} value={search.q} onChange={search.setQuery} />
      <div className={styles.scroll}>
        <table className={clsx(layout.table, styles.table)}>
          <thead>
            <tr>
              <th scope="col" className={styles.colNumber}>
                {tr('编号')}
              </th>
              <th scope="col" className={styles.colKind}>
                {tr('类型')}
              </th>
              <th scope="col" className={styles.colTarget}>
                {tr('对象')}
              </th>
              <th scope="col">{tr('变更说明')}</th>
              {view !== 'mine' && (
                <th scope="col" className={styles.colWho}>
                  {tr('提交人')}
                </th>
              )}
              <th scope="col" className={styles.colWhen}>
                {tr('提交时间')}
              </th>
              {view !== 'pending' && (
                <th scope="col" className={styles.colStatus}>
                  {tr('状态')}
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.number} className={layout.rowLink} onClick={(e) => onRowClick(e, r)}>
                <th scope="row">
                  <Link
                    to="/o/$org/approvals/$number"
                    params={{ org, number: String(r.number) }}
                    className={styles.number}
                  >
                    #{r.number}
                  </Link>
                </th>
                <td>{kindLabels[r.kind]}</td>
                <td className={styles.mono}>{targetLabel(r)}</td>
                <td className={styles.note} title={r.note || undefined}>
                  {r.note || <span className={styles.muted}>{EMPTY}</span>}
                </td>
                {view !== 'mine' && <td>{r.submitter.name}</td>}
                <td className={styles.meta} title={dateTime(r.submitted_at)}>
                  {relativeTime(r.submitted_at)}
                </td>
                {view !== 'pending' && (
                  <td>
                    <Tag variant={statusVariants[r.status]}>{statusLabels[r.status]}</Tag>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {list.hasNextPage && (
        <div className={styles.more}>
          <Button size="sm" pending={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>
            {tr('加载更多')}
          </Button>
        </div>
      )}
    </>
  );
}
