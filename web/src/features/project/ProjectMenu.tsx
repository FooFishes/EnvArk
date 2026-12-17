import { useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import clsx from 'clsx';
import { ChevronDown, PencilLine, Trash2 } from 'lucide-react';
import { type KeyboardEvent, useState } from 'react';
import { listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import shell from '@/features/shell/AppShell.module.css';
import { morphPath, morphTitle } from '@/lib/morph';
import { Input, Menu, MenuItem, MenuSeparator, menuStyles } from '@/ui';
import styles from './ProjectPage.module.css';
import { recentProjects } from './recent';

const SHOWN = 6;

interface ProjectMenuProps {
  org: string;
  name: string;
  canDelete: boolean;
  onDelete: () => void;
  /** Set when the user may change the project's 说明. */
  onEdit?: () => void;
}

/** The project name in the top bar; opens a menu that switches projects. */
export function ProjectMenu({ org, name, canDelete, onDelete, onEdit }: ProjectMenuProps) {
  const navigate = useNavigate();
  const { data } = useQuery(listProjectsOptions({ path: { org } }));
  const [query, setQuery] = useState('');

  const all = data?.projects.map((p) => p.name) ?? [name];
  const q = query.trim().toLowerCase();
  const recent = recentProjects.get(org).filter((n) => all.includes(n));
  const shown = q
    ? all.filter((n) => n.toLowerCase().includes(q)).slice(0, SHOWN)
    : [...new Set([name, ...recent, ...all])].slice(0, SHOWN);

  // Keep typing in the search box instead of jumping between items.
  const stop = (e: KeyboardEvent) => {
    if (!['ArrowDown', 'ArrowUp', 'Escape', 'Tab'].includes(e.key)) e.stopPropagation();
  };

  return (
    <Menu
      trigger={
        <button type="button" className={clsx(shell.titleButton, shell.titleMono, styles.titleButton)}>
          <span {...morphTitle(morphPath(org, 'projects', name))}>{name}</span>
          <ChevronDown size={16} strokeWidth={2.2} className="popup-chevron" aria-hidden />
        </button>
      }
    >
      <div className={menuStyles.search}>
        <Input
          aria-label="搜索项目"
          placeholder="搜索项目"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={stop}
        />
      </div>
      {shown.map((n) => (
        <MenuItem
          key={n}
          mono
          current={n === name}
          onClick={() => {
            setQuery('');
            void navigate({ to: '/o/$org/projects/$project', params: { org, project: n } });
          }}
        >
          {n}
        </MenuItem>
      ))}
      {shown.length === 0 && <div className={styles.menuEmpty}>暂无匹配的项目</div>}
      <MenuSeparator />
      <MenuItem tone="quiet" onClick={() => void navigate({ to: '/o/$org/projects', params: { org } })}>
        全部项目
      </MenuItem>
      {onEdit && (
        <>
          <MenuSeparator />
          <MenuItem icon={<PencilLine size={15} strokeWidth={2} aria-hidden />} onClick={onEdit}>
            修改说明
          </MenuItem>
        </>
      )}
      {canDelete && (
        <>
          {!onEdit && <MenuSeparator />}
          <MenuItem tone="danger" icon={<Trash2 size={15} strokeWidth={2} aria-hidden />} onClick={onDelete}>
            删除项目
          </MenuItem>
        </>
      )}
    </Menu>
  );
}
