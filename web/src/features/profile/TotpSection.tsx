import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Copy } from 'lucide-react';
import { QRCodeSVG } from 'qrcode.react';
import { type FormEvent, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  confirmTotpMutation,
  disableTotpMutation,
  getMeOptions,
  getMeQueryKey,
  startTotpMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { StartTotpOutputBody } from '@/api/gen/types.gen';
import { errorMessage, fieldMessage } from '@/lib/errors';
import { EMPTY } from '@/lib/format';
import {
  Button,
  CancelButton,
  ConfirmDialog,
  Dialog,
  Field,
  IconButton,
  Input,
  layout,
  useToast,
} from '@/ui';
import { usePasskeyRows } from './PasskeyRows';
import styles from './Profile.module.css';
import { ReauthDialog } from './ReauthDialog';

const isReauth = (err: unknown) => err instanceof ApiError && err.code === 'reauth_required';

/** 两步验证: bind or remove Passkeys and the authenticator app (TOTP). */
export function TotpSection() {
  const headingId = useId();
  const qc = useQueryClient();
  const toast = useToast();
  const { data: me } = useQuery(getMeOptions());
  const enabled = Boolean(me?.user.totp_enabled);
  const [setup, setSetup] = useState<StartTotpOutputBody | null>(null);
  const [removing, setRemoving] = useState(false);
  const [reauthing, setReauthing] = useState(false);
  const refreshMe = () => qc.invalidateQueries({ queryKey: getMeQueryKey() });
  const passkeys = usePasskeyRows();

  const start = useMutation({ ...startTotpMutation(), onSuccess: (data) => setSetup(data) });
  const disable = useMutation({
    ...disableTotpMutation(),
    onSuccess: () => {
      setRemoving(false);
      setReauthing(false);
      void refreshMe();
      toast('已解绑 TOTP');
    },
    onError: (err) => {
      // The server wants a fresh verification first; ask for it, then try again.
      if (isReauth(err)) {
        setRemoving(false);
        setReauthing(true);
      } else {
        // Other failures show in the confirmation, also after a verification.
        setReauthing(false);
        setRemoving(true);
      }
    },
  });

  return (
    <section className={styles.mfa} aria-labelledby={headingId}>
      <h2 id={headingId} className={styles.sectionTitle}>
        两步验证
      </h2>
      <table className={layout.table}>
        <thead>
          <tr>
            <th scope="col" className={styles.colMethod}>
              方式
            </th>
            <th scope="col" className={styles.colState}>
              绑定时间
            </th>
            <th scope="col" className={styles.colAction}>
              <span className="sr-only">操作</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {passkeys.rows}
          <tr>
            <th scope="row" className={styles.method}>
              TOTP
              <span className={styles.methodMeta}>验证器应用</span>
            </th>
            <td className={enabled ? undefined : layout.muted}>{enabled ? '已绑定' : EMPTY}</td>
            <td className={styles.actionCell}>
              {enabled ? (
                <Button size="sm" variant="dangerText" onClick={() => setRemoving(true)}>
                  解绑
                </Button>
              ) : (
                <Button
                  size="sm"
                  variant="secondary"
                  pending={start.isPending}
                  onClick={() => start.mutate({})}
                >
                  绑定
                </Button>
              )}
            </td>
          </tr>
        </tbody>
      </table>
      {start.error && (
        <p role="alert" className={layout.errorText}>
          {errorMessage(start.error)}
        </p>
      )}
      {passkeys.footer}

      <TotpSetupDialog
        setup={setup}
        onClose={() => setSetup(null)}
        onDone={() => {
          setSetup(null);
          void refreshMe();
          toast('已绑定 TOTP');
        }}
      />
      <ConfirmDialog
        open={removing}
        onOpenChange={(o) => {
          setRemoving(o);
          if (!o) disable.reset();
        }}
        title="解绑 TOTP？"
        description="解绑后登录不再需要验证码"
        confirmLabel="解绑"
        danger
        pending={disable.isPending}
        error={disable.error && !isReauth(disable.error) ? errorMessage(disable.error) : undefined}
        onConfirm={() => disable.mutate({})}
      />
      <ReauthDialog
        open={reauthing}
        onOpenChange={(o) => {
          setReauthing(o);
          if (!o) disable.reset();
        }}
        description="距上次验证已超过 10 分钟，解绑 TOTP 前需重新验证"
        onVerified={() => disable.mutate({})}
      />
    </section>
  );
}

/** Groups a base32 secret by four for reading aloud or typing: JBSW Y3DP EHPK 3PXP. */
export const groupSecret = (secret: string) => secret.replace(/(.{4})(?=.)/g, '$1 ');

function TotpSetupDialog({
  setup,
  onClose,
  onDone,
}: {
  setup: StartTotpOutputBody | null;
  onClose: () => void;
  onDone: () => void;
}) {
  const toast = useToast();
  const [code, setCode] = useState('');
  const [submitted, setSubmitted] = useState(false);
  const confirm = useMutation({
    ...confirmTotpMutation(),
    onSuccess: () => {
      setCode('');
      setSubmitted(false);
      onDone();
    },
  });

  const close = () => {
    setCode('');
    setSubmitted(false);
    confirm.reset();
    onClose();
  };

  const valid = /^\d{6}$/.test(code);
  const err = confirm.error;
  const codeError =
    (submitted && !valid ? '仅限 6 位数字' : undefined) ??
    fieldMessage(err, 'body.code') ??
    (err ? errorMessage(err) : undefined);

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    setSubmitted(true);
    if (valid) confirm.mutate({ body: { code } });
  };

  const copy = (text: string) => {
    void navigator.clipboard?.writeText(text).then(() => toast('已复制'));
  };

  return (
    <Dialog
      open={setup !== null}
      onOpenChange={(o) => !o && close()}
      title="绑定 TOTP"
      width={480}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={confirm.isPending}>
            绑定
          </Button>
        </>
      }
    >
      {setup && (
        <div className={styles.setup}>
          <div className={styles.qr}>
            <QRCodeSVG
              value={setup.uri}
              size={168}
              level="M"
              marginSize={0}
              fgColor="currentColor"
              bgColor="transparent"
              title="TOTP 二维码"
            />
          </div>
          <dl className={styles.secretRows}>
            <div className={styles.secretRow}>
              <dt>密钥</dt>
              <dd>
                <code className={styles.secret}>{groupSecret(setup.secret)}</code>
                <IconButton size="sm" label="复制密钥" onClick={() => copy(setup.secret)}>
                  <Copy size={14} strokeWidth={2.2} aria-hidden />
                </IconButton>
              </dd>
            </div>
            <div className={styles.secretRow}>
              <dt>链接</dt>
              <dd>
                <code className={styles.uri}>{setup.uri}</code>
                <IconButton size="sm" label="复制链接" onClick={() => copy(setup.uri)}>
                  <Copy size={14} strokeWidth={2.2} aria-hidden />
                </IconButton>
              </dd>
            </div>
          </dl>
          <Field label="验证码" hint="6 位数字" error={codeError}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                mono
                autoFocus
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                className={styles.code}
                aria-describedby={describedBy}
                invalid={invalid}
                value={code}
                onChange={(e) => {
                  setCode(e.target.value.replace(/\s/g, ''));
                  confirm.reset();
                }}
              />
            )}
          </Field>
        </div>
      )}
    </Dialog>
  );
}
