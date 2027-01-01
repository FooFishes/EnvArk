import { useQuery } from '@tanstack/react-query';
import clsx from 'clsx';
import { useId, useState } from 'react';
import { listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import type { AgentProject, ProjectSummary } from '@/api/gen/types.gen';
import { entryStyles } from '@/features/entry/EntryLayout';
import { tr } from '@/i18n';
import { errorMessage } from '@/lib/errors';
import { Checkbox, envClass, Reveal, SearchInput } from '@/ui';
import styles from './agents.module.css';

/** Chosen environments by project: null for all of them, later ones included. */
type Chosen = ReadonlyMap<string, string[] | null>;

/** What the user lets an agent do. */
export interface Scope {
  all: boolean;
  chosen: Chosen;
  write: boolean;
  manage: boolean;
}

export const NO_SCOPE: Scope = { all: false, chosen: new Map(), write: false, manage: false };

export const nothingChosen = (s: Scope) => !s.all && s.chosen.size === 0;

/** A choice as the API takes it: null stands for every project. */
export const scopeBody = ({ all, chosen, write, manage }: Scope) => ({
  write,
  manage: all && manage,
  projects: all ? null : [...chosen].map(([project, environments]) => ({ project, environments })),
});

export const scopeOf = (a: { projects: AgentProject[] | null; write: boolean; manage: boolean }): Scope => ({
  all: a.projects === null,
  chosen: new Map((a.projects ?? []).map((p) => [p.project, p.environments ?? null])),
  write: a.write,
  manage: a.manage,
});

/** A choice without the projects and environments that are gone or that the user no longer sees. */
export function withinReach(s: Scope, projects: ProjectSummary[]): Scope {
  const chosen = new Map<string, string[] | null>();
  for (const [name, envs] of s.chosen) {
    const project = projects.find((p) => p.name === name);
    if (!project) continue;
    const left = envs?.filter((e) => project.environments.some((x) => x.name === e)) ?? null;
    if (left === null || left.length > 0) chosen.set(name, left);
  }
  return { ...s, chosen };
}

/** The projects and rights of an agent, chosen when it connects and changed later. */
export function ScopeFields({
  org,
  value,
  onChange,
  asksWrite,
  missing,
}: {
  org: string;
  value: Scope;
  onChange: (next: Scope) => void;
  /** The agent asked for writing; otherwise it is not offered. */
  asksWrite: boolean;
  /** Nothing is chosen and the user tried to go on. */
  missing: boolean;
}) {
  const { all, write, manage } = value;
  const set = (part: Partial<Scope>) => onChange({ ...value, ...part });
  return (
    <>
      <Projects
        org={org}
        all={all}
        onAll={(next) => set({ all: next })}
        chosen={value.chosen}
        onChange={(chosen) => set({ chosen })}
        error={missing ? tr('至少选择一个项目') : undefined}
      />
      <div className={styles.block}>
        <span className={styles.label}>{tr('权限')}</span>
        <ul className={styles.rights}>
          <li>{tr('查看项目、环境、键名和改动记录')}</li>
        </ul>
        {asksWrite && (
          <div className={styles.write}>
            <Checkbox checked={write} onCheckedChange={(w) => set({ write: w })} label={tr('允许写入')} />
            <span className={styles.hint}>
              {tr('新建环境、文件夹和密钥，修改密钥；密钥的值由你在网页里填写，或由服务端随机生成')}
            </span>
          </div>
        )}
        <div className={styles.write}>
          <Checkbox
            checked={all && manage}
            disabled={!all}
            onCheckedChange={(m) => set({ manage: m })}
            label={tr('允许管理组织')}
          />
          <span className={styles.hint}>
            {all
              ? tr('成员、身份与策略、审计和设置；实例管理员还包括实例设置。未允许写入时只能查看')
              : tr('需要选择全部项目')}
          </span>
        </div>
        {(write || (all && manage)) && (
          <p className={styles.hint}>
            {tr('删除、回滚、审批、权限改动和涉及机密的操作，每次都由你在网页里确认')}
          </p>
        )}
      </div>
    </>
  );
}

/** From this many projects on, a filter stands above the list. */
const FILTER_FROM = 8;

/** Every project of the organization, or the ones picked from the list. */
function Projects({
  org,
  all,
  onAll,
  chosen,
  onChange,
  error,
}: {
  org: string;
  all: boolean;
  onAll: (all: boolean) => void;
  chosen: Chosen;
  onChange: (next: Chosen) => void;
  error?: string;
}) {
  const labelId = useId();
  const scopeName = useId();
  const [filter, setFilter] = useState('');
  const { data, isPending, error: failed } = useQuery(listProjectsOptions({ path: { org } }));
  const projects = (data?.projects ?? []).filter((p) => p.environments.length > 0);
  const wanted = filter.trim().toLowerCase();
  const shown = projects.filter((p) => `${p.name} ${p.display_name}`.toLowerCase().includes(wanted));

  const set = (project: string, envs: string[] | null | undefined) => {
    const next = new Map(chosen);
    if (envs === undefined) next.delete(project);
    else next.set(project, envs);
    onChange(next);
  };

  return (
    <fieldset className={styles.block} aria-labelledby={labelId}>
      <div className={styles.blockHead}>
        <span id={labelId} className={styles.label}>
          {tr('可访问的项目')}
        </span>
        {!all && chosen.size > 0 && (
          <span className={styles.hint}>{tr('已选 {count} 个', { count: chosen.size })}</span>
        )}
      </div>
      <div className={styles.scopes}>
        {[false, true].map((whole) => (
          <label key={String(whole)} className={styles.scope}>
            <input type="radio" name={scopeName} checked={all === whole} onChange={() => onAll(whole)} />
            {whole ? tr('全部项目') : tr('指定项目')}
          </label>
        ))}
      </div>
      {all && (
        <p className={styles.hint}>
          {tr('你在此组织能访问的所有项目和环境，包括以后新建的；你的权限变化时随之变化')}
        </p>
      )}
      {!all && projects.length >= FILTER_FROM && (
        <SearchInput
          aria-label={tr('搜索项目')}
          placeholder={tr('搜索项目')}
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
      )}
      {!all && failed && <p className={styles.error}>{errorMessage(failed)}</p>}
      {!all && !isPending && !failed && shown.length === 0 && (
        <p className={styles.hint}>{wanted ? tr('没有匹配的项目') : tr('此组织没有可授权的项目')}</p>
      )}
      {!all && shown.length > 0 && (
        <ul className={styles.projects}>
          {shown.map((p) => (
            <ProjectChoice
              key={p.name}
              project={p}
              chosen={chosen.get(p.name)}
              onChange={(envs) => set(p.name, envs)}
            />
          ))}
        </ul>
      )}
      {error && (
        <p role="alert" className={styles.error}>
          {error}
        </p>
      )}
    </fieldset>
  );
}

function ProjectChoice({
  project,
  chosen,
  onChange,
}: {
  project: ProjectSummary;
  chosen: string[] | null | undefined;
  onChange: (envs: string[] | null | undefined) => void;
}) {
  const on = chosen !== undefined;
  const toggle = (env: string) => {
    if (!chosen) return onChange([env]);
    const next = chosen.includes(env) ? chosen.filter((e) => e !== env) : [...chosen, env];
    onChange(next.length > 0 ? next : undefined);
  };
  return (
    <li className={styles.project}>
      <Checkbox
        checked={on}
        onCheckedChange={(c) => onChange(c ? null : undefined)}
        label={
          <span className={styles.projectName}>
            <span className={entryStyles.mono}>{project.name}</span>
            {project.display_name && <span className={styles.hint}>{project.display_name}</span>}
          </span>
        }
      />
      <Reveal show={on} gap={8}>
        {/* biome-ignore lint/a11y/useSemanticElements: a labelled row of toggles inside the project's fieldset */}
        <div className={styles.envs} role="group" aria-label={tr('{name} 的环境', { name: project.name })}>
          <button
            type="button"
            className={styles.env}
            aria-pressed={chosen === null}
            title={tr('包含以后新建的环境')}
            onClick={() => onChange(null)}
          >
            {tr('全部环境')}
          </button>
          {project.environments.map((e) => (
            <button
              key={e.name}
              type="button"
              className={clsx(styles.env, styles.named, envClass(e.color))}
              aria-pressed={chosen?.includes(e.name) ?? false}
              onClick={() => toggle(e.name)}
            >
              {e.name}
            </button>
          ))}
        </div>
      </Reveal>
    </li>
  );
}
