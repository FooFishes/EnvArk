import { type QueryKey, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import {
  previewEnvironmentRollbackOptions,
  rollbackEnvironmentMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { errorMessage } from '@/lib/errors';
import { keyPath } from '@/lib/format';
import { Button, CancelButton, Dialog, layout, useToast } from '@/ui';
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
}

/** Lists the keys a rollback to a point in time would change, then applies it. */
export function RollbackDialog({ org, project, env, at, open, onOpenChange }: RollbackDialogProps) {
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
      toast(res.changed > 0 ? `已回滚 ${res.changed} 项` : '没有需要回滚的键');
      onOpenChange(false);
      await qc.invalidateQueries({ predicate: (q) => affected(q.queryKey, project) });
    },
  });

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
      title={at ? `把 ${env} 回滚到 ${pointInTime(at)}？` : ''}
      onSubmit={() => {
        if (at && changes?.length && !rollback.isPending) rollback.mutate({ path, body: { at } });
      }}
      actions={
        <>
          <CancelButton onClick={() => close(false)} />
          <Button
            type="submit"
            variant="primary"
            size="lg"
            disabled={!changes?.length}
            pending={preview.isFetching || rollback.isPending}
          >
            回滚
          </Button>
        </>
      }
    >
      {preview.isError && !preview.isFetching ? (
        <p className={layout.errorText}>{errorMessage(preview.error)}</p>
      ) : changes?.length === 0 ? (
        <p className={r.text}>当前内容与该时间点相同，没有需要回滚的键。</p>
      ) : changes ? (
        <>
          <p className={r.text}>以下 {changes.length} 项将恢复为该时间点的内容，回滚本身也生成新版本。</p>
          <table className={clsx(layout.table, layout.dense, r.table)}>
            <colgroup>
              <col className={r.colKey} />
              <col />
            </colgroup>
            <thead>
              <tr>
                <th scope="col">键名</th>
                <th scope="col">改动</th>
              </tr>
            </thead>
            <tbody>
              {changes.map((c) => (
                <tr key={c.secret_id}>
                  <th scope="row" title={keyPath(c.folder, c.key)}>
                    {keyPath(c.folder, c.key)}
                  </th>
                  <td>{rollbackChangeLabels[c.change]}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      ) : null}
      {rollback.isError && <p className={layout.errorText}>{errorMessage(rollback.error)}</p>}
    </Dialog>
  );
}
