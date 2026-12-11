import { useMutation, useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import {
  createEnvironmentMutation,
  deleteEnvironmentMutation,
  getEnvironmentOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { EnvironmentSummary, EnvironmentViewBody, Project } from '@/api/gen/types.gen';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import {
  Button,
  CancelButton,
  Checkbox,
  ConfirmDialog,
  Dialog,
  defaultEnvColor,
  EnvChip,
  type EnvColor,
  EnvRadio,
  envColors,
  Field,
  fieldStyles,
  Input,
  layout,
} from '@/ui';
import styles from './dialogs.module.css';

export const namePattern = /^[a-z0-9][a-z0-9-]{0,62}$/;
const NAME_HINT = '仅限小写字母、数字与连字符（-）';

interface NewEnvDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  org: string;
  project: Project;
  onCreated: (env: EnvironmentSummary) => void;
}

/** Creates an environment, optionally with the folders and key names of another one. */
export function NewEnvDialog({ open, onOpenChange, org, project, onCreated }: NewEnvDialogProps) {
  const [name, setName] = useState('');
  const [color, setColor] = useState<EnvColor | null>(null);
  const [copy, setCopy] = useState(false);
  const [copyFrom, setCopyFrom] = useState(project.environments[0]?.name ?? '');
  const [touched, setTouched] = useState(false);
  const create = useMutation(createEnvironmentMutation());
  const { data: src } = useQuery({
    ...getEnvironmentOptions({ path: { org, project: project.name, env: copyFrom } }),
    enabled: open && copy && Boolean(copyFrom),
  });

  const shownColor = color ?? defaultEnvColor(name, project.environments.length);
  const taken = project.environments.some((e) => e.name === name);
  const nameError =
    (touched && !name ? '名称为空' : undefined) ??
    (name && !namePattern.test(name) ? messageFor('invalid_name') : undefined) ??
    (taken ? messageFor('name_taken') : undefined) ??
    fieldMessage(create.error, 'body.name');

  const close = (o: boolean) => {
    if (!o) {
      setName('');
      setColor(null);
      setCopy(false);
      setTouched(false);
      create.reset();
    }
    onOpenChange(o);
  };

  const submit = () => {
    setTouched(true);
    if (!name || nameError) return;
    create.mutate(
      {
        path: { org, project: project.name },
        body: { name, color: shownColor, copy_from: copy && copyFrom ? copyFrom : undefined },
      },
      {
        onSuccess: (env) => {
          close(false);
          onCreated(env);
        },
      },
    );
  };

  const folders = src ? src.folders.filter((f) => f.path !== '/').length : undefined;
  const keys = src?.secrets.length ?? project.environments.find((e) => e.name === copyFrom)?.key_count;
  const formError =
    create.error && !fieldMessage(create.error, 'body.name') ? errorMessage(create.error) : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={close}
      title="新建环境"
      meta={<span>{project.name}</span>}
      width={520}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={() => close(false)} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            新建
          </Button>
        </>
      }
    >
      {formError && <p className={layout.errorText}>{formError}</p>}
      <Field label="名称" hint={NAME_HINT} error={nameError}>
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
      <div className={fieldStyles.field}>
        <span className={fieldStyles.label} id="env-color-label">
          环境颜色
        </span>
        <div role="radiogroup" aria-labelledby="env-color-label" className={styles.radios}>
          {envColors.map((c) => (
            <EnvRadio
              key={c.color}
              name={c.name}
              color={c.color}
              checked={shownColor === c.color}
              onClick={() => setColor(c.color)}
            />
          ))}
        </div>
        <div className={styles.preview}>
          <span>标签页预览</span>
          {name ? <EnvChip name={name} color={shownColor} pill /> : <span>—</span>}
        </div>
      </div>
      {project.environments.length > 0 && (
        <div className={styles.copyBlock}>
          <Checkbox checked={copy} onCheckedChange={setCopy} label="从已有环境复制键名" />
          {copy && (
            <>
              <div role="radiogroup" aria-label="复制来源环境" className={styles.radiosIndent}>
                {project.environments.map((e) => (
                  <EnvRadio
                    key={e.name}
                    name={e.name}
                    color={e.color}
                    checked={copyFrom === e.name}
                    onClick={() => setCopyFrom(e.name)}
                  />
                ))}
              </div>
              <span className={styles.hintIndent}>
                {folders !== undefined && keys !== undefined
                  ? `复制 ${folders} 个文件夹与 ${keys} 个键名，值留空`
                  : '值留空'}
              </span>
            </>
          )}
        </div>
      )}
    </Dialog>
  );
}

interface DeleteEnvDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  org: string;
  project: string;
  view: EnvironmentViewBody;
  /** Runs the deletion, asking for the password again when the server requires it. */
  guard: (reason: string, action: () => Promise<void>) => Promise<boolean>;
  onDeleted: () => void;
}

/** Deletes an environment after its name is typed. */
export function DeleteEnvDialog({
  open,
  onOpenChange,
  org,
  project,
  view,
  guard,
  onDeleted,
}: DeleteEnvDialogProps) {
  const del = useMutation(deleteEnvironmentMutation());
  const [error, setError] = useState<string>();
  const name = view.environment.name;
  const folders = view.folders.filter((f) => f.path !== '/').length;
  const keys = view.secrets.length;
  const refs = view.secrets.reduce((n, s) => n + s.referrer_count, 0);

  const parts = [folders ? `${folders} 个文件夹` : '', keys ? `${keys} 个密钥` : ''].filter(Boolean);
  const description = [
    parts.length ? `将同时删除 ${parts.join('、')}` : '',
    refs ? `${refs} 处引用将失效` : '',
    '删除后不可恢复。',
  ]
    .filter(Boolean)
    .join('，');

  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) setError(undefined);
        onOpenChange(o);
      }}
      title={`删除环境 ${name}？`}
      description={description}
      confirmLabel="删除环境"
      danger
      confirmName={name}
      pending={del.isPending}
      error={error}
      onConfirm={async () => {
        setError(undefined);
        try {
          const done = await guard(`删除环境 ${name}`, async () => {
            await del.mutateAsync({ path: { org, project, env: name } });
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
