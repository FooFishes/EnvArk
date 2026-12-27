import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { CircleAlert, Network } from 'lucide-react';
import { useState } from 'react';
import {
  deleteGatewayMutation,
  listGatewaysOptions,
  listGatewaysQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Gateway, TokenOutputBody } from '@/api/gen/types.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTime, EMPTY, relativeTime } from '@/lib/format';
import { Button, ConfirmDialog, EmptyState, layout, Tag, useToast } from '@/ui';
import { useGatewayLevel } from './access';
import { untilLabel } from './dbLabels';
import { AddGatewayDialog, CommandDialog, ReregisterDialog } from './GatewayDialogs';
import styles from './Sync.module.css';
import { SyncTabs } from './SyncTabs';

/** How often the list refreshes, for the online state. */
const POLL_MS = 15_000;

/** 同步与轮换 › 内网网关: gateways that have connected, and whether they are online. */
export function GatewayList({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const level = useGatewayLevel(org);
  const { data, isPending } = useQuery({
    ...listGatewaysOptions({ path: { org } }),
    refetchInterval: POLL_MS,
  });
  const list = data?.gateways ?? [];
  const [removing, setRemoving] = useState<Gateway>();
  const [adding, setAdding] = useState(false);
  const [renewing, setRenewing] = useState<string>();
  const [token, setToken] = useState<TokenOutputBody>();
  // Adding and registering again need the gateway port on.
  const canAdd = level === 'edit' && data?.enabled === true;
  const actions = canAdd || list.some((g) => g.can.delete);
  const add = canAdd && (
    <Button variant="primary" onClick={() => setAdding(true)}>
      {tr('添加内网网关')}
    </Button>
  );

  const remove = useMutation({
    ...deleteGatewayMutation(),
    onSuccess: () => {
      const name = removing?.name ?? '';
      setRemoving(undefined);
      toast(tr('已删除内网网关 {name}', { name }));
      void qc.invalidateQueries({ queryKey: listGatewaysQueryKey({ path: { org } }) });
    },
  });

  const rowsShown = useList(list, (g) => [g.name, g.hostname]);
  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tr('内网网关')} data-surface>
      <div className={styles.frameHead}>
        <SyncTabs org={org} current="gateways" />
        {level === 'view' && <Tag variant="weak">{tr('只读')}</Tag>}
        {list.length > 0 && (
          <ListSearch inline label={tr('搜索内网网关')} value={rowsShown.q} onChange={rowsShown.setQuery} />
        )}
        <span className={layout.spacer} />
        {list.length > 0 && add}
      </div>
      {data && !data.enabled && (
        <p role="status" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {tr('服务端没有开启网关端口，内网网关无法连接')}
        </p>
      )}
      {!isPending && list.length === 0 ? (
        <EmptyState
          icon={<Network size={22} strokeWidth={1.6} />}
          title={tr('暂无内网网关')}
          text={tr('添加内网网关后，在内网服务器上运行生成的命令')}
          action={add || undefined}
        />
      ) : (
        <div className={styles.scroll}>
          <table className={clsx(layout.table, styles.table)}>
            <thead>
              <tr>
                <th scope="col" className={styles.colName}>
                  {tr('名称')}
                </th>
                <th scope="col">{tr('状态')}</th>
                <th scope="col">{tr('最近一次连接')}</th>
                <th scope="col">{tr('所在服务器')}</th>
                <th scope="col">{tr('数据库连接')}</th>
                <th scope="col">{tr('证书到期')}</th>
                {actions && (
                  <th scope="col" className={styles.colActions}>
                    <span className="sr-only">{tr('操作')}</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {rowsShown.rows.map((g) => {
                const where = [g.hostname, g.address].filter(Boolean).join(' ');
                return (
                  <tr key={g.name}>
                    <th scope="row" className={styles.name}>
                      {g.name}
                    </th>
                    <td>{g.online ? <Tag>{tr('在线')}</Tag> : <Tag variant="weak">{tr('离线')}</Tag>}</td>
                    <td
                      className={g.connected_at ? undefined : styles.none}
                      title={g.connected_at ? dateTime(g.connected_at) : undefined}
                    >
                      {g.connected_at ? relativeTime(g.connected_at) : EMPTY}
                    </td>
                    <td className={clsx(styles.value, !where && styles.none)} title={where || undefined}>
                      {where || EMPTY}
                      {g.version && <span className={styles.meta}> {g.version}</span>}
                    </td>
                    <td className={g.databases ? undefined : styles.none}>
                      {g.databases ? tr('{plain} 个', { plain: g.databases }) : EMPTY}
                    </td>
                    <td title={g.expires_at ? dateTime(g.expires_at) : undefined}>
                      {g.expires_at ? untilLabel(g.expires_at) : EMPTY}
                    </td>
                    {actions && (
                      <td>
                        <div className={styles.rowActions}>
                          {canAdd && (
                            <Button
                              size="sm"
                              aria-label={tr('重新注册 {name}', { name: g.name })}
                              onClick={() => setRenewing(g.name)}
                            >
                              {tr('重新注册')}
                            </Button>
                          )}
                          {g.can.delete && (
                            <Button
                              size="sm"
                              variant="dangerText"
                              aria-label={tr('删除 {name}', { name: g.name })}
                              onClick={() => {
                                remove.reset();
                                setRemoving(g);
                              }}
                            >
                              {tr('删除')}
                            </Button>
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
      <ConfirmDialog
        open={removing !== undefined}
        onOpenChange={(o) => !o && setRemoving(undefined)}
        title={removing ? tr('删除内网网关 {name}？', { name: removing.name }) : ''}
        description={tr('网关的证书立即作废并断开连接。之后再用这个名称注册，会成为一个新的网关。')}
        confirmLabel={tr('删除')}
        danger
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error) : undefined}
        onConfirm={() => removing && remove.mutate({ path: { org, name: removing.name } })}
      />
      <AddGatewayDialog org={org} open={adding} onOpenChange={setAdding} onToken={setToken} />
      <ReregisterDialog org={org} name={renewing} onClose={() => setRenewing(undefined)} onToken={setToken} />
      <CommandDialog token={token} onClose={() => setToken(undefined)} />
    </section>
  );
}
