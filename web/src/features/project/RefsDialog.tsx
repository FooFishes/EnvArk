import { useQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { Link2 } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { getEnvironmentOptions, listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { EnvironmentSummary, Secret } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { messageFor } from '@/lib/errors';
import { EMPTY } from '@/lib/format';
import {
  Button,
  CancelButton,
  Checkbox,
  Dialog,
  EmptyState,
  EnvChip,
  EnvRadio,
  Input,
  layout,
  SearchInput,
  Tag,
} from '@/ui';
import styles from './dialogs.module.css';
import { keyPattern } from './dotenv';
import { Select } from './Select';
import type { RefSource, Staged } from './staged';

export type RefsMode = { kind: 'add' } | { kind: 'replace'; secret: Secret };

interface RefsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  org: string;
  project: string;
  env: EnvironmentSummary;
  /** Folder the new keys go into. */
  folder: string;
  mode: RefsMode;
  secrets: Secret[];
  staged: Staged;
  onAdd: (items: { key: string; source: RefSource }[]) => void;
  onReplace: (secret: Secret, source: RefSource) => void;
}

/** Picks keys of another project to reference from the current folder. */
export function RefsDialog(props: RefsDialogProps) {
  // Mounted only while open, so that every visit starts from a clean selection.
  return props.open ? <RefsDialogBody {...props} /> : null;
}

function RefsDialogBody({
  open,
  onOpenChange,
  org,
  project,
  env,
  folder,
  mode,
  secrets,
  staged,
  onAdd,
  onReplace,
}: RefsDialogProps) {
  const replace = mode.kind === 'replace' ? mode.secret : null;
  const { data: list } = useQuery(listProjectsOptions({ path: { org } }));
  const projects = useMemo(() => (list?.projects ?? []).filter((p) => p.name !== project), [list, project]);

  const [srcProject, setSrcProject] = useState<string>();
  const [srcEnv, setSrcEnv] = useState<string>();
  const [view, setView] = useState<string>();
  const [query, setQuery] = useState('');
  // Selected source key id -> local key name.
  const [picked, setPicked] = useState<Map<string, string>>(new Map());

  // Default source: the replaced key's source, else the project named shared, else the first one.
  useEffect(() => {
    if (srcProject || projects.length === 0) return;
    const initial =
      (replace?.ref && projects.find((p) => p.name === replace.ref?.project)) ??
      projects.find((p) => p.name === 'shared') ??
      projects[0];
    if (!initial) return;
    setSrcProject(initial.name);
    const envName =
      (replace?.ref && initial.environments.find((e) => e.name === replace.ref?.environment)?.name) ??
      initial.environments.find((e) => e.name === env.name)?.name ??
      initial.environments[0]?.name;
    setSrcEnv(envName);
  }, [projects, srcProject, replace, env.name]);

  const source = projects.find((p) => p.name === srcProject);
  const { data: srcView, isPending } = useQuery({
    ...getEnvironmentOptions({ path: { org, project: srcProject ?? '', env: srcEnv ?? '' } }),
    enabled: Boolean(srcProject && srcEnv),
  });

  const readable = useMemo(() => (srcView?.secrets ?? []).filter((s) => s.can.read), [srcView]);
  const selectable = (s: Secret) => !s.ref;
  const folders = useMemo(() => {
    const counts = new Map<string, number>();
    for (const s of readable) counts.set(s.folder, (counts.get(s.folder) ?? 0) + 1);
    return [...counts.entries()].sort((a, b) => a[0].localeCompare(b[0]));
  }, [readable]);

  // Names already taken in the target folder, and sources already referenced here.
  const taken = useMemo(() => {
    const names = new Set<string>();
    for (const s of secrets) {
      const d = staged.drafts[s.id];
      if (s.folder === folder && !d?.deleted) names.add(d?.key ?? s.key);
    }
    for (const d of Object.values(staged.drafts)) if (!d.secretId && d.folder === folder) names.add(d.key);
    return names;
  }, [secrets, staged, folder]);
  const referenced = useMemo(() => {
    const ids = new Set<string>();
    for (const s of secrets) if (s.ref?.secret_id) ids.add(s.ref.secret_id);
    for (const d of Object.values(staged.drafts))
      if (d.value?.kind === 'ref') ids.add(d.value.source.secretId);
    return ids;
  }, [secrets, staged]);

  const errors = useMemo(() => {
    const out = new Map<string, string>();
    const count = new Map<string, number>();
    for (const name of picked.values()) count.set(name, (count.get(name) ?? 0) + 1);
    for (const [id, name] of picked) {
      if (!name) out.set(id, tr('键名为空'));
      else if (!keyPattern.test(name)) out.set(id, messageFor('invalid_key'));
      else if (taken.has(name) || (count.get(name) ?? 0) > 1) out.set(id, tr('键名已存在'));
    }
    return out;
  }, [picked, taken]);

  const switchSource = (projectName: string, envName?: string) => {
    setSrcProject(projectName);
    setSrcEnv(envName);
    setPicked(new Map());
    setView(undefined);
  };

  const toggle = (s: Secret, on: boolean) => {
    const next = new Map(replace ? [] : picked);
    if (on) next.set(s.id, picked.get(s.id) ?? s.key);
    else next.delete(s.id);
    setPicked(next);
  };
  const toggleMany = (keys: Secret[], on: boolean) => {
    const next = new Map(picked);
    for (const s of keys) {
      if (on) next.set(s.id, next.get(s.id) ?? s.key);
      else next.delete(s.id);
    }
    setPicked(next);
  };
  const stateOf = (keys: Secret[]) => {
    const pool = keys.filter(selectable);
    const n = pool.filter((s) => picked.has(s.id)).length;
    return { checked: n > 0 && n === pool.length, indeterminate: n > 0 && n < pool.length, pool };
  };

  const q = query.trim().toLowerCase();
  const rows = readable.filter(
    (s) => (view === undefined || s.folder === view) && s.key.toLowerCase().includes(q),
  );

  const sourceOf = (s: Secret): RefSource => ({
    secretId: s.id,
    project: srcProject ?? '',
    environment: srcEnv ?? '',
    folder: s.folder,
    key: s.key,
  });

  const chosen = readable.filter((s) => picked.has(s.id));
  const byFolder = folders
    .map(([path]) => [path, chosen.filter((s) => s.folder === path).length] as const)
    .filter(([, n]) => n > 0);
  const summary =
    chosen.length > 0 && !replace
      ? tr('已选 {count} 项：{byFolder}', {
          count: chosen.length,
          byFolder: byFolder.map(([p, n]) => tr('{p} {n} 项', { p, n })).join(tr('，')),
        })
      : undefined;

  const submit = () => {
    if (replace) {
      const s = chosen[0];
      if (s) onReplace(replace, sourceOf(s));
    } else {
      onAdd(chosen.map((s) => ({ key: picked.get(s.id) ?? s.key, source: sourceOf(s) })));
    }
    onOpenChange(false);
  };

  const all = stateOf(readable);
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={replace ? tr('更换来源') : tr('引用密钥')}
      meta={
        <>
          {!replace && <span className={styles.metaWord}>{tr('到')}</span>}
          <EnvChip name={env.name} color={env.color} protectedEnv={env.protected} pill />
          <span>
            {replace
              ? `${replace.folder === '/' ? '' : replace.folder}/${replace.key}`
              : `${project} ${folder}`}
          </span>
        </>
      }
      width={860}
      summary={summary}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button
            variant="primary"
            size="lg"
            disabled={chosen.length === 0 || errors.size > 0}
            onClick={submit}
          >
            {replace ? tr('更换来源') : tr('引用 {count} 项', { count: chosen.length })}
          </Button>
        </>
      }
    >
      {list && projects.length === 0 ? (
        <EmptyState icon={<Link2 size={22} strokeWidth={1.8} />} title={tr('暂无可引用的项目')} />
      ) : (
        <>
          <div className={styles.refSource}>
            <span className={layout.sectionLabel} id="ref-source-label">
              {tr('来源')}
            </span>
            <Select
              mono
              value={srcProject ?? ''}
              aria-label={tr('来源项目')}
              options={projects.map((p) => ({ value: p.name, label: p.name }))}
              onChange={(name) => {
                const p = projects.find((x) => x.name === name);
                switchSource(
                  name,
                  p?.environments.find((e) => e.name === env.name)?.name ?? p?.environments[0]?.name,
                );
              }}
            />
            <div role="radiogroup" aria-label={tr('来源环境')} className={styles.radios}>
              {source?.environments.map((e) => (
                <EnvRadio
                  key={e.name}
                  name={e.name}
                  color={e.color}
                  checked={e.name === srcEnv}
                  onClick={() => switchSource(source.name, e.name)}
                />
              ))}
            </div>
            <SearchInput
              className={styles.refFilter}
              aria-label={tr('筛选键名')}
              placeholder={tr('筛选键名')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>
          <div className={styles.refBody}>
            <div className={styles.refFolders}>
              <FolderPick
                label={tr('全部（{count}）', { count: readable.length })}
                mono={false}
                current={view === undefined}
                state={replace ? undefined : all}
                onView={() => setView(undefined)}
                onToggle={(on) => toggleMany(all.pool, on)}
              />
              {folders.map(([path, n]) => {
                const st = stateOf(readable.filter((s) => s.folder === path));
                return (
                  <FolderPick
                    key={path}
                    label={tr('{name}（{count}）', { name: path, count: n })}
                    mono
                    current={view === path}
                    state={replace ? undefined : st}
                    onView={() => setView(path)}
                    onToggle={(on) => toggleMany(st.pool, on)}
                  />
                );
              })}
            </div>
            <div className={styles.refTable}>
              {rows.length === 0 ? (
                <p className={styles.refEmpty}>{isPending && srcProject ? EMPTY : tr('暂无可引用的密钥')}</p>
              ) : (
                <table className={clsx(layout.table, layout.dense)}>
                  <colgroup>
                    <col className={styles.cCheck} />
                    <col className={styles.cSource} />
                    {!replace && <col className={styles.cLocal} />}
                    <col className={styles.cState} />
                  </colgroup>
                  <thead>
                    <tr>
                      <th scope="col">
                        <span className="sr-only">{tr('选择')}</span>
                      </th>
                      <th scope="col">{tr('来源键')}</th>
                      {!replace && <th scope="col">{tr('本地键名')}</th>}
                      <th scope="col">{tr('状态')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((s) => {
                      const on = picked.has(s.id);
                      const off = !selectable(s);
                      const err = errors.get(s.id);
                      return (
                        <tr key={s.id} className={clsx(off && styles.off)}>
                          <td>
                            <Checkbox
                              checked={on}
                              disabled={off}
                              aria-label={tr('选择 {key}', { key: s.key })}
                              onCheckedChange={(c) => toggle(s, c)}
                            />
                          </td>
                          <th scope="row" className={styles.pathCell} title={`${s.folder}/${s.key}`}>
                            {view === undefined && (
                              <span className={styles.dim}>{s.folder === '/' ? '/' : `${s.folder}/`}</span>
                            )}
                            {s.key}
                          </th>
                          {!replace && (
                            <td className={styles.localCell}>
                              {on ? (
                                <div className={styles.localStack}>
                                  <Input
                                    size="inline"
                                    mono
                                    value={picked.get(s.id) ?? ''}
                                    aria-label={tr('{key} 的本地键名', { key: s.key })}
                                    invalid={Boolean(err)}
                                    onChange={(e) => setPicked(new Map(picked).set(s.id, e.target.value))}
                                  />
                                  {err && <span className={layout.errorText}>{err}</span>}
                                </div>
                              ) : (
                                <span className={layout.muted}>{EMPTY}</span>
                              )}
                            </td>
                          )}
                          <td>
                            {off ? (
                              <Tag variant="weak">{tr('值是引用')}</Tag>
                            ) : referenced.has(s.id) ? (
                              <Tag variant="weak">{tr('已引用')}</Tag>
                            ) : null}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              )}
            </div>
          </div>
        </>
      )}
    </Dialog>
  );
}

function FolderPick({
  label,
  mono,
  current,
  state,
  onView,
  onToggle,
}: {
  label: string;
  mono: boolean;
  current: boolean;
  state?: { checked: boolean; indeterminate: boolean; pool: Secret[] };
  onView: () => void;
  onToggle: (on: boolean) => void;
}) {
  return (
    <div className={clsx(styles.folderPick, current && styles.folderPickCurrent)}>
      {state && (
        <Checkbox
          checked={state.checked}
          indeterminate={state.indeterminate}
          disabled={state.pool.length === 0}
          aria-label={tr('选择 {key}', { key: label })}
          onCheckedChange={onToggle}
        />
      )}
      <button
        type="button"
        className={clsx(styles.folderPickButton, mono && styles.monoText)}
        aria-pressed={current}
        onClick={onView}
      >
        {label}
      </button>
    </div>
  );
}
