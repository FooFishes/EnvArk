import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { ApiError } from '@/api/client';
import {
  acceptInvitationMutation,
  declineInvitationMutation,
  getMeQueryKey,
  getMetaOptions,
  listMyInvitationsOptions,
  listMyInvitationsQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { MeOutputBody, MyInvitation } from '@/api/gen/types.gen';
import { grantText } from '@/features/members/labels';
import { hasCapability } from '@/features/session/session';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { untilLabel } from '@/lib/format';
import { Button, ConfirmDialog, layout, OrgTile, useToast } from '@/ui';
import styles from './Home.module.css';

/** The invitations waiting for the user's answer. */
export function useMyInvitations(): MyInvitation[] {
  const { data: meta } = useQuery(getMetaOptions());
  const { data } = useQuery({ ...listMyInvitationsOptions(), enabled: hasCapability(meta, 'orgs') });
  return data?.invitations ?? [];
}

/** The organizations that invited the user; joining is their own choice. */
export function Invitations() {
  const invitations = useMyInvitations();
  // Kept here: the row goes when the invitation turns out to be withdrawn or expired.
  const [problem, setProblem] = useState<string>();
  if (invitations.length === 0 && !problem) return null;
  return (
    <section className={styles.invitations} aria-label={tr('组织邀请')}>
      {problem && (
        <p role="alert" className={`${layout.errorText} ${styles.problem}`}>
          {problem}
        </p>
      )}
      <ul className={styles.list}>
        {invitations.map((i) => (
          <InvitationRow key={i.id} invitation={i} onProblem={setProblem} />
        ))}
      </ul>
    </section>
  );
}

function InvitationRow({
  invitation: i,
  onProblem,
}: {
  invitation: MyInvitation;
  onProblem: (text: string | undefined) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const [declining, setDeclining] = useState(false);
  // Also after a failure: the invitation may have been withdrawn meanwhile.
  const onSettled = () => void qc.invalidateQueries({ queryKey: listMyInvitationsQueryKey() });
  const onMutate = () => onProblem(undefined);
  const onError = (err: unknown) =>
    onProblem(
      err instanceof ApiError && err.code === 'not_found'
        ? tr('{name} 的邀请已撤回或失效', { name: i.org_name })
        : errorMessage(err),
    );
  const accept = useMutation({
    ...acceptInvitationMutation(),
    onSuccess: (org) => {
      qc.setQueryData<MeOutputBody>(getMeQueryKey(), (me) => me && { ...me, orgs: [...me.orgs, org] });
      void qc.invalidateQueries({ queryKey: getMeQueryKey() });
      toast(tr('已加入 {name}', { name: org.name }));
    },
    onMutate,
    onError,
    onSettled,
  });
  const decline = useMutation({
    ...declineInvitationMutation(),
    onSuccess: () => toast(tr('已拒绝 {name} 的邀请', { name: i.org_name })),
    onMutate,
    onError,
    // A failure shows above the invitations, so the question goes either way.
    onSettled: () => {
      setDeclining(false);
      onSettled();
    },
  });
  const path = { invitation: i.id };
  const busy = accept.isPending || decline.isPending;

  return (
    <li className={styles.invitation}>
      <OrgTile name={i.org_name} size={36} />
      <span className={styles.invitationText}>
        <span className={styles.invitationTitle}>
          {i.invited_by
            ? tr('{user} 邀请你加入 {org}', { user: i.invited_by, org: i.org_name })
            : tr('{org} 邀请你加入', { org: i.org_name })}
        </span>
        <span className={styles.invitationMeta}>
          <span>{grantText(i.roles, i.groups)}</span>
          <span>{tr('{time}失效', { time: untilLabel(i.expires_at) })}</span>
        </span>
      </span>
      <span className={styles.answers}>
        <Button
          aria-label={tr('拒绝 {name} 的邀请', { name: i.org_name })}
          disabled={busy}
          onClick={() => setDeclining(true)}
        >
          {tr('拒绝||invitation')}
        </Button>
        <Button
          className={styles.join}
          aria-label={tr('加入 {name}', { name: i.org_name })}
          disabled={busy}
          pending={accept.isPending}
          onClick={() => accept.mutate({ path })}
        >
          {tr('加入')}
        </Button>
      </span>
      <ConfirmDialog
        compact
        open={declining}
        onOpenChange={setDeclining}
        title={tr('拒绝 {name} 的邀请？', { name: i.org_name })}
        description={tr('拒绝后想加入，需要对方重新邀请。')}
        confirmLabel={tr('拒绝||invitation')}
        danger
        pending={decline.isPending}
        onConfirm={() => decline.mutate({ path })}
      />
    </li>
  );
}
