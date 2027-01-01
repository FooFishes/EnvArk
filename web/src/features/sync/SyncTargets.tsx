import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { RefreshCw } from 'lucide-react';
import { useState } from 'react';
import {
  deleteSyncTargetMutation,
  listGitHubRepositoriesOptions,
  listSyncTargetsOptions,
  listSyncTargetsQueryKey,
  runSyncTargetMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { SyncTarget } from '@/api/gen/types.gen';
import { RepositoriesDialog } from '@/features/github/RepositoriesDialog';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { dateTime, EMPTY, relativeTime } from '@/lib/format';
import {
  Button,
  Checkbox,
  ConfirmDialog,
  Dialog,
  EmptyState,
  layout,
  ProductName,
  Tag,
  useToast,
} from '@/ui';
import { useSyncLevel } from './access';
import { providerLabels, scopeLabel, skipReason } from './labels';
import styles from './Sync.module.css';
import { SyncTabs } from './SyncTabs';
import { TargetDialog } from './TargetDialog';

/** How often the list refreshes while a run is due or going. */
const POLL_MS = 2000;

type Open =
  | { type: 'target'; target?: SyncTarget }
  | { type: 'delete'; target: SyncTarget }
  | { type: 'failure'; target: SyncTarget }
  | { type: 'repositories' }
  | null;

/** A run is due within the next few seconds, or one is going. */
function busy(t: SyncTarget, now = Date.now()) {
  return t.status === 'pending' || (t.next_run_at !== undefined && Date.parse(t.next_run_at) - now < 10_000);
}

/** 同步与轮换 › 同步目标: every target with the result of its last run. */
export function SyncTargets({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const path = { org };
  const level = useSyncLevel(org);
  const edit = level === 'edit';
  const { data } = useSuspenseQuery({
    ...listSyncTargetsOptions({ path }),
    refetchInterval: (q) => (q.state.data?.targets.some((t) => busy(t)) ? POLL_MS : false),
  });
  const github = useQuery({ ...listGitHubRepositoriesOptions({ path }), enabled: edit });
  const [open, setOpen] = useState<Open>(null);
  const [removePushed, setRemovePushed] = useState(true);
  const close = () => setOpen(null);
  const refresh = () => qc.invalidateQueries({ queryKey: listSyncTargetsQueryKey({ path }) });

  const run = useMutation({
    ...runSyncTargetMutation(),
    onSuccess: (t) => {
      toast(tr('已开始同步 {name}', { name: t.name }));
      void refresh();
    },
    onError: (err) => toast(errorMessage(err)),
  });
  const remove = useMutation({
    ...deleteSyncTargetMutation(),
    onSuccess: () => {
      const name = open?.type === 'delete' ? open.target.name : '';
      close();
      toast(tr('已删除同步目标 {name}', { name }));
      void refresh();
    },
  });

  const add = edit && (
    <Button variant="primary" onClick={() => setOpen({ type: 'target' })}>
      {tr('添加同步目标')}
    </Button>
  );

  const rowsShown = useList(data.targets, (t) => [t.name, t.project, t.environment, t.location]);
  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={tr('同步目标')} data-surface>
      <div className={styles.frameHead}>
        <SyncTabs org={org} current="targets" />
        {level === 'view' && <Tag variant="weak">{tr('只读')}</Tag>}
        {data.targets.length > 0 && (
          <div className={styles.search}>
            <ListSearch inline label={tr('搜索同步目标')} value={rowsShown.q} onChange={rowsShown.setQuery} />
          </div>
        )}
        <span className={layout.spacer} />
        {edit && github.data?.available && (
          <Button variant="secondary" onClick={() => setOpen({ type: 'repositories' })}>
            {tr('GitHub 仓库||short')}
          </Button>
        )}
        {data.targets.length > 0 && add}
      </div>
      {data.targets.length === 0 ? (
        <EmptyState
          icon={<RefreshCw size={22} strokeWidth={1.6} />}
          title={tr('暂无同步目标')}
          text={tr('密钥变更后自动推送到 GitHub Actions、Jenkins 或 Cloudflare Workers')}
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
                <th scope="col" className={styles.colProvider}>
                  {tr('平台')}
                </th>
                <th scope="col">{tr('位置')}</th>
                <th scope="col">{tr('绑定范围')}</th>
                <th scope="col" className={styles.colResult}>
                  {tr('最近一次同步')}
                </th>
                {edit && (
                  <th scope="col" className={styles.colActions}>
                    <span className="sr-only">{tr('操作')}</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {rowsShown.rows.map((t) => (
                <tr key={t.id}>
                  <th scope="row" className={styles.name}>
                    {t.name}
                  </th>
                  <td>
                    <ProductName product={t.provider}>{providerLabels[t.provider]}</ProductName>
                  </td>
                  <td className={styles.value} title={t.location}>
                    {t.location}
                  </td>
                  <td className={styles.value} title={scopeLabel(t)}>
                    {scopeLabel(t)}
                  </td>
                  <td>
                    <Result target={t} onFailure={() => setOpen({ type: 'failure', target: t })} />
                  </td>
                  {edit && (
                    <td>
                      <div className={styles.rowActions}>
                        <Button
                          size="sm"
                          aria-label={tr('立即同步 {name}', { name: t.name })}
                          pending={run.isPending && run.variables?.path.id === t.id}
                          onClick={() => run.mutate({ path: { org, id: t.id } })}
                        >
                          {tr('立即同步')}
                        </Button>
                        <Button
                          size="sm"
                          aria-label={tr('修改 {name}', { name: t.name })}
                          onClick={() => setOpen({ type: 'target', target: t })}
                        >
                          {tr('修改')}
                        </Button>
                        <Button
                          size="sm"
                          variant="dangerText"
                          aria-label={tr('删除 {name}', { name: t.name })}
                          onClick={() => {
                            remove.reset();
                            setRemovePushed(true);
                            setOpen({ type: 'delete', target: t });
                          }}
                        >
                          {tr('删除')}
                        </Button>
                      </div>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
          <ListPager page={rowsShown.current} pages={rowsShown.pages} onPage={rowsShown.setPage} />
        </div>
      )}
      <FailureDialog
        target={open?.type === 'failure' ? open.target : undefined}
        onOpenChange={(o) => !o && close()}
      />
      {edit && (
        <>
          <RepositoriesDialog
            org={org}
            open={open?.type === 'repositories'}
            onOpenChange={(o) => !o && close()}
          />
          <TargetDialog
            key={open?.type === 'target' ? (open.target?.id ?? 'new') : 'closed'}
            org={org}
            open={open?.type === 'target'}
            target={open?.type === 'target' ? open.target : undefined}
            onOpenChange={(o) => !o && close()}
          />
          <ConfirmDialog
            open={open?.type === 'delete'}
            onOpenChange={(o) => !o && close()}
            title={open?.type === 'delete' ? tr('删除同步目标 {name}？', { name: open.target.name }) : ''}
            description={
              removePushed
                ? tr('EnvArk 推送过的密钥从平台上删除，平台上原有的其他密钥不受影响。')
                : tr('EnvArk 推送过的密钥保留在平台上，之后不再更新。')
            }
            confirmLabel={tr('删除')}
            danger
            pending={remove.isPending}
            error={remove.isError ? errorMessage(remove.error) : undefined}
            onConfirm={() =>
              open?.type === 'delete' &&
              remove.mutate({ path: { org, id: open.target.id }, query: { remove_pushed: removePushed } })
            }
          >
            <Checkbox
              checked={removePushed}
              onCheckedChange={setRemovePushed}
              label={tr('同时删除 EnvArk 推送过的密钥')}
            />
          </ConfirmDialog>
        </>
      )}
    </section>
  );
}

function Result({ target: t, onFailure }: { target: SyncTarget; onFailure: () => void }) {
  if (t.status === 'pending') return <Tag variant="quiet">{tr('同步中')}</Tag>;
  const at = t.last_run_at ? relativeTime(t.last_run_at) : EMPTY;
  if (t.status === 'success')
    return (
      <span className={styles.result}>
        <Tag>{tr('成功')}</Tag>
        <span className={styles.meta}>{at}</span>
      </span>
    );
  return (
    <span className={styles.result}>
      <button
        type="button"
        className={styles.failTag}
        onClick={onFailure}
        aria-label={tr('查看 {username} 的失败原因', { username: t.name })}
      >
        <Tag variant="danger">{tr('失败')}</Tag>
      </button>
      <span className={styles.meta}>{at}</span>
    </span>
  );
}

/** Why the last run failed: the platform's answer, or the keys left out. */
function FailureDialog({
  target: t,
  onOpenChange,
}: {
  target?: SyncTarget;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog
      open={t !== undefined}
      onOpenChange={onOpenChange}
      title={t ? tr('同步失败：{name}', { name: t.name }) : ''}
      width={520}
      actions={
        <Button variant="primary" size="lg" onClick={() => onOpenChange(false)}>
          {tr('关闭')}
        </Button>
      }
    >
      {t && (
        <dl className={styles.fixed}>
          <dt>{tr('原因')}</dt>
          <dd>{messageFor(t.error_code ?? 'internal')}</dd>
          {t.error && (
            <>
              <dt>{tr('平台返回')}</dt>
              <dd className={styles.answer}>{t.error}</dd>
            </>
          )}
          <dt>{tr('时间')}</dt>
          <dd>{t.last_run_at ? dateTime(t.last_run_at) : EMPTY}</dd>
          {t.next_run_at && (
            <>
              <dt>{tr('下一次重试')}</dt>
              <dd>{dateTime(t.next_run_at)}</dd>
            </>
          )}
        </dl>
      )}
      {t && t.skipped.length > 0 && (
        <div className={layout.scroll}>
          <table className={clsx(layout.table, layout.dense, styles.skipped)}>
            <caption className="sr-only">{tr('未推送的键')}</caption>
            <thead>
              <tr>
                <th scope="col">{tr('未推送的键')}</th>
                <th scope="col">{tr('原因')}</th>
              </tr>
            </thead>
            <tbody>
              {t.skipped.map((s) => (
                <tr key={`${s.folder}/${s.key}`}>
                  <th scope="row" className={styles.mono}>
                    {s.folder === '/' ? s.key : `${s.folder}/${s.key}`}
                  </th>
                  <td>{skipReason(s.reason)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Dialog>
  );
}
