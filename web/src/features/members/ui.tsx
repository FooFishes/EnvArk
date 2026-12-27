import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { format } from 'date-fns';
import { X } from 'lucide-react';
import { type ReactNode, useEffect, useState } from 'react';
import { listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { useGlide } from '@/lib/glide';
import { morphTitle } from '@/lib/morph';
import { Button, defaultEnvColor, EnvChip, layout, Tag } from '@/ui';
import { type MemberTab, memberTabs, useMembersAccess } from './access';
import { actionLabels } from './labels';
import styles from './Members.module.css';
import { parseResourceScope, splitScope } from './scope';

/** Rows per page; longer lists are split into pages. */
export const PAGE_SIZE = 50;

export function paginate<T>(rows: T[], page: number) {
  const pages = Math.max(1, Math.ceil(rows.length / PAGE_SIZE));
  const current = Math.min(Math.max(1, page), pages);
  return { pages, current, rows: rows.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE) };
}

/** 第 1 页，共 3 页 with previous and next. */
export function Pager({
  page,
  pages,
  onPage,
}: {
  page: number;
  pages: number;
  onPage: (page: number) => void;
}) {
  if (pages <= 1) return null;
  return (
    <div className={styles.pager}>
      <span>{tr('第 {page} 页，共 {pages} 页', { page, pages })}</span>
      <span className={layout.spacer} />
      <Button size="sm" disabled={page <= 1} onClick={() => onPage(page - 1)}>
        {tr('上一页')}
      </Button>
      <Button size="sm" variant="secondary" disabled={page >= pages} onClick={() => onPage(page + 1)}>
        {tr('下一页')}
      </Button>
    </div>
  );
}

function Tab({
  org,
  to,
  current,
  children,
}: {
  org: string;
  to: (typeof memberTabs)[number]['to'];
  current: boolean;
  children: ReactNode;
}) {
  // Every tab is its own page: the pill glides over from the tab on the last page.
  const ref = useGlide<HTMLAnchorElement>(current, 'members-tabs');
  return (
    <Link
      ref={ref}
      to={to}
      params={{ org }}
      className={styles.tab}
      aria-current={current ? 'page' : undefined}
    >
      {children}
    </Link>
  );
}

/** The tab row of 成员与权限; tabs the caller cannot open are left out. */
export function MembersTabs({ org, current }: { org: string; current: MemberTab }) {
  const access = useMembersAccess(org);
  return (
    <nav className={styles.tabs} aria-label={tr('成员与权限')} data-tabs>
      {memberTabs
        .filter((t) => access[t.key] !== 'none')
        .map((t) => (
          <Tab key={t.key} org={org} to={t.to} current={t.key === current}>
            {t.label}
          </Tab>
        ))}
    </nav>
  );
}

/** One island holding a tab of 成员与权限: the tabs, the main action on the right, then the content. */
export function MembersFrame({
  org,
  current,
  label,
  action,
  children,
}: {
  org: string;
  current: MemberTab;
  label: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className={clsx(layout.island, styles.frame)} aria-label={label} data-surface>
      <div className={styles.frameHead}>
        <MembersTabs org={org} current={current} />
        <span className={layout.spacer} />
        {action}
      </div>
      <div className={styles.frameBody} data-tab-content>
        {children}
      </div>
    </section>
  );
}

/** The title row after the organization: 成员与权限 / 用户 / bob. */
export function MembersCrumbs({
  org,
  tab,
  title,
  morph,
}: {
  org: string;
  tab: { label: string; to: (typeof memberTabs)[number]['to'] };
  title: ReactNode;
  /** Path of this page, when a list item morphs into its title. */
  morph?: string;
}) {
  return (
    <>
      <Link to="/o/$org/members" params={{ org }} className={styles.crumb}>
        {tr('成员与权限')}
      </Link>
      <span className={styles.crumbSep} aria-hidden>
        /
      </span>
      <Link to={tab.to} params={{ org }} className={styles.crumb}>
        {tab.label}
      </Link>
      <span className={styles.crumbSep} aria-hidden>
        /
      </span>
      {morph ? <span {...morphTitle(morph)}>{title}</span> : title}
    </>
  );
}

