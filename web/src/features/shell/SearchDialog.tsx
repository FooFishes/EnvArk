import { useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { useState } from 'react';
import { listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { Dialog, Input } from '@/ui';
import styles from './SearchDialog.module.css';

/** Ctrl K: jump to a project by name. */
export function SearchDialog({
  org,
  open,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const navigate = useNavigate();
  const [q, setQ] = useState('');
  const [active, setActive] = useState(0);
  const { data } = useQuery({ ...listProjectsOptions({ path: { org } }), enabled: open });
  const matches = (data?.projects ?? []).filter(
    (p) => p.name.includes(q.trim().toLowerCase()) || p.description.includes(q.trim()),
  );

  const go = (name: string) => {
    onOpenChange(false);
    setQ('');
    void navigate({ to: '/o/$org/projects/$project', params: { org, project: name } });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange} title="搜索" width={520} pinTop>
      <Input
        size="lg"
        aria-label="搜索项目"
        placeholder="项目名"
        autoFocus
        value={q}
        onChange={(e) => {
          setQ(e.target.value);
          setActive(0);
        }}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown') setActive((i) => Math.min(i + 1, matches.length - 1));
          if (e.key === 'ArrowUp') setActive((i) => Math.max(i - 1, 0));
          if (e.key === 'Enter' && matches[active]) go(matches[active].name);
        }}
      />
      <div className={styles.list} role="listbox" aria-label="项目">
        {matches.map((p, i) => (
          <button
            type="button"
            role="option"
            key={p.id}
            aria-selected={i === active}
            className={styles.item}
            onMouseEnter={() => setActive(i)}
            onClick={() => go(p.name)}
          >
            <span className={styles.name}>{p.name}</span>
            <span className={styles.desc}>{p.description}</span>
          </button>
        ))}
        {matches.length === 0 && <p className={styles.none}>没有匹配的项目</p>}
      </div>
    </Dialog>
  );
}
