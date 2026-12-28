import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { KeyRound, Plus } from 'lucide-react';
import { type FormEvent, type ReactNode, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  deletePasskeyMutation,
  getMeQueryKey,
  listLoginProvidersOptions,
  listPasskeysOptions,
  listPasskeysQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import { createPasskey, startPasskeyRegistration } from '@/api/gen/sdk.gen';
import type { PasskeyView } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { dateTime, relativeTime } from '@/lib/format';
import { createPasskeyCredential } from '@/lib/passkey';
import { Button, CancelButton, ConfirmDialog, Dialog, Field, Input, layout, useToast } from '@/ui';
import styles from './Profile.module.css';
import { ReauthDialog } from './ReauthDialog';

const isReauth = (err: unknown) => err instanceof ApiError && err.code === 'reauth_required';

/**
 * The Passkeys of the 两步验证 table: one row each, 添加 Passkey under the
 * table, and the dialogs to add and remove one.
 */
export function usePasskeys(): { tiles: ReactNode; dialogs: ReactNode } {
  const qc = useQueryClient();
  const toast = useToast();
  const { data: providers } = useQuery(listLoginProvidersOptions());
  const supported = Boolean(providers?.passkey);
  const { data } = useQuery({ ...listPasskeysOptions(), enabled: supported });
  const passkeys = data?.passkeys ?? [];
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<PasskeyView | null>(null);
  const [reauthing, setReauthing] = useState<PasskeyView | null>(null);

  const refresh = () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: listPasskeysQueryKey() }),
      qc.invalidateQueries({ queryKey: getMeQueryKey() }),
    ]);

  const remove = useMutation({
    ...deletePasskeyMutation(),
    onSuccess: () => {
      setRemoving(null);
      setReauthing(null);
      void refresh();
      toast(tr('已解绑 Passkey'));
    },
    onError: (err, { path }) => {
      const target = passkeys.find((p) => p.id === path.id) ?? null;
      // The server wants a fresh verification first; ask for it, then try again.
      if (isReauth(err)) {
        setRemoving(null);
        setReauthing(target);
      } else {
        setReauthing(null);
        setRemoving(target);
      }
    },
  });

  if (!supported) return { tiles: null, dialogs: null };

  const tiles = (
    <>
      {passkeys.map((p) => (
        <li key={p.id} className={styles.tile}>
          <KeyRound size={18} strokeWidth={1.8} className={styles.tileIcon} aria-hidden />
          <div className={styles.tileText}>
            <span className={styles.tileName}>{p.name}</span>
            <span className={styles.tileMeta}>
              Passkey
              <time dateTime={p.created_at} title={dateTime(p.created_at)}>
                {relativeTime(p.created_at)}
              </time>
            </span>
          </div>
          <Button
            size="sm"
            variant="dangerText"
            aria-label={tr('解绑 Passkey {name}', { name: p.name })}
            onClick={() => setRemoving(p)}
          >
            {tr('解绑')}
          </Button>
        </li>
      ))}
      <li className={styles.addTile}>
        <button type="button" className={styles.add} onClick={() => setAdding(true)}>
          <Plus size={16} strokeWidth={2} aria-hidden />
          {tr('添加 Passkey')}
        </button>
      </li>
    </>
  );

  const dialogs = (
    <>
      <AddPasskeyDialog
        open={adding}
        onClose={() => setAdding(false)}
        onDone={() => {
          setAdding(false);
          void refresh();
          toast(tr('已添加 Passkey'));
        }}
      />
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(o) => {
          if (!o) {
            setRemoving(null);
            remove.reset();
          }
        }}
        title={tr('解绑 Passkey {name}？', { name: removing?.name ?? '' })}
        description={tr('解绑后不能再用它完成两步验证和重新验证身份')}
        confirmLabel={tr('解绑')}
        danger
        pending={remove.isPending}
        error={remove.error && !isReauth(remove.error) ? errorMessage(remove.error) : undefined}
        onConfirm={() => removing && remove.mutate({ path: { id: removing.id } })}
      />
      <ReauthDialog
        open={reauthing !== null}
        onOpenChange={(o) => {
          if (!o) {
            setReauthing(null);
            remove.reset();
          }
        }}
        description={tr('距上次验证已超过 10 分钟，解绑 Passkey {name} 前需重新验证', {
          name: reauthing?.name ?? '',
        })}
        onVerified={() => reauthing && remove.mutate({ path: { id: reauthing.id } })}
      />
    </>
  );
  return { tiles, dialogs };
}

/** Names the new Passkey, then lets the browser create it. */
function AddPasskeyDialog({
  open,
  onClose,
  onDone,
}: {
  open: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [name, setName] = useState('');
  const [submitted, setSubmitted] = useState(false);
  const add = useMutation({
    mutationFn: async (passkeyName: string) => {
      const { data } = await startPasskeyRegistration({ throwOnError: true });
      const credential = await createPasskeyCredential(data.options);
      await createPasskey({ body: { name: passkeyName, credential }, throwOnError: true });
    },
    onSuccess: () => {
      setName('');
      setSubmitted(false);
      onDone();
    },
  });

  const close = () => {
    setName('');
    setSubmitted(false);
    add.reset();
    onClose();
  };

  const trimmed = name.trim();
  const nameError =
    (submitted && !trimmed ? tr('名称不能为空') : undefined) ?? fieldMessage(add.error, 'body.name');
  const formError =
    add.error && !fieldMessage(add.error, 'body.name')
      ? (fieldMessage(add.error, 'body.credential') ?? errorMessage(add.error))
      : undefined;

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    setSubmitted(true);
    if (trimmed) add.mutate(trimmed);
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => !o && close()}
      title={tr('添加 Passkey')}
      width={420}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={add.isPending}>
            {tr('添加')}
          </Button>
        </>
      }
    >
      <div className={styles.reauth}>
        {formError && (
          <p role="alert" className={layout.errorText}>
            {formError}
          </p>
        )}
        <Field label={tr('名称')} hint={tr('用于区分多个 Passkey，如 MacBook Pro')} error={nameError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              autoFocus
              maxLength={64}
              aria-describedby={describedBy}
              invalid={invalid}
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                add.reset();
              }}
            />
          )}
        </Field>
      </div>
    </Dialog>
  );
}
