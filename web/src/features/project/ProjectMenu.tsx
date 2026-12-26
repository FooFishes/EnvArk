import { useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { ChevronDown, PencilLine, Trash2 } from 'lucide-react';
import { type KeyboardEvent, useState } from 'react';
import { listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import shell from '@/features/shell/AppShell.module.css';
import { tr } from '@/i18n';
import { morphPath, morphTitle } from '@/lib/morph';
import { Menu, MenuItem, MenuSeparator, menuStyles, SearchInput } from '@/ui';
import styles from './ProjectPage.module.css';
import { recentProjects } from './recent';
import { projectMatches, projectTitle } from './title';

const SHOWN = 6;

interface ProjectMenuProps {
  org: string;
  name: string;
  /** What the project is called, if it has a name of its own. */
  displayName?: string;
  canDelete: boolean;
  onDelete: () => void;
  /** Set when the user may change the project's 名称 and 说明. */
  onEdit?: () => void;
}

/** The project's title in the top bar; opens a menu that switches projects. */
export function ProjectMenu({ org, name, displayName, canDelete, onDelete, onEdit }: ProjectMenuProps) {
  const navigate = useNavigate();
  const { data } = useQuery(listProjectsOptions({ path: { org } }));
  const [query, setQuery] = useState('');

  const projects = data?.projects ?? [{ name, display_name: displayName ?? '' }];
  const byName = new Map(projects.map((p) => [p.name, p]));
  const all = projects.map((p) => p.name);
  const recent = recentProjects.get(org).filter((n) => byName.has(n));
  const shown = query.trim()
    ? projects
        .filter((p) => projectMatches(p, query))
        .map((p) => p.name)
        .slice(0, SHOWN)
    : [...new Set([name, ...recent, ...all])].slice(0, SHOWN);

  // Keep typing in the search box instead of jumping between items.
  const stop = (e: KeyboardEvent) => {
    if (!['ArrowDown', 'ArrowUp', 'Escape', 'Tab'].includes(e.key)) e.stopPropagation();
  };

  return (
    <Menu
      trigger={
        <button
          type="button"
          className={clsx(shell.titleButton, !displayName && shell.titleMono, styles.titleButton)}
        >
          <span {...morphTitle(morphPath(org, 'projects', name))}>{displayName || name}</span>
          {displayName && <span className={styles.titleSlug}>{name}</span>}
          <ChevronDown size={16} strokeWidth={2.2} className="popup-chevron" aria-hidden />
        </button>
      }
    >
      <div className={menuStyles.search}>
        <SearchInput
          aria-label={tr('搜索项目')}
          placeholder={tr('搜索项目')}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={stop}
        />
      </div>
      {shown.map((n) => {
        const p = byName.get(n);
        const titled = Boolean(p?.display_name);
        return (
          <MenuItem
            key={n}
            mono={!titled}
            current={n === name}
            onClick={() => {
              setQuery('');
              void navigate({ to: '/o/$org/projects/$project', params: { org, project: n } });
            }}
          >
            {titled ? (
              <span className={styles.menuProject}>
                <span>{projectTitle({ name: n, display_name: p?.display_name })}</span>
                <span className={styles.menuSlug}>{n}</span>
              </span>
            ) : (
              n
            )}
          </MenuItem>
        );
      })}
      {shown.length === 0 && <div className={styles.menuEmpty}>{tr('暂无匹配的项目')}</div>}
      <MenuSeparator />
      <MenuItem tone="quiet" onClick={() => void navigate({ to: '/o/$org/projects', params: { org } })}>
        {tr('全部项目')}
      </MenuItem>
      {onEdit && (
        <>
          <MenuSeparator />
          <MenuItem icon={<PencilLine size={15} strokeWidth={2} aria-hidden />} onClick={onEdit}>
            {tr('修改名称与说明')}
          </MenuItem>
        </>
      )}
      {canDelete && (
        <>
          {!onEdit && <MenuSeparator />}
          <MenuItem tone="danger" icon={<Trash2 size={15} strokeWidth={2} aria-hidden />} onClick={onDelete}>
            {tr('删除项目')}
          </MenuItem>
        </>
      )}
    </Menu>
  );
}
