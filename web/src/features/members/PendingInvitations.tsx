import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { listInvitationsOptions, withdrawInvitationMutation } from '@/api/gen/@tanstack/react-query.gen';
import { hasCapability } from '@/features/session/session';
import { tr } from '@/i18n';
import { untilLabel } from '@/lib/format';
import { Button, useToast } from '@/ui';
import { invalidateMembers, useMeta } from './access';
import { memberError } from './errors';
import { grantText } from './labels';
import styles from './Members.module.css';
import { Avatar, SectionHead } from './ui';

/** Users who were invited and have not answered yet, above the users of the organization. */
export function PendingInvitations({ org, canEdit }: { org: string; canEdit: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { data } = useQuery({
    ...listInvitationsOptions({ path: { org } }),
    enabled: hasCapability(useMeta(), 'orgs'),
  });
  const withdraw = useMutation({ ...withdrawInvitationMutation(), onSettled: () => invalidateMembers(qc) });
  const invitations = data?.invitations ?? [];
  if (invitations.length === 0 && !withdraw.error) return null;

  return (
    <section className={styles.pending} aria-label={tr('等待接受的邀请')}>
      <SectionHead label={tr('等待接受的邀请（{count}）', { count: invitations.length })} />
      {withdraw.error && (
        <p role="alert" className={styles.error}>
          {memberError(withdraw.error)}
        </p>
      )}
      <ul>
        {invitations.map((i) => (
          <li key={i.id} className={styles.pendingRow}>
            <Avatar name={i.username} muted />
            <span className={styles.userText}>
              <span className={styles.name}>{i.username}</span>
              <span className={styles.meta}>
                {tr('加入后：{grants}', { grants: grantText(i.roles, i.groups) })}
                {tr('；')}
                {tr('{time}失效', { time: untilLabel(i.expires_at) })}
              </span>
            </span>
            {canEdit && (
              <Button
                size="sm"
                variant="dangerText"
                aria-label={tr('撤回对 {username} 的邀请', { username: i.username })}
                pending={withdraw.isPending && withdraw.variables?.path.invitation === i.id}
                onClick={() =>
                  withdraw.mutate(
                    { path: { org, invitation: i.id } },
                    { onSuccess: () => toast(tr('已撤回对 {username} 的邀请', { username: i.username })) },
                  )
                }
              >
                {tr('撤回')}
              </Button>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
