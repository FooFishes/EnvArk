import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { KeyRound } from 'lucide-react';
import { useId, useState } from 'react';
import {
  deleteIdentityProviderMutation,
  getOrgAccessOptions,
  listIdentityProvidersOptions,
  listIdentityProvidersQueryKey,
  listLoginProvidersQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { IdentityProvider, ProviderUser } from '@/api/gen/types.gen';
import { ListPager, useListState } from '@/features/lists/list';
import { paginate } from '@/features/members/ui';
import { useReauth } from '@/features/project/Reauth';
import { permission } from '@/features/session/session';
import { dateTime, EMPTY, relativeTime } from '@/lib/format';
import { Button, ConfirmDialog, EmptyState, layout, SearchInput, Tag, useToast } from '@/ui';
import { InstanceFrame } from '../InstanceFrame';
import { removeError } from './errors';
import styles from './Idp.module.css';
import { IdpDialog } from './IdpDialog';

function matches(text: string, p: IdentityProvider): boolean {
  const q = text.trim().toLowerCase();
  if (!q) return true;
  return [p.name, p.issuer, p.client_id].some((v) => v.toLowerCase().includes(q));
}

/** 身份提供方: the OIDC providers users can log in through. */
export function IdpPage({ org }: { org: string }) {
  const filterId = useId();
  const { data } = useSuspenseQuery(listIdentityProvidersOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const canEdit = permission(access, 'instance.idp') === 'edit';
  const list = useListState();
  // The box keeps its own text so typing never waits for the address.
  const [text, setText] = useState(list.q);
  const [editing, setEditing] = useState<IdentityProvider | 'new' | null>(null);
  const [removing, setRemoving] = useState<IdentityProvider | null>(null);
  const available = Boolean(data.callback_url);

  const shown = data.providers.filter((p) => matches(text, p));
  const page = paginate(shown, list.page);
  const action = canEdit ? (
    <Button variant="primary" disabled={!available} onClick={() => setEditing('new')}>
      新增身份提供方
    </Button>
  ) : (
    <Tag variant="weak">只读</Tag>
  );

  return (
    <InstanceFrame org={org} current="idp" action={action}>
      {!available && (
        <p role="status" className={styles.notice}>
          服务端未设置 ENVARK_PUBLIC_URL，单点登录与 Passkey 都不可用，也不能新增身份提供方
        </p>
      )}
      {data.providers.length === 0 ? (
        <EmptyState
          icon={<KeyRound size={20} strokeWidth={2} />}
          title="暂无身份提供方"
          text="接入 OIDC 身份提供方后，用户可以在登录页面通过它登录"
        />
      ) : (
        <>
          <div className={styles.toolbar}>
            <label className="sr-only" htmlFor={filterId}>
              筛选身份提供方
            </label>
            <SearchInput
              id={filterId}
              className={styles.filter}
              placeholder="筛选身份提供方"
              autoComplete="off"
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                list.setQuery(e.target.value);
              }}
            />
            <span className={layout.muted}>{shown.length} 个身份提供方</span>
          </div>
          <div className={styles.scroll}>
            <table className={clsx(layout.table, styles.table)}>
              <thead>
                <tr>
                  <th scope="col" className={styles.w20}>
                    名称
                  </th>
                  <th scope="col" className={styles.w8}>
                    协议
                  </th>
                  <th scope="col" className={styles.w30}>
                    Issuer
                  </th>
                  <th scope="col" className={styles.w16}>
                    Client ID
                  </th>
                  <th scope="col" className={styles.w14}>
                    最后修改
                  </th>
                  <th scope="col" className={styles.w12}>
                    <span className="sr-only">操作</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {page.rows.map((p) => (
                  <tr key={p.id}>
                    <th scope="row">
                      <span className={styles.name}>{p.name}</span>
                      <span className={styles.meta}>
                        使用 {p.name} 登录，{p.user_count} 名用户
                      </span>
                    </th>
                    <td>
                      <Tag variant="weak">OIDC</Tag>
                    </td>
                    <td className={styles.mono} title={p.issuer}>
                      {p.issuer}
                    </td>
                    <td className={styles.mono} title={p.client_id}>
                      {p.client_id}
                    </td>
                    <td>
                      <time dateTime={p.updated_at} title={dateTime(p.updated_at)}>
                        {relativeTime(p.updated_at)}
                      </time>
                      <span className={styles.meta}>{p.updated_by ?? EMPTY}</span>
                    </td>
                    <td className={styles.actions}>
                      {canEdit && (
                        <>
                          <Button
                            size="sm"
                            variant="ghost"
                            aria-label={`修改 ${p.name}`}
                            disabled={!available}
                            onClick={() => setEditing(p)}
                          >
                            修改
                          </Button>
                          <Button
                            size="sm"
                            variant="dangerText"
                            aria-label={`移除 ${p.name}`}
                            onClick={() => setRemoving(p)}
                          >
                            移除
                          </Button>
                        </>
                      )}
                    </td>
                  </tr>
                ))}
                {shown.length === 0 && (
                  <tr>
                    <td colSpan={6} className={layout.muted}>
                      没有匹配的身份提供方
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
            <ListPager page={page.current} pages={page.pages} onPage={list.setPage} />
          </div>
        </>
      )}
      {canEdit && (
        <>
          <IdpDialog
            open={editing !== null}
            provider={editing === 'new' || editing === null ? undefined : editing}
            callbackUrl={data.callback_url}
            onOpenChange={(o) => !o && setEditing(null)}
          />
          <RemoveIdpDialog org={org} provider={removing} onClose={() => setRemoving(null)} />
        </>
      )}
    </InstanceFrame>
  );
}

/** 移除身份提供方: typed confirmation, and a recent verification of the administrator. */
function RemoveIdpDialog({
  org,
  provider,
  onClose,
}: {
  org: string;
  provider: IdentityProvider | null;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const { guard, dialog } = useReauth();
  const remove = useMutation(deleteIdentityProviderMutation());
  const [error, setError] = useState<string>();

  const close = () => {
    setError(undefined);
    remove.reset();
    onClose();
  };

  const confirm = async () => {
    if (!provider) return;
    const p = provider;
    setError(undefined);
    try {
      const done = await guard(`移除身份提供方 ${p.name}`, async () => {
        await remove.mutateAsync({ path: { id: p.id } });
        void qc.invalidateQueries({ queryKey: listIdentityProvidersQueryKey() });
        void qc.invalidateQueries({ queryKey: listLoginProvidersQueryKey() });
        toast(`已移除身份提供方 ${p.name}`);
        close();
      });
      // While the identity is being confirmed, the confirmation steps aside.
      if (!done) onClose();
    } catch (err) {
      setError(removeError(err));
    }
  };

  const name = provider?.name ?? '';
  const users = provider?.user_count ?? 0;
  const description =
    users > 0
      ? `通过 ${name} 登录的 ${users} 名用户将无法登录，登录页面不再显示「使用 ${name} 登录」。`
      : `登录页面不再显示「使用 ${name} 登录」。`;

  return (
    <>
      <ConfirmDialog
        open={provider !== null}
        onOpenChange={(o) => !o && close()}
        title={`移除身份提供方 ${name}？`}
        description={description}
        confirmLabel="移除"
        confirmName={name}
        danger
        pending={remove.isPending}
        error={error}
        onConfirm={() => void confirm()}
      >
        {provider && provider.users.length > 0 && <ProviderUsers org={org} users={provider.users} />}
      </ConfirmDialog>
      {dialog}
    </>
  );
}

/** The users who log in through a provider, each linked to the page where their login method changes. */
function ProviderUsers({ org, users }: { org: string; users: ProviderUser[] }) {
  const headId = useId();
  return (
    <section className={styles.users} aria-labelledby={headId}>
      <h3 id={headId} className={styles.usersHead}>
        先在用户详情页更换这些用户的登录方式
      </h3>
      <ul className={styles.userList}>
        {users.map((u) => (
          <li key={`${u.org?.slug ?? ''}/${u.username}`} className={styles.user}>
            {u.org ? (
              <Link
                to="/o/$org/members/users/$user"
                params={{ org: u.org.slug, user: u.username }}
                className={styles.userLink}
              >
                {u.username}
              </Link>
            ) : (
              <span className={styles.userName}>{u.username}</span>
            )}
            <span className={styles.userMeta}>
              {[u.display_name, u.org && u.org.slug !== org ? u.org.name : undefined]
                .filter(Boolean)
                .join('，') || EMPTY}
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
