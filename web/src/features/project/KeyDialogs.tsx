import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { format } from 'date-fns';
import { CornerDownRight } from 'lucide-react';
import { useState } from 'react';
import { ApiError } from '@/api/client';
import { getSecretOptions, rollbackSecretMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { EnvironmentSummary, Secret, Version } from '@/api/gen/types.gen';
import { invalidateApprovals } from '@/features/approvals/access';
import { tr, trNode } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { actorName, dateTime, EMPTY, keyPath } from '@/lib/format';
import { BlurText, Button, ConfirmDialog, Dialog, EnvChip, Field, layout, Textarea, useToast } from '@/ui';
import { Dots, Stamp } from './bits';
import styles from './dialogs.module.css';
import { opLabel } from './Inspector';
import { useReveal } from './SecretValue';

/** 删除密钥 KEY？ The deletion waits in the table as 待删除 until saved. */
export function KeyDeleteConfirm({
  secret,
  onOpenChange,
  onConfirm,
}: {
  secret: Secret | null;
  onOpenChange: (open: boolean) => void;
  onConfirm: (secret: Secret) => void;
}) {
  const n = secret?.referrer_count ?? 0;
  return (
    <ConfirmDialog
      open={secret !== null}
      onOpenChange={onOpenChange}
      title={tr('删除密钥 {key}？', { key: secret?.key ?? '' })}
      description={n > 0 ? tr('保存后删除，关联的 {n} 处跨项目引用将失效。', { n }) : tr('保存后删除。')}
      confirmLabel={tr('删除密钥')}
      danger
      onConfirm={() => {
        if (secret) onConfirm(secret);
        onOpenChange(false);
      }}
    />
  );
}

/** 把 KEY 转为本地值？ Waits in the table as 已修改 until saved. */
export function LocalizeConfirm({
  secret,
  onOpenChange,
  onConfirm,
}: {
  secret: Secret | null;
  onOpenChange: (open: boolean) => void;
  onConfirm: (secret: Secret) => void;
}) {
  const ref = secret?.ref;
  return (
    <ConfirmDialog
      open={secret !== null}
      onOpenChange={onOpenChange}
      title={tr('把 {key} 转为本地值？', { key: secret?.key ?? '' })}
      description={
        ref && (
          <>
            {trNode('{key} 保存 {source} 当前的值，之后不再跟随来源变化。', {
              key: secret.key,
              source: (
                <span className={styles.inlineMono}>{`${ref.project}/${ref.environment}/${ref.key}`}</span>
              ),
            })}
          </>
        )
      }
      confirmLabel={tr('转为本地值')}
      onConfirm={() => {
        if (secret) onConfirm(secret);
        onOpenChange(false);
      }}
    />
  );
}

interface RollbackConfirmProps {
  org: string;
  secret: Secret | null;
  version: Version | null;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
  /** The environment is protected: the rollback is submitted for approval with a note. */
  review?: boolean;
}

/**
 * 把 KEY 回滚到 v5？ Takes effect at once and creates a new version; in a
 * protected environment it becomes a request for approval.
 */
export function RollbackConfirm({
  org,
  secret,
  version,
  onOpenChange,
  onDone,
  review,
}: RollbackConfirmProps) {
  const toast = useToast();
  const qc = useQueryClient();
  const rollback = useMutation(rollbackSecretMutation());
  const [error, setError] = useState<string>();
  const [note, setNote] = useState('');
  const open = secret !== null && version !== null;
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) {
          setError(undefined);
          setNote('');
        }
        onOpenChange(o);
      }}
      title={tr('把 {key} 回滚到 v{version}？', { key: secret?.key ?? '', version: version?.version ?? '' })}
      description={
        version &&
        secret &&
        (review ? (
          <>{tr('已开启审批保护，值经批准后恢复为 v{version} 的内容。', { version: version.version })}</>
        ) : (
          <>
            {trNode('值恢复为 v{version}（{date}{by}）的内容，回滚本身生成新版本 v{next}。', {
              version: version.version,
              date: format(new Date(version.at), tr('M 月 d 日')),
              by: <span className={layout.by}>{actorName(version.by)}</span>,
              next: secret.version + 1,
            })}
          </>
        ))
      }
      confirmLabel={review ? tr('提交审批') : tr('回滚')}
      confirmDisabled={review && !note.trim()}
      pending={rollback.isPending}
      error={error}
      onConfirm={() => {
        if (!secret || !version) return;
        setError(undefined);
        rollback.mutate(
          {
            path: { org, secret: secret.id },
            body: {
              version: version.version,
              expected_version: secret.version,
              note: review ? note.trim() : undefined,
            },
          },
          {
            onSuccess: (out) => {
              if (out.approval) {
                toast(tr('已提交审批 #{number}', { number: out.approval.number }));
                void invalidateApprovals(qc, org);
              } else toast(tr('已回滚到 v{version}', { version: version.version }));
              setNote('');
              onOpenChange(false);
              onDone();
            },
            onError: (err) =>
              setError(
                err instanceof ApiError && err.code === 'stale' ? messageFor('stale') : errorMessage(err),
              ),
          },
        );
      }}
    >
      {review && (
        <Field label={tr('变更说明')}>
          {(f) => (
            <Textarea
              id={f.id}
              aria-describedby={f.describedBy}
              rows={2}
              maxLength={500}
              value={note}
              onChange={(e) => setNote(e.target.value)}
            />
          )}
        </Field>
      )}
    </ConfirmDialog>
  );
}

