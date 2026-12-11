import type { MetaOutputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { hasCapability, permission } from '@/features/session/session';

/**
 * Organization settings items, each with the settings item that grants it and
 * the capability that must be delivered for it to show.
 */
export const orgSettingItems = [
  { key: 'file_size_limit', item: 'secrets.file_size_limit', capability: 'secrets' },
  { key: 'expiry_reminders', item: 'certificates.expiry_reminders', capability: 'certificates' },
] as const;

export type OrgSettingKey = (typeof orgSettingItems)[number]['key'];

/** The settings items the caller may see: delivered by the server and granted at least view. */
export function visibleOrgSettings(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
): Set<OrgSettingKey> {
  return new Set(
    orgSettingItems
      .filter((s) => hasCapability(meta, s.capability) && permission(access, s.item) !== 'none')
      .map((s) => s.key),
  );
}

/** Whether 组织设置 has at least one item the caller may see. */
export function canViewOrgSettings(
  meta: MetaOutputBody | undefined,
  access: OrgAccessOutputBody | undefined,
): boolean {
  return visibleOrgSettings(meta, access).size > 0;
}
