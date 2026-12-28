import { useQuery } from '@tanstack/react-query';
import {
  getBackupStatusOptions,
  getMeOptions,
  getMetaOptions,
  getOrgAccessOptions,
  listApprovalRequestsOptions,
  listCertificatesOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { ApprovalRequestView, CertSummary, Failure } from '@/api/gen/types.gen';
import { POLL_MS, useApprovalSummary } from '@/features/approvals/access';
import { useCertTabs } from '@/features/certs/access';
import { hasCapability, permission } from '@/features/session/session';
import { useReadMarks } from './read';

export type NotificationKind = 'certificate' | 'approval' | 'backup';

interface Base {
  /** Changes when there is something new to say, so that it counts as unread again. */
  id: string;
  /** Harm is near or done: comes first, in red. */
  urgent: boolean;
}

export type Notification = Base &
  (
    | { kind: 'certificate'; cert: CertSummary }
    | { kind: 'approval'; request: ApprovalRequestView }
    | { kind: 'backup'; failures: Failure[] }
  );

export type InboxItem = Notification & { unread: boolean };

/** Days before expiry from which a certificate is urgent. */
const URGENT_DAYS = 7;
const REFRESH_MS = 5 * 60_000;

/** An expiring certificate speaks up again a week before, a day before and once expired. */
function stage(c: CertSummary): string {
  if (c.status === 'expired') return 'expired';
  if (c.days_left <= 1) return '1';
  return c.days_left <= URGENT_DAYS ? '7' : 'soon';
}

function fromCertificates(certs: CertSummary[]): Notification[] {
  return certs
    .filter((c) => c.status === 'expiring' || c.status === 'expired')
    .sort((a, b) => a.days_left - b.days_left || a.name.localeCompare(b.name))
    .map((cert) => ({
      kind: 'certificate',
      id: `certificate:${cert.id}:${cert.version}:${stage(cert)}`,
      urgent: cert.status === 'expired' || cert.days_left <= URGENT_DAYS,
      cert,
    }));
}

function fromBackup(failures: Failure[]): Notification[] {
  const at = failures.map((f) => f.started_at).sort();
  return [{ kind: 'backup', id: `backup:${at.at(-1) ?? ''}`, urgent: true, failures }];
}

/**
 * What waits for the user, from what the console already knows: certificates
 * about to expire or expired, requests they may approve, and a failed
 * snapshot. A notification leaves once its cause is gone; there is no history.
 */
export function useInbox(org: string) {
  const { data: me } = useQuery(getMeOptions());
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access, isLoading: accessLoading } = useQuery(getOrgAccessOptions({ path: { org } }));
  const { hosted } = useCertTabs(org);
  const certs = useQuery({
    ...listCertificatesOptions({ path: { org } }),
    enabled: hosted,
    refetchInterval: REFRESH_MS,
  });
  const { data: summary, isLoading: summaryLoading } = useApprovalSummary(
    org,
    hasCapability(meta, 'approvals'),
  );
  const approves = Boolean(summary?.decide);
  const requests = useQuery({
    ...listApprovalRequestsOptions({ path: { org }, query: { view: 'pending' } }),
    enabled: approves,
    refetchInterval: POLL_MS,
  });
  const seesBackup = hasCapability(meta, 'backup') && permission(access, 'instance.backup') !== 'none';
  const backup = useQuery({
    ...getBackupStatusOptions({ path: { org } }),
    enabled: seesBackup,
    refetchInterval: REFRESH_MS,
  });

  const all: Notification[] = [
    ...(seesBackup && backup.data?.failed ? fromBackup(backup.data.failures ?? []) : []),
    ...(hosted ? fromCertificates(certs.data?.certificates ?? []) : []),
    ...(approves ? (requests.data?.requests ?? []) : []).map(
      (request): Notification => ({
        kind: 'approval',
        id: `approval:${request.number}`,
        urgent: false,
        request,
      }),
    ),
  ];
  const { read, markRead } = useReadMarks(org, me?.user.username ?? '');
  const items: InboxItem[] = [...all.filter((n) => n.urgent), ...all.filter((n) => !n.urgent)].map((n) => ({
    ...n,
    unread: !read.has(n.id),
  }));
  return {
    items,
    unread: items.filter((n) => n.unread).length,
    /** The first answers are still on their way. */
    loading: accessLoading || summaryLoading || certs.isLoading || requests.isLoading || backup.isLoading,
    markRead: (id: string) => markRead([id]),
    markAllRead: () => markRead(all.map((n) => n.id)),
  };
}
