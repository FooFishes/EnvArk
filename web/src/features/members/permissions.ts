import type { CatalogGroup, MetaOutputBody, RolePermissions } from '@/api/gen/types.gen';
import { hasCapability } from '@/features/session/session';
import { tr } from '@/i18n';
import { groupCapability, groupLabels, itemCapability, itemLabels, levelLabels } from './labels';

export type Level = 'none' | 'view' | 'edit';

const rank: Record<Level, number> = { none: 0, view: 1, edit: 2 };

export function level(v: string | undefined): Level {
  return v === 'edit' || v === 'view' ? v : 'none';
}

export const maxLevel = (a: Level, b: Level): Level => (rank[a] >= rank[b] ? a : b);

export const emptyPermissions = (): RolePermissions => ({ groups: {}, items: {} });

export function clonePermissions(p: RolePermissions): RolePermissions {
  return { groups: { ...p.groups }, items: { ...p.items } };
}

/** A settings group as the role editor lists it: only items whose capability is delivered. */
export interface VisibleGroup {
  group: string;
  items: string[];
}

/**
 * The groups and items the role editor shows. Items of capabilities the
 * server has not delivered are hidden; their stored levels are kept as they are.
 */
export function visibleCatalog(catalog: CatalogGroup[], meta: MetaOutputBody | undefined): VisibleGroup[] {
  return catalog
    .filter((g) => g.group !== 'instance')
    .map((g) => ({
      group: g.group,
      items: g.items.map((i) => `${g.group}.${i}`).filter((key) => hasCapability(meta, itemCapability(key))),
    }))
    .filter((g) => g.items.length > 0);
}

export const groupOf = (item: string) => item.split('.')[0] ?? '';

export function groupLevel(p: RolePermissions, group: string): Level {
  return level(p.groups[group]);
}

/** The level an item ends up with: its own or its group's, whichever is higher. */
export function itemLevel(p: RolePermissions, item: string): Level {
  return maxLevel(groupLevel(p, groupOf(item)), level(p.items[item]));
}

/** How one checkbox of the permission table looks. */
export interface Cell {
  checked: boolean;
  indeterminate: boolean;
  /** Locked by 修改 on the same row or by the group above. */
  locked: boolean;
  /** Locked because 修改 on the same row is checked: shows 随「修改」勾选. */
  followsEdit: boolean;
}

export function groupCell(p: RolePermissions, g: VisibleGroup, column: 'view' | 'edit'): Cell {
  const own = groupLevel(p, g.group);
  const items = g.items.map((i) => level(p.items[i]));
  if (column === 'edit') {
    const checked = own === 'edit';
    return {
      checked,
      indeterminate: !checked && items.some((l) => l === 'edit'),
      locked: false,
      followsEdit: false,
    };
  }
  const checked = own !== 'none';
  return {
    checked,
    indeterminate: !checked && items.some((l) => l !== 'none'),
    locked: own === 'edit',
    followsEdit: own === 'edit',
  };
}

export function itemCell(p: RolePermissions, item: string, column: 'view' | 'edit'): Cell {
  const fromGroup = groupLevel(p, groupOf(item));
  const effective = itemLevel(p, item);
  if (column === 'edit') {
    return {
      checked: effective === 'edit',
      indeterminate: false,
      locked: fromGroup === 'edit',
      followsEdit: false,
    };
  }
  const lockedByGroup = fromGroup !== 'none';
  const followsEdit = !lockedByGroup && effective === 'edit';
  return {
    checked: effective !== 'none',
    indeterminate: false,
    locked: lockedByGroup || followsEdit,
    followsEdit,
  };
}

function set(map: Record<string, string>, key: string, l: Level) {
  if (l === 'none') delete map[key];
  else map[key] = l;
}

/**
 * Applies one checkbox. Checking 修改 also grants 查看; unchecking 修改 keeps
 * 查看. Only the clicked key changes, so hidden items stay as stored.
 */
export function toggle(
  p: RolePermissions,
  row: { group: string } | { item: string },
  column: 'view' | 'edit',
  checked: boolean,
): RolePermissions {
  const next = clonePermissions(p);
  const l: Level = column === 'edit' ? (checked ? 'edit' : 'view') : checked ? 'view' : 'none';
  if ('group' in row) set(next.groups, row.group, l);
  else set(next.items, row.item, l);
  return next;
}

/** How many groups and items differ from the stored role. */
export function countChanges(before: RolePermissions, after: RolePermissions): number {
  let n = 0;
  for (const kind of ['groups', 'items'] as const) {
    const keys = new Set([...Object.keys(before[kind]), ...Object.keys(after[kind])]);
    for (const k of keys) if (level(before[kind][k]) !== level(after[kind][k])) n++;
  }
  return n;
}

/**
 * A short summary of a role's settings permissions: 证书 查看，待审批列表处理 修改.
 * Groups and items of capabilities that are not delivered are left out.
 */
export function permissionSummary(p: RolePermissions, meta: MetaOutputBody | undefined): string {
  const parts: string[] = [];
  for (const [g, v] of Object.entries(p.groups)) {
    const l = level(v);
    if (l === 'none' || !hasCapability(meta, groupCapability(g)) || !groupLabels[g]) continue;
    parts.push(tr('{name} {level}', { name: groupLabels[g] ?? g, level: levelLabels[l] ?? l }));
  }
  for (const [item, v] of Object.entries(p.items)) {
    const l = level(v);
    if (l === 'none' || !hasCapability(meta, itemCapability(item)) || !itemLabels[item]) continue;
    // An item at or below its group's level adds nothing.
    if (rank[l] <= rank[groupLevel(p, groupOf(item))]) continue;
    parts.push(tr('{name} {level}', { name: itemLabels[item] ?? item, level: levelLabels[l] ?? l }));
  }
  return parts.join(tr('，'));
}

/** Splits groups into two columns of about the same number of rows. */
export function splitColumns(groups: VisibleGroup[]): [VisibleGroup[], VisibleGroup[]] {
  const total = groups.reduce((n, g) => n + 1 + g.items.length, 0);
  const left: VisibleGroup[] = [];
  let rows = 0;
  let i = 0;
  for (; i < groups.length; i++) {
    const g = groups[i] as VisibleGroup;
    const size = 1 + g.items.length;
    if (left.length > 0 && rows + size / 2 > total / 2) break;
    left.push(g);
    rows += size;
  }
  return [left, groups.slice(i)];
}
