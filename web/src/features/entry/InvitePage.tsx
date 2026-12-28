import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { type ReactNode, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  declineByLinkMutation,
  joinByInvitationMutation,
  logoutMutation,
  registerByInvitationMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { openInvitation } from '@/api/gen/sdk.gen';
import type { LinkInvitationOutputBody, OrgRef } from '@/api/gen/types.gen';
import { grantText } from '@/features/members/labels';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { untilLabel } from '@/lib/format';
import { Button, ConfirmDialog, useToast } from '@/ui';
import { AccountForm } from './AccountForm';
import { resetSessionCache } from './auth';
import { EntryPage, ErrorBanner, entryStyles as styles } from './EntryLayout';

function Heading({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className={styles.heading}>
      <h1 className={styles.title}>{title}</h1>
      {children && <span className={styles.subtitle}>{children}</span>}
    </div>
  );
}

/**
 * 接受邀请: opened from the invitation mail. A person without an account
 * creates one here; one who has an account logs in and joins with it.
 */
export function InvitePage({ token, username }: { token: string; username?: string }) {
  const [declined, setDeclined] = useState(false);
  const { data, error, isPending } = useQuery({
    queryKey: ['invite', token],
    queryFn: async () => (await openInvitation({ body: { token }, throwOnError: true })).data,
    retry: false,
    // Answering uses the invitation up; the page then says so itself.
    staleTime: Number.POSITIVE_INFINITY,
  });

  if (declined)
    return (
      <EntryPage>
        <Heading title={tr('已拒绝邀请')} />
      </EntryPage>
    );
  if (isPending)
    return (
      <EntryPage>
        <Heading title={tr('组织邀请')}>{tr('正在打开')}</Heading>
      </EntryPage>
    );
  if (error || !data) {
    const gone = error instanceof ApiError && error.status === 404;
    return (
      <EntryPage language>
        <Heading title={gone ? tr('邀请已失效') : tr('无法打开链接')}>
          {gone ? tr('邀请已使用、已撤回或已过期，需要邀请人重新发送') : errorMessage(error)}
        </Heading>
      </EntryPage>
    );
  }
  return <Answer token={token} username={username} invitation={data} onDeclined={() => setDeclined(true)} />;
}

function Answer({
  token,
  username,
  invitation: i,
  onDeclined,
}: {
  token: string;
  username?: string;
  invitation: LinkInvitationOutputBody;
  onDeclined: () => void;
}) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  // Whoever has an account with this address most likely wants to use it.
  const [creating, setCreating] = useState(!i.has_account);

  const joined = async (org: OrgRef) => {
    resetSessionCache(qc);
    toast(tr('已加入 {name}', { name: org.name }));
    await navigate({ to: '/' });
  };
  const join = useMutation({ ...joinByInvitationMutation(), onSuccess: joined });
  const register = useMutation({ ...registerByInvitationMutation(), onSuccess: joined });
  const [declining, setDeclining] = useState(false);
  const decline = useMutation({
    ...declineByLinkMutation(),
    onSuccess: onDeclined,
    // The page says what went wrong.
    onError: () => setDeclining(false),
  });
  const login = () => navigate({ to: '/login', search: { redirect: `/invite/${token}` } });
  const logout = useMutation({
    ...logoutMutation(),
    onSuccess: async () => {
      resetSessionCache(qc);
      await login();
    },
  });
  const busy = join.isPending || register.isPending || decline.isPending || logout.isPending;
  const failed = join.error ?? decline.error ?? logout.error;
  const problem =
    failed instanceof ApiError && failed.code === 'not_found' ? tr('邀请已失效') : errorMessage(failed);

  return (
    <EntryPage language>
      <Heading title={tr('加入 {name}', { name: i.org_name })}>
        {i.invited_by
          ? tr('{user} 邀请你加入 {org}', { user: i.invited_by, org: i.org_name })
          : tr('{org} 邀请你加入', { org: i.org_name })}
        {tr('；')}
        {tr('加入后：{grants}', { grants: grantText(i.roles, i.groups) })}
        {tr('；')}
        {tr('{time}失效', { time: untilLabel(i.expires_at) })}
      </Heading>
      {Boolean(failed) && <ErrorBanner>{problem}</ErrorBanner>}
      {username ? (
        <div className={styles.stack}>
          <Button
            variant="primary"
            size="lg"
            pending={join.isPending}
            disabled={busy}
            onClick={() => join.mutate({ body: { token } })}
          >
            {tr('以 {username} 的账号加入', { username })}
          </Button>
          <Button
            variant="secondary"
            size="lg"
            pending={logout.isPending}
            disabled={busy}
            onClick={() => logout.mutate({})}
          >
            {tr('使用其他账号')}
          </Button>
        </div>
      ) : creating ? (
        <>
          <AccountForm
            email={i.email}
            submitLabel={tr('创建账号并加入')}
            pending={register.isPending}
            error={register.error}
            onSubmit={(v) => register.mutate({ body: { token, ...v } })}
          />
          <div className={styles.divider}>{tr('已有账号')}</div>
          <Button variant="secondary" size="lg" disabled={busy} onClick={() => void login()}>
            {tr('登录后加入')}
          </Button>
        </>
      ) : (
        <div className={styles.stack}>
          <Button variant="primary" size="lg" disabled={busy} onClick={() => void login()}>
            {tr('登录后加入')}
          </Button>
          <Button variant="secondary" size="lg" disabled={busy} onClick={() => setCreating(true)}>
            {tr('创建新账号')}
          </Button>
        </div>
      )}
      <div className={styles.links}>
        <Button size="sm" disabled={busy} onClick={() => setDeclining(true)}>
          {tr('拒绝邀请||button')}
        </Button>
      </div>
      <ConfirmDialog
        compact
        open={declining}
        onOpenChange={setDeclining}
        title={tr('拒绝 {name} 的邀请？', { name: i.org_name })}
        description={tr('拒绝后想加入，需要对方重新邀请。')}
        confirmLabel={tr('拒绝||invitation')}
        danger
        pending={decline.isPending}
        onConfirm={() => decline.mutate({ body: { token } })}
      />
    </EntryPage>
  );
}
