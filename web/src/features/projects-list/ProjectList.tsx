import { useSuspenseQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { Folder } from 'lucide-react';
import { type MouseEvent, useId, useState } from 'react';
import { listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { projectMatches, projectTitle } from '@/features/project/title';
import { EMPTY, relativeTime } from '@/lib/format';
import { morphPath, morphSource } from '@/lib/morph';
import { Button, EmptyState, EnvChip, layout, SearchInput, Tag } from '@/ui';
import { sortEnvironments } from './envOrder';
import { NewProjectDialog } from './NewProjectDialog';
import styles from './ProjectList.module.css';

/** Rows per page; longer lists are split into pages. */
export const PAGE_SIZE = 50;

interface ProjectListProps {
  org: string;
  /** Filter text, kept in the address. */
  q: string;
  /** Page number from 1, kept in the address. */
  page: number;
  onSearchChange: (next: { q?: string; page?: number }) => void;
}

/** The 密钥 home: every project the user can see. */
export function ProjectList({ org, q, page, onSearchChange }: ProjectListProps) {
  const navigate = useNavigate();
  const filterId = useId();
  const [creating, setCreating] = useState(false);
  // The input keeps its own text so typing never waits for the address to update.
  const [text, setText] = useState(q);
  const { data } = useSuspenseQuery(listProjectsOptions({ path: { org } }));

  const matches = data.projects.filter((p) => projectMatches(p, text));
  const pages = Math.max(1, Math.ceil(matches.length / PAGE_SIZE));
  const current = Math.min(page, pages);
  const rows = matches.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE);

  const open = (project: string) => navigate({ to: '/o/$org/projects/$project', params: { org, project } });
  const onRowClick = (e: MouseEvent, project: string) => {
    // The name is a link; let it handle its own clicks.
    if ((e.target as HTMLElement).closest('a')) return;
    void open(project);
  };

  const newButton = (size: 'md' | 'lg') =>
    data.can_create && (
      <Button variant="primary" size={size} onClick={() => setCreating(true)}>
        新建项目
      </Button>
    );

  return (
    <section className={`${layout.island} ${styles.island}`} aria-label="项目" data-surface>
      <div className={layout.toolbar}>
        <label className="sr-only" htmlFor={filterId}>
          筛选项目
        </label>
        <SearchInput
          id={filterId}
          className={styles.filter}
          placeholder="筛选项目"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            onSearchChange({ q: e.target.value || undefined, page: undefined });
          }}
        />
        {matches.length > 0 && <span className={styles.meta}>{matches.length} 个项目</span>}
        <span className={layout.spacer} />
        {newButton('md')}
      </div>

      {data.projects.length === 0 ? (
        <div className={styles.empty}>
          <EmptyState
            icon={<Folder size={22} strokeWidth={1.8} />}
            title="暂无项目"
            text="创建后可导入 .env 文件"
            action={newButton('lg')}
          />
        </div>
      ) : (
        <table className={`${layout.table} ${styles.table}`}>
          <thead>
            <tr>
              <th scope="col" className={styles.colProject}>
                项目
              </th>
              <th scope="col" className={styles.colEnvs}>
                环境
              </th>
              <th scope="col" className={styles.colKeys}>
                密钥
              </th>
              <th scope="col" className={styles.colChange}>
                最近改动
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((p) => (
              <tr key={p.id} className={layout.rowLink} onClick={(e) => onRowClick(e, p.name)}>
                <th scope="row">
                  <Link
                    to="/o/$org/projects/$project"
                    params={{ org, project: p.name }}
                    className={styles.proj}
                  >
                    <span className={styles.nameLine}>
                      <span
                        className={clsx(styles.name, p.display_name && styles.titled)}
                        {...morphSource(morphPath(org, 'projects', p.name))}
                      >
                        {projectTitle(p)}
                      </span>
                      {p.display_name && <span className={styles.slug}>{p.name}</span>}
                      {p.referrer_count > 0 && <Tag>被引用（{p.referrer_count}）</Tag>}
                    </span>
                    {p.description && <span className={styles.desc}>{p.description}</span>}
                  </Link>
                </th>
                <td>
                  <span className={styles.envs}>
                    {sortEnvironments(p.environments).map((e) => (
                      <EnvChip key={e.name} name={e.name} color={e.color} protectedEnv={e.protected} />
                    ))}
                    {p.environments.length === 0 && <span className={layout.muted}>{EMPTY}</span>}
                  </span>
                </td>
                <td className={layout.mono}>{p.key_count}</td>
                <td>
                  {p.last_change ? (
                    <>
                      {relativeTime(p.last_change.at)}
                      <span className={layout.by}>{p.last_change.by}</span>
                    </>
                  ) : (
                    <span className={layout.muted}>{EMPTY}</span>
                  )}
                </td>
              </tr>
            ))}
            {rows.length === 0 && (
              <tr>
                <td colSpan={4} className={styles.none}>
                  没有匹配的项目
                </td>
              </tr>
            )}
          </tbody>
        </table>
      )}

      {pages > 1 && (
        <div className={styles.pager}>
          <span>
            第 {current} 页，共 {pages} 页
          </span>
          <span className={layout.spacer} />
          <Button size="sm" disabled={current <= 1} onClick={() => onSearchChange({ page: current - 1 })}>
            上一页
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={current >= pages}
            onClick={() => onSearchChange({ page: current + 1 })}
          >
            下一页
          </Button>
        </div>
      )}

      {data.can_create && <NewProjectDialog org={org} open={creating} onOpenChange={setCreating} />}
    </section>
  );
}
