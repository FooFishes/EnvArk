import { zodResolver } from '@hookform/resolvers/zod';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { CircleAlert } from 'lucide-react';
import { useEffect } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { ApiError } from '@/api/client';
import { getBackupQueryKey, setBackupPublicKeyMutation } from '@/api/gen/@tanstack/react-query.gen';
import type { Overview } from '@/api/gen/types.gen';
import { errorMessage, fieldMessage, messageFor } from '@/lib/errors';
import { useAtOpen } from '@/lib/version';
import { Button, CancelButton, Dialog, Field, Input, useToast } from '@/ui';
import styles from './Backup.module.css';
import { day, shortKey, snapshotTime } from './labels';

const schema = z.object({
  publicKey: z
    .string()
    .trim()
    .regex(/^age1[0-9a-z]+$/, messageFor('invalid_public_key')),
});

type Values = z.input<typeof schema>;

/** 设置备份公钥, or 更换备份公钥 when one is set. */
export function PublicKeyDialog({
  org,
  open,
  overview,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  overview: Overview;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const current = overview.public_key;
  const form = useForm<Values>({ resolver: zodResolver(schema), defaultValues: { publicKey: '' } });
  const {
    register,
    setError,
    formState: { errors },
  } = form;
  const save = useMutation(setBackupPublicKeyMutation());
  const version = useAtOpen(open, overview.public_key_version);

  useEffect(() => {
    if (open) form.reset({ publicKey: '' });
  }, [open, form]);

  const close = () => {
    onOpenChange(false);
    save.reset();
  };

  const onSubmit = form.handleSubmit((v) => {
    save.mutate(
      { path: { org }, body: { public_key: v.publicKey.trim(), version } },
      {
        onSuccess: () => {
          void qc.invalidateQueries({ queryKey: getBackupQueryKey({ path: { org } }) });
          toast(current ? '已更换备份公钥' : '已设置备份公钥');
          close();
        },
        onError: (err) => {
          const message = fieldMessage(err, 'body.public_key');
          if (message) setError('publicKey', { message });
        },
      },
    );
  });

  const saveError =
    save.isError && !(save.error instanceof ApiError && save.error.fields.length > 0)
      ? errorMessage(save.error)
      : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => (o ? onOpenChange(true) : close())}
      title={current ? '更换备份公钥' : '设置备份公钥'}
      width={560}
      onSubmit={() => void onSubmit()}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={save.isPending}>
            {current ? '更换' : '设置'}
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
      {current && (
        <dl className={styles.facts}>
          <dt>当前公钥</dt>
          <dd>
            <span className={styles.mono} title={current}>
              {shortKey(current)}
            </span>
            {overview.public_key_set_at && <span>{day(overview.public_key_set_at)}添加</span>}
          </dd>
          <dt>已有快照</dt>
          <dd>仍由当前公钥加密</dd>
          <dt>新公钥生效</dt>
          <dd>{overview.next_at ? `${snapshotTime(overview.next_at)} 的快照起` : '下一次快照起'}</dd>
        </dl>
      )}
      <Field
        label={current ? '新公钥' : '备份公钥'}
        hint="age 公钥，以 age1 开头"
        error={errors.publicKey?.message}
      >
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoComplete="off"
            aria-describedby={describedBy}
            invalid={invalid}
            {...register('publicKey')}
          />
        )}
      </Field>
    </Dialog>
  );
}
