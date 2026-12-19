import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { X } from 'lucide-react';
import { type KeyboardEvent, useState } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { createProjectMutation, listProjectsQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import type { NewEnvironment } from '@/api/gen/types.gen';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { useFlipChips } from '@/lib/flip';
import {
  Button,
  CancelButton,
  Dialog,
  defaultEnvColor,
  EnvAddChip,
  envClass,
  Field,
  fieldStyles,
  Input,
  layout,
  useToast,
} from '@/ui';
import styles from './NewProjectDialog.module.css';

const NAME_RULE = messageFor('invalid_name');
const namePattern = /^[a-z0-9][a-z0-9-]*$/;
const MAX_ENVIRONMENTS = 20;

const schema = z.object({
  name: z
    .string()
    .trim()
    .min(1, '项目名称不能为空')
    .max(63, '项目名称最多 63 个字符')
    .regex(namePattern, NAME_RULE),
  description: z.string().trim().max(500, '说明最多 500 个字符'),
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

/** 新建项目: name, description and the first environments. */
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
    defaultValues: { name: '', description: '' },
  });
  const [envs, setEnvs] = useState<NewEnvironment[]>(initialEnvironments);
  const [draft, setDraft] = useState<string | null>(null);
  const envList = useFlipChips<HTMLDivElement>();
  const [envError, setEnvError] = useState<string>();

  const create = useMutation({
    ...createProjectMutation(),
    onSuccess: (project) => {
      void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
      close();
      toast(`已新建项目 ${project.name}`);
      void navigate({ to: '/o/$org/projects/$project', params: { org, project: project.name } });
    },
  });

  function close() {
    onOpenChange(false);
    form.reset();
    setEnvs(initialEnvironments());
    setDraft(null);
    setEnvError(undefined);
    create.reset();
  }

  /** Why a typed environment name cannot be added, if it cannot. */
  function envProblem(name: string, list: NewEnvironment[]): string | undefined {
    if (!namePattern.test(name) || name.length > 63) return NAME_RULE;
    if (list.some((e) => e.name === name)) return `环境 ${name} 已存在`;
    if (list.length >= MAX_ENVIRONMENTS) return `最多 ${MAX_ENVIRONMENTS} 个环境`;
    return undefined;
  }

  /** Adds the typed environment; returns the new list, or null when the name is not accepted. */
  function commitDraft(): NewEnvironment[] | null {
    const name = (draft ?? '').trim();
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

  const onDraftKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      // Enter adds the environment; it does not submit the dialog.
      e.preventDefault();
      if (commitDraft()) setDraft('');
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      setDraft(null);
      setEnvError(undefined);
    }
  };

  const submit = form.handleSubmit((values) => {
    const environments = commitDraft();
    if (!environments) return;
    setDraft(null);
    create.mutate({
      path: { org },
      body: { name: values.name.trim(), description: values.description?.trim() || undefined, environments },
    });
  });

  const err = create.error;
  const nameError = form.formState.errors.name?.message ?? fieldMessage(err, 'body.name');
  const descError = form.formState.errors.description?.message ?? fieldMessage(err, 'body.description');
  const envServerError =
    err instanceof ApiError
      ? err.fields.find((f) => f.location.startsWith('body.environments'))?.code
      : undefined;
  const shownEnvError = envError ?? (envServerError ? messageFor(envServerError) : undefined);
  const fieldErrors = Boolean(nameError || descError || envServerError);
  const formError = err && !fieldErrors ? errorMessage(err) : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title="新建项目"
      width={480}
      onSubmit={() => void submit()}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            新建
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
        <Field label="项目名称" hint={NAME_RULE} error={nameError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoFocus
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              {...form.register('name', { onChange: () => create.reset() })}
            />
          )}
        </Field>
        <Field label="说明" error={descError}>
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
          <legend className={clsx(fieldStyles.label, styles.legend)}>初始环境</legend>
          <div ref={envList} className={styles.envs}>
            {envs.map((e) => (
              <span key={e.name} className={clsx(styles.env, envClass(e.color))} data-flip={e.name}>
                {e.name}
                <button
                  type="button"
                  className={styles.remove}
                  aria-label={`移除 ${e.name}`}
                  onClick={() => setEnvs(envs.filter((x) => x.name !== e.name))}
                >
                  <X size={12} strokeWidth={2.6} aria-hidden />
                </button>
              </span>
            ))}
            {draft === null ? (
              envs.length < MAX_ENVIRONMENTS && <EnvAddChip data-flip="+add" onClick={() => setDraft('')} />
            ) : (
              <Input
                size="chip"
                mono
                autoFocus
                data-flip="+draft"
                autoComplete="off"
                aria-label="环境名称"
                placeholder="环境名称"
                invalid={Boolean(envError)}
                value={draft}
                onChange={(e) => {
                  setDraft(e.target.value);
                  setEnvError(undefined);
                }}
                onKeyDown={onDraftKey}
                onBlur={() => {
                  if (commitDraft()) setDraft(null);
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
