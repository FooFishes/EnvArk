import { useMutation } from '@tanstack/react-query';
import { useState } from 'react';
import { createFolderMutation, deleteFolderMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { EnvironmentSummary, Folder } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { EMPTY } from '@/lib/format';
import {
  Button,
  CancelButton,
  ConfirmDialog,
  Dialog,
  EnvChip,
  Field,
  fieldStyles,
  Input,
  layout,
} from '@/ui';
import styles from './dialogs.module.css';
import { namePattern } from './EnvDialogs';
import { Select } from './Select';

const inside = (path: string, parent: string) => path === parent || path.startsWith(`${parent}/`);

interface NewFolderDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  org: string;
  project: string;
  env: EnvironmentSummary;
  folders: Folder[];
  defaultParent: string;
  onCreated: (path: string) => void;
}

/** Creates a folder under a folder the member can write to. */
export function NewFolderDialog(props: NewFolderDialogProps) {
  // Mounted only while open, so that the parent starts at the current folder.
  return props.open ? <NewFolderBody {...props} /> : null;
}

function NewFolderBody({
  open,
  onOpenChange,
  org,
  project,
  env,
  folders,
  defaultParent,
  onCreated,
}: NewFolderDialogProps) {
  const parents = folders.filter((f) => f.can.write).sort((a, b) => a.path.localeCompare(b.path));
  const [parent, setParent] = useState(
    parents.find((f) => f.path === defaultParent)?.path ?? parents[0]?.path ?? '/',
  );
  const [name, setName] = useState('');
  const [touched, setTouched] = useState(false);
  const create = useMutation(createFolderMutation());

  const full = `${parent === '/' ? '' : parent}/${name}`;
  const nameError =
    (touched && !name ? tr('名称为空') : undefined) ??
    (name && !namePattern.test(name) ? messageFor('invalid_name') : undefined) ??
    (name && folders.some((f) => f.path === full) ? messageFor('name_taken') : undefined) ??
    fieldMessage(create.error, 'body.name');
  const formError =
    create.error && !fieldMessage(create.error, 'body.name') ? errorMessage(create.error) : undefined;

  const submit = () => {
    setTouched(true);
    if (!name || nameError) return;
    create.mutate(
      { path: { org, project, env: env.name }, body: { parent, name } },
      {
        onSuccess: (folder) => {
          onOpenChange(false);
          onCreated(folder.path);
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('新建文件夹')}
      meta={<EnvChip name={env.name} color={env.color} protectedEnv={env.protected} pill />}
      width={460}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            {tr('新建')}
          </Button>
        </>
      }
    >
      {formError && <p className={layout.errorText}>{formError}</p>}
      <div className={fieldStyles.field}>
        <span className={fieldStyles.label} id="folder-parent-label">
          {tr('父文件夹')}
        </span>
        <Select
          mono
          className={styles.parentSelect}
          aria-labelledby="folder-parent-label"
          value={parent}
          options={parents.map((f) => ({ value: f.path, label: f.path }))}
          onChange={setParent}
        />
      </div>
      <Field label={tr('名称')} hint={tr('仅限小写字母、数字与连字符（-）')} error={nameError}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoFocus
            autoComplete="off"
            value={name}
            invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => setName(e.target.value.trim())}
          />
        )}
      </Field>
      <div className={styles.preview}>
        <span>{tr('完整路径')}</span>
        <span className={styles.previewPath}>{name ? full : EMPTY}</span>
      </div>
    </Dialog>
  );
}

interface DeleteFolderDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  org: string;
  project: string;
  env: string;
  path: string;
  folders: Folder[];
  guard: (reason: string, action: () => Promise<void>) => Promise<boolean>;
  onDeleted: (path: string) => void;
}

/** Deletes a folder with its subfolders and keys after its path is typed. */
export function DeleteFolderDialog({
  open,
  onOpenChange,
  org,
  project,
  env,
  path,
  folders,
  guard,
  onDeleted,
}: DeleteFolderDialogProps) {
  const del = useMutation(deleteFolderMutation());
  const [error, setError] = useState<string>();
  const within = folders.filter((f) => inside(f.path, path));
  const subfolders = within.length - 1;
  const keys = within.reduce((n, f) => n + f.key_count, 0);
  const parts = [
    subfolders > 0 ? tr('{subfolders} 个子文件夹', { subfolders }) : '',
    keys > 0 ? tr('{keys} 个密钥', { keys }) : '',
  ].filter(Boolean);
  const description = parts.length
    ? tr('将同时删除其中的 {parts}，删除后不可恢复。', { parts: parts.join(tr('、')) })
    : tr('删除后不可恢复。');

  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) setError(undefined);
        onOpenChange(o);
      }}
      title={tr('删除文件夹 {path}？', { path })}
      description={description}
      confirmLabel={tr('删除文件夹')}
      danger
      confirmName={path}
      pending={del.isPending}
      error={error}
      onConfirm={async () => {
        setError(undefined);
        try {
          const done = await guard(tr('删除文件夹 {path}', { path }), async () => {
            await del.mutateAsync({ path: { org, project, env }, query: { path } });
            onDeleted(path);
          });
          if (!done) onOpenChange(false);
        } catch (err) {
          setError(errorMessage(err));
        }
      }}
    />
  );
}

export { inside as isInsideFolder };
