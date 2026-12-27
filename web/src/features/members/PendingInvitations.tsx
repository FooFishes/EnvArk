import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import {
  listInvitationsOptions,
  resendInvitationMutation,
  withdrawInvitationMutation,
} from '@/api/gen/@tanstack/react-query.gen';
import { hasCapability } from '@/features/session/session';
import { tr } from '@/i18n';
import { untilLabel } from '@/lib/format';
import { Button, useToast } from '@/ui';
import { invalidateMembers, useMeta } from './access';
import { memberError } from './errors';
import { type InviteLink, InviteLinkDialog } from './InviteLinkDialog';
import { grantText } from './labels';
import styles from './Members.module.css';
import { Avatar, SectionHead } from './ui';

/** People who were invited and have not answered yet, above the users of the organization. */
export function PendingInvitations({ org, canEdit }: { org: string; canEdit: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { data } = useQuery({
    ...listInvitationsOptions({ path: { org } }),
    enabled: hasCapability(useMeta(), 'orgs'),
  });
  const withdraw = useMutation({ ...withdrawInvitationMutation(), onSettled: () => invalidateMembers(qc) });
  const [link, setLink] = useState<InviteLink>();
  const resend = useMutation({
    ...resendInvitationMutation(),
    onSuccess: (i) => {
      void invalidateMembers(qc);
      if (i.token) setLink({ email: i.email ?? '', token: i.token });
      else toast(tr('已重新发送给 {email}', { email: i.email ?? '' }));
    },
  });
  const failed = withdraw.error ?? resend.error;
  const invitations = data?.invitations ?? [];
  if (invitations.length === 0 && !failed) return null;

  return (
    <section className={styles.pending} aria-label={tr('等待接受的邀请')}>
      <SectionHead label={tr('等待接受的邀请（{count}）', { count: invitations.length })} />
      {failed && (
        <p role="alert" className={styles.error}>
          {memberError(failed)}
        </p>
      )}
      <ul>
        {invitations.map(({ username = '', email, ...i }) => (
          <li key={i.id} className={styles.pendingRow}>
            <Avatar name={email ?? username} muted />
            <span className={styles.userText}>
              <span className={styles.name}>{email ?? username}</span>
              <span className={styles.meta}>
                {tr('加入后：{grants}', { grants: grantText(i.roles, i.groups) })}
                {tr('；')}
                {tr('{time}失效', { time: untilLabel(i.expires_at) })}
              </span>
            </span>
            {canEdit && email && (
              <Button
                size="sm"
                aria-label={tr('重新发送给 {email}', { email })}
                pending={resend.isPending && resend.variables?.path.invitation === i.id}
                onClick={() => {
                  withdraw.reset();
                  resend.mutate({ path: { org, invitation: i.id } });
                }}
              >
                {tr('重新发送')}
              </Button>
            )}
            {canEdit && (
              <Button
                size="sm"
                variant="dangerText"
                aria-label={tr('撤回对 {username} 的邀请', { username: email ?? username })}
                pending={withdraw.isPending && withdraw.variables?.path.invitation === i.id}
                onClick={() => {
                  resend.reset();
                  withdraw.mutate(
                    { path: { org, invitation: i.id } },
                    {
                      onSuccess: () =>
                        toast(tr('已撤回对 {username} 的邀请', { username: email ?? username })),
                    },
                  );
                }}
              >
                {tr('撤回')}
              </Button>
            )}
          </li>
        ))}
      </ul>
      <InviteLinkDialog link={link} onClose={() => setLink(undefined)} />
    </section>
  );
}
