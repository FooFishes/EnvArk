import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { Database as DatabaseIcon } from 'lucide-react';
import { useState } from 'react';
import {
  deleteDatabaseMutation,
  listDatabasesOptions,
  listDatabasesQueryKey,
  listProjectsQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Database, NewCredential } from '@/api/gen/types.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { ProjectPicker, type Selection } from '@/features/project/ProjectPicker';
import { tr } from '@/i18n';
import { EMPTY } from '@/lib/format';
import { Button, ConfirmDialog, EmptyState, layout, ProductName, useToast } from '@/ui';
import { useDatabaseProjects } from './access';
import { NewCredentialDialog, useRequestCredential } from './CredentialDialogs';
import { DatabaseDialog } from './DatabaseDialog';
import { addressOf, dbError, grantOf, kindLabels } from './dbLabels';
import styles from './Sync.module.css';
import { SyncTabs } from './SyncTabs';

type Open = { type: 'edit'; database?: Database } | { type: 'delete'; database: Database } | null;

/** What depends on a connection: 自动轮换 2 条、临时账号 1 个. */
function usage(d: Database): string {
  const parts = [];
  if (d.rotations > 0) parts.push(tr('自动轮换 {rotations} 条', { rotations: d.rotations }));
  if (d.live_credentials > 0)
    parts.push(tr('临时账号 {liveCredentials} 个', { liveCredentials: d.live_credentials }));
  return parts.join(tr('、'));
}

/** 同步与轮换 › 数据库: the connections of the selected projects. */
export function DatabaseList({
  org,
  selection,
  onSelect,
}: {
  org: string;
  selection: Selection;
  onSelect: (next: Selection) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const projects = useDatabaseProjects(org);
  const names = selection.all ? [] : selection.projects;
  const { data, isPending } = useQuery(listDatabasesOptions({ path: { org }, query: { project: names } }));
  const list = data?.databases ?? [];
  const many = selection.all || names.length > 1;
  const [open, setOpen] = useState<Open>(null);
  const [created, setCreated] = useState<NewCredential>();
  const close = () => setOpen(null);

  const request = useRequestCredential(org, setCreated);
  const remove = useMutation({
    ...deleteDatabaseMutation(),
    onSuccess: () => {
      const name = open?.type === 'delete' ? open.database.name : '';
      close();
      toast(tr('已删除数据库连接 {name}', { name }));
      void qc.invalidateQueries({ queryKey: listDatabasesQueryKey({ path: { org } }) });
      void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
    },
  });

  const add = projects.add.length > 0 && (
    <Button variant="primary" onClick={() => setOpen({ type: 'edit' })}>
      {tr('添加数据库连接')}
    </Button>
  );
  const actions = list.some((d) => d.can.manage || (d.can.request && d.dynamic));

  const rowsShown = useList(list, (d) => [d.name, d.project, d.host, d.database]);
  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tr('数据库')} data-surface>
      <div className={styles.frameHead}>
        <SyncTabs org={org} current="databases" projects={names} />
        {list.length > 0 && (
          <ListSearch inline label={tr('搜索数据库')} value={rowsShown.q} onChange={rowsShown.setQuery} />
        )}
        <span className={layout.spacer} />
        {list.length > 0 && add}
      </div>
      {projects.visible.length > 1 && (
        <div className={styles.toolbar}>
          <ProjectPicker projects={projects.visible} value={selection} onChange={onSelect} />
        </div>
      )}
      {!isPending && list.length === 0 ? (
        <EmptyState
          icon={<DatabaseIcon size={22} strokeWidth={1.6} />}
          title={tr('暂无数据库连接')}
          text={tr('连接 PostgreSQL 或 Redis 后，可以自动轮换账号密码、申请临时账号')}
          action={add || undefined}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                {many && <th scope="col">{tr('项目')}</th>}
                <th scope="col" className={styles.colName}>
                  {tr('名称')}
                </th>
                <th scope="col" className={styles.colProvider}>
                  {tr('类型')}
                </th>
                <th scope="col">{tr('地址')}</th>
                <th scope="col">{tr('临时账号的权限')}</th>
                <th scope="col">{tr('使用中')}</th>
                {actions && (
                  <th scope="col" className={styles.colActions}>
                    <span className="sr-only">{tr('操作')}</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {rowsShown.rows.map((d) => {
                const grant = grantOf(d);
                const used = usage(d);
                return (
                  <tr key={`${d.project}/${d.name}`}>
                    {many && <td className={styles.project}>{d.project}</td>}
                    <th scope="row" className={styles.name}>
                      {d.name}
                    </th>
                    <td>
                      <ProductName product={d.kind}>{kindLabels[d.kind]}</ProductName>
                    </td>
                    <td className={styles.value} title={addressOf(d)}>
                      {addressOf(d)}
                      {d.gateway && (
                        <span className={styles.meta}> {tr('经由 {gateway}', { gateway: d.gateway })}</span>
                      )}
                    </td>
                    <td className={clsx(styles.value, !grant && styles.none)} title={grant || undefined}>
                      {grant || EMPTY}
                    </td>
                    <td className={used ? undefined : styles.none}>{used || EMPTY}</td>
                    {actions && (
                      <td>
                        <div className={styles.rowActions}>
                          {d.can.request && d.dynamic && (
                            <Button
                              size="sm"
                              aria-label={tr('申请 {name} 的临时账号', { name: d.name })}
                              pending={
                                request.isPending &&
                                request.variables?.path.project === d.project &&
                                request.variables.path.name === d.name
                              }
                              onClick={() =>
                                request.mutate(
                                  { path: { org, project: d.project, name: d.name } },
                                  { onError: (err) => toast(dbError(err)) },
                                )
                              }
                            >
                              {tr('申请临时账号')}
                            </Button>
                          )}
                          {d.can.manage && (
                            <>
                              <Button
                                size="sm"
                                aria-label={tr('修改 {name}', { name: d.name })}
                                onClick={() => setOpen({ type: 'edit', database: d })}
                              >
                                {tr('修改')}
                              </Button>
                              <Button
                                size="sm"
                                variant="dangerText"
                                aria-label={tr('删除 {name}', { name: d.name })}
                                onClick={() => {
                                  remove.reset();
                                  setOpen({ type: 'delete', database: d });
                                }}
                              >
                                {tr('删除')}
                              </Button>
                            </>
                          )}
                        </div>
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
          <ListPager page={rowsShown.current} pages={rowsShown.pages} onPage={rowsShown.setPage} />
        </div>
      )}
      <DatabaseDialog
        key={
          open?.type === 'edit'
            ? open.database
              ? `${open.database.project}/${open.database.name}`
              : 'new'
            : 'closed'
        }
        org={org}
        open={open?.type === 'edit'}
        database={open?.type === 'edit' ? open.database : undefined}
        projects={projects.add}
        onOpenChange={(o) => !o && close()}
      />
      <ConfirmDialog
        open={open?.type === 'delete'}
        onOpenChange={(o) => !o && close()}
        title={open?.type === 'delete' ? tr('删除数据库连接 {name}？', { name: open.database.name }) : ''}
        description={tr('EnvArk 保存的管理账号密码一起删除，数据库中的账号不受影响。')}
        confirmLabel={tr('删除')}
        danger
        pending={remove.isPending}
        error={remove.isError ? dbError(remove.error) : undefined}
        onConfirm={() =>
          open?.type === 'delete' &&
          remove.mutate({ path: { org, project: open.database.project, name: open.database.name } })
        }
      />
      <NewCredentialDialog credential={created} onClose={() => setCreated(undefined)} />
    </section>
  );
}
