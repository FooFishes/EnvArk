import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { useBlocker } from '@tanstack/react-router';
import { useId, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  deleteMailSettingsMutation,
  getLoginSettingsQueryKey,
  getMailSettingsOptions,
  getMailSettingsQueryKey,
  getMeOptions,
  getMetaQueryKey,
  getOrgAccessOptions,
  getRegistrationSettingsQueryKey,
  listLoginProvidersQueryKey,
  testMailSettingsMutation,
  updateMailSettingsMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { MailSettings as Mail, MailSettingsBody } from '@/api/gen/types.gen';
import { permission } from '@/features/session/session';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { dateTime } from '@/lib/format';
import { Button, ConfirmDialog, Field, Input, layout, NativeSelect, Tag, useToast } from '@/ui';
import styles from './Instance.module.css';
import { InstanceFrame } from './InstanceFrame';

type Security = MailSettingsBody['security'];

const securities: { value: Security; label: string; port: number }[] = [
  { value: 'starttls', label: 'STARTTLS', port: 587 },
  { value: 'tls', label: 'TLS', port: 465 },
  { value: 'none', label: tr('不加密'), port: 25 },
];

const portOf = (s: Security) => securities.find((x) => x.value === s)?.port ?? 587;

interface Draft {
  host: string;
  port: string;
  security: Security;
  username: string;
  /** A new password; empty keeps the stored one unless clearPassword. */
  password: string;
  clearPassword: boolean;
  from: string;
}

function draftOf(m: Mail): Draft {
  return {
    host: m.host,
    port: String(m.port),
    security: m.security,
    username: m.username,
    password: '',
    clearPassword: false,
    from: m.from,
  };
}

const fieldMessages: Record<string, string> = {
  invalid_host: tr('仅限主机名或 IP 地址'),
  invalid_port: tr('端口为 1 至 65535'),
  invalid_email: tr('邮箱格式不正确'),
  no_email: tr('当前账号没有邮箱，无法接收测试邮件'),
  password_required: tr('服务器、端口或用户名已改动，重新填写密码后再发送测试邮件'),
};

function fieldError(err: unknown, location: string): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const f = err.field(location);
  if (!f) return undefined;
  if (f.code === 'mail_send_failed') return tr('发送失败：{message}', { message: f.message ?? '' });
  return fieldMessages[f.code] ?? errorMessage(err);
}

