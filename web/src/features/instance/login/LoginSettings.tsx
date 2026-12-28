import { useMutation, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { X } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import {
  getLoginSettingsOptions,
  getLoginSettingsQueryKey,
  getMetaQueryKey,
  getRegistrationSettingsOptions,
  getRegistrationSettingsQueryKey,
  listInstanceAdminsQueryKey,
  listLoginProvidersQueryKey,
  updateLoginSettingsMutation,
  updateRegistrationSettingsMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { UpdateLoginSettingsInputBody } from '@/api/gen/types.gen';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { useReauth } from '@/features/project/Reauth';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { ChipInput, layout, Switch, useToast } from '@/ui';
import styles from './Login.module.css';

type Policy = Omit<UpdateLoginSettingsInputBody, 'version'>;

/** What the login page offers without a mail server or a public address. */
type Missing = 'mail_not_configured' | 'public_url_missing' | undefined;

/**
 * 实例设置 / 登录与注册: the ways of logging in, for every organization, and who
 * gets an account without an invitation. Every change is saved at once.
 */
export function LoginSettings({ org }: { org: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { data } = useSuspenseQuery(getLoginSettingsOptions());
  const { data: registration } = useSuspenseQuery(getRegistrationSettingsOptions());
  const { guard, dialog } = useReauth();
  const save = useMutation(updateLoginSettingsMutation());
  const [error, setError] = useState<unknown>();

  const register = useMutation({
    ...updateRegistrationSettingsMutation(),
    onSuccess: (next) => {
      qc.setQueryData(getRegistrationSettingsQueryKey(), next);
      // The login page offers 注册 by what the instance metadata says.
      void qc.invalidateQueries({ queryKey: getMetaQueryKey() });
      toast(next.open ? tr('已开放注册') : tr('已关闭注册'));
    },
    onError: () => void qc.invalidateQueries({ queryKey: getRegistrationSettingsQueryKey() }),
  });

  const change = async (next: Partial<Policy>, message: string) => {
    const { password, sso, passkey, email_link, allowed_domains, version } = data;
    setError(undefined);
    try {
      await guard(tr('修改登录设置'), async () => {
        const saved = await save.mutateAsync({
          body: { password, sso, passkey, email_link, allowed_domains, ...next, version },
        });
        qc.setQueryData(getLoginSettingsQueryKey(), saved);
        void qc.invalidateQueries({ queryKey: listLoginProvidersQueryKey() });
        void qc.invalidateQueries({ queryKey: listInstanceAdminsQueryKey() });
        toast(message);
      });
    } catch (err) {
      setError(err);
      void qc.invalidateQueries({ queryKey: getLoginSettingsQueryKey() });
    }
  };

  const method = (key: 'password' | 'sso' | 'passkey' | 'email_link', label: string, note?: ReactNode) => (
    <Setting
      label={label}
      note={note}
      checked={data[key]}
      disabled={save.isPending || (key === 'email_link' && !data.email_link && Boolean(data.missing))}
      onChange={(on) =>
        void change(
          { [key]: on },
          on ? tr('已允许{name}登录', { name: label }) : tr('已停用{name}登录', { name: label }),
        )
      }
    />
  );

  return (
    <InstanceFrame org={org} current="login">
      <div className={styles.page}>
        <section className={styles.section} aria-label={tr('登录方式')}>
          <h2 className={styles.title}>{tr('登录方式')}</h2>
          {error !== undefined && (
            <p role="alert" className={layout.errorText}>
              {errorMessage(error)}
            </p>
          )}
          <div className={styles.rows}>
            {method('password', tr('密码'), data.password ? undefined : tr('实例管理员仍可使用密码登录'))}
            {method('sso', tr('单点登录'))}
            {method('passkey', 'Passkey')}
            {method('email_link', tr('邮件链接'), <MissingNote org={org} missing={data.missing} />)}
          </div>
        </section>
        <section className={styles.section} aria-label={tr('新账号')}>
          <h2 className={styles.title}>{tr('新账号')}</h2>
          {register.isError && (
            <p role="alert" className={layout.errorText}>
              {errorMessage(register.error)}
            </p>
          )}
          <div className={styles.rows}>
            <Domains
              domains={data.allowed_domains}
              disabled={save.isPending}
              onChange={(allowed_domains) => void change({ allowed_domains }, tr('已修改邮箱域名'))}
            />
            <Setting
              label={tr('开放注册')}
              note={
                registration.missing ? (
                  <MissingNote org={org} missing={registration.missing} />
                ) : registration.open ? (
                  tr('任何人都可以用邮箱注册账号；注册后不属于任何组织，加入组织仍需要邀请')
                ) : undefined
              }
              checked={registration.open}
              disabled={register.isPending || (!registration.open && Boolean(registration.missing))}
              onChange={(open) => register.mutate({ body: { open, version: registration.version } })}
            />
          </div>
        </section>
      </div>
      {dialog}
    </InstanceFrame>
  );
}

/** What a setting that mails links still lacks. */
function MissingNote({ org, missing }: { org: string; missing: Missing }) {
  if (missing === 'mail_not_configured')
    return (
      <>
        {tr('需要先配置邮件发信')}
        <Link to="/o/$org/instance/mail" params={{ org }} className={styles.link}>
          {tr('配置邮件发信')}
        </Link>
      </>
    );
  if (missing === 'public_url_missing') return tr('需要先在服务端设置公开地址 ENVARK_PUBLIC_URL');
  return null;
}

function Setting({
  label,
  note,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  note?: ReactNode;
  checked: boolean;
  disabled: boolean;
  onChange: (on: boolean) => void;
}) {
  return (
    <div className={styles.row}>
      <div className={styles.text}>
        <span className={styles.label} aria-hidden>
          {label}
        </span>
        <span className={styles.note}>{note}</span>
      </div>
      <Switch checked={checked} disabled={disabled} label={label} hideLabel onCheckedChange={onChange} />
    </div>
  );
}

const DOMAIN = /^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

/** The email domains whose people get an account at their first single sign-on. */
function Domains({
  domains,
  disabled,
  onChange,
}: {
  domains: string[];
  disabled: boolean;
  onChange: (domains: string[]) => void;
}) {
  const id = useId();
  const [draft, setDraft] = useState('');
  const [problem, setProblem] = useState<string>();

  const commit = () => {
    const domain = draft.trim().replace(/^@/, '').toLowerCase();
    if (!domain) return setDraft('');
    if (!DOMAIN.test(domain)) return setProblem(messageFor('invalid_domain'));
    setDraft('');
    if (!domains.includes(domain)) onChange([...domains, domain]);
  };

  return (
    <div className={styles.row}>
      <div className={styles.text}>
        <label className={styles.label} htmlFor={id}>
          {tr('自动创建账号的邮箱域名')}
        </label>
        <div className={styles.chips}>
          {domains.map((d) => (
            <span key={d} className={styles.chip}>
              {d}
              <button
                type="button"
                className={styles.remove}
                aria-label={tr('移除 {username}', { username: d })}
                disabled={disabled}
                onClick={() => onChange(domains.filter((x) => x !== d))}
              >
                <X size={12} strokeWidth={2.6} aria-hidden />
              </button>
            </span>
          ))}
          <ChipInput
            id={id}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            placeholder="example.com"
            invalid={Boolean(problem)}
            disabled={disabled}
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              setProblem(undefined);
            }}
            onCommit={commit}
            onCancel={() => {
              setDraft('');
              setProblem(undefined);
            }}
          />
        </div>
        {problem && <span className={styles.problem}>{problem}</span>}
      </div>
    </div>
  );
}
