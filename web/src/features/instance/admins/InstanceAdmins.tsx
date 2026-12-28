import { useMutation, useQuery, useQueryClient, useSuspenseQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { type FormEvent, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  getOrgAccessOptions,
  grantInstanceAdminMutation,
  listInstanceAdminsOptions,
  listInstanceAdminsQueryKey,
  revokeInstanceAdminMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import type { InstanceAdmin } from '@/api/gen/types.gen';
import { ListPager, ListSearch, useList } from '@/features/lists/list';
import { useReauth } from '@/features/project/Reauth';
import { permission } from '@/features/session/session';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { EMPTY } from '@/lib/format';
import { Button, CancelButton, ConfirmDialog, Dialog, Field, Input, layout, Tag, useToast } from '@/ui';
import { InstanceFrame } from '../InstanceFrame';
import styles from '../idp/Idp.module.css';

/** 实例管理员: who manages the instance settings, at least one who can log in. */
export function InstanceAdmins({ org }: { org: string }) {
  const { data } = useSuspenseQuery(listInstanceAdminsOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const canEdit = permission(access, 'instance.admins') === 'edit';
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<InstanceAdmin | null>(null);
  const { verifyFirst, dialog: reauthDialog } = useReauth();
  const active = data.admins.filter((a) => a.can_log_in).length;
  const list = useList(data.admins, (a) => [a.username, a.display_name, a.email]);

  const action = canEdit ? (
    <Button variant="primary" onClick={() => void verifyFirst(tr('添加实例管理员'), () => setAdding(true))}>
      {tr('添加实例管理员')}
    </Button>
  ) : (
    <Tag variant="weak">{tr('只读')}</Tag>
  );

  return (
    <InstanceFrame org={org} current="admins" action={action}>
      <div className={styles.toolbar}>
        <ListSearch inline label={tr('搜索实例管理员')} value={list.q} onChange={list.setQuery} />
        <span className={layout.muted}>{tr('{count} 名实例管理员', { count: list.matched.length })}</span>
      </div>
      <div className={styles.scroll}>
        <table className={clsx(layout.table, styles.table)}>
          <thead>
            <tr>
              <th scope="col" className={styles.w30}>
                {tr('用户名')}
              </th>
              <th scope="col" className={styles.w30}>
                {tr('邮箱')}
              </th>
              <th scope="col" className={styles.w16}>
                {tr('状态')}
              </th>
              <th scope="col" className={styles.w12}>
                <span className="sr-only">{tr('操作')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {list.rows.map((a) => {
              const last = a.can_log_in && active <= 1;
              return (
                <tr key={a.id}>
                  <th scope="row">
                    <span className={styles.name}>
                      {a.username} {a.you && <Tag variant="weak">{tr('你')}</Tag>}
                    </span>
                    {a.display_name !== a.username && <span className={styles.meta}>{a.display_name}</span>}
                  </th>
                  <td>{a.email ?? EMPTY}</td>
                  <td>{a.disabled ? <Tag variant="outline">{tr('已停用')}</Tag> : tr('正常')}</td>
                  <td className={styles.actions}>
                    {canEdit && (
                      <Button
                        size="sm"
                        variant="dangerText"
                        aria-label={tr('移除 {username}', { username: a.username })}
                        disabled={last}
                        title={last ? tr('至少保留一名能登录的实例管理员') : undefined}
                        onClick={() => setRemoving(a)}
                      >
                        {tr('移除')}
                      </Button>
                    )}
                  </td>
                </tr>
              );
            })}
            {list.matched.length === 0 && (
              <tr>
                <td colSpan={4} className={layout.muted}>
                  {tr('没有匹配的实例管理员')}
                </td>
              </tr>
            )}
          </tbody>
        </table>
        <ListPager page={list.current} pages={list.pages} onPage={list.setPage} />
      </div>
      {canEdit && (
        <>
          <AddAdminDialog open={adding} onClose={() => setAdding(false)} />
          <RemoveAdminDialog admin={removing} onClose={() => setRemoving(null)} />
          {reauthDialog}
        </>
      )}
    </InstanceFrame>
  );
}

/** Text under the username field for the codes the server puts there. */
function usernameError(err: unknown): string | undefined {
  if (!(err instanceof ApiError)) return undefined;
  const code = err.field('body.username')?.code;
  if (code === 'not_found') return tr('用户不存在');
  if (code === 'user_disabled') return tr('用户已停用');
  return undefined;
}

function AddAdminDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { guard, dialog } = useReauth();
  const grant = useMutation(grantInstanceAdminMutation());
  const [username, setUsername] = useState('');
  const [empty, setEmpty] = useState(false);
  const [error, setError] = useState<unknown>();

  const close = () => {
    setUsername('');
    setEmpty(false);
    setError(undefined);
    grant.reset();
    onClose();
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const name = username.trim();
    if (!name) {
      setEmpty(true);
      return;
    }
    setError(undefined);
    try {
      const done = await guard(tr('添加实例管理员 {name}', { name }), async () => {
        await grant.mutateAsync({ body: { username: name } });
        void qc.invalidateQueries({ queryKey: listInstanceAdminsQueryKey() });
        toast(tr('已添加实例管理员 {name}', { name }));
        close();
      });
      if (!done) onClose();
    } catch (err) {
      setError(err);
    }
  };

  const fieldError = empty ? tr('不能为空') : usernameError(error);
  const formError = error && !usernameError(error) ? errorMessage(error) : undefined;
  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(o) => !o && close()}
        title={tr('添加实例管理员')}
        width={480}
        onSubmit={(e) => void submit(e)}
        actions={
          <>
            <CancelButton onClick={close} />
            <Button type="submit" variant="primary" size="lg" pending={grant.isPending}>
              {tr('添加')}
            </Button>
          </>
        }
      >
        {formError && (
          <p role="alert" className={layout.errorText}>
            {formError}
          </p>
        )}
        <Field label={tr('用户名')} error={fieldError}>
          {({ id, describedBy, invalid }) => (
            <Input
              id={id}
              size="lg"
              autoComplete="off"
              aria-describedby={describedBy}
              invalid={invalid}
              value={username}
              onChange={(e) => {
                setUsername(e.target.value);
                setEmpty(false);
                setError(undefined);
              }}
            />
          )}
        </Field>
      </Dialog>
      {dialog}
    </>
  );
}

function RemoveAdminDialog({ admin, onClose }: { admin: InstanceAdmin | null; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { guard, dialog } = useReauth();
  const revoke = useMutation(revokeInstanceAdminMutation());
  const [error, setError] = useState<string>();

  const close = () => {
    setError(undefined);
    revoke.reset();
    onClose();
  };

  const confirm = async () => {
    if (!admin) return;
    const a = admin;
    setError(undefined);
    try {
      const done = await guard(tr('移除实例管理员 {username}', { username: a.username }), async () => {
        await revoke.mutateAsync({ path: { user: a.username } });
        void qc.invalidateQueries({ queryKey: listInstanceAdminsQueryKey() });
        toast(tr('已移除实例管理员 {username}', { username: a.username }));
        close();
      });
      if (!done) onClose();
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  const name = admin?.username ?? '';
  return (
    <>
      <ConfirmDialog
        open={admin !== null}
        onOpenChange={(o) => !o && close()}
        title={tr('移除实例管理员 {name}？', { name })}
        description={
          admin?.you ? tr('你将无法再打开实例设置。') : tr('{name} 将无法再打开实例设置。', { name })
        }
        confirmLabel={tr('移除')}
        danger
        pending={revoke.isPending}
        error={error}
        onConfirm={() => void confirm()}
      />
      {dialog}
    </>
  );
}
