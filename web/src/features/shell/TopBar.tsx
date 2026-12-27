import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { ChevronDown, Menu as MenuIcon, Search, WifiOff } from 'lucide-react';
import { type ReactNode, use, useCallback, useEffect, useState } from 'react';
import { getMeOptions, getOrgAccessOptions, logoutMutation } from '@/api/gen/@tanstack/react-query.gen';
import { InboxBell } from '@/features/inbox/InboxBell';
import { BackupFailureNotice } from '@/features/instance/backup/BackupFailureNotice';
import { tr } from '@/i18n';
import { Menu, MenuHeader, MenuItem, MenuSeparator, Reveal } from '@/ui';
import { NavContext } from './AppShell';
import styles from './AppShell.module.css';
import { LanguageItem } from './LanguageMenu';
import { useOffline } from './offline';
import { SearchDialog } from './SearchDialog';
import { VersionNotice } from './VersionNotice';

interface TopBarProps {
  org: string;
  /** The page name; on the project page, a menu that switches projects. */
  title: ReactNode;
}

/**
 * The row above the page: organization, page name, search, notifications and the user menu.
 * While the server cannot be reached, a notice follows the row; so does one
 * when the latest snapshot failed.
 */
export function TopBar({ org, title }: TopBarProps) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const offline = useOffline();
  const { data: me } = useQuery(getMeOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const nav = use(NavContext);
  const setNavOpen = nav?.setOpen;
  const [searchOpen, setSearch] = useState(false);
  // The search dialog would open under the unfolded menu.
  const setSearchOpen = useCallback(
    (open: boolean) => {
      if (open) setNavOpen?.(false);
      setSearch(open);
    },
    [setNavOpen],
  );
  const logout = useMutation({
    ...logoutMutation(),
    onSettled: async () => {
      // Leave the console first: cleared queries on a mounted page would
      // refetch, fail with 401 and be taken for an expired session.
      await navigate({ to: '/login' });
      qc.clear();
    },
  });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setSearchOpen(true);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [setSearchOpen]);

  const user = me?.user;
  const name = user?.display_name || user?.username || '';
  const initial = (name || '?').slice(0, 1).toUpperCase();
  const orgName = access?.name ?? me?.orgs.find((o) => o.slug === org)?.name ?? '';

  return (
    <>
      <header className={styles.topbar}>
        {nav && (
          <button
            ref={nav.toggleRef}
            type="button"
            className={styles.menuButton}
            aria-label={tr('菜单')}
            aria-expanded={nav.open}
            aria-controls="app-nav"
            onClick={() => nav.setOpen(!nav.open)}
          >
            <MenuIcon size={18} strokeWidth={2} aria-hidden />
          </button>
        )}
        <Menu
          trigger={
            <button
              type="button"
              className={styles.crumb}
              aria-label={tr('{orgName}，切换组织', { orgName })}
            >
              {orgName}
              <ChevronDown size={14} strokeWidth={2.2} className="popup-chevron" aria-hidden />
            </button>
          }
        >
          {me?.orgs.map((o) => (
            <MenuItem
              key={o.slug}
              current={o.slug === org}
              // The organization's own link opens the first menu the user sees there.
              onClick={() => navigate({ to: '/o/$org', params: { org: o.slug } })}
            >
              {o.name}
            </MenuItem>
          ))}
        </Menu>
        <span className={styles.sep} aria-hidden>
          /
        </span>
        <h1 className={styles.title}>{title}</h1>
        <button type="button" className={styles.search} onClick={() => setSearchOpen(true)}>
          <Search size={15} strokeWidth={2.2} aria-hidden />
          <span className={styles.searchText}>{tr('搜索')}</span>
          <kbd className={styles.kbd}>Ctrl K</kbd>
        </button>
        <InboxBell org={org} />
        <Menu
          align="end"
          trigger={
            <button type="button" className={styles.avatar} aria-label={tr('用户菜单')}>
              {initial}
            </button>
          }
        >
          <MenuHeader title={name} sub={user?.email ?? (user?.display_name ? user.username : undefined)} />
          <MenuSeparator />
          <MenuItem onClick={() => navigate({ to: '/o/$org/profile', params: { org } })}>
            {tr('个人设置')}
          </MenuItem>
          <LanguageItem />
          <MenuSeparator />
          <MenuItem onClick={() => logout.mutate({})}>{tr('退出登录')}</MenuItem>
        </Menu>
        <SearchDialog org={org} open={searchOpen} onOpenChange={setSearchOpen} />
      </header>
      <VersionNotice />
      <Reveal show={offline}>
        <div role="alert" className={styles.offline}>
          <WifiOff size={15} strokeWidth={2.2} aria-hidden />
          {tr('无法连接服务端')}
        </div>
      </Reveal>
      <BackupFailureNotice org={org} />
    </>
  );
}
