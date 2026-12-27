import { useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { ChevronsUpDown, Plus } from 'lucide-react';
import { useState } from 'react';
import { getMeOptions, getMetaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { useMyInvitations } from '@/features/home/Invitations';
import { NewOrgDialog } from '@/features/home/NewOrgDialog';
import { canCreateOrg } from '@/features/session/session';
import { tr } from '@/i18n';
import { Menu, MenuItem, MenuLabel, MenuSeparator, OrgTile, UserTile } from '@/ui';
import styles from './AppShell.module.css';

/**
 * At the top of the menu: whose pages are open, and the way to the others.
 * The user comes first, then every organization they belong to.
 */
export function OrgSwitcher({ org }: { org?: string }) {
  const navigate = useNavigate();
  const { data: me } = useQuery(getMeOptions());
  const { data: meta } = useQuery(getMetaOptions());
  const [creating, setCreating] = useState(false);
  const user = me?.user.display_name || me?.user.username || '';
  const orgs = me?.orgs ?? [];
  const name = org ? (orgs.find((o) => o.slug === org)?.name ?? '') : user;
  const create = canCreateOrg(meta, me);
  const invited = useMyInvitations().length;

  return (
    <>
      <Menu
        trigger={
          <button
            type="button"
            className={styles.switcher}
            aria-label={
              invited
                ? tr('{name}，切换组织，{count} 个组织邀请', { name, count: invited })
                : tr('{name}，切换组织', { name })
            }
          >
            {org ? <OrgTile name={name} /> : <UserTile name={name} />}
            <span className={styles.switcherName}>{name}</span>
            {/* On the user's own pages the menu entry shows the number. */}
            {org && invited > 0 && <span className={styles.invited} aria-hidden />}
            <ChevronsUpDown size={14} strokeWidth={2} aria-hidden />
          </button>
        }
      >
        <MenuItem
          current={!org}
          icon={<UserTile name={user} size={20} />}
          onClick={() => navigate({ to: '/' })}
        >
          <span className={styles.orgName}>{tr('个人总览')}</span>
          {invited > 0 && (
            <span className={styles.count}>
              <span aria-hidden>{invited}</span>
              <span className="sr-only">{tr('，{count} 个组织邀请', { count: invited })}</span>
            </span>
          )}
        </MenuItem>
        {orgs.length > 0 && (
          <>
            <MenuSeparator />
            <MenuLabel>{tr('组织||many')}</MenuLabel>
          </>
        )}
        {orgs.map((o) => (
          <MenuItem
            key={o.slug}
            current={o.slug === org}
            icon={<OrgTile name={o.name} size={20} />}
            // The organization's own link opens the first menu the user sees there.
            onClick={() => navigate({ to: '/o/$org', params: { org: o.slug } })}
          >
            <span className={styles.orgName}>{o.name}</span>
          </MenuItem>
        ))}
        {create && (
          <>
            <MenuSeparator />
            <MenuItem
              tone="quiet"
              icon={<Plus size={20} strokeWidth={1.6} aria-hidden />}
              onClick={() => setCreating(true)}
            >
              {tr('新建组织')}
            </MenuItem>
          </>
        )}
      </Menu>
      {create && <NewOrgDialog open={creating} onOpenChange={setCreating} />}
    </>
  );
}
