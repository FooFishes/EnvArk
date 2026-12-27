import type { MetaOutputBody, OrgAccessOutputBody, PolicyGrant } from '@/api/gen/types.gen';
import { groupPermission, hasCapability, permission } from '@/features/session/session';
import { orgSettingItems, visibleOrgSettings } from '@/features/shell/access';
import { tr } from '@/i18n';

export interface VisibleMenu {
  label: string;
  /** The user can look but not change anything there. */
  readOnly: boolean;
}

/**
 * The sidebar menus a user sees, from their settings permissions and path
 * policies. Follows the same rules as the sidebar: menus of capabilities the
 * server has not delivered stay hidden.
 */
export function visibleMenus(
  permissions: Record<string, string>,
  policies: PolicyGrant[],
  meta: MetaOutputBody | undefined,
): VisibleMenu[] {
  const access: OrgAccessOutputBody = { name: '', slug: '', permissions };
  const cap = (c: string) => hasCapability(meta, c);
  const group = (g: string) => groupPermission(access, g);
  const out: VisibleMenu[] = [];

  const projects = permission(access, 'secrets.projects');
  const secrets = cap('secrets') && (policies.length > 0 || projects !== 'none');
  if (secrets) {
    const writes = policies.some((p) => p.actions.some((a) => a !== 'list' && a !== 'read'));
    out.push({ label: tr('密钥'), readOnly: !writes && projects !== 'edit' });
  }
  const bySettings = (label: string, capability: string, g: string) => {
    const l = group(g);
    if (cap(capability) && l !== 'none') out.push({ label, readOnly: l === 'view' });
  };
  bySettings(tr('证书'), 'certificates', 'certificates');
  bySettings('KMS', 'kms', 'kms');
  bySettings(tr('同步与轮换'), 'sync', 'sync');
  const kms = cap('kms') && group('kms') !== 'none';
  if (cap('approvals') && (secrets || kms))
    out.push({ label: tr('审批'), readOnly: group('approvals') === 'view' });
  const logs = permission(access, 'audit.logs');
  if (cap('audit') && logs !== 'none') out.push({ label: tr('审计日志'), readOnly: logs === 'view' });
  bySettings(tr('成员与权限'), 'members', 'members');
  const settings = visibleOrgSettings(meta, access);
  if (cap('org_settings') && settings.size > 0) {
    const editable = orgSettingItems.some(
      (s) => settings.has(s.key) && permission(access, s.item) === 'edit',
    );
    out.push({ label: tr('组织设置'), readOnly: !editable });
  }
  bySettings(tr('实例设置'), 'instance_settings', 'instance');
  return out;
}
