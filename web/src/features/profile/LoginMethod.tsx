import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useLocation } from '@tanstack/react-router';
import { LockKeyhole } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  getMeQueryKey,
  listLoginProvidersOptions,
  removePasswordMutation,
  startIdentityBindingMutation,
  unbindIdentityMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { User } from '@/api/gen/types.gen';
import { browser } from '@/features/entry/auth';
import { IdpIcon } from '@/features/session/IdpIcon';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Button, ConfirmDialog, layout, useToast } from '@/ui';
import { PasswordSetting } from './PasswordForm';
import styles from './Profile.module.css';
import { ReauthDialog } from './ReauthDialog';

const isReauth = (err: unknown) => err instanceof ApiError && err.code === 'reauth_required';

interface Method {
  id: string;
  name: string;
}

/** What is given up: the password, or the identity at a provider. */
type Removal = 'password' | Method;

/**
 * 登录方式: the password and every identity provider of the instance. Any of
 * them logs the same account in; the server keeps the last one.
 */
export function LoginMethod({ user }: { user: User }) {
  const headingId = useId();
  const qc = useQueryClient();
  const toast = useToast();
  const href = useLocation({ select: (l) => l.href });
  const { data: login } = useQuery(listLoginProvidersOptions());
  const [removing, setRemoving] = useState<Removal | null>(null);
  /** What waits for a verification. */
  const [reauthing, setReauthing] = useState<{ run: () => void } | null>(null);

  // The provider's page takes over; the console comes back at /auth/oidc/callback.
  const bind = useMutation({
    ...startIdentityBindingMutation(),
    onSuccess: (res) => browser.assign(res.authorization_url),
    onError: (err, sent) => setReauthing(isReauth(err) ? { run: () => bind.mutate(sent) } : null),
  });

  const done = (message: string) => {
    setRemoving(null);
    setReauthing(null);
    void qc.invalidateQueries({ queryKey: getMeQueryKey() });
    toast(message);
  };
  const refused = (what: Removal) => (err: unknown) => {
    // Failures show in the confirmation, also after a verification.
    setRemoving(isReauth(err) ? null : what);
    setReauthing(isReauth(err) ? { run: () => give(what) } : null);
  };
  const removePassword = useMutation(removePasswordMutation());
  const unbind = useMutation(unbindIdentityMutation());

  function give(what: Removal) {
    const onError = refused(what);
    if (what === 'password') removePassword.mutate({}, { onSuccess: () => done(tr('已移除密码')), onError });
    else
      unbind.mutate(
        { path: { provider: what.id } },
        { onSuccess: () => done(tr('已解绑 {name}', { name: what.name })), onError },
      );
  }

  function reset() {
    bind.reset();
    removePassword.reset();
    unbind.reset();
  }

  if (!login) return null;
  // Instance administrators may use a password whatever the instance allows, and keep theirs.
  const passwordOn = login.password || user.is_instance_admin;
  // While single sign-on is off no provider is offered, but what is bound can still be unbound.
  const offered = new Set(login.providers.map((p) => p.id));
  const providers: Method[] = [...login.providers, ...user.identities.filter((i) => !offered.has(i.id))];
  const removeError = removePassword.error ?? unbind.error;
  const binding = bind.isPending || bind.isSuccess;

  return (
    <section className={styles.section} aria-labelledby={headingId}>
      <h2 id={headingId} className={styles.sectionTitle}>
        {tr('登录方式')}
      </h2>
      <ul className={styles.tiles}>
        {(passwordOn || user.has_password) && (
          <Tile
            icon={<LockKeyhole size={18} strokeWidth={1.8} className={styles.tileIcon} aria-hidden />}
            name={tr('密码')}
            meta={!passwordOn ? tr('已停用') : user.has_password ? tr('已设置') : tr('未设置')}
          >
            {user.has_password && !user.is_instance_admin && (
              <Button
                size="sm"
                variant="dangerText"
                aria-label={tr('移除密码')}
                onClick={() => setRemoving('password')}
              >
                {tr('移除')}
              </Button>
            )}
            {passwordOn && <PasswordSetting user={user} />}
          </Tile>
        )}
        {providers.map((p) => {
          const bound = user.identities.find((i) => i.id === p.id);
          const on = offered.has(p.id);
          return (
            <Tile
              key={p.id}
              icon={
                <span className={styles.tileLogo}>
                  <IdpIcon name={p.name} />
                </span>
              }
              name={p.name}
              meta={!bound ? tr('未绑定') : on ? bound.email || tr('已绑定') : tr('已停用')}
            >
              {bound ? (
                <Button
                  size="sm"
                  variant="dangerText"
                  aria-label={tr('解绑 {name}', { name: p.name })}
                  onClick={() => setRemoving(p)}
                >
                  {tr('解绑')}
                </Button>
              ) : (
                <Button
                  size="sm"
                  className={styles.bind}
                  aria-label={tr('绑定 {name}', { name: p.name })}
                  pending={binding && bind.variables?.path.provider === p.id}
                  disabled={binding}
                  onClick={() => bind.mutate({ path: { provider: p.id }, body: { redirect: href } })}
                >
                  {tr('绑定')}
                </Button>
              )}
            </Tile>
          );
        })}
      </ul>
      {bind.error && !isReauth(bind.error) && (
        <p role="alert" className={layout.errorText}>
          {errorMessage(bind.error)}
        </p>
      )}
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(o) => {
          if (o) return;
          setRemoving(null);
          reset();
        }}
        title={
          removing === null || removing === 'password'
            ? tr('移除密码？')
            : tr('解绑 {name}？', { name: removing.name })
        }
        description={
          removing === null || removing === 'password'
            ? tr('移除后不能再用密码登录，其他浏览器上的登录将退出')
            : tr('解绑后不能再通过 {name} 登录，其他浏览器上的登录将退出', { name: removing.name })
        }
        confirmLabel={removing === null || removing === 'password' ? tr('移除') : tr('解绑')}
        danger
        pending={removePassword.isPending || unbind.isPending}
        error={removeError && !isReauth(removeError) ? errorMessage(removeError) : undefined}
        onConfirm={() => removing && give(removing)}
      />
      <ReauthDialog
        open={reauthing !== null}
        onOpenChange={(o) => {
          if (o) return;
          setReauthing(null);
          reset();
        }}
        description={tr('距上次验证已超过 10 分钟，修改登录方式前需重新验证')}
        onVerified={() => reauthing?.run()}
      />
    </section>
  );
}

function Tile({
  icon,
  name,
  meta,
  children,
}: {
  icon: ReactNode;
  name: string;
  meta: string;
  children: ReactNode;
}) {
  return (
    <li className={styles.tile}>
      {icon}
      <div className={styles.tileText}>
        <span className={styles.tileName} title={name}>
          {name}
        </span>
        <span className={styles.tileMeta}>
          <span className={styles.tileMetaText} title={meta}>
            {meta}
          </span>
        </span>
      </div>
      {children}
    </li>
  );
}
