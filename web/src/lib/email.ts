import { z } from 'zod';
import { tr } from '@/i18n';

/** The longest email the server takes. */
export const EMAIL_MAX = 254;

/** The server's check (instance.ValidEmail): an @ and no whitespace. */
export function isEmail(v: string): boolean {
  return v.includes('@') && !/\s/.test(v);
}

/** A form field for an email that may be left empty; the value is trimmed. */
export function optionalEmail() {
  return z
    .string()
    .trim()
    .max(EMAIL_MAX, tr('邮箱最多 {max} 个字符', { max: EMAIL_MAX }))
    .refine((v) => v === '' || isEmail(v), tr('邮箱格式不正确'));
}
