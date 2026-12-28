import { useIsFetching, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useRouterState } from '@tanstack/react-router';
import {
  Bell,
  Building2,
  FileBadge,
  KeyRound,
  LayoutList,
  type LucideIcon,
  RefreshCw,
  ScrollText,
  Server,
  ShieldCheck,
  Stamp,
  UserRound,
  Users,
} from 'lucide-react';
import { createContext, type ReactNode, type RefObject, useEffect, useRef, useState } from 'react';
import {
  getMetaOptions,
  getMetaQueryKey,
  getOrgAccessOptions,
  listProjectsOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import { onSealed, onSessionExpired } from '@/api/query';
import { useApprovalSummary } from '@/features/approvals/access';
import { useMyInvitations } from '@/features/home/Invitations';
import { useInbox } from '@/features/inbox/notifications';
import { hasCapability } from '@/features/session/session';
import { tr } from '@/i18n';
import { useGlide } from '@/lib/glide';
import { CapText, Count, LoadingLine, layout, Mark, Wordmark } from '@/ui';
import styles from './AppShell.module.css';
import { visibleMenus } from './menus';
import { OrgSwitcher } from './OrgSwitcher';

interface NavEntry {
  to: string;
  label: string;
  icon: LucideIcon;
  /** What the icon does when pointed at: a key turns, a stamp comes down. */
  move?: 'turn' | 'spin' | 'press' | 'unroll' | 'ring';
  /** Starts a new group in the menu. */
  group?: boolean;
  visible: boolean;
  /** Items waiting, such as requests for approval; shown when above zero. */
  count?: number;
  /** Shows a dot in place of the number. */
  dot?: boolean;
  /** The count for screen readers. */
  countLabel?: string;
  /** Other pages that belong to the entry, such as 私有 CA under 证书. */
  also?: string[];
}

/** True below an AppShell or PersonalShell; error pages use it to avoid drawing a second frame. */
export const ShellContext = createContext(false);

interface NavControl {
  open: boolean;
  setOpen: (open: boolean) => void;
  /** The top bar's menu button, which gets focus back when the menu closes. */
  toggleRef: RefObject<HTMLButtonElement | null>;
}

/** Opens the menu below 1024px, where it is folded away; null outside an AppShell. */
export const NavContext = createContext<NavControl | null>(null);

/** A menu entry; the highlight glides to the entry of the page being opened. */
function NavItem({ entry, gap, current }: { entry: NavEntry; gap: boolean; current: boolean }) {
  const ref = useGlide<HTMLAnchorElement>(current, 'nav');
  const Icon = entry.icon;
  return (
    <Link
      ref={ref}
      to={entry.to}
      className={`${styles.item} ${gap ? styles.group : ''}`}
      aria-current={current ? 'page' : undefined}
    >
      <Icon size={17} strokeWidth={1.8} data-move={entry.move ?? 'lift'} aria-hidden />
      <CapText>{entry.label}</CapText>
      {Boolean(entry.count) && (
        <>
          {entry.dot ? (
            <span className={styles.dot} aria-hidden />
          ) : (
            <span className={styles.count} aria-hidden>
              <Count value={entry.count ?? 0} />
            </span>
          )}
          <span className="sr-only">{entry.countLabel}</span>
        </>
      )}
    </Link>
  );
}

/** Another page, or the first data of this one, is on its way. */
function Progress() {
  const routing = useRouterState({ select: (s) => s.status === 'pending' });
  const first = useIsFetching({ predicate: (q) => q.state.status === 'pending' });
  return <LoadingLine active={routing || first > 0} />;
}

/** The page frame: the menu island on the left, the page on the right. */
function Frame({ org, entries, children }: { org?: string; entries: NavEntry[]; children: ReactNode }) {
  const navigate = useNavigate();
  const path = useRouterState({ select: (s) => s.location.pathname });
  // The whole address, search included, to come back to after signing in again.
  const href = useRouterState({ select: (s) => s.location.href });
  const [navOpen, setNavOpen] = useState(false);
  const [navPath, setNavPath] = useState(path);
  const navRef = useRef<HTMLElement>(null);
  const toggleRef = useRef<HTMLButtonElement>(null);

  // Opening another page folds the menu away again.
  if (navPath !== path) {
    setNavPath(path);
    setNavOpen(false);
  }

  useEffect(() => {
    if (!navOpen) return;
    navRef.current?.querySelector<HTMLElement>('a')?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      setNavOpen(false);
      toggleRef.current?.focus();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [navOpen]);

  const qc = useQueryClient();
  useEffect(
    () =>
      onSealed(() => {
        // The meta of before still says unsealed.
        qc.removeQueries({ queryKey: getMetaQueryKey() });
        void navigate({ to: '/unseal' });
      }),
    [navigate, qc],
  );

  useEffect(
    () =>
      onSessionExpired(() => {
        if (path === '/login' || path.startsWith('/login/')) return;
        void navigate({ to: '/login', search: { redirect: href } });
      }),
    [navigate, path, href],
  );

  // A group gap applies to the first visible entry after a hidden group start.
  let pendingGap = false;
  const visible = entries.flatMap((e, i) => {
    if (e.group && i > 0) pendingGap = true;
    if (!e.visible) return [];
    const withGap = { ...e, group: pendingGap };
    pendingGap = false;
    return [withGap];
  });

  return (
    <ShellContext value={true}>
      <NavContext value={{ open: navOpen, setOpen: setNavOpen, toggleRef }}>
        <div className={styles.shell}>
          <Progress />
          {/* Always there below 1024px, so it can fade out as the menu slides away. */}
          <button
            type="button"
            className={styles.scrim}
            data-open={navOpen || undefined}
            tabIndex={-1}
            aria-hidden={!navOpen}
            aria-label={tr('收起菜单')}
            onClick={() => setNavOpen(false)}
          />
          <nav
            ref={navRef}
            id="app-nav"
            className={`${styles.nav} ${layout.island}`}
            data-open={navOpen || undefined}
            aria-label={tr('菜单')}
          >
            <Link to="/" className={styles.brand}>
              <Mark />
              <Wordmark />
            </Link>
            <OrgSwitcher org={org} />
            {visible.map((e, i) => (
              <NavItem
                key={e.to}
                entry={e}
                gap={Boolean(e.group && i > 0)}
                current={[e.to, ...(e.also ?? [])].some((to) => path === to || path.startsWith(`${to}/`))}
              />
            ))}
          </nav>
          <div className={styles.main} data-page-content>
            {children}
          </div>
        </div>
      </NavContext>
    </ShellContext>
  );
}

/** The frame of an organization's pages, with the menus the user sees there. */
export function AppShell({ org, children }: { org: string; children: ReactNode }) {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  // 密钥, 证书 and KMS show for whoever sees some project, its certificates or keys.
  const { data: projects } = useQuery(listProjectsOptions({ path: { org } }));
  const shown = visibleMenus(meta, access, projects);
  const { data: approvals } = useApprovalSummary(org, hasCapability(meta, 'approvals'));

  const { unread } = useInbox(org);

  const base = `/o/${org}`;
  const entries: NavEntry[] = [
    {
      to: `${base}/inbox`,
      label: tr('通知'),
      icon: Bell,
      move: 'ring',
      visible: true,
      count: unread,
      dot: true,
      countLabel: tr('，{count} 条未读', { count: unread }),
    },
    {
      to: `${base}/projects`,
      label: tr('密钥'),
      icon: KeyRound,
      move: 'turn',
      group: true,
      visible: shown.has('projects'),
    },
    {
      to: `${base}/certs`,
      label: tr('证书'),
      icon: FileBadge,
      visible: shown.has('certs'),
      also: [`${base}/ca`],
    },
    { to: `${base}/kms`, label: 'KMS', icon: ShieldCheck, visible: shown.has('kms') },
    {
      to: `${base}/sync`,
      label: tr('同步与轮换'),
      icon: RefreshCw,
      move: 'spin',
      group: true,
      visible: shown.has('sync'),
    },
    {
      to: `${base}/approvals`,
      label: tr('审批'),
      icon: Stamp,
      move: 'press',
      visible: shown.has('approvals'),
      count: approvals?.pending,
      dot: true,
      countLabel: tr('，{count} 条待审批', { count: approvals?.pending ?? 0 }),
    },
    {
      to: `${base}/audit`,
      label: tr('审计日志'),
      icon: ScrollText,
      move: 'unroll',
      visible: shown.has('audit'),
    },
    {
      to: `${base}/members`,
      label: tr('成员与权限'),
      icon: Users,
      group: true,
      visible: shown.has('members'),
    },
    {
      to: `${base}/settings`,
      label: tr('组织设置'),
      icon: Building2,
      visible: shown.has('settings'),
    },
    {
      to: `${base}/instance`,
      label: tr('实例设置'),
      icon: Server,
      visible: shown.has('instance'),
    },
  ];

  return (
    <Frame org={org} entries={entries}>
      {children}
    </Frame>
  );
}

/** The frame of the user's own pages, which belong to no organization. */
export function PersonalShell({ children }: { children: ReactNode }) {
  const count = useMyInvitations().length;
  const entries: NavEntry[] = [
    {
      to: '/',
      label: tr('总览'),
      icon: LayoutList,
      visible: true,
      count,
      countLabel: tr('，{count} 个组织邀请', { count }),
    },
    { to: '/profile', label: tr('个人设置'), icon: UserRound, visible: true },
  ];
  return <Frame entries={entries}>{children}</Frame>;
}
