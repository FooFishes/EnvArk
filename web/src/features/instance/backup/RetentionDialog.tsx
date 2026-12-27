import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useEffect } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { getBackupQueryKey, setBackupRetentionMutation } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, useToast } from '@/ui';
import styles from './Backup.module.css';

/** The range of the count the server accepts. */
export const MIN_RETENTION = 1;
export const MAX_RETENTION = 1000;

const valid = (v: string) => /^\d+$/.test(v) && Number(v) >= MIN_RETENTION && Number(v) <= MAX_RETENTION;

const schema = z.object({
  retention: z.string().trim().refine(valid, messageFor('invalid_retention')),
});

type Values = z.input<typeof schema>;

/** 修改保留份数: how many snapshots each storage target keeps. */
export function RetentionDialog({
  org,
  open,
  current,
  version: currentVersion,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  /** The stored count. */
  current: number;
  /** Its version, sent back with the change. */
  version: string;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const form = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { retention: String(current) },
  });
  const {
    register,
    setError,
    control,
    formState: { errors },
  } = form;
  const save = useMutation(setBackupRetentionMutation());
  // What the form loaded: data loaded again while it is open does not move it.
  const loaded = useAtOpen(open, { retention: current, version: currentVersion });
  const version = loaded.version;

  useEffect(() => {
    if (open) form.reset({ retention: String(loaded.retention) });
  }, [open, loaded, form]);

  const close = () => {
    onOpenChange(false);
    save.reset();
  };

  const onSubmit = form.handleSubmit((v) => {
    save.mutate(
      { path: { org }, body: { retention: Number(v.retention.trim()), version } },
      {
        onSuccess: () => {
          void qc.invalidateQueries({ queryKey: getBackupQueryKey({ path: { org } }) });
          toast(tr('已修改保留份数'));
          close();
        },
        onError: (err) => {
          const message = fieldMessage(err, 'body.retention');
          if (message) setError('retention', { message });
        },
      },
    );
  });

  const draft = (useWatch({ control, name: 'retention' }) ?? '').trim();
  const fewer = valid(draft) && Number(draft) < current;

  const saveError =
    save.isError && !(save.error instanceof ApiError && save.error.fields.length > 0)
      ? errorMessage(save.error)
      : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={tr('修改保留份数')}
      width={480}
      onSubmit={() => void onSubmit()}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={save.isPending}>
            {tr('保存')}
          </Button>
        </>
      }
    >
      {saveError && (
        <p role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {saveError}
        </p>
      )}
      <dl className={styles.facts}>
        <dt>{tr('当前')}</dt>
        <dd>{tr('每个存储目标 {retention} 份', { retention: current })}</dd>
        {fewer && (
          <>
            <dt>{tr('下一次快照后')}</dt>
            <dd>{tr('每个存储目标删除最近 {draft} 份以外的快照', { draft: Number(draft) })}</dd>
          </>
        )}
      </dl>
      <Field
        label={tr('保留份数')}
        hint={tr('{notBefore} 至 {notAfter}', { notBefore: MIN_RETENTION, notAfter: MAX_RETENTION })}
        error={errors.retention?.message}
      >
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            inputMode="numeric"
            autoComplete="off"
            aria-describedby={describedBy}
            invalid={invalid}
            {...register('retention')}
          />
        )}
      </Field>
    </Dialog>
  );
}
