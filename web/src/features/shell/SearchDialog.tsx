import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { useEffect, useState } from 'react';
import { searchOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { SearchResult as Result } from '@/api/gen/types.gen';
import { Dialog, Input } from '@/ui';
import styles from './SearchDialog.module.css';

type Kind = Result['kind'];

const kindLabels: Record<Kind, string> = {
  project: '项目',
  environment: '环境',
  folder: '文件夹',
  secret: '密钥',
  certificate: '证书',
  kms_key: 'KMS 密钥',
};

/** Where a match lives, shown after its name: project, environment, folder; for a named project, its identifier. */
function placeOf(r: Result): string {
  switch (r.kind) {
    case 'project':
      return r.display_name ? r.name : '';
    case 'environment':
      return r.project;
    case 'folder': {
      const parent = r.folder?.slice(0, r.folder.lastIndexOf('/')) || '/';
      return `${r.project} / ${r.environment} ${parent}`;
    }
    case 'secret':
      return `${r.project} / ${r.environment} ${r.folder}`;
    default:
      return r.project;
  }
}

/** Waits for typing to pause before the text goes to the server. */
function useSettled(value: string, ms = 200): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return settled;
}

/** Ctrl K: projects, environments, folders, keys, certificates and KMS keys by name. */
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
  const text = useSettled(q.trim());
  const { data } = useQuery({
    ...searchOptions({ path: { org }, query: { q: text } }),
    enabled: open && text !== '',
    placeholderData: keepPreviousData,
  });
  const matches = text === '' || q.trim() === '' ? [] : (data?.results ?? []);

  const go = (r: Result) => {
    onOpenChange(false);
    setQ('');
    setActive(0);
    switch (r.kind) {
      case 'project':
        void navigate({ to: '/o/$org/projects/$project', params: { org, project: r.name } });
        return;
      case 'environment':
        void navigate({
          to: '/o/$org/projects/$project/e/$env',
          params: { org, project: r.project, env: r.environment ?? '' },
        });
        return;
      case 'folder':
      case 'secret':
        void navigate({
          to: '/o/$org/projects/$project/e/$env',
          params: { org, project: r.project, env: r.environment ?? '' },
          search: { folder: r.folder, key: r.kind === 'secret' ? r.id : undefined },
        });
        return;
      case 'certificate':
        void navigate({
          to: '/o/$org/certs/$project/$cert',
          params: { org, project: r.project, cert: r.name },
        });
        return;
      case 'kms_key':
        void navigate({ to: '/o/$org/kms/$project/$key', params: { org, project: r.project, key: r.name } });
        return;
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange} title="搜索" width={560} pinTop>
      <Input
        size="lg"
        aria-label="搜索"
        placeholder="项目、环境、文件夹、键名、证书或 KMS 密钥"
        autoFocus
        value={q}
        onChange={(e) => {
          setQ(e.target.value);
          setActive(0);
        }}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown') setActive((i) => Math.min(i + 1, matches.length - 1));
          if (e.key === 'ArrowUp') setActive((i) => Math.max(i - 1, 0));
          if (e.key === 'Enter' && matches[active]) go(matches[active]);
        }}
      />
      {q.trim() !== '' && (
        <div className={styles.list} role="listbox" aria-label="搜索结果">
          {matches.map((r, i) => (
            <div key={`${r.kind}:${r.project}:${r.environment}:${r.folder}:${r.name}`} role="presentation">
              {(i === 0 || matches[i - 1]?.kind !== r.kind) && (
                <span className={styles.group}>{kindLabels[r.kind]}</span>
              )}
              <button
                type="button"
                role="option"
                aria-selected={i === active}
                className={styles.item}
                onMouseEnter={() => setActive(i)}
                onClick={() => go(r)}
              >
                {r.kind === 'project' && r.display_name ? (
                  <span className={styles.title}>{r.display_name}</span>
                ) : (
                  <span className={r.kind === 'secret' ? styles.key : styles.name}>{r.name}</span>
                )}
                <span className={styles.desc}>{placeOf(r)}</span>
              </button>
            </div>
          ))}
          {matches.length === 0 && text !== '' && data && <p className={styles.none}>没有匹配的结果</p>}
        </div>
      )}
    </Dialog>
  );
}
