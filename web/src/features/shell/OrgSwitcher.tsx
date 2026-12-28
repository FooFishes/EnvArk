import { useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { ChevronsUpDown, Plus } from 'lucide-react';
import { type KeyboardEvent, useState } from 'react';
import { getMeOptions, getMetaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { useMyInvitations } from '@/features/home/Invitations';
import { NewOrgDialog } from '@/features/home/NewOrgDialog';
import { canCreateOrg } from '@/features/session/session';
import { tr } from '@/i18n';
import {
  Menu,
  MenuItem,
  MenuLabel,
  MenuList,
  MenuSeparator,
  menuStyles,
  OrgTile,
  SearchInput,
  UserTile,
} from '@/ui';
import styles from './AppShell.module.css';

/** With more organizations than this, the menu can search them. */
const MANY = 8;

/** The search box is ready to type in as the menu opens; on a touch screen the keyboard would cover the list. */
function focusSearch(el: HTMLElement | null) {
  if (!el || window.matchMedia?.('(pointer: coarse)').matches) return;
  // After the menu has taken the focus itself.
  const frame = requestAnimationFrame(() => el.querySelector('input')?.focus({ preventScroll: true }));
  return () => cancelAnimationFrame(frame);
}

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
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const searchable = orgs.length > MANY;
  const q = query.trim().toLowerCase();
  const shown = q ? orgs.filter((o) => o.name.toLowerCase().includes(q)) : orgs;
  // The organization's own link opens the first menu the user sees there.
  const enter = (slug: string) => navigate({ to: '/o/$org', params: { org: slug } });

  const change = (o: boolean) => {
    setOpen(o);
    if (o) setQuery('');
  };

  const onSearchKey = (e: KeyboardEvent) => {
    // Keep typing in the search box instead of jumping between items.
    if (!['ArrowDown', 'ArrowUp', 'Escape', 'Tab'].includes(e.key)) e.stopPropagation();
    // Enter also ends the input of Chinese; that one chooses nothing.
    if (e.key !== 'Enter' || e.nativeEvent.isComposing) return;
    e.preventDefault();
    const first = shown[0];
    if (!q || !first) return;
    change(false);
    void enter(first.slug);
  };

  return (
    <>
      <Menu
        open={open}
        onOpenChange={change}
        width={260}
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
            <ChevronsUpDown size={14} strokeWidth={2} aria-hidden />
          </button>
        }
      >
        {searchable && (
          <div ref={focusSearch} className={menuStyles.search}>
            <SearchInput
              aria-label={tr('搜索组织')}
              placeholder={tr('搜索组织')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={onSearchKey}
            />
          </div>
        )}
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
            {/* The search box says it already. */}
            {!searchable && <MenuLabel>{tr('组织||many')}</MenuLabel>}
          </>
        )}
        <MenuList>
          {shown.map((o) => (
            <MenuItem
              key={o.slug}
              current={o.slug === org}
              icon={<OrgTile name={o.name} size={20} />}
              onClick={() => enter(o.slug)}
            >
              <span className={styles.orgName}>{o.name}</span>
            </MenuItem>
          ))}
        </MenuList>
        {shown.length === 0 && orgs.length > 0 && <p className={styles.noOrg}>{tr('没有匹配的组织')}</p>}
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
