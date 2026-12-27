import { useQuery, useSuspenseQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { Building2, ChevronRight, CircleCheck } from 'lucide-react';
import { useState } from 'react';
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

/** 总览: every organization of the user, with what waits for them there and the projects they work on. */
export function HomePage() {
  const { data: me } = useSuspenseQuery(getMeOptions());
  const { data: meta } = useQuery(getMetaOptions());
  const [creating, setCreating] = useState(false);
  const create = canCreateOrg(meta, me);
  const invited = useMyInvitations().length > 0;

  return (
    <section className={`${layout.island} ${styles.page}`} aria-label={tr('总览')} data-surface>
      <Invitations />
      {me.orgs.length === 0 ? (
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
      ) : (
        <>
          <div className={layout.toolbar}>
            <span className={layout.muted}>{tr('{count} 个组织', { count: me.orgs.length })}</span>
            <span className={layout.spacer} />
            {create && (
              <Button variant="primary" onClick={() => setCreating(true)}>
                {tr('新建组织')}
              </Button>
            )}
          </div>
          {me.orgs.map((o) => (
            <OrgSection key={o.slug} org={o} />
          ))}
        </>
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

function OrgSection({ org: { slug: org, name } }: { org: OrgRef }) {
  const { data: meta } = useQuery(getMetaOptions());
  const { data: access } = useQuery(getOrgAccessOptions({ path: { org } }));
  const { data } = useQuery(listProjectsOptions({ path: { org } }));
  const inbox = useInbox(org);
  // A failed snapshot concerns the instance, not one organization: the top bar has it.
  const waiting = inbox.items.filter((n) => n.kind !== 'backup');
  const secrets = canViewSecrets(meta, access, data);
  const projects = data && secrets ? forUser(org, data.projects) : [];

  return (
    <section className={styles.org} aria-label={name}>
      <Link to="/o/$org" params={{ org }} className={styles.head}>
        <OrgTile name={name} size={36} />
        <h2 className={styles.name}>{name}</h2>
        <ChevronRight size={18} strokeWidth={2} className={styles.go} aria-hidden />
      </Link>
      <div className={styles.columns}>
        <div className={styles.column}>
          <h3 className={layout.sectionLabel}>
            {waiting.length > 0 ? tr('等待处理（{count}）', { count: waiting.length }) : tr('等待处理')}
          </h3>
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
          {waiting.length > SHOWN && (
            <Link to="/o/$org/inbox" params={{ org }} className={styles.more}>
              {tr('查看全部通知')}
            </Link>
          )}
        </div>
        {secrets && data && (
          <div className={styles.column}>
            <h3 className={layout.sectionLabel}>{tr('项目（{count}）', { count: data.projects.length })}</h3>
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
            {projects.length > SHOWN && (
              <Link to="/o/$org/projects" params={{ org }} className={styles.more}>
                {tr('查看全部项目')}
              </Link>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
