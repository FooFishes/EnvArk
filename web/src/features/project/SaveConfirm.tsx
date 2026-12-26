import { useQueries } from '@tanstack/react-query';
import clsx from 'clsx';
import type { ReactNode } from 'react';
import { getSecretOptions } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { ConfirmDialog, Field, layout, Textarea } from '@/ui';
import { type Op, OpTag, RefLink } from './bits';
import styles from './dialogs.module.css';

export interface SaveItem {
  id: string;
  /** Full path of the key: /payment/STRIPE_KEY. */
  path: string;
  key: string;
  op: Op;
  /** Existing keys that other keys reference. */
  secretId?: string;
  referrers: number;
}

interface SaveConfirmProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  org: string;
  env: string;
  items: SaveItem[];
  pending: boolean;
  error?: ReactNode;
  onConfirm: () => void;
  /** The environment is protected: the changes are submitted with a note. */
  review?: { note: string; onNoteChange: (note: string) => void };
}

/** Lists the key paths and change types (never values) before saving. */
export function SaveConfirm({
  open,
  onOpenChange,
  org,
  env,
  items,
  pending,
  error,
  onConfirm,
  review,
}: SaveConfirmProps) {
  const referenced = items.filter((i) => i.secretId && i.referrers > 0 && i.op !== 'create');
  const details = useQueries({
    queries: referenced.map((i) => ({
      ...getSecretOptions({ path: { org, secret: i.secretId ?? '' } }),
      enabled: open,
    })),
  });
  const n = items.length;
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={
        review ? tr('提交 {env} 的 {n} 项改动？', { env, n }) : tr('保存 {env} 的 {n} 项改动？', { env, n })
      }
      description={
        review
          ? tr('{env} 已开启审批保护，{n} 项改动经批准后同时生效。', { env, n })
          : tr('确认后 {n} 项改动同时生效，每条密钥各生成一个新版本。', { n })
      }
      confirmLabel={review ? tr('提交审批') : tr('确认')}
      confirmDisabled={review !== undefined && review.note.trim() === ''}
      pending={pending}
      error={error}
      onConfirm={onConfirm}
    >
      <div className={styles.listBox}>
        <table className={clsx(layout.table, layout.dense, styles.changeTable)}>
          <colgroup>
            <col className={styles.cPath} />
            <col />
          </colgroup>
          <thead>
            <tr>
              <th scope="col">{tr('键名')}</th>
              <th scope="col">{tr('改动')}</th>
            </tr>
          </thead>
          <tbody>
            {items.map((i) => (
              <tr key={i.id}>
                <th scope="row" className={styles.pathCell} title={i.path}>
                  {i.path}
                </th>
                <td>
                  <OpTag op={i.op} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {review && (
        <Field label={tr('变更说明')}>
          {(f) => (
            <Textarea
              id={f.id}
              aria-describedby={f.describedBy}
              rows={2}
              maxLength={500}
              value={review.note}
              onChange={(e) => review.onNoteChange(e.target.value)}
            />
          )}
        </Field>
      )}
      {referenced.length > 0 && (
        <div className={styles.affected}>
          <span className={layout.sectionLabel}>{tr('受影响的项目')}</span>
          {referenced.map((i, idx) => {
            const refs = details[idx]?.data?.referrers;
            const projects = new Set(refs?.map((r) => r.project)).size;
            return (
              <div key={i.id} className={styles.affectedItem}>
                <span className={styles.affectedText}>
                  {refs
                    ? tr('{key} 被 {projects} 个项目引用', { key: i.key, projects })
                    : tr('{key} 被 {referrers} 处引用', { key: i.key, referrers: i.referrers })}
                </span>
                {refs?.map((r) => (
                  <RefLink
                    key={r.secret_id}
                    org={org}
                    project={r.project}
                    environment={r.environment}
                    folder={r.folder}
                    keyName={r.key}
                    secretId={r.secret_id}
                  />
                ))}
              </div>
            );
          })}
        </div>
      )}
    </ConfirmDialog>
  );
}
