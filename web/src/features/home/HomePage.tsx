import { useQuery, useSuspenseQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { Building2, ChevronRight, CircleCheck, Plus } from 'lucide-react';
import { useCallback, useLayoutEffect, useState } from 'react';
import {
  getMeOptions,
  getMetaOptions,
  getOrgAccessOptions,
  listProjectsOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import type { OrgRef, ProjectSummary } from '@/api/gen/types.gen';
import { NotificationRow } from '@/features/inbox/NotificationRow';
import { useInbox } from '@/features/inbox/notifications';
import { recentProjects } from '@/features/project/recent';
import { projectTitle } from '@/features/project/title';
import { canCreateOrg } from '@/features/session/session';
import { canViewSecrets } from '@/features/shell/menus';
import { tr } from '@/i18n';
import { relativeTime } from '@/lib/format';
import { Button, EmptyState, layout, OrgTile } from '@/ui';
import styles from './Home.module.css';
import { Invitations, useMyInvitations } from './Invitations';
import { NewOrgDialog } from './NewOrgDialog';

/** Rows of each kind per organization; its own pages have them all. */
const SHOWN = 3;
/** Up to this many organizations are all shown in full. */
const FEW = 2;

/** 总览: every organization of the user, with what waits for them there and the projects they work on. */
export function HomePage() {
  const { data: me } = useSuspenseQuery(getMeOptions());
  const { data: meta } = useQuery(getMetaOptions());
  const [creating, setCreating] = useState(false);
  const create = canCreateOrg(meta, me);
  const invited = useMyInvitations().length > 0;
  // Whether something waits in each organization, once its section knows.
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const report = useCallback(
    (org: string, waits: boolean) => setBusy((b) => (b[org] === waits ? b : { ...b, [org]: waits })),
    [],
  );
  const few = me.orgs.length <= FEW;
  // All move at once: until every answer is there, the organizations stay as lines in their own order.
  // One joined later starts as a line and leaves the others as they are.
  const [settled, setSettled] = useState(false);
  if (!settled && me.orgs.every((o) => o.slug in busy)) setSettled(true);
  const waits = (o: OrgRef) => settled && Boolean(busy[o.slug]);
  const full = few ? me.orgs : me.orgs.filter(waits);
  const quiet = few ? [] : me.orgs.filter((o) => !waits(o));

  return (
    <section className={`${layout.island} ${styles.page}`} aria-label={tr('总览')} data-surface>
      {me.orgs.length === 0 ? (
        <>
          <Invitations />
          <EmptyState
            icon={<Building2 size={22} strokeWidth={1.8} />}
            title={tr('暂无组织')}
            text={create || invited ? undefined : tr('收到组织的邀请邮件后，打开其中的链接即可加入')}
            action={
              create && (
                <Button variant="primary" size="lg" onClick={() => setCreating(true)}>
                  {tr('新建组织')}
                </Button>
              )
            }
          />
        </>
      ) : (
        <div className={clsx(styles.content, full.length > 0 && quiet.length > 0 && styles.split)}>
          <div className={styles.main}>
            <Invitations />
            {full.length > 0 && (
              <div className={clsx(styles.orgs, few && full.length === 2 && styles.pair)}>
                {full.map((o) => (
                  <OrgSection key={o.slug} org={o} onStatus={report} />
                ))}
              </div>
            )}
          </div>
          {(quiet.length > 0 || create) && (
            <div
              className={clsx(
                styles.lines,
                quiet.length > 0 && styles.box,
                quiet.length > 0 && full.length === 0 && styles.alone,
              )}
            >
              {quiet.map((o) => (
                <OrgSection key={o.slug} org={o} line onStatus={report} />
              ))}
              {create && (
                <button
                  type="button"
                  className={clsx(styles.head, styles.line, styles.create)}
                  onClick={() => setCreating(true)}
                >
                  <span className={styles.createTile}>
                    <Plus size={14} strokeWidth={2.2} aria-hidden />
                  </span>
                  {tr('新建组织')}
                </button>
              )}
            </div>
          )}
        </div>
      )}
      {create && <NewOrgDialog open={creating} onOpenChange={setCreating} />}
    </section>
  );
}

/** The projects opened last in this browser, then those changed last. */
function forUser(org: string, projects: ProjectSummary[]): ProjectSummary[] {
  const recent = recentProjects.get(org);
  const rank = (p: ProjectSummary) => {
    const i = recent.indexOf(p.name);
    return i < 0 ? recent.length : i;
  };
  return [...projects].sort(
    (a, b) => rank(a) - rank(b) || (b.last_change?.at ?? '').localeCompare(a.last_change?.at ?? ''),
  );
}

function OrgSection({
  org: { slug: org, name },
  line,
  onStatus,
}: {
  org: OrgRef;
  /** Only the name and the number of projects: nothing waits here. */
  line?: boolean;
  /** Tells whether something waits here, once that is known. */
  onStatus: (org: string, waits: boolean) => void;
}) {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const { data, isLoading } = useQuery(listProjectsOptions({ path: { org } }));
  const inbox = useInbox(org);
  // A failed snapshot concerns the instance, not one organization: the top bar has it.
  const waiting = inbox.items.filter((n) => n.kind !== 'backup');
  const secrets = canViewSecrets(meta, access, data);
  const projects = data && secrets ? forUser(org, data.projects) : [];

  const loading = inbox.loading || isLoading;
  const some = waiting.length > 0;
  // Before the paint, so that a visit with everything in the cache starts in the final order.
  useLayoutEffect(() => {
    // One thing that waits is enough to know; that nothing does takes every answer.
    if (some || !loading) onStatus(org, some);
  }, [org, loading, some, onStatus]);

  return (
    <section className={line ? undefined : clsx(styles.org, styles.box)} aria-label={name}>
      <Link to="/o/$org" params={{ org }} className={clsx(styles.head, line && styles.line)}>
        <OrgTile name={name} size={line ? 24 : 36} />
        <h2 className={styles.name}>{name}</h2>
        <span className={styles.end}>
          {line && secrets && data && (
            <span className={styles.when}>
              {data.projects.length > 0
                ? tr('{count} 个项目', { count: data.projects.length })
                : tr('暂无项目')}
            </span>
          )}
          <ChevronRight size={18} strokeWidth={2} className={styles.go} aria-hidden />
        </span>
      </Link>
      {!line && (
        <div className={styles.columns}>
          <div className={styles.column}>
            <ColumnHead
              org={org}
              to="/o/$org/inbox"
              title={
                waiting.length > 0 ? tr('等待处理（{count}）', { count: waiting.length }) : tr('等待处理')
              }
              all={waiting.length > SHOWN ? tr('查看全部通知') : undefined}
            />
            {waiting.length > 0 ? (
              <ul className={styles.list}>
                {waiting.slice(0, SHOWN).map((n) => (
                  <li key={n.id}>
                    <NotificationRow org={org} item={n} onOpen={() => inbox.markRead(n.id)} />
                  </li>
                ))}
              </ul>
            ) : (
              !inbox.loading && (
                <p className={styles.none}>
                  <CircleCheck size={16} strokeWidth={1.8} aria-hidden />
                  {tr('没有需要处理的通知')}
                </p>
              )
            )}
          </div>
          {secrets && data && (
            <div className={styles.column}>
              <ColumnHead
                org={org}
                to="/o/$org/projects"
                title={tr('项目（{count}）', { count: data.projects.length })}
                all={projects.length > SHOWN ? tr('查看全部项目') : undefined}
              />
              {projects.length > 0 ? (
                <ul className={styles.list}>
                  {projects.slice(0, SHOWN).map((p) => (
                    <li key={p.id}>
                      <Link
                        to="/o/$org/projects/$project"
                        params={{ org, project: p.name }}
                        className={styles.project}
                      >
                        <span className={styles.projectText}>
                          <span className={styles.projectName}>{projectTitle(p)}</span>
                          {p.display_name && <span className={styles.slug}>{p.name}</span>}
                        </span>
                        {p.last_change && (
                          <span className={styles.when}>
                            {tr('{time}改动', { time: relativeTime(p.last_change.at) })}
                          </span>
                        )}
                      </Link>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className={styles.none}>{tr('暂无项目')}</p>
              )}
            </div>
          )}
        </div>
      )}
    </section>
  );
}

/** The heading of a column; when there is more than it shows, the whole line opens the rest. */
function ColumnHead({
  org,
  to,
  title,
  all,
}: {
  org: string;
  to: '/o/$org/inbox' | '/o/$org/projects';
  title: string;
  /** 查看全部项目, when the column does not show them all. */
  all?: string;
}) {
  return (
    <h3 className={clsx(layout.sectionLabel, styles.columnHead)}>
      {all ? (
        <Link to={to} params={{ org }} className={styles.all}>
          <span>{title}</span> <span className={styles.more}>{all}</span>
        </Link>
      ) : (
        title
      )}
    </h3>
  );
}
