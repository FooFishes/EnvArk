import { AlertDialog } from '@base-ui/react/alert-dialog';
import { useMutation } from '@tanstack/react-query';
import clsx from 'clsx';
import { useState } from 'react';
import { deleteProjectMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { Project } from '@/api/gen/types.gen';
import { errorMessage } from '@/lib/errors';
import { dialogPopup } from '@/lib/motion';
import { Button, ConfirmDialog } from '@/ui';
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
  const parts = [envs ? `${envs} 个环境` : '', keys ? `${keys} 个密钥` : ''].filter(Boolean);
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) setError(undefined);
        onOpenChange(o);
      }}
      title={`删除项目 ${project.name}？`}
      description={parts.length ? `将同时删除 ${parts.join('、')}，删除后不可恢复。` : '删除后不可恢复。'}
      confirmLabel="删除项目"
      danger
      confirmName={project.name}
      pending={del.isPending}
      error={error}
      onConfirm={async () => {
        setError(undefined);
        try {
          const done = await guard(`删除项目 ${project.name}`, async () => {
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
          <div className={dialogStyles.confirmBody}>
            <AlertDialog.Title className={dialogStyles.title}>
              放弃 {count} 项未保存的改动？
            </AlertDialog.Title>
            <AlertDialog.Description className={dialogStyles.confirmText}>
              离开后，{env} 中的这 {count} 项改动不会保留。
            </AlertDialog.Description>
          </div>
          <div className={dialogStyles.confirmFoot}>
            <Button variant="secondary" size="lg" onClick={onStay}>
              继续编辑
            </Button>
            <Button variant="danger" size="lg" onClick={onLeave}>
              放弃改动
            </Button>
          </div>
        </AlertDialog.Popup>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}
