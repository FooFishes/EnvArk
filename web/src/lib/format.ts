import { differenceInCalendarDays, differenceInHours, differenceInMinutes, format } from 'date-fns';

/** Empty values are shown as an em dash. */
export const EMPTY = '—';

/** Relative time in Chinese: 刚刚, 5 分钟前, 3 小时前, 3 天前, then a date. */
export function relativeTime(iso: string | Date | null | undefined, now = new Date()): string {
  if (!iso) return EMPTY;
  const t = typeof iso === 'string' ? new Date(iso) : iso;
  const minutes = differenceInMinutes(now, t);
  if (minutes < 1) return '刚刚';
  if (minutes < 60) return `${minutes} 分钟前`;
  const hours = differenceInHours(now, t);
  if (hours < 24) return `${hours} 小时前`;
  const days = differenceInCalendarDays(now, t);
  if (days < 30) return `${days} 天前`;
  return format(t, t.getFullYear() === now.getFullYear() ? 'M 月 d 日' : 'yyyy 年 M 月 d 日');
}

/** Absolute time, e.g. 2026-12-11 14:03. */
export function dateTime(iso: string | Date): string {
  return format(typeof iso === 'string' ? new Date(iso) : iso, 'yyyy-MM-dd HH:mm');
}

/** Absolute time with seconds, for the audit log. */
export function dateTimeSeconds(iso: string | Date): string {
  return format(typeof iso === 'string' ? new Date(iso) : iso, 'yyyy-MM-dd HH:mm:ss');
}

/** Byte sizes in binary units: 512 B, 1.5 KiB, 1 MiB. */
export function bytes(n: number): string {
  if (n < 1024) return `${n} B`;
  const units = ['KiB', 'MiB', 'GiB'];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${Number.isInteger(v) ? v : v.toFixed(1)} ${units[i]}`;
}

/** Folder display: "/" stays "/", others as given. */
export function folderLabel(path: string): string {
  return path;
}

/** Full path of a key inside an environment: /payment/STRIPE_KEY. */
export function keyPath(folder: string, key: string): string {
  return folder === '/' ? `/${key}` : `${folder}/${key}`;
}

/** Time ahead in Chinese: 即将, 40 分钟后, 5 小时后, 18 天后. */
export function untilLabel(iso: string, now = Date.now()): string {
  const minutes = Math.floor((Date.parse(iso) - now) / 60_000);
  if (minutes < 1) return '即将';
  if (minutes < 60) return `${minutes} 分钟后`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时后`;
  return `${Math.floor(hours / 24)} 天后`;
}
