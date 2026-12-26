import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import {
  CornerDownLeft,
  FileBadge,
  Folder,
  KeyRound,
  Layers,
  type LucideIcon,
  Package,
  Search,
  ShieldCheck,
} from 'lucide-react';
import { type ReactNode, useEffect, useId, useState } from 'react';
import { listProjectsOptions, searchOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { SearchResult as Result } from '@/api/gen/types.gen';
import { recentProjects } from '@/features/project/recent';
import { projectTitle } from '@/features/project/title';
import { tr } from '@/i18n';
import { isImeKey } from '@/lib/ime';
import { Dialog } from '@/ui';
import styles from './SearchDialog.module.css';

type Kind = Result['kind'];

const kindLabels: Record<Kind, string> = {
  project: tr('项目'),
  environment: tr('环境'),
  folder: tr('文件夹||one'),
  secret: tr('密钥||one'),
  certificate: tr('证书||one'),
  kms_key: tr('KMS 密钥||one'),
};

const kindIcons: Record<Kind, LucideIcon> = {
  project: Package,
  environment: Layers,
  folder: Folder,
  secret: KeyRound,
  certificate: FileBadge,
  kms_key: ShieldCheck,
};

/** The name with the part that was searched for picked out. */
function Matched({ text, q }: { text: string; q: string }): ReactNode {
  const at = q ? text.toLowerCase().indexOf(q.toLowerCase()) : -1;
  if (at < 0) return text;
  return (
    <>
      {text.slice(0, at)}
      <mark className={styles.hit}>{text.slice(at, at + q.length)}</mark>
      {text.slice(at + q.length)}
    </>
  );
}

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
  const { data, isPlaceholderData } = useQuery({
    ...searchOptions({ path: { org }, query: { q: text } }),
    enabled: open && text !== '',
    placeholderData: keepPreviousData,
  });
  const { data: list } = useQuery({ ...listProjectsOptions({ path: { org } }), enabled: open });
  const typed = q.trim();
  const id = useId();
  // Until the first answer comes, what is listed stays: the projects opened last.
  const answered = typed !== '' && text !== '' && data !== undefined;
  const recent: Result[] = answered
    ? []
    : recentProjects.get(org).flatMap((name) => {
        const p = list?.projects.find((x) => x.name === name);
        return p
          ? [{ kind: 'project' as const, project: name, name, display_name: p.display_name } as Result]
          : [];
      });
  const matches = answered ? (data.results ?? []) : recent;
  // What is listed answers what is typed now; until then Enter opens nothing.
  const current = typed === '' || (answered && text === typed && !isPlaceholderData);
  const move = (by: number) => {
    const next = Math.max(0, Math.min(active + by, matches.length - 1));
    setActive(next);
    document.getElementById(`${id}-${next}`)?.scrollIntoView({ block: 'nearest' });
  };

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
    <Dialog open={open} onOpenChange={onOpenChange} title={tr('搜索')} width={600} pinTop bare>
      <div className={styles.field}>
        <Search size={18} strokeWidth={2.2} aria-hidden />
        <input
          className={styles.input}
          role="combobox"
          aria-label={tr('搜索')}
          aria-expanded={matches.length > 0}
          aria-controls={`${id}-list`}
          aria-activedescendant={matches[active] ? `${id}-${active}` : undefined}
          placeholder={tr('项目、环境、文件夹、键名、证书或 KMS 密钥')}
          autoFocus
          spellCheck={false}
          autoComplete="off"
          value={q}
          onChange={(e) => {
            setQ(e.target.value);
            setActive(0);
          }}
          onKeyDown={(e) => {
            if (isImeKey(e)) return;
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
              e.preventDefault();
              move(e.key === 'ArrowDown' ? 1 : -1);
            }
            if (e.key === 'Enter' && current && matches[active]) go(matches[active]);
          }}
        />
      </div>
      {(matches.length > 0 || answered) && (
        <div id={`${id}-list`} className={styles.list} role="listbox" aria-label={tr('搜索结果')}>
          {matches.map((r, i) => {
            const Icon = kindIcons[r.kind];
            const titled = r.kind === 'project' && r.display_name;
            const name = titled ? projectTitle({ name: r.name, display_name: r.display_name }) : r.name;
            return (
              <div key={`${r.kind}:${r.project}:${r.environment}:${r.folder}:${r.name}`} role="presentation">
                {(i === 0 || matches[i - 1]?.kind !== r.kind) && (
                  <span className={styles.group}>{answered ? kindLabels[r.kind] : tr('最近打开')}</span>
                )}
                <button
                  type="button"
                  role="option"
                  id={`${id}-${i}`}
                  // The picked out part would be read as a word of its own.
                  aria-label={`${name} ${placeOf(r)}`.trim()}
                  aria-selected={i === active}
                  tabIndex={-1}
                  className={styles.item}
                  onMouseMove={() => setActive(i)}
                  onClick={() => go(r)}
                >
                  <Icon size={16} strokeWidth={1.9} className={styles.icon} aria-hidden />
                  <span className={titled ? styles.title : r.kind === 'secret' ? styles.key : styles.name}>
                    <Matched text={name} q={answered ? typed : ''} />
                  </span>
                  <span className={styles.desc}>{placeOf(r)}</span>
                  <CornerDownLeft size={14} strokeWidth={2.2} className={styles.enter} aria-hidden />
                </button>
              </div>
            );
          })}
          {answered && matches.length === 0 && <p className={styles.none}>{tr('没有匹配的结果')}</p>}
        </div>
      )}
      <div className={styles.hints} aria-hidden>
        <span>
          <kbd>↑</kbd>
          <kbd>↓</kbd>
          {tr('选择')}
        </span>
        <span>
          <kbd>Enter</kbd>
          {tr('打开')}
        </span>
        <span>
          <kbd>Esc</kbd>
          {tr('关闭')}
        </span>
      </div>
    </Dialog>
  );
}
