import { z } from 'zod';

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
    .max(EMAIL_MAX, `邮箱最多 ${EMAIL_MAX} 个字符`)
    .refine((v) => v === '' || isEmail(v), '邮箱格式不正确');
}
