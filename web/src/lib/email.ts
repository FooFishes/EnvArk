import { z } from 'zod';
import { tr } from '@/i18n';

/** The longest email the server takes. */
export const EMAIL_MAX = 254;

const NAME = "[\\p{L}\\p{M}\\p{N}!#$%&'*+/=?^_{|}~`\\-]+";
const LABEL = '[\\p{L}\\p{N}](?:[\\p{L}\\p{M}\\p{N}\\-]*[\\p{L}\\p{M}\\p{N}])?';
const EMAIL = new RegExp(`^(${NAME}(?:\\.${NAME})*)@((?:${LABEL}\\.)+${LABEL})$`, 'u');

/** The server's check (instance.ValidEmail): one name, one @ and a domain of at least two labels. */
export function isEmail(v: string): boolean {
  const [, name = '', domain = ''] = EMAIL.exec(v) ?? [];
  const labels = domain.split('.');
  return (
    name !== '' &&
    [...v].length <= EMAIL_MAX &&
    [...name].length <= 64 &&
    labels.every((l) => [...l].length <= 63) &&
    // 10.0.0.1 is an address, not a domain.
    !/^\d+$/.test(labels.at(-1) ?? '')
  );
}

/** A form field for an email that may be left empty; the value is trimmed. */
export function optionalEmail() {
  return z
    .string()
    .trim()
    .max(EMAIL_MAX, tr('邮箱最多 {max} 个字符', { max: EMAIL_MAX }))
    .refine((v) => v === '' || isEmail(v), tr('邮箱格式不正确'));
}
