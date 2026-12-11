import { format } from 'date-fns';
import type { Target } from '@/api/gen/types.gen';

export type TargetKind = Target['kind'];

/** The kinds of storage target, in the order the form offers them. */
export const targetKinds: TargetKind[] = ['s3', 'r2', 'webdav', 'local'];

export const kindLabels: Record<TargetKind, string> = {
  s3: 'S3 及兼容存储',
  r2: 'Cloudflare R2',
  webdav: 'WebDAV',
  local: '服务器本地目录',
};

/** A long age key shortened for display: age1qz8x…7k3vx. */
export function shortKey(key: string): string {
  return key.length > 20 ? `${key.slice(0, 8)}…${key.slice(-5)}` : key;
}

/** Day and minute of a snapshot: 12 月 11 日 03:00; other years add the year. */
export function snapshotTime(iso: string, now = new Date()): string {
  const t = new Date(iso);
  return format(t, t.getFullYear() === now.getFullYear() ? 'M 月 d 日 HH:mm' : 'yyyy 年 M 月 d 日 HH:mm');
}

/** The day a key was set: 12 月 1 日. */
export function day(iso: string, now = new Date()): string {
  const t = new Date(iso);
  return format(t, t.getFullYear() === now.getFullYear() ? 'M 月 d 日' : 'yyyy 年 M 月 d 日');
}
