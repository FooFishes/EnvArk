import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { X } from 'lucide-react';
import { useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { createProjectMutation, listProjectsQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import type { NewEnvironment } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { useFlipChips } from '@/lib/flip';
import {
  Button,
  CancelButton,
  ChipInput,
  Dialog,
  defaultEnvColor,
  envClass,
  envColors,
  Field,
  fieldStyles,
  Input,
  layout,
  Menu,
  MenuItem,
  useToast,
} from '@/ui';
import styles from './NewProjectDialog.module.css';

const NAME_RULE = messageFor('invalid_name');
const namePattern = /^[a-z0-9][a-z0-9-]*$/;
const MAX_ENVIRONMENTS = 20;

const schema = z.object({
  title: z.string().trim().min(1, tr('项目名称不能为空')).max(64, tr('项目名称最多 64 个字符')),
  name: z
    .string()
    .trim()
    .min(1, tr('标识符不能为空'))
    .max(63, tr('标识符最多 63 个字符'))
    .regex(namePattern, NAME_RULE),
  description: z.string().trim().max(500, tr('说明最多 500 个字符')),
});

type FormValues = z.input<typeof schema>;

const knownEnvs = new Set(['dev', 'test', 'staging', 'prod']);

function initialEnvironments(): NewEnvironment[] {
  return ['dev', 'staging', 'prod'].map((name) => ({ name, color: defaultEnvColor(name) }));
}

/** Color for a new environment: the usual one for known names, else alternating mist and graphite. */
function colorFor(name: string, envs: NewEnvironment[]): NewEnvironment['color'] {
  const others = envs.filter((e) => !knownEnvs.has(e.name)).length;
  return defaultEnvColor(name, others);
}

/**
 * The identifier a project name in plain ASCII suggests (Payment API →
 * payment-api); none for a name in other characters, which would lose words.
 */
function suggestIdentifier(title: string): string {
  if (!/^[\x20-\x7e]*$/.test(title)) return '';
  return title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+/, '')
    .slice(0, 63)
    .replace(/-+$/, '');
}

/** 新建项目: name, identifier, description and the first environments. */
export function NewProjectDialog({
  org,
  open,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const form = useForm<FormValues>({
    resolver: zodResolver(schema),
    defaultValues: { title: '', name: '', description: '' },
  });
  const [envs, setEnvs] = useState<NewEnvironment[]>(initialEnvironments);
  // Once the identifier is typed in, the name no longer fills it.
  const [typedIdentifier, setTypedIdentifier] = useState(false);
  const [draft, setDraft] = useState('');
  const envList = useFlipChips<HTMLDivElement>();
  const [envError, setEnvError] = useState<string>();

  const create = useMutation({
    ...createProjectMutation(),
    onSuccess: (project) => {
      void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
      close();
      toast(tr('已新建项目 {displayName}', { displayName: project.display_name || project.name }));
      void navigate({ to: '/o/$org/projects/$project', params: { org, project: project.name } });
    },
  });

  function close() {
    onOpenChange(false);
    form.reset();
    setTypedIdentifier(false);
    setEnvs(initialEnvironments());
    setDraft('');
    setEnvError(undefined);
    create.reset();
  }

  /** Why a typed environment name cannot be added, if it cannot. */
  function envProblem(name: string, list: NewEnvironment[]): string | undefined {
    if (!namePattern.test(name) || name.length > 63) return NAME_RULE;
    if (list.some((e) => e.name === name)) return tr('环境 {name} 已存在', { name });
    if (list.length >= MAX_ENVIRONMENTS) return tr('最多 {max} 个环境', { max: MAX_ENVIRONMENTS });
    return undefined;
  }

  /** Adds the typed environment; returns the new list, or null when the name is not accepted. */
  function commitDraft(): NewEnvironment[] | null {
    const name = draft.trim();
    if (!name) return envs;
    const problem = envProblem(name, envs);
    if (problem) {
      setEnvError(problem);
      return null;
    }
    const next = [...envs, { name, color: colorFor(name, envs) }];
    setEnvs(next);
    setEnvError(undefined);
    return next;
  }

  const submit = form.handleSubmit((values) => {
    const environments = commitDraft();
    if (!environments) return;
    setDraft('');
    create.mutate({
      path: { org },
      body: {
        name: values.name.trim(),
        display_name: values.title.trim(),
        description: values.description?.trim() || undefined,
        environments,
      },
    });
  });

  // The identifier shown follows the name for as long as nobody types their own.
  const filled = !typedIdentifier && form.watch('name') !== '';
  const err = create.error;
  const titleError = form.formState.errors.title?.message ?? fieldMessage(err, 'body.display_name');
  const nameTaken =
    err instanceof ApiError && err.fields.some((f) => f.location === 'body.name' && f.code === 'name_taken');
  const nameError =
    form.formState.errors.name?.message ??
    (nameTaken ? tr('标识符已被占用') : fieldMessage(err, 'body.name'));
  const descError = form.formState.errors.description?.message ?? fieldMessage(err, 'body.description');
  const envServerError =
    err instanceof ApiError
      ? err.fields.find((f) => f.location.startsWith('body.environments'))?.code
      : undefined;
  const shownEnvError = envError ?? (envServerError ? messageFor(envServerError) : undefined);
  const fieldErrors = Boolean(titleError || nameError || descError || envServerError);
  const formError = err && !fieldErrors ? errorMessage(err) : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={tr('新建项目')}
      width={480}
      onSubmit={() => void submit()}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            {tr('新建')}
          </Button>
        </>
      }
    >
      <div className={styles.body}>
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
              {...form.register('title', {
                onChange: (e) => {
                  create.reset();
                  if (!typedIdentifier) {
                    form.setValue('name', suggestIdentifier(e.target.value), {
                      shouldValidate: form.formState.isSubmitted,
                    });
                  }
                },
              })}
            />
          )}
        </Field>
        <Field label={tr('项目标识符')} hint={NAME_RULE} error={nameError}>
          {({ id, describedBy, invalid }) => (
            <span className={styles.identifier}>
              <Input
                id={id}
                size="lg"
                mono
                autoComplete="off"
                spellCheck={false}
                aria-describedby={describedBy}
                invalid={invalid}
                {...form.register('name', {
                  onChange: (e) => {
                    create.reset();
                    setTypedIdentifier(e.target.value !== '');
                  },
                })}
              />
              {filled && <span className={styles.filled}>{tr('自动填写')}</span>}
            </span>
          )}
        </Field>
        <Field label={tr('说明')} error={descError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('description')}
            />
          )}
        </Field>
        <fieldset className={clsx(fieldStyles.field, styles.fieldset)}>
          <legend className={clsx(fieldStyles.label, styles.legend)}>{tr('初始环境')}</legend>
          <div ref={envList} className={styles.envs}>
            {envs.map((e) => (
              <span key={e.name} className={clsx(styles.env, envClass(e.color))} data-flip={e.name}>
                <Menu
                  trigger={
                    <button
                      type="button"
                      className={styles.color}
                      aria-label={tr('{name} 的颜色', { name: e.name })}
                    >
                      {e.name}
                    </button>
                  }
                >
                  {envColors.map((c) => (
                    <MenuItem
                      key={c.color}
                      current={c.color === e.color}
                      icon={<span className={clsx(styles.swatch, envClass(c.color))} aria-hidden />}
                      onClick={() =>
                        setEnvs(envs.map((x) => (x.name === e.name ? { ...x, color: c.color } : x)))
                      }
                    >
                      {c.name}
                    </MenuItem>
                  ))}
                </Menu>
                <button
                  type="button"
                  className={styles.remove}
                  aria-label={tr('移除 {username}', { username: e.name })}
                  onClick={() => setEnvs(envs.filter((x) => x.name !== e.name))}
                >
                  <X size={12} strokeWidth={2.6} aria-hidden />
                </button>
              </span>
            ))}
            {envs.length < MAX_ENVIRONMENTS && (
              <ChipInput
                mono
                data-flip="+add"
                autoComplete="off"
                spellCheck={false}
                aria-label={tr('环境名称')}
                placeholder={tr('环境名称')}
                invalid={Boolean(envError)}
                value={draft}
                onChange={(e) => {
                  setDraft(e.target.value);
                  setEnvError(undefined);
                }}
                onCommit={() => {
                  if (commitDraft()) setDraft('');
                }}
                onCancel={() => {
                  setDraft('');
                  setEnvError(undefined);
                }}
              />
            )}
          </div>
          {shownEnvError && <p className={fieldStyles.error}>{shownEnvError}</p>}
        </fieldset>
      </div>
    </Dialog>
  );
}
