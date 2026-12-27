import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Check, CircleAlert } from 'lucide-react';
import { useEffect, useId } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import {
  createBackupTargetMutation,
  getBackupQueryKey,
  testBackupTargetMutation,
  updateBackupTargetMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { Target, TargetBody } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, useToast } from '@/ui';
import styles from './Backup.module.css';
import { type TargetKind, targetKinds } from './labels';
import { TargetKindName } from './TargetKindName';

const namePattern = /^[A-Za-z0-9._-]{1,64}$/;
const bucketPattern = /^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/;

function endpointProblem(raw: string, allowPath: boolean): string | undefined {
  try {
    const u = new URL(raw);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return messageFor('invalid_endpoint');
    if (!allowPath && u.pathname.replace(/\/+$/, '') !== '') return tr('地址不能包含路径');
    return undefined;
  } catch {
    return messageFor('invalid_endpoint');
  }
}

/** The form; which fields apply depends on the kind. */
function makeSchema(original?: Target) {
  return z
    .object({
      kind: z.enum(['s3', 'r2', 'webdav', 'local']),
      name: z.string().trim().regex(namePattern, messageFor('invalid_target_name')),
      endpoint: z.string().trim(),
      bucket: z.string().trim(),
      accessKeyId: z.string().trim(),
      username: z.string().trim(),
      path: z.string().trim(),
      secret: z.string(),
    })
    .superRefine((v, ctx) => {
      const issue = (path: string, message: string) =>
        ctx.addIssue({ code: 'custom', path: [path], message });
      const keep = original?.has_secret === true && original.kind === v.kind;
      if (v.kind === 's3' || v.kind === 'r2' || v.kind === 'webdav') {
        const problem = endpointProblem(v.endpoint, v.kind === 'webdav');
        if (problem) issue('endpoint', problem);
      }
      if (v.kind === 's3' || v.kind === 'r2') {
        const bucket = v.bucket.replace(/^\/+/, '').split('/')[0] ?? '';
        if (!bucketPattern.test(bucket)) issue('bucket', messageFor('invalid_bucket'));
        if (!v.accessKeyId) issue('accessKeyId', messageFor('required'));
        if (!v.secret && !keep) issue('secret', messageFor('required'));
      }
      // Whether a path is absolute depends on the server's system (C:\… on
      // Windows), so the server checks it and the field shows its answer.
      if (v.kind === 'local' && !v.path.trim()) issue('path', messageFor('required'));
    });
}

type Values = z.input<ReturnType<typeof makeSchema>>;
type Name = keyof Values;

/** Where the server reports each field. */
const LOCATIONS: Record<string, Name> = {
  'body.name': 'name',
  'body.endpoint': 'endpoint',
  'body.bucket': 'bucket',
  'body.access_key_id': 'accessKeyId',
  'body.username': 'username',
  'body.path': 'path',
  'body.secret': 'secret',
};

function defaults(t?: Target): Values {
  return {
    kind: t?.kind ?? 's3',
    name: t?.name ?? '',
    endpoint: t?.endpoint ?? '',
    bucket: t?.bucket ?? '',
    accessKeyId: t?.access_key_id ?? '',
    username: t?.username ?? '',
    path: t?.path ?? '',
    secret: '',
  };
}

function toBody(v: Values): TargetBody {
  const base = { name: v.name.trim(), kind: v.kind };
  const secret = v.secret ? { secret: v.secret } : {};
  switch (v.kind) {
    case 's3':
    case 'r2':
      return {
        ...base,
        endpoint: v.endpoint.trim(),
        bucket: v.bucket.trim(),
        access_key_id: v.accessKeyId.trim(),
        ...secret,
      };
    case 'webdav':
      return { ...base, endpoint: v.endpoint.trim(), username: v.username.trim() || undefined, ...secret };
    default:
      return { ...base, path: v.path.trim() };
  }
}

const endpointPlaceholder: Record<TargetKind, string> = {
  s3: 'https://s3.amazonaws.com',
  r2: tr('https://<账户 ID>.r2.cloudflarestorage.com'),
  webdav: 'https://dav.example.com/backups',
  local: '',
};

