import { AlertDialog } from '@base-ui/react/alert-dialog';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { useEffect, useState } from 'react';
import {
  deleteProjectMutation,
  getProjectQueryKey,
  listProjectsQueryKey,
  updateProjectMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Project } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { dialogPopup } from '@/lib/motion';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, ConfirmDialog, Dialog, Field, Input, layout, useToast } from '@/ui';
import dialogStyles from '@/ui/Dialog.module.css';

interface DeleteProjectDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  org: string;
  project: Project;
  /** Runs the deletion, asking for the password again when the server requires it. */
  guard: (reason: string, action: () => Promise<void>) => Promise<boolean>;
  onDeleted: () => void;
}

/** 删除项目 NAME？ with the name typed to confirm. */
export function DeleteProjectDialog({
  open,
  onOpenChange,
  org,
  project,
  guard,
  onDeleted,
}: DeleteProjectDialogProps) {
  const del = useMutation(deleteProjectMutation());
  const [error, setError] = useState<string>();
  const envs = project.environments.length;
  const keys = project.environments.reduce((n, e) => n + e.key_count, 0);
  const parts = [envs ? tr('{envs} 个环境', { envs }) : '', keys ? tr('{keys} 个密钥', { keys }) : ''].filter(
    Boolean,
  );
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) setError(undefined);
        onOpenChange(o);
      }}
      title={tr('删除项目 {name}？', { name: project.name })}
      description={
        parts.length
          ? tr('将同时删除 {parts}，删除后不可恢复。', { parts: parts.join(tr('、')) })
          : tr('删除后不可恢复。')
      }
      confirmLabel={tr('删除项目')}
      danger
      confirmName={project.name}
      pending={del.isPending}
      error={error}
      onConfirm={async () => {
        setError(undefined);
        try {
          const done = await guard(tr('删除项目 {name}', { name: project.name }), async () => {
            await del.mutateAsync({ path: { org, project: project.name } });
            onDeleted();
          });
          if (!done) onOpenChange(false);
        } catch (err) {
          setError(errorMessage(err));
        }
      }}
    />
  );
}

interface LeaveDialogProps {
  open: boolean;
  count: number;
  env: string;
  onStay: () => void;
  onLeave: () => void;
}

/** Asked before leaving the environment with unsaved changes. */
export function LeaveDialog({ open, count, env, onStay, onLeave }: LeaveDialogProps) {
  return (
    <AlertDialog.Root
      open={open}
      onOpenChange={(o) => {
        if (!o) onStay();
      }}
    >
      <AlertDialog.Portal>
        <AlertDialog.Backdrop className={dialogStyles.backdrop} />
        <AlertDialog.Popup ref={dialogPopup} className={clsx(dialogStyles.popup, dialogStyles.confirm)}>
          <div className={dialogStyles.content}>
            <div className={dialogStyles.confirmBody}>
              <AlertDialog.Title className={dialogStyles.title}>
                {tr('放弃 {count} 项未保存的改动？', { count })}
              </AlertDialog.Title>
              <AlertDialog.Description className={dialogStyles.confirmText}>
                {tr('离开后，{env} 中的这 {count} 项改动不会保留。', { env, count })}
              </AlertDialog.Description>
            </div>
            <div className={dialogStyles.confirmFoot}>
              <Button variant="secondary" size="lg" onClick={onStay}>
                {tr('继续编辑')}
              </Button>
              <Button variant="danger" size="lg" onClick={onLeave}>
                {tr('放弃改动')}
              </Button>
            </div>
          </div>
        </AlertDialog.Popup>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}

const TITLE_MAX = 64;
const DESCRIPTION_MAX = 500;

/** 修改名称与说明: what the project is called, and the one line under it. Its identifier stays. */
export function EditProjectDialog({
  open,
  onOpenChange,
  org,
  project,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  org: string;
  project: Project;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, {
    title: project.display_name,
    description: project.description,
    version: project.version,
  });
  const version = loaded.version;
  const [title, setTitle] = useState(loaded.title);
  const [value, setValue] = useState(loaded.description);
  const update = useMutation(updateProjectMutation());
  const { reset } = update;
  useEffect(() => {
    if (!open) return;
    setTitle(loaded.title);
    setValue(loaded.description);
    reset();
  }, [open, loaded, reset]);
  const titleError =
    title.trim().length > TITLE_MAX
      ? tr('项目名称最多 {max} 个字符', { max: TITLE_MAX })
      : fieldMessage(update.error, 'body.display_name');
  const tooLong = value.trim().length > DESCRIPTION_MAX;
  const fieldError = tooLong
    ? tr('说明最多 {max} 个字符', { max: DESCRIPTION_MAX })
    : fieldMessage(update.error, 'body.description');
  const formError = update.isError && !fieldError && !titleError ? errorMessage(update.error) : undefined;
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('修改名称与说明')}
      meta={<span className={layout.mono}>{project.name}</span>}
      width={480}
      onSubmit={() => {
        if (tooLong || title.trim().length > TITLE_MAX) return;
        update.mutate(
          {
            path: { org, project: project.name },
            body: { display_name: title.trim(), description: value.trim(), version },
          },
          {
            onSuccess: () => {
              void qc.invalidateQueries({
                queryKey: getProjectQueryKey({ path: { org, project: project.name } }),
              });
              void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
              toast(tr('已保存'));
              onOpenChange(false);
            },
          },
        );
      }}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" pending={update.isPending}>
            {tr('保存')}
          </Button>
        </>
      }
    >
      {formError && (
        <p role="alert" className={layout.errorText}>
          {formError}
        </p>
      )}
      <Field label={tr('项目名称')} error={titleError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            autoFocus
            autoComplete="off"
            aria-describedby={describedBy}
            invalid={invalid}
            // Empty, the project is shown by its identifier.
            placeholder={project.name}
            value={title}
            onChange={(e) => setTitle(e.target.value)}
          />
        )}
      </Field>
      <Field label={tr('说明')} error={fieldError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            autoComplete="off"
            aria-describedby={describedBy}
            invalid={invalid}
            value={value}
            onChange={(e) => setValue(e.target.value)}
          />
        )}
      </Field>
    </Dialog>
  );
}