interface KeyHistoryDialogProps {
  org: string;
  env: EnvironmentSummary;
  secret: Secret | null;
  /** The key has unsaved changes; rolling back would conflict with them. */
  staged: boolean;
  onOpenChange: (open: boolean) => void;
  onRollback: (version: Version) => void;
}

/** Every version of one key, with its time, author and change. */
export function KeyHistoryDialog({
  org,
  env,
  secret,
  staged,
  onOpenChange,
  onRollback,
}: KeyHistoryDialogProps) {
  const { data } = useQuery({
    ...getSecretOptions({ path: { org, secret: secret?.id ?? '' } }),
    enabled: secret !== null,
  });
  const versions = data?.versions ?? [];
  return (
    <Dialog
      open={secret !== null}
      onOpenChange={onOpenChange}
      title={tr('版本历史')}
      meta={
        secret && (
          <>
            <EnvChip name={env.name} color={env.color} protectedEnv={env.protected} pill />
            <span>{keyPath(secret.folder, secret.key)}</span>
          </>
        )
      }
      width={760}
      actions={
        <Button variant="secondary" size="lg" onClick={() => onOpenChange(false)}>
          {tr('关闭')}
        </Button>
      }
    >
      <div className={styles.listBox}>
        <table className={clsx(layout.table, layout.dense)}>
          <colgroup>
            <col className={styles.cVersion} />
            <col className={styles.cWhen} />
            <col className={styles.cOp} />
            <col className={styles.cHistValue} />
            <col className={styles.cAction} />
          </colgroup>
          <thead>
            <tr>
              <th scope="col">{tr('版本')}</th>
              <th scope="col">{tr('时间')}</th>
              <th scope="col">{tr('改动')}</th>
              <th scope="col">{tr('值')}</th>
              <th scope="col">
                <span className="sr-only">{tr('操作')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {versions.map((v, i) => (
              <tr key={v.version}>
                <th scope="row" className={styles.vCell}>
                  v{v.version}
                </th>
                <td>
                  <Stamp time={dateTime(v.at)} by={v.by} />
                </td>
                <td>{opLabel(v, versions[i + 1])}</td>
                <td>{secret && <HistoryValue org={org} secret={secret} version={v} />}</td>
                <td className={styles.actionCell}>
                  {i === 0 ? (
                    <span className={layout.muted}>{tr('当前')}</span>
                  ) : (
                    secret?.can.rollback &&
                    v.op !== 'delete' && (
                      <Button size="sm" variant="secondary" disabled={staged} onClick={() => onRollback(v)}>
                        {tr('回滚到此版本')}
                      </Button>
                    )
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Dialog>
  );
}

function HistoryValue({ org, secret, version: v }: { org: string; secret: Secret; version: Version }) {
  const r = useReveal(org, secret.id, v.version);
  if (v.op === 'delete') return <span className={layout.muted}>{EMPTY}</span>;
  if (v.ref_label) {
    const [project, env, key] = v.ref_label.split('.');
    return (
      <span className={styles.histRef}>
        <CornerDownRight size={13} strokeWidth={2.2} aria-hidden />
        {`${project}/${env}/${key}`}
      </span>
    );
  }
  if (v.value_type === 'file') return <span className={styles.histText}>{v.file_name ?? EMPTY}</span>;
  if (!secret.can.read) return <span className={layout.muted}>{tr('无权查看')}</span>;
  return (
    <div className={styles.histValue}>
      {r.shown ? (
        <span className={styles.histText} title={r.shown.value ?? ''}>
          {r.shown.value || EMPTY}
        </span>
      ) : (
        <Dots className={styles.histText} />
      )}
      <Button
        size="sm"
        aria-label={
          r.shown
            ? tr('隐藏 v{version} 的值', { version: v.version })
            : tr('显示 v{version} 的值', { version: v.version })
        }
        pending={r.busy === 'show'}
        onClick={() => (r.shown ? r.hide() : void r.show())}
      >
        <BlurText>{r.shown ? tr('隐藏') : tr('显示')}</BlurText>
      </Button>
      {r.error && <span className={layout.errorText}>{r.error}</span>}
    </div>
  );
}

/** Refreshes the key lists and details after a change on the server. */
export function useRefreshKeys() {
  const qc = useQueryClient();
  return () =>
    qc.invalidateQueries({
      predicate: (q) => {
        const id = (q.queryKey[0] as { _id?: string } | undefined)?._id;
        return (
          id === 'getEnvironment' ||
          id === 'getProject' ||
          id === 'getSecret' ||
          id === 'listProjects' ||
          id === 'getEnvironmentHistory' ||
          id === 'compareEnvironments'
        );
      },
    });
}
