import { type QueryKey, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { useState } from 'react';
import {
  previewEnvironmentRollbackOptions,
  rollbackEnvironmentMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { invalidateApprovals } from '@/features/approvals/access';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { keyPath } from '@/lib/format';
import { Button, CancelButton, Dialog, Field, layout, Textarea, useToast } from '@/ui';
import { pointInTime, rollbackChangeLabels } from './format';
import r from './RollbackDialog.module.css';

/** Whether a cached query shows data that an environment rollback can change. */
function affected(queryKey: QueryKey, project: string): boolean {
  const k = queryKey[0] as { _id?: string; path?: { project?: string } } | undefined;
  return k?.path?.project === project || k?._id === 'getSecret' || k?._id === 'listProjects';
}

interface RollbackDialogProps {
  org: string;
  project: string;
  env: string;
  /** The point in time to restore; kept after closing so the title stays during the exit. */
  at: string | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The environment is protected: the rollback is submitted for approval with a note. */
  review?: boolean;
}

/** Lists the keys a rollback to a point in time would change, then applies it. */
export function RollbackDialog({ org, project, env, at, open, onOpenChange, review }: RollbackDialogProps) {
  const path = { org, project, env };
  const qc = useQueryClient();
  const toast = useToast();
  const preview = useQuery({
    ...previewEnvironmentRollbackOptions({ path, query: { at: at ?? '' } }),
    enabled: open && at !== null,
    staleTime: 0,
  });
  const rollback = useMutation({
    ...rollbackEnvironmentMutation(),
    onSuccess: async (res) => {
      onOpenChange(false);
      setNote('');
      if (res.approval) {
        toast(tr('已提交审批 #{number}', { number: res.approval.number }));
        await invalidateApprovals(qc, org);
        return;
      }
      toast(res.changed > 0 ? tr('已回滚 {changed} 项', { changed: res.changed }) : tr('没有需要回滚的键'));
      await qc.invalidateQueries({ predicate: (q) => affected(q.queryKey, project) });
    },
  });
  const [note, setNote] = useState('');

  const close = (o: boolean) => {
    if (!o) rollback.reset();
    onOpenChange(o);
  };
  const changes = preview.isFetching ? undefined : preview.data?.changes;

  return (
    <Dialog
      open={open}
      onOpenChange={close}
      width={480}
      title={at ? tr('把 {env} 回滚到 {at}？', { env, at: pointInTime(at) }) : ''}
      onSubmit={() => {
        if (at && changes?.length && !rollback.isPending && (!review || note.trim()))
          rollback.mutate({ path, body: { at, note: review ? note.trim() : undefined } });
      }}
      actions={
        <>
          <CancelButton onClick={() => close(false)} />
          <Button
            type="submit"
            variant="primary"
            size="lg"
            disabled={!changes?.length || (review && !note.trim())}
            pending={preview.isFetching || rollback.isPending}
          >
            {review ? tr('提交审批') : tr('回滚')}
          </Button>
        </>
      }
    >
      {preview.isError && !preview.isFetching ? (
        <p className={layout.errorText}>{errorMessage(preview.error)}</p>
      ) : changes?.length === 0 ? (
        <p className={r.text}>{tr('当前内容与该时间点相同，没有需要回滚的键。')}</p>
      ) : changes ? (
        <>
          <p className={r.text}>
            {review
              ? tr('{env} 已开启审批保护，以下 {count} 项经批准后恢复为该时间点的内容。', {
                  env,
                  count: changes.length,
                })
              : tr('以下 {count} 项将恢复为该时间点的内容，回滚本身也生成新版本。', {
                  count: changes.length,
                })}
          </p>
          <div className={layout.scroll}>
            <table className={clsx(layout.table, layout.dense, r.table)}>
              <colgroup>
                <col className={r.colKey} />
                <col />
              </colgroup>
              <thead>
                <tr>
                  <th scope="col">{tr('键名')}</th>
                  <th scope="col">{tr('改动')}</th>
                </tr>
              </thead>
              <tbody>
                {changes.map((c) => (
                  <tr key={c.secret_id ?? `folder:${c.folder}`}>
                    <th scope="row" title={c.key ? keyPath(c.folder, c.key) : c.folder}>
                      {c.key ? keyPath(c.folder, c.key) : c.folder}
                    </th>
                    <td>{rollbackChangeLabels[c.change]}</td>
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
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                />
              )}
            </Field>
          )}
        </>
      ) : null}
      {rollback.isError && <p className={layout.errorText}>{errorMessage(rollback.error)}</p>}
    </Dialog>
  );
}