/** 添加存储目标 or 修改存储目标, with 测试连接 before saving. */
export function TargetDialog({
  org,
  open,
  target,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  /** The target being changed; absent when adding one. */
  target?: Target;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const errorId = useId();
  const form = useForm<Values>({
    resolver: zodResolver(makeSchema(target)),
    defaultValues: defaults(target),
  });
  const {
    register,
    control,
    setError,
    formState: { errors },
  } = form;
  const kind = useWatch({ control, name: 'kind' });
  const keepSecret = target?.has_secret === true && target.kind === kind;

  const test = useMutation(testBackupTargetMutation());
  const create = useMutation(createBackupTargetMutation());
  const update = useMutation(updateBackupTargetMutation());
  const save = target ? update : create;
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, target);
  const version = loaded?.version;

  // A result belongs to the values it was tested with.
  const { reset: resetTest } = test;
  useEffect(() => {
    const sub = form.watch(() => resetTest());
    return () => sub.unsubscribe();
  }, [form, resetTest]);

  useEffect(() => {
    if (open) form.reset(defaults(loaded));
  }, [open, loaded, form]);

  /** Puts field errors of a failed request under their fields; true when there were any. */
  const applyFieldErrors = (err: unknown): boolean => {
    if (!(err instanceof ApiError)) return false;
    let any = false;
    for (const f of err.fields) {
      const name = LOCATIONS[f.location];
      if (!name) continue;
      setError(name, { message: messageFor(f.code) });
      any = true;
    }
    return any;
  };

  const close = () => {
    onOpenChange(false);
    test.reset();
    create.reset();
    update.reset();
  };

  const onTest = form.handleSubmit((v) => {
    test.mutate(
      { path: { org }, body: { ...toBody(v), id: target?.id } },
      { onError: (err) => void applyFieldErrors(err) },
    );
  });

  const onSave = form.handleSubmit((v) => {
    const done = (t: Target) => {
      void qc.invalidateQueries({ queryKey: getBackupQueryKey({ path: { org } }) });
      toast(
        target
          ? tr('已保存存储目标 {name}', { name: t.name })
          : tr('已添加存储目标 {name}', { name: t.name }),
      );
      close();
    };
    const onError = (err: unknown) => void applyFieldErrors(err);
    if (target)
      update.mutate(
        { path: { org, target: target.id }, body: { ...toBody(v), version } },
        { onSuccess: done, onError },
      );
    else create.mutate({ path: { org }, body: toBody(v) }, { onSuccess: done, onError });
  });

  const saveError =
    save.isError && !(save.error instanceof ApiError && save.error.fields.length > 0)
      ? errorMessage(save.error)
      : undefined;
  const testFailed =
    test.isError && !(test.error instanceof ApiError && test.error.fields.length > 0)
      ? errorMessage(test.error)
      : undefined;
  const secretLabel = kind === 'webdav' ? tr('密码') : 'Secret Access Key';
  const secretHint = keepSecret ? tr('留空则保留已保存的值') : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={target ? tr('修改存储目标') : tr('添加存储目标')}
      width={560}
      onSubmit={() => void onSave()}
      summary={
        <div className={styles.test}>
          <Button variant="secondary" size="lg" pending={test.isPending} onClick={() => void onTest()}>
            {tr('测试连接')}
          </Button>
          <span role="status">
            {test.isSuccess && (
              <span className={styles.ok}>
                <Check size={15} strokeWidth={2.4} aria-hidden />
                {tr('连接成功，可以写入')}
              </span>
            )}
            {testFailed && (
              <span className={styles.fail}>
                <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
                {testFailed}
              </span>
            )}
          </span>
        </div>
      }
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={save.isPending}>
            {target ? tr('保存') : tr('添加')}
          </Button>
        </>
      }
    >
      {saveError && (
        <p id={errorId} role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {saveError}
        </p>
      )}
      <fieldset className={styles.kinds}>
        <legend className={styles.kindLegend}>{tr('类型')}</legend>
        <div className={styles.kindOptions}>
          {targetKinds.map((k) => (
            <label key={k} className={styles.kind}>
              <input type="radio" value={k} {...register('kind')} />
              <TargetKindName kind={k} />
            </label>
          ))}
        </div>
      </fieldset>
      <Field label={tr('名称')} hint={messageFor('invalid_target_name')} error={errors.name?.message}>
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoComplete="off"
            aria-describedby={describedBy}
            invalid={invalid}
            {...register('name')}
          />
        )}
      </Field>
      {kind !== 'local' && (
        <Field
          label={tr('地址')}
          hint={kind === 'webdav' ? tr('存放快照的目录的地址') : tr('不含存储桶')}
          error={errors.endpoint?.message}
        >
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoComplete="off"
              placeholder={endpointPlaceholder[kind]}
              aria-describedby={describedBy}
              invalid={invalid}
              {...register('endpoint')}
            />
          )}
        </Field>
      )}
      {(kind === 's3' || kind === 'r2') && (
        <>
          <Field
            label={tr('存储桶与路径')}
            hint={tr('存储桶名，后面可接 /路径')}
            error={errors.bucket?.message}
          >
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                mono
                autoComplete="off"
                placeholder="envark-backup/prod"
                aria-describedby={describedBy}
                invalid={invalid}
                {...register('bucket')}
              />
            )}
          </Field>
          <div className={styles.pair}>
            <Field label="Access Key ID" error={errors.accessKeyId?.message}>
              {({ id, describedBy, invalid }) => (
                <Input
                  id={id}
                  size="lg"
                  mono
                  autoComplete="off"
                  aria-describedby={describedBy}
                  invalid={invalid}
                  {...register('accessKeyId')}
                />
              )}
            </Field>
            <Field label={secretLabel} hint={secretHint} error={errors.secret?.message}>
              {({ id, describedBy, invalid }) => (
                <Input
                  id={id}
                  size="lg"
                  mono
                  type="password"
                  autoComplete="new-password"
                  aria-describedby={describedBy}
                  invalid={invalid}
                  {...register('secret')}
                />
              )}
            </Field>
          </div>
          <p className={styles.pairHint}>{tr('需要该存储桶的写入权限')}</p>
        </>
      )}
      {kind === 'webdav' && (
        <div className={styles.pair}>
          <Field label={tr('用户名')} error={errors.username?.message}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                mono
                autoComplete="off"
                aria-describedby={describedBy}
                invalid={invalid}
                {...register('username')}
              />
            )}
          </Field>
          <Field label={secretLabel} hint={secretHint} error={errors.secret?.message}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                mono
                type="password"
                autoComplete="new-password"
                aria-describedby={describedBy}
                invalid={invalid}
                {...register('secret')}
              />
            )}
          </Field>
        </div>
      )}
      {kind === 'local' && (
        <Field
          label={tr('目录')}
          hint={tr('服务端所在主机上的绝对路径，需要写入权限')}
          error={errors.path?.message}
        >
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              mono
              autoComplete="off"
              placeholder="/var/backups/envark"
              aria-describedby={describedBy}
              invalid={invalid}
              {...register('path')}
            />
          )}
        </Field>
      )}
    </Dialog>
  );
}
