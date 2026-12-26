import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { Plus, Trash2 } from 'lucide-react';
import type { CSSProperties, ReactNode } from 'react';
import type { Folder } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { useGlide } from '@/lib/glide';
import { Count, IconButton } from '@/ui';
import styles from './FolderList.module.css';

interface FolderListProps {
  org: string;
  project: string;
  env: string;
  folders: Folder[];
  total: number;
  /** Selected folder; undefined is 全部. */
  current?: string;
  canCreate: boolean;
  onCreate: () => void;
  onDelete: (path: string) => void;
}

function depth(path: string) {
  return path === '/' ? 0 : path.split('/').length - 2;
}

function label(path: string) {
  return path === '/' ? '/' : `/${path.split('/').at(-1)}`;
}

/** One row of the list; the highlight glides to the chosen folder. */
function Item({ current, children }: { current: boolean; children: ReactNode }) {
  const ref = useGlide<HTMLDivElement>(current, 'folders');
  return (
    <div ref={ref} className={clsx(styles.item, current && styles.current)}>
      {children}
    </div>
  );
}

/** The folders of the environment with their key counts. */
export function FolderList({
  org,
  project,
  env,
  folders,
  total,
  current,
  canCreate,
  onCreate,
  onDelete,
}: FolderListProps) {
  const sorted = [...folders].sort((a, b) => a.path.localeCompare(b.path));
  const params = { org, project, env };
  return (
    <nav className={styles.folders} aria-label={tr('文件夹')} data-tab-content>
      <div className={styles.head}>{tr('文件夹')}</div>
      <Item current={current === undefined}>
        <Link
          to="/o/$org/projects/$project/e/$env"
          params={params}
          search={{}}
          className={clsx(styles.link, styles.all)}
          aria-current={current === undefined ? 'page' : undefined}
        >
          {tr('全部')}
          <span className={styles.count}>
            <Count value={total} />
          </span>
        </Link>
      </Item>
      {sorted.map((f) => (
        <Item key={f.path} current={current === f.path}>
          <Link
            to="/o/$org/projects/$project/e/$env"
            params={params}
            search={{ folder: f.path }}
            className={styles.link}
            style={{ '--depth': depth(f.path) } as CSSProperties}
            aria-current={current === f.path ? 'page' : undefined}
            title={f.path}
          >
            <span className={styles.name}>{label(f.path)}</span>
            <span className={styles.count}>
              <Count value={f.key_count} />
            </span>
          </Link>
          {f.can.delete && f.path !== '/' && (
            <IconButton
              label={tr('删除文件夹 {path}', { path: f.path })}
              size="sm"
              className={styles.del}
              onClick={() => onDelete(f.path)}
            >
              <Trash2 size={14} strokeWidth={2} aria-hidden />
            </IconButton>
          )}
        </Item>
      ))}
      {canCreate && (
        <button type="button" className={clsx(styles.link, styles.new)} onClick={onCreate}>
          <Plus size={14} strokeWidth={2.2} aria-hidden />
          {tr('新建文件夹')}
        </button>
      )}
    </nav>
  );
}