/** 实例设置 / 邮件发信: the SMTP server that sends notification email, such as certificate expiry reminders. */
export function MailSettings({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const securityId = useId();
  const { data } = useSuspenseQuery(getMailSettingsOptions());
  const { data: me } = useQuery(getMeOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const editable = permission(access, 'instance.mail') === 'edit';
  const [draft, setDraft] = useState<Draft>(() => draftOf(data));
  // The version the draft started from, sent back with the save.
  const [version, setVersion] = useState(data.version);
  const [clearing, setClearing] = useState(false);
  // Registration is open, and links log in, only while mail can be sent.
  const registrationMayChange = () => {
    void qc.invalidateQueries({ queryKey: getRegistrationSettingsQueryKey() });
    void qc.invalidateQueries({ queryKey: getMetaQueryKey() });
    void qc.invalidateQueries({ queryKey: getLoginSettingsQueryKey() });
    void qc.invalidateQueries({ queryKey: listLoginProvidersQueryKey() });
  };
  const saved = (next: Mail) => {
    qc.setQueryData(getMailSettingsQueryKey(), next);
    registrationMayChange();
    setDraft(draftOf(next));
    setVersion(next.version);
  };
  const save = useMutation({ ...updateMailSettingsMutation(), onSuccess: saved });
  const test = useMutation(testMailSettingsMutation());
  const clear = useMutation({
    ...deleteMailSettingsMutation(),
    onSuccess: async () => {
      registrationMayChange();
      await qc.invalidateQueries({ queryKey: getMailSettingsQueryKey() });
      const next = qc.getQueryData<Mail>(getMailSettingsQueryKey());
      if (next) {
        setDraft(draftOf(next));
        setVersion(next.version);
      }
      setClearing(false);
      toast(tr('已停用邮件发信'));
    },
  });

  const port = Number(draft.port);
  const portProblem =
    /^\d+$/.test(draft.port) && port >= 1 && port <= 65535 ? undefined : tr('端口为 1 至 65535');
  const body: MailSettingsBody = {
    host: draft.host.trim(),
    port,
    security: draft.security,
    username: draft.username.trim() || undefined,
    password: draft.password ? draft.password : draft.clearPassword ? '' : undefined,
    from: draft.from.trim(),
  };
  const complete = Boolean(body.host && body.from && !portProblem);
  const err = save.error ?? test.error;
  const shown = ['body.host', 'body.port', 'body.from', 'body.password', 'body'];
  const formError =
    err && !(err instanceof ApiError && err.fields.some((f) => shown.includes(f.location)))
      ? errorMessage(err)
      : undefined;
  const keepsPassword = data.has_password && !draft.clearPassword;

  const edit = (next: Partial<Draft>) => {
    save.reset();
    test.reset();
    setDraft((d) => ({ ...d, ...next }));
  };

  // Leaving with changes not yet saved asks first.
  const dirtyRef = useRef(false);
  dirtyRef.current = editable && JSON.stringify(draft) !== JSON.stringify(draftOf(data));
  const blocker = useBlocker({
    shouldBlockFn: ({ current, next }) => dirtyRef.current && current.pathname !== next.pathname,
    enableBeforeUnload: () => dirtyRef.current,
    withResolver: true,
  });

  const disabled = !editable;
  return (
    <InstanceFrame org={org} current="mail" action={!editable && <Tag variant="weak">{tr('只读')}</Tag>}>
      <div className={styles.status}>
        {data.configured ? (
          <>
            <Tag>{tr('已配置')}</Tag>
            <span className={styles.caption}>
              {data.updated_at ? tr('{updatedAt} 更新', { updatedAt: dateTime(data.updated_at) }) : ''}
            </span>
          </>
        ) : (
          <>
            <Tag variant="outline">{tr('未配置')}</Tag>
            <span>{tr('证书到期提醒只发往控制台与 Webhook，不发送邮件')}</span>
          </>
        )}
      </div>
      <form
        className={styles.form}
        onSubmit={(e) => {
          e.preventDefault();
          if (editable && complete)
            save.mutate({ body: { ...body, version } }, { onSuccess: () => toast(tr('已保存邮件发信设置')) });
        }}
      >
        <div className={styles.pair}>
          <Field label={tr('SMTP 服务器')} error={fieldError(save.error ?? test.error, 'body.host')}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                mono
                size="lg"
                placeholder="smtp.example.com"
                autoComplete="off"
                disabled={disabled}
                value={draft.host}
                invalid={invalid}
                aria-describedby={describedBy}
                onChange={(e) => edit({ host: e.target.value })}
              />
            )}
          </Field>
          <Field label={tr('端口')} error={draft.port ? portProblem : undefined}>
            {({ id, describedBy, invalid }) => (
              <Input
                id={id}
                mono
                size="lg"
                inputMode="numeric"
                disabled={disabled}
                value={draft.port}
                invalid={invalid}
                aria-describedby={describedBy}
                onChange={(e) => edit({ port: e.target.value })}
              />
            )}
          </Field>
        </div>
        <div className={styles.fieldBlock}>
          <label className={styles.label} htmlFor={securityId}>
            {tr('加密方式')}
          </label>
          <NativeSelect
            id={securityId}
            disabled={disabled}
            value={draft.security}
            onChange={(e) => {
              const next = e.target.value as Security;
              // A port left at the usual value follows the mode.
              const port = draft.port === String(portOf(draft.security)) ? String(portOf(next)) : draft.port;
              edit({ security: next, port });
            }}
          >
            {securities.map((s) => (
              <option key={s.value} value={s.value}>
                {s.label}
              </option>
            ))}
          </NativeSelect>
        </div>
        <div className={styles.pair}>
          <Field label={tr('用户名')} hint={tr('服务器不要求登录时留空')}>
            {({ id, describedBy }) => (
              <Input
                id={id}
                size="lg"
                autoComplete="off"
                disabled={disabled}
                value={draft.username}
                aria-describedby={describedBy}
                onChange={(e) => edit({ username: e.target.value })}
              />
            )}
          </Field>
          <Field
            label={tr('密码')}
            hint={tr('用系统密钥加密保存，保存后不再显示')}
            error={fieldError(save.error ?? test.error, 'body.password')}
          >
            {({ id, describedBy }) => (
              <Input
                id={id}
                size="lg"
                type="password"
                autoComplete="new-password"
                placeholder={keepsPassword ? tr('已设置，留空保持不变') : undefined}
                disabled={disabled}
                value={draft.password}
                aria-describedby={describedBy}
                onChange={(e) => edit({ password: e.target.value, clearPassword: false })}
              />
            )}
          </Field>
        </div>
        {editable && keepsPassword && !draft.password && (
          <span>
            <Button size="sm" variant="link" onClick={() => edit({ clearPassword: true })}>
              {tr('清除密码')}
            </Button>
          </span>
        )}
        <Field
          label={tr('发件地址')}
          hint={tr('例如 EnvArk <envark@example.com>')}
          error={fieldError(save.error ?? test.error, 'body.from')}
        >
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              autoComplete="off"
              disabled={disabled}
              value={draft.from}
              invalid={invalid}
              aria-describedby={describedBy}
              onChange={(e) => edit({ from: e.target.value })}
            />
          )}
        </Field>
        {editable && (
          <div className={layout.toolbar}>
            {fieldError(test.error, 'body') && (
              <p role="alert" className={layout.errorText}>
                {fieldError(test.error, 'body')}
              </p>
            )}
            {test.isSuccess && (
              <p className={styles.caption}>
                {tr('测试邮件已发往 {email}', { email: me?.user.email ?? '' })}
              </p>
            )}
            {formError && (
              <p role="alert" className={layout.errorText}>
                {formError}
              </p>
            )}
            <span className={layout.spacer} />
            {data.configured && (
              <Button variant="dangerText" onClick={() => setClearing(true)}>
                {tr('停用')}
              </Button>
            )}
            <Button
              variant="secondary"
              disabled={!complete}
              pending={test.isPending}
              onClick={() => test.mutate({ body })}
            >
              {tr('发送测试邮件')}
            </Button>
            <Button type="submit" variant="primary" disabled={!complete} pending={save.isPending}>
              {tr('保存')}
            </Button>
          </div>
        )}
      </form>
      <ConfirmDialog
        open={clearing}
        onOpenChange={setClearing}
        title={tr('停用邮件发信？')}
        description={tr('停用后证书到期提醒只发往控制台与 Webhook，保存的 SMTP 设置与密码一并删除。')}
        confirmLabel={tr('停用')}
        danger
        pending={clear.isPending}
        error={clear.error ? errorMessage(clear.error) : undefined}
        onConfirm={() => clear.mutate({})}
      />
      <ConfirmDialog
        open={blocker.status === 'blocked'}
        onOpenChange={(o) => !o && blocker.reset?.()}
        title={tr('放弃未保存的内容？')}
        description={tr('离开后，已填写的内容不会保留。')}
        confirmLabel={tr('放弃')}
        danger
        onConfirm={() => blocker.proceed?.()}
      />
    </InstanceFrame>
  );
}
