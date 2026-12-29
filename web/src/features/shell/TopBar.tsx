import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, type LinkProps, useNavigate, useRouter } from '@tanstack/react-router';
import clsx from 'clsx';
import { ArrowLeft, Menu as MenuIcon, Search, WifiOff } from 'lucide-react';
import { Fragment, type MouseEvent, type ReactNode, use, useCallback, useEffect, useState } from 'react';
import { getMeOptions, logoutMutation } from '@/api/gen/@tanstack/react-query.gen';
import { resetSessionCache } from '@/features/entry/auth';
import { InboxBell } from '@/features/inbox/InboxBell';
import { BackupFailureNotice } from '@/features/instance/backup/BackupFailureNotice';
import { tr } from '@/i18n';
import { morphTitle } from '@/lib/morph';
import { stepsOut } from '@/lib/trail';
import { ConfirmDialog, Menu, MenuHeader, MenuItem, MenuSeparator, Reveal } from '@/ui';
import { NavContext } from './AppShell';
import styles from './AppShell.module.css';
import { LanguageItem } from './LanguageMenu';
import { useOffline } from './offline';
import { SearchDialog } from './SearchDialog';
import { VersionNotice } from './VersionNotice';

/** A page above the one on screen, named before its title. */
export interface ParentPage {
  label: string;
  link: LinkProps;
  /** Another view of the page before it, such as the list of one project; back does not lead here. */
  view?: boolean;
}

interface TopBarProps {
  /** The organization the page belongs to; absent on the user's own pages. */
  org?: string;
  /** The page name; on the project page, a menu that switches projects. */
  title: ReactNode;
  /** The pages above this one, from the top; with them comes a button that leads back. */
  parents?: ParentPage[];
  /** Path of this page, when a list item morphs into its title. */
  morph?: string;
  /** Path of this page, when it has further pages of its own that back should skip. */
  page?: string;
}

/**
 * The row above the page: page name, search, notifications and the user menu.
 * Search and notifications are about one organization, so the user's own
 * pages go without; where the menu with the switcher is folded away, the
 * organization's name leads the row.
 * While the server cannot be reached, a notice follows the row; so does one
 * when the latest snapshot failed.
 */
export function TopBar({ org, title, parents = [], morph, page }: TopBarProps) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const offline = useOffline();
  const { data: me } = useQuery(getMeOptions());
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
  const [leaving, setLeaving] = useState(false);
  const logout = useMutation({
    ...logoutMutation(),
    onSettled: async () => {
      // Leave the console first: cleared queries on a mounted page would
      // refetch, fail with 401 and be taken for an expired session.
      await navigate({ to: '/login' });
      resetSessionCache(qc);
    },
  });

  useEffect(() => {
    if (!org) return;
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setSearchOpen(true);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [org, setSearchOpen]);

  const user = me?.user;
  const name = user?.display_name || user?.username || '';
  const initial = (name || '?').slice(0, 1).toUpperCase();
  const orgName = me?.orgs.find((o) => o.slug === org)?.name;

  // Snapshots cover the whole instance: any organization of the user can answer for them.
  const noticeOrg = org ?? me?.orgs[0]?.slug;

  return (
    <>
      <header className={clsx(styles.topbar, parents.length > 0 && styles.nested)}>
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
        {parents.length > 0 && <BackButton parents={parents} page={page} />}
        {orgName && (
          <>
            <span className={styles.crumb}>{orgName}</span>
            <span className={styles.sep} aria-hidden>
              /
            </span>
          </>
        )}
        <h1 className={styles.title}>
          {parents.map((p) => (
            <Fragment key={p.label}>
              <Link {...p.link} className={styles.parent}>
                {p.label}
              </Link>
              <span className={styles.parentSep} aria-hidden>
                /
              </span>
            </Fragment>
          ))}
          {typeof title === 'string' ? (
            <span className={styles.name} {...(morph && morphTitle(morph))}>
              {title}
            </span>
          ) : (
            title
          )}
        </h1>
        <span className={styles.push} />
        {org && (
          <>
            <button type="button" className={styles.search} onClick={() => setSearchOpen(true)}>
              <Search size={15} strokeWidth={2.2} aria-hidden />
              <span className={styles.searchText}>{tr('搜索')}</span>
              <kbd className={styles.kbd}>Ctrl K</kbd>
            </button>
            <InboxBell org={org} />
          </>
        )}
        <Menu
          align="end"
          trigger={
            <button type="button" className={styles.user} aria-label={tr('用户菜单')}>
              {name && <span className={styles.userName}>{name}</span>}
              <span className={styles.avatar}>{initial}</span>
            </button>
          }
        >
          <MenuHeader title={name} sub={user?.email ?? (user?.display_name ? user.username : undefined)} />
          <MenuSeparator />
          <MenuItem onClick={() => navigate({ to: '/profile' })}>{tr('个人设置')}</MenuItem>
          <LanguageItem />
          <MenuSeparator />
          <MenuItem onClick={() => setLeaving(true)}>{tr('退出登录')}</MenuItem>
        </Menu>
        <ConfirmDialog
          open={leaving}
          onOpenChange={setLeaving}
          compact
          danger
          title={tr('确定要退出登录吗？')}
          description={tr('退出后需要重新登录才能继续使用 EnvArk。')}
          confirmLabel={tr('退出登录')}
          pending={logout.isPending}
          onConfirm={() => logout.mutate({})}
        />
        {org && <SearchDialog org={org} open={searchOpen} onOpenChange={setSearchOpen} />}
      </header>
      <VersionNotice />
      <Reveal show={offline}>
        <div role="alert" className={styles.offline}>
          <WifiOff size={15} strokeWidth={2.2} aria-hidden />
          {tr('无法连接服务端')}
        </div>
      </Reveal>
      {noticeOrg && <BackupFailureNotice org={noticeOrg} />}
    </>
  );
}

/**
 * Back to where the user came from, as they left it; to the page above when
 * they came straight here.
 */
function BackButton({ parents, page }: { parents: ParentPage[]; page?: string }) {
  const { history } = useRouter();
  const above = parents.findLast((p) => !p.view) ?? parents[0];
  const back = (e: MouseEvent) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const steps = stepsOut(history, page ?? history.location.pathname);
    if (steps === null) return;
    e.preventDefault();
    history.go(-steps);
  };
  return (
    <Link {...above?.link} className={styles.back} aria-label={tr('返回')} onClick={back} data-back>
      <ArrowLeft size={18} strokeWidth={2} aria-hidden />
    </Link>
  );
}