export function Avatar({ name, large, muted }: { name: string; large?: boolean; muted?: boolean }) {
  return (
    <span className={clsx(styles.avatar, large && styles.avatarLg, muted && styles.avatarMuted)} aria-hidden>
      {(name || '?').slice(0, 1).toUpperCase()}
    </span>
  );
}

/** A tag-shaped chip with a remove button: chosen roles, groups, members and grantees. */
export function Chip({
  children,
  kind,
  removeLabel,
  onRemove,
}: {
  children: ReactNode;
  /** A quiet word before the name, e.g. 用户组. */
  kind?: string;
  removeLabel?: string;
  onRemove?: () => void;
}) {
  return (
    <span className={clsx(styles.chip, onRemove && styles.chipRemovable)}>
      {kind && <span className={styles.chipKind}>{kind}</span>}
      {children}
      {onRemove && (
        <button type="button" className={styles.chipRemove} aria-label={removeLabel} onClick={onRemove}>
          <X size={13} strokeWidth={2.4} aria-hidden />
        </button>
      )}
    </span>
  );
}

/** A section label with an optional action on the right. */
export function SectionHead({ id, label, action }: { id?: string; label: ReactNode; action?: ReactNode }) {
  return (
    <div className={styles.sectionHead}>
      <h3 id={id} className={layout.sectionLabel}>
        {label}
      </h3>
      <span className={layout.spacer} />
      {action}
    </div>
  );
}

/** Colors of every environment the caller can see, for scope chips. */
export function useEnvColors(org: string) {
  const { data } = useQuery(listProjectsOptions({ path: { org } }));
  return (project: string, env: string) => {
    const p = data?.projects.find((x) => x.name === project);
    const e = p?.environments.find((x) => x.name === env);
    return e?.color ?? defaultEnvColor(env);
  };
}

/** A scope as an environment chip and a path: [prod] /ai/*. */
export function ScopeView({ scope, color }: { scope: string; color: (env: string) => string }) {
  const resource = parseResourceScope(scope);
  if (resource) {
    const all = resource.kind === 'kms' ? tr('全部密钥') : tr('全部证书');
    return (
      <span className={styles.scope}>
        <Tag variant="outline">{resource.kind === 'kms' ? 'KMS' : tr('证书||one')}</Tag>
        <span className={styles.path}>{resource.name === '*' ? all : resource.name}</span>
      </span>
    );
  }
  const { env, path } = splitScope(scope);
  return (
    <span className={styles.scope}>
      {env === '*' ? (
        <Tag variant="outline">{tr('全部环境')}</Tag>
      ) : (
        <EnvChip name={env} color={color(env)} pill />
      )}
      <span className={styles.path}>{path}</span>
    </span>
  );
}

/** The actions of a policy with this scope, in display order. */
export function ActionTags({ scope, actions }: { scope: string; actions: string[] }) {
  return (
    <span className={styles.tags}>
      {actionLabels(scope, actions).map((a) => (
        <Tag key={a}>{a}</Tag>
      ))}
    </span>
  );
}

/** A value that settles after the caller stops changing it. */
export function useDebounced<T>(value: T, ms = 300): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return settled;
}

/** Case-insensitive match of a filter against several texts. */
export function matchesFilter(filter: string, ...texts: (string | undefined)[]): boolean {
  const needle = filter.trim().toLowerCase();
  if (!needle) return true;
  return texts.some((t) => t?.toLowerCase().includes(needle));
}

/** A calendar date: 2025 年 3 月 4 日. */
export function longDate(iso: string): string {
  return format(new Date(iso), tr('yyyy 年 M 月 d 日'));
}
