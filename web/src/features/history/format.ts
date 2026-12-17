import { format } from 'date-fns';
import type { HistoryItem, RollbackChange } from '@/api/gen/types.gen';

/** A point in time in history: 12 月 3 日 18:47, with the year when it is not this year. */
export function pointInTime(iso: string, now = new Date()): string {
  const t = new Date(iso);
  return format(t, t.getFullYear() === now.getFullYear() ? 'M 月 d 日 HH:mm' : 'yyyy 年 M 月 d 日 HH:mm');
}

export const opLabels: Record<HistoryItem['op'], string> = {
  create: '新增',
  update: '修改',
  delete: '删除',
  rollback: '回滚',
};

export const rollbackChangeLabels: Record<RollbackChange['change'], string> = {
  restore: '恢复',
  update: '修改',
  delete: '删除',
  restore_folder: '恢复文件夹',
};

/** Whether a key path matches the folder and key-name filters. */
export function matches(folder: string, key: string, filter: { folder?: string; q?: string }): boolean {
  if (filter.folder && folder !== filter.folder) return false;
  if (filter.q && !key.toLowerCase().includes(filter.q.toLowerCase())) return false;
  return true;
}

/** Reads a text search param; an empty one counts as absent. */
export function readText(v: unknown): string | undefined {
  return typeof v === 'string' && v !== '' ? v : undefined;
}
