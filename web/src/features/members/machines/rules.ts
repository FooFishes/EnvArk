import { z } from 'zod';
import { tr } from '@/i18n';

/** The server's rules for machine identity fields, checked before sending. */

export const NAME_RULE = tr('小写字母、数字与连字符（-），最多 63 个字符');

export const nameSchema = z
  .string()
  .trim()
  .min(1, tr('名称不能为空'))
  .max(63, tr('名称最多 63 个字符'))
  .regex(/^[a-z0-9][a-z0-9-]*$/, tr('仅限{rule}', { rule: NAME_RULE }));

export const MAX_BRANCHES = 20;

/** A branch name, optionally ending in * to match every branch with that prefix. */
export const validBranch = (b: string) =>
  b !== '' && b.length <= 255 && !/[\s~^:?[\\]/.test(b) && !b.replace(/\*$/, '').includes('*');

/** owner/repo, or group/subgroup/project on GitLab. */
export const validRepository = (r: string) =>
  r.length <= 255 &&
  r.split('/').length >= 2 &&
  r.split('/').every((p) => p !== '' && p !== '.' && p !== '..' && /^[A-Za-z0-9._-]+$/.test(p));

/** An https issuer URL without a trailing slash, or null. */
export function normalizeIssuer(raw: string): string | null {
  const s = raw.trim().replace(/\/$/, '');
  try {
    const u = new URL(s);
    if (u.protocol !== 'https:' || !u.host || u.username || u.password || u.search || u.hash) return null;
    return s.length <= 255 ? s : null;
  } catch {
    return null;
  }
}
