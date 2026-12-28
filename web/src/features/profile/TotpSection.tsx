import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronDown, ShieldCheck } from 'lucide-react';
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
import { tr } from '@/i18n';
import { errorMessage, fieldMessage } from '@/lib/errors';
import {
  Button,
  CancelButton,
  ConfirmDialog,
  CopyButton,
  copyText,
  Dialog,
  Field,
  Input,
  layout,
  Reveal,
  useToast,
} from '@/ui';
import { usePasskeys } from './Passkeys';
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
  const passkeys = usePasskeys();

  const start = useMutation({ ...startTotpMutation(), onSuccess: (data) => setSetup(data) });
  const disable = useMutation({
    ...disableTotpMutation(),
    onSuccess: () => {
      setRemoving(false);
      setReauthing(false);
      void refreshMe();
      toast(tr('已解绑 TOTP'));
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
    <section className={styles.section} aria-labelledby={headingId}>
      <h2 id={headingId} className={styles.sectionTitle}>
        {tr('两步验证')}
      </h2>
      <ul className={styles.tiles}>
        <li className={styles.tile}>
          <ShieldCheck size={18} strokeWidth={1.8} className={styles.tileIcon} aria-hidden />
          <div className={styles.tileText}>
            <span className={styles.tileName}>TOTP</span>
            <span className={styles.tileMeta}>{enabled ? tr('已绑定') : tr('验证器应用')}</span>
          </div>
          {enabled ? (
            <Button size="sm" variant="dangerText" onClick={() => setRemoving(true)}>
              {tr('解绑')}
            </Button>
          ) : (
            <Button
              size="sm"
              className={styles.bind}
              pending={start.isPending}
              onClick={() => start.mutate({})}
            >
              {tr('绑定')}
            </Button>
          )}
        </li>
        {passkeys.tiles}
      </ul>
      {start.error && (
        <p role="alert" className={layout.errorText}>
          {errorMessage(start.error)}
        </p>
      )}
      {passkeys.dialogs}
      <TotpSetupDialog
        setup={setup}
        onClose={() => setSetup(null)}
        onDone={() => {
          setSetup(null);
          void refreshMe();
          toast(tr('已绑定 TOTP'));
        }}
      />
      <ConfirmDialog
        open={removing}
        onOpenChange={(o) => {
          setRemoving(o);
          if (!o) disable.reset();
        }}
        title={tr('解绑 TOTP？')}
        description={tr('解绑后登录不再需要验证码')}
        confirmLabel={tr('解绑')}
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
        description={tr('距上次验证已超过 10 分钟，解绑 TOTP 前需重新验证')}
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
  const [code, setCode] = useState('');
  const [submitted, setSubmitted] = useState(false);
  const [manual, setManual] = useState(false);
  const confirm = useMutation({
    ...confirmTotpMutation(),
    onSuccess: () => {
      setCode('');
      setSubmitted(false);
      setManual(false);
      onDone();
    },
  });

  const close = () => {
    setCode('');
    setSubmitted(false);
    setManual(false);
    confirm.reset();
    onClose();
  };

  const valid = /^\d{6}$/.test(code);
  const err = confirm.error;
  const codeError =
    (submitted && !valid ? tr('仅限 6 位数字') : undefined) ??
    fieldMessage(err, 'body.code') ??
    (err ? errorMessage(err) : undefined);

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    setSubmitted(true);
    if (valid) confirm.mutate({ body: { code } });
  };

  return (
    <Dialog
      open={setup !== null}
      onOpenChange={(o) => !o && close()}
      title={tr('绑定 TOTP')}
      width={360}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={close} />
          <Button type="submit" variant="primary" size="lg" pending={confirm.isPending}>
            {tr('绑定')}
          </Button>
        </>
      }
    >
      {setup && (
        <div className={styles.setup}>
          <div className={styles.qr}>
            <QRCodeSVG
              value={setup.uri}
              size={184}
              level="M"
              marginSize={0}
              fgColor="currentColor"
              bgColor="transparent"
              title={tr('TOTP 二维码')}
            />
          </div>
          <Field label={tr('验证码')} error={codeError}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                size="lg"
                mono
                autoFocus
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                placeholder={tr('输入验证器应用中的 6 位验证码')}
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
          <div className={styles.manual}>
            <button
              type="button"
              className={styles.manualToggle}
              aria-expanded={manual}
              onClick={() => setManual(!manual)}
            >
              {tr('手动输入密钥')}
              <ChevronDown size={15} strokeWidth={2.2} aria-hidden />
            </button>
            <Reveal show={manual}>
              <div className={styles.manualBody}>
                <code className={styles.secret}>{groupSecret(setup.secret)}</code>
                <div className={styles.copies}>
                  <CopyButton
                    size="sm"
                    variant="secondary"
                    label={tr('复制密钥')}
                    onCopy={() => copyText(setup.secret)}
                  />
                  <CopyButton
                    size="sm"
                    variant="secondary"
                    label={tr('复制链接')}
                    onCopy={() => copyText(setup.uri)}
                  />
                </div>
              </div>
            </Reveal>
          </div>
        </div>
      )}
    </Dialog>
  );
}
