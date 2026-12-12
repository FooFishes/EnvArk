import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { format } from 'date-fns';
import { CornerDownRight } from 'lucide-react';
import { useState } from 'react';
import { ApiError } from '@/api/client';
import { getSecretOptions, rollbackSecretMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { EnvironmentSummary, Secret, Version } from '@/api/gen/types.gen';
import { invalidateApprovals } from '@/features/approvals/access';
import { errorMessage, messageFor } from '@/lib/errors';
import { dateTime, EMPTY, keyPath } from '@/lib/format';
import { Button, ConfirmDialog, Dialog, EnvChip, Field, layout, Textarea, useToast } from '@/ui';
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
      title={`删除密钥 ${secret?.key ?? ''}？`}
      description={n > 0 ? `保存后删除，关联的 ${n} 处跨项目引用将失效。` : '保存后删除。'}
      confirmLabel="删除密钥"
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
      title={`把 ${secret?.key ?? ''} 转为本地值？`}
      description={
        ref && (
          <>
            {secret.key} 保存{' '}
            <span className={styles.inlineMono}>{`${ref.project}/${ref.environment}/${ref.key}`}</span>{' '}
            当前的值，之后不再跟随来源变化。
          </>
        )
      }
      confirmLabel="转为本地值"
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
      title={`把 ${secret?.key ?? ''} 回滚到 v${version?.version ?? ''}？`}
      description={
        version &&
        secret &&
        (review ? (
          <>已开启审批保护，值经批准后恢复为 v{version.version} 的内容。</>
        ) : (
          <>
            值恢复为 v{version.version}（{format(new Date(version.at), 'M 月 d 日')}
            <span className={layout.by}>{version.by}</span>）的内容，回滚本身生成新版本 v{secret.version + 1}
            。
          </>
        ))
      }
      confirmLabel={review ? '提交审批' : '回滚'}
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
                toast(`已提交审批 #${out.approval.number}`);
                void invalidateApprovals(qc, org);
              } else toast(`已回滚到 v${version.version}`);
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
        <Field label="变更说明">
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
      title="版本历史"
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
          关闭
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
              <th scope="col">版本</th>
              <th scope="col">时间</th>
              <th scope="col">改动</th>
              <th scope="col">值</th>
              <th scope="col">
                <span className="sr-only">操作</span>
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
                    <span className={layout.muted}>当前</span>
                  ) : (
                    secret?.can.rollback &&
                    !staged &&
                    v.op !== 'delete' && (
                      <Button size="sm" variant="secondary" onClick={() => onRollback(v)}>
                        回滚到此版本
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
  if (!secret.can.read) return <span className={layout.muted}>无权查看</span>;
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
        aria-label={`${r.shown ? '隐藏' : '显示'} v${v.version} 的值`}
        pending={r.busy === 'show'}
        onClick={() => (r.shown ? r.hide() : void r.show())}
      >
        {r.shown ? '隐藏' : '显示'}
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
