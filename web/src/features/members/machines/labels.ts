import { differenceInCalendarDays } from 'date-fns';
import type { AppRole } from '@/api/gen/types.gen';

export const GITHUB_ISSUER = 'https://token.actions.githubusercontent.com';

/** The audience a pipeline asks its OIDC token for unless told otherwise. */
export const DEFAULT_AUDIENCE = 'envark';

export const machineKindLabels: Record<'approle' | 'oidc', string> = {
  approle: 'AppRole',
  oidc: 'OIDC 信任规则',
};

export const providerLabels: Record<'github' | 'custom', string> = {
  github: 'GitHub Actions',
  custom: '其他 OIDC 签发方',
};

/** AppRoles that expire within this many days are flagged in the list. */
export const EXPIRY_WARNING_DAYS = 30;

/** Status of an AppRole: what the list and the detail page show. */
export function appRoleStatus(r: AppRole, now = new Date()): { label: string; tone: 'ok' | 'soon' | 'bad' } {
  if (r.status === 'expired') return { label: '已过期', tone: 'bad' };
  if (r.status === 'exhausted') return { label: '续期次数已用完', tone: 'bad' };
  const days = differenceInCalendarDays(new Date(r.expires_at), now);
  if (days <= EXPIRY_WARNING_DAYS)
    return { label: days <= 0 ? '今天到期' : `${days} 天后到期`, tone: 'soon' };
  return { label: '正常', tone: 'ok' };
}

/** Branch patterns as one line: main、release/*. */
export const branchesText = (branches: string[]) => branches.join('、');

/** Splits typed branches on commas, 、 and whitespace. */
export function splitList(text: string): string[] {
  return text
    .split(/[\s,，、]+/)
    .map((x) => x.trim())
    .filter(Boolean);
}
