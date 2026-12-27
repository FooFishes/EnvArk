import { format } from 'date-fns';
import type { HistoryItem, RollbackChange } from '@/api/gen/types.gen';
import { tr } from '@/i18n';

/** A point in time in history: 12 月 3 日 18:47, with the year when it is not this year. */
export function pointInTime(iso: string, now = new Date()): string {
  const t = new Date(iso);
  return format(
    t,
    t.getFullYear() === now.getFullYear() ? tr('M 月 d 日 HH:mm') : tr('yyyy 年 M 月 d 日 HH:mm'),
  );
}

export const opLabels: Record<HistoryItem['op'], string> = {
  create: tr('新增'),
  update: tr('修改'),
  delete: tr('删除'),
  rollback: tr('回滚'),
};

export const rollbackChangeLabels: Record<RollbackChange['change'], string> = {
  restore: tr('恢复'),
  update: tr('修改'),
  delete: tr('删除'),
  restore_folder: tr('恢复文件夹'),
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
